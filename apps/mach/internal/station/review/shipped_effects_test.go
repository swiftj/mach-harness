package review

import (
	"context"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/station/merge/record"
	"mach/internal/store"
	"mach/internal/work"
)

// 0.38.1's tests/test_mach_shipped_effects.py::ExceptionRenewalTest: an expired exception may be renewed on a branch the
// merge station already added its change record commit to, and only when that commit changes nothing but the record.
// The need is filled as internal/joined fills it: the merge station's record.Holds.
func TestAnExpiredExceptionIsRenewedOverTheMergeStationsRecordCommit(t *testing.T) {
	for _, c := range []struct {
		name  string
		extra map[string]string
	}{{"the record alone", nil}, {"a record commit that changes anything else", map[string]string{"app/invite.py": "def invite(email):\n    return None\n"}}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r, _ := veto(t, vetoed{})
			r.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{
				ChangeRecordHolds: func(ctx context.Context, workDir string, raw jsontext.Value, head string, bases []string) bool {
					var e record.Entry
					if len(raw) == 0 || store.Unmarshal(raw, &e) != nil {
						return false
					}
					return record.Holds(ctx, workDir, &e, head, bases...)
				}})}
			r.excepted(p1(), "--by", "Dana Smith", "--reason", reason, "--expires", today)
			r.expire()
			approved := r.decision()["head"].(string)
			files := map[string]string{"docs/changes/LOCAL-001.md": "# Change record\n"}
			for name, text := range c.extra {
				files[name] = text
			}
			tip := strings.TrimSpace(r.commitInWork(files))
			r.edit("cell.json", map[string]any{"change_record": map[string]any{"version": 1, "path": "docs/changes/LOCAL-001.md",
				"sha256": strings.Repeat("0", 64), "parent": approved, "commit": tip}})
			if c.extra != nil {
				has(t, r.exceptRefused("code-changed", p1(), "--by", "Lee Park", "--reason", reason, "--expires", tomorrow),
					"no longer the commit the panel reviewed")
				return
			}
			renewed := r.excepted(p1(), "--by", "Lee Park", "--reason", reason, "--expires", tomorrow)
			eq(t, renewed["outcome"].(string), "APPROVED", "outcome")
			eq(t, renewed["renewal"].(bool), true, "renewal")
		})
	}
}

// 0.38.1's tests/test_mach_shipped_effects.py::ReviewDeltaTest: a later round's delta after the build station merged main
// into the branch at the revision holds only the revision's own work. The build station's merge is stood in for by
// git and the record it writes (build-report.json main_merges.merges, as 0.38.1's build.py writes it).
func TestMainMergedInAtTheRevisionIsNotThisRoundsChange(t *testing.T) {
	for _, c := range []struct {
		name    string
		matched bool // the recorded merge was made at the earlier round's head
	}{{"merged at the revision", true}, {"a merge recorded at another commit", false}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := verified(t)
			r.start()
			r.cast("architecture", "security")
			eq(t, r.tally()["outcome"].(string), "REJECTED", "round 1")
			earlier := r.packet()["head"].(string)
			// Another ticket lands on main; the build station merges main in at the revision.
			r.Write("other/feature.py", "OTHER_TICKET = True\n")
			r.Git("add", "-A")
			r.Git("commit", "-q", "-m", "another ticket landed")
			mainCommit := strings.TrimSpace(r.Git("rev-parse", "main"))
			r.GitIn(r.work, "merge", "--no-ff", "-q", "-m", "Merge main", "main")
			mergeCommit := strings.TrimSpace(r.GitIn(r.work, "rev-parse", "HEAD"))
			at := earlier
			if !c.matched {
				at = strings.Repeat("a", 40)
			}
			r.edit("build-report.json", map[string]any{"review_loop": 1, "main_merges": map[string]any{"enabled": true,
				"merges": []any{map[string]any{"main_commit": mainCommit, "merge_commit": mergeCommit, "branch_commit": at}}}})
			r.edit("build.json", map[string]any{"loop": 1})
			r.commitInWork(map[string]string{"README.md": "# Sample\n\nAddresses are validated.\n"})
			r.reverify()
			r.round = filepath.Join(r.cell, "review", "round-2")
			eq(t, num(r.start()["round"]), 2, "round 2")
			delta := r.packet()["delta"].(map[string]any)
			files := deltaFiles(delta["files_changed"])
			if !c.matched {
				eq(t, delta["since_commit"].(string), earlier, "with no merge at the revision the delta starts at the earlier head")
				if _, said := delta["main_merged_after"]; said || !slices.Contains(files, "other/feature.py") {
					t.Fatalf("delta %v", delta)
				}
				return
			}
			eq(t, delta["since_commit"].(string), mergeCommit, "since the merge")
			eq(t, delta["main_merged_after"].(string), earlier, "main merged after")
			if !slices.Equal(files, []string{"README.md"}) {
				t.Fatalf("files changed %v", files)
			}
			text, _ := os.ReadFile(delta["diff"].(string))
			if strings.Contains(string(text), "OTHER_TICKET") {
				t.Fatal("the delta holds main's work")
			}
			has(t, r.bad("findings-invalid", "architecture", findings(blocker(map[string]any{"file": "other/feature.py", "line": 1}))),
				"did not change since the previous round")
			eq(t, r.vote("architecture", blocker(map[string]any{"file": "README.md", "line": 1}))["vote"].(string), "REJECT", "a blocker in what changed")
		})
	}
}

func deltaFiles(v any) []string {
	var out []string
	for _, item := range v.([]any) {
		out = append(out, item.(string))
	}
	return out
}

// 0.38.1's tests/test_mach_shipped_effects.py::TuningRecordTest: the merge station's change record on a factory-tuning
// ticket's branch is not judged as the ticket's change; any other file outside the tuning files is.
func TestTheChangeRecordIsNotJudgedAsTheTuningTicketsChange(t *testing.T) {
	t.Parallel()
	files := []string{"REVIEW.md", "tests/test_rules.py", "docs/changes/LOCAL-001.md"}
	with := &round{cell: &work.Cell{StationFields: work.StationFields{ChangeRecord: &work.ChangeRecord{Path: "docs/changes/LOCAL-001.md"}}}}
	without := &round{cell: &work.Cell{}}
	if got := with.tuningOutside(files); len(got) != 0 {
		t.Errorf("with the record: %v", got)
	}
	if got := without.tuningOutside(files); !slices.Equal(got, []string{"docs/changes/LOCAL-001.md"}) {
		t.Errorf("without the record: %v", got)
	}
	if got := with.tuningOutside(append(files, "docs/changes/OTHER.md")); !slices.Equal(got, []string{"docs/changes/OTHER.md"}) {
		t.Errorf("another record: %v", got)
	}
}
