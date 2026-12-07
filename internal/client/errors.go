// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// APIError is a refusal of the API: its Problem JSON (RFC 9457) and the request it answered.
type APIError struct {
	Method string
	Path   string
	Status int
	Type   string // urn:tulpar:problem:<code>
	Code   string // the code: not-found, precondition-failed, exists, conflict, licence …
	Title  string
	Detail string
	Extra  map[string]any // what the problem says besides (a bulk's results, a quota's reasons)
}

func (e *APIError) Error() string {
	text := e.Title
	if e.Detail != "" {
		text = strings.TrimSpace(e.Title + ": " + e.Detail)
	}
	if text == "" {
		text = http.StatusText(e.Status)
	}
	return fmt.Sprintf("tulpar API %s %s: %d %s", e.Method, e.Path, e.Status, text)
}

// retryable: the API asks to come back (load, its service restarting, the same key still running).
func (e *APIError) retryable() bool {
	if e.Code == "too-many-attempts" || e.Code == "too-many-streams" {
		return false // a lockout of the sign-in (a wrong secret) or a limit of streams: waiting does not help
	}
	return e.Status == http.StatusTooManyRequests || e.Status == http.StatusServiceUnavailable ||
		e.Code == "idempotency-in-progress" || e.busy()
}

// busy is another platform job of the site (one at a time; Tulpar 1.34): its change is taken after it.
func (e *APIError) busy() bool {
	return e.Status == http.StatusConflict && e.Code == "busy"
}

// rate is the application's own pace (its changes or reads a minute, its tasks at once): waited out as the API says.
func (e *APIError) rate() bool {
	return e.Status == http.StatusTooManyRequests && (e.Code == "rate-limited" || e.Code == "too-many-tasks")
}

func problemOf(method, path string, resp *http.Response, data []byte) *APIError {
	e := &APIError{Method: method, Path: path, Status: resp.StatusCode}
	var raw map[string]any
	if json.Unmarshal(data, &raw) == nil {
		e.Type, _ = raw["type"].(string)
		e.Title, _ = raw["title"].(string)
		e.Detail, _ = raw["detail"].(string)
		e.Code = e.Type[strings.LastIndex(e.Type, ":")+1:]
		for _, k := range []string{"type", "title", "status", "detail"} {
			delete(raw, k)
		}
		if len(raw) > 0 {
			e.Extra = raw
		}
	} else {
		e.Detail = strings.TrimSpace(string(data))
		if len(e.Detail) > 500 {
			e.Detail = e.Detail[:500] + "…"
		}
	}
	return e
}

// StatusOf is the status of an *APIError in err (0 — none).
func StatusOf(err error) int {
	var e *APIError
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

// IsNotFound: the object is not there (or out of the application's reach — the API says 404 for both).
func IsNotFound(err error) bool { return StatusOf(err) == http.StatusNotFound }

// IsStale: the object changed after it was read (If-Match refused).
func IsStale(err error) bool { return StatusOf(err) == http.StatusPreconditionFailed }

// CodeOf is the problem's code in err ("" — none).
func CodeOf(err error) string {
	var e *APIError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}
