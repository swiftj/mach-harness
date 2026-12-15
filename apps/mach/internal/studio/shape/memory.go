package shape

import (
	"context"
	"strings"

	"mach/internal/config"
	"mach/internal/issues/rules"
	"mach/internal/policies"
	"mach/internal/refusal"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/requests"
)

// The product memory as shaping reads it: the project, epics and slices from product's records, in the forms the
// hand-off and the request cache take.

// CodeDefineProject is the refusal of a step that needs the project defined first (0.38.1 hint define_project).
const CodeDefineProject = "define-project"

// project is the workspace's project, refused under define-project while none is defined.
func (s *Studio) project() (*product.Project, error) {
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	if !m.HasProject() {
		return nil, refusal.New(CodeDefineProject, s.say("No project yet.", "No project yet. Define the project first.")).
			Then(s.say("Define it: project init.", "Define the project first."))
	}
	return m.ReadProject()
}

func handoffProject(p *product.Project) handoff.Project {
	return handoff.Project{ProjectID: p.ProjectID, Name: p.Name, Vision: p.Vision, Outcomes: p.Outcomes}
}

func handoffEpic(e *product.Epic) handoff.Epic {
	return handoff.Epic{EpicID: e.EpicID, Title: e.Title, AcceptanceCriteria: e.AcceptanceCriteria, For: e.For, Demo: e.Demo}
}

// epic is one of the workspace's epics.
func (s *Studio) epic(id string) (*product.Epic, error) {
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	return m.ReadEpic(id)
}

// epicMap is every epic of the workspace by ID.
func (s *Studio) epicMap() (map[string]product.Epic, error) {
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	out := map[string]product.Epic{}
	for _, e := range m.Epics() {
		out[e.EpicID] = *e
	}
	return out, nil
}

// slice is one of the workspace's slices.
func (s *Studio) slice(id string) (*product.Slice, error) {
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	return m.ReadSlice(id)
}

// sliceJSON is the slice's work order as it is now, for an answer; nil when it cannot be read.
func (s *Studio) sliceJSON(id string) any {
	sl, err := s.slice(id)
	if err != nil {
		return nil
	}
	return sl
}

// jiraOf is the Jira key a record holds, "" for none.
func jiraOf(t *product.Tracking) string {
	if t == nil {
		return ""
	}
	return t.Jira
}

// onLightPath reports a small change not widened: the builders' question is read when it is reopened.
func onLightPath(sl *product.Slice) bool { return sl.Kind == product.KindSmall && sl.Widened == nil }

func originOf(o *product.Origin) *requests.Origin {
	if o == nil {
		return nil
	}
	return &requests.Origin{Kind: o.Kind, Repository: o.Repository, Number: o.Number}
}

// setJira stores (or removes) a slice's or an epic's Jira key; for an epic, the slices already marked ready without a
// key of their own. 0.38.1: studio.py link_slice and link_epic, the path jira keys shares with slice link and epic link.
func (s *Studio) setJira(kind, id, key string) ([]string, error) {
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	if kind == "epic" {
		_, ready, err := brief.LinkEpic(m, id, key)
		return ready, err
	}
	_, err = brief.LinkSlice(m, id, key)
	return nil, err
}

// principles is the draft principles in the issue rules' form.
func (s *Studio) principles() ([]rules.Principle, error) {
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	items, err := m.ReadPrinciples()
	if err != nil {
		return nil, err
	}
	return product.PrinciplesForRules(items), nil
}

// savePrinciples writes the draft principles from the issue rules' form (a set taken from GitHub, or kept).
func (s *Studio) savePrinciples(items []rules.Principle, what string) error {
	m, err := s.Memory()
	if err != nil {
		return err
	}
	list := make([]product.Principle, len(items))
	for i, p := range items {
		list[i] = product.PrincipleFromRules(p)
	}
	return brief.SavePrinciples(m, list, what)
}

// policyOwners is every policy pack's and statement's ID with the pack's owner as its policy.md names it (bounded; nil
// when it names none), from the packs on the product manager's checkout. Reads only; packs that cannot be read are
// none. 0.38.1: shape.py policy_owners over studio.py policy_listing.
func (s *Studio) policyOwners(ctx context.Context) map[string]*string {
	cfg, err := config.Load(s.Project)
	if err != nil {
		cfg = config.Default() // unreadable settings: the default folder, as 0.38.1 read them
	}
	owners := map[string]*string{}
	found, err := policies.Read(ctx, s.Project, cfg.Policies, "")
	if err != nil {
		return owners
	}
	for _, pack := range found.Packs {
		var owner *string
		if words := strings.Join(strings.Fields(deref(pack.Owner)), " "); words != "" {
			if r := []rune(words); len(r) > noteChars {
				words = string(r[:noteChars])
			}
			owner = &words
		}
		if pack.ID != nil {
			owners[*pack.ID] = owner
		}
		for _, st := range pack.Statements {
			if st.ID != "" {
				owners[st.ID] = owner
			}
		}
	}
	return owners
}

func nonNilList[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// undoApproval takes an approved slice back to ready_for_approval with the reason kept; anything else is left.
func (s *Studio) undoApproval(id, reason string) error {
	w, err := s.brief()
	if err != nil {
		return err
	}
	return w.UndoApproval(id, reason)
}
