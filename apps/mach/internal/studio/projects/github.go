package projects

import (
	"context"
	"encoding/json/jsontext"
	"io"
	"os"
	"strconv"
	"strings"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/studio/shape"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/tracker"
)

// The project as GitHub holds it, read once per command by Shape's reader (shape.ReadGitHub: from_github.py), and
// the hand-off record (shape/handoff: handoff.py) this package reads and writes beside it.

func refuseCode(code, sentence string) error { return refusal.New(code, sentence) }

// hand is the hand-off of this command's workspace, made once.
func (s *Studio) hand() (*handoff.Handoff, error) {
	if s.handoff != nil {
		return s.handoff, nil
	}
	h, err := handoff.New(s.Project, s.gh(), s.Now)
	if err != nil {
		return nil, err
	}
	h.App = s.App
	s.handoff = h
	return h, nil
}

// gh is Product Studio's GitHub: the one the command tree was given, else the real one.
func (s *Studio) gh() tracker.GitHub {
	if s.github == nil {
		s.github = tracker.NewGH(s.Project, s.call.Environ, s.call.Env)
	}
	return s.github
}

// ledger is the hand-off record as it is now (issues.json, cleaned as 0.38.1 read it).
func (s *Studio) ledger() *handoff.Ledger { return handoff.LoadLedger(s.Home) }

// readGitHub lists the project's, epics', slices' and ideas' issues once, now. Nothing is recorded.
func (s *Studio) readGitHub(ctx context.Context) (*shape.Found, error) {
	h, err := s.hand()
	if err != nil {
		return nil, err
	}
	return shape.ReadGitHub(ctx, h, s.stamp()), nil
}

// memory is the product memory of this command's project.
func (s *Studio) memory() (*product.Memory, error) {
	if s.mem != nil {
		return s.mem, nil
	}
	m, err := product.Open(s.Project)
	if err != nil {
		return nil, err
	}
	s.mem = m
	return m, nil
}

// shaping is Shape's view of the workspace, for what this package reads of it (the ideas and their record); it runs
// none of Shape's needs.
func (s *Studio) shaping() *shape.Studio {
	return shape.Open(s.call, shape.Needs{}, s.gh(), s.App)
}

// shipped is the shipped rules at the integration branch's local head and those in force; ok false when they could not
// be read (0.38.1: studio.shipped(), shipped.read).
func (s *Studio) shipped(ctx context.Context, needs Needs) (rules, inForce []string, ok bool) {
	if needs.Shipped == nil {
		return []string{}, []string{}, false
	}
	found := needs.Shipped(ctx, s.Project)
	if found.Commit == nil {
		return []string{}, []string{}, false
	}
	rules, inForce = []string{}, []string{}
	for _, r := range found.Rules {
		rules = append(rules, r.Rule)
	}
	for _, r := range found.InForce {
		inForce = append(inForce, r.Rule)
	}
	return rules, inForce, true
}

// projectRecordOf is the workspace's project record, as `project init` takes it from its issue.
func projectRecordOf(item handoff.ProductItem) obj {
	record := obj{"schema_version": 1, "project_id": item.ID, "name": nil, "revision": 1, "status": "draft", "vision": nil, "outcomes": []any{}}
	if t := handoff.ParseProjectText(item.Title, item.Body); t != nil {
		record["name"] = t.Name
		record["vision"] = t.Vision
		outcomes := []any{}
		for _, o := range t.Outcomes {
			outcomes = append(outcomes, o)
		}
		record["outcomes"] = outcomes
	}
	return clone(record)
}

// epicRecordOf is an epic's record as joining and export take it from its issue.
func epicRecordOf(epicID, projectID string, item handoff.ProductItem) obj {
	title := rules.IssueTitle(item.Title)
	if title == "" {
		title = epicID
	}
	criteria := []any{}
	for _, line := range rules.EpicCriteria(item.Body) {
		criteria = append(criteria, line)
	}
	return obj{"schema_version": 1, "epic_id": epicID, "project_id": projectID, "revision": 1, "title": title, "status": "open",
		"acceptance_criteria": criteria}
}

// projectIssueOf is this project's issue on GitHub, without refusing: its number, or why GitHub's epics and slices
// are not this project's (0.38.1: from_github.project_issue).
func projectIssueOf(found *shape.Found, l *handoff.Ledger, projectID string) (*int, string) {
	n, why := found.ProjectIssue(l, projectID)
	if n == 0 {
		return nil, why
	}
	return &n, why
}

// openProjects is the open project issues, oldest first.
func openProjects(found *shape.Found) []handoff.ProductItem {
	if found.Snapshot == nil {
		return nil
	}
	return found.OpenProjects()
}

// GitHubNumbers is every number counted outside this workspace's own files, read before anything is numbered.
type GitHubNumbers struct {
	Checked      bool   // GitHub's slices and epics were read now
	Problem      string // why not, when not
	Slices       []int
	Epics        []int
	Principles   []int
	Needs        []int
	SectionsRead bool // the project issue's principles and needs sections were read now
	Ideas        []int
	IdeasListed  bool
}

// githubNumbers is every number in use that is not in this workspace's own files: the slice and epic numbers GitHub's
// issues hold (read now, kept in the hand-off record as refresh_numbers keeps them), the principles and needs as
// published, last seen and on the project issue now, and the ideas the idea record saw and the idea issues listed now.
// 0.38.1: project_import.counted's reads of GitHub.
func (s *Studio) githubNumbers(ctx context.Context) (GitHubNumbers, error) {
	h, err := s.hand()
	if err != nil {
		return GitHubNumbers{}, err
	}
	var out GitHubNumbers
	checked := h.RefreshNumbers(ctx)
	out.Checked = checked.Checked
	if checked.Problem != nil {
		out.Problem = *checked.Problem
	}
	l := h.Load()
	out.Slices, out.Epics = l.TakenIDs(), l.EpicNumbers()
	sections, read := h.ReadSections(ctx)
	out.SectionsRead = read
	addPrinciples := func(items []rules.Principle) {
		for _, p := range items {
			if principleIDRE.MatchString(p.ID) {
				out.Principles = append(out.Principles, number(p.ID))
			}
		}
	}
	addNeeds := func(items []rules.Need) {
		for _, n := range items {
			if needIDRE.MatchString(n.NeedID) {
				out.Needs = append(out.Needs, number(n.NeedID))
			}
		}
	}
	if l.Principles != nil && len(l.Principles.Published) > 0 {
		var items []rules.Principle
		if jsonUnmarshal(l.Principles.Published, &items) == nil {
			addPrinciples(items)
		}
	}
	if l.Needs != nil && len(l.Needs.Published) > 0 {
		var items []rules.Need
		if jsonUnmarshal(l.Needs.Published, &items) == nil {
			addNeeds(items)
		}
	}
	for _, seen := range []*handoff.SeenSet{l.Seen.Principles, l.Seen.Needs, sections["principles"], sections["needs"]} {
		if seen != nil {
			addPrinciples(seen.Principles)
			addNeeds(seen.Needs)
		}
	}
	if ideas, err := s.shaping().Ideas(); err == nil {
		for _, row := range ideas.LoadLedger().Seen.Issues {
			if row != nil && shape.IdeaIDRE.MatchString(row.IdeaID) {
				out.Ideas = append(out.Ideas, number(row.IdeaID))
			}
		}
	}
	if repository, _ := h.Reachable(ctx); repository != "" {
		listed, _, f := tracker.ListAll(ctx, h.GitHub, repository, rules.ShapeIdeaLabel)
		if f == nil {
			out.IdeasListed = true
			for _, item := range listed {
				if marker := rules.ParseShapeBody(item.Body); marker != nil && shape.IdeaIDRE.MatchString(marker.IdeaID) {
					out.Ideas = append(out.Ideas, number(marker.IdeaID))
				}
			}
		}
	}
	return out, nil
}

// sharedSliceIDs is the slice numbers the ticket station and origin's main hold (an outside need), as numbers.
func sharedSliceIDs(c *cli.Call, needs Needs) ([]int, []string, bool) {
	if needs.SharedSliceIDs == nil {
		return nil, []string{"The slice numbers on the shared main branch and the tickets were not read."}, false
	}
	ids, notes, originRead := needs.SharedSliceIDs(c)
	out := make([]int, 0, len(ids))
	for n := range ids {
		out = append(out, n)
	}
	return out, notes, originRead
}

// mainRef is the shared remote's main branch as this copy last fetched it (refs/remotes/origin/HEAD, else
// origin/main). Read only. 0.38.1: project_export._main_ref.
func (s *Studio) mainRef(ctx context.Context) string {
	head, _ := gitx.At(s.Project).Out(ctx, "symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD")
	if mainRefRE.MatchString(head) {
		return head
	}
	return "origin/main"
}

// picture is a design mock's picture for a slice saved as an issue: the copy in this workspace when there is one
// (the draft's mocks, or its ready folder), else the file committed at product/ready/SLICE-NNN/mocks/ on the main
// branch, read with Git without touching the checkout. nil when there is none; the caller checks it against the
// approved hash. 0.38.1: project_export._picture.
func (s *Studio) picture(ctx context.Context, ref, sliceID, name string) []byte {
	for _, path := range []string{s.draftPath("product/mocks/" + sliceID + "/" + name), s.draftPath("product/ready/" + sliceID + "/mocks/" + name)} {
		if isFile(path) && !isLink(path) {
			data, err := readLimited(path, rules.MockMaxBytes+1)
			if err == nil {
				return data
			}
		}
	}
	where := ref + ":product/ready/" + sliceID + "/mocks/" + name
	size, err := gitx.At(s.Project).Out(ctx, "cat-file", "-s", where)
	if err != nil {
		return nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(size))
	if err != nil || n > rules.MockMaxBytes {
		return nil
	}
	data, err := gitx.At(s.Project).Raw(ctx, "cat-file", "blob", where)
	if err != nil {
		return nil
	}
	return []byte(data)
}

// mocksOnMain reports whether every design mock a slice issue carries is on the main branch of this copy (or in this
// workspace), as approved. Read from Git alone. 0.38.1: join.waiting_for_mocks' check.
func (s *Studio) mocksOnMain(ctx context.Context, sliceID string, items []rules.Mock) bool {
	ref := s.mainRef(ctx)
	for _, m := range items {
		data := s.picture(ctx, ref, sliceID, rules.MockFileName(m))
		if data == nil || rules.CheckMockFile(m, data) != "" {
			return false
		}
	}
	return true
}

var (
	principleIDRE = regexpOf(`^PP-[0-9]+$`)
	needIDRE      = regexpOf(`^TN-[0-9]+$`)
	mainRefRE     = regexpOf(`^[A-Za-z0-9._/-]{1,200}$`)
)

// readLimited is at most limit bytes of a file.
func readLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

// structural is the structural problems of a draft workspace (the project's own, or a folder an archive's records
// were written to for checking); none when it is valid. 0.38.1: product.validate_workspace(draft)["errors"].
func structural(draft string) []string { return product.Validate(draft).Errors }

// checkIdea is an idea record's problems against the form Shape writes. 0.38.1: shape.record_problems.
func checkIdea(record jsontext.Value) []string {
	var idea shape.Idea
	if err := store.Unmarshal(record, &idea); err != nil {
		return []string{"it is not in the form Product Studio writes"}
	}
	return idea.Problems()
}

// saveSet writes the project-wide principles ("principles") or technical needs ("needs") whole, then checks the
// workspace: a new structural problem puts the file back and refuses with what named. 0.38.1:
// Studio.save_product_file.
func (s *Studio) saveSet(kind string, record obj, what string) error {
	m, err := s.memory()
	if err != nil {
		return err
	}
	if kind == "principles" {
		var set product.Principles
		if err := store.Unmarshal(canonical(record), &set); err != nil {
			return err
		}
		return m.Commit(what, func(tx *product.Tx) error { return tx.PutPrinciples(set.Principles) })
	}
	var set product.Needs
	if err := store.Unmarshal(canonical(record), &set); err != nil {
		return err
	}
	return m.Commit(what, func(tx *product.Tx) error { return tx.PutNeeds(set.Needs, set.None) })
}
