package review

import (
	"context"
	"encoding/json/v2"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mach/internal/store"
)

// Every review record 0.38.1 wrote, read into this package's types and written back, holds the same JSON.
func TestThe0381ReviewRecordsSurviveAReadAndAWrite(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"review-round-1", "revising", "approved", "awaiting-human", "stopped", "merged"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, name)
			seen := 0
			filepath.WalkDir(filepath.Join(r.cell, "review"), func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(path, ".json") {
					return err
				}
				var v any
				switch {
				case d.Name() == "packet.json":
					v = &Packet{}
				case d.Name() == "decision.json":
					v = &Decision{}
				case d.Name() == "ratings.json":
					v = &Ratings{}
				case filepath.Base(filepath.Dir(path)) == "votes":
					v = &Vote{}
				default:
					return nil
				}
				seen++
				original, _ := os.ReadFile(path)
				if err := store.Unmarshal(original, v); err != nil {
					t.Fatalf("%s: %v", path, err)
				}
				written, err := store.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				var a, b any
				json.Unmarshal(original, &a)
				json.Unmarshal(written, &b)
				if !reflect.DeepEqual(a, b) {
					t.Errorf("%s changed on a read and a write:\nbefore %s\nafter  %s", path, original, written)
				}
				return nil
			})
			if seen == 0 {
				t.Fatal("no review record in the fixture")
			}
		})
	}
}

// review-round-1: three votes cast by 0.38.1, not yet tallied. mach tallies it as 0.38.1 did.
func TestTheReviewRound1FixtureIsTallied(t *testing.T) {
	t.Parallel()
	r := newRig(t, "review-round-1")
	s := r.ok("status", ticket)
	eq(t, len(s["waiting_for"].([]any)), 0, "every seat voted")
	done := r.tally()
	eq(t, done["outcome"].(string), "REJECTED", "two of three seats rejected")
	eq(t, num(done["approvals"]), 1, "approvals")
	eq(t, r.cellJSON()["stage"].(string), "built", "back to the build station")
	stopped := newRig(t, "stopped")
	want, _ := os.ReadFile(filepath.Join(stopped.cell, "review", "round-1", "findings.md"))
	got, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	eq(t, string(got), string(want), "findings.md as 0.38.1 wrote it for the same votes")
	d := r.decision()
	refs := d["blockers_by_seat"].(map[string]any)["architecture"].(map[string]any)["other"].([]any)
	eq(t, refs[0].(string), "1/architecture/1", "references")
	eq(t, d["exceptable"].(bool), false, "nothing to except")
}

// awaiting-human: High risk approved by the panel; a person's approval carries it on.
func TestTheAwaitingHumanFixtureIsApprovedByAPerson(t *testing.T) {
	t.Parallel()
	r := newRig(t, "awaiting-human")
	done := r.ok("approve-human", ticket, "--by", "Dana Smith")
	eq(t, done["outcome"].(string), "APPROVED", "outcome")
	eq(t, r.cellJSON()["stage"].(string), "approved", "stage")
	d := r.decision()
	eq(t, d["human_approval"].(map[string]any)["by"].(string), "Dana Smith", "who")
	eq(t, d["human_approval_reasons"].([]any)[0].(string), "the change is High risk", "the reasons 0.38.1 recorded stay")
}

// approved: round 2 approved; the status says so and nothing waits.
func TestTheApprovedFixtureReadsAsApproved(t *testing.T) {
	t.Parallel()
	r := newRig(t, "approved")
	s := r.ok("status", ticket)
	eq(t, s["stage"].(string)+"/"+s["review"].(string), "approved/APPROVED", "status")
	eq(t, num(s["round"]), 2, "round 2")
	r.refused("wrong-stage", "start", ticket)
	r.round = filepath.Join(r.cell, "review", "round-2")
	r.ok("rate", ticket, "--finding", "1/product/1", "--useful")
}

// stopped: escalated in its last round by ordinary blockers. Nothing to except; the walkthrough is told why.
func TestTheStoppedFixtureHasNoVetoToExcept(t *testing.T) {
	t.Parallel()
	r := newRig(t, "stopped")
	_, err := New(Needs{}).ExceptionState(context.Background(), mustTicket(t, r))
	if err == nil || !strings.Contains(err.Error(), "rejected by ordinary blockers") {
		t.Fatalf("got %v", err)
	}
	eq(t, mustTicket(t, r).LastFailure().Station, "review", "work reads the review's stop")
}

// revising: round 1 rejected and a revision started; once it is built and verified again, round 2 starts with a delta.
func TestTheRevisingFixtureIsReviewedAgainWithADelta(t *testing.T) {
	t.Parallel()
	r := newRig(t, "revising")
	r.refused("wrong-stage", "start", ticket)
	r.commitInWork(map[string]string{"README.md": "# Sample\n\nAddresses are validated.\n"})
	r.edit("build-report.json", map[string]any{"review_loop": 1})
	r.reverify()
	s := r.start()
	eq(t, num(s["round"]), 2, "round 2")
	r.round = filepath.Join(r.cell, "review", "round-2")
	delta := r.packet()["delta"].(map[string]any)
	eq(t, delta["earlier_blocker_files"].([]any)[0].(string), "app/invite.py", "round 1's blockers, from 0.38.1's votes")
}
