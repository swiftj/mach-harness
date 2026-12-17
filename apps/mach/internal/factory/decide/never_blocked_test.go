package decide

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/factory/decide/explain"
	"mach/internal/factory/decide/loose"
	"mach/internal/testkit"
)

// From 0.38.1's tests/test_never_blocked.py.

// EveryDecisionStateTest: every waiting state offers a way forward; abandoning is never offered (the owner's rule,
// stricter than 0.38.1, which listed it last); a state with a real way forward offers it, not only "wait"; a built
// ticket that stopped is carried on first, and one MACH cannot carry on says why and never promises it.
func TestEveryDecisionStateHasAWayForwardAndNeverOffersAbandon(t *testing.T) {
	t.Parallel()
	stage := map[string]string{"approval": "awaiting-human", "merge": "approved", "pull-request": "pr-open", "merge-stopped": "approved",
		"landed-elsewhere": "built", "already-on-main": "merged", "answers": "spec-open", "policy-owner": "spec-open", "product-answer": "spec-ready",
		"build-gate": "building", "escalated": "blocked", "stuck": "sideways", "bronze": "planned", "stopped": "building", "parked": "blocked",
		"worker-in-cell": "building", "adr-conflict": "spec-ready", "adr-acceptance": "planned", "adr-fix": "spec-ready", "adr-baseline": "spec-ready",
		"security-veto": "built", "exception-expired": "approved", "main-conflict": "built", "interrupted": "building", "dependency": "planned",
		"changes-requested": "pr-open", "landed": "merged", "large-slice": "planned", "notes-pass": "built"}
	if !slices.Equal(slices.Sorted(maps.Keys(stage)), slices.Sorted(maps.Keys(Summary))) {
		t.Fatalf("a new state is added to this test: %v", slices.Sorted(maps.Keys(Summary)))
	}
	waitingIsTheWay := []string{"product-answer", "worker-in-cell"} // the one way forward is someone else's answer arriving
	for _, built := range []bool{false, true} {
		for state, at := range stage {
			p := testkit.New(t)
			cell := map[string]any{"ticket_id": ticket, "stage": at}
			if state == "large-slice" {
				cell["plan_size"] = map[string]any{"tasks": 19, "product_files": 90, "requirements": 9, "large": []any{}}
			}
			p.Record(".factory/worktrees/"+ticket+"/cell.json", cell)
			if built {
				p.Record(".factory/worktrees/"+ticket+"/build.json", map[string]any{"loop": 2, "tasks": []any{map[string]any{"id": "T01", "status": "done"}}})
			}
			c := &cli.Call{Context: t.Context(), Project: p.Dir, Now: p.Now, Env: func(string) string { return "" }}
			n := &Needs{}
			l := &lister{c: c, n: n, cfg: config.Default(), project: p.Dir, now: p.Now().UTC(), limit: 90,
				held: map[string]loose.Obj{ticket: loose.Parse([]byte(`{"reason": "It made no progress.", "at": "2026-11-27T10:00:00Z"}`))}}
			three := 3
			item := l.record(ticket, state, explain.Step{TicketID: ticket, Stage: explain.Ptr(at)}, &explain.Report{RoundsUsed: three, MaxRounds: three})
			var keys, ahead []string
			for _, o := range item.Options {
				keys = append(keys, o.Key)
				if o.Key != "park" { // parking moves nothing on: it is never the way forward
					ahead = append(ahead, o.Key)
				}
				if o.Key == "abandon" {
					t.Errorf("%s built=%v: abandon is offered", state, built)
				}
			}
			if len(ahead) == 0 {
				t.Errorf("%s built=%v: %v", state, built, keys)
				continue
			}
			if state == "large-slice" && !slices.Equal(keys, []string{"split", "build-large", "park"}) { // 90 files is past 40 by a wide margin
				t.Errorf("large-slice: %v", keys)
			}
			if !slices.Contains(waitingIsTheWay, state) && !slices.ContainsFunc(ahead, func(k string) bool { return k != "wait" }) {
				t.Errorf("%s built=%v: only wait: %v", state, built, keys)
			}
			carried := state == "escalated" || state == "stuck"
			if built && carried && (keys[0] != "carry-on" || !item.Options[0].Recommended) {
				t.Errorf("%s built: carry-on is not first and recommended: %v", state, keys)
			}
			if built && state == "exception-expired" && !slices.Contains(keys, "carry-on") {
				t.Errorf("an expired exception is not carried on: %v", keys)
			}
			if built && (carried || state == "exception-expired") {
				if rest := slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return k == "park" }); slices.Equal(rest, []string{"run"}) {
					t.Errorf("%s: a stop is only looked at again: %v", state, keys)
				}
			}
			if !built && carried {
				if slices.Contains(keys, "carry-on") || strings.Contains(item.Situation.Summary, "can carry it on") ||
					!strings.Contains(item.Situation.Summary, "MACH cannot carry this ticket on with a fix because") {
					t.Errorf("%s not built: %v %q", state, keys, item.Situation.Summary)
				}
			}
		}
	}
}

// OneTicketTest E8: explain says a failed ticket was started before the dependency it waits for was merged.
func TestExplainSaysAFailedTicketWasStartedBeforeItsDependency(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "built", "started_before": []string{"#41"}})
	f.write(ticket, "build.json", map[string]any{"loop": 0, "tasks": []any{}})
	f.write(ticket, "evidence/summary.json", map[string]any{"status": "FAIL_WITH_EVIDENCE", "review_loop": 0, "checks": map[string]any{
		"AC-02": map[string]any{"result": "fail", "kind": "scenario", "note": "No refund row."}}})
	if r := f.explain(ticket); !strings.Contains(r.StartedBefore, "It was started before #41") {
		t.Fatalf("%+v", r)
	}
}
