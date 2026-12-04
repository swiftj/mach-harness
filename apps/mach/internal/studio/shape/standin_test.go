package shape

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// The product memory these tests start from: real records (internal/studio/product's), written as 0.38.1's
// studio.py wrote them, and slices whose spec and why pass the real checks (the spec validator's own fixture, under
// the slice's ID and title).

type memory struct {
	t     testing.TB
	draft string
}

func (m *memory) path(parts ...string) string {
	return filepath.Join(append([]string{m.draft}, parts...)...)
}

func (m *memory) write(path string, v any) {
	m.t.Helper()
	if _, err := product.WriteRecord(path, v); err != nil {
		m.t.Fatal(err)
	}
}

func (m *memory) project() {
	m.t.Helper()
	m.write(m.path("product", "project.json"), &product.Project{SchemaVersion: 1, ProjectID: "demo", Name: "Demo", Revision: 1, Status: "draft",
		Vision: "People sign in fast.", Outcomes: []string{"Sign-in takes one step."}})
}

func (m *memory) epic(id, title string) {
	m.t.Helper()
	m.write(m.path("product", "epics", id+".json"), &product.Epic{SchemaVersion: 1, EpicID: id, ProjectID: "demo", Revision: 1, Title: title,
		Status: "open", AcceptanceCriteria: []string{"A person signs in."}})
}

var deferredLineRE = regexp.MustCompile(`(?m)^- .*\(Deferred to SLICE-\d+\)\n`)

// specFor is a spec that passes the validator, for the slice id titled title; ready false leaves an open question.
func specFor(t testing.TB, id, title string, ready bool) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "slice", "testdata", "SLICE-001-invite-teammate.md"))
	if err != nil {
		data, err = os.ReadFile(filepath.Join("..", "..", "..", "slice", "testdata", "SLICE-001-invite-teammate.md"))
	}
	if err != nil {
		t.Fatal(err)
	}
	text := deferredLineRE.ReplaceAllString(string(data), "")
	text = strings.Replace(text, "### Out of scope\n\n", "### Out of scope\n\n- None.\n", 1)
	text = strings.Replace(text, "# SLICE-001: Invite a teammate by email", "# "+id+": "+title, 1)
	text = brief.ReplaceID(text, "SLICE-001", id)
	if !ready {
		text = strings.Replace(text, "## Open questions\n\n- None.", "## Open questions\n\n- Which provider sends the email? Follow up: Platform team.", 1)
	}
	return text
}

// whyFor is a slice's why that passes its check.
func whyFor(id, title string) string {
	return "# Intent: " + title + "\n\n- **Slice:** " + id + "\n- **Status:** Draft\n\n## Why\n\nPeople wait.\n\n## Goal ancestry\n\n- **Goal:** Sign-in is quick.\n\n" +
		"## Constraints\n\n- None.\n\n## Risk\n\n- **Tier:** Medium\n- **Reason:** It touches who can sign in.\n\n## Deferred work\n\n- None.\n"
}

// slice writes a slice draft with its spec and why; ready false leaves an open question in the spec.
func (m *memory) slice(id, epic, title string, ready bool, deps ...string) {
	m.t.Helper()
	if deps == nil {
		deps = []string{}
	}
	spec := m.path("specs", "slices", id+"-"+kebab(title)+".md")
	rel := "specs/slices/" + filepath.Base(spec)
	m.write(m.path("product", "slices", id+".json"), &product.Slice{SchemaVersion: 1, SliceID: id, ProjectID: "demo", EpicID: epic, Revision: 1,
		Title: title, Status: "interviewing", Dependencies: deps, OpenQuestions: []string{}, SpecPath: &rel})
	if err := os.MkdirAll(filepath.Dir(spec), 0o755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(spec, []byte(specFor(m.t, id, title, ready)), 0o644); err != nil {
		m.t.Fatal(err)
	}
	if err := os.MkdirAll(m.path("product", "intents"), 0o755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(m.path("product", "intents", id+".md"), []byte(whyFor(id, title)), 0o644); err != nil {
		m.t.Fatal(err)
	}
}

func (m *memory) read(id string) *product.Slice {
	m.t.Helper()
	pm, err := product.Open(filepath.Dir(filepath.Dir(filepath.Dir(m.draft))))
	if err != nil {
		m.t.Fatal(err)
	}
	s, err := pm.ReadSlice(id)
	if err != nil {
		m.t.Fatal(err)
	}
	return s
}

func (m *memory) status(id string) string { return m.read(id).Status }

// studioProject is a scratch project with Product Studio's workspace and a fake GitHub.
type studioProject struct {
	*testkit.Project
	mem *memory
	gh  *tracker.Fake
}

func newStudio(t *testing.T, gh *tracker.Fake) *studioProject {
	t.Helper()
	p := testkit.New(t)
	p.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	mem := &memory{t: t, draft: p.Path(".factory", "studio", "draft")}
	var g tracker.GitHub = gh
	if gh == nil {
		g = &tracker.Fake{NoTool: true, Issues: map[int]*tracker.FakeIssue{}, Fail: map[string][]*tracker.Failure{}}
	}
	p.Root = &cli.Command{Name: "mach", Sub: []*cli.Command{{Name: "studio", Sub: Commands(Needs{}, g)}}}
	return &studioProject{Project: p, mem: mem, gh: gh}
}

// studio is the package's Studio for direct calls, as one command would open it.
func (p *studioProject) studio() *Studio {
	var g tracker.GitHub = p.gh
	if p.gh == nil {
		g = &tracker.Fake{NoTool: true, Issues: map[int]*tracker.FakeIssue{}, Fail: map[string][]*tracker.Failure{}}
	}
	home := filepath.Join(p.Dir, ".factory", "studio")
	return &Studio{Project: p.Dir, Home: home, Draft: filepath.Join(home, "draft"), GitHub: g, Now: p.Now}
}

func (p *studioProject) answer(args ...string) map[string]any {
	p.T.Helper()
	var out map[string]any
	p.Mach(append([]string{"studio"}, args...)...).OK().Into(&out)
	return out
}

func labelsOf(i *tracker.FakeIssue) []string {
	l := append([]string{}, i.Labels...)
	sort.Strings(l)
	return l
}
