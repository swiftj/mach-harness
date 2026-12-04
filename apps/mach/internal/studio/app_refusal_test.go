package studio

import (
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/studio/product"
	"mach/internal/testkit"
)

// With --app, a refusal's next step is part of its message, as 0.38.1's was: the app shows the message whole, so the
// person reads what to do next there. The terminal keeps it apart, under next, with the command to type.

func studioRefused(t *testing.T, p *testkit.Project, code string, args ...string) (message, next string) {
	t.Helper()
	return p.Mach(append([]string{"studio"}, args...)...).Refused(code)
}

func TestTheAppReadsTheNextStepInTheMessage(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{})}

	message, next := studioRefused(t, p, product.CodeNoProject, "epic", "add", "--title", "T", "--criterion", "C", "--app")
	if message != "No project yet. Define the project first." || next != "" {
		t.Fatalf("app: %q %q", message, next)
	}
	message, next = studioRefused(t, p, product.CodeNoProject, "epic", "add", "--title", "T", "--criterion", "C")
	if message != "No project yet." || !strings.Contains(next, "mach studio project init") {
		t.Fatalf("terminal: %q %q", message, next)
	}
}

func TestAnApprovedSliceIsSaidInWords(t *testing.T) {
	t.Parallel()
	p := onMemory(t, "full")
	message, next := studioRefused(t, p, product.CodeReopenSlice, "slice", "set", "SLICE-001", "--title", "New", "--app")
	if message != "SLICE-001 is approved. To change an approved slice, reopen it first." || next != "" {
		t.Fatalf("app: %q %q", message, next)
	}
	message, next = studioRefused(t, p, product.CodeReopenSlice, "slice", "set", "SLICE-001", "--title", "New")
	if message != "SLICE-001 is approved." || !strings.Contains(next, "mach studio slice reopen SLICE-001") {
		t.Fatalf("terminal: %q %q", message, next)
	}
	shown := answer(t, p, "slice", "show", "SLICE-001")
	if shown["edit_refusal"] != "SLICE-001 is approved. To change an approved slice, reopen it first." {
		t.Fatalf("slice show: %v", shown["edit_refusal"])
	}
}

func TestAnAppNextStepNeverNamesACommand(t *testing.T) {
	t.Parallel()
	for _, r := range []struct{ code, next, want string }{
		{"x", "Run mach studio refresh.", ""},
		{"x", "Use /mach 14.", ""},
		{"x", "Refresh, then try again.", "Refresh, then try again."},
		{product.CodeNoSlice, "See the slices with mach studio status.", ""},
	} {
		if got := appNext(refusal.New(r.code, "m").Then(r.next)); got != r.want {
			t.Errorf("%q: %q, want %q", r.next, got, r.want)
		}
	}
}
