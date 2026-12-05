// Package lanes is the lane rule (M22 design, 4.1 to 4.4): which of a plan's tasks could be built at the same time, what
// is wrong with a plan's lanes additions, and, read-only, what lanes would have saved a past build (0.38.1:
// skills/build/scripts/lanes.py).
//
// A lane is a chain of plan tasks that shares no file and no requirement with any other chain and does not depend on
// one. Within the plan's lanes part, two tasks are in the same lane when any of these holds:
//
//  1. they share a file (a file in either task's files: the task line and the file touch map);
//  2. one is [test], the other [impl], and they name a common FR or AC ID (invariants are not counted);
//  3. one names the other with `after Tnn` in its trailing brackets;
//  4. a task in the lanes part names no file: it cannot be placed, so the whole lanes part is one lane.
//
// The lanes are the connected groups this makes, numbered L1, L2, ... by the plan position of each one's first task;
// inside a lane, tasks keep plan order. The same plan always gives the same lanes. Nothing here is decided by an agent.
//
// The plan may divide its task list with the sub-headings `### Before the lanes`, `### Lanes` and `### After the lanes`
// inside `## Tasks`. With none, the whole list is the lanes part. That is the calculator's reading, which Show and Measure
// give for any plan; the build station builds a plan in lanes only when it uses a part heading or an `after` mark
// (UsesAdditions), and a plan with neither one task at a time.
//
// The package takes the tasks plan.Parse reads and never imports the build station.
package lanes

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"mach/internal/station/build/plan"
)

// Parts are the three parts of a plan's task list, in order, and their headings.
var (
	Parts    = []string{"before", "lanes", "after"}
	Headings = map[string]string{"before": "Before the lanes", "lanes": "Lanes", "after": "After the lanes"}
)

var (
	sectionRE     = regexp.MustCompile(`^##\s+(.+?)\s*$`)
	subheadingRE  = regexp.MustCompile(`^###\s+(.+?)\s*$`)
	trailingRE    = regexp.MustCompile(`\(([^()]*)\)\s*$`)
	afterRE       = regexp.MustCompile(`(?i)\bafter\s+((?:R\d+-)?T\d+)\b`)
	requirementRE = regexp.MustCompile(`^(?:FR|AC)-\d{2,}$`)
	fenceRE       = regexp.MustCompile("^\\s*(```|~~~)")
)

// Walked is one task line of the Tasks section as TaskWalk reads it.
type Walked struct {
	ID, Kind, Body string
	Part           string // the part heading above it: "before", "lanes", "after", or "" above every part heading
}

// TaskWalk is the one reading of the Tasks section every reader of the plan's lanes additions shares: each task line,
// and the sub-headings in order (0.38.1: lanes.py task_walk, the same rule as the intent station's lane_parts).
//
//   - The section is found as plan.Parse finds it: a line `## <name>` starts a section, its name read in any letter case,
//     whether or not it sits in a fenced block; `###` does not start one.
//   - A task line is one plan.Parse reads as a task, inside a fenced block or not: the build builds every task it reads,
//     so a task the lanes did not place would be built nowhere.
//   - A `###` line inside a fenced block is not a sub-heading. A block opens on a line starting with ``` or ~~~ and
//     closes on the next line starting with the same character; one left open runs to the end of the section.
func TaskWalk(text string) ([]Walked, []string) {
	var found []Walked
	var headings []string
	section, fence, current := "", "", ""
	for _, line := range lines(text) {
		if m := sectionRE.FindStringSubmatch(line); m != nil {
			section, fence = strings.ToLower(m[1]), ""
			continue
		}
		if section != "tasks" {
			continue
		}
		if m := fenceRE.FindStringSubmatch(line); m != nil {
			switch {
			case fence == "":
				fence = m[1][:1]
			case m[1][:1] == fence:
				fence = ""
			}
			continue
		}
		if fence == "" {
			if m := subheadingRE.FindStringSubmatch(line); m != nil {
				headings = append(headings, m[1])
				if key := headingKey(m[1]); key != "" {
					current = key
				}
				continue
			}
		}
		if m := plan.TaskRE.FindStringSubmatch(line); m != nil {
			found = append(found, Walked{ID: m[2], Kind: m[3], Body: m[4], Part: current})
		}
	}
	return found, headings
}

func headingKey(title string) string {
	wanted := strings.ToLower(strings.Join(strings.Fields(title), " "))
	for _, key := range Parts {
		if strings.ToLower(Headings[key]) == wanted {
			return key
		}
	}
	return ""
}

// afterOf are the tasks named with `after Tnn` in a task's trailing brackets, in the order written, without repeats.
func afterOf(body string) []string {
	trailing := trailingRE.FindStringSubmatch(body)
	if trailing == nil {
		return []string{}
	}
	seen := []string{}
	for _, m := range afterRE.FindAllStringSubmatch(trailing[1], -1) {
		if name := strings.ToUpper(m[1]); !slices.Contains(seen, name) {
			seen = append(seen, name)
		}
	}
	return seen
}

// UsesAdditions reports whether the plan's author used either addition: a part heading under `## Tasks` (any letter
// case and spacing; not inside a fenced block), or an `after Tnn` mark in a task's trailing brackets. Other sub-headings
// (`### Backend`) are not additions. A plan without them is built one task at a time whatever the lane rule would
// compute: its author never claimed that its parts are independent.
func UsesAdditions(text string) bool {
	found, headings := TaskWalk(text)
	for _, title := range headings {
		if headingKey(title) != "" {
			return true
		}
	}
	for _, w := range found {
		if len(afterOf(w.Body)) > 0 {
			return true
		}
	}
	return false
}

// Annotated is a task with its part and the tasks it names with `after`.
type Annotated struct {
	plan.Task
	Part  string   `json:"phase"` // "before", "lanes" or "after"
	After []string `json:"after"`
}

// Annotate gives each task (as plan.Parse reads it) its part and its `after` marks. With no part heading the whole list
// is the lanes part; with part headings, a task above the first of them counts as before the lanes (Problems says so).
func Annotate(text string, tasks []plan.Task) []Annotated {
	walked, _ := TaskWalk(text)
	anyHeading := false
	for _, w := range walked {
		anyHeading = anyHeading || w.Part != ""
	}
	byPosition := len(walked) == len(tasks)
	for i := 0; byPosition && i < len(tasks); i++ {
		byPosition = walked[i].ID == tasks[i].ID
	}
	byID := map[string]Walked{}
	for _, w := range walked {
		if _, seen := byID[w.ID]; !seen {
			byID[w.ID] = w
		}
	}
	out := make([]Annotated, 0, len(tasks))
	for i, task := range tasks {
		entry, ok := byID[task.ID]
		if byPosition {
			entry, ok = walked[i], true
		}
		a := Annotated{Task: task, After: []string{}}
		switch {
		case !ok && anyHeading:
			a.Part = "after"
		case !ok || !anyHeading:
			a.Part = "lanes"
			if ok {
				a.After = afterOf(entry.Body)
			}
		default:
			a.Part = entry.Part
			if a.Part == "" {
				a.Part = "before"
			}
			a.After = afterOf(entry.Body)
		}
		out = append(out, a)
	}
	return out
}

// ---------------------------------------------------------------- the rule

// Plan is the lane plan of a plan: the tasks before the lanes, the lanes, the tasks after them, and why tasks were
// joined. It is build.json's lanes.plan and lanes[], and what check-plan prints.
type Plan struct {
	Before []string `json:"before"`
	Lanes  []Lane   `json:"lanes"`
	After  []string `json:"after"`
	// JoinedBecause holds one entry for each join that brought two groups together, in the order the rule meets them
	// (tasks in plan order, each against every earlier task), so it explains every lane in the fewest sentences.
	JoinedBecause []Joined `json:"joined_because"`
	// SingleReason is set only when rule 4 made the lanes part one lane.
	SingleReason *string `json:"single_reason"`
	// Ties are the files two or more tasks of the lanes part touch, most-shared first, then by name.
	Ties []Tie `json:"ties"`
}

// Lane is one lane: its tasks in plan order and every file they name.
type Lane struct {
	Lane  string   `json:"lane"` // L1, L2, ...
	Tasks []string `json:"tasks"`
	Files []string `json:"files"`
}

// Joined is why two tasks were put in one lane.
type Joined struct {
	Tasks []string `json:"tasks"`
	Why   string   `json:"why"`
}

// Tie is a file several tasks of the lanes part touch.
type Tie struct {
	File  string   `json:"file"`
	Tasks []string `json:"tasks"`
}

func requirements(t Annotated) []string {
	var out []string
	for _, id := range t.IDs {
		if requirementRE.MatchString(id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func intersect(a, b []string) []string {
	var out []string
	for _, x := range a {
		if slices.Contains(b, x) {
			out = append(out, x)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// reason is the first rule that puts tasks a and b (a earlier in the plan) in one lane, as a sentence; "" if none does.
func reason(a, b Annotated) string {
	if shared := intersect(a.Files, b.Files); len(shared) > 0 {
		return fmt.Sprintf("%s and %s share %s", a.ID, b.ID, shared[0])
	}
	if a.Kind != b.Kind && (a.Kind == "test" || a.Kind == "impl") && (b.Kind == "test" || b.Kind == "impl") {
		if common := intersect(requirements(a), requirements(b)); len(common) > 0 {
			return fmt.Sprintf("%s [%s] and %s [%s] both name %s", a.ID, a.Kind, b.ID, b.Kind, common[0])
		}
	}
	if slices.Contains(b.After, a.ID) {
		return fmt.Sprintf("%s is after %s", b.ID, a.ID)
	}
	if slices.Contains(a.After, b.ID) {
		return fmt.Sprintf("%s is after %s", a.ID, b.ID)
	}
	return ""
}

// Make is the lane plan of a plan's text and its tasks as plan.Parse reads them (every task's files already include
// the file touch map's rows). 0.38.1: lanes.py plan.
func Make(text string, tasks []plan.Task) Plan {
	annotated := Annotate(text, tasks)
	out := Plan{Before: []string{}, After: []string{}, Lanes: []Lane{}, JoinedBecause: []Joined{}, Ties: []Tie{}}
	var part []Annotated
	for _, t := range annotated {
		switch t.Part {
		case "before":
			out.Before = append(out.Before, t.ID)
		case "after":
			out.After = append(out.After, t.ID)
		default:
			part = append(part, t)
		}
	}

	parent := make([]int, len(part))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	union := func(i, j int) bool {
		a, b := find(i), find(j)
		if a == b {
			return false
		}
		parent[max(a, b)] = min(a, b)
		return true
	}
	for j := range part {
		for i := 0; i < j; i++ {
			if find(i) == find(j) {
				continue
			}
			if why := reason(part[i], part[j]); why != "" && union(i, j) {
				out.JoinedBecause = append(out.JoinedBecause, Joined{Tasks: []string{part[i].ID, part[j].ID}, Why: why})
			}
		}
	}

	var fileless []string
	anchor := -1
	for k, t := range part {
		if len(t.Files) == 0 {
			fileless = append(fileless, t.ID)
			if anchor < 0 {
				anchor = k
			}
		}
	}
	if len(fileless) > 0 && len(part) > 1 {
		names := strings.Join(fileless[:min(5, len(fileless))], ", ")
		if len(fileless) > 5 {
			names += fmt.Sprintf(" and %d more", len(fileless)-5)
		}
		verb, pronoun := "name", "they"
		if len(fileless) == 1 {
			verb, pronoun = "names", "it"
		}
		single := fmt.Sprintf("%s %s no file, so %s cannot be placed and the lanes part is one lane.", names, verb, pronoun)
		out.SingleReason = &single
		for k := range part {
			if union(anchor, k) {
				pair := []string{part[anchor].ID, part[k].ID}
				if k < anchor {
					pair = []string{part[k].ID, part[anchor].ID}
				}
				out.JoinedBecause = append(out.JoinedBecause, Joined{Tasks: pair, Why: fileless[0] + " names no file"})
			}
		}
	}

	groups := map[int][]int{}
	var roots []int
	for k := range part {
		root := find(k)
		if _, seen := groups[root]; !seen {
			roots = append(roots, root)
		}
		groups[root] = append(groups[root], k)
	}
	// Each group's members are in plan order, so ordering the groups by their first member numbers the lanes.
	slices.SortFunc(roots, func(a, b int) int { return groups[a][0] - groups[b][0] })
	for n, root := range roots {
		lane := Lane{Lane: fmt.Sprintf("L%d", n+1), Tasks: []string{}, Files: []string{}}
		for _, k := range groups[root] {
			lane.Tasks = append(lane.Tasks, part[k].ID)
			lane.Files = append(lane.Files, part[k].Files...)
		}
		slices.Sort(lane.Files)
		lane.Files = slices.Compact(lane.Files)
		out.Lanes = append(out.Lanes, lane)
	}

	counts := map[string][]string{}
	var names []string
	for _, t := range part {
		for _, name := range t.Files {
			if _, seen := counts[name]; !seen {
				names = append(names, name)
			}
			counts[name] = append(counts[name], t.ID)
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		if d := len(counts[b]) - len(counts[a]); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	for _, name := range names {
		if len(counts[name]) > 1 {
			out.Ties = append(out.Ties, Tie{File: name, Tasks: counts[name]})
		}
	}
	return out
}

// ---------------------------------------------------------------- what check-plan verifies

// unreachable are the [impl] tasks of one sequence the build station could never complete: a later [impl] J naming an
// FR or AC whose [test] tasks all come before an earlier [impl] I (the intent station's unreachable green, over tasks).
func unreachable(sequence []Annotated) []string {
	var found []string
	for j, task := range sequence {
		if task.Kind != "impl" {
			continue
		}
		var order []string
		stranded := map[string][]string{}
		for _, id := range requirements(task) {
			last := -1
			for k := 0; k < j; k++ {
				if sequence[k].Kind == "test" && slices.Contains(requirements(sequence[k]), id) {
					last = k
				}
			}
			if last < 0 {
				continue
			}
			for k := last + 1; k < j; k++ {
				if sequence[k].Kind == "impl" {
					earlier := sequence[k].ID
					if _, seen := stranded[earlier]; !seen {
						order = append(order, earlier)
					}
					stranded[earlier] = append(stranded[earlier], id)
					break
				}
			}
		}
		for _, earlier := range order {
			found = append(found, fmt.Sprintf("%s [impl] implements %s, but every [test] task for them in its lane comes before %s [impl], "+
				"which could then never go green.", task.ID, strings.Join(stranded[earlier], ", "), earlier))
		}
	}
	return found
}

func partList() string {
	var quoted []string
	for _, k := range Parts {
		quoted = append(quoted, "'### "+Headings[k]+"'")
	}
	return strings.Join(quoted, ", ")
}

// Problems is what is wrong with the plan's lanes additions, as sentences for check-plan; none when nothing is. A plan
// without the additions has no problem with them: other sub-headings alone (`### Backend`) are a plan written the old
// way. Being one lane is never a problem. 0.38.1: lanes.py problems.
func Problems(text string, tasks []plan.Task) []string {
	found := []string{}
	walked, headings := TaskWalk(text)
	used := UsesAdditions(text)
	var seen []string
	for _, title := range headings {
		key := headingKey(title)
		if key == "" {
			if used {
				found = append(found, fmt.Sprintf("The Tasks section has the sub-heading '### %s'. The only sub-headings it may have are %s, in that order.", title, partList()))
			}
			continue
		}
		switch {
		case slices.Contains(seen, key):
			found = append(found, fmt.Sprintf("The sub-heading '### %s' appears more than once in the Tasks section.", Headings[key]))
		case len(seen) > 0 && slices.Index(Parts, key) < slices.Index(Parts, seen[len(seen)-1]):
			found = append(found, fmt.Sprintf("The sub-heading '### %s' comes after '### %s'. They go in the order %s.", Headings[key], Headings[seen[len(seen)-1]], partList()))
		}
		seen = append(seen, key)
	}
	if len(seen) > 0 {
		var loose []string
		for _, w := range walked {
			if w.Part == "" {
				loose = append(loose, w.ID)
			}
		}
		if len(loose) > 0 {
			verb := "come"
			if len(loose) == 1 {
				verb = "comes"
			}
			found = append(found, fmt.Sprintf("%s %s before the first sub-heading of the Tasks section. Put every task under one of them.", strings.Join(loose, ", "), verb))
		}
	}

	annotated := Annotate(text, tasks)
	order := map[string]int{}
	partOf := map[string]string{}
	byID := map[string]Annotated{}
	for k, t := range annotated {
		order[t.ID], partOf[t.ID], byID[t.ID] = k, t.Part, t
	}
	for _, task := range annotated {
		for _, name := range task.After {
			at, known := order[name]
			switch {
			case !known:
				found = append(found, fmt.Sprintf("%s is after %s, but the plan has no task %s.", task.ID, name, name))
			case name == task.ID:
				found = append(found, fmt.Sprintf("%s names itself with 'after'.", task.ID))
			case at > order[task.ID]:
				found = append(found, fmt.Sprintf("%s is after %s, but %s comes later in the plan. 'after' names an earlier task.", task.ID, name, name))
			case partOf[name] == "after":
				found = append(found, fmt.Sprintf("%s is after %s, which is after the lanes. 'after' may name only a task before the lanes or in them.", task.ID, name))
			}
		}
	}

	var tested, built []string
	for _, t := range annotated {
		if t.Part != "before" {
			continue
		}
		switch t.Kind {
		case "test":
			tested = append(tested, requirements(t)...)
		case "impl":
			built = append(built, requirements(t)...)
		}
	}
	slices.Sort(tested)
	var open []string
	for _, id := range slices.Compact(tested) {
		if !slices.Contains(built, id) {
			open = append(open, id)
		}
	}
	if len(open) > 0 {
		pronoun := "them"
		if len(open) == 1 {
			pronoun = "it"
		}
		found = append(found, fmt.Sprintf("The tasks before the lanes test %s but no [impl] task before the lanes names %s, so the suite would be red "+
			"where the lanes start and no lane could go green. Move the [impl] task before the lanes, or the test into the lanes.", strings.Join(open, ", "), pronoun))
	}

	for _, lane := range Make(text, tasks).Lanes {
		var sequence []Annotated
		for _, id := range lane.Tasks {
			sequence = append(sequence, byID[id])
		}
		for _, sentence := range unreachable(sequence) {
			found = append(found, fmt.Sprintf("In lane %s: %s", lane.Lane, sentence))
		}
	}
	return found
}

// lines splits text as plan.Parse does: "\n", "\r\n" and "\r" all end a line.
func lines(text string) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}
