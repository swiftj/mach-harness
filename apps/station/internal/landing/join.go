package landing

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

// ---------------------------------------------------------------- the whole join, section 8.1

// AlreadyLanded is already_landed: when the ticket's branch was already fast-forwarded by an earlier join that stopped before
// it finished, {"landed", "base"}; else nil.
func AlreadyLanded(cellRepo, fork string, commitsInOrder []string) (*pyjson.Map, error) {
	if len(commitsInOrder) == 0 {
		return nil, nil
	}
	out, err := ok([]string{"rev-list", "--first-parent", "-n", strconv.Itoa(len(commitsInOrder)), "HEAD"}, cellRepo, "git-failed",
		"Git could not read the ticket's branch")
	if err != nil {
		return nil, err
	}
	since := pyFields(out)
	for i, j := 0, len(since)-1; i < j; i, j = i+1, j-1 {
		since[i], since[j] = since[j], since[i]
	}
	if len(since) != len(commitsInOrder) {
		return nil, nil
	}
	first, err := parentsOf(cellRepo, since[0])
	if err != nil || len(first) != 1 {
		return nil, err
	}
	base := first[0]
	previous := base
	if fork != "" {
		forkSha, err := commit(cellRepo, fork)
		if err != nil {
			return nil, err
		}
		if base != forkSha && run([]string{"merge-base", "--is-ancestor", fork, base}, cellRepo).ReturnCode != 0 {
			return nil, nil
		}
	}
	landed := []any{}
	for i, made := range since {
		sha, err := commit(cellRepo, commitsInOrder[i])
		if err != nil {
			return nil, err
		}
		ps, err := parentsOf(cellRepo, made)
		if err != nil {
			return nil, err
		}
		if !sameList(ps, []string{previous}) {
			return nil, nil
		}
		pid, err := PatchID(cellRepo, made)
		if err != nil {
			return nil, err
		}
		theirs, err := PatchID(cellRepo, sha)
		if err != nil {
			return nil, err
		}
		if pid != theirs {
			return nil, nil
		}
		same, err := sameMessage(cellRepo, made, sha)
		if err != nil || !same {
			return nil, err
		}
		landed = append(landed, pyjson.M("lane_commit", sha, "commit", made, "patch_id", orNone(pid)))
		previous = made
	}
	return pyjson.M("landed", landed, "base", base), nil
}

func sameMessage(repo, a, b string) (bool, error) {
	mine, err := subjectAndBody(repo, a)
	if err != nil {
		return false, err
	}
	theirs, err := subjectAndBody(repo, b)
	return mine == theirs, err
}

// TrailingCopies is trailing_copies: how many of the branch's last commits are copies of lane commits.
func TrailingCopies(cellRepo string, commits []string) (int, error) {
	type copyKey struct{ patch, message string }
	wanted := map[copyKey]bool{}
	keyOf := func(sha string) (copyKey, error) {
		pid, err := PatchID(cellRepo, sha)
		if err != nil {
			return copyKey{}, err
		}
		message, err := subjectAndBody(cellRepo, sha)
		return copyKey{pid, message}, err
	}
	for _, sha := range commits {
		key, err := keyOf(sha)
		if err != nil {
			return 0, err
		}
		wanted[key] = true
	}
	count, rev := 0, "HEAD"
	for count < len(commits) {
		sha := pyStrip(run([]string{"rev-parse", "--verify", "-q", rev + "^{commit}"}, cellRepo).Stdout)
		if sha == "" {
			break
		}
		ps, err := parentsOf(cellRepo, sha)
		if err != nil {
			return 0, err
		}
		if len(ps) != 1 {
			break
		}
		key, err := keyOf(sha)
		if err != nil {
			return 0, err
		}
		if !wanted[key] {
			break
		}
		count++
		rev = sha + "^"
	}
	return count, nil
}

// FailingTests is failing_tests: the failing tests a unittest or pytest run names, as it names them.
func FailingTests(output string) []string {
	var found []string
	for _, m := range UnittestFailRE.FindAllStringSubmatch(output, -1) {
		testName, module := m[1], m[2]
		if strings.HasSuffix(module, "."+testName) {
			found = append(found, module)
		} else {
			found = append(found, module+"."+testName)
		}
	}
	for _, m := range PytestFailRE.FindAllStringSubmatch(output, -1) {
		if m[2] != "" {
			found = append(found, m[1]+"::"+m[2])
		} else {
			found = append(found, m[1])
		}
	}
	seen := map[string]bool{}
	out := []string{}
	for _, f := range found {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// occurs is re.search(r"(?<![\w.])" + re.escape(needle) + <lookahead>, haystack) is not None, with the lookbehind checked by
// hand (Go's regexp has no lookaround): needle at some position not preceded by a word character or ".", and followed by
// what `after` accepts (it gets the rest of the text).
func occurs(haystack, needle string, after func(rest string) bool) bool {
	for i := 0; i <= len(haystack); {
		if strings.HasPrefix(haystack[i:], needle) {
			before, _ := utf8.DecodeLastRuneInString(haystack[:i])
			if (i == 0 || (!isWord(before) && before != '.')) && after(haystack[i+len(needle):]) {
				return true
			}
		}
		if i == len(haystack) {
			break
		}
		_, size := utf8.DecodeRuneInString(haystack[i:])
		i += size
	}
	return false
}

// namedIn is _named_in.
func namedIn(name, haystack string) bool {
	stem := strings.TrimSuffix(name, ".py")
	if !strings.HasSuffix(name, ".py") {
		stem = name
	}
	dotted := strings.ReplaceAll(stem, "/", ".")
	if strings.Contains(haystack, name) || (dotted != stem && strings.Contains(haystack, dotted)) {
		return true
	}
	// (?![\w])
	notWord := func(rest string) bool {
		r, _ := utf8.DecodeRuneInString(rest)
		return rest == "" || !isWord(r)
	}
	if dotted == stem && occurs(haystack, stem, notWord) {
		return true
	}
	parts := strings.Split(dotted, ".")
	last := parts[len(parts)-1]
	if !strings.HasSuffix(name, ".py") || !(strings.HasPrefix(last, "test") || strings.HasSuffix(last, "_test")) {
		return false
	}
	// (?=\.|::|\s|$) with re.M: a dot, "::", whitespace, a line's end or the text's end.
	ends := func(rest string) bool {
		r, _ := utf8.DecodeRuneInString(rest)
		return rest == "" || r == '.' || strings.HasPrefix(rest, "::") || pyIsSpace(r)
	}
	for index := 1; index < len(parts); index++ {
		if occurs(haystack, strings.Join(parts[index:], "."), ends) {
			return true
		}
	}
	return false
}

// JoinOpts are join_lanes's keyword arguments. Clock nil is time.monotonic; KeepRef nil is None.
type JoinOpts struct {
	LaneFolders  map[string]string
	LaneBranches map[string]string
	MoveOnRed    bool
	KeepRef      func(lane string) string
	Clock        func() float64
}

var started0 = time.Now()

func monotonic() float64 { return time.Since(started0).Seconds() }

// round1 is round(x, 1).
func round1(x float64) float64 { return pyjson.Round(x, 1) }

func asLanding(err error) *LandingError {
	var le *LandingError
	if errors.As(err, &le) {
		return le
	}
	return nil
}

// JoinLanes is join_lanes: bring the lanes together, section 8.1: check, land in the join worktree, run the whole suite
// there, move the ticket's branch, clean up. tasks: every lanes-part task in plan order, {"task", "lane", "lane_commit"}.
// runSuite(folder) runs the whole suite and returns at least {"passed", "exit_code", "seconds", "output_tail"}; a
// *LandingError it returns refuses the join. The result's "status" is JOINED, INTERACTION or REFUSED. The error is non-nil
// only where Python lets an exception out: a runSuite error of another type, or a LandingError from reading the ticket's
// HEAD after the suite.
func JoinLanes(project, cellRepo, joinRepo, joinBranch, fork string, tasksIn []*pyjson.Map, testFiles map[string][]string,
	runSuite func(folder string) (*pyjson.Map, error), opts JoinOpts) (*pyjson.Map, error) {
	clock := opts.Clock
	if clock == nil {
		clock = monotonic
	}
	laneFolders := opts.LaneFolders
	laneBranches := opts.LaneBranches
	cellRepo, joinRepo = purePath(cellRepo), purePath(joinRepo)
	var tasks []*pyjson.Map
	for _, item := range tasksIn {
		copied := item.Copy()
		laneValue, taskValue := "", ""
		if pyjson.Truthy(item.Get("lane")) {
			laneValue = str(item.Get("lane"))
		}
		if pyjson.Truthy(item.Get("task")) {
			taskValue = str(item.Get("task"))
		}
		copied.Set("lane", laneValue)
		copied.Set("task", taskValue)
		tasks = append(tasks, copied)
	}
	laneOf := func(t *pyjson.Map) string { return t.Get("lane").(string) }
	var order []string
	byLane := map[string][]string{}
	for _, item := range tasks {
		lane := laneOf(item)
		if _, ok := byLane[lane]; !ok {
			order = append(order, lane)
			byLane[lane] = []string{}
		}
		if pyjson.Truthy(item.Get("lane_commit")) {
			byLane[lane] = append(byLane[lane], str(item.Get("lane_commit")))
		}
	}
	seconds := pyjson.NewMap()
	result := pyjson.M("status", "REFUSED", "fork", fork, "base", nil, "tip", nil, "branch_moved", false, "ticket_head", nil,
		"lanes", append([]string{}, order...), "landed", []any{}, "set_aside", []any{}, "tasks_without_commit", []any{}, "suite", nil,
		"interaction", nil, "refused", nil, "resumed", false, "moved_branch", nil, "removed", []any{}, "left", []any{},
		"seconds", seconds)
	aside := map[string]*pyjson.Map{}
	tips := map[string]string{}

	refuse := func(code, reason, commitSha string, left []string) *pyjson.Map {
		result.Update(pyjson.M("status", "REFUSED", "refused", pyjson.M("code", code, "reason", reason, "commit", orNone(commitSha)), "set_aside", []any{}))
		result.Set("left", append(toAny(left), pyjson.List(result.Get("left"))...))
		done := run([]string{"rev-parse", "HEAD"}, cellRepo)
		if done.ReturnCode == 0 {
			result.Set("ticket_head", pyStrip(done.Stdout))
		} else {
			result.Set("ticket_head", nil)
		}
		return result
	}
	timed := func(name string, started float64) { seconds.Set(name, round1(clock()-started)) }
	setAside := func(lane string, because []any) {
		if entry, ok := aside[lane]; ok {
			entry.Set("because", append(pyjson.List(entry.Get("because")), because...))
			return
		}
		var laneTasks []string
		for _, t := range tasks {
			if laneOf(t) == lane {
				laneTasks = append(laneTasks, str(t.Get("task")))
			}
		}
		aside[lane] = pyjson.M("lane", lane, "tasks", toAny(laneTasks), "lane_commits", toAny(byLane[lane]), "because", because)
	}
	kept := func() []string {
		out := []string{}
		for _, lane := range order {
			if aside[lane] == nil {
				out = append(out, lane)
			}
		}
		return out
	}

	var headSha, tip, where string
	var landed []any
	early, err := func() (*pyjson.Map, error) {
		var err error
		if fork, err = commit(project, fork); err != nil {
			return nil, err
		}
		result.Set("fork", fork)
		if len(order) < 2 || contains(order, "") {
			return refuse("one-lane", "Lanes are joined only when two or more were opened and every task names its lane; "+
				"with one lane the build stays in order on the ticket's branch, and there is nothing to land.", "", nil), nil
		}
		started := clock()
		for _, lane := range order {
			previous := fork
			var problem *pyjson.Map
			for _, rev := range byLane[lane] {
				done := run([]string{"rev-parse", "--verify", "-q", rev + "^{commit}"}, project)
				sha := pyStrip(done.Stdout)
				if done.ReturnCode != 0 || !ShaRE.MatchString(sha) {
					problem = pyjson.M("why", LaneHistory, "commit", rev, "detail", head(rev, 10)+" is not a commit in this repository")
					break
				}
				ps, err := parentsOf(project, sha)
				if err != nil {
					return nil, err
				}
				if !sameList(ps, []string{previous}) {
					problem = pyjson.M("why", LaneHistory, "commit", sha, "detail", fmt.Sprintf("%s does not follow %s", head(sha, 10), head(previous, 10)))
					break
				}
				previous = sha
			}
			branch := laneBranches[lane]
			laneTip := ""
			if branch != "" {
				laneTip = pyStrip(run([]string{"rev-parse", "--verify", "-q", "refs/heads/" + branch}, project).Stdout)
			}
			tips[lane] = laneTip
			if problem == nil && laneTip != "" && laneTip != previous {
				unrecorded := pyFields(run([]string{"rev-list", previous + ".." + laneTip}, project).Stdout)
				problem = pyjson.M("why", Unrecorded, "commits", toAny(unrecorded),
					"detail", fmt.Sprintf("its branch %s is at %s, not at its last task's commit %s", branch, head(laneTip, 10), head(previous, 10)))
			}
			if problem != nil {
				setAside(lane, []any{problem})
			}
		}
		timed("check", started)

		if headSha, err = commit(cellRepo, "HEAD"); err != nil {
			return nil, err
		}
		if len(dirty(cellRepo, false)) > 0 {
			return refuse("cell-dirty", "The ticket's own checkout has uncommitted changes to tracked files, so nothing was landed.", "", nil), nil
		}

		landingOrder := func() ([]string, error) {
			lanes := kept()
			commitsOf := map[string][]string{}
			for _, lane := range lanes {
				commitsOf[lane] = byLane[lane]
			}
			clashes, err := Overlaps(project, fork, lanes, commitsOf, testFiles)
			if err != nil {
				return nil, err
			}
			for _, item := range clashes {
				setAside(str(item.Get("lane")), []any{pyjson.M("other", item.Get("other"), "file", item.Get("file"), "why", item.Get("why"))})
			}
			out := []string{}
			for _, t := range tasks {
				if aside[laneOf(t)] == nil && pyjson.Truthy(t.Get("lane_commit")) {
					sha, err := commit(project, str(t.Get("lane_commit")))
					if err != nil {
						return nil, err
					}
					out = append(out, sha)
				}
			}
			return out, nil
		}

		var earlier *pyjson.Map
		base := fork
		if headSha != fork {
			candidates, err := landingOrder()
			if err != nil {
				return nil, err
			}
			if earlier, err = AlreadyLanded(cellRepo, fork, candidates); err != nil {
				return nil, err
			}
			if earlier == nil {
				copies := 0
				if len(candidates) > 0 {
					if copies, err = TrailingCopies(cellRepo, candidates); err != nil {
						return nil, err
					}
				}
				base = headSha
				if copies > 0 {
					if base, err = commit(cellRepo, fmt.Sprintf("HEAD~%d", copies)); err != nil {
						return nil, err
					}
				}
				out, err := ok([]string{"diff", "--name-only", "--no-renames", fork, base}, cellRepo, "git-failed",
					"Git could not compare the ticket's branch with the fork point")
				if err != nil {
					return nil, err
				}
				var movedFiles []string
				for _, n := range pySplitlines(out) {
					if n != "" {
						movedFiles = append(movedFiles, n)
					}
				}
				sort.Strings(movedFiles)
				out, err = ok([]string{"rev-list", "--reverse", fork + ".." + base}, cellRepo, "git-failed", "Git could not read the ticket's branch")
				if err != nil {
					return nil, err
				}
				movedCommits := toAny(pyFields(out))
				if base != fork {
					result.Set("moved_branch", pyjson.M("from", fork, "to", base, "commits", movedCommits, "files", toAny(movedFiles)))
					moved := setOf(movedFiles)
					for _, lane := range kept() {
						files := map[string]bool{}
						for _, rev := range byLane[lane] {
							names, err := ChangedBy(project, rev)
							if err != nil {
								return nil, err
							}
							for _, n := range names {
								files[n] = true
							}
						}
						hit := map[string]bool{}
						for n := range files {
							if moved[n] {
								hit[n] = true
							}
						}
						for _, pair := range Unrepresentable(files, moved) {
							hit[pair[0]] = true
						}
						if len(hit) > 0 {
							var because []any
							for _, n := range sortedSet(hit) {
								because = append(because, pyjson.M("why", BranchMoved, "file", n, "commits", movedCommits))
							}
							setAside(lane, because)
						}
					}
				}
				if copies > 0 {
					candidates, err := landingOrder()
					if err != nil {
						return nil, err
					}
					if earlier, err = AlreadyLanded(cellRepo, fork, candidates); err != nil {
						return nil, err
					}
					if earlier == nil {
						base = headSha
						movedBranch := pyjson.NewMap()
						if m := pyjson.Dict(result.Get("moved_branch")); m != nil {
							movedBranch = m.Copy()
						}
						result.Set("moved_branch", movedBranch.Set("to", headSha))
					}
				}
			}
		}
		commits, err := landingOrder()
		if err != nil {
			return nil, err
		}
		withoutCommit := func() []any {
			out := []any{}
			for _, t := range tasks {
				if aside[laneOf(t)] == nil && !pyjson.Truthy(t.Get("lane_commit")) {
					out = append(out, str(t.Get("task")))
				}
			}
			return out
		}
		result.Set("tasks_without_commit", withoutCommit())
		taskOf := map[string]*pyjson.Map{}
		for _, t := range tasks {
			if pyjson.Truthy(t.Get("lane_commit")) && aside[laneOf(t)] == nil {
				sha, err := commit(project, str(t.Get("lane_commit")))
				if err != nil {
					return nil, err
				}
				taskOf[sha] = t
			}
		}
		laneOfCommit := func(sha string) string {
			if t := taskOf[sha]; t != nil {
				return laneOf(t)
			}
			return ""
		}
		if earlier != nil {
			result.Set("resumed", true)
			landed, tip, where, base = pyjson.List(earlier.Get("landed")), headSha, cellRepo, str(earlier.Get("base"))
		} else {
			started := clock()
			var made *pyjson.Map
			for {
				made, err = Land(project, joinRepo, joinBranch, base, commits)
				if err == nil {
					break
				}
				exc := asLanding(err)
				if exc == nil {
					return nil, err
				}
				lane := laneOfCommit(exc.Commit)
				if (exc.Code != "cherry-pick-failed" && exc.Code != "patch-id-mismatch") || lane == "" || len(exc.Left) > 0 {
					return nil, err
				}
				setAside(lane, []any{pyjson.M("why", DidNotApply, "commit", orNone(exc.Commit), "detail", head(exc.Message, 600))})
				var still []string
				for _, sha := range commits {
					if aside[laneOfCommit(sha)] == nil {
						still = append(still, sha)
					}
				}
				commits = still
			}
			timed("land", started)
			landed, tip, where = pyjson.List(made.Get("landed")), str(made.Get("tip")), joinRepo
		}
		result.Set("base", base)
		result.Set("tip", tip)
		var withTasks []any
		for _, item := range landed {
			entry := pyjson.Dict(item)
			t := taskOf[str(entry.Get("lane_commit"))]
			withTasks = append(withTasks, pyjson.M("task", str(t.Get("task")), "lane", str(t.Get("lane"))).Update(entry))
		}
		if withTasks == nil {
			withTasks = []any{}
		}
		result.Set("landed", withTasks)
		result.Set("tasks_without_commit", withoutCommit())
		return nil, nil
	}()
	if err != nil {
		exc := asLanding(err)
		if exc == nil {
			return nil, err
		}
		return refuse(exc.Code, exc.Message, exc.Commit, exc.Left), nil
	}
	if early != nil {
		return early, nil
	}
	setAsideList := []any{}
	for _, lane := range order {
		if aside[lane] != nil {
			setAsideList = append(setAsideList, aside[lane])
		}
	}
	result.Set("set_aside", setAsideList)

	// 8.1 step 3: the whole suite on the landed tip. Anything that stops here leaves the ticket's branch where it was.
	early, err = func() (*pyjson.Map, error) {
		started := clock()
		ran, err := runSuite(where)
		if err != nil {
			return nil, err
		}
		run_ := ran.Copy()
		timed("suite", started)
		ranOn := pyStrip(run([]string{"rev-parse", "HEAD"}, where).Stdout)
		suite := pyjson.NewMap()
		for _, key := range []string{"command", "exit_code", "passed", "seconds", "output_tail"} {
			suite.Set(key, run_.Get(key))
		}
		whereIs := "cell checkout"
		if where == joinRepo {
			whereIs = "join worktree"
		}
		suite.Update(pyjson.M("scope", "whole suite", "ran_on", ranOn, "where", whereIs))
		result.Set("suite", suite)
		if ranOn != tip {
			left := []string{}
			if where == joinRepo {
				left = undoJoin(project, joinRepo, joinBranch)
			}
			return refuse("suite-moved-head", fmt.Sprintf("The test command changed the checked-out commit (%s, not %s), so its "+
				"result is not a run of the landed work. Nothing was landed.", head(ranOn, 10), head(tip, 10)), "", left), nil
		}
		if !pyjson.Truthy(run_.Get("passed")) {
			result.Set("status", "INTERACTION")
			found, err := interaction(where, run_, pyjson.List(result.Get("landed")), kept(), order, testFiles)
			if err != nil {
				return nil, err
			}
			result.Set("interaction", found)
			if !opts.MoveOnRed {
				result.Set("ticket_head", headSha)
				result.Set("branch_moved", headSha == tip && len(landed) > 0)
				return result, nil
			}
		}
		if where == joinRepo {
			started := clock()
			if err := FastForward(cellRepo, tip); err != nil {
				return nil, err
			}
			timed("fast_forward", started)
		}
		return nil, nil
	}()
	if err != nil {
		exc := asLanding(err)
		if exc == nil {
			return nil, err
		}
		left := []string{}
		if where == joinRepo {
			left = undoJoin(project, joinRepo, joinBranch)
		}
		return refuse(exc.Code, exc.Message, exc.Commit, left), nil
	}
	if early != nil {
		return early, nil
	}

	ticketHead, err := commit(cellRepo, "HEAD")
	if err != nil {
		return nil, err
	}
	result.Set("ticket_head", ticketHead)
	result.Set("branch_moved", ticketHead == tip && len(landed) > 0)
	if result.Get("status") != "INTERACTION" {
		result.Set("status", "JOINED")
	}

	// Clean up, only now that every landed commit is on the ticket's branch.
	started := clock()
	landedLanes := kept()
	left := []string{}
	var removableAside []string
	for _, item := range setAsideList {
		entry := pyjson.Dict(item)
		lane := str(entry.Get("lane"))
		tipOf := tips[lane]
		if tipOf == "" {
			commits := stringsOf(entry.Get("lane_commits"))
			for i := len(commits) - 1; i >= 0; i-- {
				if run([]string{"cat-file", "-e", commits[i] + "^{commit}"}, project).ReturnCode == 0 {
					tipOf = commits[i]
					break
				}
			}
		}
		entry.Set("tip", orNone(tipOf))
		entry.Set("kept_as", nil)
		if tipOf == "" {
			removableAside = append(removableAside, lane)
			continue
		}
		ref := ""
		if opts.KeepRef != nil {
			ref = opts.KeepRef(lane)
		}
		if ref != "" && strings.HasPrefix(ref, "refs/mach/") && run([]string{"update-ref", ref, tipOf}, project).ReturnCode == 0 {
			entry.Set("kept_as", ref)
			removableAside = append(removableAside, lane)
		} else if branch, ok := laneBranches[lane]; ok {
			left = append(left, fmt.Sprintf("the branch %s (lane %s was set aside; its work is kept on it)", branch, lane))
		}
	}
	foldersOf := func(lanes []string) []string {
		out := []string{}
		for _, lane := range lanes {
			if folder, ok := laneFolders[lane]; ok {
				out = append(out, purePath(folder))
			}
		}
		return out
	}
	branchesOf := func(lanes []string) []string {
		out := []string{}
		for _, lane := range lanes {
			if branch, ok := laneBranches[lane]; ok {
				out = append(out, branch)
			}
		}
		return out
	}
	folders, branches := foldersOf(order), branchesOf(order)
	cleanup := func() error {
		more, err := Remove(project, []string{joinRepo}, []string{joinBranch}, "")
		if err != nil {
			return err
		}
		left = append(left, more...)
		if more, err = Remove(project, foldersOf(landedLanes), branchesOf(landedLanes), tip); err != nil {
			return err
		}
		left = append(left, more...)
		if more, err = Remove(project, foldersOf(removableAside), branchesOf(removableAside), ""); err != nil {
			return err
		}
		left = append(left, more...)
		return nil
	}
	if err := cleanup(); err != nil {
		left = append(left, "cleanup stopped: "+err.Error())
	}
	timed("cleanup", started)
	result.Set("left", toAny(left))
	removed := []any{}
	for _, folder := range append([]string{joinRepo}, folders...) {
		if !exists(folder) {
			if registered, _ := registeredAs(project, folder); !registered {
				removed = append(removed, folder)
			}
		}
	}
	for _, branch := range append([]string{joinBranch}, branches...) {
		if !branchExists(project, branch) {
			removed = append(removed, branch)
		}
	}
	result.Set("removed", removed)
	return result, nil
}

// interaction is _interaction: what the joined suite's failure says (8.3).
func interaction(where string, ran *pyjson.Map, landed []any, landedLanes, order []string, testFiles map[string][]string) (*pyjson.Map, error) {
	output := ""
	for _, key := range []string{"output", "output_tail"} {
		if v := ran.Get(key); pyjson.Truthy(v) {
			output = str(v)
			break
		}
	}
	failing := FailingTests(output)
	haystack := strings.Join(failing, "\n")
	if haystack == "" {
		haystack = output
	}
	var laneOrder []string
	changed := map[string]map[string]bool{}
	for _, lane := range landedLanes {
		laneOrder = append(laneOrder, lane)
		changed[lane] = map[string]bool{}
	}
	for _, item := range landed {
		entry := pyjson.Dict(item)
		lane := str(entry.Get("lane"))
		if changed[lane] == nil {
			laneOrder = append(laneOrder, lane)
			changed[lane] = map[string]bool{}
		}
		names, err := ChangedBy(where, str(entry.Get("commit")))
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			changed[lane][n] = true
		}
	}
	frozen := map[string]bool{}
	for _, lane := range order {
		for _, n := range testFiles[lane] {
			frozen[n] = true
		}
	}
	named := []any{}
	for _, lane := range landedLanes {
		var files []string
		for _, n := range sortedSet(changed[lane]) {
			if namedIn(n, haystack) {
				files = append(files, n)
			}
		}
		if len(files) > 0 {
			named = append(named, pyjson.M("lane", lane, "files", toAny(files)))
		}
	}
	fix := map[string]bool{}
	for _, lane := range laneOrder {
		for n := range changed[lane] {
			if !frozen[n] {
				fix[n] = true
			}
		}
	}
	outputTail := output
	if v := ran.Get("output_tail"); pyjson.Truthy(v) {
		outputTail = str(v)
	} else {
		outputTail = tail(output, 3000)
	}
	return pyjson.M("failing", toAny(failing), "lanes_named", named, "lanes", toAny(landedLanes), "fix_files", toAny(sortedSet(fix)),
		"output_tail", outputTail), nil
}

func toAny(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func stringsOf(v any) []string {
	var out []string
	for _, item := range pyjson.List(v) {
		out = append(out, str(item))
	}
	return out
}
