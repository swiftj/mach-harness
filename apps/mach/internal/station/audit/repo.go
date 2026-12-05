package audit

import (
	"context"
	"encoding/json/v2"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/config"
	"mach/internal/gitx"
)

var (
	testFileRE = regexp.MustCompile(`(^|/)(test_[^/]+\.py|[^/]+_test\.(py|go|rb|rs)|[^/]+\.(test|spec)\.[cm]?[jt]sx?|[^/]+Tests?\.(java|kt|cs|swift))$` +
		`|(^|/)(tests?|__tests__|spec)/[^/]+\.[A-Za-z]+$|(^|/)src/test/`)
	makeTargetRE = regexp.MustCompile(`(?m)^([A-Za-z0-9_.-]+)\s*:(?:[^=]|$)`)
	skipDirs     = []string{".git", ".factory", "node_modules", ".venv", "venv", "env", "__pycache__", "target", "dist", "build", ".tox",
		".mypy_cache", ".pytest_cache", "vendor"}
)

// repo is what the audit knows about the repository before running anything.
type repo struct {
	project    string
	isGit      bool
	hasCommits bool
	head       *string
	files      []string // the project's files, relative, MACH's own installed files left out
	names      map[string]bool
	cfg        *config.Config
	pyproject  string
	pkg        map[string]any
	targets    map[string]bool
	stacks     []string
}

func inspect(ctx context.Context, project string, cfg *config.Config) *repo {
	r := &repo{project: project, cfg: cfg, names: map[string]bool{}, targets: map[string]bool{}}
	git := gitx.At(project)
	r.isGit = git.Has(ctx, "rev-parse", "--is-inside-work-tree")
	r.hasCommits = r.isGit && git.Has(ctx, "rev-parse", "--verify", "-q", "HEAD")
	if r.hasCommits {
		if h := git.Head(ctx); h != "" {
			r.head = &h
		}
	}
	for _, name := range r.listFiles(ctx) {
		// MACH's own installed files are not the project's code.
		if strings.HasPrefix(name, ".claude/") || strings.HasPrefix(name, ".factory/") {
			continue
		}
		r.files = append(r.files, name)
		r.names[strings.ToLower(name)] = true
	}
	r.pyproject = readSmall(filepath.Join(project, "pyproject.toml"))
	r.pkg = map[string]any{}
	if text := readSmall(filepath.Join(project, "package.json")); text != "" {
		var v any
		if json.Unmarshal([]byte(text), &v) == nil {
			if m, ok := v.(map[string]any); ok {
				r.pkg = m
			}
		}
	}
	for _, m := range makeTargetRE.FindAllStringSubmatch(makefileText(project, ""), -1) {
		r.targets[m[1]] = true
	}
	r.stacks = r.findStacks()
	return r
}

func (r *repo) listFiles(ctx context.Context) []string {
	if r.isGit {
		if lines, err := gitx.At(r.project).Lines(ctx, "-c", "core.quotepath=off", "ls-files", "--cached", "--others", "--exclude-standard"); err == nil {
			var found []string
			for _, line := range lines {
				if info, err := os.Stat(filepath.Join(r.project, line)); err == nil && info.Mode().IsRegular() {
					found = append(found, line)
				}
			}
			return found
		}
	}
	var found []string
	_ = filepath.WalkDir(r.project, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && path != r.project && slices.Contains(skipDirs, d.Name()) {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() {
			rel, _ := filepath.Rel(r.project, path)
			found = append(found, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(found)
	return found
}

// has reports whether the project holds any of these files (by their path from the top, in any case).
func (r *repo) has(names ...string) bool {
	for _, n := range names {
		if r.names[strings.ToLower(n)] {
			return true
		}
	}
	return false
}

func (r *repo) matching(re *regexp.Regexp) []string {
	var found []string
	for _, name := range r.files {
		if re.MatchString(name) {
			found = append(found, name)
		}
	}
	return found
}

func (r *repo) findStacks() []string {
	var stacks []string
	if r.has("MODULE.bazel", "WORKSPACE", "WORKSPACE.bazel") {
		stacks = append(stacks, "bazel") // first: where Bazel builds the project, it runs the other languages' tools itself
	}
	if r.has("package.json") {
		stacks = append(stacks, "node")
	}
	anyPy := slices.ContainsFunc(r.files, func(n string) bool { return strings.HasSuffix(n, ".py") })
	if r.has("pyproject.toml", "setup.py", "setup.cfg", "requirements.txt") || (len(stacks) == 0 && anyPy) {
		stacks = append(stacks, "python")
	}
	if r.has("go.mod") {
		stacks = append(stacks, "go")
	}
	if r.has("Cargo.toml") {
		stacks = append(stacks, "rust")
	}
	if r.has("pom.xml", "build.gradle", "build.gradle.kts") {
		stacks = append(stacks, "java")
	}
	return stacks
}

// tool reports whether pyproject.toml has a [tool.<section>] table.
func (r *repo) tool(section string) bool {
	return regexp.MustCompile(`(?m)^\[tool\.` + regexp.QuoteMeta(section) + `(\.|\])`).MatchString(r.pyproject)
}

func (r *repo) nodeRunner() string {
	switch {
	case r.has("pnpm-lock.yaml"):
		return "pnpm"
	case r.has("yarn.lock"):
		return "yarn"
	}
	return "npm"
}

// script is the command that runs package.json's script name, or "" when there is none (or only npm's stub).
func (r *repo) script(name string) string {
	scripts, _ := r.pkg["scripts"].(map[string]any)
	value, ok := scripts[name].(string)
	if !ok || strings.Contains(value, "no test specified") {
		return ""
	}
	if name == "test" {
		return r.nodeRunner() + " test"
	}
	return r.nodeRunner() + " run " + name
}

func (r *repo) read(name string) string { return readSmall(filepath.Join(r.project, name)) }

// found is a command and where it came from.
type found struct{ command, source string }

// detect chooses the build, test and lint commands: one given as an argument wins, then audit.commands, then the
// Makefile's target, then the stack's default.
func (r *repo) detect(overrides map[string]string) map[string]found {
	configured := auditCommands(r.cfg)
	out := map[string]found{}
	for _, kind := range Kinds {
		switch {
		case overrides[kind] != "":
			out[kind] = found{overrides[kind], "argument"}
		case strings.TrimSpace(configured[kind]) != "":
			out[kind] = found{configured[kind], "config"}
		case r.targets[kind]:
			out[kind] = found{"make " + kind, "Makefile"}
		default:
			for _, stack := range r.stacks {
				if command := r.stackCommand(stack, kind); command != "" {
					out[kind] = found{command, stack}
					break
				}
			}
		}
	}
	return out
}

// DetectCommand is the command of one kind ("build", "test" or "lint") the audit chooses in folder, and where it was
// found ("config", "Makefile", the stack; "" for none): audit.commands in cfg, then the Makefile's target, then the
// stack's default. Release qualification asks it for the test suite of a checked-out commit. 0.38.1:
// audit.detect_commands(Repo(folder), ...)[kind].
func DetectCommand(ctx context.Context, folder string, cfg *config.Config, kind string) (command, source string) {
	f := inspect(ctx, folder, cfg).detect(nil)[kind]
	return f.command, f.source
}

func pick(kind string, build, test, lint string) string {
	return map[string]string{"build": build, "test": test, "lint": lint}[kind]
}

func (r *repo) stackCommand(stack, kind string) string {
	switch stack {
	case "node":
		if s := r.script(kind); s != "" {
			return s
		}
		if kind == "lint" {
			return r.script("check")
		}
		if kind == "build" {
			return "builtin:no-build-step"
		}
	case "python":
		switch kind {
		case "build":
			return "builtin:python-syntax"
		case "test":
			if r.has("pytest.ini", "conftest.py") || r.tool("pytest") || strings.Contains(r.read("requirements.txt"), "pytest") || strings.Contains(r.pyproject, "pytest") {
				return "python3 -m pytest -q"
			}
			for _, name := range r.matching(testFileRE) {
				if strings.HasSuffix(name, ".py") {
					folder := "."
					if isDir(filepath.Join(r.project, "tests")) {
						folder = "tests"
					} else if isDir(filepath.Join(r.project, "test")) {
						folder = "test"
					}
					return "python3 -m unittest discover -s " + folder
				}
			}
			return ""
		}
		if r.has("ruff.toml", ".ruff.toml") || r.tool("ruff") {
			return "ruff check ."
		}
		if r.has(".flake8") || strings.Contains(r.read("setup.cfg")+r.read("tox.ini"), "[flake8]") {
			return "flake8"
		}
	case "go":
		lint := "go vet ./..."
		if r.has(".golangci.yml", ".golangci.yaml", ".golangci.toml") {
			lint = "golangci-lint run"
		}
		return pick(kind, "go build ./...", "go test ./...", lint)
	case "rust":
		return pick(kind, "cargo build --quiet", "cargo test --quiet", "cargo clippy --quiet -- -D warnings")
	case "bazel":
		wrapper := "bazel"
		if r.has(".bazelversion") && onPath("bazelisk") {
			wrapper = "bazelisk"
		}
		return pick(kind, wrapper+" build //...", wrapper+" test //...", "")
	case "java":
		if r.has("pom.xml") {
			return pick(kind, "mvn -q -DskipTests package", "mvn -q test", "")
		}
		wrapper := "gradle"
		if r.has("gradlew") {
			wrapper = "./gradlew"
		}
		return pick(kind, wrapper+" assemble -q", wrapper+" test -q", "")
	}
	return ""
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
