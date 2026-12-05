package evals

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
)

type rec = map[string]any

const specName = "SLICE-001-invite-teammate.md"
const spec = "# SLICE-001: Invite a teammate\n\nFR-01: An admin invites a teammate by email.\n"

// suite is a project whose ticket LOCAL-001 was built on a branch from base, merged with a merge commit after main moved
// on, and finished; LOCAL-002 was abandoned. calls records what the stand-in executor was asked.
type suite struct {
	*testkit.Project
	base, specCommit, merge string
	calls                   []Execution
	cost                    *float64
	verdict                 string
	seedProblem             string
}

func (s *suite) needs() Needs {
	return Needs{
		Line: func(_ context.Context, folder string) (Line, error) {
			files := map[string]string{}
			_ = filepath.WalkDir(filepath.Join(folder, ".claude"), func(p string, d os.DirEntry, err error) error {
				if err == nil && d.Type().IsRegular() {
					data, _ := os.ReadFile(p)
					files["skill:"+filepath.Base(filepath.Dir(p))] = sha(data)
				}
				return nil
			})
			all, _ := canonical(files)
			return Line{Digest: sha(all), Count: len(files), Files: files}, nil
		},
		DefaultTools:  func() []string { return []string{"Read", "Edit", "Bash(mach *)"} },
		ExecutionRisk: func(tools []string) []string { return []string{"There is no operating-system sandbox."} },
		MissingFlags:  func(context.Context, string, string) ([]string, string) { return nil, "" },
		Seed: func(_ context.Context, clone string, c *Case, caseDir string) (string, string) {
			if s.seedProblem != "" {
				return "LOCAL-001", s.seedProblem
			}
			cell := rec{"ticket_id": "LOCAL-001", "stage": "spec-ready", "slice_id": val(c.Source.SliceID)}
			data, _ := json.Marshal(cell)
			_ = store.WriteFile(store.In(clone).Ticket("LOCAL-001", "cell.json"), data, 0o644)
			if c.Holdout != nil {
				h, _ := os.ReadFile(filepath.Join(caseDir, *c.Holdout))
				_ = store.WriteFile(filepath.Join(clone, ".factory", "holdouts", "LOCAL-001", "escaped-defect.md"), h, 0o644)
			}
			return "LOCAL-001", ""
		},
		Execute: func(_ context.Context, e Execution) (Executed, error) {
			s.calls = append(s.calls, e)
			dir := store.In(e.Clone).Ticket(e.Ticket)
			_ = os.WriteFile(filepath.Join(dir, "plan.md"), []byte("# Plan\n"), 0o644)
			stage := "built"
			if s.verdict == "PASS" {
				stage = "verified"
			}
			b, _ := json.Marshal(rec{"ticket_id": e.Ticket, "stage": stage})
			_ = os.WriteFile(filepath.Join(dir, "cell.json"), b, 0o644)
			b, _ = json.Marshal(rec{"status": "BUILT", "review_loop": 0, "deviations": []any{}})
			_ = os.WriteFile(filepath.Join(dir, "build-report.json"), b, 0o644)
			b, _ = json.Marshal(rec{"status": s.verdict})
			_ = store.WriteFile(filepath.Join(dir, "evidence", "summary.json"), b, 0o644)
			return Executed{ExecutionID: "x" + strings.Repeat("1", 12), SessionID: "s", CostUSD: s.cost, Seconds: ptr(30),
				Provenance: []byte(`{"schema": 1}`)}, nil
		},
	}
}

func newSuite(t *testing.T) *suite {
	t.Helper()
	p := testkit.New(t)
	s := &suite{Project: p, cost: ptr(0.75), verdict: "PASS"}
	p.Root = &cli.Command{Name: "mach", Sub: []*cli.Command{Command(Needs{})}}
	p.Write(".gitignore", ".factory/\n")
	p.Write("CLAUDE.md", "# Rules\n")
	p.Write("REVIEW.md", "# Review\n")
	p.Write(".claude/skills/mach-build/SKILL.md", "build\n")
	s.base = p.Commit("start")
	p.Git("checkout", "-q", "-b", "feature/LOCAL-001")
	p.Write("specs/slices/"+specName, spec)
	s.specCommit = p.Commit("spec")
	p.Write("app/invite.py", "def invite(email):\n    return 'sent'\n")
	p.Commit("build")
	p.Git("checkout", "-q", "main")
	p.Write("docs/notes.md", "main moved on\n")
	p.Commit("main moved")
	p.Git("merge", "-q", "--no-ff", "-m", "merge LOCAL-001", "feature/LOCAL-001")
	s.merge = strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	p.Git("branch", "-q", "-D", "feature/LOCAL-001")
	p.Record(".factory/config.json", rec{"tickets": rec{"provider": "local"}, "models": rec{"planning": "fable", "build": "sonnet"},
		"merge": rec{"mode": "auto"}, "records": rec{"publish_command": []any{"true"}}})
	s.archive("LOCAL-001", map[string][]byte{
		"cell.json": mustJSON(rec{"ticket_id": "LOCAL-001", "slice_id": "SLICE-001", "spec_path": "specs/slices/" + specName, "spec_commit": s.specCommit,
			"risk": "Medium", "app_type": "library", "stage": "merged", "title": "Invite teammates"}),
		"spec.md": []byte(spec), "intent.md": []byte("# Intent\n"),
		"spec.json":             mustJSON(rec{"slice_id": "SLICE-001", "owner": "ann@example.com"}),
		"build.json":            mustJSON(rec{"tasks": []any{rec{"id": "T01", "tests_first_run": rec{"failed": []any{"tests.test_invite.T.test_invite"}, "passed": []any{}}}}}),
		"build-report.json":     mustJSON(rec{"test_files": []any{"tests/test_invite.py"}, "review_loop": 0, "deviations": []any{}}),
		"evidence/summary.json": mustJSON(rec{"status": "PASS"}),
		"evidence/capture.png":  []byte("\x89PNG not really"),
	})
	s.runs(rec{"record_version": 2, "ticket_id": "LOCAL-001", "outcome": "merged", "rounds": 1, "first_pass": true, "verify_failures": 0, "review_rejections": 0,
		"deviations": []any{rec{"type": "scope", "task": "T02", "detail": "touched README for ann@example.com"}}, "title": "Invite a teammate (ask ann@example.com)",
		"integration": rec{"merge_commit": s.merge}, "archive": ".factory/archive/LOCAL-001.tar.gz", "closed_at": "2026-11-01T10:00:00+00:00"},
		rec{"record_version": 2, "ticket_id": "LOCAL-002", "outcome": "abandoned", "archive": ".factory/archive/LOCAL-002.tar.gz"})
	p.Root = &cli.Command{Name: "mach", Sub: []*cli.Command{Command(s.needs())}}
	return s
}

func mustJSON(v any) []byte {
	data, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		panic(err)
	}
	return data
}

func (s *suite) archive(ticket string, members map[string][]byte) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	names := make([]string, 0, len(members))
	for n := range members {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		_ = tw.WriteHeader(&tar.Header{Name: ticket + "/" + n, Mode: 0o644, Size: int64(len(members[n])), Typeflag: tar.TypeReg})
		_, _ = tw.Write(members[n])
	}
	_ = tw.Close()
	_ = zw.Close()
	s.Write(".factory/archive/"+ticket+".tar.gz", buf.String())
}

func (s *suite) runs(records ...rec) {
	var lines []string
	for _, r := range records {
		lines = append(lines, string(mustJSON(r)))
	}
	s.Write(".factory/archive/runs.jsonl", strings.Join(lines, "\n")+"\n")
}

func (s *suite) eval(args ...string) *testkit.Ran {
	return s.Mach(append([]string{"eval"}, args...)...)
}

func (s *suite) readCase(id string) Case {
	var c Case
	if err := store.Read(s.Path(".factory/evals/cases", id, "case.json"), &c); err != nil {
		s.T.Fatal(err)
	}
	return c
}

func (s *suite) refusedWith(want string, args ...string) {
	s.T.Helper()
	msg, _ := s.eval(args...).Refused("eval-refused")
	if !strings.Contains(msg, want) {
		s.T.Errorf("%v: %q does not say %q", args, msg, want)
	}
}

func TestCollectMakesARedactedCaseFromAMergedTicketOnly(t *testing.T) {
	t.Parallel()
	s := newSuite(t)
	var got Collected
	s.eval("collect").OK().Into(&got)
	if len(got.Collected) != 1 || got.Collected[0].CaseID != "LOCAL-001" || got.NotCollected[0].TicketID != "LOCAL-002" {
		t.Fatalf("collected: %+v", got)
	}
	entries, _ := os.ReadDir(s.Path(".factory/evals/cases/LOCAL-001"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "case.json,intent.md,spec.json,spec.md" {
		t.Errorf("never evidence media: %v", names)
	}
	c := s.readCase("LOCAL-001")
	if val(c.BaseCommit) != s.base {
		t.Errorf("base %s, want where the branch left main %s", val(c.BaseCommit), s.base)
	}
	r := c.Recorded
	if val(r.Verdict) != "PASS" || *r.Rounds != 1 || strings.Join(*r.Tests.Files, ",") != "tests/test_invite.py" ||
		strings.Join(*r.Tests.Names, ",") != "tests.test_invite.T.test_invite" || len(*r.Deviations) != 1 || (*r.Deviations)[0].Type != "scope" {
		t.Errorf("recorded: %+v", r)
	}
	text := s.Read(".factory/evals/cases/LOCAL-001/case.json") + s.Read(".factory/evals/cases/LOCAL-001/spec.json")
	if strings.Contains(text, "ann@example.com") || !c.Redaction.ChangedSomething || c.MustPass || val(c.Spec.Name) != specName {
		t.Errorf("redaction: %+v", c)
	}
	got = Collected{}
	s.eval("collect").OK().Into(&got)
	if len(got.AlreadyCases) != 1 || got.AlreadyCases[0].CaseID != "LOCAL-001" {
		t.Errorf("again: %+v", got)
	}
}

func TestAnArchiveNotKeptAndASquashedTicket(t *testing.T) {
	t.Parallel()
	s := newSuite(t)
	s.runs(rec{"ticket_id": "LOCAL-001", "outcome": "merged", "archive": nil, "spec_commit": s.specCommit})
	var got Collected
	s.eval("collect").OK().Into(&got)
	if len(got.Collected) != 0 || !strings.Contains(got.NotCollected[0].Why, "archive was not kept after cleanup (cleanup.archive)") {
		t.Errorf("not kept: %+v", got)
	}
	s.runs(rec{"ticket_id": "LOCAL-001", "outcome": "merged", "integration": rec{"merge_commit": nil}, "archive": ".factory/archive/LOCAL-001.tar.gz"})
	s.eval("collect").OK()
	c := s.readCase("LOCAL-001")
	if val(c.BaseCommit) != s.base || val(c.BaseCommitFrom) != "the parent of the commit that added the spec" {
		t.Errorf("squashed: %+v", c)
	}
}

func TestAnEscapedDefectAndACaseByHand(t *testing.T) {
	t.Parallel()
	s := newSuite(t)
	s.refusedWith("own words", "add", "--from-ticket", "LOCAL-001", "--reason", "bad")
	s.refusedWith("abandoned", "add", "--from-ticket", "LOCAL-002", "--reason", "a defect that escaped review")
	var added Added
	s.eval("add", "--from-ticket", "LOCAL-001", "--reason", "Inviting the same address twice sends two emails (mail bob@example.com)", "--must-pass").OK().Into(&added)
	if added.Kind != "escaped-defect" || !added.MustPass {
		t.Errorf("added: %+v", added)
	}
	holdout := s.Read(".factory/evals/cases/LOCAL-001/holdout.md")
	if !strings.Contains(holdout, "sends two emails") || strings.Contains(holdout, "bob@example.com") {
		t.Error(holdout)
	}
	var marked Added
	s.eval("add", "--case", "LOCAL-001", "--no-must-pass").OK().Into(&marked)
	if marked.MustPass || s.readCase("LOCAL-001").MustPass {
		t.Error("no longer must pass")
	}
	var got Collected
	s.eval("collect").OK().Into(&got)
	if len(got.AlreadyCases) != 1 {
		t.Error("still one case for the ticket")
	}
	file := filepath.Join(filepath.Dir(s.Dir), specName)
	if err := os.WriteFile(file, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	s.refusedWith("not a commit", "add", "--spec", file, "--base", "nope", "--reason", "kept for the invite flow")
	var hand Added
	s.eval("add", "--spec", file, "--base", s.base, "--reason", "kept for the invite flow").OK().Into(&hand)
	if hand.CaseID != "hand-slice-001" || s.readCase("hand-slice-001").Recorded.Verdict != nil {
		t.Errorf("by hand: %+v", hand)
	}
}

func TestEvalWorkIsAPersons(t *testing.T) {
	t.Parallel()
	s := newSuite(t)
	s.Env[work.ExecutionEnv] = "x000000000001"
	for _, args := range [][]string{{"collect"}, {"add", "--case", "LOCAL-001", "--must-pass"}, {"run", "--plan", "--budget", "5"},
		{"run", "--confirm", "abc", "--accept-execution-risk"}} {
		s.eval(args...).Refused("person-only")
	}
	if len(s.calls) != 0 {
		t.Error("nothing ran")
	}
}

func TestStatusSaysWhatChangedSinceTheLastRun(t *testing.T) {
	t.Parallel()
	s := newSuite(t)
	s.eval("collect").OK()
	var first StatusAnswer
	s.eval("status").OK().Into(&first)
	if first.Cases.Total != 1 || first.LastRun != nil || first.Evaluated || !first.StartsNothing {
		t.Fatalf("first: %+v", first)
	}
	var plan Planning
	s.eval("run", "--plan", "--budget", "10").OK().Into(&plan)
	s.eval("run", "--confirm", plan.ConfirmWith, "--accept-execution-risk").OK()
	var after StatusAnswer
	s.eval("status").OK().Into(&after)
	if !after.Evaluated || after.ChangedSinceLastRun.Any {
		t.Errorf("after: %+v", after)
	}
	s.Write("REVIEW.md", "# Review\n\n- A new rule.\n")
	s.Record(".factory/config.json", rec{"models": rec{"planning": "fable", "build": "opus"}})
	var changed StatusAnswer
	s.eval("status").OK().Into(&changed)
	c := changed.ChangedSinceLastRun
	if changed.Evaluated || strings.Join(c.Rules, ",") != "REVIEW.md" || strings.Join(c.Models, ",") != "build" || len(c.Skills) != 0 {
		t.Errorf("changed: %+v", c)
	}
}

func TestThePlanSpendsNothingAndTheYesIsGuarded(t *testing.T) {
	t.Parallel()
	s := newSuite(t)
	s.eval("collect").OK()
	s.refusedWith("starts with its plan", "run", "--budget", "5")
	s.refusedWith("explicit budget", "run", "--plan")
	s.refusedWith("less than 1 per case", "run", "--plan", "--budget", "0.5")
	before := s.Git("status", "--porcelain")
	var plan Planning
	s.eval("run", "--plan", "--budget", "7").OK().Into(&plan)
	if !plan.SpendsNothing || plan.WillRun[0].CaseID != "LOCAL-001" || plan.PerCaseUSD != 7 || plan.CeilingUSD != 7 ||
		!strings.Contains(plan.Boundary.MachineAuthorization, "never used") || len(plan.ExecutionRisk) == 0 {
		t.Errorf("plan: %+v", plan)
	}
	if len(s.calls) != 0 || s.Git("status", "--porcelain") != before {
		t.Error("the plan changes nothing")
	}
	s.refusedWith("--accept-execution-risk", "run", "--confirm", plan.ConfirmWith)
	s.refusedWith("not the code", "run", "--confirm", "000000", "--accept-execution-risk")
	s.Write("CLAUDE.md", "# Rules\n\nChanged after the plan.\n")
	s.refusedWith("configuration changed", "run", "--confirm", plan.ConfirmWith, "--accept-execution-risk")
	s.refusedWith("No planned run", "run", "--confirm", plan.ConfirmWith, "--accept-execution-risk")
	if len(s.calls) != 0 {
		t.Error("nothing ran")
	}
	path := s.Path(".factory/evals/cases/LOCAL-001/case.json")
	c := s.readCase("LOCAL-001")
	c.BaseCommit = nil
	if err := store.Write(path, &c); err != nil {
		t.Fatal(err)
	}
	s.refusedWith("No case can run", "run", "--plan", "--budget", "5")
}

func (s *suite) confirmed(budget string, extra ...string) RunAnswer {
	s.T.Helper()
	var plan Planning
	s.eval("run", "--plan", "--budget", budget).OK().Into(&plan)
	var done RunAnswer
	s.eval(append([]string{"run", "--confirm", plan.ConfirmWith, "--accept-execution-risk"}, extra...)...).OK().Into(&done)
	return done
}

// withClaude puts a stand-in claude on PATH: the run looks for it, and the stand-in executor never starts it.
func withClaude(s *suite) { s.Program("claude", "exit 0") }

func TestARunIsConfinedToAThrowawayClone(t *testing.T) {
	s := newSuite(t)
	withClaude(s)
	s.eval("collect").OK()
	s.Write("REVIEW.md", "# Review\n\nThe rule under test.\n")
	head := s.Git("rev-parse", "HEAD")
	refs := s.Git("for-each-ref")
	done := s.confirmed("4", "--keep")
	if done.Passed != 1 || done.Of != 1 || len(s.calls) != 1 || len(done.Kept) != 1 {
		t.Fatalf("done: %+v", done)
	}
	holder := done.Kept[0]
	clone := s.calls[0].Clone
	defer os.RemoveAll(holder)
	if inside(clone, s.Dir) || !strings.HasPrefix(filepath.Base(holder), clonePrefix) || s.calls[0].LimitUSD != 4 || s.calls[0].Until != "review" {
		t.Errorf("clone %s, call %+v", clone, s.calls[0])
	}
	if out := strings.TrimSpace(s.GitIn(clone, "remote")); out != "" {
		t.Errorf("the clone has a remote: %s", out)
	}
	if s.GitIn(clone, "config", "protocol.allow") != "never\n" && strings.TrimSpace(s.GitIn(clone, "config", "protocol.allow")) != "never" {
		t.Error("transports are off in the clone")
	}
	if review, _ := os.ReadFile(filepath.Join(clone, "REVIEW.md")); string(review) != "# Review\n\nThe rule under test.\n" {
		t.Errorf("the configuration under test is laid over the base: %q", review)
	}
	if parent := strings.TrimSpace(s.GitIn(clone, "rev-parse", "HEAD~1")); parent != s.base {
		t.Errorf("one commit over the base: %s", parent)
	}
	if _, err := os.Stat(filepath.Join(clone, "docs/notes.md")); err == nil {
		t.Error("main as it was when the work started")
	}
	var settings struct {
		Tickets struct {
			Provider string `json:"provider"`
		} `json:"tickets"`
		Merge struct {
			Mode string `json:"mode"`
		} `json:"merge"`
		Factory struct {
			Supervisor bool `json:"supervisor"`
		} `json:"factory"`
		Records map[string]any `json:"records"`
	}
	if err := store.Read(filepath.Join(clone, ".factory/config.json"), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.Tickets.Provider != "local" || settings.Merge.Mode != "manual" || settings.Factory.Supervisor || settings.Records["publish_command"] != nil {
		t.Errorf("safety settings: %+v", settings)
	}
	if s.Git("rev-parse", "HEAD") != head || s.Git("for-each-ref") != refs {
		t.Error("the project's own folder is untouched")
	}
	var shown RunFile
	s.eval("show", done.RunID).OK().Into(&shown)
	c := shown.Cases[0]
	if !*c.Planned || !*c.Built || val(c.Verdict) != "PASS" || *c.Rounds != 1 || *c.CostUSD != 0.75 || string(shown.Provenance) == "null" {
		t.Errorf("recorded: %+v %s", c, shown.Provenance)
	}
	done = s.confirmed("4")
	if _, err := os.Stat(filepath.Dir(s.calls[1].Clone)); err == nil {
		t.Error("the clone is gone without --keep")
	}
}

func TestAnEscapedDefectReachesTheReplayAsAHoldout(t *testing.T) {
	s := newSuite(t)
	withClaude(s)
	s.eval("add", "--from-ticket", "LOCAL-001", "--reason", "Inviting the same address twice sends two emails", "--must-pass").OK()
	done := s.confirmed("10", "--keep")
	defer os.RemoveAll(done.Kept[0])
	h, err := os.ReadFile(filepath.Join(done.Kept[0], "project/.factory/holdouts/LOCAL-001/escaped-defect.md"))
	if err != nil || !strings.Contains(string(h), "sends two emails") {
		t.Errorf("holdout: %v %s", err, h)
	}
}

func TestASpecTheGateRefusesIsAnOutcome(t *testing.T) {
	s := newSuite(t)
	withClaude(s)
	s.seedProblem = "the intent station's gate refused the case's spec today: not a slice spec"
	s.eval("collect").OK()
	done := s.confirmed("10")
	if done.Cases[0].Outcome != "not run" || !strings.Contains(*done.Cases[0].NotRun, "refused the case's spec") || len(s.calls) != 0 {
		t.Errorf("%+v", done)
	}
}

func TestTheBudgetAndUnrecordedCosts(t *testing.T) {
	s := newSuite(t)
	withClaude(s)
	file := filepath.Join(filepath.Dir(s.Dir), specName)
	_ = os.WriteFile(file, []byte(spec), 0o644)
	s.eval("collect").OK()
	s.eval("add", "--spec", file, "--base", s.base, "--reason", "kept for the invite flow").OK()
	s.cost = ptr(1.5)
	done := s.confirmed("2")
	if done.Cases[0].Outcome != "passed" || done.Cases[1].Outcome != "not run" || *done.Cases[1].NotRun != "the run's budget was spent" ||
		val(done.StoppedEarly) != "budget spent" || *done.SpentUSDRecorded != 1.5 || len(s.calls) != 1 {
		t.Errorf("budget: %+v", done)
	}
}

func TestAnUnrecordedCostIsNeverZero(t *testing.T) {
	s := newSuite(t)
	withClaude(s)
	s.cost = nil
	s.eval("collect").OK()
	done := s.confirmed("10")
	if done.SpentUSDRecorded != nil || done.Cases[0].CostUSD != nil {
		t.Errorf("%+v", done)
	}
}

func TestOneRunAtATime(t *testing.T) {
	s := newSuite(t)
	withClaude(s)
	s.eval("collect").OK()
	s.Write(".factory/evals/runs/.running", "1")
	var plan Planning
	s.eval("run", "--plan", "--budget", "10").OK().Into(&plan)
	s.refusedWith("One at a time", "run", "--confirm", plan.ConfirmWith, "--accept-execution-risk")
}

func TestARunNeedsTheFactory(t *testing.T) {
	t.Parallel()
	s := newSuite(t)
	s.Root = &cli.Command{Name: "mach", Sub: []*cli.Command{Command(Needs{})}}
	s.eval("collect").OK()
	s.eval("status").Refused(work.NotJoined)
}

func (s *suite) runFile(id string, cases []rec, source rec, digest string) {
	if source == nil {
		source = rec{"kind": "checkout"}
	}
	s.Record(".factory/evals/runs/"+id+"/run.json", rec{"schema": 1, "run_id": id, "started_at": "2026-11-20T10:00:00Z", "ended_at": "2026-11-20T11:00:00Z",
		"configuration": rec{"digest": digest, "source": source, "rules": rec{}, "line": rec{"files": rec{}}, "models": rec{}}, "cases": cases})
}

func TestCompareIsDeterministicAndAMissingValueIsNeverAPass(t *testing.T) {
	t.Parallel()
	s := newSuite(t)
	a, b := "eval-20261120T100000Z-aaaa", "eval-20261120T110000Z-bbbb"
	s.runFile(a, []rec{{"case_id": "C1", "verdict": "PASS", "cost_usd": 1.0, "seconds": 60, "execution_id": "x1"},
		{"case_id": "C2", "verdict": "PASS", "cost_usd": 2.0, "seconds": 90, "execution_id": "x2"}, {"case_id": "C3", "planned": true, "built": false}}, nil, "d1")
	s.runFile(b, []rec{{"case_id": "C1", "verdict": "FAIL_WITH_EVIDENCE", "must_pass": true, "cost_usd": 1.5, "seconds": 70, "execution_id": "x3"},
		{"case_id": "C2", "execution_id": "x4"}, {"case_id": "C3", "verdict": "PASS", "cost_usd": 0.5, "seconds": 30, "execution_id": "x5"}}, nil, "d2")
	var first, second, shown Comparison
	s.eval("compare", a, b).OK().Into(&first)
	s.eval("compare", a, b).OK().Into(&second)
	x, _ := json.Marshal(first, json.Deterministic(true))
	y, _ := json.Marshal(second, json.Deterministic(true))
	if string(x) != string(y) {
		t.Error("deterministic")
	}
	if first.BeforeTotals.Passed != 2 || first.AfterTotals.Passed != 1 || first.AfterTotals.CasesWithoutCost != 1 ||
		strings.Join(first.NoLongerPassing, ",") != "C1,C2" || strings.Join(first.NowPassing, ",") != "C3" ||
		strings.Join(first.MustPassNotPassing, ",") != "C1" || first.Configurations.Same {
		t.Errorf("compare: %+v", first)
	}
	for _, c := range first.ChangedOutcome {
		if c.CaseID == "C2" && c.After != "not recorded" {
			t.Errorf("C2: %+v", c)
		}
	}
	s.eval("show", "compare-"+a+"-"+b).OK().Into(&shown)
	if shown.After != b {
		t.Error("show a comparison")
	}
}

func TestTheTuningPacket(t *testing.T) {
	t.Parallel()
	s := newSuite(t)
	head := strings.Repeat("a", 40)
	if p := PacketEntry(s.Dir, "LOCAL-009", head); p.Evaluated || p.Note != NotEvaluated {
		t.Error("nothing evaluated yet")
	}
	a, b := "eval-20261120T100000Z-aaaa", "eval-20261120T110000Z-bbbb"
	s.runFile(a, []rec{{"case_id": "C1", "verdict": "PASS"}}, nil, "d1")
	s.runFile(b, []rec{{"case_id": "C1", "verdict": "PASS"}}, rec{"kind": "ticket", "ticket": "LOCAL-009", "commit": head}, "d2")
	if p := PacketEntry(s.Dir, "LOCAL-009", head); p.Evaluated || !strings.Contains(p.Why, "was not compared") {
		t.Errorf("not compared: %+v", p)
	}
	s.eval("compare", a, b).OK()
	if p := PacketEntry(s.Dir, "LOCAL-009", head); !p.Evaluated || p.Before != a || p.After != b {
		t.Errorf("evaluated: %+v", p)
	}
	if PacketEntry(s.Dir, "LOCAL-009", strings.Repeat("b", 40)).Evaluated || PacketEntry(s.Dir, "LOCAL-010", head).Evaluated {
		t.Error("only exactly that change")
	}
	s.Write(".factory/evals/runs/compare-x.json", "{not json")
	if p := PacketEntry(s.Dir, "LOCAL-011", head); p.Note != NotEvaluated {
		t.Error("unreadable records are not evaluated")
	}
}

// A ticket 0.38.1 finished: its folder as the merged fixture holds it, archived the way the cleanup station archives,
// becomes a case with what it recorded.
func TestACaseFromA0381Ticket(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "merged")
	s := &suite{Project: p, verdict: "PASS"}
	p.Root = &cli.Command{Name: "mach", Sub: []*cli.Command{Command(s.needs())}}
	members := map[string][]byte{}
	for _, name := range archiveMembers {
		if data, err := os.ReadFile(p.Path(".factory/worktrees/LOCAL-001", name)); err == nil {
			members[name] = data
		}
	}
	if len(members) != len(archiveMembers) {
		t.Fatalf("the fixture holds %d of the members", len(members))
	}
	s.archive("LOCAL-001", members)
	s.runs(rec{"ticket_id": "LOCAL-001", "outcome": "merged", "rounds": 2, "first_pass": false, "archive": ".factory/archive/LOCAL-001.tar.gz"})
	var got Collected
	p.Mach("eval", "collect").OK().Into(&got)
	if len(got.Collected) != 1 {
		t.Fatalf("%+v", got)
	}
	c := s.readCase("LOCAL-001")
	if val(c.Recorded.Verdict) != "PASS" || *c.Recorded.Rounds != 2 || c.Recorded.Tests.Names == nil || val(c.Source.SliceID) != "SLICE-001" ||
		val(c.Risk) != "Medium" || c.BaseCommit == nil {
		t.Errorf("case: %+v", c)
	}
	var cell work.Cell
	if err := store.Read(p.Path(".factory/worktrees/LOCAL-001/cell.json"), &cell); err != nil || val(cell.SpecCommit) == "" {
		t.Errorf("the 0.38.1 cell names its spec commit: %v", err)
	}
	if !strings.HasPrefix(*c.BaseCommit, "") || !p.Exists(".factory/evals/cases/LOCAL-001/spec.md") {
		t.Error("the spec is kept")
	}
}
