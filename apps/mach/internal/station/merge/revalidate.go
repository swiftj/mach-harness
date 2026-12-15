package merge

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"mach/internal/commandenv"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/slice"
	"mach/internal/station/review"
	"mach/internal/work"
)

const suiteLimit = 600 * time.Second

// suiteRun is one run of the project's test suite on the ticket's branch.
type suiteRun struct {
	Command    string `json:"command"`
	Passed     bool   `json:"passed"`
	ExitCode   int    `json:"exit_code"`
	OutputTail string `json:"output_tail"`
	Hint       string `json:"hint,omitzero"`
}

// runSuite runs the test command the build recorded, in the ticket's working copy, with the environment every
// station gives a project's commands.
func (j *job) runSuite() (suiteRun, error) {
	command := j.build.Get("tests").Get("command").S()
	if strings.TrimSpace(command) == "" {
		return suiteRun{}, refusal.New("no-test-command", "The build report records no test command, so the merged result cannot be checked.").
			Then("Record the project's test command with the build station, then merge again.")
	}
	argv, err := proc.Split(command)
	if err != nil || len(argv) == 0 {
		return suiteRun{}, refusal.Newf("no-test-command", "The build report's test command (%s) cannot be read.", command)
	}
	environ, argv := j.env.For(j.work, argv)
	res, err := proc.Run(j.c, proc.Cmd{Argv: argv, Dir: j.work, Env: environ, Timeout: suiteLimit})
	var missing *proc.NotFound
	if errors.As(err, &missing) || (err == nil && len(argv) == 0) {
		name := command
		if len(argv) > 0 {
			name = argv[0]
		}
		return suiteRun{}, refusal.Newf("tests-not-installed", "'%s' is not installed or not on PATH, so the merged result cannot be checked.", name).
			Then("Install it, then merge again.")
	}
	if err != nil {
		return suiteRun{}, fmt.Errorf("running the tests: %w", err)
	}
	output := res.Stdout
	if res.Stderr != "" {
		output += "\n" + res.Stderr
	}
	code := res.Code
	if res.TimedOut {
		code, output = 124, "Still running after 600 seconds; stopped."
	}
	tail := tailOf(strings.TrimSpace(output), 1500)
	s := suiteRun{Command: command, Passed: code == 0, ExitCode: code, OutputTail: tail}
	if code != 0 && code != 124 {
		if hint := commandenv.NetworkHint(output); hint != "" {
			s.Hint = hint
			s.OutputTail = tailOf(tail, max(0, 1498-len(hint))) + "\n\n" + hint
		}
	}
	return s, nil
}

func tailOf(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}

// ---- a test failure outside the ticket's files (0.32.0) ----

var failPlaceREs = []*regexp.Regexp{
	regexp.MustCompile(`(?m)^(?:FAILED|ERROR) ([\w./-]+\.py)(?:::\S+)?`), // pytest: FAILED tests/test_x.py::test_a
	regexp.MustCompile(`(?m)^(?:FAIL|ERROR): \S+ \(([\w.]+)\)`),          // unittest: FAIL: test_a (tests.test_x.T)
	regexp.MustCompile(`(?m)^\s*FAIL\s+(\S+\.(?:[cm]?[jt]sx?))(?:\s|$)`), // jest or vitest: FAIL  src/x.test.ts
	regexp.MustCompile("(?m)^FAIL\t(\\S+)"),                              // go test: FAIL<tab>example.com/app/pkg<tab>0.1s
}

// FailingPlaces is where the failing tests a run names live: a test file, a dotted test module, or a Go package.
func FailingPlaces(output string) []string {
	var found []string
	for _, re := range failPlaceREs {
		for _, m := range re.FindAllStringSubmatch(output, -1) {
			if p := strings.TrimSpace(m[1]); p != "" && !slices.Contains(found, p) {
				found = append(found, p)
			}
		}
	}
	return first(found, 50)
}

// Touches reports whether a failing test's place is one of the ticket's files (or, for a Go package, a folder of one).
func Touches(place string, files []string) bool {
	place = strings.TrimPrefix(place, "./")
	for _, name := range files {
		if place == name || strings.HasSuffix(place, "/"+name) || strings.HasSuffix(name, "/"+place) {
			return true
		}
		if stem, ok := strings.CutSuffix(name, ".py"); ok {
			parts := strings.Split(stem, "/")
			for i := range parts { // a module run from inside its folder is named without the folder
				dotted := strings.Join(parts[i:], ".")
				if place == dotted || strings.HasPrefix(place, dotted+".") {
					return true
				}
			}
		}
		folder := ""
		if i := strings.LastIndex(name, "/"); i >= 0 {
			folder = name[:i]
		}
		lastPart := place[strings.LastIndex(place, "/")+1:]
		if strings.HasSuffix(name, ".go") && !strings.Contains(lastPart, ".") && (folder == "" || place == folder || strings.HasSuffix(place, "/"+folder)) {
			return true // a Go package is the folder its files are in; a file at the root is in every package's reach
		}
	}
	return false
}

// ownBase is where the ticket's own change starts: its merge base with mainHead, or a newer main the build brought
// into the branch, so what main brought is never taken for the ticket's own change.
func (j *job) ownBase(commit, mainHead string) string {
	base := out(j.c, j.work, "merge-base", commit, mainHead)
	merges := j.build.Get("main_merges").Get("merges").Objects()
	for i := len(merges) - 1; i >= 0; i-- {
		newer := merges[i].Get("main_commit").S()
		if base != "" && newer != base && commitRE.MatchString(newer) && has(j.c, j.work, "merge-base", "--is-ancestor", newer, commit) &&
			has(j.c, j.work, "merge-base", "--is-ancestor", base, newer) {
			return newer
		}
	}
	return base
}

// changedBetween is the files that differ between two commits, renames as a removal and an addition; false when Git
// cannot say.
func (j *job) changedBetween(base, tip string) ([]string, bool) {
	text, ok := run(j.c, j.work, "diff", "--name-only", "--no-renames", "-z", base, tip, "--")
	if !ok {
		return nil, false
	}
	var names []string
	for _, n := range strings.Split(text, "\x00") {
		if n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names, true
}

// ticketFiles is the files this ticket changed: its approved commit's diff from where it meets main, and its plan's
// file touch map. False when Git cannot say, so nothing is taken to be outside the ticket.
func (j *job) ticketFiles(mainHead string) ([]string, bool) {
	approved := j.approved()
	if approved == "" {
		return nil, false
	}
	base := j.ownBase(approved, mainHead)
	if base == "" {
		return nil, false
	}
	files, ok := j.changedBetween(base, approved)
	if !ok {
		return nil, false
	}
	plan := j.t.Path("plan.md")
	if info, err := os.Lstat(plan); err == nil && info.Mode().IsRegular() && j.n.ParsePlan != nil {
		if text, err := os.ReadFile(plan); err == nil {
			if tasks, touch, err := j.n.ParsePlan(j.c, j.t.Project, string(text)); err == nil {
				var named []string
				for f := range touch {
					named = append(named, f)
				}
				for _, task := range tasks {
					named = append(named, task.Files...)
				}
				for _, f := range named {
					if f = strings.TrimPrefix(f, "./"); f != "" && !slices.Contains(files, f) {
						files = append(files, f)
					}
				}
			}
		}
	}
	return files, true
}

// outsideTicket is the failing tests' places when every one is outside the ticket's files; nil when one is the
// ticket's or none can be named.
func (j *job) outsideTicket(s suiteRun, mainHead string) []string {
	if s.Passed || s.ExitCode == 124 {
		return nil
	}
	places := FailingPlaces(s.OutputTail)
	if len(places) == 0 {
		return nil
	}
	files, ok := j.ticketFiles(mainHead)
	if !ok {
		return nil
	}
	for _, p := range places {
		if Touches(p, files) {
			return nil
		}
	}
	return places
}

// buildFlakyHint is the tests the build station recorded as suspected flaky: a hint for the record only.
func (j *job) buildFlakyHint() []string {
	var found []string
	for _, name := range []string{"build.json", "build-report.json"} {
		for _, item := range loadV(j.t.Path(name)).Get("suspected_flaky").List() {
			text, ok := item.Str()
			if !ok {
				for _, key := range []string{"test", "name", "id"} {
					if text, ok = item.Get(key).Str(); ok {
						break
					}
				}
			}
			if ok && strings.TrimSpace(text) != "" {
				found = append(found, strings.TrimSpace(text))
			}
		}
	}
	return found
}

func (j *job) flakyRecord(places []string, firstRun suiteRun) *Flaky {
	hint := j.buildFlakyHint()
	var known []string
	for _, p := range places {
		for _, h := range hint {
			if strings.Contains(p, h) || strings.Contains(h, p) {
				known = append(known, p)
				break
			}
		}
	}
	sort.Strings(known)
	return &Flaky{Tests: places, FirstExitCode: firstRun.ExitCode, At: j.now(), AlsoSuspectedByBuild: known,
		Said: "These tests failed on the first run and passed on the second, outside the files this ticket changed, so they are suspected flaky."}
}

// stopForRetry is a second failure outside the ticket: nothing is merged and no round is used. The branch keeps main
// merged in; a person decides. It answers the stop as a refusal under tests-outside-ticket.
func (j *job) stopForRetry(main, mainHead, before string, places []string, s suiteRun) error {
	var list strings.Builder
	for _, p := range places {
		list.WriteString("- " + p + "\n")
	}
	text := fmt.Sprintf("# Why the merge of %s stopped\n\nWith the current %s merged in, `%s` failed twice in a row. Every failing test is outside "+
		"the files this ticket changed, so the ticket was not sent back and no round was used:\n\n%s\nThe last output:\n\n```\n%s\n```\n\n"+
		"A person decides: try the merge again, which runs the tests again and merges if they pass.\n", j.t.ID, main, s.Command, list.String(), s.OutputTail)
	path, err := review.MergeNote(j.t, review.MergeRetryNote, text)
	if err != nil {
		return err
	}
	stops := 1
	if earlier := j.cell.MergeRetry; earlier != nil && earlier.Approved == j.approved() {
		stops = earlier.Stops + 1
	}
	retry := Retry{Head: j.head(), BranchCommit: before, Approved: j.approved(), Onto: mainHead, Tests: places, Command: s.Command,
		ExitCode: s.ExitCode, At: j.now(), OutputTail: s.OutputTail, Stops: stops, Findings: path}
	if err := j.update(func(c *work.Cell) error { c.MergeRetry = &retry; return nil }); err != nil {
		return err
	}
	return refusal.Newf(codeOutside, "With the current %s merged in, the tests failed twice, and every failing test is outside the files this "+
		"ticket changed (%s). Nothing was merged and no round was used. Details: %s.", main, strings.Join(first(places, 5), ", "), path).
		Then(fmt.Sprintf("A person decides: Try the merge again (mach decide do %s retry-merge).", j.t.ID))
}

const codeOutside = "tests-outside-ticket"

// revalidate is the merge queue's step: put the approved work on top of today's main and prove the suite still
// passes. mainHead is the main every check is made against. Nil when the branch already holds it.
func (j *job) revalidate(main, mainHead string) (*Revalidated, error) {
	pending := j.retryPending() // a person's "Try the merge again": the tests run again on the branch as the merge left it
	upToDate := has(j.c, j.work, "merge-base", "--is-ancestor", mainHead, "HEAD")
	if upToDate && pending == nil {
		return nil, nil
	}
	before := j.head()
	if pending != nil {
		before = pending.BranchCommit
	}
	if !upToDate {
		if _, ok := run(j.c, j.work, "merge", "--no-edit", "-m", fmt.Sprintf("Merge %s into %s before landing [%s]", main, j.branch, j.t.ID), mainHead); !ok {
			files := conflicts(j.c, j.work)
			run(j.c, j.work, "merge", "--abort")
			if err := j.conflictWith("revalidate", main, out(j.c, j.t.Project, "rev-parse", "HEAD"), mainHead, before,
				main+" moved on since approval, and bringing it into this branch conflicts.", files); err != nil {
				return nil, err
			}
			return nil, refusal.Newf("revalidation-conflict", "%s has moved on since this ticket was approved, and bringing the branch up to date "+
				"conflicts in %s. Nothing was merged. %s", main, listOr(files, 10, "some files"), builderResolves)
		}
	}
	s, err := j.runSuite()
	if err != nil {
		return nil, err
	}
	var flaky *Flaky
	if places := j.outsideTicket(s, mainHead); places != nil {
		firstRun := s
		if s, err = j.runSuite(); err != nil { // every failing test is outside the ticket: once more, by itself
			return nil, err
		}
		outcome, code := "refuse", "tests-outside-ticket"
		if s.Passed {
			outcome, code = "pass", "suspected-flaky"
		}
		j.log().Gate(station, "merge.rerun", outcome, &code, false, map[string]any{"tests": len(places)})
		if s.Passed {
			flaky = j.flakyRecord(places, firstRun)
		} else if again := j.outsideTicket(s, mainHead); again != nil {
			return nil, j.stopForRetry(main, mainHead, before, again, s)
		}
	}
	if !s.Passed {
		path, err := j.sendBack(fmt.Sprintf("The test suite fails once %s is merged in.", main),
			fmt.Sprintf("The ticket passed on its own, but with the current %s merged into it `%s` fails:\n\n```\n%s\n```", main, s.Command, s.OutputTail))
		if err != nil {
			return nil, err
		}
		msg := fmt.Sprintf("With the current %s merged in, the test suite fails, so nothing was merged. The ticket goes back to the build station: "+
			"findings are in %s.", main, path)
		if s.Hint != "" {
			msg += "\n" + s.Hint
		}
		return nil, refusal.New("sent-back", msg).Then("The builder revises it with these findings.")
	}
	if err := j.checkLanded(main, before, mainHead); err != nil {
		return nil, err
	}
	r := Revalidated{Head: j.head(), Onto: mainHead, At: j.now(), Tests: s.Command, SuspectedFlaky: flaky}
	return &r, j.update(func(c *work.Cell) error {
		c.MergeRetry, c.Revalidated = nil, &r
		return nil
	})
}

func listOr(items []string, n int, none string) string {
	if len(items) == 0 {
		return none
	}
	return strings.Join(first(items, n), ", ")
}

// ---- what landed on main since approval (M13) ----

var sliceFileRE = regexp.MustCompile(`^specs/slices/(SLICE-[0-9]{3,})-[^/]*\.md$`)

const (
	overlapShown      = 20
	landedSpecsRead   = 200
	specDir           = "specs/slices/"
	overlapGate       = "merge.landed_overlap"
	overlapReasonCode = "landed-overlap"
)

type overlap struct {
	files    []string
	slices   []landedSlice
	commits  []string
	problems []string
}

type landedSlice struct {
	id, spec string
	rules    []string // "it <effect> <rule>, and <why>"
}

// landedOverlap is what landed on main between before and mainHead, against this ticket's own change: a file both
// changed, or a landed slice whose effects change, replace or retire a shipped rule this ticket's spec lists or one
// of a slice it depends on. Reads only.
func (j *job) landedOverlap(before, mainHead string) overlap {
	approved := j.approved()
	if !commitRE.MatchString(approved) {
		approved = before
	}
	landedBase := out(j.c, j.work, "merge-base", before, mainHead)
	ticketBase := j.ownBase(approved, mainHead)
	var o overlap
	if landedBase != "" {
		o.commits = strings.Fields(out(j.c, j.work, "rev-list", "--no-merges", before+".."+mainHead))
	}
	// What this ticket itself landed before a person sent it back (squashed, perhaps) is not work that landed since.
	if after := j.afterEarlierLanding(j.work, landedBase, mainHead); after != landedBase {
		landedBase = after
		o.commits = strings.Fields(out(j.c, j.work, "rev-list", "--no-merges", mainHead, "^"+before, "^"+after))
	}
	landed, ok1 := j.changedBetween(landedBase, mainHead)
	own, ok2 := j.changedBetween(ticketBase, approved)
	if landedBase == "" || ticketBase == "" || !ok1 || !ok2 {
		o.problems = []string{"Git could not say which files landed on the main branch or which this ticket changed."}
		return o
	}
	recordsDir := strings.TrimRight(j.records.Dir, "/") + "/"
	ownSpec := work.Val(j.cell.SpecPath)
	for _, name := range own {
		counts := !strings.HasPrefix(name, recordsDir) && !byproductRE.MatchString(name) && !(strings.HasPrefix(name, specDir) && name != ownSpec)
		if counts && slices.Contains(landed, name) {
			o.files = append(o.files, name)
		}
	}
	var specs []string
	for _, name := range landed {
		if sliceFileRE.MatchString(name) && name != ownSpec {
			specs = append(specs, name)
		}
	}
	if len(specs) == 0 {
		return o
	}
	listed, problem := j.ownEffects(approved)
	if problem != "" {
		o.problems = append(o.problems, problem)
	}
	needed := map[string]bool{}
	if p := j.cell.Product; p != nil {
		for _, d := range p.DependsOn {
			if sliceIDRE.MatchString(d) {
				needed[d] = true
			}
		}
	}
	for _, name := range first(specs, landedSpecsRead) {
		shown, ok := run(j.c, j.work, "show", mainHead+":"+name)
		if !ok {
			continue // removed on main: it states no effect
		}
		parsed := slice.ParseEffects(shown)
		id := sliceFileRE.FindStringSubmatch(name)[1]
		if len(parsed.Problems) > 0 {
			o.problems = append(o.problems, fmt.Sprintf("%s (%s) landed with an Effects on shipped behaviour section that cannot be read cleanly, "+
				"so what it does to shipped rules is not known.", id, name))
		}
		var hits []string
		for _, row := range parsed.Rows {
			if row.Effect != "changed" && row.Effect != "replaced" && row.Effect != "retired" {
				continue
			}
			why := ""
			switch {
			case listed[row.ShippedRule]:
				why = "this ticket's spec lists it"
			case needed[row.SliceID]:
				why = "this ticket's slice depends on " + row.SliceID
			}
			if why != "" {
				hits = append(hits, fmt.Sprintf("it %s %s, and %s", row.Effect, row.ShippedRule, why))
			}
		}
		if len(hits) > 0 {
			o.slices = append(o.slices, landedSlice{id: id, spec: name, rules: hits})
		}
	}
	if len(specs) > landedSpecsRead {
		o.problems = append(o.problems, fmt.Sprintf("%d slice specs landed; only the first %d were read.", len(specs), landedSpecsRead))
	}
	return o
}

// ownEffects is the shipped rules this ticket's spec lists under Effects on shipped behaviour, from the ticket's
// spec.md (the validated copy), else from the spec on the approved commit.
func (j *job) ownEffects(approved string) (map[string]bool, string) {
	text := ""
	path := j.t.Path("spec.md")
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		data, _ := os.ReadFile(path)
		text = string(data)
	} else if spec := work.Val(j.cell.SpecPath); plainPath(spec) {
		text, _ = run(j.c, j.work, "show", approved+":"+spec)
	}
	listed := map[string]bool{}
	if text == "" {
		return listed, ""
	}
	parsed := slice.ParseEffects(text)
	for _, row := range parsed.Rows {
		listed[row.ShippedRule] = true
	}
	if len(parsed.Problems) > 0 {
		return listed, "This ticket's own effects section has problems, so the rules it lists were read only where well formed."
	}
	return listed, ""
}

func (o overlap) words(main string) []string {
	var lines []string
	for _, s := range first(o.slices, overlapShown) {
		lines = append(lines, fmt.Sprintf("%s landed on %s (%s): %s.", s.id, main, s.spec, strings.Join(first(s.rules, overlapShown), "; ")))
	}
	if len(o.files) > 0 {
		shown := strings.Join(first(o.files, overlapShown), ", ")
		if len(o.files) > overlapShown {
			shown += fmt.Sprintf(" and %d more", len(o.files)-overlapShown)
		}
		lines = append(lines, fmt.Sprintf("Work that landed on %s since approval changed files this ticket also changed: %s.", main, shown))
	}
	return append(lines, first(o.problems, overlapShown)...)
}

// checkLanded is, after a clean merge of main and a passing suite: if what landed in between touches this ticket's
// ground, the approval does not carry over. The merge of main stays on the branch, nothing lands, and the ticket goes
// back to be verified and reviewed on the merged result. merge.revalidate_overlap false turns the check off.
func (j *job) checkLanded(main, before, mainHead string) error {
	if !j.cfg.Merge.RevalidateOverlap {
		return nil
	}
	o := j.landedOverlap(before, mainHead)
	reasons := o.words(main)
	var ids []string
	for _, s := range o.slices {
		ids = append(ids, s.id)
	}
	gate := func() {
		outcome, code := "pass", (*string)(nil)
		if len(reasons) > 0 {
			c := overlapReasonCode
			outcome, code = "refuse", &c
		}
		j.log().Gate(station, overlapGate, outcome, code, false, map[string]any{"landed_commits": len(o.commits), "files": len(o.files),
			"slices": nonNil(ids), "problems": len(o.problems)})
	}
	if len(reasons) == 0 {
		gate()
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Why %s is verified and reviewed again\n\nThe approval was for commit %s. Since then %d commit%s landed on %s. Merging %s in was "+
		"clean and the test suite passes, but what landed touches the same ground as this ticket, so the approval does not carry over:\n\n",
		j.t.ID, short(j.approved(), 12), len(o.commits), plural(len(o.commits), "", "s"), main, main)
	for _, r := range reasons {
		b.WriteString("- " + r + "\n")
	}
	fmt.Fprintf(&b, "\nThe branch now holds %s merged in (%s). Verify and review that result. This is not a rejection: it uses no judging round "+
		"unless the new verification fails.\n", main, short(j.head(), 12))
	path, err := review.MergeNote(j.t, review.MergeRecheckNote, b.String())
	if err != nil {
		return err
	}
	if err := voidApproval(j.c, j.t, Void{Reason: "Work that landed on the main branch after approval touches the same ground as this ticket.",
		FindingsPath: &path, LandedFiles: first(o.files, overlapShown), LandedSlices: first(ids, overlapShown), MainCommit: mainHead}, nil); err != nil {
		return err
	}
	gate()
	_ = j.refresh()
	return refusal.Newf(overlapReasonCode, "%s moved on since approval, and what landed touches the same ground as this ticket:\n- %s\nNothing was "+
		"merged. The branch keeps %s merged in; the ticket goes back to be verified and reviewed on that result (no judging round is used unless "+
		"verification fails). Details: %s.", main, strings.Join(reasons, "\n- "), main, path)
}
