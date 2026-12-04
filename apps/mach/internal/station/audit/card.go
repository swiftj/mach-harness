package audit

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/proc"
)

// Pillars are the five pillars, their titles and their weights; the weights total 100.
var Pillars = []struct {
	Key, Title string
	Weight     int
}{
	{"environment", "Reproducible environment and build", 25},
	{"test_health", "Baseline test suite health", 25},
	{"linting_security", "Linting, formatting and static analysis", 20},
	{"contracts", "Rules and boundary contracts", 15},
	{"git_hygiene", "Repository hygiene", 15},
}

var (
	secretScanners = []string{"gitleaks", "detect-secrets", "trufflehog", "secretlint", "ggshield", "talisman"}
	conflictRE     = regexp.MustCompile(`(?m)^<<<<<<< .*\n(?:.*\n)*?^>>>>>>> `)
	githubRE       = regexp.MustCompile(`github\.com[:/]([^/]+/[^/]+?)(?:\.git)?$`)
	depsLineRE     = regexp.MustCompile(`(?m)^\s*dependencies\s*=\s*\[\s*["']`)
)

var runNotes = map[string]string{
	"missing": "No command found.", "skipped": "Not run (--no-run).", "unavailable": "The tool is not installed here.",
	"timeout": "Did not finish in time.", "fail": "Exited with an error.", "pass": "Passed.",
}

// slowSuiteSeconds is how long a suite runs before the scorecard says what a build does with it.
const slowSuiteSeconds = 60

// card is the scorecard as it is filled in.
type card struct {
	checks   []Check
	blockers []string
}

// add records one check; points is the score given (clamped to the check's maximum). status "" is decided by points.
func (c *card) add(pillar, check string, max, points int, note, fix, status string) {
	points = min(max, max0(points))
	if status == "" {
		status = "warning"
		if points == max {
			status = "pass"
		} else if points == 0 {
			status = "fail"
		}
	}
	if status == "pass" {
		fix = ""
	}
	c.checks = append(c.checks, Check{Pillar: pillar, Check: check, Score: points, Max: max, Status: status, Note: note, Fix: fix})
}

func max0(n int) int { return max(n, 0) }

func all(ok bool, max int) int {
	if ok {
		return max
	}
	return 0
}

// SuiteTimeNote is one sentence for a suite slower than a minute: what a build does with it. "" otherwise.
func SuiteTimeNote(seconds *float64) string {
	if seconds == nil || *seconds <= slowSuiteSeconds {
		return ""
	}
	return fmt.Sprintf(" One run of the whole suite takes %s seconds, so MACH runs it at checkpoints during a build (at its start, "+
		"now and then along the way, and at its finish) and runs only the ticket's own tests in between.", secondsText(*seconds))
}

func secondsText(s float64) string { return fmt.Sprintf("%.1f", s) }

// runStatus: checks that could not be run are "unknown", not failures of the repository.
func runStatus(r CommandRun) string {
	if r.Status == "skipped" || r.Status == "unavailable" {
		return "unknown"
	}
	return ""
}

func runNote(r CommandRun) string {
	note := runNotes[r.Status]
	if note == "" {
		note = r.Status
	}
	switch {
	case (r.Status == "fail" || r.Status == "timeout" || r.Status == "unavailable") && strings.TrimSpace(r.OutputTail) != "":
		lines := strings.Split(strings.TrimSpace(r.OutputTail), "\n")
		last := []rune(lines[len(lines)-1])
		note += " " + string(last[:min(160, len(last))])
	case r.Status == "pass" && r.Seconds != nil:
		note = "Passed in " + secondsText(*r.Seconds) + " seconds."
	}
	return note
}

func commandText(r CommandRun) string {
	if r.Command == nil {
		return ""
	}
	return *r.Command
}

// score fills in the scorecard.
func (r *repo) score(ctx context.Context, runs map[string]CommandRun, dirty []string, gitDirty bool) *card {
	c := &card{}
	project := r.project

	// 1. Environment and build
	p := "environment"
	var present []string
	for _, m := range []string{"Makefile", "Dockerfile", "MODULE.bazel", "WORKSPACE", "WORKSPACE.bazel", "package.json", "go.mod", "Cargo.toml",
		"pyproject.toml", "setup.py", "requirements.txt", "pom.xml", "build.gradle", "build.gradle.kts"} {
		if r.has(m) {
			present = append(present, m)
		}
	}
	if slices.ContainsFunc(r.files, func(n string) bool { return strings.HasPrefix(strings.ToLower(n), ".devcontainer/") }) {
		present = append(present, ".devcontainer/")
	}
	c.add(p, "Build definition present", 5, all(len(present) > 0, 5), or(strings.Join(present, ", "), "No Makefile, Dockerfile or package manifest found."),
		"Add the manifest for your language, or a Makefile with build and test targets.", "")
	locked, lockNote := r.lockState()
	c.add(p, "Dependencies are locked", 5, all(locked, 5), lockNote, "Commit a lockfile so every agent builds against the same dependency versions.", "")
	build := runs["build"]
	c.add(p, "One-command build exists", 5, all(build.Command != nil, 5), or(commandText(build), "No build command could be found."),
		"Add a 'build' target to the Makefile, or set audit.commands.build in .factory/config.json.", "")
	c.add(p, "Build runs cleanly", 10, all(build.Status == "pass", 10), runNote(build), "Fix the build so it passes from a clean checkout with one command.", runStatus(build))
	if build.Status != "pass" {
		c.blockers = append(c.blockers, map[string]string{"fail": "The build fails.", "timeout": "The build fails.", "missing": "There is no build command."}[build.Status])
		if c.blockers[len(c.blockers)-1] == "" {
			c.blockers[len(c.blockers)-1] = "The build could not be verified here."
		}
	}

	// 2. Tests
	p = "test_health"
	tests := runs["test"]
	testFiles := r.matching(testFileRE)
	note := "No test files found."
	if len(testFiles) > 0 {
		note = fmt.Sprintf("%d test file(s).", len(testFiles))
	}
	c.add(p, "Tests exist", 5, all(len(testFiles) > 0, 5), note, "Add a test suite; agents cannot work test-first without one.", "")
	c.add(p, "One-command test run exists", 5, all(tests.Command != nil, 5), or(commandText(tests), "No test command could be found."),
		"Add a 'test' target to the Makefile, or set audit.commands.test in .factory/config.json.", "")
	c.add(p, "Every test passes", 10, all(tests.Status == "pass", 10), runNote(tests), "Make the suite 100% green before any agent changes code.", runStatus(tests))
	limit := float64(config.CommandLimit("test"))
	fast := tests.Status == "pass" && (tests.Seconds == nil || *tests.Seconds < limit)
	timed := ""
	switch {
	case tests.Status == "pass" && tests.Seconds != nil:
		timed = secondsText(*tests.Seconds) + " seconds." + SuiteTimeNote(tests.Seconds)
	case tests.Status == "fail":
		timed = "Not counted: the suite did not pass."
	default:
		timed = or(runNotes[tests.Status], "Not measured.")
	}
	fix := ""
	if tests.Status == "pass" || tests.Status == "timeout" {
		fix = "Split or speed up the suite; a build runs it whole at its start, at checkpoints and at its finish."
	}
	c.add(p, "Suite finishes in under 5 minutes", 5, all(fast, 5), timed, fix, runStatus(tests))
	switch {
	case len(testFiles) == 0 || tests.Command == nil:
		c.blockers = append(c.blockers, "There is no runnable test suite.")
	case tests.Status == "fail" || tests.Status == "timeout":
		c.blockers = append(c.blockers, "The baseline tests do not pass.")
	case tests.Status != "pass":
		c.blockers = append(c.blockers, "The tests could not be verified here.")
	}

	// 3. Linting, formatting, static analysis
	p = "linting_security"
	lint := runs["lint"]
	typed := slices.ContainsFunc(r.stacks, func(s string) bool { return s == "go" || s == "rust" || s == "java" })
	c.add(p, "Linter configured", 6, all(lint.Command != nil, 6), or(commandText(lint), "No linter configuration found."),
		"Configure a linter (ruff, eslint, golangci-lint, clippy) and add a 'lint' target.", "")
	c.add(p, "Linter passes", 6, all(lint.Status == "pass", 6), runNote(lint), "Fix or explicitly suppress every lint finding.", runStatus(lint))
	formatter := ""
	if typed {
		formatter = "built into the language tooling"
	} else {
		for _, n := range []string{".prettierrc", ".prettierrc.json", ".prettierrc.js", ".prettierrc.yaml", "prettier.config.js", "biome.json", "biome.jsonc",
			".editorconfig", "rustfmt.toml", ".clang-format"} {
			if r.has(n) {
				formatter = n
				break
			}
		}
		if formatter == "" && (r.tool("black") || r.tool("ruff")) {
			formatter = "pyproject.toml"
		}
		if _, ok := r.pkg["prettier"]; formatter == "" && ok {
			formatter = "package.json"
		}
		if formatter == "" && r.has("ruff.toml", ".ruff.toml") {
			formatter = "ruff.toml"
		}
	}
	c.add(p, "Formatter configured", 3, all(formatter != "", 3), or(formatter, "No formatter configuration found."), "Configure a formatter (prettier, ruff format, black, gofmt).", "")
	types := ""
	if typed {
		types = "statically typed language"
	} else {
		for _, n := range []string{"tsconfig.json", "mypy.ini", "pyrightconfig.json", ".mypy.ini"} {
			if r.has(n) {
				types = n
				break
			}
		}
		if types == "" && (r.tool("mypy") || r.tool("pyright")) {
			types = "pyproject.toml"
		}
	}
	c.add(p, "Type checking in place", 3, all(types != "", 3), or(types, "No type checker configured."), "Configure a type checker (mypy, pyright, TypeScript strict mode).", "")
	var hooks strings.Builder
	for _, name := range r.files {
		if name == ".pre-commit-config.yaml" || strings.HasPrefix(name, ".github/workflows/") || name == ".gitlab-ci.yml" {
			hooks.WriteString(r.read(name))
		}
	}
	scanner := ""
	for _, s := range secretScanners {
		if strings.Contains(strings.ToLower(hooks.String()), s) {
			scanner = s
			break
		}
	}
	if scanner == "" && r.has(".gitleaks.toml") {
		scanner = ".gitleaks.toml"
	}
	c.add(p, "Secret scanning configured", 2, all(scanner != "", 2), or(scanner, "No secret scanner in pre-commit hooks or CI."), "Add a secret scanner such as gitleaks to pre-commit or CI.", "")

	// 4. Rules and contracts
	p = "contracts"
	for _, doc := range []struct {
		name   string
		points int
	}{{"CLAUDE.md", 3}, {"AGENTS.md", 2}, {"REVIEW.md", 2}} {
		// Read from the folder, not from Git's list: MACH's own copies are kept out of Git (CLAUDE.local.md holds its guidance).
		names := []string{doc.name}
		if doc.name == "CLAUDE.md" {
			names = append(names, "CLAUDE.local.md")
		}
		there := ""
		for _, n := range names {
			if info, err := os.Stat(filepath.Join(project, n)); err == nil && info.Mode().IsRegular() {
				there = n
				break
			}
		}
		note := "Missing."
		if there == doc.name {
			note = "Found."
		} else if there != "" {
			note = "Found (" + there + ")."
		}
		c.add(p, doc.name+" present", doc.points, all(there != "", doc.points), note, "Run the MACH installer to create it, then edit it for this project.", "")
	}
	readme := ""
	for _, n := range r.files {
		if slices.Contains([]string{"readme.md", "readme.rst", "readme.txt", "readme"}, strings.ToLower(n)) {
			readme = n
			break
		}
	}
	thin := readme != "" && len(strings.TrimSpace(r.read(readme))) <= 200
	note = or(readme, "Missing.")
	if thin {
		note = readme + " is nearly empty."
	}
	c.add(p, "README present", 3, all(readme != "" && !thin, 3), note, "Write a README that says what the project is and how to build and test it.", "")
	contracts := r.matching(ContractRE)
	note = "No Protocol Buffers, OpenAPI, JSON Schema or type declaration files found."
	if len(contracts) > 0 {
		note = fmt.Sprintf("%d contract file(s), such as %s.", len(contracts), contracts[0])
	}
	c.add(p, "Typed boundary contracts present", 5, all(len(contracts) > 0, 5), note,
		"Describe each boundary other code depends on in proto/ (Protocol Buffers, OpenAPI or JSON Schema). The intent station writes these for new slices.", "")

	// 5. Git hygiene
	p = "git_hygiene"
	note = "Has commits."
	if !r.isGit {
		note = "Not a git repository."
	} else if !r.hasCommits {
		note = "No commits yet."
	}
	c.add(p, "Git repository with history", 3, all(r.hasCommits, 3), note, "Run 'git init' and make a first commit; cells are git worktrees and need history.", "")
	if !gitDirty {
		c.add(p, "Clean working tree", 4, 0, "Not a git repository.", "Commit the project to git.", "")
	} else {
		note = "Nothing uncommitted."
		if len(dirty) > 0 {
			note = fmt.Sprintf("%d uncommitted or untracked path(s), such as %s.", len(dirty), dirty[0])
		}
		c.add(p, "Clean working tree", 4, all(len(dirty) == 0, 4), note, "Commit, ignore or remove the uncommitted files before autonomous work starts.", "")
	}
	c.add(p, "A .gitignore is present", 3, all(r.has(".gitignore"), 3), map[bool]string{true: "Found.", false: "Missing."}[r.has(".gitignore")],
		"Add a .gitignore (run the audit with --fix to create one).", "")
	var conflicted []string
	for _, name := range r.files {
		if text := readLimited(filepath.Join(project, name), 500_000); conflictRE.MatchString(text) {
			conflicted = append(conflicted, name)
		}
	}
	note = "None found."
	if len(conflicted) > 0 {
		note = "Conflict markers in " + strings.Join(conflicted[:min(3, len(conflicted))], ", ") + "."
	}
	c.add(p, "No merge conflict markers", 3, all(len(conflicted) == 0, 3), note, "Resolve the conflicts.", "")
	protected, note := r.branchProtection(ctx)
	status := ""
	if protected == nil {
		status = "unknown"
	}
	c.add(p, "Main branch protected", 2, all(protected != nil && *protected, 2), note, "Protect the default branch so nothing merges without review.", status)
	return c
}

func or(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

func readLimited(path string, limit int64) string {
	info, err := os.Stat(path)
	if err != nil || info.Size() > limit {
		return ""
	}
	data, _ := os.ReadFile(path)
	return string(data)
}

func (r *repo) lockState() (bool, string) {
	type stackCheck struct {
		stack string
		ok    bool
	}
	var checks []stackCheck
	if slices.Contains(r.stacks, "node") {
		deps := false
		for _, key := range []string{"dependencies", "devDependencies"} {
			if m, ok := r.pkg[key].(map[string]any); ok && len(m) > 0 {
				deps = true
			}
		}
		checks = append(checks, stackCheck{"node", !deps || r.has("package-lock.json", "yarn.lock", "pnpm-lock.yaml", "bun.lockb")})
	}
	if slices.Contains(r.stacks, "python") {
		var reqs []string
		for _, line := range strings.Split(r.read("requirements.txt"), "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "-") {
				reqs = append(reqs, line)
			}
		}
		declared := len(reqs) > 0 || depsLineRE.MatchString(r.pyproject) || strings.Contains(r.pyproject, "[tool.poetry.dependencies]")
		pinned := len(reqs) > 0 && !slices.ContainsFunc(reqs, func(l string) bool { return !strings.Contains(l, "==") && !strings.Contains(l, " @ ") })
		checks = append(checks, stackCheck{"python", !declared || pinned || r.has("uv.lock", "poetry.lock", "Pipfile.lock", "pdm.lock", "requirements.lock")})
	}
	if slices.Contains(r.stacks, "go") {
		checks = append(checks, stackCheck{"go", r.has("go.sum") || !strings.Contains(r.read("go.mod"), "require")})
	}
	if slices.Contains(r.stacks, "rust") {
		checks = append(checks, stackCheck{"rust", r.has("Cargo.lock")})
	}
	if slices.Contains(r.stacks, "java") {
		checks = append(checks, stackCheck{"java", true})
	}
	if len(checks) == 0 {
		return false, "No recognized package manifest."
	}
	var unlocked []string
	for _, c := range checks {
		if !c.ok {
			unlocked = append(unlocked, c.stack)
		}
	}
	if len(unlocked) == 0 {
		return true, "Locked, or no dependencies declared."
	}
	return false, "No lockfile or pinned versions for: " + strings.Join(unlocked, ", ") + "."
}

// branchProtection asks GitHub whether the default branch is protected; nil when it cannot be told from here.
func (r *repo) branchProtection(ctx context.Context) (*bool, string) {
	if !r.hasCommits {
		return nil, "Not checked: no git history."
	}
	git := gitx.At(r.project)
	remote, _ := git.Out(ctx, "remote", "get-url", "origin")
	m := githubRE.FindStringSubmatch(remote)
	if m == nil {
		return nil, "Not verifiable from here: needs a GitHub remote and the gh tool."
	}
	if !onPath("gh") {
		return nil, "Not verifiable from here: the gh tool is not installed."
	}
	branch, _ := git.Out(ctx, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if _, after, ok := strings.Cut(branch, "/"); ok {
		branch = after
	}
	if branch == "" {
		branch = "main"
	}
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{"gh", "api", "repos/" + m[1] + "/branches/" + branch, "--jq", ".protected"}, Dir: r.project,
		Timeout: 30 * time.Second})
	if err != nil || res.TimedOut {
		return nil, "Not verifiable from here: GitHub did not answer."
	}
	if !res.OK() {
		return nil, "Not verifiable from here: GitHub refused the request."
	}
	protected := strings.TrimSpace(res.Stdout) == "true"
	if protected {
		return &protected, "'" + branch + "' is protected on GitHub."
	}
	return &protected, "'" + branch + "' is not protected on GitHub."
}
