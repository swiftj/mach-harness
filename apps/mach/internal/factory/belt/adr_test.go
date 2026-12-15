package belt_test

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
)

// Architecture decision records on the line, from 0.38.1's tests/test_adr.py: check-plan's rules, a ticket's own proposal, a
// plan that cannot follow an accepted ADR, timing, and the run skill's adr list and adr new. Every test starts from
// 0.38.1's groomed ticket in a project whose main branch also has ADR-0001, accepted, covering app/**, and drives the
// real stations through the whole command tree. What decide offers for each stop is in internal/factory/decide.

// adrLDoc is an ADR as 0.38.1's tests/test_adr.py writes one.
func adrLDoc(title, status string, applies ...string) string {
	head := []string{"---", "status: " + status, "date: 2026-11-01"}
	if len(applies) > 0 {
		head = append(head, "applies-to:")
		for _, a := range applies {
			head = append(head, "  - "+a)
		}
	}
	return strings.Join(append(head, "---", "", "# "+title, "", "## Context and Problem Statement", "", "Plain text.", ""), "\n")
}

var adrLPython = adrLDoc("Write the service in Python", "accepted", "path:app/**")

// adrLPlan is the 0.38.1 sample plan (0.38.1's tests/test_build.py PLAN); adrLPlanADR names ADR-0001 under 'ADRs'.
const adrLPlan = "# Plan: SLICE-001: Invite a teammate by email\n\n- **App type:** library\n- **Risk tier:** Medium\n" +
	"- **Contracts:** None. This sample changes no boundary.\n- **ADRs:** None.\n\n## Contracts\n\n- None.\n\n## Tasks\n\n" +
	"- [ ] T01 [test] Table-driven test of rules R1 to R5 — `tests/test_invite.py` (FR-01, FR-02, FR-03, FR-04, FR-05, FR-07, INV-01, INV-02, INV-04)\n" +
	"- [ ] T02 [impl] Invitation service — `app/invite.py` (FR-01, FR-02)\n" +
	"- [ ] T03 [test] Scenarios (AC-01, AC-02, AC-03, FR-06, FR-08, FR-09, INV-03)\n" +
	"- [ ] T04 [impl] Failure handling (FR-06, FR-08)\n" +
	"- [ ] T05 [docs] Describe invitations in the README (FR-01)\n\n" +
	"## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n| `tests/test_invite.py` | create | T01 |\n" +
	"| `app/invite.py` | create | T02, T04 |\n| `tests/test_scenarios.py` | create | T03 |\n| `README.md` | modify | T05 |\n\n" +
	"## Engineering decisions\n\n- None.\n"

var adrLPlanADR = strings.Replace(adrLPlan, "- **ADRs:** None.", "- **ADRs:** ADR-0001", 1)

// adrLProposing is the plan naming ADR-0001 and the ticket's own proposal, ADR-0002.
var adrLProposing = strings.Replace(adrLPlanADR, "ADR-0001", "ADR-0001, ADR-0002", 1)

const adrLOwnFile = "docs/adr/0002-store-invitations-in-sqlite.md"

type adrFx struct {
	t *testing.T
	p *testkit.Project
}

// newADRFx is the groomed 0.38.1 ticket in a project whose main branch has ADR-0001 as well as the baseline, ADR-0000.
func newADRFx(t *testing.T) *adrFx {
	t.Helper()
	t.Parallel()
	f := &adrFx{t: t, p: fixture(t, "groomed")}
	// The sample slice's 13 requirements are past the default size for one review; these tests are about ADRs.
	f.p.Record(".factory/config.json", map[string]any{"plan": map[string]any{"size": map[string]any{"stop": false}}})
	f.p.Write("docs/adr/README.md", "# Decisions\n")
	f.main("0001-use-python.md", adrLPython)
	return f
}

// main commits an ADR on the project's main branch.
func (f *adrFx) main(name, text string) {
	f.t.Helper()
	f.p.Write("docs/adr/"+name, text)
	f.p.Commit("adr: " + name)
}

func (f *adrFx) work(name ...string) string {
	return f.p.Path(append([]string{".factory", "worktrees", ticketID, "repo"}, name...)...)
}

func (f *adrFx) cell() *work.Cell { f.t.Helper(); return cellOf(f.t, f.p, ticketID) }

// check writes plan.md and runs check-plan.
func (f *adrFx) check(plan string) *testkit.Ran {
	f.t.Helper()
	f.p.Write(".factory/worktrees/"+ticketID+"/plan.md", plan)
	return f.p.Mach("intent", "check-plan", ticketID)
}

// refusedPlan is check-plan's refusal of a plan: its words, and the ticket is still spec-ready.
func (f *adrFx) refusedPlan(plan string) string {
	f.t.Helper()
	msg, next := f.check(plan).Refused("plan-invalid")
	if st := f.cell().Stage; st != work.SpecReady {
		f.t.Errorf("a refused plan moved the ticket to %s", st)
	}
	return msg + " " + next
}

// draft proposes ADR-0002 on the ticket's branch and fills its sections in, as the contract engineer does.
func (f *adrFx) draft() map[string]any {
	f.t.Helper()
	drafted := answer(f.p.Mach("intent", "adr-draft", ticketID, "--title", "Store invitations in SQLite", "--applies-to", "path:app/**"))
	path := s(drafted, "path")
	data, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	filled := regexp.MustCompile(`<!--[^>]*-->`).ReplaceAllString(string(data), "Filled in by the contract engineer.")
	if err := os.WriteFile(path, []byte(filled), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return drafted
}

// planned is the ticket planned under ADR-0001 with a fresh Gold audit, ready to build.
func (f *adrFx) planned(plan string) map[string]any {
	f.t.Helper()
	got := answer(f.check(plan))
	audit(f.p)
	return got
}

func (f *adrFx) next() map[string]any { f.t.Helper(); return answer(f.p.Mach("next", ticketID)) }

func adrLHas(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("want %q in:\n%s", want, text)
	}
}

func adrLIDs(planned []adr.PlannedADR) []string {
	var out []string
	for _, p := range planned {
		out = append(out, p.ID)
	}
	return out
}

// A plan naming the ADR its files fall under passes, and the ticket records what it was planned under: the IDs, each
// text's digest, the main branch's commit, and a copy of each text in force in the ticket's folder.
func TestAPlanNamingTheADRItsFilesFallUnderRecordsWhatItWasMadeUnder(t *testing.T) {
	f := newADRFx(t)
	answer(f.check(adrLPlanADR))
	planned := f.cell().ADRs
	if planned == nil || !slices.Equal(planned.Named, []string{"ADR-0001"}) || !slices.Equal(planned.Applied, []string{"ADR-0001"}) {
		t.Fatalf("%+v", planned)
	}
	if got := adrLIDs(planned.PlannedUnder); !slices.Equal(got, []string{"ADR-0000", "ADR-0001"}) {
		t.Errorf("planned under %v: the baseline, then the project's own", got)
	}
	if planned.PlannedUnder[1].Digest != adr.Digest(adrLPython) {
		t.Error("the digest is not the text's")
	}
	if work.Val(planned.MainCommit) != strings.TrimSpace(f.p.Git("rev-parse", "HEAD")) {
		t.Errorf("main commit %s", work.Val(planned.MainCommit))
	}
	if got := f.p.Read(".factory/worktrees/LOCAL-001/adrs/ADR-0001.md"); got != adrLPython {
		t.Error("the text in force is not kept in the ticket's folder")
	}
}

// check-plan's refusals; each leaves the ticket spec-ready.
func TestCheckPlansDecisionRecordRefusals(t *testing.T) {
	f := newADRFx(t)
	f.main("0002-old-orm.md", adrLDoc("Use the old ORM", "superseded by ADR-0001"))
	f.main("0003-maybe.md", adrLDoc("Maybe use Rust", "proposed"))
	cases := map[string]string{
		"fall under ADR-0001 (Write the service in Python) by its path globs, but 'ADRs' does not name it": adrLPlan,
		"'ADRs' names ADR-0042, which does not exist in docs/adr":                                          strings.Replace(adrLPlanADR, "ADR-0001", "ADR-0001, ADR-0042", 1),
		"'ADRs' names ADR-0002, which is superseded by ADR-0001, not accepted":                             strings.Replace(adrLPlanADR, "ADR-0001", "ADR-0001, ADR-0002", 1),
		"'ADRs' names ADR-0003, which is proposed, not accepted":                                           strings.Replace(adrLPlanADR, "ADR-0001", "ADR-0001, ADR-0003", 1),
		"'ADRs' lists ADR IDs such as ADR-0007":                                                            strings.Replace(adrLPlanADR, "ADR-0001", "ADR-0001, the python one", 1),
		"missing header line '- **ADRs:** ...'":                                                            strings.Replace(adrLPlan, "- **ADRs:** None.\n", "", 1),
		"the plan's tasks change ADR files (docs/adr/0001-use-python.md)": strings.Replace(adrLPlanADR, "| `README.md` | modify | T05 |",
			"| `README.md` | modify | T05 |\n| `docs/adr/0001-use-python.md` | modify | T05 |", 1),
	}
	for want, plan := range cases {
		adrLHas(t, f.refusedPlan(plan), want)
	}
}

// A ticket's branch that changes an ADR on the main branch is refused: only people change an ADR. (The groomed ticket's
// branch was made before ADR-0001 was committed, so it edits the baseline, which both have.)
func TestABranchThatChangesAnADROnMainIsRefused(t *testing.T) {
	f := newADRFx(t)
	name := f.work("docs", "adr", "0000-test-project-baseline.md")
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(strings.Replace(string(data), "PEP 8.", "PEP 8, edited by a ticket.", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	adrLHas(t, f.refusedPlan(adrLPlanADR), "docs/adr/0000-test-project-baseline.md: this ticket's branch changes it; only people change an ADR")
}

// A malformed ADR on the main branch stops planning for an engineer, and check-plan refuses while it is there.
func TestAMalformedADROnMainStopsPlanningForAnEngineer(t *testing.T) {
	f := newADRFx(t)
	f.main("0002-broken.md", "---\nstatus: acepted\n---\n\n# Broken\n")
	step := f.next()
	if s(step, "action") != "stop" || s(step, "needs") != "adr-fix" {
		t.Fatalf("%v", step)
	}
	adrLHas(t, s(step, "reason"), "docs/adr/0002-broken.md: status 'acepted' is not one of")
	adrLHas(t, f.refusedPlan(adrLPlanADR), "an ADR on the main branch cannot be read")
}

// A ticket proposes an ADR numbered past every other; check-plan wants it listed, then commits it on the ticket's
// branch as proposed, and nothing is written to the project's own folder.
func TestATicketProposesAnADRAndCheckPlanCommitsIt(t *testing.T) {
	f := newADRFx(t)
	drafted := f.draft()
	if s(drafted, "id") != "ADR-0002" || s(drafted, "file") != adrLOwnFile {
		t.Fatalf("%v", drafted)
	}
	adrLHas(t, f.refusedPlan(adrLPlanADR), "this ticket proposes ADR-0002 ("+adrLOwnFile+"), but 'ADRs' does not list it")
	got := answer(f.check(adrLProposing))
	if proposed := got["adrs"].(map[string]any)["proposed"]; flat(proposed) != `["ADR-0002"]` {
		t.Errorf("proposed %v", proposed)
	}
	if st := f.p.GitIn(f.work(), "status", "--porcelain"); strings.TrimSpace(st) != "" {
		t.Errorf("the proposal is not committed on the ticket's branch: %s", st)
	}
	adrLHas(t, f.p.GitIn(f.work(), "show", "HEAD:"+adrLOwnFile), "status: proposed")
	if strings.Contains(f.p.Git("ls-files"), "docs/adr/0002") || f.p.Exists(adrLOwnFile) {
		t.Error("something was written to the project's own folder")
	}
}

// A proposal with the template's comments left, or written as accepted, is refused.
func TestAnUnfinishedOrSelfAcceptedProposalIsRefused(t *testing.T) {
	f := newADRFx(t)
	drafted := answer(f.p.Mach("intent", "adr-draft", ticketID, "--title", "Store invitations in SQLite"))
	adrLHas(t, f.refusedPlan(adrLProposing), "remove the template comment")
	path := s(drafted, "path")
	data, _ := os.ReadFile(path)
	text := regexp.MustCompile(`<!--[^>]*-->`).ReplaceAllString(string(data), "Filled in by the contract engineer.")
	if err := os.WriteFile(path, []byte(strings.Replace(text, "status: proposed", "status: accepted", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	adrLHas(t, f.refusedPlan(adrLProposing), "it says accepted, but no person accepted this text")
}

// A Medium-risk ticket is built with its proposal not accepted.
func TestAMediumRiskTicketGoesOnWithItsProposal(t *testing.T) {
	testkit.NeedsPython(t)
	f := newADRFx(t)
	f.draft()
	f.planned(adrLProposing)
	if step := f.next(); s(step, "action") != "build" {
		t.Fatalf("%v", step)
	}
	answer(f.p.Mach("build", "start", ticketID))
}

// A High-risk ticket's build waits for an engineer to accept its proposal; the acceptance is a person's act, refused
// inside a supervised execution and for an ADR the plan does not propose, and once made the build starts under both.
func TestAHighRiskTicketWaitsForAnEngineerToAcceptItsProposal(t *testing.T) {
	testkit.NeedsPython(t)
	f := newADRFx(t)
	f.draft()
	got := f.planned(strings.Replace(adrLProposing, "**Risk tier:** Medium", "**Risk tier:** High", 1))
	if flat(got["waits_for_acceptance"]) != `["ADR-0002"]` {
		t.Fatalf("%v", got)
	}
	step := f.next()
	if s(step, "action") != "stop" || s(step, "needs") != "adr-acceptance" || flat(step["adrs"]) != `["ADR-0002"]` {
		t.Fatalf("%v", step)
	}
	if digest, _ := step["digest"].(map[string]any); s(digest, "needs_person") != "Accept the architecture decision this High-risk ticket proposes, or not: the build waits for it." {
		t.Errorf("digest %v", step["digest"])
	}
	msg, _ := f.p.Mach("build", "start", ticketID).Refused("adr-not-accepted")
	adrLHas(t, msg, "no engineer has accepted it yet")

	head := f.p.GitIn(f.work(), "rev-parse", "HEAD")
	f.p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	msg, _ = f.p.Mach("intent", "adr-accept", ticketID, "--adr", "ADR-0002", "--by", "Dana").Refused("person-only")
	adrLHas(t, msg, "Inside a supervised Factory execution nobody is here to decide")
	f.p.Env["MACH_EXECUTION_ID"] = ""
	msg, _ = f.p.Mach("intent", "adr-accept", ticketID, "--adr", "ADR-0001", "--by", "Dana").Refused("adr-not-proposed")
	adrLHas(t, msg, "ADR-0001 is not an ADR this ticket's plan proposes")
	if f.p.GitIn(f.work(), "rev-parse", "HEAD") != head || len(f.cell().ADRAcceptances) != 0 {
		t.Fatal("a refused acceptance changed something")
	}

	done := answer(f.p.Mach("intent", "adr-accept", ticketID, "--adr", "ADR-0002", "--by", "Dana Smith", "--via=floor"))
	if flat(done["accepted"]) != `["ADR-0002"]` {
		t.Fatalf("%v", done)
	}
	accepted := f.cell().ADRAcceptances
	if len(accepted) != 1 || accepted[0].By != "Dana Smith" || accepted[0].RecordedBy != "a person, in the Factory Floor" {
		t.Errorf("%+v", accepted)
	}
	adrLHas(t, f.p.GitIn(f.work(), "show", "HEAD:"+adrLOwnFile), "status: accepted")
	if subject := f.p.GitIn(f.work(), "log", "-1", "--format=%s"); subject != "adr(ADR-0002): accepted by Dana Smith [LOCAL-001]" {
		t.Errorf("commit %q", subject)
	}
	if step := f.next(); s(step, "action") != "build" {
		t.Fatalf("%v", step)
	}
	started := answer(f.p.Mach("build", "start", ticketID))
	var apply []string
	for _, a := range started["adrs"].(map[string]any)["apply"].([]any) {
		apply = append(apply, s(a.(map[string]any), "id"))
	}
	slices.Sort(apply)
	if !slices.Equal(apply, []string{"ADR-0001", "ADR-0002"}) {
		t.Errorf("the build applies %v", apply)
	}
}

// A factory-tuning ticket never proposes or touches an ADR.
func TestATuningTicketNeverProposesOrTouchesAnADR(t *testing.T) {
	f := newADRFx(t)
	f.p.Write(".factory/tickets/LOCAL-001.md", "---\nid: LOCAL-001\nstate: open\nlabels: [\"factory-tuning\"]\n---\n\n# Tune\n")
	msg, _ := f.p.Mach("intent", "adr-draft", ticketID, "--title", "Store invitations in SQLite").Refused("factory-tuning")
	adrLHas(t, msg, "A factory-tuning ticket never proposes an ADR")
	if err := os.WriteFile(f.work("docs", "adr", "0002-x.md"), []byte(adrLDoc("Sneaked in", "proposed")), 0o644); err != nil {
		t.Fatal(err)
	}
	adrLHas(t, f.refusedPlan(adrLProposing), "a factory-tuning ticket never proposes, changes or supersedes an ADR")
}

// An accepted ADR that governs a file the spec names is said while the spec is checked, with the way to settle it;
// a spec that names no governed file says nothing.
func TestAnADRGoverningAFileTheSpecNamesIsSaidAtGrooming(t *testing.T) {
	f := newADRFx(t)
	f.main("0001-use-python.md", strings.Replace(adrLPython, "path:app/**", "path:biome.json", 1))
	spec := f.work("specs", "slices", "SLICE-001-invite-teammate.md")
	original, err := os.ReadFile(spec)
	if err != nil {
		t.Fatal(err)
	}
	// validate says it in its words, as 0.38.1 printed it, which the product owner reads.
	validate := func() string {
		var out, errs bytes.Buffer
		code := cli.Run(context.Background(), f.p.Root, []string{"intent", "validate", ticketID, "--spec", "specs/slices/SLICE-001-invite-teammate.md"},
			cli.IO{Stdout: &out, Stderr: &errs, Stdin: strings.NewReader(""), Env: func(name string) string { return f.p.Env[name] }, Environ: f.p.Environ(),
				Now: f.p.Now, Dir: f.p.Dir})
		if code != 0 {
			t.Fatalf("validate ended with %d: %s%s", code, out.String(), errs.String())
		}
		return out.String()
	}
	if said := validate(); strings.Contains(said, "adr-names-file") {
		t.Errorf("a spec naming no governed file: %s", said)
	}
	named := strings.Replace(string(original), "found in docs/members-page.md.", "found in docs/members-page.md. The lint settings stay in biome.json.", 1)
	if err := os.WriteFile(spec, []byte(named), 0o644); err != nil {
		t.Fatal(err)
	}
	said := validate()
	adrLHas(t, said, "this spec names biome.json, which ADR-0001")
	adrLHas(t, said, "adr-exception LOCAL-001 --adr ADR-0001")
	ready := answer(f.p.Mach("intent", "finalize", ticketID, "--spec", "specs/slices/SLICE-001-invite-teammate.md"))
	hits, _ := ready["adrs_governing_named_files"].([]any)
	if len(hits) != 1 || s(hits[0].(map[string]any), "adr") != "ADR-0001" || flat(hits[0].(map[string]any)["files"]) != `["biome.json"]` {
		t.Errorf("finalize: %v", ready["adrs_governing_named_files"])
	}
}

// conflict records that the plan cannot follow ADR-0001.
func (f *adrFx) conflict() {
	f.t.Helper()
	got := answer(f.p.Mach("intent", "adr-conflict", ticketID, "--adr", "ADR-0001", "--reason", "The invitation worker must run inside the Go job runner."))
	if s(got, "status") != "STOPPED" {
		f.t.Fatalf("%v", got)
	}
}

// A plan that cannot follow an accepted ADR stops the ticket for an engineer, and check-plan refuses until one decides.
func TestAPlanThatCannotComplyStopsForAnEngineer(t *testing.T) {
	f := newADRFx(t)
	f.conflict()
	step := f.next()
	if s(step, "action") != "stop" || s(step, "needs") != "adr-decision" || s(step, "adr") != "ADR-0001" {
		t.Fatalf("%v", step)
	}
	adrLHas(t, s(step, "reason"), "The invitation worker must run inside the Go job runner.")
	adrLHas(t, f.refusedPlan(adrLPlanADR), "the plan cannot follow ADR-0001, as recorded")
}

// A conflict names an accepted ADR that exists, by its ID, and gives a reason.
func TestAConflictNeedsABindingADRAndAReason(t *testing.T) {
	f := newADRFx(t)
	long := strings.Repeat("x", 30)
	for _, c := range []struct{ adr, reason, code, want string }{
		{"ADR-0042", long, "adr-missing", "ADR-0042 does not exist"},
		{"ADR-0001", "too short", "reason-missing", "--reason must say"},
		{"adr 1", long, "adr-id-invalid", "is not an ADR ID"},
	} {
		msg, _ := f.p.Mach("intent", "adr-conflict", ticketID, "--adr", c.adr, "--reason", c.reason).Refused(c.code)
		adrLHas(t, msg, c.want)
	}
	if f.cell().ADRConflict != nil {
		t.Error("a refused conflict was recorded")
	}
}

// An exception is a person's act: refused inside a supervised execution, it clears the conflict, the plan goes on under
// it without naming the ADR, the builder is shown it, and it is recorded only before the ticket is planned.
func TestAnExceptionIsAPersonsActAndLetsThePlanGoOn(t *testing.T) {
	testkit.NeedsPython(t)
	f := newADRFx(t)
	f.conflict()
	args := []string{"intent", "adr-exception", ticketID, "--adr", "ADR-0001", "--by", "Dana Smith", "--reason", "The job runner is Go; this one worker may be Go."}
	f.p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	msg, _ := f.p.Mach(args...).Refused("person-only")
	adrLHas(t, msg, "Inside a supervised Factory execution nobody is here to decide")
	f.p.Env["MACH_EXECUTION_ID"] = ""
	if len(f.cell().ADRExceptions) != 0 {
		t.Fatal("an exception was recorded unattended")
	}
	if got := answer(f.p.Mach(args...)); got["conflict_cleared"] != true {
		t.Fatalf("%v", got)
	}
	if e := f.cell().ADRExceptions; len(e) != 1 || e[0].RecordedBy != "an agent, on the person's instruction in conversation" {
		t.Errorf("%+v", e)
	}
	if step := f.next(); s(step, "action") != "plan" {
		t.Fatalf("%v", step)
	}
	f.planned(adrLPlan) // the touch map falls under ADR-0001's globs; the exception carries it
	started := answer(f.p.Mach("build", "start", ticketID))
	exceptions, _ := started["adrs"].(map[string]any)["exceptions"].([]any)
	if len(exceptions) != 1 || s(exceptions[0].(map[string]any), "reason") != "The job runner is Go; this one worker may be Go." {
		t.Errorf("the builder is shown %v", started["adrs"])
	}
	msg, _ = f.p.Mach(args...).Refused("wrong-stage")
	adrLHas(t, msg, "is spec-ready")
}

// Planning again after a conflict needs the ADR superseded or changed on the main branch first.
func TestRePlanningNeedsTheADRSupersededFirst(t *testing.T) {
	f := newADRFx(t)
	f.conflict()
	replan := []string{"intent", "replan", ticketID, "--reason", "The engineer superseded the Python rule."}
	msg, _ := f.p.Mach(replan...).Refused("adr-unchanged")
	adrLHas(t, msg, "ADR-0001 is unchanged on the main branch and still accepted")
	f.main("0001-use-python.md", strings.Replace(adrLPython, "status: accepted", "status: superseded by ADR-0002", 1))
	f.main("0002-python-or-go.md", adrLDoc("Write services in Python or Go", "accepted", "path:app/**"))
	if got := answer(f.p.Mach(replan...)); s(got, "adr_now") != "now superseded" {
		t.Fatalf("%v", got)
	}
	if f.cell().ADRConflict != nil {
		t.Error("the conflict is still recorded")
	}
	if step := f.next(); s(step, "action") != "plan" {
		t.Fatalf("%v", step)
	}
	adrLHas(t, f.refusedPlan(adrLPlanADR), "'ADRs' names ADR-0001, which is superseded by ADR-0002")
	answer(f.check(strings.Replace(adrLPlanADR, "ADR-0001", "ADR-0002", 1)))
}

// An ADR accepted on the main branch after the ticket was planned is flagged in the step's digest and the status, and
// never blocks or re-plans it; a changed ADR is flagged as changed; nothing is flagged when nothing changed.
func TestAnADRDecidedAfterPlanningIsFlaggedAndNeverBlocks(t *testing.T) {
	testkit.NeedsPython(t)
	t.Run("accepted", func(t *testing.T) {
		f := newADRFx(t)
		f.planned(adrLPlanADR)
		f.main("0002-utc.md", adrLDoc("Store every time in UTC", "accepted"))
		audit(f.p)
		step := f.next()
		if s(step, "action") != "build" {
			t.Fatalf("%v", step)
		}
		adrLHas(t, s(step["digest"].(map[string]any), "adrs"), "ADR-0002 accepted after planning")
		rows, _ := answer(f.p.Mach("status"))["tickets"].([]any)
		if len(rows) == 0 {
			t.Fatal("no status row")
		}
		adrLHas(t, s(rows[0].(map[string]any), "adrs"), "ADR-0002 accepted after planning")
		answer(f.p.Mach("build", "start", ticketID))
		if got := adrLIDs(f.cell().ADRs.PlannedUnder); !slices.Equal(got, []string{"ADR-0000", "ADR-0001"}) {
			t.Errorf("re-planned: %v", got)
		}
	})
	t.Run("changed", func(t *testing.T) {
		f := newADRFx(t)
		f.planned(adrLPlanADR)
		f.main("0001-use-python.md", strings.Replace(adrLPython, "Plain text.", "Python 3.12 or later.", 1))
		audit(f.p)
		adrLHas(t, s(f.next()["digest"].(map[string]any), "adrs"), "ADR-0001 changed after planning")
	})
	t.Run("nothing", func(t *testing.T) {
		f := newADRFx(t)
		f.planned(adrLPlanADR)
		if d := f.next()["digest"].(map[string]any); d["adrs"] != nil {
			t.Errorf("flagged: %v", d["adrs"])
		}
	})
}

// adr list reads only: every ADR with its status and applies-to, the problems, and what is not committed.
func TestADRListReadsOnly(t *testing.T) {
	f := newADRFx(t)
	f.main("0002-broken.md", "---\nstatus: maybe\n---\n\n# Broken\n")
	f.p.Write("docs/adr/0003-draft.md", adrLDoc("A draft not committed", "proposed"))
	before := f.p.Git("status", "--porcelain")
	listed := answer(f.p.Mach("adr", "list"))
	var got []string
	for _, a := range listed["adrs"].([]any) {
		got = append(got, s(a.(map[string]any), "id"))
	}
	if !slices.Equal(got, []string{"ADR-0000", "ADR-0001", "ADR-0002", "ADR-0003"}) || listed["accepted"] != float64(2) {
		t.Fatalf("%v", listed)
	}
	adrs := listed["adrs"].([]any)
	if flat(adrs[1].(map[string]any)["applies_to"]) != `["path:app/**"]` || adrs[3].(map[string]any)["committed"] != false {
		t.Errorf("%v", adrs)
	}
	adrLHas(t, flat(listed["problems"]), "status 'maybe' is not one of")
	if flat(listed["uncommitted"]) != `["docs/adr/0003-draft.md"]` {
		t.Errorf("uncommitted %v", listed["uncommitted"])
	}
	if f.p.Git("status", "--porcelain") != before {
		t.Error("adr list changed the project")
	}
}

// adr new writes a proposed ADR in the project's own folder, numbered past one a ticket's branch has taken, and commits
// nothing; it is an engineer's act, and its fields are checked.
func TestADRNewWritesAProposedFileAndCommitsNothing(t *testing.T) {
	f := newADRFx(t)
	f.draft() // ADR-0002 is taken on the ticket's branch: the next one is 0003
	args := []string{"adr", "new", "--title", "Use PostgreSQL for invitations", "--context", "Invitations need durable storage.",
		"--decision", "PostgreSQL, because the team runs it already.", "--option", "PostgreSQL", "--option", "SQLite",
		"--consequence", "Good, because backups exist.", "--applies-to", "topic:database"}
	f.p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	f.p.Mach(args...).Refused("person-only")
	f.p.Env["MACH_EXECUTION_ID"] = ""
	written := answer(f.p.Mach(args...))
	if s(written, "id") != "ADR-0003" || s(written, "file") != "docs/adr/0003-use-postgresql-for-invitations.md" || written["committed"] != false {
		t.Fatalf("%v", written)
	}
	r := adr.Parse(f.p.Read(s(written, "file")), s(written, "file"))
	if r.StatusText() != "proposed" || !slices.Equal(r.AppliesTo, []string{"topic:database"}) || len(r.Problems) != 0 {
		t.Errorf("%+v", r)
	}
	adrLHas(t, f.p.Git("status", "--porcelain"), "?? docs/adr/0003-use-postgresql-for-invitations.md")
	f.p.Mach("adr", "new", "--title", "Short", "--context", "x", "--decision", "y").Refused("adr-title")
	msg, _ := f.p.Mach("adr", "new", "--title", "Use a bad applies-to", "--context", "Long enough context.", "--decision", "Long enough decision.",
		"--applies-to", "app:website").Refused("adr-applies-to")
	adrLHas(t, msg, "the app type must be one of")
}

// build does the plan's tasks honestly and finishes the build.
func (f *adrFx) build(from int) {
	f.t.Helper()
	for _, task := range tasks[from:] {
		put(f.t, f.p, task.files)
		answer(f.p.Mach("build", task.step, ticketID, task.task))
	}
	answer(f.p.Mach("build", "finish", ticketID))
}

// The build starts with the ADRs the plan applies, each with a file to read, and the build report lists them.
// (0.38.1's tests/test_adr.py BuildTest; the builder's refusals are in internal/station/build.)
func TestTheBuildReportListsTheADRsInForce(t *testing.T) {
	testkit.NeedsPython(t)
	f := newADRFx(t)
	f.planned(adrLPlanADR)
	started := answer(f.p.Mach("build", "start", ticketID))
	apply, _ := started["adrs"].(map[string]any)["apply"].([]any)
	if len(apply) != 1 || s(apply[0].(map[string]any), "id") != "ADR-0001" {
		t.Fatalf("apply %v", started["adrs"])
	}
	if info, err := os.Stat(s(apply[0].(map[string]any), "read")); err != nil || info.IsDir() {
		t.Errorf("the ADR to read is not a file: %v", apply[0])
	}
	f.build(0)
	var report struct {
		ADRs struct {
			InForce []struct {
				ID string `json:"id"`
			} `json:"in_force"`
			Exceptions []any `json:"exceptions"`
		} `json:"adrs"`
	}
	if err := store.Read(f.p.Path(".factory", "worktrees", ticketID, "build-report.json"), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.ADRs.InForce) != 1 || report.ADRs.InForce[0].ID != "ADR-0001" || report.ADRs.Exceptions == nil || len(report.ADRs.Exceptions) != 0 {
		t.Errorf("%+v", report.ADRs)
	}
}
