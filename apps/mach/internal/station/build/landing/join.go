package landing

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"mach/internal/num"
	"mach/internal/refusal"
	"mach/internal/station/build/core"
)

// ---------------------------------------------------------------- recognising an earlier join

// Earlier is what an earlier join that moved the ticket's branch landed, and the commit it landed on.
type Earlier struct {
	Landed []Landed
	Base   string
}

// AlreadyLanded recognises a ticket's branch an earlier join fast-forwarded and then stopped before it finished: its
// last commits are one copy of each lane commit, in order (same change and message, one parent each), on the fork
// point or on a commit after it (an earlier join that landed on a branch that had moved). nil when they are not.
func (l *Lander) AlreadyLanded(ctx context.Context, checkout, fork string, commits []string) (*Earlier, error) {
	if len(commits) == 0 {
		return nil, nil
	}
	out, err := l.ok(ctx, checkout, "git-failed", "Git could not read the ticket's branch", "rev-list", "--first-parent", "-n", strconv.Itoa(len(commits)), "HEAD")
	if err != nil {
		return nil, err
	}
	since := strings.Fields(out)
	slices.Reverse(since)
	if len(since) != len(commits) {
		return nil, nil
	}
	first, err := l.parents(ctx, checkout, since[0])
	if err != nil || len(first) != 1 {
		return nil, err
	}
	base, previous := first[0], first[0]
	if fork != "" {
		forkSha, err := l.commit(ctx, checkout, fork)
		if err != nil {
			return nil, err
		}
		if base != forkSha && !l.git(ctx, checkout, "merge-base", "--is-ancestor", fork, base).OK() {
			return nil, nil
		}
	}
	var landed []Landed
	for i, made := range since {
		sha, err := l.commit(ctx, checkout, commits[i])
		if err != nil {
			return nil, err
		}
		parents, err := l.parents(ctx, checkout, made)
		if err != nil {
			return nil, err
		}
		if !slices.Equal(parents, []string{previous}) {
			return nil, nil
		}
		pid, err := l.PatchID(ctx, checkout, made)
		if err != nil {
			return nil, err
		}
		want, err := l.PatchID(ctx, checkout, sha)
		if err != nil {
			return nil, err
		}
		same, err := l.sameMessage(ctx, checkout, made, sha)
		if err != nil {
			return nil, err
		}
		if pid != want || !same {
			return nil, nil
		}
		landed = append(landed, Landed{LaneCommit: sha, Commit: made, PatchID: orNull(pid)})
		previous = made
	}
	return &Earlier{Landed: landed, Base: base}, nil
}

// trailingCopies is how many of the branch's last commits are copies of lane commits (same change and message): what
// an earlier join landed on top of a branch that had moved. Only the commits below them were made on the branch some
// other way.
func (l *Lander) trailingCopies(ctx context.Context, checkout string, commits []string) (int, error) {
	type copyOf struct{ patch, message string }
	wanted := map[copyOf]bool{}
	read := func(sha string) (copyOf, error) {
		pid, err := l.PatchID(ctx, checkout, sha)
		if err != nil {
			return copyOf{}, err
		}
		msg, err := l.message(ctx, checkout, sha)
		return copyOf{pid, msg}, err
	}
	for _, sha := range commits {
		c, err := read(sha)
		if err != nil {
			return 0, err
		}
		wanted[c] = true
	}
	count, rev := 0, "HEAD"
	for count < len(commits) {
		sha := strings.TrimSpace(l.git(ctx, checkout, "rev-parse", "--verify", "-q", rev+"^{commit}").Stdout)
		if sha == "" {
			break
		}
		parents, err := l.parents(ctx, checkout, sha)
		if err != nil {
			return 0, err
		}
		if len(parents) != 1 {
			break
		}
		c, err := read(sha)
		if err != nil {
			return 0, err
		}
		if !wanted[c] {
			break
		}
		count++
		rev = sha + "^"
	}
	return count, nil
}

// ---------------------------------------------------------------- what a failing suite names

var (
	unittestFailRE = regexp.MustCompile(`(?m)^(?:FAIL|ERROR): (\S+) \(([\w.]+)\)`)
	pytestFailRE   = regexp.MustCompile(`(?m)^(?:FAILED|ERROR) ([\w./-]+\.py)(?:::(\S+))?`)
)

// FailingTests are the failing tests a unittest or pytest run names, as it names them, each once.
func FailingTests(output string) []string {
	var found []string
	// unittest names a test "test_x (module.Class)" before Python 3.11 and "test_x (module.Class.test_x)" from it.
	for _, m := range unittestFailRE.FindAllStringSubmatch(output, -1) {
		if strings.HasSuffix(m[2], "."+m[1]) {
			found = append(found, m[2])
		} else {
			found = append(found, m[2]+"."+m[1])
		}
	}
	for _, m := range pytestFailRE.FindAllStringSubmatch(output, -1) {
		if m[2] != "" {
			found = append(found, m[1]+"::"+m[2])
		} else {
			found = append(found, m[1])
		}
	}
	out := []string{}
	for _, f := range found {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// occurs reports whether needle stands in haystack not preceded by a word character or a dot, and followed by what
// after accepts (it gets the rest of the text).
func occurs(haystack, needle string, after func(rest string) bool) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if !strings.HasPrefix(haystack[i:], needle) {
			continue
		}
		before, _ := utf8.DecodeLastRuneInString(haystack[:i])
		if (i == 0 || !isWord(before) && before != '.') && after(haystack[i+len(needle):]) {
			return true
		}
	}
	return false
}

// namedIn reports whether a lane's file is named in what the failing suite said.
func namedIn(name, haystack string) bool {
	stem := strings.TrimSuffix(name, ".py")
	dotted := strings.ReplaceAll(stem, "/", ".")
	notWord := func(rest string) bool {
		r, _ := utf8.DecodeRuneInString(rest)
		return rest == "" || !isWord(r)
	}
	if strings.Contains(haystack, name) || dotted != stem && strings.Contains(haystack, dotted) || dotted == stem && occurs(haystack, stem, notWord) {
		return true
	}
	// A test module run from inside its folder (`unittest discover -s tests`, or pytest's rootdir in it) is named
	// without the folder: tests/test_x.py fails as "test_x.T.test_a". Match the module by the end of its dotted path,
	// only for a test module's name, so that an ordinary word in the output never names a lane's file.
	parts := strings.Split(dotted, ".")
	last := parts[len(parts)-1]
	if !strings.HasSuffix(name, ".py") || !(strings.HasPrefix(last, "test") || strings.HasSuffix(last, "_test")) {
		return false
	}
	ends := func(rest string) bool {
		r, _ := utf8.DecodeRuneInString(rest)
		return rest == "" || r == '.' || strings.HasPrefix(rest, "::") || unicode.IsSpace(r)
	}
	for i := 1; i < len(parts); i++ {
		if occurs(haystack, strings.Join(parts[i:], "."), ends) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- the whole join, section 8.1

// Task is one task of the lanes part as the join takes it: its lane, and its lane commit ("" for a task done without
// a commit).
type Task struct {
	Task       string `json:"task"`
	Lane       string `json:"lane"`
	LaneCommit string `json:"lane_commit"`
}

// Join is what JoinLanes is given.
type Join struct {
	Project    string // where the Git that holds the lane branches runs (the ticket's Git home)
	Checkout   string // the ticket's own working copy, whose branch is moved
	JoinRepo   string // where the join's working copy is made
	JoinBranch string // under mach-lane/
	Fork       string // the commit every lane started from
	// Tasks are every task of the lanes part, in plan order; the lanes' order is the order of their first task.
	Tasks []Task
	// TestFiles are each lane's frozen test files.
	TestFiles map[string][]string
	// RunSuite runs the whole suite in a folder (0.38.1: the station's run_suite_to_pass, with the join's setup). A
	// *landing.Error or a *refusal.Refusal it returns (a setup that fails, a command that cannot run, the time limit)
	// stops the join as a refusal under its code, with nothing landed; another error is a fault.
	RunSuite func(ctx context.Context, folder string) (*core.Result, error)
	// LaneFolders and LaneBranches are each lane's working copy and branch: checked (a lane branch must end at its last
	// recorded commit) and removed after a finished landing.
	LaneFolders, LaneBranches map[string]string
	// MoveOnRed moves the ticket's branch to the landed tip even when the joined suite fails (as the design's 8.3
	// words it; the build station does); false leaves it where it was and keeps the join's working copy for the fix.
	MoveOnRed bool
	// KeepRef names the ref (under refs/mach/) a set-aside lane's tip is kept under before its branch is removed; nil,
	// or a ref that cannot be made, keeps the lane's branch instead.
	KeepRef func(lane string) string
}

// Join statuses.
const (
	Joined      = "JOINED"
	Interaction = "INTERACTION"
	Refused     = "REFUSED"
)

// Result is what a join did, kept by the build station as build.json's lanes.join.
type Result struct {
	Status             string             `json:"status"` // Joined, Interaction or Refused
	Fork               string             `json:"fork"`
	Base               *string            `json:"base"`
	Tip                *string            `json:"tip"`
	BranchMoved        bool               `json:"branch_moved"`
	TicketHead         *string            `json:"ticket_head"`
	Lanes              []string           `json:"lanes"`
	Landed             []Landed           `json:"landed"`
	SetAside           []SetAside         `json:"set_aside"`
	TasksWithoutCommit []string           `json:"tasks_without_commit"`
	Suite              *Suite             `json:"suite"`
	Interaction        *Interacted        `json:"interaction"`
	Refused            *Refusal           `json:"refused"`
	Resumed            bool               `json:"resumed"`
	MovedBranch        *MovedBranch       `json:"moved_branch"`
	Removed            []string           `json:"removed"`
	Left               []string           `json:"left"`
	Seconds            map[string]float64 `json:"seconds"` // check, land, suite, fast_forward, cleanup
}

// SetAside is a lane that did not land, and why; its work is kept.
type SetAside struct {
	Lane        string    `json:"lane"`
	Tasks       []string  `json:"tasks"`
	LaneCommits []string  `json:"lane_commits"`
	Because     []Because `json:"because"`
	Tip         *string   `json:"tip"`     // the lane's tip, where it had one
	KeptAs      *string   `json:"kept_as"` // the ref its tip is kept under; nil when its branch is kept instead
}

// Because is one reason a lane was set aside. Which fields are set depends on Why: other and file for a clash with an
// earlier lane; file and commits for branch-moved; commit and detail for lane-history and did-not-apply; commits and
// detail for unrecorded-commits.
type Because struct {
	Why     string   `json:"why"`
	Other   string   `json:"other,omitzero"`
	File    string   `json:"file,omitzero"`
	Commit  string   `json:"commit,omitzero"`
	Commits []string `json:"commits,omitzero"`
	Detail  string   `json:"detail,omitzero"`
}

// Suite is the whole suite's run on the landed tip.
type Suite struct {
	Command    string  `json:"command"`
	ExitCode   int     `json:"exit_code"`
	Passed     bool    `json:"passed"`
	Seconds    float64 `json:"seconds"`
	OutputTail string  `json:"output_tail"`
	Scope      string  `json:"scope"`  // "whole suite"
	RanOn      string  `json:"ran_on"` // the commit it ran on
	Where      string  `json:"where"`  // "join worktree" or "cell checkout"
}

// Interacted is what the joined suite's failure says (8.3): the failing tests, the lanes whose files they name, and the
// files a fix may change (every file the landed lanes changed that is no lane's test file).
type Interacted struct {
	Failing    []string    `json:"failing"`
	LanesNamed []LaneNamed `json:"lanes_named"`
	Lanes      []string    `json:"lanes"`
	FixFiles   []string    `json:"fix_files"`
	OutputTail string      `json:"output_tail"`
}

// LaneNamed is a landed lane whose files the failing tests name.
type LaneNamed struct {
	Lane  string   `json:"lane"`
	Files []string `json:"files"`
}

// Refusal is why a join landed nothing, under 0.38.1's landing codes.
type Refusal struct {
	Code   string  `json:"code"`
	Reason string  `json:"reason"`
	Commit *string `json:"commit"`
}

// MovedBranch is the commits made on the ticket's branch while the lanes were open, and the files they changed.
type MovedBranch struct {
	From    string   `json:"from"`
	To      string   `json:"to"`
	Commits []string `json:"commits"`
	Files   []string `json:"files"`
}

type joining struct {
	*Lander
	ctx     context.Context
	j       Join
	r       *Result
	order   []string
	byLane  map[string][]string
	aside   map[string]*SetAside
	tips    map[string]string
	started time.Time
}

func (s *joining) refuse(err *Error) *Result {
	s.r.Status, s.r.SetAside = Refused, []SetAside{}
	s.r.Refused = &Refusal{Code: err.Code, Reason: err.Message, Commit: orNull(err.Commit)}
	s.r.Left = append(append([]string{}, err.Left...), s.r.Left...)
	s.r.TicketHead = nil
	if head := s.git(s.ctx, s.j.Checkout, "rev-parse", "HEAD"); head.OK() {
		s.r.TicketHead = orNull(strings.TrimSpace(head.Stdout))
	}
	return s.r
}

func (s *joining) now() time.Time {
	if s.Clock == nil {
		return time.Time{}
	}
	return s.Clock()
}

func (s *joining) timed(name string, started time.Time) {
	s.r.Seconds[name] = num.Round(s.now().Sub(started).Seconds(), 1)
}

func (s *joining) setAside(lane string, because ...Because) {
	if item, ok := s.aside[lane]; ok {
		item.Because = append(item.Because, because...)
		return
	}
	item := &SetAside{Lane: lane, Tasks: []string{}, LaneCommits: slices.Clone(s.byLane[lane]), Because: because}
	for _, t := range s.j.Tasks {
		if t.Lane == lane {
			item.Tasks = append(item.Tasks, t.Task)
		}
	}
	s.aside[lane] = item
}

func (s *joining) kept() []string {
	var out []string
	for _, lane := range s.order {
		if _, gone := s.aside[lane]; !gone {
			out = append(out, lane)
		}
	}
	return out
}

// landingOrder sets aside the lanes that clash with an earlier one, then lists the kept lanes' commits in plan order.
func (s *joining) landingOrder() ([]string, error) {
	var work []LaneWork
	for _, lane := range s.kept() {
		work = append(work, LaneWork{Lane: lane, Commits: s.byLane[lane]})
	}
	clashes, err := s.Overlaps(s.ctx, s.j.Project, s.j.Fork, work, s.j.TestFiles)
	if err != nil {
		return nil, err
	}
	for _, c := range clashes {
		s.setAside(c.Lane, Because{Why: c.Why, Other: c.Other, File: c.File})
	}
	var out []string
	for _, t := range s.j.Tasks {
		if _, gone := s.aside[t.Lane]; gone || t.LaneCommit == "" {
			continue
		}
		sha, err := s.commit(s.ctx, s.j.Project, t.LaneCommit)
		if err != nil {
			return nil, err
		}
		out = append(out, sha)
	}
	return out, nil
}

// JoinLanes brings the lanes together, section 8.1: check, land in the join's working copy, run the whole suite there,
// move the ticket's branch, clean up. It never fails for what landing found: a refusal is a Result whose Status is
// Refused, with the ticket's branch unchanged. The error is only for RunSuite's faults.
//
// A lane that cannot land as it is never stops the join: it is set aside, its tasks to be built again on the ticket's
// branch one at a time, and its work is kept. A ticket's branch that moved while the lanes were open (a person
// committed in the ticket's working copy) is not undone: the lanes land on its head, and MovedBranch names the commits
// and files that were there.
func (l *Lander) JoinLanes(ctx context.Context, j Join) (*Result, error) {
	s := &joining{Lander: l, ctx: ctx, j: j, byLane: map[string][]string{}, aside: map[string]*SetAside{}, tips: map[string]string{}}
	for _, t := range j.Tasks {
		if _, seen := s.byLane[t.Lane]; !seen {
			s.order = append(s.order, t.Lane)
			s.byLane[t.Lane] = []string{}
		}
		if t.LaneCommit != "" {
			s.byLane[t.Lane] = append(s.byLane[t.Lane], t.LaneCommit)
		}
	}
	s.r = &Result{Status: Refused, Fork: j.Fork, Lanes: s.order, Landed: []Landed{}, SetAside: []SetAside{}, TasksWithoutCommit: []string{},
		Removed: []string{}, Left: []string{}, Seconds: map[string]float64{}}
	if s.r.Lanes == nil {
		s.r.Lanes = []string{}
	}
	landed, tip, where, head, err := s.land()
	if err != nil {
		if e := AsError(err); e != nil {
			return s.refuse(e), nil
		}
		return nil, err
	}
	if landed == nil {
		return s.r, nil // refused inside land
	}
	s.r.SetAside = []SetAside{}
	for _, lane := range s.order {
		if item, ok := s.aside[lane]; ok {
			s.r.SetAside = append(s.r.SetAside, *item)
		}
	}

	// 8.1 step 3: the whole suite on the landed tip. Anything that stops here leaves the ticket's branch where it was.
	if done, err := s.suite(landed, tip, where, head); done || err != nil {
		return s.r, err
	}
	s.r.TicketHead = nil
	if now, err := s.commit(ctx, j.Checkout, "HEAD"); err == nil {
		s.r.TicketHead = &now
	}
	s.r.BranchMoved = s.r.TicketHead != nil && *s.r.TicketHead == tip && len(landed) > 0
	if s.r.Status != Interaction {
		s.r.Status = Joined
	}
	s.cleanUp(tip)
	return s.r, nil
}

// land is the check and the landing: what landed, the tip, where the suite runs, and the ticket's head before. A nil
// landed with no error means the join was refused (s.r says why).
func (s *joining) land() (landed []Landed, tip, where, head string, err error) {
	ctx, j := s.ctx, s.j
	fork, err := s.commit(ctx, j.Project, j.Fork)
	if err != nil {
		return nil, "", "", "", err
	}
	s.j.Fork, s.r.Fork = fork, fork
	if len(s.order) < 2 || slices.Contains(s.order, "") {
		s.refuse(fail("one-lane", "Lanes are joined only when two or more were opened and every task names its lane; "+
			"with one lane the build stays in order on the ticket's branch, and there is nothing to land."))
		return nil, "", "", "", nil
	}
	started := s.now()
	// Each lane's commits must be a chain from the fork point, in its tasks' order, with nothing else on its branch. A
	// lane that is not is set aside (its work kept), never a reason to stop: its tasks are built again on the ticket's
	// branch.
	for _, lane := range s.order {
		previous := fork
		var problem *Because
		for _, rev := range s.byLane[lane] {
			done := s.git(ctx, j.Project, "rev-parse", "--verify", "-q", rev+"^{commit}")
			sha := strings.TrimSpace(done.Stdout)
			if !done.OK() || !shaRE.MatchString(sha) {
				problem = &Because{Why: LaneHistory, Commit: rev, Detail: short(rev) + " is not a commit in this repository"}
				break
			}
			parents, err := s.parents(ctx, j.Project, sha)
			if err != nil {
				return nil, "", "", "", err
			}
			if !slices.Equal(parents, []string{previous}) {
				problem = &Because{Why: LaneHistory, Commit: sha, Detail: fmt.Sprintf("%s does not follow %s", short(sha), short(previous))}
				break
			}
			previous = sha
		}
		branch := j.LaneBranches[lane]
		branchTip := ""
		if branch != "" {
			branchTip = strings.TrimSpace(s.git(ctx, j.Project, "rev-parse", "--verify", "-q", "refs/heads/"+branch).Stdout)
		}
		s.tips[lane] = branchTip
		if problem == nil && branchTip != "" && branchTip != previous {
			problem = &Because{Why: Unrecorded, Commits: strings.Fields(s.git(ctx, j.Project, "rev-list", previous+".."+branchTip).Stdout),
				Detail: fmt.Sprintf("its branch %s is at %s, not at its last task's commit %s", branch, short(branchTip), short(previous))}
		}
		if problem != nil {
			s.setAside(lane, *problem)
		}
	}
	s.timed("check", started)

	if head, err = s.commit(ctx, j.Checkout, "HEAD"); err != nil {
		return nil, "", "", "", err
	}
	if len(s.dirty(ctx, j.Checkout, false)) > 0 {
		s.refuse(fail("cell-dirty", "The ticket's own checkout has uncommitted changes to tracked files, so nothing was landed."))
		return nil, "", "", "", nil
	}

	var earlier *Earlier
	base := fork
	if head != fork {
		// An earlier join that moved the branch and stopped before it finished, on the fork point or on a moved branch.
		candidates, err := s.landingOrder()
		if err != nil {
			return nil, "", "", "", err
		}
		if earlier, err = s.AlreadyLanded(ctx, j.Checkout, fork, candidates); err != nil {
			return nil, "", "", "", err
		}
		if earlier == nil {
			if earlier, base, err = s.onMovedBranch(fork, head, candidates); err != nil {
				return nil, "", "", "", err
			}
		}
	}
	commits, err := s.landingOrder()
	if err != nil {
		return nil, "", "", "", err
	}
	taskOf := map[string]Task{}
	for _, t := range j.Tasks {
		if _, gone := s.aside[t.Lane]; gone || t.LaneCommit == "" {
			continue
		}
		sha, err := s.commit(ctx, j.Project, t.LaneCommit)
		if err != nil {
			return nil, "", "", "", err
		}
		taskOf[sha] = t
	}
	if earlier != nil { // an earlier join moved the branch and stopped before it finished: finish it
		s.r.Resumed = true
		landed, tip, where, base = earlier.Landed, head, j.Checkout, earlier.Base
	} else {
		started := s.now()
		for {
			landed, tip, err = s.Land(ctx, j.Project, j.JoinRepo, j.JoinBranch, base, commits)
			if err == nil {
				break
			}
			// A lane commit that does not apply, or does not land as exactly itself: that lane is set aside, and the
			// others land.
			e := AsError(err)
			if e == nil {
				return nil, "", "", "", err
			}
			lane := taskOf[e.Commit].Lane
			if e.Code != "cherry-pick-failed" && e.Code != "patch-id-mismatch" || lane == "" || len(e.Left) > 0 {
				return nil, "", "", "", err
			}
			detail := e.Message
			if r := []rune(detail); len(r) > 600 {
				detail = string(r[:600])
			}
			s.setAside(lane, Because{Why: DidNotApply, Commit: e.Commit, Detail: detail})
			var still []string
			for _, sha := range commits {
				if _, gone := s.aside[taskOf[sha].Lane]; !gone {
					still = append(still, sha)
				}
			}
			commits = still
		}
		s.timed("land", started)
		where = j.JoinRepo
	}
	s.r.Base, s.r.Tip = &base, &tip
	s.r.Landed = []Landed{}
	for _, item := range landed {
		t := taskOf[item.LaneCommit]
		item.Task, item.Lane = t.Task, t.Lane
		s.r.Landed = append(s.r.Landed, item)
	}
	for _, t := range j.Tasks {
		if _, gone := s.aside[t.Lane]; !gone && t.LaneCommit == "" {
			s.r.TasksWithoutCommit = append(s.r.TasksWithoutCommit, t.Task)
		}
	}
	return s.r.Landed, tip, where, head, nil
}

// onMovedBranch reads a ticket's branch that moved while the lanes were open: the base the lanes land on (below any
// copies an earlier join landed on top of it), and the lanes that changed a file those commits changed, set aside. When
// the copies on top are exactly this join's, it is an earlier join to finish.
func (s *joining) onMovedBranch(fork, head string, candidates []string) (*Earlier, string, error) {
	ctx, j := s.ctx, s.j
	copies := 0
	if len(candidates) > 0 {
		var err error
		if copies, err = s.trailingCopies(ctx, j.Checkout, candidates); err != nil {
			return nil, "", err
		}
	}
	base := head
	if copies > 0 {
		var err error
		if base, err = s.commit(ctx, j.Checkout, fmt.Sprintf("HEAD~%d", copies)); err != nil {
			return nil, "", err
		}
	}
	out, err := s.ok(ctx, j.Checkout, "git-failed", "Git could not compare the ticket's branch with the fork point", "diff", "--name-only", "--no-renames", fork, base)
	if err != nil {
		return nil, "", err
	}
	var movedFiles []string
	for _, name := range strings.Split(out, "\n") {
		if name != "" {
			movedFiles = append(movedFiles, name)
		}
	}
	slices.Sort(movedFiles)
	list, err := s.ok(ctx, j.Checkout, "git-failed", "Git could not read the ticket's branch", "rev-list", "--reverse", fork+".."+base)
	if err != nil {
		return nil, "", err
	}
	movedCommits := strings.Fields(list)
	if base != fork {
		if movedFiles == nil {
			movedFiles = []string{}
		}
		s.r.MovedBranch = &MovedBranch{From: fork, To: base, Commits: movedCommits, Files: movedFiles}
		for _, lane := range s.kept() {
			var files []string
			for _, rev := range s.byLane[lane] {
				names, err := s.ChangedBy(ctx, j.Project, rev)
				if err != nil {
					return nil, "", err
				}
				files = append(files, names...)
			}
			slices.Sort(files)
			files = slices.Compact(files)
			hit := map[string]bool{}
			for _, name := range files {
				if slices.Contains(movedFiles, name) {
					hit[name] = true
				}
			}
			for _, u := range Unrepresentable(files, movedFiles) {
				hit[u.File] = true
			}
			if len(hit) > 0 {
				var because []Because
				for _, name := range sortedKeys(hit) {
					because = append(because, Because{Why: BranchMoved, File: name, Commits: movedCommits})
				}
				s.setAside(lane, because...)
			}
		}
	}
	if copies == 0 {
		return nil, base, nil
	}
	order, err := s.landingOrder()
	if err != nil {
		return nil, "", err
	}
	earlier, err := s.AlreadyLanded(ctx, j.Checkout, fork, order)
	if err != nil {
		return nil, "", err
	}
	if earlier == nil { // the copies on top are not exactly this join's: land on the head, as on any moved branch
		base = head
		if s.r.MovedBranch == nil {
			s.r.MovedBranch = &MovedBranch{Commits: []string{}, Files: []string{}}
		}
		s.r.MovedBranch.To = head
	}
	return earlier, base, nil
}

// suite runs the whole suite on the landed tip and, unless it failed and the branch stays, moves the ticket's branch.
// done is true when the join ends here (refused, or left red).
func (s *joining) suite(landed []Landed, tip, where, head string) (done bool, err error) {
	ctx, j := s.ctx, s.j
	stop := func(e *Error) (bool, error) {
		var left []string
		if where == j.JoinRepo {
			left = s.undoJoin(ctx, j.Project, j.JoinRepo, j.JoinBranch)
		}
		e.Left = append(left, e.Left...)
		s.refuse(e)
		return true, nil
	}
	started := s.now()
	run, err := j.RunSuite(ctx, where)
	if err != nil {
		if e := AsError(err); e != nil {
			return stop(e)
		}
		if r, ok := refusal.As(err); ok {
			return stop(&Error{Code: r.Code, Message: r.Error()})
		}
		return true, err
	}
	s.timed("suite", started)
	ranOn := strings.TrimSpace(s.git(ctx, where, "rev-parse", "HEAD").Stdout)
	place := "cell checkout"
	if where == j.JoinRepo {
		place = "join worktree"
	}
	s.r.Suite = &Suite{Command: run.Command, ExitCode: run.ExitCode, Passed: run.Passed, Seconds: run.Seconds, OutputTail: run.OutputTail,
		Scope: "whole suite", RanOn: ranOn, Where: place}
	if ranOn != tip {
		return stop(fail("suite-moved-head", "The test command changed the checked-out commit (%s, not %s), so its result is not a run of the landed work. "+
			"Nothing was landed.", short(ranOn), short(tip)))
	}
	if !run.Passed {
		s.r.Status = Interaction
		if s.r.Interaction, err = s.interaction(where, run, landed); err != nil {
			if e := AsError(err); e != nil {
				return stop(e)
			}
			return true, err
		}
		if !j.MoveOnRed {
			s.r.TicketHead = &head
			s.r.BranchMoved = head == tip && len(landed) > 0
			return true, nil
		}
	}
	if where == j.JoinRepo { // 8.1 step 4: move the ticket's branch in one step
		started := s.now()
		if err := s.FastForward(ctx, j.Checkout, tip); err != nil {
			if e := AsError(err); e != nil {
				return stop(e)
			}
			return true, err
		}
		s.timed("fast_forward", started)
	}
	return false, nil
}

// interaction is what the joined suite's failure says (8.3). Nothing is guessed beyond that.
func (s *joining) interaction(where string, run *core.Result, landed []Landed) (*Interacted, error) {
	output := run.Output
	if output == "" {
		output = run.OutputTail
	}
	failing := FailingTests(output)
	haystack := strings.Join(failing, "\n")
	if haystack == "" {
		haystack = output
	}
	kept := s.kept()
	changed := map[string]map[string]bool{}
	for _, lane := range kept {
		changed[lane] = map[string]bool{}
	}
	for _, item := range landed {
		names, err := s.ChangedBy(s.ctx, where, item.Commit)
		if err != nil {
			return nil, err
		}
		if changed[item.Lane] == nil {
			changed[item.Lane] = map[string]bool{}
		}
		for _, n := range names {
			changed[item.Lane][n] = true
		}
	}
	frozen := map[string]bool{}
	for _, lane := range s.order {
		for _, name := range s.j.TestFiles[lane] {
			frozen[name] = true
		}
	}
	out := &Interacted{Failing: failing, LanesNamed: []LaneNamed{}, Lanes: append([]string{}, kept...), FixFiles: []string{}, OutputTail: run.OutputTail}
	if out.OutputTail == "" {
		out.OutputTail = core.Excerpt(output, 3000)
	}
	every := map[string]bool{}
	for _, lane := range kept {
		var files []string
		for _, name := range sortedKeys(changed[lane]) {
			if namedIn(name, haystack) {
				files = append(files, name)
			}
		}
		if len(files) > 0 {
			out.LanesNamed = append(out.LanesNamed, LaneNamed{Lane: lane, Files: files})
		}
	}
	for _, files := range changed {
		for name := range files {
			if !frozen[name] {
				every[name] = true
			}
		}
	}
	out.FixFiles = append(out.FixFiles, sortedKeys(every)...)
	return out, nil
}

// cleanUp removes what the join made and the landed lanes, only now that every landed commit is on the ticket's branch.
// A landed lane's working copy or branch that still holds anything that has not landed stays, and is listed. A
// set-aside lane's tip is kept first under the station's own ref, so that removing its branch loses nothing; where that
// ref cannot be made, its branch is kept instead.
func (s *joining) cleanUp(tip string) {
	ctx, j := s.ctx, s.j
	started := s.now()
	left := []string{}
	var removableAside []string
	for i := range s.r.SetAside {
		item := &s.r.SetAside[i]
		lane := item.Lane
		laneTip := s.tips[lane]
		if laneTip == "" {
			for k := len(item.LaneCommits) - 1; k >= 0; k-- {
				if s.git(ctx, j.Project, "cat-file", "-e", item.LaneCommits[k]+"^{commit}").OK() {
					laneTip = item.LaneCommits[k]
					break
				}
			}
		}
		item.Tip, item.KeptAs = orNull(laneTip), nil
		if laneTip == "" {
			removableAside = append(removableAside, lane)
			continue
		}
		ref := ""
		if j.KeepRef != nil {
			ref = j.KeepRef(lane)
		}
		if strings.HasPrefix(ref, "refs/mach/") && s.git(ctx, j.Project, "update-ref", ref, laneTip).OK() {
			item.KeptAs = &ref
			removableAside = append(removableAside, lane)
		} else if branch, ok := j.LaneBranches[lane]; ok {
			left = append(left, fmt.Sprintf("the branch %s (lane %s was set aside; its work is kept on it)", branch, lane))
		}
	}
	pick := func(lanes []string) (folders, branches []string) {
		for _, lane := range lanes {
			if f, ok := j.LaneFolders[lane]; ok {
				folders = append(folders, f)
			}
			if b, ok := j.LaneBranches[lane]; ok {
				branches = append(branches, b)
			}
		}
		return folders, branches
	}
	steps := []struct {
		lanes    []string
		landedOn string
	}{{s.kept(), tip}, {removableAside, ""}}
	more, err := s.Remove(ctx, j.Project, []string{j.JoinRepo}, []string{j.JoinBranch}, "")
	left = append(left, more...)
	for _, step := range steps {
		if err != nil {
			break
		}
		folders, branches := pick(step.lanes)
		more, err = s.Remove(ctx, j.Project, folders, branches, step.landedOn)
		left = append(left, more...)
	}
	if err != nil {
		left = append(left, "cleanup stopped: "+err.Error())
	}
	s.timed("cleanup", started)
	s.r.Left = left
	s.r.Removed = []string{}
	allFolders, allBranches := pick(s.order)
	for _, folder := range append([]string{j.JoinRepo}, allFolders...) {
		if registered, _ := s.registeredAs(ctx, j.Project, folder); !exists(folder) && !registered {
			s.r.Removed = append(s.r.Removed, folder)
		}
	}
	for _, branch := range append([]string{j.JoinBranch}, allBranches...) {
		if !s.branchExists(ctx, j.Project, branch) {
			s.r.Removed = append(s.r.Removed, branch)
		}
	}
}

// JoinLanes is the package's JoinLanes with git itself, workspace.Create and no timing.
func JoinLanes(ctx context.Context, j Join) (*Result, error) { return (&Lander{}).JoinLanes(ctx, j) }
