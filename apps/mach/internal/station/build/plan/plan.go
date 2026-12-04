// Package plan reads a ticket's plan.md as the build station builds it: the task lines of its "## Tasks" section and
// its file touch map. It is pure (text in, tasks out), so the intent station's plan check, the lanes calculator, the
// Factory's schedule and the merge station read a plan exactly as the build does.
//
// A task line, as the plan template writes it:
//
//   - [ ] T02 [impl] <what> — `<file>`, `<file>` (<FR-NN>)
//
// The files are the backticked paths after the line's last em dash; backticked words earlier on the line are prose.
package plan

import (
	"regexp"
	"slices"
	"strings"
)

// Kinds are the kinds a task may have, in the plan template's order.
var Kinds = []string{"test", "impl", "contract", "refactor", "docs"}

// StepFor is the station step that completes a task of each kind.
var StepFor = map[string]string{"test": "red", "impl": "green", "contract": "done", "refactor": "done", "docs": "done"}

// CommitPrefix is the conventional-commit word a task's commit message starts with.
var CommitPrefix = map[string]string{"test": "test", "impl": "feat", "contract": "chore", "refactor": "refactor", "docs": "docs"}

var (
	// TaskRE is one task line: its box, its ID (T01, or R2-T01 for a revision's task), its kind and the rest.
	TaskRE = regexp.MustCompile(`^\s*[-*+]\s+\[([ xX])\]\s+((?:R\d+-)?T\d+)\s+\[(test|impl|contract|refactor|docs)\]\s+(.*)$`)
	// IDRE is a spec ID a task names: a requirement, an invariant or an acceptance scenario.
	IDRE        = regexp.MustCompile(`\b(?:FR|INV|AC)-\d{2,}\b`)
	pathRE      = regexp.MustCompile("`([^`\\s()<>]+)`")
	pathTokenRE = regexp.MustCompile(`^[\w.+\-\[\]]+(?:/[\w.+\-\[\]]+)*$`)
	headingRE   = regexp.MustCompile(`^##\s+(.+?)\s*$`)
	touchIDRE   = regexp.MustCompile(`(?:R\d+-)?T\d+`)
)

// FilesSeparator comes before a task line's files.
const FilesSeparator = " — "

// Task is one task line of a plan.
type Task struct {
	ID     string   `json:"id"`
	Kind   string   `json:"kind"`
	Text   string   `json:"text"`
	IDs    []string `json:"ids"`
	Status string   `json:"status"` // "done" when the line's box is ticked, else "pending"
	Files  []string `json:"files"`  // the line's own files and every file the touch map gives the task, sorted
}

// Touch is the plan's file touch map: a file and the IDs of the tasks that touch it.
type Touch map[string][]string

// IsPathToken reports whether a backticked word is a relative file path as a plan writes one: no address, URL,
// absolute path or parent step.
func IsPathToken(token string) bool {
	if !pathTokenRE.MatchString(token) || strings.HasPrefix(token, "-") || len([]rune(token)) > 255 {
		return false
	}
	for _, part := range strings.Split(token, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

// LineFiles are the files a task line names: the backticked paths after its last em dash.
func LineFiles(body string) []string {
	at := strings.LastIndex(body, FilesSeparator)
	if at < 0 {
		return nil
	}
	var out []string
	for _, m := range pathRE.FindAllStringSubmatch(body[at+len(FilesSeparator):], -1) {
		if IsPathToken(m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// IDs are the spec IDs a text names, sorted, each once.
func IDs(text string) []string { return sorted(IDRE.FindAllString(text, -1)) }

// Parse reads a plan: its tasks in order, and its file touch map. A section starts at a "## <name>" line, its name read
// in any letter case; fenced blocks are not looked at, so every task line is read wherever it stands.
func Parse(text string) ([]Task, Touch) {
	var tasks []Task
	var lineFiles [][]string
	touch := Touch{}
	var order []string
	section := ""
	for _, line := range lines(text) {
		if m := headingRE.FindStringSubmatch(line); m != nil {
			section = strings.ToLower(m[1])
			continue
		}
		switch {
		case section == "tasks":
			if m := TaskRE.FindStringSubmatch(line); m != nil {
				status := "pending"
				if strings.ToLower(m[1]) == "x" {
					status = "done"
				}
				tasks = append(tasks, Task{ID: m[2], Kind: m[3], Text: strings.TrimSpace(m[4]), IDs: IDs(m[4]), Status: status})
				lineFiles = append(lineFiles, LineFiles(m[4]))
			}
		case section == "file touch map" && strings.HasPrefix(strings.TrimSpace(line), "|"):
			cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
			for i := range cells {
				cells[i] = strings.TrimSpace(cells[i])
			}
			if len(cells) >= 3 && strings.Contains(cells[0], "`") {
				name := strings.TrimSpace(strings.Trim(cells[0], "`"))
				if IsPathToken(name) {
					if _, seen := touch[name]; !seen {
						order = append(order, name)
					}
					touch[name] = touchIDRE.FindAllString(cells[len(cells)-1], -1)
				}
			}
		}
	}
	for i := range tasks {
		files := append([]string(nil), lineFiles[i]...)
		for _, name := range order {
			if slices.Contains(touch[name], tasks[i].ID) {
				files = append(files, name)
			}
		}
		tasks[i].Files = sorted(files)
	}
	return tasks, touch
}

// Tick marks a task done in a plan's text: the first unticked line of that task gets its box ticked.
func Tick(text, taskID string) string {
	pattern := regexp.MustCompile(`(?m)^(\s*[-*+]\s+)\[ \](\s+` + regexp.QuoteMeta(taskID) + `\s)`)
	done := false
	return pattern.ReplaceAllStringFunc(text, func(s string) string {
		if done {
			return s
		}
		done = true
		m := pattern.FindStringSubmatch(s)
		return m[1] + "[x]" + m[2]
	})
}

// lines splits text as a reader of lines does: "\n", "\r\n" and "\r" all end a line.
func lines(text string) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func sorted(items []string) []string {
	out := append([]string{}, items...)
	slices.Sort(out)
	return slices.Compact(out)
}
