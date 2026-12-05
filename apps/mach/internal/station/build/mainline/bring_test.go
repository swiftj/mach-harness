package mainline

import (
	"strings"
	"testing"

	"mach/internal/station/build/core"
)

// tests/test_build_on_main.py::StartTest, ReviseTest, SpecGuardTest: bringing the branch up to date at the start and at
// a revision, on 0.38.1's planned and built tickets.

func TestAlreadyUpToDateRecordsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "planned")
	before := f.head()
	merge, err := BringUpToDate(f.open(), AtStart, 0, "", "")
	if err != nil || merge != nil {
		t.Fatalf("got %+v, %v; want nothing", merge, err)
	}
	eq(t, f.head(), before, "head")
}

func TestACleanMergeAtStartIsOneCommitByTheStation(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "planned")
	f.onMain("later 1", map[string]string{"app/later.py": "VALUE = 1\n"})
	mainHead := f.onMain("later 2", map[string]string{"app/later2.py": "VALUE = 2\n"})
	before := f.head()
	merge, err := BringUpToDate(f.open(), AtStart, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, f.lastSubject(), "Merge main into feature/LOCAL-001 before building [LOCAL-001]", "commit message")
	eq(t, merge.When, AtStart, "when")
	eq(t, merge.By, "build station", "by")
	eq(t, val(merge.MainCommit), mainHead, "main_commit")
	eq(t, val(merge.BranchCommit), before, "branch_commit")
	eq(t, *merge.Behind, 2, "behind")
	eq(t, merge.MergeCommit, f.head(), "merge_commit")
	eq(t, f.GitIn(f.work, "log", "-1", "--format=%P"), before+" "+mainHead, "parents")
	if merge.At == "" || merge.Source != "" {
		t.Errorf("at %q, source %q", merge.At, merge.Source)
	}
	contains(t, MergeNote(merge), "2 commit(s) behind main")
	eq(t, f.status(), "", "nothing left uncommitted")
}

func TestAConflictAtStartChangesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "planned")
	before := f.onBranch("cell edit", map[string]string{"README.md": "# Sample\n\ncell side\n"})
	mainHead := f.onMain("main work", map[string]string{"README.md": "# Sample\n\nmain side\n"})
	_, err := BringUpToDate(f.open(), AtStart, 0, "", "")
	text := refused(t, err, "main-conflict")
	contains(t, text, "main has moved on since this ticket's branch was last brought up to date, and bringing the branch up to date conflicts in README.md")
	contains(t, text, "The builder resolves it next: "+f.open().Command()+" resolve-main LOCAL-001")
	contains(t, text, "Nothing was changed")
	if strings.Contains(text, "A person") {
		t.Errorf("the refusal sends the work to a person: %s", text)
	}
	eq(t, f.head(), before, "head")
	eq(t, f.status(), "", "status")
	eq(t, f.merging(), false, "a merge left half done")
	c := ConflictOf(f.cell())
	if c == nil {
		t.Fatal("no main_conflict recorded")
	}
	eq(t, c.During, AtStart, "during")
	eq(t, c.Main, "main", "main")
	eq(t, c.MainCommit, mainHead, "main_commit")
	eq(t, c.BranchCommit, before, "branch_commit")
	eq(t, strings.Join(c.Files, ","), "README.md", "files")
	eq(t, c.Folder, f.work, "folder")
	eq(t, string(f.cell().Stage), "planned", "stage")
}

func TestAPersonsResolutionIsTakenAtTheNextStart(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "planned")
	before := f.onBranch("cell edit", map[string]string{"README.md": "# Sample\n\ncell side\n"})
	mainHead := f.onMain("main work", map[string]string{"README.md": "# Sample\n\nmain side\n"})
	if _, err := BringUpToDate(f.open(), AtStart, 0, "", ""); err == nil {
		t.Fatal("no conflict")
	}
	// Committed with a conflict marker left: not resolved yet, and nothing is recorded.
	f.GitIn(f.work, "merge", "-q", "-X", "theirs", mainHead)
	f.onBranch("half", map[string]string{"README.md": "# Sample\n\n<<<<<<< HEAD\ncell side\n=======\nmain side\n>>>>>>> main\n"})
	_, err := BringUpToDate(f.open(), AtStart, 0, "", "")
	text := refused(t, err, "main-conflict")
	contains(t, text, "Conflict markers are still in README.md on the ticket's branch.")
	contains(t, text, "mach decide do LOCAL-001 resolve-main")
	if ConflictOf(f.cell()) == nil {
		t.Fatal("the conflict is no longer recorded")
	}

	f.onBranch("resolve", map[string]string{"README.md": "# Sample\n\nboth sides\n"})
	merge, err := BringUpToDate(f.open(), AtStart, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, merge.By, "person", "by")
	eq(t, val(merge.BranchCommit), before, "branch_commit")
	eq(t, merge.MergeCommit, f.head(), "merge_commit")
	contains(t, MergeNote(merge), "A person brought the branch up to date")
	if ConflictOf(f.cell()) != nil {
		t.Error("main_conflict is still recorded")
	}
}

func TestTheSettingSwitchesItOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "planned")
	f.onMain("later", map[string]string{"app/later.py": "VALUE = 1\n"})
	f.config(`{"update_from_main": false}`)
	before := f.head()
	merge, err := BringUpToDate(f.open(), AtStart, 0, "", "")
	if err != nil || merge != nil {
		t.Fatalf("got %+v, %v", merge, err)
	}
	eq(t, f.head(), before, "head")
	eq(t, f.exists("app/later.py"), false, "main's file in the working copy")
}

func TestUncommittedChangesAreRefusedAndChangeNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "planned")
	f.onMain("later", map[string]string{"app/later.py": "VALUE = 1\n"})
	f.put(map[string]string{"app/loose.py": "X = 1\n"})
	before := f.head()
	_, err := BringUpToDate(f.open(), AtStart, 0, "", "")
	text := refused(t, err, "uncommitted-changes")
	contains(t, text, "uncommitted changes (app/loose.py)")
	contains(t, text, "stash push --include-untracked")
	contains(t, text, "start the build again")
	eq(t, f.head(), before, "head")
}

func TestACleanMergeAtReviseIsRecorded(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "built")
	builtHead := f.head()
	mainHead := f.onMain("main work", map[string]string{"app/other.py": "X = 1\n"})
	merge, err := BringUpToDate(f.open(), AtRevise, 1, "/tmp/findings.md", "")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, f.lastSubject(), "Merge main into feature/LOCAL-001 before revision 1 [LOCAL-001]", "commit message")
	eq(t, merge.When, AtRevise, "when")
	eq(t, merge.Loop, 1, "loop")
	eq(t, val(merge.MainCommit), mainHead, "main_commit")
	eq(t, val(merge.BranchCommit), builtHead, "branch_commit")
	contains(t, MergeNote(merge), "1 commit(s) behind main")
	// What review's delta needs: since the merge commit, nothing of main's.
	eq(t, f.GitIn(f.work, "merge-base", "HEAD", "main"), mainHead, "the fork with main")
}

func TestAConflictAtReviseKeepsTheFindings(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "built")
	builtHead := f.head()
	f.onMain("main work", map[string]string{"README.md": "# Sample\n\nmain side\n"})
	_, err := BringUpToDate(f.open(), AtRevise, 1, "/tmp/findings.md", "")
	text := refused(t, err, "main-conflict")
	contains(t, text, "conflicts in README.md")
	contains(t, text, "then the revision starts")
	eq(t, f.head(), builtHead, "head")
	c := ConflictOf(f.cell())
	eq(t, c.During, AtRevise, "during")
	eq(t, val(c.Findings), "/tmp/findings.md", "findings")
	eq(t, *c.Loop, 1, "loop")
	eq(t, string(f.cell().Stage), "built", "stage")
}

func TestAMergeThatWouldChangeTheSpecIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	spec := "specs/slices/SLICE-001-invite-teammate.md"
	text := f.read(spec)
	// main holds the spec too (as for a project groomed before it had history), so main can change it without a conflict.
	f.onMain("spec on main", map[string]string{spec: text})
	if _, err := BringUpToDate(f.open(), BetweenTasks, 0, "", ""); err != nil {
		t.Fatal(err)
	}
	before := f.head()
	f.onMain("spec changed on main", map[string]string{spec: text + "\nA later line.\n"})
	_, err := BringUpToDate(f.open(), BetweenTasks, 0, "", "")
	contains(t, refused(t, err, "spec-changed"), "would change its slice spec, so nothing was changed")
	eq(t, f.head(), before, "head")
	eq(t, f.status(), "", "status")
	eq(t, f.merging(), false, "merge left under way")
}

func TestMergeNoteWords(t *testing.T) {
	t.Parallel()
	main := "abcdef0123456789"
	station := &core.MainMerge{By: "build station", Main: "main", Source: "origin/main", Behind: intp(3), MainCommit: &main, MergeCommit: "0123456789abcdef",
		Note: "Your local main is 3 commits behind origin/main; the ticket was brought up to date with origin/main."}
	eq(t, MergeNote(station), "Your local main is 3 commits behind origin/main; the ticket was brought up to date with origin/main. The branch was 3 "+
		"commit(s) behind origin/main and has been brought up to date (abcdef0123, merge commit 0123456789).", "station")
	builder := &core.MainMerge{By: "builder", Main: "main", MergeCommit: "0123456789abcdef"}
	contains(t, MergeNote(builder), "resolved the conflict in its files;")
	setRest(builder, mergeFiles, []string{"a.py", "b.py"})
	contains(t, MergeNote(builder), "resolved the conflict in a.py, b.py; the tests passed on the result, and work continues from 0123456789.")
	eq(t, MergeNote(nil), "", "no record")
}

func intp(n int) *int { return &n }
