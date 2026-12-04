package build

// The plan section of build.py: reading plan.md's tasks and file touch map, and ticking a task done.

import (
	"regexp"
	"sort"
	"strings"

	"mach/station/internal/pyjson"
)

// IsPathToken is is_path_token: a relative file path as a plan writes one (no address, URL, absolute path or parent step).
func IsPathToken(token string) bool {
	if !PathTokenRe.MatchString(token) || strings.HasPrefix(token, "-") || pyjson.Len(token) > 255 {
		return false
	}
	for _, part := range strings.Split(token, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

// TaskLineFiles is task_line_files: the backticked paths after a task line's last em dash.
func TaskLineFiles(body string) []string {
	at := strings.LastIndex(body, FilesSeparator)
	out := []string{}
	if at < 0 {
		return out
	}
	for _, m := range PathRe.FindAllStringSubmatch(body[at+len(FilesSeparator):], -1) {
		if IsPathToken(m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

var (
	headingRe = regexp.MustCompile(`\A##` + S + `+(.+?)` + S + `*\z`)
	touchIDRe = regexp.MustCompile(`(?:R` + D + `+-)?T` + D + `+`)
)

// ParsePlan is parse_plan(text): the tasks in order (each {"id", "kind", "text", "ids", "status", "files"}) and the file
// touch map as {file: [task ids]}, in the order the plan gives them.
func ParsePlan(text string) ([]*pyjson.Map, *pyjson.Map) {
	tasks := []*pyjson.Map{}
	lineFiles := [][]string{}
	touch := pyjson.NewMap()
	section := ""
	for _, line := range pyjson.Splitlines(text) {
		if heading := headingRe.FindStringSubmatch(line); heading != nil {
			section = strings.ToLower(heading[1])
			continue
		}
		if section == "tasks" {
			if m := TaskRe.FindStringSubmatch(line); m != nil {
				body := m[4]
				ids := sortedSet(IDFindAll(body))
				status := "pending"
				if strings.ToLower(m[1]) == "x" {
					status = "done"
				}
				tasks = append(tasks, pyjson.M("id", m[2], "kind", m[3], "text", pyjson.Strip(body), "ids", ids, "status", status))
				lineFiles = append(lineFiles, TaskLineFiles(body))
			}
		} else if section == "file touch map" && strings.HasPrefix(pyjson.Strip(line), "|") {
			cells := strings.Split(strings.Trim(pyjson.Strip(line), "|"), "|")
			for i := range cells {
				cells[i] = pyjson.Strip(cells[i])
			}
			if len(cells) >= 3 && strings.Contains(cells[0], "`") {
				name := pyjson.Strip(strings.Trim(cells[0], "`"))
				if IsPathToken(name) {
					found := touchIDRe.FindAllString(cells[len(cells)-1], -1)
					if found == nil {
						found = []string{}
					}
					touch.Set(name, found)
				}
			}
		}
	}
	for i, task := range tasks {
		id := task.Get("id").(string)
		files := append([]string{}, lineFiles[i]...)
		for _, name := range touch.Keys() {
			for _, item := range touch.Get(name).([]any) {
				if item == id {
					files = append(files, name)
					break
				}
			}
		}
		task.Set("files", sortedSet(files))
	}
	return tasks, touch
}

// ParsePlanAny is ParsePlan as the lanes package takes it (lanes.ParsePlan): (tasks, touch) as a two-item list.
func ParsePlanAny(text string) (any, error) {
	tasks, touch := ParsePlan(text)
	list := make([]any, len(tasks))
	for i, task := range tasks {
		list[i] = task
	}
	return []any{list, touch}, nil
}

// sortedSet is sorted(set(items)): each once, by code point.
func sortedSet(items []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, item := range items {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	sort.Strings(out)
	return out
}

// SortedSet is sorted(set(items)) for the other authors.
func SortedSet(items []string) []string { return sortedSet(items) }

// TickPlan is tick_plan(cell, task_id): the task's box in plan.md marked [x] (the first such line), when plan.md exists.
func TickPlan(cell *Cell, taskID string) error {
	path := pyjson.Join(cell.Root, "plan.md")
	if !pyjson.IsFile(path) {
		return nil
	}
	pattern := regexp.MustCompile(`(?m)^(` + S + `*[-*+]` + S + `+)\[ \](` + S + `+` + regexp.QuoteMeta(taskID) + S + `)`)
	text, err := pyjson.ReadText(path)
	if err != nil {
		return err
	}
	if m := pattern.FindStringSubmatchIndex(text); m != nil {
		text = text[:m[0]] + text[m[2]:m[3]] + "[x]" + text[m[4]:m[5]] + text[m[1]:]
	}
	return WriteText(path, text)
}
