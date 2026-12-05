package core

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"mach/internal/commandenv"
	"mach/internal/num"
	"mach/internal/proc"
	"mach/internal/refusal"
)

// Result is one run of a project command.
type Result struct {
	Command    string  `json:"command"`
	ExitCode   int     `json:"exit_code"` // 124 when the time limit stopped it
	Passed     bool    `json:"passed"`
	Seconds    float64 `json:"seconds"` // to a tenth of a second
	OutputTail string  `json:"output_tail"`
	Output     string  `json:"-"` // all it printed, standard output then standard error
}

// TimedOut reports whether the time limit stopped the run.
func (r *Result) TimedOut() bool { return r.ExitCode == 124 }

// RunCommand runs one of the project's commands in this build's working copy (or in folder, a folder of it), with the
// stations' one environment (commandenv) and a time limit. A command that cannot be read or is not installed is
// refused (command-unparsable, command-missing); one that ran and failed is a Result.
func (b *Build) RunCommand(command string, timeout time.Duration, folder string) (*Result, error) {
	where := folder
	if where == "" {
		where = b.Work()
	}
	argv, err := proc.Split(command)
	if err != nil {
		return nil, refusal.Newf("command-unparsable", "Cannot parse the command '%s': %v.", command, err)
	}
	environ, argv := b.Env().For(b.Work(), argv)
	if len(argv) == 0 || !installed(argv[0], where, environ) {
		name := command
		if len(argv) > 0 {
			name = argv[0]
		}
		return nil, refusal.Newf("command-missing", "'%s' is not installed or not on PATH, so '%s' cannot run in the ticket's working copy.", name, command)
	}
	if !filepath.IsAbs(argv[0]) && !strings.Contains(argv[0], "/") {
		if path, err := lookPath(argv[0], environ); err == nil {
			argv[0] = path
		}
	} else if !filepath.IsAbs(argv[0]) {
		argv[0] = filepath.Join(where, argv[0])
	}
	began := time.Now()
	ran, err := proc.Run(b.Ctx, proc.Cmd{Argv: argv, Dir: where, Env: environ, Timeout: timeout})
	took := time.Since(began).Seconds()
	var nf *proc.NotFound
	if errors.As(err, &nf) {
		return nil, refusal.Newf("command-missing", "'%s' is not installed or not on PATH, so '%s' cannot run in the ticket's working copy.", argv[0], command)
	}
	if err != nil {
		return nil, fmt.Errorf("running %s: %w", command, err)
	}
	out := ran.Stdout
	if ran.Stderr != "" {
		out += "\n" + ran.Stderr
	}
	if ran.TimedOut {
		out = fmt.Sprintf("Still running after %d seconds; stopped.", int(timeout.Seconds()))
	}
	hint := ""
	if ran.Code != 0 && ran.Code != 124 {
		hint = commandenv.NetworkHint(out)
	}
	limit := ExcerptLimit
	if hint != "" {
		limit -= len([]rune(hint)) + 2
	}
	tail := Excerpt(out, limit)
	if hint != "" {
		tail += "\n\n" + hint
	}
	return &Result{Command: command, ExitCode: ran.Code, Passed: ran.Code == 0, Seconds: Round1(took), OutputTail: tail, Output: out}, nil
}

// Round1 is x to a tenth.
func Round1(x float64) float64 { return num.Round(x, 1) }

func installed(name, where string, environ []string) bool {
	if strings.Contains(name, "/") {
		path := name
		if !filepath.IsAbs(path) {
			path = filepath.Join(where, name)
		}
		info, err := os.Stat(path)
		return err == nil && info.Mode().IsRegular()
	}
	if info, err := os.Stat(filepath.Join(where, name)); err == nil && info.Mode().IsRegular() {
		return true
	}
	_, err := lookPath(name, environ)
	return err == nil
}

// lookPath finds a program on the PATH the command will run with.
func lookPath(name string, environ []string) (string, error) {
	path := ""
	for _, kv := range environ {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			dir = "."
		}
		full := filepath.Join(dir, name)
		if info, err := os.Stat(full); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return full, nil
		}
	}
	return exec.LookPath(name)
}

// What a failing command's output shows the builder (Excerpt). Every place that shows a failure uses it.
const (
	ExcerptLimit     = 4000
	excerptHead      = 12
	excerptTail      = 40
	excerptLineChars = 400
)

var (
	excerptMarkRE  = regexp.MustCompile(`(?i)error|warn|fail|not permitted|traceback|exception|panic|fatal|^\s*E\s{2,}`)
	excerptNoiseRE = regexp.MustCompile(`(?i)couldn't create cache file .*xcrun_db|xcrun_db-\S*.*Operation not permitted`)
)

// Excerpt is the part of a command's output a person needs to see: its first lines, its last lines, and between them
// every line that names an error, a warning, a failure, a refused permission or a traceback, each with a line either
// side. A marker says how many lines were left out at each gap; known environment noise is dropped. At most limit
// characters.
func Excerpt(output string, limit int) string {
	text := strings.TrimSpace(output)
	var all []string
	for _, l := range splitLines(text) {
		all = append(all, strings.TrimRight(l, " \t\r\f\v"))
	}
	noise := 0
	for _, l := range all {
		if excerptNoiseRE.MatchString(l) {
			noise++
		}
	}
	if noise == 0 && len([]rune(text)) <= limit {
		return text
	}
	var lines []string
	for _, l := range all {
		if excerptNoiseRE.MatchString(l) {
			continue
		}
		if r := []rune(l); len(r) > excerptLineChars {
			l = string(r[:excerptLineChars]) + " ..."
		}
		lines = append(lines, l)
	}
	total := len(lines)
	note := ""
	if noise > 0 {
		note = fmt.Sprintf("[%d line(s) of known environment noise left out]", noise)
	}
	var marked []int
	for i, l := range lines {
		if excerptMarkRE.MatchString(l) {
			marked = append(marked, i)
		}
	}
	render := func(head, tail int, windows []int) string {
		keep := map[int]bool{}
		for i := 0; i < min(head, total); i++ {
			keep[i] = true
		}
		for i := max(0, total-tail); i < total; i++ {
			keep[i] = true
		}
		for _, w := range windows {
			for _, i := range []int{w - 1, w, w + 1} {
				if i >= 0 && i < total {
					keep[i] = true
				}
			}
		}
		idx := make([]int, 0, len(keep))
		for i := range keep {
			idx = append(idx, i)
		}
		slices.Sort(idx)
		var out []string
		if note != "" {
			out = append(out, note)
		}
		previous := -1
		for _, i := range idx {
			if i > previous+1 {
				out = append(out, fmt.Sprintf("[... %d line(s) left out ...]", i-previous-1))
			}
			out = append(out, lines[i])
			previous = i
		}
		if previous < total-1 {
			out = append(out, fmt.Sprintf("[... %d line(s) left out ...]", total-previous-1))
		}
		return strings.Join(out, "\n")
	}
	head, tail, windows := excerptHead, excerptTail, marked
	shown := render(head, tail, windows)
	for len([]rune(shown)) > limit && len(windows) > 0 { // the earliest errors are kept longest
		windows = windows[:len(windows)-1]
		shown = render(head, tail, windows)
	}
	for len([]rune(shown)) > limit && (tail > 10 || head > 3) {
		tail, head = max(10, tail-10), max(3, head-3)
		shown = render(head, tail, windows)
	}
	if r := []rune(shown); len(r) > limit {
		marker := "\n[... part left out ...]\n"
		keep := max(limit-len(marker), 0)
		shown = string(r[:keep/3]) + marker + string(r[len(r)-(keep-keep/3):])
	}
	return shown
}

func splitLines(text string) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}
