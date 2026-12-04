package landing

// The scenarios of tests/test_landing.py, each run on both sides by parity (parity_test.go).

import (
	"os"
	"path/filepath"
	"testing"

	"mach/station/internal/pyjson"
)

func taskList(tasks []any) []*pyjson.Map {
	var out []*pyjson.Map
	for _, t := range tasks {
		out = append(out, pyjson.Dict(t))
	}
	return out
}

func commitOf(tasks []any, i int) string { return str(pyjson.Dict(tasks[i]).Get("lane_commit")) }

func TestJoin(t *testing.T) {
	interactionPlan := []task{
		{"T01", "L1", "test", "Alpha plugin", fileOf("tests/test_alpha.py", "import os, unittest\n# alpha\n")},
		{"T02", "L2", "test", "Beta plugin", fileOf("tests/test_beta.py", "import os, unittest\n# beta\n")},
		{"T03", "L1", "impl", "Alpha", fileOf("app/plugins/alpha.py", "NAME = 'alpha'\n")},
		{"T04", "L2", "impl", "Beta", fileOf("app/plugins/beta.py", "NAME = 'beta'\n")},
	}
	failing := "......\n======\nFAIL: test_only_alpha (tests.test_alpha.T.test_only_alpha)\n------\nTraceback\n" +
		"FAIL: test_only_beta (tests.test_beta.T)\nAssertionError: ['alpha.py', 'beta.py'] != ['beta.py']\n\nFAILED (failures=2)\n"
	cases := map[string]func(f *fixture){
		"two lanes":   func(f *fixture) { f.join(f.buildLanes(two, nil), laneTests(two)) },
		"three lanes": func(f *fixture) { f.join(f.buildLanes(three, nil), laneTests(three)) },
		"lanes finished out of order": func(f *fixture) {
			f.join(f.buildLanes(three, []string{"L3", "L2", "L1"}), laneTests(three))
		},
		"a lane with no commits": func(f *fixture) {
			plan := append(append([]task{}, two...), task{"T05", "L3", "docs", "Nothing to change", fileOf("docs/x.md", "x\n")})
			f.join(f.buildLanes(plan, nil, "T05"), laneTests(plan))
		},
		"one lane": func(f *fixture) {
			plan := []task{two[0], two[2]}
			f.join(f.buildLanes(plan, nil), laneTests(plan))
		},
		"no tasks": func(f *fixture) { f.join([]any{}, pyjson.NewMap()) },
		"a shared file": func(f *fixture) {
			plan := []task{two[0], two[1],
				{"T03", "L1", "impl", "Alpha", fileOf("app/alpha.py", implOf("alpha", "a"), "app/util.py", "X = 1\n")},
				{"T04", "L2", "impl", "Beta", fileOf("app/beta.py", implOf("beta", "b"), "app/util.py", "X = 2\n")}}
			f.join(f.buildLanes(plan, []string{"L2", "L1"}), laneTests(plan))
		},
		"a shared file, kept under a ref that is not MACH's": func(f *fixture) {
			plan := []task{two[0], two[1],
				{"T03", "L1", "impl", "Alpha", fileOf("app/alpha.py", implOf("alpha", "a"), "app/util.py", "X = 1\n")},
				{"T04", "L2", "impl", "Beta", fileOf("app/beta.py", implOf("beta", "b"), "app/util.py", "X = 2\n")}}
			f.join(f.buildLanes(plan, nil), laneTests(plan))
			f.A.Set("keep", "other")
		},
		"a shared file, no keep_ref": func(f *fixture) {
			plan := []task{two[0], two[1],
				{"T03", "L1", "impl", "Alpha", fileOf("app/alpha.py", implOf("alpha", "a"), "app/util.py", "X = 1\n")},
				{"T04", "L2", "impl", "Beta", fileOf("app/beta.py", implOf("beta", "b"), "app/util.py", "X = 2\n")}}
			f.join(f.buildLanes(plan, nil), laneTests(plan))
			f.A.Set("keep", "none")
		},
		"another lane's test file": func(f *fixture) {
			plan := []task{two[0], two[1], two[2], {"T04", "L2", "impl", "Beta", fileOf("app/beta.py", implOf("beta", "b"),
				"tests/test_alpha.py", testOf("alpha", "alpha", "a")+"# weakened\n")}}
			f.join(f.buildLanes(plan, nil), laneTests(plan))
		},
		"an extra test file both lanes wrote": func(f *fixture) {
			plan := []task{{"T01", "L1", "test", "Alpha rules", fileOf("tests/test_alpha.py", testOf("alpha", "alpha", "a"), "tests/test_helpers_extra.py", "# one\n")},
				two[1], two[2], {"T04", "L2", "impl", "Beta", fileOf("app/beta.py", implOf("beta", "b"), "tests/test_helpers_extra.py", "# two\n")}}
			f.join(f.buildLanes(plan, nil), laneTests(plan))
		},
		"an earlier lane touching a later lane's test": func(f *fixture) {
			plan := []task{two[0], two[1], {"T03", "L1", "impl", "Alpha", fileOf("app/alpha.py", implOf("alpha", "a"), "tests/test_beta.py", testOf("beta", "beta", "b"))}, two[3]}
			f.join(f.buildLanes(plan, nil), pyjson.M("L1", []any{"tests/test_alpha.py"}, "L2", []any{"tests/test_beta.py"}))
		},
		"clashing only with a set-aside lane": func(f *fixture) {
			plan := []task{two[0], two[1],
				{"T03", "L1", "impl", "Alpha", fileOf("app/alpha.py", implOf("alpha", "a"), "app/util.py", "X = 1\n")},
				{"T04", "L2", "impl", "Beta", fileOf("app/beta.py", implOf("beta", "b"), "app/util.py", "X = 2\n", "app/other.py", "Y = 2\n")},
				three[4], {"T07", "L3", "impl", "Gamma", fileOf("app/gamma.py", implOf("gamma", "c"), "app/other.py", "Y = 3\n")}}
			f.join(f.buildLanes(plan, nil), laneTests(plan))
		},
		"a test file inherited from the fork": func(f *fixture) {
			plan := []task{two[0], two[1], two[2], {"T04", "L2", "impl", "Beta", fileOf("app/beta.py", implOf("beta", "b"), "tests/test_base.py", "# amended\n")}}
			tests := laneTests(plan)
			for _, lane := range tests.Keys() {
				tests.Set(lane, append([]any{"tests/test_base.py"}, pyjson.List(tests.Get(lane))...))
			}
			f.join(f.buildLanes(plan, nil), tests)
		},
		"names differing only by case": func(f *fixture) {
			plan := []task{two[0], two[1], two[2], {"T04", "L2", "impl", "Beta", fileOf("app/beta.py", implOf("beta", "b"), "app/Alpha.py", "X = 2\n")}}
			f.join(f.buildLanes(plan, nil), laneTests(plan))
		},
		"a file that is another lane's folder": func(f *fixture) {
			plan := []task{two[0], two[1], two[2], {"T04", "L2", "impl", "Beta", fileOf("app/beta.py", implOf("beta", "b"), "app/alpha.py/extra.py", "X = 2\n")}}
			f.join(f.buildLanes(plan, nil), laneTests(plan))
		},
		"the joined suite fails": func(f *fixture) {
			f.join(f.buildLanes(interactionPlan, nil), laneTests(interactionPlan))
			f.A.Update(pyjson.M("suite", "fail", "suite_output", failing))
		},
		"the joined suite fails, moving on red": func(f *fixture) {
			f.join(f.buildLanes(interactionPlan, nil), laneTests(interactionPlan))
			f.A.Update(pyjson.M("suite", "fail", "suite_output", failing, "move_on_red", true))
		},
		"the joined suite fails again": func(f *fixture) {
			f.join(f.buildLanes(interactionPlan, nil), laneTests(interactionPlan))
			f.A.Update(pyjson.M("suite", "fail", "suite_output", "boom, no test named\n"))
			f.python()
		},
		"a cherry-pick fails in the join": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.join(tasks, laneTests(two))
			f.A.Update(pyjson.M("runner", "fail-cherry", "bad", commitOf(tasks, 2)))
		},
		"a landed copy whose change differs": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.join(tasks, laneTests(two))
			f.A.Update(pyjson.M("runner", "amend", "bad", commitOf(tasks, 1)))
		},
		"a commit no task recorded": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.commitTask(str(f.folders.Get("L2")), task{"T99", "L2", "docs", "By hand", fileOf("docs/hand.md", "x\n")})
			f.join(tasks, laneTests(two))
		},
		"lane commits out of their order": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			a, b := pyjson.Dict(tasks[0]), pyjson.Dict(tasks[2])
			ca, cb := a.Get("lane_commit"), b.Get("lane_commit")
			a.Set("lane_commit", cb)
			b.Set("lane_commit", ca)
			f.join(tasks, laneTests(two))
		},
		"a lane commit that is not a commit": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			pyjson.Dict(tasks[2]).Set("lane_commit", "0123456789abcdef")
			f.join(tasks, laneTests(two))
		},
		"a ticket branch that moved": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.commitTask(f.cell, task{"T00", "", "docs", "In the cell", fileOf("docs/cell.md", "x\n")})
			f.join(tasks, laneTests(two))
		},
		"a moved branch touching a lane's file": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.commitTask(f.cell, task{"T00", "", "docs", "In the cell", fileOf("app/beta.py", "def beta():\n    return 'mine'\n", "APP/ALPHA.PY", "x\n")})
			f.join(tasks, laneTests(two))
		},
		"a join stopped after landing on a moved branch": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.commitTask(f.cell, task{"T00", "", "docs", "In the cell", fileOf("docs/cell.md", "x\n")})
			f.join(tasks, laneTests(two))
			f.A.Update(pyjson.M("op", "crash", "when", `lambda a, n: "after" if a[:2] == ["merge", "--ff-only"] else None`))
			f.python()
			f.A.Set("op", "join")
		},
		"a dirty cell": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			_ = os.WriteFile(filepath.Join(f.cell, "README.md"), []byte("changed\n"), 0o644)
			f.join(tasks, laneTests(two))
		},
		"a join branch holding other work": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.must(f.project, "branch", joinBranch, f.fork)
			folder := filepath.Join(f.root, "someone")
			f.must(f.project, "worktree", "add", "-q", folder, joinBranch)
			f.commitTask(folder, task{"T42", "", "docs", "Someone's work", fileOf("docs/mine.md", "x\n")})
			f.must(f.project, "worktree", "remove", "--force", folder)
			f.join(tasks, laneTests(two))
		},
		"a join worktree on another branch": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.must(f.project, "worktree", "add", "-q", "-b", "elsewhere", f.joinRepo, f.fork)
			f.join(tasks, laneTests(two))
		},
		"a suite that moves the checked-out commit": func(f *fixture) {
			f.join(f.buildLanes(two, nil), laneTests(two))
			f.A.Set("suite", "move")
		},
		"a suite that cannot run": func(f *fixture) {
			f.join(f.buildLanes(two, nil), laneTests(two))
			f.A.Set("suite", "raise")
		},
		"an earlier join worktree left half made": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.put(f.joinRepo, fileOf("stray.txt", "x\n"))
			f.join(tasks, laneTests(two))
		},
		"uncommitted work in a landed lane": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.put(str(f.folders.Get("L1")), fileOf("app/half.py", "x = \n", "app/__pycache__/x.pyc", "b"))
			f.join(tasks, laneTests(two))
		},
		"a lane folder outside the worktrees": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.folders.Set("L2", filepath.Join(f.root, "elsewhere", "repo"))
			f.join(tasks, laneTests(two))
		},
		"paths through a link": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			link := filepath.Join(filepath.Dir(f.root), "link")
			_ = os.Remove(link)
			if err := os.Symlink(f.root, link); err != nil {
				f.t.Fatal(err)
			}
			moved := func(p string) string { return filepath.Join(link, p[len(f.root):]) }
			f.join(tasks, laneTests(two))
			f.A.Update(pyjson.M("project", moved(f.project), "cell", moved(f.cell), "join", moved(f.joinRepo)))
			folders := pyjson.NewMap()
			for _, lane := range f.folders.Keys() {
				folders.Set(lane, moved(str(f.folders.Get(lane))))
			}
			f.A.Set("folders", folders)
		},
	}
	for _, when := range []string{
		`lambda a, n: "before" if a[0] == "diff-tree" and n == 3 else None`,
		`lambda a, n: "after" if a[:1] == ["branch"] and len(a) == 3 else None`,
		`lambda a, n: "after" if a[0] == "cherry-pick" and n == 1 else None`,
		`lambda a, n: "after" if a[0] == "cherry-pick" and n == 2 else None`,
		`lambda a, n: "before" if a[0] == "cherry-pick" and n == 3 else None`,
		`lambda a, n: "before" if a[0] == "merge" else None`,
		`lambda a, n: "after" if a[0] == "merge" else None`,
		`lambda a, n: "before" if a[:2] == ["worktree", "remove"] and n == 2 else None`,
		`lambda a, n: "after" if a[:2] == ["sparse-checkout", "set"] else None`,
	} {
		cases["stopped: "+when] = func(f *fixture) {
			f.join(f.buildLanes(two, nil), laneTests(two))
			f.A.Update(pyjson.M("op", "crash", "when", when))
			f.python()
			f.A.Set("op", "join")
		}
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) { parity(t, setup) })
	}
}

func TestParts(t *testing.T) {
	cases := map[string]func(f *fixture){
		"land, a cherry-pick that does not apply": func(f *fixture) {
			one := f.commitTask(f.openLane("L1"), task{"T01", "L1", "test", "One", fileOf("README.md", "# One\n")})
			two := f.commitTask(f.openLane("L2"), task{"T02", "L2", "test", "Two", fileOf("README.md", "# Two\n")})
			f.A.Update(pyjson.M("op", "land", "commits", []any{one, two}))
		},
		"land, a commit listed twice": func(f *fixture) {
			one := f.commitTask(f.openLane("L1"), two[0])
			f.A.Update(pyjson.M("op", "land", "commits", []any{one, one}))
		},
		"land, a bad branch name": func(f *fixture) {
			f.A.Update(pyjson.M("op", "land", "commits", []any{}, "join_branch", "join"))
		},
		"land, an option for a commit": func(f *fixture) {
			f.A.Update(pyjson.M("op", "land", "commits", []any{"--all"}))
		},
		"land, a merge commit": func(f *fixture) {
			f.must(f.cell, "merge", "-q", "--no-ff", "-m", "merge", "main")
			f.commitTask(f.cell, task{"T01", "", "docs", "x", fileOf("docs/a.md", "a\n")})
			f.must(f.project, "branch", "side", f.fork)
			f.must(f.project, "checkout", "-q", "side")
			f.put(f.project, fileOf("side.md", "s\n"))
			f.must(f.project, "add", "-A")
			f.must(f.project, "commit", "-q", "-m", "side")
			f.must(f.project, "checkout", "-q", "main")
			f.must(f.project, "merge", "-q", "--no-ff", "-m", "merged", "side")
			f.A.Update(pyjson.M("op", "land", "commits", []any{f.head(f.project)}))
		},
		"overlaps": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.A.Update(pyjson.M("op", "overlaps", "lanes", pyjson.M("L1", []any{commitOf(tasks, 0)}, "L2", []any{commitOf(tasks, 1)}),
				"test_files", pyjson.M("L1", []any{"tests/test_beta.py"}, "L2", []any{})))
		},
		"remove, work that has not landed": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.put(str(f.folders.Get("L1")), fileOf("app/half.py", "x = \n"))
			f.join(tasks, laneTests(two))
			out, _ := pyjson.Loads([]byte(f.python()))
			f.A.Update(pyjson.M("op", "remove", "remove_folders", []any{f.folders.Get("L1")}, "remove_branches", []any{f.branches.Get("L1")},
				"landed_on", pyjson.Dict(out).Get("tip")))
		},
		"remove, as it is": func(f *fixture) {
			f.buildLanes(two, nil)
			f.put(str(f.folders.Get("L1")), fileOf("app/half.py", "x = \n"))
			f.A.Update(pyjson.M("op", "remove", "remove_folders", []any{f.folders.Get("L1"), f.folders.Get("L2")},
				"remove_branches", []any{f.branches.Get("L1"), f.branches.Get("L2")}))
		},
		"remove, a branch with commits that did not land": func(f *fixture) {
			f.buildLanes(two, nil)
			f.A.Update(pyjson.M("op", "remove", "remove_folders", []any{}, "remove_branches", []any{f.branches.Get("L1")}, "landed_on", f.fork))
		},
		"remove, landed on what is not a commit": func(f *fixture) {
			f.A.Update(pyjson.M("op", "remove", "remove_folders", []any{}, "remove_branches", []any{}, "landed_on", "nothing"))
		},
		"remove, only lane folders and branches": func(f *fixture) {
			f.A.Update(pyjson.M("op", "remove", "remove_folders", []any{filepath.Join(f.root, "elsewhere"), filepath.Join(f.project, ".factory", "config.json")},
				"remove_branches", []any{"main", "feature/" + ticket}))
		},
		"remove, what is already gone": func(f *fixture) {
			f.A.Update(pyjson.M("op", "remove", "remove_folders", []any{filepath.Join(f.cellroot, "lanes", "L9", "repo")},
				"remove_branches", []any{"mach-lane/" + ticket + "/L9"}))
		},
		"remove, a folder that is not a worktree": func(f *fixture) {
			f.put(filepath.Join(f.cellroot, "lanes", "L5", "repo"), fileOf("a.txt", "a\n"))
			f.A.Update(pyjson.M("op", "remove", "remove_folders", []any{filepath.Join(f.cellroot, "lanes", "L5", "repo") + "/"},
				"remove_branches", []any{}))
		},
		"set aside, saved and the worktree back to its head": func(f *fixture) {
			repo := filepath.Join(f.root, "sa")
			f.put(repo, fileOf("kept.py", "A = 1\n", "gone.py", "B = 1\n", "other.py", "C = 1\n"))
			f.must(repo, "init", "-q", "-b", "main")
			f.must(repo, "add", "-A")
			f.must(repo, "commit", "-qm", "base")
			_ = os.Remove(filepath.Join(repo, "gone.py"))
			f.put(repo, fileOf("kept.py", "A = 2\n", "new.py", "D = 1\n", "staged.py", "E = 1\n", "dir/inner.py", "F\n"))
			f.must(repo, "add", "staged.py")
			f.put(repo, fileOf("other.py", "C = 2\n"))
			f.A.Update(pyjson.M("op", "set_aside", "repo", repo, "paths", []any{"new.py", "gone.py", "kept.py", "staged.py", "dir"},
				"ref", "refs/mach/lane-files/T/L1/1", "message", "saved [T]"))
		},
		"set aside, in a lane's worktree": func(f *fixture) {
			f.buildLanes(two, nil)
			lane := str(f.folders.Get("L1"))
			f.put(lane, fileOf("app/stray.py", "S = 1\n", "app/alpha.py", "changed\n"))
			f.A.Update(pyjson.M("op", "set_aside", "repo", lane, "paths", []any{"app/stray.py", "app/alpha.py"},
				"ref", "refs/mach/lane-files/"+ticket+"/L1/1", "message", "Uncommitted files in lane L1, set aside at the join ["+ticket+"]"))
		},
		"set aside, a bad ref": func(f *fixture) {
			f.put(f.cell, fileOf("README.md", "A = 2\n"))
			f.A.Update(pyjson.M("op", "set_aside", "repo", f.cell, "paths", []any{"README.md"}, "ref", "refs/mach/bad..ref", "message", "saved [T]"))
		},
		"fast-forward, not a fast-forward": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.A.Update(pyjson.M("op", "fast_forward", "repo", f.folders.Get("L1"), "tip", commitOf(tasks, 1)))
		},
		"fast-forward, already there": func(f *fixture) {
			f.A.Update(pyjson.M("op", "fast_forward", "repo", f.cell, "tip", f.fork))
		},
		"fast-forward, a dirty checkout": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.put(f.cell, fileOf("README.md", "changed\n"))
			f.A.Update(pyjson.M("op", "fast_forward", "repo", f.cell, "tip", commitOf(tasks, 0)))
		},
		"fast-forward": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.A.Update(pyjson.M("op", "fast_forward", "repo", f.cell, "tip", commitOf(tasks, 2)))
		},
		"already landed and trailing copies": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.join(tasks, laneTests(two))
			f.A.Update(pyjson.M("op", "crash", "when", `lambda a, n: "before" if a[:2] == ["worktree", "remove"] else None`))
			f.python()
			var commits []any
			for i := range tasks {
				commits = append(commits, commitOf(tasks, i))
			}
			f.A.Update(pyjson.M("op", "already_landed", "commits", commits))
		},
		"trailing copies": func(f *fixture) {
			tasks := f.buildLanes(two, nil)
			f.join(tasks, laneTests(two))
			f.A.Update(pyjson.M("op", "crash", "when", `lambda a, n: "before" if a[:2] == ["worktree", "remove"] else None`))
			f.python()
			f.commitTask(f.cell, task{"T00", "", "docs", "after", fileOf("docs/late.md", "x\n")})
			f.A.Update(pyjson.M("op", "trailing", "commits", []any{commitOf(tasks, 0), commitOf(tasks, 1), commitOf(tasks, 2), commitOf(tasks, 3)}))
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) { parity(t, setup) })
	}
	_ = taskList
}
