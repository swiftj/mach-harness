package decide

import (
	"fmt"
	"strings"

	"mach/internal/factory/decide/explain"
	"mach/internal/work"
)

// A plan past the project's size for one review (0.52.0, state "large-slice"): its build waits for a person once.
// "Build it as planned" records their word (intent size-accept); "Split the slice" changes the slice's scope the way
// a person's decision always does, by an amendment that moves requirements to another slice (intent amend-open), or,
// where the project sends decisions about a Product Studio slice's scope to the product manager, by the question on
// the slice's issue (intent spec-question, then ask). MACH's proposed parts are shown, never applied by itself.

// PlanSizeFact is a large plan's size, as check-plan measured it, and the limits it passes now.
type PlanSizeFact struct {
	Tasks        int               `json:"tasks"`
	ProductFiles int               `json:"product_files"`
	TestFiles    int               `json:"test_files"`
	Requirements int               `json:"requirements"`
	Scenarios    int               `json:"scenarios"`
	MatrixCases  int               `json:"matrix_cases"`
	Passed       []work.SizePassed `json:"passed"`
	Wide         bool              `json:"wide"` // a limit passed twice over or more: MACH recommends splitting
	Said         string            `json:"said"`
}

// SplitFact is one part of MACH's proposed split.
type SplitFact struct {
	Part         int      `json:"part"`
	Requirements []string `json:"requirements"`
	Tasks        []string `json:"tasks"`
	ProductFiles int      `json:"product_files"`
}

// largeSlice is the situation and options of a ticket whose plan is too big for one review, and the rule that
// recommends splitting it ("" when neither choice is recommended).
func (l *lister) largeSlice(t *work.Ticket, facts *Situation) ([]Option, string) {
	id := t.ID
	cell, err := t.Cell()
	var passed []work.SizePassed
	var z *work.PlanSize
	if err == nil {
		passed, z = t.SizeStop(cell, l.cfg)
	}
	build := option("build-large", "Build it as planned", "MACH records your word, under your name, that this plan is built as it is; the "+
		"build starts, and its size does not stop the ticket again unless a later plan grows by half again.", "decide do "+id+" build-large", false)
	if z == nil {
		// It no longer waits for its size (a person's word, a setting, a new plan): the line carries it on.
		return []Option{runAgain(id, "The line reads the ticket's records again and carries it on from where they say it is.", "Check it again")}, ""
	}
	facts.PlanSize = &PlanSizeFact{Tasks: z.Tasks, ProductFiles: z.ProductFiles, TestFiles: z.TestFiles, Requirements: z.Requirements,
		Scenarios: z.Scenarios, MatrixCases: z.MatrixCases, Passed: passed, Wide: work.Wide(passed), Said: z.Sentence(passed)}
	for _, p := range first(z.Split, 3) {
		part := SplitFact{Part: p.Part, Requirements: []string{}, Tasks: []string{}, ProductFiles: p.ProductFiles}
		for _, r := range first(p.Requirements, 60) {
			part.Requirements = append(part.Requirements, explain.Clean(r, 20))
		}
		for _, task := range first(p.Tasks, 120) {
			part.Tasks = append(part.Tasks, explain.Clean(task, 20))
		}
		facts.Split = append(facts.Split, part)
	}
	split := splitOption(id, cell.FromStudio(), cell.FromStudio() && operatorDecisions(l.cfg) == "product-manager")
	if facts.PlanSize.Wide {
		return []Option{split, build}, "The plan is past the project's size for one review by twice or more, so splitting it gives pull requests a person can review well."
	}
	return []Option{build, split}, ""
}

// splitOption is splitting the slice: a person's amendment of its scope, or, where the product manager decides a
// Product Studio slice's scope, the question on its issue.
func splitOption(id string, fromStudio, toProductManager bool) Option {
	if toProductManager {
		return option("split", "Split the slice", "MACH sets this plan aside and posts its size and the proposed parts on the slice's issue as a "+
			"question for the product manager, who decides in Product Studio how to split it; the new revision is planned again.",
			"decide do "+id+" split", false)
	}
	told := ""
	if fromStudio {
		told = " The product manager is told on the slice's issue."
	}
	return option("split", "Split the slice", "Your decision, under your name, amends this slice's spec: the contract engineer moves the "+
		"requirements you name to another slice and plans this ticket again with what stays; you decide which move, and MACH's proposed parts "+
		"are only a suggestion."+told, fmt.Sprintf(`decide do %s split --reason "<which requirements move to another slice>"`, id), true)
}

// splitQuestion is the question posted for the product manager when a person chose to split a Product Studio slice.
func splitQuestion(name string, item *Ticket) string {
	q := fmt.Sprintf("%s chose to split this slice before it is built.", name)
	if z := item.Situation.PlanSize; z != nil && z.Said != "" {
		q = z.Said + " " + q
	}
	var parts []string
	for _, p := range item.Situation.Split {
		parts = append(parts, fmt.Sprintf("part %d: %s", p.Part, strings.Join(p.Requirements, ", ")))
	}
	if len(parts) > 0 {
		q += " MACH proposes " + strings.Join(parts, "; ") + "."
	}
	return q + " Which requirements stay in this slice, and which move to a new one?"
}
