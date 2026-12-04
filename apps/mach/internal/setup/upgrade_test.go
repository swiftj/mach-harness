package setup

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// python0381 is the Python a 0.38.1 install of testdata/v0381 held: its installer at .factory/bin/mach and three of
// its station scripts.
var python0381 = []string{MachDest, ".claude/skills/mach-idea/scripts/idea.py", ".claude/skills/mach/scripts/commands.py",
	".claude/skills/mach/scripts/timing.py"}

// fixture0381 lays the 0.38.1 project of testdata/v0381 into the world's project, with the folder names put back.
func fixture0381(t testing.TB, w *world) {
	t.Helper()
	from := filepath.Join("testdata", "v0381", "project")
	rename := strings.NewReplacer("dot-claude", ".claude", "dot-factory/program", ".factory/bin", "dot-factory", ".factory")
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		dest := w.p.Path(rename.Replace(filepath.ToSlash(rel)))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if strings.HasSuffix(dest, "/.factory/bin/mach") {
			mode = 0o755
		}
		return os.WriteFile(dest, data, mode)
	})
	if err != nil {
		t.Fatal(err)
	}
	// 0.38.1's Python files are made here by name rather than kept in the repository, and the install record is given
	// their SHA-256, as 0.38.1 recorded each file it wrote.
	var manifest map[string]any
	if err := json.Unmarshal([]byte(w.p.Read(ManifestPath)), &manifest); err != nil {
		t.Fatal(err)
	}
	files := manifest["files"].(map[string]any)
	for _, name := range python0381 {
		w.p.Write(name, "#!/usr/bin/env python3\n# MACH 0.38.1's "+filepath.Base(name)+", as its installer wrote it.\n")
		sum, ok := fileSHA(w.p.Dir, name)
		if !ok {
			t.Fatalf("%s was not written", name)
		}
		files[name] = sum
	}
	os.Chmod(w.p.Path(MachDest), 0o755)
	data, err := json.Marshal(manifest, jsontext.WithIndent("  "))
	if err != nil {
		t.Fatal(err)
	}
	w.p.Write(ManifestPath, string(data)+"\n")
	exclude, err := os.ReadFile(filepath.Join("testdata", "v0381", "git-info-exclude"))
	if err != nil {
		t.Fatal(err)
	}
	w.p.Write(".git/info/exclude", string(exclude))
	for _, d := range DataDirs {
		os.MkdirAll(w.p.Path(d), 0o755)
	}
}

func TestA0381ProjectLosesItsPythonAndKeepsEveryRecord(t *testing.T) {
	w := newWorld(t, "0.50.0")
	fixture0381(t, w)
	p := w.p
	if !isPythonScript(p.Path(MachDest)) {
		t.Fatal("the fixture's .factory/bin/mach is 0.38.1's Python installer")
	}
	// The project's records, and what a person changed.
	records := map[string]string{
		".factory/worktrees/14/cell.json":                                `{"ticket_id": "14", "stage": "building"}`,
		".factory/worktrees/14/repo/src/app.py":                          "print('the project is Python too')\n",
		".factory/intake/ledger.json":                                    `{"accepted": ["14"]}`,
		".factory/local/factory.json":                                    `{"enabled": true}`,
		".factory/tickets/LOCAL-1.md":                                    "# A ticket\n",
		".factory/studio/briefs/b1.json":                                 `{}`,
		"specs/slices/search.md":                                         "# Search\n",
		".claude/skills/mach/scripts/__pycache__/timing.cpython-312.pyc": "compiled",
	}
	for name, text := range records {
		p.Write(name, text)
	}
	p.Write(".claude/skills/mach/scripts/timing.py", "# changed by a person\n")
	configBefore := p.Read(configDest)
	excludeBefore := p.Read(".git/info/exclude")

	a := w.install()

	// Every Python file 0.38.1 installed is gone, and no skill has a scripts folder.
	for _, gone := range []string{".claude/skills/mach-idea/scripts", ".claude/skills/mach/scripts"} {
		if p.Exists(gone) {
			t.Errorf("%s is still there", gone)
		}
	}
	if isPythonScript(p.Path(MachDest)) || p.Read(MachDest) != machScript("0.50.0") {
		t.Fatal(".factory/bin/mach is not the new program")
	}
	// The one a person changed is saved first, and said.
	if a.Backup == "" || p.Read(a.Backup+"/.claude/skills/mach/scripts/timing.py") != "# changed by a person\n" {
		t.Fatalf("the changed script was not saved: %+v", a)
	}
	contains(t, changesOf(a), "remove .claude/skills/mach/scripts/timing.py no longer part of MACH; your version saved to")
	contains(t, changesOf(a), "remove .claude/skills/mach-idea/scripts/idea.py no longer part of MACH")
	contains(t, changesOf(a), "update .factory/bin/mach")
	if a.PythonGone < 4 {
		t.Fatalf("python removed: %d", a.PythonGone)
	}
	contains(t, a.Words(), "MACH is one program now")
	// Records are left alone, byte for byte.
	for name, text := range records {
		if strings.Contains(name, "__pycache__") {
			continue
		}
		if p.Read(name) != text {
			t.Errorf("%s changed", name)
		}
	}
	// The person's settings keep every value; what was missing is added at its default.
	var before, after map[string]any
	if json.Unmarshal([]byte(configBefore), &before) != nil || json.Unmarshal([]byte(p.Read(configDest)), &after) != nil {
		t.Fatal("the settings are not JSON")
	}
	var keeps func(path string, was, now any)
	keeps = func(path string, was, now any) {
		if obj, ok := was.(map[string]any); ok {
			for k, v := range obj {
				nowObj, _ := now.(map[string]any)
				keeps(path+"."+k, v, nowObj[k])
			}
			return
		}
		if !reflect.DeepEqual(was, now) {
			t.Errorf("a setting changed: %s was %v, is %v", path, was, now)
		}
	}
	keeps("", before, after)
	if _, added := after["risk"]; !added {
		t.Error("a setting the 0.38.1 project lacked was not added")
	}
	// The record is 0.50.0's: no Python in it, every file it lists matches.
	m := w.manifest()
	if m.Version != "0.50.0" || m.InstalledAt != "2026-12-04T17:02:24+00:00" {
		t.Fatalf("%+v", m)
	}
	for dest, sum := range m.Files {
		if isPython(dest) {
			t.Errorf("%s is still recorded", dest)
		}
		// The settings file is the person's: the missing settings are added after the record is written, as 0.38.1 did.
		if got, _ := fileSHA(p.Dir, dest); got != sum && dest != configDest {
			t.Errorf("%s does not match its record", dest)
		}
	}
	// MACH's sections are brought to this version, once each.
	exclude := p.Read(".git/info/exclude")
	if strings.Count(exclude, "mach:begin") != 1 || !strings.HasPrefix(exclude, excludeBefore[:strings.Index(excludeBefore, "# mach:begin")]) {
		t.Fatalf("exclude:\n%s", exclude)
	}
	if strings.Count(p.Read("CLAUDE.local.md"), "mach:begin") != 1 {
		t.Fatal("CLAUDE.local.md")
	}
	// Git sees the project's own spec and nothing of MACH's.
	if got := p.Git("status", "--porcelain", "--untracked-files=all"); got != "?? specs/slices/search.md" {
		t.Fatalf("Git sees: %s", got)
	}
	// Run again, nothing more changes.
	if again := w.install(); len(again.Changes) != 0 || again.PythonGone != 0 {
		t.Fatalf("%s", changesOf(again))
	}
}

func TestA0381ProjectUninstalledByTheNewProgram(t *testing.T) {
	w := newWorld(t, "0.50.0")
	fixture0381(t, w)
	w.p.Write(".claude/skills/mach/scripts/__pycache__/timing.cpython-312.pyc", "compiled")
	var a Uninstall
	w.mach("uninstall").OK().Into(&a)
	if w.p.Exists(".claude") || w.p.Exists(".factory/bin") || w.p.Exists(ManifestPath) {
		t.Fatal("0.38.1's files were left")
	}
	if strings.Contains(w.p.Read(".git/info/exclude"), "mach:begin") {
		t.Fatal("MACH's lines were left in the exclude file")
	}
}

// a release of a newer mach: its stand-in program, published in a local folder with SHA256SUMS.
func newerRelease(t testing.TB, version string) string {
	return releaseFolder(t, map[string][]byte{"mach-darwin-arm64": []byte(machScript(version))}, nil)
}

func TestUpgradeChecksTheNewProgramBeforeItReplacesTheOne(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.install()
	log := filepath.Join(t.TempDir(), "log")
	w.p.Env["MACH_TEST_LOG"] = log
	w.p.Env["MACH_RELEASE_URL"] = newerRelease(t, "0.51.0")
	var a Upgrade
	w.mach("upgrade", "--release", "0.51.0").OK().Into(&a)
	if !a.Upgraded || a.From != "0.50.0" || a.To != "0.51.0" {
		t.Fatalf("%+v", a)
	}
	if w.p.Read(MachDest) != machScript("0.51.0") || w.p.Read(PreviousDest) != machScript("0.50.0") || w.p.Exists(newDest) {
		t.Fatal("the programs are not where they belong")
	}
	said, _ := os.ReadFile(log)
	contains(t, string(said), "install 0.51.0 MACH_RELEASE_URL (a mirror or local folder) | checked against the release's checksum")
	contains(t, a.Words(), "kept as .factory/bin/mach.previous")

	// Already there: nothing is fetched.
	w.mach("upgrade", "--release", "0.51.0").OK().Into(&a)
	if a.Upgraded {
		t.Fatal("upgraded again")
	}

	// Back: the one before is put back and installs its own files.
	w.mach("upgrade", "--back").OK().Into(&a)
	if !a.Back || a.To != "0.50.0" || w.p.Read(MachDest) != machScript("0.50.0") || w.p.Exists(PreviousDest) {
		t.Fatalf("%+v", a)
	}
	said, _ = os.ReadFile(log)
	contains(t, string(said), "install 0.50.0 the program kept as .factory/bin/mach.previous")
	w.mach("upgrade", "--back").Refused("no-previous")
}

func TestUpgradeChangesNothingWhenTheDownloadIsNotTheRelease(t *testing.T) {
	cases := []struct {
		name, code string
		url        func(t *testing.T) string
	}{
		{"a wrong checksum", "download-failed", func(t *testing.T) string {
			return releaseFolder(t, map[string][]byte{"mach-darwin-arm64": []byte(machScript("0.51.0"))},
				map[string]string{"mach-darwin-arm64": strings.Repeat("0", 64)})
		}},
		{"no such release", "download-failed", func(t *testing.T) string { return "file://" + filepath.ToSlash(t.TempDir()) }},
		{"a program that answers as another release", "wrong-program", func(t *testing.T) string { return newerRelease(t, "0.49.0") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, "0.50.0")
			w.install()
			before := snapshot(t, w.p.Dir)
			w.p.Env["MACH_RELEASE_URL"] = c.url(t)
			w.mach("upgrade", "--release", "0.51.0").Refused(c.code)
			if got := changed(before, snapshot(t, w.p.Dir)); len(got) > 0 {
				t.Fatalf("changed: %v", got)
			}
		})
	}
}

func TestUpgradeElsewhereSaysHowToBuildMACH(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.install()
	w.n.GOOS, w.n.GOARCH = "linux", "amd64"
	msg, next := w.mach("upgrade").Refused("no-build")
	contains(t, msg, "linux amd64")
	contains(t, next, "make mach-linux")
	w.n.GOOS = "windows"
	_, next = w.mach("upgrade").Refused("no-build")
	contains(t, next, "make mach-windows")
}

func TestUpgradeFindsTheNewestRelease(t *testing.T) {
	w := serialWorld(t, "0.50.0")
	g := w.github()
	g.latest = "0.51.0"
	g.publish(t, "0.51.0", map[string][]byte{"mach-darwin-arm64": []byte(machScript("0.51.0"))})
	w.p.Program("gh", "exit 4") // installed, not signed in: the same as no GitHub CLI
	w.install()
	var a Upgrade
	w.mach("upgrade").OK().Into(&a)
	if a.To != "0.51.0" || !strings.Contains(a.Checked, "its build provenance was not verified (GitHub CLI not available)") {
		t.Fatalf("%+v", a)
	}
	// No newest release can be found: said, nothing changed.
	g.latest = ""
	w.mach("upgrade").Refused("no-release")
}

func TestTheAppsAreFetchedCheckedAndRecorded(t *testing.T) {
	studio, floor := []byte("studio for darwin-arm64"), []byte("floor for darwin-arm64")
	t.Run("from a release folder", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.p.Env["MACH_STUDIO"], w.p.Env["MACH_FLOOR"] = "", ""
		w.p.Env["MACH_STUDIO_URL"] = releaseFolder(t, map[string][]byte{"mach-studio-darwin-arm64": studio, "mach-observer-darwin-arm64": floor,
			"mach-studio-linux-amd64": []byte("other")}, nil)
		a := w.install()
		if w.p.Read(StudioDest) != string(studio) || w.p.Read(FloorDest) != string(floor) {
			t.Fatal("the apps were not put in place")
		}
		m := w.manifest()
		rec := m.Programs[FloorDest]
		if rec.Asset != "mach-observer-darwin-arm64" || rec.Source != "MACH_STUDIO_URL (a mirror or local folder)" || m.Files[StudioDest] != sha(studio) {
			t.Fatalf("%+v", m.Programs)
		}
		contains(t, joined(a.Programs), "checked against the release's checksum; its build provenance was not verified (MACH_STUDIO_URL points at a local or mirrored release")
		// Uninstall takes them.
		w.mach("uninstall").OK()
		if w.p.Exists(StudioDest) || w.p.Exists(FloorDest) {
			t.Fatal("left")
		}
	})
	t.Run("a wrong checksum installs the rest, and an update keeps the copy there", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.p.Env["MACH_STUDIO"], w.p.Env["MACH_FLOOR"] = "", ""
		w.p.Env["MACH_STUDIO_URL"] = releaseFolder(t, map[string][]byte{"mach-studio-darwin-arm64": studio},
			map[string]string{"mach-observer-darwin-arm64": strings.Repeat("0", 64)})
		os.WriteFile(filepath.Join(strings.TrimPrefix(w.p.Env["MACH_STUDIO_URL"], "file://"), "mach-observer-darwin-arm64"), floor, 0o644)
		a := w.install()
		if w.p.Exists(FloorDest) || !w.p.Exists(".claude/skills/mach/SKILL.md") {
			t.Fatal("wrong")
		}
		contains(t, joined(a.Programs), "The Factory Floor was not installed: mach-observer-darwin-arm64 does not match the release's published checksum")
		w.p.Write(FloorDest, "an earlier floor")
		a = w.install()
		contains(t, joined(a.Programs), "The copy already installed was kept.")
		if w.p.Read(FloorDest) != "an earlier floor" {
			t.Fatal("the copy there was not kept")
		}
	})
	t.Run("a release before the Factory Floor shipped is one note", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.p.Env["MACH_STUDIO"], w.p.Env["MACH_FLOOR"] = "", ""
		w.p.Env["MACH_STUDIO_URL"] = releaseFolder(t, map[string][]byte{"mach-studio-darwin-arm64": studio}, nil)
		a := w.install()
		contains(t, joined(a.Programs), "The Factory Floor was not installed: MACH 0.50.0's release does not include it; it is published from a later release.")
	})
	t.Run("no release at all is not a failure", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.p.Env["MACH_STUDIO"] = ""
		w.p.Env["MACH_STUDIO_URL"] = "file://" + filepath.ToSlash(t.TempDir())
		a := w.install()
		contains(t, joined(a.Programs), "release v0.50.0 was not found, or it has no checksum file (SHA256SUMS)")
	})
	t.Run("skipped, by flag or environment, and dry runs fetch nothing", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.p.Env["MACH_STUDIO"], w.p.Env["MACH_FLOOR"] = "", "skip"
		w.p.Env["MACH_STUDIO_URL"] = "file:///nowhere"
		var a Install
		w.mach("install", "--no-studio").OK().Into(&a)
		contains(t, joined(a.Programs), "The visual Product Studio app was not installed (skipped).")
		contains(t, joined(a.Programs), "The Factory Floor was not installed (skipped).")
		w.p.Env["MACH_FLOOR"] = ""
		w.mach("install", "--dry-run").OK().Into(&a)
		contains(t, joined(a.Programs), "Would download the visual Product Studio app (mach-studio-darwin-arm64) from file:///nowhere.")
	})
	t.Run("no build for this machine", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.n.GOOS, w.n.GOARCH = "windows", "amd64"
		w.p.Env["MACH_STUDIO"] = ""
		w.p.Env["MACH_STUDIO_URL"] = "file:///nowhere"
		a := w.install()
		contains(t, joined(a.Programs), "no build is published for windows amd64")
	})
	t.Run("a build in this checkout is used without downloading", func(t *testing.T) {
		w := newWorld(t, "dev")
		w.n.Checkout = t.TempDir()
		os.MkdirAll(filepath.Join(w.n.Checkout, "apps", "studio", "bin"), 0o755)
		os.WriteFile(filepath.Join(w.n.Checkout, "apps", "studio", "bin", "mach-studio"), []byte("built here"), 0o755)
		w.p.Env["MACH_STUDIO"], w.p.Env["MACH_FLOOR"] = "", ""
		a := w.install()
		if w.p.Read(StudioDest) != "built here" || w.manifest().Programs[StudioDest].Source != LocalBuild {
			t.Fatal("the local build was not used")
		}
		contains(t, joined(a.Programs), "The Factory Floor was not installed: this mach is a local build (dev)")
		contains(t, joined(a.Programs), "sh apps/observer/build.sh")
	})
}

// appScript is a stand-in app host that says its release.
func appScript(name, version string) []byte {
	return []byte("#!/bin/sh\necho '" + name + " " + version + "'\n")
}

func TestProgramsBringsTheAppsToTheInstalledRelease(t *testing.T) {
	t.Run("an older one is replaced after its checksum passes, and recorded", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.install()
		w.p.Write(StudioDest, string(appScript("mach-studio", "0.49.0")))
		os.Chmod(w.p.Path(StudioDest), 0o755)
		w.p.Write(FloorDest, string(appScript("mach-observer", "0.50.0")))
		os.Chmod(w.p.Path(FloorDest), 0o755)
		w.p.Env["MACH_STUDIO"] = ""
		w.p.Env["MACH_STUDIO_URL"] = releaseFolder(t, map[string][]byte{"mach-studio-darwin-arm64": appScript("mach-studio", "0.50.0")}, nil)
		var a Programs
		w.mach("programs").OK().Into(&a)
		if !a.Programs[0].Updated || a.Programs[0].Version != "0.50.0" || a.Programs[1].Updated {
			t.Fatalf("%+v", a)
		}
		if w.manifest().Programs[StudioDest].Version != "0.50.0" || w.manifest().Files[StudioDest] != sha(appScript("mach-studio", "0.50.0")) {
			t.Fatal("not recorded")
		}
		contains(t, a.Words(), "mach-observer 0.50.0 is already in place.")
	})
	t.Run("a failed checksum never replaces it", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.install()
		w.p.Write(StudioDest, string(appScript("mach-studio", "0.49.0")))
		os.Chmod(w.p.Path(StudioDest), 0o755)
		w.p.Env["MACH_STUDIO"] = ""
		w.p.Env["MACH_STUDIO_URL"] = releaseFolder(t, map[string][]byte{"mach-studio-darwin-arm64": appScript("mach-studio", "0.50.0")},
			map[string]string{"mach-studio-darwin-arm64": strings.Repeat("1", 64)})
		var a Programs
		w.mach("programs", "--only", "mach-studio").OK().Into(&a)
		if len(a.Programs) != 1 || a.Programs[0].Updated || !strings.Contains(a.Programs[0].Problem, "does not match the release's published checksum") {
			t.Fatalf("%+v", a)
		}
		if w.p.Read(StudioDest) != string(appScript("mach-studio", "0.49.0")) {
			t.Fatal("replaced")
		}
	})
	t.Run("a local build is never replaced", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.install()
		w.p.Write(StudioDest, string(appScript("mach-studio", "dev")))
		os.Chmod(w.p.Path(StudioDest), 0o755)
		var a Programs
		w.mach("programs", "--only", "mach-studio").OK().Into(&a)
		if a.Programs[0].Updated || a.Programs[0].Problem != "" {
			t.Fatalf("%+v", a)
		}
	})
	t.Run("a project without MACH is told what to do", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		os.Remove(w.p.Path(".factory"))
		w.mach("programs").Refused("not-installed")
		if r := w.mach("programs", "--only", "mach"); r.Code != 2 {
			t.Fatalf("mach is not one of the apps: %d", r.Code)
		}
	})
}

func TestTheNewestReleaseIsSaidOnlyWhenAskedAndOnlyWhenNewer(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.install()
	g := w.github()
	g.latest = "0.51.0"
	var a Programs
	w.mach("programs", "--release", "0.50.0").OK().Into(&a)
	if a.Newer != "" || slices.ContainsFunc(g.seen, func(s string) bool { return strings.Contains(s, "latest") }) {
		t.Fatalf("asked without --newer: %v", g.seen)
	}
	w.p.Env["MACH_STUDIO"], w.p.Env["MACH_FLOOR"] = "skip", "skip"
	w.mach("programs", "--newer").OK().Into(&a)
	if a.Newer != "0.51.0" {
		t.Fatalf("%+v", a)
	}
	contains(t, a.Words(), "MACH 0.51.0 is available; this project has 0.50.0.")
	g.latest, a = "0.49.0", Programs{}
	w.mach("programs", "--newer").OK().Into(&a)
	if a.Newer != "" {
		t.Fatal("an older release was offered")
	}
}

func TestTheAppsNeedIsSupplied(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.install()
	env := func(name string) string { return w.p.Env[name] }
	w.p.Env["MACH_STUDIO"] = ""
	w.p.Env["MACH_STUDIO_URL"] = releaseFolder(t, map[string][]byte{"mach-studio-darwin-arm64": appScript("mach-studio", "0.50.0")}, nil)
	bring := AppsPrograms(w.n, env, w.p.Environ())
	res, err := bring(t.Context(), w.p.Dir, "mach-studio", "0.50.0", false)
	if err != nil || !res.Updated || res.Problem != "" {
		t.Fatalf("%+v %v", res, err)
	}
	w.p.Env["MACH_STUDIO_URL"] = "file://" + filepath.ToSlash(t.TempDir())
	res, _ = bring(t.Context(), w.p.Dir, "mach-studio", "0.52.0", false)
	contains(t, res.Problem, "MACH could not fetch it: release v0.52.0 was not found")
}
