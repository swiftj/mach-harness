package report

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"mach/internal/station/build/core"
	"mach/internal/station/build/suite"
)

// Changes is what this ticket's build changed, without what came in from main.
type Changes struct {
	Base string `json:"base"` // the commit the ticket's changes are compared with
	// Paths are the files the branch's own commits touched, compared with Base; nil when no merge of main came in, and
	// the whole of Base..HEAD is the ticket's.
	Paths []string `json:"paths"`
	Note  string   `json:"note,omitzero"`
}

// OwnChanges is what this ticket's build changed, without what came in from main. With no merge of main since the build
// started that is simply baseline..HEAD. Once main has been merged in (at a revision, or by a person resolving a
// conflict), baseline..HEAD would also show every other ticket's work main brought: then the files are those the
// branch's own commits touched (first parent, merges left out), each compared with the main commit the branch was last
// brought up to date with (its merge base with main, or a newer main commit the records name). 0.38.1: build.py
// own_changes.
func OwnChanges(b *core.Build) Changes {
	work, baseline := b.Work(), b.Record.Baseline
	if b.GitOut(work, "rev-list", "--first-parent", "--merges", baseline+"..HEAD") == "" {
		return Changes{Base: baseline}
	}
	base := ""
	if mainHead := b.GitOut(b.Project, "rev-parse", "HEAD"); mainHead != "" {
		base = b.GitOut(work, "merge-base", "HEAD", mainHead)
	}
	if base == "" {
		base = baseline
	}
	// The branch may hold a newer main than the project's own folder (its upstream's commit, brought in when local main
	// was behind it): the newest main commit the branch was brought up to date with is the base then.
	for i := len(b.Record.MainMerges) - 1; i >= 0; i-- {
		m := b.Record.MainMerges[i]
		if m.MainCommit == nil {
			continue
		}
		newer := *m.MainCommit
		if newer != "" && newer != base && b.IsAncestor(newer, "HEAD") && b.IsAncestor(base, newer) {
			base = newer
			break
		}
	}
	touched := map[string]bool{}
	for _, sha := range strings.Fields(b.Git(work, "rev-list", "--first-parent", "--no-merges", baseline+"..HEAD").Stdout) {
		for _, name := range lines(b.Git(work, "diff-tree", "--no-commit-id", "--name-only", "-r", sha).Stdout) {
			touched[name] = true
		}
	}
	paths := []string{}
	if len(touched) > 0 {
		names := make([]string, 0, len(touched))
		for name := range touched {
			names = append(names, name)
		}
		slices.Sort(names)
		paths = lines(b.Git(work, append([]string{"diff", "--name-only", base + "..HEAD", "--"}, names...)...).Stdout)
		if paths == nil {
			paths = []string{}
		}
	}
	return Changes{Base: base, Paths: paths,
		Note: fmt.Sprintf("Main was merged into the branch during the build, so this ticket's changes are its own commits' files compared with %s.", short(base))}
}

// DiffArgs are git diff's arguments for this ticket's own changes. 0.38.1: build.py diff_args.
func DiffArgs(c Changes) []string {
	switch {
	case c.Paths == nil:
		return []string{c.Base + "..HEAD"}
	case len(c.Paths) == 0:
		return []string{c.Base + ".." + c.Base}
	}
	return append([]string{c.Base + "..HEAD", "--"}, c.Paths...)
}

var (
	uiFileRE      = regexp.MustCompile(`\.(tsx|jsx|vue|svelte|html|astro)$`)
	inlineStyleRE = regexp.MustCompile(`style\s*=\s*("|'|\{\{)`)
	// A colour written as #rgb, #rrggbb or #rrggbbaa that does not follow a word character or & (an HTML entity):
	// the look-behind is checked by hand (hexColor).
	hexColorRE = regexp.MustCompile(`#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})\b`)
)

func hexColor(line string) bool {
	for _, at := range hexColorRE.FindAllStringIndex(line, -1) {
		if at[0] == 0 {
			return true
		}
		c := line[at[0]-1]
		if !(c == '_' || c == '&' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80) {
			return true
		}
	}
	return false
}

// UIFindings are the added lines in interface files that hard-code styling instead of using the design system: inline
// styles and hard-coded colours, at most 50. 0.38.1: build.py ui_findings.
func UIFindings(b *core.Build, c Changes) []string {
	diff := b.Git(b.Work(), append([]string{"diff", "--unified=0"}, DiffArgs(c)...)...).Stdout
	findings := []string{}
	current := ""
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++ b/"):
			current = line[6:]
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") && uiFileRE.MatchString(current):
			said := cut(strings.TrimSpace(line[1:]), 100)
			if inlineStyleRE.MatchString(line) {
				findings = append(findings, current+": inline style: "+said)
			} else if hexColor(line) {
				findings = append(findings, current+": hard-coded color: "+said)
			}
		}
	}
	return findings[:min(len(findings), 50)]
}

// ReusableSuiteRun is the whole-suite run of the last step, when it ran on exactly the code that is committed now: the
// last task's step ran the whole suite and committed, that commit is still the tip, the suite stood green and the test
// command is the same. A task built in a lane ran on the lane's tree, never on the landed tip (its ran_on says so); then
// the join's own run on the landed tip is reused when nothing came after it. Nil when the suite must run again.
// 0.38.1: build.py reusable_suite_run (and joined_suite_run).
func ReusableSuiteRun(b *core.Build) *Tests {
	rec := b.Record
	var last *core.Task
	for i := len(rec.Tasks) - 1; i >= 0; i-- {
		if t := &rec.Tasks[i]; t.Done() && t.Commit != nil && *t.Commit != "" {
			last = t
			break
		}
	}
	if last == nil || last.TestRun == nil {
		return joinedSuiteRun(b)
	}
	run := last.TestRun
	if run.Scope != suite.ScopeWhole || run.ExitCode != 0 || !sameCommand(run.Command, rec.TestCmd) {
		return joinedSuiteRun(b)
	}
	head := b.Head()
	if rec.Suite != "green" || &rec.Tasks[len(rec.Tasks)-1] != last || head != *last.Commit {
		return joinedSuiteRun(b)
	}
	if last.RanOn != "" && last.RanOn != head {
		return joinedSuiteRun(b)
	}
	secs := run.Seconds
	return &Tests{Command: deref(run.Command), ExitCode: 0, Passed: true, Seconds: 0, Scope: suite.ScopeWhole, ReusedFrom: last.ID,
		ReusedRunSeconds: &secs, Note: fmt.Sprintf("Not run again: the whole suite passed on exactly this code when %s was completed.", last.ID)}
}

// joinedSuiteRun is the join's whole-suite run, when it passed on exactly the code that is the tip now.
func joinedSuiteRun(b *core.Build) *Tests {
	j := joined(b.Record)
	if j == nil {
		return nil
	}
	s := joinOf(j).Suite
	if s == nil || !s.Passed || !sameCommand(&s.Command, b.Record.TestCmd) || b.Record.Suite != "green" || s.RanOn != b.Head() {
		return nil
	}
	return &Tests{Command: s.Command, ExitCode: 0, Passed: true, Seconds: 0, Scope: suite.ScopeWhole, ReusedFrom: "join", ReusedRunSeconds: s.Seconds,
		Note: "Not run again: the whole suite passed on exactly this code when the lanes were joined."}
}

func sameCommand(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func lines(out string) []string {
	var found []string
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) != "" {
			found = append(found, l)
		}
	}
	return found
}

func short(sha string) string { return sha[:min(len(sha), 10)] }

func cut(s string, n int) string {
	r := []rune(s)
	return string(r[:min(len(r), n)])
}
