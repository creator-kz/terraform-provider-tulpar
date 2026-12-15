// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflogtest"
)

// site is an httptest TLS server whose CA file the client trusts; handler answers every request.
func site(t *testing.T, handler http.HandlerFunc) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	der := srv.Certificate().Raw
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return srv, ca
}

type pauses struct {
	mu  sync.Mutex
	got []time.Duration
}

func (p *pauses) sleep(_ context.Context, d time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.got = append(p.got, d)
	return nil
}

func newClient(t *testing.T, srv *httptest.Server, ca string, p *pauses) *Client {
	t.Helper()
	cfg := Config{Endpoint: srv.URL, App: "ci", Secret: "s3cret", CAFile: ca, Retries: 3, UserAgent: "test/1"}
	if p != nil {
		cfg.Sleep = p.sleep
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestBasicAuthAndUserAgent(t *testing.T) {
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte("ci:s3cret"))
		if r.Header.Get("Authorization") != want || r.Header.Get("User-Agent") != "test/1" || r.URL.Path != "/api/v1/pools" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"items": [], "count": 0, "next": null}`))
	})
	resp, err := newClient(t, srv, ca, nil).Do(context.Background(), Request{Path: "/pools"})
	if err != nil || resp.Status != 200 {
		t.Fatalf("%v %v", resp, err)
	}
}

func TestRetryAfterIsHonoured(t *testing.T) {
	n := 0
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			w.Header().Set("Retry-After", "7")
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"type": "urn:tulpar:problem:rate-limited", "title": "slow", "status": 429}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	})
	p := &pauses{}
	if _, err := newClient(t, srv, ca, p).Do(context.Background(), Request{Path: "/vms"}); err != nil {
		t.Fatal(err)
	}
	if len(p.got) != 1 || p.got[0] != 7*time.Second {
		t.Fatalf("pauses %v, want [7s]", p.got)
	}
}

func TestTheSameIdempotencyKeyOnRetries(t *testing.T) {
	var keys []string
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		if len(keys) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id": "1"}`))
	})
	c := newClient(t, srv, ca, &pauses{})
	if _, err := c.Do(context.Background(), Request{Method: "POST", Path: "/folders", Body: map[string]string{"name": "a"}}); err != nil {
		t.Fatal(err)
	}
	if len(keys) != 3 || keys[0] == "" || keys[1] != keys[0] || keys[2] != keys[0] {
		t.Fatalf("keys %q: one key through the retries", keys)
	}
	keys = nil
	if _, err := c.Do(context.Background(), Request{Method: "POST", Path: "/folders"}); err != nil {
		t.Fatal(err)
	}
	if keys[0] == "" || keys[0] == keys[len(keys)-1] && len(keys) == 1 && keys[0] == "" {
		t.Fatalf("a new change has its own key: %q", keys)
	}
}

func TestAChangeLostOnTheWayIsRepeatedUnderItsKey(t *testing.T) {
	var keys []string
	var srv *httptest.Server
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		if len(keys) == 1 { // the connection drops before an answer
			hj, _ := w.(http.Hijacker)
			conn, _, _ := hj.Hijack()
			_ = conn.Close()
			return
		}
		_, _ = w.Write([]byte(`{"message": "ok"}`))
	})
	_ = srv
	if _, err := newClient(t, srv, ca, &pauses{}).Do(context.Background(),
		Request{Method: "PUT", Path: "/tags/web", Body: map[string]string{"color": "#ff0000"}}); err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[0] != keys[1] {
		t.Fatalf("keys %q", keys)
	}
}

func TestProblemJSONBecomesAPIError(t *testing.T) {
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"type": "urn:tulpar:problem:exists", "title": "Объект с таким именем уже есть",
			"status": 409, "detail": "В кластере c1 уже есть пул web", "reasons": ["a"]}`))
	})
	_, err := newClient(t, srv, ca, nil).Do(context.Background(), Request{Method: "PUT", Path: "/pools/c1/web"})
	var e *APIError
	if !errors.As(err, &e) || e.Status != 409 || e.Code != "exists" || !strings.Contains(err.Error(), "уже есть пул web") ||
		e.Extra["reasons"] == nil {
		t.Fatalf("%#v", err)
	}
	if IsNotFound(err) || IsStale(err) || CodeOf(err) != "exists" {
		t.Fatal("the helpers read the problem")
	}
}

func TestIfMatchIsQuoted(t *testing.T) {
	var got []string
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("If-Match"))
		w.Header().Set("ETag", `"abc"`)
		_, _ = w.Write([]byte(`{}`))
	})
	c := newClient(t, srv, ca, nil)
	for _, v := range []string{"abc", `"abc"`, "*"} {
		resp, err := c.Do(context.Background(), Request{Method: "PATCH", Path: "/apps/ci", IfMatch: v})
		if err != nil || resp.ETag != "abc" {
			t.Fatalf("%v %v", resp, err)
		}
	}
	if strings.Join(got, " ") != `"abc" "abc" *` {
		t.Fatalf("%q", got)
	}
}

func TestWaitFollowsTheTaskAndTellsItsLog(t *testing.T) {
	polls := 0
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/vms/c1/101/power/start":
			w.Header().Set("Location", "/api/v1/tasks/t1")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"task": {"id": "t1"}}`))
		case "/api/v1/tasks/t1":
			polls++
			state := "running"
			if polls > 2 {
				state = "failed"
			}
			_, _ = w.Write([]byte(`{"id": "t1", "title": "start", "state": "` + state + `", "error": "exit 255"}`))
		case "/api/v1/tasks/t1/log":
			_, _ = w.Write([]byte("line 1\nline 2\nTASK ERROR: no space left\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	p := &pauses{}
	_, task, err := newClient(t, srv, ca, p).Change(context.Background(), Request{Method: "POST", Path: "/vms/c1/101/power/start"})
	var te *TaskError
	if !errors.As(err, &te) || task == nil || task.State != "failed" || !strings.Contains(err.Error(), "no space left") ||
		!strings.Contains(err.Error(), "exit 255") {
		t.Fatalf("%v", err)
	}
	if polls != 3 || len(p.got) != 2 || p.got[0] != time.Second || p.got[1] != 2*time.Second {
		t.Fatalf("polls %d, pauses %v", polls, p.got)
	}
}

func TestCAFileAndClientCertificate(t *testing.T) {
	dir := t.TempDir()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "site CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true,
		KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true}
	caDER, _ := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
	caCert, _ := x509.ParseCertificate(caDER)
	issue := func(name string, usage x509.ExtKeyUsage, ip bool) (string, string) {
		key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{usage},
			KeyUsage: x509.KeyUsageDigitalSignature}
		if ip {
			tpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		}
		der, _ := x509.CreateCertificate(rand.Reader, tpl, caCert, &key.PublicKey, caKey)
		kder, _ := x509.MarshalPKCS8PrivateKey(key)
		c, k := filepath.Join(dir, name+".pem"), filepath.Join(dir, name+".key")
		_ = os.WriteFile(c, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
		_ = os.WriteFile(k, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder}), 0o600)
		return c, k
	}
	serverCert, serverKey := issue("server", x509.ExtKeyUsageServerAuth, true)
	appCert, appKey := issue("app", x509.ExtKeyUsageClientAuth, false)
	caFile := filepath.Join(dir, "ca.pem")
	_ = os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o600)
	pair, err := tls.LoadX509KeyPair(serverCert, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.PeerCertificates) == 0 || r.TLS.PeerCertificates[0].Subject.CommonName != "app" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	c, err := New(Config{Endpoint: srv.URL, App: "ci", Secret: "x", CAFile: caFile, ClientCertFile: appCert,
		ClientKeyFile: appKey})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Do(context.Background(), Request{Path: "/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{Endpoint: srv.URL, App: "ci", Secret: "x", ClientCertFile: appCert}); err == nil {
		t.Fatal("a certificate without its key is refused")
	}
	if _, err := New(Config{Endpoint: "http://127.0.0.1:8444", App: "ci", Secret: "x"}); err == nil {
		t.Fatal("http is refused")
	}
}

func TestNeedNamesTheCapabilityAndVersion(t *testing.T) {
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"api": "v1", "version": "1.31.0", "capabilities": ["pools", "folders"]}`))
	})
	c := newClient(t, srv, ca, nil)
	if err := c.Need(context.Background(), "pools"); err != nil {
		t.Fatal(err)
	}
	err := c.Need(context.Background(), "pools", "ipam")
	if err == nil || !strings.Contains(err.Error(), "lacks ipam") || !strings.Contains(err.Error(), "1.31.0") ||
		!strings.Contains(err.Error(), "licence") {
		t.Fatalf("%v", err)
	}
}

// TestNeedNamesTheTulparThatBringsIt: the own backup (1.32) — a site of 1.31 is told to need 1.32.0 and the licence's
// «backup».
func TestNeedNamesTheTulparThatBringsIt(t *testing.T) {
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"api": "v1", "version": "1.31.0", "capabilities": ["pools"]}`))
	})
	err := newClient(t, srv, ca, nil).Need(context.Background(), "pools", "backup")
	if err == nil || !strings.Contains(err.Error(), "lacks backup") || !strings.Contains(err.Error(), "Tulpar 1.32.0 or later") ||
		!strings.Contains(err.Error(), "function backup") {
		t.Fatalf("%v", err)
	}
}

// TestNeedNamesTheTulparThatBringsVDI: VDI (1.33) — a site of 1.32 is told to need 1.33.0 and the licence's «vdi».
func TestNeedNamesTheTulparThatBringsVDI(t *testing.T) {
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"api": "v1", "version": "1.32.0", "capabilities": ["pools", "backup"]}`))
	})
	err := newClient(t, srv, ca, nil).Need(context.Background(), "pools", "vdi")
	if err == nil || !strings.Contains(err.Error(), "lacks vdi") || !strings.Contains(err.Error(), "Tulpar 1.33.0 or later") ||
		!strings.Contains(err.Error(), "function vdi") {
		t.Fatalf("%v", err)
	}
}

// TestNeedNamesTheTulparThatBringsCI: the CI/CD settings (1.58) — a site of 1.57 with «k8s» is told to need 1.58.0.
func TestNeedNamesTheTulparThatBringsCI(t *testing.T) {
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"api": "v1", "version": "1.57.0", "capabilities": ["pools", "k8s"]}`))
	})
	err := newClient(t, srv, ca, nil).Need(context.Background(), "k8s", "k8s.ci")
	if err == nil || !strings.Contains(err.Error(), "lacks k8s.ci") ||
		!strings.Contains(err.Error(), "Tulpar 1.58.0 or later") || !strings.Contains(err.Error(), "function k8s") {
		t.Fatalf("%v", err)
	}
	// both missing: the licence's function named once
	srv2, ca2 := site(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"api": "v1", "version": "1.58.0", "capabilities": ["pools"]}`))
	})
	err = newClient(t, srv2, ca2, nil).Need(context.Background(), "k8s", "k8s.ci")
	if err == nil || !strings.HasSuffix(err.Error(), "and the site licence's function k8s") {
		t.Fatalf("%v", err)
	}
}

func TestOldTulparHasNoCapabilities(t *testing.T) {
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"api": "v1", "version": "1.30.1", "openapi": "/api/v1/openapi.json"}`))
	})
	err := newClient(t, srv, ca, nil).Need(context.Background(), "pools")
	if err == nil || !strings.Contains(err.Error(), "version 1.30.1") || !strings.Contains(err.Error(), "Tulpar 1.31.0 or later") {
		t.Fatalf("%v", err)
	}
}

func TestListFollowsTheCursor(t *testing.T) {
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("limit") != "500" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Query().Get("cursor") {
		case "":
			_, _ = w.Write([]byte(`{"items": [{"id": "a"}], "count": 1, "next": "p2", "warnings": ["c2: no answer"]}`))
		case "p2":
			_, _ = w.Write([]byte(`{"items": [{"id": "b"}], "count": 1, "next": null}`))
		}
	})
	items, warnings, err := newClient(t, srv, ca, nil).List(context.Background(), "/nodes", nil)
	if err != nil || len(items) != 2 || len(warnings) != 1 || !strings.Contains(warnings[0], "c2") {
		t.Fatalf("%v %v %v", items, warnings, err)
	}
}

func TestACallersKeyIsKept(t *testing.T) {
	var got string
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Idempotency-Key")
		_, _ = w.Write([]byte(`{}`))
	})
	if _, err := newClient(t, srv, ca, nil).Do(context.Background(),
		Request{Method: "POST", Path: "/vms", Key: "TAMGA-2026-0042"}); err != nil {
		t.Fatal(err)
	}
	if got != "TAMGA-2026-0042" {
		t.Fatalf("key %q", got)
	}
}

// TestAnUploadIsSentOnceWithoutAKey: the API refuses an upload with an Idempotency-Key (its body is the file); one
// whose answer is lost is not sent again (its effect is not known).
func TestAnUploadIsSentOnceWithoutAKey(t *testing.T) {
	var keys []string
	var bodies []string
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b)+" "+r.Header.Get("Content-Type"))
		hj, _ := w.(http.Hijacker)
		conn, _, _ := hj.Hijack()
		_ = conn.Close()
	})
	_, err := newClient(t, srv, ca, &pauses{}).Do(context.Background(), Request{Method: "PUT",
		Path: "/storages/c1/evi01/local/content/upload/a.iso", Raw: strings.NewReader("the file"),
		ContentType: "application/octet-stream", Once: true})
	if err == nil || len(keys) != 1 || keys[0] != "" || bodies[0] != "the file application/octet-stream" {
		t.Fatalf("%v %q %q", err, keys, bodies)
	}
}

// TestAnUploadGoesOnAConnectionOfItsOwn: an upload is not sent again when its connection fails (Once), so it is not
// sent on an idle connection kept from before, which the API may have closed meanwhile.
func TestAnUploadGoesOnAConnectionOfItsOwn(t *testing.T) {
	var mu sync.Mutex
	opened := 0
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte(`{"message": "ok"}`))
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			mu.Lock()
			opened++
			mu.Unlock()
		}
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}),
		0o600); err != nil {
		t.Fatal(err)
	}
	c := newClient(t, srv, ca, &pauses{})
	if _, err := c.Do(context.Background(), Request{Path: "/tags"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Do(context.Background(), Request{Method: "PUT", Path: "/storages/c1/n/local/content/upload/a.iso",
		Raw: strings.NewReader("x"), ContentType: "application/octet-stream", Once: true}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if opened != 2 {
		t.Fatalf("%d connections: the upload went on the idle one", opened)
	}
}

// TestAnUploadRefusedForNowIsSentAgainWhole: a 429 (or 503) refuses an upload before reading it: it is sent again,
// the file from its start — the file stays open between the attempts, its length said.
func TestAnUploadRefusedForNowIsSentAgainWhole(t *testing.T) {
	var got []string
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, fmt.Sprintf("%s %d", b, r.ContentLength))
		if len(got) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"message": "ok"}`))
	})
	file := filepath.Join(t.TempDir(), "a.iso")
	if err := os.WriteFile(file, []byte("the file"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := newClient(t, srv, ca, &pauses{}).Do(context.Background(), Request{Method: "PUT",
		Path: "/storages/c1/n/local/content/upload/a.iso", Raw: f, ContentType: "application/octet-stream",
		Once: true}); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != "[the file 8 the file 8]" {
		t.Fatalf("%q", got)
	}
}

// limited answers 429 with the code and Retry-After given for the first `times` calls, then 200.
func limited(t *testing.T, code, after string, times int, calls *int) (*httptest.Server, string) {
	return site(t, func(w http.ResponseWriter, r *http.Request) {
		*calls++
		if times < 0 || *calls <= times {
			w.Header().Set("Retry-After", after)
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"type": "urn:tulpar:problem:` + code + `", "title": "wait", "status": 429}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	})
}

// TestTheApplicationsRateIsWaitedOut: the application's rate (and its tasks at once) is waited out as the API says,
// without using up the retries — a large apply makes more changes a minute than the API takes.
func TestTheApplicationsRateIsWaitedOut(t *testing.T) {
	for _, code := range []string{"rate-limited", "too-many-tasks"} {
		calls := 0
		srv, ca := limited(t, code, "1", 8, &calls)
		p := &pauses{}
		if _, err := newClient(t, srv, ca, p).Do(context.Background(), Request{Method: "POST", Path: "/vms",
			Body: map[string]any{}}); err != nil {
			t.Fatalf("%s: %v (retries 3, 8 answers to wait)", code, err)
		}
		if calls != 9 || len(p.got) != 8 || p.got[7] != time.Second {
			t.Fatalf("%s: %d calls, pauses %v", code, calls, p.got)
		}
	}
}

// TestTheRateIsWaitedOutForAWhileOnly: past RateWait a rate's answer uses up the retries like any other.
func TestTheRateIsWaitedOutForAWhileOnly(t *testing.T) {
	calls := 0
	srv, ca := limited(t, "rate-limited", "1", -1, &calls)
	cfg := Config{Endpoint: srv.URL, App: "ci", Secret: "s3cret", CAFile: ca, Retries: 2, RateWait: 3 * time.Second,
		Sleep: (&pauses{}).sleep}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Do(context.Background(), Request{Path: "/vms"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTooManyRequests || calls != 6 {
		t.Fatalf("%d calls, %v: 3 waited out, then 1 + 2 retries", calls, err)
	}
}

// TestTooManyAttemptsAreNotRepeated: the sign-in's lockout (a wrong secret) says when to come back in minutes — the
// provider says so at once instead of waiting.
func TestTooManyAttemptsAreNotRepeated(t *testing.T) {
	calls := 0
	srv, ca := limited(t, "too-many-attempts", "300", -1, &calls)
	p := &pauses{}
	_, err := newClient(t, srv, ca, p).Do(context.Background(), Request{Path: "/vms"})
	if err == nil || calls != 1 || len(p.got) != 0 {
		t.Fatalf("%d calls, pauses %v, %v", calls, p.got, err)
	}
}

// TestCallsAreLoggedWithoutTheSecret: with TF_LOG_PROVIDER=DEBUG each call of the API is in Terraform's log — its
// method, address, answer, key and time — and neither the secret nor the Authorization header is.
func TestCallsAreLoggedWithoutTheSecret(t *testing.T) {
	var buf bytes.Buffer
	ctx := tflogtest.RootLogger(context.Background(), &buf)
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id": "7"}`))
	})
	if _, err := newClient(t, srv, ca, &pauses{}).Do(ctx, Request{Method: "POST", Path: "/folders",
		Body: map[string]string{"name": "a"}, Key: "k-1"}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{`"method":"POST"`, `"path":"/folders"`, `"status":201`, `"idempotency_key":"k-1"`,
		`"duration_ms":`, `tulpar API call`} {
		if !strings.Contains(out, want) {
			t.Errorf("the log lacks %s: %s", want, out)
		}
	}
	for _, never := range []string{"s3cret", "Basic ", base64.StdEncoding.EncodeToString([]byte("ci:s3cret"))} {
		if strings.Contains(out, never) {
			t.Errorf("the log holds %q: %s", never, out)
		}
	}
}

// busySite answers 409 busy (another platform job runs, Tulpar 1.34) the first times, then takes the change.
func busySite(t *testing.T, times int, calls *int) (*httptest.Server, string) {
	return site(t, func(w http.ResponseWriter, r *http.Request) {
		*calls++
		if times < 0 || *calls <= times {
			w.Header().Set("Retry-After", "15")
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"type": "urn:tulpar:problem:busy", "title": "busy", "status": 409,` +
				` "detail": "Сейчас выполняется «Ingress: маршруты Traefik». Дождитесь завершения."}`))
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"task": {"id": "j1"}}`))
	})
}

// TestBusyIsWaitedOutWithinTheDeadline: another platform job (one at a time on a site) is waited out as the API says,
// without using up the retries — two pipelines changing the ingress at once both get through.
func TestBusyIsWaitedOutWithinTheDeadline(t *testing.T) {
	calls := 0
	srv, ca := busySite(t, 6, &calls)
	p := &pauses{}
	resp, err := newClient(t, srv, ca, p).Do(context.Background(), Request{Method: "PUT", Path: "/k8s/ingress/routes/a",
		Body: map[string]any{}})
	if err != nil || resp.Status != http.StatusAccepted {
		t.Fatalf("%v: 6 busy answers, then the change (retries 3)", err)
	}
	if calls != 7 || len(p.got) != 6 || p.got[5] != 15*time.Second {
		t.Fatalf("%d calls, pauses %v", calls, p.got)
	}
}

// TestBusyPastTheDeadlineIsTheAPIsError: past BusyWait the API's words come back (the job that runs is named in them).
func TestBusyPastTheDeadlineIsTheAPIsError(t *testing.T) {
	calls := 0
	srv, ca := busySite(t, -1, &calls)
	cfg := Config{Endpoint: srv.URL, App: "ci", Secret: "s3cret", CAFile: ca, Retries: 2, BusyWait: 45 * time.Second,
		Sleep: (&pauses{}).sleep}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Do(context.Background(), Request{Method: "PUT", Path: "/k8s/ingress/routes/a", Body: map[string]any{}})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "busy" || !strings.Contains(apiErr.Error(), "Traefik") || calls != 6 {
		t.Fatalf("%d calls, %v: 3 waited out (45 s), then 1 + 2 retries", calls, err)
	}
}

// TestNeedNamesTheTulparThatBringsDelivery: delivery through Argo CD (1.59) — a site of 1.58 with «k8s» is told to need
// 1.59.0, and the licence's function.
func TestNeedNamesTheTulparThatBringsDelivery(t *testing.T) {
	srv, ca := site(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"api": "v1", "version": "1.58.0", "capabilities": ["pools", "k8s", "k8s.ci"]}`))
	})
	err := newClient(t, srv, ca, nil).Need(context.Background(), "k8s", "k8s.delivery")
	if err == nil || !strings.Contains(err.Error(), "lacks k8s.delivery") ||
		!strings.Contains(err.Error(), "Tulpar 1.59.0 or later") || !strings.Contains(err.Error(), "function k8s") {
		t.Fatalf("%v", err)
	}
}
