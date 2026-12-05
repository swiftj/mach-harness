package notify

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The production sender against a TLS server on this machine (loopback only): the body's shape, a status that is not
// accepted, and a redirect, which is refused so the message never goes to another host.
func TestPostWith(t *testing.T) {
	var got map[string]string
	var kind string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &got)
		kind = r.Header.Get("Content-Type")
		switch r.URL.Path {
		case "/fail":
			w.WriteHeader(500)
		case "/move":
			http.Redirect(w, r, "https://elsewhere.example.test/", http.StatusFound)
		}
	}))
	defer srv.Close()
	client := srv.Client()
	client.CheckRedirect = Client().CheckRedirect
	if ok, why := PostWith(client, srv.URL+"/hook", Body(srv.URL, "hi")); !ok || why != "" || got["text"] != "hi" || kind != "application/json" {
		t.Errorf("%v %s %v", ok, why, got)
	}
	if ok, why := PostWith(client, srv.URL+"/fail", Body(srv.URL, "hi")); ok || why != "http-500" {
		t.Errorf("%v %s", ok, why)
	}
	if ok, why := PostWith(client, srv.URL+"/move", Body(srv.URL, "hi")); ok || why != "redirect-refused" {
		t.Errorf("%v %s", ok, why)
	}
	if string(Body("https://ptb.discord.com/api/webhooks/0/X", "hi")) == string(Body("https://notdiscord.com.example.test/x", "hi")) {
		t.Error("a Discord host gets a Discord body")
	}
}
