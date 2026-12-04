package build

import (
	"testing"
	"time"

	"mach/station/internal/pyjson"
)

// Part A's functions of a build's state and settings, against build.py on the same state.

func fixedNow(t *testing.T) {
	fixed := time.Date(2026, 12, 4, 10, 30, 0, 0, time.UTC)
	saved := Now
	Now = func() time.Time { return fixed }
	t.Cleanup(func() { Now = saved })
}

const pyFixedNow = "build.now = lambda: \"2026-12-04T10:30:00+00:00\"\n"

var heavyConfigs = []string{`{}`, `{"build": {"heavy_tests": []}}`, `{"build": {"heavy_tests": "tests/x.py"}}`,
	`{"build": {"heavy_tests": ["tests/test_tooling.py"]}}`,
	`{"build": {"heavy_tests": [{"tests": ["tests/test_tooling.py"], "guards": ["Makefile", "tools/"]}]}}`,
	`{"build": {"heavy_tests": [{"tests": ["tests/test_tooling.py"], "guards": ["Makefile"]}, 5, {"tests": []}, {"tests": ["  "]}, {"tests": ["a"], "guards": null}, " tests/test_slow*.py "]}}`,
	`{"build": {"heavy_tests": [7]}}`,
	`{"build": {"heavy_tests": ["tests/test_tooling.py"], "commands": {"test_checkpoint": "  make light  "}}}`,
	`{"build": {"heavy_tests": [{"tests": ["tests/test_tooling.py"], "guards": ["app/**"]}, "tests/test_slow.py"]}}`,
	`{"build": {"heavy_tests": ["tests/test_tooling.py", "tests/test_tooling.py"]}}`,
}

var heavyCommands = []string{"python3 -m unittest discover -s tests", "pytest -q", "npx jest", "./gradlew test", "make test", "python3 -m unittest -k x"}

var heavyTasks = `[{"id": "T01", "kind": "test", "status": "done", "files": ["tests/test_invite.py"], "files_changed": ["tests/test_invite.py"]},
 {"id": "T02", "kind": "impl", "status": "done", "files": ["app/invite.py"], "files_changed": ["app/invite.py", "Makefile"]},
 {"id": "T03", "kind": "test", "status": "pending", "files": ["tests/test_scenarios.py"]}]`

func heavyProject(t *testing.T) string {
	dir := folderWith(t, map[string]string{"tests/__init__.py": "", "tests/test_tooling.py": "", "tests/test_slow.py": "", "tests/test_invite.py": "",
		"tests/test_base.py": "", "app/invite.py": "", "Makefile": "", "tools/gen.sh": "", "package.json": `{"scripts": {"test": "jest"}}`})
	gitInit(t, dir)
	return dir
}

func TestHeavyTierIsPythons(t *testing.T) {
	fixedNow(t)
	dir := heavyProject(t)
	var got []any
	var cases []any
	for _, config := range heavyConfigs {
		for _, command := range heavyCommands {
			for _, settled := range []string{`null`, `["T01", "T02"]`} {
				for _, files := range [][]string{{}, {"Makefile"}, {"tools/gen.sh", "tests/test_tooling.py"}} {
					for _, passed := range []bool{true, false} {
						state := mapOf(t, `{"test_file_cmd": "python3 -m unittest {files}", "tasks": `+heavyTasks+`}`)
						state.Set("test_cmd", command)
						if settled != "null" {
							state.Set("whole_suite", pyjson.M("heavy", pyjson.M("settled", mustLoads(t, settled))))
						}
						cases = append(cases, []any{mustLoads(t, config), pyjson.DeepCopy(state), anyStrings(files), passed})
						cell := fakeCell(dir, mapOf(t, config), state)
						task := pyjson.Dict(pyList(state.Get("tasks"))[2])
						entries, problem := HeavyEntries(cell)
						light := CheckpointLight(cell, task, files)
						result := pyjson.M("exit_code", int64(0), "passed", passed, "seconds", 12.5)
						if !passed {
							result.Set("exit_code", int64(1))
						}
						NoteCheckpoint(cell, result, light, "green", task)
						list := []any{}
						for _, e := range entries {
							list = append(list, e)
						}
						got = append(got, []any{list, problem, mapOrNil(light), result, cell.State})
					}
				}
			}
		}
	}
	py := pyAnswer(t, pyFixedNow+`
res = []
for config, state, files, passed in data["cases"]:
    cell = FakeCell(data["dir"], config, state)
    task = state["tasks"][2]
    entries, problem = build.heavy_entries(cell)
    light = build.checkpoint_light(cell, task, files)
    result = {"exit_code": 0 if passed else 1, "passed": passed, "seconds": 12.5}
    build.note_checkpoint(cell, result, light, "green", task)
    res.append([entries, problem or "", light, result, cell.state])
out(res)
`, map[string]any{"dir": dir, "cases": cases})
	same(t, "heavy_entries, checkpoint_light, note_checkpoint", got, py)
}

func TestFoldLaneHeavyIsPythons(t *testing.T) {
	pairs := [][2]string{{`{}`, `{}`}, {`{}`, `{"heavy": {"left_out_runs": 2, "checkpoints": [{"task": "T1"}], "not_left_out": "why"}}`},
		{`{"heavy": {"left_out_runs": 1, "ran_at_checkpoints": "3", "checkpoints": [{"task": "T0"}], "light_seconds": 4.5}}`,
			`{"heavy": {"left_out_runs": 2.7, "ran_at_checkpoints": 1, "checkpoints": [{"task": "T1"}], "not_left_out": "why", "light_seconds": 9}}`},
		{`{"heavy": "x"}`, `{"heavy": {"ran_at_checkpoints": 1}}`}, {`{}`, `{"heavy": {}}`}, {`{}`, `{"heavy": {"checkpoints": "ab"}}`}}
	var got []any
	var inputs []any
	for _, pair := range pairs {
		whole, own := mapOf(t, pair[0]), mapOf(t, pair[1])
		inputs = append(inputs, []any{pyjson.DeepCopy(whole), pyjson.DeepCopy(own)})
		FoldLaneHeavy(whole, own)
		got = append(got, whole)
	}
	py := pyAnswer(t, `
res = []
for whole, own in data:
    build.fold_lane_heavy(whole, own)
    res.append(whole)
out(res)
`, inputs)
	same(t, "fold_lane_heavy", got, py)
}

var limitStates = []string{`{}`, `{"whole_suite": {"limit_seconds": 450}}`, `{"whole_suite": {"limit_seconds": 450.9, "last_seconds": 100}}`,
	`{"whole_suite": {"limit_seconds": true}}`, `{"whole_suite": {"limit_seconds": -3, "last_seconds": 3700.5}}`, `{"whole_suite": "x"}`,
	`{"whole_suite": {"runs": 2, "seconds_total": 10.25, "after_main": "abc", "last_seconds": 0.4, "last_passed": false, "last_at": "2026-12-04T10:00:00+00:00"}}`,
	`{"whole_suite": {"runs": "4", "seconds_total": "1.5", "last_seconds": 30, "last_passed": true, "last_at": "2026-12-04T10:29:00+00:00"}, "started_at": "2026-12-04T09:00:00+00:00"}`,
	`{"whole_suite": {"last_seconds": 60, "last_passed": true, "last_at": "2026-12-04T09:00:00+00:00"}}`,
	`{"whole_suite": {"last_seconds": 60, "last_passed": true}, "started_at": "not a time"}`,
	`{"whole_suite": {"last_seconds": 60, "last_passed": true, "after_main": true, "last_at": "2026-12-04T10:29:00Z"}}`}

var limitConfigs = []string{`{}`, `{"audit": {"timeouts": {"test": 120}}}`, `{"audit": {"timeouts": {"test": 0.5}}}`, `{"audit": {"timeouts": {"test": true}}}`,
	`{"audit": {"timeouts": {"test": 99.9}}, "build": {"suite": "every-task"}}`, `{"build": {"suite": "checkpoints"}}`}

var auditReports = []string{``, `{"commands": {"test": {"status": "pass", "seconds": 40.2}}}`, `{"commands": {"test": {"status": "fail", "seconds": 400}}}`,
	`{"commands": {"test": {"status": "pass", "seconds": 150}}}`, `{"commands": {"test": "x"}}`, `[1, 2]`, `{"commands": {"test": {"status": "pass", "seconds": true}}}`}

func TestTimeLimitsAreComputedAsPythons(t *testing.T) {
	fixedNow(t)
	var got []any
	var cases []any
	for _, report := range auditReports {
		files := map[string]string{}
		if report != "" {
			files[".factory/audit-report.json"] = report
		}
		dir := folderWith(t, files)
		for _, config := range limitConfigs {
			for _, stateText := range limitStates {
				for _, result := range []string{`{"exit_code": 0, "passed": true, "seconds": 41.25}`, `{"exit_code": 124, "seconds": 900.0, "limit_seconds": 900}`,
					`{"exit_code": 1, "passed": 0, "seconds": null}`} {
					cases = append(cases, []any{dir, mustLoads(t, config), mustLoads(t, stateText), mustLoads(t, result)})
					cell := fakeCell(dir, mapOf(t, config), mapOf(t, stateText))
					res := mapOf(t, result)
					limit := SuiteLimit(cell)
					after := []any{LimitAfterBaseline(cell, int64(150)), LimitAfterBaseline(cell, 33.5), LimitAfterBaseline(cell, nil)}
					words := LimitWords(cell, res, "run this step again", "the whole suite")
					due := WholeSuiteDue(cell, pyjson.M("id", "T09"))
					RecordWholeRun(cell, res)
					said := LimitAtStart(cell, pyjson.M("seconds", res.Get("seconds")))
					got = append(got, []any{limit, after, words, due, said, cell.State})
				}
			}
		}
	}
	py := pyAnswer(t, pyFixedNow+`
res = []
for folder, config, state, result in data:
    cell = FakeCell(folder, config, state)
    limit = build.suite_limit(cell)
    after = [build.limit_after_baseline(cell, 150), build.limit_after_baseline(cell, 33.5), build.limit_after_baseline(cell, None)]
    words = build.limit_words(cell, result, "run this step again")
    due = build.whole_suite_due(cell, {"id": "T09"}) or ""
    build.record_whole_run(cell, result)
    said = build.limit_at_start(cell, {"seconds": result.get("seconds")})
    res.append([limit, after, words, due, said, cell.state])
out(res)
`, cases)
	same(t, "suite_limit, limit_after_baseline, limit_words, whole_suite_due, record_whole_run, limit_at_start", got, py)
}

func TestEstimateIsPythons(t *testing.T) {
	fixedNow(t)
	var tasks []any
	for i := 1; i < 22; i++ {
		kind := "impl"
		if i%2 == 1 {
			kind = "test"
		}
		tasks = append(tasks, pyjson.M("id", "T"+string(rune('A'+i)), "kind", kind))
	}
	states := []*pyjson.Map{
		pyjson.M("tasks", tasks, "whole_suite", pyjson.M("last_seconds", 231.4), "focused", mapOf(t, `{"gradle": {"trusted": true, "seconds": 20.0}}`)),
		pyjson.M("tasks", tasks, "whole_suite", pyjson.M("last_seconds", int64(231)), "focused", mapOf(t, `{"gradle": {"trusted": true, "seconds": 20}, "python": {"trusted": true, "seconds": 3}}`)),
		pyjson.M("tasks", tasks[:3], "whole_suite", pyjson.M("last_seconds", int64(4)), "focused", mapOf(t, `{"python": {"trusted": true, "seconds": 3.5}}`)),
		pyjson.M("tasks", tasks[:5], "whole_suite", pyjson.M("last_seconds", int64(0)), "lanes", mapOf(t, `{"lanes": [{"lane": "A"}, {"lane": "B"}]}`)),
		pyjson.M("tasks", tasks, "whole_suite", pyjson.M("last_seconds", 7200.5), "focused", mapOf(t, `{"go": {"trusted": true, "seconds": 9}, "x": "y", "rust": {"trusted": false, "seconds": 99}}`)),
		pyjson.M("tasks", []any{}, "whole_suite", pyjson.M("last_seconds", 3)),
		pyjson.M("tasks", tasks, "whole_suite", pyjson.M("last_seconds", "x")),
		pyjson.M("tasks", tasks[:7], "whole_suite", pyjson.M("last_seconds", true), "focused", mapOf(t, `{"go": {"trusted": true, "seconds": false}}`)),
	}
	var got []any
	var inputs []any
	for _, config := range []string{`{}`, `{"build": {"suite": "every-task"}}`} {
		for _, state := range states {
			for _, fast := range []bool{true, false} {
				inputs = append(inputs, []any{mustLoads(t, config), pyjson.DeepCopy(state), fast})
				cell := fakeCell("/nowhere", mapOf(t, config), pyjson.DeepCopy(state).(*pyjson.Map))
				got = append(got, []any{mapOrNil(EstimateAtStart(cell, fast)), cell.State})
			}
		}
	}
	py := pyAnswer(t, pyFixedNow+`
res = []
for config, state, fast in data:
    cell = FakeCell("/nowhere", config, state)
    res.append([build.estimate_at_start(cell, fast), cell.state])
out(res)
`, inputs)
	same(t, "estimate_at_start", got, py)
}

func TestStateReadersArePythons(t *testing.T) {
	fixedNow(t)
	states := []string{
		`{"tasks": [{"id": "T01", "status": "done", "at": "2026-12-04T10:00:00+00:00", "test_run": {"scope": "the ticket's tests"}, "attempts": {"green_failed": 3}},
		  {"id": "T02", "status": "done", "at": "2026-12-04T10:10:00+00:00", "test_run": {"scope": "whole suite"}},
		  {"id": "T03", "status": "done", "test_run": {"scope": "the ticket's tests"}, "attempts": {"green_failed": "4"}},
		  {"id": "T04", "status": "pending", "suspected_flaky": [{"step": "green", "tests": [{"name": "a"}]}, {"step": "x", "tests": []}]}],
		  "whole_suite": {"last_at": "2026-12-04T10:05:00+00:00"}, "suspected_flaky": [{"step": "x", "tests": []}, 5], "started_at": "2026-12-04T09:00:00+00:00",
		  "test_files": ["tests/test_a.py", "tests/b_test.py"]}`,
		`{"tasks": [], "handed_at": "2026-12-04T08:00:00+00:00"}`, `{"opened_at": "x"}`, `{}`,
	}
	results := []string{`{}`, `{"suspected_flaky": {"tests": [{"name": "a"}, {"name": "b"}, {"name": "c"}, {"name": "d"}, {"name": "e"}, {"name": "f"}, {"name": "g"}]}}`,
		`{"suspected_flaky": {"tests": [{"name": "only"}]}}`, `{"scope": "whole suite", "heavy_words": " Said once."}`}
	var got []any
	for _, text := range states {
		cell := fakeCell("/nowhere", nil, mapOf(t, text))
		got = append(got, anyStrings(FocusedOnlySince(cell)), anyStrings(StrugglingTasks(cell)), TaskOpenSince(cell, pyjson.NewMap()), FlakyReport(cell),
			anyStrings(TicketTestFiles(cell, []string{"tests/test_c.py", "app/x.py", "web/a.test.ts", "tests/test_a.py"})))
	}
	for _, text := range results {
		result := mapOf(t, text)
		got = append(got, FlakyWords(result), HeavyWords(result), JudgedWords(result, "w", "t"))
	}
	py := pyAnswer(t, pyFixedNow+`
res = []
for state in data["states"]:
    cell = FakeCell("/nowhere", {}, state)
    res += [build.focused_only_since(cell), build.struggling_tasks(cell), build.task_open_since(cell, {}), build.flaky_report(cell),
            build.ticket_test_files(cell, ["tests/test_c.py", "app/x.py", "web/a.test.ts", "tests/test_a.py"])]
for result in data["results"]:
    res += [build.flaky_words(result), build.heavy_words(result), build.judged_words(result, "w", "t")]
out(res)
`, map[string]any{"states": toPyTexts(t, states), "results": toPyTexts(t, results)})
	same(t, "focused_only_since, struggling_tasks, task_open_since, flaky_report, ticket_test_files, flaky_words, heavy_words", got, py)
}

func toPyTexts(t *testing.T, texts []string) []any {
	out := []any{}
	for _, text := range texts {
		out = append(out, mustLoads(t, text))
	}
	return out
}
