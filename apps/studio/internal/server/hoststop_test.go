package server_test

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"

	"mach/studio/internal/engine"
	"mach/studio/internal/security"
)

// POST /api/host/stop: refused without this host's Origin or the CSRF token, and nothing stops;
// with them it answers 202 and ends the host, once.
func TestHostStopNeedsTheOriginAndTokenThenStops(t *testing.T) {
	var stops atomic.Int32
	h := startStoppable(t, nil, false, func() { stops.Add(1) })
	h.login()
	_, env := h.call("GET", "/api/session", "", nil)
	var session struct {
		Capabilities map[string]any `json:"capabilities"`
	}
	json.Unmarshal(env.Data, &session)
	if session.Capabilities["host_stop"] != true {
		t.Fatalf("%v", session.Capabilities)
	}
	for name, adjust := range map[string]func(*http.Request){
		"no token":       func(r *http.Request) { r.Header.Del(security.CSRFHeader) },
		"a wrong token":  func(r *http.Request) { r.Header.Set(security.CSRFHeader, "guess") },
		"no origin":      func(r *http.Request) { r.Header.Del("Origin") },
		"another origin": func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") },
		"not JSON":       func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
	} {
		if status, env := h.call("POST", "/api/host/stop", "{}", adjust); status < 400 || env.OK {
			t.Errorf("%s: %d", name, status)
		}
	}
	if status, _ := h.call("POST", "/api/host/stop", `{"now":true}`, nil); status != http.StatusBadRequest {
		t.Fatalf("with inputs: %d", status)
	}
	if n := stops.Load(); n != 0 {
		t.Fatalf("stopped %d times by a refused request", n)
	}
	status, env := h.call("POST", "/api/host/stop", "{}", nil)
	var reply struct {
		Stopping bool `json:"stopping"`
	}
	json.Unmarshal(env.Data, &reply)
	if status != http.StatusAccepted || !env.OK || !reply.Stopping {
		t.Fatalf("%d %+v", status, env.Error)
	}
	if n := stops.Load(); n != 1 {
		t.Fatalf("stopped %d times", n)
	}
}

// Without a way to stop the host the capability is false and the route says so.
func TestHostStopUnavailable(t *testing.T) {
	h := start(t)
	h.login()
	status, env := h.call("POST", "/api/host/stop", "{}", nil)
	expect(t, status, env, http.StatusServiceUnavailable, engine.KindUnavailable)
}
