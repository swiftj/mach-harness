package lanework

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/station/build/landing"
	"mach/internal/station/build/plan"
	"mach/internal/station/build/suite"
	"mach/internal/store"
)

// JoinAnswer is the join's answer: JOINED (landed, the whole suite passes), INTERACTION (landed, the whole suite fails
// together: J-T01 was added), or REFUSED (nothing landed; Refused says why).
type JoinAnswer struct {
	Status        string               `json:"status"`
	Landed        int                  `json:"landed"`
	SetAside      []SetAsideSaid       `json:"set_aside"`
	MovedBranch   *landing.MovedBranch `json:"moved_branch,omitzero"`
	HandedBack    []LaneTasks          `json:"handed_back,omitzero"`
	Suite         *JoinedSuite         `json:"suite"`
	Interaction   *InteractionSaid     `json:"interaction,omitzero"`
	Refused       *landing.Refusal     `json:"refused,omitzero"`
	Left          []string             `json:"left"`
	FilesSetAside []KeptFiles          `json:"files_set_aside"`
	Next          string               `json:"next"`
}

// Words is the answer for a person.
func (a *JoinAnswer) Words() string {
	var out []string
	switch a.Status {
	case landing.Joined:
		out = append(out, fmt.Sprintf("The lanes are joined: %d task commit(s) landed, and the whole suite passes on the result.", a.Landed))
	case landing.Interaction:
		out = append(out, fmt.Sprintf("The lanes are joined: %d task commit(s) landed, but the whole suite fails on the result. %s was added to make "+
			"them pass together.", a.Landed, JoinTask))
	default:
		why := ""
		if a.Refused != nil {
			why = a.Refused.Reason
		}
		out = append(out, "Nothing was landed: "+why)
	}
	for _, s := range a.SetAside {
		out = append(out, fmt.Sprintf("Lane %s was set aside; its tasks (%s) are built again on the ticket's branch.", s.Lane, strings.Join(s.Tasks, ", ")))
	}
	for _, h := range a.HandedBack {
		out = append(out, fmt.Sprintf("Lane %s was handed back; %s are built on the ticket's branch.", h.Lane, strings.Join(h.Tasks, ", ")))
	}
	for _, k := range a.FilesSetAside {
		out = append(out, fmt.Sprintf("Lane %s's uncommitted files are kept under %s: %s", k.Lane, k.Ref, k.BringBack))
	}
	return strings.Join(append(out, "Next: "+a.Next), "\n")
}

// SetAsideSaid is a set-aside lane as the answer says it.
type SetAsideSaid struct {
	Lane        string            `json:"lane"`
	Tasks       []string          `json:"tasks"`
	Because     []landing.Because `json:"because"`
	KeptAs      *string           `json:"kept_as,omitzero"`
	LaneCommits []string          `json:"lane_commits,omitzero"`
	Tip         *string           `json:"tip,omitzero"`
	BringBack   string            `json:"bring_back,omitzero"`
}

// LaneTasks is a lane and some of its tasks.
type LaneTasks struct {
	Lane  string   `json:"lane"`
	Tasks []string `json:"tasks"`
}

// JoinedSuite is the joined suite's run as the answer says it.
type JoinedSuite struct {
	Passed   bool    `json:"passed"`
	ExitCode int     `json:"exit_code"`
	Seconds  float64 `json:"seconds"`
	Command  string  `json:"command"`
	RanOn    string  `json:"ran_on"`
}

// InteractionSaid is what the joined suite's failure says, and the task added to fix it.
type InteractionSaid struct {
	Failing    []string            `json:"failing"`
	LanesNamed []landing.LaneNamed `json:"lanes_named"`
	Task       string              `json:"task"`
	Files      []string            `json:"files"`
	OutputTail string              `json:"output_tail"`
}

// Join lands every lane's commits on the ticket's branch, one per task in plan order, and runs the whole suite on the
// result (landing.Lander.JoinLanes); this turns the facts it returns into build.json, plan.md, the answer and the
// build.join gate events. Run again after any interruption: landing starts over or finishes what an earlier run did.
//
// A join that landed nothing returns its answer (Status REFUSED, every lane and its work kept) and a refusal under
// landing's code: 0.38.1 printed that answer and exited 1. 0.38.1: build.py cmd_join.
func Join(b *core.Build, h Hooks) (*JoinAnswer, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	var a *JoinAnswer
	var refused error
	err := b.WithLanesLock(true, func() error {
		var err error
		a, refused, err = join(b, h)
		return err
	})
	if err != nil {
		return nil, err
	}
	return a, refused
}

func join(b *core.Build, h Hooks) (*JoinAnswer, error, error) {
	l := Record(b)
	next := fmt.Sprintf("%s next %s", b.Command(), b.ID)
	if l == nil || l.State != "open" {
		if l != nil && l.State == "joined" {
			return nil, nil, refusal.Newf("already-joined", "The lanes of %s are already joined.", b.ID).Then("The build continues on the ticket's branch: " + next)
		}
		state := "none"
		if l != nil {
			state = l.State
		}
		return nil, nil, refusal.Newf("lanes-not-open", "There are no open lanes to join for %s (lanes: %s).", b.ID, state).
			Then("The build continues on the ticket's branch: " + next)
	}
	views := map[string]*core.Build{}
	var order []string
	var unfinished []string
	for _, e := range l.Lanes {
		lane, err := b.Lane(e.Lane)
		if err != nil {
			return nil, nil, err
		}
		views[e.Lane] = lane
		order = append(order, e.Lane)
		if lane.Record.Status != "done" && e.Status != "handed-back" {
			unfinished = append(unfinished, e.Lane)
		}
	}
	if len(unfinished) > 0 {
		return nil, nil, refusal.Newf("lanes-not-done", "Not every lane is done (%s still open), so the lanes cannot be joined yet.", strings.Join(unfinished, ", ")).
			Then(fmt.Sprintf(`The line starts a builder for each again: %[1]s lanes-open %[2]s --holder <holder>. A lane that cannot finish is handed back `+
				`to the ticket's builder instead: %[1]s hand-back %[2]s --lane <L> --reason "<why>".`, b.Command(), b.ID))
	}
	var edited []string
	for _, name := range strings.Split(b.Git(b.Work(), "diff", "--name-only", "HEAD").Stdout, "\n") {
		if strings.TrimSpace(name) != "" && !core.IsByproduct(name) {
			edited = append(edited, name)
		}
	}
	if len(edited) > 0 {
		branch := "its branch"
		if b.Info.Branch != nil && *b.Info.Branch != "" {
			branch = *b.Info.Branch
		}
		return nil, nil, refusal.Newf("cell-dirty", "The ticket's own working copy has uncommitted changes to tracked files (%s), so the ticket's branch "+
			"cannot be moved to the landed work. Nothing was landed, and every lane's work is kept.", strings.Join(edited[:min(5, len(edited))], ", ")).
			Then(fmt.Sprintf("A person either commits them on %s in %s (the join then lands the lanes on top of that commit, and sets aside any lane "+
				"that changed the same file) or %s; then run %s join %s again.", branch, b.Work(), core.SetAsideHint(b.Work(), b.ID, "before the join"), b.Command(), b.ID))
	}
	// The join starts here: every lane is done or handed back. The moment is recorded first, then said (design 13.2), so a
	// reader can tell a join under way from one that is stuck. join_running names the process doing it; it is removed
	// when the join has its result.
	startedAt := b.Stamp()
	host, _ := os.Hostname()
	restSet(&l.Rest, "join_started_at", startedAt)
	restSet(&l.Rest, "join_running", JoinRunning{Since: startedAt, PID: os.Getpid(), Host: host})
	if err := b.Save(); err != nil {
		return nil, nil, err
	}
	b.Gate("build.join", "pass", "join-started", false, map[string]any{"lanes": len(views)})
	var straySaved []KeptFiles
	for _, name := range order {
		lane := views[name]
		if !isDir(lane.Work()) {
			continue
		}
		if stray := lane.ChangedFiles(); len(stray) > 0 {
			kept, err := setAsideLaneFiles(b, name, lane, stray)
			if err != nil {
				r, ok := refusal.As(err)
				if !ok {
					return nil, nil, err
				}
				return joinRefused(b, l, &landing.Result{Status: landing.Refused, Refused: &landing.Refusal{Code: r.Code, Reason: r.Message + " " + r.Next}}, straySaved)
			}
			straySaved = append(straySaved, kept)
		}
	}
	// Every task of the lanes part, in plan order. A handed-back lane's unfinished task lands nothing (no commit): it is
	// built on the ticket's branch after the join. Its lane stays in the order, so a lane with nothing finished is still
	// joined as a lane.
	own := ownTasks(views)
	var tasks []landing.Task
	for _, t := range b.Record.Tasks {
		name := LaneOf(b, t.ID)
		if name == "" {
			continue
		}
		commit := ""
		if o := own[t.ID]; o != nil && o.Done() && o.Commit != nil {
			commit = *o.Commit
		}
		tasks = append(tasks, landing.Task{Task: t.ID, Lane: name, LaneCommit: commit})
	}
	joinRepo := b.File("lanes", "join", "repo")
	if err := os.MkdirAll(filepath.Dir(joinRepo), 0o755); err != nil {
		return nil, nil, err
	}
	testFiles, folders, branches := map[string][]string{}, map[string]string{}, map[string]string{}
	for i := range l.Lanes {
		e := &l.Lanes[i]
		testFiles[e.Lane] = append([]string{}, views[e.Lane].Record.TestFiles...)
		folders[e.Lane] = views[e.Lane].Work()
		branches[e.Lane] = branchOf(b, e)
	}
	fork := ""
	if l.Fork != nil {
		fork = *l.Fork
	}
	lander := h.Lander
	if lander == nil {
		lander = &landing.Lander{Clock: b.Now}
	}
	result, err := lander.JoinLanes(b.Ctx, landing.Join{Project: b.GitHome(), Checkout: b.Work(), JoinRepo: joinRepo,
		JoinBranch: fmt.Sprintf("mach-lane/%s/join", b.ID), Fork: fork, Tasks: tasks, TestFiles: testFiles,
		RunSuite:    func(ctx context.Context, folder string) (*core.Result, error) { return runJoinSuite(b, h, folder) },
		LaneFolders: folders, LaneBranches: branches, MoveOnRed: true, KeepRef: func(lane string) string { return SetAsideRef(b, lane) }})
	if err != nil {
		return nil, nil, err
	}
	if result.Status == landing.Refused {
		return joinRefused(b, l, result, straySaved)
	}
	a, err := joinRecord(b, l, order, views, result, startedAt, straySaved)
	return a, nil, err
}

// runJoinSuite runs the whole suite in the join's working copy (or the ticket's, when landing runs it there), set up
// first. A setup that fails, or a command that cannot run, stops the join as landing stops it: nothing landed, the
// join's working copy removed, every lane kept. A run the time limit stopped is no interaction of the lanes.
func runJoinSuite(b *core.Build, h Hooks, folder string) (*core.Result, error) {
	view := b
	if resolved(folder) != resolved(b.Work()) {
		view = b.InCheckout(folder)
	}
	s := suite.New(view, h.Suite)
	ran, err := s.RunSuiteToPass("join", nil, nil)
	if err != nil {
		return nil, err
	}
	if ran.TimedOut() {
		return nil, &landing.Error{Code: LimitCode, Message: s.LimitWords(ran, fmt.Sprintf("run %s join %s again", b.Command(), b.ID), "")}
	}
	passed := ran.Passed
	if !passed && h.ExpectedRed != nil && h.ExpectedRed(b, ran) {
		passed = true // only tests whose code comes after the lanes still fail: the lanes work together
	}
	return &core.Result{Command: ran.Command, ExitCode: ran.ExitCode, Passed: passed, Seconds: ran.Seconds, OutputTail: ran.OutputTail, Output: ran.Output}, nil
}

func ownTasks(views map[string]*core.Build) map[string]*core.Task {
	own := map[string]*core.Task{}
	for _, lane := range views {
		for i := range lane.Record.Tasks {
			own[lane.Record.Tasks[i].ID] = &lane.Record.Tasks[i]
		}
	}
	return own
}

// setAsideLaneFiles saves a lane's uncommitted files that no task holds, at the join, under a ref; they never land: the
// join lands only what the lane's tasks committed. Recorded as a deviation with the ref and the exact command that
// brings a file back. 0.38.1: build.py set_aside_lane_files.
func setAsideLaneFiles(b *core.Build, name string, lane *core.Build, stray []string) (KeptFiles, error) {
	prefix := fmt.Sprintf("refs/mach/lane-files/%s/%s", b.ID, name)
	taken := strings.Fields(b.Git(lane.Work(), "for-each-ref", "--format=%(refname)", prefix+"/").Stdout)
	ref := fmt.Sprintf("%s/%d", prefix, len(taken)+1)
	saved, err := landing.SetAsideFiles(b.Ctx, lane.Work(), stray, ref, fmt.Sprintf("Uncommitted files in lane %s, set aside at the join [%s]", name, b.ID))
	if err != nil {
		return KeptFiles{}, refusal.Newf("lane-files-not-saved", "Lane %s has uncommitted files no task holds (%s), and the station could not save them, so "+
			"the join did not go on and nothing was changed: %v.", name, strings.Join(stray[:min(5, len(stray))], ", "), err).
			Then(fmt.Sprintf("Run %s join %s again; if it fails the same way, the Git error is in the lane's working copy at %s.", b.Command(), b.ID, lane.Work()))
	}
	where := fmt.Sprintf(`git -C "%s"`, b.Work())
	item := KeptFiles{Lane: name, Ref: saved.Ref, Commit: saved.Commit, Paths: saved.Paths,
		BringBack: fmt.Sprintf("%s checkout %s -- <path>", where, saved.Ref), See: fmt.Sprintf("%s show --stat %s", where, saved.Ref)}
	paths := strings.Join(saved.Paths[:min(10, len(saved.Paths))], ", ")
	if len(saved.Paths) > 10 {
		paths += fmt.Sprintf(" and %d more", len(saved.Paths)-10)
	}
	d := b.Deviation("", "lane-files-set-aside", fmt.Sprintf("Lane %s had uncommitted files that no task held (%s). The station saved them under %s "+
		"(commit %s) and the join went on without them: they are not part of what landed. To bring one back in the ticket's working copy: %s.",
		name, paths, saved.Ref, short(saved.Commit, 10), item.BringBack))
	d.Lane, d.Commit, d.By = name, saved.Commit, "build station"
	devSet(d, map[string]any{"ref": item.Ref, "paths": item.Paths, "bring_back": item.BringBack, "see": item.See})
	return item, nil
}

// joinRefused records a join that landed nothing. 0.38.1: build.py join_refused.
func joinRefused(b *core.Build, l *core.Lanes, result *landing.Result, straySaved []KeptFiles) (*JoinAnswer, error, error) {
	r := result.Refused
	if r == nil {
		r = &landing.Refusal{Code: "landing-failed"}
	}
	if r.Code == "" {
		r.Code = "landing-failed"
	}
	var refusals []JoinRefusal
	restGet(l.Rest, "join_refusals", &refusals)
	restSet(&l.Rest, "join_refusals", append(refusals, JoinRefusal{At: b.Stamp(), Reason: r.Code, Why: r.Reason, Commit: r.Commit, Left: orEmpty(result.Left)}))
	delete(l.Rest, "join_running")
	if err := b.Save(); err != nil {
		return nil, nil, err
	}
	b.Gate("build.join", "refuse", r.Code, false, nil)
	next := fmt.Sprintf("Nothing was landed: the ticket's branch is where it was, and every lane and its work is kept. Put right what the reason "+
		"names, then run %s join %s again; the join starts over from the fork point.", b.Command(), b.ID)
	a := &JoinAnswer{Status: landing.Refused, SetAside: []SetAsideSaid{}, Suite: joinedSuite(result.Suite), Refused: r, Left: orEmpty(result.Left),
		FilesSetAside: orEmptyKept(straySaved), Next: next}
	return a, refusal.New(r.Code, r.Reason).Then(next), nil
}

func orEmptyKept(k []KeptFiles) []KeptFiles {
	if k == nil {
		return []KeptFiles{}
	}
	return k
}

func joinedSuite(s *landing.Suite) *JoinedSuite {
	if s == nil {
		return nil
	}
	return &JoinedSuite{Passed: s.Passed, ExitCode: s.ExitCode, Seconds: s.Seconds, Command: s.Command, RanOn: s.RanOn}
}

// joinRecord is design 8.1 step 5, from what landing returned: the tasks take their landed commits (keeping the lane
// commit), lane deviations are copied in with their lane, plan.md is ticked, the lanes are joined. A set-aside lane's
// tasks are pending again, to be built on the ticket's branch one at a time; on a joined suite that fails, J-T01 is
// added (design 8.2, 8.3). 0.38.1: build.py join_record.
func joinRecord(b *core.Build, l *core.Lanes, order []string, views map[string]*core.Build, result *landing.Result, startedAt string,
	straySaved []KeptFiles) (*JoinAnswer, error) {
	aside := map[string]*SetAside{}
	var asideOrder []string
	setAside := make([]SetAside, len(result.SetAside))
	for i, s := range result.SetAside {
		setAside[i] = SetAside{SetAside: s}
		aside[s.Lane] = &setAside[i]
		asideOrder = append(asideOrder, s.Lane)
	}
	landed := map[string]landing.Landed{}
	for _, item := range result.Landed {
		landed[item.Task] = item
	}
	own := ownTasks(views)
	testFiles := append([]string{}, b.Record.TestFiles...)
	handed := map[string][]string{}
	var handedOrder []string
	for i := range b.Record.Tasks {
		task := &b.Record.Tasks[i]
		name := LaneOf(b, task.ID)
		if name == "" {
			continue
		}
		if aside[name] != nil {
			task.Lane, task.SetAside = name, true
			continue
		}
		built := own[task.ID]
		if l.Entry(name).Status == "handed-back" && (built == nil || !built.Done()) {
			// Handed back unfinished: built on the ticket's branch after the join, one at a time, under the ticket's gates.
			task.Lane, task.HandedBack, task.Status = name, true, "pending"
			if _, ok := handed[name]; !ok {
				handedOrder = append(handedOrder, name)
			}
			handed[name] = append(handed[name], task.ID)
			continue
		}
		if built != nil {
			merged := *built
			merged.Rest = mergeRests(task.Rest, built.Rest)
			*task = merged
		}
		task.Lane = name
		if built != nil && built.Commit != nil && *built.Commit != "" {
			task.LaneCommit = *built.Commit
			task.Commit = nil
			if item, ok := landed[task.ID]; ok && item.Commit != "" {
				commit := item.Commit
				task.Commit = &commit
			}
		} else {
			task.Commit = nil
		}
		if err := b.Tick(task.ID); err != nil {
			return nil, err
		}
	}
	for i := range l.Lanes {
		entry := &l.Lanes[i]
		name := entry.Lane
		state := views[name].Record
		if aside[name] == nil {
			for _, d := range state.Deviations {
				d.Lane = name
				b.Record.Deviations = append(b.Record.Deviations, d)
			}
			testFiles = append(testFiles, state.TestFiles...)
		}
		status := "joined"
		if aside[name] != nil {
			status = "set-aside"
		} else if entry.Status == "handed-back" {
			status = "handed-back"
		}
		entry.Status = status
		joined := EntryJoined{HandedAt: strOr(state.HandedAt), OpenedAt: strOr(state.OpenedAt), StartedAt: strOr(state.StartedAt),
			FinishedAt: strOr(state.FinishedAt), WorktreeSeconds: state.WorktreeSecs, FilesChanged: []string{}, Commits: []LaneCommit{}}
		secs := 0.0
		for _, t := range state.Tasks {
			if t.TestRun != nil {
				secs += t.TestRun.Seconds
			}
			joined.FilesChanged = append(joined.FilesChanged, t.FilesChanged...)
			joined.Commits = append(joined.Commits, LaneCommit{Task: t.ID, LaneCommit: t.Commit, Files: orEmpty(t.FilesChanged)})
		}
		joined.TestSeconds = core.Round1(secs)
		slices.Sort(joined.FilesChanged)
		joined.FilesChanged = slices.Compact(joined.FilesChanged)
		restMerge(&entry.Rest, joined)
	}
	for _, name := range asideOrder {
		item := aside[name]
		var words []string
		for _, because := range item.Because {
			if w := asideWords(because); !slices.Contains(words, w) {
				words = append(words, w)
			}
		}
		why := strings.Join(words, "; ")
		if why == "" {
			why = "it could not land as it was"
		}
		commits := append([]string{}, item.LaneCommits...)
		var kept string
		switch {
		case item.KeptAs != nil:
			shown := commits
			if len(shown) == 0 && item.Tip != nil {
				shown = []string{*item.Tip}
			}
			kept = fmt.Sprintf("Nothing is lost: its work is kept under %s (at %s); %s.", *item.KeptAs, short(deref0(item.Tip), 10), bringBackWords(b, *item.KeptAs, shown))
			item.BringBack = fmt.Sprintf(`git -C "%s" cherry-pick <commit>`, b.Work())
		case item.Tip != nil:
			kept = fmt.Sprintf("Nothing is lost: its branch %s is kept as it is, at %s.", l.Entry(name).Branch, short(*item.Tip, 10))
		default:
			kept = "It had no commits to keep."
		}
		d := b.Deviation("", "lane-set-aside", fmt.Sprintf("Lane %s was set aside: %s. Its tasks (%s) are built again on the ticket's branch, one at a "+
			"time, on top of what landed, where every gate sees it. %s", name, why, strings.Join(item.Tasks, ", "), kept))
		d.Lane, d.By = name, "build station"
		devSet(d, map[string]any{"because": item.Because, "kept_as": item.KeptAs, "tip": item.Tip, "lane_commits": orEmpty(commits)})
	}
	moved := result.MovedBranch
	if moved != nil {
		var hit []string
		for _, name := range asideOrder {
			for _, because := range aside[name].Because {
				if because.Why == landing.BranchMoved && !slices.Contains(hit, name) {
					hit = append(hit, name)
				}
			}
		}
		slices.Sort(hit)
		var shown []string
		for _, c := range moved.Commits[:min(10, len(moved.Commits))] {
			shown = append(shown, short(c, 10))
		}
		more := ""
		if len(moved.Commits) > 10 {
			more = fmt.Sprintf(" and %d more", len(moved.Commits)-10)
		}
		files := strings.Join(moved.Files[:min(10, len(moved.Files))], ", ")
		if files == "" {
			files = "no file"
		}
		detail := fmt.Sprintf("The ticket's branch moved while the lanes were open: %d commit(s) were made on it (%s%s), changing %s. They are kept "+
			"as they are, and the lanes landed on top of them, on %s; the whole suite ran on the result.", len(moved.Commits), strings.Join(shown, ", "), more,
			files, short(moved.To, 10))
		if len(hit) > 0 {
			detail += fmt.Sprintf(" Lane(s) %s changed a file those commits changed, so they were set aside and their tasks are built again on the "+
				"ticket's branch, on top of those commits.", strings.Join(hit, ", "))
		} else {
			detail += " No lane changed a file those commits changed."
		}
		d := b.Deviation("", "lanes-landed-on-moved-branch", detail)
		d.Commits, d.By = orEmpty(moved.Commits), "build station"
		devSet(d, map[string]any{"files": orEmpty(moved.Files), "from": moved.From, "to": moved.To, "lanes_set_aside": orEmpty(hit)})
	}
	for _, name := range handedOrder {
		ids := handed[name]
		entry := l.Entry(name)
		hb := handedBackOf(entry)
		if hb == nil {
			hb = &HandedBack{}
		}
		hb.BuiltInCell = ids
		entry.HandedBack = core.Raw(hb)
		d := b.Deviation("", "lane-handed-back-joined", fmt.Sprintf("Lane %s was handed back: its finished tasks landed at the join, and %s are built on "+
			"the ticket's branch, one at a time, after it.", name, strings.Join(ids, ", ")))
		d.Lane, d.By = name, "build station"
		devSet(d, map[string]any{"tasks": ids})
	}
	slices.Sort(testFiles)
	b.Record.TestFiles = slices.Compact(testFiles)
	foldLaneTestTime(b, views)
	interaction := result.Interaction
	passed := result.Status == landing.Joined
	if passed {
		b.Record.Suite = "green"
	} else {
		b.Record.Suite = "red"
		var involved []string
		var named []landing.LaneNamed
		var fix, failing []string
		if interaction != nil {
			named, fix, failing = interaction.LanesNamed, interaction.FixFiles, interaction.Failing
			for _, n := range named {
				involved = append(involved, n.Lane)
			}
			if len(involved) == 0 {
				involved = interaction.Lanes
			}
		}
		addJoinTask(b, l, fix)
		var waiting []string
		for _, name := range handedOrder {
			waiting = append(waiting, handed[name]...)
		}
		var landedLanes []string
		for _, name := range order {
			if aside[name] == nil {
				landedLanes = append(landedLanes, name)
			}
		}
		alone := lanesPassedAlone(views, l, landedLanes)
		opening := "The lanes' finished work landed, but the whole suite fails on the joined result"
		if alone != nil && *alone && len(waiting) == 0 {
			opening = "Every landed lane's own suite was passing at its end, but the whole suite fails on the joined result"
		}
		detail := opening
		if len(failing) > 0 {
			detail += ": " + strings.Join(failing[:min(10, len(failing))], ", ")
		}
		who := strings.Join(involved, ", ")
		if who == "" {
			who = "not named by the output"
		}
		detail += fmt.Sprintf(". Lanes involved: %s. ", who)
		if len(waiting) > 0 {
			detail += fmt.Sprintf("Tasks handed back to the ticket's builder (%s) come before %s and may be what is missing; if %s has nothing left "+
				`to change when it is reached, complete it with %s green %s %s --already-done "<which task made the suite pass>". `,
				strings.Join(waiting, ", "), JoinTask, JoinTask, b.Command(), b.ID, JoinTask)
		}
		detail += JoinTask + " makes them pass together; every test is committed and frozen."
		d := b.Deviation(JoinTask, "lanes-interaction", detail)
		d.By = "build station"
		tail := ""
		if interaction != nil {
			tail = interaction.OutputTail
		}
		devSet(d, map[string]any{"failing": orEmpty(failing), "lanes": orEmpty(involved), "lanes_named": orEmptyNamed(named), "lanes_passed_alone": alone,
			"output_tail": tail})
	}
	handedTasks := map[string]bool{}
	for _, ids := range handed {
		for _, id := range ids {
			handedTasks[id] = true
		}
	}
	rec := JoinRecord{State: "joined", StartedAt: startedAt, FinishedAt: b.Stamp(), Status: result.Status, Fork: result.Fork, Base: result.Base,
		MovedBranch: moved, Tip: result.Tip, BranchMoved: result.BranchMoved, Resumed: result.Resumed, Order: []string{}, Landed: orEmptyLanded(result.Landed),
		TasksWithoutCommit: []string{}, SetAside: setAside, HandedBack: handed, Suite: result.Suite, Interaction: interaction,
		Removed: orEmpty(result.Removed), Left: orEmpty(result.Left), Seconds: result.Seconds}
	for _, item := range result.Landed {
		rec.Order = append(rec.Order, item.Task)
	}
	for _, t := range result.TasksWithoutCommit {
		if !handedTasks[t] {
			rec.TasksWithoutCommit = append(rec.TasksWithoutCommit, t)
		}
	}
	if s, ok := result.Seconds["land"]; ok {
		rec.LandingSeconds = &s
	}
	if rec.Seconds == nil {
		rec.Seconds = map[string]float64{}
	}
	for _, k := range straySaved {
		rec.FilesSetAside = append(rec.FilesSetAside, KeptFiles{Lane: k.Lane, Ref: k.Ref, Commit: k.Commit, Paths: k.Paths})
	}
	l.Join = core.Raw(rec)
	l.State = "joined"
	clearWaiting(l) // joined: no lane waits
	delete(l.Rest, "join_running")
	if err := b.Save(); err != nil {
		return nil, err
	}
	for _, name := range asideOrder {
		why := ""
		if because := aside[name].Because; len(because) > 0 {
			why = because[0].Why
		}
		b.Gate("build.join", "refuse", "lane-set-aside", false, map[string]any{"lane": name, "why": why})
	}
	if moved != nil {
		b.Gate("build.join", "pass", "landed-on-moved-branch", false, map[string]any{"commits": len(moved.Commits)})
	}
	if passed {
		b.Gate("build.join", "pass", "", false, map[string]any{"landed": len(result.Landed), "set_aside": len(aside)})
	} else {
		b.Gate("build.join", "refuse", "lanes-interaction", false, map[string]any{"landed": len(result.Landed), "set_aside": len(aside)})
	}
	a := &JoinAnswer{Status: result.Status, Landed: len(result.Landed), SetAside: []SetAsideSaid{}, MovedBranch: moved, HandedBack: []LaneTasks{},
		Suite: joinedSuite(result.Suite), Left: orEmpty(result.Left), FilesSetAside: orEmptyKept(straySaved)}
	if a.Suite == nil {
		a.Suite = &JoinedSuite{}
	}
	for _, name := range asideOrder {
		item := aside[name]
		said := SetAsideSaid{Lane: name, Tasks: item.Tasks, Because: item.Because}
		if item.KeptAs != nil {
			said.KeptAs, said.LaneCommits, said.Tip, said.BringBack = item.KeptAs, orEmpty(item.LaneCommits), item.Tip, item.BringBack
		}
		a.SetAside = append(a.SetAside, said)
	}
	for _, name := range handedOrder {
		a.HandedBack = append(a.HandedBack, LaneTasks{Lane: name, Tasks: handed[name]})
	}
	if !passed && interaction != nil {
		a.Interaction = &InteractionSaid{Failing: interaction.Failing, LanesNamed: interaction.LanesNamed, Task: JoinTask, Files: interaction.FixFiles,
			OutputTail: interaction.OutputTail}
	} else if !passed {
		a.Interaction = &InteractionSaid{Task: JoinTask}
	}
	if b.Record.NextTask() != nil {
		a.Next = fmt.Sprintf("The ticket's build continues on its branch: %s next %s", b.Command(), b.ID)
	} else {
		a.Next = fmt.Sprintf("%s finish %s", b.Command(), b.ID)
	}
	return a, nil
}

func deref0(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func orEmptyNamed(n []landing.LaneNamed) []landing.LaneNamed {
	if n == nil {
		return []landing.LaneNamed{}
	}
	return n
}

func orEmptyLanded(n []landing.Landed) []landing.Landed {
	if n == nil {
		return []landing.Landed{}
	}
	return n
}

// mergeRests is the fields of base with those of over on top (0.38.1's dict.update).
func mergeRests(base, over store.Rest) store.Rest {
	if base == nil && over == nil {
		return nil
	}
	out := store.Rest{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}

// asideWords is why a lane was set aside, in words, from one of landing's reasons. 0.38.1: build.py aside_words.
func asideWords(because landing.Because) string {
	shortList := func(items []string, n int) string {
		var out []string
		for _, c := range items[:min(n, len(items))] {
			out = append(out, short(c, 10))
		}
		return strings.Join(out, ", ")
	}
	switch because.Why {
	case landing.SameFile:
		return fmt.Sprintf("it and lane %s both changed %s, so the plan's claim that they are independent was false", because.Other, because.File)
	case landing.FrozenTest:
		return fmt.Sprintf("it and lane %s both touched %s, a test file one of them holds, so the plan's claim that they are independent was false",
			because.Other, because.File)
	case landing.CaseClash:
		return fmt.Sprintf("its file %s and a file of lane %s differ only by letter case, which one checkout cannot hold", because.File, because.Other)
	case landing.FileFolder:
		return fmt.Sprintf("%s is a file in one of it and lane %s and a folder in the other, which one checkout cannot hold", because.File, because.Other)
	case landing.BranchMoved:
		return fmt.Sprintf("a commit made on the ticket's branch while the lanes were open (%s) also changed %s, and that commit is kept",
			shortList(because.Commits, 5), because.File)
	case landing.DidNotApply:
		return fmt.Sprintf("its commit %s did not apply on the landed work as exactly itself", short(because.Commit, 10))
	case landing.Unrecorded:
		return fmt.Sprintf("its branch held commits no task recorded (%s)", shortList(because.Commits, 5))
	case landing.LaneHistory:
		return fmt.Sprintf("its recorded commits were not one chain from the fork point (%s)", because.Detail)
	}
	if because.Detail != "" {
		return because.Detail
	}
	if because.Why != "" {
		return because.Why
	}
	return "it could not land as it was"
}

// lanesPassedAlone is whether each landed lane's own suite was recorded passing at its end (lane.json's final_suite,
// or the suite when it was handed back): true when every one was, false when one was not, nil when that was not
// recorded for every lane. 0.38.1: build.py lanes_passed_alone.
func lanesPassedAlone(views map[string]*core.Build, l *core.Lanes, landedLanes []string) *bool {
	all := true
	for _, name := range landedLanes {
		entry := l.Entry(name)
		var state *string
		if entry != nil && entry.Status == "handed-back" {
			if hb := handedBackOf(entry); hb != nil {
				state = hb.SuiteThen
			}
		} else if v := views[name]; v != nil {
			state = v.Record.FinalSuite
		}
		if state == nil {
			return nil
		}
		all = all && *state == "green"
	}
	return &all
}

// addJoinTask adds J-T01 [impl], after the last task of the lanes part and before the tasks after the lanes (design 8.3),
// in build.json and plan.md. 0.38.1: build.py add_join_task.
func addJoinTask(b *core.Build, l *core.Lanes, files []string) {
	if b.Record.Task(JoinTask) != nil {
		return
	}
	last := len(b.Record.Tasks) - 1
	found := -1
	for i, t := range b.Record.Tasks {
		for _, e := range l.Lanes {
			if slices.Contains(e.Tasks, t.ID) {
				found = i
			}
		}
	}
	if found >= 0 {
		last = found
	}
	text := "Make the lanes pass together"
	if len(files) > 0 {
		var quoted []string
		for _, f := range files {
			quoted = append(quoted, "`"+f+"`")
		}
		text += " — " + strings.Join(quoted, ", ")
	}
	task := core.Task{ID: JoinTask, Kind: "impl", Text: text, IDs: []string{}, Files: orEmpty(files), Status: "pending", AddedBy: "join"}
	b.Record.Tasks = slices.Insert(b.Record.Tasks, last+1, task)
	path := b.File("plan.md")
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(string(data), "\n")
	previous := ""
	if last >= 0 {
		previous = b.Record.Tasks[last].ID
	}
	line := fmt.Sprintf("- [ ] %s [impl] %s", JoinTask, text)
	at := -1
	for i, l := range lines {
		if m := plan.TaskRE.FindStringSubmatch(l); m != nil && m[2] == previous {
			at = i
			break
		}
	}
	if at < 0 {
		lines = append(lines, line)
	} else {
		lines = slices.Insert(lines, at+1, line)
	}
	_ = store.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
}

// foldLaneTestTime adds every lane's whole-suite runs and focused runs to build.json's, once each (lanes_folded).
// 0.38.1: build.py fold_lane_test_time.
func foldLaneTestTime(b *core.Build, views map[string]*core.Build) {
	whole := b.Record.Whole()
	focused := core.TestTime{}
	if b.Record.TestTime != nil {
		focused = *b.Record.TestTime
	}
	var lanesSorted []string
	for name := range views {
		lanesSorted = append(lanesSorted, name)
	}
	slices.Sort(lanesSorted)
	for _, name := range lanesSorted {
		if slices.Contains(b.Record.LanesFolded, name) {
			continue
		}
		lane := views[name].Record
		if own := lane.WholeSuite; own != nil {
			whole.Runs += own.Runs
			whole.SecondsTotal = core.Round1(whole.SecondsTotal + own.SecondsTotal)
			suite.FoldLaneHeavy(whole, own)
		}
		if spent := lane.TestTime; spent != nil {
			focused.FocusedRuns += spent.FocusedRuns
			focused.FocusedSeconds = core.Round1(focused.FocusedSeconds + spent.FocusedSeconds)
		}
		b.Record.LanesFolded = append(b.Record.LanesFolded, name)
	}
	b.Record.TestTime = &focused
}
