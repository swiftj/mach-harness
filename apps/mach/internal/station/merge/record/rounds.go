package record

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/num"
)

// verificationSection is every verification run, or for a ticket landing a second time those since it was sent back.
func verificationSection(t text, root string, again *follows) []string {
	evidence := filepath.Join(root, "evidence")
	type run struct {
		prefix  string
		summary V
	}
	var runs []run
	earlier := 0
	keep := func(r run) {
		if again.before(r.summary.Get("timestamp")) {
			earlier++
			return
		}
		runs = append(runs, r)
	}
	for _, dir := range numbered(evidence, "previous") {
		if s := Load(filepath.Join(dir, "summary.json")); s.Obj() && s.Len() > 0 {
			keep(run{"evidence/" + filepath.Base(dir) + "/", s})
		}
	}
	if s := Load(filepath.Join(evidence, "summary.json")); s.Obj() && s.Len() > 0 {
		keep(run{"evidence/", s})
	}
	lines := []string{"## Verification", ""}
	if earlier > 0 {
		lines = append(lines, fmt.Sprintf("%d earlier verification run%s, before a person sent this ticket back, %s in %s.", earlier, plural(earlier),
			map[bool]string{true: "is", false: "are"}[earlier == 1], again.where(t)), "")
	}
	if len(runs) == 0 {
		return append(lines, "No verification summary was recorded.", "")
	}
	for i, r := range runs {
		s := r.summary
		hashes := map[string]V{}
		for _, e := range s.Get("evidence_files").Objects() {
			if f, ok := e.Get("file").Str(); ok {
				hashes[f] = e.Get("sha256")
			}
		}
		suite := "not recorded"
		if p := s.Get("suite").Get("passed"); p.True() {
			suite = "passed"
		} else if p.False() {
			suite = "failed"
		}
		lines = append(lines, fmt.Sprintf("### Run %d of %d: %s", i+1, len(runs), t.one(s.Get("status"), 40)), "",
			fmt.Sprintf("Review loop %s, at commit %s, recorded %s. Test suite rerun by the verifier: %s.", t.one(s.Get("review_loop"), 10),
				sha(s.Get("head")), t.one(s.Get("timestamp"), 40), suite), "")
		if mode := s.Get("evidence_mode"); mode.Get("mode").S() == "headless" {
			lines = append(lines, fmt.Sprintf("Evidence without screenshots: %s %s", t.one(mode.Get("said"), NoteLimit), t.one(mode.Get("why"), NoteLimit)), "")
		}
		checks := s.Get("checks")
		var shown []string
		cited := map[string]bool{}
		for _, id := range first(sortNatural(checks.Keys()), MaxChecks) {
			c := checks.Get(id)
			result := c.Get("result").S()
			if result != "pass" && result != "fail" {
				result = "not recorded"
			}
			files := c.Get("evidence").Strings()
			for _, f := range files {
				cited[f] = true
			}
			entry := fmt.Sprintf("- %s (%s): %s.", t.one(id, 40), t.one(c.Get("kind"), 40), result)
			if result == "fail" {
				entry += " " + t.one(c.Get("note"), NoteLimit)
			}
			if len(files) > 0 {
				sorted := append([]string(nil), files...)
				sort.Strings(sorted)
				var ev []string
				for _, f := range first(sorted, 20) {
					ev = append(ev, evidenceLine(t, r.prefix, f, hashes[f]))
				}
				entry += " Evidence: " + strings.Join(ev, "; ") + "."
			} else {
				entry += " Evidence: none listed."
			}
			shown = append(shown, entry)
		}
		if len(shown) > 0 {
			lines = append(lines, capped(shown, checks.Len(), MaxChecks, "checks")...)
		} else {
			lines = append(lines, "- No checks recorded.")
		}
		if unproven := s.Get("unproven").Strings(); len(unproven) > 0 {
			var ids []string
			for _, u := range first(sortNatural(unproven), MaxItems) {
				ids = append(ids, t.one(u, 40))
			}
			lines = append(lines, "- Not proven: "+strings.Join(ids, ", ")+".")
		}
		deferred := s.Get("deferred")
		for _, key := range first(sortNatural(deferred.Keys()), MaxItems) {
			e := deferred.Get(key)
			how := "let through by the setting verify.merge_with_unproven"
			if e.Get("route").S() == "person" {
				how = fmt.Sprintf("marked by %s: %s", t.one(e.Get("by"), 80), t.one(e.Get("reason"), NoteLimit))
			}
			lines = append(lines, fmt.Sprintf("- Owed after release: %s, %s.", t.one(key, 40), how))
		}
		if failures := s.Get("failures").Strings(); len(failures) > 0 {
			lines = append(lines, "", "Failures recorded by the verifier:", "")
			for _, f := range first(failures, MaxItems) {
				lines = append(lines, "- "+t.one(f, NoteLimit))
			}
		}
		lines = append(lines, mockLines(t, s.Get("mocks"))...)
		lines = append(lines, neighbourLines(t, s.Get("neighbours"))...)
		var others []string
		for f := range hashes {
			if !cited[f] {
				others = append(others, f)
			}
		}
		sort.Strings(others)
		if len(others) > 0 {
			lines = append(lines, "", "Other evidence files from this run:", "")
			var ol []string
			for _, f := range first(others, MaxFiles) {
				ol = append(ol, "- "+evidenceLine(t, r.prefix, f, hashes[f]))
			}
			lines = append(lines, capped(ol, len(others), MaxFiles, "files")...)
		}
		lines = append(lines, "")
	}
	return lines
}

func evidenceLine(t text, prefix, name string, digest V) string {
	d := "(not recorded)"
	if IsSHA256(digest.S()) {
		d = sha(digest)
	}
	return fmt.Sprintf("%s (SHA-256 %s)", t.one(prefix+name, 240), d)
}

func mockLines(t text, mocks V) []string {
	if !mocks.Obj() || mocks.Len() == 0 {
		return nil
	}
	lines := []string{"", "Design mocks compared with the built screen:", ""}
	for _, key := range first(sortNatural(mocks.Keys()), MaxItems) {
		m := mocks.Get(key)
		result := m.Get("result").S()
		if result != "matches" && result != "differs" && result != "cannot compare" {
			result = "not recorded"
		}
		digest := "(not recorded)"
		if IsSHA256(m.Get("sha256").S()) {
			digest = sha(m.Get("sha256"))
		}
		forWhat := m.Get("for")
		var forText any = forWhat
		if !forWhat.Truthy() {
			forText = "the whole slice"
		}
		binding := ""
		if m.Get("binding").True() {
			binding = ", binding"
		}
		entry := fmt.Sprintf("- %s: SHA-256 %s, for %s%s: %s.", t.one(key, 20), digest, t.one(forText, 20), binding, result)
		if diffs := m.Get("differences").Strings(); len(diffs) > 0 {
			var ds []string
			for _, d := range first(diffs, MaxItems) {
				ds = append(ds, t.one(d, NoteLimit))
			}
			entry += " " + strings.Join(ds, "; ")
		}
		lines = append(lines, entry)
	}
	return lines
}

func neighbourLines(t text, near V) []string {
	checks := near.Get("checks").Objects()
	if len(checks) == 0 {
		return nil
	}
	lines := []string{"", fmt.Sprintf("Shipped scenarios of neighbouring slices proven again, read at commit %s:", sha(near.Get("commit"))), ""}
	for _, c := range first(checks, MaxItems) {
		result := c.Get("result").S()
		if result != "pass" && result != "fail" {
			result = "not recorded"
		}
		lines = append(lines, fmt.Sprintf("- %s: %s %s \"%s\" (%s): %s.", t.one(c.Get("id"), 20), t.one(c.Get("slice_id"), 20), t.one(c.Get("scenario"), 20),
			t.one(c.Get("title"), TitleLimit), t.one(c.Get("why"), 120), result))
	}
	return lines
}

// votesIn is a round's votes, by seat, in seat order.
func votesIn(dir string) ([]string, map[string]V) {
	names, _ := filepath.Glob(filepath.Join(dir, "votes", "*.json"))
	sort.Strings(names)
	var seats []string
	votes := map[string]V{}
	for _, name := range names {
		v := Load(name)
		if !v.Obj() || v.Len() == 0 {
			continue
		}
		seat := strings.TrimSuffix(filepath.Base(name), ".json")
		seats = append(seats, seat)
		votes[seat] = v
	}
	return seats, votes
}

// reviewSection is every review round, or for a ticket landing a second time those since it was sent back.
func reviewSection(t text, root string, again *follows) []string {
	var rounds, earlier []string
	for _, dir := range numbered(filepath.Join(root, "review"), "round") {
		if again.before(Load(filepath.Join(dir, "decision.json")).Get("decided_at")) {
			earlier = append(earlier, strings.TrimPrefix(filepath.Base(dir), "round-"))
			continue
		}
		rounds = append(rounds, dir)
	}
	lines := []string{"## Review", ""}
	if len(earlier) > 0 {
		lines = append(lines, fmt.Sprintf("Review round%s %s, before a person sent this ticket back, %s in %s.", plural(len(earlier)),
			t.one(listed(earlier), 200), map[bool]string{true: "is", false: "are"}[len(earlier) == 1], again.where(t)), "")
	}
	if len(rounds) == 0 {
		return append(lines, "No review round was recorded.", "")
	}
	for _, dir := range rounds {
		label := strings.TrimPrefix(filepath.Base(dir), "round-")
		d := Load(filepath.Join(dir, "decision.json"))
		lines = append(lines, fmt.Sprintf("### Round %s: %s", t.one(label, 10), t.one(d.Get("outcome"), 30, "not decided")), "")
		if d.Obj() && d.Len() > 0 {
			lines = append(lines, fmt.Sprintf("Risk tier %s; %s approvals, %s needed; reviewed commit %s; decided %s.", t.one(d.Get("risk"), 20),
				t.one(d.Get("approvals"), 5), t.one(d.Get("approvals_needed"), 5), sha(d.Get("head")), t.one(d.Get("decided_at"), 40)))
		}
		if d.Get("outcome_before_void").Truthy() {
			void := d.Get("void")
			lines = append(lines, fmt.Sprintf("This round's %s was voided at %s: %s The branch was at %s.", t.one(d.Get("outcome_before_void"), 30),
				t.one(void.Get("voided_at"), 40), t.one(void.Get("reason"), NoteLimit), sha(void.Get("branch_commit"))))
		}
		lines = append(lines, "", "Votes:", "")
		seats, votes := votesIn(dir)
		if len(seats) == 0 {
			lines = append(lines, "- None recorded.")
		}
		var findings []string
		total := 0
		for _, seat := range seats {
			line := fmt.Sprintf("- %s: %s", t.one(seat, 40), t.one(votes[seat].Get("vote"), 20))
			if votes[seat].Get("advisory").Truthy() {
				line += " (advisory: the project's own seat, whose vote does not change the outcome)"
			}
			lines = append(lines, line)
		}
		for _, seat := range seats {
			for _, f := range votes[seat].Get("findings").Objects() {
				total++
				if len(findings) < MaxFindings {
					findings = append(findings, findingLine(t, seat, f))
				}
			}
		}
		lines = append(lines, "", "Findings:", "")
		if total == 0 {
			lines = append(lines, "- None.")
		} else {
			lines = append(lines, capped(findings, total, MaxFindings, "findings")...)
		}
		for _, seat := range seats {
			if n, ok := votes[seat].Get("nits_dropped").Int(); ok && n > 0 {
				lines = append(lines, fmt.Sprintf("- %d more nit%s from %s not kept (review.nit_cap).", n, plural(n), t.one(seat, 40)))
			}
		}
		if human := d.Get("human_approval"); human.Obj() {
			line := fmt.Sprintf("Approved by a person: %s, recorded %s.", t.one(human.Get("by"), 80), t.one(human.Get("recorded_at"), 40))
			if human.Get("note").Truthy() {
				line += fmt.Sprintf(" Their note: \"%s\"", t.one(human.Get("note"), NoteLimit))
			}
			lines = append(lines, "", line)
		}
		lines = append(lines, notesPassLines(t, d)...)
		if sent := d.Get("human_send_back"); sent.Obj() {
			lines = append(lines, "", fmt.Sprintf("Sent back by a person: %s, recorded %s: \"%s\"", t.one(sent.Get("by"), 80),
				t.one(sent.Get("recorded_at"), 40), t.one(sent.Get("reason"), ReasonLimit)))
		}
		lines = append(lines, exceptionsLines(t, d)...)
		lines = append(lines, scanLines(t, d.Get("security_scan"))...)
		lines = append(lines, "")
	}
	return lines
}

// notesPassLines are a round's notes pass (0.54.0): on the round that approved with notes, what it approved as, the
// notes that went back to the builder once and how each was answered (fixed, or the builder's reason, quoted); on the
// round that reviewed the fix, how the earlier notes were answered and how many new notes were left as notes.
func notesPassLines(t text, d V) []string {
	var lines []string
	if n := d.Get("notes_pass"); n.Obj() {
		notes := n.Get("notes").Objects()
		who := fmt.Sprintf("the project asks to have them fixed (review.fix_notes is \"%s\")", t.one(n.Get("level"), 20))
		if n.Get("asked_by").Truthy() {
			who = t.one(n.Get("asked_by"), 80) + " asked to have them fixed before approving"
		}
		lines = append(lines, "", fmt.Sprintf("The panel approved this round (%s) with %d note%s, and %s once, using no round. This was "+
			"not a rejection.", t.one(d.Get("approved_as"), 30), len(notes), plural(len(notes)), who))
		if n.Get("skipped_by").Truthy() {
			lines = append(lines, fmt.Sprintf("%s let the ticket go on without fixing them; the notes stayed notes.", t.one(n.Get("skipped_by"), 80)))
		}
		answers := map[int]V{}
		for _, a := range n.Get("answers").Objects() {
			if k, ok := a.Get("n").Int(); ok {
				answers[k] = a
			}
		}
		if len(answers) > 0 {
			lines = append(lines, "", "The builder's answers:", "")
			for _, note := range first(notes, MaxFindings) {
				k, _ := note.Get("n").Int()
				line := fmt.Sprintf("- %d. %s (%s, %s):", k, t.one(note.Get("title"), TitleLimit), t.one(note.Get("seat"), 40), t.one(note.Get("weight"), 20))
				switch a, ok := answers[k]; {
				case !ok:
					line += " no answer recorded."
				case a.Get("changed").True():
					line += " fixed in this change."
				default:
					line += fmt.Sprintf(" left as it is: \"%s\"", t.one(a.Get("reason"), NoteLimit))
				}
				lines = append(lines, line)
			}
		}
	}
	if e := d.Get("earlier_notes"); e.Obj() {
		lines = append(lines, "", fmt.Sprintf("This round reviewed the fix of round %s's notes: of %s notes, the builder changed the code for %s "+
			"and answered %s with its reason. This round left %s new notes as notes.", t.one(e.Get("round"), 10), t.one(e.Get("notes"), 5),
			t.one(e.Get("changed"), 5), t.one(e.Get("answered_with_reason"), 5), t.one(e.Get("new_notes"), 5)))
	}
	return lines
}

// listed is "1", "1 and 2", "1, 2 and 3".
func listed(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func findingLine(t text, seat string, f V) string {
	severity := f.Get("severity").S()
	if severity != "blocker" {
		severity = "note"
	}
	label := t.one(seat, 40) + ", " + severity
	if w := f.Get("weight").S(); severity == "note" && (w == "important" || w == "nit") {
		label += ", " + w
	}
	if f.Get("class").S() == "security" {
		label += ", security, " + t.one(f.Get("impact"), 20, "unstated") + " impact"
	}
	if f.Get("advisory").Truthy() {
		label += ", advisory"
	}
	where := "no file"
	if f.Get("file").Truthy() {
		where = t.one(f.Get("file"), 200, "")
		if n, ok := f.Get("line").Int(); ok && n > 0 {
			where += fmt.Sprintf(":%d", n)
		}
	}
	out := fmt.Sprintf("- %s: **%s**", label, t.one(f.Get("title"), TitleLimit, "(no title)"))
	if f.Get("detail").Truthy() {
		out += " " + t.one(f.Get("detail"), DetailLimit)
	}
	if f.Get("rule").Truthy() {
		out += " Cites: " + t.one(f.Get("rule"), LineLimit) + "."
	}
	return out + " File: " + where + "."
}

func exceptionsLines(t text, d V) []string {
	items := d.Get("exceptions").Objects()
	if len(items) == 0 {
		return nil
	}
	lines := []string{"", "Security exceptions recorded by a person (the finding was accepted, not fixed):", ""}
	for _, e := range first(items, MaxItems) {
		line := fmt.Sprintf("- %s/%s/%s: **%s**, by %s at %s, for commit %s", t.one(e.Get("round"), 10), t.one(e.Get("seat"), 40), t.one(e.Get("index"), 10),
			t.one(e.Get("title"), TitleLimit), t.one(e.Get("by"), 80), t.one(e.Get("recorded_at"), 40), sha(e.Get("head")))
		if e.Get("expires").Truthy() {
			line += ", until " + t.one(e.Get("expires"), 12)
		}
		if !e.Get("renews").Null() {
			line += " (renews an expired one)"
		}
		lines = append(lines, line+fmt.Sprintf(": \"%s\"", t.one(e.Get("reason"), ReasonLimit)))
	}
	before, ok1 := d.Get("approvals_before_exception").Int()
	after, ok2 := d.Get("approvals_after_exception").Int()
	if ok1 && ok2 && before != after {
		lines = append(lines, fmt.Sprintf("- Approvals before the exception: %d; after: %d.", before, after))
	}
	return lines
}

func scanLines(t text, s V) []string {
	if !s.Obj() {
		return nil
	}
	if s.Get("enabled").False() {
		return []string{"", "Security scan: switched off for this round (security.scan.enabled is false); nothing was checked."}
	}
	secrets, deps := s.Get("secrets").Objects(), s.Get("dependencies").Objects()
	if len(secrets) == 0 && len(deps) == 0 {
		return []string{"", "Security scan: nothing flagged."}
	}
	lines := []string{"", "Security scan and its answers (never a value):", ""}
	reason := func(item V) string {
		if item.Get("reason").Truthy() {
			return fmt.Sprintf(", \"%s\"", t.one(item.Get("reason"), NoteLimit))
		}
		return ""
	}
	for _, item := range first(secrets, MaxItems) {
		line := fmt.Sprintf("- Possible secret (%s) at %s:%s", t.one(item.Get("kind"), 40), t.one(item.Get("file"), 200), t.one(item.Get("line"), 10))
		if item.Get("overridden_by_builder").Truthy() {
			line += ", recorded by the builder as not a secret"
		}
		lines = append(lines, line+": answered "+t.one(item.Get("answer"), 20)+reason(item)+".")
	}
	for _, item := range first(deps, MaxItems) {
		dev := ""
		if item.Get("dev").Truthy() {
			dev = ", development only"
		}
		lines = append(lines, fmt.Sprintf("- Dependency %s %s %s (%s%s): answered %s%s.", t.one(item.Get("ecosystem"), 20), t.one(item.Get("name"), 120),
			t.one(item.Get("version"), 60, ""), t.one(item.Get("change"), 10), dev, t.one(item.Get("answer"), 20), reason(item)))
	}
	if len(deps) > 0 {
		lines = append(lines, "- Dependencies were not checked against a vulnerability database.")
	}
	return lines
}

const station = "build station"

func buildSection(t text, root string) []string {
	report := Load(filepath.Join(root, "build-report.json"))
	lines := []string{"## Build", ""}
	if !report.Obj() || report.Len() == 0 {
		return append(lines, "No build report was recorded.", "")
	}
	seen := "(not recorded)"
	if n, ok := report.Get("tests_seen_failing_first").Int(); ok {
		seen = fmt.Sprint(n)
	}
	lines = append(lines, fmt.Sprintf("Revision %s was the last build. Tests seen failing before their code was written: %s.", t.one(report.Get("review_loop"), 10), seen), "")
	deviations := report.Get("deviations").Objects()
	lines = append(lines, lanesLines(t, report, deviations)...)
	lines = append(lines, commandsLines(t, deviations)...)
	byStation := false
	for _, d := range deviations {
		byStation = byStation || d.Get("by").S() == station
	}
	if byStation {
		lines = append(lines, "Overrides the builder recorded, and what the build station recorded itself, each with its reason:", "")
	} else {
		lines = append(lines, "Overrides the builder recorded, each with its reason:", "")
	}
	var shown []string
	for _, d := range first(deviations, MaxItems) {
		shown = append(shown, deviationLine(t, d))
	}
	if len(shown) == 0 {
		shown = []string{"- None."}
	} else {
		shown = capped(shown, len(deviations), MaxItems, "overrides")
	}
	return append(append(lines, shown...), "")
}

func deviationLine(t text, d V) string {
	task := t.one(d.Get("task"), 20, "no task")
	if lane := d.Get("lane").S(); lane != "" && d.Get("by").S() != station {
		task += " (lane " + t.one(lane, 10) + ")"
	}
	kind := t.one(d.Get("type"), 40)
	if d.Get("by").S() == station {
		kind += ", recorded by the build station"
	}
	return fmt.Sprintf("- %s, %s: %s", task, kind, t.one(d.Get("detail"), ReasonLimit))
}

func duration(v V) string {
	f, ok := v.Any().(float64)
	if !ok || f < 0 {
		return "not recorded"
	}
	out := fmt.Sprintf("%.1f seconds", f)
	if f >= 90 {
		out += fmt.Sprintf(" (about %d min)", num.Whole(f/60))
	}
	return out
}

func taskList(t text, ids []string) string {
	var out []string
	for _, id := range first(ids, MaxTasks) {
		out = append(out, t.one(id, 20))
	}
	if len(out) == 0 {
		return "no task"
	}
	return strings.Join(out, ", ")
}

// lanesLines is what was recorded of a build in lanes (M22); nothing for a build without lanes.
func lanesLines(t text, report V, deviations []V) []string {
	lanes := report.Get("lanes")
	if !lanes.Obj() {
		return nil
	}
	if lanes.Get("state").S() != "joined" {
		return []string{fmt.Sprintf("Lanes were planned for this build but did not run: %s It was built one task at a time on the ticket's branch.",
			t.one(lanes.Get("why"), ReasonLimit)), ""}
	}
	plan := lanes.Get("plan")
	planned := plan.Get("lanes").Objects()
	if len(planned) == 0 {
		planned = lanes.Get("lanes").Objects()
	}
	join := lanes.Get("join")
	aside := map[string]V{}
	for _, item := range join.Get("set_aside").Objects() {
		aside[item.Get("lane").S()] = item
	}
	lines := []string{fmt.Sprintf("Built in %d lanes at the same time, each in its own worktree from commit %s, then joined onto the ticket's branch, "+
		"one commit per task in the plan's order, ending at commit %s.", len(planned), sha(lanes.Get("fork")), sha(join.Get("tip"))), ""}
	if plan.Get("before").Truthy() {
		lines = append(lines, "- Before the lanes, on the ticket's branch: "+taskList(t, plan.Get("before").Strings())+".")
	}
	handed := handedBack(lanes, deviations)
	for _, item := range first(planned, MaxItems) {
		name := item.Get("lane").S()
		line := fmt.Sprintf("- Lane %s held %s.", t.one(item.Get("lane"), 10), taskList(t, item.Get("tasks").Strings()))
		if a, ok := aside[name]; ok {
			var why []string
			for _, b := range first(a.Get("because").Objects(), MaxItems) {
				why = append(why, setAsideWords(t, b))
			}
			w := strings.Join(why, "; ")
			if w == "" {
				w = "why was not recorded"
			}
			line += fmt.Sprintf(" It was set aside at the join (%s), so its commits were not landed; its tasks were then built again one at a time on "+
				"the ticket's branch, after the join.", w)
		} else if h, ok := handed[name]; ok {
			line += " " + handedBackWords(t, report, h)
		}
		lines = append(lines, line)
	}
	if plan.Get("after").Truthy() {
		lines = append(lines, "- After the lanes, on the ticket's branch: "+taskList(t, plan.Get("after").Strings())+".")
	}
	passed := join.Get("suite").Get("passed")
	switch {
	case passed.True():
		lines = append(lines, "- The whole test suite on the joined result: passed.")
	case passed.False():
		lines = append(lines, "- The whole test suite on the joined result: failed.")
	default:
		lines = append(lines, "- The whole test suite on the joined result: not recorded.")
	}
	var interaction V
	for _, d := range deviations {
		if d.Get("type").S() == "lanes-interaction" {
			interaction = d
			break
		}
	}
	if passed.False() || !interaction.Null() {
		fixID := interaction.Get("task").S()
		if fixID == "" {
			fixID = "J-T01"
		}
		var fix V
		for _, task := range report.Get("tasks").Objects() {
			if task.Get("id").S() == fixID {
				fix = task
			}
		}
		line := "- The whole suite failed on the joined result"
		var failing, involved []string
		for _, f := range first(interaction.Get("failing").Strings(), 20) {
			failing = append(failing, t.one(f, 200))
		}
		for _, l := range interaction.Get("lanes").Strings() {
			involved = append(involved, t.one(l, 10))
		}
		if len(failing) > 0 {
			line += ": " + strings.Join(failing, ", ")
		}
		if len(involved) > 0 {
			line += " (lanes involved: " + strings.Join(involved, ", ") + ")"
		}
		line += ". " + joinedHeld(t, planned, aside, handed) + " "
		var already V
		for _, d := range deviations {
			if d.Get("type").S() == "impl-already-done" && d.Get("task").S() == fixID {
				already = d
				break
			}
		}
		done := fix.Get("status").S() == "done"
		switch {
		case done && fix.Get("commit").Truthy():
			line += fmt.Sprintf("The build station added %s, which made them pass together, at commit %s.", t.one(fixID, 20), sha(fix.Get("commit")))
		case done && !already.Null():
			line += fmt.Sprintf("The build station added %s to make them pass together; when it was reached nothing was left to change, and it was "+
				"completed with the reason \"%s\".", t.one(fixID, 20), t.one(already.Get("detail"), ReasonLimit))
		case done:
			line += fmt.Sprintf("The build station added %s to make them pass together; it is done, and no commit of its own is recorded.", t.one(fixID, 20))
		default:
			line += fmt.Sprintf("The build station added %s to make them pass together; it is %s.", t.one(fixID, 20), t.one(fix.Get("status"), 20, "not recorded"))
		}
		lines = append(lines, line)
	}
	timing := report.Get("timing")
	part := timing.Get("lanes")
	steps := timing.Get("steps").Objects()
	var sum float64
	counted := 0
	for _, s := range steps {
		if f, ok := s.Get("seconds_since_previous_step").Any().(float64); ok {
			sum += f
			counted++
		}
	}
	summed := V{}
	if counted > 0 {
		summed = Of(num.Round(sum, 1))
	}
	line := fmt.Sprintf("- Time: the lanes took %s of wall time, and their own times add up to %s. The whole build took %s from start to finish, "+
		"and its tasks' recorded times add up to %s", duration(part.Get("wall_seconds")), duration(part.Get("summed_lane_seconds")),
		duration(timing.Get("elapsed_seconds")), duration(summed))
	if missing := len(steps) - counted; counted > 0 && missing > 0 {
		line += fmt.Sprintf(" (%d task%s with no time recorded)", missing, plural(missing))
	}
	lines = append(lines, line+". A summed time is not what a build one task at a time would have taken; that build was not run.")
	return append(lines, "")
}

func setAsideWords(t text, b V) string {
	other, file := t.one(b.Get("other"), 10), t.one(b.Get("file"), 200)
	switch b.Get("why").S() {
	case "same-file":
		return fmt.Sprintf("it and lane %s both changed %s", other, file)
	case "frozen-test":
		return fmt.Sprintf("one of it and lane %s changed %s, a test file the other holds", other, file)
	}
	return fmt.Sprintf("%s: %s, with lane %s", t.one(b.Get("why"), 40), file, other)
}

type handed struct{ reason, finished, unfinished, builtInCell V }

func handedBack(lanes V, deviations []V) map[string]*handed {
	found := map[string]*handed{}
	get := func(name string) *handed {
		if found[name] == nil {
			found[name] = &handed{}
		}
		return found[name]
	}
	for _, d := range deviations {
		name := d.Get("lane").S()
		if name == "" {
			continue
		}
		switch d.Get("type").S() {
		case "lane-handed-back":
			h := get(name)
			if h.reason.Null() {
				h.reason = d.Get("reason")
			}
			if h.finished.Null() {
				h.finished = d.Get("finished")
			}
			if h.unfinished.Null() {
				h.unfinished = d.Get("tasks")
			}
		case "lane-handed-back-joined":
			if h := get(name); h.builtInCell.Null() {
				h.builtInCell = d.Get("tasks")
			}
		}
	}
	for _, item := range lanes.Get("lanes").Objects() {
		r := item.Get("handed_back")
		name, ok := item.Get("lane").Str()
		if !r.Obj() || !ok {
			continue
		}
		h := get(name)
		for _, p := range []struct {
			to    *V
			field string
		}{{&h.reason, "reason"}, {&h.finished, "finished_then"}, {&h.unfinished, "unfinished_then"}, {&h.builtInCell, "built_in_cell"}} {
			if v := r.Get(p.field); !v.Null() {
				*p.to = v
			}
		}
	}
	return found
}

func handedBackWords(t text, report V, h *handed) string {
	status := map[string]V{}
	for _, task := range report.Get("tasks").Objects() {
		status[task.Get("id").S()] = task.Get("status")
	}
	finished := h.finished.Strings()
	rest := h.builtInCell.Strings()
	if !h.builtInCell.Truthy() {
		rest = h.unfinished.Strings()
	}
	words := fmt.Sprintf("It was handed back to the ticket's builder before it finished, because \"%s\"", t.one(h.reason, ReasonLimit))
	var parts []string
	if len(finished) > 0 {
		parts = append(parts, taskList(t, finished)+" landed from the lane at the join")
	} else {
		parts = append(parts, "none of its tasks had finished, so nothing landed from it")
	}
	var built, waiting []string
	for _, id := range rest {
		if status[id].S() == "done" {
			built = append(built, id)
		} else {
			waiting = append(waiting, id)
		}
	}
	if len(built) > 0 {
		verb := "were"
		if len(built) == 1 {
			verb = "was"
		}
		parts = append(parts, fmt.Sprintf("%s %s then built on the ticket's branch, one at a time, after the join", taskList(t, built), verb))
	}
	if len(waiting) > 0 {
		seen := map[string]bool{}
		var states []string
		for _, id := range waiting {
			s := t.one(status[id], 20, "not recorded")
			if !seen[s] {
				seen[s] = true
				states = append(states, s)
			}
		}
		sort.Strings(states)
		is, they := "are", "they are"
		if len(waiting) == 1 {
			is, they = "is", "it is"
		}
		parts = append(parts, fmt.Sprintf("%s %s to be built on the ticket's branch after the join; %s %s", taskList(t, waiting), is, they, strings.Join(states, " or ")))
	}
	return words + ": " + strings.Join(parts, ", and ") + "."
}

func joinedHeld(t text, planned []V, aside map[string]V, handed map[string]*handed) string {
	var names []string
	for _, item := range planned {
		name, ok := item.Get("lane").Str()
		if _, a := aside[name]; ok && !a {
			if _, h := handed[name]; !h {
				names = append(names, t.one(name, 10))
			}
		}
	}
	var parts []string
	if len(names) > 0 {
		listed := names[0]
		if len(names) > 1 {
			listed = strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
		}
		s := ""
		if len(names) > 1 {
			s = "s"
		}
		parts = append(parts, fmt.Sprintf("the work of lane%s %s", s, listed))
	}
	keys := make([]string, 0, len(handed))
	for k := range handed {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if f := handed[k].finished.Strings(); len(f) > 0 {
			parts = append(parts, fmt.Sprintf("what lane %s finished before it was handed back (%s)", t.one(k, 10), taskList(t, f)))
		}
	}
	if len(parts) == 0 {
		return "It held no lane's work."
	}
	return "It held " + strings.Join(parts, " and ") + "."
}

func commandsLines(t text, deviations []V) []string {
	var items []V
	for _, d := range deviations {
		if s := d.Get("type").S(); s == "test-command-set" || s == "lint-command-set" {
			items = append(items, d)
		}
	}
	if len(items) == 0 {
		return nil
	}
	var lines []string
	for _, item := range first(items, MaxItems) {
		kind := item.Get("command").S()
		if kind != "test" && kind != "lint" {
			kind, _, _ = strings.Cut(item.Get("type").S(), "-")
		}
		if _, has := item.Any().(map[string]any)["new"]; !has {
			lines = append(lines, fmt.Sprintf("- The %s command: %s", kind, t.one(item.Get("detail"), ReasonLimit)))
			continue
		}
		old := item.Get("old").S()
		when := t.one(item.Get("at"), 40)
		if item.Get("during").Truthy() {
			when += " (" + t.one(item.Get("during"), 60) + ")"
		}
		was, verb := "there was none before, and it", "set"
		if strings.TrimSpace(old) != "" {
			was, verb = fmt.Sprintf("it was \"%s\", and", t.one(old, 300)), "changed"
		}
		lines = append(lines, fmt.Sprintf("- The %s command was %s at %s: %s is now \"%s\". Reason: %s.", kind, verb, when, was,
			t.one(item.Get("new"), 300), strings.TrimRight(t.one(item.Get("reason"), ReasonLimit), ".")))
	}
	return append(append([]string{"Commands set or changed during the build, as recorded:", ""}, capped(lines, len(items), MaxItems, "command changes")...), "")
}

func commitsSection(c Commits) []string {
	lines := []string{"## Commits", "", "- Approved by review: " + sha(c.Approved)}
	if c.Revalidated != "" {
		lines = append(lines, fmt.Sprintf("- Brought up to date with the main branch (at %s) and tested again: %s", sha(c.Onto), sha(c.Revalidated)))
	}
	return append(lines, "- This record was added on top of: "+sha(c.Base),
		"- The commit that adds this record, and the merge into the main branch, come after it was written: Git's history and the run record "+
			"(`.factory/archive/runs.jsonl`) name them.", "")
}
