package belt_test

import (
	"strings"
	"testing"

	"mach/internal/testkit"
)

// `adr renumber` gives an ADR the next free number in the working tree, commits nothing and says to open a pull request;
// a file that is not an ADR is refused. From 0.38.1's tests/test_team_ids.py AdrNumberTest. What the renumber changes is the adr
// package's (internal/adr TestTwoEngineersTakeOneADRNumberAndTheProblemSaysHowToRenumber).
func TestTheRenumberCommand(t *testing.T) {
	t.Parallel()
	p := on(t, testkit.New(t), needs())
	p.Write("docs/adr/0001-use-sqlite.md", "---\nstatus: accepted\ndate: 2026-11-20\n---\n\n# Use SQLite\n\n## Context and problem statement\n\nUse SQLite.\n\n"+
		"## Decision outcome\n\nUse SQLite.\n")
	head := p.Commit("an ADR")
	got := answer(p.Mach("adr", "renumber", "docs/adr/0001-use-sqlite.md"))
	to, _ := got["to"].(map[string]any)
	if s(got, "status") != "RENUMBERED" || got["committed"] != false || s(to, "id") != "ADR-0002" || !strings.Contains(s(got, "next"), "open a pull request") {
		t.Fatalf("renumber: %v", got)
	}
	if strings.TrimSpace(p.Git("rev-parse", "HEAD")) != strings.TrimSpace(head) || !p.Exists("docs/adr/0002-use-sqlite.md") {
		t.Fatal("committed, or not written")
	}
	r := p.Mach("adr", "renumber", "README.md")
	if r.Code == 0 || !strings.Contains(r.Stdout+r.Stderr, "is not an ADR file") {
		t.Fatalf("README.md: %d %s %s", r.Code, r.Stdout, r.Stderr)
	}
}
