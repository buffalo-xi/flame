package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestPoolViewUnconfigured: a deployment with no sandbox / browser address is information, not a failure — the page must
// say "not configured" instead of an empty gadget, and it must not attempt a request.
func TestPoolViewUnconfigured(t *testing.T) {
	v := poolView("", "tok", nil)
	if v["configured"] != false {
		t.Errorf("configured = %v, want false", v["configured"])
	}
	if v["reachable"] != false {
		t.Errorf("reachable = %v, want false", v["reachable"])
	}
	if _, ok := v["error"]; ok {
		t.Errorf("an unconfigured pool must carry no error, got %v", v["error"])
	}
}

// TestPoolViewReachable passes the snapshot through untouched and marks the pool reachable: the shape belongs to the
// service that answers (sandboxd reports flat occupancy, sandboxg reports per-backend rows), so normalizing here would
// mean guessing the deployment shape.
func TestPoolViewReachable(t *testing.T) {
	const body = `{"exec_inflight":2,"code_busy":{"lua":1}}`
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	v := poolView(srv.URL, "secret", nil)
	if v["reachable"] != true {
		t.Fatalf("reachable = %v (%v), want true", v["reachable"], v["error"])
	}
	if gotAuth != "Bearer secret" {
		t.Errorf("Authorization = %q, want the configured bearer token", gotAuth)
	}
	raw, ok := v["metrics"].(json.RawMessage)
	if !ok {
		t.Fatalf("metrics = %T, want json.RawMessage", v["metrics"])
	}
	if string(raw) != body {
		t.Errorf("metrics = %s, want the body unchanged (%s)", raw, body)
	}
}

// TestPoolViewUnreachable: a pool that answers or connects badly becomes reachable=false with the reason, never a panic
// or a wholesale failure — the run ledger next to it is still worth showing.
func TestPoolViewUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no healthy backend", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	v := poolView(srv.URL, "", nil)
	if v["reachable"] != false {
		t.Errorf("reachable = %v, want false for a 503", v["reachable"])
	}
	if v["error"] == nil || v["error"] == "" {
		t.Errorf("error = %v, want the failing status as the reason", v["error"])
	}
	if _, ok := v["metrics"]; ok {
		t.Errorf("a failed scrape must not report metrics, got %v", v["metrics"])
	}
}
