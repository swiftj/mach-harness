package act

import (
	"context"
	"strings"
	"testing"
)

// 0.32.0: "Try the merge again" (retry-merge) and "Proven after release" (after-release) are carried out
// by decide do like carry-on: fixed vectors, each check one --check=<ID> argument.
func TestRetryMergeAndAfterReleaseVectors(t *testing.T) {
	f, r := newFake(t)
	ctx := context.Background()
	for _, reply := range []Reply{
		r.Decide(ctx, Decision{Ticket: "T-4", Option: "retry-merge"}, nil),
		r.Decide(ctx, Decision{Ticket: "T-5", Option: "after-release", Body: Body{By: str("Ann"), Reason: str("--json only the live store shows it"),
			Checks: []string{"AC-03", "R2"}}}, nil),
	} {
		if !reply.OK() {
			t.Fatalf("%+v", reply)
		}
	}
	want := [][]string{
		{"decide", "do", "T-4", "retry-merge", "--via=floor", "--json"},
		{"decide", "do", "T-5", "after-release", "--by=Ann", "--reason=--json only the live store shows it", "--check=AC-03", "--check=R2", "--via=floor", "--json"},
	}
	calls := f.calls(t)
	if len(calls) != len(want) {
		t.Fatalf("%d calls", len(calls))
	}
	for i, c := range calls {
		if strings.Join(c.Argv, "\x00") != strings.Join(append([]string{"--project=" + f.project}, want[i]...), "\x00") {
			t.Errorf("call %d: %q", i, c.Argv)
		}
	}
	if !LongOptions["retry-merge"] {
		t.Fatal("retry-merge runs the project's tests: it gets the longer time limit")
	}
}

func TestChecksOnlyForAfterRelease(t *testing.T) {
	_, r := newFake(t)
	for name, d := range map[string]Decision{
		"checks elsewhere":     {Ticket: "T-1", Option: "carry-on", Body: Body{Checks: []string{"AC-01"}}},
		"no checks":            {Ticket: "T-1", Option: "after-release", Body: Body{Reason: str("only live")}},
		"a check with spaces":  {Ticket: "T-1", Option: "after-release", Body: Body{Reason: str("only live"), Checks: []string{"AC 01"}}},
		"a check as an option": {Ticket: "T-1", Option: "after-release", Body: Body{Reason: str("only live"), Checks: []string{"--json"}}},
		"too many checks":      {Ticket: "T-1", Option: "after-release", Body: Body{Reason: str("only live"), Checks: make([]string, MaxChecks+1)}},
	} {
		if got := r.Decide(context.Background(), d, nil); got.Kind != KindInvalid {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if b, err := DecodeBody([]byte(`{"reason": "only live", "checks": ["AC-01"]}`)); err != nil || len(b.Checks) != 1 {
		t.Fatalf("%+v %v", b, err)
	}
}
