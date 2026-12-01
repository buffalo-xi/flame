package executors

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"flame/nexus/service/flow/core"
)

// The transport must dial exactly like every other process on the host: a private net.Resolver with its own nameserver
// list turned a working 8ms lookup into a guaranteed "i/o timeout" on a machine whose first nameserver was unreachable,
// while curl reached the same host fine. Dialer.Timeout covers resolution, so the bound survives without it.
func TestHTTPDialerLeavesResolutionToThePlatform(t *testing.T) {
	d := httpDialer()
	if d.Resolver != nil {
		t.Error("the dialer must not install its own resolver: it keeps a private nameserver list and fails where the platform resolver falls back")
	}
	if d.Timeout != 5*time.Second {
		t.Errorf("Timeout = %s, want 5s (the bound includes name resolution)", d.Timeout)
	}
	if tr := httpTransport(); tr.DialContext == nil {
		t.Error("the transport must keep a bounded dialer")
	}
}

// A lookup that dies while resolving must say so. It also satisfies DeadlineExceeded on some Go versions, and reporting
// "request timed out after 30s" for a 5s failed resolution sends the reader to the wrong layer.
func TestHTTPRequestErrorNamesResolutionFirst(t *testing.T) {
	nr := &flow.NodeResult{}
	err := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{
		Err: "i/o timeout", Name: "example.com", IsTimeout: true,
	}}
	httpRequestError(nr, err, 30)
	if nr.ErrCode != flow.ErrCodeTimeout {
		t.Errorf("code = %q, want %q", nr.ErrCode, flow.ErrCodeTimeout)
	}
	if !strings.Contains(nr.ErrMsg, "name resolution timed out for example.com") {
		t.Errorf("msg = %q, want the resolution named instead of the node timeout", nr.ErrMsg)
	}

	// A name that simply does not exist stays "connection": retrying it is pointless.
	nr = &flow.NodeResult{}
	httpRequestError(nr, &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "nope.invalid"}}, 30)
	if nr.ErrCode != flow.ErrCodeConnection || !strings.Contains(nr.ErrMsg, "host not found") {
		t.Errorf("code=%q msg=%q, want connection + host not found", nr.ErrCode, nr.ErrMsg)
	}
}

// The http node against a real server: the fixed outputs the doc promises (mode / status / headers / body) must be
// written, and the request must carry what the config said.
func TestHTTPExecutorWritesFixedOutputs(t *testing.T) {
	var gotPath, gotQuery, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotMethod = r.URL.Path, r.URL.RawQuery, r.Method
		w.Header().Set("X-Server", "yes")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	node := newExecNode("2", "http", map[string]any{
		"http": map[string]any{
			"url":    srv.URL + "/v1",
			"method": "POST",
			"params": []any{map[string]any{"key": "q", "value": "1"}},
		},
	})
	ctx := newExecContext()
	nr := newExecResult(node, ctx)
	if err := (&HttpExecutor{}).Execute(node, ctx, "1", nr); err != nil {
		t.Fatalf("Execute = %v (code %q)", err, nr.ErrCode)
	}

	if gotPath != "/v1" || gotQuery != "q=1" || gotMethod != http.MethodPost {
		t.Errorf("server saw %s %s?%s, want POST /v1?q=1", gotMethod, gotPath, gotQuery)
	}
	if got := nr.OutputVars["body"]; got != `{"ok":true}` {
		t.Errorf("body = %v, want the response body", got)
	}
	// The declared type is number, so the value comes back as json.Number rather than float64; a template renders it as
	// 200 either way, which is what the doc promises.
	if got := fmt.Sprint(nr.OutputVars["status"]); got != "200" {
		t.Errorf("status = %v, want 200", nr.OutputVars["status"])
	}
	if got, _ := nr.OutputVars["mode"].(string); got != "complete" {
		t.Errorf("mode = %q, want complete (no SSE content type)", got)
	}
	headers, _ := nr.OutputVars["headers"].(string)
	if !strings.Contains(headers, "X-Server") {
		t.Errorf("headers = %q, want the response headers serialised", headers)
	}
}

// An unknown response_mode is read after the request has been sent: the side effect happens, then the node fails with a
// config error. That ordering is what the static rule warns about, so it is asserted here.
func TestHTTPExecutorUnknownResponseModeFailsAfterSending(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	node := newExecNode("2", "http", map[string]any{
		"http": map[string]any{"url": srv.URL, "response_mode": "chunked"},
	})
	ctx := newExecContext()
	nr := newExecResult(node, ctx)
	if err := (&HttpExecutor{}).Execute(node, ctx, "1", nr); err == nil {
		t.Fatal("Execute must fail on an unknown response_mode")
	}
	if nr.ErrCode != flow.ErrCodeConfig {
		t.Errorf("ErrCode = %q, want config", nr.ErrCode)
	}
	if !strings.Contains(nr.ErrMsg, "unsupported response_mode") {
		t.Errorf("ErrMsg = %q, want it to name the mode", nr.ErrMsg)
	}
	if hits != 1 {
		t.Errorf("server hits = %d, want 1: the request is sent before the mode is read", hits)
	}
}

// A text/event-stream response is collected into sse_events without a handler, and the mode is detected rather than forced.
// body stays empty in this mode, which http.md states explicitly.
func TestHTTPExecutorSSEStreamCollectsEvents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprint(w, "event: token\ndata: one\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = fmt.Fprint(w, "data: two\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	node := newExecNode("2", "http", map[string]any{
		"http": map[string]any{"url": srv.URL},
	})
	ctx := newExecContext()
	nr := newExecResult(node, ctx)
	if err := (&HttpExecutor{}).Execute(node, ctx, "1", nr); err != nil {
		t.Fatalf("Execute = %v (code %q)", err, nr.ErrCode)
	}

	if got, _ := nr.OutputVars["mode"].(string); got != "sse_stream" {
		t.Errorf("mode = %q, want sse_stream from the content type", got)
	}
	raw, err := json.Marshal(nr.OutputVars["sse_events"])
	if err != nil {
		t.Fatalf("sse_events is not serialisable: %v", err)
	}
	if got := strings.Count(string(raw), `"data"`); got != 2 {
		t.Errorf("sse_events = %s, want two events", raw)
	}
	for _, want := range []string{"one", "two"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("sse_events = %s, want it to carry %q", raw, want)
		}
	}
	if got := fmt.Sprint(nr.OutputVars["stream_finished"]); got != "true" {
		t.Errorf("stream_finished = %v, want true", nr.OutputVars["stream_finished"])
	}
	if got := nr.OutputVars["body"]; got != nil && fmt.Sprint(got) != "" {
		t.Errorf("body = %q, want empty in sse mode", got)
	}
}

// Forcing sse_stream on a response without any data frame is a config error, not an empty success.
func TestHTTPExecutorForcedSSEWithoutEventsFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	node := newExecNode("2", "http", map[string]any{
		"http": map[string]any{"url": srv.URL, "response_mode": "sse_stream"},
	})
	ctx := newExecContext()
	nr := newExecResult(node, ctx)
	if err := (&HttpExecutor{}).Execute(node, ctx, "1", nr); err == nil {
		t.Fatal("Execute must fail when sse_stream is forced but no event arrived")
	}
	if nr.ErrCode != flow.ErrCodeConfig {
		t.Errorf("ErrCode = %q, want config", nr.ErrCode)
	}
	if !strings.Contains(nr.ErrMsg, "no SSE data frame") {
		t.Errorf("ErrMsg = %q, want it to explain the missing frame", nr.ErrMsg)
	}
}

// A 4xx is a node failure carrying a code on_error can match, and the fixed variables are still written, so an on_error
// handler can read what the server said. Before this every status was a success and only a branch on `status` could react.
func TestHTTPExecutorFailsOnErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"no such record"}`))
	}))
	defer srv.Close()

	node := newExecNode("2", "http", map[string]any{"http": map[string]any{"url": srv.URL}})
	ctx := newExecContext()
	nr := newExecResult(node, ctx)
	if err := (&HttpExecutor{}).Execute(node, ctx, "1", nr); err == nil {
		t.Fatal("Execute must fail on a 404")
	}
	if nr.Status != flow.StatusFailed {
		t.Errorf("status = %q, want failed", nr.Status)
	}
	if nr.ErrCode != flow.ErrCodeNotFound {
		t.Errorf("ErrCode = %q, want not_found", nr.ErrCode)
	}
	if !strings.Contains(nr.ErrMsg, "HTTP 404") || !strings.Contains(nr.ErrMsg, "no such record") {
		t.Errorf("ErrMsg = %q, want the status and an excerpt of the body", nr.ErrMsg)
	}
	if got := fmt.Sprint(nr.OutputVars["status"]); got != "404" {
		t.Errorf("status output = %v, want 404 (written before the failure)", nr.OutputVars["status"])
	}
}

// A 5xx maps to connection rather than the opaque "other": on_error can still act on it, and the message carries the code.
func TestHTTPExecutorServerErrorIsConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("upstream down"))
	}))
	defer srv.Close()

	node := newExecNode("2", "http", map[string]any{"http": map[string]any{"url": srv.URL}})
	ctx := newExecContext()
	nr := newExecResult(node, ctx)
	if err := (&HttpExecutor{}).Execute(node, ctx, "1", nr); err == nil {
		t.Fatal("Execute must fail on a 502")
	}
	if nr.ErrCode != flow.ErrCodeConnection {
		t.Errorf("ErrCode = %q, want connection", nr.ErrCode)
	}
}

// The three transport failures used to be one code ("connection"): a node timeout, a name that does not resolve, and a
// real network failure. retry.codes could never name the timeout, so it could never match.
func TestHTTPRequestErrorClassifiesTransportFailures(t *testing.T) {
	node := newExecNode("2", "http", map[string]any{"http": map[string]any{"url": "http://example.com"}})
	ctx := newExecContext()

	cases := []struct {
		name string
		err  error
		code string
		want string
	}{
		{"timeout", &url.Error{Op: "Get", URL: "http://x", Err: context.DeadlineExceeded}, flow.ErrCodeTimeout, "timed out"},
		{"dns", &url.Error{Op: "Get", URL: "http://x", Err: &net.DNSError{Name: "nope.invalid", Err: "no such host"}}, flow.ErrCodeConnection, "host not found: nope.invalid"},
	}
	for _, tc := range cases {
		nr := newExecResult(node, ctx)
		if err := httpRequestError(nr, tc.err, 10); err == nil {
			t.Fatalf("%s: want an error", tc.name)
		}
		if nr.ErrCode != tc.code {
			t.Errorf("%s: ErrCode = %q, want %q", tc.name, nr.ErrCode, tc.code)
		}
		if !strings.Contains(nr.ErrMsg, tc.want) {
			t.Errorf("%s: ErrMsg = %q, want it to contain %q", tc.name, nr.ErrMsg, tc.want)
		}
	}
}

// The node-level timeout is the node's own child deadline, not a cancelled run, so it reports timeout and stays inside
// on_error (a cancelled run bypasses it).
func TestHTTPExecutorNodeTimeoutReportsTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1200 * time.Millisecond)
	}))
	defer srv.Close()

	node := newExecNode("2", "http", map[string]any{"http": map[string]any{
		"url":     srv.URL,
		"timeout": map[string]any{"enabled": true, "seconds": 1},
	}})
	ctx := newExecContext()
	nr := newExecResult(node, ctx)
	if err := (&HttpExecutor{}).Execute(node, ctx, "1", nr); err == nil {
		t.Fatal("Execute must fail on a node-level timeout")
	}
	if nr.ErrCode != flow.ErrCodeTimeout {
		t.Errorf("ErrCode = %q, want timeout (it was connection before)", nr.ErrCode)
	}
	if !strings.Contains(nr.ErrMsg, "timed out after 1s") {
		t.Errorf("ErrMsg = %q, want it to name the configured deadline", nr.ErrMsg)
	}
}

// Forcing sse_stream must not turn an error response into "no SSE data frame": the body is read as a body, and the status
// decides the failure. Otherwise the real cause (500) is replaced by an unrelated config error.
func TestHTTPExecutorErrorStatusWithForcedSSEReadsBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	}))
	defer srv.Close()

	node := newExecNode("2", "http", map[string]any{"http": map[string]any{
		"url": srv.URL, "response_mode": "sse_stream",
	}})
	ctx := newExecContext()
	nr := newExecResult(node, ctx)
	if err := (&HttpExecutor{}).Execute(node, ctx, "1", nr); err == nil {
		t.Fatal("Execute must fail on a 500")
	}
	if nr.ErrCode != flow.ErrCodeConnection {
		t.Errorf("ErrCode = %q, want connection for a 5xx", nr.ErrCode)
	}
	if !strings.Contains(nr.ErrMsg, "HTTP 500") {
		t.Errorf("ErrMsg = %q, want the status rather than a missing-frame complaint", nr.ErrMsg)
	}
}

// A missing url is a config error and nothing is sent.
func TestHTTPExecutorMissingURLSendsNothing(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
	}))
	defer srv.Close()

	node := newExecNode("2", "http", map[string]any{
		"http": map[string]any{"method": "GET"},
	})
	ctx := newExecContext()
	nr := newExecResult(node, ctx)
	if err := (&HttpExecutor{}).Execute(node, ctx, "1", nr); err == nil {
		t.Fatal("Execute must fail without a url")
	}
	if nr.ErrCode != flow.ErrCodeConfig {
		t.Errorf("ErrCode = %q, want config", nr.ErrCode)
	}
	if !strings.Contains(nr.ErrMsg, "url is required") {
		t.Errorf("ErrMsg = %q, want it to name the missing url", nr.ErrMsg)
	}
	if hits != 0 {
		t.Errorf("server hits = %d, want 0", hits)
	}
}
