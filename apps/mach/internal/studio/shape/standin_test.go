package shape

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/store"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/requests"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// A stand-in for the product memory (internal/studio/product), reading and writing the very files 0.38.1's
// studio.py does: .factory/studio/draft/product/{project.json, epics/EPIC-NNN.json, slices/SLICE-NNN.json,
// intents/SLICE-NNN.md, principles.json} and specs/slices/SLICE-NNN-name.md. Its checks are simple: a spec is ready
// when it holds no "- [ ]" line. Enough to carry a slice through the hand-off.

type memory struct {
	t     testing.TB
	draft string
}

type pmProject struct {
	SchemaVersion int        `json:"schema_version"`
	ProjectID     string     `json:"project_id"`
	Name          string     `json:"name"`
	Revision      int        `json:"revision"`
	Status        string     `json:"status"`
	Vision        string     `json:"vision"`
	Outcomes      []string   `json:"outcomes"`
	Rest          store.Rest `json:"-"`
}

type pmEpic struct {
	SchemaVersion      int               `json:"schema_version"`
	EpicID             string            `json:"epic_id"`
	ProjectID          string            `json:"project_id"`
	Revision           int               `json:"revision"`
	Title              string            `json:"title"`
	Status             string            `json:"status"`
	AcceptanceCriteria []string          `json:"acceptance_criteria"`
	Tracking           map[string]string `json:"tracking,omitempty"`
	Rest               store.Rest        `json:"-"`
}

type pmSlice struct {
	SchemaVersion int               `json:"schema_version"`
	SliceID       string            `json:"slice_id"`
	ProjectID     string            `json:"project_id"`
	EpicID        string            `json:"epic_id"`
	Revision      int               `json:"revision"`
	Title         string            `json:"title"`
	Status        string            `json:"status"`
	Dependencies  []string          `json:"dependencies"`
	OpenQuestions []string          `json:"open_questions"`
	SpecPath      *string           `json:"spec_path"`
	SpecSHA256    *string           `json:"spec_sha256"`
	Tracking      map[string]string `json:"tracking,omitempty"`
	Origin        *requests.Origin  `json:"origin,omitempty"`
	Mocks         []rules.Mock      `json:"mocks,omitempty"`
	Rest          store.Rest        `json:"-"`
}

func (m *memory) path(parts ...string) string {
	return filepath.Join(append([]string{m.draft}, parts...)...)
}

func (m *memory) needs() Needs {
	editable := func(status string) bool {
		return status == "draft" || status == "interviewing" || status == "ready_for_approval"
	}
	slices := func(project string) (map[string]Slice, error) {
		out := map[string]Slice{}
		files, _ := filepath.Glob(m.path("product", "slices", "SLICE-*.json"))
		for _, f := range files {
			var s pmSlice
			if err := store.Read(f, &s); err != nil {
				return nil, err
			}
			out[s.SliceID] = Slice{SliceID: s.SliceID, EpicID: s.EpicID, Title: s.Title, Revision: s.Revision, Status: s.Status,
				Dependencies: s.Dependencies, Jira: s.Tracking["jira"], Origin: s.Origin, Mocks: s.Mocks, Editable: editable(s.Status),
				SpecSHA256: deref(s.SpecSHA256)}
		}
		return out, nil
	}
	specPath := func(project, id string) (string, error) {
		found, _ := filepath.Glob(m.path("specs", "slices", id+"-*.md"))
		if len(found) == 0 {
			return "", nil
		}
		return found[0], nil
	}
	loadSlice := func(id string) (*pmSlice, error) {
		var s pmSlice
		return &s, store.Read(m.path("product", "slices", id+".json"), &s)
	}
	saveSlice := func(s *pmSlice) error { return store.Write(m.path("product", "slices", s.SliceID+".json"), s) }
	check := func(ctx context.Context, project, id string, ready bool) (*SliceCheck, error) {
		spec, _ := specPath(project, id)
		c := &SliceCheck{Errors: []string{}, Warnings: []string{}, OpenQuestions: []string{}}
		text, ok := readFile(spec)
		if !ok {
			c.Errors = append(c.Errors, "No spec yet.")
		}
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(line, "- [ ] ") {
				c.OpenQuestions = append(c.OpenQuestions, strings.TrimPrefix(line, "- [ ] "))
			}
		}
		c.Ready = len(c.Errors) == 0 && len(c.OpenQuestions) == 0
		s, err := loadSlice(id)
		if err != nil {
			return nil, err
		}
		if editable(s.Status) {
			s.Status = "interviewing"
			if c.Ready {
				s.Status = "ready_for_approval"
			}
			s.OpenQuestions = c.OpenQuestions
			return c, saveSlice(s)
		}
		return c, nil
	}
	nextID := func(prefix, folder string) string {
		n := 0
		files, _ := filepath.Glob(m.path("product", folder, prefix+"-*.json"))
		for _, f := range files {
			n = max(n, idNumber(strings.TrimSuffix(filepath.Base(f), ".json")))
		}
		return fmt.Sprintf("%s-%03d", prefix, n+1)
	}
	return Needs{
		Project: func(project string) (handoff.Project, bool, error) {
			var p pmProject
			if err := store.Read(m.path("product", "project.json"), &p); err != nil {
				return handoff.Project{}, false, nil
			}
			return handoff.Project{ProjectID: p.ProjectID, Name: p.Name, Vision: p.Vision, Outcomes: p.Outcomes}, true, nil
		},
		Epics: func(project string) (map[string]Epic, error) {
			out := map[string]Epic{}
			files, _ := filepath.Glob(m.path("product", "epics", "EPIC-*.json"))
			for _, f := range files {
				var e pmEpic
				if err := store.Read(f, &e); err != nil {
					return nil, err
				}
				out[e.EpicID] = Epic{EpicID: e.EpicID, Title: e.Title, AcceptanceCriteria: e.AcceptanceCriteria, Jira: e.Tracking["jira"], Status: e.Status}
			}
			return out, nil
		},
		Slices:      slices,
		SpecPath:    specPath,
		IntentPath:  func(project, id string) string { return m.path("product", "intents", id+".md") },
		NextSliceID: func(ctx context.Context, project string) (string, error) { return nextID("SLICE", "slices"), nil },
		NextEpicID:  func(ctx context.Context, project string) (string, error) { return nextID("EPIC", "epics"), nil },
		CheckSlice:  check,
		ApprovalProblems: func(ctx context.Context, project, id string) (*SliceCheck, []string, error) {
			c, err := check(ctx, project, id, true)
			if err != nil {
				return nil, nil, err
			}
			problems := append([]string{}, c.Errors...)
			for _, q := range c.OpenQuestions {
				problems = append(problems, "open question: "+q)
			}
			return c, problems, nil
		},
		Approve: func(ctx context.Context, project, id string) error {
			s, err := loadSlice(id)
			if err != nil {
				return err
			}
			spec, _ := specPath(project, id)
			text, _ := readFile(spec)
			rel, _ := filepath.Rel(m.draft, spec)
			s.Status, s.SpecSHA256, s.SpecPath, s.OpenQuestions = handoff.Approved, ptr(sha(text)), &rel, []string{}
			return saveSlice(s)
		},
		Reopen: func(ctx context.Context, project, id, reason string) error {
			s, err := loadSlice(id)
			if err != nil {
				return err
			}
			s.Status, s.SpecSHA256 = "interviewing", nil
			return saveSlice(s)
		},
		UndoApproval: func(ctx context.Context, project, id, reason string) error {
			s, err := loadSlice(id)
			if err != nil {
				return err
			}
			if s.Status == handoff.Approved {
				s.Status, s.SpecSHA256 = "ready_for_approval", nil
			}
			return saveSlice(s)
		},
		Renumber: func(ctx context.Context, project, kind, old string) (string, error) {
			if kind == "epic" {
				var e pmEpic
				if err := store.Read(m.path("product", "epics", old+".json"), &e); err != nil {
					return "", err
				}
				new := nextID("EPIC", "epics")
				e.EpicID = new
				if err := store.Write(m.path("product", "epics", new+".json"), &e); err != nil {
					return "", err
				}
				os.Remove(m.path("product", "epics", old+".json"))
				all, _ := slices(project)
				for id, s := range all {
					if s.EpicID == old {
						ps, _ := loadSlice(id)
						ps.EpicID = new
						saveSlice(ps)
					}
				}
				return new, nil
			}
			s, err := loadSlice(old)
			if err != nil {
				return "", err
			}
			new := nextID("SLICE", "slices")
			if spec, _ := specPath(project, old); spec != "" {
				text, _ := readFile(spec)
				target := filepath.Join(filepath.Dir(spec), new+strings.TrimPrefix(filepath.Base(spec), old))
				os.WriteFile(target, []byte(ReplaceID(text, old, new)), 0o644)
				os.Remove(spec)
			}
			if text, ok := readFile(m.path("product", "intents", old+".md")); ok {
				os.WriteFile(m.path("product", "intents", new+".md"), []byte(ReplaceID(text, old, new)), 0o644)
				os.Remove(m.path("product", "intents", old+".md"))
			}
			if s.Status == handoff.Approved {
				s.Status = "ready_for_approval"
			}
			s.SliceID, s.SpecSHA256 = new, nil
			if err := saveSlice(s); err != nil {
				return "", err
			}
			return new, os.Remove(m.path("product", "slices", old+".json"))
		},
		SetJira: func(ctx context.Context, project, kind, id, key string) ([]string, error) {
			if kind == "epic" {
				var e pmEpic
				if err := store.Read(m.path("product", "epics", id+".json"), &e); err != nil {
					return nil, err
				}
				e.Tracking = nil
				if key != "" {
					e.Tracking = map[string]string{"jira": key}
				}
				return nil, store.Write(m.path("product", "epics", id+".json"), &e)
			}
			s, err := loadSlice(id)
			if err != nil {
				return nil, err
			}
			s.Tracking = nil
			if key != "" {
				s.Tracking = map[string]string{"jira": key}
			}
			return nil, saveSlice(s)
		},
		SetOrigin: func(ctx context.Context, project, id string, o requests.Origin) error {
			s, err := loadSlice(id)
			if err != nil {
				return err
			}
			s.Origin = &o
			return saveSlice(s)
		},
		StartSlice: func(ctx context.Context, project string, n NewSlice) (jsontext.Value, string, error) {
			id := nextID("SLICE", "slices")
			s := &pmSlice{SchemaVersion: 1, SliceID: id, ProjectID: "demo", EpicID: n.EpicID, Revision: 1, Title: n.Title, Status: "draft",
				Dependencies: []string{}, OpenQuestions: []string{}, Origin: n.Origin}
			if err := saveSlice(s); err != nil {
				return nil, "", err
			}
			data, _ := json.Marshal(s)
			return data, id, nil
		},
		OpenSlice: func(ctx context.Context, project string, o OpenedSlice) error {
			if o.NewEpic != nil {
				m.epic(o.NewEpic.EpicID, o.NewEpic.Title)
			}
			os.MkdirAll(m.path("specs", "slices"), 0o755)
			os.WriteFile(filepath.Join(m.draft, o.SpecPath), []byte(o.Spec), 0o644)
			os.MkdirAll(m.path("product", "intents"), 0o755)
			os.WriteFile(m.path("product", "intents", o.SliceID+".md"), []byte(o.Why), 0o644)
			s := &pmSlice{SchemaVersion: 1, SliceID: o.SliceID, ProjectID: "demo", EpicID: o.EpicID, Revision: 1, Title: o.Title, Status: o.Status,
				Dependencies: o.Dependencies, OpenQuestions: []string{}, SpecPath: &o.SpecPath, Mocks: o.Mocks}
			if o.Approved {
				s.SpecSHA256 = ptr(sha(o.Spec))
			}
			if o.Jira != "" {
				s.Tracking = map[string]string{"jira": o.Jira}
			}
			return saveSlice(s)
		},
		AdoptText: func(project, kind, epicID string, t handoff.Text) error { return nil },
		Principles: func(project string) ([]rules.Principle, error) {
			var p struct {
				Principles []rules.Principle `json:"principles"`
			}
			store.Read(m.path("product", "principles.json"), &p)
			return p.Principles, nil
		},
		SavePrinciples: func(project string, items []rules.Principle, what string) error {
			return store.Write(m.path("product", "principles.json"), map[string]any{"schema_version": 1, "project_id": "demo", "principles": items})
		},
		SliceJSON: func(project, id string) (jsontext.Value, error) {
			return os.ReadFile(m.path("product", "slices", id+".json"))
		},
		BriefCheck: briefStandIn,
		CaseCheck: func(text string, model *BriefModel) CaseResult {
			return CaseResult{Passes: strings.Contains(text, "## Case"), Errors: []string{}, Warnings: []string{}}
		},
		SmallLimit: func(string) int { return 1 },
	}
}

var briefItemRE = regexp.MustCompile(`^- ((?:O|A)-[0-9]+): (.*)$`)

// briefStandIn passes a brief that starts "# Brief:" and names at least one outcome "- O-N: text".
func briefStandIn(text string, shipped []ShippedRule, removed []string) BriefResult {
	m := &BriefModel{Outcomes: []BriefItem{}, Assumptions: []BriefItem{}, OpenQuestions: []string{}}
	for _, line := range strings.Split(text, "\n") {
		if f := briefItemRE.FindStringSubmatch(line); f != nil {
			item := BriefItem{ID: f[1], Text: f[2]}
			if strings.HasPrefix(f[1], "O-") {
				m.Outcomes = append(m.Outcomes, item)
			} else {
				m.Assumptions = append(m.Assumptions, item)
			}
		}
		if strings.HasPrefix(line, "- capability: ") {
			m.Touches.Capabilities = append(m.Touches.Capabilities, Capability{Name: strings.TrimPrefix(line, "- capability: ")})
		}
	}
	r := BriefResult{Errors: []string{}, Warnings: []string{}, Model: m}
	if !strings.HasPrefix(text, "# Brief:") {
		r.Errors = append(r.Errors, "The brief starts with '# Brief: <title>'.")
	}
	if len(m.Outcomes) == 0 {
		r.Errors = append(r.Errors, "The brief names at least one outcome.")
	}
	r.Passes = len(r.Errors) == 0
	return r
}

func (m *memory) project() {
	m.t.Helper()
	if err := store.Write(m.path("product", "project.json"), &pmProject{SchemaVersion: 1, ProjectID: "demo", Name: "Demo", Revision: 1, Status: "draft",
		Vision: "People sign in fast.", Outcomes: []string{"Sign-in takes one step."}}); err != nil {
		m.t.Fatal(err)
	}
}

func (m *memory) epic(id, title string) {
	m.t.Helper()
	if err := store.Write(m.path("product", "epics", id+".json"), &pmEpic{SchemaVersion: 1, EpicID: id, ProjectID: "demo", Revision: 1, Title: title,
		Status: "open", AcceptanceCriteria: []string{"A person signs in."}}); err != nil {
		m.t.Fatal(err)
	}
}

// slice writes a slice draft with its spec and why; ready false leaves an open question in the spec.
func (m *memory) slice(id, epic, title string, ready bool, deps ...string) {
	m.t.Helper()
	if deps == nil {
		deps = []string{}
	}
	if err := store.Write(m.path("product", "slices", id+".json"), &pmSlice{SchemaVersion: 1, SliceID: id, ProjectID: "demo", EpicID: epic, Revision: 1,
		Title: title, Status: "interviewing", Dependencies: deps, OpenQuestions: []string{}}); err != nil {
		m.t.Fatal(err)
	}
	spec := fmt.Sprintf("# %s: %s\n\n## Scenarios\n\n### Scenarios\n\n- AC-01: a person signs in.\n", id, title)
	if !ready {
		spec += "- [ ] Which provider?\n"
	}
	os.MkdirAll(m.path("specs", "slices"), 0o755)
	os.WriteFile(m.path("specs", "slices", id+"-"+kebab(title)+".md"), []byte(spec), 0o644)
	os.MkdirAll(m.path("product", "intents"), 0o755)
	os.WriteFile(m.path("product", "intents", id+".md"), []byte(fmt.Sprintf("# Intent: %s\n\n- **Slice:** %s\n\n## Why\n\nPeople wait.\n", title, id)), 0o644)
}

func (m *memory) status(id string) string {
	var s pmSlice
	if err := store.Read(m.path("product", "slices", id+".json"), &s); err != nil {
		m.t.Fatal(err)
	}
	return s.Status
}

// studioProject is a scratch project with Product Studio's workspace, the stand-in memory and a fake GitHub.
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
	p.Root = &cli.Command{Name: "mach", Sub: []*cli.Command{{Name: "studio", Sub: Commands(mem.needs(), g)}}}
	return &studioProject{Project: p, mem: mem, gh: gh}
}

// studio is the package's Studio for direct calls, as one command would open it.
func (p *studioProject) studio() *Studio {
	var g tracker.GitHub = p.gh
	if p.gh == nil {
		g = &tracker.Fake{NoTool: true, Issues: map[int]*tracker.FakeIssue{}, Fail: map[string][]*tracker.Failure{}}
	}
	home := filepath.Join(p.Dir, ".factory", "studio")
	return &Studio{Project: p.Dir, Home: home, Draft: filepath.Join(home, "draft"), Needs: p.mem.needs(), GitHub: g, Now: p.Now}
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
