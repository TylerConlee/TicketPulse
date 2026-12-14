package integrations

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// RecordingTransport wraps base (http.DefaultTransport if nil) so every
// request records a success or failure for integration id in reg.
//
// Only problems with the connection itself count as failures: network
// errors, 401/403 (credentials or permissions), 429 (rate limited) and 5xx.
// A 404 for a deleted ticket, say, is a normal answer.
func RecordingTransport(reg *Registry, id string, base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &recordingTransport{reg: reg, id: id, base: base}
}

type recordingTransport struct {
	reg  *Registry
	id   string
	base http.RoundTripper
}

func (t *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		t.reg.RecordCall(t.id, fmt.Errorf("%s %s: %w", req.Method, req.URL.Path, err))
		return resp, err
	}
	t.reg.RecordCall(t.id, httpStatusError(req, resp))
	return resp, nil
}

func httpStatusError(req *http.Request, resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden,
		resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode >= 500:
		return fmt.Errorf("%s %s returned %s", req.Method, req.URL.Path, resp.Status)
	}
	return nil
}

// SlackRecordingTransport is RecordingTransport for Slack's Web API, which
// reports most errors as HTTP 200 with {"ok":false,"error":"..."}. It reads
// the start of each JSON response as the client consumes it and counts
// connection-level errors (bad or revoked tokens, missing scopes, rate
// limits) as failures. Errors about the request itself, such as
// users_not_found for someone without a Slack account, are normal answers.
func SlackRecordingTransport(reg *Registry, id string, base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &slackTransport{reg: reg, id: id, base: base}
}

type slackTransport struct {
	reg  *Registry
	id   string
	base http.RoundTripper
}

// slackConnectionErrors are Slack API errors that mean the integration itself
// is broken, not the particular request.
var slackConnectionErrors = map[string]bool{
	"invalid_auth": true, "not_authed": true, "token_revoked": true, "token_expired": true,
	"account_inactive": true, "missing_scope": true, "no_permission": true,
	"ratelimited": true, "team_access_not_granted": true, "invalid_app_token": true,
	"not_allowed_token_type": true, "fatal_error": true, "internal_error": true,
	"service_unavailable": true, "request_timeout": true,
}

func (t *slackTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		t.reg.RecordCall(t.id, fmt.Errorf("%s: %w", slackMethod(req), err))
		return resp, err
	}
	if statusErr := httpStatusError(req, resp); statusErr != nil {
		t.reg.RecordCall(t.id, fmt.Errorf("%s returned %s", slackMethod(req), resp.Status))
		return resp, nil
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "json") || resp.Body == nil {
		t.reg.RecordCall(t.id, nil)
		return resp, nil
	}
	resp.Body = &slackBodyWatcher{ReadCloser: resp.Body, done: func(head []byte) {
		t.reg.RecordCall(t.id, slackBodyError(slackMethod(req), head))
	}}
	return resp, nil
}

func slackMethod(req *http.Request) string {
	if i := strings.LastIndex(req.URL.Path, "/"); i >= 0 {
		return req.URL.Path[i+1:]
	}
	return req.URL.Path
}

// slackBodyError inspects the start of a Slack response.
func slackBodyError(method string, head []byte) error {
	// "ok" and "error" are the first keys of every Slack Web API response.
	if !bytes.Contains(head, []byte(`"ok":false`)) && !bytes.Contains(head, []byte(`"ok": false`)) {
		return nil
	}
	var r struct {
		Error string `json:"error"`
	}
	dec := json.NewDecoder(bytes.NewReader(head))
	_ = dec.Decode(&r) // may fail on a truncated head; fall back to a scan
	code := r.Error
	if code == "" {
		if i := bytes.Index(head, []byte(`"error":"`)); i >= 0 {
			rest := head[i+len(`"error":"`):]
			if j := bytes.IndexByte(rest, '"'); j >= 0 {
				code = string(rest[:j])
			}
		}
	}
	if slackConnectionErrors[code] {
		return fmt.Errorf("%s: %s", method, code)
	}
	return nil
}

const slackHeadSize = 512

// slackBodyWatcher keeps the first bytes of the body and reports them once,
// when the body has been read to the end or closed.
type slackBodyWatcher struct {
	io.ReadCloser
	head []byte
	once sync.Once
	done func(head []byte)
}

func (w *slackBodyWatcher) Read(p []byte) (int, error) {
	n, err := w.ReadCloser.Read(p)
	if room := slackHeadSize - len(w.head); room > 0 && n > 0 {
		w.head = append(w.head, p[:min(n, room)]...)
	}
	if err == io.EOF {
		w.report()
	}
	return n, err
}

func (w *slackBodyWatcher) Close() error {
	w.report()
	return w.ReadCloser.Close()
}

func (w *slackBodyWatcher) report() {
	w.once.Do(func() { w.done(w.head) })
}
