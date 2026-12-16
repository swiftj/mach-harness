package brief

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"regexp"
	"slices"

	"mach/internal/issues/rules"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/requests"
	"mach/internal/studio/shape/tracker"
)

// What the hand-off's ledger (.factory/studio/issues.json, shape/handoff) knows of GitHub, as status and the lists
// show it: read from the local record only, never from GitHub. 0.38.1: studio.py describe's ledger part, here_vs_base,
// project_on_github, saved_state and github_check.

// gitHub is the GitHub this command uses: the one given, else the real one through gh.
func (e *env) gitHub() tracker.GitHub {
	if e.n.GitHub != nil {
		return e.n.GitHub
	}
	return tracker.NewGH(e.c.Project, e.c.Environ, e.c.Env)
}

// handoff is the workspace's hand-off for this command.
func (e *env) handoff() (*handoff.Handoff, error) {
	h, err := handoff.New(e.c.Project, e.gitHub(), e.c.Now)
	if err != nil {
		return nil, err
	}
	h.App = e.app
	return h, nil
}

// requests is the workspace's request cache (requests_in.py).
func (e *env) requests() (*requests.Requests, error) {
	return requests.New(e.c.Project, e.gitHub(), e.c.Now)
}

// publishSet saves the principles or the technical needs where they are read: the project's GitHub issue, or the ready
// folder (handoff.publish_set).
func (e *env) publishSet(k handoff.SetKind, project *product.Project, items any, extra []string) (*handoff.Published, error) {
	h, err := e.handoff()
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	return h.PublishSet(e.c, k, handoff.Project{ProjectID: project.ProjectID, Name: project.Name, Vision: project.Vision, Outcomes: project.Outcomes},
		data, extra)
}

// numbersInUse reads the slice and epic numbers GitHub's issues hold before several are given out, so none is given
// out twice (M20, 0.38.1: studio.py numbers_in_use). Reads only; a failure is said, never a refusal.
func (e *env) numbersInUse() (handoff.NumbersChecked, error) {
	h, err := e.handoff()
	if err != nil {
		return handoff.NumbersChecked{}, err
	}
	return h.RefreshNumbers(e.c), nil
}

// requestField is the text of the request a slice came from, fenced as data, as it was when the slice was started
// (requests_in.fenced_for).
func (e *env) requestField(s *product.Slice) (requests.FencedText, error) {
	r, err := e.requests()
	if err != nil {
		return requests.FencedText{}, err
	}
	return r.FencedFor(s.SliceID, requests.Origin{Kind: s.Origin.Kind, Repository: s.Origin.Repository, Number: s.Origin.Number}), nil
}

// GitHubView is what the ledger knows, as status and the lists show it.
type GitHubView struct {
	Ledger       *handoff.Ledger
	Connected    bool                       // the shared remote's address is on GitHub (nothing is read there)
	Slices       map[string]SliceGitHub     // each slice here: slice_view, and here_vs_base
	Principles   SetView                    // the principles as published
	Needs        SetView                    // the technical needs as published
	Changed      []handoff.TextChanged      // the project's or an epic's text changed on GitHub and here (epics here only)
	EpicMoments  map[string]*handoff.Moment // epic_same_moment, for epics here that have one
	Order        []handoff.OrderRow         // order_rows of the epics here
	OnGitHub     *ProjectOnGitHub           // the one project issue GitHub held at the last refresh
	NotSaved     []NotSaved                 // saved_state's slice part: saves unfinished, slices changed since ready
	Check        *GitHubCheck               // the last check of GitHub failed
	Joinable     bool                       // no project here, and GitHub may hold one: it is brought in, never defined again
	ProjectIssue *int
	EpicIssues   map[string]int
}

// SliceGitHub is one slice's place outside the workspace (handoff.slice_view) and, for status, how it stands against
// what this workspace and GitHub last agreed on (here_vs_base).
type SliceGitHub struct {
	handoff.SliceView
	ChangedHere bool   `json:"changed_here,omitzero"` // its files no longer match the base
	Undecided   string `json:"undecided,omitzero"`    // a workspace from before the base cannot tell: the sentence
}

// SetView is the published state of the principles or the needs: published_view, and the ledger's record of it.
type SetView struct {
	View               handoff.PublishedView
	Run                bool           // a publish stopped part way
	SHA256             string         // of what was last published or taken
	None               []string       // needs only: the kinds with nothing to say then
	Saved              bool           // ever published
	UsedIDs            []string       // IDs published or seen on GitHub: a new one never reuses them
	PublishedRevisions map[string]int // needs only: each published need's revision
}

// ProjectOnGitHub is exactly one open project issue on GitHub at the last refresh (M20): its number, address and name,
// and whether its text is in the form MACH writes.
type ProjectOnGitHub struct {
	Issue    int     `json:"issue"`
	URL      *string `json:"url"`
	Name     *string `json:"name"`
	Readable bool    `json:"readable"`
	ReadAt   *string `json:"read_at"`
}

// GitHubCheck is a failed check of GitHub: what happened and when, and how old what is shown is.
type GitHubCheck struct {
	FailedAt     *string `json:"failed_at"`
	LastWorkedAt *string `json:"last_worked_at"`
	Problem      string  `json:"problem"`
	Text         string  `json:"text"`
}

// github is what the hand-off's ledger knows; an empty view for a project nothing was ever handed over from.
func (e *env) github() (*GitHubView, error) {
	h, err := e.handoff()
	if err != nil {
		return nil, err
	}
	l := h.Load()
	view := &GitHubView{Ledger: l, Connected: tracker.RemoteOnGitHub(e.c, e.c.Project) != "", Slices: map[string]SliceGitHub{},
		EpicMoments: map[string]*handoff.Moment{}, EpicIssues: map[string]int{}, Changed: []handoff.TextChanged{}}
	if l.Project != nil && l.Project.Number != 0 {
		view.ProjectIssue = &l.Project.Number
	}
	local := handoff.Local{}
	all := e.m.Slices()
	for _, s := range all {
		local[s.SliceID] = handoff.LocalSlice{EpicID: s.EpicID, Title: s.Title, Status: s.Status, Shipped: s.Adopted != nil && s.Adopted.Shipped && s.Status == product.Approved}
	}
	for _, s := range all {
		work := local[s.SliceID]
		row := SliceGitHub{SliceView: l.SliceView(s.SliceID, &work)}
		row.ChangedHere, row.Undecided = e.hereVsBase(l, s)
		if sh := l.Slices[s.SliceID]; row.Shared != nil && row.Shared.Issue != nil && sh != nil && sh.Shared != nil {
			row.Shared.UnsharedChanges = e.unsharedChanges(s, sh.Shared)
		}
		view.Slices[s.SliceID] = row
	}
	epics := e.m.Epics()
	var epicIDs []string
	for _, ep := range epics {
		epicIDs = append(epicIDs, ep.EpicID)
		if link := l.Epics[ep.EpicID]; link != nil && link.Number != 0 {
			view.EpicIssues[ep.EpicID] = link.Number
		}
		if moment := l.EpicSameMoment(ep.EpicID); moment != nil {
			view.EpicMoments[ep.EpicID] = moment
		}
	}
	for _, row := range l.TextChangedView() {
		if row.Target == "project" || slices.Contains(epicIDs, row.Target) {
			view.Changed = append(view.Changed, row)
		}
	}
	view.Order = l.OrderRows(local, nonNilStrings(epicIDs))
	view.Principles = setView(l, handoff.Principles)
	view.Needs = setView(l, handoff.Needs)
	view.OnGitHub = projectOnGitHub(l)
	view.NotSaved = e.slicesNotSaved(l)
	view.Check = gitHubCheck(l)
	// Once a read that worked found no project for this repository, a later failed read does not take the ways to start
	// away again; nor does one the person chose to start anyway (project init --anyway).
	foundNone := l.Seen.RefreshedAt != "" && !slices.ContainsFunc(l.Seen.Project, func(p handoff.SeenProject) bool { return p.State == "open" })
	view.Joinable = !e.m.HasProject() && view.Connected && !foundNone &&
		(l.Seen.RefreshedAt == "" || l.Seen.Problem.Value() != "" || (view.OnGitHub != nil && view.OnGitHub.Readable))
	return view, nil
}

// URL is an issue's address in the ledger's repository, nil without one.
func (v *GitHubView) URL(number *int) *string {
	if number == nil {
		return nil
	}
	if url := handoff.IssueURL(v.Ledger.Repo(), *number); url != "" {
		return &url
	}
	return nil
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// setView is a set's published view and the ledger's record of it.
func setView(l *handoff.Ledger, k handoff.SetKind) SetView {
	record := k.Record(l)
	out := SetView{View: k.View(l), Run: record.Run.Ptr() != nil, SHA256: deref(record.SHA256), None: record.None, Saved: record.Saved != nil && *record.Saved != ""}
	type item struct {
		ID       string `json:"id"`
		NeedID   string `json:"need_id"`
		Revision int    `json:"revision"`
	}
	var published []item
	if len(record.Published) > 0 {
		_ = json.Unmarshal(record.Published, &published)
	}
	if k.Name == handoff.Needs.Name {
		out.PublishedRevisions = map[string]int{}
	}
	for _, p := range published {
		id := p.ID
		if k.Name == handoff.Needs.Name {
			id = p.NeedID
			out.PublishedRevisions[id] = p.Revision
		}
		out.UsedIDs = append(out.UsedIDs, id)
	}
	if seen, _, _, _, _, ok := k.SeenItems(l); ok {
		var listed []item
		_ = json.Unmarshal(seen, &listed)
		for _, p := range listed {
			if k.Name == handoff.Needs.Name {
				out.UsedIDs = append(out.UsedIDs, p.NeedID)
			} else {
				out.UsedIDs = append(out.UsedIDs, p.ID)
			}
		}
	}
	return out
}

// localDigests are the SHA-256 of a slice's spec and why as they are here now, and the digest of the design mocks its
// work order lists ("" for each that is not there); ok false when a file cannot be read (0.38.1: join.local_digests).
func (e *env) localDigests(s *product.Slice) (spec, why, mocks string, ok bool) {
	if path, err := e.m.SpecOf(s.SliceID); err == nil && path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", "", "", false
		}
		spec = rules.SHA256Hex(string(data))
	}
	if intent := e.m.IntentPath(s.SliceID); product.IsFile(intent) {
		data, err := os.ReadFile(intent)
		if err != nil {
			return "", "", "", false
		}
		why = rules.SHA256Hex(string(data))
	}
	if len(s.Mocks) > 0 {
		mocks = rules.MocksSHA256(product.MocksForRules(s.Mocks))
	}
	return spec, why, mocks, true
}

// UnchangedHere reports whether this workspace still holds exactly the version of a slice it last agreed on with
// GitHub (its base): taken, marked ready here, or settled. Its approval state does not decide it (0.38.1:
// join.unchanged_here).
func UnchangedHere(m *product.Memory, l *handoff.Ledger, sliceID string) bool {
	s, err := m.ReadSlice(sliceID)
	if err != nil {
		return false
	}
	e := &env{m: m}
	return e.unchangedHere(l.Slices[sliceID], s)
}

func (e *env) unchangedHere(entry *handoff.Entry, s *product.Slice) bool {
	if entry == nil || entry.Base == nil {
		return false
	}
	spec, why, mocks, ok := e.localDigests(s)
	return ok && spec == deref(entry.Base.Spec) && why == deref(entry.Base.Why) && mocks == deref(entry.Base.Mocks)
}

// hereVsBase is a slice linked to its issue against what this workspace and GitHub last agreed on: changed here when
// its files no longer match it, and the sentence when a workspace from before the base cannot tell.
func (e *env) hereVsBase(l *handoff.Ledger, s *product.Slice) (changed bool, undecided string) {
	entry := l.Slices[s.SliceID]
	if entry == nil || entry.Run != nil {
		return false, "" // marking it ready stopped part way: finishing it is the next step, not a question of what changed here
	}
	if len(entry.Undecided) > 0 && string(entry.Undecided) != "null" {
		var record struct {
			Issue *int `json:"issue"`
		}
		_ = json.Unmarshal(entry.Undecided, &record)
		issue := record.Issue
		if issue == nil {
			issue = entry.Number
		}
		return false, e.undecidedWords(s.SliceID, deref(issue))
	}
	if entry.Base != nil && !e.unchangedHere(entry, s) {
		return true, ""
	}
	return false, ""
}

func (e *env) undecidedWords(sliceID string, issue int) string {
	return fmt.Sprintf("%s here differs from GitHub (#%d), and MACH cannot tell whether you changed it. Keep yours, or take GitHub's", sliceID, issue) +
		e.say(fmt.Sprintf(" (reconcile %s --take mine, or --take theirs; yours is kept first).", sliceID), " (yours is kept first).")
}

// projectOnGitHub is exactly one open project issue on GitHub at the last refresh; nil when there is none, several, or
// GitHub was not read. From the record alone: status never reads GitHub.
func projectOnGitHub(l *handoff.Ledger) *ProjectOnGitHub {
	repository := l.Repo()
	if repository == "" || l.Seen.Project == nil {
		return nil
	}
	var open []handoff.SeenProject
	for _, p := range l.Seen.Project {
		if p.State == "open" && rules.IsIssueNumber(int64(p.Number)) {
			open = append(open, p)
		}
	}
	if len(open) != 1 {
		return nil
	}
	p := open[0]
	readable := p.Name != nil && *p.Name != "" && product.ProjectRE.MatchString(p.ProjectID)
	out := &ProjectOnGitHub{Issue: p.Number, Readable: readable}
	if url := handoff.IssueURL(repository, p.Number); url != "" {
		out.URL = &url
	}
	if readable {
		out.Name = p.Name
	}
	if l.Seen.RefreshedAt != "" {
		out.ReadAt = &l.Seen.RefreshedAt
	}
	return out
}

// slicesNotSaved is saved_state's slice part: a save to GitHub that stopped part way, a slice changed since it was
// marked ready.
func (e *env) slicesNotSaved(l *handoff.Ledger) []NotSaved {
	var out []NotSaved
	here := e.m.SliceMap()
	for _, id := range sortedKeys(l.Slices) {
		entry, s := l.Slices[id], here[id]
		if s == nil {
			continue
		}
		target := id
		if entry.Run != nil {
			out = append(out, NotSaved{Kind: "unfinished", Target: &target, Text: fmt.Sprintf("Saving %s to GitHub stopped part way. Mark it ready again to finish.", id)})
			continue
		}
		if s.Editable() && deref(entry.SpecSHA256) != "" {
			spec, why, _, ok := e.localDigests(s)
			if !ok {
				spec, why = "", ""
			}
			if spec != deref(entry.SpecSHA256) || why != deref(entry.WhySHA256) {
				out = append(out, NotSaved{Kind: "changed_since_ready", Target: &target,
					Text: fmt.Sprintf("%s changed since you marked it ready. The builders still have the version you approved; mark it ready again to give them this one.", id)})
			}
		}
	}
	for _, id := range sortedKeys(l.EpicMoves) { // 0.52.0: a move to another epic whose issues are not yet under it
		target, to := id, l.EpicMoves[id].To
		out = append(out, NotSaved{Kind: "epic_move_waiting", Target: &target,
			Text: fmt.Sprintf("%s is in %s here, and its issue on GitHub is not under %s's issue yet. It moves at the next refresh, by itself.", id, to, to)})
	}
	return out
}

// gitHubCheck is nil while the last check of GitHub worked (or none was made). A failed read loses nothing a person
// did, so it is said on its own and never counted as something not saved.
func gitHubCheck(l *handoff.Ledger) *GitHubCheck {
	seen := l.Seen
	if seen.Problem.Value() == "" {
		return nil
	}
	shown := "MACH has not yet read this project from GitHub on this computer."
	if seen.RefreshedAt != "" {
		shown = fmt.Sprintf("What you see is from the last check that worked, at %s.", clock(seen.RefreshedAt))
	}
	out := &GitHubCheck{Problem: seen.Problem.Value(), Text: fmt.Sprintf("MACH could not check GitHub at %s: %s %s Nothing of yours is lost; MACH checks again when you refresh.",
		clock(seen.ProblemAt.Value()), seen.Problem.Value(), shown)}
	if seen.ProblemAt.Value() != "" {
		out.FailedAt = seen.ProblemAt.Ptr()
	}
	if seen.RefreshedAt != "" {
		out.LastWorkedAt = &seen.RefreshedAt
	}
	return out
}

var recordedTimeRE = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`)

// clock is a recorded UTC time as a person reads it, such as 2026-11-24 13:06 UTC.
func clock(moment string) string {
	if !recordedTimeRE.MatchString(moment) {
		return "an unrecorded time"
	}
	return moment[:10] + " " + moment[11:16] + " UTC"
}

// requestUpdates is github_updates_waiting: status updates to requests' issues not made yet, from the local cache.
// Nothing when there are none.
func (e *env) requestUpdates() Answer {
	r, err := e.requests()
	if err != nil {
		return Answer{}
	}
	waiting, givenUp := r.Waiting()
	out := Answer{}
	if waiting > 0 {
		out["github_updates_waiting"] = waiting
		out["github_updates_note"] = fmt.Sprintf("%d update%s to GitHub waiting; they will be sent on the next refresh.", waiting, plural(waiting))
	}
	if givenUp > 0 {
		out["github_updates_not_made"] = givenUp
		out["github_updates_not_made_note"] = fmt.Sprintf("%d update%s to GitHub could not be made and will not be tried again; refresh to see which.", givenUp, plural(givenUp))
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// unsharedChanges reports whether a shared slice holds changes here that were never shared: its title, why or spec
// differ from what was last written to its issue or taken from it (0.53.0).
func (e *env) unsharedChanges(s *product.Slice, shared *handoff.Shared) bool {
	spec, why, _, ok := e.localDigests(s)
	if !ok {
		return true
	}
	empty := rules.SHA256Hex("")
	if spec == "" {
		spec = empty
	}
	if why == "" {
		why = empty
	}
	title := s.Title
	if title == "" {
		title = s.SliceID
	}
	return spec != shared.SpecSHA256 || why != shared.WhySHA256 || rules.IssueTitle(title) != shared.Title
}
