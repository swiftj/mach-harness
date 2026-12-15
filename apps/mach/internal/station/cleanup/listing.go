package cleanup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

func ticketFolders(project string) []string {
	base := store.In(project).Tickets()
	entries, _ := os.ReadDir(base)
	var out []string
	for _, e := range entries {
		path := filepath.Join(base, e.Name())
		if !strings.HasPrefix(e.Name(), ".") && (isDir(path) || isLink(path)) {
			out = append(out, path)
		}
	}
	return out
}

// Orphan is a ticket's folder that looks finished or broken.
type Orphan struct {
	TicketID string   `json:"ticket_id"`
	Path     string   `json:"path"`
	Stage    *string  `json:"stage"`
	Reasons  []string `json:"reasons"`
	Suggest  string   `json:"suggest,omitzero"`
}

type Prunable struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Orphans is the answer of orphans.
type Orphans struct {
	DefaultBranch *string    `json:"default_branch"`
	Orphans       []Orphan   `json:"orphans"`
	Prunable      []Prunable `json:"prunable_worktrees"`
	Pruned        bool       `json:"pruned"`
	PrunableLeft  []Prunable `json:"prunable_worktrees_left,omitzero"`
	Note          string     `json:"note"`
}

func (o *Orphans) Words() string {
	var b strings.Builder
	for _, x := range o.Orphans {
		fmt.Fprintf(&b, "%s: %s\n", x.TicketID, strings.Join(x.Reasons, " "))
	}
	for _, p := range o.Prunable {
		fmt.Fprintf(&b, "Git still records %s (%s)\n", p.Path, p.Reason)
	}
	b.WriteString(o.Note)
	return b.String()
}

// prunable are worktrees under .factory/worktrees/ that Git still records but whose folder is gone.
func prunable(ctx context.Context, project string) []Prunable {
	found := []Prunable{}
	for _, w := range worktrees(ctx, project) {
		if w.isPrunable && inside(w.path, store.In(project).Tickets()) {
			found = append(found, Prunable{Path: w.path, Reason: or(w.prunable, "stale")})
		}
	}
	return found
}

// reopened reports whether the ticket's folder was put back by mach cleanup reopen and not cleaned up since.
func reopened(folder string) bool {
	events := (&work.Log{Dir: folder}).Events()
	for i := len(events) - 1; i >= 0; i-- {
		if e := events[i]; e.Type == work.GateEvaluated && e.Station == "cleanup" {
			gate, _ := e.Data["gate"].(string)
			if gate == "cleanup.reopen" {
				return true
			}
			if gate == "cleanup.run" && e.Data["outcome"] == "pass" {
				return false
			}
		}
	}
	return false
}

// ListOrphans lists, and never removes, tickets that look finished or broken; prune also drops Git's stale records of
// worktrees, touching no file.
func ListOrphans(ctx context.Context, project string, prune bool) (*Orphans, error) {
	name, refs := defaultBranch(ctx, project)
	out := &Orphans{DefaultBranch: ptr(name), Orphans: []Orphan{}}
	for _, folder := range ticketFolders(project) {
		id := filepath.Base(folder)
		o := Orphan{TicketID: id, Path: rel(project, folder), Reasons: []string{}}
		var info cellView
		readable := readJSON(filepath.Join(folder, "cell.json"), &info)
		switch {
		case isLink(folder):
			o.Reasons = append(o.Reasons, "The ticket's folder is a symbolic link; cleanup will not touch it.")
		case !ticketIDRE.MatchString(id):
			o.Reasons = append(o.Reasons, "The folder name is not a ticket ID.")
		case !readable:
			o.Reasons = append(o.Reasons, "No readable cell.json: not a ticket's folder, or a broken one. Inspect it by hand.")
		default:
			o.Stage = &info.Stage
			if info.Isolation == "worktree" {
				if !isDir(filepath.Join(folder, "repo")) {
					o.Reasons = append(o.Reasons, "cell.json says the ticket has a worktree, but repo/ is missing.")
				}
				// A ticket opened again after it landed, or sent back to its builder by a review that came after: its branch
				// is merged and that is expected while the review is settled. Neither finished nor broken (0.51.0).
				waiting := (info.Stage == "merged" && reopened(folder)) || (len(info.LandedBefore) > 0 && !slices.Contains(doneStages, info.Stage))
				if !waiting && info.Branch != "" && branchExists(ctx, project, info.Branch) && mergedInto(ctx, project, info.Branch, refs) != "" {
					if slices.Contains(doneStages, info.Stage) {
						o.Reasons = append(o.Reasons, fmt.Sprintf("The branch %s is merged into %s.", info.Branch, name))
					} else {
						o.Reasons = append(o.Reasons, fmt.Sprintf("The branch %s has nothing that is not in %s, but the stage is '%s': merged before approval, "+
							"or no work committed yet.", info.Branch, name, info.Stage))
					}
				}
			}
			if slices.Contains(doneStages, info.Stage) && len(o.Reasons) > 0 {
				o.Suggest = "mach cleanup plan " + id
			}
		}
		if len(o.Reasons) > 0 {
			out.Orphans = append(out.Orphans, o)
		}
	}
	out.Prunable = prunable(ctx, project)
	out.Note = "Nothing was removed."
	if prune {
		if err := gitx.At(project).Do(ctx, "worktree", "prune"); err != nil {
			return nil, refusal.Newf("prune-failed", "git worktree prune failed: %v", err)
		}
		out.Pruned, out.PrunableLeft = true, prunable(ctx, project)
		out.Note += " 'git worktree prune' dropped Git's stale records; no files were touched."
	}
	return out, nil
}

// TicketState is one ticket in status: its stage and whether its branch is merged.
type TicketState struct {
	TicketID  string  `json:"ticket_id"`
	SliceID   *string `json:"slice_id,omitzero"`
	Title     *string `json:"title,omitzero"`
	Stage     *string `json:"stage"`
	Isolation *string `json:"isolation,omitzero"`
	Branch    *string `json:"branch,omitzero"`
	Merged    *bool   `json:"merged"`
	Problem   string  `json:"problem,omitzero"`
}

// Status is the answer of status.
type Status struct {
	DefaultBranch *string       `json:"default_branch"`
	Cells         []TicketState `json:"cells"`
}

func (s *Status) Words() string {
	if len(s.Cells) == 0 {
		return "No tickets."
	}
	var b strings.Builder
	for _, c := range s.Cells {
		merged := "not known"
		if c.Merged != nil {
			merged = map[bool]string{true: "merged", false: "not merged"}[*c.Merged]
		}
		fmt.Fprintf(&b, "%s  %s  %s %s\n", c.TicketID, deref(c.Stage), merged, c.Problem)
	}
	return strings.TrimRight(b.String(), "\n")
}

// ListStatus is every ticket with its stage and whether its branch is merged.
func ListStatus(ctx context.Context, project string) *Status {
	name, refs := defaultBranch(ctx, project)
	out := &Status{DefaultBranch: ptr(name), Cells: []TicketState{}}
	for _, folder := range ticketFolders(project) {
		id := filepath.Base(folder)
		var info cellView
		if isLink(folder) || !readJSON(filepath.Join(folder, "cell.json"), &info) {
			problem := "no readable cell.json"
			if isLink(folder) {
				problem = "symbolic link"
			}
			out.Cells = append(out.Cells, TicketState{TicketID: id, Problem: problem})
			continue
		}
		st := TicketState{TicketID: id, SliceID: ptr(info.SliceID), Title: &info.Title, Stage: &info.Stage, Isolation: &info.Isolation, Branch: ptr(info.Branch)}
		if info.Branch != "" && len(refs) > 0 && branchExists(ctx, project, info.Branch) {
			st.Merged = boolPtr(mergedInto(ctx, project, info.Branch, refs) != "")
		}
		out.Cells = append(out.Cells, st)
	}
	return out
}
