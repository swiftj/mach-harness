package observe

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues"
	"mach/internal/station/observe/evals"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
)

func project(t *testing.T) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{Tracker: issues.New().OpenCall}, evals.Needs{})}
	return p
}

type rec map[string]any

// run is one line of runs.jsonl: a Medium web ticket merged on the first round, unless changed.
func run(ticket string, day int, changes ...any) rec {
	r := rec{"ticket_id": ticket, "slice_id": nil, "title": "Ticket " + ticket, "risk": "Medium", "app_type": "web", "mode": "headless",
		"outcome": "merged", "rounds": 1, "first_pass": true, "verify_failures": 0, "review_rejections": 0, "escalated": false,
		"deviations": []any{}, "blockers": []any{}, "verify_findings": []any{}, "tests_seen_failing_first": 0, "tests_passing_on_first_run": 0,
		"closed_at": fmt.Sprintf("2026-10-%02dT12:00:00+00:00", day), "archive": ".factory/archive/" + ticket + ".tar.gz"}
	for i := 0; i+1 < len(changes); i += 2 {
		r[changes[i].(string)] = changes[i+1]
	}
	return r
}

func blocker(rule any, reviewer, title string) rec {
	return rec{"round": 1, "reviewer": reviewer, "rule": rule, "title": title, "file": "app/handler.py"}
}

func writeRuns(p *testkit.Project, records []rec, extra ...string) {
	var lines []string
	for _, r := range records {
		data, err := json.Marshal(r, json.Deterministic(true))
		if err != nil {
			p.T.Fatal(err)
		}
		lines = append(lines, string(data))
	}
	p.Write(".factory/archive/runs.jsonl", strings.Join(append(lines, extra...), "\n")+"\n")
}

func six(p *testkit.Project) {
	var rs []rec
	for n := 1; n <= 6; n++ {
		rs = append(rs, run(fmt.Sprintf("T-%d", n), n))
	}
	writeRuns(p, rs)
}

func collect(p *testkit.Project, args ...string) Metrics {
	var m Metrics
	p.Mach(append([]string{"observe", "collect"}, args...)...).OK().Into(&m)
	return m
}

func proposal(name, target, evidence, change string) string {
	lines := []string{"### " + name}
	if target != "-" {
		lines = append(lines, "- **Target:** "+target)
	}
	if evidence != "-" {
		lines = append(lines, "- **Evidence:** "+evidence)
	}
	if change != "-" {
		lines = append(lines, "- **Change:** "+change)
	}
	return strings.Join(append(lines, "- **Expected effect:** first_pass_rate should rise."), "\n")
}

func good() string {
	return proposal("Deadline on every handler", "`REVIEW.md`", "T-1 and T-2 were both blocked for it.",
		"Add under Blockers:\n  ```\n  ## Deadlines\n  ### Every handler sets a deadline.\n  ```")
}

func report(drop string, proposals ...string) string {
	parts := [][2]string{{"Analyzed data", "6 tickets, T-1 to T-6."}, {"Patterns", "### review-blocker: fr-04\nRecurs in T-1 and T-2."},
		{"Proposed changes", "- None."}, {"Not proposed", "- Raising the three-round limit: a person's decision."}}
	if len(proposals) > 0 {
		parts[2][1] = strings.Join(proposals, "\n\n")
	}
	var b strings.Builder
	b.WriteString("# MACH observation report\n")
	for _, s := range parts {
		if s[0] != drop {
			b.WriteString("\n## " + s[0] + "\n" + s[1] + "\n")
		}
	}
	return b.String()
}

func fileReport(p *testkit.Project, text string) *testkit.Ran {
	p.Write(".factory/observations/draft.md", text)
	return p.Mach("observe", "report", "--file", p.Path(".factory/observations/draft.md"))
}

func refused(t *testing.T, p *testkit.Project, text, want string) string {
	t.Helper()
	msg, _ := fileReport(p, text).Refused("report-refused")
	if !strings.Contains(msg, want) {
		t.Fatalf("refusal %q does not say %q", msg, want)
	}
	if found, _ := filepath.Glob(p.Path(".factory/observations/observation-*.md")); len(found) > 0 {
		t.Fatalf("a refused report was filed: %v", found)
	}
	return msg
}

func TestCollectWithNothingFinished(t *testing.T) {
	t.Parallel()
	p := project(t)
	m := collect(p)
	if m.Sample.TicketsAnalyzed != 0 || m.Sample.EnoughData || m.Sample.IDRange != nil || len(m.Patterns) != 0 || m.Audit != nil {
		t.Fatalf("empty sample: %+v", m.Sample)
	}
	for name, e := range m.Scorecard {
		if e.Value != nil || e.Met != nil {
			t.Errorf("%s: nothing to measure must be null, got %+v", name, e)
		}
	}
	if m.OpenCells.Total != 0 || len(m.OpenCells.Blocked) != 0 {
		t.Errorf("open cells: %+v", m.OpenCells)
	}
	p.Write(".factory/archive/runs.jsonl", "\n\n")
	if collect(p).Sample.TicketsAnalyzed != 0 {
		t.Error("blank lines are no tickets")
	}
	var saved Metrics
	if err := store.Read(p.Path(".factory/observations/metrics.json"), &saved); err != nil || saved.Sample.RunsSHA256 == "" {
		t.Fatalf("metrics.json: %v %+v", err, saved.Sample)
	}
}

func TestScorecard(t *testing.T) {
	t.Parallel()
	p := project(t)
	writeRuns(p, []rec{
		run("T-1", 1, "tests_seen_failing_first", 9, "tests_passing_on_first_run", 1),
		run("T-2", 2, "tests_seen_failing_first", 5),
		run("T-3", 3, "rounds", 2, "first_pass", false, "tests_seen_failing_first", 3, "tests_passing_on_first_run", 1,
			"deviations", []any{rec{"type": "test-amended", "task": "T3", "detail": "x"}, rec{"type": "no-baseline", "detail": "y"}}),
		run("T-4", 4, "rounds", 3, "first_pass", false, "escalated", true, "tests_seen_failing_first", 2,
			"deviations", []any{rec{"type": "test-amended", "task": "T1", "detail": "z"}}),
		run("T-5", 5, "outcome", "abandoned", "rounds", 3, "first_pass", false, "escalated", true),
	})
	c := collect(p).Scorecard
	check := func(name string, value float64, target string, met any) {
		t.Helper()
		e := c[name]
		if e.Value == nil || *e.Value != value {
			t.Errorf("%s value %v, want %v", name, e.Value, value)
		}
		if (e.Target == nil && target != "") || (e.Target != nil && *e.Target != target) {
			t.Errorf("%s target %v, want %q", name, e.Target, target)
		}
		if (met == nil) != (e.Met == nil) || (e.Met != nil && *e.Met != met.(bool)) {
			t.Errorf("%s met %v, want %v", name, e.Met, met)
		}
	}
	check("average_rounds", 1.75, "< 1.3", false)
	check("first_pass_rate", 0.5, "> 0.85", false)
	check("escalation_rate", 0.4, "< 0.05", false)
	check("abandonment_rate", 0.2, "", nil)
	check("tests_failing_first_share", 0.905, "> 0.9", true)
	check("deviations_per_ticket", 0.6, "", nil)
	if !strings.Contains(c["average_rounds"].Basis, "7 judging rounds over 4 merged tickets") {
		t.Errorf("basis: %s", c["average_rounds"].Basis)
	}
}

func TestHistoryDepthAndOddLines(t *testing.T) {
	t.Parallel()
	p := project(t)
	writeRuns(p, []rec{run("NEW-2", 20), run("OLD-1", 1), run("NEW-1", 19), run("OLD-2", 2), run("NEW-3", 21, "closed_at", "2026-10-21T12:00:00Z"),
		run("NODATE", 1, "closed_at", nil)})
	s := collect(p, "--history-depth", "3").Sample
	if !slices.Equal(s.TicketIDs, []string{"NEW-1", "NEW-2", "NEW-3"}) || s.TicketsOnRecord != 6 || s.EnoughData {
		t.Fatalf("sample: %+v", s)
	}
	if s.DateRange == nil || s.DateRange.From != "2026-10-19T12:00:00+00:00" || s.DateRange.To != "2026-10-21T12:00:00Z" {
		t.Errorf("date range: %+v", s.DateRange)
	}
	if !collect(p, "--history-depth", "3", "--min-tickets", "3").Sample.EnoughData {
		t.Error("three of three is enough when three are needed")
	}
	writeRuns(p, []rec{run("T-1", 1), run("T-2", 2)}, "{not json", "[1, 2]", `"text"`, `{"title": "no ticket id"}`, "")
	if s := collect(p).Sample; s.TicketsAnalyzed != 2 || s.SkippedMalformedLines != 4 {
		t.Errorf("malformed lines: %+v", s)
	}
	writeRuns(p, []rec{{"ticket_id": "T-1"}, {"ticket_id": "T-2", "outcome": "merged", "rounds": "two", "blockers": "none", "deviations": []any{3},
		"verify_findings": []any{nil, 7}}})
	m := collect(p)
	if m.Scorecard["average_rounds"].Value != nil || m.ByRisk["unknown"].Tickets != 2 || m.ByRisk["unknown"].Merged != 1 {
		t.Errorf("odd fields: %+v %+v", m.Scorecard["average_rounds"], m.ByRisk)
	}
	p.Mach("observe", "collect", "--history-depth", "0")
	if r := p.Mach("observe", "collect", "--history-depth", "0"); r.Code != 2 {
		t.Errorf("bad flags exit %d", r.Code)
	}
}

func TestPatterns(t *testing.T) {
	t.Parallel()
	p := project(t)
	patterns := func(rs []rec, args ...string) []Pattern {
		writeRuns(p, rs)
		return collect(p, append([]string{"--min-tickets", "1"}, args...)...).Patterns
	}
	var rs []rec
	for n := 1; n <= 3; n++ {
		rs = append(rs, run(fmt.Sprintf("T-%d", n), n, "blockers", []any{blocker("FR-04", "architecture", "x")}))
	}
	writeRuns(p, rs)
	if m := collect(p); m.Sample.EnoughData || len(m.Patterns) != 0 {
		t.Error("no pattern on too small a sample")
	}
	rs = []rec{run("T-1", 1, "blockers", []any{blocker("FR-04", "architecture", "a"), blocker("FR-04", "architecture", "b")})}
	for n := 2; n <= 6; n++ {
		rs = append(rs, run(fmt.Sprintf("T-%d", n), n))
	}
	if got := patterns(rs); len(got) != 0 {
		t.Errorf("one ticket is not a pattern: %+v", got)
	}
	rs = []rec{run("T-1", 1, "blockers", []any{blocker("FR-04 ", "architecture", "No deadline on create"), blocker("fr-04", "architecture", "Still no deadline")}),
		run("T-2", 2, "blockers", []any{blocker("fr-04", "security", "No deadline on delete")})}
	for n := 3; n <= 6; n++ {
		rs = append(rs, run(fmt.Sprintf("T-%d", n), n))
	}
	got := patterns(rs)
	if len(got) != 1 || got[0].Kind != "review-blocker" || got[0].Key != "fr-04" || !slices.Equal(got[0].Tickets, []string{"T-1", "T-2"}) ||
		got[0].Count != 3 || got[0].Share != 0.333 {
		t.Fatalf("pattern: %+v", got)
	}
	if !slices.Equal(got[0].Examples, []string{"T-1: No deadline on create", "T-1: Still no deadline", "T-2: No deadline on delete"}) {
		t.Errorf("examples: %v", got[0].Examples)
	}
	got = patterns([]rec{run("T-1", 1, "blockers", []any{blocker("No  Inline\tStyles", "a", "x")}), run("T-2", 2, "blockers", []any{blocker("no inline styles", "a", "x")})})
	if len(got) != 1 || got[0].Key != "no inline styles" {
		t.Errorf("white space: %+v", got)
	}
	rs = []rec{run("T-1", 1, "blockers", []any{blocker("fr-04", "a", "x")}), run("T-2", 2, "blockers", []any{blocker("fr-04", "a", "x")})}
	for n := 3; n <= 14; n++ {
		rs = append(rs, run(fmt.Sprintf("T-%d", n), n))
	}
	if got := patterns(rs); len(got) != 0 {
		t.Error("2 of 14 is below the share")
	}
	if got := collect(p, "--min-share", "0.1").Patterns; len(got) != 1 {
		t.Error("a lower share finds it")
	}
	if m := collect(p, "--min-share", "0.1", "--min-tickets-per-pattern", "3"); len(m.Patterns) != 0 || m.PatternThresholds.MinTickets != 3 {
		t.Error("three tickets needed")
	}
	got = patterns([]rec{run("T-1", 1, "blockers", []any{blocker(nil, "Security", "Token logged")}), run("T-2", 2, "blockers", []any{blocker("", "security", "Password logged")}),
		run("T-3", 3, "blockers", []any{blocker(nil, "product", "Wrong copy")})})
	if len(got) != 1 || got[0].Key != "(no rule) security" {
		t.Errorf("no rule: %+v", got)
	}
	writeRuns(p, []rec{run("T-1", 1, "blockers", []any{blocker("a", "architecture", ""), blocker("b", "architecture", ""), blocker("c", "security", "")}),
		run("T-2", 2, "blockers", []any{blocker("d", "architecture", "")})})
	by := collect(p).BlockersByReviewer
	if len(by) != 2 || by[0].Reviewer != "architecture" || by[0].Count != 3 || by[0].Share != 1 || by[1].Share != 0.5 {
		t.Errorf("by reviewer: %+v", by)
	}
	dev := func(typ, detail string) rec { return rec{"type": typ, "task": "T1", "detail": detail} }
	got = patterns([]rec{run("T-1", 1, "deviations", []any{dev("files-outside-plan", "touched app/util.py"), dev("test-amended", "loosened")}),
		run("T-2", 2, "deviations", []any{dev("files-outside-plan", "touched README.md")}), run("T-3", 3, "deviations", []any{dev("files-outside-plan", "touched setup.py")})})
	if len(got) != 1 || got[0].Kind != "deviation" || got[0].Count != 3 || got[0].Examples[0] != "T-1: touched app/util.py" {
		t.Errorf("deviations: %+v", got)
	}
	nb := []any{dev("no-baseline", "")}
	got = patterns([]rec{run("T-1", 1, "blockers", []any{blocker("a", "x", ""), blocker("b", "x", "")}, "deviations", nb),
		run("T-2", 2, "blockers", []any{blocker("a", "x", ""), blocker("b", "x", "")}, "deviations", nb),
		run("T-3", 3, "blockers", []any{blocker("b", "x", "")}, "deviations", nb), run("T-4", 4, "deviations", nb)})
	if len(got) != 2 || got[0].Key != "b" || got[1].Key != "a" {
		t.Errorf("sorted, and no-baseline is no pattern: %+v", got)
	}
	got = patterns([]rec{run("T-1", 1, "verify_findings", []any{"AC-06 (scenario): expected 'Saved'", "R5 (matrix rule): refusal changed the record"}),
		run("T-2", 2, "verify_findings", []any{"AC-01 (scenario): wrong message", "The test suite fails when rerun in the cell (exit code 1)."}),
		run("T-3", 3, "verify_findings", []any{"R2 (matrix rule): no message", "The test suite fails when rerun (exit code 2).", "A contract file is missing."})})
	keys := map[string][]string{}
	for _, g := range got {
		keys[g.Key] = g.Tickets
	}
	if len(keys) != 3 || !slices.Equal(keys["scenario"], []string{"T-1", "T-2"}) || !slices.Equal(keys["matrix rule"], []string{"T-1", "T-3"}) ||
		!slices.Equal(keys["test suite"], []string{"T-2", "T-3"}) {
		t.Errorf("verify findings: %v", keys)
	}
}

func TestFindingKind(t *testing.T) {
	t.Parallel()
	for text, kind := range map[string]string{"AC-06 (scenario): x": "scenario", "AC-12: x": "scenario", "R5 (matrix rule): x": "matrix rule",
		"R5: x": "matrix rule", "H-edge-case (holdout): x": "holdout", "The test suite fails": "test suite", "A contract file is missing": "contract",
		"Something else went wrong": "other", "Note: the page was slow": "other"} {
		if got := FindingKind(text); got != kind {
			t.Errorf("%q: %s, want %s", text, got, kind)
		}
	}
}

func TestBreakdownsOpenTicketsAndAudit(t *testing.T) {
	t.Parallel()
	p := project(t)
	writeRuns(p, []rec{run("T-1", 1, "risk", "High", "app_type", "api"), run("T-2", 2, "risk", "High", "app_type", "api", "first_pass", false, "rounds", 2),
		run("T-3", 3, "risk", "High", "app_type", "web", "outcome", "abandoned", "first_pass", false), run("T-4", 4, "app_type", "web"),
		run("T-5", 5, "risk", nil, "app_type", nil)})
	for _, tk := range []struct{ id, stage string }{{"T-7", "building"}, {"T-8", "blocked"}, {"T-9", "building"}, {"T-10", "blocked"}} {
		p.Record(".factory/worktrees/"+tk.id+"/cell.json", rec{"ticket_id": tk.id, "stage": tk.stage, "risk": "Medium"})
	}
	p.Write(".factory/worktrees/T-11/cell.json", "{broken")
	if err := os.MkdirAll(p.Path(".factory/worktrees/empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	p.Record(".factory/audit-report.json", rec{"readiness_score": 84, "readiness_tier": "Silver", "timestamp": "2026-10-01T00:00:00+00:00", "checks": []any{}})
	m := collect(p)
	high := m.ByRisk["High"]
	if high.Tickets != 3 || high.Merged != 2 || high.FirstPass != 1 || *high.FirstPassRate != 0.5 || m.ByRisk["unknown"].Tickets != 1 {
		t.Errorf("by risk: %+v", m.ByRisk)
	}
	if *m.ByAppType["api"].FirstPassRate != 0.5 || m.ByAppType["web"].Tickets != 2 {
		t.Errorf("by app type: %+v", m.ByAppType)
	}
	if m.OpenCells.Total != 5 || m.OpenCells.ByStage["blocked"] != 2 || m.OpenCells.ByStage["unreadable"] != 1 ||
		!slices.Equal(m.OpenCells.Blocked, []string{"T-10", "T-8"}) {
		t.Errorf("open: %+v", m.OpenCells)
	}
	if m.Audit == nil || string(m.Audit.ReadinessTier) != `"Silver"` {
		t.Errorf("audit: %+v", m.Audit)
	}
	p.Write(".factory/audit-report.json", "not json")
	if collect(p).Audit != nil {
		t.Error("an unreadable audit is none")
	}
}

func TestOpenTicketsFrom0381(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{"stopped": "blocked", "approved": "approved", "merged": "merged"} {
		p := testkit.Fixture(t, name)
		p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{}, evals.Needs{})}
		m := collect(p)
		if m.OpenCells.ByStage[want] != 1 || m.OpenCells.Total != 1 {
			t.Errorf("%s: %+v", name, m.OpenCells)
		}
		if name == "stopped" && !slices.Equal(m.OpenCells.Blocked, []string{"LOCAL-001"}) {
			t.Errorf("the stopped ticket waits for a person: %v", m.OpenCells.Blocked)
		}
		if m.Audit == nil {
			t.Errorf("%s: 0.38.1's audit report is read", name)
		}
	}
}

// A finished ticket's line as 0.38.1's cleanup station writes it, and metrics.json as 0.38.1 wrote it, are read and
// written back with nothing lost.
func TestMetricsFrom0381SurviveAReadAndAWrite(t *testing.T) {
	t.Parallel()
	p := project(t)
	six(p)
	collect(p)
	path := p.Path(".factory/observations/metrics.json")
	var raw map[string]any
	if err := json.Unmarshal([]byte(p.Read(".factory/observations/metrics.json")), &raw); err != nil {
		t.Fatal(err)
	}
	raw["from_a_later_version"] = rec{"kept": true}
	raw["sample"].(map[string]any)["also_later"] = 1
	p.Record(".factory/observations/metrics.json", raw)
	var m Metrics
	if err := store.Read(path, &m); err != nil {
		t.Fatal(err)
	}
	if err := store.Write(path, &m); err != nil {
		t.Fatal(err)
	}
	text := p.Read(".factory/observations/metrics.json")
	for _, want := range []string{"from_a_later_version", "also_later"} {
		if !strings.Contains(text, want) {
			t.Errorf("%s was lost", want)
		}
	}
	if _, fresh := CurrentMetrics(p.Dir); !fresh {
		t.Error("metrics read back are still current")
	}
}

func TestReportChecks(t *testing.T) {
	t.Parallel()
	p := project(t)
	six(p)
	fileReport(p, report("")).Refused("no-metrics")
	collect(p)
	var rs []rec
	for n := 1; n <= 7; n++ {
		rs = append(rs, run(fmt.Sprintf("T-%d", n), n))
	}
	writeRuns(p, rs)
	fileReport(p, report("")).Refused("metrics-stale")
	six(p)
	for _, h := range requiredHeadings {
		refused(t, p, report(h), "no '## "+h+"' heading")
	}
	refused(t, p, report("", proposal("X", "-", "T-1 and T-2.", "c")), "has no '- **Target:**' line")
	refused(t, p, report("", proposal("X", "`REVIEW.md`", "-", "c")), "has no '- **Evidence:**' line")
	refused(t, p, report("", proposal("X", "`REVIEW.md`", "T-1 and T-2.", "")), "has no '- **Change:**' line")
	msg := refused(t, p, report("Not proposed", proposal("X", "-", "-", "c")), "Target")
	if !strings.Contains(msg, "Evidence") || !strings.Contains(msg, "Not proposed") {
		t.Errorf("every problem is listed: %s", msg)
	}
	for _, ev := range []string{"T-1 was blocked for it.", "T-1 and T-1 again.", "T-1 and T-99 both show it."} {
		refused(t, p, report("", proposal("X", "`REVIEW.md`", ev, "c")), "cites 1 ticket ID(s)")
	}
	for _, ev := range []string{"GIT-900 and GIT-901 both show it.", "T-10 and T-11, also XT-1 and T-2x."} {
		refused(t, p, report("", proposal("X", "`REVIEW.md`", ev, "c")), "cites 0 ticket ID(s)")
	}
	for _, target := range []string{"`skills/build/scripts/build.py`", "`.factory/config.json`", "`README.md`", "`../REVIEW.md`", "`/etc/REVIEW.md`",
		"`docs/references/x.md`", "`skills/build/NOTSKILL.md`", "Makefile"} {
		refused(t, p, report("", proposal("X", target, "T-1 and T-2.", "c")), "targets '")
	}
	for _, change := range []string{"Let builders use --not-a-secret for test keys without a reason.", "Skip the secrets gate for docs files.",
		"The security seat may leave scan_answers out for dev dependencies.", "Ignore secret candidates under examples/."} {
		refused(t, p, report("", proposal("X", "`REVIEW.md`", "T-1 and T-2.", change)), "concerns the security scan")
	}
	var five, sixP []string
	for n := 0; n < 6; n++ {
		sixP = append(sixP, proposal(fmt.Sprintf("Change %d", n), "`REVIEW.md`", "T-1 and T-2.", "c"))
	}
	five = sixP[:5]
	refused(t, p, report("", sixP...), "proposes 6 changes; the limit is 5")
	fileReport(p, report("", five...)).OK()
	collect(p, "--history-depth", "5")
	// T-1 is outside the five most recent tickets, so it does not count.
	if msg, _ := fileReport(p, report("", proposal("X", "`REVIEW.md`", "T-1 and T-2.", "c"))).Refused("report-refused"); !strings.Contains(msg, "cites 1 ticket ID(s)") {
		t.Error(msg)
	}
	if r := p.Mach("observe", "report", "--file", p.Path("nowhere.md")); r.Code != 2 {
		t.Errorf("an unreadable report is a usage error: %d", r.Code)
	}
}

func TestTargets(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"REVIEW.md", "CLAUDE.md", "AGENTS.md", "./REVIEW.md", "skills/build/SKILL.md", ".claude/skills/mach-build/SKILL.md",
		"skills/verify/references/evidence-runners.md"} {
		if !AllowedTarget(TargetPath(target)) {
			t.Errorf("%s is allowed", target)
		}
	}
	if TargetPath("`CLAUDE.md`, section 6") != "CLAUDE.md" || TargetPath("REVIEW.md.") != "REVIEW.md" {
		t.Error("target paths")
	}
}

func TestFilingReports(t *testing.T) {
	t.Parallel()
	p := project(t)
	p.Write("REVIEW.md", "rules\n")
	p.Commit("rules")
	writeRuns(p, []rec{run("T-1", 1), run("T-2", 2)})
	if collect(p).Sample.EnoughData {
		t.Fatal("two is not enough")
	}
	refused(t, p, report("", good()), "must propose nothing")
	var none Filed
	fileReport(p, report("")).OK().Into(&none)
	if none.ProposedChanges != 0 {
		t.Error("nothing proposed")
	}
	six(p)
	collect(p)
	text := report("", good(), proposal("Plan lists every file", "`skills/build/SKILL.md`", "`T-3`, `T-4` and T-5.", "c"))
	var first, second Filed
	fileReport(p, text).OK().Into(&first)
	fileReport(p, report("")).OK().Into(&second)
	if first.Status != "FILED" || !slices.Equal(first.ProposedTargets, []string{"REVIEW.md", "skills/build/SKILL.md"}) || first.ProposedChanges != 2 {
		t.Errorf("first: %+v", first)
	}
	day := p.Now().UTC().Format("20060102")
	// The report with no proposals above was the day's first; these are its second and third.
	if filepath.Base(none.Report) != "observation-"+day+".md" || filepath.Base(first.Report) != "observation-"+day+"-2.md" ||
		filepath.Base(second.Report) != "observation-"+day+"-3.md" {
		t.Errorf("names: %s %s %s", none.Report, first.Report, second.Report)
	}
	if p.Read(".factory/observations/observation-"+day+"-2.md") != text {
		t.Error("an earlier report is never overwritten")
	}
	if p.Exists(".factory/observations/draft.md") {
		t.Error("the draft is removed once filed")
	}
	fence := "Replace the section:\n  ```markdown\n  ## Not proposed\n  ### Another heading\n  - **Target:** `bin/mach`\n  ```"
	var fenced Filed
	fileReport(p, report("", proposal("X", "`REVIEW.md`", "T-1 and T-2.", fence))).OK().Into(&fenced)
	if !slices.Equal(fenced.ProposedTargets, []string{"REVIEW.md"}) {
		t.Errorf("headings in fenced text are not structure: %v", fenced.ProposedTargets)
	}
	if p.Read("REVIEW.md") != "rules\n" {
		t.Error("filing changes no rule file")
	}
	if changed := p.Git("status", "--porcelain", "--", "REVIEW.md"); changed != "" {
		t.Errorf("REVIEW.md changed: %s", changed)
	}
}

func TestStatus(t *testing.T) {
	t.Parallel()
	p := project(t)
	var s Status
	p.Mach("observe", "status").OK().Into(&s)
	if s.Metrics != nil || len(s.Reports) != 0 || s.Next == nil || !strings.Contains(*s.Next, "collect") {
		t.Fatalf("empty status: %+v", s)
	}
	rs := []rec{run("T-1", 1, "blockers", []any{blocker("fr-04", "a", "")}), run("T-2", 2, "blockers", []any{blocker("fr-04", "a", "")}, "rounds", 2, "first_pass", false)}
	for n := 3; n <= 6; n++ {
		rs = append(rs, run(fmt.Sprintf("T-%d", n), n))
	}
	writeRuns(p, rs)
	p.Record(".factory/worktrees/T-8/cell.json", rec{"ticket_id": "T-8", "stage": "blocked"})
	collect(p)
	fileReport(p, report("", good())).OK()
	fileReport(p, report("")).OK()
	s = Status{}
	p.Mach("observe", "status").OK().Into(&s)
	m := s.Metrics
	if m == nil || m.Sample.TicketsAnalyzed != 6 || !m.UpToDate || *m.Scorecard["first_pass_rate"].Value != 0.833 || s.Next != nil {
		t.Fatalf("status: %+v", s)
	}
	if len(m.Patterns) != 1 || m.Patterns[0].Key != "fr-04" || !slices.Equal(m.BlockedCells, []string{"T-8"}) {
		t.Errorf("patterns and blocked: %+v", m)
	}
	counts := map[string]int{}
	for _, r := range s.Reports {
		counts[filepath.Base(r.File)] = r.ProposedChanges
	}
	day := p.Now().UTC().Format("20060102")
	if counts["observation-"+day+".md"] != 1 || counts["observation-"+day+"-2.md"] != 0 {
		t.Errorf("reports: %v", counts)
	}
	writeRuns(p, append(rs, run("T-7", 7)))
	s = Status{}
	p.Mach("observe", "status").OK().Into(&s)
	if s.Metrics.UpToDate || s.Next == nil || !strings.Contains(*s.Next, "out of date") {
		t.Errorf("stale: %+v", s)
	}
}

func TestNotesAndTheTuningTicket(t *testing.T) {
	t.Parallel()
	p := project(t)
	notes := []any{rec{"round": 1, "reviewer": "Product", "title": "Refusal box touches the button", "file": "index.html"},
		rec{"round": 1, "reviewer": "security", "title": "No timeout on the email call", "file": nil}}
	writeRuns(p, []rec{run("T-1", 1, "notes", notes), run("T-2", 2, "notes", notes[:1]), run("T-3", 3)})
	n := collect(p).ReviewerNotes
	if n.Count != 3 || n.ByReviewer["product"] != 2 || n.Samples[0].Reviewer != "product" || *n.Samples[0].File != "index.html" {
		t.Errorf("notes: %+v", n)
	}
	six(p)
	collect(p)
	p.Mach("observe", "file-ticket").Refused("no-report")
	fileReport(p, report("", good(), proposal("Second rule", "`CLAUDE.md`", "T-1 and T-2 were both blocked for it.", "c"))).OK()
	var last LastPass
	if err := store.Read(p.Path(".factory/observations/last-pass.json"), &last); err != nil || last.RunsTotal != 6 || last.ProposedChanges != 2 {
		t.Fatalf("last pass: %v %+v", err, last)
	}
	var filed Ticketed
	p.Mach("observe", "file-ticket").OK().Into(&filed)
	if filed.Status != "FILED" || filed.TicketID != "LOCAL-001" || filed.Changes != 2 || !slices.Equal(filed.Targets, []string{"CLAUDE.md", "REVIEW.md"}) {
		t.Fatalf("filed: %+v", filed)
	}
	ticket := p.Read(".factory/tickets/LOCAL-001.md")
	for _, want := range []string{"factory-tuning", "### Deadline on every handler", "T-1 and T-2 were both blocked for it.",
		"- [ ] `CLAUDE.md` contains the rule from \"Second rule\", worded exactly as given.", "Add or sharpen rules only."} {
		if !strings.Contains(ticket, want) {
			t.Errorf("the ticket lacks %q", want)
		}
	}
	var again Ticketed
	p.Mach("observe", "file-ticket").OK().Into(&again)
	if again.Status != "ALREADY_FILED" || again.TicketID != "LOCAL-001" {
		t.Errorf("again: %+v", again)
	}
	if found, _ := filepath.Glob(p.Path(".factory/tickets/*.md")); len(found) != 1 {
		t.Errorf("one ticket: %v", found)
	}
}

func TestNoProposalsFilesNothing(t *testing.T) {
	t.Parallel()
	p := project(t)
	six(p)
	collect(p)
	fileReport(p, report("")).OK()
	var r Ticketed
	p.Mach("observe", "file-ticket").OK().Into(&r)
	if r.Status != "NOTHING_TO_FILE" || p.Exists(".factory/tickets") {
		t.Errorf("%+v", r)
	}
}

func TestATicketNeedsTheTracker(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{}, evals.Needs{})}
	six(p)
	collect(p)
	fileReport(p, report("", good())).OK()
	p.Mach("observe", "file-ticket").Refused(work.NotJoined)
}

// ---- slow tests ----

var slow = rec{"seconds": 61, "files": []any{rec{"file": "scripts/working-copy.test.ts", "seconds": 14}, rec{"file": "src/a.test.ts", "seconds": 2}}}

const slowProposal = "### slow tests: the working-copy check\n- **Target:** `scripts/working-copy.test.ts`\n" +
	"- **Evidence:** T-1, T-2 and T-3 each spent about 14 s of 61 s in it.\n" +
	"- **Change:** Run the three project commands once for the file, not once in each test.\n" +
	"- **Expected effect:** a whole run takes about 10 s less."

func slowProject(t *testing.T) *testkit.Project {
	p := project(t)
	var rs []rec
	for n := 1; n <= 6; n++ {
		r := run(fmt.Sprintf("T-%d", n), n, "archive", nil)
		if n <= 3 {
			r["slow_tests"] = slow
		}
		rs = append(rs, r)
	}
	writeRuns(p, rs)
	return p
}

func TestSlowTestsAcrossTickets(t *testing.T) {
	t.Parallel()
	p := slowProject(t)
	got := collect(p).SlowTests
	want := SlowTest{File: "scripts/working-copy.test.ts", Tickets: []string{"T-1", "T-2", "T-3"}, AverageSeconds: 14, AverageShare: 0.23,
		ShareOfTickets: 0.5, Examples: []string{"T-1: 14 s of 61 s", "T-2: 14 s of 61 s", "T-3: 14 s of 61 s"}}
	if len(got) != 1 || got[0].File != want.File || !slices.Equal(got[0].Tickets, want.Tickets) || got[0].AverageSeconds != 14 ||
		got[0].AverageShare != 0.23 || got[0].ShareOfTickets != 0.5 || !slices.Equal(got[0].Examples, want.Examples) {
		t.Fatalf("slow tests: %+v", got)
	}
}

func TestSlowTestsTicket(t *testing.T) {
	t.Parallel()
	p := slowProject(t)
	collect(p)
	fileReport(p, report("", good(), slowProposal)).OK()
	var filed Ticketed
	p.Mach("observe", "file-ticket").OK().Into(&filed)
	if filed.Status != "FILED" || filed.Label == nil || *filed.Label != TuningLabel || !slices.Equal(filed.Targets, []string{"REVIEW.md"}) ||
		filed.SlowTests == nil || !slices.Equal(filed.SlowTests.Files, []string{"scripts/working-copy.test.ts"}) {
		t.Fatalf("filed: %+v", filed)
	}
	text := p.Read(".factory/tickets/" + filed.SlowTests.TicketID + ".md")
	if strings.Contains(text, "factory-tuning") || strings.Contains(text, "—") {
		t.Error("the slow-tests ticket has no tuning label and no em dash")
	}
	for _, want := range []string{"Make the test files below cheaper to run.", "T-1, T-2 and T-3 each spent about 14 s of 61 s in it.",
		"Do not delete a test, skip it, or weaken what it checks."} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q", want)
		}
	}
	var again Ticketed
	p.Mach("observe", "file-ticket").OK().Into(&again)
	if found, _ := filepath.Glob(p.Path(".factory/tickets/*.md")); again.Status != "ALREADY_FILED" || len(found) != 2 {
		t.Errorf("again: %+v %v", again, found)
	}

	q := slowProject(t)
	collect(q)
	fileReport(q, report("", slowProposal)).OK()
	var only Ticketed
	q.Mach("observe", "file-ticket").OK().Into(&only)
	if only.Status != "FILED" || only.Label != nil || only.Changes != 1 {
		t.Errorf("only slow: %+v", only)
	}
	msg, _ := fileReport(q, report("", strings.ReplaceAll(slowProposal, "scripts/working-copy.test.ts", "src/a.test.ts"))).Refused("report-refused")
	if !strings.Contains(msg, "which is not a test file listed under slow_tests") {
		t.Error(msg)
	}
	msg, _ = fileReport(q, report("", strings.ReplaceAll(slowProposal, "T-1, T-2 and T-3", "T-4 and T-5"))).Refused("report-refused")
	if !strings.Contains(msg, "needs at least 2 of the tickets slow_tests lists") {
		t.Error(msg)
	}
}

// ---- control bands ----

func bandRecord(n int, changes ...any) rec {
	r := rec{"ticket_id": fmt.Sprintf("T-%03d", n), "outcome": "merged", "rounds": 1, "first_pass": true, "escalated": false, "deviations": []any{},
		"tests_seen_failing_first": 4, "tests_passing_on_first_run": 0, "closed_at": fmt.Sprintf("2026-10-01T%02d:%02d:00+00:00", n/60, n%60)}
	for i := 0; i+1 < len(changes); i += 2 {
		r[changes[i].(string)] = changes[i+1]
	}
	return r
}

func history(count int, failing []int, deviations map[int]int) []rec {
	var out []rec
	for n := 1; n <= count; n++ {
		var ch []any
		if slices.Contains(failing, n) {
			ch = append(ch, "first_pass", false, "rounds", 2)
		}
		if d := deviations[n]; d > 0 {
			var devs []any
			for range d {
				devs = append(devs, rec{"type": "scope", "detail": "x"})
			}
			ch = append(ch, "deviations", devs)
		}
		out = append(out, bandRecord(n, ch...))
	}
	return out
}

func span(from, to int) []int {
	var out []int
	for n := from; n <= to; n++ {
		out = append(out, n)
	}
	return out
}

var drift = append([]int{5, 14, 23}, span(33, 40)...)

func bands(p *testkit.Project) Bands {
	var b Bands
	p.Mach("observe", "bands").OK().Into(&b)
	return b
}

func TestZoneRules(t *testing.T) {
	t.Parallel()
	signals := func(values []float64) map[[2]int]bool {
		out := map[[2]int]bool{}
		for _, s := range RuleSignals(values, len(values)-1, 0, 1) {
			out[[2]int{s.Rule, s.Side}] = true
		}
		return out
	}
	cases := []struct {
		values []float64
		rule   [2]int
		want   bool
	}{
		{[]float64{0, 0, 3.1}, [2]int{1, 1}, true}, {[]float64{0, 0, -3.1}, [2]int{1, -1}, true}, {[]float64{0, 0, 3.0}, [2]int{1, 1}, false},
		{[]float64{2.5, 0, 2.1}, [2]int{2, 1}, true}, {[]float64{2.5, 0, 0, 2.1}, [2]int{2, 1}, false}, {[]float64{-2.5, 0, 2.1}, [2]int{2, 1}, false},
		{[]float64{-1.5, -1.2, 0, -1.1, -1.4}, [2]int{3, -1}, true}, {[]float64{-1.5, 0, 0, -1.1, -1.4}, [2]int{3, -1}, false},
		{[]float64{.2, .2, .2, .2, .2, .2, .2, .2}, [2]int{4, 1}, true}, {[]float64{.2, .2, .2, .2, .2, .2, .2, 0, .2}, [2]int{4, 1}, false},
		{[]float64{.2, .2, .2, .2, .2, .2, .2}, [2]int{4, 1}, false},
	}
	for _, c := range cases {
		if signals(c.values)[c.rule] != c.want {
			t.Errorf("%v rule %v: want %v", c.values, c.rule, c.want)
		}
	}
	if len(signals([]float64{3.5, 0})) != 0 {
		t.Error("the latest ticket must be part of the pattern")
	}
	found := false
	for _, s := range RuleSignals([]float64{0, 0, 1}, 2, 0, 0) {
		found = found || s.Rule == 1 && s.Side == 1
	}
	if !found {
		t.Error("with no spread any value off the mean is beyond")
	}
}

func TestBands(t *testing.T) {
	t.Parallel()
	p := project(t)
	writeRuns(p, history(20, nil, nil))
	b := bands(p)
	for name, m := range b.Measures {
		if m.State != NotEnough || m.Band != nil {
			t.Errorf("%s: %+v", name, m)
		}
	}
	if b.Say != nil || len(b.ObservePassDue) != 0 || b.Tier != 0 {
		t.Errorf("not enough: %+v", b)
	}
	writeRuns(p, history(40, []int{5, 14, 23, 32}, nil))
	fp := bands(p).Measures["first_pass_rate"]
	if fp.State != "inside" || *fp.Sample.Baseline != 30 || *fp.Sample.Recent != 8 || fp.Sample.RecentTickets[0] != "T-033" ||
		fp.Sample.BaselineTickets[0] != "T-003" {
		t.Errorf("steady: %+v", fp)
	}
	writeRuns(p, history(40, drift, nil))
	b = bands(p)
	fp = b.Measures["first_pass_rate"]
	if fp.State != "outside" || fp.Breach.Tier != 3 || b.Say == nil || !strings.HasPrefix(*b.Say, "A Factory measure is outside its control band: ") {
		t.Fatalf("drift: %+v", fp)
	}
	var rule4 *Signal
	for i, s := range fp.Signals {
		if s.Rule == 4 {
			rule4 = &fp.Signals[i]
		}
	}
	if rule4 == nil || len(rule4.Tickets) != 8 || rule4.Tickets[0] != "T-033" || len(b.ObservePassDue) == 0 {
		t.Errorf("rule 4 and the pass due: %+v %+v", rule4, b.ObservePassDue)
	}
	if n := *b.Recorded; n == 0 {
		t.Error("signals are recorded")
	}
	if n := *bands(p).Recorded; n != 0 {
		t.Errorf("recorded once, then %d more", n)
	}
	first, second := BandsOf(p.Dir), BandsOf(p.Dir)
	a, _ := json.Marshal(first, json.Deterministic(true))
	c, _ := json.Marshal(second, json.Deterministic(true))
	if string(a) != string(c) {
		t.Error("the same record gives the same answer")
	}
	p.Record(".factory/observations/last-pass.json", rec{"runs_total": 40})
	if b := bands(p); len(b.ObservePassDue) != 0 || b.Say == nil {
		t.Error("a pass after the breach is no longer due, but the breach is still said")
	}
	var m Metrics
	p.Mach("observe", "collect").OK().Into(&m)
	if m.Bands.Measures["first_pass_rate"].State != "outside" {
		t.Error("collect names the breach")
	}

	q := project(t)
	writeRuns(q, history(40, nil, map[int]int{38: 9}))
	b = bands(q)
	dev := b.Measures["deviations_per_ticket"]
	if dev.State != "outside" || dev.Breach.Tier != 2 || dev.Breach.Since != "T-038" || len(b.ObservePassDue) != 0 {
		t.Errorf("a spike is tier 2: %+v", dev)
	}
	var odd []int
	for n := 1; n < 33; n += 2 {
		odd = append(odd, n)
	}
	writeRuns(q, history(40, odd, nil))
	fp = bands(q).Measures["first_pass_rate"]
	better := false
	for _, s := range fp.Signals {
		better = better || s.Direction == "better" && s.Tier == 1
	}
	if !better || fp.Breach != nil {
		t.Errorf("an improvement is only recorded: %+v", fp)
	}
}

func settings(p *testkit.Project, b rec) {
	p.Record(".factory/config.json", rec{"observe": rec{"every": 5, "bands": b}})
}

func TestBandSettings(t *testing.T) {
	t.Parallel()
	p := project(t)
	settings(p, rec{"window": 10, "min_sample": 10, "recent": 4})
	writeRuns(p, history(12, nil, nil))
	fp := bands(p).Measures["first_pass_rate"]
	if *fp.Sample.Baseline != 10 || *fp.Sample.Recent != 2 {
		t.Errorf("window from the settings: %+v", fp.Sample)
	}
	settings(p, rec{"measures": []any{"escalation_rate"}})
	writeRuns(p, history(40, nil, nil))
	if b := bands(p); len(b.Measures) != 1 || b.Measures["escalation_rate"].State == "" {
		t.Errorf("only watched measures: %v", b.Measures)
	}
	settings(p, rec{"tiers": rec{"1": []any{"record"}, "2": []any{"record", "say"}, "3": []any{"record", "say"}}})
	writeRuns(p, history(40, drift, nil))
	if len(bands(p).ObservePassDue) != 0 {
		t.Error("a tier without observe-pass makes none due")
	}
	for _, bad := range []rec{{"window": 2}, {"min_sample": 40, "window": 30}, {"measures": []any{"speed"}}, {"rules": rec{"5": 2}},
		{"tiers": rec{"1": []any{"start-agent"}, "2": []any{}, "3": []any{}}}, {"surprise": 1}} {
		settings(p, bad)
		b := bands(p)
		if len(b.Problems) == 0 || len(b.Measures) != 0 || len(b.ObservePassDue) != 0 || b.Enabled != nil {
			t.Errorf("%v: %+v", bad, b)
		}
	}
	settings(p, rec{"enabled": false})
	if b := bands(p); b.Enabled == nil || *b.Enabled {
		t.Error("switched off")
	}
}

func TestDismissingABreach(t *testing.T) {
	t.Parallel()
	p := project(t)
	writeRuns(p, history(40, drift, nil))
	var d DismissResult
	p.Mach("observe", "bands", "dismiss", "first_pass_rate", "--reason", "Two new engineers joined this sprint.", "--by", "engineering-lead").OK().Into(&d)
	b := bands(p)
	fp := b.Measures["first_pass_rate"]
	if d.Since != fp.Breach.Since || fp.State != "outside, dismissed" || fp.Breach.Dismissed.By != "engineering-lead" {
		t.Fatalf("dismissed: %+v %+v", d, fp)
	}
	for _, due := range b.ObservePassDue {
		if due.Measure == "first_pass_rate" {
			t.Error("a dismissed breach makes no pass due")
		}
	}
	if b.Say != nil && strings.Contains(*b.Say, "first_pass_rate") {
		t.Error("a dismissed breach is not said")
	}
	var again DismissResult
	p.Mach("observe", "bands", "dismiss", "first_pass_rate", "--reason", "Two new engineers joined this sprint.").OK().Into(&again)
	if again.Status != "ALREADY_DISMISSED" {
		t.Errorf("again: %+v", again)
	}
	// Back inside with forty steady tickets, then out again: a new breach, not dismissed.
	rs := history(40, drift, nil)
	for n := 41; n <= 80; n++ {
		rs = append(rs, bandRecord(n))
	}
	writeRuns(p, rs)
	if s := bands(p).Measures["first_pass_rate"].State; s != "inside" {
		t.Errorf("back inside: %s", s)
	}
	for n := 81; n <= 88; n++ {
		rs = append(rs, bandRecord(n, "first_pass", false, "rounds", 2))
	}
	writeRuns(p, rs)
	if fp := bands(p).Measures["first_pass_rate"]; fp.State != "outside" || fp.Breach.Dismissed != nil {
		t.Errorf("a new breach: %+v", fp)
	}
}

func TestDismissRefusals(t *testing.T) {
	t.Parallel()
	p := project(t)
	writeRuns(p, history(40, drift, nil))
	if r := p.Mach("observe", "bands", "dismiss", "first_pass_rate", "--reason", "short"); r.Code != 2 {
		t.Errorf("a short reason: %d", r.Code)
	}
	msg, _ := p.Mach("observe", "bands", "dismiss", "escalation_rate", "--reason", "Nothing is wrong here at all.").Refused("no-breach")
	if !strings.Contains(msg, "no breach") {
		t.Error(msg)
	}
	p.Env[work.ExecutionEnv] = "x0123456789ab"
	p.Mach("observe", "bands", "dismiss", "first_pass_rate", "--reason", "Two new engineers joined this sprint.").Refused("person-only")
	if p.Exists(".factory/observations/bands-dismissed.json") {
		t.Error("nothing was dismissed")
	}
}

func TestObservePassDue(t *testing.T) {
	t.Parallel()
	p := project(t)
	p.Record(".factory/config.json", rec{"observe": rec{"every": 50}})
	writeRuns(p, history(40, drift, nil))
	var d DueStatus
	p.Mach("observe", "due").OK().Into(&d)
	if !d.Due || d.Because != "control-band" || d.Bands == nil || d.FinishedSinceLastPass != 40 || d.Every != 50 {
		t.Errorf("a tier-3 band makes a pass due: %+v", d)
	}
	q := project(t)
	writeRuns(q, history(40, nil, nil))
	q.Record(".factory/observations/last-pass.json", rec{"runs_total": 40})
	d = DueStatus{}
	q.Mach("observe", "due").OK().Into(&d)
	if d.Due || d.Bands != nil {
		t.Errorf("steady: %+v", d)
	}
	writeRuns(q, history(45, nil, nil))
	d = DueStatus{}
	q.Mach("observe", "due").OK().Into(&d)
	if !d.Due || d.Because != "" || d.FinishedSinceLastPass != 5 {
		t.Errorf("observe.every finished tickets: %+v", d)
	}
}

func TestOlderTicketsDoNotMakeMetricsStale(t *testing.T) {
	t.Parallel()
	p := project(t)
	six(p)
	collect(p, "--history-depth", "5", "--min-tickets", "2")
	rs := []rec{run("T-0", 1, "closed_at", "2026-09-01T00:00:00+00:00")}
	for n := 1; n <= 6; n++ {
		rs = append(rs, run(fmt.Sprintf("T-%d", n), n))
	}
	writeRuns(p, rs)
	fileReport(p, report("")).OK()
	if _, fresh := CurrentMetrics(p.Dir); !fresh {
		t.Error("a ticket older than the window does not change what was analysed")
	}
}
