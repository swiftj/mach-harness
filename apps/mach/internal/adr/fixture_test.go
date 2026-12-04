package adr

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"mach/internal/config"
	"mach/internal/store"
	"mach/internal/testkit"
)

// The decision records 0.38.1 wrote: the baseline on the main branch, the ticket's copy of it, and the ADR parts of
// the ticket's cell.json.

const baselineFile = "docs/adr/0000-test-project-baseline.md"

// fixtureCell is the parts of a 0.38.1 cell.json this package reads.
type fixtureCell struct {
	ADRs        Planned      `json:"adrs"`
	Acceptances []Acceptance `json:"adr_acceptances"`
	Stage       string       `json:"stage"`
	Isolation   string       `json:"isolation"`
	AppType     string       `json:"app_type"`
}

func TestA0381BaselineIsReadAsAnAcceptedADR(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := testkit.Fixture(t, "planned")
	c, err := config.Load(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	main, err := MainListing(ctx, p.Dir, c.ADR, "")
	if err != nil || main.Source != "commit" || len(main.Problems) != 0 {
		t.Fatalf("%+v %v", main, err)
	}
	r := ByID(main.ADRs)["ADR-0000"]
	if r == nil || r.File != baselineFile || !r.Binding || len(r.Problems) != 0 || r.StatusText() != "accepted" {
		t.Fatalf("%+v", r)
	}
	// The ticket's copy of it, kept when the plan was checked, is the same text.
	copied := Parse(p.Read(".factory/worktrees/LOCAL-001/adrs/ADR-0000.md"), baselineFile)
	if copied.Digest != r.Digest || !copied.Binding || copied.TitleText() != r.TitleText() {
		t.Fatalf("%+v", copied)
	}
	// The baseline covers every required topic, as the record says.
	cov := CoverageOf(c.ADR, main)
	if !cov.Covered || len(cov.Missing) != 0 {
		t.Fatalf("%+v", cov)
	}
	for _, row := range cov.Topics {
		if !slices.Equal(row.CoveredBy, []string{"ADR-0000"}) {
			t.Errorf("%s: %v", row.Topic, row.CoveredBy)
		}
	}
	if stop, err := BaselineStop(ctx, p.Dir, c.ADR, nil); stop != nil || err != nil {
		t.Fatal(stop, err)
	}
}

func TestA0381PlannedTicketHasNoDrift(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := testkit.Fixture(t, "planned")
	c, err := config.Load(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	folder := store.In(p.Dir).Ticket("LOCAL-001")
	var cell fixtureCell
	if err := store.Read(filepath.Join(folder, "cell.json"), &cell); err != nil {
		t.Fatal(err)
	}
	if cell.ADRs.PlannedAt == "" || len(cell.ADRs.PlannedUnder) != 1 || cell.ADRs.PlannedUnder[0].ID != "ADR-0000" {
		t.Fatalf("%+v", cell.ADRs)
	}
	ticket := Ticket{Folder: folder, Isolation: cell.Isolation, Stage: cell.Stage, AppType: cell.AppType, Acceptances: cell.Acceptances, Planned: cell.ADRs}
	main, _ := MainListing(ctx, p.Dir, c.ADR, "")
	if *main.Commit != *cell.ADRs.MainCommit || main.ADRs[0].Digest != cell.ADRs.PlannedUnder[0].Digest {
		t.Fatal("the plan was made under the main branch as it is")
	}
	view, err := TicketView(ctx, p.Dir, c.ADR, ticket, "")
	if err != nil || len(view.Own) != 0 || len(view.Changed) != 0 || len(view.Problems.Ticket) != 0 || len(view.ADRs) != 1 {
		t.Fatalf("%+v %v", view, err)
	}
	flags, err := Drift(ctx, p.Dir, c.ADR, ticket)
	if err != nil || len(flags) != 0 {
		t.Fatalf("%+v %v", flags, err)
	}
	if got := PendingAcceptance(cell.ADRs, cell.Acceptances); len(got) != 0 {
		t.Fatal(got)
	}
	// A decision accepted on the main branch after planning is flagged, and only flagged.
	p.Write("docs/adr/0001-utc.md", adrText("Store every time in UTC", "accepted", nil, ""))
	p.Commit("A later decision")
	flags, err = Drift(ctx, p.Dir, c.ADR, ticket)
	if err != nil || len(flags) != 1 || flags[0].ID != "ADR-0001" || flags[0].Change != "accepted after planning" {
		t.Fatalf("%+v %v", flags, err)
	}
}

// Every fixture's ADR parts of cell.json, read into this package's types and written back, lose nothing.
func TestThe0381ADRPartsOfCellJSONSurviveAReadAndAWrite(t *testing.T) {
	t.Parallel()
	seen := 0
	for _, name := range testkit.Fixtures() {
		p := testkit.Fixture(t, name)
		paths, _ := filepath.Glob(filepath.Join(store.In(p.Dir).Tickets(), "*", "cell.json"))
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var raw map[string]jsontext.Value
			if err := json.Unmarshal(data, &raw); err != nil {
				t.Fatal(err)
			}
			for key, into := range map[string]any{"adrs": &Planned{}, "adr_acceptances": &[]Acceptance{}, "adr_exceptions": &[]Exception{}} {
				value, ok := raw[key]
				if !ok || string(value) == "null" {
					continue
				}
				seen++
				if err := store.Unmarshal(value, into); err != nil {
					t.Fatalf("%s %s: %v", name, key, err)
				}
				written, err := store.Marshal(into)
				if err != nil {
					t.Fatal(err)
				}
				var before, after any
				_ = json.Unmarshal(value, &before)
				_ = json.Unmarshal(written, &after)
				if !reflect.DeepEqual(before, after) {
					t.Errorf("%s %s changed:\n%s\n%s", name, key, value, written)
				}
			}
		}
	}
	if seen == 0 {
		t.Fatal("no fixture has a planned ticket")
	}
}
