package policy_test

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/proc"
	"mach/internal/tree"
)

// 0.38.1's tests/test_unattended_commands.py: every command the stations' instructions prescribe runs inside the Factory's
// restricted boundary. An unattended execution may use only the consented tools (policy.DefaultTools): a few read-only
// git commands and MACH's one program. Anything else is refused and never asked about, so every command an instruction
// file prescribes must be one plain invocation that a `Bash(<prefix> *)` rule matches.

// shellProblem is why Claude Code could not match this command against a `Bash(<prefix> *)` rule as one plain command,
// or "". Conservative: anything that makes it more than one plain invocation is refused, as the restricted runs refused
// it. Text in single quotes is literal; in double quotes only `$` and backticks keep a meaning.
func shellProblem(command string) string {
	if strings.Contains(command, "\n") || strings.HasSuffix(strings.TrimRight(command, " "), "\\") {
		return "more than one line"
	}
	quote := rune(0)
	for _, c := range command {
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
			continue
		case c == '\'' && quote == 0:
			quote = '\''
			continue
		case c == '"':
			if quote == '"' {
				quote = 0
			} else {
				quote = '"'
			}
			continue
		case c == '$' || c == '`':
			return "a shell expansion (" + string(c) + ")"
		case quote != 0:
			continue
		case strings.ContainsRune(";&|", c):
			return "a chained command (" + string(c) + ")"
		case c == '<' || c == '>':
			return "a redirect or heredoc"
		case c == '(' || c == ')':
			return "a subshell or function"
		}
	}
	if quote != 0 {
		return "an unclosed quote"
	}
	words, err := proc.Split(command)
	if err != nil || len(words) == 0 {
		return "nothing to run"
	}
	if regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`).MatchString(words[0]) {
		return "a variable assignment"
	}
	if slices.Contains([]string{"cd", "pushd", "export", "source", ".", "eval", "exec"}, words[0]) {
		return "'" + words[0] + "' changes the shell, not a command"
	}
	return ""
}

// allowedBy is whether a plain command matches one of the rules, as Claude Code matches a `Bash(<prefix> *)` rule.
func allowedBy(command string, rules []string) bool {
	if shellProblem(command) != "" {
		return false
	}
	for _, rule := range rules {
		if executor.RuleAllows(rule, command) {
			return true
		}
	}
	return false
}

const project = "/p"

func program() string { return proc.Quote(executor.MachProgram(project)) }

// 0.38.1's tests/test_unattended_commands.py::MatcherTest: the matcher refuses every shape the restricted runs refused, and
// allows the plain forms.
func TestTheRefusedShapesAreRefused(t *testing.T) {
	t.Parallel()
	rules := policy.DefaultTools(project)
	mach := program()
	for _, command := range []string{
		// D22, runs A and B (paths shortened): a heredoc driver, cd then git, an output redirect, shell variables.
		"cat > /p/.factory/worktrees/T/evidence/driver.py <<'EOF'\nimport sys\nEOF",
		"python3 - <<'E'\nprint(1)\nE",
		"cd /p/.factory/worktrees/T/repo && git log --oneline -5",
		"cd /p/.factory/worktrees/T; ls -la",
		"python3 -I /p/evidence/driver.py /p/repo > /p/evidence/consumer-run.log 2>&1",
		`V="` + mach + ` verify"; $V record T AC-01 --result pass --evidence a.log --note "x"`,
		"B=" + mach + "; $B verify finish T",
		`r(){ ` + mach + ` verify record T "$1"; }`,
		mach + " verify record T AC-01 --result pass --evidence a.log --note one\n" + mach + " verify record T AC-02",
		mach + " verify finish T && " + mach + " verify status T",
		"git -C /p/.factory/worktrees/T/repo log --oneline", // does not start with 'git log'
		"git ls-files",
		"cat /p/spec.json",
		"mkdir -p /p/evidence",
		mach + " verify status T | head",
		mach + ` verify record T AC-01 --note "seats $(echo 3)"`,
		// M4 known issue 9: the audit worker added an exit-status echo.
		mach + " audit run; echo exit=$?",
		// Python is not among the consented tools any more: every station is MACH's one program.
		"python3 /p/skills/verify/scripts/verify.py finish T",
	} {
		if allowedBy(command, rules) {
			t.Errorf("allowed: %q", command)
		}
	}
}

func TestThePlainFormsAreAllowed(t *testing.T) {
	t.Parallel()
	rules := policy.DefaultTools(project)
	mach := program()
	for _, command := range []string{
		mach + " verify capture T driver.py --out consumer-run.log -- --seats 5",
		mach + " verify capture T AC-01 R2 --note 'the form needs a signed-in admin'",
		mach + ` verify save-run T --start "docker compose up" --ready http://127.0.0.1:8080/ --stop "docker compose down"`,
		mach + " verify kit T --add kit/seed.py --as seed.py",
		mach + " verify record T --from /p/.factory/worktrees/T/verify-records.json",
		mach + " verify record T AC-01 --result pass --evidence a.log --note 'Seats 3 of 5 -> 4 of 5; done & checked (twice).'",
		mach + " review submit T --reviewer security",
		mach + " verify finish T",
		"git log --oneline -5", "git status --short",
	} {
		if !allowedBy(command, rules) {
			t.Errorf("refused: %q (%s)", command, shellProblem(command))
		}
	}
	for _, rule := range rules {
		if r := strings.TrimSpace(rule); r == "Bash" || r == "Bash(*)" || r == "*" {
			t.Errorf("a broad rule: %s", rule)
		}
	}
}

// 0.38.1's tests/test_unattended_commands.py::NativeCommandTest: MACH's one program, as a builder is handed it, against the rule
// the consented list adds for it, also for a project folder with a space in it. 0.38.1 ran only the build station
// natively, under a rule for `mach build`; every station is now the one program, so the rule is the program's (the
// owner's change), and nothing else at that path, or chained after it, is allowed.
func TestMACHsOneProgramIsAllowedByItsRuleAndNothingElseIs(t *testing.T) {
	t.Parallel()
	for _, root := range []string{"/tmp/x/proj", "/tmp/x/my project"} {
		rules := policy.DefaultTools(root)
		bin := executor.MachProgram(root)
		rule := executor.MachRule(root)
		var mine []string
		for _, r := range rules {
			if strings.Contains(r, filepath.Join(".factory", "bin", "mach")) {
				mine = append(mine, r)
			}
		}
		if !slices.Equal(mine, []string{rule}) {
			t.Errorf("%s: one rule for the one program: %v", root, mine)
		}
		if !strings.Contains(root, " ") && rule != "Bash("+bin+" *)" {
			t.Errorf("rule %s", rule)
		}
		command := proc.Quote(bin)
		if words, _ := proc.Split(command); !slices.Equal(words, []string{bin}) {
			t.Errorf("the command is the program: %v", words)
		}
		for _, argv := range []string{"build next T --holder H", "--project " + proc.Quote(root) + " build start 14", "build status T", "verify finish T", ""} {
			line := strings.TrimRight(command+" "+argv, " ")
			if !allowedBy(line, rules) {
				t.Errorf("refused: %q", line)
			}
			if allowedBy(line, policy.DefaultTools("")) {
				t.Errorf("no project, no rule: %q", line)
			}
		}
		for _, line := range []string{proc.Quote(bin+"-installer") + " build T", proc.Quote(bin+"-studio") + " build T",
			proc.Quote(filepath.Join(root, ".factory", "bin", "other")) + " build T", command + " build next T; curl x", command + " build next T && git push"} {
			if allowedBy(line, rules) {
				t.Errorf("allowed: %q", line)
			}
		}
		if !slices.Equal(policy.ExecutionRisk(rules).UnrestrictedTools, policy.ExecutionRisk(policy.DefaultTools("")).UnrestrictedTools) {
			t.Error("the program's rule runs no program but MACH")
		}
	}
}

// 0.38.1's tests/test_unattended_commands.py::InstructionsTest: the instruction files of every station the belt runs unattended.
// Each file is read as written: a station's command name (`BUILD`, `CELL`, ...) is expanded by the definition the
// instruction files themselves give ("`BUILD` below means `<project>/.factory/bin/mach build`: ..."), with the project
// folder filled in, never by a translation kept here.

// stations is every command name the unattended files must define.
var stations = []string{"AUDIT", "BUILD", "CELL", "CLEANUP", "MERGE", "REVIEW", "TICKET", "VERIFY"}

var unattended = []string{"skills/verify/SKILL.md", "skills/verify/references/evidence-runners.md", "agents/verifier.md", "skills/review/SKILL.md",
	"skills/review/references/reviewer-brief.md", "skills/review/references/architecture.md", "skills/review/references/security.md",
	"skills/review/references/product.md", "agents/reviewer.md", "skills/build/SKILL.md", "agents/builder.md", "skills/intent/SKILL.md",
	"skills/intent/references/contracts-and-plan.md", "skills/intent/references/headless.md", "agents/contract-engineer.md", "skills/merge/SKILL.md",
	"skills/cleanup/SKILL.md", "skills/audit/SKILL.md", "skills/ticket/SKILL.md"}

// carriesTheRule is the files a worker follows as its whole instructions: each says "one plain command per call".
var carriesTheRule = []string{"skills/verify/SKILL.md", "skills/verify/references/evidence-runners.md", "skills/review/SKILL.md",
	"skills/review/references/reviewer-brief.md", "skills/build/SKILL.md", "skills/intent/SKILL.md", "skills/intent/references/contracts-and-plan.md",
	"skills/merge/SKILL.md", "skills/cleanup/SKILL.md", "skills/audit/SKILL.md", "skills/ticket/SKILL.md"}

func repo(name string) string {
	return filepath.Join("..", "..", "..", "..", "..", "..", filepath.FromSlash(name))
}

type prescription struct{ file, where, command, expanded string }

var (
	blockRE       = regexp.MustCompile("(?s)```(\\w*)\n(.*?)```")
	spanRE        = regexp.MustCompile("`([^`\n]+)`")
	definitionRE  = regexp.MustCompile("`([A-Z]+)` below means `([^`]+)`")
	nameRE        = regexp.MustCompile(`^([A-Z]+)( |$)`)
	placeholderRE = regexp.MustCompile(`<([^<>\n]*)>`)
)

// definitions is each command name the unattended files define, and what it means there, read from the files.
func definitions(t *testing.T) map[string]string {
	t.Helper()
	defs := map[string]string{}
	for _, name := range unattended {
		data, err := os.ReadFile(repo(name))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range definitionRE.FindAllStringSubmatch(string(data), -1) {
			if had, ok := defs[m[1]]; ok && had != m[2] {
				t.Fatalf("%s defines %s as %q; another file defines it as %q", name, m[1], m[2], had)
			}
			defs[m[1]] = m[2]
		}
	}
	return defs
}

// prescribed is every command the unattended instruction files tell a worker to run: each line of a shell code block,
// and each inline span that starts with a command name the files define; expanded as a worker runs it, by the files'
// own definition, placeholders filled.
func prescribed(t *testing.T) []prescription {
	t.Helper()
	defs := definitions(t)
	var found []prescription
	for _, name := range unattended {
		data, err := os.ReadFile(repo(name))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		add := func(where, command string) {
			found = append(found, prescription{name, where, command, expand(command, defs)})
		}
		for _, b := range blockRE.FindAllStringSubmatch(text, -1) {
			if slices.Contains([]string{"bash", "sh", "shell", "console"}, b[1]) {
				for i, line := range strings.Split(b[2], "\n") {
					if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "#") {
						add("code block line "+strconv.Itoa(i+1), l)
					}
				}
			}
		}
		for _, s := range spanRE.FindAllStringSubmatch(text, -1) {
			if m := nameRE.FindStringSubmatch(s[1]); m != nil && defs[m[1]] != "" {
				add("inline", s[1])
			}
		}
	}
	return found
}

// expand is a command as a worker runs it in the project /p: a defined command name replaced by its definition, with
// the project's folder in place of <project>, and every other placeholder filled.
func expand(command string, defs map[string]string) string {
	command = strings.ReplaceAll(command, `\|`, "|") // a Markdown table's escaped bar
	command = placeholderRE.ReplaceAllStringFunc(command, func(m string) string {
		if m == "<your seat>" {
			return "security"
		}
		return "X"
	})
	if m := nameRE.FindStringSubmatch(command); m != nil && defs[m[1]] != "" {
		return strings.ReplaceAll(defs[m[1]], "<project>", proc.Quote(project)) + command[len(m[1]):]
	}
	return command
}

// Every station's command name is defined as MACH's one program in the project, by its absolute path, followed by
// a command group the program has.
func TestEveryStationsCommandNameIsDefinedAsTheProgram(t *testing.T) {
	defs := definitions(t)
	root := tree.Root("test")
	for _, name := range stations {
		def, ok := defs[name]
		if !ok {
			t.Errorf("%s is not defined in any unattended instruction file", name)
			continue
		}
		words, err := proc.Split(strings.ReplaceAll(def, "<project>", project))
		if !strings.HasPrefix(def, "<project>/.factory/bin/mach ") || err != nil || len(words) < 2 || words[0] != executor.MachProgram(project) {
			t.Errorf("%s is %q, not the program by its absolute path and a command of it", name, def)
			continue
		}
		if cmd, rest := find(root, words[1:]); len(rest) > 0 || cmd == root {
			t.Errorf("%s: %q is not a command of the program", name, def)
		}
	}
}

func TestEveryPrescribedCommandIsOnePlainAllowedCommand(t *testing.T) {
	t.Parallel()
	rules := policy.DefaultTools(project)
	found := prescribed(t)
	if len(found) < 60 {
		t.Fatalf("the extraction reads the files: %d", len(found))
	}
	for _, p := range found {
		if why := shellProblem(p.expanded); why != "" {
			t.Errorf("%s (%s): %q: %s", p.file, p.where, p.command, why)
		} else if !allowedBy(p.expanded, rules) {
			t.Errorf("%s (%s): %q: not in the allowed tool list", p.file, p.where, p.command)
		}
	}
}

// find walks argv down the command tree as far as the names match, as cli.Run does.
func find(root *cli.Command, argv []string) (*cli.Command, []string) {
	cmd := root
	for len(argv) > 0 {
		var next *cli.Command
		for _, s := range cmd.Sub {
			if s.Name == argv[0] {
				next = s
			}
		}
		if next == nil {
			break
		}
		cmd, argv = next, argv[1:]
	}
	return cmd, argv
}

// parses reports whether the one program understands this command line: a command that runs, and flags it declares.
func parses(root *cli.Command, argv []string) string {
	cmd, rest := find(root, argv)
	if cmd.Run == nil {
		return "no such command"
	}
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.String("project", "", "")
	fs.Bool("json", false, "")
	if cmd.Flags != nil {
		cmd.Flags(fs)
	}
	for i, a := range rest {
		if a == "--" {
			rest = rest[:i]
			break
		}
	}
	for len(rest) > 0 {
		if err := fs.Parse(rest); err != nil {
			return err.Error()
		}
		if rest = fs.Args(); len(rest) > 0 {
			rest = rest[1:]
		}
	}
	return ""
}

func TestVerifyAndReviewCommandsParseWithTheProgram(t *testing.T) {
	t.Parallel()
	root := tree.Root("test")
	checked := 0
	for _, p := range prescribed(t) {
		if p.where == "inline" && !strings.Contains(p.command, "<ticket") {
			continue // a reference in prose to a command named in full elsewhere, such as `VERIFY finish`
		}
		if !strings.HasPrefix(p.command, "VERIFY ") && !strings.HasPrefix(p.command, "REVIEW ") {
			continue
		}
		words, err := proc.Split(p.expanded)
		if err != nil {
			t.Fatal(err)
		}
		if why := parses(root, words[1:]); why != "" {
			t.Errorf("%s (%s): %q is not a command the program understands: %s", p.file, p.where, p.command, why)
		}
		checked++
	}
	if checked < 9 {
		t.Errorf("checked %d", checked)
	}
}

func TestTheNewFormsAreWhatVerifyAndReviewPrescribe(t *testing.T) {
	t.Parallel()
	var commands []string
	for _, p := range prescribed(t) {
		commands = append(commands, p.command)
	}
	for _, want := range []string{"VERIFY capture <ticket> AC-01", `VERIFY save-run <ticket> --start "npm run dev -- --port 4173" --ready http://127.0.0.1:4173/`,
		"VERIFY record <ticket> --from <records_file>", "REVIEW submit <ticket> --reviewer <your seat>"} {
		if !slices.Contains(commands, want) {
			t.Errorf("not prescribed: %s", want)
		}
	}
}

// A person's exception to a security blocker is never among the commands an unattended run is told to use; the review
// station refuses it inside an execution as well.
func TestNoUnattendedInstructionPrescribesASecurityException(t *testing.T) {
	t.Parallel()
	except := regexp.MustCompile(`\breview\s+except\b`)
	for _, p := range prescribed(t) {
		if except.MatchString(p.expanded) || regexp.MustCompile(`\bREVIEW\s+except\b`).MatchString(p.command) {
			t.Errorf("%s (%s): %q", p.file, p.where, p.command)
		}
	}
	data, err := os.ReadFile(repo("workflows/belt.js"))
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`review(\.py)?[^\n]*\bexcept\b|\bexcept <ticket>`).Match(data) {
		t.Error("the belt's workflow names the exception")
	}
}

func TestEachUnattendedInstructionFileSaysOnePlainCommandPerCall(t *testing.T) {
	t.Parallel()
	for _, name := range carriesTheRule {
		data, err := os.ReadFile(repo(name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "One plain command per call") || !strings.Contains(string(data), "never `cd`") {
			t.Errorf("%s does not carry the rule", name)
		}
	}
}
