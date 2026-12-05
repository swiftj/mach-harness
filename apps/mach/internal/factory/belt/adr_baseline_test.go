package belt_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/factory/belt"
	"mach/internal/factory/intake/baseline"
	"mach/internal/issues/rules"
	"mach/internal/testkit"
)

// From 0.38.1's tests/test_adr_baseline.py: the stop before planning (StopTest), adr accept and the landing setting
// (AcceptTest), adr new --serves and adr list's flags (ServesTest), the architecture overview (OverviewTest), and adr
// new --baseline's design lines (DesignEvidenceTest). The belt's Needs.Baseline is joined here to the intake's
// baseline part as the program joins them (blNeeds), and `adr baseline` sits under the belt's adr group.

var blTopics = []string{"language", "framework", "storage", "testing", "deployment", "coding-standards"}

// blNeeds is the belt's needs with the ADR baseline joined to internal/factory/intake/baseline.
func blNeeds() belt.Needs {
	n := needs()
	n.Baseline = &belt.BaselineNeeds{
		Draft: func(c *cli.Call, topic string, decision int) (*belt.Drafted, error) {
			cfg, err := config.Load(c.Project)
			if err != nil {
				return nil, err
			}
			d, err := baseline.Draft(c, c.Project, cfg.ADR, topic, decision)
			if err != nil {
				return nil, err
			}
			return &belt.Drafted{Evidence: d.Evidence, OpenPoints: d.OpenPoints, AppliesTo: d.AppliesTo}, nil
		},
		Recorded: func(c *cli.Call, topic string, decision int, id, file string, _ *belt.Drafted) error {
			return baseline.Recorded(c.Project, topic, decision, id, file, c.Now())
		},
		PublishedNeeds: baseline.NeedsForADRs,
		OverviewNeeds:  baseline.OverviewNeeds,
		OverviewFacts:  baseline.OverviewFacts,
	}
	return n
}

// blOn puts the whole tree, the belt's commands and `adr baseline` on p.
func blOn(t *testing.T, p *testkit.Project) *testkit.Project {
	t.Helper()
	on(t, p, blNeeds())
	for _, c := range p.Root.Sub {
		if c.Name == "adr" {
			c.Sub = append(c.Sub, baseline.Commands(nil)[0].Sub...)
		}
	}
	return p
}

// blFresh is a new project with one commit, `.factory` ignored as the installed block ignores it.
func blFresh(t *testing.T) *testkit.Project {
	t.Helper()
	p := blOn(t, testkit.New(t))
	p.Write(".gitignore", ".factory/\n")
	p.Commit("first")
	return p
}

// blUncovered is the groomed 0.38.1 ticket in a project whose main branch has no baseline.
func blUncovered(t *testing.T) *testkit.Project {
	t.Helper()
	p := blOn(t, testkit.Fixture(t, "groomed"))
	p.Git("rm", "-q", "docs/adr/0000-test-project-baseline.md")
	p.Commit("No baseline")
	return p
}

// blDoc is an ADR as 0.38.1's tests/test_adr.py adr_text writes one; serves, when given, is its serves line.
func blDoc(title, status, serves string, applies ...string) string {
	head := []string{"---", "status: " + status, "date: 2026-11-01"}
	if len(applies) > 0 {
		head = append(head, "applies-to:")
		for _, a := range applies {
			head = append(head, "  - "+a)
		}
	}
	if serves != "" {
		head = append(head, "serves: "+serves)
	}
	return strings.Join(append(head, "---", "", "# "+title, "", "## Context and Problem Statement", "", "Plain text.", ""), "\n")
}

func blTopicItems(topics []string) []string {
	var out []string
	for _, t := range topics {
		out = append(out, "topic:"+t)
	}
	return out
}

// blCover commits an accepted ADR naming the topics.
func blCover(p *testkit.Project, topics ...string) {
	p.T.Helper()
	if len(topics) == 0 {
		topics = blTopics
	}
	p.Write("docs/adr/0005-baseline.md", blDoc("The project's basic technical decisions", "accepted", "", blTopicItems(topics)...))
	p.Commit("Baseline")
}

func blList(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

func blSHA(text string) string { sum := sha256.Sum256([]byte(text)); return hex.EncodeToString(sum[:]) }

// blBehindIs reports whether an overview state is exists/behind with no changes and no problem.
func blBehindIs(m map[string]any, exists, behind bool) bool {
	changes, _ := m["changes"].([]any)
	return m["exists"] == exists && m["behind"] == behind && changes != nil && len(changes) == 0 && m["problem"] == nil
}

func blMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

// The plan 0.38.1's planned fixture was checked with.
const blPlan = "# Plan: SLICE-001: Invite a teammate by email\n\n- **App type:** library\n- **Risk tier:** Medium\n" +
	"- **Contracts:** None. This sample changes no boundary.\n- **ADRs:** None.\n\n## Contracts\n\n- None.\n\n## Tasks\n\n" +
	"- [ ] T01 [test] Table-driven test of rules R1 to R5 — `tests/test_invite.py` (FR-01, FR-02, FR-03, FR-04, FR-05, FR-07, INV-01, INV-02, INV-04)\n" +
	"- [ ] T02 [impl] Invitation service — `app/invite.py` (FR-01, FR-02)\n" +
	"- [ ] T03 [test] Scenarios (AC-01, AC-02, AC-03, FR-06, FR-08, FR-09, INV-03)\n" +
	"- [ ] T04 [impl] Failure handling (FR-06, FR-08)\n" +
	"- [ ] T05 [docs] Describe invitations in the README (FR-01)\n\n" +
	"## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n| `tests/test_invite.py` | create | T01 |\n" +
	"| `app/invite.py` | create | T02, T04 |\n| `tests/test_scenarios.py` | create | T03 |\n| `README.md` | modify | T05 |\n\n" +
	"## Engineering decisions\n\n- None.\n"

// ---- StopTest ----

func TestASpecReadyTicketStopsBeforePlanningWithTheMissingTopics(t *testing.T) {
	t.Parallel()
	p := blUncovered(t)
	step := answer(p.Mach("next", ticketID))
	if s(step, "action") != "stop" || s(step, "needs") != "adr-baseline" || !slices.Equal(blList(step["missing_topics"]), blTopics) {
		t.Fatalf("%v %v %v", step["action"], step["needs"], step["missing_topics"])
	}
	if !strings.Contains(s(step, "reason"), "Missing: language (language and runtime); framework (framework and application type)") ||
		!strings.Contains(s(step, "command"), "adr baseline") {
		t.Fatalf("%s / %s", s(step, "reason"), s(step, "command"))
	}
	if needsPerson := s(blMap(step["digest"]), "needs_person"); !strings.Contains(needsPerson, "adr baseline") {
		t.Fatalf("%v", step["digest"])
	}
	status := answer(p.Mach("status"))
	tickets := status["tickets"].([]any)
	if s(blMap(tickets[0]), "needs") != "adr-baseline" {
		t.Fatalf("%v", tickets[0])
	}
	if !strings.Contains(s(blMap(status["digest"]), "adr_baseline"), "missing: language, framework, storage, testing, deployment, coding-standards") {
		t.Fatalf("%v", status["digest"])
	}
}

func TestClaimingThePlanStepAndCheckPlanAreRefusedUntilCovered(t *testing.T) {
	t.Parallel()
	p := blUncovered(t)
	msg, _ := p.Mach("intent", "claim", ticketID, "plan").Refused("adr-baseline-missing")
	if !strings.Contains(msg, "not all written down as accepted ADRs") || !strings.Contains(msg, "the contract engineer is not started") {
		t.Fatalf("%s", msg)
	}
	if p.Exists(".factory/worktrees/" + ticketID + "/claim.json") {
		t.Fatal("a claim was recorded")
	}
	p.Write(".factory/worktrees/"+ticketID+"/plan.md", blPlan)
	if msg, _ := p.Mach("intent", "check-plan", ticketID).Refused("adr-baseline-missing"); !strings.Contains(msg, "Missing: language") {
		t.Fatalf("%s", msg)
	}
	if got := cellOf(t, p, ticketID).Stage; got != "spec-ready" {
		t.Fatalf("%s", got)
	}

	blCover(p)
	if got := answer(p.Mach("next", ticketID)); s(got, "action") != "plan" {
		t.Fatalf("once covered: %v", got["action"])
	}
	p.Mach("intent", "claim", ticketID, "plan").OK()
	p.Mach("intent", "check-plan", ticketID).OK()
	if got := cellOf(t, p, ticketID).Stage; got != "planned" {
		t.Fatalf("%s", got)
	}
}

func TestGroomingAndAPlannedTicketAreNotHeld(t *testing.T) {
	t.Parallel()
	p := blUncovered(t)
	p.Write(".factory/tickets/LOCAL-002.md", "---\nid: LOCAL-002\nstate: open\nlabels: []\n---\n\n# A ticket\n")
	if got := answer(p.Mach("next", "LOCAL-002")); s(got, "action") != "groom" {
		t.Fatalf("grooming is not held: %v %v", got["action"], got["reason"])
	}

	planned := blOn(t, testkit.Fixture(t, "planned"))
	planned.Git("rm", "-q", "docs/adr/0000-test-project-baseline.md")
	planned.Commit("No baseline")
	audit(planned)
	if got := answer(planned.Mach("next", ticketID)); s(got, "action") != "build" || s(got, "stage") != "planned" {
		t.Fatalf("a planned ticket is not sent back: %v %v %v", got["action"], got["stage"], got["reason"])
	}
}

func TestFactoryTuningIsPlannedAndRepoHardeningIsHeld(t *testing.T) {
	t.Parallel()
	p := blUncovered(t)
	label := func(l string) {
		p.Write(".factory/tickets/"+ticketID+".md", "---\nid: "+ticketID+"\nstate: open\nlabels: ["+l+"]\n---\n\n# A ticket\n")
	}
	label("factory-tuning")
	if got := answer(p.Mach("next", ticketID)); s(got, "action") != "plan" {
		t.Fatalf("factory-tuning: %v %v", got["action"], got["needs"])
	}
	label("repo-hardening")
	if got := answer(p.Mach("next", ticketID)); s(got, "needs") != "adr-baseline" {
		t.Fatalf("repo-hardening: %v %v", got["action"], got["needs"])
	}
}

func TestAnExtendedListHoldsUntilItsTopicIsCoveredAndAnEmptyListHoldsNothing(t *testing.T) {
	t.Parallel()
	p := blUncovered(t)
	blCover(p)
	p.Record(".factory/config.json", map[string]any{"adr": map[string]any{"required_topics": append(slices.Clone(blTopics), "security")}})
	if got := answer(p.Mach("next", ticketID)); !slices.Equal(blList(got["missing_topics"]), []string{"security"}) {
		t.Fatalf("%v", got["missing_topics"])
	}
	p.Record(".factory/config.json", map[string]any{"adr": map[string]any{"required_topics": []string{}}})
	if got := answer(p.Mach("next", ticketID)); s(got, "action") != "plan" {
		t.Fatalf("%v", got["action"])
	}
}

func TestAMalformedADRNeverCoversAndIsReportedFirst(t *testing.T) {
	t.Parallel()
	p := blUncovered(t)
	p.Write("docs/adr/0005-broken.md", "---\nstatus: accepted\napplies-to: topic:Language\n---\n\n# Broken\n")
	p.Commit("Broken")
	if got := answer(p.Mach("next", ticketID)); s(got, "needs") != "adr-fix" {
		t.Fatalf("%v", got["needs"])
	}
	cfg, _ := config.Load(p.Dir)
	cov, err := adr.CoverageAt(context.Background(), p.Dir, cfg.ADR, "")
	if err != nil || !slices.Contains(cov.Missing, "language") {
		t.Fatalf("%v %v", err, cov.Missing)
	}
}

// ---- AcceptTest ----

func TestHowAcceptedDecisionsReachTheMainBranchIsAProjectSetting(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	p.Write("docs/adr/0001-python.md", blDoc("Python 3.12 and the standard library", "proposed", "", "topic:language"))
	landing := blMap(answer(p.Mach("adr", "baseline"))["landing"])
	if s(landing, "how") != "pull-request" || s(landing, "setting") != "adr.landing" || landing["problem"] != nil || !strings.Contains(s(landing, "needed_by_mach"), "no review") {
		t.Fatalf("%v", landing)
	}
	for _, tc := range []struct {
		value, how string
		problem    bool
	}{{"main", "main", false}, {"pull-request", "pull-request", false}, {"whatever", "pull-request", true}} {
		p.Record(".factory/config.json", map[string]any{"adr": map[string]any{"landing": tc.value}})
		got := blMap(answer(p.Mach("adr", "baseline"))["landing"])
		if s(got, "how") != tc.how || (got["problem"] != nil) != tc.problem {
			t.Errorf("%s: %v", tc.value, got)
		}
	}
	p.Record(".factory/config.json", map[string]any{"adr": map[string]any{"landing": "main"}})
	done := answer(p.Mach("adr", "accept", "ADR-0001", "--by", "Ana Silva"))
	if s(blMap(done["landing"]), "how") != "main" || done["committed"] != false {
		t.Fatalf("accept says how; it still commits nothing itself: %v", done)
	}
}

func TestAcceptSetsTheStatusNamesThePersonAndCommitsNothing(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	p.Write("docs/adr/0001-python.md", blDoc("Python 3.12 and the standard library", "proposed", "", "topic:language"))
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	p.Mach("adr", "accept", "ADR-0001", "--by", "Ana Silva").Refused("person-only")
	p.Env["MACH_EXECUTION_ID"] = ""
	head := p.Git("rev-parse", "HEAD")
	done := answer(p.Mach("adr", "accept", "ADR-0001", "--by", "Ana Silva"))
	if s(done, "status") != "ACCEPTED" || done["committed"] != false {
		t.Fatalf("%v", done)
	}
	text := p.Read("docs/adr/0001-python.md")
	if !strings.Contains(text, "status: accepted\ndecision-makers: Ana Silva\n") || !adr.Parse(text, "docs/adr/0001-python.md").Binding {
		t.Fatalf("%s", text)
	}
	if p.Git("rev-parse", "HEAD") != head {
		t.Fatal("something was committed")
	}
	cfg, _ := config.Load(p.Dir)
	missing := func() []string {
		cov, err := adr.CoverageAt(context.Background(), p.Dir, cfg.ADR, "")
		if err != nil {
			t.Fatal(err)
		}
		return cov.Missing
	}
	if !slices.Contains(missing(), "language") {
		t.Fatal("it binds only once committed")
	}
	p.Commit("accept")
	if slices.Contains(missing(), "language") {
		t.Fatal("committed, it covers language")
	}
}

func TestAcceptRefusesWhatIsNotReadyAndChangesNothing(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	day := p.Now()
	p.Write("docs/adr/0001-python.md", blDoc("Python 3.12 and the standard library", "proposed", "", "topic:language"))
	p.Write("docs/adr/0002-template.md", adr.Render(adr.Draft{Title: "Use something for storage", AppliesTo: []string{"topic:storage"}, Date: day}))
	p.Write("docs/adr/0003-open.md", adr.Render(adr.Draft{Title: "Deploy somewhere", AppliesTo: []string{"topic:deployment"}, Context: "Why now here.",
		Options: []string{"A"}, Decision: "Chosen here.", Consequences: []string{"Good."}, OpenPoints: []string{"Which region"}, Date: day}))
	p.Write("docs/adr/0004-done.md", blDoc("Already accepted", "accepted", "", "topic:testing"))
	names := []string{"0001-python.md", "0002-template.md", "0003-open.md", "0004-done.md"}
	before := map[string]string{}
	for _, n := range names {
		before[n] = p.Read("docs/adr/" + n)
	}
	for id, want := range map[string]string{"ADR-0002": "still holds a template comment", "ADR-0003": "still lists 1 open point(s)",
		"ADR-0004": "it is accepted, not proposed", "ADR-0009": "no such ADR"} {
		msg, _ := p.Mach("adr", "accept", "ADR-0001", id, "--by", "Ana").Refused("adr-not-accepted")
		if !strings.Contains(msg, want) || !strings.Contains(msg, "Nothing was accepted") {
			t.Errorf("%s: %s", id, msg)
		}
	}
	for _, n := range names {
		if p.Read("docs/adr/"+n) != before[n] {
			t.Errorf("%s changed", n)
		}
	}
}

// ---- ServesTest ----

func blNeed(id, kind, statement string, revision int, status string) rules.Need {
	n := rules.Need{NeedID: id, Kind: kind, Statement: statement, Why: "Because the product needs it.", Status: status, Revision: revision}
	if kind == "given" {
		by, on := "Head of IT", "2026-11-02"
		n.SaidBy, n.SaidOn = &by, &on
	}
	return n
}

// blPublish commits the technical needs file Product Studio writes for needs.
func blPublish(p *testkit.Project, needs ...rules.Need) {
	p.T.Helper()
	data, err := json.Marshal(map[string]any{"schema_version": 1, "revision": 3, "sha256": rules.NeedsSHA256(needs), "needs": needs, "none": []string{}})
	if err != nil {
		p.T.Fatal(err)
	}
	blPublishText(p, string(data))
}

func blPublishText(p *testkit.Project, text string) {
	p.T.Helper()
	p.Write(baseline.NeedsFile, text)
	p.Commit("needs")
}

var blNewArgs = []string{"adr", "new", "--title", "Keep orders in PostgreSQL", "--context", "Orders must be kept for years.",
	"--decision", "PostgreSQL, because it keeps orders safely."}

func TestADRNewServesWritesThePublishedRevision(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	blPublish(p, blNeed("TN-01", "data", "Orders are kept for seven years.", 2, "active"), blNeed("TN-04", "never", "Never charge twice.", 1, "active"))
	written := answer(p.Mach(append(slices.Clone(blNewArgs), "--serves", "TN-01", "--serves", "tn-04", "--serves", "TN-01", "--option", "PostgreSQL",
		"--option", "SQLite", "--consequence", "Good, because orders are kept for seven years.", "--applies-to", "topic:storage")...))
	if got := blList(written["serves"]); !slices.Equal(got, []string{"TN-01@2", "TN-04@1"}) {
		t.Fatalf("%v", got)
	}
	text := p.Read(s(written, "file"))
	rec := adr.Parse(text, s(written, "file"))
	if !strings.Contains(text, "serves: TN-01@2, TN-04@1\n") || rec.StatusText() != "proposed" || len(rec.Problems) != 0 {
		t.Fatalf("%v\n%s", rec.Problems, text)
	}
	listed := answer(p.Mach("adr", "list"))
	if flags, _ := listed["serves_flags"].([]any); len(flags) != 0 {
		t.Fatalf("%v", flags)
	}
	for _, row := range listed["adrs"].([]any) {
		if s(blMap(row), "id") == s(written, "id") {
			// Key order is free (CONVENTIONS.md): compared as values.
			var want any
			_ = json.Unmarshal([]byte(`[{"need_id":"TN-01","revision":2},{"need_id":"TN-04","revision":1}]`), &want)
			var got any
			_ = json.Unmarshal([]byte(flat(blMap(row)["serves"])), &got)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s", flat(blMap(row)["serves"]))
			}
		}
	}
}

func TestADRNewServesRefusalsWriteNothing(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	two := []string{"--option", "PostgreSQL", "--option", "SQLite"}
	refused := func(want string, extra ...string) {
		t.Helper()
		msg, _ := p.Mach(append(slices.Clone(blNewArgs), extra...)...).Refused("adr-serves")
		if !strings.Contains(msg, want) || !strings.Contains(msg, "nothing was written") {
			t.Errorf("%v: %s", extra, msg)
		}
	}
	refused("No technical needs are published on the main branch", append([]string{"--serves", "TN-01"}, two...)...)
	blPublish(p, blNeed("TN-01", "data", "Kept for seven years.", 1, "active"), blNeed("TN-02", "data", "Nothing personal.", 1, "retired"))
	refused("TN-09", append([]string{"--serves", "TN-09"}, two...)...)
	refused("TN-02", append([]string{"--serves", "TN-02"}, two...)...)
	if msg, _ := p.Mach(append(slices.Clone(blNewArgs), "--serves", "TN-01", "--option", "PostgreSQL")...).Refused("adr-serves"); !strings.Contains(msg, "two --option") {
		t.Errorf("%s", msg)
	}
	if msg, _ := p.Mach(append(slices.Clone(blNewArgs), "--serves", "TN-01")...).Refused("adr-serves"); !strings.Contains(msg, "two --option") {
		t.Errorf("%s", msg)
	}
	blPublishText(p, "{broken")
	refused("is not JSON", append([]string{"--serves", "TN-01"}, two...)...)
	if p.Exists("docs/adr") {
		t.Fatal("nothing was written")
	}
	if written := answer(p.Mach(blNewArgs...)); written["serves"] != nil {
		t.Fatalf("without --serves, one option or none is still fine: %v", written)
	}
}

func TestADRNewBaselineListsTheNeedsAndServesThem(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	blPublish(p, blNeed("TN-02", "data", "Orders are kept for seven years.", 1, "active"), blNeed("TN-06", "given", "The organisation runs everything on Azure.", 1, "active"))
	var a baseline.Answer
	p.Mach("adr", "baseline").OK().Into(&a)
	for _, row := range a.ToDraft {
		if row.Topic == "storage" && !row.FromProduct {
			t.Fatal("storage is from the product")
		}
	}
	point := "The organisation runs everything on Azure (said by Head of IT on 2026-11-02): confirm this still holds"
	written := answer(p.Mach("adr", "new", "--baseline", "storage", "--title", "Keep orders in a managed PostgreSQL", "--context", "The product keeps orders.",
		"--decision", "Managed PostgreSQL, so orders are kept for seven years.", "--option", "Managed PostgreSQL", "--option", "SQLite on the server",
		"--consequence", "Good, because orders survive for seven years.", "--serves", "TN-02", "--open-point", point))
	text := p.Read(s(written, "file"))
	for _, want := range []string{"serves: TN-02@1\n", "- need:TN-02 revision 1, technical need (data): Orders are kept for seven years.",
		"- need:TN-06 revision 1, technical need (given): said by Head of IT on 2026-11-02"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if got := adr.OpenPoints(text); !slices.Equal(got, []string{point}) {
		t.Errorf("%v", got)
	}
	if problems := adr.Parse(text, s(written, "file")).Problems; len(problems) != 0 {
		t.Errorf("%v", problems)
	}
}

func TestADRListFlagsADRsServingAnOlderRevisionOrARetiredOrMissingNeed(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	blPublish(p, blNeed("TN-01", "data", "Kept for ten years.", 2, "active"), blNeed("TN-02", "people", "Many.", 1, "retired"))
	for _, a := range []struct{ name, status, serves string }{{"0001-a.md", "accepted", "TN-01@1"}, {"0002-b.md", "proposed", "TN-02@1"},
		{"0003-c.md", "proposed", "TN-07@1"}, {"0004-d.md", "accepted", "TN-01@2"}, {"0005-e.md", "rejected", "TN-01@1"}} {
		p.Write("docs/adr/"+a.name, blDoc("Decision "+a.name[:4]+" here", a.status, a.serves))
	}
	var flags []string
	for _, f := range answer(p.Mach("adr", "list"))["serves_flags"].([]any) {
		flag := blMap(f)
		if s(flag, "say") == "" {
			t.Errorf("a flag says nothing: %v", flag)
		}
		flags = append(flags, s(flag, "id")+" "+s(flag, "need_id")+" "+s(flag, "change"))
	}
	if want := []string{"ADR-0001 TN-01 older-revision", "ADR-0002 TN-02 retired", "ADR-0003 TN-07 missing"}; !slices.Equal(flags, want) {
		t.Fatalf("%v", flags)
	}
	blPublishText(p, "{broken")
	listed := answer(p.Mach("adr", "list"))
	if got, _ := listed["serves_flags"].([]any); len(got) != 0 || !strings.Contains(s(listed, "needs_problem"), "is not JSON") {
		t.Fatalf("%v %v", listed["serves_flags"], listed["needs_problem"])
	}
}

// ---- DesignEvidenceTest: adr new --baseline lists the design's lines ----

func TestADRNewBaselineListsTheDesignLines(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	var doc strings.Builder
	for n := 1; n <= 120; n++ {
		fmt.Fprintf(&doc, "Line %d of the design.\n", n)
	}
	record := map[string]any{"schema_version": 1, "design_id": "DES-01", "file": "design.md", "sha256": blSHA(doc.String()), "lines": 120,
		"topics": map[string]any{"testing": map[string]any{"state": "partly", "lines": [][]int{{90, 95}}, "summary": "Every service has contract tests.",
			"missing": "Which runner, and where end-to-end tests live."}}, "other": []any{}, "conflicts": []any{}}
	data, _ := json.Marshal(record)
	p.Write("product/ready/DESIGN/DES-01/design.json", string(data))
	p.Write("product/ready/DESIGN/DES-01/design.md", doc.String())
	p.Commit("design")
	p.Mach("adr", "baseline").OK()
	written := answer(p.Mach("adr", "new", "--baseline", "testing", "--title", "Contract tests for every service", "--context", "The design asks for them.",
		"--decision", "Contract tests in every service, as the design says.", "--option", "Contract tests", "--option", "End-to-end only",
		"--open-point", "Which runner, and where end-to-end tests live"))
	want := "- design:DES-01 lines 90-95, brought-in design (partly): what is missing becomes an open point: Every service has contract tests. " +
		"Missing: Which runner, and where end-to-end tests live."
	if text := p.Read(s(written, "file")); !strings.Contains(text, want) {
		t.Fatalf("%s", text)
	}
}

// ---- OverviewTest ----

const (
	blContext = "A shop that takes orders from staff in 40 stores; its architecture is shaped by order safety and the warehouse link."
	blParts   = "flowchart LR\n  ui[Store app] --> api[Order service]\n  api --> db[(Orders)]"
	blFlow    = "sequenceDiagram\n  participant S as Store app\n  participant O as Order service\n  S->>O: place order\n  O-->>S: confirmed"
)

func blADR(p *testkit.Project, name, title, status, serves string, commit bool, applies ...string) {
	p.T.Helper()
	p.Write("docs/adr/"+name, blDoc(title, status, serves, applies...))
	if commit {
		p.Commit(name)
	}
}

func blOverview(p *testkit.Project, args ...string) map[string]any {
	p.T.Helper()
	return answer(p.Mach(append([]string{"adr", "overview"}, args...)...))
}

func blWrite(p *testkit.Project, parts, flow string, args ...string) *testkit.Ran {
	p.T.Helper()
	return p.Mach(append([]string{"adr", "overview", "--context", blContext, "--parts", parts, "--data-flow", flow}, args...)...)
}

func TestTheOverviewsReadFormReportsWhatItIsBuiltFrom(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	empty := blOverview(p)
	if empty["reads_only"] != true || len(empty["adrs"].([]any)) != 0 || blMap(empty["overview"])["exists"] != false ||
		!strings.Contains(s(empty, "next"), "no accepted or proposed ADR") {
		t.Fatalf("%v", empty)
	}
	blPublish(p, blNeed("TN-01", "data", "Orders are kept for seven years.", 2, "active"), blNeed("TN-06", "given", "The organisation runs everything on Azure.", 1, "active"))
	var doc strings.Builder
	for n := 1; n <= 20; n++ {
		fmt.Fprintf(&doc, "Line %d.\n", n)
	}
	data, _ := json.Marshal(map[string]any{"schema_version": 1, "design_id": "DES-01", "file": "design.md", "sha256": blSHA(doc.String()), "lines": 20,
		"topics": map[string]any{"deployment": map[string]any{"state": "silent"}}, "other": []any{}, "conflicts": []any{}})
	p.Write("product/ready/DESIGN/DES-01/design.json", string(data))
	p.Write("product/ready/DESIGN/DES-01/design.md", doc.String())
	p.Commit("design")
	blADR(p, "0001-orders-in-postgresql.md", "Keep orders in PostgreSQL", "accepted", "TN-01@2", true, "topic:storage")
	blADR(p, "0003-rejected.md", "Use a spreadsheet", "rejected", "", true, "topic:storage")
	blADR(p, "0002-python.md", "Write it in Python", "proposed", "", false, "topic:language")
	shown := blOverview(p)
	var rows []string
	for _, r := range shown["adrs"].([]any) {
		row := blMap(r)
		rows = append(rows, fmt.Sprintf("%s %s %v %v %v", s(row, "id"), s(row, "status"), row["topics"], row["serves"], row["committed"]))
	}
	if want := []string{"ADR-0001 accepted [storage] [TN-01@2] true", "ADR-0002 proposed [language] [] false"}; !slices.Equal(rows, want) {
		t.Fatalf("%v", rows)
	}
	var needIDs, designIDs []string
	for _, n := range shown["needs"].([]any) {
		needIDs = append(needIDs, s(blMap(n), "need_id"))
	}
	for _, d := range shown["designs"].([]any) {
		designIDs = append(designIDs, s(blMap(d), "design_id"))
	}
	if !slices.Equal(needIDs, []string{"TN-01", "TN-06"}) || !slices.Equal(designIDs, []string{"DES-01"}) {
		t.Fatalf("%v %v", needIDs, designIDs)
	}
	if s(shown, "file") != adr.DefaultOverview || shown["setting_problem"] != nil || !blBehindIs(blMap(shown["overview"]), false, false) {
		t.Fatalf("%v %v %s", shown["file"], shown["setting_problem"], flat(shown["overview"]))
	}
	if !strings.Contains(s(shown, "next"), "Offer to write") || p.Exists(adr.DefaultOverview) {
		t.Fatal("the read form offers to write and writes nothing")
	}
}

func TestTheWrittenOverviewHasItsFixedPartsAndCommitsAndAcceptsNothing(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	blPublish(p, blNeed("TN-01", "data", "Orders are kept for seven years.", 2, "active"), blNeed("TN-06", "given", "The organisation runs everything on Azure.", 1, "active"))
	blADR(p, "0001-orders-in-postgresql.md", "Keep orders in PostgreSQL | managed", "accepted", "TN-01@2", true, "topic:storage")
	blADR(p, "0002-python.md", "Write it in Python", "proposed", "", false, "topic:language")
	blADR(p, "0003-search.md", "Search is its own service", "proposed", "", true)
	head := p.Git("rev-parse", "HEAD")
	written := answer(blWrite(p, blParts, blFlow, "--note", "Drawn from the ADRs on 2026-11-21."))
	if s(written, "status") != "WRITTEN" || s(written, "file") != adr.DefaultOverview || written["committed"] != false || len(written["accepted"].([]any)) != 0 {
		t.Fatalf("%v", written)
	}
	var from []string
	for _, w := range written["written_from"].([]any) {
		from = append(from, s(blMap(w), "id"))
	}
	if !slices.Equal(from, []string{"ADR-0001", "ADR-0002", "ADR-0003"}) {
		t.Fatalf("%v", from)
	}
	text := p.Read(adr.DefaultOverview)
	lines := strings.Split(text, "\n")
	if !regexp.MustCompile(`^<!-- mach:overview written-from: ADR-0001@[0-9a-f]{16} ADR-0002@[0-9a-f]{16} ADR-0003@[0-9a-f]{16} -->$`).MatchString(lines[0]) ||
		lines[2] != "# Architecture overview" || !strings.Contains(lines[4], "docs/adr") {
		t.Fatalf("%s", text)
	}
	for _, want := range []string{"## Context\n\n" + blContext + "\n",
		"## What the product needs\n\n- **TN-01** (data, revision 2): Orders are kept for seven years.\n" +
			"- **TN-06** (given, revision 1): The organisation runs everything on Azure. (said by Head of IT on 2026-11-02)\n",
		"## The parts and how they connect\n\n```mermaid\n" + blParts + "\n```\n", "## How data moves\n\n```mermaid\n" + blFlow + "\n```\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	_, after, _ := strings.Cut(text, "## Decisions by topic\n\n")
	table, _, _ := strings.Cut(after, "\n\n")
	if rows := strings.Split(table, "\n"); len(rows) < 3 || !slices.Equal(rows[2:], []string{"| language | ADR-0002 | Write it in Python | proposed | - |",
		"| storage | ADR-0001 | Keep orders in PostgreSQL \\| managed | accepted | TN-01@2 |", "| other | ADR-0003 | Search is its own service | proposed | - |"}) {
		t.Errorf("%q", table)
	}
	if !strings.HasSuffix(text, "## Notes\n\nDrawn from the ADRs on 2026-11-21.\n") || len(adr.DiagramProblems(text, "overview")) != 0 {
		t.Errorf("%s", text)
	}
	if !strings.Contains(p.Read("docs/adr/0002-python.md"), "status: proposed") || p.Git("rev-parse", "HEAD") != head {
		t.Fatal("something was accepted or committed")
	}
	if read := blOverview(p); blMap(read["overview"])["behind"] != false || !strings.Contains(s(read, "next"), "up to date") {
		t.Fatalf("%v %v", read["overview"], read["next"])
	}
}

func TestTheOverviewIsBehindWhenAnADRIsAcceptedAddedOrSuperseded(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	blADR(p, "0001-orders.md", "Keep orders in PostgreSQL", "proposed", "", true, "topic:storage")
	blADR(p, "0002-python.md", "Write it in Python", "accepted", "", true, "topic:language")
	blWrite(p, blParts, blFlow).OK()
	if blMap(blOverview(p)["overview"])["behind"] != false {
		t.Fatal("behind right after writing")
	}
	blADR(p, "0001-orders.md", "Keep orders in PostgreSQL", "accepted", "", true, "topic:storage")
	if got := flat(blMap(blOverview(p)["overview"])["changes"]); got != `[{"change":"changed","id":"ADR-0001"}]` {
		t.Fatalf("%s", got)
	}
	blADR(p, "0003-go.md", "Write it in Go", "accepted", "", true, "topic:language")
	blADR(p, "0002-python.md", "Write it in Python", "superseded by ADR-0003", "", true, "topic:language")
	state := blOverview(p)
	if blMap(state["overview"])["behind"] != true || !strings.Contains(s(state, "next"), "behind") ||
		flat(blMap(state["overview"])["changes"]) != `[{"change":"changed","id":"ADR-0001"},{"change":"gone","id":"ADR-0002"},{"change":"added","id":"ADR-0003"}]` {
		t.Fatalf("%v", state["overview"])
	}
	blWrite(p, blParts, blFlow).OK()
	if blMap(blOverview(p)["overview"])["behind"] != false {
		t.Fatal("behind after writing again")
	}
	_, rest, _ := strings.Cut(p.Read(adr.DefaultOverview), "\n")
	p.Write(adr.DefaultOverview, rest)
	got := blMap(blOverview(p)["overview"])
	if got["behind"] != true || len(got["changes"].([]any)) != 0 || !strings.Contains(fmt.Sprint(got["problem"]), "no single marker") {
		t.Fatalf("%v", got)
	}
}

func TestOverviewDiagramAndContentRefusalsWriteNothing(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	blADR(p, "0001-python.md", "Write it in Python", "accepted", "", true, "topic:language")
	var many strings.Builder
	many.WriteString("flowchart LR")
	for n := range 45 {
		fmt.Fprintf(&many, "\n  a%d --> b%d", n, n)
	}
	for _, tc := range []struct{ want, parts, flow string }{
		{"--parts opens with 'sequenceDiagram'", blFlow, blFlow},
		{"--data-flow opens with 'erDiagram'", blParts, "erDiagram\n  ORDER ||--o{ LINE : has"},
		{"carries a click action", blParts + "\n  click api callback", blFlow},
		{"carries a link", blParts, blFlow + "\n  Note over S: see https://example.com"},
		{"without the ``` lines", "```mermaid\n" + blParts + "\n```", blFlow},
		{"at most 40 are allowed", many.String(), blFlow},
	} {
		if msg, _ := blWrite(p, tc.parts, tc.flow).Refused("adr-diagram"); !strings.Contains(msg, tc.want) {
			t.Errorf("%s: %s", tc.want, msg)
		}
	}
	if msg, _ := p.Mach("adr", "overview", "--context", blContext, "--parts", blParts).Refused("adr-overview"); !strings.Contains(msg, "needs --data-flow") {
		t.Errorf("%s", msg)
	}
	if msg, _ := p.Mach("adr", "overview", "--note", "Just a note.").Refused("adr-overview"); !strings.Contains(msg, "with no content, adr overview only reads") {
		t.Errorf("%s", msg)
	}
	if msg, _ := p.Mach("adr", "overview", "--context", blContext+" <!-- mach:overview written-from: -->", "--parts", blParts, "--data-flow", blFlow).Refused("adr-overview"); !strings.Contains(msg, "no HTML comments") {
		t.Errorf("%s", msg)
	}
	if p.Exists(adr.DefaultOverview) {
		t.Fatal("a refusal wrote the overview")
	}
}

func TestNoADRToMapAndASupervisedExecutionAreRefused(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	if msg, _ := blWrite(p, blParts, blFlow).Refused("adr-overview"); !strings.Contains(msg, "no accepted or proposed ADR to map") {
		t.Fatalf("%s", msg)
	}
	blADR(p, "0001-python.md", "Write it in Python", "accepted", "", true, "topic:language")
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	if msg, _ := blWrite(p, blParts, blFlow).Refused("person-only"); !strings.Contains(msg, "a supervised execution does not") {
		t.Fatalf("%s", msg)
	}
	if p.Exists(adr.DefaultOverview) || blOverview(p)["reads_only"] != true {
		t.Fatal("the read form reads, supervised or not, and nothing was written")
	}
}

func TestTheOverviewSettingMovesItAndABadSettingIsRefused(t *testing.T) {
	t.Parallel()
	p := blFresh(t)
	blADR(p, "0001-python.md", "Write it in Python", "accepted", "", true, "topic:language")
	p.Record(".factory/config.json", map[string]any{"adr": map[string]any{"overview": "docs/design/map.md"}})
	if s(blOverview(p), "file") != "docs/design/map.md" || s(answer(blWrite(p, blParts, blFlow)), "file") != "docs/design/map.md" || !p.Exists("docs/design/map.md") {
		t.Fatal("adr.overview does not move it")
	}
	// A number in the setting is the settings reader's to refuse (internal/config); these are adr.overview's own checks.
	for _, value := range []string{"../outside.md", ".factory/overview.md", "docs/adr/overview.md", "docs/overview.txt", "/tmp/o.md", ""} {
		p.Record(".factory/config.json", map[string]any{"adr": map[string]any{"overview": value}})
		if got := fmt.Sprint(blOverview(p)["setting_problem"]); !strings.Contains(got, "adr.overview in .factory/config.json") {
			t.Errorf("%q: %s", value, got)
		}
		if msg, _ := blWrite(p, blParts, blFlow).Refused("adr-setting"); !strings.Contains(msg, "adr.overview in .factory/config.json") {
			t.Errorf("%q: %s", value, msg)
		}
	}
	if p.Exists(adr.DefaultOverview) {
		t.Fatal("a bad setting wrote the default file")
	}
}
