package tracker

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestAFailureIsClassifiedByWhatGhSaid(t *testing.T) {
	t.Parallel()
	for said, want := range map[string]string{
		"error connecting to api.github.com":                       "network",
		"HTTP 401: Bad credentials":                                "auth",
		"GraphQL: Resource protected by organization SAML":         "sso",
		"API rate limit exceeded for user":                         "rate_limit",
		"HTTP 502: Bad Gateway":                                    "unavailable",
		"proxyconnect tcp: dial tcp 127.0.0.1:9: connect":          "blocked",
		"HTTP 403: Resource not accessible by integration":         "rule",
		"GraphQL: Could not resolve to an issue with the number 9": "not_found",
		"something else":                                           "other",
	} {
		if got := Classify(1, "", said); got.Kind != want {
			t.Errorf("%q: %s, want %s", said, got.Kind, want)
		}
	}
	if got := Classify(0, "", "error connecting to"); got.Kind != "other" {
		t.Errorf("a call that ended well is never a failure kind: %s", got.Kind)
	}
	if got := Classify(1, "", "remote: https://user:secret@github.com/x denied"); strings.Contains(got.Reason, "secret") {
		t.Errorf("a credential was kept: %q", got.Reason)
	}
}

func TestAFailureIsSaidInPlainWords(t *testing.T) {
	t.Parallel()
	if got := Explain(&Failure{Kind: "network", Reason: "dial tcp", Tries: 3}); got != `GitHub could not be reached (tried 3 times). The GitHub tool (gh) said: "dial tcp".` {
		t.Errorf("%q", got)
	}
	if got := Explain(&Failure{Kind: "moved", Reason: "x"}); got != "The issue has moved to another repository." {
		t.Errorf("%q", got)
	}
	if got := Explain(nil); got != "GitHub did not answer as expected." {
		t.Errorf("%q", got)
	}
	if got := UnusableWords(&Failure{Kind: "auth"}); got != "You are not signed in to GitHub on this computer." {
		t.Errorf("%q", got)
	}
}

func TestOnlyMACHsOwnLabelsAreTakenOff(t *testing.T) {
	t.Parallel()
	g := NewFake("acme/app", "pm")
	n := g.Add("t", "b", "open", "mach:slice", "bug")
	ctx := context.Background()
	if f := StandDown(ctx, g, "acme/app", n, []string{"bug"}); f == nil {
		t.Fatal("a label not MACH's was taken off")
	}
	if f := SetIdeaState(ctx, g, "acme/app", n, "mach:idea-go", []string{"bug"}); f == nil {
		t.Fatal("a label not an idea state was taken off")
	}
	if f := StandDown(ctx, g, "acme/app", n, []string{"mach:slice"}); f != nil || g.Issue(n).State != "closed" || g.Issue(n).HasLabel("mach:slice") {
		t.Fatalf("%v %+v", f, g.Issue(n))
	}
}

func TestListAllAsksAgainWhileGitHubFillsThePage(t *testing.T) {
	t.Parallel()
	g := NewFake("acme/app", "pm")
	for range 3 {
		g.Add("t", "b", "open", "mach:epic")
	}
	found, whole, f := ListAll(context.Background(), g, "acme/app", "mach:epic")
	if f != nil || !whole || len(found) != 3 {
		t.Fatalf("%d %v %v", len(found), whole, f)
	}
}

func TestRetryWaitsFollowTheSetting(t *testing.T) {
	t.Parallel()
	if got := RetryWaits(func(string) string { return "" }); len(got) != 2 || got[0] != 2*time.Second {
		t.Errorf("%v", got)
	}
	if got := RetryWaits(func(string) string { return "0,40" }); len(got) != 2 || got[1] != 30*time.Second {
		t.Errorf("%v", got)
	}
	if got := RetryWaits(func(string) string { return "x" }); len(got) != 2 {
		t.Errorf("%v", got)
	}
}

func TestSubIssuesUnavailable(t *testing.T) {
	t.Parallel()
	if !SubIssuesUnavailable(&Failure{Kind: "not_found", Reason: "Not Found (HTTP 404)"}) || SubIssuesUnavailable(&Failure{Kind: "network", Reason: "404"}) {
		t.Fatal("wrong")
	}
}
