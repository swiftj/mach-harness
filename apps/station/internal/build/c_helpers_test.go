package build

// Part C's helpers against build.py's own: each runs in Python and in Go on identical copies of a prepared project, at
// the same path, and what it returns or refuses, the state it leaves and every file are compared.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

// helperRun is what one run of a helper left.
type helperRun struct {
	result string // the answer as JSON, or "refused <code>: <message>"
	state  string
	files  map[string]string
}

func answerText(v any, err error) string {
	if err != nil {
		if b, ok := AsBuildError(err); ok {
			return "refused " + b.Code + ": " + b.Message
		}
		return "error: " + err.Error()
	}
	return pyjson.Pretty(v)
}

// checkHelper prepares a project (pyPrepare), runs the Python expression (cell and args in scope) on the ticket's cell,
// then, on an identical copy at the same path, the Go function, and compares the two.
func checkHelper(t *testing.T, prep, expr string, args any, goFn func(cell *Cell) (any, error)) helperRun {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pyPrepare(t, dir, prep)
	project, kept := filepath.Join(dir, "project"), filepath.Join(dir, "kept")
	copyTree(t, project, kept)
	standIns(t)
	for _, item := range commandEnv(dir) {
		name, value, _ := strings.Cut(item, "=")
		t.Setenv(name, value)
	}
	saved, _ := os.Getwd()
	defer func() { _ = os.Chdir(saved) }()
	run := func(f func(cell *Cell) (any, error)) helperRun {
		if err := os.Chdir(project); err != nil {
			t.Fatal(err)
		}
		cell, err := NewCell(project, "LOCAL-001")
		if err != nil {
			t.Fatal(err)
		}
		var answer any
		if raised := Catch(func() error { answer, err = f(cell); return nil }); raised != nil {
			t.Fatalf("%s raised: %v", expr, raised)
		}
		return helperRun{normal(answerText(answer, err)), normal(pyjson.Pretty(cell.State)), snapshot(t, project)}
	}
	want := run(func(cell *Cell) (any, error) { return pyCell(cell, expr, args) })
	if err := os.RemoveAll(project); err != nil {
		t.Fatal(err)
	}
	copyTree(t, kept, project)
	got := run(goFn)
	if want.result != got.result {
		t.Errorf("%s: answer differs\n%s", expr, lineDiff(want.result, got.result))
	}
	if want.state != got.state {
		t.Errorf("%s: state differs\n%s", expr, lineDiff(want.state, got.state))
	}
	compareRuns(t, []string{expr}, commandRun{files: want.files}, commandRun{files: got.files})
	t.Logf("%s: %s", expr, want.result)
	return want
}

func TestLintToolsMissingIsPythons(t *testing.T) {
	inputs := []any{"eslint is not installed", "x\nfoo: ESLint IS NOT INSTALLED here\nlater: are not installed", "please run npm ci", "run pnpm install now",
		"éis not installed", "this is not installed", "is not installedé", "run yarn installx", "Run Pip Install", "RUN NPM CI", "İs not installed",
		"ıs not installed", "iſ not installed", "_are not installed", "x_ is not installed", "a\tlot   of   space   run bun ci \r\n", "",
		"ruff: are not installed: " + strings.Repeat("word ", 100), "nothing to see", "run npm  install", "run npm installed", "is not installed_",
		"(is not installed)", "日本is not installed", "٣is not installed", "run go install", nil, int64(5), "line one\r\nrun npm ci\r\n"}
	for _, output := range inputs {
		result := pyjson.M("passed", false, "output", output)
		want := optStr(pyOracle(t, "build.lint_tools_missing(data)", result))
		if got := LintToolsMissing(result); got != want {
			t.Errorf("lint_tools_missing(%q): Python %q, Go %q", output, want, got)
		}
	}
}

func TestSplitNameAndWordsArePythons(t *testing.T) {
	for _, given := range []string{"left-pad", "left-pad@1.3.0", "@types/node", "@types/node@20.1.0", "requests==2.31.0", "a@", "@", "", "é@1", "x == 1"} {
		if want, got := pyOracle(t, "build.split_name(data)", given), SplitName(given); want != got {
			t.Errorf("split_name(%q): Python %q, Go %q", given, want, got)
		}
	}
	checked := []any{
		pyjson.M("would_change", []any{"a.py", "b.py"}, "output_tail", "tail"),
		pyjson.M("command", "fmt", "output_tail", ""),
		pyjson.M("command", nil),
		pyjson.M("would_change", func() []any {
			out := []any{}
			for i := 0; i < 25; i++ {
				out = append(out, "f"+pyjson.PyStr(int64(i))+".py")
			}
			return out
		}()),
	}
	for _, item := range checked {
		if want, got := pyOracle(t, "build.format_problem(data)", item), FormatProblem(item.(*pyjson.Map)); want != got {
			t.Errorf("format_problem: Python %q, Go %q", want, got)
		}
	}
	task := pyjson.M("installs", []any{pyjson.M("changed", []any{"b", "a"}), "not a dict", pyjson.M("changed", nil), pyjson.M("changed", []any{"a", "c"})})
	want := cStrs(pyOracle(t, "sorted(build.installed_files(data))", task))
	got := setOf(nil)
	for name := range InstalledFiles(task) {
		got[name] = true
	}
	if strings.Join(want, ",") != strings.Join(got.sorted(), ",") {
		t.Errorf("installed_files: Python %v, Go %v", want, got.sorted())
	}
}

const startedWithLint = lintTools + "b.ready()\nb.ok('start', 'LOCAL-001', '--lint-cmd', LINT, '--format-cmd', FMT)\n"

func TestLintStateAndWordsArePythons(t *testing.T) {
	setLint := func(record any, command any) string {
		return "s = b.state()\ns['lint_at_start'] = " + record.(string) + "\ns['lint_cmd'] = " + command.(string) +
			"\n(b.cellroot / 'build.json').write_text(json.dumps(s))\n"
	}
	for _, prep := range []string{
		started,
		startedWithLint,
		startedWithLint + setLint("{'command': LINT, 'status': 'fail'}", "LINT"),
		startedWithLint + setLint("{'command': 'other', 'status': 'pass'}", "LINT"),
		startedWithLint + setLint("{'command': LINT, 'status': 'odd'}", "LINT"),
		startedWithLint + setLint("'not a dict'", "LINT"),
		startedWithLint + setLint("{'command': 5, 'status': 'pass'}", "5"),
	} {
		checkHelper(t, prep, "[build.lint_start_state(cell), build.recorded(cell, 'lint_cmd'), build.recorded(cell, 'nothing'), "+
			"build.lint_red_words(cell, {'id': 'T02'}, 'pass'), build.lint_red_words(cell, {'id': 'T02'}, 'fail')]", nil,
			func(cell *Cell) (any, error) {
				task := pyjson.M("id", "T02")
				return []any{LintStartState(cell), Recorded(cell, "lint_cmd"), Recorded(cell, "nothing"), LintRedWords(cell, task, "pass"),
					LintRedWords(cell, task, "fail")}, nil
			})
	}
	for _, prep := range []string{started, started + "b.ok('set-commands', 'LOCAL-001', '--setup-cmd', 'true', '--reason', 'r')\n"} {
		checkHelper(t, prep, "build.lint_not_set_up_words(cell, 'eslint .', 'eslint is not installed', 'the tail\\n')", nil,
			func(cell *Cell) (any, error) {
				return LintNotSetUpWords(cell, "eslint .", "eslint is not installed", "the tail\n"), nil
			})
	}
}

func TestRecordChecksAtStartIsPythons(t *testing.T) {
	notInstalled := "(tools / 'nolint.py').write_text('import sys\\nprint(\"eslint is not installed\")\\nsys.exit(1)\\n')\n"
	cases := []struct{ prep, lint string }{
		{"", "LINT"},
		{"b.put(b.work, {'app/x.py': 'BAD = 1\\n'})\n", "LINT"},
		{"", "'no-such-linter-here --all'"},
		{notInstalled, "f\"{sys.executable} {tools / 'nolint.py'}\""},
		{"", "None"},
		{"", "\"'unclosed\""},
	}
	for _, c := range cases {
		prep := lintTools + "b.ready()\nb.ok('start', 'LOCAL-001')\n" + c.prep + "s = b.state()\ns['lint_cmd'] = " + c.lint +
			"\n(b.cellroot / 'build.json').write_text(json.dumps(s))\n"
		for _, format := range []*string{nil, ptr("fmt --all")} {
			given := any(nil)
			if format != nil {
				given = *format
			}
			checkHelper(t, prep, "build.record_checks_at_start(cell, __import__('argparse').Namespace(format_cmd=args))", given,
				func(cell *Cell) (any, error) {
					return RecordChecksAtStart(cell, &Args{FormatCmd: format})
				})
		}
	}
}

func ptr(s string) *string { return &s }

func TestChecksAtGreenIsPythons(t *testing.T) {
	tasks := []struct {
		py  string
		go_ *pyjson.Map
	}{{"{'id': 'T02'}", pyjson.M("id", "T02")}, {"{'id': 'L-T01', 'added_by': 'finish-lint'}", pyjson.M("id", "L-T01", "added_by", "finish-lint")}}
	preps := []string{
		started,
		startedWithLint,
		startedWithLint + "b.put(b.work, {'app/x.py': 'BAD = 1   \\n'})\n",
		startedWithLint + "s = b.state()\ns['lint_at_start'] = {'command': LINT, 'status': 'fail'}\n(b.cellroot / 'build.json').write_text(json.dumps(s))\n" +
			"b.put(b.work, {'app/x.py': 'BAD = 1\\n'})\n",
		startedWithLint + "s = b.state()\ns.pop('lint_at_start')\n(b.cellroot / 'build.json').write_text(json.dumps(s))\n",
		startedWithLint + "s = b.state()\ns['lint_cmd'] = 'no-such-linter-here'\n(b.cellroot / 'build.json').write_text(json.dumps(s))\n",
	}
	for _, prep := range preps {
		for _, task := range tasks {
			checkHelper(t, prep, "build.checks_at_green(cell, "+task.py+")", nil, func(cell *Cell) (any, error) {
				return ChecksAtGreen(cell, task.go_)
			})
		}
	}
}

func TestOpenStyleFixTaskIsPythons(t *testing.T) {
	built := startedWithLint + builtThrough
	for _, flags := range [][2]bool{{true, false}, {false, true}, {true, true}} {
		expr := "build.open_style_fix_task(cell, " + pyBool(flags[0]) + ", " + pyBool(flags[1]) + ")"
		checkHelper(t, built, expr, nil, func(cell *Cell) (any, error) { return OpenStyleFixTask(cell, flags[0], flags[1]), nil })
		checkHelper(t, started+builtThrough+"b.put(b.cellroot, {'plan.md': (b.cellroot / 'plan.md').read_text().split('\\n## File touch map')[0] + '\\n\\n\\n'})\n",
			expr, nil, func(cell *Cell) (any, error) { return OpenStyleFixTask(cell, flags[0], flags[1]), nil })
	}
	checkHelper(t, started+builtThrough, "[build.add_command_task(cell), build.add_command_task(cell)]", nil, func(cell *Cell) (any, error) {
		none := func(id string) any { // "" is None
			if id == "" {
				return nil
			}
			return id
		}
		first := AddCommandTask(cell, false)
		second := AddCommandTask(cell, false)
		return []any{none(first), none(second)}, nil
	})
	checkHelper(t, started, "build.add_command_task(cell)", nil, func(cell *Cell) (any, error) {
		if id := AddCommandTask(cell, true); id != "" {
			return id, nil
		}
		return nil, nil
	})
}

func pyBool(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func TestReportsArePythons(t *testing.T) {
	adrs := "info = json.loads((b.cellroot / 'cell.json').read_text())\n" +
		"info['adrs'] = {'applied': ['ADR-0001'], 'planned_under': [{'id': 'ADR-0001', 'title': 'One', 'digest': 'd1', 'origin': 'main', 'extra': 1}, " +
		"{'id': 'ADR-0002', 'title': 'Two', 'digest': 'd2', 'origin': 'ticket'}, {'id': 'ADR-0003'}, 'x'], 'proposed': [{'id': 'ADR-0002', 'file': 'f', 'title': 'Two', 'more': 2}, 3]}\n" +
		"info['adr_exceptions'] = [{'adr': 'ADR-0001', 'by': 'Ada', 'reason': 'r', 'at': 't', 'x': 1}, 'no']\n" +
		"info['adr_acceptances'] = [{'id': 'ADR-0002', 'by': 'Ada', 'at': 't'}, None]\n" +
		"(b.cellroot / 'cell.json').write_text(json.dumps(info))\n"
	checkHelper(t, started+adrs, "build.adrs_report(cell)", nil, func(cell *Cell) (any, error) { return AdrsReport(cell) })
	checkHelper(t, started, "build.adrs_report(cell)", nil, func(cell *Cell) (any, error) { return AdrsReport(cell) })
	installs := "s = b.state()\ns['tasks'][1]['installs'] = [{'packages': [], 'manager': 'npm', 'task': 'shadow'}, 'x']\n" +
		"s['tasks'][2]['installs'] = [{'manager': 'go'}]\n(b.cellroot / 'build.json').write_text(json.dumps(s))\n"
	checkHelper(t, started+installs, "build.installs_report(cell)", nil, func(cell *Cell) (any, error) { return InstallsReport(cell), nil })
	for _, source := range []string{"None", "'../tools/ep.md'", "'docs/ep.md'", "'nowhere.md'", "'../tools/empty.md'", "'../tools/bad.md'"} {
		prep := started + "(tools / 'ep.md').write_text('  # Entry points\\r\\n\\n- /invite\\n\\n')\n(tools / 'empty.md').write_text('  \\n')\n" +
			"(tools / 'bad.md').write_bytes(b'caf\\xe9 ' + b'x' * 30000)\nb.put(b.work, {'docs/ep.md': 'in the checkout\\n'})\n"
		checkHelper(t, prep, "build.keep_entry_points(cell, None if args is None else Path(args))", pyOracle(t, source, nil),
			func(cell *Cell) (any, error) {
				var given *string
				if s, ok := pyOracle(t, source, nil).(string); ok {
					given = &s
				}
				if name := KeepEntryPoints(cell, given); name != "" {
					return name, nil
				}
				return nil, nil
			})
	}
	again := started + "(b.cellroot / 'entry-points.md').write_text('earlier\\n')\n"
	checkHelper(t, again, "build.keep_entry_points(cell, None)", nil, func(cell *Cell) (any, error) { return KeepEntryPoints(cell, nil), nil })
}
