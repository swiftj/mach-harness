package tracker

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// StandIn is the state file of one of 0.38.1's stand-ins for gh, as the product memories under
// internal/studio/testdata/memories keep it in github.json: the repository, the account signed in, the issues by
// number, and the repository's labels. Two stand-ins wrote it, in slightly different shapes: the product issues one
// (tests/test_mach_product_issues.py FAKE_GH: "me" a login, label events as {"label": name, "login": ...}) and the
// requests one (tests/test_mach_requests.py: "me" an account, GitHub's own event objects). What the stand-ins kept only
// for their own bookkeeping (calls, failures, a clock) is not part of it.
type StandIn struct {
	Repo       string                    `json:"repo"`
	Me         jsontext.Value            `json:"me"` // "login", or {"login": ..., "id": ...}
	SignedIn   *bool                     `json:"signed_in,omitzero"`
	Issues     map[string]map[string]any `json:"issues"`
	Labels     []any                     `json:"labels"` // names, or {"name": ...}
	NextNumber int                       `json:"next_number,omitzero"`
}

// LoadStandIn is a Fake holding what a stand-in state file (github.json) holds.
func LoadStandIn(data []byte) (*Fake, error) {
	var s StandIn
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("reading the stand-in GitHub's state: %w", err)
	}
	f := NewFake(s.Repo, "")
	f.Load(s)
	return f, nil
}

// Load puts the stand-in's issues and labels into the Fake, replacing what it held, and signs in its account (no
// account when the stand-in was signed out). Sub-issues are linked by GitHub's ids, as the stand-in kept them.
func (f *Fake) Load(s StandIn) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s.Repo != "" {
		f.Repo = s.Repo
	}
	f.Login = login(s.Me)
	if s.SignedIn != nil && !*s.SignedIn {
		f.Login = ""
	}
	f.LabelSet = []string{}
	for _, l := range s.Labels {
		if name := nameOf(l); name != "" {
			f.LabelSet = append(f.LabelSet, name)
		}
	}
	f.Issues = map[int]*FakeIssue{}
	byID := map[int64]int{}
	numbers := map[string]int{}
	next := s.NextNumber
	for key, in := range s.Issues {
		n := int(num(in["number"]))
		if n == 0 {
			n, _ = strconv.Atoi(key)
		}
		numbers[key] = n
		author := str(in["author"])
		if a, ok := in["author"].(map[string]any); ok {
			author = str(a["login"])
		}
		i := &FakeIssue{Issue: Issue{Number: n, Title: str(in["title"]), Body: str(in["body"]), State: strings.ToLower(str(in["state"])),
			URL: fmt.Sprintf("https://github.com/%s/issues/%d", f.Repo, n), Labels: []string{}, Author: author,
			UpdatedAt: str(in["updatedAt"])}, ID: int64(num(in["id"])), Pinned: in["pinned"] == true}
		if i.ID == 0 {
			i.ID = int64(100000 + n)
		}
		for _, l := range list(in["labels"]) {
			i.Labels = append(i.Labels, nameOf(l))
		}
		for _, c := range list(in["comments"]) {
			switch c := c.(type) {
			case string: // the requests stand-in kept a comment's text only; its author is the issue's comment_by
				i.Comments = append(i.Comments, Comment{Login: str(in["comment_by"]), Body: c})
			case map[string]any:
				who := str(c["login"])
				if u, ok := c["user"].(map[string]any); ok && who == "" {
					who = str(u["login"])
				}
				i.Comments = append(i.Comments, Comment{Login: who, Body: str(c["body"]), CreatedAt: str(c["created_at"])})
			}
		}
		for _, e := range list(in["events"]) {
			if ev, ok := e.(map[string]any); ok {
				i.Events = append(i.Events, labelEvent(ev))
			}
		}
		f.Issues[n] = i
		byID[i.ID] = n
		next = max(next, n)
	}
	for key, in := range s.Issues {
		parent := f.Issues[numbers[key]]
		for _, id := range list(in["sub_issues"]) {
			if kid, ok := byID[int64(num(id))]; ok && !slices.Contains(parent.Children, kid) {
				parent.Children = append(parent.Children, kid)
				f.Issues[kid].Parent = parent.Number
			}
		}
	}
	f.NextIssue = next + 1
}

// labelEvent is one event in either stand-in's shape: {"event", "label": name, "login", "id", "type", "app", "at"}, or
// GitHub's own {"event", "label": {"name"}, "actor": {"login", "id", "type"}, "performed_via_github_app", "created_at"}.
func labelEvent(e map[string]any) LabelEvent {
	out := LabelEvent{Event: str(e["event"]), Label: nameOf(e["label"]), Login: str(e["login"]), Type: str(e["type"]),
		App: e["app"] == true, At: str(e["at"])}
	if id, ok := e["id"].(float64); ok && out.Login != "" {
		v := int64(id)
		out.ID = &v
	}
	if actor, ok := e["actor"].(map[string]any); ok {
		out.Login, out.Type = str(actor["login"]), str(actor["type"])
		if id, ok := actor["id"].(float64); ok {
			v := int64(id)
			out.ID = &v
		}
	}
	if app, ok := e["performed_via_github_app"]; ok && app != nil {
		out.App = true
	}
	if out.At == "" {
		out.At = str(e["created_at"])
	}
	return out
}

func login(v jsontext.Value) string {
	var name string
	if json.Unmarshal(v, &name) == nil {
		return name
	}
	var account struct {
		Login string `json:"login"`
	}
	_ = json.Unmarshal(v, &account)
	return account.Login
}

func nameOf(v any) string {
	if m, ok := v.(map[string]any); ok {
		return str(m["name"])
	}
	return str(v)
}

func str(v any) string { s, _ := v.(string); return s }

func num(v any) float64 { n, _ := v.(float64); return n }

func list(v any) []any { l, _ := v.([]any); return l }
