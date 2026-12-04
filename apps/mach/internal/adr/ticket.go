package adr

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/store"
)

// The parts of a ticket's record (cell.json) that concern ADRs. The package that owns cell.json holds them in its
// record with these types; this package only reads them.

// Planned is cell.json's "adrs": what the plan was made under, recorded when the plan is checked.
type Planned struct {
	PlannedAt    string       `json:"planned_at"`
	Dir          string       `json:"dir"`
	MainCommit   *string      `json:"main_commit"`
	Named        []string     `json:"named"`
	Applied      []string     `json:"applied"`
	PlannedUnder []PlannedADR `json:"planned_under"`
	Proposed     []PlannedADR `json:"proposed"`
	Files        []string     `json:"files"`
	Rest         store.Rest   `json:"-"`
}

// PlannedADR is one ADR a plan was made under (or one the ticket proposed), with the copy of its text kept in the
// ticket's folder.
type PlannedADR struct {
	ID     string     `json:"id"`
	Digest string     `json:"digest"`
	Title  string     `json:"title"`
	File   string     `json:"file"`
	Origin string     `json:"origin,omitempty"` // "main" or "ticket"; a proposal has none
	Copy   string     `json:"copy"`
	Rest   store.Rest `json:"-"`
}

// Acceptance is one of the ticket's own ADRs a person accepted (cell.json "adr_acceptances").
type Acceptance struct {
	ID         string     `json:"id"`
	Digest     string     `json:"digest"`
	By         string     `json:"by"`
	Note       *string    `json:"note"`
	At         string     `json:"at"`
	RecordedBy string     `json:"recorded_by"`
	Stage      string     `json:"stage"`
	Commit     *string    `json:"commit"`
	Rest       store.Rest `json:"-"`
}

// Exception is a person's exception to an ADR for one ticket (cell.json "adr_exceptions").
type Exception struct {
	ADR        string     `json:"adr"`
	Digest     string     `json:"digest"`
	Title      string     `json:"title"`
	By         string     `json:"by"`
	Reason     string     `json:"reason"`
	At         string     `json:"at"`
	RecordedBy string     `json:"recorded_by"`
	Rest       store.Rest `json:"-"`
}

// PendingAcceptance are the ticket's own proposed ADRs its plan relies on that no person has accepted yet.
func PendingAcceptance(planned Planned, accepted []Acceptance) []string {
	done := map[string]bool{}
	for _, a := range accepted {
		done[a.ID] = true
	}
	pending := []string{}
	for _, p := range planned.Proposed {
		if !done[p.ID] {
			pending = append(pending, p.ID)
		}
	}
	return pending
}

// Ticket is what the ADR rules need to know about one ticket, given by its caller.
type Ticket struct {
	Folder      string       // the ticket's own folder (.factory/worktrees/<id>)
	Isolation   string       // "worktree" when the ticket has its own working copy at <Folder>/repo
	Stage       string       // the ticket's stage
	AppType     string       // the app type its plan states, or ""
	Acceptances []Acceptance // its own ADRs a person accepted
	Planned     Planned      // what its plan was made under (zero before planning)
}

// Work is the folder a ticket's files are worked on in: its working copy, or the project's own folder.
func (t Ticket) Work(project string) string {
	if t.Isolation == "worktree" {
		return filepath.Join(t.Folder, "repo")
	}
	return project
}

// Change is a ticket's branch touching an ADR the main branch has: only people change an ADR.
type Change struct {
	File   string `json:"file"`
	Change string `json:"change"` // "changed", "deleted" or "number-taken"
}

// View is the ADRs that bind or concern one ticket: the main branch's, then the ticket's own proposals.
type View struct {
	Dir        string    `json:"dir"`
	MainCommit *string   `json:"main_commit"`
	ADRs       []*Record `json:"adrs"`
	Own        []*Record `json:"own"`
	Changed    []Change  `json:"changed"`
	Problems   struct {
		Main   []string `json:"main"`
		Ticket []string `json:"cell"`
	} `json:"problems"`
}

// TicketView is the ADRs that bind or concern one ticket: those committed in the project's own folder (at commit,
// when it is not ""), and the ADR files the ticket's branch added. It only reads. A ticket's own ADR binds only when it
// says accepted and a person accepted exactly that text.
func TicketView(ctx context.Context, project string, c config.ADR, t Ticket, commit string) (View, error) {
	main, err := MainListing(ctx, project, c, commit)
	if err != nil {
		return View{}, err
	}
	folder := main.Dir
	own := map[string]string{}
	changed := []Change{}
	if t.Isolation == "worktree" && main.Commit != nil {
		work := t.Work(project)
		base, _ := gitx.At(work).Out(ctx, "merge-base", "HEAD", *main.Commit)
		baseFiles := map[string]string{}
		if base != "" {
			if baseFiles, err = FilesAt(ctx, work, base, folder); err != nil {
				return View{}, err
			}
		}
		disk := FilesOnDisk(work, folder)
		for _, name := range sortedKeys(disk) {
			text := disk[name]
			if old, ok := baseFiles[name]; ok {
				if text != old {
					changed = append(changed, Change{File: name, Change: "changed"})
				}
			} else if old, ok := main.Files[name]; ok {
				if text != old {
					changed = append(changed, Change{File: name, Change: "number-taken"})
				}
			} else {
				own[name] = text
			}
		}
		for _, name := range sortedKeys(baseFiles) {
			if _, ok := disk[name]; !ok {
				if _, onMain := main.Files[name]; onMain {
					changed = append(changed, Change{File: name, Change: "deleted"})
				}
			}
		}
	}
	records, _ := ReadFolder(own, folder, nil)
	mainIDs := map[string]bool{}
	for _, r := range main.ADRs {
		if r.ID != nil {
			mainIDs[*r.ID] = true
		}
	}
	accepted := map[string]Acceptance{}
	for _, a := range t.Acceptances {
		accepted[a.ID] = a
	}
	for _, r := range records {
		r.Origin = "ticket"
		if r.ID != nil && mainIDs[*r.ID] {
			r.Problems = append(r.Problems, fmt.Sprintf("%s is already taken on the main branch; draft the proposal again for a free number", *r.ID))
		}
		switch status := r.StatusText(); status {
		case "accepted":
			if a, ok := accepted[r.IDText()]; !ok || a.Digest != r.Digest {
				r.Problems = append(r.Problems, "it says accepted, but no person accepted this text: a ticket writes its own ADR as proposed, "+
					"and only a person accepts it")
			}
		case "", "proposed":
		default:
			r.Problems = append(r.Problems, "a ticket's own ADR is written as proposed, not "+status)
		}
		r.Binding = r.StatusText() == "accepted" && len(r.Problems) == 0
	}
	v := View{Dir: folder, MainCommit: main.Commit, ADRs: append(append([]*Record{}, main.ADRs...), records...), Own: records, Changed: changed}
	v.Problems.Main = append([]string{}, main.Problems...)
	v.Problems.Ticket = []string{}
	for _, r := range records {
		for _, p := range r.Problems {
			v.Problems.Ticket = append(v.Problems.Ticket, r.File+": "+p)
		}
	}
	words := map[string]string{"changed": "this ticket's branch changes it", "deleted": "this ticket's branch deletes it",
		"number-taken": "the main branch has a different file under this name now"}
	for _, ch := range changed {
		v.Problems.Ticket = append(v.Problems.Ticket, ch.File+": "+words[ch.Change]+"; only people change an ADR, by pull request on the main branch")
	}
	return v, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sortStrings(keys)
	return keys
}

var decisionsRE = regexp.MustCompile(`(?m)^##\s+Engineering decisions\s*$`)
var nextHeadingRE = regexp.MustCompile(`(?m)^##\s`)

// TicketTopics are the words of a ticket's spec (title, requirements, invariants, scenario titles, from spec.json)
// and of its plan's engineering decisions: what a topic: item is matched against.
func TicketTopics(folder string) []string {
	var text []string
	var spec struct {
		Title        string `json:"title"`
		Requirements []struct {
			Text string `json:"text"`
		} `json:"functional_requirements"`
		Invariants []struct {
			Text string `json:"text"`
		} `json:"invariants"`
		Scenarios []struct {
			Title string `json:"title"`
		} `json:"scenarios"`
	}
	// A spec.json that cannot be read gives no words: the plan's words still count.
	if store.Read(filepath.Join(folder, "spec.json"), &spec) == nil {
		text = append(text, spec.Title)
		for _, r := range spec.Requirements {
			text = append(text, r.Text)
		}
		for _, r := range spec.Invariants {
			text = append(text, r.Text)
		}
		for _, s := range spec.Scenarios {
			text = append(text, s.Title)
		}
	}
	if plan, err := os.ReadFile(filepath.Join(folder, "plan.md")); err == nil {
		if loc := decisionsRE.FindIndex(plan); loc != nil {
			rest := plan[loc[1]:]
			// The section runs to the next '## ' heading.
			end := len(rest)
			if next := nextHeadingRE.FindIndex(rest); next != nil {
				end = next[0]
			}
			text = append(text, string(rest[:end]))
		}
	}
	return Words(strings.Join(text, "\n"))
}

// Drifted is one ADR that changed on the main branch after a ticket was planned.
type Drifted struct {
	ID     string  `json:"id"`
	Title  *string `json:"title"`
	Change string  `json:"change"` // "accepted after planning", "changed after planning" or "no longer accepted"
}

// Drift is the ADRs that changed on the main branch after a ticket was planned and concern it: accepted afterwards,
// changed afterwards, or no longer accepted. They bind tickets planned from now on; this one goes on as it was
// planned. Nothing for a ticket not yet planned. It only reads.
func Drift(ctx context.Context, project string, c config.ADR, t Ticket) ([]Drifted, error) {
	switch t.Stage {
	case "", "interview", "spec-open", "spec-ready":
		return nil, nil
	}
	if t.Planned.PlannedAt == "" {
		return nil, nil
	}
	planned := map[string]string{}
	for _, item := range t.Planned.PlannedUnder {
		if item.Origin != "ticket" {
			planned[item.ID] = item.Digest
		}
	}
	main, err := MainListing(ctx, project, c, "")
	if err != nil {
		return nil, err
	}
	var current []*Record
	still := map[string]bool{}
	for _, r := range main.ADRs {
		if r.Binding {
			current = append(current, r)
			still[r.IDText()] = true
		}
	}
	chosen := Select(current, Selection{Files: t.Planned.Files, AppType: t.AppType, Topics: TicketTopics(t.Folder), Named: t.Planned.Named, BindingOnly: true})
	var flags []Drifted
	for _, item := range chosen {
		title := ptr(Bounded(item.TitleText(), 120))
		if digest, ok := planned[item.IDText()]; !ok {
			flags = append(flags, Drifted{ID: item.IDText(), Title: title, Change: "accepted after planning"})
		} else if digest != item.Digest {
			flags = append(flags, Drifted{ID: item.IDText(), Title: title, Change: "changed after planning"})
		}
	}
	for _, id := range t.Planned.Applied {
		if _, ok := planned[id]; ok && !still[id] {
			flags = append(flags, Drifted{ID: id, Change: "no longer accepted"})
		}
	}
	return flags, nil
}

// DriftText is Drift in a sentence; "" when nothing changed.
func DriftText(flags []Drifted) string {
	if len(flags) == 0 {
		return ""
	}
	var named []string
	for i, f := range flags {
		if i == 6 {
			named = append(named, fmt.Sprintf("%d more", len(flags)-6))
			break
		}
		named = append(named, f.ID+" "+f.Change)
	}
	return fmt.Sprintf("Architecture decisions changed after this ticket was planned (%s). They apply to tickets planned from now on; "+
		"this ticket goes on under the ADRs it was planned with. An engineer may re-plan it.", strings.Join(named, "; "))
}
