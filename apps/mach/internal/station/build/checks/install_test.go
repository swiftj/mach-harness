package checks

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mach/internal/station/build/core"
	"mach/internal/station/build/suite"
	"mach/internal/testkit"
	"mach/internal/work"
)

// The package-manager stand-in logs its arguments and where it ran, and changes the manifest and lockfile as a real one
// would; with STANDIN_FAILS set it fails as npm does on a version that does not exist.
const npmBody = `echo "$(basename "$0") $* @ $(pwd -P)" >> "$NPM_LOG"
if [ -n "$STANDIN_FAILS" ]; then echo 'npm ERR! 404 Not Found'; exit 1; fi
if [ -f package.json ]; then echo "$*" >> package.json; echo "$*" >> package-lock.json; mkdir -p node_modules/left-pad; fi`

const dependencies = "\n## Dependencies\n\n- T03: `left-pad@1.3.0`\n- T03: `@types/node@20.11.5` (dev)\n"

// nodeProject is the building fixture whose working copy is a Node project (a manifest and a lockfile, committed) and
// whose plan declares two packages for the open task, T03, with the stand-ins on PATH.
func nodeProject(t *testing.T, node bool) *testkit.Project {
	t.Helper()
	p := building(t)
	p.Program("npm", npmBody)
	p.Program("go", npmBody)
	t.Setenv("NPM_LOG", filepath.Join(t.TempDir(), "npm.log"))
	w := workOf(p)
	if node {
		put(t, w, map[string]string{"package.json": "{\"name\": \"sample\"}\n", "package-lock.json": "{}\n", ".gitignore": "node_modules/\n"})
		p.GitIn(w, "add", "-A")
		p.GitIn(w, "commit", "-q", "-m", "a Node project")
	}
	plan := p.Path(".factory", "worktrees", ticketID, "plan.md")
	put(t, filepath.Dir(plan), map[string]string{"plan.md": strings.Replace(readFile(t, plan), "\n## Engineering decisions", dependencies+"\n## Engineering decisions", 1)})
	return p
}

func calls(t *testing.T) []string {
	data, _ := os.ReadFile(os.Getenv("NPM_LOG"))
	if strings.TrimSpace(string(data)) == "" {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// From tests/test_build_install.py InstallTest: the declared packages are installed, pinned, and left for the task's step.
func TestTheDeclaredPackagesAreInstalledPinned(t *testing.T) {
	p := nodeProject(t, true)
	answer, err := Install(open(t, p), "T03", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if answer.Status != "INSTALLED" || !slices.Equal(answer.Installed, []string{"left-pad@1.3.0", "@types/node@20.11.5 (dev)"}) {
		t.Fatalf("%+v", answer)
	}
	w, _ := filepath.EvalSymlinks(workOf(p))
	want := []string{"npm install --save-exact left-pad@1.3.0 @ " + w, "npm install --save-exact --save-dev @types/node@20.11.5 @ " + w}
	if got := calls(t); !slices.Equal(got, want) {
		t.Errorf("calls %q", got)
	}
	if !slices.Equal(answer.Changed, []string{"package-lock.json", "package.json"}) {
		t.Errorf("changed %v", answer.Changed)
	}
	contains(t, answer.Committed, "commits the manifest and lockfile", "mach build red LOCAL-001 T03")
	b := open(t, p)
	if got := b.ChangedFiles(); !slices.Equal(got, []string{"package-lock.json", "package.json"}) {
		t.Errorf("not left uncommitted: %v", got)
	}
	task := b.Record.Task("T03")
	installs := Installs(task)
	if len(installs) != 2 || installs[0].Packages[0].Name != "left-pad" || installs[1].Packages[0].Name != "@types/node" || !installs[1].Packages[0].Dev {
		t.Fatalf("recorded %+v", installs)
	}
	if !reflect.DeepEqual(InstalledFiles(task), map[string]bool{"package.json": true, "package-lock.json": true}) {
		t.Errorf("installed files %v", InstalledFiles(task))
	}
	if g := gates(t, p, "build.install"); len(g) != 1 || g[0]["outcome"] != "pass" || g[0]["packages"] != float64(2) {
		t.Errorf("gate %v", g)
	}
	// The build report lists what was installed, by task.
	report := InstallsReport(b.Record)
	if len(report) != 2 || report[0].Task != "T03" || report[0].Manager != "npm" || report[1].Packages[0].Version != "20.11.5" {
		t.Errorf("report %+v", report)
	}
	if strings.Contains(answer.Words(), "—") {
		t.Error("an em dash")
	}
}

func TestOnlyWhatThePlanDeclaresIsInstalled(t *testing.T) {
	p := nodeProject(t, true)
	_, err := Install(open(t, p), "T03", []string{"lodash"}, "")
	contains(t, refused(t, err, "not-declared"), "The plan does not declare lodash for T03, so nothing was installed", "left-pad@1.3.0", "report it as a plan defect")
	if len(calls(t)) != 0 {
		t.Error("something ran")
	}
	answer, err := Install(open(t, p), "T03", []string{"left-pad@1.3.0"}, "")
	if err != nil || !slices.Equal(answer.Installed, []string{"left-pad@1.3.0"}) {
		t.Fatalf("%+v %v", answer, err)
	}
}

func TestATaskWithNothingDeclaredAndATaskNotOpenAreRefused(t *testing.T) {
	p := nodeProject(t, true)
	set(t, p, func(r *core.Record) { r.Loop = 1 })
	plan := p.Path(".factory", "worktrees", ticketID, "plan.md")
	put(t, filepath.Dir(plan), map[string]string{"plan.md": strings.ReplaceAll(readFile(t, plan), "- T03:", "- T04:")})
	_, err := Install(open(t, p), "T03", nil, "")
	contains(t, refused(t, err, "not-declared"), "The plan declares no package for T03, so nothing was installed", "In a revision round")
	_, err = Install(open(t, p), "T04", nil, "")
	contains(t, refused(t, err, "plan-order"), "T04 is not the open task", "mach build install LOCAL-001 T03")
	if len(calls(t)) != 0 {
		t.Error("something ran")
	}
}

func TestAWorkingCopyWithNoManagerOrTwoSaysWhatToDo(t *testing.T) {
	p := nodeProject(t, false)
	_, err := Install(open(t, p), "T03", nil, "")
	contains(t, refused(t, err, "no-package-manager"), "No package manager MACH can run is in use at the top of the ticket's working copy", "Nothing was installed")
	put(t, workOf(p), map[string]string{"package.json": "{}", "go.mod": "module example.com/x\n"})
	_, err = Install(open(t, p), "T03", nil, "")
	contains(t, refused(t, err, "package-manager-unclear"), "holds the manifests of more than one package manager (npm, go)", "mach build install LOCAL-001 <task> --manager npm")
	if len(calls(t)) != 0 {
		t.Error("something ran")
	}
	if _, err := Install(open(t, p), "T03", nil, "npm"); err != nil {
		t.Fatal(err)
	}
	if got := calls(t); len(got) != 2 || !strings.HasPrefix(got[0], "npm ") {
		t.Errorf("%v", got)
	}
	_, err = Install(open(t, p), "T03", nil, "go")
	contains(t, refused(t, err, "no-dev-dependencies"), "go has no development dependencies", "@types/node@20.11.5")
}

func TestAFailedInstallSaysSoAndRecordsNothing(t *testing.T) {
	p := nodeProject(t, true)
	t.Setenv("STANDIN_FAILS", "1")
	_, err := Install(open(t, p), "T03", nil, "")
	contains(t, refused(t, err, "install-failed"), "npm could not install left-pad@1.3.0", "run this again", "npm ERR! 404", "It changed no file")
	for _, task := range open(t, p).Record.Tasks {
		if len(Installs(&task)) > 0 {
			t.Errorf("%s recorded an install", task.ID)
		}
	}
}

func TestTheInstallCountsAsTheSetupForTheFilesItLeaves(t *testing.T) {
	p := nodeProject(t, true)
	p.Program("setup-standin", `echo ran >> "$NPM_LOG.setup"`)
	set(t, p, func(r *core.Record) { r.SetupCmd = s("setup-standin") })
	if ran, err := suite.New(open(t, p), suite.Hooks{}).EnsureSetup(suite.SetupOptions{}); err != nil || ran == nil {
		t.Fatalf("the setup did not run first: %v %v", ran, err)
	}
	if _, err := Install(open(t, p), "T03", nil, ""); err != nil {
		t.Fatal(err)
	}
	b := open(t, p)
	if ran, err := suite.New(b, suite.Hooks{}).EnsureSetup(suite.SetupOptions{}); err != nil || ran != nil {
		t.Errorf("the setup command ran again: %v %v", ran, err)
	}
	run := suite.SetupRuns(b.Record)[b.Work()]
	if string(run.Rest["by"]) != `"mach build install for T03"` {
		t.Errorf("setup run %+v", run)
	}
	if got := strings.Count(readFile(t, os.Getenv("NPM_LOG")+".setup"), "ran"); got != 1 {
		t.Errorf("the setup ran %d times", got)
	}
}

func TestSplitName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"left-pad": "left-pad", "left-pad@1.3.0": "left-pad", "@types/node": "@types/node",
		"@types/node@20.1.0": "@types/node", "httpx==0.27.2": "httpx"} {
		if got := SplitName(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// From tests/test_build_install.py DeclarationTest: the section's grammar as the build station reads it (the work
// package's reader, which check-plan holds the plan to).
func TestTheDependenciesSectionAsInstallReadsIt(t *testing.T) {
	t.Parallel()
	text := "## Tasks\n\n- [ ] T01 [test] x\n- [ ] T02 [impl] y\n\n## Dependencies\n\n<!-- a comment -->\n" +
		"- T02: `zod@3.23.8`\n- T02: `@scope/pkg@1.0.0-rc.1` (dev)\n- T01: `httpx==0.27.2` (uv, in services/api)\n- T02: `golang.org/x/text@v0.14.0` (go)\n"
	entries, problems := work.ParseDependencies(text)
	if len(problems) != 0 || len(entries) != 4 {
		t.Fatalf("%+v %v", entries, problems)
	}
	got := [][]any{}
	for _, e := range entries {
		got = append(got, []any{e.Task, e.Name, e.Version, e.Dev, e.Manager, e.Folder})
	}
	want := [][]any{{"T02", "zod", "3.23.8", false, "", "."}, {"T02", "@scope/pkg", "1.0.0-rc.1", true, "", "."},
		{"T01", "httpx", "0.27.2", false, "uv", "services/api"}, {"T02", "golang.org/x/text", "v0.14.0", false, "go", "."}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	if d := work.Declared(text, "T01"); len(d) != 1 || d[0].Name != "httpx" {
		t.Errorf("%v", d)
	}
	for _, spec := range []string{"zod@^3.23.8", "zod@~3.23", "zod@>=3", "zod@3.x", "zod@*", "zod@latest", "zod", "zod@", "zod==3.*", "zod@3.23.8 || 4"} {
		if p := work.DependencyProblems("- [ ] T02 [impl] y\n\n## Dependencies\n\n- T02: `" + spec + "`\n"); len(p) != 1 {
			t.Errorf("%s: %v", spec, p)
		}
	}
	bad := "- [ ] T02 [impl] y\n\n## Dependencies\n\n- T09: `zod@3.23.8`\n- T02: `zod@3.23.8` (fast)\n- T02: `-rf@1.0.0`\n" +
		"- T02: `left-pad@1.3.0`\n- T02: `left-pad@1.3.0` (dev)\nT02 zod 3\n"
	said := strings.Join(work.DependencyProblems(bad), " | ")
	for _, words := range []string{"which is not a task in this plan", "'fast' is not `dev`", "'-rf' is not a package name", "declares left-pad twice"} {
		contains(t, said, words)
	}
	if e, p := work.ParseDependencies("## Dependencies\n\n- None. This slice adds no package.\n"); len(e) != 0 || len(p) != 0 {
		t.Error("None declares something")
	}
	top := t.TempDir()
	if len(work.DetectManagers(top)) != 0 {
		t.Error("an empty folder has a manager")
	}
	put(t, top, map[string]string{"package.json": "{}"})
	if got := work.DetectManagers(top); !slices.Equal(got, []string{"npm"}) {
		t.Error(got)
	}
	put(t, top, map[string]string{"pnpm-lock.yaml": "", "go.mod": "module x\n"})
	if got := work.DetectManagers(top); !slices.Equal(got, []string{"pnpm", "go"}) {
		t.Error(got)
	}
	for _, c := range []struct {
		manager string
		dev     bool
		want    string
	}{{"pnpm", true, "pnpm add --save-exact --save-dev zod@3.23.8"}, {"uv", false, "uv add zod==3.23.8"}, {"cargo", false, "cargo add zod@=3.23.8"}} {
		if got := strings.Join(work.InstallCommand(c.manager, entries[:1], c.dev), " "); got != c.want {
			t.Errorf("%s", got)
		}
	}
}

// keep_entry_points: the builder's note is copied into the ticket's folder; none given keeps the last.
func TestKeepEntryPoints(t *testing.T) {
	p := building(t)
	b := open(t, p)
	if KeepEntryPoints(b, "", p.Dir) != "" {
		t.Error("a note where none was given")
	}
	put(t, workOf(p), map[string]string{"notes/entry.md": "  Open /invite.  \n"})
	if KeepEntryPoints(b, "notes/entry.md", p.Dir) != EntryPoints || readFile(t, b.File(EntryPoints)) != "Open /invite.\n" {
		t.Error("not kept from the working copy")
	}
	if KeepEntryPoints(b, "", p.Dir) != EntryPoints {
		t.Error("an earlier note is kept")
	}
	if KeepEntryPoints(b, "missing.md", p.Dir) != EntryPoints {
		t.Error("a missing note refuses nothing")
	}
}
