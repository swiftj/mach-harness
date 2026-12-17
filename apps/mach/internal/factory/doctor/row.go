package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/proc"
)

// The statuses a row can have.
const (
	OK         = "ok"
	Warn       = "warn"
	Fail       = "fail"
	NotChecked = "not_checked"
)

// Statuses are every status, in the order the summary counts them.
var Statuses = []string{OK, Warn, Fail, NotChecked}

// Row is one check: 0.38.1's fields, which the run skill and status read.
type Row struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix"` // what to do next; "" only for a row that is ok, or that nothing can change
	// Review is the project's review strategy, on the "Review strategy" row only (0.54.0): the values its words say.
	Review *config.ReviewStrategy `json:"review,omitzero"`
}

func row(id, title, status, detail, fix string) Row {
	return Row{ID: id, Title: title, Status: status, Detail: detail, Fix: fix}
}

// Report is the doctor's answer.
type Report struct {
	Project string         `json:"project"`
	Checks  []Row          `json:"checks"`
	Summary map[string]int `json:"summary"`
	Created []string       `json:"created"`
	Notes   []string       `json:"notes,omitzero"`
}

// Failed reports whether any row failed.
func (r *Report) Failed() bool { return r.Summary[Fail] > 0 }

// Find is the row with this ID, nil when there is none.
func (r *Report) Find(id string) *Row {
	for i := range r.Checks {
		if r.Checks[i].ID == id {
			return &r.Checks[i]
		}
	}
	return nil
}

func (r *Report) count() {
	r.Summary = map[string]int{}
	for _, s := range Statuses {
		r.Summary[s] = 0
	}
	for _, c := range r.Checks {
		r.Summary[c.Status]++
	}
}

var statusWords = map[string]string{OK: "ok", Warn: "warning", Fail: "FAILED", NotChecked: "not checked"}

// Words is the report for a person: one line per row, then what to do about each problem.
func (r *Report) Words() string {
	var b strings.Builder
	fmt.Fprintf(&b, "MACH check of %s\n\n", r.Project)
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "  %-12s %s: %s\n", statusWords[c.Status], c.Title, c.Detail)
	}
	if len(r.Created) > 0 {
		b.WriteString("\nCreated:\n")
		for _, f := range r.Created {
			fmt.Fprintf(&b, "  %s/\n", f)
		}
	}
	first := true
	for _, c := range r.Checks {
		if (c.Status == Fail || c.Status == Warn) && c.Fix != "" {
			if first {
				b.WriteString("\nWhat to do:\n")
				first = false
			}
			fmt.Fprintf(&b, "  - %s: %s\n", c.Title, c.Fix)
		}
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&b, "\n%s\n", n)
	}
	b.WriteString("\nThe Factory supervisor is not checked here; for it, run /mach factory status.\n")
	fmt.Fprintf(&b, "%d ok, %d warnings, %d failed, %d not checked.", r.Summary[OK], r.Summary[Warn], r.Summary[Fail], r.Summary[NotChecked])
	return b.String()
}

// ran is how a program the doctor asked something ended. Code is -1 when it could not be run or did not answer in
// time, and Why then says which, as the end of a sentence ("did not answer within 10 seconds").
type ran struct {
	Code   int
	Out    string
	Err    string
	Why    string
	Signal bool
}

func (r ran) ok() bool       { return r.Code == 0 }
func (r ran) answered() bool { return r.Code >= 0 }
func (r ran) both() string   { return strings.ToLower(r.Out + "\n" + r.Err) }

// ask runs one program with a time limit and an explicit argument list, never a shell.
func (s *session) ask(ctx context.Context, dir string, limit time.Duration, argv ...string) ran {
	res, err := proc.Run(ctx, proc.Cmd{Argv: argv, Dir: dir, Env: s.environ, Timeout: limit})
	if err != nil {
		var nf *proc.NotFound
		if errors.As(err, &nf) {
			return ran{Code: -1, Why: "could not be started (it is not installed)"}
		}
		return ran{Code: -1, Why: fmt.Sprintf("could not be started (%v)", err)}
	}
	if res.TimedOut {
		return ran{Code: -1, Why: fmt.Sprintf("did not answer within %d seconds", int(limit/time.Second))}
	}
	return ran{Code: res.Code, Out: res.Stdout, Err: res.Stderr}
}

// which finds a program on the PATH this command was given (never this process's own), "" when it is not there.
func (s *session) which(name string) string {
	if strings.ContainsRune(name, filepath.Separator) || strings.Contains(name, "/") {
		if executable(name) {
			return name
		}
		return ""
	}
	exts := []string{""}
	if runtime.GOOS == "windows" {
		exts = []string{".exe", ".cmd", ".bat", ""}
	}
	for _, dir := range filepath.SplitList(s.env("PATH")) {
		if dir == "" {
			dir = "."
		}
		for _, ext := range exts {
			path := filepath.Join(dir, name+ext)
			if executable(path) {
				return path
			}
		}
	}
	return ""
}

func executable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode()&0o111 != 0
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// firstLine is the first line of text, cut to n characters.
func firstLine(text string, n int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.TrimSpace(line)
	if len([]rune(line)) > n {
		line = string([]rune(line)[:n])
	}
	return line
}

// listed is up to n items joined with ", ", and " and more" when there are more.
func listed(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:n], ", ") + " and more"
}
