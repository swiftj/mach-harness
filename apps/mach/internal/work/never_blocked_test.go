package work

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// From 0.38.1's tests/test_never_blocked.py DisplacedWorkerTest.

// An old pair of specs under one number, both on the main branch, never blocks re-finalizing either: the allocator names
// both files and counts the number once, and the spec's duplicate finding is a warning naming which one keeps it. A new
// spec taking a used number is still an error.
func TestAnOldPairOfSpecsUnderOneNumberDoesNotBlockEither(t *testing.T) {
	t.Parallel()
	p := project(t)
	names := []string{"SLICE-001-engineers-own.md", "SLICE-001-invite-teammate.md"}
	for _, name := range names {
		p.Write("specs/slices/"+name, "# SLICE-001: "+name+"\n")
	}
	p.Commit("an old pair under one number")
	used, _ := scanIDs([]string{p.Path("specs", "slices")})
	both := strings.Split(used[1], " and ")
	slices.Sort(both)
	if !slices.Equal(both, names) || len(used) != 1 {
		t.Fatalf("the allocator: %v", used)
	}
	if next := answerOf(p.Mach("intent", "next-id", "--count", "1"))["next"].([]any); len(next) != 1 || next[0] != "SLICE-002" {
		t.Fatalf("the next free number: %v", next)
	}
	finding := func() []Finding {
		return []Finding{{Severity: "error", Rule: "duplicate-slice-id", Message: "SLICE-001 is already used by " + names[0] + ". Choose a new ID with 'mach intent next-id'."}}
	}
	s := &station{}
	shown := s.adjustFindings(ctx0, p.Dir, "specs/slices/"+names[1], finding(), nil)
	if shown[0].Severity != "warning" || !strings.Contains(shown[0].Message, names[1]+" (this one, which keeps its number) and "+names[0]) {
		t.Fatalf("%+v", shown)
	}
	fresh := s.adjustFindings(ctx0, p.Dir, "specs/slices/SLICE-001-brand-new.md", finding(), nil)
	if fresh[0].Severity != "error" {
		t.Fatalf("a new spec taking a used number: %+v", fresh)
	}
}

// The holderless refusal lasts the displaced worker's claim window, counted once from the take-over.
func TestTheHolderlessRefusalLastsTheClaimWindowOnce(t *testing.T) {
	t.Parallel()
	p := project(t)
	groom(t, p)
	tk := ticket(t, p, "LOCAL-001")
	mine := NewHolder()
	if _, err := tk.Take("plan", mine, 90, false); err != nil {
		t.Fatal(err)
	}
	if err := tk.Displace([]string{NewHolder()}, "plan", "", "", mine); err != nil {
		t.Fatal(err)
	}
	if !tk.InClaimWindow(90) || tk.StationStop("", true, 90) == "" {
		t.Fatal("no holderless refusal right after the take-over")
	}
	if tk.StationStop("", false, 90) != "" || tk.StationStop(mine, true, 90) != "" {
		t.Fatal("a read, or the person's own holder, was refused")
	}
	start := p.Now()
	later := *tk
	later.Env = Env{Now: func() time.Time { return start.Add(91 * time.Minute) }, Getenv: tk.Env.Getenv}
	if later.InClaimWindow(90) {
		t.Fatal("the window did not pass")
	}
	if _, err := later.Take("plan", mine, 90, false); err != nil { // renewing the claim does not start the window again
		t.Fatal(err)
	}
	if later.InClaimWindow(90) || later.StationStop("", true, 90) != "" {
		t.Fatal("the holderless refusal outlasted the window")
	}
}
