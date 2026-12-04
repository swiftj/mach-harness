package pickup

import (
	"context"
	"strings"
	"testing"
	"time"

	"mach/internal/refusal"
	"mach/internal/testkit"
)

func TestClassify(t *testing.T) {
	for text, want := range map[string]string{
		"API Error: getaddrinfo ENOTFOUND api.anthropic.com": "network",
		"529 Overloaded":                       "overloaded",
		"429 too many requests":                "rate-limit",
		"API Error: 503 service unavailable":   "server-error",
		"Your credit balance is too low (429)": "",
		"the test failed":                      "",
	} {
		if got := Classify(text); got != want {
			t.Errorf("Classify(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestThreeStartsAgainThenAStopForAPerson(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	for i, wait := range Waits {
		a, err := RecordEnding(p.Dir, "LOCAL-001", "build", "network", "conversation", "/mach", now)
		if err != nil || !a.Retry || a.Try != i+1 || a.WaitSeconds != int(wait.Seconds()) {
			t.Fatalf("try %d: %+v %v", i+1, a, err)
		}
	}
	a, _ := RecordEnding(p.Dir, "LOCAL-001", "build", "network", "conversation", "/mach", now)
	if !a.Stopped || !strings.Contains(a.Said, "/mach decide LOCAL-001") {
		t.Fatalf("%+v", a)
	}
	if stop, tries := Stopped(p.Dir, "LOCAL-001"); stop == nil || tries != 4 {
		t.Fatalf("stop %+v %d", stop, tries)
	}
	if ok, _ := CarryOn(p.Dir, "LOCAL-001", "Dana", now); !ok {
		t.Fatal("carry on cleared nothing")
	}
	if stop, _ := Stopped(p.Dir, "LOCAL-001"); stop != nil {
		t.Fatal("still stopped after carry on")
	}
	if ok, _ := CarryOn(p.Dir, "LOCAL-001", "Dana", now); ok {
		t.Fatal("nothing left to carry on")
	}
}

func TestAMovedTicketStartsTheCountAgainAndWaitWaits(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	_, _ = RecordEnding(p.Dir, "LOCAL-002", "build", "cut-off", "belt", "/mach", now)
	p.Record(".factory/worktrees/LOCAL-002/cell.json", map[string]any{"stage": "built"})
	a, _ := RecordEnding(p.Dir, "LOCAL-002", "build", "cut-off", "belt", "/mach", now)
	if a.Try != 1 {
		t.Fatalf("the count did not start again: %+v", a)
	}
	clock := now
	slept := time.Duration(0)
	w := Wait(context.Background(), p.Dir, "LOCAL-002", WaitAtMost, func() time.Time { return clock },
		func(_ context.Context, d time.Duration) { slept += d; clock = clock.Add(d) })
	// 60 seconds is less than the most one call waits, so one call waits it out and the time has come.
	if !w.Ready || w.SecondsLeft != 0 || slept != 60*time.Second {
		t.Fatalf("%+v slept %v", w, slept)
	}
	if _, err := RecordEnding(p.Dir, "LOCAL-002", "build", "nope", "belt", "/mach", now); !refusal.Is(err, "interrupted-invalid") {
		t.Fatalf("an unknown code must be refused: %v", err)
	}
}
