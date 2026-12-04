// Package timing says where a ticket's time went, from its own records (0.36.0): the lines `mach decide` and the
// Factory's status show for a ticket that is planned, building or built.
//
// Planning's time is its latest visit of the plan station in lifecycle.jsonl, from entry (the plan brief written, or
// the first plan check) to exit, with the plan checks that refused in it (0.50.0).
//
// The tests' time comes from build.json (whole_suite, test_time, estimate, each task's attempts), else from
// build-report.json's timing. The heavy tier's line and the slowest test files come from build.json's whole_suite.heavy
// and whole_suite.slowest (or the finish's tests.slowest in build-report.json). Waiting is every gap of more than ten
// minutes between two records of the ticket's lifecycle.jsonl: nothing was recorded then, so a person does not read a
// long elapsed time as that much building. It is data: nothing here recommends anything, and nothing is written.
package timing

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"mach/internal/factory/decide/loose"
	"mach/internal/store"
)

const (
	// Gap is the longest stretch with no record that is still counted as work.
	Gap = 10 * time.Minute
	// StrugglingAt is how many refused tries of one task make it struggling (the build station's own threshold).
	StrugglingAt  = 3
	maxStruggling = 5
)

// Tests is the time the build spent on tests. A field is nil when it is not recorded.
type Tests struct {
	WholeRuns      *int     `json:"whole_runs"`
	WholeSeconds   *float64 `json:"whole_seconds"`
	FocusedRuns    *int     `json:"focused_runs"`
	FocusedSeconds *float64 `json:"focused_seconds"`
	LastWhole      *float64 `json:"last_whole_seconds"`
	Limit          *float64 `json:"limit_seconds"`
}

// Struggling is a task the builder tried often.
type Struggling struct {
	Task    string   `json:"task"`
	Tries   *int     `json:"tries"`
	Seconds *float64 `json:"seconds"`
}

// Facts is where a ticket's time went.
type Facts struct {
	Tests          *Tests       `json:"tests"`
	Estimate       *string      `json:"estimate"`
	Struggling     []Struggling `json:"struggling"`
	ElapsedSeconds *float64     `json:"elapsed_seconds"`
	WaitingSeconds *float64     `json:"waiting_seconds"`
	LanesWaiting   *string      `json:"lanes_waiting"`
	Planning       *Planning    `json:"planning,omitzero"`
	Lines          []string     `json:"lines"`
}

// Waited is the elapsed time of a ticket's log and the gaps in it.
type Waited struct {
	Elapsed *float64 // nil with fewer than two records
	Waiting *float64
	Gaps    int
}

// Span is a length of time as a person reads it: 45 s, 6 min 52 s, 2 h 15 min, 1 d 3 h; "not recorded" for nil.
func Span(seconds *float64) string {
	if seconds == nil {
		return "not recorded"
	}
	return SpanOf(*seconds)
}

// SpanOf is Span of a known length.
func SpanOf(seconds float64) string {
	whole := int(math.Round(seconds))
	if whole < 60 {
		return fmt.Sprintf("%d s", whole)
	}
	minutes, secs := whole/60, whole%60
	if minutes < 60 {
		if secs != 0 && minutes < 10 {
			return fmt.Sprintf("%d min %d s", minutes, secs)
		}
		return fmt.Sprintf("%d min", minutes)
	}
	hours, minutes := minutes/60, minutes%60
	if hours < 24 {
		if minutes != 0 {
			return fmt.Sprintf("%d h %d min", hours, minutes)
		}
		return fmt.Sprintf("%d h", hours)
	}
	days, hours := hours/24, hours%24
	if hours != 0 {
		return fmt.Sprintf("%d d %d h", days, hours)
	}
	return fmt.Sprintf("%d d", days)
}

// Seconds is seconds as the time lines name a test file's share: "14 s", "2.5 s".
func Seconds(seconds float64) string {
	if seconds < 10 {
		s := strconv.FormatFloat(math.Round(seconds*10)/10, 'f', 1, 64)
		s = strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
		return s + " s"
	}
	return strconv.Itoa(int(math.Round(seconds))) + " s"
}

// Moments is the time of every record of the ticket's lifecycle.jsonl that has one, sorted.
func Moments(ticketDir string) []time.Time {
	var found []time.Time
	for _, r := range loose.Lines(filepath.Join(ticketDir, "lifecycle.jsonl")) {
		if t, ok := store.Time(r.S("at")); ok {
			found = append(found, t)
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Before(found[j]) })
	return found
}

// Waiting is the elapsed time from the ticket's first record to its last, and how much of it was gaps of more than ten
// minutes with no record.
func Waiting(ticketDir string) Waited {
	found := Moments(ticketDir)
	if len(found) < 2 {
		return Waited{}
	}
	elapsed := found[len(found)-1].Sub(found[0]).Seconds()
	waiting, gaps := 0.0, 0
	for i := 1; i < len(found); i++ {
		if gap := found[i].Sub(found[i-1]); gap > Gap {
			waiting += gap.Seconds()
			gaps++
		}
	}
	return Waited{Elapsed: &elapsed, Waiting: &waiting, Gaps: gaps}
}

func waitingWords(w Waited) string {
	if w.Elapsed == nil {
		return ""
	}
	if w.Waiting == nil || *w.Waiting == 0 {
		return fmt.Sprintf("Elapsed %s, with no gap of more than 10 minutes between records.", Span(w.Elapsed))
	}
	return fmt.Sprintf("Elapsed %s, of which %s was waiting: %d %s of more than 10 minutes with nothing recorded.",
		Span(w.Elapsed), Span(w.Waiting), w.Gaps, plural(w.Gaps, "gap", "gaps"))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// number is a recorded length or count that is a number at or above zero.
func number(o loose.Obj, k string) *float64 {
	if f, ok := o.Num(k); ok && f >= 0 {
		return &f
	}
	return nil
}

func whole(o loose.Obj, k string) *int {
	if n, ok := o.Int(k); ok {
		return &n
	}
	return nil
}

func firstInt(a, b *int) *int {
	if a != nil {
		return a
	}
	return b
}

func firstNum(a, b *float64) *float64 {
	if a != nil {
		return a
	}
	return b
}

func tests(build, report loose.Obj) *Tests {
	w, focused, timing := build.Obj("whole_suite"), build.Obj("test_time"), report.Obj("timing")
	t := &Tests{
		WholeRuns:      firstInt(whole(w, "runs"), whole(timing, "whole_suite_runs")),
		WholeSeconds:   firstNum(number(w, "seconds_total"), number(timing, "whole_suite_seconds")),
		FocusedRuns:    firstInt(whole(focused, "focused_runs"), whole(timing, "focused_runs")),
		FocusedSeconds: firstNum(number(focused, "focused_seconds"), number(timing, "focused_seconds")),
		LastWhole:      number(w, "last_seconds"),
		Limit:          number(w, "limit_seconds"),
	}
	if t.WholeRuns == nil && t.WholeSeconds == nil && t.FocusedRuns == nil && t.FocusedSeconds == nil && t.LastWhole == nil && t.Limit == nil {
		return nil
	}
	return t
}

func runsWords(runs *int, seconds *float64, kind string) string {
	count := "some"
	if runs != nil {
		count = strconv.Itoa(*runs)
	}
	word := kind + " runs"
	if runs != nil && *runs == 1 {
		word = kind + " run"
	}
	return fmt.Sprintf("%s %s, %s", count, word, Span(seconds))
}

func testsWords(t *Tests) string {
	if t == nil {
		return ""
	}
	var parts []string
	if t.WholeRuns != nil || t.WholeSeconds != nil {
		parts = append(parts, runsWords(t.WholeRuns, t.WholeSeconds, "whole-suite"))
	}
	if t.FocusedRuns != nil || t.FocusedSeconds != nil {
		parts = append(parts, runsWords(t.FocusedRuns, t.FocusedSeconds, "focused"))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Time on tests so far: " + strings.Join(parts, "; ") + "."
}

// slowest is the last whole run's slowest test files: the finish's run in build-report.json, else build.json's.
func slowest(build, report loose.Obj) loose.Obj {
	for _, found := range []loose.Obj{report.Obj("tests").Obj("slowest"), build.Obj("whole_suite").Obj("slowest")} {
		if s := number(found, "seconds"); s != nil && *s > 0 && found.IsList("files") {
			return found
		}
	}
	return nil
}

// share is one test file's part of a whole run.
type share struct {
	file          string
	seconds, from float64
}

// mostOfARun is the few files that take most of a whole run: the slowest first, at most three, each at least 5% of the
// run, until together they take more than half of it.
func mostOfARun(found loose.Obj) []share {
	if found == nil {
		return nil
	}
	total := *number(found, "seconds")
	var chosen []share
	part := 0.0
	for _, item := range found.Objs("files") {
		seconds := number(item, "seconds")
		file, ok := item.Str("file")
		if total == 0 || seconds == nil || !ok || *seconds/total < 0.05 || len(chosen) >= 3 || part > 0.5 {
			break
		}
		if len(file) > 200 {
			file = file[:200]
		}
		chosen = append(chosen, share{file, *seconds, total})
		part += *seconds / total
	}
	return chosen
}

func slowestWords(found loose.Obj) string {
	chosen := mostOfARun(found)
	if len(chosen) == 0 {
		return ""
	}
	each := make([]string, len(chosen))
	for i, s := range chosen {
		each[i] = fmt.Sprintf("`%s`: %s of %s", s.file, Seconds(s.seconds), Seconds(s.from))
	}
	return "Slowest test files in the last whole run: " + strings.Join(each, "; ") + "."
}

func oneLine(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit])
	}
	return s
}

// heavyWords is what the heavy tier did (build.json's whole_suite.heavy): how many checkpoint runs left it out, how
// many ran some of it because a task changed what it guards, how long it took where it ran, and once why it could not
// be left out or what could not be read.
func heavyWords(build loose.Obj) []string {
	record := build.Obj("whole_suite").Obj("heavy")
	var lines []string
	if p, ok := record.Str("problem"); ok {
		lines = append(lines, oneLine(p, 400))
	}
	if said, ok := record.Str("not_left_out"); ok {
		said = oneLine(said, 400)
		if said != "" {
			said = strings.ToUpper(said[:1]) + said[1:]
		}
		lines = append(lines, said+".")
	}
	left, ran := record.I("left_out_runs"), record.I("ran_at_checkpoints")
	took, run := number(record, "last_seconds"), number(record, "last_run_seconds")
	light, full := number(record, "light_seconds"), number(record, "full_seconds")
	var parts []string
	if left != 0 {
		parts = append(parts, fmt.Sprintf("%d checkpoint %s left them out", left, plural(left, "run", "runs")))
	}
	if ran != 0 {
		parts = append(parts, fmt.Sprintf("%d checkpoint %s ran some of them because a task changed what they guard", ran, plural(ran, "run", "runs")))
	}
	if took != nil && run != nil && *run != 0 {
		parts = append(parts, fmt.Sprintf("where they ran, they took %s of a %s whole run", Seconds(*took), Seconds(*run)))
	} else if light != nil && full != nil && (left != 0 || ran != 0) {
		parts = append(parts, fmt.Sprintf("a checkpoint run without them took %s, a whole run %s", Seconds(*light), Seconds(*full)))
	}
	if len(parts) > 0 {
		lines = append(lines, "Heavy tests (build.heavy_tests): "+strings.Join(parts, "; ")+".")
	}
	return lines
}

func struggling(build, report loose.Obj) []Struggling {
	var found []Struggling
	for _, task := range build.Objs("tasks") {
		attempts := task.Obj("attempts")
		tries, ok := attempts.Int("green_failed")
		id, named := task.Str("id")
		if ok && tries >= StrugglingAt && named {
			found = append(found, Struggling{Task: cut(id, 20), Tries: &tries, Seconds: number(attempts, "seconds")})
		}
	}
	if len(found) == 0 {
		for _, name := range report.Obj("timing").Strs("struggling") {
			found = append(found, Struggling{Task: cut(name, 20)})
		}
	}
	if len(found) > maxStruggling {
		found = found[:maxStruggling]
	}
	return found
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func strugglingWords(found []Struggling) string {
	if len(found) == 0 {
		return ""
	}
	each := make([]string, len(found))
	for i, s := range found {
		each[i] = s.Task
		if s.Tries != nil {
			each[i] += fmt.Sprintf(", %d refused tries", *s.Tries)
		}
		if s.Seconds != nil {
			each[i] += " over " + Span(s.Seconds)
		}
	}
	them := "them"
	if len(found) == 1 {
		them = "it"
	}
	return fmt.Sprintf("Struggling: %s. The plan can be sent back to be planned again (replan), or a person can look at %s.", strings.Join(each, "; "), them)
}

// Planning is how long a ticket's planning took and how many times the plan check refused in it (0.50.0): the latest
// visit of the plan station in the lifecycle log, from its entry (the plan brief written, or the first plan check) to
// its exit.
type Planning struct {
	Seconds  *float64 `json:"seconds"`  // nil when the visit's times cannot be read
	Refusals int      `json:"refusals"` // plan checks that refused before the one that passed
	Done     bool     `json:"done"`     // the visit ended with the plan accepted; false while it is open
}

// PlanningOf is the ticket's latest planning, or nil when it has none on record.
func PlanningOf(ticketDir string) *Planning {
	records := loose.Lines(filepath.Join(ticketDir, "lifecycle.jsonl"))
	visit := ""
	for _, r := range records {
		if r.S("station") == "plan" && r.S("type") == "station.entered" {
			visit = r.S("visit")
		}
	}
	if visit == "" {
		return nil
	}
	p := &Planning{}
	var start, end time.Time
	var previous loose.Obj
	for _, r := range records {
		if r.S("station") != "plan" || r.S("visit") != visit {
			previous = r
			continue
		}
		at, ok := store.Time(r.S("at"))
		switch data := r.Obj("data"); r.S("type") {
		case "station.entered":
			if ok {
				start = at
			}
		case "station.exited":
			if ok {
				end = at
			}
			p.Done = data.S("outcome") == "planned"
		case "gate.evaluated":
			if data.S("gate") != "plan.check" || data.S("outcome") != "refuse" {
				break
			}
			// check-plan records its own refusal with the count of errors, and the station records the same refusal
			// again without it: one check, counted once.
			before := previous.Obj("data")
			if !data.Has("errors") && previous.S("type") == "gate.evaluated" && before.S("gate") == "plan.check" && before.S("outcome") == "refuse" &&
				before.S("reason_code") == data.S("reason_code") && before.Has("errors") {
				break
			}
			p.Refusals++
		}
		previous = r
	}
	if !start.IsZero() && !end.IsZero() && !end.Before(start) {
		seconds := end.Sub(start).Seconds()
		p.Seconds = &seconds
	}
	return p
}

func planningWords(p *Planning) string {
	if p == nil {
		return ""
	}
	refused := fmt.Sprintf("the plan check refused %d %s before it passed", p.Refusals, plural(p.Refusals, "time", "times"))
	if p.Refusals == 0 {
		refused = "the plan check passed the first time"
	}
	if !p.Done {
		if p.Refusals == 0 {
			return ""
		}
		return fmt.Sprintf("Planning is under way: the plan check has refused %d %s so far.", p.Refusals, plural(p.Refusals, "time", "times"))
	}
	return fmt.Sprintf("Planning took %s; %s.", Span(p.Seconds), refused)
}

// LanesWaiting is the build station's one sentence on why a ticket's lanes wait for a builder's place (build.json's
// lanes.waiting, while the lanes are open), or "".
func LanesWaiting(build loose.Obj) string {
	lanes := build.Obj("lanes")
	if lanes.S("state") != "open" || !lanes.IsObj("waiting") {
		return ""
	}
	return oneLine(lanes.Obj("waiting").S("why"), 400)
}

// Of is where the time of the ticket whose folder is ticketDir went.
func Of(ticketDir string) Facts {
	build := loose.Read(filepath.Join(ticketDir, "build.json"))
	report := loose.Read(filepath.Join(ticketDir, "build-report.json"))
	f := Facts{Tests: tests(build, report), Struggling: struggling(build, report), Lines: []string{}}
	if says := oneLine(build.Obj("estimate").S("says"), 400); says != "" {
		f.Estimate = &says
	}
	w := Waiting(ticketDir)
	f.ElapsedSeconds, f.WaitingSeconds = w.Elapsed, w.Waiting
	if lanes := LanesWaiting(build); lanes != "" {
		f.LanesWaiting = &lanes
	}
	f.Planning = PlanningOf(ticketDir)
	lines := []string{planningWords(f.Planning), Val(f.LanesWaiting), testsWords(f.Tests)}
	lines = append(lines, heavyWords(build)...)
	lines = append(lines, slowestWords(slowest(build, report)), Val(f.Estimate), strugglingWords(f.Struggling), waitingWords(w))
	for _, l := range lines {
		if l != "" {
			f.Lines = append(f.Lines, l)
		}
	}
	if f.Struggling == nil {
		f.Struggling = []Struggling{}
	}
	return f
}

// Val is a string pointer's value, "" for nil.
func Val(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
