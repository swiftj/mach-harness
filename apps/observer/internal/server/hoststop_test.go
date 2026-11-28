package server

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"

	"mach/observer/internal/security"
)

// POST /api/v1/host/stop: refused without the session's CSRF token or this host's Origin, and
// nothing is stopped; with them it answers 202 and ends the observer, once.
func TestHostStopNeedsTheOriginAndTokenThenStops(t *testing.T) {
	var stops atomic.Int32
	h := start(t, config{stopHost: func() { stops.Add(1) }})
	if caps := h.get(t, "/api/v1/session")["capabilities"].(map[string]any); caps["host_stop"] != true {
		t.Fatalf("capabilities: %v", caps)
	}
	for name, edit := range map[string]func(*http.Request){
		"no token":       func(r *http.Request) { r.Header.Del(security.CSRFHeader) },
		"a wrong token":  func(r *http.Request) { r.Header.Set(security.CSRFHeader, "guess") },
		"no origin":      func(r *http.Request) { r.Header.Del("Origin") },
		"another origin": func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") },
		"no cookie":      func(r *http.Request) { r.Header.Del("Cookie") },
	} {
		if resp, env, body := h.write(t, "/api/v1/host/stop", `{}`, edit); resp.StatusCode < 400 || env.OK {
			t.Errorf("%s: %d %s", name, resp.StatusCode, body)
		}
	}
	if resp, _, _ := h.do(t, "GET", "/api/v1/host/stop", nil); resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != "POST" {
		t.Fatalf("GET: %d", resp.StatusCode)
	}
	if resp, _, _ := h.write(t, "/api/v1/host/stop", `{"now": true}`, nil); resp.StatusCode != 400 {
		t.Fatalf("with inputs: %d", resp.StatusCode)
	}
	if n := stops.Load(); n != 0 {
		t.Fatalf("stopped %d times by a refused request", n)
	}
	resp, env, body := h.write(t, "/api/v1/host/stop", `{}`, nil)
	var reply struct {
		Data struct {
			Stopping bool `json:"stopping"`
		} `json:"data"`
	}
	json.Unmarshal(body, &reply)
	if resp.StatusCode != http.StatusAccepted || !env.OK || !reply.Data.Stopping {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if n := stops.Load(); n != 1 {
		t.Fatalf("stopped %d times", n)
	}
}

// Without a way to stop the host the capability is false and the route says so.
func TestHostStopUnavailable(t *testing.T) {
	h := start(t, config{})
	if caps := h.get(t, "/api/v1/session")["capabilities"].(map[string]any); caps["host_stop"] != false {
		t.Fatalf("capabilities: %v", caps)
	}
	if resp, env, _ := h.write(t, "/api/v1/host/stop", `{}`, nil); resp.StatusCode != 503 || env.Error.Kind != KindUnavailable {
		t.Fatalf("%d", resp.StatusCode)
	}
}
