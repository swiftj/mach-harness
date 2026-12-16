// Package shape is Product Studio's shaping and handing off: Shape (ideas, briefs, the case, verdicts, sizing and
// looking back), slices handed to engineering (marked ready, reopened, taken from GitHub, put in order, renumbered),
// publishing to GitHub or Jira, requests coming in, and the versions an act replaced. Its sub-packages are the parts
// with a clear boundary: tracker (Product Studio's GitHub through gh), handoff (the hand-off and its record,
// issues.json, and the ready folder), requests (the request cache) and replaced (the kept versions).
//
// The product memory itself (the project, epics, slices, principles and needs records) is internal/studio/product's,
// and the slice's checks and the writes to those records are internal/studio/brief's; this package calls both
// directly. What it calls of parts above it (joining, bringing a project in) and outside Product Studio is in Needs.
//
// 0.38.1: skills/studio/scripts/shape.py, shape_route.py, handoff.py, issues.py, jira_export.py, from_github.py,
// requests_in.py, replaced.py, and studio.py's verbs on these topics.
package shape

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/requests"
	"mach/internal/studio/shape/tracker"
)

// Studio is one command's view of the workspace.
type Studio struct {
	Project string
	Home    string // .factory/studio
	Draft   string // .factory/studio/draft
	Needs   Needs
	GitHub  tracker.GitHub
	Now     func() time.Time
	App     bool // words for the local web app: no terminal commands

	call        *cli.Call // the command, for the brief side and the needs that take one
	mem         *product.Memory
	hand        *handoff.Handoff
	reqs        *requests.Requests
	shippedOnce bool
	commit      string
	rules       []ShippedRule
}

// Open is the studio of the project a command runs in. gh is nil for the real GitHub.
func Open(c *cli.Call, needs Needs, gh tracker.GitHub, app bool) *Studio {
	home := filepath.Join(c.Project, ".factory", "studio")
	if gh == nil {
		gh = tracker.NewGH(c.Project, c.Environ, c.Env)
	}
	return &Studio{Project: c.Project, Home: home, Draft: filepath.Join(home, "draft"), Needs: needs, GitHub: gh, Now: c.Now, App: app, call: c}
}

func (s *Studio) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC()
	}
	return s.Now().UTC()
}

// utcNow is a time as Product Studio's records hold it.
func (s *Studio) utcNow() string { return s.now().Format("2006-01-02T15:04:05Z") }

func (s *Studio) say(terminal, app string) string {
	if s.App {
		return app
	}
	return terminal
}

// Memory is the workspace's product memory. Every allocator in it skips the numbers GitHub's issues held at the last
// read and the numbers an unfinished import holds. 0.38.1: studio.py next_id.
func (s *Studio) Memory() (*product.Memory, error) {
	if s.mem != nil {
		return s.mem, nil
	}
	m, err := product.Open(s.Project)
	if err != nil {
		return nil, err
	}
	m.Taken = s.taken
	s.mem = m
	return m, nil
}

// taken is the numbers of a kind held outside this workspace's own files.
func (s *Studio) taken(prefix string) []int {
	var out []int
	if h, err := s.Handoff(); err == nil {
		switch prefix {
		case "SLICE":
			out = append(out, h.Load().TakenIDs()...)
		case "EPIC":
			out = append(out, h.Load().EpicNumbers()...)
		}
	}
	if s.Needs.ReservedNumbers != nil {
		out = append(out, s.Needs.ReservedNumbers(s.Project, prefix)...)
	}
	return out
}

// brief is the brief side for this command: the slice's checks and the writes to the product records.
func (s *Studio) brief() (*brief.Workspace, error) {
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	return brief.Use(s.call, m, s.Needs.Brief, s.App), nil
}

// Handoff is the workspace's hand-off, made once per command.
func (s *Studio) Handoff() (*handoff.Handoff, error) {
	if s.hand != nil {
		return s.hand, nil
	}
	h, err := handoff.New(s.Project, s.GitHub, s.now)
	if err != nil {
		return nil, err
	}
	h.App = s.App
	h.Adopt = s.adoptText
	s.hand = h
	return h, nil
}

// adoptText takes the project's or an epic's text as GitHub holds it into this workspace. 0.38.1: studio.py
// adopt_text.
func (s *Studio) adoptText(kind, epicID string, t handoff.Text) error {
	m, err := s.Memory()
	if err != nil {
		return err
	}
	if kind == "project" {
		return brief.AdoptProjectText(m, t.Name, t.Vision, t.Outcomes)
	}
	return brief.AdoptEpicText(m, epicID, t.Title, t.AcceptanceCriteria, t.For, t.Demo)
}

// Requests is the workspace's request cache.
func (s *Studio) Requests() (*requests.Requests, error) {
	if s.reqs != nil {
		return s.reqs, nil
	}
	r, err := requests.New(s.Project, s.GitHub, s.now)
	if err != nil {
		return nil, err
	}
	s.reqs = r
	return r, nil
}

// shipped is the shipped rules at the integration branch's local head, read once per command, each with its slice's
// spec there.
func (s *Studio) shipped(ctx context.Context) (string, []ShippedRule) {
	if s.shippedOnce {
		return s.commit, s.rules
	}
	s.shippedOnce = true
	if s.Needs.Shipped == nil {
		return "", nil
	}
	found := s.Needs.Shipped(ctx, s.Project)
	if found.Commit != nil {
		s.commit = *found.Commit
	}
	epics := map[string]*string{}
	for _, r := range found.InForce {
		epics[r.Rule] = r.EpicID
	}
	paths := map[string]string{}
	if s.commit != "" {
		names, _ := gitx.At(s.Project).Lines(ctx, "ls-tree", "--name-only", s.commit, "--", "specs/slices/")
		for _, name := range names {
			if m := product.SpecNameRE.FindStringSubmatch(filepath.Base(name)); m != nil {
				paths[m[1]] = name
			}
		}
	}
	for _, r := range found.Rules {
		head, _, _ := strings.Cut(r.Rule, "/")
		s.rules = append(s.rules, ShippedRule{Rule: r.Rule, InForce: r.InForce == nil || *r.InForce, EpicID: epics[r.Rule], Path: paths[head]})
	}
	return s.commit, s.rules
}

// local is the workspace's slices as the hand-off needs them, and their work orders.
func (s *Studio) local() (handoff.Local, map[string]*product.Slice, error) {
	m, err := s.Memory()
	if err != nil {
		return nil, nil, err
	}
	local := handoff.Local{}
	all := m.SliceMap()
	for id, sl := range all {
		local[id] = handoff.LocalSlice{EpicID: sl.EpicID, Title: sl.Title, Status: sl.Status, Shipped: sl.Adopted != nil && sl.Adopted.Shipped && sl.Status == product.Approved}
	}
	return local, all, nil
}
