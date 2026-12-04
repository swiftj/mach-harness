package provenance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"os"
	"strings"
	"testing"

	"mach/internal/testkit"
)

func installed(p *testkit.Project) string {
	p.Write(".claude/skills/mach-build/SKILL.md", "build\n")
	p.Write(".claude/skills/mach-build/scripts/x.pyc", "compiled\n")
	p.Write(".claude/skills/mach/SKILL.md", "run\n")
	p.Write(".claude/skills/own/SKILL.md", "a person's own skill\n")
	p.Write(".claude/agents/mach-builder.md", "builder\n")
	p.Write(".claude/agents/helper.md", "a person's own agent\n")
	p.Write(".claude/workflows/mach-belt.js", "belt\n")
	p.Write(".factory/.mach-manifest.json", `{"version": "0.50.0"}`)
	return p.Path(".claude")
}

func TestCanonicalIsTheJSONZeroThreeEightHashed(t *testing.T) {
	data, err := Canonical(map[string]any{"b": []any{1, 2.0, "é"}, "a": map[string]any{"x": 1.5}})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != "21a3481e38b382657a1379762cf1fb91bcb227ba248a293b5ee3bccd229ebe4d" {
		t.Errorf("canonical numbers and ASCII, as 0.38.1: %s %s", data, got)
	}
}

func TestTheSnapshotHoldsDigestsVersionsAndIdentifiersOnly(t *testing.T) {
	p := testkit.New(t)
	dir := installed(p)
	p.Write(".factory/config.json", `{"models": {"build": "opus", "planning": "arn:aws:bedrock:us-east-1::foundation-model/x"}, "review": {"max_loops": 3.0, "high": {"approvals": 3}}, "factory": {"max_parallel": 2}}`)
	p.Write(".factory/worktrees/14/cell.json", `{"risk": "High", "app_type": "web"}`)
	merge := true
	c := Capture(context.Background(), p.Dir, dir, "project", PolicyIn{Autonomy: "supervised", MaxRisk: "High", AllowMerge: &merge,
		AllowedTools: []string{"Read", "Bash(" + p.Dir + "/.factory/bin/mach *)"}}, "14", SourceIn{Commit: "abcdef1234567"})
	s := c.Provenance
	if s == nil || c.ProvenanceReason != "" {
		t.Fatalf("captured: %+v", c)
	}
	if s.Line.Count != 4 || s.Line.Files["skill:mach-build"] == "" || s.Line.Files["skill:mach"] == "" || s.Line.Files["workflow:mach-belt"] == "" || *s.Mach.Version != "0.50.0" || *s.Mach.Install != "project" {
		t.Errorf("the line and MACH: %+v %+v", s.Line, s.Mach)
	}
	if s.Config.Models["build"] != "opus" || !strings.HasPrefix(s.Config.Models["planning"], "sha256:") || *s.Config.Review.MaxLoops != 3 || *s.Config.MaxParallel != 2 {
		t.Errorf("the config as configured, a model name that is not an identifier as its digest: %+v", s.Config)
	}
	if *s.Ticket.Risk != "High" || *s.Source.Commit != "abcdef1234567" || *s.Policy.AllowedToolsCount != 2 {
		t.Errorf("%+v %+v %+v", s.Ticket, s.Source, s.Policy)
	}
	data, _ := json.Marshal(s)
	if strings.Contains(string(data), p.Dir) || strings.Contains(string(data), "Bash(") {
		t.Error("no path and no tool list is recorded")
	}
	// The same files, settings and policy in another folder give the same config_id: the project's path is not in it.
	q := testkit.New(t)
	q.Write(".factory/config.json", p.Read(".factory/config.json"))
	q.Write(".factory/.mach-manifest.json", `{"version": "0.50.0"}`)
	other := Capture(context.Background(), q.Dir, dir, "project", PolicyIn{Autonomy: "supervised", MaxRisk: "High", AllowMerge: &merge,
		AllowedTools: []string{"Read", "Bash(" + q.Dir + "/.factory/bin/mach *)"}}, "14", SourceIn{})
	if other.Provenance.ConfigID != s.ConfigID {
		t.Error("config_id compares configuration and nothing else")
	}
}

func TestAnyFailureIsRecordedAsSuchAndNeverRaised(t *testing.T) {
	p := testkit.New(t)
	dir := installed(p)
	if err := os.Chmod(p.Path(".claude/skills/mach-build/scripts"), 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(p.Path(".claude/skills/mach-build/scripts"), 0o755)
	c := Capture(context.Background(), p.Dir, dir, "project", PolicyIn{}, "14", SourceIn{})
	if c.Provenance != nil || c.ProvenanceReason != Reason {
		t.Errorf("an unreadable folder fails the capture instead of a partial digest: %+v", c)
	}
}

func TestAbsentSettingsAreNotRecordedNeverDefaulted(t *testing.T) {
	p := testkit.New(t)
	if c := ConfigOf(p.Dir); c.Recorded || c.Digest != nil || c.Models != nil {
		t.Errorf("%+v", c)
	}
	p.Write(".factory/config.json", `{"review": {"security_veto": "no"}}`)
	if c := ConfigOf(p.Dir); c.Review.SecurityVeto != nil || c.Review.MaxLoops != nil {
		t.Errorf("unusable values are null: %+v", c.Review)
	}
}
