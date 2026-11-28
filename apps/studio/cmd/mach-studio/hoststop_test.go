package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"mach/studio/internal/security"
	"mach/studio/internal/testkit"
)

// The page's stop (POST /api/host/stop, with this host's Origin and the CSRF token) answers 202
// and ends the host by the same path as SIGTERM: run returns without an error.
func TestThePageStopsTheHost(t *testing.T) {
	project := testkit.NewProject(t)
	h := startHost(t, project)
	link := h.link(t)
	base := strings.SplitN(link, "/?", 2)[0]
	resp, err := noRedirects.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == security.CookieName {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	req, _ := http.NewRequest("GET", base+"/api/session", nil)
	req.AddCookie(cookie)
	resp, err = noRedirects.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var session struct {
		Data struct {
			CSRF string `json:"csrf_token"`
		} `json:"data"`
	}
	json.NewDecoder(resp.Body).Decode(&session)
	resp.Body.Close()
	post := func(token string) int {
		req, _ := http.NewRequest("POST", base+"/api/host/stop", strings.NewReader("{}"))
		req.AddCookie(cookie)
		req.Header.Set("Origin", base)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(security.CSRFHeader, token)
		resp, err := noRedirects.Do(req)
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
	case err := <-h.done:
		h.done <- err
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the host did not stop")
	}
}
