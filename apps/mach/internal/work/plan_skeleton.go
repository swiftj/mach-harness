package work

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mach/internal/slice"
)

// The plan skeleton (0.50.0): the frame of plan.md that follows from spec.json alone, written before the contract
// engineer starts so it fills in only what needs an engineer. It is in the format check-plan and the build station's
// plan reader accept: the header with what MACH knows, one [test] task for the decision matrix, one per scenario, every
// FR, INV and AC given to a [test] task, an [impl] stub after the tests it satisfies. What only the engineer can decide
// is a fill mark, "<fill: ...>", which check-plan names until it is replaced.

// FillMark starts every place the skeleton leaves to the engineer.
const FillMark = "<fill: "

// The fill marks. Their words never name a topic an ADR could apply by, and hold no '(' or ')', so a task line's
// trailing brackets stay its IDs.
const (
	fillAppType       = "<fill: web, cli, api, grpc, rest, desktop, mobile or library>"
	fillRisk          = "<fill: High, Medium or Low>"
	fillContractsLine = "<fill: the contract files, separated by commas, or None. with the reason>"
	fillTestCommand   = "<fill: the exact command that runs every test from the repository root>"
	fillTestFile      = "<fill: the test file>"
	fillChange        = "<fill: what changes>"
	fillFiles         = "<fill: the files it changes>"
	fillContracts     = "<fill: one line per contract file: its path, new or changed, the boundary it defines and the spec IDs it carries; or None. with the reason>"
	fillTouch         = "<fill: one row per file the tasks name, each file once: its path, create or modify, and the tasks>"
	fillDependencies  = "<fill: each package the plan adds, pinned to one version, on the task that first needs it; or None.>"
	fillDecisions     = "<fill: each technical choice the spec left open, with why; or None.>"
)

var fillRE = regexp.MustCompile(`<fill: [^<>\n]*>`)

// isFill reports whether a value is a fill mark the engineer has not replaced.
func isFill(s string) bool {
	return strings.HasPrefix(strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "`")), FillMark)
}

// PlanSpec is what the skeleton and the plan brief read of spec.json.
type PlanSpec struct {
	SliceID      string            `json:"slice_id"`
	Title        string            `json:"title"`
	Risk         *string           `json:"risk"`
	AppType      *string           `json:"app_type"`
	Invariants   []PlanSpecItem    `json:"invariants"`
	Requirements []PlanSpecItem    `json:"functional_requirements"`
	Scenarios    []PlanSpecItem    `json:"scenarios"`
	Effects      []slice.EffectRow `json:"effects"`
	Matrix       *struct {
		Rules []PlanSpecItem `json:"rules"`
		Cases []struct {
			ID   string `json:"id"`
			Rule string `json:"rule"`
		} `json:"cases"`
	} `json:"decision_matrix"`
}

// PlanSpecItem is a requirement, an invariant, a scenario or a decision-matrix rule, with the IDs it covers.
type PlanSpecItem struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Covers []string `json:"covers"`
}

// wanted is every FR, INV and AC the spec defines, in the spec's order: what a plan must give to [test] tasks.
func (s PlanSpec) wanted() []string {
	var ids []string
	for _, list := range [][]PlanSpecItem{s.Requirements, s.Invariants, s.Scenarios} {
		for _, item := range list {
			if item.ID != "" && !contains(ids, item.ID) {
				ids = append(ids, item.ID)
			}
		}
	}
	return ids
}

// SkeletonHeader is what MACH knows of the plan's header and its Tasks section's first lines; "" leaves a fill mark.
type SkeletonHeader struct {
	AppType     string
	Risk        string
	ADRs        []string
	TestCommand string
	Lanes       string // the lanes sentence, said under the test command
}

// skeletonTask is one task the skeleton writes.
type skeletonTask struct {
	kind, text string
	ids        []string
}

// skeletonTasks are the skeleton's tasks: the decision matrix's test and its [impl] stub, each scenario's test and its
// stub, then one test and stub for any requirement or invariant no rule and no scenario covers. An [impl] stub names
// only the FRs and ACs no earlier stub named, so no [impl] task waits on a later one to go green (UnreachableGreen).
func skeletonTasks(s PlanSpec) []skeletonTask {
	wanted := s.wanted()
	known := func(ids []string) []string {
		var out []string
		for _, id := range ids {
			if contains(wanted, id) && !contains(out, id) {
				out = append(out, id)
			}
		}
		return orderIDs(out, wanted)
	}
	var tasks []skeletonTask
	tested := map[string]bool{}
	made := map[string]bool{}
	// stub is the [impl] task after a test: the FRs and ACs it is the first to make pass, else the invariants it keeps.
	stub := func(what string, ids []string) {
		var own, kept []string
		for _, id := range ids {
			switch {
			case strings.HasPrefix(id, "INV-"):
				kept = append(kept, id)
			case !made[id]:
				own = append(own, id)
				made[id] = true
			}
		}
		if len(own) == 0 {
			own = kept
		}
		tasks = append(tasks, skeletonTask{kind: "impl", text: "Make " + what + " pass: " + fillChange + " — " + fillFiles, ids: own})
	}
	if m := s.Matrix; m != nil && len(m.Rules) > 0 {
		var covers, rules []string
		for _, r := range m.Rules {
			covers = append(covers, r.Covers...)
			rules = append(rules, r.ID)
		}
		ids := known(covers)
		text := fmt.Sprintf("The decision matrix: one table-driven test of %s, %d %s%s, each asserting its outcome, its exact message and its side "+
			"effects, a refusal changing nothing — %s", ruleWords(rules), len(m.Cases), pluralWord(len(m.Cases), "case", "cases"), caseWords(m.Rules, m.Cases), fillTestFile)
		tasks = append(tasks, skeletonTask{kind: "test", text: text, ids: ids})
		for _, id := range ids {
			tested[id] = true
		}
		stub("the decision matrix's rules", ids)
	}
	for _, sc := range s.Scenarios {
		if sc.ID == "" {
			continue
		}
		ids := append([]string{sc.ID}, known(sc.Covers)...)
		ids = slices.Compact(ids)
		title := scenarioTitle(sc.Title)
		text := "Scenario " + sc.ID
		if title != "" {
			text += ", " + title
		}
		text += ": one test of the whole journey, outside services simulated and time controlled — " + fillTestFile
		tasks = append(tasks, skeletonTask{kind: "test", text: text, ids: ids})
		for _, id := range ids {
			tested[id] = true
		}
		stub("scenario "+sc.ID, ids)
	}
	var rest []string
	for _, id := range wanted {
		if !tested[id] {
			rest = append(rest, id)
		}
	}
	if len(rest) > 0 {
		tasks = append(tasks, skeletonTask{kind: "test", text: "What no rule and no scenario covers: a test for each requirement and invariant named here — " + fillTestFile, ids: rest})
		stub("these requirements", rest)
	}
	return tasks
}

// orderIDs is ids in the order the spec defines them.
func orderIDs(ids, wanted []string) []string {
	out := slices.Clone(ids)
	slices.SortStableFunc(out, func(a, b string) int { return index(wanted, a) - index(wanted, b) })
	return out
}

func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

var ruleNumberRE = regexp.MustCompile(`^R(\d+)$`)

// ruleWords names the rules: "rules R1 to R5" when they run in order, else each.
func ruleWords(rules []string) string {
	if len(rules) == 1 {
		return "rule " + rules[0]
	}
	run := true
	for i, r := range rules {
		m := ruleNumberRE.FindStringSubmatch(r)
		if m == nil {
			run = false
			break
		}
		if n, _ := strconv.Atoi(m[1]); n != i+1 {
			run = false
			break
		}
	}
	if run && len(rules) > 2 {
		return "rules " + rules[0] + " to " + rules[len(rules)-1]
	}
	return "rules " + strings.Join(rules, ", ")
}

// caseWords names every case's ID, rule by rule: " (R1-1 to R1-8; R2-1 to R2-4; R5-1)".
func caseWords(rules []PlanSpecItem, cases []struct {
	ID   string `json:"id"`
	Rule string `json:"rule"`
}) string {
	byRule := map[string][]string{}
	var order []string
	for _, r := range rules {
		order = append(order, r.ID)
	}
	for _, c := range cases {
		if c.ID == "" {
			continue
		}
		if !contains(order, c.Rule) {
			order = append(order, c.Rule)
		}
		byRule[c.Rule] = append(byRule[c.Rule], c.ID)
	}
	var parts []string
	for _, r := range order {
		ids := byRule[r]
		switch {
		case len(ids) == 0:
		case len(ids) > 2 && consecutive(r, ids):
			parts = append(parts, ids[0]+" to "+ids[len(ids)-1])
		default:
			parts = append(parts, strings.Join(ids, ", "))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return ": " + strings.Join(parts, "; ")
}

// consecutive reports whether a rule's case IDs are <rule>-1, <rule>-2, ... in order.
func consecutive(rule string, ids []string) bool {
	for i, id := range ids {
		if id != rule+"-"+strconv.Itoa(i+1) {
			return false
		}
	}
	return true
}

var titleNoiseRE = regexp.MustCompile("[()<>`|\\[\\]]")

// scenarioTitle is a scenario's title as a task line can hold it: no brackets, backticks or em dashes, which the plan
// reader reads as structure.
func scenarioTitle(title string) string {
	title = titleNoiseRE.ReplaceAllString(title, "")
	title = strings.ReplaceAll(title, "—", ",")
	title = strings.Join(strings.Fields(title), " ")
	return strings.TrimRight(Cut(title, 100), " .,;:")
}

// RenderSkeleton is the plan skeleton's text, and how many tasks it holds.
func RenderSkeleton(s PlanSpec, h SkeletonHeader) (string, int) {
	or := func(value, fill string) string {
		if strings.TrimSpace(value) == "" {
			return fill
		}
		return value
	}
	title := strings.TrimSpace(s.SliceID + ": " + s.Title)
	adrs := "None."
	if len(h.ADRs) > 0 {
		adrs = strings.Join(h.ADRs, ", ")
	}
	command := fillTestCommand
	if h.TestCommand != "" {
		command = "`" + h.TestCommand + "`"
	}
	out := []string{"# Plan: " + title, "",
		"- **App type:** " + or(h.AppType, fillAppType),
		"- **Risk tier:** " + or(h.Risk, fillRisk),
		"- **Contracts:** " + fillContractsLine,
		"- **ADRs:** " + adrs, "",
		"## Contracts", "", "- " + fillContracts, "",
		"## Tasks", "", "Test command: " + command, ""}
	if h.Lanes != "" {
		out = append(out, h.Lanes, "")
	}
	tasks := skeletonTasks(s)
	for i, task := range tasks {
		line := fmt.Sprintf("- [ ] T%02d [%s] %s", i+1, task.kind, task.text)
		if len(task.ids) > 0 {
			line += " (" + strings.Join(task.ids, ", ") + ")"
		}
		out = append(out, line)
	}
	out = append(out, "", "## File touch map", "", "| File | Change | Tasks |", "|------|--------|-------|", "| "+fillTouch+" | | |", "",
		"## Dependencies", "", "- "+fillDependencies, "",
		"## Engineering decisions", "", "- "+fillDecisions, "")
	return strings.Join(out, "\n"), len(tasks)
}

// SkeletonTaskCount is how many tasks the skeleton of this spec holds, without writing it.
func SkeletonTaskCount(s PlanSpec) int { return len(skeletonTasks(s)) }
