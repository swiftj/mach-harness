package tracker

import (
	"fmt"
	"regexp"
	"strings"
)

// Failure is why a call to GitHub did not succeed. Kind is one of network, auth, sso, rate_limit, unavailable,
// blocked, rule, not_found, moved, other (and not_ours, a reason MACH itself gives). Reason is GitHub's or gh's own
// words, bounded, to be quoted as data and never interpreted; Link the address GitHub printed for single sign-on.
type Failure struct {
	Kind     string `json:"kind"`
	Reason   string `json:"reason"`
	Link     string `json:"link"`
	Tries    int    `json:"tries,omitzero"` // a read tried more than once
	NotFound bool   `json:"not_found,omitzero"`
}

func (f *Failure) Error() string { return Explain(f) }

func other(reason string) *Failure { return &Failure{Kind: "other", Reason: reason} }

// NoGH is the failure of any call when gh is not installed.
func NoGH() *Failure {
	return &Failure{Kind: "other", Reason: "The GitHub tool (gh) is not installed on this machine."}
}

// Moved is the failure of a call on an issue that has moved to another repository.
func Moved() *Failure {
	return &Failure{Kind: "moved", Reason: "The issue has moved to another repository."}
}

// NotOurs is a failure MACH gives itself: the reason is said as it is.
func NotOurs(reason string) *Failure { return &Failure{Kind: "not_ours", Reason: reason} }

// PassingKinds pass by themselves. In a workspace that already saves to GitHub they are refused, to be tried again;
// every other failure sends the hand-off to the ready folder.
var PassingKinds = []string{"network", "unavailable", "rate_limit"}

// Passing reports whether f passes by itself.
func (f *Failure) Passing() bool { return f != nil && contains(PassingKinds, f.Kind) }

// retriedKinds are the read failures tried again before they are reported.
var retriedKinds = []string{"network", "unavailable"}

// failureKinds are checked in this order; the first that matches decides. Lower-case substrings of Git's or gh's
// output. GitHub's limits and outages, and this computer stopping the tool, are matched before the kinds whose words
// they also contain; "could not resolve to" (a thing that does not exist) after every network phrase.
var failureKinds = []struct {
	kind  string
	marks []string
}{
	{"sso", []string{"saml", "single sign-on", "single-sign-on", "/sso", "sso authorization", "sso enforcement"}},
	{"auth", []string{"authentication failed", "invalid username or password", "bad credentials", "http 401", "401 unauthorized",
		"could not read username", "could not read password", "terminal prompts disabled", "gh auth login",
		"not logged in", "authentication required", "token is expired", "token has expired", "permission denied (publickey)"}},
	{"rate_limit", []string{"rate limit", "http 429", "429 too many requests", "submitted too quickly", "abuse detection", "retry-after"}},
	{"unavailable", []string{"http 500", "http 502", "http 503", "http 504", "bad gateway", "service unavailable", "gateway timeout"}},
	{"blocked", []string{"operation not permitted", "proxyconnect", "proxy authentication required", "http 407"}},
	{"rule", []string{"[remote rejected]", "gh006", "gh013", "protected branch", "hook declined", "push declined", "rule violation",
		"permission to ", "http 403", "403 forbidden", "returned error: 403", "resource not accessible", "must have push access",
		"not permitted", "pre-receive"}},
	{"network", []string{"could not resolve host", "could not resolve proxy", "failed to connect", "connection refused", "connection timed out",
		"timed out", "network is unreachable", "no route to host", "connection reset", "deadline exceeded", "dial tcp", "no such host",
		"error connecting to", "proxy connect", "unable to access", "does not appear to be a git repository",
		"could not read from remote repository", "ssl certificate", "ssl connect"}},
	{"not_found", []string{"could not resolve to", "http 404", "not found (http", "404 not found"}},
}

var ssoLinkRE = regexp.MustCompile(`(?i)https://[^\s'"<>]*(?:sso|single-sign-on)[^\s'"<>]*`)

// Classify is why a gh call that ended with code failed, from what it printed.
func Classify(code int, stdout, stderr string) *Failure {
	raw := stderr
	if stderr == "" && code != 0 {
		raw = stdout
	}
	var lines, said, rest []string
	for _, line := range strings.Split(raw, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	for _, line := range lines {
		low := strings.ToLower(line)
		switch {
		case strings.HasPrefix(low, "remote:"):
			if s := strings.TrimSpace(line[len("remote:"):]); s != "" {
				said = append(said, s)
			}
		case strings.HasPrefix(low, "to "), strings.HasPrefix(low, "hint:"):
		default:
			rest = append(rest, line)
		}
	}
	var chosen []string
	if len(said) > 0 {
		chosen = said
		for _, line := range rest {
			if strings.Contains(line, "[remote rejected]") || strings.Contains(line, "[rejected]") {
				chosen = append(chosen, line)
			}
		}
	} else {
		for _, line := range rest {
			if !strings.HasPrefix(strings.ToLower(line), "error: failed to push some refs") {
				chosen = append(chosen, line)
			}
		}
		if len(chosen) == 0 {
			chosen = rest
		}
	}
	text := strings.ToLower(raw)
	kind := "other"
	if code != 0 {
	found:
		for _, k := range failureKinds {
			for _, mark := range k.marks {
				if strings.Contains(text, mark) {
					kind = k.kind
					break found
				}
			}
		}
	}
	reason := Bounded(strings.Join(chosen, " "), 300)
	if reason == "" {
		reason = "no reason given"
	}
	f := &Failure{Kind: kind, Reason: reason}
	if kind == "sso" {
		if link := ssoLinkRE.FindString(raw); link != "" {
			f.Link = Bounded(strings.TrimRight(link, ".,)"), 200)
		}
	}
	return f
}

// Explain is a GitHub failure in plain words; GitHub's own words are quoted as data.
func Explain(f *Failure) string {
	if f == nil {
		return "GitHub did not answer as expected." // nothing failed that MACH can name: never said as a network failure
	}
	if f.Kind == "not_ours" {
		return f.Reason
	}
	words := map[string]string{
		"network":     "GitHub could not be reached.",
		"auth":        "GitHub did not accept your sign-in on this computer.",
		"sso":         "Your organisation requires your GitHub sign-in to be authorised for single sign-on.",
		"rule":        "GitHub refused this for your account.",
		"rate_limit":  "GitHub is limiting how often this account may ask just now. It lifts by itself, usually within the hour.",
		"unavailable": "GitHub is not answering properly just now.",
		"blocked":     "Something on this computer stopped the GitHub tool from reaching GitHub: a proxy, or a sandbox the session runs in.",
		"not_found":   "GitHub could not find it.",
		"moved":       "The issue has moved to another repository.",
	}[f.Kind]
	if words == "" {
		words = "GitHub did not answer as expected."
	}
	if f.Kind == "network" {
		// Said as it happened: how often it was tried, and the tool's own words, so a person can tell a passing
		// failure from a setting on this computer that stops the tool reaching GitHub.
		tried := ""
		if f.Tries >= 2 && f.Tries <= 99 {
			tried = fmt.Sprintf(" (tried %d times)", f.Tries)
		}
		said := ""
		if f.Reason != "" && f.Reason != "no reason given" {
			said = fmt.Sprintf(" The GitHub tool (gh) said: %q.", Bounded(f.Reason, 200))
		}
		return "GitHub could not be reached" + tried + "." + said
	}
	if f.Reason != "" && f.Kind != "moved" {
		return fmt.Sprintf("%s GitHub said: %q.", words, Bounded(f.Reason, 200))
	}
	return words
}

// UnusableWords is why the ready folder is used although the GitHub tool is installed: one sentence, with GitHub's
// own words as data. It also stands inside a refusal ("GitHub cannot be used from here: ..."), so it says only what
// GitHub did.
func UnusableWords(f *Failure) string {
	if f == nil {
		return "GitHub refused the calls Product Studio needs on this computer."
	}
	if f.Kind == "auth" {
		return "You are not signed in to GitHub on this computer."
	}
	quoted := ""
	if said := Bounded(f.Reason, 200); said != "" && said != "no reason given" {
		quoted = fmt.Sprintf(" (it said: %q)", said)
	}
	switch {
	case f.Kind == "blocked":
		return "Something on this computer stopped the GitHub tool from reaching GitHub" + quoted + "."
	case f.Passing():
		return "GitHub could not be reached from this computer" + quoted + "."
	}
	return "GitHub refused the calls Product Studio needs on this computer" + quoted + "."
}
