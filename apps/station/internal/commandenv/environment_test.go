package commandenv

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// Each scenario is built twice, in two folders alike in all but their names: the real command_env.py runs in one,
// Environment in the other, and every answer, notice, link, folder and the numbers file must come out the same once
// the two folders' names are swapped.

type scenario struct {
	name  string
	build func(t *testing.T, root string) request
}

type request struct {
	Project string     `json:"project"`
	Work    string     `json:"work"`
	Calls   [][]string `json:"calls"`
	Base    Env        `json:"base"`
}

func write(t *testing.T, path, text string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(text), 0o644))
}

func mkdir(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	must(t, os.MkdirAll(path, 0o755))
	must(t, os.Chmod(path, mode))
}

func caches(root string) string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(root, "home", "Library", "Caches")
	}
	return filepath.Join(root, "home", ".cache")
}

func realRoot(root string) string { return realpath(root) }

var scenarios = []scenario{
	{"every tool, caches that cannot be written", func(t *testing.T, root string) request {
		home, project := filepath.Join(root, "home"), filepath.Join(root, "project")
		write(t, filepath.Join(project, "package.json"), `{"devDependencies": {"@playwright/test": "1"}, "dependencies": []}`)
		write(t, filepath.Join(project, "requirements.txt"), "x\n")
		write(t, filepath.Join(project, "uv.lock"), "")
		write(t, filepath.Join(project, "Cargo.toml"), "")
		write(t, filepath.Join(project, "build.gradle"), "")
		write(t, filepath.Join(project, "web", "pom.xml"), "")
		write(t, filepath.Join(project, "sub", "svc", "go.mod"), "module x\n")
		write(t, filepath.Join(project, "deep", "a", "b", "Gemfile"), "")
		write(t, filepath.Join(project, "node_modules", "x", "composer.json"), "")
		write(t, filepath.Join(project, ".hidden", "poetry.lock"), "")
		write(t, filepath.Join(project, "App.csproj"), "")
		write(t, filepath.Join(project, ".npmrc"), "; cache = /nope\n  cache = \"~/npmcache\"  \n")
		write(t, filepath.Join(project, ".factory", "config.json"), `{"commands": {"env": {"UV_CACHE_DIR": "rel/uv", "X_PATH": "{project}/a:{cache}/b",
			"1BAD": "x", "N": 5, "CARGO_HOME": "./cargo-rel/", "TRAIL\n": "y", "PNPM_HOME": "~/p", "GOCACHE": "/abs/gocache"}}}`)
		write(t, filepath.Join(root, "goenv"), "GOMODCACHE="+filepath.Join(root, "ro", "gomod")+"\n")
		mkdir(t, filepath.Join(root, "ro"), 0o555)
		write(t, filepath.Join(home, ".gradle", "gradle.properties"), "org.gradle.daemon=false\n")
		mkdir(t, filepath.Join(home, ".gradle", "init.d"), 0o755)
		write(t, filepath.Join(home, ".gradle", "init.gradle.kts"), "")
		mkdir(t, filepath.Join(home, ".gradle", "caches"), 0o555)
		// From an earlier run: a link whose file is gone (taken away), and a file of the person's own (left as it is).
		write(t, filepath.Join(project, ".factory", "cache", "gradle", "init.gradle.kts"), "mine")
		must(t, os.Symlink(filepath.Join(home, ".gradle", "init.gradle"), filepath.Join(project, ".factory", "cache", "gradle", "init.gradle")))
		write(t, filepath.Join(home, ".m2", "settings.xml"), "<settings>\n<localRepository>\n  ${user.home}/m2repo </localRepository></settings>")
		mkdir(t, filepath.Join(home, "m2repo"), 0o555)
		mkdir(t, filepath.Join(home, "npmcache"), 0o555)
		mkdir(t, filepath.Join(caches(root), "mach"), 0o755)
		mkdir(t, caches(root), 0o555)
		mkdir(t, filepath.Join(home, ".nuget"), 0o555)
		return request{Project: project, Work: project,
			Calls: [][]string{{"make", "test"}, {"FOO=1", "PIP_CACHE_DIR=x", "make", "BAR=2"}, {"A=b"}, {}, {"1A=b", "x"}, {"=x"}},
			Base: Env{"HOME": home, "PATH": "/usr/bin:/bin", "GOENV": filepath.Join(root, "goenv"), "LANG": "C", "MAVEN_OPTS": "-Xmx1g", "EMPTY": "",
				"NUGET_PACKAGES": ""}}
	}},
	{"a ticket's checkout, numbers kept before", func(t *testing.T, root string) request {
		home, project, work := filepath.Join(root, "home"), filepath.Join(root, "project"), filepath.Join(root, "cells", "T1", "work")
		write(t, filepath.Join(project, "yarn.lock"), "")
		write(t, filepath.Join(project, "web", ".yarnrc.yml"), "")
		write(t, filepath.Join(work, "Gemfile"), "")
		write(t, filepath.Join(work, "composer.json"), "")
		write(t, filepath.Join(work, "pom.xml"), "")
		write(t, filepath.Join(work, "package.json"), `{"dependencies": {"cypress": "13"}}`)
		mkdir(t, filepath.Join(home, ".bundle"), 0o555)
		mkdir(t, filepath.Join(home, ".yarn"), 0o555)
		mkdir(t, filepath.Join(caches(root), "Cypress"), 0o555)
		mkdir(t, filepath.Join(root, "other"), 0o755)
		real := realRoot(root)
		numbers := map[string]any{"checkouts": map[string]any{
			"/nonexistent/x":                        map[string]any{"number": 1},
			filepath.Join(real, "project"):          map[string]any{"number": 2, "since": "x"},
			filepath.Join(real, "other"):            map[string]any{"number": true, "extra": []any{1, 2.5, "é"}},
			filepath.Join(real, "other", "gone"):    map[string]any{"number": 4},
			filepath.Join(real, "cells", "T1", "x"): "not a dict",
			filepath.Join(real, "cells", "T1", "y"): map[string]any{"number": 1.0},
		}, "other": 1}
		data, _ := json.Marshal(numbers)
		write(t, filepath.Join(caches(root), "mach", NumbersFile), string(data))
		return request{Project: project, Work: work, Calls: [][]string{{"bundle", "exec", "rspec"}, {"PYTHONDONTWRITEBYTECODE=", "make"}},
			Base: Env{"HOME": home, "COMPOSER_HOME": filepath.Join(home, "composer"), "MAVEN_OPTS": "-Dmaven.repo.local=/x"}}
	}},
	{"nothing to move, a setting that is not a map", func(t *testing.T, root string) request {
		home, project := filepath.Join(root, "home"), filepath.Join(root, "project")
		write(t, filepath.Join(project, "package.json"), `not json`)
		write(t, filepath.Join(project, "go.mod"), "")
		write(t, filepath.Join(project, ".factory", "config.json"), `{"commands": {"env": ["X"]}}`)
		return request{Project: project + "/", Calls: [][]string{{"go", "test", "./..."}},
			Base: Env{"HOME": home + "/", "GOENV": "off", "GOPATH": filepath.Join(root, "gp") + ":/elsewhere"}}
	}},
}

// state is every path under root, with its kind, a link's target and a file's text (the numbers file's times taken out).
func state(t *testing.T, root string) map[string]string {
	out := map[string]string{}
	since := regexp.MustCompile(`"since": "\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\+00:00"`)
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, _ := os.Readlink(path)
			out[rel] = "link " + strings.ReplaceAll(target, root, "ROOT")
		case d.IsDir():
			info, _ := d.Info()
			out[rel] = "dir " + info.Mode().Perm().String()
		default:
			data, _ := os.ReadFile(path)
			text := strings.ReplaceAll(strings.ReplaceAll(string(data), realRoot(root), "ROOT"), root, "ROOT")
			out[rel] = "file " + since.ReplaceAllString(text, `"since": "NOW"`)
		}
		return nil
	})
	return out
}

func unlock(root string) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(path, 0o755)
		}
		return nil
	})
}

const environmentCode = `
import command_env as ce
from pathlib import Path
req = json.load(sys.stdin)
calls = []
for argv in req["calls"]:
    env, rest = ce.environment(Path(req["project"]), Path(req["work"]) if req["work"] else None, argv, req["base"])
    calls.append({"env": env, "argv": rest})
json.dump({"calls": calls, "notices": ce.notices(Path(req["project"])), "setting": ce.read_setting(Path(req["project"]))}, sys.stdout, ensure_ascii=False)
`

type answer struct {
	Calls []struct {
		Env  Env      `json:"env"`
		Argv []string `json:"argv"`
	} `json:"calls"`
	Notices []string `json:"notices"`
	Setting []any    `json:"setting"`
}

func TestEnvironmentAsPython(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root every folder can be written")
	}
	tmpA, tmpB := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmpB) // where the numbers go if the cache folder refuses them; never the person's own
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			parent := t.TempDir()
			rootA, rootB := filepath.Join(parent, "a"), filepath.Join(parent, "b")
			t.Cleanup(func() { unlock(rootA); unlock(rootB) })
			reqA, reqB := sc.build(t, rootA), sc.build(t, rootB)

			var py answer
			pythonEnv(t, []string{"TMPDIR=" + tmpA}, environmentCode, reqA, &py)
			swap := func(s string) string {
				return strings.ReplaceAll(strings.ReplaceAll(s, realRoot(rootA), realRoot(rootB)), rootA, rootB)
			}

			Reset()
			for i, argv := range reqB.Calls {
				env, rest := Environment(reqB.Project, reqB.Work, argv, reqB.Base)
				want := Env{}
				for k, v := range py.Calls[i].Env {
					want[swap(k)] = swap(v)
				}
				if !reflect.DeepEqual(env, want) {
					for k := range union(env, want) {
						if env[k] != want[k] {
							t.Errorf("call %d %v: %s = %q, Python %q", i, argv, k, env[k], want[k])
						}
					}
				}
				if rest == nil {
					rest = []string{}
				}
				if py.Calls[i].Argv == nil {
					py.Calls[i].Argv = []string{}
				}
				if !reflect.DeepEqual(rest, py.Calls[i].Argv) {
					t.Errorf("call %d: argv %q, Python %q", i, rest, py.Calls[i].Argv)
				}
			}
			notices := Notices(reqB.Project)
			if notices == nil {
				notices = []string{}
			}
			var wantNotices []string
			for _, n := range py.Notices {
				wantNotices = append(wantNotices, swap(n))
			}
			if wantNotices == nil {
				wantNotices = []string{}
			}
			if !reflect.DeepEqual(notices, wantNotices) {
				t.Errorf("notices:\n got %q\nwant %q", notices, wantNotices)
			}
			given, problems := ReadSetting(reqB.Project)
			pairs := map[string]any{}
			for _, p := range given {
				pairs[p.Name] = p.Value
			}
			wantProblems := []any{}
			if len(py.Setting) == 2 {
				wantProblems = py.Setting[1].([]any)
			}
			gotProblems := []any{}
			for _, p := range problems {
				gotProblems = append(gotProblems, p)
			}
			if !reflect.DeepEqual(pairs, py.Setting[0]) || !reflect.DeepEqual(gotProblems, wantProblems) {
				t.Errorf("setting: %v %v, Python %v", pairs, gotProblems, py.Setting)
			}
			a, b := state(t, rootA), state(t, rootB)
			if !reflect.DeepEqual(a, b) {
				var keys []string
				for k := range union2(a, b) {
					if a[k] != b[k] {
						keys = append(keys, k)
					}
				}
				sort.Strings(keys)
				for _, k := range keys {
					t.Errorf("%s: Go %q, Python %q", k, b[k], a[k])
				}
			}
			if len(Moved(reqB.Project)) == 0 && sc.name != "nothing to move, a setting that is not a map" {
				t.Error("the scenario moved nothing: it tests less than it says")
			}
		})
	}
}

func union(a, b Env) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

func union2(a, b map[string]string) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// With no base, both read the process's own environment.
func TestEnvironmentFromOSAsPython(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	mkdir(t, filepath.Join(caches(root), "mach"), 0o755)
	t.Setenv("HOME", home)
	t.Setenv("MACH_TEST_VALUE", "a=b")
	project := filepath.Join(root, "project")
	write(t, filepath.Join(project, "README"), "")
	var py answer
	python(t, environmentCode, request{Project: project, Calls: [][]string{{"true"}}}, &py)
	Reset()
	env, _ := Environment(project, "", []string{"true"}, nil)
	if !reflect.DeepEqual(env, py.Calls[0].Env) {
		for k := range union(env, py.Calls[0].Env) {
			if env[k] != py.Calls[0].Env[k] {
				t.Errorf("%s = %q, Python %q", k, env[k], py.Calls[0].Env[k])
			}
		}
	}
	if CheckoutNumber(project, nil) != 1 || PortBase(1) != 20010 {
		t.Error("checkout number")
	}
}
