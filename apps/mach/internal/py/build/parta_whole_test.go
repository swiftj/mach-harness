package build

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The whole-command check: a ticket prepared by the Python station itself (build.py's own commands on a temporary project),
// then one command run by build.py on it and by Main on an identical copy at the same path; stdout, stderr, the exit code and
// every file must be the same.

// wholePrepare is the Python that makes the project: tests/test_fast_builds.py's FastBase fixture (the sample project, groomed,
// audited) with the build started, then the case's own code with `p` the fixture.
const wholePrepare = `import sys, os
from pathlib import Path
root = sys.argv[1]
sys.path.insert(0, os.path.join(sys.argv[2], "tests"))
os.environ.pop("MACH_STATION_NATIVE", None)
import test_fast_builds
from test_build import RED_TEST, IMPL, IMPL2, SCENARIO_TEST
class P(test_fast_builds.FastBase):
    def runTest(self):
        pass
p = P()
p.project = Path(root) / "project"
p.cellroot = p.project / ".factory/worktrees/LOCAL-001"
p.work = p.cellroot / "repo"
p.sample_project()
p.ready()
p.ok("start", "LOCAL-001")
`

// timingRe is what differs between two runs of the same tests: how long they took.
var timingRe = regexp.MustCompile(`"seconds": [0-9.]+|in [0-9.]+s\b|"at":"[0-9TZ:.-]+"`)

// snapshot is every file under dir (but Git's index files, which git status may rewrite with fresh stat data) and its bytes.
func aSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if info.IsDir() {
			return nil
		}
		if info.Name() == "index" && strings.Contains(rel, ".git") {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(path)
			files[rel] = "link: " + target
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func run(t *testing.T, dir string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

// WholeCommandParity prepares a project with the Python station (prepare is Python run after wholePrepare, with `p` the
// fixture), then runs argv (after --project) with build.py and with Main on identical copies at the same path, and fails the
// test where stdout, stderr, the exit code or any file differs (timings aside). It returns Python's stdout.
func WholeCommandParity(t *testing.T, prepare string, argv ...string) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := repoRoot(t)
	cmd := exec.Command("python3", "-B", "-c", wholePrepare+prepare, root, repo)
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("preparing: %v\n%s", err, out)
	}
	project := filepath.Join(root, "project")
	run(t, root, "tar", "-cf", "snap.tar", "project")
	full := append([]string{"--project", project}, argv...)

	py := exec.Command("python3", append([]string{"-B", filepath.Join(repo, "skills", "build", "scripts", "build.py")}, full...)...)
	py.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	var pyOut, pyErr bytes.Buffer
	py.Stdout, py.Stderr = &pyOut, &pyErr
	pyCode := 0
	if err := py.Run(); err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		pyCode = exit.ExitCode()
	}
	pyFiles := aSnapshot(t, project)

	if err := os.RemoveAll(project); err != nil {
		t.Fatal(err)
	}
	run(t, root, "tar", "-xf", "snap.tar")
	var goCode int
	goOut, goErr := capture(func() { goCode = Main(full) })
	goFiles := aSnapshot(t, project)

	norm := func(s string) string { return timingRe.ReplaceAllString(s, "<time>") }
	if goCode != pyCode || norm(goOut) != norm(pyOut.String()) || norm(goErr) != norm(pyErr.String()) {
		t.Errorf("%v:\n go:     %d\n%s\n%s\n python: %d\n%s\n%s", argv, goCode, goOut, goErr, pyCode, pyOut.String(), pyErr.String())
	}
	var names []string
	for name := range pyFiles {
		names = append(names, name)
	}
	for name := range goFiles {
		if _, ok := pyFiles[name]; !ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		a, inPy := pyFiles[name]
		b, inGo := goFiles[name]
		if !inPy || !inGo || norm(a) != norm(b) {
			t.Errorf("%v: %s differs (python has it: %v, go has it: %v)\n go:     %q\n python: %q", argv, name, inPy, inGo, clip(b), clip(a))
		}
	}
	return pyOut.String()
}

func clip(s string) string {
	if len(s) > 600 {
		return s[:600] + "..."
	}
	return s
}

func TestTryIsPythons(t *testing.T) {
	if testing.Short() {
		t.Skip("prepares real builds")
	}
	cases := []struct {
		name, prepare string
		argv          []string
		want          string
	}{
		{"a failing new test", `p.put(p.work, {"tests/test_invite.py": RED_TEST})`, []string{"try", "LOCAL-001", "T01"}, `"status": "FAILED"`},
		{"the ticket's tests after red", `p.put(p.work, {"tests/test_invite.py": RED_TEST})
p.ok("red", "LOCAL-001", "T01")
p.put(p.work, {"app/invite.py": IMPL})`, []string{"try", "LOCAL-001"}, `"status": "PASSED"`},
		{"no focused run trusted", `p.edit_state(lambda state: state["focused"]["python"].update({"trusted": False, "why": "not checked"}))
p.put(p.work, {"tests/test_invite.py": RED_TEST})`, []string{"try", "LOCAL-001", "T01"}, `"status": "NOT_RUN"`},
		{"nothing to run", ``, []string{"try", "LOCAL-001"}, `"no test file to run"`},
		{"an unknown task", ``, []string{"try", "LOCAL-001", "T09"}, ``},
		{"no lanes", ``, []string{"try", "LOCAL-001", "--lane", "A"}, ``},
		{"a test with é", `p.put(p.work, {"tests/test_invite.py": RED_TEST.replace("sent", "envoyé")})`, []string{"try", "LOCAL-001", "T01"}, `with_é`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := WholeCommandParity(t, c.prepare, c.argv...)
			if !strings.Contains(out, c.want) {
				t.Errorf("python's answer does not show %s:\n%s", c.want, out)
			}
		})
	}
}
