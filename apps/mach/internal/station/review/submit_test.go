package review

import (
	"os"
	"path/filepath"
	"testing"
)

func started(t *testing.T) *rig {
	t.Helper()
	r := verified(t)
	r.start()
	return r
}

func TestTheFindingsFileMustBeJSONWithARealSummary(t *testing.T) {
	t.Parallel()
	r := started(t)
	has(t, r.bad("findings-unreadable", "architecture", "not json {"), "is missing or is not valid JSON")
	has(t, r.refused("findings-unreadable", "submit", ticket, "--reviewer", "architecture", "--findings", filepath.Join(r.Dir, "nowhere.json")), "is missing or is not valid JSON")
	shape := "The findings file must be a JSON object"
	for _, content := range []any{
		map[string]any{"findings": []any{}},
		map[string]any{"summary": "Looks good to me.", "findings": []any{}},
		map[string]any{"summary": summaryText},
		map[string]any{"summary": summaryText, "findings": "none"},
		"[]",
	} {
		has(t, r.bad("findings-invalid", "architecture", content), shape)
	}
}

func TestFindingsAreReadFromTheReviewFolderWithoutAPath(t *testing.T) {
	t.Parallel()
	r := started(t)
	def := filepath.Join(r.round, "findings-security.json")
	has(t, r.refused("findings-unreadable", "submit", ticket, "--reviewer", "security"), def+" is missing or is not valid JSON. Write your findings there")
	r.writeJSON(def, findings(note(nil)))
	eq(t, r.ok("submit", ticket, "--reviewer", "security")["vote"].(string), "APPROVE", "the default file")
	r.writeJSON(filepath.Join(r.round, "mine.json"), findings())
	eq(t, r.ok("submit", ticket, "--reviewer", "product", "--findings", "mine.json")["vote"].(string), "APPROVE", "a relative name in the review folder")
	has(t, r.refused("already-voted", "submit", ticket, "--reviewer", "security"), "already voted")
}

func TestARefusedSubmissionSaysWhyInTheLifecycleLog(t *testing.T) {
	t.Parallel()
	r := started(t)
	r.bad("findings-unreadable", "architecture", "not json {")
	r.bad("findings-invalid", "product", findings(blocker(map[string]any{"rule": nil})))
	r.mach("submit", ticket, "--reviewer", "general", "--findings", r.file(findings())).Refused("not-a-seat")
	var got []string
	for _, e := range r.log() {
		data := e["data"].(map[string]any)
		if e["type"] == "gate.evaluated" && data["gate"] == "review.submit" {
			got = append(got, data["seat"].(string)+":"+data["reason_code"].(string))
		}
	}
	eq(t, len(got), 3, "three refusals")
	eq(t, got[0]+" "+got[1]+" "+got[2], "architecture:findings-unreadable product:findings-invalid general:not-a-seat", "codes")
}

func TestEachFindingIsChecked(t *testing.T) {
	t.Parallel()
	r := started(t)
	cases := []struct {
		items []any
		want  string
	}{
		{[]any{"a string"}, "Finding 1 must be an object"},
		{[]any{note(nil), blocker(map[string]any{"severity": "critical"})}, "Finding 2: 'severity' must be 'blocker'"},
		{[]any{note(map[string]any{"title": " "})}, "needs a 'title' and a 'detail'"},
		{[]any{note(map[string]any{"detail": "Fix it."})}, "needs a 'title' and a 'detail'"},
		{[]any{blocker(map[string]any{"rule": nil})}, "a blocker must name the 'rule' it breaks"},
		{[]any{blocker(map[string]any{"rule": "  "})}, "a blocker must name the 'rule' it breaks"},
		{[]any{blocker(map[string]any{"file": nil, "line": nil})}, "a blocker must name the 'file'"},
		{[]any{blocker(map[string]any{"file": "app/nothing.py"})}, "file 'app/nothing.py' does not exist in the ticket's checkout"},
		{[]any{note(map[string]any{"file": "app/nothing.py"})}, "file 'app/nothing.py' does not exist in the ticket's checkout"},
		{[]any{blocker(map[string]any{"line": 99})}, "line 99 is not a line of app/invite.py"},
		{[]any{blocker(map[string]any{"line": 0})}, "line 0 is not a line of app/invite.py"},
		{[]any{blocker(map[string]any{"line": "2"})}, "is not a line of app/invite.py"},
		{[]any{blocker(map[string]any{"line": true})}, "is not a line of app/invite.py"},
		{[]any{blocker(map[string]any{"file": "evidence/missing.log", "line": nil})}, "file 'evidence/missing.log' does not exist"},
		{[]any{blocker(map[string]any{"class": "style"})}, "'class' may only be 'security'"},
		{[]any{security("severe", nil)}, "'impact' must be one of critical, high, medium, low"},
		{[]any{blocker(map[string]any{"impact": "high"})}, "'impact' rates a security finding; add \"class\": \"security\""},
		{[]any{note(map[string]any{"class": "security", "impact": "critical"})}, "a critical-impact security finding must be a blocker"},
		{[]any{security("high", map[string]any{"rule": nil})}, "a blocker must name the 'rule'"},
	}
	for _, c := range cases {
		has(t, r.bad("findings-invalid", "architecture", map[string]any{"summary": summaryText, "findings": c.items}), c.want)
	}
	outside := filepath.Join(filepath.Dir(r.Dir), "outside.txt")
	os.WriteFile(outside, []byte("not part of the cell\n"), 0o644)
	has(t, r.bad("findings-invalid", "architecture", findings(blocker(map[string]any{"file": outside, "line": 1}))), "does not exist in the ticket's checkout")
}

func TestEvidenceAndCellPathsResolveAgainstTheTicketsFolder(t *testing.T) {
	t.Parallel()
	r := started(t)
	recorded := r.vote("product", blocker(map[string]any{"file": "evidence/consumer-run.log", "line": 1, "rule": "AC-01"}),
		note(map[string]any{"file": "plan.md", "line": 3}), note(map[string]any{"file": "review/round-1/diff.patch"}))
	eq(t, recorded["vote"].(string), "REJECT", "vote")
	eq(t, num(recorded["blockers"]), 1, "blockers")
	eq(t, num(recorded["notes"]), 2, "notes")
}

func TestASeatMustBeOnThePanelAndVotesOnce(t *testing.T) {
	t.Parallel()
	r := started(t)
	has(t, r.bad("not-a-seat", "general", findings()), "'general' is not a seat on this panel. Seats: architecture, product, security.")
	eq(t, r.vote("security")["vote"].(string), "APPROVE", "first vote")
	m, _ := r.submit("security", blocker(nil)).Refused("already-voted")
	has(t, m, "The security reviewer has already voted")
	eq(t, r.readJSON(filepath.Join(r.round, "votes", "security.json"))["vote"].(string), "APPROVE", "the first vote stands")
}

func TestTheVoteFollowsFromTheFindings(t *testing.T) {
	t.Parallel()
	r := started(t)
	approve := r.vote("architecture", note(nil), note(map[string]any{"title": "Second   note\n here"}))
	eq(t, approve["vote"].(string)+"/"+itoa(num(approve["notes"])), "APPROVE/2", "notes approve")
	reject := r.vote("security", note(nil), blocker(nil))
	eq(t, reject["vote"].(string), "REJECT", "a blocker rejects")
	stored := r.readJSON(filepath.Join(r.round, "votes", "security.json"))
	eq(t, stored["summary"].(string), summaryText, "summary")
	eq(t, stored["head"].(string), r.GitIn(r.work, "rev-parse", "HEAD"), "head")
	f := stored["findings"].([]any)[1].(map[string]any)
	eq(t, len(f), 6, "a finding without the new fields keeps its shape")
	eq(t, stored["findings"].([]any)[0].(map[string]any)["file"], any(nil), "no file is null")
	title := r.readJSON(filepath.Join(r.round, "votes", "architecture.json"))["findings"].([]any)[1].(map[string]any)["title"]
	eq(t, title.(string), "Second note here", "the title's spaces are folded")
	if _, ok := stored["scan_answers"]; ok {
		t.Fatal("an unflagged vote holds scan answers")
	}
}

func TestTheSecuritySeatsFindingsAreSecurityClass(t *testing.T) {
	t.Parallel()
	r := started(t)
	r.vote("security", blocker(map[string]any{"impact": "critical"}), note(map[string]any{"impact": "low"}))
	stored := r.readJSON(filepath.Join(r.round, "votes", "security.json"))["findings"].([]any)
	for i, impact := range []string{"critical", "low"} {
		f := stored[i].(map[string]any)
		eq(t, f["class"].(string)+"/"+f["impact"].(string), "security/"+impact, "class and impact")
	}
}

func TestAVoteForAnOlderBuildIsRefused(t *testing.T) {
	t.Parallel()
	r := started(t)
	r.commitInWork(map[string]string{"late.txt": "late\n"})
	has(t, r.bad("not-started", "security", findings()), "Review has not started for this build")
}
