package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 0.38.1's tests/test_missing_folder.py::MissingFolderTest: a project folder that does not exist is said in plain words by every
// command, under one refusal code, never met later as an operating-system error. Every command of the one program
// comes through Run, so the command tree here stands for every station.

func TestAFolderThatDoesNotExistIsSaidPlainly(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "worktrees", "5", "repo")
	dir := project(t)
	for _, args := range [][]string{{"build", "start", "5", "--project", gone}, {"build", "start", "--project", gone, "5"}} {
		code, out, errs := run(t, dir, append(args, "--json")...)
		if code != 1 || !strings.Contains(out, `"code": "no-folder"`) {
			t.Fatalf("%v: exit %d, %s %s", args, code, out, errs)
		}
		_, _, said := run(t, dir, args...)
		for _, want := range []string{gone + " is not a folder that exists", "Run this from the project's own folder"} {
			if !strings.Contains(said, want) {
				t.Errorf("%q does not say %q", said, want)
			}
		}
	}
}

func TestARepositoryNameGivenAsTheFolderIsNamedAsTheMistake(t *testing.T) {
	code, _, said := run(t, t.TempDir(), "build", "start", "5", "--project", "acme/widgets")
	if code != 1 {
		t.Fatalf("exit %d: %s", code, said)
	}
	for _, want := range []string{"is not a folder that exists", "'acme/widgets' reads like a repository's name", "Leave --project out"} {
		if !strings.Contains(said, want) {
			t.Errorf("%q does not say %q", said, want)
		}
	}
}

func TestAFolderRemovedUnderThePersonIsSaidToo(t *testing.T) {
	dir := project(t)
	removed := filepath.Join(dir, ".factory", "worktrees", "14", "work", "src")
	if err := os.Remove(removed); err != nil {
		t.Fatal(err)
	}
	// The removed folder as it was named, and "" (what the operating system leaves when the current folder is gone).
	for _, from := range []string{removed, ""} {
		code, out, errs := run(t, from, "build", "start", "14", "--json")
		if code != 1 || !strings.Contains(out, `"code": "no-folder"`) || !strings.Contains(out, "The folder this was run from no longer exists") {
			t.Errorf("from %q: exit %d, %s %s", from, code, out, errs)
		}
		if code, _, _ := run(t, from, "version"); code != 0 {
			t.Errorf("a command outside a project still runs from %q", from)
		}
	}
	// Named with --project, the project is used wherever this was run from.
	if code, _, errs := run(t, removed, "build", "start", "14", "--project", dir); code != 0 {
		t.Errorf("exit %d: %s", code, errs)
	}
}
