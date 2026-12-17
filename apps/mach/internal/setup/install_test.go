package setup

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/factory/doctor"
	"mach/internal/store"
)

func TestFillCarriesTheSkillFilesWithoutScripts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, placeholder), []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stale.md"), []byte("from an earlier fill"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Fill(repoRoot, dir); err != nil {
		t.Fatal(err)
	}
	fsys := os.DirFS(dir)
	if !Carries(fsys) {
		t.Fatal("a filled folder carries files")
	}
	for _, name := range []string{"skills/intent/SKILL.md", "skills/run/SKILL.md", "agents/builder.md", "templates/config.json",
		"templates/claude-block.md", "templates/gitignore-block", "workflows/belt.js", placeholder} {
		if _, err := fs.Stat(fsys, name); err != nil {
			t.Errorf("%s is not carried: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "stale.md")); err == nil {
		t.Error("a file of an earlier fill lingers")
	}
	_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if strings.Contains(p, "/scripts") || strings.HasSuffix(p, ".py") || strings.Contains(p, "__pycache__") {
			t.Errorf("%s is carried", p)
		}
		return nil
	})
	if err := Fill(t.TempDir(), dir); err == nil {
		t.Error("a folder that is not MACH's repository was filled from")
	}
}

func TestABuildThatCarriesNoFilesRefusesAndWritesNothing(t *testing.T) {
	w := newWorld(t, "0.50.0")
	empty := t.TempDir()
	os.WriteFile(filepath.Join(empty, placeholder), []byte("placeholder"), 0o644)
	w.n.Files = os.DirFS(empty)
	before := snapshot(t, w.p.Dir)
	_, next := w.mach("install").Refused("no-files")
	contains(t, next, "build.sh")
	if got := changed(before, snapshot(t, w.p.Dir)); len(got) > 0 {
		t.Fatalf("written: %v", got)
	}
}

func TestInstallIntoAnEmptyProject(t *testing.T) {
	w := newWorld(t, "0.50.0")
	a := w.install()
	if a.Version != "0.50.0" || len(a.Skipped) > 0 {
		t.Fatalf("%+v", a)
	}
	p := w.p
	for _, name := range []string{".claude/skills/mach/SKILL.md", ".claude/skills/mach/references/doctor.md", ".claude/skills/mach-intent/SKILL.md",
		".claude/skills/mach-intent/references/ears-syntax.md",
		".claude/skills/mach-studio/assets/intent-template.md", ".claude/agents/mach-builder.md", ".claude/workflows/mach-belt.js",
		".factory/bin/mach", ".factory/config.json", "REVIEW.md", "AGENTS.md", "CLAUDE.local.md"} {
		if !p.Exists(name) {
			t.Errorf("%s was not written", name)
		}
	}
	if p.Exists(".claude/skills/mach-init") {
		t.Error("the init skill, which a project install does not take, was installed")
	}
	_ = filepath.WalkDir(p.Path(".claude"), func(path string, d fs.DirEntry, err error) error {
		if d != nil && d.Name() == "scripts" {
			t.Errorf("%s: a skill has a scripts folder", path)
		}
		return nil
	})
	contains(t, p.Read(".claude/skills/mach-intent/SKILL.md"), "\nname: mach-intent\n")
	contains(t, p.Read(".claude/skills/mach/SKILL.md"), "\nname: mach\n")
	contains(t, p.Read(".claude/agents/mach-builder.md"), "name: mach-builder")
	belt := p.Read(".claude/workflows/mach-belt.js")
	contains(t, belt, "name: 'mach-belt'")
	lacks(t, belt, "/mach:")
	if p.Read(".factory/bin/mach") != machScript("0.50.0") {
		t.Error(".factory/bin/mach is not this program")
	}
	if info, _ := os.Stat(p.Path(".factory/bin/mach")); info.Mode().Perm()&0o100 == 0 {
		t.Error(".factory/bin/mach cannot be run")
	}
	for _, d := range DataDirs {
		if !isDir(p.Path(d)) {
			t.Errorf("%s was not made", d)
		}
	}
	m := w.manifest()
	if m.Version != "0.50.0" || !slices.Equal(m.Components, []string{"scaffold", "skills"}) || m.Settings != personal {
		t.Fatalf("%+v", m)
	}
	for dest, sum := range m.Files {
		if got, _ := fileSHA(p.Dir, dest); got != sum {
			t.Errorf("%s does not match its record", dest)
		}
		if strings.HasSuffix(dest, ".py") {
			t.Errorf("%s is Python", dest)
		}
	}
	if rec := m.Programs[MachDest]; rec.Version != "0.50.0" || rec.Source == "" || rec.Checked == "" {
		t.Errorf("mach's record: %+v", rec)
	}
	// Installed for this person alone: Git sees nothing, and no file Git tracks changed.
	if status := p.Git("status", "--porcelain", "--ignored=no"); status != "" {
		t.Fatalf("Git sees: %s", status)
	}
	contains(t, p.Read(".git/info/exclude"), "# mach:begin\n# MACH: everything it installs")
	contains(t, p.Read("CLAUDE.local.md"), "<!-- mach:begin -->")
	if got := p.Git("config", "--get", "extensions.worktreeConfig"); got != "true" {
		t.Errorf("extensions.worktreeConfig is %q", got)
	}
	contains(t, joined(a.Notes), "tickets  MACH's own tickets will be kept in .factory/tickets/ (this Git repository has no origin remote)")
	contains(t, joined(a.Notes), `workspace.isolation "auto"`)
	contains(t, a.Words(), "Installed MACH 0.50.0 in")
}

func TestTheRecordIsReadByTheDoctor(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.n.Checkout = t.TempDir()
	w.install()
	var m doctor.Manifest
	if err := store.Read(w.p.Path(doctor.ManifestPath), &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != "0.50.0" || m.Files[MachDest] == "" || m.Programs[MachDest].Source != LocalBuild {
		t.Fatalf("the doctor reads %+v", m)
	}
	// The record survives a read and a write by this package with nothing lost.
	got := w.manifest()
	got.Rest = store.Rest{"from_a_later_version": []byte(`"kept"`)}
	if err := writeManifest(w.p.Dir, got); err != nil {
		t.Fatal(err)
	}
	w.install()
	contains(t, w.p.Read(ManifestPath), `"from_a_later_version": "kept"`)
}

func TestASecondInstallChangesNothing(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.install()
	before := snapshot(t, w.p.Dir)
	a := w.install()
	if len(a.Changes) != 0 {
		t.Fatalf("changes: %s", changesOf(a))
	}
	if got := changed(before, snapshot(t, w.p.Dir)); !slices.Equal(got, []string{ManifestPath}) {
		t.Fatalf("changed: %v", got)
	}
	contains(t, a.Words(), "Everything is already up to date.")
}

func TestExistingProjectFilesAreNeverOverwritten(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.p.Write("REVIEW.md", "# Our own review rules\n")
	a := w.install()
	if w.p.Read("REVIEW.md") != "# Our own review rules\n" {
		t.Fatal("REVIEW.md was overwritten")
	}
	contains(t, changesOf(a), "keep REVIEW.md already exists; yours")
	if _, ok := w.manifest().Files["REVIEW.md"]; ok {
		t.Error("a file the project had is recorded as MACH's")
	}
	lacks(t, w.p.Read(".git/info/exclude"), "/REVIEW.md")
}

func TestADryRunChangesNothing(t *testing.T) {
	w := newWorld(t, "0.50.0")
	before := snapshot(t, w.p.Dir)
	var a Install
	w.mach("install", "--dry-run").OK().Into(&a)
	if !a.DryRun || len(a.Changes) == 0 {
		t.Fatalf("%+v", a)
	}
	if got := changed(before, snapshot(t, w.p.Dir)); len(got) > 0 {
		t.Fatalf("written: %v", got)
	}
	contains(t, a.Words(), "Would install MACH 0.50.0")
}

func TestAChangedFileOfMACHsOwnIsSavedAndReplaced(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.install()
	const skill = ".claude/skills/mach-intent/SKILL.md"
	original := w.p.Read(skill)
	w.p.Write(skill, "my own edit\n")
	w.p.Write(".claude/skills/mach-intent/notes.md", "a file MACH never wrote\n")
	before := snapshot(t, w.p.Dir)
	var dry Install
	w.mach("install", "--dry-run").OK().Into(&dry)
	if got := changed(before, snapshot(t, w.p.Dir)); len(got) > 0 {
		t.Fatalf("a dry run wrote %v", got)
	}
	contains(t, dry.Words(), "MACH would replace 2 of its own files")
	a := w.install()
	if w.p.Read(skill) != original {
		t.Fatal("the changed skill file was not brought back")
	}
	if w.p.Exists(".claude/skills/mach-intent/notes.md") {
		t.Fatal("a file in MACH's own folder that no record lists was left")
	}
	if a.Backup == "" || len(a.Saved) != 2 {
		t.Fatalf("%+v", a)
	}
	if w.p.Read(a.Backup+"/"+skill) != "my own edit\n" || w.p.Read(a.Backup+"/.claude/skills/mach-intent/notes.md") != "a file MACH never wrote\n" {
		t.Fatal("the person's versions were not saved")
	}
	contains(t, a.Words(), "MACH replaced 2 of its own files")
}

func TestAFileNoLongerShippedIsRemovedAndAChangedOneSavedFirst(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.install()
	m := w.manifest()
	w.p.Write(".claude/skills/mach-app/SKILL.md", "0.27.0's app skill\n")
	w.p.Write(".claude/skills/mach-app/references/x.md", "changed by a person\n")
	m.Files[".claude/skills/mach-app/SKILL.md"] = sha([]byte("0.27.0's app skill\n"))
	m.Files[".claude/skills/mach-app/references/x.md"] = sha([]byte("as installed\n"))
	if err := writeManifest(w.p.Dir, m); err != nil {
		t.Fatal(err)
	}
	a := w.install()
	if w.p.Exists(".claude/skills/mach-app") {
		t.Fatal("the skill folder no longer shipped is still there")
	}
	contains(t, changesOf(a), "remove .claude/skills/mach-app/SKILL.md no longer part of MACH")
	if w.p.Read(a.Backup+"/.claude/skills/mach-app/references/x.md") != "changed by a person\n" {
		t.Fatal("the changed file was not saved before it was removed")
	}
}

func TestInstallRefusesTheMACHRepositoryItselfAndAFileForAProject(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.n.Checkout = w.p.Dir
	w.mach("install").Refused("mach-repository")
	w.n.Checkout = ""
	w.p.Write("file", "x")
	w.mach("install", "--project", w.p.Path("file")).Refused("not-a-folder")
}

func TestInstallWithoutGitSaysHowToGetIt(t *testing.T) {
	w := newWorld(t, "0.50.0")
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexit 1\n"), 0o755)
	w.p.Env["PATH"] = bin
	before := snapshot(t, w.p.Dir)
	// The check runs git from the command's environment, so a git that does not run counts as missing.
	msg, _ := w.mach("install").Refused("no-git")
	contains(t, msg, "xcode-select --install")
	if got := changed(before, snapshot(t, w.p.Dir)); len(got) > 0 {
		t.Fatalf("written: %v", got)
	}
}

func TestIsolationIsChosenByFlagOrEnvironmentAndNeverChangedOnceSet(t *testing.T) {
	w := newWorld(t, "0.50.0")
	a := w.install("--isolation", "clone")
	contains(t, w.p.Read(configDest), `"isolation": "clone"`)
	contains(t, joined(a.Notes), "Always a clone for each ticket")
	w.p.Env[isolationEnv] = "worktree"
	a = w.install()
	contains(t, w.p.Read(configDest), `"isolation": "clone"`)
	contains(t, joined(a.Notes), `kept workspace.isolation "clone"`)
	w.p.Env[isolationEnv] = "sometimes"
	w.mach("install").Refused("bad-isolation")
	w.mach("install", "--isolation", "never").Refused("bad-isolation")

	// Settings that do not say get the choice; auto needs nothing written.
	other := makeWorld(t, "0.50.0")
	other.p.Write(configDest, "{\n  \"tickets\": {\"provider\": \"local\"}\n}\n")
	a = other.install("--isolation", "worktree")
	contains(t, other.p.Read(configDest), `"isolation": "worktree"`)
	contains(t, joined(a.Notes), `set workspace.isolation "worktree"`)
}

func TestAnUpdateAddsEveryMissingSettingAndChangesNothingAPersonSet(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.p.Write(configDest, "{\n  \"version\": 7,\n  \"verify\": {\"run\": \"make check\"},\n  \"review\": \"mine\"\n}\n")
	a := w.install()
	text := w.p.Read(configDest)
	contains(t, text, `"version": 7`)
	contains(t, text, `"run": "make check"`)
	contains(t, text, `"review": "mine"`)
	contains(t, text, `"tickets"`)
	contains(t, joined(a.Notes), "settings added")
	if strings.Index(text, `"version"`) > strings.Index(text, `"tickets"`) {
		t.Error("the person's settings did not keep their place")
	}
	again := w.install()
	lacks(t, joined(again.Notes), "settings added")
}

func TestTheInternalErrorsOfAnotherVersionAreClearedAndNothingElseInLocal(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.p.Write(".factory/local/faults/aaaaaaaaaaaa.json", `{"mach": {"version": "0.38.1"}}`)
	w.p.Write(".factory/local/faults/bbbbbbbbbbbb.json", `{"mach": {"version": "0.50.0"}}`)
	w.p.Write(".factory/local/factory.json", `{"enabled": true}`)
	a := w.install()
	if w.p.Exists(".factory/local/faults/aaaaaaaaaaaa.json") || !w.p.Exists(".factory/local/faults/bbbbbbbbbbbb.json") {
		t.Fatal("the wrong error records were cleared")
	}
	if w.p.Read(".factory/local/factory.json") != `{"enabled": true}` {
		t.Fatal("a record in .factory/local changed")
	}
	contains(t, joined(a.Notes), "cleared 1 internal error recorded on this machine by another version of MACH")
}

func TestWhereMACHsOwnTicketsGo(t *testing.T) {
	cases := []struct{ name, remote, want, note string }{
		{"https", "https://github.com/acme/widgets.git", "github", "GitHub issues in acme/widgets"},
		{"ssh", "git@github.com:acme/widgets.git", "github", "GitHub issues in acme/widgets"},
		{"token", "https://x-access-token:secret@github.com/acme/widgets", "github", "GitHub issues in acme/widgets"},
		{"elsewhere", "https://gitlab.example/acme/widgets.git", "local", "origin remote is not on GitHub"},
		{"none", "", "local", "has no origin remote"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, "0.50.0")
			if c.remote != "" {
				w.p.Git("remote", "add", "origin", c.remote)
			}
			a := w.install()
			contains(t, w.p.Read(configDest), `"provider": "`+c.want+`"`)
			contains(t, joined(a.Notes), c.note)
			lacks(t, a.Words(), "secret")
		})
	}
	t.Run("insteadOf is not read", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.p.Git("remote", "add", "origin", "https://mirror.example/acme/widgets.git")
		w.p.Git("config", "url.https://github.com/.insteadOf", "https://mirror.example/")
		w.install()
		contains(t, w.p.Read(configDest), `"provider": "local"`)
	})
	t.Run("an existing setting stays and is told once how to switch", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.p.Git("remote", "add", "origin", "git@github.com:acme/widgets.git")
		w.p.Write(configDest, "{\"tickets\": {\"provider\": \"local\"}}\n")
		a := w.install()
		contains(t, w.p.Read(configDest), `"provider": "local"`)
		contains(t, joined(a.Notes), `To file them as GitHub issues in acme/widgets`)
		lacks(t, joined(w.install().Notes), "To file them as GitHub issues")
	})
	t.Run("a folder inside a repository keeps them here", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.p.Git("remote", "add", "origin", "git@github.com:acme/widgets.git")
		os.MkdirAll(w.p.Path("sub"), 0o755)
		var a Install
		w.mach("install", "--project", w.p.Path("sub")).OK().Into(&a)
		contains(t, w.p.Read("sub/"+configDest), `"provider": "local"`)
		contains(t, joined(a.Notes), "inside a Git repository but is not its top folder")
		// Kept out of Git from that folder.
		contains(t, w.p.Read(".git/info/exclude"), "/sub/.factory/")
		if got := w.p.Git("status", "--porcelain"); got != "" {
			t.Fatalf("Git sees: %s", got)
		}
	})
}

// There is no scaffold verb: it put in the Factory's files without the skills, for MACH used as a plugin.
func TestThereIsNoScaffoldVerb(t *testing.T) {
	w := newWorld(t, "0.50.0")
	if r := w.mach("scaffold"); r.Code != 2 {
		t.Fatalf("scaffold answered %d", r.Code)
	}
}

func TestInstallWithoutScaffoldWritesOnlyTheSkills(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.install("--no-scaffold")
	if !w.p.Exists(".claude/skills/mach/SKILL.md") || w.p.Exists(".factory/bin/mach") || w.p.Exists(configDest) {
		t.Fatal("wrong files")
	}
}

func TestUninstall(t *testing.T) {
	t.Run("an empty project is empty again", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		os.Remove(w.p.Path(".factory"))
		before := snapshot(t, w.p.Dir)
		exclude := w.p.Read(".git/info/exclude")
		w.install()
		var a Uninstall
		w.mach("uninstall").OK().Into(&a)
		if got := changed(before, snapshot(t, w.p.Dir)); len(got) > 0 {
			t.Fatalf("left: %v", got)
		}
		if w.p.Exists(".factory") || w.p.Exists(".claude") {
			t.Fatal("MACH's folders were left")
		}
		if strings.TrimSpace(w.p.Read(".git/info/exclude")) != strings.TrimSpace(exclude) {
			t.Fatal("MACH's lines were left in the exclude file")
		}
	})
	t.Run("data and changed files are kept", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.install()
		w.p.Write(".factory/worktrees/14/cell.json", `{"ticket_id": "14"}`)
		w.p.Write(".factory/intake/ledger.json", `{}`)
		w.p.Write(".claude/agents/mach-builder.md", "mine now\n")
		w.p.Write(".factory/bin/mach.previous", "the program before")
		var a Uninstall
		w.mach("uninstall").OK().Into(&a)
		if !w.p.Exists(".factory/worktrees/14/cell.json") || !w.p.Exists(".factory/intake/ledger.json") || w.p.Read(".claude/agents/mach-builder.md") != "mine now\n" {
			t.Fatal("data or a changed file was removed")
		}
		if w.p.Exists(".factory/bin/mach") || w.p.Exists(".factory/bin/mach.previous") {
			t.Fatal("the programs were left")
		}
		if !slices.Equal(a.Kept, []string{".claude/agents/mach-builder.md"}) || !slices.Contains(a.Data, ".factory/worktrees") {
			t.Fatalf("%+v", a)
		}
		contains(t, a.Words(), "Open tickets have Git worktrees there")
		// What is kept stays recorded, and --force takes it, saved first.
		if got := w.manifest().Files; len(got) != 1 {
			t.Fatalf("record: %v", got)
		}
		w.mach("uninstall", "--force").OK().Into(&a)
		if w.p.Exists(".claude/agents/mach-builder.md") || w.p.Exists(ManifestPath) {
			t.Fatal("--force did not remove the changed file")
		}
	})
	t.Run("not installed", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		var a Uninstall
		w.mach("uninstall").OK().Into(&a)
		if a.Installed {
			t.Fatal(a)
		}
		contains(t, a.Words(), "MACH is not installed in")
	})
	t.Run("compiled copies of removed scripts go, others stay", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.install()
		m := w.manifest()
		w.p.Write(".claude/skills/mach-idea/scripts/idea.py", "print()\n")
		m.Files[".claude/skills/mach-idea/scripts/idea.py"] = sha([]byte("print()\n"))
		writeManifest(w.p.Dir, m)
		w.p.Write(".claude/skills/mach-idea/scripts/__pycache__/idea.cpython-312.pyc", "x")
		w.p.Write(".claude/skills/mach-idea/scripts/__pycache__/other.cpython-312.pyc", "x")
		var a Uninstall
		w.mach("uninstall").OK().Into(&a)
		if w.p.Exists(".claude/skills/mach-idea/scripts/__pycache__/idea.cpython-312.pyc") ||
			!w.p.Exists(".claude/skills/mach-idea/scripts/__pycache__/other.cpython-312.pyc") {
			t.Fatal("the wrong compiled copies were removed")
		}
	})
}

func TestAnOlderMACHThatWasCommittedIsTakenOutOfGitAndLeftStaged(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.p.Write(".claude/skills/mach-intent/SKILL.md", "old\n")
	w.p.Write(".factory/config.json", "{}\n")
	w.p.Write("CLAUDE.md", "# Our project\n\n<!-- mach:begin -->\nold MACH text\n<!-- mach:end -->\n")
	w.p.Write(".gitignore", "node_modules/\n\n# mach:begin\n.factory/worktrees/\n# mach:end\n")
	w.p.Write("Makefile", "-include .factory/mach.mk\nall:\n\techo hi\n")
	w.p.Commit("MACH 0.32, committed")
	a := w.install("--no-share-settings")
	if a.Untracked == 0 || !slices.Equal(a.Edited, []string{"CLAUDE.md", ".gitignore", "Makefile"}) {
		t.Fatalf("%+v", a)
	}
	if w.p.Read("CLAUDE.md") != "# Our project\n" || w.p.Read(".gitignore") != "node_modules/\n" || w.p.Read("Makefile") != "all:\n\techo hi\n" {
		t.Fatal("an older MACH's lines were left in files the project commits")
	}
	staged := w.p.Git("diff", "--cached", "--name-only")
	contains(t, staged, ".claude/skills/mach-intent/SKILL.md")
	if w.p.Git("log", "--oneline") == "" || !w.p.Exists(".claude/skills/mach-intent/SKILL.md") {
		t.Fatal("files left the disk")
	}
	contains(t, a.Words(), `git add -- CLAUDE.md .gitignore Makefile && git commit -m "Remove MACH from the repository"`)
	var s Status
	w.mach("installed").OK().Into(&s)
	lacks(t, s.Git, "tracked by Git")
}

func TestShareSettingsLeavesTheProjectsSettingsForGit(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.install("--share-settings")
	if w.manifest().Settings != shared {
		t.Fatal("not recorded")
	}
	status := w.p.Git("status", "--porcelain")
	contains(t, status, ".factory/")
	ignored := func(name string) bool {
		_, ok := gitSays(t.Context(), w.p.Dir, "check-ignore", "-q", name)
		return ok
	}
	if ignored(configDest) || ignored("REVIEW.md") || !ignored(".factory/bin/mach") || !ignored(ManifestPath) || !ignored(".claude/skills/mach/SKILL.md") {
		t.Fatal("the wrong files are kept out of Git")
	}
	// Kept on the next install, which says nothing of it.
	w.install()
	if w.manifest().Settings != shared {
		t.Fatal("a later install changed the choice")
	}
}

func TestASettingsFileGitAlreadyTracksStaysShared(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.p.Write(configDest, "{}\n")
	w.p.Commit("our settings")
	a := w.install()
	if !a.SharedKept || w.manifest().Settings != shared {
		t.Fatalf("%+v", a)
	}
	contains(t, a.Words(), "its settings stay shared")
}

func TestInstalledSaysWhatIsInstalledAndWhatChanged(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.mach("installed").Refused("not-installed")
	w.install()
	w.p.Write(".claude/skills/mach-intent/SKILL.md", "changed\n")
	os.Remove(w.p.Path(".claude/agents/mach-builder.md"))
	w.p.Write(".claude/skills/mach-intent/stray.md", "x")
	w.p.Write(".factory/worktrees/14/cell.json", `{"ticket_id": "14", "slice_id": null, "stage": "building", "title": "Add search"}`)
	var s Status
	w.mach("installed").OK().Into(&s)
	if s.Version != "0.50.0" || !slices.Equal(s.Changed, []string{".claude/skills/mach-intent/SKILL.md"}) ||
		!slices.Equal(s.Missing, []string{".claude/agents/mach-builder.md"}) || !slices.Equal(s.NotRecorded, []string{".claude/skills/mach-intent/stray.md"}) || !s.Mixed {
		t.Fatalf("%+v", s)
	}
	// The same count of MACH's own files as the doctor's; the rest the record lists are the project's settings and rules.
	own := 0
	for dest := range w.manifest().Files {
		if ownCode(dest) {
			own++
		}
	}
	if s.OwnFiles != own || s.Files != len(w.manifest().Files) || s.OwnFiles >= s.Files {
		t.Fatalf("files %d, own %d; the record lists %d, own %d", s.Files, s.OwnFiles, len(w.manifest().Files), own)
	}
	if len(s.Tickets) != 1 || s.Tickets[0].Stage != "building" {
		t.Fatalf("%+v", s.Tickets)
	}
	contains(t, s.Programs[0].State, "MACH 0.50.0")
	contains(t, s.Git, "kept out of Git")
	words := s.Words()
	contains(t, words, "changed  .claude/skills/mach-intent/SKILL.md")
	contains(t, words, "14  -  building  Add search")
	contains(t, words, "do not all match the record")
}

func TestBlocksRoundTrip(t *testing.T) {
	t.Parallel()
	text := "# Ours\n"
	with := withBlock(text, claudeKey, "MACH's words")
	if with != "# Ours\n\n<!-- mach:begin -->\nMACH's words\n<!-- mach:end -->\n" {
		t.Fatalf("%q", with)
	}
	if again := withBlock(with, claudeKey, "new words"); strings.Count(again, "mach:begin") != 1 {
		t.Fatalf("%q", again)
	}
	if got := stripBlock(with, claudeKey); got != text {
		t.Fatalf("%q", got)
	}
	if got := stripBlock(withBlock("", excludeKey, "x"), excludeKey); got != "" {
		t.Fatalf("%q", got)
	}
}

func TestOwnCodeAndVersions(t *testing.T) {
	t.Parallel()
	for dest, want := range map[string]bool{".claude/skills/mach/SKILL.md": true, ".claude/skills/mach-intent/x": true,
		".claude/skills/other/x": false, ".factory/bin/mach-studio": true, ".factory/mach.mk": true, "REVIEW.md": false, configDest: false} {
		if ownCode(dest) != want {
			t.Errorf("ownCode(%s)", dest)
		}
	}
	if !later("0.27.0", "0.27.0-rc.1") || !later("0.27.0-rc.1", "0.26.9") || later("dev", "0.1.0") || later("0.1.0", "0.1.0") {
		t.Error("versions do not compare as releases")
	}
}

func TestCheckoutOf(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "apps", "mach", "bin"), 0o755)
	os.WriteFile(filepath.Join(root, "apps", "mach", "go.mod"), []byte("module mach\n"), 0o644)
	os.WriteFile(filepath.Join(root, "apps", "mach", "bin", "mach-linux-amd64"), nil, 0o755)
	real, _ := filepath.EvalSymlinks(root)
	if got := CheckoutOf(filepath.Join(root, "apps", "mach", "bin", "mach-linux-amd64")); got != real {
		t.Fatalf("%q", got)
	}
	if got := CheckoutOf(filepath.Join(root, ".factory", "bin", "mach")); got != "" {
		t.Fatalf("%q", got)
	}
}

// ghWith puts a stand-in GitHub CLI first on this project's PATH (the command's own, so the test may run beside others):
// it answers the question of who can push with answer, and logs what it was asked.
func ghWith(w *world, answer string) string {
	w.t.Helper()
	bin := w.t.TempDir()
	log := filepath.Join(bin, "asked")
	body := "#!/bin/sh\necho \"$@\" >> " + log + "\ncase \"$2\" in repos/*/collaborators*) " + answer + ";; esac\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(body), 0o755); err != nil {
		w.t.Fatal(err)
	}
	w.p.Env["PATH"] = bin + string(os.PathListSeparator) + os.Getenv("PATH")
	return log
}

func TestTheMergeMethodIsChosenAtInstallFromWhoCanPush(t *testing.T) {
	cases := []struct {
		name, remote, gh, want, by, says string
	}{
		{"a team", "git@github.com:acme/widgets.git", "echo 3; exit 0", "pr", "people", `merge.method is "pr" because 3 people can push to acme/widgets`},
		{"one person", "git@github.com:acme/widgets.git", "echo 1; exit 0", "local", "people", "only one person can push to acme/widgets"},
		{"GitHub not reached", "git@github.com:acme/widgets.git", "echo 'error connecting to api.github.com' >&2; exit 1", "local", "default", `set it to "pr" in .factory/config.json`},
		{"an origin elsewhere", "https://gitlab.example/acme/widgets.git", "echo 3; exit 0", "local", "default", "which suits one person"},
		{"no origin", "", "echo 3; exit 0", "local", "default", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, "0.50.0")
			if c.remote != "" {
				w.p.Git("remote", "add", "origin", c.remote)
			}
			log := ghWith(w, c.gh)
			a := w.install()
			if a.MergeMethod == nil || a.MergeMethod.Value != c.want || a.MergeMethod.ChosenBy != c.by {
				t.Fatalf("%+v", a.MergeMethod)
			}
			contains(t, w.p.Read(configDest), `"method": "`+c.want+`"`)
			if c.says != "" {
				contains(t, joined(a.Notes), c.says)
			} else {
				lacks(t, joined(a.Notes), "merge.method")
			}
			if c.remote == "" || !strings.Contains(c.remote, "github.com") {
				if asked, _ := os.ReadFile(log); len(asked) > 0 {
					t.Fatalf("gh was asked: %s", asked)
				}
			}
			for _, s := range append(a.Notes, a.Next...) {
				if strings.ContainsAny(s, "—–") {
					t.Fatalf("a dash: %s", s)
				}
			}
		})
	}
	t.Run("the template's layout is kept", func(t *testing.T) {
		w := newWorld(t, "0.50.0")
		w.p.Git("remote", "add", "origin", "git@github.com:acme/widgets.git")
		ghWith(w, "echo 2; exit 0")
		w.install()
		contains(t, w.p.Read(configDest), `"mode": "auto",`+"\n    "+`"method": "pr",`)
	})
}

func TestTheMergeMethodFlagWinsAndGitHubIsNotAsked(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.p.Git("remote", "add", "origin", "git@github.com:acme/widgets.git")
	log := ghWith(w, "echo 3; exit 0")
	a := w.install("--merge-method", "local")
	if a.MergeMethod == nil || *a.MergeMethod != (MergeChoice{"local", "flag"}) {
		t.Fatalf("%+v", a.MergeMethod)
	}
	if asked, _ := os.ReadFile(log); len(asked) > 0 {
		t.Fatalf("gh was asked: %s", asked)
	}
	w.mach("install", "--merge-method", "github").Refused("bad-merge-method")

	other := makeWorld(t, "0.50.0")
	other.p.Env[mergeEnv] = "pr"
	a = other.install()
	if *a.MergeMethod != (MergeChoice{"pr", "flag"}) {
		t.Fatalf("%+v", a.MergeMethod)
	}
	contains(t, other.p.Read(configDest), `"method": "pr"`)
}

func TestAnExistingProjectsMergeMethodIsNeverChanged(t *testing.T) {
	w := newWorld(t, "0.50.0")
	w.p.Git("remote", "add", "origin", "git@github.com:acme/widgets.git")
	w.p.Write(configDest, "{\n  \"merge\": {\"method\": \"local\"}\n}\n")
	ghWith(w, "echo 4; exit 0")
	a := w.install("--merge-method", "pr")
	contains(t, w.p.Read(configDest), `"method": "local"`)
	if *a.MergeMethod != (MergeChoice{"local", "kept"}) {
		t.Fatalf("%+v", a.MergeMethod)
	}
	contains(t, joined(a.Notes), `kept merge.method "local"`)
	// Said once, in the closing words, with the one setting to change.
	said := 0
	for _, line := range a.Next {
		if strings.Contains(line, "4 people can push to acme/widgets") {
			said++
			contains(t, line, `set "merge.method" to "pr" in .factory/config.json`)
		}
	}
	if said != 1 {
		t.Fatalf("closing words: %v", a.Next)
	}

	// A lookup that fails says nothing.
	ghWith(w, "exit 1")
	a = w.install()
	for _, line := range append(a.Notes, a.Next...) {
		if strings.Contains(line, "merge.method") {
			t.Fatalf("said: %s", line)
		}
	}
}

// 0.54.0: install says the project's review strategy, new and upgraded alike, and never changes review.fix_notes.
func TestInstallSaysTheReviewStrategyAndAnUpgradeKeepsIt(t *testing.T) {
	w := newWorld(t, "0.50.0")
	a := w.install()
	contains(t, joined(a.Notes), `review   review.fix_notes is "none": notes are recorded and never hold a ticket; set it to "important"`)
	if a.Review == nil || a.Review.FixNotes != "none" || a.Review.MaxLoops != 3 {
		t.Fatalf("%+v", a.Review)
	}
	contains(t, w.p.Read(configDest), `"fix_notes": "none"`)
	w.p.Write(configDest, "{\n  \"review\": {\"fix_notes\": \"important\"}\n}\n")
	a = w.install()
	contains(t, joined(a.Notes), `review   review.fix_notes is "important": important notes are fixed before a ticket goes on, once per ticket`)
	contains(t, w.p.Read(configDest), `"fix_notes": "important"`)
	if a.Review == nil || a.Review.FixNotes != "important" {
		t.Fatalf("%+v", a.Review)
	}
}
