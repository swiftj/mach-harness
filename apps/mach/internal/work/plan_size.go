package work

import (
	"fmt"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/store"
)

// How big a slice is (0.52.0). One slice is built per ticket and lands as one pull request, so a plan past the
// project's size for one review is said when it is checked, and, unless the project turns the stop off, waits for a
// person once before its build: build it as planned, or split the slice. MACH measures what the plan and the spec
// name; it never guesses lines.

// PlanSize is cell.json's "plan_size": what the plan checked last measures, which of the project's limits it passed,
// MACH's proposed split when it passed one, and a person's word that it is built as planned. Written by check-plan
// (the measures) and size-accept (Accepted); a re-plan keeps Accepted.
type PlanSize struct {
	Tasks        int `json:"tasks"`
	Files        int `json:"files"`         // every file the plan's file touch map and tasks name
	ProductFiles int `json:"product_files"` // those that are not test files, as the build station tells them apart
	TestFiles    int `json:"test_files"`
	// Requirements is the spec's functional requirements plus its invariants: what plan.size.requirements limits.
	Requirements           int           `json:"requirements"`
	FunctionalRequirements int           `json:"functional_requirements"`
	Invariants             int           `json:"invariants"`
	Scenarios              int           `json:"scenarios"`
	MatrixCases            int           `json:"matrix_cases"`
	At                     string        `json:"at"`
	Large                  []SizePassed  `json:"large"`          // the limits this plan passed when it was checked; empty for none
	Split                  []SplitPart   `json:"split,omitzero"` // MACH's proposal, when it passed one: never applied by itself
	Accepted               *SizeAccepted `json:"accepted,omitzero"`
	Rest                   store.Rest    `json:"-"`
}

// SizePassed is one limit a plan passed: the measure ("files", "tasks" or "requirements"), the plan's count and the
// project's limit.
type SizePassed struct {
	Measure string     `json:"measure"`
	Count   int        `json:"count"`
	Limit   int        `json:"limit"`
	Rest    store.Rest `json:"-"`
}

// SizeAccepted is a person's word that a large plan is built as planned, and the size they accepted. The ticket is not
// stopped for size again unless a later plan grows past it by half again.
type SizeAccepted struct {
	By           string     `json:"by"`
	At           string     `json:"at"`
	Via          string     `json:"via"` // terminal or floor
	ProductFiles int        `json:"product_files"`
	Tasks        int        `json:"tasks"`
	Requirements int        `json:"requirements"`
	Rest         store.Rest `json:"-"`
}

// SplitPart is one part of MACH's proposed split: the functional requirements it serves, the plan's tasks for them,
// and how many product files those tasks name.
type SplitPart struct {
	Part         int        `json:"part"`
	Requirements []string   `json:"requirements"`
	Tasks        []string   `json:"tasks"`
	ProductFiles int        `json:"product_files"`
	Rest         store.Rest `json:"-"`
}

// measureWords names each measure in a sentence.
var measureWords = map[string]string{"files": "files", "tasks": "tasks", "requirements": "requirements"}

// Passed is what this size passes of the project's limits now; a limit of 0 or less is off.
func (z *PlanSize) Passed(limits config.PlanSize) []SizePassed {
	passed := []SizePassed{}
	for _, m := range []struct {
		name         string
		count, limit int
	}{{"files", z.ProductFiles, limits.Files}, {"tasks", z.Tasks, limits.Tasks}, {"requirements", z.Requirements, limits.Requirements}} {
		if m.limit > 0 && m.count > m.limit {
			passed = append(passed, SizePassed{Measure: m.name, Count: m.count, Limit: m.limit})
		}
	}
	return passed
}

// Wide reports whether a limit is passed by a wide margin: twice the limit or more. MACH then recommends splitting.
func Wide(passed []SizePassed) bool {
	return slices.ContainsFunc(passed, func(p SizePassed) bool { return p.Limit > 0 && p.Count >= 2*p.Limit })
}

// Sentence is what a person is told of a plan past the project's size for one review, with its numbers and the
// limits it passed. "" when it passed none.
func (z *PlanSize) Sentence(passed []SizePassed) string {
	if len(passed) == 0 {
		return ""
	}
	said := fmt.Sprintf("This plan touches %d product %s in %d %s", z.ProductFiles, pluralWord(z.ProductFiles, "file", "files"), z.Tasks, pluralWord(z.Tasks, "task", "tasks"))
	var limits []string
	for _, p := range passed {
		if p.Measure == "requirements" {
			said += fmt.Sprintf(" for %d requirements", z.Requirements)
		}
		limits = append(limits, fmt.Sprintf("%d %s", p.Limit, measureWords[p.Measure]))
	}
	return said + ", past this project's size for one review (" + strings.Join(limits, ", ") + "). A slice this size makes a pull request a " +
		"person cannot review well."
}

// grown reports whether this size has grown past what a person accepted by half again, in any measure.
func (z *PlanSize) grown() bool {
	a := z.Accepted
	if a == nil {
		return true
	}
	past := func(now, then int) bool { return now*2 > then*3 }
	return past(z.ProductFiles, a.ProductFiles) || past(z.Tasks, a.Tasks) || past(z.Requirements, a.Requirements)
}

// SizeStop is the plan size this ticket's build waits on a person for, with the limits it passes now; nil when it
// does not wait. A small change, a factory-tuning or hardening ticket, and one a person accepted (unless its plan has
// grown by half again since) never wait; with plan.size.stop false nothing does.
func (t *Ticket) SizeStop(cell *Cell, cfg *config.Config) ([]SizePassed, *PlanSize) {
	z := cell.PlanSize
	if z == nil || cfg == nil || !cfg.Plan.Size.Stop || cell.OnLightPath() {
		return nil, nil
	}
	passed := z.Passed(cfg.Plan.Size)
	if len(passed) == 0 || !z.grown() {
		return nil, nil
	}
	labels := Labels(t.Project, t.ID)
	if contains(labels, tuningLabel) || contains(labels, hardeningLabel) {
		return nil, nil
	}
	return passed, z
}

// measurePlan is the size of a plan that passed its check. isTest tells the build station's test files apart.
func measurePlan(model *SpecModel, tasks []PlanTask, taskCount int, files []string, isTest func(string) bool, limits config.PlanSize, at string) *PlanSize {
	z := &PlanSize{Tasks: taskCount, Files: len(files), FunctionalRequirements: len(model.FunctionalRequirements), Invariants: len(model.Invariants),
		Scenarios: len(model.Scenarios), At: at}
	z.Requirements = z.FunctionalRequirements + z.Invariants
	if model.DecisionMatrix != nil {
		z.MatrixCases = len(model.DecisionMatrix.Cases)
	}
	for _, f := range files {
		if isTest(f) {
			z.TestFiles++
		}
	}
	z.ProductFiles = z.Files - z.TestFiles
	z.Large = z.Passed(limits)
	if len(z.Large) > 0 {
		parts := 2
		if Wide(z.Large) {
			parts = 3
		}
		var frs []string
		for _, r := range model.FunctionalRequirements {
			if r.ID != "" {
				frs = append(frs, r.ID)
			}
		}
		z.Split = proposeSplit(tasks, frs, isTest, parts)
	}
	return z
}

// proposeSplit groups the plan's tasks by the functional requirements they serve into at most parts parts, in the
// spec's order, each with about as many tasks. A task that names no functional requirement, or requirements of more
// than one part (contracts, invariants, shared code), stays in the first part, so every later part builds on it and
// each still works end to end. nil when the spec has fewer than two requirements to split by. A suggestion only.
func proposeSplit(tasks []PlanTask, frs []string, isTest func(string) bool, parts int) []SplitPart {
	parts = min(parts, len(frs))
	if parts < 2 {
		return nil
	}
	weight := map[string]int{}
	total := 0
	for _, task := range tasks {
		for _, id := range task.IDs {
			if contains(frs, id) {
				weight[id]++
				total++
			}
		}
	}
	group := map[string]int{}
	part, sum := 0, 0
	for i, id := range frs {
		left := len(frs) - i // requirements not yet placed, this one included
		if part < parts-1 && sum > 0 && (sum+weight[id] > total*(part+1)/parts || left <= parts-1-part) {
			part++
		}
		group[id] = part
		sum += weight[id]
	}
	out := make([]SplitPart, parts)
	files := make([]map[string]bool, parts)
	for i := range out {
		out[i] = SplitPart{Part: i + 1, Requirements: []string{}, Tasks: []string{}}
		files[i] = map[string]bool{}
	}
	for _, id := range frs {
		out[group[id]].Requirements = append(out[group[id]].Requirements, id)
	}
	for _, task := range tasks {
		at := -1
		for _, id := range task.IDs {
			g, ok := group[id]
			if !ok {
				continue
			}
			if at >= 0 && g != at {
				at = 0 // serves requirements of more than one part: the first part keeps it
				break
			}
			at = g
		}
		if at < 0 {
			at = 0
		}
		out[at].Tasks = append(out[at].Tasks, task.ID)
		for _, f := range task.Files {
			if !isTest(f) {
				files[at][f] = true
			}
		}
	}
	for i := range out {
		out[i].ProductFiles = len(files[i])
	}
	return slices.DeleteFunc(out, func(p SplitPart) bool { return len(p.Tasks) == 0 })
}

// measuredPlan measures a plan that passed its check and returns it with the sentence to say when it is large (""
// when it is not). The caller writes it, keeping a person's acceptance.
func (s *station) measuredPlan(c cliContext, t *Ticket, cell *Cell, model *SpecModel, text string, taskCount int, files []string) (*PlanSize, string, error) {
	cfg, err := t.Config()
	if err != nil {
		return nil, "", err
	}
	tasks, _, err := s.parsePlan(c, t.Project, text)
	if err != nil {
		return nil, "", err
	}
	tests := map[string]string{}
	if s.n.Tests != nil {
		tests = s.n.Tests(c, t, cell, files).Files
	}
	isTest := func(f string) bool { _, ok := tests[f]; return ok }
	z := measurePlan(model, tasks, taskCount, files, isTest, cfg.Plan.Size, t.Env.stamp())
	return z, z.Sentence(z.Large), nil
}

// sizeWaits is the sentence said after a large plan's sentence: whether its build waits for a person.
func (t *Ticket) sizeWaits(cell *Cell) string {
	cfg, err := t.Config()
	if err != nil {
		return ""
	}
	if passed, _ := t.SizeStop(cell, cfg); len(passed) > 0 {
		return fmt.Sprintf("Its build waits for a person once: build it as planned, or split the slice (mach decide %s).", t.ID)
	}
	return ""
}

func (s *station) sizeAccept() verb {
	return verb{name: "size-accept", args: "<ticket>", ticket: true, quiet: true,
		summary: "a person says a plan past the project's size for one review is built as planned",
		flags:   viaFlags("by", "the name of the person who decided"),
		run: func(c *cli.Call) (any, error) {
			if err := required(c, "by"); err != nil {
				return nil, err
			}
			f := fl(c)
			t, err := At(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			name, err := person(t.Env, f.str("by"), "Inside a supervised Factory execution nobody is here to decide that a large plan is built as "+
				"planned: a person decides it with /mach decide or in the Factory Floor.")
			if err != nil {
				return nil, err
			}
			where, err := via(f.str("via"))
			if err != nil {
				return nil, err
			}
			if !t.Started() {
				return nil, noCell(t.ID)
			}
			cell, err := t.Update(func(cell *Cell) error {
				if cell.PlanSize == nil {
					return refusal.Newf("no-plan-size", "%s's plan has not been measured, so there is no size to accept and nothing was recorded.", t.ID).
						Then(fmt.Sprintf("Plan it (mach %s), then decide.", t.ID))
				}
				if !cell.Stage.In(SpecReady, Planned) {
					return refusal.Newf("wrong-stage", "%s is '%s': its build has already started, so nothing waits for its size and nothing was recorded.", t.ID, cell.Stage)
				}
				z := cell.PlanSize
				z.Accepted = &SizeAccepted{By: Cut(name, 80), At: t.Env.stamp(), Via: where, ProductFiles: z.ProductFiles, Tasks: z.Tasks, Requirements: z.Requirements}
				return nil
			})
			if err != nil {
				return nil, err
			}
			a := cell.PlanSize.Accepted
			return answer(map[string]any{"status": "RECORDED", "ticket_id": t.ID, "accepted": a,
				"now": fmt.Sprintf("%s's word is recorded: %s is built as planned, %d product %s in %d %s. Its size does not stop it again unless a "+
					"later plan grows by half again.", a.By, t.ID, a.ProductFiles, pluralWord(a.ProductFiles, "file", "files"), a.Tasks, pluralWord(a.Tasks, "task", "tasks"))}), nil
		}}
}
