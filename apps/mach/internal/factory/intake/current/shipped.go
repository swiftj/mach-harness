package current

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"mach/internal/config"
	"mach/internal/factory/intake/specs"
	"mach/internal/gitx"
	"mach/internal/slice"
	"mach/internal/station/verify"
	"mach/internal/work"
)

// InForce is a shipped rule in force, or not yet reconciled, with its text.
type InForce struct {
	Rule   string  `json:"rule"`
	Kind   string  `json:"kind"`
	EpicID *string `json:"epic_id"`
	Status string  `json:"status"` // "in force" or "not yet reconciled"
	Text   string  `json:"text"`
}

// Shipped is what has shipped at the integration branch's local head: every shipped rule, the rules in force with their
// text, the specs themselves, and notes on what could not be read. 0.38.1: shipped.read.
type Shipped struct {
	Commit  *string         `json:"commit"`
	Branch  *string         `json:"branch"`
	Rules   []Rule          `json:"rules"`
	InForce []InForce       `json:"in_force"`
	Notes   []string        `json:"notes"`
	Specs   map[string]Spec `json:"-"`
}

func empty(note, branch string) Shipped {
	s := Shipped{Rules: []Rule{}, InForce: []InForce{}, Notes: []string{note}, Specs: map[string]Spec{}}
	if branch != "" {
		s.Branch = &branch
	}
	return s
}

// Read is the shipped view of a project. It never fails: what cannot be read is an empty list and a note saying so.
func Read(ctx context.Context, project string) Shipped {
	if !gitx.At(project).Has(ctx, "rev-parse", "--git-dir") {
		return empty("This folder is not a Git repository, so no slice has shipped: the list of shipped rules is empty.", "")
	}
	cfg, err := config.Load(project)
	if err != nil {
		return empty(fmt.Sprintf("The shipped rules could not be read (the settings: %v), so the list is empty.", err), "")
	}
	source := specs.ReadIntegration(ctx, project, specs.NamedBranch(cfg))
	if source.Commit == "" {
		problems := source.Problems
		if len(problems) == 0 {
			problems = []string{"No integration branch was found."}
		}
		return empty(strings.Join(problems, " ")+" The list of shipped rules is empty.", source.Branch)
	}
	found, notes := ReadSpecs(ctx, project, source.Commit)
	view := Compile(found)
	if len(found) == 0 {
		notes = append(notes, fmt.Sprintf("There are no slice specs under specs/slices/ on '%s', so no rule has shipped yet.", source.Branch))
	}
	out := Shipped{Commit: &source.Commit, Branch: &source.Branch, Rules: view.Rules, InForce: []InForce{}, Specs: found}
	for _, e := range view.Epics {
		for _, it := range e.InForce {
			out.InForce = append(out.InForce, InForce{it.Rule, it.Kind, it.EpicID, "in force", it.Text})
		}
		for _, it := range e.NotYetReconciled {
			out.InForce = append(out.InForce, InForce{it.Rule, it.Kind, it.EpicID, "not yet reconciled", it.Text})
		}
	}
	slices.SortStableFunc(out.InForce, func(a, b InForce) int {
		sa, _, _ := strings.Cut(a.Rule, "/")
		sb, _, _ := strings.Cut(b.Rule, "/")
		if x, y := specs.Number(sa), specs.Number(sb); x != y {
			return x - y
		}
		return strings.Compare(a.Rule, b.Rule)
	})
	out.Notes = append(notes, source.Notes...)
	return out
}

// ForIntent is the intent station's need (work.Needs.ShippedRules): the shipped rules as its validator takes them.
func ForIntent(ctx context.Context, project string) work.Shipped {
	s := Read(ctx, project)
	out := work.Shipped{Commit: s.Commit, Branch: s.Branch, Rules: []work.ShippedRule{}, InForce: []work.InForceRule{}, Notes: s.Notes}
	for _, r := range s.Rules {
		row := slice.ShippedRule{Rule: r.Rule, InForce: ptr(r.InForce), SupersededBy: []slice.Supersedes{}}
		for _, by := range r.SupersededBy {
			row.SupersededBy = append(row.SupersededBy, slice.Supersedes{Effect: by.Effect, By: deref(by.By), SliceID: by.SliceID})
		}
		out.Rules = append(out.Rules, row)
	}
	for _, r := range s.InForce {
		out.InForce = append(out.InForce, work.InForceRule{Rule: r.Rule, Kind: r.Kind, EpicID: r.EpicID, Status: r.Status, Text: r.Text})
	}
	return out
}

// ForVerify is the verify station's need (verify.Needs.ShippedSpecs): every slice spec at the integration branch, and the
// rule IDs of each slice that a later shipped slice replaced or retired.
func ForVerify(ctx context.Context, project string) (verify.ShippedView, error) {
	s := Read(ctx, project)
	view := verify.ShippedView{Commit: deref(s.Commit), Branch: deref(s.Branch), Notes: s.Notes, Specs: map[string]verify.ShippedSpec{},
		NotInForce: map[string][]string{}}
	for id, spec := range s.Specs {
		view.Specs[id] = verify.ShippedSpec{Path: spec.Path, Text: spec.Text, EpicID: deref(spec.EpicID)}
	}
	for _, r := range s.Rules {
		if !r.InForce {
			view.NotInForce[r.SliceID] = append(view.NotInForce[r.SliceID], r.ID)
		}
	}
	return view, nil
}

// StudioRule is a shipped rule as Product Studio's shaping reads it (studio/shape ShippedRule).
type StudioRule struct {
	Rule    string
	InForce bool
	EpicID  *string
	Path    string
}

// ForStudio is Product Studio's need (shape.Needs.ShippedRules): the integration branch's commit, and every shipped rule
// with the path of the spec it came from.
func ForStudio(ctx context.Context, project string) (string, []StudioRule) {
	s := Read(ctx, project)
	var out []StudioRule
	for _, r := range s.Rules {
		out = append(out, StudioRule{Rule: r.Rule, InForce: r.InForce, EpicID: r.EpicID, Path: s.Specs[r.SliceID].Path})
	}
	return deref(s.Commit), out
}
