package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The page's stop (POST /api/v1/host/stop, with this host's Origin and the session's CSRF token)
// answers 202 and ends the observer by the same path as SIGTERM: run returns, the lock is let go.
func TestTheFloorStopsTheObserver(t *testing.T) {
	root := fixture(t)
	r := launch(t, root)
	defer r.cancel()
	var session struct {
		Data struct {
			CSRF         string         `json:"csrf_token"`
			Capabilities map[string]any `json:"capabilities"`
		} `json:"data"`
	}
	json.Unmarshal(r.get(t, "/api/v1/session"), &session)
	if session.Data.Capabilities["host_stop"] != true {
		t.Fatalf("%v", session.Data.Capabilities)
	}
	post := func(token string) int {
		req, _ := http.NewRequest("POST", r.base+"/api/v1/host/stop", strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", r.base)
		req.Header.Set("X-MACH-CSRF", token)
		resp, err := r.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post("guess"); code != http.StatusForbidden {
		t.Fatalf("a wrong token: %d", code)
	}
	if code := post(session.Data.CSRF); code != http.StatusAccepted {
		t.Fatalf("%d", code)
	}
	select {
	case err := <-r.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the observer did not stop")
	}
	again := launch(t, root) // the lock was let go
	again.stop(t)
}
