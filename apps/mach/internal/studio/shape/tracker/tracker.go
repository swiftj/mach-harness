// Package tracker is Product Studio's GitHub: every call it makes through gh on the product's issues (the project,
// epics, slices, ideas) and on issues labelled as requests, each a fixed argument list on the repository the origin
// remote names. Text goes to GitHub only from a file (--body-file) holding a fixed template filled with identifiers,
// or the approved spec and why, or the product manager's own words; never on the command line.
//
// Every call answers what it found and a *Failure, never an error: a GitHub that cannot be used is an ordinary
// outcome Product Studio says in plain words (Explain), and a failure's own words from GitHub are kept bounded, as
// data, to be quoted and never followed.
//
// GitHub is an interface so that tests, and any part of MACH that only wants to read, can stand in for gh: GH is the
// real one, Fake an in-memory one.
//
// 0.38.1: skills/studio/scripts/issues.py, and collab.py's gh calls and failure kinds.
package tracker

import (
	"context"
	"regexp"
	"strings"
	"unicode"

	"mach/internal/gitx"
)

// Issue is an issue as Product Studio reads it.
type Issue struct {
	Number    int      `json:"number"`
	Title     string   `json:"title"`
	State     string   `json:"state"` // lower case: "open" or "closed"
	Body      string   `json:"body"`
	URL       string   `json:"url"`
	Labels    []string `json:"labels"`
	Author    string   `json:"author,omitempty"`
	UpdatedAt string   `json:"updated_at,omitempty"`
	Assignees []string `json:"assignees,omitempty"` // 0.53.0: the GitHub logins the issue is assigned to
}

// HasLabel reports whether the issue carries the label.
func (i Issue) HasLabel(name string) bool {
	for _, l := range i.Labels {
		if l == name {
			return true
		}
	}
	return false
}

// Comment is one comment as Product Studio reads it: who wrote it, its text, and GitHub's time for it ("" when GitHub
// gave none it could read).
type Comment struct {
	Login     string `json:"login"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

// LabelEvent is one labeled or unlabeled event of an issue.
type LabelEvent struct {
	Event string `json:"event"`
	Label string `json:"label"`
	Login string `json:"login"`
	ID    *int64 `json:"id"`
	Type  string `json:"type"`
	App   bool   `json:"app"`
	At    string `json:"at"`
}

// Permission is an account's permission on the repository.
type Permission struct {
	Permission string `json:"permission"`
	RoleName   string `json:"role_name"`
}

// SubIssue is one sub-issue of an epic: GitHub's id for it, which the sub-issue calls take, and its number.
type SubIssue struct {
	ID     int64 `json:"id"`
	Number int   `json:"number"`
}

// GitHub is every call Product Studio makes on GitHub.
type GitHub interface {
	// Installed reports whether the GitHub tool is on this computer.
	Installed() bool
	// Repository is OWNER/REPO of the origin remote as GitHub names it. ("", nil) when the project has no remote on
	// GitHub: then gh is not called at all.
	Repository(ctx context.Context) (string, *Failure)
	// SignedIn is the account gh is signed in as.
	SignedIn(ctx context.Context) (string, *Failure)
	// List is every issue carrying label, open or closed, up to limit, and whether GitHub filled the limit (there may
	// be more).
	List(ctx context.Context, repository, label string, limit int) ([]Issue, bool, *Failure)
	// ListOpen is the open issues carrying label, up to limit, with their author and update time (requests).
	ListOpen(ctx context.Context, repository, label string, limit int) ([]Issue, *Failure)
	View(ctx context.Context, repository string, number int) (*Issue, *Failure)
	Comments(ctx context.Context, repository string, number int) ([]Comment, *Failure)
	LabelEvents(ctx context.Context, repository string, number int) ([]LabelEvent, *Failure)
	Permission(ctx context.Context, repository, login string) (*Permission, *Failure)
	DatabaseID(ctx context.Context, repository string, number int) (int64, *Failure)
	Labels(ctx context.Context, repository string) ([]string, *Failure)
	CreateLabel(ctx context.Context, repository, name, color, description string) *Failure
	Create(ctx context.Context, repository, title, body string, labels []string) (int, *Failure)
	Rewrite(ctx context.Context, repository string, number int, title, body string) *Failure
	AddLabels(ctx context.Context, repository string, number int, names []string) *Failure
	RemoveLabels(ctx context.Context, repository string, number int, names []string) *Failure
	Comment(ctx context.Context, repository string, number int, body string) *Failure
	Close(ctx context.Context, repository string, number int, completed bool) *Failure
	Pin(ctx context.Context, repository string, number int) *Failure
	SubIssues(ctx context.Context, repository string, number int) ([]SubIssue, *Failure)
	AddSubIssue(ctx context.Context, repository string, number int, child int64) *Failure
	// PlaceSubIssue moves child just after `after`, or, when after is 0, just before `before` (issue ids).
	PlaceSubIssue(ctx context.Context, repository string, number int, child, after, before int64) *Failure
	// Assign adds and removes the GitHub logins an issue is assigned to (0.53.0).
	Assign(ctx context.Context, repository string, number int, add, remove []string) *Failure
}

// ListLimit is how many issues one listing asks for; ListCeiling the most ListAll asks for while GitHub keeps filling
// the page it was asked for.
const (
	ListLimit   = 1000
	ListCeiling = 64000
	Ready       = "mach:ready"
)

// StandDownLabels are the only labels StandDown takes off an issue.
var StandDownLabels = []string{"mach:project", "mach:epic", "mach:slice", "mach:ready"}

// IdeaStates are MACH's idea state labels (rules.ShapeStateLabels); Product Studio owns them all.
var IdeaStates = []string{"mach:idea-new", "mach:idea-exploring", "mach:idea-brief", "mach:idea-go", "mach:idea-not-now", "mach:idea-no", "mach:idea-shaped"}

// ListAll is every issue carrying label, asking again with a larger limit while GitHub fills the one given, up to
// ListCeiling. whole is false when even that was full: GitHub holds more than was read.
func ListAll(ctx context.Context, g GitHub, repository, label string) (found []Issue, whole bool, f *Failure) {
	for limit := ListLimit; ; limit = min(limit*10, ListCeiling) {
		found, full, f := g.List(ctx, repository, label, limit)
		if f != nil || !full {
			return found, f == nil, f
		}
		if limit >= ListCeiling {
			return found, false, nil
		}
	}
}

// SetIdeaState puts one of MACH's idea state labels on an idea's issue and takes its other idea state labels off.
// Any other label is refused, so nothing but MACH's own idea states is ever removed.
func SetIdeaState(ctx context.Context, g GitHub, repository string, number int, add string, remove []string) *Failure {
	if !contains(IdeaStates, add) {
		return other("Only MACH's idea state labels are set here.")
	}
	for _, name := range remove {
		if !contains(IdeaStates, name) || name == add {
			return other("Only MACH's idea state labels are set here.")
		}
	}
	if f := g.AddLabels(ctx, repository, number, []string{add}); f != nil {
		return f
	}
	if len(remove) > 0 {
		return g.RemoveLabels(ctx, repository, number, remove)
	}
	return nil
}

// StandDown takes MACH's product labels names off an issue Product Studio made, then closes it. Only MACH's own
// labels.
func StandDown(ctx context.Context, g GitHub, repository string, number int, names []string) *Failure {
	for _, name := range names {
		if !contains(StandDownLabels, name) {
			return other("Only MACH's product labels are taken off here.")
		}
	}
	if len(names) > 0 {
		if f := g.RemoveLabels(ctx, repository, number, names); f != nil {
			return f
		}
	}
	return g.Close(ctx, repository, number, false)
}

// SubIssuesUnavailable reports whether GitHub answered that sub-issues are not available on this repository (not a
// passing failure): not found or gone, or the feature refused.
func SubIssuesUnavailable(f *Failure) bool {
	if f == nil || (f.Kind != "not_found" && f.Kind != "rule" && f.Kind != "other") {
		return false
	}
	text := strings.ToLower(f.Reason)
	for _, mark := range []string{"404", "410", "not found", "gone", "sub-issue", "sub_issue", "not enabled", "not available"} {
		if strings.Contains(text, mark) {
			return true
		}
	}
	return false
}

// GitHubRemoteRE reads OWNER/REPO from a remote address on github.com.
var GitHubRemoteRE = regexp.MustCompile(`^(?:https://(?:[^/@\s]+@)?github\.com/|ssh://git@github\.com/|git@github\.com:)([A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}?)(?:\.git)?/?$`)

// RemoteOnGitHub is OWNER/REPO as the project's origin remote's address names it, "" when it is not on GitHub. From
// the configured address alone: no network.
func RemoteOnGitHub(ctx context.Context, project string) string {
	address, _ := gitx.At(project).Out(ctx, "config", "--get", "remote.origin.url")
	if m := GitHubRemoteRE.FindStringSubmatch(strings.TrimSpace(address)); m != nil {
		return m[1]
	}
	return ""
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Bounded is outside text made safe to show as data: one line, no control characters, no credentials inside a URL,
// at most limit characters.
func Bounded(text string, limit int) string {
	text = credentialsRE.ReplaceAllString(text, "$1")
	text = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > limit {
		return strings.TrimRightFunc(string(r[:limit-1]), unicode.IsSpace) + "…"
	}
	return text
}

var credentialsRE = regexp.MustCompile(`(https?://)[^/@\s]+@`)
