package build

// Whole commands, Python's build.py against Main, on tickets the Python stations prepared (see commandParity). The cases
// that reach another part's function skip, naming it, until the parts are joined; everything each command does before
// that (argument checks, refusals, state checks) is compared now.

import (
	"testing"
)

const ticket = "LOCAL-001"

func step(argv ...string) commandStep { return commandStep{argv: argv} }

// findingsFile is where the prepared scenarios keep review findings.
const prepBuilt = `
h.ready()
h.ok("start", "LOCAL-001")
h.build_through("T05")
h.ok("finish", "LOCAL-001")
`

const prepRevising = prepBuilt + `
findings = h.project.parent / "findings.md"
findings.write_text("1. invite() ignores the email.\n")
h.ok("revise", "LOCAL-001", "--findings", str(findings))
`

func TestStartParity(t *testing.T) {
	t.Run("before the audit", func(t *testing.T) {
		commandParity(t, `h.groom()`, []commandStep{step("start", ticket), step("next", ticket), step("finish", ticket), step("update", ticket)})
	})
	t.Run("no test command", func(t *testing.T) {
		commandParity(t, `
h.groom()
h.audit_report(commands={"test": {"command": "builtin:python"}})
`, []commandStep{step("start", ticket)})
	})
	t.Run("a stage that is not planned", func(t *testing.T) {
		commandParity(t, `h.cell_cmd("open", "LOCAL-001")`, []commandStep{step("start", ticket), step("start", ticket, "--test-cmd", "true")})
	})
	t.Run("already started", func(t *testing.T) {
		commandParity(t, `
h.ready()
h.ok("start", "LOCAL-001")
`, []commandStep{step("start", ticket), step("add-task", ticket, "--kind", "docs", "--text", "x"),
			step("edit-task", ticket, "T01", "--text", "y"), step("resolve-main", ticket), step("resolve-main", ticket, "--again", "--by", "Dana")})
	})
	t.Run("the whole start", func(t *testing.T) {
		commandParity(t, `h.ready()`, []commandStep{step("start", ticket), step("next", ticket)})
	})
}

func TestTaskEditingParity(t *testing.T) {
	commandParity(t, prepRevising, []commandStep{
		step("add-task", ticket, "--kind", "docs", "--text", "  Explain   round 1 (FR-01) é ", "--file", "README.md", "--file", "./docs/a.md"),
		step("add-task", ticket, "--kind", "impl", "--text", "Uses FR-99 and FR-01"),
		step("add-task", ticket, "--kind", "impl", "--text", "x", "--file", "docs/adr/0001-x.md"),
		step("add-task", ticket, "--kind", "test", "--text", "No IDs at all"),
		step("edit-task", ticket, "R1-T01", "--text", "Explain it better (FR-02)", "--file", "README.md", "--file", "app/b.py"),
		step("edit-task", ticket, "R1-T02", "--text", "   "),
		step("edit-task", ticket, "R1-T02", "--text", "names FR-77"),
		step("edit-task", ticket, "T01", "--text", "a plan task"),
		step("edit-task", ticket, "R9-T01", "--text", "unknown"),
		step("edit-task", ticket, "R1-T02", "--text", "Second (INV-01)"),
		step("finish", ticket),
	})
}

func TestFinishParity(t *testing.T) {
	commandParity(t, prepBuilt, []commandStep{step("finish", ticket), step("update", ticket), step("next", ticket)})
}

const prepConflict = `
h.conflict_at_start()
`

func TestResolveMainParity(t *testing.T) {
	t.Run("no conflict", func(t *testing.T) {
		commandParity(t, `h.ready()`, []commandStep{step("resolve-main", ticket), step("resolve-main", ticket, "--again", "--by", "x"),
			step("resolve-main", ticket, "--done")})
	})
	t.Run("words", func(t *testing.T) {
		commandParity(t, prepConflict, []commandStep{
			step("resolve-main", ticket, "--done"),
			step("resolve-main", ticket, "--person-resolved", "--by", "  Dana   Smith "),
			step("resolve-main", ticket, "--cannot", "   "),
			step("resolve-main", ticket, "--cannot", "  The spec asks for   both, and they cannot both hold. "),
			step("resolve-main", ticket, "--again"),
			step("resolve-main", ticket, "--again", "--by", "Dana", "--guidance", "Keep main's é version."),
			step("resolve-main", ticket, "--again", "--by", "Lee", "--via", "floor"),
			step("start", ticket),
			step("next", ticket),
		})
	})
	t.Run("the builder resolves it", func(t *testing.T) {
		commandParity(t, prepConflict, []commandStep{
			step("resolve-main", ticket),
			step("resolve-main", ticket),
			step("resolve-main", ticket, "--done"),
			{files: map[string]string{".factory/worktrees/LOCAL-001/repo/app/greet.py": "def greet():\n    return 'hi'\n\n\ndef cell_extra():\n    return 1\n\n\ndef main_extra():\n    return 2\n"},
				argv: []string{"resolve-main", ticket, "--done"}},
			step("start", ticket),
		})
	})
	t.Run("the builder backs out", func(t *testing.T) {
		commandParity(t, prepConflict, []commandStep{step("resolve-main", ticket), step("resolve-main", ticket, "--abort"), step("resolve-main", ticket, "--abort")})
	})
}

const greetBoth = "def greet():\n    return 'hi'\n\n\ndef cell_extra():\n    return 1\n\n\ndef main_extra():\n    return 2\n"

// With PART A's changed_files and PART D's write_json stood in by their test copies, the same commands go further now: the
// start up to its baseline run, resolve-main up to its test run.
func TestCommandsWithStandInsParity(t *testing.T) {
	withStandIns(t)
	t.Run("start", func(t *testing.T) {
		commandParity(t, `h.ready()`, []commandStep{step("start", ticket)})
	})
	t.Run("start, dirty", func(t *testing.T) {
		commandParity(t, "h.ready()\nh.put(h.work, {\"stray.txt\": \"x\"})", []commandStep{step("start", ticket)})
	})
	t.Run("start, main moved", func(t *testing.T) {
		commandParity(t, "h.ready()\nh.main_commit({\"docs/notes.md\": \"main moved\\n\"})\nh.audit_report()", []commandStep{step("start", ticket)})
	})
	t.Run("start, a conflict", func(t *testing.T) {
		commandParity(t, "h.groom()\nh.put(h.work, {\"app/greet.py\": \"a\\n\"})\ntb.git(h.work, \"add\", \"-A\")\ntb.git(h.work, \"commit\", \"-qm\", \"cell work\")\n"+
			"h.main_commit({\"app/greet.py\": \"b\\n\"})\nh.audit_report()", []commandStep{step("start", ticket), step("start", ticket)})
	})
	t.Run("resolve-main words", func(t *testing.T) {
		repo := ".factory/worktrees/LOCAL-001/repo/"
		commandParity(t, prepConflict, []commandStep{
			step("resolve-main", ticket, "--person-resolved", "--by", "Dana"),
			step("resolve-main", ticket),
			step("resolve-main", ticket),
			step("resolve-main", ticket, "--person-resolved", "--by", "Dana"),
			step("resolve-main", ticket, "--done"),
			step("start", ticket),
			step("resolve-main", ticket, "--abort"),
			step("resolve-main", ticket, "--abort"),
			step("resolve-main", ticket),
			step("resolve-main", ticket, "--cannot", "It cannot hold both."),
			step("resolve-main", ticket, "--again", "--by", "Dana", "--guidance", "Try main's way."),
			step("resolve-main", ticket),
			{files: map[string]string{repo + "app/greet.py": greetBoth, repo + "specs/slices/SLICE-001-invite-teammate.md": "changed\n"},
				argv: []string{"resolve-main", ticket, "--done"}},
			{files: map[string]string{repo + "app/other.py": "<<<<<<< ours\n"}, argv: []string{"resolve-main", ticket, "--done"}},
		})
	})
	t.Run("a person resolves it", func(t *testing.T) {
		commandParity(t, prepConflict+"\ntb.git(h.work, \"merge\", \"-q\", \"--no-edit\", \"main\")\nh.put(h.work, {\"app/greet.py\": \"def greet():\\n    return 'hi'\\n\"})\n"+
			"tb.git(h.work, \"add\", \"-A\")\ntb.git(h.work, \"commit\", \"-qm\", \"resolved by hand\")\n",
			[]commandStep{step("resolve-main", ticket), step("start", ticket)})
	})
}
