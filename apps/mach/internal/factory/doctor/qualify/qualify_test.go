package qualify

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/station/merge/record"
	"mach/internal/store"
	"mach/internal/testkit"
)

// The tests hand a slice to the Factory the way the line leaves it: its spec on main, a ticket's branch with the work
// and the change record committed alone on top of the approved commit, merged into main, and the archive the cleanup
// station would leave. The suite is a real command run on a clean tree of the release commit.

const specFile = "specs/slices/SLICE-001-invite-teammate.md"

func fixtureSpec(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testkit", "fixtures", "merged", filepath.FromSlash(specFile)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// world is a scratch project with the release's moving parts: the intake ledger and the epic's issue, as stand-ins.
type world struct {
	t      *testing.T
	p      *testkit.Project
	ledger map[string]Slice
	epic   func(number int64, release, commit string) *issues.EpicCheck
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()
	w := &world{t: t, p: testkit.New(t), ledger: map[string]Slice{}}
	w.p.Write(specFile, fixtureSpec(t))
	w.p.Write("ok.txt", "ok\n")
	w.p.Git("add", specFile, "ok.txt")
	w.p.Git("commit", "-q", "-m", "a spec and a suite")
	w.configure(nil)
	w.p.Root = &cli.Command{Name: "mach", Sub: Commands(w.needs())}
	return w
}

func (w *world) needs() Needs {
	return Needs{
		Integration: func(ctx context.Context, project string, cfg *config.Config) (Integration, error) {
			return Integration{Branch: "main", Commit: w.p.Git("rev-parse", "main")}, nil
		},
		Ledger:     func(string) (map[string]Slice, error) { return w.ledger, nil },
		WorkStatus: func(context.Context, string, string, string, int) string { return "building" },
		EpicCheck: func(_ context.Context, _ string, _ func(string) string, _ time.Time, number int64, release, commit string) *issues.EpicCheck {
			if w.epic == nil {
				return nil
			}
			return w.epic(number, release, commit)
		},
	}
}

// configure writes the settings: the suite, and release.<name> as given.
func (w *world) configure(release map[string]string) {
	settings := map[string]any{"audit": map[string]any{"commands": map[string]string{"test": "sh -c 'test -f ok.txt'"}}}
	if release != nil {
		settings["release"] = release
	}
	w.p.Record(".factory/config.json", settings)
}

func (w *world) withIntegration() {
	w.configure(map[string]string{"integration_command": "sh -c 'test -f ok.txt'"})
}

func (w *world) head() string { return w.p.Git("rev-parse", "HEAD") }

// land is one ticket through the line.
type land struct {
	ticket, slice string
	verdict       string
	outcome       string
	blockers      []map[string]any
	exceptions    []map[string]any
	humanRequired bool
	contract      [2]string
	noArchive     bool // cleanup kept no archive: a run record naming none
	issue         *int64
	epicID        string
	revision      int
	dependsOn     []string
}

func (w *world) land(o land) string {
	t, p := w.t, w.p
	t.Helper()
	if o.ticket == "" {
		o.ticket = "LOCAL-001"
	}
	if o.slice == "" {
		o.slice = "SLICE-001"
	}
	if o.verdict == "" {
		o.verdict = "PASS"
	}
	if o.outcome == "" {
		o.outcome = "APPROVED"
	}
	if o.revision == 0 {
		o.revision = 1
	}
	p.Git("checkout", "-q", "-b", "feature/"+o.ticket)
	p.Write("t-"+strings.ToLower(o.ticket)+".txt", "built\n")
	contracts := []string{}
	if o.contract[0] != "" {
		p.Write(o.contract[0], o.contract[1])
		contracts = append(contracts, o.contract[0])
	}
	p.Git("add", "-A", ".", ":!.factory")
	p.Git("commit", "-q", "-m", "build "+o.ticket)
	approved := w.head()
	specPath := specFile
	if o.slice != "SLICE-001" {
		specPath = "specs/slices/" + o.slice + "-invite-teammate.md"
	}
	text, _ := withoutHeader(p.Read(specPath))
	evidence := map[string]string{}
	checks := map[string]any{}
	files := []any{}
	for n := 1; n <= 3; n++ {
		name := fmt.Sprintf("ac-%d.log", n)
		evidence[name] = fmt.Sprintf("AC-0%d proven\n", n)
		checks[fmt.Sprintf("AC-0%d", n)] = map[string]any{"result": "pass", "note": nil, "evidence": []string{name}}
		files = append(files, map[string]any{"file": name, "sha256": digest([]byte(evidence[name]))})
	}
	exceptions := []any{}
	for _, e := range o.exceptions {
		e["head"] = approved
		exceptions = append(exceptions, e)
	}
	blockers := []any{}
	for _, b := range o.blockers {
		item := map[string]any{"round": 1, "class": nil}
		for k, v := range b {
			item[k] = v
		}
		blockers = append(blockers, item)
	}
	var issue any
	if o.issue != nil {
		issue = *o.issue
	}
	var epicID any
	if o.epicID != "" {
		epicID = o.epicID
	}
	if o.dependsOn == nil {
		o.dependsOn = []string{}
	}
	facts := map[string]any{
		"version": 2, "ticket_id": o.ticket, "slice_id": o.slice, "revision": o.revision, "epic_id": epicID, "issue": issue,
		"depends_on": o.dependsOn, "spec": map[string]any{"path": specPath, "sha256": digest([]byte(text))}, "contracts": contracts,
		"commits":      map[string]any{"approved": approved, "base": approved, "revalidated": nil},
		"verification": map[string]any{"status": o.verdict, "head": approved, "checks": checks, "checks_recorded": 3, "evidence_files": files},
		"review": map[string]any{"outcome": o.outcome, "round": 1, "risk": "Medium", "head": approved, "blockers": len(o.blockers),
			"human_approval_required": o.humanRequired, "human_approval": nil, "exceptions": exceptions},
		"blockers": blockers, "blockers_recorded": len(blockers),
	}
	data, err := json.Marshal(facts, json.Deterministic(true), jsontext.WithIndent(" "))
	if err != nil {
		t.Fatal(err)
	}
	recordPath := "docs/changes/" + o.ticket + ".md"
	p.Write(recordPath, "# Change record: "+o.ticket+"\n\n"+record.FactsHeading+"\n\n"+record.FactsMark+"\n```json\n"+string(data)+"\n```\n")
	p.Git("add", recordPath)
	p.Git("commit", "-q", "-m", "Change record for "+o.ticket)
	p.Git("checkout", "-q", "main")
	p.Git("merge", "-q", "--no-ff", "-m", "Merge feature/"+o.ticket, "feature/"+o.ticket)
	p.Git("branch", "-q", "-D", "feature/"+o.ticket)
	merged := w.head()

	run := map[string]any{"record_version": 2, "ticket_id": o.ticket, "outcome": "merged", "archive": nil,
		"integration": map[string]any{"approved_commit": approved, "merge_commit": merged, "method": "local"}}
	if !o.noArchive {
		name := ".factory/archive/" + o.ticket + ".tar.gz"
		w.archive(name, o.ticket, evidence)
		run["archive"] = name
	}
	if err := os.MkdirAll(p.Path(".factory", "archive"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(p.Path(".factory", "archive", "runs.jsonl"), run); err != nil {
		t.Fatal(err)
	}
	return merged
}

func (w *world) archive(name, ticket string, evidence map[string]string) {
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	tw := tar.NewWriter(z)
	keys := make([]string, 0, len(evidence))
	for k := range evidence {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		body := []byte(evidence[k])
		_ = tw.WriteHeader(&tar.Header{Name: ticket + "/evidence/" + k, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(body)
	}
	tw.Close()
	z.Close()
	w.p.Write(name, buf.String())
}

func (w *world) scan(commit string, findings []map[string]any, drop []string, extra map[string]any) {
	report := map[string]any{"tool": "scanner", "version": "8.18.0", "commit": commit, "exit_code": 0, "scanned": 12,
		"scanned_at": "2026-11-14T10:00:00Z", "findings": findings}
	if findings == nil {
		report["findings"] = []any{}
	}
	for k, v := range extra {
		report[k] = v
	}
	for _, k := range drop {
		delete(report, k)
	}
	w.p.Record(".factory/release/scans/scanner.json", report)
}

func (w *world) qualify(args ...string) *Result {
	w.t.Helper()
	var r Result
	w.p.Mach(append([]string{"release", "qualify"}, args...)...).OK().Into(&r)
	return &r
}

func (w *world) readiness(id string) *Readiness {
	w.t.Helper()
	var r Readiness
	if err := store.Read(w.p.Path(".factory", "release", id, "readiness.json"), &r); err != nil {
		w.t.Fatal(err)
	}
	return &r
}

func checksOf(r *Readiness) map[string]*Check {
	out := map[string]*Check{}
	for _, c := range r.Checks {
		out[c.ID] = c
	}
	return out
}

func eq[T comparable](t *testing.T, got, want T, what string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

// ---- OutcomeTest ----

func TestQualifiedAndByteIdentical(t *testing.T) {
	w := newWorld(t)
	commit := w.land(land{})
	w.withIntegration()
	w.scan(commit, nil, nil, nil)
	first := w.qualify("SLICE-001", "--release", "r1")
	eq(t, first.Outcome, Qualified, "outcome")
	eq(t, first.Commit, commit, "commit")
	eq(t, first.Released, false, "released")
	path := w.p.Path(".factory", "release", "r1", "readiness.json")
	before, _ := os.ReadFile(path)
	runBefore := w.p.Read(".factory/release/r1/run.json")
	w.qualify("SLICE-001", "--release", "r1")
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Error("the same inputs did not give the same bytes")
	}
	if !strings.Contains(runBefore, "evaluated_at") || strings.Contains(string(after), "evaluated_at") {
		t.Error("the time belongs in run.json and never in the decision")
	}
	data := w.readiness("r1")
	eq(t, data.SchemaVersion, 3, "schema_version")
	if data.Scope.Epic != nil || !slices.Equal(data.Scope.Slices, []string{"SLICE-001"}) {
		t.Errorf("scope: %+v", data.Scope)
	}
	row := data.Slices[0]
	eq(t, *row.TicketID, "LOCAL-001", "ticket")
	eq(t, row.Integration.Status, "integrated", "integration")
	eq(t, *row.Verification.Verdict, "PASS", "verdict")
	eq(t, *row.Review.Decision, "APPROVED", "review")
	if !strings.Contains(*row.Integration.EstablishedBy, "merge-base --is-ancestor") {
		t.Error(*row.Integration.EstablishedBy)
	}
	var got []string
	for _, s := range data.AcceptanceScenarios {
		got = append(got, s.ScenarioID+":"+s.Status)
	}
	if !slices.Equal(got, []string{"AC-01:pass", "AC-02:pass", "AC-03:pass"}) {
		t.Errorf("scenarios: %v", got)
	}
	eq(t, data.Commands["test_suite"].Status, "pass", "suite")
	if !slices.Equal(data.NotAssessed, []string{"performance"}) {
		t.Errorf("not assessed: %v", data.NotAssessed)
	}
	eq(t, data.OutcomeSummary, "qualified; not assessed: performance (not configured)", "summary")
	eq(t, first.OutcomeSummary, data.OutcomeSummary, "answer's summary")
	eq(t, data.ProductAcceptance.Decision, "not_recorded", "a passing release is never accepted by itself")
}

func TestAMissingCheckIsIncompleteNeverAPass(t *testing.T) {
	w := newWorld(t)
	w.land(land{})
	result := w.qualify("SLICE-001")
	eq(t, result.Outcome, Incomplete, "outcome")
	data := w.readiness(result.ReleaseID)
	checks := checksOf(data)
	eq(t, checks["integration_tests"].Status, "not_configured", "integration tests")
	eq(t, checks["security.scan"].Status, "not_run", "scan")
	if !slices.Equal(data.Incomplete, []string{"integration_tests", "security.scan"}) {
		t.Errorf("incomplete: %v", data.Incomplete)
	}
	eq(t, result.OutcomeSummary, "incomplete; not assessed: integration_tests (not configured), performance (not configured), "+
		"security.scan (not run: no scanner report for this commit)", "the outcome line names every check not shown")
}

func TestAScannerThatFailedOrScannedNothingIsNotRun(t *testing.T) {
	w := newWorld(t)
	commit := w.land(land{})
	w.withIntegration()
	for _, c := range []struct {
		extra  map[string]any
		reason string
	}{{map[string]any{"exit_code": 128}, "exited with code 128"}, {map[string]any{"scanned": 0}, "scanned no sources"},
		{map[string]any{"error": "no package sources found"}, "reported an error"}} {
		w.scan(commit, nil, nil, c.extra)
		result := w.qualify("SLICE-001", "--release", "r1")
		check := checksOf(w.readiness("r1"))["security.scan.scanner"]
		eq(t, result.Outcome, Incomplete, c.reason)
		eq(t, check.Status, "not_run", c.reason)
		if !strings.Contains(check.Detail, c.reason) || !slices.Contains(result.Incomplete, "security.scan.scanner") {
			t.Errorf("%s: %s", c.reason, check.Detail)
		}
	}
	w.scan(commit, nil, nil, map[string]any{"exit_code": 1}) // findings found, sources scanned: a real result
	eq(t, w.qualify("SLICE-001", "--release", "r1").Outcome, Qualified, "exit code 1 is a result")
}

func TestAReportWithoutTheFactsIsNotEvidence(t *testing.T) {
	w := newWorld(t)
	commit := w.land(land{})
	w.withIntegration()
	for _, field := range []string{"version", "exit_code", "scanned", "scanned_at"} {
		w.scan(commit, nil, []string{field}, nil)
		result := w.qualify("SLICE-001", "--release", "r1")
		check := checksOf(w.readiness("r1"))["security.scan.scanner"]
		eq(t, check.Status, "not_run", field)
		eq(t, result.Outcome, Incomplete, field)
		if !strings.Contains(result.OutcomeSummary, "security.scan.scanner (not run: report lacks "+field+")") {
			t.Errorf("%s: %s", field, result.OutcomeSummary)
		}
	}
}

func TestAFailingSuiteBlocks(t *testing.T) {
	w := newWorld(t)
	w.land(land{})
	w.p.Git("rm", "-q", "ok.txt")
	w.p.Git("commit", "-q", "-m", "break the suite")
	w.withIntegration()
	w.scan(w.head(), nil, nil, nil)
	result := w.qualify("SLICE-001")
	eq(t, result.Outcome, Blocked, "outcome")
	if !slices.Contains(result.UnresolvedBlockers, "suite") {
		t.Errorf("blockers: %v", result.UnresolvedBlockers)
	}
	if !w.p.Exists(".factory/release/" + result.ReleaseID + "/logs/test-suite.log") {
		t.Error("the suite's log is kept")
	}
}

func TestASuiteThatCannotRunIsNotRun(t *testing.T) {
	w := newWorld(t)
	w.land(land{})
	w.p.Record(".factory/config.json", map[string]any{"audit": map[string]any{"commands": map[string]string{"test": "no-such-runner-xyz"}}})
	result := w.qualify("SLICE-001")
	eq(t, checksOf(w.readiness(result.ReleaseID))["suite"].Status, "not_run", "suite")
	eq(t, result.Outcome, Incomplete, "outcome")
}

func TestFailedVerificationAndOpenBlockersBlock(t *testing.T) {
	w := newWorld(t)
	commit := w.land(land{verdict: "FAIL_WITH_EVIDENCE",
		blockers: []map[string]any{{"reviewer": "security", "rule": "INV-01", "title": "retries are unbounded", "file": "a.py"}}})
	w.withIntegration()
	w.scan(commit, []map[string]any{{"id": "X-1", "severity": "high", "title": "bad"}}, nil, nil)
	data := w.readiness(w.qualify("SLICE-001", "--release", "r2").ReleaseID)
	eq(t, data.Outcome, Blocked, "outcome")
	for _, id := range []string{"slice.SLICE-001.verification", "blocker.SLICE-001.r1.1", "security.scan.scanner"} {
		if !slices.Contains(data.UnresolvedBlockers, id) {
			t.Errorf("%s not blocking: %v", id, data.UnresolvedBlockers)
		}
	}
	eq(t, *data.Security.OpenReviewBlockers[0].Title, "retries are unbounded", "open blocker")
}

func TestWorkNotIntegratedIsNotQualified(t *testing.T) {
	w := newWorld(t)
	w.ledger["SLICE-001"] = Slice{SpecSHA256: "x", DispatchedAt: ptr("2026-12-01T00:00:00+00:00"), TicketID: ptr("LOCAL-001")}
	data := w.readiness(w.qualify("SLICE-001", "--release", "r3").ReleaseID)
	checks := checksOf(data)
	eq(t, checks["slice.SLICE-001.integrated"].Status, "fail", "integrated")
	if !strings.Contains(checks["slice.SLICE-001.integrated"].Detail, "here it is building") {
		t.Error(checks["slice.SLICE-001.integrated"].Detail)
	}
	eq(t, checks["slice.SLICE-001.verification"].Status, "missing", "verification")
	eq(t, data.Outcome, Blocked, "outcome")
}

// ---- ExceptionTest ----

func TestExceptionsApplyOnlyAtTheirCommit(t *testing.T) {
	w := newWorld(t)
	commit := w.land(land{})
	eq(t, w.qualify("SLICE-001", "--release", "r1").Outcome, Incomplete, "first")
	for _, check := range []string{"integration_tests", "security.scan"} {
		w.p.Mach("release", "except", "--release", "r1", "--check", check, "--by", "release-manager", "--reason",
			"Accepted for this internal release only.").OK()
	}
	eq(t, w.qualify("SLICE-001", "--release", "r1").Outcome, QualifiedWithExceptions, "with exceptions")
	eq(t, *checksOf(w.readiness("r1"))["security.scan"].Exception.By, "release-manager", "who")
	// The same exception written for another commit does not apply.
	path := ".factory/release/r1/exceptions.jsonl"
	forged := strings.ReplaceAll(w.p.Read(path), commit, strings.Repeat("f", 40))
	w.p.Write(path, forged)
	eq(t, w.qualify("SLICE-001", "--release", "r1").Outcome, Incomplete, "forged")
	data := w.readiness("r1")
	for _, e := range data.ExceptionsNotApplied {
		eq(t, e.NotAppliedBecause, "recorded for another commit", "why")
	}
	eq(t, len(data.ExceptionsNotApplied), 2, "not applied")
	eq(t, data.Release.Commit, commit, "commit")
}

func TestReleaseRefusals(t *testing.T) {
	w := newWorld(t)
	w.land(land{})
	msg, _ := w.p.Mach("release", "qualify", "--epic", "EPIC-009").Refused("unknown-epic")
	if !strings.Contains(msg, "is not known here") {
		t.Error(msg)
	}
	msg, _ = w.p.Mach("release", "qualify").Refused("no-scope")
	if !strings.Contains(msg, "Name an epic") {
		t.Error(msg)
	}
	w.qualify("SLICE-001", "--release", "r1")
	base := []string{"release", "except", "--release", "r1", "--reason", "because it is fine"}
	msg, _ = w.p.Mach(append(base, "--check", "security.scan", "--by", "Ada Lovelace")...).Refused("bad-role")
	if !strings.Contains(msg, "names a role") {
		t.Error(msg)
	}
	msg, _ = w.p.Mach(append(base, "--check", "suite", "--by", "release-manager")...).Refused("check-passes")
	if !strings.Contains(msg, "passes") {
		t.Error(msg)
	}
	msg, _ = w.p.Mach(append(base, "--check", "nope", "--by", "release-manager")...).Refused("no-such-check")
	if !strings.Contains(msg, "no check") {
		t.Error(msg)
	}
	msg, _ = w.p.Mach("release", "show", "r9").Refused("no-snapshot")
	if !strings.Contains(msg, "No readiness snapshot") {
		t.Error(msg)
	}
	w.p.Write("ok.txt", "changed\n")
	w.p.Git("commit", "-q", "-am", "move on")
	msg, _ = w.p.Mach("release", "qualify", "SLICE-001", "--release", "r1").Refused("release-commit-taken")
	if !strings.Contains(msg, "names one commit") {
		t.Error(msg)
	}
	msg, _ = w.p.Mach("release", "qualify", "SLICE-001", "--commit", "nope").Refused("not-a-commit")
	if msg == "" {
		t.Error("no message")
	}
}

// ---- ReviewExceptionTest ----

var securityBlocker = map[string]any{"reviewer": "product", "rule": "REVIEW.md: no secrets in logs", "title": "token logged", "file": "a.py",
	"class": "security"}

func reviewException(expires any) map[string]any {
	return map[string]any{"round": "1", "seat": "product", "index": 1, "title": "token logged", "rule": "REVIEW.md: no secrets in logs",
		"file": "a.py", "by": "Dana Smith", "reason": "Accepted for the internal pilot; fixed in the next slice.", "expires": expires,
		"recorded_at": "2026-11-20T10:00:00+00:00"}
}

func (w *world) qualifiedWith(o land) *Readiness {
	commit := w.land(o)
	w.withIntegration()
	w.scan(commit, nil, nil, nil)
	return w.readiness(w.qualify("SLICE-001", "--release", "r1").ReleaseID)
}

func TestAnExceptedBlockerMakesTheReleaseQualifiedWithExceptions(t *testing.T) {
	w := newWorld(t)
	data := w.qualifiedWith(land{blockers: []map[string]any{securityBlocker}, exceptions: []map[string]any{reviewException(nil)}})
	eq(t, data.Outcome, QualifiedWithExceptions, "outcome")
	check := checksOf(data)["blocker.SLICE-001.r1.1"]
	eq(t, check.Status, "fail", "excepted, never a pass")
	eq(t, check.Kind, "security", "kind")
	eq(t, check.Exception.Source, "review", "source")
	eq(t, *check.Exception.By, "Dana Smith", "by")
	eq(t, check.Exception.Finding, "1/product/1", "finding")
	listed := data.Security.OpenReviewBlockers
	if len(listed) != 1 || listed[0].Excepted == nil || *listed[0].Excepted.Reason != "Accepted for the internal pilot; fixed in the next slice." {
		t.Errorf("open blockers: %+v", listed)
	}
}

func TestAnExpiredReviewExceptionBlocks(t *testing.T) {
	w := newWorld(t)
	data := w.qualifiedWith(land{blockers: []map[string]any{securityBlocker}, exceptions: []map[string]any{reviewException("2026-01-01")}})
	eq(t, data.Outcome, Blocked, "outcome")
	if !slices.Contains(data.UnresolvedBlockers, "blocker.SLICE-001.r1.1") {
		t.Error(data.UnresolvedBlockers)
	}
	eq(t, *data.Security.OpenReviewBlockers[0].ExceptionExpired.Expires, "2026-01-01", "expired")
}

func TestWithoutAnExceptionItStillBlocks(t *testing.T) {
	w := newWorld(t)
	data := w.qualifiedWith(land{blockers: []map[string]any{securityBlocker}})
	eq(t, data.Outcome, Blocked, "outcome")
	eq(t, data.Security.OpenReviewBlockers[0].Security, true, "a security-class blocker from any seat is a security blocker")
}

// ---- AcceptanceTest ----

// epicWorld is SLICE-001 of EPIC-001 (issue #7), built as issue #11, with the epic's issue answering through the stand-in.
func epicWorld(t *testing.T, acceptances func(release, commit string) []rules.ReleaseAcceptance) (*world, string) {
	w := newWorld(t)
	w.ledger["SLICE-001"] = Slice{Issue: ptr(int64(11)), Epic: &EpicRef{EpicID: ptr("EPIC-001"), Issue: ptr(int64(7))}, ApprovedBy: ptr("ada-pm"),
		Revision: ptr(int64(1)), Integrated: &Integrated{}}
	w.epic = func(number int64, release, commit string) *issues.EpicCheck {
		if number != 7 {
			return nil
		}
		check := &issues.EpicCheck{Number: 7, Epic: &issues.Epic{Number: 7, EpicID: ptr("EPIC-001"), Order: []int64{11}}}
		if release != "" && acceptances != nil {
			check.Acceptances = acceptances(release, commit)
		}
		return check
	}
	commit := w.land(land{ticket: "11", issue: ptr(int64(11)), epicID: "EPIC-001"})
	w.withIntegration()
	w.scan(commit, nil, nil, nil)
	return w, commit
}

func TestAcceptanceIsRecordedOnTheEpicAndReadNeverInferred(t *testing.T) {
	accepted := false
	w, commit := epicWorld(t, func(release, commit string) []rules.ReleaseAcceptance {
		if !accepted {
			return []rules.ReleaseAcceptance{}
		}
		return []rules.ReleaseAcceptance{{Decision: "accepted", By: "ada-pm", At: "2026-12-04T10:00:00Z", ReadinessSHA256: strings.Repeat("a", 64)}}
	})
	first := w.qualify("--epic", "EPIC-001", "--release", "r1")
	eq(t, first.Outcome, Qualified, "outcome")
	eq(t, first.ProductAcceptance, "not_recorded", "not inferred")
	accepted = true
	again := w.qualify("--epic", "EPIC-001", "--release", "r1", "--commit", commit)
	eq(t, again.ProductAcceptance, "accepted", "read from the epic")
	data := w.readiness("r1")
	eq(t, *data.ProductAcceptance.By, "ada-pm", "by")
	eq(t, data.Scope.Epic.EpicID, "EPIC-001", "epic")
	eq(t, *data.Scope.Epic.Issue, int64(7), "epic issue, from the ledger")
	if len(data.HumanApprovals) != 1 || data.HumanApprovals[0].Kind != "product.slice_approval" {
		t.Errorf("approvals: %+v", data.HumanApprovals)
	}
	// The epic by its issue number is the same epic.
	eq(t, w.qualify("--epic", "#7", "--release", "r1").ProductAcceptance, "accepted", "by issue")
}

func TestAnEditedOrForgedDecisionDoesNotCount(t *testing.T) {
	w, _ := epicWorld(t, func(release, commit string) []rules.ReleaseAcceptance {
		return []rules.ReleaseAcceptance{
			{Decision: "accepted", By: "ada-pm", Problem: "it was edited after it was written"},
			{Decision: "accepted", By: "mallory", Problem: "it was not written by the account it names"}}
	})
	eq(t, w.qualify("--epic", "EPIC-001", "--release", "r1").ProductAcceptance, "not_recorded", "decision")
	var why []string
	for _, i := range w.readiness("r1").ProductAcceptance.Ignored {
		why = append(why, i.Why)
	}
	slices.Sort(why)
	if !slices.Equal(why, []string{"it was edited after it was written", "it was not written by the account it names"}) {
		t.Error(why)
	}
}

func TestAnUnreadableEpicIssueIsMissingNeverAssumed(t *testing.T) {
	w, _ := epicWorld(t, nil)
	w.epic = func(int64, string, string) *issues.EpicCheck { return nil }
	result := w.qualify("--epic", "EPIC-001", "--release", "r1")
	eq(t, result.Outcome, Incomplete, "outcome")
	eq(t, checksOf(w.readiness("r1"))["scope.github"].Status, "missing", "scope.github")
}

func TestAnEpicIssueListingASliceNeverTakenInIsMissing(t *testing.T) {
	w, _ := epicWorld(t, nil)
	inner := w.epic
	w.epic = func(n int64, r, c string) *issues.EpicCheck {
		e := inner(n, r, c)
		if e != nil {
			e.Epic.Order = []int64{11, 12}
		}
		return e
	}
	data := w.readiness(w.qualify("--epic", "EPIC-001", "--release", "r1").ReleaseID)
	eq(t, checksOf(data)["issue.12"].Status, "missing", "issue.12")
	if !slices.Equal(data.Scope.IssuesNotTakenIn, []int64{12}) {
		t.Error(data.Scope.IssuesNotTakenIn)
	}
}

func TestAListOfSlicesHasNoProductAcceptance(t *testing.T) {
	w := newWorld(t)
	w.land(land{})
	data := w.readiness(w.qualify("SLICE-001", "--release", "r1").ReleaseID)
	eq(t, data.ProductAcceptance.Reason, "Product acceptance is recorded per epic; this release names slices.", "reason")
}

// ---- ContractTest ----

func twoSlices(t *testing.T) *world {
	w := newWorld(t)
	w.land(land{contract: [2]string{"proto/api.yaml", "version: 1\n"}})
	second := strings.NewReplacer("SLICE-002", "SLICE-003", "SLICE-001", "SLICE-002").Replace(fixtureSpec(t))
	w.p.Write("specs/slices/SLICE-002-invite-teammate.md", second)
	w.p.Git("add", "specs/slices/SLICE-002-invite-teammate.md")
	w.p.Git("commit", "-q", "-m", "a second spec")
	w.land(land{ticket: "LOCAL-002", slice: "SLICE-002", contract: [2]string{"proto/api.yaml", "version: 2\n"}})
	return w
}

func contractChecks(w *world, sliceIDs ...string) (*Readiness, map[string]*Check) {
	data := w.readiness(w.qualify(sliceIDs...).ReleaseID)
	out := map[string]*Check{}
	for _, c := range data.Checks {
		if strings.HasPrefix(c.ID, "contract.") {
			out[c.ID] = c
		}
	}
	return data, out
}

func TestALaterReviewedChangeSupersedesAnEarlierOne(t *testing.T) {
	w := twoSlices(t)
	data, checks := contractChecks(w, "SLICE-001", "SLICE-002")
	first, second := checks["contract.SLICE-001.proto/api.yaml"], checks["contract.SLICE-002.proto/api.yaml"]
	eq(t, first.Status, "pass", "first")
	eq(t, second.Status, "pass", "second")
	if !strings.Contains(first.Detail, "Superseded by SLICE-002") {
		t.Error(first.Detail)
	}
	eq(t, *data.Slices[0].Contracts[0].SupersededBy, "SLICE-002", "superseded_by")
	if slices.Contains(data.UnresolvedBlockers, first.ID) || slices.Contains(data.Incomplete, first.ID) {
		t.Error("a superseded contract is neither blocking nor incomplete")
	}
}

func TestAChangeOutsideReviewFails(t *testing.T) {
	w := twoSlices(t)
	w.p.Write("proto/api.yaml", "version: 3\n")
	w.p.Git("commit", "-q", "-am", "edit the contract by hand")
	data, checks := contractChecks(w, "SLICE-001", "SLICE-002")
	for id, c := range checks {
		eq(t, c.Status, "fail", id)
	}
	if !strings.Contains(checks["contract.SLICE-002.proto/api.yaml"].Detail, "changed outside review") {
		t.Error(checks["contract.SLICE-002.proto/api.yaml"].Detail)
	}
	eq(t, data.Outcome, Blocked, "outcome")
}

func TestAChangeFromOutsideTheReleaseIsIncomplete(t *testing.T) {
	w := twoSlices(t)
	data, checks := contractChecks(w, "SLICE-001")
	check := checks["contract.SLICE-001.proto/api.yaml"]
	eq(t, check.Status, "missing", "status")
	if !strings.Contains(check.Detail, "SLICE-002 (LOCAL-002) outside this release") || !slices.Contains(data.Incomplete, check.ID) {
		t.Error(check.Detail)
	}
}

func TestTheLatestChangeIsFoundByItsChangeRecordAlone(t *testing.T) {
	w := twoSlices(t)
	os.RemoveAll(w.p.Path(".factory", "archive")) // as on a machine that built neither slice
	_, checks := contractChecks(w, "SLICE-001")
	if !strings.Contains(checks["contract.SLICE-001.proto/api.yaml"].Detail, "SLICE-002 (LOCAL-002) outside this release") {
		t.Error(checks["contract.SLICE-001.proto/api.yaml"].Detail)
	}
}

// ---- RecordTest ----

func qualifiedRecord(t *testing.T) (*world, string) {
	w := newWorld(t)
	commit := w.land(land{})
	w.withIntegration()
	w.scan(commit, nil, nil, nil)
	eq(t, w.qualify("SLICE-001", "--release", "r1").Outcome, Qualified, "qualified")
	return w, commit
}

func (w *world) again(id string) (*Result, map[string]*Check) {
	w.scan(w.head(), nil, nil, nil)
	r := w.qualify("SLICE-001", "--release", id)
	return r, checksOf(w.readiness(id))
}

func TestTheSnapshotNamesTheRecordAndWhereTheEvidenceWasChecked(t *testing.T) {
	w, _ := qualifiedRecord(t)
	data := w.readiness("r1")
	row := data.Slices[0]
	eq(t, row.ChangeRecord.Path, "docs/changes/LOCAL-001.md", "path")
	eq(t, row.ChangeRecord.SHA256, digest([]byte(w.p.Read("docs/changes/LOCAL-001.md"))), "sha256")
	eq(t, *row.Verification.Source, "docs/changes/LOCAL-001.md", "verification source")
	eq(t, *row.Review.Source, "docs/changes/LOCAL-001.md", "review source")
	eq(t, *row.Integration.RecordedIn, "docs/changes/LOCAL-001.md", "recorded in")
	if strings.Contains(w.p.Read(".factory/release/r1/readiness.json"), ".factory/archive") {
		t.Error("the decision names nothing only this machine holds")
	}
	var ran Run
	if err := store.Read(w.p.Path(".factory", "release", "r1", "run.json"), &ran); err != nil {
		t.Fatal(err)
	}
	eq(t, ec(ran.EvidenceFiles), [3]int{3, 0, 0}, "evidence files")
	eq(t, ran.EvaluatedAt[len(ran.EvaluatedAt)-1:], "Z", "evaluated_at as 0.38.1 wrote it")
}

func TestATicketBuiltHereWithNoArchiveKeptReadsTheSameAndSaysSo(t *testing.T) {
	w, _ := qualifiedRecord(t)
	with := checksOf(w.readiness("r1"))
	archive := w.p.Path(".factory", "archive")
	lines := w.p.Read(".factory/archive/runs.jsonl")
	os.RemoveAll(archive)
	w.p.Write(".factory/archive/runs.jsonl", strings.Replace(lines, `".factory/archive/LOCAL-001.tar.gz"`, "null", 1))
	result, checks := w.again("r2")
	eq(t, result.Outcome, Qualified, "outcome")
	for id, c := range with {
		if checks[id] == nil || checks[id].Status != c.Status || checks[id].Detail != c.Detail {
			t.Errorf("%s reads differently", id)
		}
	}
	eq(t, ec(result.EvidenceFiles), [3]int{0, 0, 3}, "evidence files")
}

func TestARecordEditedAfterItLandedDoesNotCount(t *testing.T) {
	w, _ := qualifiedRecord(t)
	w.p.Write("docs/changes/LOCAL-001.md", strings.Replace(w.p.Read("docs/changes/LOCAL-001.md"), `"risk": "Medium"`, `"risk": "Low"`, 1))
	w.p.Git("commit", "-q", "-am", "tidy the record")
	result, checks := w.again("r2")
	eq(t, result.Outcome, Blocked, "outcome")
	eq(t, checks["slice.SLICE-001.integrated"].Status, "fail", "integrated")
	if !strings.Contains(checks["slice.SLICE-001.integrated"].Detail, "changed after it landed") {
		t.Error(checks["slice.SLICE-001.integrated"].Detail)
	}
	eq(t, checks["slice.SLICE-001.verification"].Status, "missing", "verification")
	eq(t, checks["slice.SLICE-001.review"].Status, "missing", "review")
	if w.readiness("r2").Slices[0].Verification.Verdict != nil {
		t.Error("nothing is read from a record that does not count")
	}
}

func TestARecordPutOnTheBranchByHandDoesNotCount(t *testing.T) {
	w, _ := qualifiedRecord(t)
	text := w.p.Read("docs/changes/LOCAL-001.md")
	w.p.Git("rm", "-q", "docs/changes/LOCAL-001.md")
	w.p.Git("commit", "-q", "-m", "drop the record")
	w.p.Write("docs/changes/LOCAL-001.md", text)
	w.p.Git("add", "docs/changes/LOCAL-001.md")
	w.p.Git("commit", "-q", "-m", "put the same record back")
	result, checks := w.again("r2")
	eq(t, result.Outcome, Blocked, "outcome")
	eq(t, checks["slice.SLICE-001.integrated"].Status, "fail", "integrated")
}

func TestARecordDoesNotCountForASpecChangedAfterIt(t *testing.T) {
	w, _ := qualifiedRecord(t)
	w.p.Write(specFile, w.p.Read(specFile)+"\nOne more rule, added on main.\n")
	w.p.Git("commit", "-q", "-am", "change the spec by hand")
	result, checks := w.again("r2")
	eq(t, result.Outcome, Blocked, "outcome")
	eq(t, checks["slice.SLICE-001.ticket"].Status, "fail", "ticket")
	if !strings.Contains(checks["slice.SLICE-001.ticket"].Detail, "not the one a change record on the branch was written for") {
		t.Error(checks["slice.SLICE-001.ticket"].Detail)
	}
}

func TestAFileThatIsNotARecordWithFactsIsPassedOver(t *testing.T) {
	w := newWorld(t)
	commit := w.land(land{})
	w.p.Write("docs/changes/NOTES.md", "# Notes\n\n"+record.FactsMark+"\n```json\n{\"version\": 1}\n```\n")
	w.p.Git("add", "docs/changes/NOTES.md")
	w.p.Git("commit", "-q", "-m", "a note among the records")
	w.withIntegration()
	w.scan(w.head(), nil, nil, nil)
	eq(t, w.qualify("SLICE-001", "--release", "r1").Outcome, Qualified, "outcome")
	if commit == w.head() {
		t.Error("the note is a commit of its own")
	}
}

func TestAnEvidenceFileHeldHereThatDiffersIsNotShown(t *testing.T) {
	w, _ := qualifiedRecord(t)
	w.archive(".factory/archive/LOCAL-001.tar.gz", "LOCAL-001", map[string]string{"ac-1.log": "AC-01 proven\n", "ac-2.log": "something else\n",
		"ac-3.log": "AC-03 proven\n"})
	result, checks := w.again("r1")
	eq(t, result.Outcome, Incomplete, "outcome")
	eq(t, checks["scenario.SLICE-001.AC-01"].Status, "pass", "AC-01")
	eq(t, checks["scenario.SLICE-001.AC-02"].Status, "missing", "AC-02")
	if !strings.Contains(checks["scenario.SLICE-001.AC-02"].Detail, "differs from the SHA-256 the change record names") {
		t.Error(checks["scenario.SLICE-001.AC-02"].Detail)
	}
}

func TestAPersonsApprovalThatWasRequiredAndNotGivenFails(t *testing.T) {
	w := newWorld(t)
	data := w.qualifiedWith(land{humanRequired: true})
	eq(t, checksOf(data)["slice.SLICE-001.review"].Detail, "Review required a person's approval and none is recorded.", "review")
}

// ---- AcrossMachinesTest ----

// TestAnEpicBuiltElsewhereIsQualifiedFromAMachineThatBuiltNothing: the records on the branch are all qualification
// reads, so a machine with no archive and no ledger reaches the same checks, with the evidence held elsewhere.
func TestAnEpicBuiltElsewhereIsQualifiedFromAMachineThatBuiltNothing(t *testing.T) {
	w := twoSlices(t)
	w.withIntegration()
	w.scan(w.head(), nil, nil, nil)
	here := w.qualify("SLICE-001", "SLICE-002", "--release", "r1")
	statusHere := checksOf(w.readiness("r1"))
	os.RemoveAll(w.p.Path(".factory", "archive"))
	os.RemoveAll(w.p.Path(".factory", "release", "r1"))
	there := w.qualify("SLICE-001", "SLICE-002", "--release", "r1")
	eq(t, there.Outcome, Qualified, "outcome")
	eq(t, there.OutcomeSummary, here.OutcomeSummary, "the same outcome on each machine")
	eq(t, ec(here.EvidenceFiles), [3]int{6, 0, 0}, "here")
	eq(t, ec(there.EvidenceFiles), [3]int{0, 6, 0}, "there")
	for id, c := range checksOf(w.readiness("r1")) {
		if statusHere[id] == nil || statusHere[id].Status != c.Status || statusHere[id].Detail != c.Detail {
			t.Errorf("%s reads differently", id)
		}
	}
}

func TestADependencyIsJudgedByItsChangeRecord(t *testing.T) {
	w := newWorld(t)
	w.land(land{})
	w.p.Write("specs/slices/SLICE-002-invite-teammate.md", strings.NewReplacer("SLICE-002", "SLICE-003", "SLICE-001", "SLICE-002").Replace(fixtureSpec(t)))
	w.p.Git("add", "specs/slices/SLICE-002-invite-teammate.md")
	w.p.Git("commit", "-q", "-m", "a second spec")
	w.land(land{ticket: "LOCAL-002", slice: "SLICE-002", dependsOn: []string{"SLICE-001"}})
	w.withIntegration()
	w.scan(w.head(), nil, nil, nil)
	data := w.readiness(w.qualify("SLICE-002", "--release", "r1").ReleaseID)
	c := checksOf(data)["dependency.SLICE-002.SLICE-001"]
	eq(t, c.Status, "pass", "dependency outside the release")
	if !strings.Contains(c.Detail, "outside this release") {
		t.Error(c.Detail)
	}
	data = w.readiness(w.qualify("SLICE-001", "SLICE-002", "--release", "r2").ReleaseID)
	eq(t, checksOf(data)["dependency.SLICE-002.SLICE-001"].Detail, "SLICE-001 is integrated at this commit.", "inside")
}

// ---- 0.38.1's own records ----

// TestTheMergedFixtureIsReadAsItsMachineLeftIt: the change record and spec 0.38.1 committed bind, and the verdicts it
// recorded are read; this machine holds no archive, so the evidence is held elsewhere.
func TestTheMergedFixtureIsReadAsItsMachineLeftIt(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "merged")
	p.Record(".factory/config.json", map[string]any{"audit": map[string]any{"commands": map[string]string{"test": "true"}}})
	ledger := map[string]Slice{}
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{
		Integration: func(context.Context, string, *config.Config) (Integration, error) {
			return Integration{Branch: "main", Commit: p.Git("rev-parse", "main")}, nil
		},
		Ledger: func(string) (map[string]Slice, error) { return ledger, nil },
	})}
	var r Result
	p.Mach("release", "qualify", "SLICE-001", "--release", "r1").OK().Into(&r)
	var data Readiness
	if err := store.Read(p.Path(".factory", "release", "r1", "readiness.json"), &data); err != nil {
		t.Fatal(err)
	}
	checks := checksOf(&data)
	for _, id := range []string{"slice.SLICE-001.spec", "slice.SLICE-001.ticket", "slice.SLICE-001.integrated", "slice.SLICE-001.verification",
		"slice.SLICE-001.review", "suite"} {
		if checks[id] == nil || checks[id].Status != "pass" {
			t.Errorf("%s: %+v", id, checks[id])
		}
	}
	eq(t, r.EvidenceFiles.HeldElsewhere, 3, "held elsewhere")
	// The snapshot reads back and writes back whole.
	var again Readiness
	if err := store.Read(p.Path(".factory", "release", "r1", "readiness.json"), &again); err != nil {
		t.Fatal(err)
	}
	if err := store.Write(p.Path(".factory", "release", "copy.json"), &again); err != nil {
		t.Fatal(err)
	}
	if p.Read(".factory/release/copy.json") != p.Read(".factory/release/r1/readiness.json") {
		t.Error("a read and a write of readiness.json changed it")
	}
}

// ---- status and show ----

func TestStatusAndShow(t *testing.T) {
	w := newWorld(t)
	w.ledger["SLICE-001"] = Slice{Epic: &EpicRef{EpicID: ptr("EPIC-001")}, Integrated: &Integrated{Commit: "x"}}
	w.land(land{})
	w.qualify("SLICE-001", "--release", "r1")
	var s StatusAnswer
	w.p.Mach("release", "status").OK().Into(&s)
	if len(s.Releases) != 1 || s.Releases[0].ReleaseID != "r1" || *s.Releases[0].Outcome != Incomplete || s.Releases[0].EvaluatedAt == nil {
		t.Errorf("releases: %+v", s.Releases)
	}
	if len(s.Epics) != 1 || !slices.Equal(s.Epics[0].Integrated, []string{"SLICE-001"}) {
		t.Errorf("epics: %+v", s.Epics)
	}
	var shown Shown
	w.p.Mach("release", "show", "r1").OK().Into(&shown)
	eq(t, shown.Readiness.Outcome, Incomplete, "show")
	if shown.Run == nil {
		t.Error("run.json is shown")
	}
}

func TestANeedNotJoinedRefuses(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{})}
	p.Mach("release", "qualify", "SLICE-001").Refused(NotJoined)
}

// ---- GuardTest ----

// TestItLandsPublishesAndStartsNothing: the package's own source runs Git only to read it, and starts nothing else but
// the project's own commands.
func TestItLandsPublishesAndStartsNothing(t *testing.T) {
	t.Parallel()
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, _ := os.ReadFile(f)
		for _, word := range []string{`"push"`, `"tag"`, `"merge", `, `"checkout"`, `"fetch"`, `"worktree"`, `"commit", "-`, `"add"`, "claude",
			"exec.Command", "deploy", "runner.json", `"comment"`} {
			if strings.Contains(string(data), word) {
				t.Errorf("%s holds %s", f, word)
			}
		}
	}
}

func ec(e EvidenceCount) [3]int { return [3]int{e.CheckedHere, e.HeldElsewhere, e.BuiltHereNotKept} }
