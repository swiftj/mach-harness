package brief

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/slice"
	"mach/internal/studio/product"
	"mach/internal/work"
)

// What shaping and handing off (internal/studio/shape, above this package) call of the product memory's records and
// checks: a slice checked, approved, its approval withdrawn, reopened, renumbered, opened from GitHub; the project's
// and an epic's text taken from GitHub; a Jira key or a request recorded. Each writes through product.Memory, as the
// brief side's own verbs do.
//
// 0.38.1: studio.py check_slice, approval_problems, approve_locally, undo_approval, cmd_slice_reopen's local half,
// renumber, adopt_text, take_slice's writing, link_slice, link_epic, cmd_request_link's local half.

// Refusal codes of these acts.
const (
	CodeNoDraft      = "no-draft"              // renumbering a number no draft uses
	CodeReopenSlice  = product.CodeReopenSlice // 0.38.1 hint reopen_slice: a slice marked ready is changed only after reopening
	CodeOtherRequest = "other-request"         // a slice records one request
)

// Workspace is the brief side opened for one command of another part of Product Studio.
type Workspace struct{ e *env }

// Use is the brief side over the memory m, for one command. n is the brief side's needs (the checks reach the shipped
// rules, an import's records and shaping through them); app words what a person reads for Product Studio's app.
func Use(c *cli.Call, m *product.Memory, n Needs, app bool) *Workspace {
	return &Workspace{e: &env{c: c, m: m, n: n, app: app}}
}

// ShippedMoved is each slice whose spec names a shipped rule no longer in force since its check, by slice ID; empty
// when none. 0.38.1: studio.py shipped_moved_field.
func (w *Workspace) ShippedMoved() map[string]any {
	out := map[string]any{}
	for _, s := range w.e.m.Slices() {
		if moved := w.e.shippedMoved(s); moved != nil {
			out[s.SliceID] = moved
		}
	}
	return out
}

// Memory is the product memory the workspace writes.
func (w *Workspace) Memory() *product.Memory { return w.e.m }

// CheckSlice is the slice's check: its spec against the validator, its why, and what its origin asks. It records
// nothing. 0.38.1: studio.py check_slice.
func (w *Workspace) CheckSlice(id string, ready bool) (*Check, error) {
	s, err := w.e.m.ReadSlice(id)
	if err != nil {
		return nil, err
	}
	return w.e.checkSlice(s, ready)
}

// RecordCheck checks a slice as ready and records what the check decides for a slice still being written: its open
// questions, and ready_for_approval or interviewing. A slice marked ready keeps its state. 0.38.1: take_slice's last
// step.
func (w *Workspace) RecordCheck(id string) (*Check, error) {
	s, err := w.e.m.ReadSlice(id)
	if err != nil {
		return nil, err
	}
	result, err := w.e.checkSlice(s, true)
	if err != nil {
		return nil, err
	}
	if !s.Editable() {
		return result, nil
	}
	s.OpenQuestions = result.OpenQuestions
	s.Status = product.Interviewing
	if result.Ready {
		s.Status = product.ReadyForApproval
	}
	return result, w.e.m.Record(s)
}

// ApprovalProblems is every reason a slice cannot be approved yet: its check as ready (a small change a rule says is
// not small is widened by it, and recorded), its epic and its dependencies. The principles left unpublished are the
// hand-off's to say. 0.38.1: studio.py approval_problems.
func (w *Workspace) ApprovalProblems(id string) (*Check, []string, error) {
	m := w.e.m
	s, err := m.ReadSlice(id)
	if err != nil {
		return nil, nil, err
	}
	result, err := w.e.checkSlice(s, true)
	if err != nil {
		return nil, nil, err
	}
	w.e.widenIfNeeded(s, result)
	if result.SmallChange != nil && result.SmallChange.WidenedNow {
		if err := m.Record(s); err != nil {
			return nil, nil, err
		}
	}
	var problems []string
	problems = append(problems, result.Errors...)
	problems = append(problems, result.IntentProblems...)
	problems = append(problems, result.PRDProblems...)
	problems = append(problems, result.ServesProblems...)
	for _, q := range result.OpenQuestions {
		problems = append(problems, "open question: "+q)
	}
	if !product.EpicRE.MatchString(s.EpicID) || !product.IsFile(m.Product("epics", s.EpicID+".json")) {
		problems = append(problems, fmt.Sprintf("epic %s does not exist", s.EpicID))
	}
	all := m.SliceMap()
	for _, dep := range s.Dependencies {
		if _, ok := all[dep]; !ok {
			problems = append(problems, fmt.Sprintf("dependency %s does not exist", dep))
		}
	}
	return result, problems, nil
}

func fileSHA256(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// Approve approves a slice for engineering with its spec's SHA-256, records the shipped rules its spec was checked
// against, and clears the reason an earlier approval was withdrawn. 0.38.1: studio.py approve_locally.
func (w *Workspace) Approve(id string) error {
	m := w.e.m
	spec, err := m.SpecOf(id)
	if err != nil {
		return err
	}
	if spec == "" {
		return refusal.Newf(CodeSliceNotReady, "%s has no spec yet.", id).Then("Write its spec first.")
	}
	digest, err := fileSHA256(spec)
	if err != nil {
		return fmt.Errorf("reading the spec of %s: %w", id, err)
	}
	err = m.Commit("Approving "+id, func(tx *product.Tx) error {
		s, err := m.ReadSlice(id)
		if err != nil {
			return err
		}
		rel := m.Relative(spec)
		s.Status, s.OpenQuestions, s.SpecPath, s.SpecSHA256 = product.Approved, []string{}, &rel, &digest
		return tx.PutSlice(s)
	})
	if err != nil {
		return err
	}
	if err := w.e.recordShipped(id); err != nil {
		return err
	}
	return w.clearWithdrawn(id)
}

// ClearWithdrawn forgets why a slice's approval was withdrawn (it was given a new number, and the reason is said
// under that one).
func (w *Workspace) ClearWithdrawn(id string) error { return w.clearWithdrawn(id) }

// PutBack records a kept version of a slice's spec and why just written back: the check decides ready_for_approval or
// interviewing, the approval is gone, and an approval it replaced is withdrawn with the reason. 0.38.1: replaced.py
// restore's slice part.
func (w *Workspace) PutBack(id string) error {
	m := w.e.m
	before, err := m.ReadSlice(id)
	if err != nil {
		return err
	}
	result, err := w.e.checkSlice(before, true)
	if err != nil {
		return err
	}
	spec, err := m.SpecOf(id)
	if err != nil {
		return err
	}
	err = m.Commit("Putting a kept version of "+id+" back", func(tx *product.Tx) error {
		s, err := m.ReadSlice(id)
		if err != nil {
			return err
		}
		s.Status, s.OpenQuestions, s.SpecSHA256 = product.Interviewing, result.OpenQuestions, nil
		if result.Ready {
			s.Status = product.ReadyForApproval
		}
		if spec != "" {
			rel := m.Relative(spec)
			s.SpecPath = &rel
		}
		return tx.PutSlice(s)
	})
	if err != nil || before.Status != product.Approved {
		return err
	}
	return w.noteWithdrawn(map[string]string{id: "You put a kept version back, which replaces the text you approved."})
}

// SaveNeeds writes the draft technical needs and the kinds with nothing to say whole, then checks the memory.
// 0.38.1: needs.py save.
func SaveNeeds(m *product.Memory, items []product.Need, none []string, what string) error {
	return m.Commit(what, func(tx *product.Tx) error { return tx.PutNeeds(items, none) })
}

func (w *Workspace) clearWithdrawn(id string) error {
	if _, ok := w.e.m.ReadSession().Withdrawn[id]; !ok {
		return nil
	}
	return w.e.m.UpdateSession(func(s *product.Session) error { delete(s.Withdrawn, id); return nil })
}

// noteWithdrawn remembers why approvals were withdrawn, so status says so until each is given again.
func (w *Workspace) noteWithdrawn(reasons map[string]string) error {
	if len(reasons) == 0 {
		return nil
	}
	at := w.e.now()
	return w.e.m.UpdateSession(func(s *product.Session) error {
		if s.Withdrawn == nil {
			s.Withdrawn = map[string]product.SessionReason{}
		}
		for id, reason := range reasons {
			s.Withdrawn[id] = product.SessionReason{At: at, Reason: reason}
		}
		return nil
	})
}

// UndoApproval takes an approved slice back to ready_for_approval, with the reason kept for status. Any other slice is
// left as it is. 0.38.1: studio.py undo_approval.
func (w *Workspace) UndoApproval(id, reason string) error {
	m := w.e.m
	undone := false
	err := m.Commit("Withdrawing the approval of "+id, func(tx *product.Tx) error {
		s, err := m.ReadSlice(id)
		if err != nil {
			return err
		}
		if s.Status != product.Approved {
			return nil
		}
		s.Status, s.SpecSHA256, undone = product.ReadyForApproval, nil, true
		return tx.PutSlice(s)
	})
	if err != nil || !undone {
		return err
	}
	return w.noteWithdrawn(map[string]string{id: reason})
}

// Reopen takes an approved slice back to the interview: its approval withdrawn with the reason, and, for a small change
// the builders stopped because a rule says it is not small, widened with the builders' sentence (widened, nil
// otherwise). 0.38.1: cmd_slice_reopen's local half.
func (w *Workspace) Reopen(id, reason string, widened *product.Widened) (*product.Slice, error) {
	m := w.e.m
	var s *product.Slice
	err := m.Commit("Reopening "+id, func(tx *product.Tx) error {
		var err error
		if s, err = m.ReadSlice(id); err != nil {
			return err
		}
		s.Status, s.SpecSHA256 = product.Interviewing, nil
		if widened != nil {
			s.Widened = widened
		}
		return tx.PutSlice(s)
	})
	if err != nil {
		return nil, err
	}
	return s, w.noteWithdrawn(map[string]string{id: reason})
}

// WidenedByQuestion is, for a small change on the light path, the widening the builders' question carries when it
// quotes a rule's fixed sentence: the rule's code is read from it, and the sentence is the reason. nil otherwise.
// 0.38.1: small_change.widened_by_question.
func (w *Workspace) WidenedByQuestion(s *product.Slice, question string) *product.Widened {
	if s.Kind != product.KindSmall || s.Widened != nil || question == "" {
		return nil
	}
	rule, sentence := work.SentenceIn(question)
	if rule == "" {
		return nil
	}
	return &product.Widened{At: w.e.now(), Reason: sentence, Rule: &rule}
}

// SmallChangeView is what an answer says about a small change; nil for a full slice.
func SmallChangeView(s *product.Slice) *SmallView {
	if s.Kind != product.KindSmall {
		return nil
	}
	return smallBase(s)
}

// SmallRecord is what travels with a small change when it is marked ready, as identifiers; nil for a full slice.
// 0.38.1: small_change.handoff_record.
func SmallRecord(s *product.Slice) *rules.Small {
	if s.Kind != product.KindSmall {
		return nil
	}
	out := &rules.Small{Kind: product.KindSmall}
	if s.Small != nil {
		out.Change, out.ShippedRule = s.Small.Change, s.Small.ShippedRule
	}
	if s.Widened != nil {
		out.Widened = &rules.Widened{Rule: s.Widened.Rule, At: s.Widened.At}
	}
	return out
}

// SmallLimits is the limits of a small change (intent.small_change) of the project, with notes on values that could
// not be used. 0.38.1: small_change.limits.
func (w *Workspace) SmallLimits() (work.Limits, []string) { return work.SmallLimits(w.e.config()) }

// SmallStart is the record a slice starts with when the product manager asked for a small change (small), refused when
// the kind or the rule cannot be used; nil for a full slice. change and rule given without small are refused.
// 0.38.1: small_change.start_from_args.
func (w *Workspace) SmallStart(small bool, change, rule string) (*product.Small, error) {
	return w.e.smallStart(small, text{change, change != ""}, text{rule, rule != ""})
}

// StartSlice is `slice new`'s act on this workspace (StartSlice).
func (w *Workspace) StartSlice(st Start) (Answer, error) { return StartSlice(w.e.c, w.e.m, st) }

// MocksForReady is the mocks the slice is marked ready with, and their files, each checked again.
func (w *Workspace) MocksForReady(s *product.Slice) ([]product.Mock, map[string][]byte, error) {
	return MocksForReady(w.e.c, w.e.m, w.e.n, s)
}

// ---- links ----

// LinkSlice stores (or removes, key "") a slice's Jira key. A slice marked ready is refused: it is reopened first, like
// any change. 0.38.1: studio.py link_slice.
func LinkSlice(m *product.Memory, id, key string) (*product.Slice, error) {
	var s *product.Slice
	err := m.Commit("Linking the slice to Jira", func(tx *product.Tx) error {
		var err error
		if s, err = Editable(m, id); err != nil {
			return err
		}
		s.Tracking = tracking(key)
		return tx.PutSlice(s)
	})
	return s, err
}

// LinkEpic stores (or removes) an epic's Jira key, and lists the slices already marked ready without a key of their
// own: they carry the new one only once each is reopened and marked ready again. 0.38.1: studio.py link_epic.
func LinkEpic(m *product.Memory, id, key string) (*product.Epic, []string, error) {
	var data *product.Epic
	err := m.Commit("Linking the epic to Jira", func(tx *product.Tx) error {
		ep, err := m.ReadEpic(id)
		if err != nil {
			return err
		}
		ep.Tracking, data = tracking(key), ep
		return tx.PutEpic(ep)
	})
	if err != nil {
		return nil, nil, err
	}
	ready := []string{}
	for _, s := range m.Slices() {
		if s.EpicID == data.EpicID && s.Status == product.Approved && (s.Tracking == nil || s.Tracking.Jira == "") {
			ready = append(ready, s.SliceID)
		}
	}
	return data, ready, nil
}

// Editable is a slice that may be changed. One marked ready is refused under reopen-slice (the app offers to reopen
// it); a replaced one under slice-not-editable. 0.38.1: studio.py require_editable.
func Editable(m *product.Memory, id string) (*product.Slice, error) { return m.EditableSlice(id) }

// SetOrigin records on a draft slice the request it serves. A slice records one request. 0.38.1: cmd_request_link's
// local half.
func SetOrigin(m *product.Memory, id string, origin product.Origin) (*product.Slice, error) {
	var s *product.Slice
	err := m.Commit(fmt.Sprintf("Linking %s to request #%d", id, origin.Number), func(tx *product.Tx) error {
		var err error
		if s, err = Editable(m, id); err != nil {
			return err
		}
		if s.Origin != nil && (s.Origin.Kind != origin.Kind || s.Origin.Number != origin.Number || s.Origin.Repository != origin.Repository) {
			return refusal.Newf(CodeOtherRequest, "%s already came from another request (#%d). A slice records one request.", id, s.Origin.Number).
				Then("Start a new slice for this request.")
		}
		s.Origin = &origin
		return tx.PutSlice(s)
	})
	return s, err
}

// ---- text taken from GitHub ----

// AdoptProjectText takes the project's text as GitHub holds it: only the text (a title GitHub shortened stays whole
// here); IDs and the rest stay. No project here: nothing to do. 0.38.1: studio.py adopt_text.
func AdoptProjectText(m *product.Memory, name, vision string, outcomes []string) error {
	if !m.HasProject() {
		return nil
	}
	return m.Commit("Taking the project's text from GitHub", func(tx *product.Tx) error {
		p, err := m.ReadProject()
		if err != nil {
			return err
		}
		if rules.IssueTitle(p.Name) != name {
			p.Name = name
		}
		p.Vision, p.Outcomes = vision, append([]string{}, outcomes...)
		tx.PutProject(p)
		return nil
	})
}

// AdoptEpicText takes an epic's text as GitHub holds it: title, criteria, and who sees a difference and what will be
// demonstrated ("" when its issue holds none). No such epic here: nothing to do.
func AdoptEpicText(m *product.Memory, epicID, title string, criteria []string, forWho, demo string) error {
	if !product.EpicRE.MatchString(epicID) || !product.IsFile(m.Product("epics", epicID+".json")) {
		return nil
	}
	return m.Commit("Taking "+epicID+"'s text from GitHub", func(tx *product.Tx) error {
		e, err := m.ReadEpic(epicID)
		if err != nil {
			return err
		}
		if rules.IssueTitle(e.Title) != title {
			e.Title = title
		}
		e.AcceptanceCriteria = append([]string{}, criteria...)
		e.For, e.Demo = oneLineWords(forWho), oneLineWords(demo)
		return tx.PutEpic(e)
	})
}

// SavePrinciples writes the draft principles whole, then checks the memory; a new structural problem puts the file back
// and refuses. 0.38.1: studio.py save_principles.
func SavePrinciples(m *product.Memory, items []product.Principle, what string) error {
	return m.Commit(what, func(tx *product.Tx) error { return tx.PutPrinciples(items) })
}

// ---- a slice opened from GitHub ----

// Opened is a slice opened here from GitHub, written as the issue holds it.
type Opened struct {
	SliceID, EpicID, Title string
	// NewEpic is the epic to make here first (its title and criteria as GitHub holds them); nil when it is here.
	NewEpic      *product.Epic
	Spec, Why    string
	SpecPath     string // the spec's file, absolute
	Dependencies []string
	Approved     bool // opened as approved: GitHub's approval matched and the spec passed
	Jira         string
	Mocks        []product.Mock
	Adopted      *product.Adopted // 0.53.0: written before Product Studio, brought in from the repository
}

// TakenSpecProblem checks the spec of a slice taken from GitHub as ready before it opens as approved: the first problem,
// "" when it passes. specPath is where it will be written in the draft; handedOver are the slices this workspace handed
// over, whose specs elsewhere (a ticket's copy) are that same slice, never duplicates. 0.38.1: take_slice's check, with
// cell.specs_sharing_ids.
func (w *Workspace) TakenSpecProblem(spec, specPath, sliceID string, handedOver []string) string {
	m := w.e.m
	name := filepath.Base(specPath)
	others := slice.SiblingSpecs(specPath, nil)
	twins := append(append([]string{}, handedOver...), sliceID)
	registries := []string{filepath.Join(m.Project, "specs", "slices")}
	tickets, _ := filepath.Glob(filepath.Join(m.Project, ".factory", "worktrees", "*", "repo", "specs", "slices")) // a ticket's working copy is its folder's repo
	for _, folder := range append(registries, tickets...) {
		paths, _ := filepath.Glob(filepath.Join(folder, "SLICE-*.md"))
		slices.Sort(paths)
		for _, p := range paths {
			other := filepath.Base(p)
			if _, seen := others[other]; seen || other == name {
				continue
			}
			if found := product.SpecNameRE.FindStringSubmatch(other); found != nil && slices.Contains(twins, found[1]) {
				continue
			}
			data, _ := os.ReadFile(p)
			others[other] = strings.TrimPrefix(string(data), "\ufeff")
		}
	}
	findings, model := slice.Analyze(strings.TrimPrefix(spec, "\ufeff"), name, slice.Options{Others: others, Ready: true})
	var problems []string
	for _, f := range findings {
		if f.Severity == "error" {
			problems = append(problems, fmt.Sprintf("%s [%s]", f.Message, f.Rule))
		}
	}
	if model.SliceID != sliceID {
		problems = append(problems, fmt.Sprintf("the spec's title names %s, not %s", model.SliceID, sliceID))
	}
	switch {
	case len(problems) > 0:
		return problems[0]
	case len(model.OpenQuestions) > 0:
		return "it has open questions"
	}
	return ""
}

// OpenSlice writes a slice opened from GitHub: its epic when it is not here, its spec and why, and its work order.
// 0.38.1: take_slice's writing.
func OpenSlice(c *cli.Call, m *product.Memory, o Opened) error {
	if err := m.Prepare(c); err != nil {
		return err
	}
	projectID, err := m.ProjectID()
	if err != nil {
		return err
	}
	if o.NewEpic != nil {
		e := *o.NewEpic
		e.SchemaVersion, e.ProjectID, e.Revision, e.Status = product.SchemaVersion, projectID, 1, product.EpicOpen
		if e.AcceptanceCriteria == nil {
			e.AcceptanceCriteria = []string{}
		}
		if err := m.Commit("Opening "+e.EpicID, func(tx *product.Tx) error { return tx.PutEpic(&e) }); err != nil {
			return err
		}
	}
	// 0.53.0: a placeholder shared before anything was drafted opens as a draft with no files, as it was shared.
	placeholder := o.Spec == "" && o.Why == "" && !o.Approved
	var specPath *string
	status := product.Interviewing
	if placeholder {
		status = product.Draft
	} else {
		if err := os.MkdirAll(filepath.Dir(o.SpecPath), 0o755); err != nil {
			return err
		}
		if err := product.WriteText(o.SpecPath, o.Spec); err != nil {
			return err
		}
		if o.Why != "" || o.Adopted == nil {
			if err := product.WriteText(m.IntentPath(o.SliceID), o.Why); err != nil {
				return err
			}
		}
		rel := m.Relative(o.SpecPath)
		specPath = &rel
	}
	s := &product.Slice{SchemaVersion: product.SchemaVersion, SliceID: o.SliceID, ProjectID: projectID, EpicID: o.EpicID, Revision: 1,
		Title: o.Title, Status: status, Dependencies: append([]string{}, o.Dependencies...), OpenQuestions: []string{},
		SpecPath: specPath, Tracking: tracking(o.Jira), Adopted: o.Adopted}
	if o.Approved {
		digest, err := fileSHA256(o.SpecPath)
		if err != nil {
			return err
		}
		s.Status, s.SpecSHA256 = product.Approved, &digest
	}
	if len(o.Mocks) > 0 {
		s.Mocks = append([]product.Mock{}, o.Mocks...)
	}
	return m.Commit("Opening "+o.SliceID, func(tx *product.Tx) error { return tx.PutSlice(s) })
}

// ---- renumbering a draft ----

// Renumbered is what giving a draft the next free number moved.
type Renumbered struct {
	From, To string
	// Changed is every file written or moved, relative to the draft.
	Changed []string
	// NeedsApprovalAgain is the slice that was approved and whose approved text changed.
	NeedsApprovalAgain []string
}

var renumberNamedRE = map[string]*regexp.Regexp{
	"slice": regexp.MustCompile(`\bSLICE-\d{3,}`),
	"epic":  regexp.MustCompile(`\bEPIC-\d{3,}`),
}

// ReplaceID replaces old with new in text where it stands as an ID: not inside a longer ID or word.
func ReplaceID(text, old, new string) string {
	re := regexp.MustCompile(`(^|[^A-Za-z0-9-])` + regexp.QuoteMeta(old) + `([^0-9]|$)`)
	for {
		next := re.ReplaceAllString(text, "${1}"+new+"${2}")
		if next == text {
			return text
		}
		text = next
	}
}

// Renumber gives the product manager's own draft (kind "slice" or "epic") the next free number and moves every
// reference to it in the draft: its record, spec and why; other specs' pointers; the slices that depend on it or belong
// to it; the session. A slice that was approved needs approval again. Whether the number was ever saved (and so cannot
// change) is the hand-off's to decide first. 0.38.1: studio.py renumber's writing.
func (w *Workspace) Renumber(kind, old string) (*Renumbered, error) {
	m := w.e.m
	var pattern *regexp.Regexp
	var prefix string
	switch kind {
	case "slice":
		pattern, prefix = product.SliceRE, "SLICE"
	case "epic":
		pattern, prefix = product.EpicRE, "EPIC"
	default:
		return nil, refusal.Newf(product.CodeIDInvalid, "Only a slice or an epic is renumbered, not '%s'.", work.Cut(kind, 20))
	}
	if !pattern.MatchString(old) {
		message := fmt.Sprintf("'%s' is not a usable %s ID, such as %s-001.", work.Cut(old, 60), kind, prefix)
		if named := renumberNamedRE[kind].FindString(old); named != "" {
			message += " Renumbering takes the ID, not the file: use " + named + "."
		}
		return nil, refusal.New(product.CodeIDInvalid, message).Then(fmt.Sprintf("Give the %s's ID.", kind))
	}
	record := m.Product(kind+"s", old+".json")
	out := &Renumbered{From: old, Changed: []string{}, NeedsApprovalAgain: []string{}}
	err := m.Locked(func() error {
		mine := product.IsFile(record)
		specs, _ := filepath.Glob(filepath.Join(m.SpecsDir(), "SLICE-*.md"))
		slices.Sort(specs)
		pointing := false
		if kind == "slice" {
			for _, p := range specs {
				if data, err := os.ReadFile(p); err == nil && ReplaceID(string(data), old, "") != string(data) {
					pointing = true
				}
			}
		}
		if !mine && !pointing {
			return refusal.Newf(CodeNoDraft, "No draft uses %s.", old).Then("Name a draft of yours.")
		}
		if kind == "slice" {
			out.To = m.NextSliceID()
		} else {
			out.To = m.NextEpicID()
		}
		changed := map[string]bool{}
		rewrite := func(path string) error {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			if updated := ReplaceID(string(data), old, out.To); updated != string(data) {
				if err := product.WriteText(path, updated); err != nil {
					return err
				}
				changed[m.Relative(path)] = true
			}
			return nil
		}
		if mine {
			if err := w.moveRecord(kind, old, out, changed); err != nil {
				return err
			}
		}
		if kind == "slice" {
			specs, _ = filepath.Glob(filepath.Join(m.SpecsDir(), "SLICE-*.md"))
			slices.Sort(specs)
			for _, p := range specs { // pointers such as "(Deferred to SLICE-NNN)" in other specs
				if err := rewrite(p); err != nil {
					return err
				}
			}
		}
		if mine {
			for _, s := range m.Slices() {
				switch {
				case kind == "slice" && slices.Contains(s.Dependencies, old):
					for i, d := range s.Dependencies {
						if d == old {
							s.Dependencies[i] = out.To
						}
					}
				case kind == "epic" && s.EpicID == old:
					s.EpicID = out.To
					if err := rewrite(m.IntentPath(s.SliceID)); err != nil {
						return err
					}
				default:
					continue
				}
				s.Revision++
				path, _ := m.SlicePath(s.SliceID)
				if _, err := product.WriteRecord(path, s); err != nil {
					return err
				}
				changed[m.Relative(path)] = true
			}
		}
		for p := range changed {
			out.Changed = append(out.Changed, p)
		}
		slices.Sort(out.Changed)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if kind == "slice" {
		err = m.UpdateSession(func(s *product.Session) error {
			if s.CurrentSlice != nil && *s.CurrentSlice == old {
				to := out.To
				s.CurrentSlice = &to
			}
			if note, ok := s.Notes[old]; ok {
				s.Notes[out.To] = note
				delete(s.Notes, old)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	reasons := map[string]string{}
	for _, id := range out.NeedsApprovalAgain {
		reasons[id] = "It was given a new number, so it needs your approval again."
	}
	return out, w.noteWithdrawn(reasons)
}

// moveRecord writes the draft's record, spec and why under the new number and removes the old files.
func (w *Workspace) moveRecord(kind, old string, out *Renumbered, changed map[string]bool) error {
	m := w.e.m
	oldPath := m.Product(kind+"s", old+".json")
	newPath := m.Product(kind+"s", out.To+".json")
	if kind == "epic" {
		e, err := m.ReadEpic(old)
		if err != nil {
			return err
		}
		e.EpicID = out.To
		if _, err := product.WriteRecord(newPath, e); err != nil {
			return err
		}
	} else {
		s, err := m.ReadSlice(old)
		if err != nil {
			return err
		}
		spec, err := m.SpecOf(old)
		if err != nil {
			return err
		}
		s.SliceID = out.To
		if s.Status == product.Approved {
			s.Status = product.ReadyForApproval // the approved text is about to change
			out.NeedsApprovalAgain = append(out.NeedsApprovalAgain, out.To)
		}
		s.SpecSHA256 = nil
		if spec != "" {
			data, err := os.ReadFile(spec)
			if err != nil {
				return err
			}
			renamed := filepath.Join(filepath.Dir(spec), out.To+strings.TrimPrefix(filepath.Base(spec), old))
			if err := product.WriteText(renamed, ReplaceID(string(data), old, out.To)); err != nil {
				return err
			}
			if err := os.Remove(spec); err != nil {
				return err
			}
			rel := m.Relative(renamed)
			s.SpecPath = &rel
			changed[rel] = true
		}
		if intent := m.IntentPath(old); product.IsFile(intent) {
			data, err := os.ReadFile(intent)
			if err != nil {
				return err
			}
			if err := product.WriteText(m.IntentPath(out.To), ReplaceID(string(data), old, out.To)); err != nil {
				return err
			}
			if err := os.Remove(intent); err != nil {
				return err
			}
			changed[m.Relative(m.IntentPath(out.To))] = true
		}
		if info, err := os.Lstat(m.MocksDir(old)); err == nil && info.IsDir() { // 0.38.1 left them under the old number
			mocks := m.MocksDir(old)
			if err := os.Rename(mocks, m.MocksDir(out.To)); err != nil {
				return err
			}
		}
		if _, err := product.WriteRecord(newPath, s); err != nil {
			return err
		}
	}
	if err := os.Remove(oldPath); err != nil {
		return err
	}
	changed[m.Relative(newPath)] = true
	return nil
}

// MoveSliceRecord is the slice's draft moved to another epic (slice move --to-epic, epic split), in any state: the
// epic is not part of what a slice's approval covers. It answers the slice as it was before the move.
func MoveSliceRecord(m *product.Memory, id, to string) (*product.Slice, error) {
	var before product.Slice
	err := m.Commit("Moving "+id+" to "+to, func(tx *product.Tx) error {
		s, err := m.ReadSlice(id)
		if err != nil {
			return err
		}
		if _, err := m.ReadEpic(to); err != nil {
			return err
		}
		before = *s
		s.EpicID = to
		return tx.PutSlice(s)
	})
	if err != nil {
		return nil, err
	}
	return &before, nil
}
