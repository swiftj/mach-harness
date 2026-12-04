package projects

import (
	"context"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/studio/shape"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
	"mach/internal/work"
)

// What this package's tests give for the needs that are other parts' whole commands (`slice ready`, `slice take`,
// a refresh, publishing): small stand-ins that write the same files 0.38.1 does. Everything else is the real thing:
// the product memory, the hand-off record, and GitHub as an in-memory tracker.Fake whose issues are written with the
// issue rules' own templates. The whole commands themselves are joined, and tested, in internal/studio.

type standIn struct {
	t       testing.TB
	project string
	hub     *tracker.Fake
	marked  []string
	refuse  map[string]string // slice ID -> the refusal marking it ready answers
	takes   map[int]takeAs    // issue -> what `slice take` opens
}

// takeAs is what the `slice take` stand-in opens for an issue.
type takeAs struct {
	SliceID, Title, EpicID, StateLabel string
	ApprovedHere                       bool
}

func newStandIn(t testing.TB, project string) *standIn {
	return &standIn{t: t, project: project, hub: tracker.NewFake("", "pm"), refuse: map[string]string{}, takes: map[int]takeAs{}}
}

func (s *standIn) needs() Needs {
	return Needs{
		GitHub: s.hub,
		Shipped: func(ctx context.Context, project string) work.Shipped {
			commit := "0000000000000000000000000000000000000000"
			return work.Shipped{Commit: &commit}
		},
		Ready: ReadyNeeds{
			PublishPrinciples: func(c *cli.Call, app bool) error { return nil },
			PublishNeeds:      func(c *cli.Call, app bool) error { return nil },
			MarkReady: func(c *cli.Call, app bool, sliceID string) (shape.Answer, error) {
				if why, ok := s.refuse[sliceID]; ok {
					return nil, refuse(why)
				}
				path := filepath.Join(s.project, ".factory/studio/draft/product/slices", sliceID+".json")
				o, _ := readObj(path)
				o["status"] = "approved_for_engineering"
				s.marked = append(s.marked, sliceID)
				if err := writeWhole(path, canonical(o)); err != nil {
					return nil, err
				}
				h, err := s.handoff(c)
				if err != nil {
					return nil, err
				}
				err = h.Exclusive(func() error { // written to the ready folder, as `slice ready` records it
					l := h.Load()
					saved := "folder"
					l.Entry(sliceID).Saved = &saved
					return h.Save(l)
				})
				return shape.Answer{"ready": true, "saved_to": "folder", "folder": "product/ready/" + sliceID, "note": sliceID + " is ready."}, err
			},
		},
		Join: JoinNeeds{
			TakeSlice: func(c *cli.Call, app bool, issue int, found *shape.Found, oursOnly bool) (shape.Answer, error) {
				taken, ok := s.takes[issue]
				if !ok {
					return nil, refuse(sprintf("#%d is not a slice", issue))
				}
				status := "interviewing"
				if taken.ApprovedHere {
					status = "approved_for_engineering"
				}
				d := draft{p: &testkit.Project{Dir: s.project, T: s.t}}
				d.slice("lending", taken.SliceID, taken.EpicID, taken.Title, status)
				h, err := s.handoff(c)
				if err != nil {
					return nil, err
				}
				err = h.Exclusive(func() error {
					l := h.Load()
					l.ForRepository(found.Repository)
					n := issue
					l.Entry(taken.SliceID).Number = &n
					return h.Save(l)
				})
				var label any
				if taken.StateLabel != "" {
					label = &taken.StateLabel
				}
				work, _ := readObj(filepath.Join(s.project, ".factory/studio/draft/product/slices", taken.SliceID+".json"))
				return shape.Answer{"taken": true, "slice": toValue(work), "slice_id": taken.SliceID, "approved_here": taken.ApprovedHere,
					"state_label": label, "epic": map[string]any{"epic_id": taken.EpicID}, "opened_first": []string{}}, err
			},
			Refresh: func(c *cli.Call, app bool, found *shape.Found, joined jsontext.Value) (shape.Answer, error) {
				return shape.Answer{"refreshed": true}, nil
			},
		},
	}
}

func (s *standIn) handoff(c *cli.Call) (*handoff.Handoff, error) {
	st, err := newStudio(c, false, s.hub)
	if err != nil {
		return nil, err
	}
	return st.hand()
}

// ---- GitHub as another product manager left it, written with the issue rules' templates ----

// onGitHub makes the Fake GitHub a repository's, holding nothing yet.
func (s *standIn) onGitHub(repository string) *tracker.Fake {
	s.hub.Repo = repository
	return s.hub
}

func projectIssue(t testing.TB, hub *tracker.Fake, id, name, vision string, outcomes ...string) int {
	body, err := rules.ProjectIssueBody(id, vision, outcomes, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return hub.Add(name, body, "open", "mach:project")
}

func epicIssue(t testing.TB, hub *tracker.Fake, id, title string, criteria ...string) int {
	body, err := rules.EpicIssueBody(id, criteria, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return hub.Add(title, body, "open", "mach:epic")
}

// sliceIssue is a slice marked ready by login on GitHub: its issue with the spec and why, and the approval comment.
func sliceIssue(t testing.TB, hub *tracker.Fake, id, title string, epic int, spec, why, state, login string, labels ...string) int {
	body, err := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: id, Revision: 1, Epic: epic, Why: why, Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	n := hub.Add(title, body, state, append([]string{"mach:slice"}, labels...)...)
	approval, err := rules.ApprovalComment(rules.ApprovalFields{SliceID: id, Revision: 1, Login: login, SpecSHA256: rules.SHA256Hex(spec),
		WhySHA256: rules.SHA256Hex(why)})
	if err != nil {
		t.Fatal(err)
	}
	hub.AddComment(n, login, approval)
	return n
}

func ideaIssue(t testing.TB, hub *tracker.Fake, id, title, brief string) int {
	body, err := rules.ShapeIssueBody(id, 1, &brief, nil)
	if err != nil {
		t.Fatal(err)
	}
	return hub.Add(title, body, "open", rules.ShapeIdeaLabel)
}

// breakLedger makes writing the hand-off record fail (its file is a folder), as a full disk would; mend undoes it.
func breakLedger(t testing.TB, project string) (mend func()) {
	path := filepath.Join(project, ".factory/studio/issues.json")
	saved, had := os.ReadFile(path)
	_ = os.Remove(path)
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	return func() {
		_ = os.RemoveAll(path)
		if had == nil {
			_ = os.WriteFile(path, saved, 0o644)
		}
	}
}

// ---- building a project's draft workspace for the tests, in 0.38.1's files ----

type draft struct {
	p *testkit.Project
}

func (d draft) write(rel, text string) { d.p.Write(".factory/studio/draft/"+rel, text) }

func (d draft) record(rel string, o obj) { d.write(rel, string(canonical(o))) }

func (d draft) project(id, name string) {
	d.record("product/project.json", obj{"schema_version": 1, "project_id": id, "name": name, "revision": 1, "status": "draft",
		"vision": "Members borrow what they need.", "outcomes": []any{"Members can borrow books"}})
}

func (d draft) epic(projectID, id, title string) {
	d.record("product/epics/"+id+".json", obj{"schema_version": 1, "epic_id": id, "project_id": projectID, "revision": 1, "title": title,
		"status": "open", "acceptance_criteria": []any{"It works"}})
}

func (d draft) slice(projectID, id, epic, title, status string, depends ...string) {
	deps := []any{}
	for _, dep := range depends {
		deps = append(deps, dep)
	}
	d.record("product/slices/"+id+".json", obj{"schema_version": 1, "slice_id": id, "project_id": projectID, "epic_id": epic, "revision": 1,
		"title": title, "status": status, "dependencies": deps, "open_questions": []any{}, "spec_path": "specs/slices/" + id + "-invite-teammate.md",
		"spec_sha256": nil})
	d.write("specs/slices/"+id+"-invite-teammate.md", "# "+id+": "+title+"\n\n## Summary\n\nA member invites a teammate.\n")
	d.write("product/intents/"+id+".md", "# Intent: "+title+"\n\n- **Slice:** "+id+"\n")
}

func noLeftovers(t *testing.T, dir string) {
	t.Helper()
	if entries, _ := os.ReadDir(dir); len(entries) > 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("%s holds %v", dir, names)
	}
}
