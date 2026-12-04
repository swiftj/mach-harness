package lanework

import (
	"fmt"
	workpkg "mach/internal/work"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/station/build/landing"
	"mach/internal/store"
	"mach/internal/workspace"
)

// HolderRE is a driver's holder token: 8 to 64 letters, digits, '-' or '_'.
var HolderRE = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// LanesOpenFlags are lanes-open's flags.
type LanesOpenFlags struct {
	Holder      string   // the driver's holder token the lanes are handed to
	Grant       *int     // how many builders the line grants this ticket now; nil for no grant
	TakeOver    bool     // a person named the ticket: lanes another holder's builder is at work in are taken over
	CarryOnFrom []string // holders of runs known to have ended, whose lanes this holder carries on
}

// OpenedLane is one lane handed out: where its builder works and how it is started.
type OpenedLane struct {
	Lane      string   `json:"lane"`
	Tasks     []string `json:"tasks"`
	Workdir   string   `json:"workdir"`
	Branch    string   `json:"branch"`
	AgentType string   `json:"agent_type"`
	Model     string   `json:"model"`
	Prompt    string   `json:"prompt"`
}

// LanesOpenAnswer is lanes-open's answer: OPEN with the lanes to start now, SEQUENTIAL when the plan is built one task
// at a time instead, NONE_LEFT when no lane is left to start.
type LanesOpenAnswer struct {
	Status    string       `json:"status"`
	Lanes     []OpenedLane `json:"lanes"`
	Why       string       `json:"why"`
	Fork      string       `json:"fork,omitzero"`
	MadeFresh []string     `json:"made_fresh,omitzero"`
	Recorded  string       `json:"recorded,omitzero"`
	Next      string       `json:"next,omitzero"`
}

// Words is the answer for a person.
func (a *LanesOpenAnswer) Words() string {
	var out []string
	switch a.Status {
	case "OPEN":
		out = append(out, a.Why)
		for _, l := range a.Lanes {
			out = append(out, fmt.Sprintf("  %s (%s) in %s, on %s", l.Lane, strings.Join(l.Tasks, ", "), l.Workdir, l.Branch))
		}
	default:
		out = append(out, a.Why)
	}
	if a.Next != "" {
		out = append(out, "Next: "+a.Next)
	}
	return strings.Join(out, "\n")
}

// LanesOpen makes any missing lane working copy and says which lanes to start now, within the places on this machine
// (design 6.2, 7.1, 7.5). The first call opens the lanes from the ticket's last commit, or decides the plan is built
// one task at a time (SEQUENTIAL: a suite that is not passing, or fewer than two places). A later call hands out the
// lanes left, takes over a lane on a person's word or once its builder is stale, and makes a lane's working copy again
// on its committed work. 0.38.1: build.py cmd_lanes_open.
func LanesOpen(b *core.Build, f LanesOpenFlags, h Hooks) (*LanesOpenAnswer, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	var answer *LanesOpenAnswer
	var gate map[string]any
	err := b.WithLanesLock(true, func() error {
		var err error
		answer, gate, err = lanesOpen(b, f, h)
		return err
	})
	if err != nil {
		return nil, err
	}
	if gate != nil {
		b.Gate("build.lanes-open", "pass", "", false, gate)
	}
	return answer, nil
}

func lanesOpen(b *core.Build, f LanesOpenFlags, h Hooks) (*LanesOpenAnswer, map[string]any, error) {
	l := Record(b)
	next := fmt.Sprintf("%s next %s", b.Command(), b.ID)
	switch {
	case l == nil:
		return &LanesOpenAnswer{Status: "NONE_LEFT", Lanes: []OpenedLane{}, Why: "This build has no lanes: its plan is built one task at a time.", Next: next}, nil, nil
	case l.State == "sequential":
		var d Decided
		restGetDecided(l, &d)
		return &LanesOpenAnswer{Status: "SEQUENTIAL", Lanes: []OpenedLane{}, Why: d.Why, Next: next}, nil, nil
	case l.State == "joined":
		return &LanesOpenAnswer{Status: "NONE_LEFT", Lanes: []OpenedLane{}, Why: "The lanes are joined.", Next: next}, nil, nil
	}
	if !HolderRE.MatchString(f.Holder) {
		return nil, nil, refusal.New("bad-holder", "--holder must be the driver's holder token: 8 to 64 letters, digits, '-' or '_'.")
	}
	if string(b.Info.Stage) != "building" || b.Record.Loop != 0 {
		return nil, nil, refusal.New("wrong-stage", "Lanes open only in a ticket's first build, never in a revision round.")
	}
	var before []string
	for _, t := range b.Record.Tasks {
		if slices.Contains(l.Plan.Before, t.ID) && !t.Done() {
			before = append(before, t.ID)
		}
	}
	if len(before) > 0 {
		return nil, nil, refusal.Newf("lanes-not-ready", "The tasks before the lanes are not done yet (%s).", strings.Join(before, ", ")).
			Then("The ticket's builder does them first: " + next)
	}
	if f.Grant != nil && *f.Grant < 0 {
		return nil, nil, refusal.New("bad-grant", "--grant must be a whole number, 0 or more.")
	}
	first := l.State == "planned"
	if first {
		if _, err := RecoverInterrupted(b, "lanes-open"); err != nil { // a task before the lanes whose step stopped before it was recorded
			return nil, nil, err
		}
		l = Record(b)
		if s := b.Record.Suite; s != "green" {
			// Not a stop for a person: a builder can make a suite pass. Lanes need a passing fork point, so the plan is built
			// one task at a time in the ticket's working copy instead, where the next step's gates see the suite as it is.
			why := fmt.Sprintf("The ticket's test suite is %s where the lanes would open, so no lane could start from a passing suite. The plan is "+
				"built one task at a time on the ticket's branch instead, as without lanes, and the ticket's builder makes the suite pass on the way: "+
				"%s names the step.", orWord(s, "unknown"), next)
			if s != "red" {
				why += " If the suite is not known because the test command is missing or wrong: " + core.SetCommandsHint(b.ID) + "."
			}
			a, err := goSequential(b, l, why, 0, Decided{Suite: orWord(s, "unknown"), Cause: "suite-not-green"})
			return a, nil, err
		}
		if dirty := b.ChangedFiles(); len(dirty) > 0 {
			return nil, nil, refusal.Newf("uncommitted-changes", "The ticket's working copy has uncommitted changes (%s), so the lanes cannot start from its "+
				"last commit. Nothing was opened.", strings.Join(dirty[:min(5, len(dirty))], ", ")).
				Then(fmt.Sprintf("Every change belongs to a task: if a task before the lanes needs them, run its step (%s); otherwise a person %s.",
					next, core.SetAsideHint(b.Work(), b.ID, "before the lanes")))
		}
	}
	fork := ""
	if l.Fork != nil {
		fork = *l.Fork
	}
	if fork == "" {
		fork = b.Head()
	}
	minutes := core.ClaimLimit(b.Config)
	now := b.Now()
	var held, done, madeFresh []string
	var candidates []*core.LaneEntry
	for i := range l.Lanes {
		entry := &l.Lanes[i]
		if slices.Contains([]string{"joined", "set-aside", "handed-back"}, entry.Status) {
			continue
		}
		lane, err := b.Lane(entry.Lane)
		if err != nil {
			return nil, nil, err
		}
		branch := branchOf(b, entry)
		if stale := notThisBuild(b, lane, entry, fork, branch); stale != "" {
			if err := makeLaneFresh(b, lane, entry, branch, stale); err != nil {
				return nil, nil, err
			}
			madeFresh = append(madeFresh, entry.Lane)
		} else if len(lane.Record.Tasks) > 0 && isDir(lane.Work()) {
			if _, err := RecoverInterrupted(lane, "lanes-open"); err != nil {
				return nil, nil, err
			}
		}
		holder := ""
		if lane.Record.Holder != nil {
			holder = *lane.Record.Holder
		}
		last := lane.Record.LastStepAt
		if last == "" {
			last = lane.Record.HandedAt
		}
		switch {
		case lane.Record.Status == "done":
			done = append(done, entry.Lane)
		case !emptyRecord(lane.Record) && holder != f.Holder && !f.TakeOver && !slices.Contains(f.CarryOnFrom, holder) && fresh(last, minutes, now):
			held = append(held, entry.Lane)
		default:
			candidates = append(candidates, entry)
		}
	}
	if len(candidates) == 0 {
		clearWaitingIfSet(l) // no lane is left that could start
		if len(held) > 0 {
			if err := b.Save(); err != nil {
				return nil, nil, err
			}
			return nil, nil, refusal.Newf("lane-held", "Every lane left (%s) is being built by another holder, whose builder called the station less than "+
				"factory.claim_minutes (%d) ago. This caller is not a person, so it starts no builder in them.", strings.Join(held, ", "), minutes).
				Then("A person who names the ticket takes them over at once (the Factory's lanes-start passes --take-over for a person).")
		}
		if err := b.Save(); err != nil {
			return nil, nil, err
		}
		return &LanesOpenAnswer{Status: "NONE_LEFT", Lanes: []OpenedLane{}, Why: fmt.Sprintf("Every lane is done (%s).", strings.Join(done, ", ")),
			Next: fmt.Sprintf("%s join %s", b.Command(), b.ID)}, nil, nil
	}
	// Counting the places other tickets use and recording this ticket's grant (its lanes handed out, which is what other
	// tickets count) are one step under one lock for the whole project, so two tickets opening lanes at once never
	// exceed the cap.
	var answer *LanesOpenAnswer
	var gate map[string]any
	err := b.WithBuildersLock(func() error {
		var err error
		answer, gate, err = handOut(b, l, f, h, first, fork, minutes, held, candidates, madeFresh)
		return err
	})
	return answer, gate, err
}

func handOut(b *core.Build, l *core.Lanes, f LanesOpenFlags, h Hooks, first bool, fork string, minutes int, held []string,
	candidates []*core.LaneEntry, madeFresh []string) (*LanesOpenAnswer, map[string]any, error) {
	used, others := OthersUsing(b, minutes)
	maxB, maxL := core.MaxBuilders(b.Config), core.MaxLanes(b.Config)
	free := maxB - used
	room := min(maxL, free)
	if f.Grant != nil {
		room = min(room, *f.Grant)
	}
	room -= len(held)
	limitedBy := fmt.Sprintf("build.max_lanes %d; factory.max_builders %d, of which other tickets use %d", maxL, maxB, used)
	if f.Grant != nil {
		limitedBy += fmt.Sprintf("; the line granted %d", *f.Grant)
	}
	if len(held) > 0 {
		limitedBy += fmt.Sprintf("; %d of this ticket's lanes are at work for another holder", len(held))
	}
	// The ticket's own place: a ticket whose lanes are open always keeps one builder at work, though other tickets hold
	// every place under factory.max_builders. So the machine runs at most one builder more than the cap, and only this
	// ticket's own one.
	ownPlace := room < 1 && len(held) == 0
	if ownPlace {
		room = 1
	}
	if first && min(room, len(candidates)) < 2 {
		why := fmt.Sprintf("Only %d builder(s) may run for this ticket now (%s), so its plan is built one task at a time on the ticket's branch, "+
			"as without lanes.", max(room, 0), limitedBy)
		a, err := goSequential(b, l, why, max(room, 0), Decided{FreePlaces: &free, Others: others, Cause: "no-free-places"})
		return a, nil, err
	}
	names := func(entries []*core.LaneEntry) []string {
		out := []string{}
		for _, e := range entries {
			out = append(out, e.Lane)
		}
		return out
	}
	if room < 1 {
		setWaiting(l, waitingRecord(b, l, names(candidates), 0, &counted{used, others}))
		if err := b.Save(); err != nil {
			return nil, nil, err
		}
		return nil, nil, refusal.Newf("no-free-place", "Every lane left that may start now waits for a place, and this ticket already has builders at work: "+
			"lane(s) %s, for another holder (%s). Nothing is lost.", strings.Join(held, ", "), limitedBy).Then("Ask again when one is done or a place is free.")
	}
	chosen := candidates[:min(room, len(candidates))]
	type made struct {
		lane      *core.Build
		branch    string
		newBranch bool
	}
	var madeNow []made
	type handed struct {
		entry   *core.LaneEntry
		lane    *core.Build
		branch  string
		seconds *float64
	}
	var given []handed
	undo := func() {
		for _, m := range madeNow { // only what this call made
			_ = workspace.Remove(b.Ctx, b.GitHome(), m.lane.Work())
			if m.newBranch {
				b.Git(b.GitHome(), "branch", "-D", m.branch)
			}
		}
	}
	for _, entry := range chosen {
		lane, err := b.Lane(entry.Lane)
		if err != nil {
			return nil, nil, err
		}
		branch := branchOf(b, entry)
		var seconds *float64
		if exists(lane.Work()) {
			if !registeredWorktree(b, lane.Work(), branch) {
				undo()
				return nil, nil, refusal.Newf("lane-folder-unknown", "%s exists but is not this lane's working copy on %s. Nothing was changed.", lane.Work(), branch).
					Then(fmt.Sprintf("Move that folder aside (nothing in it is touched by the station), then run %s lanes-open %s again: the lane's "+
						"working copy is made again on its committed work.", b.Command(), b.ID))
			}
		} else {
			var newBranch bool
			branch, newBranch, err = remakeWorktree(b, lane, entry, branch, fork)
			if err != nil {
				undo()
				return nil, nil, err
			}
			if err := os.MkdirAll(b.LaneFolder(entry.Lane), 0o755); err != nil {
				undo()
				return nil, nil, err
			}
			began := time.Now()
			// Sparse like the ticket's own: never .claude/ or .mcp.json.
			if err := workspace.Create(b.Ctx, b.GitHome(), lane.Work(), branch, fork); err != nil {
				undo()
				return nil, nil, refusal.Newf("worktree-failed", "Lane %s's working copy could not be made, so no lane was opened. %v", entry.Lane, err)
			}
			took := core.Round1(time.Since(began).Seconds())
			seconds = &took
			madeNow = append(madeNow, made{lane, branch, newBranch})
			if len(lane.Record.Tasks) > 0 { // its branch may hold a step's commit its record lacks
				if _, err := RecoverInterrupted(lane, "lanes-open"); err != nil {
					return nil, nil, err
				}
			}
		}
		given = append(given, handed{entry, lane, branch, seconds})
	}
	at := b.Stamp()
	for _, g := range given {
		rec := g.lane.Record
		if len(rec.Tasks) == 0 {
			fresh := newLaneRecord(b, g.entry, g.branch, fork, at)
			fresh.WorktreeSecs = g.seconds
			g.lane.Record, rec = fresh, fresh
		} else if g.seconds != nil {
			total := core.Round1(deref(rec.WorktreeSecs) + *g.seconds)
			rec.WorktreeSecs = &total
		}
		if rec.Holder != nil && *rec.Holder != "" && *rec.Holder != f.Holder {
			// Taken over: the earlier holder's builder is refused from now on when it names its holder (CheckHolder).
			earlier := map[string]string{"holder": *rec.Holder, "until": at}
			if slices.Contains(f.CarryOnFrom, *rec.Holder) {
				earlier["why"] = "carried on from a run known to have ended"
			}
			rec.EarlierHolders = append(rec.EarlierHolders, core.Raw(earlier))
		}
		holder := f.Holder
		rec.Holder, rec.HandedAt, rec.Branch = &holder, at, g.branch
		if rec.Status != "done" {
			rec.Status = "open"
		}
		// Under the lanes' lock, held here: a lane command saving now waits, and merges onto this (core.MergeLane).
		if err := store.Write(g.lane.Path, rec); err != nil {
			return nil, nil, err
		}
		g.entry.Status, g.entry.Branch = "open", g.branch
	}
	if first {
		l.State, l.Fork, l.OpenedAt = "open", &fork, at
	}
	var handedNames []string
	for _, g := range given {
		handedNames = append(handedNames, g.entry.Lane)
	}
	l.Batches = core.Raw(append(batchesOf(l), Batch{At: at, Lanes: handedNames, Granted: room, FreePlaces: free, Others: others}))
	// Fewer lanes handed out than could start now: the ones left wait, and build.json says why in one sentence.
	setWaiting(l, waitingRecord(b, l, names(candidates[len(given):]), len(given), &counted{used, others}))
	if err := b.Save(); err != nil {
		return nil, nil, err
	}
	model := b.Config.Models.Build
	if model == "" {
		model = config.Default().Models.Build
	}
	a := &LanesOpenAnswer{Status: "OPEN", Lanes: []OpenedLane{}, Fork: fork, MadeFresh: madeFresh}
	for _, g := range given {
		a.Lanes = append(a.Lanes, OpenedLane{Lane: g.entry.Lane, Tasks: g.entry.Tasks, Workdir: g.lane.Work(), Branch: g.branch, AgentType: AgentType(b),
			Model: model, Prompt: lanePrompt(b, g.entry.Lane, g.lane.Work(), f.Holder)})
	}
	a.Why = fmt.Sprintf("%d lane(s) to start now, at once; ", len(given))
	if len(candidates) > len(given) {
		a.Why += fmt.Sprintf("%d more after them. ", len(candidates)-len(given)) + fewerWords(len(given), len(candidates), limitedBy, ownPlace)
	}
	a.Why += fmt.Sprintf("Each builder stops at LANE_DONE. When every lane is done: %s join %s.", b.Command(), b.ID)
	return a, map[string]any{"lanes": handedNames, "granted": room, "first": first}, nil
}

// newLaneRecord is a lane's lane.json when it is first handed out: the ticket's commands and how its tests run, a
// passing suite at the fork point, and its tasks as the plan gave them.
func newLaneRecord(b *core.Build, entry *core.LaneEntry, branch, fork, at string) *core.Record {
	t := b.Record
	rec := &core.Record{TicketID: b.ID, Lane: entry.Lane, Branch: branch, Fork: fork, Status: "open", OpenedAt: at, MadeAt: at, Build: t.StartedAt,
		Baseline: fork, TestCmd: t.TestCmd, LintCmd: t.LintCmd, TestFileCmd: t.TestFileCmd, TestOne: t.TestOne, TestFileCheck: t.TestFileCheck,
		Focused: t.Focused, SuiteMode: t.SuiteMode, WholeSuite: laneWholeSuite(b), TestTime: &core.TestTime{},
		Suite: "green", TestFiles: append([]string{}, t.TestFiles...), Deviations: []core.Deviation{}}
	for _, task := range t.Tasks {
		if slices.Contains(entry.Tasks, task.ID) {
			rec.Tasks = append(rec.Tasks, task)
		}
	}
	return rec
}

// laneWholeSuite is a new lane's whole_suite record: the build's last whole run and its limit, with no run counted yet
// (the join adds the lane's own runs to build.json's). A lane counts its own heavy tier from nothing. 0.38.1: build.py
// lane_whole_suite.
func laneWholeSuite(b *core.Build) *core.WholeSuite {
	w := core.WholeSuite{}
	if b.Record.WholeSuite != nil {
		w = *b.Record.WholeSuite
	}
	rest := store.Rest{}
	for k, v := range w.Rest {
		if k != "heavy" {
			rest[k] = v
		}
	}
	w.Rest, w.Runs, w.SecondsTotal = rest, 0, 0
	return &w
}

// AgentType is the agent a lane's builder runs as (AGENT_TYPE): the builder, named as the belt names the ticket's own,
// by where the command runs (work.Names). 0.38.1 chose by where build.py was installed.
func AgentType(b *core.Build) string { return workpkg.NamesFor(b.Getenv).Agent("builder") }

// lanePrompt is what a lane's builder is told: the project's own program by its path, which an unattended run is
// allowed. 0.38.1: build.py lane_prompt.
func lanePrompt(b *core.Build, name, folder, holder string) string {
	return fmt.Sprintf("Build lane %[1]s of MACH ticket %[2]s. Follow the build skill's section 'Building one lane': run %[3]s build next %[2]s --lane %[1]s "+
		"--holder %[4]s, give the same --holder %[4]s to red, green, done and hand-back, work only in %[5]s, and stop when it answers LANE_DONE.",
		name, b.ID, workpkg.MachCommand(b.Project), holder, folder)
}

// registeredWorktree reports whether repo is a working copy Git knows, on branch. 0.38.1: build.py registered_worktree.
func registeredWorktree(b *core.Build, repo, branch string) bool {
	want := resolved(repo)
	found := false
	for _, line := range strings.Split(b.Git(b.GitHome(), "worktree", "list", "--porcelain").Stdout, "\n") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok && resolved(path) == want {
			found = true
		}
	}
	return found && b.GitOut(repo, "symbolic-ref", "-q", "--short", "HEAD") == branch
}

// checkedOutElsewhere is the folder of another working copy that has branch checked out, or "". 0.38.1: build.py
// checked_out_elsewhere.
func checkedOutElsewhere(b *core.Build, branch, repo string) string {
	path := ""
	for _, line := range strings.Split(b.Git(b.GitHome(), "worktree", "list", "--porcelain").Stdout, "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			path = p
		} else if line == "branch refs/heads/"+branch && path != "" && resolved(path) != resolved(repo) {
			return path
		}
	}
	return ""
}

func resolved(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		return r
	}
	return abs
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func deref(f *float64) float64 {
	if f == nil {
		return 0
	}
	return *f
}

func orWord(s, word string) string {
	if s == "" {
		return word
	}
	return s
}

// emptyRecord reports whether a lane.json is empty: never handed out, or made fresh.
func emptyRecord(r *core.Record) bool {
	return len(r.Tasks) == 0 && r.Holder == nil && r.MadeAt == "" && r.Status == "" && len(r.Rest) == 0
}

func clearWaitingIfSet(l *core.Lanes) {
	if waitingOf(l) != nil {
		l.Waiting = []byte("null")
	}
}

func restGetDecided(l *core.Lanes, d *Decided) {
	restGet(l.Rest, "why", &d.Why)
	restGet(l.Rest, "decided_at", &d.DecidedAt)
	restGet(l.Rest, "cause", &d.Cause)
}

// notThisBuild is why a lane's folder, branch or lane.json belongs to another build of this ticket (an earlier plan,
// or an earlier start), or "" when it is this build's own (or there is nothing there). 0.38.1: build.py not_this_build.
func notThisBuild(b *core.Build, lane *core.Build, entry *core.LaneEntry, fork, branch string) string {
	r := lane.Record
	if !emptyRecord(r) {
		if r.Build != "" && r.Build != b.Record.StartedAt {
			return fmt.Sprintf("its record was made for a build of %s started at %s, not this one (%s)", b.ID, r.Build, b.Record.StartedAt)
		}
		if r.Fork != "" && r.Fork != fork {
			return fmt.Sprintf("its record starts from %s, not from this build's fork point %s", short(r.Fork, 10), short(fork, 10))
		}
		ids := r.TaskIDs()
		if len(ids) > 0 && !slices.Equal(ids, entry.Tasks) {
			return fmt.Sprintf("its record holds the tasks %s, not this build's %s", strings.Join(ids, ", "), strings.Join(entry.Tasks, ", "))
		}
		for _, t := range r.Tasks {
			mine := b.Record.Task(t.ID)
			if mine != nil && (mine.Text != t.Text || !slices.Equal(sorted(mine.Files), sorted(t.Files))) {
				return fmt.Sprintf("its task %s is not the task of that name in this build's plan", t.ID)
			}
		}
		return ""
	}
	if tip := b.GitOut(b.GitHome(), "rev-parse", "--verify", "-q", "refs/heads/"+branch); tip != "" && tip != fork {
		return fmt.Sprintf("its branch %s is at %s, but this build has not handed the lane out yet and starts it from %s", branch, short(tip, 10), short(fork, 10))
	}
	return ""
}

func sorted(s []string) []string {
	out := append([]string{}, s...)
	slices.Sort(out)
	return out
}

// nextRef is the next free numbered ref under prefix: <prefix>/1, <prefix>/2, ... 0.38.1: build.py next_ref.
func nextRef(b *core.Build, prefix string) string {
	taken := strings.Fields(b.Git(b.GitHome(), "for-each-ref", "--format=%(refname)", prefix+"/").Stdout)
	n := len(taken) + 1
	for slices.Contains(taken, fmt.Sprintf("%s/%d", prefix, n)) {
		n++
	}
	return fmt.Sprintf("%s/%d", prefix, n)
}

// SetAsideRef is where a set-aside lane's tip is kept: refs/mach/lanes-set-aside/<ticket>/<L>/<n>, a sibling of the
// lane-files refs. 0.38.1: build.py set_aside_ref.
func SetAsideRef(b *core.Build, lane string) string {
	return nextRef(b, fmt.Sprintf("refs/mach/lanes-set-aside/%s/%s", b.ID, lane))
}

// bringBackWords are the exact commands that show what a kept ref holds and bring one of its commits back into the
// ticket's working copy. 0.38.1: build.py bring_back_words.
func bringBackWords(b *core.Build, ref string, commits []string) string {
	where := fmt.Sprintf(`git -C "%s"`, b.Work())
	var shown []string
	for _, c := range commits[:min(10, len(commits))] {
		shown = append(shown, short(c, 10))
	}
	list := strings.Join(shown, ", ")
	if len(commits) > 10 {
		list += fmt.Sprintf(" and %d more", len(commits)-10)
	}
	out := fmt.Sprintf("%s log %s shows them", where, ref)
	if list != "" {
		out += " (" + list + ")"
	}
	return out + fmt.Sprintf("; %s cherry-pick <commit> brings one back", where)
}

// makeLaneFresh: a lane whose folder, branch or lane.json belongs to another build is never reused and never refused:
// what is there is set aside where it can be brought back, and the lane starts fresh for this build. Its uncommitted
// files go under a lane-files ref, its branch tip under refs/mach/lanes-set-aside/<ticket>/<L>/<n>, and its lane.json
// to lanes/<L>/set-aside/<n>/lane.json. Recorded on the lane's entry (made_fresh) and as a deviation, with the commands
// that bring it back. 0.38.1: build.py make_lane_fresh.
func makeLaneFresh(b *core.Build, lane *core.Build, entry *core.LaneEntry, branch, why string) error {
	name := entry.Lane
	var filesRef *string
	if isDir(lane.Work()) && registeredWorktree(b, lane.Work(), branch) {
		if stray := lane.ChangedFiles(); len(stray) > 0 {
			kept, err := landing.SetAsideFiles(b.Ctx, lane.Work(), stray, nextRef(b, fmt.Sprintf("refs/mach/lane-files/%s/%s", b.ID, name)),
				fmt.Sprintf("Uncommitted files in lane %s, set aside when the lane was made fresh [%s]", name, b.ID))
			if err != nil {
				return refusalOf(err, "set-aside-failed")
			}
			filesRef = &kept.Ref
		}
	}
	tip := b.GitOut(b.GitHome(), "rev-parse", "--verify", "-q", "refs/heads/"+branch)
	var commits []string
	if tip != "" { // what the ticket's branch lacks
		commits = strings.Fields(b.Git(b.Work(), "rev-list", "--reverse", tip, "--not", "HEAD").Stdout)
	}
	var ref *string
	if tip != "" && len(commits) > 0 {
		r := SetAsideRef(b, name)
		if !b.GitOK(b.GitHome(), "update-ref", r, tip) {
			return refusal.Newf("lane-not-kept", "Lane %s's branch %s belongs to another build, and the station could not keep its tip %s under %s, so "+
				"nothing was changed.", name, branch, short(tip, 10), r).Then(fmt.Sprintf("Run %s lanes-open %s again; if it fails the same way, "+
				"the Git error is in the project's repository.", b.Command(), b.ID))
		}
		ref = &r
	}
	// Only the lane's own registered working copy is removed; a folder Git does not know as it is left for lanes-open's
	// refusal to name.
	var folders, branches []string
	if exists(lane.Work()) && registeredWorktree(b, lane.Work(), branch) {
		folders = []string{lane.Work()}
	}
	if tip != "" {
		branches = []string{branch}
	}
	left, err := landing.Remove(b.Ctx, b.GitHome(), folders, branches, "")
	if err != nil {
		return err
	}
	if len(left) > 0 {
		kept := ""
		if ref != nil {
			kept = " under " + *ref
		}
		return refusal.Newf("lane-not-cleared", "Lane %s belongs to another build and could not be cleared for this one: %s. Its work is kept%s.",
			name, strings.Join(left, "; "), kept).Then(fmt.Sprintf("Run %s lanes-open %s again once that is put right.", b.Command(), b.ID))
	}
	var stateFile *string
	if info, err := os.Stat(lane.Path); err == nil && info.Mode().IsRegular() {
		folder := filepath.Join(b.LaneFolder(name), "set-aside")
		n := 1
		for exists(filepath.Join(folder, fmt.Sprint(n))) {
			n++
		}
		target := filepath.Join(folder, fmt.Sprint(n), "lane.json")
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.Rename(lane.Path, target); err != nil {
			return err
		}
		rel, _ := filepath.Rel(b.Root(), target)
		stateFile = &rel
	}
	lane.Record = &core.Record{}
	at := b.Stamp()
	var made []MadeFresh
	restGet(entry.Rest, "made_fresh", &made)
	restSet(&entry.Rest, "made_fresh", append(made, MadeFresh{At: at, Why: "another-build", Detail: why, Ref: ref, FilesRef: filesRef,
		StateFile: stateFile, Commits: orEmpty(commits)}))
	var kept []string
	if ref != nil {
		kept = append(kept, fmt.Sprintf("its %d commit(s) are kept under %s: %s", len(commits), *ref, bringBackWords(b, *ref, commits)))
	}
	if filesRef != nil {
		kept = append(kept, fmt.Sprintf(`its uncommitted files are kept under %s: git -C "%s" checkout %s -- <path> brings one back`, *filesRef, b.Work(), *filesRef))
	}
	if stateFile != nil {
		kept = append(kept, "its earlier record is kept at "+*stateFile)
	}
	said := "there was nothing of its own to keep"
	if len(kept) > 0 {
		said = strings.Join(kept, "; ")
	}
	d := b.Deviation("", "lane-made-fresh", fmt.Sprintf("Lane %s was made fresh for this build, because %s. Nothing was lost: %s.", name, why, said))
	d.Lane, d.Commits, d.By = name, orEmpty(commits), "build station"
	devSet(d, map[string]any{"ref": ref, "files_ref": filesRef, "state_file": stateFile})
	b.Gate("build.lanes-open", "pass", "lane-made-fresh", false, map[string]any{"lane": name})
	return nil
}

// remakeWorktree makes a lane's missing working copy again (its folder deleted or moved by hand), at its last recorded
// commit. Git's record of the old folder is dropped first (git worktree prune). A lane branch checked out in another
// working copy (a person's) is left to it: the lane goes on, on a new branch made at its last recorded commit,
// recorded as a deviation. Returns the branch, and whether making the working copy makes it. 0.38.1: build.py
// remake_worktree.
func remakeWorktree(b *core.Build, lane *core.Build, entry *core.LaneEntry, branch, fork string) (string, bool, error) {
	b.Git(b.GitHome(), "worktree", "prune")
	name := entry.Lane
	var committed []string
	for _, t := range lane.Record.Tasks {
		if t.Done() && t.Commit != nil && *t.Commit != "" {
			committed = append(committed, *t.Commit)
		}
	}
	hasBranch := b.GitOK(b.GitHome(), "show-ref", "--verify", "-q", "refs/heads/"+branch)
	elsewhere := ""
	if hasBranch {
		elsewhere = checkedOutElsewhere(b, branch, lane.Work())
	}
	if elsewhere != "" {
		start := fork
		if len(committed) > 0 {
			start = committed[len(committed)-1]
		}
		base, n := laneBranch(b.ID, name), 2
		for b.GitOK(b.GitHome(), "show-ref", "--verify", "-q", fmt.Sprintf("refs/heads/%s-%d", base, n)) {
			n++
		}
		old := branch
		branch = fmt.Sprintf("%s-%d", base, n)
		if !b.GitOK(b.GitHome(), "branch", branch, start) {
			return "", false, refusal.Newf("lane-branch-failed", "Lane %s's branch %s is checked out in %s, and Git could not make a new branch for the "+
				"lane, so nothing was changed.", name, old, elsewhere).Then(fmt.Sprintf("Run %s lanes-open %s again.", b.Command(), b.ID))
		}
		entry.Branch = branch
		lane.Record.Branch = branch
		lane.Record.Remade = append(lane.Record.Remade, core.Raw(map[string]string{"at": b.Stamp(), "branch": branch, "old_branch": old, "why": "checked-out-elsewhere"}))
		d := b.Deviation("", "lane-worktree-remade", fmt.Sprintf("Lane %s's working copy was missing and its branch %s is checked out in %s, which "+
			"is left as it is. The lane goes on on a new branch, %s, made at its last recorded commit %s; anything committed on %s since is kept there.",
			name, old, elsewhere, branch, short(start, 10), old))
		d.Lane, d.By = name, "build station"
		devSet(d, map[string]any{"branch": branch, "old_branch": old})
		return branch, true, nil
	}
	if len(committed) > 0 && !hasBranch {
		last := committed[len(committed)-1]
		// The branch is gone but the lane recorded its commits: put the branch back at the last one, so no work is lost.
		if b.GitOK(b.GitHome(), "cat-file", "-e", last+"^{commit}") && b.GitOK(b.GitHome(), "branch", branch, last) {
			hasBranch = true
		} else { // the commits themselves are gone: the lane starts again from the fork point, and says so
			lane.Record.Restarted = core.Raw(map[string]string{"at": b.Stamp(), "why": fmt.Sprintf("its branch %s and its commits were gone", branch)})
			for i, t := range lane.Record.Tasks {
				lane.Record.Tasks[i] = core.Task{ID: t.ID, Kind: t.Kind, Text: t.Text, IDs: t.IDs, Files: t.Files, Status: "pending"}
			}
			lane.Record.Status, lane.Record.Deviations, lane.Record.Suite = "open", []core.Deviation{}, "green"
			lane.Record.TestFiles = append([]string{}, b.Record.TestFiles...)
		}
	}
	return branch, !hasBranch, nil
}

// refusalOf is err as a refusal: landing's error under its code, a refusal as it is, else under code.
func refusalOf(err error, code string) error {
	if _, ok := refusal.As(err); ok {
		return err
	}
	if le := landing.AsError(err); le != nil {
		return refusal.New(le.Code, le.Message)
	}
	return refusal.New(code, err.Error())
}
