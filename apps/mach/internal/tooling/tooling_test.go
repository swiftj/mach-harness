package tooling

import (
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
)

// project is a scratch project whose lint command passes unless a file named "bad" exists, and whose tests pass.
func project(t *testing.T, settings map[string]any) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands()}
	cfg := map[string]any{"audit": map[string]any{"commands": map[string]any{"lint": "sh lint.sh", "test": "sh test.sh"}}}
	for k, v := range settings {
		cfg[k] = v
	}
	p.Record(".factory/config.json", cfg)
	p.Write("lint.sh", "if [ -e bad ]; then echo 'bad: error, not formatted'; exit 1; fi\n")
	p.Write("test.sh", "exit 0\n")
	p.Write("package.json", `{"name":"app","scripts":{"lint":"prettier ."},"dependencies":{"left-pad":"1.0.0"}}`+"\n")
	p.Write("src/app.js", "export const a = 1;\n")
	p.Write(".gitignore", ".factory/\n")
	p.Commit("A project")
	return p
}

func TestWhatIsAToolingFileIsDecidedByItsName(t *testing.T) {
	t.Parallel()
	for name, kind := range map[string]string{
		".prettierignore": "ignore", "web/.gitignore": "ignore", ".eslintrc.json": "style", "eslint.config.mjs": "style", ".editorconfig": "style",
		".husky/pre-commit": "style", ".nvmrc": "version", "Makefile": "build", "build/rules.mk": "build", "justfile": "build",
		".github/workflows/ci.yml": "ci", ".gitlab-ci.yml": "ci", "package.json": "package-scripts", "web/package.json": "package-scripts",
		"src/app.js": "", "README.md": "", "docs/design/tokens.md": "", "proto/api.proto": "", ".factory/config.json": "", ".claude/settings.json": "",
		"../outside/.gitignore": "", "tsconfig.json": "", "pyproject.toml": "", "migrations/001.sql": "",
	} {
		if got := KindOf(name); got != kind {
			t.Errorf("%s: %q, want %q", name, got, kind)
		}
	}
}

func TestAPackageFileIsToolingOnlyWhenItsScriptsAndToolSettingsChange(t *testing.T) {
	t.Parallel()
	before := `{"name":"app","scripts":{"lint":"prettier ."},"dependencies":{"a":"1"}}`
	if other, ok := PackageChange(before, `{"name":"app","dependencies":{"a":"1"},"scripts":{"lint":"prettier src"},"prettier":{"semi":false}}`); !ok || len(other) != 0 {
		t.Errorf("scripts and prettier only: %v %v", other, ok)
	}
	if other, ok := PackageChange(before, `{"name":"app","scripts":{"lint":"prettier ."},"dependencies":{"a":"2"},"version":"2"}`); !ok || strings.Join(other, ",") != "dependencies,version" {
		t.Errorf("a dependency and the version: %v %v", other, ok)
	}
	if _, ok := PackageChange("", `{}`); ok {
		t.Error("a new package.json has no earlier version to compare")
	}
}

func TestAToolingChangeLandsWithoutATicketAndOnlyItsFilesAreCommitted(t *testing.T) {
	t.Parallel()
	p := project(t, nil)
	p.Write(".prettierignore", "docs/\n")
	p.Write("docs/design/waiting.md", "a person's own file, not part of this change\n")
	var got Landed
	p.Mach("tooling", "land", ".prettierignore", "--why", "Prettier leaves docs alone").OK().Into(&got)
	if got.Branch != "main" || got.Lint != "pass" || got.Test != "pass" || got.Commit != p.Git("rev-parse", "HEAD") {
		t.Fatalf("%+v", got)
	}
	if said := p.Git("log", "-1", "--format=%s"); said != "Tooling: Prettier leaves docs alone" {
		t.Errorf("the commit says %q", said)
	}
	if files := p.Git("show", "--name-only", "--format=", "HEAD"); files != ".prettierignore" {
		t.Errorf("the commit holds %q", files)
	}
	if left := p.Git("status", "--porcelain"); !strings.Contains(left, "docs/") {
		t.Errorf("the person's own file is still theirs, uncommitted: %q", left)
	}
	if log := p.Read(".factory/tooling.jsonl"); !strings.Contains(log, `"why":"Prettier leaves docs alone"`) || !strings.Contains(log, got.Commit) {
		t.Errorf("the record: %s", log)
	}
}

func TestAFileThatIsNotToolingIsSentToATicketAndNothingIsCommitted(t *testing.T) {
	t.Parallel()
	p := project(t, nil)
	head := p.Git("rev-parse", "HEAD")
	p.Write(".prettierignore", "docs/\n")
	p.Write("src/app.js", "export const a = 2;\n")
	if _, next := p.Mach("tooling", "land", ".prettierignore", "src/app.js", "--why", "x").Refused(CodeNotTooling); !strings.Contains(next, "/mach ticket") {
		t.Errorf("next: %s", next)
	}
	p.Write("package.json", `{"name":"app","scripts":{"lint":"prettier ."},"dependencies":{"left-pad":"2.0.0"}}`+"\n")
	if msg, _ := p.Mach("tooling", "land", "package.json", "--why", "x").Refused(CodeNotTooling); !strings.Contains(msg, "dependencies") {
		t.Errorf("a dependency change in package.json: %s", msg)
	}
	p.Mach("tooling", "land", "Makefile", "--why", "x").Refused(CodeNothing)
	if p.Git("rev-parse", "HEAD") != head {
		t.Error("something was committed")
	}
	var checked Checked
	p.Mach("tooling", "check", ".prettierignore", "src/app.js").OK().Into(&checked)
	if checked.Tooling || checked.Files[0].Kind != "ignore" || checked.Files[1].Kind != "" {
		t.Errorf("%+v", checked)
	}
}

func TestAFailingCheckRefusesAndAPersonsWordLandsItAnyway(t *testing.T) {
	t.Parallel()
	p := project(t, nil)
	p.Write("bad", "")
	p.Write("package.json", `{"name":"app","scripts":{"lint":"prettier src"},"dependencies":{"left-pad":"1.0.0"}}`+"\n")
	msg, next := p.Mach("tooling", "land", "package.json", "--why", "Lint only src").Refused(CodeChecksFailed)
	if !strings.Contains(msg, "bad: error, not formatted") || !strings.Contains(next, "--anyway") {
		t.Errorf("%s\n%s", msg, next)
	}
	var got Landed
	p.Mach("tooling", "land", "package.json", "--why", "Lint only src", "--anyway", "the failing file is another change's").OK().Into(&got)
	if got.Lint != "fail" || got.Anyway == "" || got.Commit != p.Git("rev-parse", "HEAD") {
		t.Errorf("%+v", got)
	}
}

func TestWhereTheProjectUsesPullRequestsTheChangeGoesOnItsOwnBranch(t *testing.T) {
	p := project(t, map[string]any{"merge": map[string]any{"method": "pr"}})
	origin := p.Path("..", "origin.git")
	p.Git("init", "--quiet", "--bare", "--initial-branch=main", origin)
	p.Git("remote", "add", "origin", origin)
	p.Git("push", "--quiet", "origin", "main")
	p.Program("gh", `echo "https://github.com/acme/app/pull/7"`)
	head := p.Git("rev-parse", "HEAD")
	p.Write(".github/workflows/ci.yml", "on: push\n")
	var got Landed
	p.Mach("tooling", "land", ".github/workflows/ci.yml", "--why", "CI runs on a push").OK().Into(&got)
	if !strings.HasPrefix(got.Branch, "tooling/") || got.PullRequest != "https://github.com/acme/app/pull/7" {
		t.Fatalf("%+v", got)
	}
	if p.Git("rev-parse", "--abbrev-ref", "HEAD") != "main" || p.Git("rev-parse", "HEAD") != head {
		t.Error("the folder is back on main, and main has not moved")
	}
	if p.GitIn(origin, "rev-parse", got.Branch) != got.Commit {
		t.Error("the branch was pushed")
	}
}
