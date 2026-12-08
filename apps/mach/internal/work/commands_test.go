package work

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"context"
	"fmt"
	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/testkit"
)

// From tests/test_cell.py.

func TestOpen(t *testing.T) {
	t.Parallel()
	p := project(t)
	info := answerOf(p.Mach("intent", "open", "LOCAL-001"))
	if info["isolation"] != "worktree" || info["branch"] != "feature/LOCAL-001" || info["workdir"] != p.Path(".factory/worktrees/LOCAL-001/repo") {
		t.Fatalf("%v", info)
	}
	if !p.Exists(".factory/worktrees/LOCAL-001/repo/README.md") || p.Git("status", "--porcelain") != "" {
		t.Error("the ticket's folder shows in the project's own status, or has no working copy")
	}
	again := answerOf(p.Mach("intent", "open", "LOCAL-001", "--headless"))
	if again["created_at"] != info["created_at"] || again["mode"] != "headless" {
		t.Errorf("%v", again)
	}
	if answerOf(p.Mach("intent", "open", "LOCAL-001"))["mode"] != "interactive" {
		t.Error("a person resuming a headless ticket is not interviewed")
	}
	p.Mach("intent", "open", "../escape").Refused("ticket-id-invalid")
	tk := ticket(t, p, "LOCAL-001")
	if got := types(events(t, tk)); strings.Join(got, ",") != "station.entered groom" {
		t.Errorf("resuming grooming is the same visit: %v", got)
	}
}

func TestOpenWithoutGit(t *testing.T) {
	t.Parallel()
	p := project(t)
	os.RemoveAll(p.Path(".git"))
	info := answerOf(p.Mach("intent", "open", "LOCAL-001"))
	if info["isolation"] != "none" || info["workdir"] != p.Dir || !strings.Contains(info["note"].(string), "not a git repository") {
		t.Errorf("%v", info)
	}
	q := project(t)
	os.RemoveAll(q.Path(".git"))
	q.Write(".git", "gitdir: /nowhere/that/exists\n")
	q.Mach("intent", "open", "LOCAL-001").Refused("git-unreadable")
	if q.Exists(".factory/worktrees/LOCAL-001/cell.json") {
		t.Error("a ticket was opened where Git cannot read the repository")
	}
}

func TestOpenSmall(t *testing.T) {
	t.Parallel()
	p := project(t)
	p.Mach("intent", "open", "AUTO-001", "--small").Refused("small-not-allowed")
	info := answerOf(p.Mach("intent", "open", "LOCAL-001", "--small"))
	view := info["small_change"].(map[string]any)
	if info["kind"] != "small" || view["light_path"] != true || view["from"] != "engineer" {
		t.Fatalf("%v", info)
	}
	got := answerOf(p.Mach("intent", "widen", "LOCAL-001", "--by-rule", "actor"))
	if got["status"] != "WIDENED" {
		t.Fatal(got)
	}
	p.Mach("intent", "widen", "LOCAL-001", "--why", "bigger").Refused("already-widened")
	p.Mach("intent", "widen", "LOCAL-002", "--why", "x").Refused("no-cell")
}

func finalized(t *testing.T, p *testkit.Project) {
	t.Helper()
	groom(t, p)
	answerOf(p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/SLICE-001-invite-teammate.md"))
}

func TestFinalize(t *testing.T) {
	t.Parallel()
	p := project(t)
	info := groom(t, p)
	got := answerOf(p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/SLICE-001-invite-teammate.md"))
	if got["status"] != "READY" || got["functional_requirements"] != float64(2) {
		t.Fatalf("%v", got)
	}
	var export map[string]any
	store.Read(info["spec_json_path"].(string), &export)
	if export["ticket_id"] != "LOCAL-001" || export["slice_id"] != "SLICE-001" || export["risk"] != "Medium" {
		t.Errorf("spec.json %v", export)
	}
	tk := ticket(t, p, "LOCAL-001")
	cell := cellOf(t, tk)
	if cell.Stage != SpecReady || Val(cell.SliceID) != "SLICE-001" || cell.SpecCommit == nil {
		t.Errorf("%+v", cell)
	}
	if log := p.GitIn(tk.Path("repo"), "log", "--oneline", "-1"); !strings.Contains(log, "spec(SLICE-001)") {
		t.Error(log)
	}
	if strings.Contains(p.Git("log", "--oneline", "main"), "spec(SLICE-001)") {
		t.Error("committed on main")
	}
	got2 := types(events(t, tk))
	if got2[len(got2)-1] != "station.exited groom" {
		t.Errorf("%v", got2)
	}
}

func TestFinalizeOpenQuestionsAndErrors(t *testing.T) {
	t.Parallel()
	p := project(t)
	info := groom(t, p)
	spec := filepath.Join(info["specs_dir"].(string), "SLICE-001-invite-teammate.md")
	os.WriteFile(spec, []byte(strings.Replace(testSpec, "- None.\n", "- What is the price? Follow up: Finance.\n", 1)), 0o644)
	p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/SLICE-001-invite-teammate.md").Refused("spec-not-ready")
	got := answerOf(p.Mach("intent", "finalize", "LOCAL-001", "--allow-open"))
	if got["status"] != "SAVED_NOT_READY" || p.Exists(".factory/worktrees/LOCAL-001/spec.json") {
		t.Errorf("%v", got)
	}
	p.Mach("intent", "check-plan", "LOCAL-001").Refused("spec-not-ready")
	os.WriteFile(spec, []byte(strings.Replace(testSpec, "SHALL send", "shall send", 1)), 0o644)
	os.Remove(info["intent_path"].(string))
	msg, _ := p.Mach("intent", "finalize", "LOCAL-001").Refused("spec-invalid")
	if !strings.Contains(msg, "[rfc2119-case]") || !strings.Contains(msg, "intent.md is missing") {
		t.Error(msg)
	}
	// The refusal is recorded with its code.
	last := events(t, ticket(t, p, "LOCAL-001"))
	e := last[len(last)-1]
	if e.Type != GateEvaluated || e.Data["reason_code"] != "spec-invalid" {
		t.Errorf("%+v", e)
	}
	// A spec outside the ticket's working folder is refused.
	p.Write("specs/slices/SLICE-001-invite-teammate.md", testSpec)
	p.Mach("intent", "validate", "LOCAL-001", "--spec", p.Path("specs/slices/SLICE-001-invite-teammate.md")).Refused("spec-outside-cell")
}

func TestIntentChecks(t *testing.T) {
	t.Parallel()
	s := &station{}
	dir := t.TempDir()
	path := filepath.Join(dir, "intent.md")
	os.WriteFile(path, []byte(strings.Replace(testIntent, "- **Tier:** Medium", "- **Tier:** <High | Medium | Low>", 1)), 0o644)
	problems, _ := s.checkIntent(path, intentFields)
	joined := strings.Join(problems, "\n")
	if !strings.Contains(joined, "replace the placeholder") || !strings.Contains(joined, "'## Risk' needs") {
		t.Error(joined)
	}
	os.WriteFile(path, []byte(testIntent), 0o644)
	if problems, tier := s.checkIntent(path, intentFields); len(problems) != 0 || tier != "Medium" {
		t.Errorf("%v %s", problems, tier)
	}
}

func TestSliceIDs(t *testing.T) {
	t.Parallel()
	p := project(t)
	spec := strings.Replace(testSpec, "## Open questions", "## Out of scope\n\n- Many at once (Deferred to SLICE-002).\n\n## Open questions", 1)
	info := groom(t, p)
	os.WriteFile(filepath.Join(info["specs_dir"].(string), "SLICE-001-invite-teammate.md"), []byte(spec), 0o644)
	got := answerOf(p.Mach("intent", "next-id", "--count", "2"))
	if next := got["next"].([]any); next[0] != "SLICE-003" || len(next) != 2 {
		t.Errorf("%v", got)
	}
	if r := got["reserved_without_spec"].([]any); len(r) != 1 || r[0].(map[string]any)["id"] != "SLICE-002" {
		t.Errorf("%v", got)
	}
	// Two tickets cannot take the same slice ID.
	other := answerOf(p.Mach("intent", "open", "LOCAL-002"))
	os.MkdirAll(other["specs_dir"].(string), 0o755)
	os.WriteFile(filepath.Join(other["specs_dir"].(string), "SLICE-001-other.md"), []byte(testSpec), 0o644)
	msg, _ := p.Mach("intent", "validate", "LOCAL-002", "--spec", "specs/slices/SLICE-001-other.md").Refused("spec-invalid")
	if !strings.Contains(msg, "[duplicate-slice-id]") {
		t.Error(msg)
	}
	// A project being brought in holds its numbers.
	p.Write(".factory/studio/imports/0123456789abcdef.json", `{"map": {"a": "SLICE-007"}}`)
	if next := answerOf(p.Mach("intent", "next-id", "--count", "1"))["next"].([]any); next[0] != "SLICE-008" {
		t.Errorf("%v", next)
	}
}

func checkPlanReady(t *testing.T, p *testkit.Project, plan string) *Ticket {
	t.Helper()
	finalized(t, p)
	tk := ticket(t, p, "LOCAL-001")
	os.WriteFile(tk.Path("plan.md"), []byte(plan), 0o644)
	return tk
}

func TestCheckPlan(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := checkPlanReady(t, p, testPlan)
	got := answerOf(p.Mach("intent", "check-plan", "LOCAL-001"))
	if got["status"] != "PLANNED" || got["app_type"] != "web" {
		t.Fatalf("%v", got)
	}
	cell := cellOf(t, tk)
	if cell.Stage != Planned || Val(cell.AppType) != "web" || cell.ADRs == nil {
		t.Errorf("%+v", cell)
	}
	var export map[string]any
	store.Read(tk.Path("spec.json"), &export)
	if export["app_type"] != "web" {
		t.Error("spec.json does not follow the plan")
	}
}

func TestCheckPlanProblems(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := checkPlanReady(t, p, testPlan)
	cases := map[string]string{
		"given to no [test] task: AC-01":      strings.Replace(testPlan, ", AC-01)", ")", 1),
		"IDs the spec does not define: FR-77": strings.Replace(testPlan, "(FR-01, FR-02)\n", "(FR-01, FR-02, FR-77)\n", 1),
		"first task must be a [test] task":    strings.Replace(testPlan, "T01 [test]", "T01 [impl]", 1),
		"'App type' must be one of":           strings.Replace(testPlan, "**App type:** web", "**App type:** website", 1),
		"never lower it":                      strings.Replace(testPlan, "**Risk tier:** Medium", "**Risk tier:** Low", 1),
		"missing section '## File touch map'": strings.Replace(testPlan, "## File touch map", "## Files", 1),
		"needs a reason":                      strings.Replace(testPlan, "None. This slice changes no boundary.", "None.", 1),
		"Claude Code configuration":           strings.Replace(testPlan, "`app/invite.py` (FR", "`.claude/settings.json` (FR", 1),
		"is not a declaration":                testPlan + "\n## Dependencies\n\n- zod\n",
	}
	for want, plan := range cases {
		os.WriteFile(tk.Path("plan.md"), []byte(plan), 0o644)
		msg, _ := p.Mach("intent", "check-plan", "LOCAL-001").Refused("plan-invalid")
		if !strings.Contains(msg, want) {
			t.Errorf("want %q in:\n%s", want, msg)
		}
	}
	if cellOf(t, tk).Stage != SpecReady {
		t.Error("a refused plan moved the ticket")
	}
	// The spec changed after it was finalized.
	spec := tk.Path("repo", "specs", "slices", "SLICE-001-invite-teammate.md")
	os.WriteFile(spec, []byte(testSpec+"\nmore\n"), 0o644)
	p.Mach("intent", "check-plan", "LOCAL-001").Refused("spec-changed")
}

func TestReplan(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := checkPlanReady(t, p, testPlan)
	answerOf(p.Mach("intent", "check-plan", "LOCAL-001"))
	repo := tk.Path("repo")
	specCommit := Val(cellOf(t, tk).SpecCommit)
	// The build started: a task commit, an unrecognised commit, and an uncommitted file.
	os.MkdirAll(filepath.Join(repo, "app"), 0o755)
	os.WriteFile(filepath.Join(repo, "app", "invite.py"), []byte("x = 1\n"), 0o644)
	p.GitIn(repo, "add", "-A")
	p.GitIn(repo, "commit", "-q", "-m", "T02 invite")
	task := p.GitIn(repo, "rev-parse", "HEAD")
	p.GitIn(repo, "commit", "-q", "--allow-empty", "-m", "by hand")
	tip := p.GitIn(repo, "rev-parse", "HEAD")
	os.WriteFile(filepath.Join(repo, "scratch.txt"), []byte("wip\n"), 0o644)
	store.Write(tk.Path("build.json"), map[string]any{"loop": 0, "tasks": []any{map[string]any{"id": "T02", "commit": task}}})
	tk.Update(func(c *Cell) error { c.Stage = Building; return nil })

	p.Mach("intent", "replan", "LOCAL-001").Refused("reason-missing")
	got := answerOf(p.Mach("intent", "replan", "LOCAL-001", "--reason", "The plan missed the queue.", "--by", "Dana Smith"))
	if got["status"] != "REPLANNED" || got["stage"] != "spec-ready" {
		t.Fatalf("%v", got)
	}
	if head := p.GitIn(repo, "rev-parse", "HEAD"); head != specCommit {
		t.Errorf("the branch is at %s, not the spec %s", head, specCommit)
	}
	if exists(filepath.Join(repo, "scratch.txt")) || exists(tk.Path("plan.md")) || !exists(tk.Path("plan-history", "1", "build.json")) {
		t.Error("the plan and build were not set aside")
	}
	saved := p.GitIn(repo, "rev-parse", "refs/mach/replan/LOCAL-001/1")
	if p.GitIn(repo, "rev-parse", saved+"^") != tip {
		t.Error("the saved ref does not keep the old tip with the uncommitted file on top")
	}
	if names := got["not_recognised"].([]any); len(names) != 1 || !strings.Contains(names[0].(map[string]any)["bring_back"].(string), "cherry-pick") {
		t.Errorf("%v", got["not_recognised"])
	}
	cell := cellOf(t, tk)
	if cell.Stage != SpecReady || cell.Replans != 1 {
		t.Errorf("%+v", cell)
	}
	var record map[string]any
	store.Read(tk.Path("plan-history", "1", "replan.json"), &record)
	if record["by"] != "Dana Smith" || record["from_stage"] != "building" {
		t.Errorf("%v", record)
	}
	// A ticket that was verified and reviewed is planned again on a person's word too: what those stations recorded is
	// kept with the old plan, their verdicts are cleared, and it starts fresh.
	tk.Update(func(c *Cell) error {
		c.Stage = Building
		c.Review = "REJECTED"
		c.Verification = VerifiedAs("PASS")
		return nil
	})
	store.Write(tk.Path("build.json"), map[string]any{"loop": 1, "tasks": []any{}})
	store.WriteFile(tk.Path("review", "round-1", "findings.md"), []byte("x\n"), 0o644)
	store.WriteFile(tk.Path("evidence", "summary.json"), []byte("{}\n"), 0o644)
	again := answerOf(p.Mach("intent", "replan", "LOCAL-001", "--reason", "again"))
	if again["status"] != "REPLANNED" {
		t.Fatalf("%v", again)
	}
	if exists(tk.Path("review")) || exists(tk.Path("evidence")) || !exists(tk.Path("plan-history", "2", "review", "round-1", "findings.md")) ||
		!exists(tk.Path("plan-history", "2", "evidence", "summary.json")) {
		t.Error("the reviews and the evidence were not kept with the old plan")
	}
	if cell := cellOf(t, tk); cell.Review != "" || cell.Verification.Value != "" || cell.Stage != SpecReady || tk.Judged() {
		t.Errorf("the ticket starts fresh: %+v", cell.StationFields)
	}
}

func TestReplanSetsLanesAside(t *testing.T) {
	t.Parallel()
	p := fixture(t, "lanes-open")
	tk := ticket(t, p, "LOCAL-001")
	lane := tk.Path("lanes", "L2", "repo")
	if !exists(lane) {
		t.Fatal("the fixture has no lane L2")
	}
	os.WriteFile(filepath.Join(lane, "wip.txt"), []byte("wip\n"), 0o644)
	got := answerOf(p.Mach("intent", "replan", "LOCAL-001", "--reason", "Two lanes were one behaviour."))
	lanes := got["lanes"].(map[string]any)
	if exists(tk.Path("lanes")) || len(lanes["saved"].([]any)) < 2 {
		t.Fatalf("%v", got)
	}
	if refs := p.Git("for-each-ref", "--format=%(refname)", "refs/mach/replan/LOCAL-001/1-lanes/"); !strings.Contains(refs, "/L2") {
		t.Errorf("refs: %s", refs)
	}
	if branches := p.Git("branch", "--list", "mach-lane/*"); branches != "" {
		t.Errorf("lane branches left: %s", branches)
	}
	if !exists(tk.Path("plan-history", "1", "lanes")) {
		t.Error("the lanes' state files were not kept")
	}
}

func TestStatus(t *testing.T) {
	t.Parallel()
	p := project(t)
	finalized(t, p)
	var rows []map[string]any
	p.Mach("intent", "status").OK().Into(&rows)
	if len(rows) != 1 || rows[0]["ticket_id"] != "LOCAL-001" || rows[0]["stage"] != "spec-ready" || rows[0]["slice_id"] != "SLICE-001" {
		t.Errorf("%v", rows)
	}
	one := answerOf(p.Mach("intent", "status", "LOCAL-001"))
	if one["spec_json_path"] == nil {
		t.Errorf("%v", one)
	}
}

func TestLocalTickets(t *testing.T) {
	t.Parallel()
	p := project(t)
	os.RemoveAll(p.Path(".git"))
	first := answerOf(p.Mach("intent", "ticket-new", "--title", "Invite teammates", "--body", "Admins want this.", "--label", "feature"))
	second := answerOf(p.Mach("intent", "ticket-new", "--title", "Second"))
	if first["ticket_id"] != "LOCAL-001" || second["ticket_id"] != "LOCAL-002" {
		t.Fatalf("%v %v", first, second)
	}
	p.Mach("intent", "ticket-note", "LOCAL-001", "--state", "in_progress", "--label", "groomed", "--comment", "Groomed as SLICE-001.").OK()
	text := p.Read(".factory/tickets/LOCAL-001.md")
	for _, want := range []string{"state: in_progress", `labels: ["feature", "groomed"]`, "Groomed as SLICE-001.", "Admins want this."} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
	p.Mach("intent", "ticket-note", "LOCAL-001", "--remove-label", "feature").OK()
	if !strings.Contains(p.Read(".factory/tickets/LOCAL-001.md"), `labels: ["groomed"]`) {
		t.Error("label not removed")
	}
	if got := Labels(p.Dir, "LOCAL-001"); len(got) != 1 || got[0] != "groomed" {
		t.Errorf("%v", got)
	}
	p.Mach("intent", "ticket-note", "LOCAL-009", "--comment", "x").Refused("ticket-missing")
	p.Mach("intent", "ticket-note", "LOCAL-001").Refused("nothing-to-record")
	p.Write(".factory/config.json", `{"tickets": {"local_prefix": "ACME"}}`)
	if got := answerOf(p.Mach("intent", "ticket-new", "--title", "x")); got["ticket_id"] != "ACME-001" {
		t.Errorf("%v", got)
	}
	// The opened ticket reports its own files.
	q := project(t)
	q.Mach("intent", "ticket-new", "--title", "Invite").OK()
	info := answerOf(q.Mach("intent", "open", "LOCAL-001"))
	if !strings.HasSuffix(info["ticket"].(map[string]any)["local_ticket"].(string), ".factory/tickets/LOCAL-001.md") {
		t.Errorf("%v", info["ticket"])
	}
}

// From tests/test_park.py (CommandsTest).

func TestParkCommands(t *testing.T) {
	t.Parallel()
	p := fixture(t, "building")
	tk := ticket(t, p, "LOCAL-001")
	before := p.GitIn(tk.Path("repo"), "rev-parse", "HEAD")
	got := answerOf(p.Mach("intent", "park", "LOCAL-001", "--by", "Dana Smith", "--why", "Waiting for the pricing decision."))
	if got["status"] != "PARKED" || !strings.Contains(got["now"].(string), "A step already running on it finishes") {
		t.Fatalf("%v", got)
	}
	cell := cellOf(t, tk)
	if cell.Stage != Building || cell.Parked.Via != "terminal" || Val(cell.Parked.Stage) != "building" {
		t.Errorf("%+v", cell.Parked)
	}
	if p.GitIn(tk.Path("repo"), "rev-parse", "HEAD") != before {
		t.Error("parking moved the branch")
	}
	again := answerOf(p.Mach("intent", "park", "LOCAL-001", "--by", "Dana Smith", "--why", "Another reason."))
	if again["status"] != "ALREADY_PARKED" || cellOf(t, tk).Parked.Why != cell.Parked.Why {
		t.Error("parked twice")
	}
	status := answerOf(p.Mach("intent", "status", "LOCAL-001"))
	if !strings.HasPrefix(status["parked_words"].(string), "Parked by Dana Smith on 2026-12-04: Waiting") {
		t.Errorf("%v", status["parked_words"])
	}
	e := events(t, tk)
	last := e[len(e)-1]
	if last.Type != TicketParked || last.Station != "build" || last.Round != nil || last.Data["by"] != "Dana Smith" {
		t.Errorf("%+v", last)
	}
	p.Env[ExecutionEnv] = "x0123456789ab"
	p.Mach("intent", "unpark", "LOCAL-001", "--by", "Dana Smith").Refused("person-only")
	delete(p.Env, ExecutionEnv)
	if got := answerOf(p.Mach("intent", "unpark", "LOCAL-001", "--by", "Lee Park")); got["status"] != "UNPARKED" {
		t.Error(got)
	}
	if got := answerOf(p.Mach("intent", "unpark", "LOCAL-001", "--by", "Lee Park")); got["status"] != "NOT_PARKED" {
		t.Error(got)
	}
	p.Mach("intent", "park", "LOCAL-001", "--by", "Dana Smith", "--why", " ").Refused("why-missing")
	tk.Update(func(c *Cell) error { c.Stage = Merged; return nil })
	p.Mach("intent", "park", "LOCAL-001", "--by", "Dana Smith", "--why", "Not now.").Refused("finished")
}

// From tests/test_mach_claim.py (CellClaimTest).

func TestClaimCommand(t *testing.T) {
	t.Parallel()
	p := project(t)
	finalized(t, p)
	first := answerOf(p.Mach("intent", "claim", "LOCAL-001", "plan"))
	holder := first["holder"].(string)
	if !ValidHolder(holder) || first["stage"] != "spec-ready" {
		t.Fatalf("%v", first)
	}
	msg, next := p.Mach("intent", "claim", "LOCAL-001", "plan").Refused("claim-held")
	if !strings.Contains(msg, "Another worker was handed the plan step") || !strings.Contains(next, "--by-person") || strings.Contains(msg, holder) {
		t.Errorf("%s / %s", msg, next)
	}
	took := answerOf(p.Mach("intent", "claim", "LOCAL-001", "plan", "--by-person"))
	if warnings := took["warnings"].([]any); len(warnings) != 1 {
		t.Errorf("%v", took)
	}
	p.Mach("intent", "claim", "LOCAL-001", "plan", "--holder", holder).Refused("taken-over")
	p.Mach("intent", "finalize", "LOCAL-001", "--holder", holder).Refused("taken-over")
	p.Env[ExecutionEnv] = "x0123456789ab"
	p.Mach("intent", "claim", "LOCAL-001", "plan", "--by-person").Refused("claim-refused")
	delete(p.Env, ExecutionEnv)
	p.Mach("intent", "claim", "LOCAL-001", "dance").Refused("claim-refused")
	p.Mach("intent", "claim", "LOCAL-404", "plan").Refused("no-cell")
}

// From tests/test_spec_amend.py and the spec question classes.

func studioTicket(t *testing.T, p *testkit.Project) *Ticket {
	t.Helper()
	finalized(t, p)
	tk := ticket(t, p, "LOCAL-001")
	if _, err := tk.Update(func(c *Cell) error {
		c.Product = &Product{SliceID: "SLICE-001", Revision: []byte("1")}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return tk
}

func TestSpecQuestionAndAnswer(t *testing.T) {
	t.Parallel()
	p := project(t)
	finalized(t, p)
	// A ticket groomed here stops for a person's answer the same way: the answer amends its spec.
	local := ticket(t, p, "LOCAL-001")
	if got := answerOf(p.Mach("intent", "spec-question", "LOCAL-001", "--question", "FR-01 and FR-02 contradict each other.")); got["status"] != "STOPPED" {
		t.Fatal(got)
	}
	if ans := answerOf(p.Mach("intent", "spec-answer", "LOCAL-001", "--by", "Dana Smith", "--answer", "Keep FR-01 and drop FR-02.")); ans["amendment_open"] != true ||
		cellOf(t, local).AmendmentOpen == nil {
		t.Fatalf("%v", ans)
	}
	q := project(t)
	tk := studioTicket(t, q)
	q.Mach("intent", "spec-question", "LOCAL-001", "--question", "short").Refused("question-missing")
	got := answerOf(q.Mach("intent", "spec-question", "LOCAL-001", "--question", "FR-01 and FR-02 contradict each other."))
	if got["status"] != "STOPPED" || cellOf(t, tk).SpecQuestion == nil {
		t.Fatal(got)
	}
	answerOf(q.Mach("intent", "spec-question-ask", "LOCAL-001", "--by", "Dana Smith"))
	if cellOf(t, tk).SpecQuestion.Ask.By != "Dana Smith" {
		t.Error("ask not recorded")
	}
	q.Env[ExecutionEnv] = "x0123456789ab"
	q.Mach("intent", "spec-answer", "LOCAL-001", "--by", "Dana Smith", "--answer", "Keep FR-01 only.").Refused("person-only")
	delete(q.Env, ExecutionEnv)
	ans := answerOf(q.Mach("intent", "spec-answer", "LOCAL-001", "--by", "Dana Smith", "--answer", "Keep FR-01 and drop FR-02."))
	cell := cellOf(t, tk)
	if ans["amendment_open"] != true || cell.SpecQuestion != nil || len(cell.SpecAnswers) != 1 || cell.SpecAnswers[0].AskedOnIssue == nil || cell.AmendmentOpen == nil {
		t.Errorf("%v %+v", ans, cell)
	}
	q.Mach("intent", "spec-answer", "LOCAL-001", "--by", "Dana Smith", "--answer", "Again and again.").Refused("no-question")
}

func TestSpecAmendAndUndo(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := studioTicket(t, p)
	p.Mach("intent", "spec-amend", "LOCAL-001", "--summary", "Dropped FR-02.").Refused("no-decision")
	answerOf(p.Mach("intent", "amend-open", "LOCAL-001", "--by", "Dana Smith", "--words", "Drop the second rule; it moves to SLICE-008."))
	p.Mach("intent", "spec-amend", "LOCAL-001", "--summary", "Dropped FR-02.").Refused("spec-unchanged")
	spec := tk.Path("repo", "specs", "slices", "SLICE-001-invite-teammate.md")
	os.WriteFile(spec, []byte(strings.Replace(testSpec, "- **FR-02** The system SHALL refuse a second.\n", "", 1)), 0o644)
	p.Mach("intent", "spec-amend", "LOCAL-001", "--summary", "Dropped FR-02.", "--moved", "FR-09=SLICE-008").Refused("amendment-invalid")
	got := answerOf(p.Mach("intent", "spec-amend", "LOCAL-001", "--summary", "Dropped FR-02.", "--moved", "FR-02=SLICE-008", "--depends-on", "SLICE-004"))
	if got["status"] != "AMENDED" || got["label"] != "SLICE-001 r1 + amendment 1" {
		t.Fatalf("%v", got)
	}
	cell := cellOf(t, tk)
	a := cell.Amendments[0]
	if len(a.IDsRemoved) != 1 || a.IDsRemoved[0] != "FR-02" || cell.AmendmentOpen != nil || a.Commit == nil || !strings.Contains(a.Diff, "-- **FR-02**") {
		t.Errorf("%+v", a)
	}
	text := p.Read(".factory/worktrees/LOCAL-001/repo/specs/slices/SLICE-001-invite-teammate.md")
	if !strings.Contains(text, "## Amendments") || !strings.Contains(text, "| 1 (r1) |") {
		t.Error(text)
	}
	if deps := cell.DependsOn(); len(deps) != 1 || deps[0] != "SLICE-004" {
		t.Errorf("%v", deps)
	}
	var export map[string]any
	store.Read(tk.Path("spec.json"), &export)
	if amendments, _ := export["amendments"].([]any); len(amendments) != 1 {
		t.Errorf("%v", export["amendments"])
	}
	undo := answerOf(p.Mach("intent", "amend-undo", "LOCAL-001", "--by", "Dana Smith", "--words", "Keep it after all."))
	if undo["status"] != "UNDONE" || undo["depends_removed"] == nil {
		t.Errorf("%v", undo)
	}
	cell = cellOf(t, tk)
	if cell.Amendments[0].Undone == nil || len(cell.AmendmentsInForce()) != 0 || len(cell.DependsOn()) != 0 {
		t.Errorf("%+v", cell.Amendments[0])
	}
	if !strings.Contains(p.Read(".factory/worktrees/LOCAL-001/repo/specs/slices/SLICE-001-invite-teammate.md"), "**FR-02**") {
		t.Error("the spec was not put back")
	}
	p.Mach("intent", "amend-undo", "LOCAL-001", "--by", "Dana Smith").Refused("no-amendment")
}

func TestDependencyWaive(t *testing.T) {
	t.Parallel()
	p := project(t)
	finalized(t, p)
	p.Mach("intent", "dependency-waive", "LOCAL-001", "--slice", "nope", "--by", "Dana", "--why", "now").Refused("slice-id-invalid")
	got := answerOf(p.Mach("intent", "dependency-waive", "LOCAL-001", "--slice", "slice-004", "--slice", "SLICE-005", "--by", "Dana Smith", "--why", "The API is stable."))
	w := cellOf(t, ticket(t, p, "LOCAL-001")).DependencyWaived
	if got["status"] != "RECORDED" || w.Slice != "SLICE-004" || len(w.Slices) != 2 {
		t.Errorf("%v %+v", got, w)
	}
	data, _ := json.Marshal(cellOf(t, ticket(t, p, "LOCAL-001")).Waived())
	if string(data) != `["SLICE-004","SLICE-005"]` {
		t.Error(string(data))
	}
}

// From tests/test_cell.py (RefusalReasonCodeTest, StageRecordedTest): a refusal at a gate is recorded with its code.

func TestRefusalsAreRecordedWithTheirCodes(t *testing.T) {
	t.Parallel()
	p := project(t)
	finalized(t, p)
	tk := ticket(t, p, "LOCAL-001")
	p.Mach("intent", "check-plan", "LOCAL-001").Refused("plan-missing")
	e := events(t, tk)
	last := e[len(e)-1]
	if last.Type != GateEvaluated || last.Data["gate"] != "plan.check" || last.Data["reason_code"] != "plan-missing" || last.Data["outcome"] != "refuse" {
		t.Errorf("%+v", last)
	}
	// The plan station's first check opens its visit.
	if !contains(types(e), "station.entered plan") {
		t.Errorf("%v", types(e))
	}
}

// A person who changes their mind after a re-plan replaces its reason while the ticket waits to be planned: no plan is
// written to the earlier one, and the plan brief gives the planner the last word with the first beside it.
func TestAPersonReplacesTheReplanReasonBeforeThePlanIsWritten(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := checkPlanReady(t, p, testPlan)
	answerOf(p.Mach("intent", "check-plan", "LOCAL-001"))
	answerOf(p.Mach("intent", "replan", "LOCAL-001", "--reason", "Add the two files to the allowed list.", "--by", "Dana Smith"))

	got := answerOf(p.Mach("intent", "replan", "LOCAL-001", "--reason", "Remove the allowed list in this ticket.", "--by", "Dana Smith"))
	if got["status"] != "PLAN-TO" || got["replaced"] != true || got["stage"] != "spec-ready" {
		t.Fatalf("%v", got)
	}
	if cell := cellOf(t, tk); cell.Stage != SpecReady || cell.Replans != 1 {
		t.Errorf("one re-plan, still waiting to be planned: %+v", cell)
	}
	words := tk.PlanWords()
	if len(words) != 1 || words[0].Reason != "Remove the allowed list in this ticket." || len(words[0].Earlier) != 1 ||
		words[0].Earlier[0] != "Add the two files to the allowed list." {
		t.Fatalf("%+v", words)
	}
	answerOf(p.Mach("intent", "plan-brief", "LOCAL-001"))
	brief, _ := os.ReadFile(tk.Path("plan-brief.md"))
	for _, said := range []string{"## What a person said this plan must answer", "Remove the allowed list in this ticket. (the last word: plan to this)",
		"Said first, and replaced by the line above: Add the two files to the allowed list."} {
		if !strings.Contains(string(brief), said) {
			t.Errorf("the brief does not say %q:\n%s", said, brief)
		}
	}
}

// The plan brief gives the planner the invariants shipped slices hold in force, so a plan that would break one is
// stopped for a person before anything is built, not found by the whole suite after the build.
func TestThePlanBriefListsTheShippedInvariantsAPlanMustLeaveTrue(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	n := standIns()
	n.ShippedRules = func(context.Context, string) Shipped {
		return Shipped{Rules: []ShippedRule{}, Notes: []string{}, InForce: []InForceRule{
			{Rule: "SLICE-002/INV-01", Kind: "invariant", Status: "in force", Text: "Only the three listed test files may use the simulated browser."},
			{Rule: "SLICE-002/FR-03", Kind: "requirement", Status: "in force", Text: "A member can leave a team."},
		}}
	}
	p.Root = &cli.Command{Name: "mach", Sub: Commands(n)}
	tk := checkPlanReady(t, p, testPlan)
	answerOf(p.Mach("intent", "plan-brief", "LOCAL-001"))
	brief, _ := os.ReadFile(tk.Path("plan-brief.md"))
	for _, said := range []string{"## Shipped invariants this plan must leave true", "SLICE-002/INV-01: Only the three listed test files may use the simulated browser.", "spec-question"} {
		if !strings.Contains(string(brief), said) {
			t.Errorf("the brief does not say %q:\n%s", said, brief)
		}
	}
	if strings.Contains(string(brief), "A member can leave a team.") {
		t.Error("a requirement is not an invariant the plan is checked against here")
	}
}

// A person's decision changes the scope of a ticket groomed here, as it does a Product Studio slice's: recorded, the
// spec amended to it, the plan written again, and no return to the interview.
func TestAPersonsDecisionAmendsALocallyGroomedTicket(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := checkPlanReady(t, p, testPlan)
	answerOf(p.Mach("intent", "check-plan", "LOCAL-001"))
	if cellOf(t, tk).FromStudio() {
		t.Fatal("this ticket was groomed here")
	}
	got := answerOf(p.Mach("intent", "amend-open", "LOCAL-001", "--by", "Dana Smith", "--words", "Drop the second rule in this ticket."))
	if got["status"] != "RECORDED" || got["stage"] != "spec-ready" {
		t.Fatalf("%v", got)
	}
	spec := tk.Path("repo", "specs", "slices", "SLICE-001-invite-teammate.md")
	os.WriteFile(spec, []byte(strings.Replace(testSpec, "- **FR-02** The system SHALL refuse a second.\n", "", 1)), 0o644)
	amended := answerOf(p.Mach("intent", "spec-amend", "LOCAL-001", "--summary", "Dropped FR-02."))
	if amended["status"] != "AMENDED" {
		t.Fatalf("%v", amended)
	}
	cell := cellOf(t, tk)
	if len(cell.Amendments) != 1 || cell.AmendmentOpen != nil || cell.Stage != SpecReady {
		t.Errorf("%+v", cell)
	}
	undo := answerOf(p.Mach("intent", "amend-undo", "LOCAL-001", "--by", "Dana Smith", "--words", "Keep it after all."))
	if undo["status"] != "UNDONE" {
		t.Errorf("%v", undo)
	}
}

// The file touch map follows from the tasks' own lines, so MACH writes it when the plan is checked and the engineer
// left the skeleton's mark there; a map the engineer wrote is left alone.
func TestMACHWritesTheFileTouchMapFromTheTasks(t *testing.T) {
	t.Parallel()
	p := project(t)
	frame := strings.Replace(testPlan, "| `app/invite.py` | create | T02 |", "| "+fillTouch+" | | |", 1)
	tk := checkPlanReady(t, p, frame)
	os.MkdirAll(tk.Path("repo", "app"), 0o755)
	os.WriteFile(tk.Path("repo", "app", "invite.py"), []byte("x = 1\n"), 0o644)
	got := answerOf(p.Mach("intent", "check-plan", "LOCAL-001"))
	if got["status"] != "PLANNED" {
		t.Fatalf("%v", got)
	}
	plan, _ := os.ReadFile(tk.Path("plan.md"))
	for _, row := range []string{"| `tests/invite_test.py` | create | T01 |", "| `app/invite.py` | modify | T02 |"} {
		if !strings.Contains(string(plan), row) {
			t.Errorf("the map lacks %q:\n%s", row, plan)
		}
	}
	if strings.Contains(string(plan), fillTouch) {
		t.Error("the mark is still there")
	}
	if _, ok := FillTouchMap(testPlan, tk.Path("repo")); ok {
		t.Error("a map the engineer wrote was written again")
	}
}

// A slice too small for scouts gets none; the command says so and changes nothing.
func TestScoutsAreLaidOutOnlyForAPlanBigEnough(t *testing.T) {
	t.Parallel()
	p := project(t)
	finalized(t, p)
	tk := ticket(t, p, "LOCAL-001")
	got := answerOf(p.Mach("intent", "plan-scouts", "LOCAL-001"))
	spec, err := readPlanSpec(tk)
	if err != nil {
		t.Fatal(err)
	}
	n := len(skeletonTasks(spec))
	units, _ := got["units"].([]any)
	if n < ScoutsFromTasks {
		if got["wanted"] != false || len(units) != 0 || exists(tk.Path(notesDir)) {
			t.Fatalf("%d tasks: %v", n, got)
		}
		return
	}
	if got["wanted"] != true || len(units) == 0 {
		t.Fatalf("%d tasks: %v", n, got)
	}
	first := units[0].(map[string]any)
	if !strings.Contains(first["prompt"].(string), "You only read") || !strings.HasSuffix(first["note"].(string), "U01.md") {
		t.Errorf("%v", first)
	}
}

// A plan big enough gets one scout per part of the skeleton: a test task with the [impl] stub after it, each told what
// to find and where to write, and told to change nothing.
func TestOneScoutPerPartOfABigSkeleton(t *testing.T) {
	t.Parallel()
	p := project(t)
	finalized(t, p)
	tk := ticket(t, p, "LOCAL-001")
	var spec map[string]any
	if err := store.Read(tk.Path("spec.json"), &spec); err != nil {
		t.Fatal(err)
	}
	scenarios, _ := spec["scenarios"].([]any)
	for i := len(scenarios) + 1; i <= 6; i++ {
		scenarios = append(scenarios, map[string]any{"id": fmt.Sprintf("AC-%02d", i), "title": fmt.Sprintf("Scenario %d", i)})
	}
	spec["scenarios"] = scenarios
	if err := store.Write(tk.Path("spec.json"), spec); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(tk.Path(notesDir), 0o755)
	os.WriteFile(tk.Path(notesDir, "U02.md"), []byte("already looked up\n"), 0o644)
	var got Scouts
	p.Mach("intent", "plan-scouts", "LOCAL-001").OK().Into(&got)
	if !got.Wanted || len(got.Units) < 4 {
		t.Fatalf("%+v", got)
	}
	seen := map[string]bool{}
	for _, u := range got.Units {
		if len(u.Tasks) == 0 || !strings.Contains(u.Prompt, u.Note) || !strings.Contains(u.Prompt, "change, create and delete nothing") {
			t.Errorf("%+v", u)
		}
		for _, id := range u.Tasks {
			if seen[id] {
				t.Errorf("%s is in two units", id)
			}
			seen[id] = true
		}
	}
	// A unit whose note is already written needs no scout: asking twice starts none twice.
	if got.Units[0].Have || !got.Units[1].Have {
		t.Errorf("which units have a note: %v %v", got.Units[0].Have, got.Units[1].Have)
	}
}

// The scouts' proposed lines are written into the skeleton for their own tasks only, where the line is still blank; the
// task's number, kind and spec IDs stay MACH's, and a line that cannot stand is left for the engineer.
func TestScoutsLinesAreMergedIntoTheSkeleton(t *testing.T) {
	t.Parallel()
	p := project(t)
	finalized(t, p)
	tk := ticket(t, p, "LOCAL-001")
	answerOf(p.Mach("intent", "plan-brief", "LOCAL-001")) // writes the skeleton
	before, _ := os.ReadFile(tk.Path("plan.md"))
	if !strings.Contains(string(before), "- [ ] T01 [") || !strings.Contains(string(before), FillMark) {
		t.Fatalf("no skeleton:\n%s", before)
	}
	os.MkdirAll(tk.Path(notesDir), 0o755)
	// The skeleton is tests first: T01 creates the stubs, the tests follow, then the code. The first unit is the first
	// test task and the code task that makes it pass.
	var laid Scouts
	spec, _ := readPlanSpec(tk)
	tasks := skeletonTasks(spec)
	test, code := "", ""
	for i, task := range tasks {
		id := fmt.Sprintf("T%02d", i+1)
		if task.unit == 1 && task.kind == "test" {
			test = id
		}
		if task.unit == 1 && task.kind == "impl" && code == "" {
			code = id
		}
	}
	_ = laid
	if test == "" || code == "" || !isTestsFirst(tasks) {
		t.Fatalf("the skeleton's first unit: %q %q", test, code)
	}
	os.WriteFile(tk.Path(notesDir, "U01.md"), []byte("## Files to change\n- None found.\n\n## Signatures\n`app/invite/rules.py`\n\n```\ndef may_invite(admin, email): ...\n```\n\n## Task lines\n"+
		"- "+test+": The invitation rules, one table-driven test — `tests/test_invite_rules.py` (FR-99)\n"+
		"- "+code+": Make the invitation rules pass: add the rule check — `app/invite/rules.py`, `app/invite/__init__.py`\n"+
		"- T99: Not this unit's task — `app/other.py`\n"), 0o644)
	var got LinesMerged
	p.Mach("intent", "plan-merge", "LOCAL-001").OK().Into(&got)
	if !contains(got.Filled, test) || !contains(got.Filled, code) || contains(got.Filled, "T99") {
		t.Fatalf("%+v", got)
	}
	plan, _ := os.ReadFile(tk.Path("plan.md"))
	for _, said := range []string{"- [ ] " + test + " [test] The invitation rules, one table-driven test — `tests/test_invite_rules.py` (",
		"- [ ] " + code + " [impl] Make the invitation rules pass: add the rule check — `app/invite/rules.py`, `app/invite/__init__.py` (",
		"def may_invite(admin, email): ..."} {
		if !strings.Contains(string(plan), said) {
			t.Errorf("the plan lacks %q:\n%s", said, plan)
		}
	}
	if strings.Contains(string(plan), "FR-99") || strings.Contains(string(plan), "app/other.py") || strings.Contains(string(plan), fillInterfaces) {
		t.Errorf("a scout's own IDs or another unit's task reached the plan, or the signatures did not:\n%s", plan)
	}
	// A second merge finds those lines written and touches nothing.
	p.Mach("intent", "plan-merge", "LOCAL-001").OK().Into(&got)
	if len(got.Filled) != 0 {
		t.Errorf("merged twice: %+v", got)
	}
}

// The decision matrix's cases are written out as data when the plan brief is, with each case's exact message taken out
// of its outcome, so the matrix's test is built from them and not retyped from the spec.
func TestTheDecisionMatrixsCasesAreWrittenAsData(t *testing.T) {
	t.Parallel()
	p := project(t)
	finalized(t, p)
	tk := ticket(t, p, "LOCAL-001")
	var spec map[string]any
	if err := store.Read(tk.Path("spec.json"), &spec); err != nil {
		t.Fatal(err)
	}
	spec["decision_matrix"] = map[string]any{"rules": []any{map[string]any{"id": "R1", "covers": []string{"FR-01"}}},
		"cases": []any{map[string]any{"id": "R1-1", "rule": "R1", "conditions": map[string]any{"Admin active": "No"},
			"expected_outcome": `Rejected with "Your account is suspended."`, "side_effects": "None", "covers": []string{"FR-01"}}}}
	if err := store.Write(tk.Path("spec.json"), spec); err != nil {
		t.Fatal(err)
	}
	answerOf(p.Mach("intent", "plan-brief", "LOCAL-001"))
	var cases []MatrixCase
	if err := store.Read(tk.Path(MatrixCasesFile), &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 1 || cases[0].ID != "R1-1" || cases[0].Message != "Your account is suspended." || cases[0].Conditions["Admin active"] != "No" {
		t.Fatalf("%+v", cases)
	}
}
