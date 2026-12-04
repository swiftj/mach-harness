// Package shape is Product Studio's shaping and handing off: Shape (ideas, briefs, the case, verdicts, sizing and
// looking back), slices handed to engineering (marked ready, reopened, taken from GitHub, put in order), publishing to
// GitHub or Jira, requests coming in, and the versions an act replaced. Its sub-packages are the parts with a clear
// boundary: tracker (Product Studio's GitHub through gh), handoff (the hand-off and its record, issues.json),
// requests (the request cache) and replaced (the kept versions).
//
// The product memory itself (the project, epics, slices, principles and needs records, the spec and brief checks) is
// internal/studio/product's; this package reaches it through Needs.
//
// 0.38.1: skills/studio/scripts/shape.py, shape_route.py, handoff.py, issues.py, jira_export.py, from_github.py,
// requests_in.py, replaced.py, and studio.py's verbs on these topics.
package shape

import (
	"context"
	"path/filepath"
	"time"

	"mach/internal/cli"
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
	return &Studio{Project: c.Project, Home: home, Draft: filepath.Join(home, "draft"), Needs: needs, GitHub: gh, Now: c.Now, App: app}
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
	if s.Needs.AdoptText != nil {
		h.Adopt = func(kind, epicID string, t handoff.Text) error { return s.Needs.AdoptText(s.Project, kind, epicID, t) }
	}
	s.hand = h
	return h, nil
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

// shipped is the shipped rules at the integration branch's local head, read once per command.
func (s *Studio) shipped(ctx context.Context) (string, []ShippedRule) {
	if !s.shippedOnce {
		s.shippedOnce = true
		if s.Needs.ShippedRules != nil {
			s.commit, s.rules = s.Needs.ShippedRules(ctx, s.Project)
		}
	}
	return s.commit, s.rules
}

// local is the workspace's slices as the hand-off needs them.
func (s *Studio) local() (handoff.Local, map[string]Slice, error) {
	local := handoff.Local{}
	if s.Needs.Slices == nil {
		return local, map[string]Slice{}, nil
	}
	all, err := s.Needs.Slices(s.Project)
	if err != nil {
		return nil, nil, err
	}
	for id, sl := range all {
		local[id] = handoff.LocalSlice{EpicID: sl.EpicID, Title: sl.Title, Status: sl.Status}
	}
	return local, all, nil
}
