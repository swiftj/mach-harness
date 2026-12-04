// Package lanes is skills/build/scripts/lanes.py: which of a plan's tasks could be built at the same time (the lane plan),
// and what is wrong with a plan's lanes additions (check-plan's problems). Only what build.py reaches is here:
// uses_additions, problems and plan, and what they call. The measuring half (lanes_wall, estimate, predict, the archive and
// cell readers, the words and the command line) is not: build.py never calls it.
//
// Tasks are parse_plan's output: a list of *pyjson.Map with "id", "kind", "files", "ids" and the rest. A task ID is
// compared and printed as str() gives it (parse_plan's IDs are always strings).
//
// It serves the build station of the one `mach` program (`mach build ...`), in place of the Python script build.py loads.
package lanes

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"mach/station/internal/pyjson"
)

// ParsePlan is the build station's parse_plan, set by the build package when it starts (lanes.py's load_parse_plan loads it
// from build.py; in Go that would be an import cycle). It returns parse_plan's (tasks, touch) as a two-item []any. Nothing
// build.py reaches in this package calls it: build.py passes tasks and touch in.
var ParsePlan func(text string) (any, error)

// Phases is PHASES; Headings is HEADINGS.
var (
	Phases   = []string{"before", "lanes", "after"}
	Headings = map[string]string{"before": "Before the lanes", "lanes": "Lanes", "after": "After the lanes"}
)

// The patterns of lanes.py, with Python's \s and \d spelled out (see pytext.go). Each `$` in the Python is at the end of a
// line that str.splitlines() made, which holds no "\n", so Go's end of text is the same place.
var (
	TaskRE       = regexp.MustCompile(`^` + S + `*[-*+]` + S + `+\[([ xX])\]` + S + `+((?:R` + D + `+-)?T` + D + `+)` + S + `+\[(test|impl|contract|refactor|docs)\]` + S + `+(.*)$`)
	SectionRE    = regexp.MustCompile(`^##` + S + `+(.+?)` + S + `*$`)
	SubheadingRE = regexp.MustCompile(`^###` + S + `+(.+?)` + S + `*$`)
	TrailingRE   = regexp.MustCompile(`\(([^()]*)\)` + S + `*$`)
	// RequirementRE is r"^(?:FR|AC)-\d{2,}$": Python's $ also matches before one final "\n".
	RequirementRE = regexp.MustCompile(`^(?:FR|AC)-` + D + `{2,}\n?$`)
	FenceRE       = regexp.MustCompile("^" + S + "*(```|~~~)")
)

// Walked is one task line as task_walk reads it: (task id, kind, body, part heading key or "" for None).
type Walked struct {
	ID, Kind, Body, Phase string
}

// TaskWalk is task_walk: each task line of the Tasks section, and the sub-headings in order.
func TaskWalk(text string) ([]Walked, []string) {
	var found []Walked
	var headings []string
	section := ""
	fence := ""
	current := ""
	for _, line := range pySplitlines(text) {
		if heading := SectionRE.FindStringSubmatch(line); heading != nil {
			section = strings.ToLower(heading[1])
			fence = ""
			continue
		}
		if section != "tasks" {
			continue
		}
		if opened := FenceRE.FindStringSubmatch(line); opened != nil {
			if fence == "" {
				fence = opened[1][:1]
			} else if opened[1][:1] == fence {
				fence = ""
			}
			continue
		}
		var sub []string
		if fence == "" {
			sub = SubheadingRE.FindStringSubmatch(line)
		}
		if sub != nil {
			headings = append(headings, sub[1])
			if key := headingKey(sub[1]); key != "" {
				current = key
			}
			continue
		}
		if match := TaskRE.FindStringSubmatch(line); match != nil {
			found = append(found, Walked{match[2], match[3], match[4], current})
		}
	}
	return found, headings
}

func headingKey(title string) string {
	wanted := strings.ToLower(strings.Join(pyFields(title), " "))
	for _, key := range Phases {
		if strings.ToLower(Headings[key]) == wanted {
			return key
		}
	}
	return ""
}

// afterOf is _after_of: the tasks named with `after Tnn` in the task's trailing brackets, in order, without repeats.
func afterOf(body string) []string {
	trailing := TrailingRE.FindStringSubmatch(body)
	if trailing == nil {
		return []string{}
	}
	seen := []string{}
	for _, name := range afterFindAll(trailing[1]) {
		name = strings.ToUpper(name)
		if !contains(seen, name) {
			seen = append(seen, name)
		}
	}
	return seen
}

// UsesAdditions is uses_additions: whether the plan's author used a part heading or an `after Tnn` mark.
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

// Annotate is annotate: each task (a copy) with "phase" and "after" set.
func Annotate(text string, tasks []any) []*pyjson.Map {
	lines, _ := TaskWalk(text)
	anyHeading := false
	for _, w := range lines {
		if w.Phase != "" {
			anyHeading = true
		}
	}
	byPosition := len(lines) == len(tasks)
	if byPosition {
		for i := range tasks {
			id, ok := pyjson.Dict(tasks[i]).Get("id").(string)
			if !ok || lines[i].ID != id {
				byPosition = false
				break
			}
		}
	}
	byID := map[string]Walked{}
	for _, w := range lines {
		if _, ok := byID[w.ID]; !ok {
			byID[w.ID] = w
		}
	}
	out := make([]*pyjson.Map, 0, len(tasks))
	for index, item := range tasks {
		task := pyjson.Dict(item)
		var entry *Walked
		if byPosition {
			entry = &lines[index]
		} else if w, ok := byID[str(task.Get("id"))]; ok {
			entry = &w
		}
		var phase string
		var after []string
		if entry == nil {
			phase, after = "lanes", []string{}
			if anyHeading {
				phase = "after"
			}
		} else {
			phase = "lanes"
			if anyHeading {
				phase = entry.Phase
				if phase == "" {
					phase = "before"
				}
			}
			after = afterOf(entry.Body)
		}
		copied := task.Copy()
		copied.Set("phase", phase)
		copied.Set("after", toAny(after))
		out = append(out, copied)
	}
	return out
}

// ---------------------------------------------------------------- the rule

func requirements(task *pyjson.Map) []string {
	set := map[string]bool{}
	for _, item := range pyjson.List(task.Get("ids")) {
		if s, ok := item.(string); ok && RequirementRE.MatchString(s) {
			set[s] = true
		}
	}
	return sortedSet(set)
}

func sortedSet(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func intersect(a, b []string) []string {
	in := map[string]bool{}
	for _, s := range a {
		in[s] = true
	}
	common := map[string]bool{}
	for _, s := range b {
		if in[s] {
			common[s] = true
		}
	}
	return sortedSet(common)
}

func idOf(task *pyjson.Map) string { return str(task.Get("id")) }

// reason is _reason: the first rule that puts tasks a and b (a earlier in the plan) in one lane, as a sentence; "" if none.
func reason(a, b *pyjson.Map) string {
	if shared := intersect(stringsOf(a.Get("files")), stringsOf(b.Get("files"))); len(shared) > 0 {
		return fmt.Sprintf("%s and %s share %s", idOf(a), idOf(b), shared[0])
	}
	ka, aIsStr := a.Get("kind").(string)
	kb, bIsStr := b.Get("kind").(string)
	if aIsStr && bIsStr && ((ka == "test" && kb == "impl") || (ka == "impl" && kb == "test")) {
		if common := intersect(requirements(a), requirements(b)); len(common) > 0 {
			return fmt.Sprintf("%s [%s] and %s [%s] both name %s", idOf(a), str(a.Get("kind")), idOf(b), str(b.Get("kind")), common[0])
		}
	}
	if contains(stringsOf(b.Get("after")), idOf(a)) {
		return fmt.Sprintf("%s is after %s", idOf(b), idOf(a))
	}
	if contains(stringsOf(a.Get("after")), idOf(b)) {
		return fmt.Sprintf("%s is after %s", idOf(a), idOf(b))
	}
	return ""
}

// Plan is plan: the lane plan, {"before", "lanes", "after", "joined_because", "single_reason", "ties"}. touch is not read
// (every task's files already include the touch map's rows).
func Plan(text string, tasks []any, touch *pyjson.Map) *pyjson.Map {
	_ = touch
	annotated := Annotate(text, tasks)
	before, after := []any{}, []any{}
	var part []*pyjson.Map
	for _, t := range annotated {
		switch t.Get("phase") {
		case "before":
			before = append(before, t.Get("id"))
		case "after":
			after = append(after, t.Get("id"))
		case "lanes":
			part = append(part, t)
		}
	}

	parent := make([]int, len(part))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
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

	joined := []any{}
	for j := range part {
		for i := 0; i < j; i++ {
			if find(i) == find(j) {
				continue
			}
			why := reason(part[i], part[j])
			if why != "" && union(i, j) {
				joined = append(joined, pyjson.M("tasks", []any{part[i].Get("id"), part[j].Get("id")}, "why", why))
			}
		}
	}

	var singleReason any
	var fileless []string
	for _, t := range part {
		if !pyjson.Truthy(t.Get("files")) {
			fileless = append(fileless, idOf(t))
		}
	}
	if len(fileless) > 0 && len(part) > 1 {
		shown := fileless
		if len(shown) > 5 {
			shown = shown[:5]
		}
		names := strings.Join(shown, ", ")
		if len(fileless) > 5 {
			names += fmt.Sprintf(" and %d more", len(fileless)-5)
		}
		verb, pronoun := "name", "they"
		if len(fileless) == 1 {
			verb, pronoun = "names", "it"
		}
		singleReason = fmt.Sprintf("%s %s no file, so %s cannot be placed and the lanes part is one lane.", names, verb, pronoun)
		anchor := position(part, fileless[0])
		for k := range part {
			if union(anchor, k) {
				pair := []*pyjson.Map{part[anchor], part[k]}
				sort.SliceStable(pair, func(x, y int) bool { return position(part, idOf(pair[x])) < position(part, idOf(pair[y])) })
				joined = append(joined, pyjson.M("tasks", []any{pair[0].Get("id"), pair[1].Get("id")}, "why", fileless[0]+" names no file"))
			}
		}
	}

	var roots []int
	groups := map[int][]int{}
	for k := range part {
		root := find(k)
		if _, ok := groups[root]; !ok {
			roots = append(roots, root)
		}
		groups[root] = append(groups[root], k)
	}
	ordered := make([][]int, 0, len(roots))
	for _, root := range roots {
		ordered = append(ordered, groups[root])
	}
	sort.SliceStable(ordered, func(x, y int) bool { return ordered[x][0] < ordered[y][0] })
	lanes := []any{}
	for n, members := range ordered {
		ids := []any{}
		files := map[string]bool{}
		for _, k := range members {
			ids = append(ids, part[k].Get("id"))
			for _, name := range stringsOf(part[k].Get("files")) {
				files[name] = true
			}
		}
		lanes = append(lanes, pyjson.M("lane", fmt.Sprintf("L%d", n+1), "tasks", ids, "files", toAny(sortedSet(files))))
	}

	var names []string
	counts := map[string][]any{}
	for _, task := range part {
		for _, name := range stringsOf(task.Get("files")) {
			if _, ok := counts[name]; !ok {
				names = append(names, name)
			}
			counts[name] = append(counts[name], task.Get("id"))
		}
	}
	sort.SliceStable(names, func(x, y int) bool {
		if len(counts[names[x]]) != len(counts[names[y]]) {
			return len(counts[names[x]]) > len(counts[names[y]])
		}
		return names[x] < names[y]
	})
	ties := []any{}
	for _, name := range names {
		if len(counts[name]) > 1 {
			ties = append(ties, pyjson.M("file", name, "tasks", counts[name]))
		}
	}
	return pyjson.M("before", before, "lanes", lanes, "after", after, "joined_because", joined, "single_reason", singleReason, "ties", ties)
}

// position is _position: the index of the first task of part with that ID.
func position(part []*pyjson.Map, taskID string) int {
	for k, t := range part {
		if idOf(t) == taskID {
			return k
		}
	}
	return -1
}

// ---------------------------------------------------------------- what check-plan verifies

// unreachable is _unreachable: the [impl] tasks of one sequence the build station could never complete.
func unreachable(sequence []*pyjson.Map) []string {
	var found []string
	for j, task := range sequence {
		if task.Get("kind") != "impl" {
			continue
		}
		var earliers []string
		stranded := map[string][]string{}
		for _, identifier := range requirements(task) {
			last := -1
			for k := 0; k < j; k++ {
				if sequence[k].Get("kind") == "test" && contains(requirements(sequence[k]), identifier) {
					last = k
				}
			}
			if last < 0 {
				continue
			}
			for k := last + 1; k < j; k++ {
				if sequence[k].Get("kind") == "impl" {
					earlier := idOf(sequence[k])
					if _, ok := stranded[earlier]; !ok {
						earliers = append(earliers, earlier)
					}
					stranded[earlier] = append(stranded[earlier], identifier)
					break
				}
			}
		}
		for _, earlier := range earliers {
			found = append(found, fmt.Sprintf("%s [impl] implements %s, but every [test] task for them in its lane comes before "+
				"%s [impl], which could then never go green.", idOf(task), strings.Join(stranded[earlier], ", "), earlier))
		}
	}
	return found
}

func phaseList() string {
	quoted := make([]string, len(Phases))
	for i, k := range Phases {
		quoted[i] = "'### " + Headings[k] + "'"
	}
	return strings.Join(quoted, ", ")
}

func phaseIndex(key string) int {
	for i, k := range Phases {
		if k == key {
			return i
		}
	}
	return -1
}

// Problems is problems: what is wrong with the plan's lanes additions, as sentences for check-plan (empty when nothing is).
func Problems(text string, tasks []any, touch *pyjson.Map) []string {
	found := []string{}
	lines, headings := TaskWalk(text)
	used := UsesAdditions(text)
	var seen []string
	for _, title := range headings {
		key := headingKey(title)
		if key == "" {
			if !used {
				continue
			}
			found = append(found, fmt.Sprintf("The Tasks section has the sub-heading '### %s'. The only sub-headings it may have are ", title)+
				phaseList()+", in that order.")
			continue
		}
		if contains(seen, key) {
			found = append(found, fmt.Sprintf("The sub-heading '### %s' appears more than once in the Tasks section.", Headings[key]))
		} else if len(seen) > 0 && phaseIndex(key) < phaseIndex(seen[len(seen)-1]) {
			found = append(found, fmt.Sprintf("The sub-heading '### %s' comes after '### %s'. They go in the order ", Headings[key], Headings[seen[len(seen)-1]])+
				phaseList()+".")
		}
		seen = append(seen, key)
	}
	if len(seen) > 0 {
		var loose []string
		for _, w := range lines {
			if w.Phase == "" {
				loose = append(loose, w.ID)
			}
		}
		if len(loose) > 0 {
			verb := "come"
			if len(loose) == 1 {
				verb = "comes"
			}
			found = append(found, fmt.Sprintf("%s %s before the first sub-heading of the Tasks section. Put every task under one of them.",
				strings.Join(loose, ", "), verb))
		}
	}

	annotated := Annotate(text, tasks)
	order := map[string]int{}
	phaseOf := map[string]string{}
	for k, t := range annotated {
		order[idOf(t)] = k
		phaseOf[idOf(t)] = str(t.Get("phase"))
	}
	for _, task := range annotated {
		id := idOf(task)
		for _, name := range stringsOf(task.Get("after")) {
			where, known := order[name]
			switch {
			case !known:
				found = append(found, fmt.Sprintf("%s is after %s, but the plan has no task %s.", id, name, name))
			case name == id:
				found = append(found, fmt.Sprintf("%s names itself with 'after'.", id))
			case where > order[id]:
				found = append(found, fmt.Sprintf("%s is after %s, but %s comes later in the plan. 'after' names an earlier task.", id, name, name))
			case phaseOf[name] == "after":
				found = append(found, fmt.Sprintf("%s is after %s, which is after the lanes. 'after' may name only a task before the lanes or in them.", id, name))
			}
		}
	}

	tested := map[string]bool{}
	built := map[string]bool{}
	for _, t := range annotated {
		if t.Get("phase") != "before" {
			continue
		}
		for _, i := range requirements(t) {
			if t.Get("kind") == "test" {
				tested[i] = true
			}
			if t.Get("kind") == "impl" {
				built[i] = true
			}
		}
	}
	var openIDs []string
	for _, i := range sortedSet(tested) {
		if !built[i] {
			openIDs = append(openIDs, i)
		}
	}
	if len(openIDs) > 0 {
		pronoun := "them"
		if len(openIDs) == 1 {
			pronoun = "it"
		}
		found = append(found, fmt.Sprintf("The tasks before the lanes test %s but no [impl] task before the lanes names "+
			"%s, so the suite would be red where the lanes start and no lane could go green. "+
			"Move the [impl] task before the lanes, or the test into the lanes.", strings.Join(openIDs, ", "), pronoun))
	}

	lanePlan := Plan(text, tasks, touch)
	byID := map[string]*pyjson.Map{}
	for _, t := range annotated {
		byID[idOf(t)] = t
	}
	for _, item := range pyjson.List(lanePlan.Get("lanes")) {
		lane := pyjson.Dict(item)
		var sequence []*pyjson.Map
		for _, id := range pyjson.List(lane.Get("tasks")) {
			sequence = append(sequence, byID[str(id)])
		}
		for _, sentence := range unreachable(sequence) {
			found = append(found, fmt.Sprintf("In lane %s: %s", str(lane.Get("lane")), sentence))
		}
	}
	return found
}
