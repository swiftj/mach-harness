package intake

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/factory/intake/specs"
	"mach/internal/issues/rules"
	"mach/internal/store"
	"mach/internal/testkit"
)

// folderDispatchNeeds stands in for opening a ticket and finalizing its spec, as the dispatch test does.
func folderDispatchNeeds(p *testkit.Project) (*Needs, *[]string) {
	n := standIns()
	finalized := &[]string{}
	n.OpenTicket = func(c *cli.Call, ticket, title, branch string) (string, string, error) {
		dir := store.In(c.Project).Ticket(ticket)
		if !isFile(filepath.Join(dir, "cell.json")) {
			p.Record(".factory/worktrees/"+ticket+"/cell.json", map[string]any{"ticket_id": ticket, "title": title, "mode": "interactive", "stage": "interview",
				"isolation": "worktree", "branch": "feature/" + ticket, "slice_id": nil, "spec_path": nil, "risk": "Medium", "app_type": nil,
				"contracts": []string{}, "created_at": "2026-12-04T09:00:00+00:00"})
		}
		return filepath.Join(dir, "repo"), filepath.Join(dir, "intent.md"), nil
	}
	n.Finalize = func(c *cli.Call, ticket, spec, from string) error {
		*finalized = append(*finalized, spec)
		path := store.In(c.Project).Ticket(ticket, "cell.json")
		var cell map[string]any
		_ = store.Read(path, &cell)
		cell["stage"] = "spec-ready"
		return store.Write(path, cell)
	}
	return n, finalized
}

func pictureOf(t *testing.T, shade uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	for i := range img.Pix {
		img.Pix[i] = shade
	}
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// mockFolder commits a ready folder whose slice.json lists one design mock made from listed, and puts kept in
// mocks/ under the listed picture's name.
func mockFolder(t *testing.T, p *testkit.Project, slice string, listed, kept []byte) {
	t.Helper()
	readyFolder(t, p, slice, []string{})
	facts, problem := rules.ImageFactsOf(listed)
	if facts == nil {
		t.Fatal(problem)
	}
	scenario := "AC-01"
	m := rules.Mock{SHA256: facts.SHA256, Format: facts.Format, Width: facts.Width, Height: facts.Height, Bytes: facts.Bytes, For: &scenario, Binding: true}
	var record map[string]any
	if err := json.Unmarshal([]byte(p.Read("product/ready/"+slice+"/slice.json")), &record); err != nil {
		t.Fatal(err)
	}
	record["mocks"] = []rules.Mock{m}
	p.Record("product/ready/"+slice+"/slice.json", record)
	p.Write("product/ready/"+slice+"/mocks/"+rules.MockFileName(m), string(kept))
}

// tests/test_design_mocks.py::IntakeTest: a ready folder carries its pictures to the ticket's mocks/ with a manifest;
// a picture that is not the approved one, or a picture its slice.json does not list, keeps the folder out.
func TestAReadyFolderCarriesItsDesignMocksAndAWrongPictureIsRefused(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	good := pictureOf(t, 40)
	mockFolder(t, p, "SLICE-001", good, good)
	mockFolder(t, p, "SLICE-002", pictureOf(t, 80), pictureOf(t, 90))
	readyFolder(t, p, "SLICE-003", []string{})
	p.Write("product/ready/SLICE-003/mocks/stray.png", string(good))
	p.Commit("Ready three slices with pictures")
	n, _ := folderDispatchNeeds(p)
	p.Root = tree(n)
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	if len(rep.Created) != 1 || rep.Created[0].SliceID != "SLICE-001" {
		t.Fatalf("%+v", rep)
	}
	reasons := map[string]string{}
	for _, na := range rep.NotAccepted {
		for _, slice := range []string{"SLICE-002", "SLICE-003"} {
			if strings.Contains(na.Reason, slice) {
				reasons[slice] = na.Reason
			}
		}
	}
	if !strings.Contains(reasons["SLICE-002"], "is not the approved picture") {
		t.Errorf("a wrong picture: %q", reasons["SLICE-002"])
	}
	if !strings.Contains(reasons["SLICE-003"], "holds pictures that its slice.json does not list") {
		t.Errorf("a stray picture: %q", reasons["SLICE-003"])
	}
	ticket := *rep.Created[0].TicketID
	var res DispatchResult
	p.Mach("product", "dispatch", "SLICE-001").OK().Into(&res)
	var manifest struct {
		Mocks []struct {
			File    string `json:"file"`
			Binding bool   `json:"binding"`
		} `json:"mocks"`
	}
	if err := json.Unmarshal([]byte(p.Read(".factory/worktrees/"+ticket+"/mocks/manifest.json")), &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Mocks) != 1 || !manifest.Mocks[0].Binding {
		t.Fatalf("%+v", manifest)
	}
	if p.Read(".factory/worktrees/"+ticket+"/mocks/"+manifest.Mocks[0].File) != string(good) {
		t.Fatal("the ticket's picture is not the approved one")
	}
}

// tests/test_mach_product_design.py::IntakeTest and tests/test_mach_shape.py::FactoryTest: the product's design
// (product/ready/DESIGN/) and the ideas (product/ready/IDEAS/) are never taken for a slice, and no idea text reaches
// the Factory's records.
func TestTheDesignAndIdeasFoldersAreNotSlices(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	readyFolder(t, p, "SLICE-001", []string{})
	p.Write("product/ready/DESIGN/DES-01/design.md", "# Design\n\nOne screen per task.\n")
	p.Record("product/ready/DESIGN/DES-01/design.json", map[string]any{"schema_version": 1, "design_id": "DES-01", "file": "design.md"})
	p.Write("product/ready/IDEAS/IDEA-001/brief.md", "# Let members renew a loan themselves\n\nFewer renewal calls.\n")
	p.Record("product/ready/IDEAS/IDEA-001/idea.json", map[string]any{"idea_id": "IDEA-001"})
	p.Commit("A slice, the design and an idea")
	p.Root = tree(standIns())
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	if len(rep.Created) != 1 || rep.Created[0].SliceID != "SLICE-001" || len(rep.NotAccepted) != 0 {
		t.Fatalf("%+v", rep)
	}
	var kept strings.Builder
	_ = filepath.WalkDir(p.Path(".factory"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, _ := os.ReadFile(path)
			kept.Write(data)
		}
		return nil
	})
	for _, words := range []string{"renew a loan", "IDEA-001", "renewal calls", "DES-01"} {
		if strings.Contains(kept.String(), words) {
			t.Errorf("%q reached the Factory's records", words)
		}
	}
}

// tests/test_mach_shape_route.py::DispatchServesTest: what an approved why says the slice serves is written in the
// header of the spec the ticket commits, and the approved spec under it is unchanged.
func TestDispatchWritesWhatTheSliceServesInTheSpecsHeader(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	why := strings.Replace(fixtureText(t, "SLICE-001", "why.md"), "- **Status:**", "- **Serves:** IDEA-003 O-1, O-2\n- **Status:**", 1)
	spec := fixtureText(t, "SLICE-001", "spec.md")
	p.Record("product/ready/SLICE-001/slice.json", map[string]any{"schema_version": 1, "slice_id": "SLICE-001", "title": "Invite a teammate", "revision": 1,
		"epic": map[string]string{"epic_id": "EPIC-001", "title": "Team membership"}, "dependencies": []string{},
		"spec_sha256": specs.TextSHA(spec), "why_sha256": specs.TextSHA(why)})
	p.Write("product/ready/SLICE-001/spec.md", spec)
	p.Write("product/ready/SLICE-001/why.md", why)
	p.Commit("Ready a slice that serves an idea")
	n, finalized := folderDispatchNeeds(p)
	p.Root = tree(n)
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	if len(rep.Created) != 1 {
		t.Fatalf("%+v", rep)
	}
	ticket := *rep.Created[0].TicketID
	var res DispatchResult
	p.Mach("product", "dispatch", "SLICE-001").OK().Into(&res)
	committed := p.Read(".factory/worktrees/" + ticket + "/repo/" + (*finalized)[0])
	if !strings.Contains(committed, "> Epic: Team membership (EPIC-001). Slice issue: none. Serves: IDEA-003 O-1, O-2.\n") {
		t.Fatalf("%s", committed)
	}
	if specs.SpecSHA256(committed) != specs.TextSHA(spec) {
		t.Fatal("the approved spec changed under the header")
	}
	if !strings.Contains(p.Read(".factory/worktrees/"+ticket+"/intent.md"), "- **Serves:** IDEA-003 O-1, O-2") {
		t.Fatal("intent.md lost what the slice serves")
	}
}

// tests/test_design_mocks.py::IntakeTest, the issue's side: a ready issue with design mocks waits until its pictures
// are on main, then reaches the ticket; mocks changed in the issue after the approval are refused.
func TestAReadyIssueWaitsForItsDesignMocksAndChangedMocksAreRefused(t *testing.T) {
	w := newPIWorld(t)
	picture := pictureOf(t, 40)
	facts, _ := rules.ImageFactsOf(picture)
	scenario := "AC-01"
	m := rules.Mock{SHA256: facts.SHA256, Format: facts.Format, Width: facts.Width, Height: facts.Height, Bytes: facts.Bytes, For: &scenario, Binding: true}
	epic := w.epic()
	issueWithMocks := func(slice string, listed, approved []rules.Mock) int {
		why, spec := w.why(slice), w.spec(slice, "")
		body := piMust(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: slice, Revision: 1, Epic: epic, Why: why, Spec: spec, Mocks: listed}))
		approval := piMust(rules.ApprovalComment(rules.ApprovalFields{SliceID: slice, Revision: 1, Login: "ada-pm", SpecSHA256: rules.SHA256Hex(spec),
			WhySHA256: rules.SHA256Hex(why), MocksSHA256: rules.MocksSHA256(approved)}))
		var number int
		w.gh(func(g *piGH) {
			issue := g.newIssue("Invite a teammate", body, "mach:slice")
			g.label(issue, "labeled", "mach:slice", "ada-pm", "")
			e := g.Issues[fmt.Sprint(epic)]
			e.SubIssues = append(e.SubIssues, issue.Number)
			g.comment(issue, "ada-pm", approval)
			g.label(issue, "labeled", "mach:ready", "ada-pm", "")
			number = int(issue.Number)
		})
		return number
	}
	number := issueWithMocks("SLICE-001", []rules.Mock{m}, []rules.Mock{m})

	taken := w.intake()
	if len(taken.Created) != 0 || len(taken.NotAccepted) != 1 || taken.NotAccepted[0].Waiting != "mocks" ||
		!strings.Contains(taken.NotAccepted[0].Reason, "product/ready/SLICE-001/mocks/"+rules.MockFileName(m)) {
		t.Fatalf("%+v", taken)
	}
	// The product manager commits the picture Product Studio wrote for them.
	w.p.Write("product/ready/SLICE-001/mocks/"+rules.MockFileName(m), string(picture))
	w.p.Commit("Design mocks for SLICE-001")
	taken = w.intake()
	if len(taken.Created) != 1 || len(taken.NotAccepted) != 0 {
		t.Fatalf("%+v", taken)
	}
	ticket := fmt.Sprint(number)
	w.dispatch(ticket)
	if w.p.Read(".factory/worktrees/"+ticket+"/mocks/"+rules.MockFileName(m)) != string(picture) {
		t.Fatal("the ticket's picture is not the approved one")
	}

	// A second slice whose issue lists other mocks than the ones approved.
	other := rules.Mock{SHA256: strings.Repeat("e", 64), Format: "png", Width: 4, Height: 3, Bytes: 90, For: &scenario, Binding: true}
	issueWithMocks("SLICE-002", []rules.Mock{other}, []rules.Mock{m})
	taken = w.intake()
	if len(taken.NotAccepted) != 1 || taken.NotAccepted[0].Reason != rules.SliceNotAccepted["mocks_changed"] {
		t.Fatalf("%+v", taken)
	}
}
