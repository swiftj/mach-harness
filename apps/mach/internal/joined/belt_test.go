package joined_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json/v2"
	"io"
	"mach/internal/testkit"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// revise takes a ticket sent back with findings through one revision round, as the build skill says: revise, one
// docs task added and done, finish.
func (b *belt) revise(findings string, round int) {
	b.t.Helper()
	b.ok("build", "revise", ticketID, "--findings", findings)
	id := "R" + string(rune('0'+round)) + "-T01"
	b.ok("build", "add-task", ticketID, "--kind", "docs", "--text", "Explain round "+string(rune('0'+round))+" (FR-01)", "--file", "README.md")
	b.put(map[string]string{"README.md": "# Sample\n\nRound " + string(rune('0'+round)) + ".\n"})
	b.ok("build", "done", ticketID, id)
	b.ok("build", "finish", ticketID)
}

// One ticket through every station, as tests/test_lifecycle.py WholeBeltTest takes it: a failed verification, two
// review rounds (the first rejected), a person's approval the project's settings ask for at Medium risk, a person's
// merge and a cleanup that keeps the archive. The history replayed from the archive holds every station's visit in
// order with its outcome.
func TestTheWholeBeltInOneHistory(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	b := onBelt(t, "planned")
	b.Record(".factory/config.json", map[string]any{"review": map[string]any{"medium": map[string]any{"human_approval": true}}})
	// The audit is the repository's; it is recorded in the ticket that waits on it. Without its commands run it is Bronze.
	b.Mach("audit", "run", "--no-run")
	b.Mach("audit", "gate").Refused("audit-bronze")
	b.audit()
	b.Mach("verify", "start", ticketID).Refused("wrong-stage")
	b.ok("build", "start", ticketID)
	b.build("T01", "T05")
	b.ok("build", "finish", ticketID)

	if v := b.verify("AC-02"); v["status"] != "FAIL_WITH_EVIDENCE" {
		t.Fatalf("round 1's verification: %v", v)
	}
	b.revise(filepath.Join(b.cell, "evidence", "findings.md"), 1)
	if v := b.verify(); v["status"] != "PASS" {
		t.Fatalf("round 2's verification: %v", v)
	}
	if d := b.review("architecture", "product"); d["outcome"] != "REJECTED" {
		t.Fatalf("review round 1: %v", d)
	}
	b.revise(filepath.Join(b.cell, "review", "round-2", "findings.md"), 2)
	if v := b.verify(); v["status"] != "PASS" {
		t.Fatalf("round 3's verification: %v", v)
	}
	if d := b.review(); d["outcome"] != "AWAITING_HUMAN" {
		t.Fatalf("review round 2: %v", d)
	}
	b.ok("review", "approve-human", ticketID, "--by", "Sam Approver")
	landed := b.merged()
	live, err := os.ReadFile(filepath.Join(b.cell, "lifecycle.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	done := b.ok("cleanup", "run", ticketID, "--keep-archive")
	if done["archive"] != ".factory/archive/LOCAL-001.tar.gz" || b.Exists(".factory/worktrees/LOCAL-001") {
		t.Fatalf("cleanup: %v", done)
	}

	archived := member(t, b.Path(".factory/archive/LOCAL-001.tar.gz"), "LOCAL-001/lifecycle.jsonl")
	if !bytes.HasPrefix(archived, live) {
		t.Fatal("the archive does not keep the whole live history unchanged")
	}
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(archived)), "\n") {
		r := map[string]any{}
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		records = append(records, r)
	}
	for i, r := range records {
		if r["seq"] != float64(i+1) || r["ticket_id"] != ticketID {
			t.Fatalf("record %d: seq %v, ticket %v", i, r["seq"], r["ticket_id"])
		}
	}
	if text := string(archived); strings.Contains(text, "Sam Approver") || strings.Contains(text, verifyNote) || strings.Contains(text, blockerText) ||
		strings.Contains(text, b.Dir) {
		t.Error("the history holds a person's name, a note, a finding's text or an absolute path")
	}

	type visit struct{ visit, outcome string }
	var entered []string
	var exited []visit
	for _, r := range records {
		v, _ := r["visit"].(string)
		switch r["type"] {
		case "station.entered":
			entered = append(entered, v)
		case "station.exited":
			out, _ := r["data"].(map[string]any)["outcome"].(string)
			exited = append(exited, visit{v, out})
		}
	}
	wantEntered := []string{"groom#1", "plan#1", "audit#1", "build#1", "verify#1", "build#2", "verify#2", "review#1", "build#3", "verify#3",
		"review#2", "human-approval#1", "merge#1", "cleanup#1"}
	if !slices.Equal(entered, wantEntered) {
		t.Errorf("visits: %v", entered)
	}
	wantExited := []visit{{"groom#1", "spec-ready"}, {"plan#1", "planned"}, {"audit#1", "bronze"}, {"build#1", "built"}, {"verify#1", "FAIL_WITH_EVIDENCE"},
		{"build#2", "built"}, {"verify#2", "PASS"}, {"review#1", "REJECTED"}, {"build#3", "built"}, {"verify#3", "PASS"}, {"review#2", "AWAITING_HUMAN"},
		{"human-approval#1", "approved"}, {"merge#1", "merged"}, {"cleanup#1", "merged"}}
	if !slices.Equal(exited, wantExited) {
		t.Errorf("outcomes: %v", exited)
	}

	var tasks, refusedAtVerify, decided []string
	for _, r := range records {
		data, _ := r["data"].(map[string]any)
		switch {
		case r["type"] == "build.task_completed":
			tasks = append(tasks, data["task"].(string)+" "+data["step"].(string))
		case r["type"] == "gate.evaluated" && r["station"] == "verify" && data["outcome"] == "refuse":
			refusedAtVerify = append(refusedAtVerify, r["visit"].(string)+" "+data["gate"].(string)+" "+data["reason_code"].(string))
		case r["type"] == "review.decided":
			decided = append(decided, r["visit"].(string)+" "+data["decision"].(string))
		}
	}
	if want := []string{"T01 red", "T02 green", "T03 red", "T04 green", "T05 done", "R1-T01 done", "R2-T01 done"}; !slices.Equal(tasks, want) {
		t.Errorf("tasks completed: %v", tasks)
	}
	if want := []string{"verify#1 verify.start wrong-stage", "verify#1 verify.verdict FAIL_WITH_EVIDENCE"}; !slices.Equal(refusedAtVerify, want) {
		t.Errorf("verify's refusals: %v", refusedAtVerify)
	}
	if want := []string{"review#1 REJECTED", "review#2 AWAITING_HUMAN"}; !slices.Equal(decided, want) {
		t.Errorf("review's decisions: %v", decided)
	}
	var completed map[string]any
	for _, r := range records {
		if r["type"] == "merge.completed" {
			completed = r["data"].(map[string]any)
		}
	}
	if completed == nil || completed["method"] != "local" || completed["pull_request"] != nil {
		t.Fatalf("merge.completed: %v (%v)", completed, landed)
	}
	parent := strings.TrimSpace(b.Git("rev-parse", "--short=12", completed["landed_commit"].(string)+"^"))
	if parent != completed["approved_commit"] {
		t.Errorf("what landed is not the approved commit with the change record on top: %s, approved %v", parent, completed["approved_commit"])
	}
}

// member is one file of a .tar.gz archive.
func member(t *testing.T, archive, name string) []byte {
	t.Helper()
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	r := tar.NewReader(z)
	for {
		h, err := r.Next()
		if err == io.EOF {
			t.Fatalf("%s has no %s", archive, name)
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == name {
			data, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
	}
}
