package decide

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"

	"mach/internal/cli"
	"mach/internal/factory/decide/explain"
	"mach/internal/factory/decide/loose"
	"mach/internal/factory/decide/timing"
	"mach/internal/num"
	"mach/internal/station/review"
	"mach/internal/work"
)

// ExceptionOffer is what the review station's except would accept now: "new" for a round the veto rejected, "renew"
// for an approval whose exception expired, and the findings it is for.
type ExceptionOffer struct {
	Mode string
	Open []string
}

// exceptionState is the review station's own read-only rule for when a person's exception can be recorded; nil when
// it would refuse. It reads the ticket's files and asks Git for the branch's commit; it writes nothing.
func exceptionState(c *cli.Call, t *work.Ticket) *ExceptionOffer {
	offer, err := review.New(review.Needs{}).ExceptionState(c, t)
	if err != nil || offer == nil || len(offer.Open) == 0 {
		return nil
	}
	return &ExceptionOffer{Mode: offer.Mode, Open: offer.Open}
}

var (
	openQuestionsRE = regexp.MustCompile(`(?i)^##\s+Open questions\s*$`)
	followUpRE      = regexp.MustCompile(`(?i)\bFollow up:\s*`)
	bulletRE        = regexp.MustCompile(`^\s{0,3}[-*+]\s+(.*)$`)
	noneRE          = regexp.MustCompile(`(?i)^none\.?$`)
	polIDRE         = regexp.MustCompile(`^POL-[a-z][a-z0-9-]*-\d{2,}$`)
	adrIDRE         = regexp.MustCompile(`^ADR-\d{4}$`)
	repoRE          = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
)

const maxQuestions = 30

// OpenQuestions is the spec's "## Open questions" bullets, numbered from 1 in order: each question's text and its
// follow-up note. The text is the spec writer's: data. "- None." is not a question.
func OpenQuestions(specPath string) []Question {
	data, err := os.ReadFile(specPath)
	if err != nil {
		return nil
	}
	var items []string
	inside := false
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\xef\xbb\xbf"), "\n") {
		line = strings.TrimRight(line, "\r")
		if openQuestionsRE.MatchString(strings.TrimSpace(line)) {
			inside = true
			continue
		}
		if inside && strings.HasPrefix(line, "#") {
			break
		}
		if !inside {
			continue
		}
		if m := bulletRE.FindStringSubmatch(line); m != nil {
			items = append(items, strings.TrimSpace(m[1]))
		} else if len(items) > 0 && strings.TrimSpace(line) != "" {
			items[len(items)-1] += " " + strings.TrimSpace(line) // a bullet wrapped onto the next line
		}
	}
	var found []Question
	for _, text := range items {
		if noneRE.MatchString(strings.TrimSpace(text)) {
			continue
		}
		parts := followUpRE.Split(text, 2)
		q := Question{N: len(found) + 1, Text: explain.Clean(strings.TrimSpace(parts[0]), 600)}
		if len(parts) > 1 {
			q.FollowUp = explain.Ptr(explain.Clean(strings.TrimRight(strings.TrimSpace(parts[1]), "."), 200))
		}
		found = append(found, q)
	}
	if len(found) > maxQuestions {
		found = found[:maxQuestions]
	}
	return found
}

// recordedFailures is, when the stations' result files name no failed item, the checks verification recorded as failed
// in its latest failing round (lifecycle.jsonl), each once, with the criterion's own words where the spec has them.
func recordedFailures(t *work.Ticket) []Failed {
	rounds := map[int][]loose.Obj{}
	latest := math.MinInt
	for _, r := range loose.Lines(t.Path("lifecycle.jsonl")) {
		data := r.Obj("data")
		number, ok := r.Int("round")
		if _, isItem := data.Str("item"); r.S("type") == "verify.check_recorded" && data.S("result") == "fail" && ok && isItem {
			rounds[number] = append(rounds[number], data)
			latest = max(latest, number)
		}
	}
	if len(rounds) == 0 {
		return nil
	}
	index := explain.SpecIndex(loose.Read(t.Path("spec.json")))
	var found []Failed
	seen := map[string]bool{}
	for _, data := range rounds[latest] {
		id := explain.Clean(data.S("item"), 80)
		if seen[id] {
			continue
		}
		seen[id] = true
		note := optStr(data, "note", explain.Limit)
		f := Failed{ID: &id, Text: note}
		if words := index[data.S("item")]; words != "" {
			f.Text, f.Note = explain.Ptr(explain.Clean(words, explain.Limit)), note
		}
		found = append(found, f)
	}
	return first(found, maxCauses)
}

func first[T any](list []T, n int) []T {
	if len(list) > n {
		return list[:n]
	}
	return list
}

// stoppedFacts is what must be fixed, for a screen: which station failed last, the rounds, the items that failed with
// their words, and the findings file. Every text is the stations' data, already made inert.
func stoppedFacts(project string, t *work.Ticket, report *explain.Report) *Stopped {
	var failed []Failed
	byID := map[string]*Failed{}
	for _, c := range report.Causes {
		if c.Kind == "blocked" || c.Kind == "build_gate" || c.Kind == "waiting_for_person" {
			continue
		}
		id := c.ID
		if id == nil {
			id = c.Ref
		}
		var text, note *string
		if c.Requirement != nil && c.Requirement.Text != nil { // the criterion's own words lead, and what was found is the note
			text, note = c.Requirement.Text, c.Detail
		} else {
			text, note = c.Detail, c.Rule
		}
		entry := Failed{ID: explain.CleanP(id, 80), Text: explain.CleanP(text, explain.Limit), Note: explain.CleanP(note, explain.Limit)}
		if entry.ID != nil && byID[*entry.ID] != nil {
			// Each failed item is said once: a second finding on the same criterion adds its words to the first.
			seen := byID[*entry.ID]
			if n := explain.Val(entry.Note); n != "" && !strings.Contains(explain.Val(seen.Note), n) && n != explain.Val(seen.Text) {
				joined := n
				if seen.Note != nil && *seen.Note != "" {
					joined = *seen.Note + " " + n
				}
				seen.Note = explain.Ptr(explain.Clean(joined, explain.Limit))
			}
			continue
		}
		failed = append(failed, entry)
		if entry.ID != nil {
			byID[*entry.ID] = &failed[len(failed)-1]
		}
	}
	var station *string
	if report.LastFailure != nil {
		station = report.LastFailure.Station
	}
	if len(failed) == 0 && (station == nil || *station == "verify") {
		failed = recordedFailures(t) // never a review stop's
	}
	if failed == nil {
		failed = []Failed{}
	}
	s := &Stopped{Station: station, Round: StoppedRound{Used: explain.Ptr(report.RoundsUsed), Max: explain.Ptr(report.MaxRounds)}, Failed: first(failed, maxCauses)}
	if report.FindingsFile != nil {
		s.FindingsFile = explain.Ptr(relTo(project, t.Path(*report.FindingsFile)))
	}
	return s
}

// suiteTimeFacts is a whole suite stopped by its time limit: the limit it was stopped at, how long the last full run
// took, and the new limit MACH proposes (3 times the last full run, rounded up to a minute; 3 times the limit when no
// full run is recorded).
func (l *lister) suiteTimeFacts(t *work.Ticket, gate loose.Obj) *SuiteTime {
	whole := loose.Read(t.Path("build.json")).Obj("whole_suite")
	seconds := func(o loose.Obj, k string) *float64 {
		if f, ok := o.Num(k); ok && f > 0 {
			return &f
		}
		return nil
	}
	pick := func(vs ...*float64) *float64 {
		for _, v := range vs {
			if v != nil {
				return v
			}
		}
		return nil
	}
	limit := 300.0
	if v := pick(seconds(gate, "limit_seconds"), seconds(whole, "limit_seconds"), l.cfg.Audit.Timeouts.Test); v != nil && *v > 0 {
		limit = *v
	}
	last := pick(seconds(gate, "last_seconds"), seconds(whole, "last_seconds"))
	base, basis := limit, "3 times the limit, as no full run is recorded"
	if last != nil {
		base, basis = *last, "3 times the last full run, rounded up to a minute"
	}
	proposed := int(math.Ceil(base*3/60) * 60)
	name, task := gate.S("gate"), gate.S("task")
	where := "step"
	switch {
	case strings.Contains(name, "join"):
		where = "join"
	case strings.Contains(name, "finish"):
		where = "finish"
	case name == "build.start":
		where = "start"
	case task != "":
		where = "task " + explain.Clean(task, 20)
	}
	summary := fmt.Sprintf("The build stopped at the %s: the whole suite was stopped at %d seconds by its time limit (audit.timeouts.test). "+
		"That is not a test failure, and it used no round. ", where, num.Whole(limit))
	if last != nil {
		summary += "The last full run took " + timing.Span(last) + "."
	} else {
		summary += "No full run of the suite is recorded yet."
	}
	return &SuiteTime{LimitSeconds: limit, LastSeconds: last, ProposedSeconds: proposed, ProposedBasis: basis, Where: where, Summary: summary}
}

// mergeKeptForAPerson reports whether the merge settings leave this risk tier to a person.
func (l *lister) mergeKeptForAPerson(risk string) bool {
	if l.cfg.Merge.Mode != "auto" {
		return true
	}
	switch risk {
	case "Low":
		return !l.cfg.Merge.Auto.Low
	case "Medium":
		return !l.cfg.Merge.Auto.Medium
	}
	return !l.cfg.Merge.Auto.High // an unknown tier counts as High
}

// amendmentFacts is each amendment of the slice's spec that is not undone, as data. The full difference is in the
// ticket's record.
func amendmentFacts(project string, t *work.Ticket, cell loose.Obj) []AmendmentFact {
	product := cell.Obj("product")
	sliceID := explain.Clean(orStr(cell.S("slice_id"), product.S("slice_id")), 40)
	record := relTo(project, t.Path("cell.json"))
	_, hasIssue := product.Obj("issue").Int("number")
	var live []loose.Obj
	for _, item := range cell.Objs("amendments") {
		if _, ok := item.Int("n"); ok && (item.Null("undone") || item.False("undone")) {
			live = append(live, item)
		}
	}
	if len(live) > maxCauses {
		live = live[len(live)-maxCauses:]
	}
	var facts []AmendmentFact
	for _, item := range live {
		n := item.I("n")
		label := orStr(sliceID, "The slice")
		if base, ok := item.Int("base_revision"); ok {
			label += fmt.Sprintf(" r%d", base)
		}
		label += fmt.Sprintf(" + amendment %d", n)
		told := "not yet"
		var toldURL *string
		tl := item.Obj("told")
		switch {
		case item.IsObj("told") && !tl.Null("issue") && !tl.False("issue"):
			told, toldURL = "told", optStr(tl, "url", 200)
		case !hasIssue:
			told = "no GitHub issue"
		case !item.IsObj("told"):
			told = "not yet"
		case tl.True("gave_up") || tl.True("skipped"):
			told = "not posted"
		default:
			told = "trying again"
		}
		var moved []MovedIDs
		for _, m := range first(item.Objs("moved"), 10) {
			var ids []string
			for _, id := range first(m.Strs("ids"), 40) {
				ids = append(ids, explain.Clean(id, 20))
			}
			if ids == nil {
				ids = []string{}
			}
			moved = append(moved, MovedIDs{IDs: ids, To: explain.Clean(m.S("to"), 40)})
		}
		if moved == nil {
			moved = []MovedIDs{}
		}
		removed, effects := []string{}, []string{}
		for _, id := range first(item.Strs("ids_removed"), 40) {
			removed = append(removed, explain.Clean(id, 20))
		}
		for _, e := range first(item.Strs("effects_added"), 10) {
			effects = append(effects, explain.Clean(e, 200))
		}
		facts = append(facts, AmendmentFact{N: n, Label: label, By: explain.Clean(item.S("by"), 80), At: explain.Clean(item.S("at"), 40),
			DecidedAt: explain.Clean(item.S("decided_at"), 40), Words: explain.Clean(item.S("words"), 4000), Summary: explain.Clean(item.S("summary"), 600),
			Moved: moved, IDsRemoved: removed, EffectsAdded: effects, Told: told, ToldURL: toldURL,
			Difference: fmt.Sprintf("The full difference is in the ticket's record: %s, amendment %d.", record, n)})
	}
	return facts
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// amendAllowed: a Product Studio ticket before it is merged, at a stage where the plan can be set aside and written
// again: spec-ready, or what replan accepts.
func amendAllowed(t *work.Ticket, cell loose.Obj) bool {
	// Any ticket, groomed here or handed over by Product Studio: the person running the Factory decides its scope.
	stage := cell.S("stage")
	return stage == "spec-ready" || replanAllowed(t, stage)
}

// buildGateOptions is the options after a refused build gate, from the build station's own rules for that gate.
func buildGateOptions(t *work.Ticket, stage string, gate loose.Obj) []Option {
	name, code := gate.S("gate"), gate.S("reason_code")
	build := loose.Read(t.Path("build.json"))
	tasks := build.Objs("tasks")
	loop := build.I("loop")
	pending := false
	for _, task := range tasks {
		pending = pending || task.S("status") != "done"
	}
	var options []Option
	if code == "no-test-command" {
		// No test command is known: nothing is wrong with the work. A person names one and the build carries on.
		command := fmt.Sprintf(`build start %s --test-cmd "<command>"`, t.ID)
		if len(tasks) > 0 {
			command = fmt.Sprintf(`build set-commands %s --test-cmd "<command>" --reason "<why>"`, t.ID)
		}
		options = append(options, option("set-test-command", "Set a test command",
			"Name the command that runs this project's tests; the build carries on from where it is, with nothing undone: "+command+".", command, len(tasks) > 0))
	}
	if name == "build.start" && code == "baseline-red" {
		// The tests fail in the project's own folder itself: no builder can get past that, only hardening can.
		options = append(options, option("audit", "Audit the repository",
			"The audit station measures the project's own folder again; its tests already fail, so the repository needs hardening first.", "audit", false))
	} else if name != "build.finish" || pending || loop > 0 {
		// A task's gates have recorded overrides the builder may pass with its own reason, and a revision round may add
		// tasks. At the finish gate with every task done and no revision round, no builder step is left to take.
		options = append(options, runAgain(t.ID, "A fresh builder continues from the refused step under the same gates; any override it uses is recorded for the reviewers.",
			"Run the builder again"))
	}
	if name == "build.finish" && !pending {
		// Every task is done and the finish still refuses: the build is repaired where it stands. One yes, and nothing
		// built is set aside.
		options = append(options, option("repair", "Repair it in place", "The build station opens a repair task and a builder fixes what the "+
			"finish found, in whatever file it belongs. Every task already built is kept, no plan is written again, and the reviewers see the "+
			"repair. Say what to fix if you know; the builder reads the failures either way.", "build repair "+t.ID, false))
	}
	if replanAllowed(t, stage) {
		options = append(options, replanOption(t.ID))
	}
	return append(options, abandonOption(t.ID, ""))
}
