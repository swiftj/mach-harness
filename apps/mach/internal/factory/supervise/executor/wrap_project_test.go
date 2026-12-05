package executor

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"mach/internal/testkit"
)

// The run knows its one project as well as its ID: every mach command in it refuses another project (the command
// tree's check), and it cannot be told otherwise, since a command that sets a variable first is not one its rules allow.
func TestTheRunIsToldItsOwnProject(t *testing.T) {
	p := testkit.New(t)
	p.Program("claude", `echo "$MACH_EXECUTION_PROJECT" > "$PWD/seen-project"`)
	id := "x0123456789ac"
	if _, err := Prepare(p.Dir, id, []string{"claude"}, 5, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := Wrap(context.Background(), System(), p.Dir, id, append(os.Environ(), "MACH_EXECUTION_PROJECT=/somewhere/else")); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(p.Read("seen-project")); got != p.Dir {
		t.Errorf("the run's project: %q", got)
	}
}
