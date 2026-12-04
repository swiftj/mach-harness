package build

// PART B's helpers that read and decide, against build.py on the same project (they write nothing): the words of a failing
// run, spec IDs in tests, committed text, conflict markers, the spec excerpt, moments, what a ticket changed, styling
// findings, the build's timing and the reusable suite run.

import (
	"path/filepath"
	"testing"

	"mach/station/internal/pyjson"
)

func TestTextHelpersArePythons(t *testing.T) {
	outputs := []string{"", "short", "FAIL: test_x\nfoo.py line 3\n", "é" + string(make([]byte, 0)) + "ü\n" + "x\n"}
	long := ""
	for i := 0; i < 400; i++ {
		long += "line é " + string(rune('a'+i%26)) + "\n"
	}
	outputs = append(outputs, long+"test_invite failed here\n"+long, "  \n\t padded test_scenarios \n  ")
	stemLists := [][]string{{}, {""}, {"test_invite"}, {"test_scenarios", "nothing", "test_invite"}, {"line é q"}}
	moments := [][2]any{{"2026-12-01T10:00:00+00:00", "2026-12-01T10:00:01.25+00:00"}, {"2026-12-01T10:00:00Z", "2026-12-01T09:00:00Z"},
		{"2026-12-01T10:00:00+02:00", "2026-12-01T10:00:00+00:00"}, {nil, "2026-12-01T10:00:00+00:00"}, {"x", "y"}, {"2026-12-01", "2026-12-02T00:00:00.05"},
		{5, "2026-12-01"}, {"2026-12-01T10:00:00.123456+00:00", "2026-12-01T10:00:00.123457+00:00"}}
	paths := []string{"tests/test_a.py", "a.", ".hidden", "a.b.", "x/y.tar.gz", "noext", "..a", "a/b/", "", ".", "__init__.py", "dir.d/file"}
	var momentInput []any
	for _, m := range moments {
		momentInput = append(momentInput, []any{m[0], m[1]})
	}
	python := pyCall(t, `
result = {
  "excerpts": [[build.failure_excerpt(o, s) for s in data["stems"]] for o in data["outputs"]],
  "moments": [build.seconds_between(a, b) for a, b in data["moments"]],
  "paths": [[Path(p).stem, Path(p).suffix] for p in data["paths"]],
  "failed": [build.FAILED_TEST_RE.findall(o) for o in data["failing"]],
}`, map[string]any{"outputs": outputs, "stems": stemLists, "moments": momentInput, "paths": paths, "failing": failingOutputs})
	golang := goCall(t, func() (any, error) {
		var excerpts, secs, ps, failed []any
		for _, o := range outputs {
			var row []any
			for _, s := range stemLists {
				row = append(row, FailureExcerpt(o, s))
			}
			excerpts = append(excerpts, row)
		}
		for _, m := range moments {
			secs = append(secs, secondsOrNone(m[0], m[1]))
		}
		for _, p := range paths {
			ps = append(ps, []any{bPathStem(p), bPathSuffix(p)})
		}
		for _, o := range failingOutputs {
			failed = append(failed, bAnyList(FailedTestRe.FindAllString(o, -1)))
		}
		return pyjson.M("excerpts", excerpts, "moments", secs, "paths", ps, "failed", failed), nil
	})
	sameJSON(t, "text helpers", python["result"], golang["result"])
}

var failingOutputs = []string{
	"FAIL: test_a (tests.T)\nERROR: test_b (tests.T)\nok\n",
	"FAILED tests/test_x.py::test_y - assert 1\nFAILED (failures=2)\nFAILED x\n",
	"--- FAIL: TestThing (0.00s)\n\n\n   ✕ renders the list (5 ms)\nnot ok 3 - something\nnot ok\n",
	"  FAIL: indented\nFAIL:nospace\n",
}

// idsProject is a ticket whose checkout holds test files that name spec IDs in several spellings, with history.
func idsProject(t *testing.T) (project string) {
	t.Helper()
	fixedGit(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project = filepath.Join(dir, "project")
	gitT(t, dir, "init", "-q", "-b", "main", project)
	commitIn(t, project, map[string]string{"README.md": "# x\n", "app/ui.tsx": "export const A = 1;\n"}, "first")
	baseline := gitT(t, project, "rev-parse", "HEAD")
	commitIn(t, project, map[string]string{
		"tests/test_a.py":   "# Proves FR-01 and INV-02.\n# fr03 fr_04 FR 05 ac-06\nx_FR-07 FR-088\n# İnv-09 ınv10 KR-11\n",
		"app/ui.tsx":        "export const A = 1;\nconst s = <div style={{color: 'red'}} />;\nconst c = '#ff00ff';\nconst d = '&#123';\nconst e = '#abcd';\n",
		"app/page.html":     "<p style=\"x\">é</p>\n",
		"tests/markers.txt": "a\n=======\nb\n",
		"tests/end.txt":     ">>>>>>> theirs\n",
		"tests/mid.txt":     "<<<<<<<\n",
	}, "ticket work")
	commitIn(t, project, map[string]string{"app/second.py": "x = 1\n"}, "more ticket work")
	// Not committed: git's output must be UTF-8 (Python's git() raises otherwise), but a test file read from disk need not be.
	putFiles(t, project, map[string]string{"tests/test_b.py": "\xff\xfe bytes FR-12\n<<<<<<< HEAD\n"})
	spec := pyjson.M("invariants", []any{pyjson.M("id", "INV-02", "text", "i"), pyjson.M("id", "INV-01")},
		"functional_requirements", []any{pyjson.M("id", "FR-01"), pyjson.M("id", "FR-03"), pyjson.M("text", "no id")},
		"scenarios", []any{pyjson.M("id", "AC-06"), pyjson.M("id", "FR-01")},
		"decision_matrix", pyjson.M("rules", []any{pyjson.M("id", "R1", "covers", []any{"FR-01", "FR-03"}), pyjson.M("id", "R2", "covers", []any{"AC-99"})},
			"cases", []any{pyjson.M("rule", "R1"), pyjson.M("rule", "R2"), pyjson.M("rule", "R1")}))
	state := pyjson.M("baseline", baseline, "loop", 1, "tasks", []any{}, "main_merges", []any{})
	putFiles(t, project, map[string]string{
		".factory/worktrees/T-1/cell.json":  pyjson.Pretty(pyjson.M("ticket_id", "T-1")),
		".factory/worktrees/T-1/spec.json":  pyjson.Pretty(spec),
		".factory/worktrees/T-1/build.json": pyjson.Pretty(state),
	})
	return project
}

func TestSpecAndTestHelpersArePythons(t *testing.T) {
	project := idsProject(t)
	wanted := []string{"FR-01", "INV-02", "FR-03", "FR-04", "FR-05", "AC-06", "FR-07", "FR-08", "INV-09", "INV-10", "KR-11", "FR-12", "XX-1"}
	names := []string{"tests/test_a.py", "tests/test_b.py", "tests/test_a.py", "missing.py"}
	committedNames := []string{"tests/test_a.py", "missing.py", "README.md"}
	markerNames := []string{"tests/test_b.py", "tests/markers.txt", "tests/end.txt", "tests/mid.txt", "README.md", "nothing", "tests"}
	idSets := [][]string{{}, {"FR-01"}, {"AC-06", "FR-03"}, {"AC-99"}, {"nope"}}
	texts := []string{"no ids", "FR-01 and FR-03", "FR-01 FR-77 INV-1 AC-06", "FR-012"}
	python := pyCall(t, `
cell = build.Cell(Path(data["project"]), "T-1")
missing, respelled = build.unnamed_ids(cell, data["wanted"], data["names"])
checks = []
for text in data["texts"]:
    try:
        checks.append(build.check_task_ids(cell, "R1-T01", text, "again"))
    except build.BuildError as exc:
        checks.append([exc.code, str(exc)])
result = {"missing": missing, "respelled": respelled, "committed": build.committed_text(cell, data["committed"]),
          "markers": build.marker_files(cell, data["markers"]), "excerpts": [build.spec_excerpt(cell, ids) for ids in data["ids"]],
          "spec_ids": build.spec_ids(cell), "checks": checks, "between": build.files_between(cell, "HEAD~2", "HEAD"),
          "sides": build.conflict_sides(cell, "HEAD", "HEAD~1"), "log": build.side_log(cell, "HEAD~2", "HEAD", "app/ui.tsx"),
          "ancestor": [build.is_ancestor(cell, "HEAD~1"), build.is_ancestor(cell, ""), build.is_ancestor(cell, "HEAD", "HEAD~1")],
          "merging": build.merging_commit(cell)}
changes = build.own_changes(cell)
result["changes"] = changes
result["diff_args"] = build.diff_args(changes)
result["ui"] = build.ui_findings(cell, changes)
`, map[string]any{"project": project, "wanted": wanted, "names": names, "markers": markerNames, "ids": idSets, "texts": texts, "committed": committedNames})
	golang := goCall(t, func() (any, error) {
		cell, err := NewCell(project, "T-1")
		if err != nil {
			return nil, err
		}
		missing, respelled, err := UnnamedIDs(cell, wanted, names)
		if err != nil {
			return nil, err
		}
		var checks, excerpts []any
		for _, text := range texts {
			if err := CheckTaskIDs(cell, "R1-T01", text, "again"); err != nil {
				refusal, _ := AsBuildError(err)
				checks = append(checks, []any{refusal.Code, refusal.Message})
			} else {
				checks = append(checks, nil)
			}
		}
		for _, ids := range idSets {
			excerpts = append(excerpts, SpecExcerpt(cell, ids))
		}
		ids, ok := SpecIDs(cell)
		var specIDs any
		if ok {
			specIDs = bAnyList(ids)
		}
		changes := OwnChanges(cell)
		return pyjson.M("missing", bAnyList(missing), "respelled", bAnyList(respelled), "committed", CommittedText(cell, committedNames),
			"markers", bAnyList(MarkerFiles(cell, markerNames)), "excerpts", excerpts, "spec_ids", specIDs, "checks", checks,
			"between", bAnyList(FilesBetween(cell, "HEAD~2", "HEAD")), "sides", ConflictSides(cell, "HEAD", "HEAD~1"),
			"log", bAnyList(SideLog(cell, "HEAD~2", "HEAD", "app/ui.tsx")),
			"ancestor", []any{isAncestor(cell, "HEAD~1"), isAncestor(cell, ""), IsAncestor(cell, "HEAD", "HEAD~1")},
			"merging", bNoneIfEmpty(MergingCommit(cell)),
			"changes", changes, "diff_args", bAnyList(DiffArgs(changes)), "ui", bAnyList(UIFindings(cell, changes))), nil
	})
	sameJSON(t, "spec and test helpers", python["result"], golang["result"])
}

// TestOwnChangesAfterAMergeArePythons: once main was merged into the branch, the ticket's own commits' files, compared with
// the newest main it holds.
func TestOwnChangesAfterAMergeArePythons(t *testing.T) {
	fixedGit(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, work, _ := worktreeProject(t, dir, false, nil)
	baseline := gitT(t, work, "rev-parse", "HEAD")
	commitIn(t, work, map[string]string{"app/a.tsx": "<b style='x'>\n"}, "ticket work")
	commitIn(t, project, map[string]string{"docs/main.md": "m\n", "app/b.tsx": "#fff\n"}, "main work")
	mainCommit := gitT(t, project, "rev-parse", "HEAD")
	gitT(t, work, "merge", "-q", "--no-edit", "main")
	commitIn(t, work, map[string]string{"app/a.tsx": "<b style='y'>\nconst c = '#123456';\n", "app/c.py": "c\n"}, "more ticket work")
	commitIn(t, project, map[string]string{"docs/later.md": "l\n"}, "main moves on")
	state := pyjson.M("baseline", baseline, "tasks", []any{}, "main_merges", []any{"skip", pyjson.M("main_commit", mainCommit), pyjson.M("main_commit", "")})
	putFiles(t, filepath.Dir(work), map[string]string{"build.json": pyjson.Pretty(state)})
	python := pyCall(t, `
cell = build.Cell(Path(data["project"]), "T-1")
changes = build.own_changes(cell)
result = {"changes": changes, "args": build.diff_args(changes), "ui": build.ui_findings(cell, changes)}
`, map[string]any{"project": project})
	golang := goCall(t, func() (any, error) {
		cell, err := NewCell(project, "T-1")
		if err != nil {
			return nil, err
		}
		changes := OwnChanges(cell)
		return pyjson.M("changes", changes, "args", bAnyList(DiffArgs(changes)), "ui", bAnyList(UIFindings(cell, changes))), nil
	})
	sameJSON(t, "own_changes after a merge", python["result"], golang["result"])
}

// TestTimingAndReuseArePythons: the build's timing and the reusable suite run, with the other parts' answers (joined_lanes,
// joined_suite_run, struggling_tasks, suite_mode) taken from build.py on the same state.
func TestTimingAndReuseArePythons(t *testing.T) {
	project := idsProject(t)
	head := gitT(t, project, "rev-parse", "HEAD")
	states := []*pyjson.Map{
		pyjson.M("started_at", "2026-12-01T10:00:00+00:00", "baseline", "x", "suite", "green", "test_cmd", "make test",
			"baseline_run", pyjson.M("seconds", 2, "passed", true),
			"tasks", []any{
				pyjson.M("id", "T01", "kind", "test", "status", "done", "commit", "aaa", "at", "2026-12-01T10:01:00+00:00", "loop", 0, "test_run", pyjson.M("scope", "new tests only", "seconds", 0.5)),
				pyjson.M("id", "T02", "kind", "impl", "status", "done", "commit", head, "at", "2026-12-01T10:03:30+00:00", "loop", 0,
					"test_run", pyjson.M("scope", "whole suite", "seconds", 1.25, "exit_code", 0, "command", "make test"))},
			"whole_suite", pyjson.M("runs", 4, "seconds_total", 9.5), "test_time", pyjson.M("focused_runs", 3, "focused_seconds", 1.04),
			"test_file_check", pyjson.M("trusted", true)),
		pyjson.M("started_at", "nonsense", "baseline", "x", "suite", "green", "test_cmd", "make test",
			"tasks", []any{
				pyjson.M("id", "T01", "status", "done", "commit", head, "at", "2026-12-01T10:01:00Z", "test_run", pyjson.M("scope", "whole suite", "seconds", 3, "exit_code", 0, "command", "make test"), "ran_on", "other"),
				pyjson.M("id", "T02", "status", "pending", "test_run", "not a dict")},
			"whole_suite", pyjson.M("runs", true), "test_time", pyjson.M("focused_runs", "2", "focused_seconds", "0.25")),
		pyjson.M("baseline", "x", "suite", "green", "test_cmd", "make test", "tasks", []any{
			pyjson.M("id", "T01", "status", "done", "commit", head, "test_run", pyjson.M("scope", "whole suite", "seconds", 3, "exit_code", 0, "command", "make test"), "ran_on", head)}),
	}
	finals := []*pyjson.Map{pyjson.M("seconds", 4.5), pyjson.M("seconds", 4, "reused_from", "T02"), pyjson.M()}
	for i, state := range states {
		putFiles(t, project, map[string]string{".factory/worktrees/T-1/build.json": pyjson.Pretty(state)})
		python := pyCall(t, `
cell = build.Cell(Path(data["project"]), "T-1")
result = {"timing": [build.timing(cell, final) for final in data["finals"]], "reuse": build.reusable_suite_run(cell),
          "joined": build.joined_lanes(cell), "joined_run": build.joined_suite_run(cell), "struggling": build.struggling_tasks(cell),
          "mode": build.suite_mode(cell)}
`, map[string]any{"project": project, "finals": []any{finals[0], finals[1], finals[2]}})
		answer, _ := python["result"].(map[string]any)
		if answer["joined"] != nil || answer["joined_run"] != nil {
			t.Fatalf("state %d: the fixture has no lanes", i)
		}
		struggling := []string{}
		for _, name := range answer["struggling"].([]any) {
			struggling = append(struggling, name.(string))
		}
		mode := answer["mode"].(string)
		saved := []any{needJoinedLanes, needJoinedSuiteRun, needStrugglingTasks, needSuiteMode}
		needJoinedLanes = func(*Cell) *pyjson.Map { return nil }
		needJoinedSuiteRun = func(*Cell) (*pyjson.Map, error) { return nil, nil }
		needStrugglingTasks = func(*Cell) []string { return struggling }
		needSuiteMode = func(*Cell) string { return mode }
		golang := goCall(t, func() (any, error) {
			cell, err := NewCell(project, "T-1")
			if err != nil {
				return nil, err
			}
			var timings []any
			for _, final := range finals {
				timings = append(timings, Timing(cell, final))
			}
			reuse, err := ReusableSuiteRun(cell)
			if err != nil {
				return nil, err
			}
			return pyjson.M("timing", timings, "reuse", mapOrNone(reuse), "joined", nil, "joined_run", nil, "struggling", bAnyList(struggling), "mode", mode), nil
		})
		needJoinedLanes = saved[0].(func(*Cell) *pyjson.Map)
		needJoinedSuiteRun = saved[1].(func(*Cell) (*pyjson.Map, error))
		needStrugglingTasks = saved[2].(func(*Cell) []string)
		needSuiteMode = saved[3].(func(*Cell) string)
		sameJSON(t, "timing and reuse", python["result"], golang["result"])
	}
}
