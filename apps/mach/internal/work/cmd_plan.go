package work

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/risk"
	"mach/internal/store"
	"mach/internal/workspace"
)

// The plan: its check (gate stage 2), and setting a plan and its build aside so the ticket is planned again, losing
// nothing.

var (
	reqRE          = regexp.MustCompile(`\b(?:FR|INV|AC)-\d{2,}\b`)
	planTaskRE     = regexp.MustCompile(`^\s*[-*+]\s+\[[ xX]\]\s+((?:R\d+-)?T\d+)\s+\[(test|impl|contract|refactor|docs)\]\s+(.*)$`)
	checklistRE    = regexp.MustCompile(`^\s*[-*+]\s+\[[ xX]\]\s+\S`)
	subheadingRE   = regexp.MustCompile(`^###\s+(.+?)\s*$`)
	trailingRE     = regexp.MustCompile(`\(([^()]*)\)\s*$`)
	afterMarkRE    = regexp.MustCompile(`(?i)\bafter\s+((?:R\d+-)?T\d+)\b`)
	adrIDRE        = regexp.MustCompile(`^ADR-\d{4}$`)
	appTypes       = []string{"web", "cli", "api", "grpc", "rest", "desktop", "mobile", "library"}
	planFields     = []string{"App type", "Risk tier", "Contracts", "ADRs"}
	planSections   = []string{"Contracts", "Tasks", "File touch map", "Engineering decisions"}
	laneParts      = [][2]string{{"before", "Before the lanes"}, {"lanes", "Lanes"}, {"after", "After the lanes"}}
	laneNameRE     = regexp.MustCompile(`^(?:L\d{1,3}|join)$`)
	tuningLabel    = "factory-tuning"
	hardeningLabel = "repo-hardening"
)

const (
	laneBranchPrefix = "mach-lane/"
)

// MaxLanes is build.max_lanes: a whole number of at least 1, else the default.
func MaxLanes(t *Ticket) int {
	if cfg, err := t.Config(); err == nil {
		if n := cfg.Build.MaxLanes; n >= 1 {
			return n
		}
	}
	return config.Default().Build.MaxLanes
}

type planTaskLine struct {
	id, kind string
	ids      []string
}

func parseTaskLine(line string) (planTaskLine, bool) {
	m := planTaskRE.FindStringSubmatch(line)
	if m == nil {
		return planTaskLine{}, false
	}
	return planTaskLine{m[1], m[2], unique(reqRE.FindAllString(m[3], -1))}, true
}

func unique(list []string) []string {
	var out []string
	for _, s := range list {
		if !contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// UnreachableGreen is the [impl] tasks the build station could never complete, read from the plan's own data. Once an
// [impl] task I is complete every test written before it passes, so a later [impl] task J that names an FR or AC whose
// tests all come before I claims work those tests still need: a plan defect. Invariants are not counted.
func UnreachableGreen(taskLines []string) []string {
	var tasks []planTaskLine
	for _, line := range taskLines {
		if t, ok := parseTaskLine(line); ok {
			tasks = append(tasks, t)
		}
	}
	var problems []string
	for j, task := range tasks {
		if task.kind != "impl" {
			continue
		}
		var order []string
		stranded := map[string][]string{}
		lastTest := map[string]string{}
		ids := append([]string{}, task.ids...)
		sort.Strings(ids)
		for _, id := range ids {
			if strings.HasPrefix(id, "INV-") {
				continue
			}
			last := -1
			for k := 0; k < j; k++ {
				if tasks[k].kind == "test" && contains(tasks[k].ids, id) {
					last = k
				}
			}
			if last < 0 {
				continue
			}
			for k := last + 1; k < j; k++ {
				if tasks[k].kind == "impl" {
					earlier := tasks[k].id
					if _, ok := stranded[earlier]; !ok {
						order = append(order, earlier)
					}
					stranded[earlier] = append(stranded[earlier], id)
					lastTest[earlier] = tasks[last].id
					break
				}
			}
		}
		for _, earlier := range order {
			problems = append(problems, fmt.Sprintf("%s [impl] implements %s, but every [test] task for them (the last is %s) comes before %s [impl]. "+
				"The build station completes %s only when the whole suite passes, and those tests cannot pass while they still need %s's files. Merge %s "+
				"and %s into one [impl] task, or move the tests that need %s after %s; if %s only keeps them working, do not name them on it",
				task.id, strings.Join(stranded[earlier], ", "), lastTest[earlier], earlier, earlier, task.id, earlier, task.id, task.id, earlier, task.id))
		}
	}
	return problems
}

// planTaskLines is the lines of the plan's Tasks section as the build station finds it.
func planTaskLines(text string) []string {
	var lines []string
	inside := false
	for _, line := range strings.Split(text, "\n") {
		if m := SectionRE.FindStringSubmatch(line); m != nil {
			inside = strings.EqualFold(m[1], "tasks")
			if inside {
				lines = append(lines, line)
			}
		} else if inside {
			lines = append(lines, line)
		}
	}
	return lines
}

type laneTask struct {
	id, kind, part, line string
	ids, after           []string
}

type laneReading struct {
	used     bool
	headings []string
	tasks    []laneTask
}

func partOf(title string) string {
	wanted := strings.ToLower(words(title))
	for _, p := range laneParts {
		if strings.ToLower(p[1]) == wanted {
			return p[0]
		}
	}
	return ""
}

// readLaneParts is the plan's parts and 'after' marks (M22), from the lines of '## Tasks'.
func readLaneParts(section []string) laneReading {
	var r laneReading
	part, fence := "", byte(0)
	for _, line := range section {
		if SectionRE.MatchString(line) {
			fence = 0
			continue
		}
		if m := FenceRE.FindStringSubmatch(line); m != nil {
			if fence == 0 {
				fence = m[1][0]
			} else if m[1][0] == fence {
				fence = 0
			}
			continue
		}
		if fence == 0 {
			if m := subheadingRE.FindStringSubmatch(line); m != nil {
				r.headings = append(r.headings, m[1])
				if p := partOf(m[1]); p != "" {
					part = p
				}
				continue
			}
		}
		if m := planTaskRE.FindStringSubmatch(line); m != nil {
			var after []string
			if b := trailingRE.FindStringSubmatch(m[3]); b != nil {
				for _, a := range afterMarkRE.FindAllStringSubmatch(b[1], -1) {
					if name := strings.ToUpper(a[1]); !contains(after, name) {
						after = append(after, name)
					}
				}
			}
			r.tasks = append(r.tasks, laneTask{id: m[1], kind: m[2], ids: unique(reqRE.FindAllString(m[3], -1)), part: part, after: after, line: line})
		}
	}
	known := false
	for _, h := range r.headings {
		known = known || partOf(h) != ""
	}
	if !known {
		for i := range r.tasks {
			r.tasks[i].part = "lanes"
		}
	}
	r.used = known
	for _, t := range r.tasks {
		r.used = r.used || len(t.after) > 0
	}
	return r
}

func namedFiles(id string, files map[string][]string) string {
	if names := files[id]; len(names) > 0 {
		var q []string
		for _, n := range names {
			q = append(q, "`"+n+"`")
		}
		return " (" + strings.Join(q, ", ") + ")"
	}
	return ""
}

// laneProblems is what check-plan refuses in a plan that uses the parts or 'after' marks. Never that the plan is one
// lane: that is right for a slice with one behaviour.
func laneProblems(r laneReading, files map[string][]string) []string {
	if !r.used {
		return nil
	}
	var problems []string
	order := []string{"before", "lanes", "after"}
	title := map[string]string{"before": "Before the lanes", "lanes": "Lanes", "after": "After the lanes"}
	var seen []string
	for _, h := range r.headings {
		part := partOf(h)
		switch {
		case part == "":
			problems = append(problems, fmt.Sprintf("'### %s' under '## Tasks' is not one of the plan's parts. Use only '### Before the lanes', '### Lanes' "+
				"and '### After the lanes', or remove the heading", h))
		case contains(seen, part):
			problems = append(problems, fmt.Sprintf("'### %s' appears twice under '## Tasks'. Each part comes once: put all of its tasks under one heading", h))
		default:
			latest := -1
			for _, e := range seen {
				latest = max(latest, index(order, e))
			}
			if len(seen) > 0 && index(order, part) < latest {
				problems = append(problems, fmt.Sprintf("'### %s' comes after '### %s'. The parts go in the order Before the lanes, Lanes, After the lanes: "+
					"move the heading and its tasks", h, title[seen[len(seen)-1]]))
			}
			seen = append(seen, part)
		}
	}
	position := map[string]int{}
	for i, t := range r.tasks {
		if t.part == "" {
			problems = append(problems, fmt.Sprintf("%s%s comes before the first part heading under '## Tasks'. When the plan has parts, every task is in one: "+
				"put %s under '### Before the lanes', '### Lanes' or '### After the lanes'", t.id, namedFiles(t.id, files), t.id))
		}
		position[t.id] = i
	}
	for i, t := range r.tasks {
		for _, name := range t.after {
			p, ok := position[name]
			switch {
			case !ok:
				problems = append(problems, fmt.Sprintf("%s says 'after %s', but the plan has no task %s. Name the earlier task whose work %s needs, or remove the mark", t.id, name, name, t.id))
			case p >= i:
				problems = append(problems, fmt.Sprintf("%s says 'after %s', but %s does not come before it. A task can only wait for an earlier one: move %s above %s, or remove the mark", t.id, name, name, name, t.id))
			case r.tasks[p].part == "after":
				problems = append(problems, fmt.Sprintf("%s says 'after %s', but %s is after the lanes, where tasks are built one at a time in plan order anyway. Remove the mark from %s", t.id, name, name, t.id))
			}
		}
	}
	made := map[string]bool{}
	for _, t := range r.tasks {
		if t.part == "before" && t.kind == "impl" {
			for _, id := range t.ids {
				made[id] = true
			}
		}
	}
	for _, t := range r.tasks {
		if t.part != "before" || t.kind != "test" {
			continue
		}
		var open []string
		for _, id := range t.ids {
			if !strings.HasPrefix(id, "INV-") && !made[id] {
				open = append(open, id)
			}
		}
		sort.Strings(open)
		_ = open // tests before the lanes whose code is in the lanes are the plan's ordinary shape now (tests first)
	}
	return problems
}

func (s *station) parsePlan(c cliContext, project, text string) ([]PlanTask, map[string][]string, error) {
	if s.n.ParsePlan == nil {
		return nil, nil, NotJoinedIn("the build station's plan reader")
	}
	tasks, touch, err := s.n.ParsePlan(c, project, text)
	if err != nil {
		return nil, nil, refusal.Newf("build-station-missing", "The build station could not read the plan's files: %v", err)
	}
	return tasks, touch, nil
}

// planFiles is every file the plan says it touches, as the build station reads the plan.
func (s *station) planFiles(c cliContext, project, text string) ([]string, error) {
	tasks, touch, err := s.parsePlan(c, project, text)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for name := range touch {
		seen[name] = true
	}
	for _, t := range tasks {
		for _, f := range t.Files {
			seen[f] = true
		}
	}
	var names []string
	for name := range seen {
		if name != "" {
			names = append(names, strings.TrimPrefix(name, "./"))
		}
	}
	sort.Strings(names)
	return unique(names), nil
}

func (s *station) refuseWithoutBaseline(c cliContext, t *Ticket) error {
	if s.n.ADR.BaselineStop == nil {
		return NotJoinedIn("the decision records' reader")
	}
	stop, err := s.n.ADR.BaselineStop(c, t.Project, Labels(t.Project, t.ID))
	if err != nil {
		return err
	}
	if stop != nil {
		return refusal.New("adr-baseline-missing", stop.Reason+" Planning starts once those decisions are on the main branch; until then the contract engineer is not "+
			"started and nothing is planned.")
	}
	return nil
}

func (s *station) checkPlan() verb {
	return verb{name: "check-plan", args: "<ticket>", ticket: true, changes: true, station: "plan", gate: "plan.check",
		summary: "gate stage 2: check plan.md and the contracts against spec.json",
		flags:   flagSet("no-commit!", "do not commit the contracts on the ticket's branch"),
		run:     s.runCheckPlan}
}

func (s *station) runCheckPlan(c *cli.Call) (any, error) {
	t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
	if err != nil {
		return nil, err
	}
	cell, err := t.Cell()
	if err != nil {
		return nil, err
	}
	if err := s.refuseWithoutBaseline(c, t); err != nil {
		return nil, err
	}
	log := t.Log()
	if cell.Stage.In(SpecReady, Planned) { // the plan station's first check opens its visit; later checks belong to it
		log.Enter("plan", map[string]any{"stage": cell.Stage})
	}
	work := t.Work(cell)
	if !isFile(t.Path("spec.json")) {
		msg := "spec.json is missing: the spec is not ready."
		if cell.Kind == KindSmall && cell.Stage.In(Grooming...) && cell.Widened != nil {
			msg += fmt.Sprintf(" This small change is a full slice now (%s): the interview carries on in full first.", cell.Widened.Reason)
		}
		return nil, refusal.New("spec-not-ready", msg).Then("Run 'mach intent finalize' first.")
	}
	if text, err := readText(filepath.Join(work, Val(cell.SpecPath))); err != nil || textSHA(text) != cell.SpecSHA256 {
		return nil, refusal.New("spec-changed", "The slice spec changed after it was finalized.").Then("Run 'mach intent finalize' again, then redo the plan.")
	}
	var model SpecModel
	if err := store.Read(t.Path("spec.json"), &model); err != nil {
		return nil, err
	}
	text, err := readText(t.Path("plan.md"))
	if err == nil {
		// The file touch map follows from the tasks' own lines: MACH writes it where the engineer left the mark.
		if filled, ok := FillTouchMap(text, work); ok {
			if werr := store.WriteFile(t.Path("plan.md"), []byte(filled), 0o644); werr == nil {
				text = filled
			}
		}
	}
	if err != nil {
		return nil, refusal.Newf("plan-missing", "%s is missing.", t.Path("plan.md"))
	}
	problems := Leftover(text)
	problems = append(problems, adr.DiagramProblems(text, "plan.md")...)
	sections := MarkdownSections(text)
	header := Fields(sections[""])
	for _, name := range planFields {
		if header[name] == "" {
			problems = append(problems, fmt.Sprintf("missing header line '- **%s:** ...'", name))
		}
	}
	for _, name := range planSections {
		if lines, ok := sections[name]; !ok {
			problems = append(problems, fmt.Sprintf("missing section '## %s'", name))
		} else if !HasContent(lines) {
			problems = append(problems, fmt.Sprintf("'## %s' is empty; write '- None.' if nothing applies", name))
		}
	}
	// A field the skeleton left as a fill mark is named once, by the leftover check above, and checked once filled.
	appType := strings.ToLower(strings.Trim(header["App type"], "`"))
	if header["App type"] != "" && !isFill(header["App type"]) && !contains(appTypes, appType) {
		problems = append(problems, "'App type' must be one of: "+strings.Join(appTypes, ", "))
	}
	risk := header["Risk tier"]
	if isFill(risk) {
		risk = ""
	}
	if risk != "" && !contains(riskTiers, risk) {
		problems = append(problems, "'Risk tier' must be High, Medium or Low")
	} else if risk != "" && cell.Risk != nil && index(riskTiers, risk) > index(riskTiers, *cell.Risk) {
		problems = append(problems, planLowerProblem(cell, risk))
	}
	contracts := []string{}
	raw := header["Contracts"]
	mainHead := gitx.At(c.Project).Head(c)
	if raw != "" && !isFill(raw) && !strings.HasPrefix(strings.ToLower(raw), "none") {
		for _, item := range strings.Split(raw, ",") {
			if item = strings.Trim(strings.TrimSpace(item), "`"); item != "" {
				contracts = append(contracts, item)
			}
		}
		for _, item := range contracts {
			target := filepath.Join(work, item)
			if rel, err := filepath.Rel(work, filepath.Clean(target)); err != nil || strings.HasPrefix(rel, "..") {
				problems = append(problems, fmt.Sprintf("contract '%s' must be a path inside the ticket's working folder", item))
			} else if !isFile(target) {
				problems = append(problems, fmt.Sprintf("contract '%s' is listed but does not exist under %s", item, work))
			} else if cell.Isolation == "worktree" && contains(riskTiers, risk) && risk != "High" && mainHead != "" && cell.PersonTier() == nil &&
				gitx.At(work).Has(c, "cat-file", "-e", mainHead+":"+item) && t.riskContract(c, cell, item) {
				// A contract already in the project's own folder is something other work depends on. A person who lowered
				// the tier has judged that already; a .d.ts its package does not publish is nobody's contract.
				problems = append(problems, fmt.Sprintf("contract '%s' already exists in the project's own folder; changing an existing contract makes the ticket High risk, so 'Risk tier' must be High", item))
			}
		}
	} else if strings.ToLower(strings.TrimSpace(strings.TrimRight(raw, "."))) == "none" {
		problems = append(problems, "'Contracts: None.' needs a reason, such as 'None. This slice changes no boundary.'")
	}
	tasksText := strings.Join(sections["Tasks"], "\n")
	wanted := model.Wanted()
	if !contains(Labels(t.Project, t.ID), hardeningLabel) {
		tasks, _, err := s.parsePlan(c, t.Project, text)
		if err != nil {
			return nil, err
		}
		tested := map[string]bool{}
		for _, task := range tasks {
			if task.Kind == "test" {
				for _, id := range task.IDs {
					tested[id] = true
				}
			}
		}
		var untested []string
		for _, id := range wanted {
			if !tested[id] {
				untested = append(untested, id)
			}
		}
		if len(untested) > 0 {
			way := "take it out of the spec on a person's word and finalize the spec again (mach intent finalize)"
			if cell.FromStudio() {
				way = "raise it as a question about the spec (mach intent spec-question), so a person can move it to another slice or drop it, and the spec is amended on their decision"
			}
			problems = append(problems, fmt.Sprintf("these IDs from the spec are given to no [test] task: %s. The build finishes only when a test names every FR, "+
				"INV and AC in the spec, so this plan could never finish. Give each to a [test] task, in that task's IDs; or, if one does not belong in this slice, %s",
				strings.Join(untested, ", "), way))
		}
	}
	var unknown []string
	for _, id := range unique(reqRE.FindAllString(tasksText, -1)) {
		if !contains(wanted, id) {
			unknown = append(unknown, id)
		}
	}
	sort.Strings(unknown)
	if len(unknown) > 0 {
		problems = append(problems, "tasks name IDs the spec does not define: "+strings.Join(unknown, ", "))
	}
	var taskLines []string
	for _, line := range sections["Tasks"] {
		if checklistRE.MatchString(line) {
			taskLines = append(taskLines, line)
		}
	}
	if len(taskLines) == 0 {
		problems = append(problems, "'## Tasks' needs at least one checklist item, such as '- [ ] T01 [test] ...'")
	} else if !strings.Contains(taskLines[0], "[test]") && !strings.Contains(taskLines[0], "[contract]") {
		problems = append(problems, "the first task must be a [test] task, or the [contract] task that creates the stubs the tests call: tests are written before implementation")
	}
	// Tests first (0.50.6): a code task is completed when its own tests pass, with the tests of code still to come
	// failing as expected, so a plan may put every test before any code and no order of tasks is refused for it.
	lanePlan, err := s.planLanes(c, t, text, &problems, true)
	if err != nil {
		return nil, err
	}
	files, err := s.planFiles(c, t.Project, text)
	if err != nil {
		return nil, err
	}
	{
		var named []string
		for _, f := range append(append([]string{}, files...), contracts...) {
			if workspace.Protected(f) && !contains(named, f) {
				named = append(named, f)
			}
		}
		sort.Strings(named)
		if len(named) > 0 {
			list := strings.Join(named[:min(5, len(named))], ", ")
			if len(named) > 5 {
				list += fmt.Sprintf(" and %d more", len(named)-5)
			}
			problems = append(problems, "the plan changes "+list+", which is Claude Code configuration that a ticket's workspace never holds, so a person makes that change outside the factory")
		}
	}
	problems = append(problems, DependencyProblems(text)...)
	decisions, err := s.planADRs(c, t, cell, header, text, appType, files, &problems)
	if err != nil {
		return nil, err
	}
	if len(problems) > 0 {
		code := "plan-invalid"
		log.Gate("plan", "plan.check", "refuse", &code, false, map[string]any{"errors": len(problems)})
		var lines []string
		for _, p := range problems {
			lines = append(lines, "plan.md: "+p)
		}
		return nil, &refusal.Refusal{Code: "plan-invalid", Message: fmt.Sprintf("%d error(s):\n%s", len(problems), strings.Join(lines, "\n")),
			Next: "Fix plan.md and run check-plan again."}
	}
	var proposed []string
	for _, p := range decisions.record.Proposed {
		proposed = append(proposed, p.File)
	}
	planned := risk
	risk = planTier(cell, planned) // a person's tier holds where the plan asks for no more than they lowered it from
	if cell.OnLightPath() {
		if stopped, err := s.smallAfterPlan(c, t, cell, text, contracts, risk, appType, proposed, files); stopped != nil || err != nil {
			return stopped, err
		}
	}
	if err := keepADRCopies(t, decisions.copies); err != nil {
		return nil, err
	}
	var high []HighRiskFile
	if risk == "High" {
		high = t.highFiles(c, appType, append(append([]string{}, files...), contracts...))
	}
	size, sizeSaid, err := s.measuredPlan(c, t, cell, &model, text, len(taskLines), files)
	if err != nil {
		return nil, err
	}
	var unused *Decision
	cell, err = t.Update(func(fresh *Cell) error {
		fresh.AppType, fresh.Contracts, fresh.Stage, fresh.ADRs = Str(appType), contracts, Planned, decisions.record
		if fresh.PlanSize != nil {
			size.Accepted = fresh.PlanSize.Accepted // a person's word holds over a re-plan
		}
		fresh.PlanSize = size
		t.recordPlanRisk(fresh, planned, risk, high)
		fresh.ADRConflict = nil
		// A person's decision the contract engineer did not need to amend the spec for: the plan carries it.
		unused, fresh.AmendmentOpen = fresh.AmendmentOpen, nil
		return nil
	})
	if err != nil {
		return nil, err
	}
	if Val(model.Risk) != risk || Val(model.AppType) != appType {
		// The exported spec follows the plan, so every reader sees one risk tier and app type.
		export := map[string]any{}
		if err := store.Read(t.Path("spec.json"), &export); err == nil {
			export["risk"], export["app_type"] = risk, appType
			if err := store.Write(t.Path("spec.json"), export); err != nil {
				return nil, err
			}
		}
	}
	log.Gate("plan", "plan.check", "pass", nil, false, nil)
	log.Exit("plan", map[string]any{"outcome": "planned", "stage": Planned, "app_type": appType, "risk": risk, "contracts": len(contracts),
		"tasks": len(taskLines), "adrs": len(decisions.record.Named), "adrs_proposed": len(proposed)})
	message := fmt.Sprintf("contract(%s): boundary contracts", Val(cell.SliceID))
	if len(proposed) > 0 {
		message += " and proposed ADRs"
	}
	var say []string
	if said := t.commitPaths(c, cell, append(append([]string{}, contracts...), proposed...), message+" ["+t.ID+"]", fl(c).bool("no-commit")); said != "" {
		say = append(say, said)
	}
	var proposedIDs, excepted []string
	for _, p := range decisions.record.Proposed {
		proposedIDs = append(proposedIDs, p.ID)
	}
	for _, e := range cell.ADRExceptions {
		excepted = append(excepted, e.ADR)
	}
	out := map[string]any{"status": "PLANNED", "app_type": appType, "risk": risk, "contracts": contracts, "tasks": len(taskLines),
		"adrs": map[string]any{"named": decisions.record.Named, "applied": decisions.record.Applied, "proposed": orEmpty(proposedIDs), "exceptions": orEmpty(excepted)}}
	if cell.RiskReason != nil {
		out["risk_reason"] = cell.RiskReason
		say = append(say, cell.RiskWords())
	}
	if planned != risk {
		out["risk_held"] = fmt.Sprintf("plan.md says %s; a person set the tier to %s, and that holds.", planned, risk)
	}
	if risk == "High" && len(proposedIDs) > 0 {
		out["waits_for_acceptance"] = proposedIDs
		out["next"] = "This High-risk ticket proposes a new ADR: the build waits until an engineer accepts it (mach intent adr-accept, on their word)."
	}
	if lanePlan != nil {
		out["lanes"] = lanePlan
	}
	out["plan_size"] = size
	if sizeSaid != "" {
		// A slice past the project's size for one review is said while it is still cheap to split: before anything is built.
		if waits := t.sizeWaits(cell); waits != "" {
			sizeSaid += " " + waits
		}
		out["size"] = sizeSaid
		say = append(say, sizeSaid)
	}
	if unused != nil {
		out["amendment_cleared"] = map[string]any{"by": unused.By, "at": unused.At,
			"note": "The person's decision changed nothing in the spec, so it was not made an amendment: the plan carries it."}
	}
	return answer(out, say...), nil
}

func orEmpty[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

var (
	headingRE = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)
	FenceRE   = regexp.MustCompile("^\\s*(```|~~~)")
)

// planLanes adds what the plan's parts and 'after' marks get wrong, and each lane's own unreachable green, and returns
// the lane plan for PLANNED when build.max_lanes is above 1. A plan without the parts or marks is checked as before.
func (s *station) planLanes(c cliContext, t *Ticket, text string, problems *[]string, checkLanes bool) (*LanePlan, error) {
	parts := readLaneParts(planTaskLines(text))
	if !parts.used {
		return nil, nil
	}
	tasks, touch, err := s.parsePlan(c, t.Project, text)
	if err != nil {
		return nil, err
	}
	files := map[string][]string{}
	for _, task := range tasks {
		files[task.ID] = task.Files
	}
	own := laneProblems(parts, files)
	*problems = append(*problems, own...)
	if len(own) > 0 {
		return nil, nil
	}
	if s.n.LanePlan == nil {
		return nil, NotJoinedIn("the build station's lane planner")
	}
	plan, err := s.n.LanePlan(text, tasks, touch)
	if err != nil || plan == nil {
		return nil, err
	}
	if checkLanes {
		lineOf := map[string]string{}
		for _, task := range parts.tasks {
			lineOf[task.id] = task.line
		}
		for _, lane := range plan.Lanes {
			var lines []string
			for _, id := range lane.Tasks {
				if l, ok := lineOf[id]; ok {
					lines = append(lines, l)
				}
			}
			_ = lines // each lane's code is judged by its own tests (tests first), so no order within a lane is refused
		}
	}
	if MaxLanes(t) > 1 {
		return plan, nil
	}
	return nil, nil
}

// smallAfterPlan is what only a plan can show of a small change. A ticket a rule says is no longer small: an engineer's
// own goes back to the interview in full, a Product Studio slice stops with the product manager's question. Returns
// the answer when it stopped, nil when it is still small.
func (s *station) smallAfterPlan(c cliContext, t *Ticket, cell *Cell, text string, contracts []string, tier, appType string, proposed, files []string) (any, error) {
	cfg, err := t.Config()
	if err != nil {
		return nil, err
	}
	limits, _ := SmallLimits(cfg)
	rule := risk.For(c, t.Project, appType, cfg)
	var existing []string
	if mainHead := gitx.At(t.Project).Head(c); cell.Isolation == "worktree" && mainHead != "" {
		for _, item := range contracts {
			if gitx.At(t.Work(cell)).Has(c, "cat-file", "-e", mainHead+":"+item) && risk.Contract(item, rule.Facts.PublishedTypes) {
				existing = append(existing, item)
			}
		}
	}
	found := JudgePlanBy(files, existing, proposed, rule.File, limits)
	if found.Small && tier == risk.High {
		found = VerdictOf([]string{"risk"}, limits)
		found.HighRisk = []HighRiskFile{}
	}
	if found.Small {
		return nil, nil
	}
	kept, err := t.keepPlanAside(cell, found.Sentence, false)
	if err != nil {
		return nil, err
	}
	log := t.Log()
	if cell.FromStudio() {
		var question *SpecQuestion
		if _, err := t.Update(func(fresh *Cell) error {
			fresh.Replans = cell.Replans
			question = stopForProduct(t, fresh, found)
			return nil
		}); err != nil {
			return nil, err
		}
		code := "spec-question"
		log.Gate("plan", "plan.spec", "refuse", &code, false, nil)
		return answer(map[string]any{"status": "STOPPED", "ticket_id": t.ID, "small_change": map[string]any{"verdict": found, "plan_kept": kept},
			"spec_question": question, "next": "Stop: this slice is not a small change. Nothing has been sent anywhere yet: a person has MACH post the question " +
				"on the slice's issue (mach decide shows how). The product manager reopens it as a full slice in Product Studio, and its new revision is planned again then."}), nil
	}
	widened := Widening(found, t.Env.stamp(), "check-plan")
	if _, err := t.Update(func(fresh *Cell) error {
		fresh.Replans, fresh.Widened, fresh.Stage = cell.Replans, widened, SpecOpen
		return nil
	}); err != nil {
		return nil, err
	}
	os.Remove(t.Path("spec.json"))
	log.Exit("plan", map[string]any{"outcome": "widened", "stage": SpecOpen})
	return answer(map[string]any{"status": "WIDENED", "ticket_id": t.ID, "stage": SpecOpen, "widened": widened, "high_risk": found.HighRisk, "plan_kept": kept,
		"next": found.Sentence + " It is no longer a small change, so it goes back to the interview in full (references/interview-method.md), with every answer " +
			"kept; nothing has been built. Then the spec is finalized again and planned again."}), nil
}

// nextReplan is the number of the next set-aside plan under plan-history/.
func (t *Ticket) nextReplan() int {
	entries, _ := os.ReadDir(t.Path("plan-history"))
	n := 0
	for _, e := range entries {
		if v, err := strconv.Atoi(e.Name()); err == nil && v > n {
			n = v
		}
	}
	return n + 1
}

// keepPlanAside keeps an unbuilt plan on record in plan-history/<n>/, as a re-plan keeps it. Nothing has been built, so
// nothing is lost. cell.Replans is set; the caller writes it. nil when there was no plan.
func (t *Ticket) keepPlanAside(cell *Cell, reason string, fromPlanned bool) (map[string]any, error) {
	if !isFile(t.Path("plan.md")) {
		return nil, nil
	}
	number := t.nextReplan()
	keep := t.Path("plan-history", strconv.Itoa(number))
	if err := os.MkdirAll(keep, 0o755); err != nil {
		return nil, err
	}
	if err := os.Rename(t.Path("plan.md"), filepath.Join(keep, "plan.md")); err != nil {
		return nil, err
	}
	if exists(t.Path(notesDir)) { // the scouts' notes were about this plan
		_ = os.Rename(t.Path(notesDir), filepath.Join(keep, notesDir))
	}
	from := string(cell.Stage)
	if fromPlanned {
		from = string(Planned)
	}
	if err := store.Write(filepath.Join(keep, "replan.json"), map[string]any{"replan": number, "at": t.Env.stamp(), "reason": reason, "from_stage": from,
		"kept": []string{"plan.md"}, "reset": nil, "automatic": true}); err != nil {
		return nil, err
	}
	cell.Replans = number
	return map[string]any{"replan": number, "kept_in": keep, "reason": reason}, nil
}

func (s *station) replan() verb {
	return verb{name: "replan", args: "<ticket>", ticket: true, changes: true, station: "plan", gate: "plan.replan",
		summary: "return a planned or building ticket to spec-ready to plan it again, or say what a spec-ready ticket's plan must answer; only on a person's instruction",
		flags:   viaFlags("reason", "why the plan is wrong", "by", "the name of the person who decided"),
		run: func(c *cli.Call) (any, error) {
			f := fl(c)
			reason := strings.TrimSpace(f.str("reason"))
			if reason == "" {
				return nil, refusal.New("reason-missing", "--reason is required: say why the plan is wrong.")
			}
			where, err := via(f.str("via"))
			if err != nil {
				return nil, err
			}
			by := words(f.str("by"))
			if by == "" {
				by = "a person"
			}
			who := map[string]any{"by": by, "recorded_by": recordedVia[where]}
			t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			cell, err := t.Cell()
			if err != nil {
				return nil, err
			}
			if cell.Stage == SpecReady && cell.ADRConflict != nil {
				return s.replanAfterADR(c, t, cell, reason, by, recordedVia[where])
			}
			if cell.Stage == SpecReady {
				// Nothing is planned yet: the person's word is what the next plan is written to. It replaces the reason of
				// a re-plan just made, so a changed mind costs no plan written to the earlier one.
				return t.planTo(cell, reason, who)
			}
			if !cell.Stage.In(replanStages...) {
				return nil, refusal.Newf("wrong-stage", "A ticket is planned again from spec-ready up to a person's approval; %s is '%s', so the change goes in a new ticket.", t.ID, cell.Stage)
			}
			stage := cell.Stage
			done, err := t.setAsideBuild(c, cell, reason, stage, "replanned", who)
			if err != nil {
				return nil, err
			}
			cell.Stage = SpecReady
			if _, err := t.Update(func(fresh *Cell) error { *fresh = *cell; return nil }); err != nil {
				return nil, err
			}
			t.Log().Enter("plan", map[string]any{"stage": SpecReady, "replanned": true})
			out := done.answer(reason)
			out["status"], out["ticket_id"], out["stage"] = "REPLANNED", t.ID, SpecReady
			out["next"] = strings.Join(append([]string{"plan: the contract engineer writes a new plan.md and 'mach intent check-plan' checks it."}, done.told...), " ")
			return answer(out), nil
		}}
}

// PlanWord is one thing a person said the next plan must answer: a re-plan's reason, or a word given while the ticket
// waited to be planned. Earlier is what the same record said before the person changed it, oldest first.
type PlanWord struct {
	Replan  int
	Reason  string
	By      string
	At      string
	Earlier []string
}

// PlanWords are a ticket's PlanWord records (plan-history/<n>/replan.json), oldest first. One MACH wrote by itself
// when it set an unbuilt plan aside for a person's decision about the slice ("automatic") is left out: the decision
// is in the spec.
func (t *Ticket) PlanWords() []PlanWord {
	var words []PlanWord
	for n := 1; n < t.nextReplan(); n++ {
		var rec struct {
			Reason    string `json:"reason"`
			By        string `json:"by"`
			At        string `json:"at"`
			Automatic bool   `json:"automatic"`
			Earlier   []struct {
				Reason string `json:"reason"`
			} `json:"earlier_reasons"`
		}
		if store.Read(t.Path("plan-history", strconv.Itoa(n), "replan.json"), &rec) != nil || rec.Automatic || strings.TrimSpace(rec.Reason) == "" {
			continue
		}
		w := PlanWord{Replan: n, Reason: strings.TrimSpace(rec.Reason), By: rec.By, At: rec.At}
		for _, e := range rec.Earlier {
			w.Earlier = append(w.Earlier, strings.TrimSpace(e.Reason))
		}
		words = append(words, w)
	}
	return words
}

// planTo records what a person says the next plan must answer, while the ticket is spec-ready. Where the newest
// record is a re-plan's, its reason is replaced and the earlier one kept beside it; else a record is made with
// nothing set aside. Nothing is built or planned, so nothing else changes.
func (t *Ticket) planTo(cell *Cell, reason string, who map[string]any) (any, error) {
	number := t.nextReplan() - 1
	name := t.Path("plan-history", strconv.Itoa(number), "replan.json")
	record := map[string]any{}
	replaced := false
	if number > 0 && store.Read(name, &record) == nil && record["automatic"] != true {
		earlier, _ := record["earlier_reasons"].([]any)
		record["earlier_reasons"] = append(earlier, map[string]any{"reason": record["reason"], "at": record["at"], "by": record["by"]})
		replaced = true
	} else {
		number = t.nextReplan()
		name = t.Path("plan-history", strconv.Itoa(number), "replan.json")
		record = map[string]any{"replan": number, "from_stage": SpecReady, "kept": []string{}, "reset": nil}
	}
	record["reason"], record["at"] = reason, t.Env.stamp()
	merge(record, who)
	if err := store.Write(name, record); err != nil {
		return nil, err
	}
	if _, err := t.Update(func(fresh *Cell) error { fresh.Replans = max(fresh.Replans, number); return nil }); err != nil {
		return nil, err
	}
	out := map[string]any{"status": "PLAN-TO", "ticket_id": t.ID, "stage": SpecReady, "replan": number, "reason": reason, "replaced": replaced,
		"next": "plan: the contract engineer writes plan.md to this reason, which the plan brief gives it, and 'mach intent check-plan' checks it."}
	return answer(out), nil
}

// planAgain sets a plan written for the slice aside because a person's decision changes the slice: an unaccepted
// plan.md is kept on record; a planned or building ticket is set aside as a re-plan sets it aside and returns to
// spec-ready. Refused where a re-plan is refused. Changes cell; the caller writes it. nil when there was no plan.
func (s *station) planAgain(c cliContext, t *Ticket, cell *Cell, reason, code string, who map[string]any) (map[string]any, error) {
	switch {
	case cell.Stage == SpecReady:
		return t.keepPlanAside(cell, reason, false)
	case cell.Stage.In(Grooming...):
		return nil, refusal.Newf("wrong-stage", "%s's spec is still being written ('%s'), so there is nothing to amend yet: the decision goes into the spec before "+
			"it is finalized. Once the ticket is spec-ready, a decision can amend it.", t.ID, cell.Stage)
	case !cell.Stage.In(replanStages...):
		return nil, refusal.Newf("wrong-stage", "%s is '%s': its build is finished, so its slice is no longer changed in this ticket, and nothing was changed.", t.ID, cell.Stage).
			Then("A person settles the ticket in the walkthrough (/mach decide), and the change goes in a new ticket.")
	}
	done, err := t.setAsideBuild(c, cell, reason, cell.Stage, code, who)
	if err != nil {
		return nil, err
	}
	cell.Stage = SpecReady
	t.Log().Enter("plan", map[string]any{"stage": SpecReady, "replanned": true})
	out := done.answer(reason)
	out["next"] = Str(strings.Join(done.told, " "))
	return out, nil
}

// setAside is what setAsideBuild did.
type setAside struct {
	number int
	keep   string
	ref    string
	reset  map[string]any
	branch map[string]any
	told   []string
	moved  []string
}

func (d *setAside) answer(reason string) map[string]any {
	out := map[string]any{"replan": d.number, "kept_in": d.keep, "reason": reason, "moved": d.moved, "reset": d.reset}
	if d.reset == nil {
		out["reset"] = nil
	}
	for k, v := range d.branch {
		out[k] = v
	}
	return out
}

func isSpecCommit(c *Cell, subject string) bool {
	id := Val(c.SliceID)
	if id == "" {
		return false
	}
	if strings.HasPrefix(subject, "spec("+id+"): ") {
		return true
	}
	return regexp.MustCompile(`^` + regexp.QuoteMeta(id) + `(?: r\S+)? \+ amendment \d+(?: undone)?: `).MatchString(subject)
}

type replanFound struct {
	tip, point, recorded string
	kept, setAside       []map[string]any
}

// replanCommits is what a re-plan does to the branch: the point it returns to (the slice's newest spec commit at or
// after the recorded spec_commit) and every commit above it, each named for what it is. Refused only when work of this
// ticket is already on the main branch.
func (t *Ticket) replanCommits(c cliContext, cell *Cell) (*replanFound, error) {
	work := gitx.At(t.Work(cell))
	tip := work.Head(c)
	mainHead := gitx.At(t.Project).Head(c)
	recorded := Val(cell.SpecCommit)
	valid := recorded != "" && work.IsAncestor(c, recorded, tip)
	span := []string{tip}
	if valid {
		span = []string{recorded + ".." + tip}
	} else if mainHead != "" {
		span = []string{tip, "^" + mainHead}
	}
	point := ""
	logLines, _ := work.Lines(c, append([]string{"log", "--first-parent", "--format=%H %s"}, span...)...)
	for _, line := range logLines {
		sha, subject, _ := strings.Cut(line, " ")
		if isSpecCommit(cell, subject) {
			point = sha
			break
		}
	}
	if point == "" && valid {
		point = recorded
	}
	if point == "" && mainHead != "" {
		point, _ = work.Out(c, "merge-base", tip, mainHead)
	}
	var keptSHAs []string
	if valid && point != "" && point != recorded {
		keptSHAs, _ = work.Lines(c, "rev-list", recorded+".."+point)
	}
	state, _ := t.Build()
	onMain := func(sha string) bool { return mainHead != "" && work.IsAncestor(c, sha, mainHead) }
	named := func(sha string) (map[string]any, string) {
		subject, _ := work.Out(c, "log", "-1", "--format=%s", sha)
		parents, _ := work.Out(c, "log", "-1", "--format=%P", sha)
		task := ""
		for _, bt := range state.Tasks {
			if bt.Commit != "" && (strings.HasPrefix(sha, bt.Commit) || strings.HasPrefix(bt.Commit, sha)) {
				task = bt.ID
				break
			}
		}
		parentList := strings.Fields(parents)
		mergeOfMain := len(parentList) > 1
		for _, p := range parentList[min(1, len(parentList)):] {
			mergeOfMain = mergeOfMain && onMain(p)
		}
		kind := "not recognised"
		switch {
		case task != "":
			kind = "task " + task
		case onMain(sha):
			kind = "main"
		case mergeOfMain:
			kind = "merge of main"
		case strings.HasPrefix(subject, "contract("+Val(cell.SliceID)+"): "):
			kind = "contracts"
		case strings.HasPrefix(subject, "adr(ADR-") && strings.HasSuffix(subject, " ["+t.ID+"]"):
			kind = "adr acceptance"
		case isSpecCommit(cell, subject):
			kind = "spec"
		}
		return map[string]any{"commit": sha, "subject": Cut(subject, 120), "as": kind}, task
	}
	found := &replanFound{tip: tip, point: point, recorded: recorded, kept: []map[string]any{}, setAside: []map[string]any{}}
	var merged []string
	if point != "" {
		above, _ := work.Lines(c, "rev-list", point+".."+tip)
		for _, sha := range above {
			item, task := named(sha)
			if task != "" && onMain(sha) {
				merged = append(merged, task)
			}
			if item["as"] != "main" {
				found.setAside = append(found.setAside, item)
			}
		}
	}
	if len(merged) > 0 {
		return nil, refusal.Newf("work-on-main", "Work of this ticket is already on the main branch (%s): returning the branch to its spec would take back work "+
			"that has landed, so it cannot be re-planned, and nothing was changed.", strings.Join(merged, ", ")).
			Then("The build can carry on under this plan from where it is; what is still to do can go in a new ticket.")
	}
	for _, sha := range keptSHAs {
		if item, _ := named(sha); item["as"] != "main" && item["as"] != "spec" {
			found.kept = append(found.kept, item)
		}
	}
	return found, nil
}

// setAsideBuild sets a ticket's plan and build aside so that it is planned again, losing nothing: the branch's tip,
// with any uncommitted files saved as one commit on top, is kept under refs/mach/replan/<ticket>/<n>; the branch returns
// to the spec as finalized last; plan.md, build.json and build-report.json move to plan-history/<n>/. A build in lanes
// has its lanes set aside too. The lanes' lock is held throughout. The caller sets the stage and writes cell.json.
func (t *Ticket) setAsideBuild(c cliContext, cell *Cell, reason string, stage Stage, code string, extra map[string]any) (*setAside, error) {
	if isDir(t.Path("lanes")) {
		unlock, err := store.Lock(t.Path("lanes", ".lock"))
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	state, _ := t.Build()
	work := t.Work(cell)
	var found *replanFound
	var survey *laneSurvey
	if cell.Isolation == "worktree" {
		var err error
		if found, err = t.replanCommits(c, cell); err != nil {
			return nil, err
		}
		if survey, err = t.surveyLanes(c, cell); err != nil {
			return nil, err
		}
	}
	number := t.nextReplan()
	keep := t.Path("plan-history", strconv.Itoa(number))
	ref := fmt.Sprintf("refs/mach/replan/%s/%d", t.ID, number)
	var lanes map[string]any
	if survey != nil {
		var err error
		if lanes, err = t.saveLanes(c, cell, state, survey, number, work); err != nil {
			return nil, err
		}
	}
	done := &setAside{number: number, keep: keep, ref: ref, branch: map[string]any{}}
	var uncommitted *Saved
	var restored map[string]any
	var specCommit *string
	if found != nil {
		repo := gitx.At(work)
		var err error
		uncommitted, err = saveUncommitted(c, work, found.tip, fmt.Sprintf("Uncommitted work in the ticket's checkout, saved by a re-plan [%s]", t.ID))
		if err != nil {
			return nil, refusal.Newf("uncommitted-unsaved", "The checkout at %s has uncommitted changes and they could not be saved, so nothing was changed: %v.", work, err).
				Then("Commit them on its branch and re-plan again.")
		}
		saved := found.tip
		if uncommitted != nil {
			saved = uncommitted.Commit
		}
		point := found.point
		if point == "" {
			point = found.tip
		}
		if saved != point {
			if err := repo.Do(c, "update-ref", ref, saved); err != nil {
				return nil, refusal.Newf("ref-refused", "Could not save the branch's old tip as %s, so nothing was changed.", ref).
					Then("Run the re-plan again; if it fails the same way, the Git error is in the checkout at " + work + ".")
			}
			err := repo.Do(c, "reset", "-q", "--hard", point)
			if err == nil && uncommitted != nil {
				err = repo.Do(c, "clean", "-q", "-f", "-d", "-e", ".claude/", "-e", ".mcp.json")
			}
			if err != nil {
				return nil, refusal.Newf("reset-failed", "The old tip is saved as %s, but the branch could not be reset to %s; the plan files were not moved.", ref, Cut(point, 12)).
					Then("Run the re-plan again: the saved ref keeps everything, and a second re-plan saves its own.")
			}
			done.reset = map[string]any{"from": found.tip, "to": point, "saved_as": ref}
		}
		restored = t.restoreSpec(c, cell)
		specCommit = Str(repo.Head(c))
		cell.SpecCommit = specCommit
	}
	log := t.Log()
	log.Gate("plan", "plan.replan", "pass", &code, false, map[string]any{"from_stage": stage, "replan": number, "reset": done.reset != nil})
	if stage == Building {
		log.Exit("build", map[string]any{"outcome": "replanned", "stage": SpecReady})
	}
	if err := os.MkdirAll(keep, 0o755); err != nil {
		return nil, err
	}
	done.moved = []string{}
	for _, name := range []string{"plan.md", "build.json", "build-report.json", notesDir} { // the scouts' notes were about this plan
		if exists(t.Path(name)) {
			if err := os.Rename(t.Path(name), filepath.Join(keep, name)); err != nil {
				return nil, err
			}
			done.moved = append(done.moved, name)
		}
	}
	if survey != nil {
		if err := t.moveLaneFiles(keep, survey, lanes); err != nil {
			return nil, err
		}
	}
	// A ticket that was verified or reviewed: what those stations recorded was about the build now set aside, so it is
	// kept with it and the ticket starts fresh, with its rounds whole. A person's word is what brought it here, and
	// nothing is lost.
	judged, err := t.keepJudgingAside(cell, keep)
	if err != nil {
		return nil, err
	}
	done.moved = append(done.moved, judged...)
	if len(judged) > 0 {
		done.told = append(done.told, fmt.Sprintf("The ticket had been verified or reviewed: that evidence, its reviews and its rounds are kept in %s, "+
			"and the new build is verified and reviewed from the start.", keep))
	}
	if found != nil {
		where := fmt.Sprintf("git -C %q", work)
		notRecognised := []map[string]any{}
		setAsideList := []map[string]any{}
		if done.reset != nil {
			setAsideList = found.setAside
			for _, item := range found.setAside {
				if item["as"] == "not recognised" {
					withBack := merge(map[string]any{}, item)
					withBack["bring_back"] = fmt.Sprintf("%s cherry-pick %s", where, item["commit"])
					notRecognised = append(notRecognised, withBack)
				}
			}
		}
		done.branch = map[string]any{"spec_commit": map[string]any{"was": Str(found.recorded), "now": specCommit}, "kept_on_branch": found.kept,
			"set_aside": setAsideList, "not_recognised": notRecognised, "uncommitted": nil, "spec_restored": restored}
		if uncommitted != nil {
			uncommitted.SavedAs, uncommitted.BringBack = ref, fmt.Sprintf("%s checkout %s -- <path>", where, ref)
			done.branch["uncommitted"] = uncommitted
		}
		if lanes != nil {
			done.branch["lanes"] = lanes
		}
		if done.reset != nil && done.reset["from"] != done.reset["to"] {
			done.told = append(done.told, fmt.Sprintf("Everything above %s is set aside, not lost: %s keeps it.", Cut(fmt.Sprint(done.reset["to"]), 12), ref))
		}
		if len(notRecognised) > 0 {
			var backs []string
			for _, item := range notRecognised {
				backs = append(backs, fmt.Sprint(item["bring_back"]))
			}
			done.told = append(done.told, "Commits MACH did not recognise are set aside with the rest and listed under not_recognised; to bring one back onto the "+
				"branch, run its bring_back command: "+strings.Join(backs, "; ")+".")
		}
		if uncommitted != nil {
			done.told = append(done.told, fmt.Sprintf("Files that were not committed are saved in %s; to bring one back, run: git -C %q checkout %s -- <path>.", ref, work, ref))
		}
		if restored != nil && restored["commit"] == nil {
			note, _ := restored["note"].(string)
			if note == "" {
				note = "git.auto_commit is false"
			}
			done.told = append(done.told, fmt.Sprintf("The spec as finalized last is written back to %v but not committed: %s.", restored["path"], note))
		}
		if lanes != nil {
			done.told = append(done.told, lanesTold(lanes)...)
		}
	}
	record := map[string]any{"replan": number, "at": t.Env.stamp(), "reason": reason, "from_stage": stage, "kept": done.moved, "reset": done.reset}
	merge(record, done.branch)
	merge(record, extra)
	if err := store.Write(filepath.Join(keep, "replan.json"), record); err != nil {
		return nil, err
	}
	cell.Replans = number
	return done, nil
}

// keepJudgingAside moves what verification and review recorded about a build into keep, clears their verdicts on the
// ticket (in cell and on disk), and returns the names moved. Nothing when the ticket was never judged.
func (t *Ticket) keepJudgingAside(cell *Cell, keep string) ([]string, error) {
	names := []string{"evidence", "review", roundsFile, "verify-start.json", "verify-records.json", "entry-points.md"}
	for _, pattern := range []string{"review-findings-*.md", "review-notes-*.md", "person-guidance-*.md"} {
		found, _ := filepath.Glob(t.Path(pattern))
		for _, f := range found {
			names = append(names, filepath.Base(f))
		}
	}
	var moved []string
	for _, name := range names {
		if !exists(t.Path(name)) {
			continue
		}
		if err := os.Rename(t.Path(name), filepath.Join(keep, name)); err != nil {
			return nil, err
		}
		moved = append(moved, name)
	}
	if len(moved) == 0 && cell.Review == "" && cell.Verification.IsZero() {
		return nil, nil
	}
	clear := func(c *Cell) {
		c.Review, c.ProvenAfterRelease = "", nil
		c.FreshReviewLife() // the new build is reviewed from the start, so one notes pass may be made again (0.54.0)
		if !c.Verification.IsZero() {
			c.Verification = Cleared
		}
	}
	clear(cell)
	if _, err := t.Update(func(fresh *Cell) error { clear(fresh); return nil }); err != nil {
		return nil, err
	}
	return moved, nil
}

// restoreSpec writes the ticket's copy of the spec back after the reset when the branch does not hold it as finalized
// last, and commits it as finalize does.
func (t *Ticket) restoreSpec(c cliContext, cell *Cell) map[string]any {
	text, err := os.ReadFile(t.Path("spec.md"))
	if cell.SpecPath == nil || err != nil || textSHA(string(text)) != cell.SpecSHA256 {
		return nil
	}
	work := t.Work(cell)
	target := filepath.Join(work, *cell.SpecPath)
	if now, err := readText(target); err == nil && now == string(text) {
		return nil
	}
	if err := store.WriteFile(target, text, 0o644); err != nil {
		return nil
	}
	repo := gitx.At(work)
	before := repo.Head(c)
	message := strings.Replace(fmt.Sprintf("spec(%s): %s [%s]", Val(cell.SliceID), cell.Title, t.ID), ":  [", ": [", 1)
	said := t.commitPaths(c, cell, []string{*cell.SpecPath}, message, false)
	after := repo.Head(c)
	out := map[string]any{"path": *cell.SpecPath, "commit": nil}
	if after != before {
		out["commit"] = after
	} else if said != "" {
		out["note"] = said
	}
	return out
}

func (s *station) replanAfterADR(c cliContext, t *Ticket, cell *Cell, reason, by, recordedBy string) (any, error) {
	conflict := cell.ADRConflict
	view, err := s.adrView(c, t, cell)
	if err != nil {
		return nil, err
	}
	var record *adr.Record
	for _, r := range view.ADRs {
		if r.IDText() == conflict.ADR {
			record = r
		}
	}
	if record != nil && record.Binding && record.Digest == conflict.Digest {
		return nil, refusal.Newf("adr-unchanged", "%s is unchanged on the main branch and still accepted, so a new plan would stop at it again.", conflict.ADR).
			Then("An engineer supersedes or changes it by pull request first, or a person records an exception (mach intent adr-exception).")
	}
	now := "no longer exists"
	if record != nil {
		now = "changed"
		if !record.Binding {
			now = "now " + record.StatusText()
			if record.StatusText() == "" {
				now = "now unreadable"
			}
		}
	}
	if _, err := t.Update(func(fresh *Cell) error {
		fresh.ADRConflict = nil
		fresh.ADRReplans = append(fresh.ADRReplans, ADRReplan{ADR: conflict.ADR, Was: conflict.Digest, Now: now, Reason: reason, At: t.Env.stamp(), By: by, RecordedBy: recordedBy})
		return nil
	}); err != nil {
		return nil, err
	}
	code := "adr-changed"
	t.Log().Gate("plan", "plan.adr", "pass", &code, false, map[string]any{"item": conflict.ADR})
	return answer(map[string]any{"status": "REPLANNED", "ticket_id": t.ID, "stage": SpecReady, "adr": conflict.ADR, "adr_now": now,
		"next": "plan: the contract engineer writes a new plan.md under the ADRs as they are now, and 'mach intent check-plan' checks it"}), nil
}

// Lanes (M22): what a build in lanes left, set aside with the plan.

type laneTree struct {
	repo, head, branch string
}

type laneSurvey struct {
	folder   string
	branches map[string]string // lane -> tip
	trees    map[string]laneTree
	stale    []string
	files    []string
}

// gitHome is where a ticket's lanes keep their Git: a clone's own, a worktree's the project's.
func gitHome(c cliContext, project, work string) string {
	if common, err := gitx.At(work).Common(c); err == nil {
		if projectCommon, err := gitx.At(project).Common(c); err == nil && !SamePath(common, projectCommon) {
			return work
		}
	}
	return project
}

type worktreeRecord struct{ path, branch string }

func registeredWorktrees(c cliContext, home string) []worktreeRecord {
	lines, _ := gitx.At(home).Lines(c, "worktree", "list", "--porcelain")
	var found []worktreeRecord
	var current *worktreeRecord
	for _, line := range append(lines, "") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			if current != nil {
				found = append(found, *current)
			}
			current = &worktreeRecord{path: strings.TrimPrefix(line, "worktree ")}
		case strings.HasPrefix(line, "branch refs/heads/") && current != nil:
			current.branch = strings.TrimPrefix(line, "branch refs/heads/")
		}
	}
	if current != nil {
		found = append(found, *current)
	}
	return found
}

// surveyLanes reads what a build in lanes left. nil for a ticket that never had lanes. Refused, with nothing changed,
// for a folder under lanes/ that is not one of this ticket's lane worktrees: what is in it is held nowhere else.
func (t *Ticket) surveyLanes(c cliContext, cell *Cell) (*laneSurvey, error) {
	home := gitHome(c, t.Project, t.Path("repo"))
	folder := t.Path("lanes")
	prefix := "refs/heads/" + laneBranchPrefix + t.ID + "/"
	branches := map[string]string{}
	lines, _ := gitx.At(home).Lines(c, "for-each-ref", "--format=%(refname) %(objectname)", prefix)
	for _, line := range lines {
		name, sha, _ := strings.Cut(line, " ")
		if strings.HasPrefix(name, prefix) && len(name) > len(prefix) && sha != "" {
			branches[name[len(prefix):]] = sha
		}
	}
	var records []worktreeRecord
	for _, r := range registeredWorktrees(c, home) {
		if rel, err := filepath.Rel(folder, r.path); err == nil && !strings.HasPrefix(rel, "..") {
			records = append(records, r)
		} else if real, _ := filepath.EvalSymlinks(folder); real != "" {
			if rel, err := filepath.Rel(real, r.path); err == nil && !strings.HasPrefix(rel, "..") {
				records = append(records, r)
			}
		}
	}
	if !isDir(folder) && len(branches) == 0 && len(records) == 0 {
		return nil, nil
	}
	if info, err := os.Lstat(folder); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, refusal.Newf("lanes-folder-unknown", "%s is a symbolic link, not the ticket's own lanes folder, so the build cannot be set aside safely. Nothing was changed.", folder).
			Then(fmt.Sprintf("Move it out of %s to keep what it points at, then re-plan again.", t.Dir))
	}
	survey := &laneSurvey{folder: folder, branches: branches, trees: map[string]laneTree{}}
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		repo := filepath.Join(folder, e.Name(), "repo")
		if !exists(repo) {
			continue
		}
		var record *worktreeRecord
		for i := range records {
			if SamePath(records[i].path, repo) {
				record = &records[i]
			}
		}
		expected := laneBranchPrefix + t.ID + "/" + e.Name()
		top, err := gitx.At(repo).Top(c)
		if !laneNameRE.MatchString(e.Name()) || record == nil || (record.branch != "" && record.branch != expected) || err != nil || !SamePath(top, repo) {
			return nil, refusal.Newf("lanes-folder-unknown", "%s is not one of this ticket's lane worktrees, so what is in it is held nowhere else, and the build cannot be set "+
				"aside without it. Nothing was changed.", repo).Then(fmt.Sprintf("Move that folder out of %s to keep what it holds, then re-plan again.", t.Dir))
		}
		survey.trees[e.Name()] = laneTree{repo: repo, head: gitx.At(repo).Head(c), branch: record.branch}
	}
	for _, r := range records {
		known := false
		for _, tree := range survey.trees {
			known = known || SamePath(r.path, tree.repo)
		}
		if !known {
			survey.stale = append(survey.stale, r.path)
		}
	}
	if isDir(folder) {
		_ = filepath.WalkDir(folder, func(path string, d os.DirEntry, err error) error {
			if err != nil || path == folder {
				return nil
			}
			rel, _ := filepath.Rel(t.Dir, path)
			parts := strings.Split(filepath.ToSlash(rel), "/")
			if len(parts) >= 3 && parts[2] == "repo" {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil // a lane's checked-out tree: its work is saved as commits, never copied as files
			}
			if !d.IsDir() {
				survey.files = append(survey.files, filepath.ToSlash(rel))
			}
			return nil
		})
	}
	sort.Strings(survey.files)
	return survey, nil
}

func lanesRef(id string, number int, lane string) string {
	return fmt.Sprintf("refs/mach/replan/%s/%d-lanes/%s", id, number, lane)
}

// keepRef makes ref point at sha without moving a ref that already holds something else: the next free name is used.
func keepRef(c cliContext, home, ref, sha string) (string, bool, error) {
	candidate := ref
	for n := 2; ; n++ {
		held, _ := gitx.At(home).Out(c, "rev-parse", "--verify", "-q", candidate)
		if held == sha {
			return candidate, false, nil
		}
		if held == "" {
			if err := gitx.At(home).Do(c, "update-ref", candidate, sha, ""); err != nil {
				return "", false, err
			}
			return candidate, true, nil
		}
		candidate = fmt.Sprintf("%s-%d", ref, n)
	}
}

// saveLanes keeps each lane's work under lanesRef (its uncommitted files saved as one commit on top), then removes the
// lane worktrees and deletes the mach-lane/<ticket>/ branches. Every ref is made before anything is removed; if Git
// refuses one, the refs made are taken back and nothing is changed.
func (t *Ticket) saveLanes(c cliContext, cell *Cell, state BuildState, survey *laneSurvey, number int, work string) (map[string]any, error) {
	home := gitHome(c, t.Project, work)
	repo := gitx.At(home)
	fork := ""
	if state.Lanes != nil {
		fork = state.Lanes.Fork
	}
	mainHead := gitx.At(t.Project).Head(c)
	where := fmt.Sprintf("git -C %q", work)
	names := map[string]bool{}
	for n := range survey.trees {
		names[n] = true
	}
	for n := range survey.branches {
		names[n] = true
	}
	var order []string
	for n := range names {
		order = append(order, n)
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if (a == "join") != (b == "join") {
			return b == "join"
		}
		if len(a) != len(b) {
			return len(a) < len(b)
		}
		return a < b
	})
	commitsOn := func(tip string) []map[string]any {
		args := []string{"log", "--reverse", "--format=%H %s", tip}
		if fork != "" && repo.IsAncestor(c, fork, tip) {
			args = append(args, "^"+fork)
		} else if mainHead != "" {
			args = append(args, "^"+mainHead)
		}
		lines, _ := repo.Lines(c, args...)
		found := []map[string]any{}
		for _, line := range lines {
			sha, subject, _ := strings.Cut(line, " ")
			found = append(found, map[string]any{"commit": sha, "subject": Cut(subject, 120), "bring_back": where + " cherry-pick " + sha})
		}
		return found
	}
	var saved []map[string]any
	for _, name := range order {
		tree, hasTree := survey.trees[name]
		tip := tree.head
		if tip == "" {
			tip = survey.branches[name]
		}
		if tip == "" {
			continue
		}
		entry := map[string]any{"lane": name, "branch": nil, "saved_as": lanesRef(t.ID, number, name), "tip": tip, "commits": commitsOn(tip), "uncommitted": nil}
		if _, ok := survey.branches[name]; ok {
			entry["branch"] = laneBranchPrefix + t.ID + "/" + name
		}
		if hasTree {
			u, err := saveUncommitted(c, tree.repo, tip, fmt.Sprintf("Uncommitted work in lane %s, saved by a re-plan [%s]", name, t.ID))
			if err != nil {
				return nil, refusal.Newf("uncommitted-unsaved", "The checkout at %s has uncommitted changes and they could not be saved, so nothing was changed: %v.", tree.repo, err)
			}
			if u != nil {
				entry["tip"], entry["uncommitted"] = u.Commit, u
			}
		}
		if bt := survey.branches[name]; bt != "" && bt != tip && !repo.IsAncestor(c, bt, entry["tip"].(string)) {
			entry["branch_tip"] = map[string]any{"commit": bt, "saved_as": entry["saved_as"].(string) + "-branch"}
		}
		saved = append(saved, entry)
	}
	var made []string
	for _, entry := range saved {
		targets := []map[string]any{entry}
		shas := []string{entry["tip"].(string)}
		if bt, ok := entry["branch_tip"].(map[string]any); ok {
			targets, shas = append(targets, bt), append(shas, bt["commit"].(string))
		}
		for i, holder := range targets {
			ref, isNew, err := keepRef(c, home, holder["saved_as"].(string), shas[i])
			if err != nil {
				for _, back := range made {
					_, _ = repo.Run(c, "update-ref", "-d", back)
				}
				return nil, refusal.Newf("ref-refused", "Could not keep lane %v's work as %v (%v), so nothing was changed: the lanes, the plan and the build are where they were.",
					entry["lane"], holder["saved_as"], err).Then("Run the re-plan again; if Git refuses the same way, the error above is Git's, from the repository at " + t.Project + ".")
			}
			holder["saved_as"] = ref
			if isNew {
				made = append(made, ref)
			}
		}
		if u, ok := entry["uncommitted"].(*Saved); ok && u != nil {
			u.BringBack = fmt.Sprintf("%s checkout %v -- <path>", where, entry["saved_as"])
		}
	}
	ours := map[string]bool{}
	for _, entry := range saved {
		ours[entry["saved_as"].(string)] = true
		if bt, ok := entry["branch_tip"].(map[string]any); ok {
			ours[bt["saved_as"].(string)] = true
		}
	}
	prefix := lanesRef(t.ID, number, "")
	earlier, _ := repo.Lines(c, "for-each-ref", "--format=%(refname) %(objectname)", prefix)
	for _, line := range earlier {
		ref, sha, _ := strings.Cut(line, " ")
		if strings.HasPrefix(ref, prefix) && !ours[ref] && sha != "" {
			saved = append(saved, map[string]any{"lane": ref[len(prefix):], "branch": nil, "saved_as": ref, "tip": sha, "commits": commitsOn(sha),
				"uncommitted": nil, "saved_earlier": true})
		}
	}
	var removed, left []string
	for _, name := range order {
		tree, ok := survey.trees[name]
		if !ok {
			continue
		}
		res, err := repo.Run(c, "worktree", "remove", "--force", "--force", tree.repo)
		if (err != nil || !res.OK()) && exists(tree.repo) {
			left = append(left, fmt.Sprintf("%s (%s)", tree.repo, Cut(strings.TrimSpace(res.Stderr+res.Stdout), 200)))
		} else {
			removed = append(removed, tree.repo)
		}
	}
	_, _ = repo.Run(c, "worktree", "prune")
	if len(left) > 0 {
		var kept []string
		for r := range ours {
			kept = append(kept, r)
		}
		sort.Strings(kept)
		msg := "Every lane's work is kept (" + strings.Join(kept, ", ") + "), but Git would not remove the lane worktree " + strings.Join(left, "; ") +
			". The plan, the build and the ticket's branch were not changed"
		if len(removed) > 0 {
			msg += "; these lane worktrees were removed: " + strings.Join(removed, ", ")
		}
		return nil, refusal.New("worktree-not-removed", msg+".").
			Then("Close anything that has a file open in that folder and re-plan again: what was kept stays kept, and the re-plan names it.")
	}
	deleted, keptBranches := []string{}, []string{}
	var branchNames []string
	for n := range survey.branches {
		branchNames = append(branchNames, n)
	}
	sort.Strings(branchNames)
	for _, name := range branchNames {
		branch := laneBranchPrefix + t.ID + "/" + name
		if repo.Has(c, "update-ref", "-d", "refs/heads/"+branch, survey.branches[name]) {
			deleted = append(deleted, branch)
		} else {
			keptBranches = append(keptBranches, branch)
		}
	}
	if removed == nil {
		removed = []string{}
	}
	stale := survey.stale
	if stale == nil {
		stale = []string{}
	}
	return map[string]any{"kept_in": nil, "state_files": orEmpty(survey.files), "saved": saved, "worktrees_removed": removed,
		"worktree_records_dropped": stale, "branches_deleted": deleted, "branches_kept": keptBranches}, nil
}

// moveLaneFiles moves the lanes' state files (never a checked-out tree) to plan-history/<n>/lanes/ and removes the
// emptied lanes/ folder, so the new plan's build finds no lane of the old one.
func (t *Ticket) moveLaneFiles(keep string, survey *laneSurvey, lanes map[string]any) error {
	for _, name := range survey.files {
		source := filepath.Join(t.Dir, filepath.FromSlash(name))
		if !exists(source) {
			continue
		}
		dest := filepath.Join(keep, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		if err := os.Rename(source, dest); err != nil {
			return err
		}
	}
	if isDir(survey.folder) {
		var dirs []string
		_ = filepath.WalkDir(survey.folder, func(path string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				dirs = append(dirs, path)
			}
			return nil
		})
		sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
		for _, d := range dirs {
			os.Remove(d) // only an empty folder goes
		}
	}
	if lanes != nil {
		lanes["kept_in"] = filepath.Join(keep, "lanes")
	}
	return nil
}

func lanesTold(lanes map[string]any) []string {
	told := []string{fmt.Sprintf("The build's lanes are set aside too, not lost: their state files are in %v, and their worktrees and branches are removed, so "+
		"the new plan's lanes start afresh.", lanes["kept_in"])}
	saved, _ := lanes["saved"].([]map[string]any)
	for _, entry := range saved {
		said := fmt.Sprintf("Lane %v's work is kept as %v", entry["lane"], entry["saved_as"])
		if commits, _ := entry["commits"].([]map[string]any); len(commits) > 0 {
			var backs []string
			for _, item := range commits {
				backs = append(backs, fmt.Sprint(item["bring_back"]))
			}
			said += "; to bring a commit back onto the branch, run: " + strings.Join(backs, "; ")
		}
		if u, ok := entry["uncommitted"].(*Saved); ok && u != nil {
			list := strings.Join(u.Paths[:min(5, len(u.Paths))], ", ")
			if len(u.Paths) > 5 {
				list += ", ..."
			}
			said += fmt.Sprintf("; its files that were not committed (%s) come back with: %s", list, u.BringBack)
		}
		if bt, ok := entry["branch_tip"].(map[string]any); ok {
			said += fmt.Sprintf("; its branch had moved away from its worktree and is kept as %v", bt["saved_as"])
		}
		told = append(told, said+".")
	}
	if kept, _ := lanes["branches_kept"].([]string); len(kept) > 0 {
		told = append(told, fmt.Sprintf("The branch(es) %s moved after the re-plan kept their work, so Git was not asked to delete them and nothing on them is lost; "+
			"a person looks at them with git log and deletes them with git branch -D.", strings.Join(kept, ", ")))
	}
	return told
}
