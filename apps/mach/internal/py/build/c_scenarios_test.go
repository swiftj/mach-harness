package build

// Part C's commands, each checked whole against build.py (checkCommand) in the states that reach its branches.

import (
	"strings"
	"testing"
)

const (
	started = "b.ready()\nb.ok('start', 'LOCAL-001')\n"
	// lintTools are tests/test_build_checks.py's lint and format scripts, kept outside the project.
	lintTools = `import test_build_checks as checks
(tools / "lint.py").write_text(checks.LINT_SCRIPT)
(tools / "fmt.py").write_text(checks.FORMAT_SCRIPT.format(log=str(tools / "format.log")))
LINT = f"{sys.executable} {tools / 'lint.py'}"
FMT = f"{sys.executable} {tools / 'fmt.py'}"
`
	builtThrough = "b.build_through('T05')\nb.ok('finish', 'LOCAL-001')\n"
)

func TestStatusIsPythons(t *testing.T) {
	checkCommand(t, started, "status", "LOCAL-001")
	checkCommand(t, started+"b.build_through('T02')\n", "status", "LOCAL-001")
	checkCommand(t, "b.ready()\n", "status", "LOCAL-001")
}

func TestLintIsPythons(t *testing.T) {
	checkCommand(t, started, "lint", "LOCAL-001")
	checkCommand(t, lintTools+"b.ready()\nb.ok('start', 'LOCAL-001', '--lint-cmd', LINT, '--format-cmd', FMT)\n", "lint", "LOCAL-001")
	run := checkCommand(t, lintTools+"b.ready()\nb.ok('start', 'LOCAL-001', '--lint-cmd', LINT, '--format-cmd', FMT)\n"+
		"b.put(b.work, {'tests/test_invite.py': RED_TEST + '# BAD   \\n'})\nb.ok('red', 'LOCAL-001', 'T01', '--amend-test', 'x')\n", "lint", "LOCAL-001")
	_ = run
	checkCommand(t, lintTools+"b.ready()\nb.ok('start', 'LOCAL-001', '--lint-cmd', LINT, '--format-cmd', FMT)\n"+
		"b.put(b.work, {'app/x.py': 'BAD = 1   \\n'})\n", "lint", "LOCAL-001")
	checkCommand(t, started, "lint", "LOCAL-001", "--lane", "A")
	checkCommand(t, "b.ready()\n", "lint", "LOCAL-001")
}

func TestFormatIsPythons(t *testing.T) {
	prep := lintTools + "b.ready()\nb.ok('start', 'LOCAL-001', '--format-cmd', FMT)\n"
	checkCommand(t, prep, "format", "LOCAL-001", "T01")
	checkCommand(t, prep+"b.put(b.work, {'tests/test_invite.py': RED_TEST + 'x = 1   \\n', 'README.md': '# Sample   \\n'})\n", "format", "LOCAL-001", "T01")
	checkCommand(t, prep, "format", "LOCAL-001", "T02")
	checkCommand(t, started, "format", "LOCAL-001", "T01")
	checkCommand(t, started, "format", "LOCAL-001", "T09")
	checkCommand(t, "b.ready()\n", "format", "LOCAL-001", "T01")
	files := lintTools + "b.ready()\nb.ok('start', 'LOCAL-001', '--format-cmd', FMT + ' {files}')\n"
	checkCommand(t, files+"b.put(b.work, {'tests/test_invite.py': RED_TEST + 'x = 1   \\n', 'app/a b.py': 'y = 2  \\n'})\n", "format", "LOCAL-001", "T01")
	checkCommand(t, prep+builtThrough, "format", "LOCAL-001", "T05")
	// the formatter also changes a committed file the task did not touch: it is put back
	checkCommand(t, prep+"b.put(b.work, {'docs/old.md': 'old   \\n'})\ngit(b.work, 'add', 'docs/old.md')\ngit(b.work, 'commit', '-q', '-m', 'old')\n"+
		"b.put(b.work, {'tests/test_invite.py': RED_TEST + 'x = 1   \\n'})\n", "format", "LOCAL-001", "T01")
	// the format command fails
	failing := lintTools + "b.ready()\nb.ok('start', 'LOCAL-001', '--format-cmd', FMT + ' nowhere.py')\nb.put(b.work, {'tests/test_invite.py': RED_TEST})\n"
	checkCommand(t, failing, "format", "LOCAL-001", "T01")
	checkCommand(t, failing, "lint", "LOCAL-001")
}

func TestRemoveIsPythons(t *testing.T) {
	checkCommand(t, started, "remove", "LOCAL-001", "T01", "README.md", "./app/__init__.py")
	checkCommand(t, started, "remove", "LOCAL-001", "T01", "missing.txt")
	checkCommand(t, started, "remove", "LOCAL-001", "T01", "app")
	checkCommand(t, started, "remove", "LOCAL-001", "T01", "../outside.txt")
	checkCommand(t, started, "remove", "LOCAL-001", "T01", ".git")
	checkCommand(t, started, "remove", "LOCAL-001", "T02", "README.md")
	checkCommand(t, started+"import os\nos.symlink('nowhere', b.work / 'dangling')\n", "remove", "LOCAL-001", "T01", "dangling")
}

// installTools are tests/test_build_install.py's stand-in npm and go, and a plan that declares packages for T02.
const installTools = `import test_build_install as inst
for name in ("npm", "go"):
    path = tools / name
    path.write_text(inst.STANDIN.format(python=sys.executable, log=str(tools / "npm.log")))
    path.chmod(0o755)
os.environ["PATH"] = f"{tools}{os.pathsep}{os.environ.get('PATH', '')}"
b.put(b.project, {"package.json": json.dumps({"name": "sample", "version": "1.0.0"}), "package-lock.json": "{}\n"})
b.commit_main()
b.ready(plan=inst.PLAN_WITH)
`

func TestInstallIsPythons(t *testing.T) {
	toT02 := installTools + "b.ok('start', 'LOCAL-001')\nb.put(b.work, {'tests/test_invite.py': RED_TEST})\nb.ok('red', 'LOCAL-001', 'T01')\n"
	checkCommand(t, toT02, "install", "LOCAL-001", "T02")
	checkCommand(t, toT02, "install", "LOCAL-001", "T02", "left-pad@1.3.0")
	checkCommand(t, toT02, "install", "LOCAL-001", "T02", "nothing-declared")
	checkCommand(t, toT02, "install", "LOCAL-001", "T03")
	checkCommand(t, installTools+"b.ok('start', 'LOCAL-001')\n", "install", "LOCAL-001", "T01")
	checkCommand(t, toT02+"(b.work / 'package-lock.json').unlink()\n(b.work / 'package.json').unlink()\n", "install", "LOCAL-001", "T02")
	checkCommand(t, toT02+"(b.work / 'go.mod').write_text('module x\\n')\n", "install", "LOCAL-001", "T02")
	checkCommand(t, toT02+"(b.work / 'go.mod').write_text('module x\\n')\n", "install", "LOCAL-001", "T02", "--manager", "npm")
	failing := toT02 + "(tools / 'npm').write_text('#!/bin/sh\\necho npm ERR! not found >&2\\nexit 1\\n')\n"
	checkCommand(t, failing, "install", "LOCAL-001", "T02")
	withSetup := installTools + "b.ok('start', 'LOCAL-001', '--setup-cmd', 'true')\nb.put(b.work, {'tests/test_invite.py': RED_TEST})\nb.ok('red', 'LOCAL-001', 'T01')\n"
	checkCommand(t, withSetup, "install", "LOCAL-001", "T02")
}

func TestReviseIsPythons(t *testing.T) {
	built := started + builtThrough
	checkCommand(t, built, "revise", "LOCAL-001")
	checkCommand(t, built+"(Path(tools) / 'f.md').write_text('# Findings\\n\\n- fix it\\n')\n", "revise", "LOCAL-001", "--findings", "../tools/f.md")
	checkCommand(t, built, "revise", "LOCAL-001", "--findings", "nowhere.md")
	checkCommand(t, started, "revise", "LOCAL-001")
	last := built + "cfg = b.project / '.factory/config.json'\ncfg.write_text(json.dumps({'review': {'max_loops': 1}}))\n"
	checkCommand(t, last, "revise", "LOCAL-001")
	// main moved on since the build: the revision brings it in and runs the suite on the result.
	moved := built + "b.put(b.project, {'docs/new.md': 'new\\n'})\nb.commit_main()\n"
	checkCommand(t, moved, "revise", "LOCAL-001")
}

func TestCarryOnIsPythons(t *testing.T) {
	built := started + builtThrough
	blocked := built + "cfg = b.project / '.factory/config.json'\ncfg.write_text(json.dumps({'review': {'max_loops': 1}}))\nb.run_build('revise', 'LOCAL-001')\n"
	checkCommand(t, blocked, "carry-on", "LOCAL-001", "--by", "Ada Lovelace", "--guidance", "Use the other approach.")
	checkCommand(t, blocked, "carry-on", "LOCAL-001", "--by", "Ada Lovelace", "--via", "floor")
	checkCommand(t, built, "carry-on", "LOCAL-001", "--by", "Ada Lovelace")
	checkCommand(t, blocked, "carry-on", "LOCAL-001", "--by", "A")
}

func TestSetCommandsIsPythons(t *testing.T) {
	checkCommand(t, started, "set-commands", "LOCAL-001", "--lint-cmd", "true", "--reason", "the project lints with true")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--format-cmd", "true", "--reason", "fmt", "--by", "Ada Lovelace", "--via", "floor")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--test-cmd", "python3 -m unittest discover -s tests", "--reason", "the runner")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--test-cmd", "false", "--reason", "a failing one")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--test-cmd", "no-such-tool-here", "--reason", "missing tool")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--reason", "nothing")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--lint-cmd", "  ", "--reason", "empty")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--lint-cmd", "'open", "--reason", "quotes")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--lint-cmd", "true", "--reason", "  ")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--lint-cmd", "true", "--reason", "x", "--by", "A")
	checkCommand(t, "b.ready()\n", "set-commands", "LOCAL-001", "--lint-cmd", "true", "--reason", "x")
	checkCommand(t, "b.ready()\n", "set-commands", "LOCAL-001", "--setup-cmd", "true", "--reason", "x")
	// already the one recorded
	checkCommand(t, started+"b.ok('set-commands', 'LOCAL-001', '--lint-cmd', 'true', '--reason', 'r')\n",
		"set-commands", "LOCAL-001", "--lint-cmd", "true", "--reason", "again")
	built := started + builtThrough
	// built: the new commands pass (the finish stands), or fail (back to building, with a task for it)
	checkCommand(t, built, "set-commands", "LOCAL-001", "--lint-cmd", "true", "--reason", "lint it")
	checkCommand(t, built, "set-commands", "LOCAL-001", "--lint-cmd", "false", "--reason", "lint it")
	checkCommand(t, built, "set-commands", "LOCAL-001", "--test-cmd", "false", "--reason", "another runner")
	checkCommand(t, built+"b.put(b.work, {'stray.txt': 'x'})\n", "set-commands", "LOCAL-001", "--lint-cmd", "true", "--reason", "r")
	checkCommand(t, built+"b.put(b.cellroot, {'evidence/results.json': json.dumps({'head': json.loads((b.cellroot / 'build-report.json').read_text())['head']})})\n",
		"set-commands", "LOCAL-001", "--lint-cmd", "true", "--reason", "r")
}

func TestSetCommandsWithSetupIsPythons(t *testing.T) {
	checkCommand(t, started, "set-commands", "LOCAL-001", "--setup-cmd", "true", "--reason", "install it")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--setup-cmd", "false", "--reason", "install it")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--setup-cmd", "true", "--lint-cmd", "true", "--reason", "both", "--by", "Ada Lovelace")
	checkCommand(t, started+"b.ok('set-commands', 'LOCAL-001', '--setup-cmd', 'true', '--reason', 'r')\n",
		"set-commands", "LOCAL-001", "--setup-cmd", "true", "--reason", "again")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--setup-cmd", " ", "--reason", "x")
	checkCommand(t, started, "set-commands", "LOCAL-001", "--setup-cmd", "'x", "--reason", "x")
	checkCommand(t, started+builtThrough, "set-commands", "LOCAL-001", "--setup-cmd", "true", "--reason", "built")
}

var _ = strings.Contains
