package work

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/store"
)

// Faster planning (0.50.6). Two things the contract engineer did alone and in turn are taken off it:
//
//   - the file touch map, which follows from the tasks' own lines, is written by MACH when the plan is checked;
//   - finding where each part of the slice belongs in the repository is done by scouts, one per pair of a skeleton
//     test task and its [impl] stub, all at once, before the engineer starts. `plan-scouts` lays them out.
//
// The plan stays one file with one author, so two parts never disagree about a shared file.

// ScoutsFromTasks is the fewest tasks a skeleton holds before scouts are worth starting: below it one engineer reads
// the little there is as fast as scouts would be started.
const ScoutsFromTasks = 8

// notesDir is where the scouts write, in the ticket's folder.
const notesDir = "plan-notes"

var (
	taskLineRE  = regexp.MustCompile(`^- \[[ xX]\] ([A-Z0-9]+-?T?\d+[a-z]?|T\d+[a-z]?) \[[a-z]+\] (.*)$`)
	backtickRE  = regexp.MustCompile("`([^`]+)`")
	touchFillRE = regexp.MustCompile(`(?m)^\|\s*` + regexp.QuoteMeta(fillTouch) + `\s*\|.*$`)
)

// FillTouchMap writes the file touch map's rows from the tasks' own lines when the plan still holds the skeleton's
// fill mark there: one row per file a task names in backticks, "modify" when the working copy has it and "create"
// when it does not, with the tasks that name it. A map the engineer wrote is left as it is. ok says it was written.
func FillTouchMap(text, work string) (out string, ok bool) {
	if !touchFillRE.MatchString(text) {
		return text, false
	}
	var files []string
	tasks := map[string][]string{}
	inTasks := false
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "## ") {
			inTasks = strings.TrimSpace(strings.TrimPrefix(line, "## ")) == "Tasks"
			continue
		}
		m := taskLineRE.FindStringSubmatch(strings.TrimSpace(line))
		if !inTasks || m == nil {
			continue
		}
		for _, b := range backtickRE.FindAllStringSubmatch(m[2], -1) {
			name := strings.TrimSpace(b[1])
			if name == "" || isFill(name) || strings.ContainsAny(name, " |") || !strings.ContainsAny(name, "./") {
				continue // a word in code style, not a path
			}
			if _, seen := tasks[name]; !seen {
				files = append(files, name)
			}
			if !contains(tasks[name], m[1]) {
				tasks[name] = append(tasks[name], m[1])
			}
		}
	}
	if len(files) == 0 {
		return text, false // no task names a file yet: the mark stays, and check-plan names it
	}
	var rows []string
	for _, name := range files {
		change := "create"
		if exists(filepath.Join(work, filepath.FromSlash(name))) {
			change = "modify"
		}
		rows = append(rows, fmt.Sprintf("| `%s` | %s | %s |", name, change, strings.Join(tasks[name], ", ")))
	}
	return touchFillRE.ReplaceAllLiteralString(text, strings.Join(rows, "\n")), true
}

// ScoutUnit is one piece of the skeleton a scout looks up: a test task with the [impl] stubs that follow it.
type ScoutUnit struct {
	Unit  string   `json:"unit"`  // U01
	Tasks []string `json:"tasks"` // T01, T02
	IDs   []string `json:"ids"`   // the spec IDs they name
	About string   `json:"about"` // the test task's own words
	Note  string   `json:"note"`  // the file the scout writes, absolute
	Have  bool     `json:"have"`  // the note is already written: start no scout for this unit
	// Prompt is the whole of what the scout is told, in MACH's words: give it as it is.
	Prompt string `json:"prompt"`
}

// Scouts is `plan-scouts`' answer.
type Scouts struct {
	TicketID string      `json:"ticket_id"`
	Wanted   bool        `json:"wanted"`
	Why      string      `json:"why"`
	Notes    string      `json:"notes"` // the folder the notes are written in, absolute
	Units    []ScoutUnit `json:"units"`
	Next     string      `json:"next"`
}

func (s *Scouts) Words() string {
	return s.Why + "\nNext: " + s.Next
}

func (s *station) planScouts() verb {
	return verb{name: "plan-scouts", args: "<ticket>", ticket: true,
		summary: "the scouts to start before the plan is written: one per part of the skeleton, all at once, each finding where its part belongs",
		run:     s.runPlanScouts}
}

func (s *station) runPlanScouts(c *cli.Call) (any, error) {
	t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
	if err != nil {
		return nil, err
	}
	cell, err := t.Cell()
	if err != nil {
		return nil, err
	}
	if cell.Stage != SpecReady {
		return nil, refusal.Newf("wrong-stage", "Scouts look a slice up before its plan is written, when the ticket is spec-ready; %s is '%s'.", t.ID, cell.Stage)
	}
	spec, err := readPlanSpec(t)
	if err != nil {
		return nil, err
	}
	tasks := skeletonTasks(spec)
	out := &Scouts{TicketID: t.ID, Notes: t.Path(notesDir), Units: []ScoutUnit{}}
	if len(tasks) < ScoutsFromTasks {
		out.Why = fmt.Sprintf("The skeleton holds %d tasks, fewer than %d, so no scouts are wanted: the contract engineer reads what little there is itself.",
			len(tasks), ScoutsFromTasks)
		out.Next = "start the contract engineer."
		return out, nil
	}
	// Notes already there are kept (a re-plan moves an earlier plan's notes away with it), so asking twice starts no
	// scout twice: Have says which units need none.
	if err := os.MkdirAll(out.Notes, 0o755); err != nil {
		return nil, err
	}
	work := t.Work(cell)
	specPath := t.Path("spec.json")
	byUnit := map[int]int{} // a unit's number to its place in out.Units
	for i, task := range tasks {
		if task.unit == 0 {
			continue // the task that creates the stubs is filled from every unit's signatures (plan-merge)
		}
		at, ok := byUnit[task.unit]
		if !ok {
			at = len(out.Units)
			byUnit[task.unit] = at
			name := fmt.Sprintf("U%02d", task.unit)
			out.Units = append(out.Units, ScoutUnit{Unit: name, About: scoutAbout(task.text), Note: filepath.Join(out.Notes, name+".md")})
		}
		unit := &out.Units[at]
		unit.Tasks = append(unit.Tasks, fmt.Sprintf("T%02d", i+1))
		for _, sid := range task.ids {
			if !contains(unit.IDs, sid) {
				unit.IDs = append(unit.IDs, sid)
			}
		}
	}
	for i := range out.Units {
		u := &out.Units[i]
		u.Prompt = fmt.Sprintf("You are a scout for the planner of MACH ticket %s. You only read: change, create and delete nothing in the repository, "+
			"and run no command that does. Your part of the plan is tasks %s, which cover %s of the slice: %s\n\n"+
			"1. Read %s and find those IDs: their text is the behaviour to place. Read nothing else of the spec.\n"+
			"2. In the working copy at %s, find where that behaviour belongs. Look only as far as you need.\n"+
			"3. Write %s, at most 120 lines, with exactly these headings and under each a short list of paths, one line of why each:\n"+
			"   - Files to change (existing code this behaviour extends)\n"+
			"   - Files to create (with the folder and naming pattern the project already uses for such a file). Where the project's "+
			"structure allows it, give this part a file of its own, not a shared one: parts with their own files are built at the same time\n"+
			"   - Test file and helpers (where its test goes, and the helpers, fixtures or fakes to reuse)\n"+
			"   - Lists to bring up to date (any test, doc or registry that lists such things one by one: routes, pages, commands, a README)\n"+
			"   - Shared with other parts (a model, a manifest, a registry or generated code other parts will also touch)\n"+
			"   Write \"None found.\" under a heading with nothing.\n"+
			"4. Then the heading \"Signatures\": for each file your [impl] task creates or changes, a line naming the file and under it a fenced "+
			"block with the names your test will call, exactly as they should be written in this project's language: every function, method, "+
			"class, route or command with its parameters and what it returns. Signatures only, no bodies. The plan pins these so that the tests "+
			"and the code, written by different agents, agree on every name.\n"+
			"5. End the note with the heading \"Task lines\" and, for each of your tasks, one line \"Tnn: <the task's words>\": what the plan's line "+
			"for that task should say once its blanks are filled. For a test task, what it tests and its test file. For an [impl] task, in one "+
			"clause what changes, then every file it creates or changes. Put every file path in backticks, after a dash, and write no spec IDs: "+
			"MACH keeps those. One behaviour that needs several files is one line naming them all. For example: "+
			"\"T04: Make who may invite pass: add the rule check to the invitation service — `app/invite/rules.py`, `app/invite/__init__.py`\".\n"+
			"   Propose no other design, write no code, and say nothing beyond the lists and those lines.\n"+
			"6. Answer with one line: the note's path.",
			t.ID, strings.Join(u.Tasks, ", "), strings.Join(u.IDs, ", "), u.About, specPath, work, u.Note)
		u.Have = isFile(u.Note)
	}
	out.Wanted = true
	out.Why = fmt.Sprintf("The skeleton holds %d tasks in %d parts. One scout per part finds where it belongs in the repository, all at the same "+
		"time, so the contract engineer writes the plan from their notes and explores only what they left out.", len(tasks), len(out.Units))
	out.Next = fmt.Sprintf("start one scout per unit that has no note yet (have: false), all in one message so they run at the same time, each "+
		"with its prompt as it is; when every one has answered, run 'mach intent plan-merge %s', which writes their task lines into the plan, "+
		"then start the contract engineer, whose brief tells it to read %s first.", t.ID, out.Notes)
	return out, nil
}

// scoutAbout is a skeleton task's words without its fill marks and trailing dash.
func scoutAbout(text string) string {
	if i := strings.Index(text, " — "); i >= 0 {
		text = text[:i]
	}
	return strings.TrimSpace(strings.ReplaceAll(text, FillMark, "<"))
}

// Merged is `plan-merge`'s answer.
type LinesMerged struct {
	TicketID string   `json:"ticket_id"`
	Filled   []string `json:"filled"` // the tasks whose lines now hold a scout's words
	Left     []string `json:"left"`   // the tasks still holding a fill mark, for the engineer
	Next     string   `json:"next"`
}

func (m *LinesMerged) Words() string {
	return fmt.Sprintf("%d task lines were filled from the scouts' notes; %d are left to the contract engineer.\nNext: %s", len(m.Filled), len(m.Left), m.Next)
}

func (s *station) planMerge() verb {
	return verb{name: "plan-merge", args: "<ticket>", ticket: true, changes: true,
		summary: "write the scouts' proposed task lines into the plan's skeleton, where a task's line is still blank",
		run:     s.runPlanMerge}
}

var (
	noteTaskRE  = regexp.MustCompile("^[-*\\s]*[*`]*(T\\d+)[*`]*\\s*[:.]\\s+(.+)$")
	trailingIDs = regexp.MustCompile(`\s*\((?:[A-Z]+-\d+|R\d+|after T\d+)(?:,\s*(?:[A-Z]+-\d+|R\d+|after T\d+))*\)\s*$`)
	planLineRE  = regexp.MustCompile(`^(- \[[ xX]\] (T\d+) \[[a-z]+\] )(.*?)(\s*\([^()]*\))?$`)
)

// noteTaskLines are the lines a scout proposed under its note's "Task lines" heading, by task.
func noteTaskLines(text string) map[string]string {
	out := map[string]string{}
	in := false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "#*: "))
		if strings.EqualFold(trimmed, "Task lines") {
			in = true
			continue
		}
		if !in {
			continue
		}
		if m := noteTaskRE.FindStringSubmatch(line); m != nil {
			out[m[1]] = strings.TrimSpace(trailingIDs.ReplaceAllString(strings.TrimSpace(m[2]), ""))
		}
	}
	return out
}

// usableTaskLine reports whether a scout's words can stand as a task's line: no blank left, on one line, and at least
// one file path in backticks.
func usableTaskLine(text string) bool {
	if text == "" || strings.Contains(text, FillMark) || len([]rune(text)) > 600 {
		return false
	}
	for _, b := range backtickRE.FindAllStringSubmatch(text, -1) {
		if name := strings.TrimSpace(b[1]); name != "" && !strings.ContainsAny(name, " |") && strings.ContainsAny(name, "./") {
			return true
		}
	}
	return false
}

// runPlanMerge writes each scout's proposed line over the skeleton's line for a task of that scout's own unit, where
// the skeleton's line still holds a fill mark. The task's number, kind and spec IDs are the skeleton's and stay. A
// line the engineer already wrote is never touched; a proposal that cannot stand is left for the engineer.
func (s *station) runPlanMerge(c *cli.Call) (any, error) {
	t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
	if err != nil {
		return nil, err
	}
	cell, err := t.Cell()
	if err != nil {
		return nil, err
	}
	if cell.Stage != SpecReady {
		return nil, refusal.Newf("wrong-stage", "Scouts' lines are merged before the plan is checked, when the ticket is spec-ready; %s is '%s'.", t.ID, cell.Stage)
	}
	text, err := readText(t.Path("plan.md"))
	if err != nil {
		return nil, refusal.Newf("plan-missing", "%s is missing.", t.Path("plan.md")).Then(fmt.Sprintf("Run 'mach intent plan-brief %s' first: it writes the skeleton.", t.ID))
	}
	spec, err := readPlanSpec(t)
	if err != nil {
		return nil, err
	}
	// Which unit each task belongs to: a scout fills only its own.
	owner := map[string]string{}
	stubTask := ""
	for i, task := range skeletonTasks(spec) {
		id := fmt.Sprintf("T%02d", i+1)
		if task.unit == 0 {
			stubTask = id
			continue
		}
		owner[id] = fmt.Sprintf("U%02d", task.unit)
	}
	proposed := map[string]string{}
	var signatures []string
	notes, _ := filepath.Glob(t.Path(notesDir, "U*.md"))
	slices.Sort(notes)
	for _, name := range notes {
		u := strings.TrimSuffix(filepath.Base(name), ".md")
		note := readTextOr(name)
		for id, words := range noteTaskLines(note) {
			if owner[id] == u && usableTaskLine(words) {
				proposed[id] = words
			}
		}
		if sig := noteSection(note, "Signatures"); sig != "" {
			signatures = append(signatures, sig)
		}
	}
	out := &LinesMerged{TicketID: t.ID, Filled: []string{}, Left: []string{}}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		m := planLineRE.FindStringSubmatch(line)
		if m == nil || !strings.Contains(m[3], FillMark) {
			continue
		}
		words, ok := proposed[m[2]]
		if !ok {
			out.Left = append(out.Left, m[2])
			continue
		}
		lines[i] = m[1] + words + m[4]
		out.Filled = append(out.Filled, m[2])
	}
	// The stubs' task: every file a code task names, once the code tasks' lines are all written.
	if stubTask != "" {
		var files []string
		complete := true
		for _, line := range lines {
			m := planLineRE.FindStringSubmatch(line)
			if m == nil || !strings.Contains(line, "[impl]") {
				continue
			}
			if strings.Contains(m[3], FillMark) {
				complete = false
			}
			for _, b := range backtickRE.FindAllStringSubmatch(m[3], -1) {
				if name := strings.TrimSpace(b[1]); name != "" && !strings.ContainsAny(name, " |") && strings.ContainsAny(name, "./") && !contains(files, name) {
					files = append(files, name)
				}
			}
		}
		for i, line := range lines {
			m := planLineRE.FindStringSubmatch(line)
			if m != nil && m[2] == stubTask && strings.Contains(m[3], FillMark) && complete && len(files) > 0 {
				lines[i] = m[1] + stubText + "`" + strings.Join(files, "`, `") + "`" + m[4]
				out.Filled = append(out.Filled, stubTask)
				for j, left := range out.Left {
					if left == stubTask {
						out.Left = append(out.Left[:j], out.Left[j+1:]...)
						break
					}
				}
			}
		}
	}
	// The Interfaces section: the signatures every scout proposed, one after the other, for the engineer to make one.
	text = strings.Join(lines, "\n")
	wrote := len(out.Filled) > 0
	if len(signatures) > 0 && strings.Contains(text, fillInterfaces) {
		text = strings.Replace(text, fillInterfaces, strings.Join(signatures, "\n\n"), 1)
		wrote = true
	}
	if wrote {
		if err := store.WriteFile(t.Path("plan.md"), []byte(text), 0o644); err != nil {
			return nil, err
		}
	}
	out.Next = "start the contract engineer: it checks each filled line against the repository, fills what is left, and writes the contracts, " +
		"the parts and the engineering decisions."
	return out, nil
}

// MatrixCasesFile is the decision matrix's cases as data, in the ticket's folder: what the matrix's table-driven test
// is built from, so nobody retypes them from the spec's prose and the test fails for the right reason before the code
// exists.
const MatrixCasesFile = "matrix-cases.json"

// MatrixCase is one case of the decision matrix as a test's table holds it.
type MatrixCase struct {
	ID         string            `json:"id"`
	Rule       string            `json:"rule"`
	Conditions map[string]string `json:"conditions"`
	// Outcome is the spec's own words for what happens; Message is the exact text in quotes within it, "" when none.
	Outcome     string   `json:"expected_outcome"`
	Message     string   `json:"message"`
	SideEffects string   `json:"side_effects"`
	Covers      []string `json:"covers"`
}

var quotedRE = regexp.MustCompile(`"([^"]+)"|“([^”]+)”`)

// WriteMatrixCases writes MatrixCasesFile from spec.json's decision matrix and returns how many cases it holds; 0,
// and no file, for a spec without one.
func (t *Ticket) WriteMatrixCases() (int, error) {
	var spec struct {
		Matrix *struct {
			Cases []struct {
				ID          string            `json:"id"`
				Rule        string            `json:"rule"`
				Conditions  map[string]string `json:"conditions"`
				Outcome     string            `json:"expected_outcome"`
				SideEffects string            `json:"side_effects"`
				Covers      []string          `json:"covers"`
			} `json:"cases"`
		} `json:"decision_matrix"`
	}
	if err := store.Read(t.Path("spec.json"), &spec); err != nil || spec.Matrix == nil || len(spec.Matrix.Cases) == 0 {
		_ = os.Remove(t.Path(MatrixCasesFile))
		return 0, nil
	}
	cases := make([]MatrixCase, 0, len(spec.Matrix.Cases))
	for _, c := range spec.Matrix.Cases {
		mc := MatrixCase{ID: c.ID, Rule: c.Rule, Conditions: c.Conditions, Outcome: c.Outcome, SideEffects: c.SideEffects, Covers: c.Covers}
		if m := quotedRE.FindStringSubmatch(c.Outcome); m != nil {
			mc.Message = m[1] + m[2]
		}
		if mc.Conditions == nil {
			mc.Conditions = map[string]string{}
		}
		if mc.Covers == nil {
			mc.Covers = []string{}
		}
		cases = append(cases, mc)
	}
	return len(cases), store.Write(t.Path(MatrixCasesFile), cases)
}

// noteSection is the text under a heading of a scout's note, up to its next heading; "" when it has none or says
// nothing was found.
func noteSection(text, heading string) string {
	var out []string
	in := false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "#*: "))
		isHeading := strings.HasPrefix(strings.TrimSpace(line), "#") || (trimmed != "" && noteHeadings[strings.ToLower(trimmed)])
		if isHeading {
			in = strings.EqualFold(trimmed, heading)
			continue
		}
		if in {
			out = append(out, line)
		}
	}
	body := strings.TrimSpace(strings.Join(out, "\n"))
	if body == "" || strings.HasPrefix(strings.ToLower(body), "none found") {
		return ""
	}
	return body
}

var noteHeadings = map[string]bool{"files to change": true, "files to create": true, "test file and helpers": true, "lists to bring up to date": true,
	"shared with other parts": true, "signatures": true, "task lines": true}
