package work

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	machanswer "mach/internal/answer"
	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/workspace"
)

// takenOver is LOCAL-001 opened and groomed, with a person's take-over standing: a displaced holder, a fresh claim of
// the person's, and the branch's head known. It returns the ticket, the displaced holder and a call whose notes are kept.
func takenOver(t *testing.T) (*Ticket, string, *cli.Call, *bytes.Buffer) {
	t.Helper()
	p := project(t)
	groom(t, p)
	tk := ticket(t, p, "LOCAL-001")
	gone, person := NewHolder(), NewHolder()
	if _, err := tk.Take("plan", person, 90, false); err != nil {
		t.Fatal(err)
	}
	if err := tk.Displace([]string{gone}, "plan", "", HeadOf(ctx0, tk.Path("repo")), person); err != nil {
		t.Fatal(err)
	}
	var notes bytes.Buffer
	c := &cli.Call{Context: context.Background(), Project: p.Dir, Out: &machanswer.Out{Stdout: &bytes.Buffer{}, Stderr: &notes},
		Env: func(string) string { return "" }, Now: p.Now}
	return tk, gone, c, &notes
}

func gates(tk *Ticket) []string {
	var out []string
	for _, e := range tk.Log().Events() {
		if e.Type == GateEvaluated {
			out = append(out, e.Station+" "+e.Data["gate"].(string)+" "+e.Data["reason_code"].(string))
		}
	}
	return out
}

func TestRunStationRefusesATakenOverCallAndRecordsTheGate(t *testing.T) {
	t.Parallel()
	tk, gone, c, _ := takenOver(t)
	ran := false
	call := StationCall{Changes: true, Station: "build", Gate: "build.red"}
	for _, holder := range []string{gone, ""} { // the displaced holder, and a holderless call that changes something
		call.Holder = holder
		_, err := tk.RunStation(c, call, func() (any, error) { ran = true; return nil, nil })
		if !refusal.Is(err, "taken-over") {
			t.Errorf("holder %q: %v", holder, err)
		}
	}
	if ran {
		t.Error("the command ran")
	}
	if got := gates(tk); len(got) != 2 || got[0] != "build build.red taken-over" {
		t.Errorf("gates %v", got)
	}
}

func TestRunStationLetsAHolderlessReadThrough(t *testing.T) {
	t.Parallel()
	tk, _, c, _ := takenOver(t)
	value, err := tk.RunStation(c, StationCall{Station: "build", Gate: "build.status"}, func() (any, error) { return "read", nil })
	if err != nil || value != "read" {
		t.Fatalf("%v %v", value, err)
	}
}

func TestRunStationRecordsARefusalAsAGateOnce(t *testing.T) {
	t.Parallel()
	tk, _, c, _ := takenOver(t)
	refuse := func(code string) func() (any, error) {
		return func() (any, error) { return nil, refusal.New(code, "No.") }
	}
	call := StationCall{Changes: false, Station: "verify", Gate: "verify.record", GateData: map[string]any{"item": "AC-01"}, OwnGates: []string{"own"}}
	tk.RunStation(c, call, refuse("not-built"))
	tk.RunStation(c, call, refuse("own"))
	tk.RunStation(c, call, func() (any, error) { return nil, Recorded{Refusal: refusal.New("logged", "No.")} })
	tk.RunStation(c, StationCall{Station: "verify"}, refuse("not-a-gate"))
	if got := gates(tk); len(got) != 1 || got[0] != "verify verify.record not-built" {
		t.Errorf("gates %v", got)
	}
	if e := tk.Log().Events(); e[len(e)-1].Data["item"] != "AC-01" {
		t.Errorf("gate data %v", e[len(e)-1].Data)
	}
}

func TestRunStationSaysCommitsOutsideTheStationsOnce(t *testing.T) {
	t.Parallel()
	for _, inAnswer := range []bool{false, true} {
		tk, _, c, notes := takenOver(t)
		testkitGit(t, tk.Path("repo"), "commit", "--allow-empty", "-q", "-m", "by hand")
		call := StationCall{WatchInAnswer: inAnswer}
		value, err := tk.RunStation(c, call, func() (any, error) { return &Answer{Fields: map[string]any{"warnings": []string{"earlier"}}}, nil })
		if err != nil {
			t.Fatal(err)
		}
		warnings := value.(*Answer).Fields["warnings"]
		said := strings.Count(notes.String(), "outside MACH's stations")
		if inAnswer {
			if w, ok := warnings.([]string); !ok || len(w) != 2 || !strings.Contains(w[1], "outside MACH's stations") || said != 0 {
				t.Errorf("in the answer: %v; notes %q", warnings, notes.String())
			}
		} else if said != 1 || len(warnings.([]string)) != 1 {
			t.Errorf("as a note: %v; notes %q", warnings, notes.String())
		}
		// Said once: the next call says nothing, and the commit the call ended on is a station's.
		notes.Reset()
		value, _ = tk.RunStation(c, call, func() (any, error) { return &Answer{Fields: map[string]any{}}, nil })
		if strings.Contains(notes.String(), "outside") || value.(*Answer).Fields["warnings"] != nil {
			t.Errorf("said twice: %q %v", notes.String(), value)
		}
	}
}

func TestRunStationSettlesTheCloneBeforeAndAfter(t *testing.T) {
	t.Parallel()
	tk, _, c, notes := takenOver(t)
	type settle struct {
		before, restoring bool
		branch            string
	}
	var seen []settle
	fail := ""
	stub := func(_ context.Context, _ string, w workspace.Ticket, before, restoring bool, _ time.Time) error {
		seen = append(seen, settle{before, restoring, w.Branch})
		if (fail == "before" && before) || (fail == "after" && !before) {
			return &workspace.Error{Message: "Git could not sync."}
		}
		return nil
	}
	person := tk.CurrentClaim(90).Holder
	call := StationCall{Holder: person, Settle: stub}
	if _, err := tk.RunStation(c, call, func() (any, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	branch := Val(cellOf(t, tk).Branch)
	if len(seen) != 2 || seen[0] != (settle{true, true, branch}) || seen[1] != (settle{false, false, branch}) {
		t.Errorf("settled %v", seen)
	}
	seen = nil
	call.NoRestore = true
	tk.RunStation(c, call, func() (any, error) { return nil, nil })
	if seen[0].restoring {
		t.Error("restored with NoRestore")
	}
	fail = "before"
	ran := false
	if _, err := tk.RunStation(c, call, func() (any, error) { ran = true; return nil, nil }); !refusal.Is(err, workspace.SyncFailed) || ran {
		t.Errorf("a failed sync before: %v, ran %v", err, ran)
	}
	fail = "after"
	if _, err := tk.RunStation(c, call, func() (any, error) { return nil, nil }); !refusal.Is(err, workspace.SyncFailed) {
		t.Errorf("a failed sync after a command that went through: %v", err)
	}
	notes.Reset()
	if _, err := tk.RunStation(c, call, func() (any, error) { return nil, refusal.New("own", "No.") }); !refusal.Is(err, "own") ||
		!strings.Contains(notes.String(), "warning: Git could not sync.") {
		t.Errorf("a failed sync after a refused command: %v %q", err, notes.String())
	}
	// Quiet commands are not synced.
	seen = nil
	tk.RunStation(c, StationCall{Holder: person, Settle: stub, Quiet: true}, func() (any, error) { return nil, nil })
	if len(seen) != 0 {
		t.Errorf("a quiet command was synced: %v", seen)
	}
}

func testkitGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if err := gitx.At(dir).Do(ctx0, args...); err != nil {
		t.Fatal(err)
	}
}
