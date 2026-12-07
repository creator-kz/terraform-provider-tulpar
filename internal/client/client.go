// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

// Package client is Tulpar's integration API (/api/v1) as the provider calls it: an application signs in with its
// name and secret (and its certificate when one is bound to it), a change carries one Idempotency-Key through all of
// its retries, 429 and 503 wait for Retry-After, If-Match carries the ETag read, an error is the API's Problem JSON,
// and a change that started a task is waited for.
package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// Config is how the provider reaches the API.
type Config struct {
	Endpoint       string // https://<console>:8444
	App            string
	Secret         string
	CAFile         string // the site's CA (PEM); empty — the system's
	ClientCertFile string // the application's certificate when one is bound to it
	ClientKeyFile  string
	RequestTimeout time.Duration // one request; 0 — 60s
	Retries        int           // of a request refused for load (429, 503) or lost on the way; negative — none
	RateWait       time.Duration // the application's rate (429) waited out before it uses up retries; 0 — 10 min
	BusyWait       time.Duration // another platform job (409 busy, Tulpar 1.34) waited out likewise; 0 — 60 min
	UserAgent      string

	// for tests: how a pause passes and how a key is made (nil — time and random)
	Sleep  func(ctx context.Context, d time.Duration) error
	NewKey func() string
}

// Client calls the API; safe for concurrent use.
type Client struct {
	cfg  Config
	base *url.URL
	http *http.Client
	once *http.Client // a connection of its own for each request sent once (an upload)
	auth string

	mu    sync.Mutex
	index *Index
}

// Request is one call of the API.
type Request struct {
	Method      string     // GET when empty
	Path        string     // below /api/v1: "/pools/c1/web"
	Query       url.Values // nil — none
	Body        any        // sent as JSON; nil — no body
	Raw         io.ReadSeeker
	ContentType string // of Raw
	IfMatch     string // an ETag read before ("" — none); quoted here
	Key         string // Idempotency-Key ("" — a new one for each change)
	// Once: sent without an Idempotency-Key (an upload: the API takes none — its body is the file) and not sent again
	// when its answer is lost (whether it was made is not known then)
	Once bool
}

// Response is an answer of 2xx.
type Response struct {
	Status   int
	Body     []byte
	ETag     string // without quotes
	Location string
	Header   http.Header
}

// JSON decodes the answer's body into v.
func (r *Response) JSON(v any) error {
	if len(r.Body) == 0 {
		return errors.New("tulpar API: an empty answer")
	}
	return json.Unmarshal(r.Body, v)
}

// New makes a client of cfg (the files it names are read now).
func New(cfg Config) (*Client, error) {
	base, err := url.Parse(strings.TrimRight(cfg.Endpoint, "/"))
	if err != nil || base.Host == "" {
		return nil, fmt.Errorf("endpoint %q: an address like https://console.example:8444 is expected", cfg.Endpoint)
	}
	if base.Scheme != "https" {
		return nil, fmt.Errorf("endpoint %q: the API is served over https only", cfg.Endpoint)
	}
	if cfg.App == "" || cfg.Secret == "" {
		return nil, errors.New("the application's name and secret are required (app, secret or TULPAR_APP, TULPAR_SECRET)")
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("ca_file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("ca_file %s: no PEM certificate in it", cfg.CAFile)
		}
		tlsCfg.RootCAs = pool
	}
	if (cfg.ClientCertFile == "") != (cfg.ClientKeyFile == "") {
		return nil, errors.New("client_cert_file and client_key_file go together")
	}
	if cfg.ClientCertFile != "" {
		pair, err := tls.LoadX509KeyPair(cfg.ClientCertFile, cfg.ClientKeyFile)
		if err != nil {
			return nil, fmt.Errorf("the application's certificate: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{pair}
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 60 * time.Second
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "terraform-provider-tulpar"
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsCfg
	fresh := transport.Clone()
	fresh.DisableKeepAlives = true
	return &Client{
		cfg:  cfg,
		base: base,
		http: &http.Client{Transport: transport, Timeout: cfg.RequestTimeout},
		once: &http.Client{Transport: fresh, Timeout: cfg.RequestTimeout},
		auth: "Basic " + base64.StdEncoding.EncodeToString([]byte(cfg.App+":"+cfg.Secret)),
	}, nil
}

// Endpoint is the API's address as configured.
func (c *Client) Endpoint() string { return c.base.String() }

// url is the address of a path below /api/v1; the caller escapes its segments (PathEscape).
func (c *Client) url(path string, q url.Values) string {
	s := strings.TrimRight(c.base.String(), "/") + "/api/v1" + path
	if len(q) > 0 {
		s += "?" + q.Encode()
	}
	return s
}

func (c *Client) newKey() string {
	if c.cfg.NewKey != nil {
		return c.cfg.NewKey()
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return "tf-" + hex.EncodeToString(b[:])
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.cfg.Sleep != nil {
		return c.cfg.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// backoff is the pause before the attempt after `attempt` (0-based) when the API named none: 1s, 2s, 4s … 30s.
func backoff(attempt int) time.Duration {
	d := time.Second << attempt
	if d <= 0 || d > 30*time.Second {
		return 30 * time.Second
	}
	return d
}

// retryAfter is the API's Retry-After (seconds or an HTTP date), at most two minutes; none — backoff.
func retryAfter(h http.Header, attempt int) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return backoff(attempt)
	}
	if s, err := strconv.Atoi(v); err == nil && s >= 0 {
		return min(time.Duration(s)*time.Second, 2*time.Minute)
	}
	if t, err := http.ParseTime(v); err == nil {
		return min(max(time.Until(t), 0), 2*time.Minute)
	}
	return backoff(attempt)
}

// Do makes one call: a read is repeated when it is lost on the way; a change only with its Idempotency-Key (always
// set here), which makes the API answer a repeat as it answered the first; 429, 503 and «a request with this key is
// still running» wait and repeat. An answer of 4xx/5xx is an *APIError.
func (c *Client) Do(ctx context.Context, req Request) (*Response, error) {
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	change := method != http.MethodGet && method != http.MethodHead
	key := req.Key
	if change && key == "" && !req.Once {
		key = c.newKey()
	}
	var payload []byte
	if req.Body != nil {
		var err error
		if payload, err = json.Marshal(req.Body); err != nil {
			return nil, fmt.Errorf("tulpar API %s %s: the body: %w", method, req.Path, err)
		}
	}
	target := c.url(req.Path, req.Query)
	attempts := max(c.cfg.Retries, 0) + 1
	rateWait := c.cfg.RateWait
	if rateWait <= 0 {
		rateWait = 10 * time.Minute
	}
	busyWait := c.cfg.BusyWait
	if busyWait <= 0 {
		busyWait = 60 * time.Minute
	}
	var last error
	var waited, waitedBusy time.Duration // the application's rate and the site's other jobs waited out so far
	for attempt := 0; attempt < attempts; attempt++ {
		if last != nil {
			if err := c.sleep(ctx, pauseOf(last, max(attempt-1, 0))); err != nil {
				return nil, err
			}
		}
		var body io.Reader
		length := int64(-1)
		switch {
		case req.Raw != nil:
			// its length, then its start; the transport closes a body it was given — an open file is wrapped so that
			// a repeat (after a 429 or a 503) reads it again
			n, err := req.Raw.Seek(0, io.SeekEnd)
			if err == nil {
				length = n
				_, err = req.Raw.Seek(0, io.SeekStart)
			}
			if err != nil {
				return nil, err
			}
			body = struct{ io.Reader }{req.Raw}
			if ra, ok := req.Raw.(io.ReaderAt); ok {
				// a reader of its own for each attempt (an open file is one): the transport may still be reading
				// the refused attempt's body after its answer came, and on the shared offset it took the repeat's
				// bytes ("ContentLength=8 with Body length 0", 2 runs of 300)
				body = io.NewSectionReader(ra, 0, length)
			}
		case payload != nil:
			body = bytes.NewReader(payload)
		}
		hreq, err := http.NewRequestWithContext(ctx, method, target, body)
		if err != nil {
			return nil, err
		}
		if length >= 0 {
			hreq.ContentLength = length
		}
		hreq.Header.Set("Authorization", c.auth)
		hreq.Header.Set("Accept", "application/json")
		hreq.Header.Set("User-Agent", c.cfg.UserAgent)
		if req.Raw != nil {
			hreq.Header.Set("Content-Type", req.ContentType)
		} else if payload != nil {
			hreq.Header.Set("Content-Type", "application/json")
		}
		if change && key != "" {
			hreq.Header.Set("Idempotency-Key", key)
		}
		if req.IfMatch != "" {
			hreq.Header.Set("If-Match", quote(req.IfMatch))
		}
		hc := c.http
		if req.Once {
			hc = c.once
		}
		started := time.Now()
		resp, err := hc.Do(hreq)
		logged := map[string]any{"method": method, "path": req.Path, "attempt": attempt + 1,
			"duration_ms": time.Since(started).Milliseconds()}
		if key != "" {
			logged["idempotency_key"] = key
		}
		if err != nil {
			logged["error"] = err.Error()
			tflog.Debug(ctx, "tulpar API call", logged)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			last = &lost{fmt.Errorf("tulpar API %s %s: %w", method, req.Path, err)}
			if req.Once {
				return nil, last
			}
			continue // a read, or a change under its key: repeating it is safe
		}
		logged["status"] = resp.StatusCode
		tflog.Debug(ctx, "tulpar API call", logged) // never the Authorization header nor a body: no secret in the log
		data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		_ = resp.Body.Close()
		if err != nil {
			last = &lost{fmt.Errorf("tulpar API %s %s: the answer: %w", method, req.Path, err)}
			if req.Once {
				return nil, last
			}
			continue
		}
		if resp.StatusCode >= 400 {
			apiErr := problemOf(method, req.Path, resp, data)
			if apiErr.retryable() {
				pause := retryAfter(resp.Header, attempt)
				last = &wait{apiErr, pause}
				if apiErr.rate() && waited+pause <= rateWait {
					waited += pause
					attempt-- // the application's rate: waited out, the retries are kept
				} else if apiErr.busy() && waitedBusy+pause <= busyWait {
					waitedBusy += pause
					attempt-- // another job of the site: waited out likewise
				}
				continue
			}
			return nil, apiErr
		}
		return &Response{Status: resp.StatusCode, Body: data, ETag: unquote(resp.Header.Get("ETag")),
			Location: resp.Header.Get("Location"), Header: resp.Header}, nil
	}
	return nil, unwrapLast(last)
}

// lost is a request that got no answer; wait — an answer asking to come back later.
type lost struct{ err error }

func (e *lost) Error() string { return e.err.Error() }
func (e *lost) Unwrap() error { return e.err }

type wait struct {
	err   *APIError
	pause time.Duration
}

func (e *wait) Error() string { return e.err.Error() }
func (e *wait) Unwrap() error { return e.err }

func pauseOf(last error, attempt int) time.Duration {
	var w *wait
	if errors.As(last, &w) {
		return w.pause
	}
	return backoff(attempt)
}

func unwrapLast(err error) error {
	var w *wait
	if errors.As(err, &w) {
		return w.err
	}
	var l *lost
	if errors.As(err, &l) {
		return l.err
	}
	return err
}

func quote(etag string) string {
	if etag == "*" || strings.HasPrefix(etag, `"`) || strings.HasPrefix(etag, `W/"`) {
		return etag
	}
	return `"` + etag + `"`
}

func unquote(etag string) string {
	return strings.Trim(strings.TrimPrefix(strings.TrimSpace(etag), "W/"), `"`)
}

// PathEscape escapes one segment of an address (a name with «/», a CIDR with «/» goes as its API form).
func PathEscape(s string) string { return url.PathEscape(s) }
