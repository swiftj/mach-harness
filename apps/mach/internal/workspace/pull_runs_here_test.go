package workspace

import (
	"strings"
	"testing"

	"mach/internal/testkit"
)

// From 0.38.1's tests/test_pull_runs_here.py WorktreeHintTest: the setting is suggested only while it is off; when it is on, what
// Git was refused is said instead.
func TestTheHintReadsTheSettingFirst(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	if got := settingHint(ctx, p.Dir); got != neitherHint || !strings.Contains(got, "git config extensions.worktreeConfig true") {
		t.Fatalf("off: %q", got)
	}
	p.Git("config", "extensions.worktreeConfig", "true")
	got := settingHint(ctx, p.Dir)
	if strings.Contains(got, "git config extensions.worktreeConfig true") || !strings.Contains(got, "extensions.worktreeConfig is already on in this repository") ||
		!strings.Contains(got, ".git/worktrees") {
		t.Errorf("on: %q", got)
	}
}
