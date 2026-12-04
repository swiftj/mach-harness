package review

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/scan"
)

// A GitHub token's shape, built so this file holds no secret.
var githubToken = "ghp_" + strings.Repeat("Ab3dE6gH9k", 4)

// withFiles is the verified ticket with these files committed on its branch, verified again.
func withFiles(t *testing.T, files map[string]string, override string) *rig {
	t.Helper()
	r := verified(t)
	r.commitInWork(files)
	r.reverify()
	if override != "" {
		report := r.readJSON(filepath.Join(r.cell, "build-report.json"))
		var candidates []any
		for name := range files {
			candidates = append(candidates, map[string]any{"file": name, "kind": "github-token"})
		}
		report["deviations"] = []any{map[string]any{"type": "not-a-secret", "task": "T05", "detail": override, "candidates": candidates}}
		r.writeJSON(filepath.Join(r.cell, "build-report.json"), report)
	}
	return r
}

func (r *rig) answering(role string, answers map[string]any, items ...map[string]any) *testRanResult {
	data := findings(items...)
	if answers != nil {
		data["scan_answers"] = answers
	}
	return &testRanResult{r.mach("submit", ticket, "--reviewer", role, "--findings", r.file(data))}
}

type testRanResult struct {
	ran interface{ Refused(string) (string, string) }
}

func (x *testRanResult) refused(code string) string { m, n := x.ran.Refused(code); return m + " " + n }

func deps(answers ...map[string]any) map[string]any {
	list := []any{}
	for _, a := range answers {
		list = append(list, a)
	}
	return map[string]any{"dependencies": list}
}

func answer(id, a, why string) map[string]any {
	return map[string]any{"id": id, "answer": a, "reason": why}
}

func TestAnUnflaggedTicketIsSeatedAsBefore(t *testing.T) {
	t.Parallel()
	r := started(t)
	found := r.packet()["security_scan"].(map[string]any)
	eq(t, found["vulnerability_note"].(string), scan.NoVulnerabilityDatabase, "note")
	eq(t, len(found["panel_change"].([]any)), 0, "no change")
	r.cast()
	r.tally()
	eq(t, num(r.decision()["security_scan"].(map[string]any)["counts"].(map[string]any)["secret_candidates"]), 0, "counts")
	text, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	if strings.Contains(string(text), "Security scan") {
		t.Fatal("nothing flagged, nothing added to the findings")
	}
}

func TestADevelopmentOnlyDependencyIsAnsweredButDoesNotRaiseThePanel(t *testing.T) {
	t.Parallel()
	r := withFiles(t, map[string]string{"requirements-dev.txt": "pytest==8.2.0\n"}, "")
	r.edit("cell.json", map[string]any{"risk": "Low"})
	s := r.start()
	eq(t, seatsOf(s), "general:sonnet", "panel")
	found := r.packet()["security_scan"].(map[string]any)
	eq(t, found["flagged"].(bool), false, "not flagged")
	eq(t, found["answering_seat"].(string), "general", "the lone seat answers")
	d := found["dependencies"].([]any)[0].(map[string]any)
	eq(t, d["id"].(string)+"/"+d["name"].(string), "D1/pytest", "listed")
	has(t, r.answering("general", nil).refused("scan-unanswered"), "not answered: D1")
	r.answering("general", deps(answer("D1", "acceptable", "The project's own test runner, pinned.")))
	eq(t, r.readJSON(filepath.Join(r.round, "votes", "general.json"))["vote"].(string), "APPROVE", "voted")
}

func TestAFlaggedTicketGetsAStrongSecuritySeat(t *testing.T) {
	t.Parallel()
	req := map[string]string{"requirements.txt": "requests==2.31.0\n"}
	r := withFiles(t, req, "")
	r.edit("cell.json", map[string]any{"risk": "Low"})
	s := r.start()
	eq(t, seatsOf(s), "architecture:sonnet,security:opus,product:sonnet", "Low becomes three seats")
	eq(t, num(s["approvals_needed"]), 2, "Medium's threshold")
	change := r.packet()["security_scan"].(map[string]any)["panel_change"].([]any)
	eq(t, len(change), 2, "two changes said")
	has(t, change[0].(string), "three seats with 2 approvals")
	r.edit("cell.json", map[string]any{"risk": "Medium"})
	eq(t, seatsOf(r.start()), "architecture:sonnet,security:opus,product:sonnet", "Medium's security seat on the contracts model")
	r.config(map[string]any{"models": map[string]any{"contracts": "fable", "build": "sonnet"}})
	eq(t, seatsOf(r.start()), "architecture:sonnet,security:fable,product:sonnet", "as configured")
	r.config(map[string]any{})
	r.edit("cell.json", map[string]any{"risk": "High"})
	s = r.start()
	eq(t, seatsOf(s), "architecture:opus,security:opus,product:opus", "High unchanged")
	eq(t, len(r.packet()["security_scan"].(map[string]any)["panel_change"].([]any)), 0, "nothing to change")
}

func TestTheSecuritySeatMustAnswerEveryItem(t *testing.T) {
	t.Parallel()
	r := withFiles(t, map[string]string{"requirements.txt": "requests==2.31.0\n"}, "")
	r.start()
	has(t, r.answering("security", nil).refused("scan-unanswered"), "not answered: D1")
	has(t, r.answering("architecture", deps()).refused("scan-answers-not-yours"), "Only the security seat answers")
	for code, c := range map[string]struct {
		a    map[string]any
		want string
	}{
		"invalid-id":     {deps(answer("D9", "acceptable", "Pinned and widely used here.")), "not one of the scan's"},
		"invalid-answer": {deps(answer("D1", "fine", "Pinned and widely used here.")), "acceptable or concern"},
		"invalid-reason": {deps(answer("D1", "acceptable", "ok")), "needs a 'reason'"},
	} {
		_ = code
		has(t, r.answering("security", c.a).refused("scan-answers-invalid"), c.want)
	}
	has(t, r.answering("security", deps(answer("D1", "concern", "Not needed for this slice."))).refused("scan-concern-needs-finding"), "must name requests")
	n := map[string]any{"severity": "note", "title": "requests is not needed", "detail": "The standard library urllib does this; drop requests from requirements.txt."}
	r.answering("security", deps(answer("D1", "concern", "Not needed for this slice.")), n)
	vote := r.readJSON(filepath.Join(r.round, "votes", "security.json"))
	eq(t, vote["scan_answers"].(map[string]any)["dependencies"].([]any)[0].(map[string]any)["answer"].(string), "concern", "recorded")
	r.vote("architecture")
	r.vote("product")
	r.tally()
	d := r.decision()["security_scan"].(map[string]any)
	eq(t, num(d["counts"].(map[string]any)["concerns"]), 1, "counts")
	text, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	has(t, string(text), "## Security scan")
	has(t, string(text), "pypi dependency `requests` added")
	has(t, string(text), scan.NoVulnerabilityDatabase)
	for _, e := range r.log() {
		if e["type"] == "review.scan_recorded" {
			data := e["data"].(map[string]any)
			eq(t, num(data["concerns"]), 1, "counted in the log")
			eq(t, data["flagged"].(bool), true, "flagged")
		}
	}
	logText, _ := os.ReadFile(filepath.Join(r.cell, "lifecycle.jsonl"))
	if strings.Contains(string(logText), "requests") {
		t.Fatal("the log names the package")
	}
}

func TestALaterRoundAnswersOnlyWhatIsNew(t *testing.T) {
	t.Parallel()
	r := withFiles(t, map[string]string{"requirements.txt": "requests==2.31.0\n"}, "")
	r.start()
	r.answering("security", deps(answer("D1", "acceptable", "Pinned, needed for the HTTP call.")))
	r.vote("architecture", blocker(nil))
	r.vote("product", blocker(nil))
	eq(t, r.tally()["outcome"].(string), "REJECTED", "round 1")
	r.commitInWork(map[string]string{"requirements.txt": "requests==2.31.0\nidna==3.7\n"})
	r.edit("build-report.json", map[string]any{"review_loop": 1})
	r.reverify()
	r.start()
	r.round = filepath.Join(r.cell, "review", "round-2")
	items := map[string]map[string]any{}
	for _, d := range r.packet()["security_scan"].(map[string]any)["dependencies"].([]any) {
		items[d.(map[string]any)["name"].(string)] = d.(map[string]any)
	}
	eq(t, items["requests"]["needs_answer"].(bool), false, "carried")
	carried := items["requests"]["carried"].(map[string]any)
	eq(t, carried["answer"].(string)+"/"+itoa(num(carried["round"])), "acceptable/1", "carried answer")
	eq(t, items["idna"]["needs_answer"].(bool), true, "new")
	has(t, r.answering("security", deps(answer(items["requests"]["id"].(string), "acceptable", "Again, pinned and needed."))).refused("scan-answers-invalid"), "carried forward")
	r.answering("security", deps(answer(items["idna"]["id"].(string), "acceptable", "Pinned; used by requests.")))
	eq(t, r.readJSON(filepath.Join(r.round, "votes", "security.json"))["vote"].(string), "APPROVE", "voted")
}

func TestARealSecretNeedsAVetoingBlockerAndItsValueIsWrittenNowhere(t *testing.T) {
	t.Parallel()
	r := withFiles(t, map[string]string{"app/settings.py": "API_TOKEN = '" + githubToken + "'\n"}, "A sample token from the vendor's documentation; it grants nothing.")
	r.start()
	item := r.packet()["security_scan"].(map[string]any)["secrets"].([]any)[0].(map[string]any)
	eq(t, item["id"].(string)+"/"+item["file"].(string)+"/"+item["kind"].(string), "S1/app/settings.py/github-token", "the candidate")
	has(t, item["overridden_by_builder"].(string), "vendor's documentation")
	real := map[string]any{"secrets": []any{answer("S1", "real", "It has the live token shape and no sign of being revoked.")}}
	has(t, r.answering("security", real).refused("scan-real-needs-blocker"), "must hold a blocker")
	has(t, r.answering("security", real, blocker(map[string]any{"file": "app/settings.py", "line": 1, "impact": "medium"})).refused("scan-real-needs-blocker"), "must hold a blocker")
	quoted := blocker(map[string]any{"file": "app/settings.py", "line": 1, "impact": "critical", "rule": "REVIEW.md: no secrets in code",
		"detail": "The value " + githubToken + " is committed in plain text here."})
	has(t, r.answering("security", real, quoted).refused("findings-hold-secret"), "never quote its value")
	v := blocker(map[string]any{"file": "app/settings.py", "line": 1, "impact": "critical", "rule": "REVIEW.md: no secrets in code",
		"title": "A live token is committed", "detail": "Remove it from the file, rotate it, and read it from the environment at run time."})
	r.answering("security", real, v)
	r.vote("architecture")
	r.vote("product")
	eq(t, r.tally()["outcome"].(string), "REJECTED", "a real secret vetoes the round")
	counts := r.decision()["security_scan"].(map[string]any)["counts"].(map[string]any)
	eq(t, num(counts["real"])*10+num(counts["overridden_by_builder"]), 11, "counts")
	// The value is in the committed file and the review's copies of the branch's diff, and nowhere else MACH wrote.
	filepath.WalkDir(r.Path(".factory"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && d.Name() == "repo" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "diff.patch" || d.Name() == "delta.patch" {
			return nil
		}
		data, _ := os.ReadFile(path)
		if strings.Contains(string(data), githubToken) {
			t.Errorf("%s holds the secret's value", path)
		}
		return nil
	})
}

func TestNotASecretIsRecorded(t *testing.T) {
	t.Parallel()
	r := withFiles(t, map[string]string{"app/settings.py": "API_TOKEN = '" + githubToken + "'\n"}, "")
	r.start()
	r.answering("security", map[string]any{"secrets": []any{answer("S1", "not_a_secret", "The documented sample token; the vendor revoked it.")}})
	r.vote("architecture")
	r.vote("product")
	eq(t, r.tally()["outcome"].(string), "APPROVED", "approved")
	s := r.decision()["security_scan"].(map[string]any)["secrets"].([]any)[0].(map[string]any)
	eq(t, s["answer"].(string), "not_a_secret", "answer")
}

func TestASwitchedOffScanIsRecorded(t *testing.T) {
	t.Parallel()
	r := withFiles(t, map[string]string{"requirements.txt": "requests==2.31.0\n"}, "")
	r.config(map[string]any{"security": map[string]any{"scan": map[string]any{"enabled": false}}})
	s := r.start()
	eq(t, seatsOf(s), "architecture:sonnet,security:sonnet,product:sonnet", "panel as before")
	found := r.packet()["security_scan"].(map[string]any)
	eq(t, found["enabled"].(bool), false, "off")
	eq(t, len(found["dependencies"].([]any)), 0, "nothing listed")
	r.cast()
	r.tally()
	eq(t, r.decision()["security_scan"].(map[string]any)["enabled"].(bool), false, "decision")
	text, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	has(t, string(text), "switched off")
}

func TestScannerReportsAreNamedNotParsed(t *testing.T) {
	t.Parallel()
	r := verified(t)
	r.Write(".factory/release/scans/trivy-abc.json", "{not even json")
	r.start()
	eq(t, r.packet()["security_scan"].(map[string]any)["scanner_reports"].([]any)[0].(string), "trivy-abc.json", "named")
}

func TestReviewNeverSeatsAScanTicketBelowItsFloor(t *testing.T) {
	t.Parallel()
	label := func(r *rig, labels string) {
		r.Write(".factory/tickets/LOCAL-001.md", "---\nid: LOCAL-001\nlabels: ["+labels+"]\n---\n")
	}
	r := verified(t)
	label(r, `"security-scan", "risk-medium"`)
	r.edit("cell.json", map[string]any{"risk": "Low"})
	s := r.start()
	eq(t, s["risk"].(string), "Medium", "raised")
	eq(t, num(s["approvals_needed"]), 2, "approvals")
	floor := r.packet()["risk_floor"].(map[string]any)
	eq(t, floor["from"].(string)+">"+floor["to"].(string), "Low>Medium", "floor")
	eq(t, floor["why"].(string), "a security-scan ticket is never groomed or reviewed below Medium", "why")
	label(r, `"security-scan", "risk-high"`)
	s = r.start()
	eq(t, s["risk"].(string), "High", "High")
	eq(t, s["human_approval_required"].(bool), true, "with a person")
	label(r, `"security-scan", "risk-medium"`)
	r.edit("cell.json", map[string]any{"risk": "High"})
	eq(t, r.start()["risk"].(string), "High", "above the floor")
	if _, ok := r.packet()["risk_floor"]; ok {
		t.Fatal("no floor applied, none recorded")
	}
	label(r, `"bug"`)
	r.edit("cell.json", map[string]any{"risk": "Low"})
	eq(t, r.start()["risk"].(string), "Low", "another ticket")
}
