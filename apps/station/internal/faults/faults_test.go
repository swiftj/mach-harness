package faults

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

// the real faults.py, found before any test changes the working folder
var faultsPy, _ = filepath.Abs("../../../../skills/intent/scripts/faults.py")

func realFaults(t *testing.T) string { return faultsPy }

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

const fakeScript = `import sys
def main():
    import argparse
    p = argparse.ArgumentParser()
    sub = p.add_subparsers()
    sub.add_parser("start")
    sub.add_parser( 'lanes-open')
    return {}["x"]

if __name__ == "__main__":
    import contextlib as _c, os as _o, runpy as _r  # MACH records an internal error for /mach report (skills/intent/scripts/faults.py)
    with _c.suppress(Exception): _r.run_path(next(p for p in (_o.path.join(_o.path.abspath(__file__).rsplit(_o.sep, 3)[0], d, "scripts", "faults.py") for d in ("intent", "mach-intent")) if _o.path.isfile(p)))["install"](__file__)
    sys.exit(main())
`

// layout makes a MACH tree (plugin or project install) with faults.py and a script beside it, and a project.
func layout(t *testing.T, projectInstall bool) (script, project string) {
	t.Helper()
	base := t.TempDir()
	base, _ = filepath.EvalSymlinks(base)
	skills := filepath.Join(base, "plugin", "skills")
	intent, build := "intent", "build"
	if projectInstall {
		skills = filepath.Join(base, "proj", ".claude", "skills")
		intent, build = "mach-intent", "mach-build"
	}
	faults, _ := os.ReadFile(realFaults(t))
	write(t, filepath.Join(skills, intent, "scripts", "faults.py"), string(faults))
	script = filepath.Join(skills, build, "scripts", "build.py")
	write(t, script, fakeScript)
	write(t, filepath.Join(skills, build, "scripts", "lanes.py"), `sub.add_parser("lanes-plan")`)
	write(t, filepath.Join(base, "plugin", ".claude-plugin", "plugin.json"), `{"version": "0.38.1"}`)
	project = filepath.Join(base, "proj")
	write(t, filepath.Join(project, ".factory", ".mach-manifest.json"), `{"version": "0.38.0"}`)
	os.MkdirAll(filepath.Join(project, ".factory", "worktrees", "T-1", "repo", "sub"), 0o755)
	return script, project
}

func onlyRecord(t *testing.T, project string) (string, *pyjson.Map) {
	t.Helper()
	dir := filepath.Join(project, ".factory", "local", "faults")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	if len(names) != 1 {
		t.Fatalf("records: %v", names)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, names[0]))
	v, err := pyjson.Loads(raw)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw), pyjson.Dict(v)
}

type boom struct{}

func (boom) PyName() string { return "KeyError" }

// crash runs a function that panics under Install, as main does, and returns what it printed and the status it exited with.
func crash(t *testing.T, script string, argv []string, value any) (string, int) {
	t.Helper()
	var out bytes.Buffer
	code := -1
	stderr, exit, args = &out, func(c int) { code = c }, func() []string { return argv }
	defer func() { stderr, exit, args = os.Stderr, os.Exit, func() []string { return os.Args[1:] } }()
	func() {
		defer Install(script)()
		deeper(value)
	}()
	return out.String(), code
}

func deeper(value any) { panic(value) }

func TestRecordMatchesPythons(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	for _, projectInstall := range []bool{false, true} {
		for _, where := range []string{"project-flag", "worktree", "above"} {
			name := fmt.Sprintf("install=%v/%s", projectInstall, where)
			goScript, goProject := layout(t, projectInstall)
			pyScript, pyProject := layout(t, projectInstall)
			argvFor := func(project string) ([]string, string) {
				switch where {
				case "project-flag":
					return []string{"start", "T-1", "--project", project, "--holder=x"}, t.TempDir()
				case "worktree":
					return []string{"lanes-open", "start", "T-1"}, filepath.Join(project, ".factory", "worktrees", "T-1", "repo", "sub")
				}
				return []string{"T-1", "start"}, filepath.Join(project, ".factory", "worktrees")
			}
			argv, cwd := argvFor(pyProject)
			cmd := exec.Command("python3", append([]string{"-I", pyScript}, argv...)...)
			cmd.Dir = cwd
			cmd.Env = append(os.Environ(), "MACH_EXECUTION_ID=x0123456789ab", "PYTHONDONTWRITEBYTECODE=1")
			pyOut, _ := cmd.CombinedOutput()
			if cmd.ProcessState.ExitCode() != 1 || !strings.Contains(string(pyOut), "KeyError") {
				t.Fatalf("%s: python ended %d: %s", name, cmd.ProcessState.ExitCode(), pyOut)
			}
			argv, cwd = argvFor(goProject)
			t.Chdir(cwd)
			t.Setenv("MACH_EXECUTION_ID", "x0123456789ab")
			out, code := crash(t, goScript, argv, boom{})
			if code != 1 || !strings.HasPrefix(out, "panic: ") || !strings.Contains(out, "deeper") {
				t.Errorf("%s: exit %d, stderr %q", name, code, out)
			}
			_, want := onlyRecord(t, pyProject)
			raw, got := onlyRecord(t, goProject)
			for _, key := range []string{"schema", "count", "reported", "mach", "script", "command", "exception", "message", "message_left_out", "platform", "supervised"} {
				if g, w := pyjson.Dumps(got.Get(key)), pyjson.Dumps(want.Get(key)); g != w {
					t.Errorf("%s: %s = %s, want %s", name, key, g, w)
				}
			}
			if strings.Join(got.Keys(), ",") != strings.Join(want.Keys(), ",") {
				t.Errorf("%s: keys %v, want %v", name, got.Keys(), want.Keys())
			}
			stamp := regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`)
			if !stamp.MatchString(pyjson.PyStr(got.Get("first_seen"))) || got.Get("first_seen") != got.Get("last_seen") {
				t.Errorf("%s: times %v %v", name, got.Get("first_seen"), got.Get("last_seen"))
			}
			if got.Get("python") != runtime.Version() || !strings.HasSuffix(raw, "}\n") {
				t.Errorf("%s: python %v", name, got.Get("python"))
			}
			frames := pyjson.List(got.Get("traceback"))
			if len(frames) == 0 {
				t.Fatalf("%s: no frames: %s", name, raw)
			}
			last := pyjson.Dict(frames[len(frames)-1])
			if last.Get("function") != "faults.deeper" || last.Get("file") != "apps/station/internal/faults/faults_test.go" {
				t.Errorf("%s: innermost frame %s", name, pyjson.Dumps(last))
			}
			if id := pyjson.PyStr(got.Get("id")); id != pyjson.PyStr(got.Get("fingerprint"))[:12] {
				t.Errorf("%s: id %s", name, id)
			}
			for _, dir := range []string{filepath.Join(goProject, ".factory", "local"), filepath.Join(goProject, ".factory", "local", "faults")} {
				info, _ := os.Stat(dir)
				wantInfo, _ := os.Stat(strings.Replace(dir, goProject, pyProject, 1))
				if info.Mode() != wantInfo.Mode() {
					t.Errorf("%s: %s mode %v, want %v", name, dir, info.Mode(), wantInfo.Mode())
				}
			}
			ignore, _ := os.ReadFile(filepath.Join(goProject, ".factory", "local", "faults", ".gitignore"))
			if string(ignore) != "*\n" {
				t.Errorf("%s: .gitignore %q", name, ignore)
			}
		}
	}
}

func TestSameFaultCountsAndPrunes(t *testing.T) {
	script, project := layout(t, false)
	t.Chdir(project)
	argv := []string{"start", "T-1"}
	crash(t, script, argv, boom{})
	first, before := onlyRecord(t, project)
	crash(t, script, argv, boom{})
	_, after := onlyRecord(t, project)
	if after.Get("count") != int64(2) || after.Get("first_seen") != before.Get("first_seen") || first == "" {
		t.Errorf("count %v", pyjson.Dumps(after))
	}
	info, _ := os.Stat(filepath.Join(project, ".factory", "local", "faults", pyjson.PyStr(after.Get("id"))+".json"))
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	// 55 other records, some reported: the oldest reported go first, then the least recently seen, never the one just written
	dir := filepath.Join(project, ".factory", "local", "faults")
	for i := 0; i < 55; i++ {
		id := fmt.Sprintf("%012x", i)
		var reported any
		if i%10 == 0 {
			reported = pyjson.M("at", "x")
		}
		write(t, filepath.Join(dir, id+".json"), pyjson.Pretty(pyjson.M("id", id, "fingerprint", strings.Repeat("0", 52)+id, "last_seen", fmt.Sprintf("2026-01-%02dT00:00:00Z", 28-i%28), "reported", reported)))
	}
	crash(t, script, argv, "a string")
	entries, _ := os.ReadDir(dir)
	count := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			count++
		}
	}
	if count != MaxRecords {
		t.Errorf("%d records kept", count)
	}
}

func py(t *testing.T, code string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	cmd := exec.Command("python3", append([]string{"-I", "-c", "import sys, json\nsys.dont_write_bytecode = True\n" + code}, args...)...)
	var errOut strings.Builder
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v\n%s", err, errOut.String())
	}
	return string(out)
}

// Pruning, compared with faults.prune on the same folder.
func TestPruneIsPythons(t *testing.T) {
	goDir, pyDir := t.TempDir(), t.TempDir()
	for _, dir := range []string{goDir, pyDir} {
		for i := 0; i < 58; i++ {
			id := fmt.Sprintf("%012x", i)
			var reported any
			if i%7 == 0 {
				reported = pyjson.M("at", "x")
			}
			var last any = fmt.Sprintf("2026-01-%02dT00:00:00Z", 1+i%5)
			if i%11 == 0 {
				last = nil
			}
			write(t, filepath.Join(dir, id+".json"), pyjson.Pretty(pyjson.M("id", id, "fingerprint", strings.Repeat("0", 52)+id, "last_seen", last, "reported", reported)))
		}
		write(t, filepath.Join(dir, "zzzzzzzzzzzz.json"), "{}")
		write(t, filepath.Join(dir, "000000000099.json"), "not json")
	}
	prune(goDir, filepath.Join(goDir, "000000000000.json"))
	py(t, `import runpy
runpy.run_path(sys.argv[1])["prune"](sys.argv[2], sys.argv[2] + "/000000000000.json")
`, realFaults(t), pyDir)
	list := func(dir string) string {
		entries, _ := os.ReadDir(dir)
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return strings.Join(names, " ")
	}
	if g, w := list(goDir), list(pyDir); g != w {
		t.Errorf("\n got %s\nwant %s", g, w)
	}
}

func TestRealpathAndProjectRootArePythons(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	os.MkdirAll(filepath.Join(base, "real", ".factory", "worktrees", "T-1", "repo"), 0o755)
	os.Symlink(filepath.Join(base, "real"), filepath.Join(base, "link"))
	os.Symlink("real/.factory", filepath.Join(base, "rel"))
	os.Symlink("loop2", filepath.Join(base, "loop1"))
	os.Symlink("loop1", filepath.Join(base, "loop2"))
	paths := []string{base + "/link/.factory/../x", base + "/rel/worktrees", base + "/missing/../link", base + "/loop1/a", base + "//link/./", "/", base + "/link/.factory/worktrees/T-1/repo/../.."}
	in, _ := json.Marshal(paths)
	want := py(t, `import os
for p in json.loads(sys.argv[1]): print(os.path.realpath(p))
`, string(in))
	var got strings.Builder
	for _, p := range paths {
		got.WriteString(realpath(p) + "\n")
	}
	if got.String() != want {
		t.Errorf("realpath:\n got %s\nwant %s", got.String(), want)
	}
	cases := [][]any{
		{[]string{"x", "--project", base + "/link"}, "/"},
		{[]string{"x", "--project=link"}, base},
		{[]string{"x", "--project", ""}, base + "/link/.factory/worktrees/T-1/repo"},
		{[]string{"x"}, base + "/link/.factory/worktrees/T-1/repo"},
		{[]string{"x"}, base + "/real/.factory"},
		{[]string{"x", "--project"}, base},
	}
	in, _ = json.Marshal(cases)
	want = py(t, `import runpy
f = runpy.run_path(sys.argv[2])
for argv, cwd in json.loads(sys.argv[1]): print(json.dumps(f["project_root"](argv, cwd)))
`, string(in), realFaults(t))
	got.Reset()
	for _, c := range cases {
		root := projectRoot(c[0].([]string), c[1].(string))
		var v any
		if root != "" {
			v = root
		}
		b, _ := json.Marshal(v)
		got.WriteString(string(b) + "\n")
	}
	if got.String() != want {
		t.Errorf("project_root:\n got %s\nwant %s", got.String(), want)
	}
}

func TestNoFaultsFileStillExitsOne(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "skills", "build", "scripts", "build.py")
	write(t, script, "")
	os.MkdirAll(filepath.Join(dir, ".factory"), 0o755)
	t.Chdir(dir)
	out, code := crash(t, script, nil, fmt.Errorf("x"))
	if code != 1 || !strings.HasPrefix(out, "panic: x") {
		t.Errorf("exit %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".factory", "local")); err == nil {
		t.Errorf("recorded without faults.py")
	}
	// no panic: nothing happens
	func() { defer Install(script)() }()
}
