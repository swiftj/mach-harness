package studio

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"mach/internal/studio/projects"
	"mach/internal/studio/projects/archive"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// `project export` on the author's computer and on a second computer of the same repository whose workspace holds
// little or nothing: what GitHub holds completes the archive, design mocks come from the main branch checked against
// the approved hash, and GitHub's lists are read to their end.
// (tests/test_project_export_github.py)

// pictureBytes is a small PNG, its one pixel shaded so two shades are two pictures.
func pictureBytes(t *testing.T, shade uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{shade, 0, 0, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// authored is Ada's project, on hub: EPIC-001 with SLICE-001 and SLICE-002 (which depends on it), EPIC-002 with
// SLICE-003, all three marked ready; SLICE-004 a draft never marked ready, only on her computer; a principle (when
// principles) and a technical need published. With a mock, SLICE-002 carries one design mock for AC-01; its SHA-256 is
// returned.
func authored(t *testing.T, hub tracker.GitHub, withMock, principles bool) (*testkit.Project, string) {
	t.Helper()
	a := studioWith(t, hub)
	ok(t, a, "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.")
	ok(t, a, "epic", "add", "--title", "Members", "--criterion", "An admin can add and remove members.")
	ok(t, a, "epic", "add", "--title", "Bulk invites", "--criterion", "A whole team joins at once.")
	for _, s := range []struct{ epic, title string }{{"EPIC-001", "Invite a teammate"}, {"EPIC-001", "Remove a teammate"}, {"EPIC-002", "Invite a list of people"}} {
		id := at(ok(t, a, "slice", "new", "--epic", s.epic, "--title", s.title), "slice", "slice_id").(string)
		written(t, a, id, s.title)
	}
	ok(t, a, "slice", "set", "SLICE-002", "--depends-on", "SLICE-001")
	mock := ""
	if withMock {
		shot := filepath.Join(t.TempDir(), "form.png")
		if err := os.WriteFile(shot, pictureBytes(t, 1), 0o644); err != nil {
			t.Fatal(err)
		}
		mock = at(ok(t, a, "slice", "mock", "add", "SLICE-002", shot, "--for", "AC-01"), "mock", "sha256").(string)
	}
	for _, id := range []string{"SLICE-001", "SLICE-002", "SLICE-003"} {
		if ready := ok(t, a, "slice", "ready", id); ready["saved_to"] != "github" {
			t.Fatalf("%s ready: %v", id, ready)
		}
	}
	ok(t, a, "slice", "new", "--epic", "EPIC-001", "--title", "Only on Ada's computer")
	if principles {
		ok(t, a, "principle", "add", "--title", "Versions stay", "--statement", "A published version MUST NOT be edited in place.", "--reason", "Trust.")
		ok(t, a, "principle", "publish")
	}
	ok(t, a, "need", "add", "--kind", "people", "--statement", "About forty teams use it in its first year.", "--why", "It sets the size.")
	ok(t, a, "need", "publish")
	ok(t, a, "refresh")
	return a, mock
}

// exported runs `project export` in p and reads the archive it wrote.
func exported(t *testing.T, p *testkit.Project) (*projects.Exported, map[string][]byte) {
	t.Helper()
	var out projects.Exported
	p.Mach("studio", "project", "export").OK().Into(&out)
	_, members, _, err := archive.Default().Read(out.File)
	if err != nil {
		t.Fatal(err)
	}
	return &out, members
}

// factsOf is the archive's facts.json.
func factsOf(t *testing.T, members map[string][]byte) projects.Facts {
	t.Helper()
	var facts projects.Facts
	if err := json.Unmarshal(members["facts.json"], &facts); err != nil {
		t.Fatal(err)
	}
	return facts
}

func memberObj(t *testing.T, members map[string][]byte, name string) obj {
	t.Helper()
	var o obj
	if err := json.Unmarshal(members[name], &o); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return o
}

// specMember is the one spec of sliceID the archive holds.
func specMember(t *testing.T, members map[string][]byte, sliceID string) []byte {
	t.Helper()
	var found [][]byte
	for name, data := range members {
		if strings.HasPrefix(name, "workspace/specs/slices/"+sliceID+"-") {
			found = append(found, data)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d specs of %s in the archive", len(found), sliceID)
	}
	return found[0]
}

// handoffNumber is the issue a slice was saved to, as p's hand-off ledger holds it.
func handoffNumber(t *testing.T, p *testkit.Project, sliceID string) int {
	t.Helper()
	var ledger struct {
		Slices map[string]struct {
			Number int `json:"number"`
		} `json:"slices"`
	}
	if err := json.Unmarshal([]byte(p.Read(".factory/studio/issues.json")), &ledger); err != nil {
		t.Fatal(err)
	}
	if ledger.Slices[sliceID].Number == 0 {
		t.Fatalf("%s has no issue", sliceID)
	}
	return ledger.Slices[sliceID].Number
}

// onMain commits files into p's own repository on a side branch and makes that commit origin/main, as a fetch of
// the main branch someone else pushed to would; the checkout is left as it was.
func onMain(t *testing.T, p *testkit.Project, files map[string][]byte) {
	t.Helper()
	p.Git("checkout", "-q", "-b", "pushed-elsewhere")
	for name, data := range files {
		if err := os.MkdirAll(filepath.Dir(p.Path(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p.Path(name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p.Commit("design mocks")
	p.Git("update-ref", "refs/remotes/origin/main", "HEAD")
	p.Git("checkout", "-q", "main")
}

// The author's own workspace holds everything: nothing is taken from GitHub, and the answer says no more than that.
// (AuthorsWorkspaceTest)
func TestTheAuthorsExportTakesNothingFromGitHub(t *testing.T) {
	t.Parallel()
	a, _ := authored(t, tracker.NewFake("acme/team-space", "ada-pm"), false, true)
	out, members := exported(t, a)
	if out.FromGitHub.Count != 0 || len(out.FromGitHub.IDs) != 0 || len(out.NotIncluded) != 0 || len(out.Chosen) != 0 || len(out.LeftOut) != 0 {
		t.Fatalf("exported: %+v", out)
	}
	if !out.GitHub.Checked || out.Counts["slices"] != 4 || out.Counts["epics"] != 2 {
		t.Fatalf("counts: %v, github %+v", out.Counts, out.GitHub)
	}
	if strings.Join(out.InWords, "|") != "The archive holds the project, 2 epics and 4 slices, all from this workspace." {
		t.Fatalf("in words: %q", out.InWords)
	}
	if strings.Contains(out.Note, "GitHub") && strings.Contains(out.Note, "from GitHub") {
		t.Fatalf("the note speaks of GitHub: %q", out.Note)
	}
	facts := factsOf(t, members)
	if !facts.Slices["SLICE-001"].WasReady || facts.Slices["SLICE-004"].WasReady {
		t.Fatalf("was ready: %+v", facts.Slices)
	}
}

// Ben took SLICE-001; Ada then saved version 2. Ben's approved copy is older, so the archive holds version 2. Once Ben
// reopens and changes his, the archive holds his draft and says so. (AuthorsWorkspaceTest)
func TestANewerVersionOnGitHubIsUsedUnlessYouChangedYours(t *testing.T) {
	t.Parallel()
	hub := tracker.NewFake("acme/team-space", "ada-pm")
	a, _ := authored(t, hub, false, false)
	b := studioWith(t, hub)
	ok(t, b, "project", "init", "--name", "anything", "--vision", "anything", "--outcome", "anything")
	ok(t, b, "refresh")
	issue := handoffNumber(t, a, "SLICE-001")
	ok(t, b, "slice", "take", strconv.Itoa(issue))

	ok(t, a, "slice", "reopen", "SLICE-001")
	path := ".factory/studio/draft/specs/slices/SLICE-001-invite-a-teammate.md"
	a.Write(path, a.Read(path)+"\nA line Ada added in version 2.\n")
	ok(t, a, "slice", "ready", "SLICE-001")

	out, members := exported(t, b)
	if len(out.Chosen) != 1 || out.Chosen[0].ID != "SLICE-001" || out.Chosen[0].Used != "github" || out.Chosen[0].Issue == nil || *out.Chosen[0].Issue != issue ||
		!strings.Contains(out.Chosen[0].Note, "version 2") {
		t.Fatalf("chosen: %+v", out.Chosen)
	}
	if string(specMember(t, members, "SLICE-001")) != a.Read(path) {
		t.Fatal("the archive does not hold Ada's version 2")
	}
	if !slices.Contains(out.FromGitHub.IDs, "SLICE-001") || slices.Contains(out.FromHere.IDs, "SLICE-001") {
		t.Fatalf("from github %v, from here %v", out.FromGitHub.IDs, out.FromHere.IDs)
	}
	if r := factsOf(t, members).Slices["SLICE-001"].Revision; r == nil || *r != 2 {
		t.Fatalf("revision: %v", r)
	}

	// Ben reopens and changes his copy: his draft wins.
	ok(t, b, "slice", "reopen", "SLICE-001")
	b.Write(path, b.Read(path)+"\nBen's own line.\n")
	out, members = exported(t, b)
	if len(out.Chosen) != 1 || out.Chosen[0].Used != "here" || !strings.Contains(out.Chosen[0].Note, "so the archive holds your draft") {
		t.Fatalf("chosen: %+v", out.Chosen)
	}
	if !bytes.Contains(specMember(t, members, "SLICE-001"), []byte("Ben's own line.")) {
		t.Fatal("the archive does not hold Ben's draft")
	}
}

// Design mocks of a slice read from GitHub come from the main branch, checked against the approved hash; pictures not
// there, or not the approved ones, are left out by name and the slice comes without them, not ready.
// (MocksTest, MockWordsTest)
func TestDesignMocksComeFromTheMainBranch(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		onMain  []byte // the picture committed to main; nil: none
		arrives bool
	}{
		{"the approved picture on main", pictureBytes(t, 1), true},
		{"no picture on main", nil, false},
		{"another picture on main", pictureBytes(t, 9), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			hub := tracker.NewFake("acme/team-space", "ada-pm")
			_, mock := authored(t, hub, true, true)
			b := studioWith(t, hub)
			if c.onMain != nil {
				onMain(t, b, map[string][]byte{"product/ready/SLICE-002/mocks/" + mock + ".png": c.onMain})
			}
			out, members := exported(t, b)
			work := memberObj(t, members, "workspace/product/slices/SLICE-002.json")
			wasReady := factsOf(t, members).Slices["SLICE-002"].WasReady
			if c.arrives {
				if out.Counts["mocks"] != 1 || len(out.NotIncluded) != 0 || !wasReady {
					t.Fatalf("exported: %+v", out)
				}
				if !bytes.Equal(members["workspace/product/mocks/SLICE-002/"+mock+".png"], c.onMain) || at(work, "mocks").([]any)[0].(obj)["sha256"] != mock {
					t.Fatalf("the picture or the work order: %v", work)
				}
				return
			}
			if len(out.NotIncluded) != 1 || out.NotIncluded[0].ID != "SLICE-002" || out.NotIncluded[0].What != "design mocks" {
				t.Fatalf("not included: %+v", out.NotIncluded)
			}
			reason := out.NotIncluded[0].Reason
			if !strings.HasPrefix(reason, "SLICE-002's design mocks are not in the archive") ||
				!strings.HasSuffix(reason, "SLICE-002 is in the archive without them. On the computer where it was marked ready, commit "+
					"product/ready/SLICE-002/mocks/ to the main branch; then fetch here and export again.") {
				t.Fatalf("reason: %q", reason)
			}
			if _, has := work["mocks"]; has || wasReady || len(out.LeftOut) != 0 || out.Counts["slices"] != 3 {
				t.Fatalf("SLICE-002 should come as a draft without mocks: %v, was ready %v, left out %v", work, wasReady, out.LeftOut)
			}
		})
	}
}

// pagedHub is a GitHub whose one listing holds far fewer issues than gh's: a listing asked for limit gives at most
// page(limit). So a test reads GitHub's lists to their end with a handful of issues, as 0.38.1's tests patched
// issues.LIST_LIMIT and LIST_CEILING. The limits asked for, per label, are kept.
type pagedHub struct {
	*tracker.Fake
	page   func(limit int) int
	mu     sync.Mutex
	listed []string
}

func (h *pagedHub) List(ctx context.Context, repository, label string, limit int) ([]tracker.Issue, bool, *tracker.Failure) {
	h.mu.Lock()
	h.listed = append(h.listed, label+"@"+strconv.Itoa(limit))
	h.mu.Unlock()
	return h.Fake.List(ctx, repository, label, h.page(limit))
}

func (h *pagedHub) asked(labels ...string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, l := range h.listed {
		label, _, _ := strings.Cut(l, "@")
		if slices.Contains(labels, label) {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return out
}

// GitHub holding more issues than one listing gives: export reads on until it has them all, or says it could not;
// refresh reads through the same reader. Here a listing of gh's first size holds 2 issues and the larger ones 20, or
// every listing 2. (ListingTest)
func TestGitHubsListsAreReadToTheirEnd(t *testing.T) {
	t.Parallel()
	twoThenTwenty := func(limit int) int {
		if limit <= tracker.ListLimit {
			return 2
		}
		return 20
	}
	always2 := func(int) int { return 2 }

	t.Run("more slice issues than one listing holds are all read", func(t *testing.T) {
		t.Parallel()
		hub := &pagedHub{Fake: tracker.NewFake("acme/team-space", "ada-pm"), page: func(int) int { return 1000 }}
		authored(t, hub, false, true)
		hub.page = twoThenTwenty
		b := studioWith(t, hub)
		out, _ := exported(t, b)
		if out.Counts["slices"] != 3 || len(out.NotIncluded) != 0 {
			t.Fatalf("exported: %+v", out)
		}
		asked := hub.asked("mach:slice")
		if len(asked) < 2 || !slices.Contains(asked, "mach:slice@1000") || !slices.Contains(asked, "mach:slice@10000") {
			t.Fatalf("a full listing is asked for again, larger: %v", asked)
		}
	})

	t.Run("more than can be read is said", func(t *testing.T) {
		t.Parallel()
		hub := &pagedHub{Fake: tracker.NewFake("acme/team-space", "ada-pm"), page: func(int) int { return 1000 }}
		authored(t, hub, false, true)
		hub.page = always2
		b := studioWith(t, hub)
		out, _ := exported(t, b)
		var rows []projects.NotIncluded
		for _, row := range out.NotIncluded {
			if row.What == "listing" {
				rows = append(rows, row)
			}
		}
		if len(rows) != 2 || rows[0].ID != "epics" || rows[1].ID != "slices" { // two of each: a full listing may hold more
			t.Fatalf("listing rows: %+v", out.NotIncluded)
		}
		if !strings.HasPrefix(rows[1].Reason, "GitHub holds more slice issues for this repository than MACH could read (") ||
			!strings.HasSuffix(rows[1].Reason, "), so the archive may lack some slices. Close the issues that are long finished, then export again.") {
			t.Fatalf("reason: %q", rows[1].Reason)
		}
		// The fake lists newest first, as gh does: SLICE-002 and SLICE-003 are read, and SLICE-002 waits on SLICE-001,
		// which was not, so it is left out too. (0.38.1's stand-in listed oldest first and kept two.)
		if !slices.Contains(out.InWords, rows[1].Reason) || out.Counts["slices"] >= 3 {
			t.Fatalf("in words %q, counts %v", out.InWords, out.Counts)
		}
	})

	t.Run("refresh reads through the same one reader", func(t *testing.T) {
		t.Parallel()
		hub := &pagedHub{Fake: tracker.NewFake("acme/team-space", "ada-pm"), page: func(int) int { return 1000 }}
		authored(t, hub, false, true)
		b := studioWith(t, hub)
		ok(t, b, "project", "init", "--name", "anything", "--vision", "anything", "--outcome", "anything")
		hub.mu.Lock()
		hub.listed = nil
		hub.mu.Unlock()
		hub.page = twoThenTwenty
		ok(t, b, "refresh")
		want := []string{"mach:epic@1000", "mach:epic@10000", "mach:project@1000", "mach:slice@1000", "mach:slice@10000"}
		if got := hub.asked("mach:project", "mach:epic", "mach:slice"); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("listed %v, want %v", got, want)
		}
	})
}
