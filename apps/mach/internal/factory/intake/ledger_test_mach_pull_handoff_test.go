package intake

import (
	"encoding/json/v2"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
	"mach/internal/work"
)

// 0.38.1 tests/test_mach_pull.py HandOffOnOneComputerTest: the product manager and the Factory on one computer. The
// Product Studio draft of a slice, under the name it was started with, sits beside the Factory's copy that intake names
// from the spec's title: they are one slice, never a duplicate. The intent station is the real one (withIntentStation).

const studioDraft = ".factory/studio/draft/specs/slices/SLICE-001-invite.md"

func handOffSpec(t *testing.T) string {
	return smallFixtureText(t, ".factory/worktrees/LOCAL-001/repo/specs/slices/SLICE-001-expired-invitation-message.md")
}

func pullHere(t *testing.T, p *testkit.Project, args ...string) PullReport {
	t.Helper()
	var rep PullReport
	p.Mach(append([]string{"pull"}, args...)...).OK().Into(&rep)
	return rep
}

func TestTheDraftOfTheSliceHandedOverIsNotADuplicate(t *testing.T) {
	t.Parallel()
	p := withIntentStation(t)
	smallFolder(t, p, 1, nil)
	p.Write(studioDraft, handOffSpec(t))
	rep := pullHere(t, p)
	if len(startedHow(rep, "dispatched")) != 1 {
		t.Fatalf("%v", rep.InWords)
	}
	ticket := startedHow(rep, "dispatched")[0]
	c := ticketCell(t, p, ticket)
	if c.Stage != work.SpecReady || work.Val(c.SliceID) != "SLICE-001" || c.Product == nil || c.Product.SliceID != "SLICE-001" {
		t.Fatalf("%+v", c)
	}
	if !p.Exists(studioDraft) {
		t.Fatal("the product manager's draft is left as it is")
	}
}

func TestADifferentSliceWithTheSameIDIsRefusedAndSaysWhatToDo(t *testing.T) {
	t.Parallel()
	p := withIntentStation(t)
	smallFolder(t, p, 1, nil)
	// An engineer's own slice, under the same number.
	p.Write(".factory/worktrees/LOCAL-009/repo/specs/slices/SLICE-001-pause-a-plan.md",
		strings.ReplaceAll(handOffSpec(t), "Clearer expired invitation message", "Pause a plan"))
	rep := pullHere(t, p)
	if len(rep.StartNow) != 0 {
		t.Fatalf("%+v", rep.StartNow)
	}
	var why []string
	for _, w := range rep.Waits {
		why = append(why, w.Why)
	}
	said := strings.Join(why, " ")
	if !strings.Contains(said, "SLICE-001 is already used by SLICE-001-pause-a-plan.md") || !strings.Contains(said, "A different slice already uses SLICE-001. One of the two needs a new number") {
		t.Fatalf("%s", said)
	}
}

func TestAPullCutShortByTheOldCheckCarriesOnWithTheNextPull(t *testing.T) {
	t.Parallel()
	p := withIntentStation(t)
	smallFolder(t, p, 1, nil)
	p.Write(studioDraft, handOffSpec(t))
	// What the earlier check left behind: the cell opened, the why and the spec written, the spec refused at finalize.
	real := p.Root
	n := standIns()
	n.OpenTicket = func(c *cli.Call, ticket, title, branch string) (string, string, error) {
		r := p.Mach("intent", "open", ticket, "--title", title)
		var info struct {
			Workdir    string `json:"workdir"`
			IntentPath string `json:"intent_path"`
		}
		if r.Code != 0 || json.Unmarshal([]byte(r.Stdout), &info) != nil {
			return "", "", errors.New(r.Stdout + r.Stderr)
		}
		return info.Workdir, info.IntentPath, nil
	}
	n.Finalize = func(*cli.Call, string, string, string) error {
		return errors.New("error: SLICE-001 is already used by SLICE-001-invite.md. [duplicate-slice-id]\nFAILED: 1 error(s). Nothing was finalized.")
	}
	p.Root = &cli.Command{Name: "mach", Sub: append(Commands(n), work.Commands(intentStation())...)}
	rep := pullHere(t, p)
	if len(rep.StartNow) != 0 {
		t.Fatalf("%+v", rep.StartNow)
	}
	ticket := open(t, p, standIns()).Read().Slices["SLICE-001"].Ticket()
	entries, _ := os.ReadDir(p.Path(".factory/worktrees", ticket))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Contains(names, "cell.json") || !slices.Contains(names, "intent.md") || !slices.Contains(names, "repo") {
		t.Fatalf("%v", names)
	}
	c := ticketCell(t, p, ticket)
	if c.Stage != work.Interview || c.SliceID != nil || c.Product != nil {
		t.Fatalf("%+v", c)
	}
	if got := strings.TrimSpace(p.GitIn(p.Path(".factory/worktrees", ticket, "repo"), "status", "--porcelain")); got != "?? specs/" {
		t.Fatalf("the spec, untracked: %q", got)
	}
	if open(t, p, standIns()).Read().Slices["SLICE-001"].DispatchedAt != nil {
		t.Fatal("not dispatched")
	}
	// The plan offers it again: never groomed as if it were an engineer's ticket.
	row := planOf(t, p).Row("SLICE-001")
	if row.State != "ready" || !row.Dispatchable || !row.Interrupted || !strings.Contains(strings.Join(row.Reasons, " "), "was cut short") {
		t.Fatalf("%+v", row)
	}
	dry := pullHere(t, p, "--dry-run")
	if len(dry.StartNow) != 1 || dry.StartNow[0].How != "would be dispatched" || len(dry.ForAPerson) != 0 {
		t.Fatalf("%+v", dry)
	}
	// What the person types next: /mach pull, with the intent station's own finalize.
	p.Root = real
	again := pullHere(t, p)
	if !slices.Equal(startedHow(again, "dispatched"), []string{ticket}) || len(again.ForAPerson) != 0 || !slices.Equal(again.Run, []string{ticket}) {
		t.Fatalf("%+v", again)
	}
	c = ticketCell(t, p, ticket)
	if c.Stage != work.SpecReady || work.Val(c.SliceID) != "SLICE-001" || c.Product == nil || c.Product.SliceID != "SLICE-001" {
		t.Fatalf("%+v", c)
	}
	repo := p.Path(".factory/worktrees", ticket, "repo")
	if got := strings.TrimSpace(p.GitIn(repo, "status", "--porcelain")); got != "" {
		t.Fatalf("the same spec file, now committed on the ticket's branch: %q", got)
	}
	specsHere, _ := os.ReadDir(repo + "/specs/slices")
	if len(specsHere) != 1 {
		t.Fatalf("%v", specsHere)
	}
	if strings.Count(p.Read(".factory/intake/events.jsonl"), `"type":"work.scheduled"`) != 1 {
		t.Fatal("scheduled once")
	}
	last := pullHere(t, p)
	if len(startedHow(last, "dispatched")) != 0 || !slices.Equal(startedHow(last, "carried on"), []string{ticket}) {
		t.Fatalf("%+v", last.StartNow)
	}
}
