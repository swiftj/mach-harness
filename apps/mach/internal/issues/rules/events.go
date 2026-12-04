package rules

import (
	"sort"
	"strings"
)

// LabelEvent is one labeled or unlabeled event as the events call returns it, kept to known fields with known types.
type LabelEvent struct {
	Event string `json:"event"` // "labeled" or "unlabeled"
	Label string `json:"label"`
	Login string `json:"login"`
	ID    *int64 `json:"id"` // nil when GitHub gave none (the account is gone)
	Type  string `json:"type"`
	App   bool   `json:"app"` // anything but an explicit false reads as an app
	At    string `json:"at"`
}

// LabelEvents reads the label events of an events call (through the ticket station's jq).
func LabelEvents(raw []Raw) []LabelEvent {
	var found []LabelEvent
	for _, item := range raw {
		kind := item.S("event")
		if kind != "labeled" && kind != "unlabeled" {
			continue
		}
		e := LabelEvent{Event: kind, Label: item.S("label"), Login: item.S("login"), Type: item.S("type"), At: item.S("at")}
		if id, ok := item.Int("id"); ok {
			e.ID = &id
		}
		app, ok := item.Bool("app")
		e.App = !ok || app
		found = append(found, e)
	}
	return found
}

// inTimeOrder is events by time; events at the same moment keep the order they were listed in.
func inTimeOrder(events []LabelEvent) []LabelEvent {
	ordered := append([]LabelEvent(nil), events...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].At < ordered[j].At })
	return ordered
}

// DecidingEvent is the last labeled event for label with no later unlabeled event for it, or nil.
func DecidingEvent(events []LabelEvent, label string) *LabelEvent {
	var decided *LabelEvent
	for _, e := range inTimeOrder(events) {
		if e.Label != label {
			continue
		}
		if e.Event == "labeled" {
			e := e
			decided = &e
		} else {
			decided = nil
		}
	}
	return decided
}

// ActorProblem is why the deciding event cannot count before any permission is asked: "no_history", "gone",
// "automated", "unconfirmed"; "" when it may count.
func ActorProblem(e *LabelEvent) string {
	switch {
	case e == nil:
		return "no_history"
	case e.Login == "" || strings.EqualFold(e.Login, Ghost) || e.ID == nil:
		return "gone"
	case e.App || e.Type != "User" || strings.HasSuffix(e.Login, "[bot]"):
		return "automated"
	case !IsLogin(e.Login):
		return "unconfirmed"
	}
	return ""
}

// Permission is the collaborator permission call's answer.
type Permission struct {
	Permission string `json:"permission"`
	RoleName   string `json:"role_name"`
}

// PermissionCounts reports whether the answer gives write access (admin or write).
func PermissionCounts(p *Permission) bool {
	return p != nil && contains(WritePermissions, p.Permission)
}

// RoleCounts reports whether the answer gives the triage, write, maintain or admin role. A custom role counts when
// its base permission is write or admin (GitHub reports it under permission).
func RoleCounts(p *Permission) bool {
	return p != nil && (contains(RolesThatCount, p.RoleName) || contains(WritePermissions, p.Permission))
}

// Failure is why GitHub could not be read: the kind of failure and a plain reason. GitHub's own words are never kept.
type Failure struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

// KindOf is the failure's kind, "other" for none given.
func (f *Failure) KindOf() string {
	if f == nil || f.Kind == "" {
		return "other"
	}
	return f.Kind
}

// NotAccepted says why a request does not count, by the problem's name.
var NotAccepted = map[string]string{
	"unconfirmed": "Not accepted: could not confirm who labelled it.",
	"no_history":  "Not accepted: could not confirm who labelled it; the label's history could not be found.",
	"gone":        "Not accepted: could not confirm who labelled it; the account that labelled it no longer exists.",
	"automated":   "Not accepted: labelled by an automated account, not a person.",
	"no_write":    "Not accepted: labelled by an account without write access.",
}

// EventRef names the event a decision rests on.
type EventRef struct {
	Login string `json:"login"`
	ID    *int64 `json:"id"`
	At    string `json:"at"`
}

// RequestDecision is whether a request counts.
type RequestDecision struct {
	State      string    `json:"state"` // "accepted" or "not_accepted"
	Reason     string    `json:"reason"`
	LabelledBy string    `json:"labelled_by"`
	Event      *EventRef `json:"event"`
}

// Acceptance is whether a request counts. perm is the permission call's answer, or nil when it was not made or
// failed (failure then says why). Never accepted unless established.
func Acceptance(event *LabelEvent, perm *Permission, failure *Failure) RequestDecision {
	problem := ActorProblem(event)
	if failure != nil && event == nil {
		problem = "unconfirmed"
	}
	if problem == "" {
		if failure != nil || perm == nil || perm.Permission == "" {
			problem = "unconfirmed"
		} else if !PermissionCounts(perm) {
			problem = "no_write"
		}
	}
	d := RequestDecision{}
	if event != nil {
		if problem != "gone" && problem != "no_history" {
			d.LabelledBy = event.Login
		}
		d.Event = &EventRef{Login: d.LabelledBy, ID: event.ID, At: event.At}
	}
	if problem == "" {
		d.State = "accepted"
		return d
	}
	d.State, d.Reason = "not_accepted", NotAccepted[problem]
	if failure != nil && problem == "unconfirmed" {
		reason := failure.Reason
		if reason == "" {
			reason = "no reason given"
		}
		d.Reason += " (" + failure.KindOf() + ": " + reason + ")"
	}
	return d
}

// Comment is one comment of an issue as the REST comments call returns it (through the ticket station's jq), kept to
// known fields.
type Comment struct {
	Login     string `json:"login"`
	ID        *int64 `json:"id"`
	Type      string `json:"type"`
	App       bool   `json:"app"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	Body      string `json:"body"`
	CommentID *int64 `json:"comment_id"` // GitHub's own order of comments
}

// IssueComments reads comments.
func IssueComments(raw []Raw) []Comment {
	found := make([]Comment, 0, len(raw))
	for _, item := range raw {
		c := Comment{Login: item.S("login"), Type: item.S("type"), CreatedAt: item.S("created_at"), UpdatedAt: item.S("updated_at"), Body: item.S("body")}
		if id, ok := item.Int("id"); ok {
			c.ID = &id
		}
		if id, ok := item.Int("comment_id"); ok {
			c.CommentID = &id
		}
		app, ok := item.Bool("app")
		c.App = !ok || app
		found = append(found, c)
	}
	return found
}

// Unedited reports whether the comment was never changed after it was written.
func Unedited(c Comment) bool { return c.CreatedAt != "" && c.CreatedAt == c.UpdatedAt }

func sameID(a, b *int64) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
