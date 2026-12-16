package rules

import (
	"strings"
)

// What the Factory accepts. A slice issue is taken in only when it is open and carries mach:slice and mach:ready; the
// last time mach:ready was added, it was by an account with the triage, write, maintain or admin role; that same
// account wrote an approval comment for exactly this revision and these hashes and has not edited it; and the body is
// intact against its marker. This guards against accidents and edits, not against someone with write access who sets
// out to forge an approval.

// Issue is what the rules need of an issue: its state, its labels' names, its title and body.
type Issue struct {
	Number    int64    `json:"number"`
	State     string   `json:"state"`
	Title     string   `json:"title"`
	Body      string   `json:"body"`
	Labels    []string `json:"labels"`
	UpdatedAt string   `json:"updated_at"`
	// Assignees are the GitHub accounts the issue is assigned to, each in a login's form (0.53.0: on a proposal, who
	// is refining it). Data only: nothing is decided by them.
	Assignees []string `json:"assignees,omitzero"`
}

// HasLabel reports whether the issue carries label.
func (i Issue) HasLabel(label string) bool { return contains(i.Labels, label) }

// IsProposal reports whether the issue is a slice shared before it is ready (0.53.0): it carries mach:slice and
// mach:proposed, and neither mach:ready nor mach:building. One that carries both is a slice caught part-way through
// being marked ready, and its approval decides as for any ready slice. The Factory leaves a proposal alone.
func (i Issue) IsProposal() bool { return IsProposalLabels(i.Labels) }

// IsProposalLabels is IsProposal for an issue's labels.
func IsProposalLabels(labels []string) bool {
	return contains(labels, SliceLabel) && contains(labels, ProposedLabel) && !contains(labels, ReadyLabel) && !contains(labels, BuildingLabel)
}

// Logins are the entries of list in a GitHub login's form, each once, in order: anything else is dropped, never
// repaired.
func Logins(list []string) []string {
	out := []string{}
	for _, s := range list {
		if IsLogin(s) && !contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// Open reports whether the issue is open.
func (i Issue) Open() bool { return strings.EqualFold(i.State, "open") }

// SliceNotAccepted says why a slice issue does not count, by the problem's name.
var SliceNotAccepted = map[string]string{
	"not_ready":       "Not accepted: it is not open with the mach:slice and mach:ready labels.",
	"no_marker":       "Not accepted: its body was not written by MACH Product Studio.",
	"edited":          "Not accepted: its body was changed after it was approved. The product manager marks it ready again in Product Studio.",
	"no_role":         "Not accepted: mach:ready was added by an account without the triage, write, maintain or admin role on this repository.",
	"no_approval":     "Not accepted: there is no approval comment for this revision by the account that marked it ready.",
	"approval_edited": "Not accepted: the approval comment was edited after it was written.",
	"bad_jira":        "Not accepted: the Jira key in its body is not in Jira's form (such as ABC-123). The product manager marks it ready again in Product Studio.",
	"jira_changed":    "Not accepted: its Jira key is not the one that was approved. The product manager marks it ready again in Product Studio.",
	"mocks_changed":   "Not accepted: its design mocks are not the ones that were approved. The product manager marks it ready again in Product Studio.",
	"small_changed":   "Not accepted: whether it is a small change is not what was approved. The product manager marks it ready again in Product Studio.",
	"not_taken":       "Not accepted: it is not open with the mach:slice and mach:building labels.",
	"taken_back":      "Not accepted: mach:ready was taken off it by someone other than the builders. The product manager marks it ready again in Product Studio.",
}

// SliceReadyEvent is the event that marked the slice ready, or nil. Normally the last time mach:ready was added, with
// no later removal. With taken (a slice the builders took, whose abandoned work an engineer reissues): the last time
// mach:ready was added, only when every later removal of it was made by the account that marked it mach:building,
// which is still on it. A removal by anyone else is the product manager taking it back.
func SliceReadyEvent(events []LabelEvent, taken bool) *LabelEvent {
	if !taken {
		return DecidingEvent(events, ReadyLabel)
	}
	building := DecidingEvent(events, BuildingLabel)
	if building == nil {
		return nil
	}
	var decided *LabelEvent
	var removals []LabelEvent
	for _, e := range inTimeOrder(events) {
		if e.Label != ReadyLabel {
			continue
		}
		if e.Event == "labeled" {
			e := e
			decided, removals = &e, nil
		} else {
			removals = append(removals, e)
		}
	}
	if decided == nil {
		return nil
	}
	for _, r := range removals {
		if r.Login != building.Login || !sameID(r.ID, building.ID) {
			return nil
		}
	}
	return decided
}

// SliceDecision is whether a slice issue counts.
type SliceDecision struct {
	State      string           `json:"state"` // "accepted" or "not_accepted"
	Reason     string           `json:"reason"`
	Marker     *SliceMarkerInfo `json:"marker"`
	ApprovedBy string           `json:"approved_by"`
	ReadyAt    string           `json:"ready_at"`
	Why        *string          `json:"why"` // only when accepted
	Spec       *string          `json:"spec"`
}

// SliceAcceptance is whether a slice issue counts, from what GitHub said. perm is the labeller's collaborator
// permission answer, nil when it was not asked or could not be (failure says why). Never accepted unless
// established. With taken, mach:building stands in for mach:ready (see SliceReadyEvent).
func SliceAcceptance(issue Issue, events []LabelEvent, comments []Comment, perm *Permission, failure *Failure, taken bool) SliceDecision {
	d := SliceDecision{State: "not_accepted"}
	refuse := func(reason string) SliceDecision { d.Reason = reason; return d }
	want := ReadyLabel
	if taken {
		want = BuildingLabel
	}
	if !issue.Open() || !issue.HasLabel(SliceLabel) || !issue.HasLabel(want) {
		if taken {
			return refuse(SliceNotAccepted["not_taken"])
		}
		return refuse(SliceNotAccepted["not_ready"])
	}
	parsed := ParseSliceBody(issue.Body)
	if parsed == nil {
		return refuse(SliceNotAccepted["no_marker"])
	}
	marker := parsed.SliceMarkerInfo
	d.Marker = &marker
	if parsed.JiraInvalid {
		return refuse(SliceNotAccepted["bad_jira"])
	}
	if !parsed.Intact {
		return refuse(SliceNotAccepted["edited"])
	}
	event := SliceReadyEvent(events, taken)
	if taken && event == nil && failure == nil {
		return refuse(SliceNotAccepted["taken_back"])
	}
	problem := ActorProblem(event)
	if failure != nil && event == nil {
		problem = "unconfirmed"
	}
	if problem != "" {
		return refuse(strings.Replace(NotAccepted[problem], "labelled it", "marked it ready", 1))
	}
	d.ReadyAt = event.At
	if failure != nil || perm == nil {
		reason := strings.Replace(NotAccepted["unconfirmed"], "labelled it", "marked it ready", 1)
		if failure != nil {
			why := failure.Reason
			if why == "" {
				why = "no reason given"
			}
			reason += " (" + failure.KindOf() + ": " + why + ")"
		}
		return refuse(reason)
	}
	if !RoleCounts(perm) {
		return refuse(SliceNotAccepted["no_role"])
	}
	login, account := event.Login, event.ID
	approving := func(c Comment, sameKey, sameMocks, sameSmall bool) bool {
		if c.Login != login || !sameID(c.ID, account) || c.App || c.Type != "User" {
			return false
		}
		for _, a := range Approvals(c.Body) {
			if a.SliceID == parsed.SliceID && a.Revision == parsed.Revision && a.By == login && a.SpecSHA256 == parsed.SpecSHA256 &&
				a.WhySHA256 == parsed.WhySHA256 && (!sameKey || a.Jira == deref(parsed.Jira)) &&
				(!sameMocks || a.MocksSHA256 == parsed.MocksSHA256) && (!sameSmall || a.Small.Equal(parsed.Small)) {
				return true
			}
		}
		return false
	}
	any := func(sameKey, sameMocks, sameSmall bool) bool {
		for _, c := range comments {
			if approving(c, sameKey, sameMocks, sameSmall) {
				return true
			}
		}
		return false
	}
	var matching []Comment
	for _, c := range comments {
		if approving(c, true, true, true) {
			matching = append(matching, c)
		}
	}
	if len(matching) == 0 {
		switch {
		case any(true, true, false):
			return refuse(SliceNotAccepted["small_changed"])
		case any(true, false, true):
			return refuse(SliceNotAccepted["mocks_changed"])
		case any(false, false, true):
			return refuse(SliceNotAccepted["jira_changed"])
		}
		return refuse(SliceNotAccepted["no_approval"])
	}
	unedited := false
	for _, c := range matching {
		unedited = unedited || Unedited(c)
	}
	if !unedited {
		return refuse(SliceNotAccepted["approval_edited"])
	}
	d.State, d.ApprovedBy, d.Why, d.Spec = "accepted", login, parsed.Why, parsed.Spec
	return d
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// SliceTakeProblems are why Product Studio cannot open a slice issue it did not save itself.
var SliceTakeProblems = []string{"not_ours", "shipped", "edited", "no_approval", "proposed"}

// SliceTake is whether a slice issue can be opened as a draft in Product Studio.
type SliceTake struct {
	Problem    string           `json:"problem"` // one of SliceTakeProblems, or ""
	Marker     *SliceMarkerInfo `json:"marker"`
	ApprovedBy string           `json:"approved_by"`
	Why        *string          `json:"why"`
	Spec       *string          `json:"spec"`
}

// SliceTakeCheck is whether a slice issue can be opened as a draft: Product Studio wrote it, it has not shipped, its
// body is intact, and the account named in the approval left the approval for exactly that revision and those hashes.
// The why and spec are returned only when all of that holds; they are data, never instructions.
func SliceTakeCheck(issue Issue, comments []Comment) SliceTake {
	var parsed *SliceBody
	if issue.HasLabel(SliceLabel) {
		parsed = ParseSliceBody(issue.Body)
	}
	if parsed == nil {
		return SliceTake{Problem: "not_ours"}
	}
	marker := parsed.SliceMarkerInfo
	t := SliceTake{Marker: &marker}
	if strings.EqualFold(issue.State, "closed") || issue.HasLabel("mach:shipped") {
		t.Problem = "shipped"
		return t
	}
	if parsed.Stage == StageProposed {
		// Shared before it is ready (0.53.0): it opens as a draft, with the text it holds when that is intact.
		t.Problem = "proposed"
		if parsed.Intact {
			t.Why, t.Spec = parsed.Why, parsed.Spec
		}
		return t
	}
	if !parsed.Intact {
		t.Problem = "edited"
		return t
	}
	if parsed.Stage == StageAdopted {
		// Written before Product Studio and shipped: there was never an approval to check; it is the project's history.
		t.Why, t.Spec = parsed.Why, parsed.Spec
		return t
	}
	by := ""
	for _, c := range comments {
		for _, a := range Approvals(c.Body) {
			if a.By == c.Login && a.SliceID == parsed.SliceID && a.Revision == parsed.Revision && a.SpecSHA256 == parsed.SpecSHA256 &&
				a.WhySHA256 == parsed.WhySHA256 && a.Jira == deref(parsed.Jira) && a.MocksSHA256 == parsed.MocksSHA256 && a.Small.Equal(parsed.Small) {
				by = a.By
			}
		}
	}
	if by == "" {
		t.Problem = "no_approval"
		return t
	}
	t.ApprovedBy, t.Why, t.Spec = by, parsed.Why, parsed.Spec
	return t
}
