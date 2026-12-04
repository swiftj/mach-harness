package studio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/studio/product"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// A slice saved as an issue names its design mocks by hash only; the pictures reach another computer as files on the
// main branch. Taking such a slice never waits for them: it opens without them, as a draft, saying how they come, and
// once this copy has the main branch with them, taking it again or the next refresh brings them, checked against the
// approved hash. (tests/test_design_mocks.py TakeTest)

// adaWithMocks is Ada's project: SLICE-001 with one design mock, marked ready on gh; the ready answer.
func adaWithMocks(t *testing.T, gh *tracker.Fake) (*testkit.Project, obj) {
	t.Helper()
	gh.Login = "ada-pm"
	ada := studioWith(t, gh)
	ada.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	started(t, ada)
	shot := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(shot, mixedPNG(t, 4, 3, 7), 0o644); err != nil {
		t.Fatal(err)
	}
	ok(t, ada, "slice", "mock", "add", "SLICE-001", shot)
	ready := ok(t, ada, "slice", "ready", "SLICE-001")
	if ready["saved_to"] != "github" {
		t.Fatalf("ready: %v", ready)
	}
	return ada, ready
}

// onMain commits the pictures Ada's ready answer names to the main branch as this copy last fetched it
// (origin/main), leaving the checkout as it was: what a pull request merged and a fetch brings.
func mocksOnMainOf(t *testing.T, ada, ben *testkit.Project, ready obj) {
	t.Helper()
	files, _ := at(ready, "mocks", "files").([]any)
	if len(files) == 0 {
		t.Fatalf("the ready answer names no pictures: %v", ready["mocks"])
	}
	branch := strings.TrimSpace(ben.Git("rev-parse", "--abbrev-ref", "HEAD"))
	ben.Git("checkout", "-q", "-b", "merged")
	for _, f := range files {
		name := f.(string)
		data, err := os.ReadFile(ada.Path(".factory/studio/draft/product/ready/SLICE-001/mocks/" + name))
		if err != nil {
			t.Fatal(err)
		}
		ben.Write("product/ready/SLICE-001/mocks/"+name, string(data))
	}
	ben.Commit("Design mocks for SLICE-001")
	ben.Git("update-ref", "refs/remotes/origin/main", "HEAD")
	ben.Git("checkout", "-q", branch)
}

func benOn(t *testing.T, gh *tracker.Fake) *testkit.Project {
	t.Helper()
	gh.Login = "ben-pm"
	ben := studioWith(t, gh)
	ben.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	return ben
}

// TestMocksASliceOpensWithoutItsPicturesThenTakingItAgainBringsThem: Ben's project init brings the slice in as a draft
// without its pictures, and says how they come; a refresh with nothing new brings nothing; once the main branch holds
// them, slice take brings them, and a refresh after has nothing left to bring.
func TestMocksASliceOpensWithoutItsPicturesThenTakingItAgainBringsThem(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "ada-pm")
	ada, ready := adaWithMocks(t, gh)
	number := int(ready["issue"].(float64))

	ben := benOn(t, gh)
	joined := ok(t, ben, "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.")
	rows, _ := at(joined, "taken", "slices").([]any)
	if len(rows) != 1 || at(rows[0], "slice_id") != "SLICE-001" || at(rows[0], "state") != "to_approve" || at(rows[0], "not_approved", "why") != "mocks" {
		t.Fatalf("opened as a draft for want of its mocks: %v", joined["taken"])
	}
	note, _ := joined["note"].(string)
	if !strings.Contains(note, "#"+itoa(number)+" has design mocks, and their pictures are not on") ||
		!strings.Contains(note, "So SLICE-001 is open here without them, as a draft, not as approved.") {
		t.Fatalf("the note says how they come: %s", note)
	}
	if w := workOrder(t, ben, "SLICE-001"); len(w.Mocks) != 0 {
		t.Fatalf("no mocks yet: %+v", w.Mocks)
	}
	if brought := at(ok(t, ben, "refresh"), "joined", "mocks_brought"); brought != nil {
		t.Fatalf("nothing to bring yet: %v", brought)
	}

	mocksOnMainOf(t, ada, ben, ready)
	again := ok(t, ben, "slice", "take", itoa(number))
	if again["already_in_workspace"] != true || again["mocks_brought"] != true {
		t.Fatalf("taken again: %v", again)
	}
	if mocks, _ := at(again, "slice", "mocks").([]any); len(mocks) != 1 {
		t.Fatalf("the slice's mocks: %v", again["slice"])
	}
	// Its text is still the approved text, so with the pictures it is approved here as it was approved there.
	if w := workOrder(t, ben, "SLICE-001"); len(w.Mocks) != 1 || w.Status != product.Approved || again["approved_here"] != true {
		t.Fatalf("recorded: %+v %s %v", w.Mocks, w.Status, again["approved_here"])
	}
	if brought := at(ok(t, ben, "refresh"), "joined", "mocks_brought"); brought != nil {
		t.Fatalf("nothing left for a refresh to bring: %v", brought)
	}
}

// TestMocksTheNextRefreshBringsThePictures: once the main branch holds them, a refresh brings them with nothing typed.
func TestMocksTheNextRefreshBringsThePictures(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "ada-pm")
	ada, ready := adaWithMocks(t, gh)
	ben := benOn(t, gh)
	ok(t, ben, "refresh")
	mocksOnMainOf(t, ada, ben, ready)
	brought := stringsOf(at(ok(t, ben, "refresh"), "joined", "mocks_brought"))
	if len(brought) != 1 || brought[0] != "SLICE-001" {
		t.Fatalf("the refresh brings them: %v", brought)
	}
	if w := workOrder(t, ben, "SLICE-001"); len(w.Mocks) != 1 {
		t.Fatalf("recorded: %+v", w.Mocks)
	}
}

func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}
