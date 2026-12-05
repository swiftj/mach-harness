package mainline

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mach/internal/station/build/core"
	"mach/internal/store"
)

// tests/test_resolve_main.py: the builder resolves a conflict with main (resolve-main), on 0.38.1's planned and built
// tickets.

const (
	cellGreet = "def greet():\n    return 'hi'\n\n\ndef cell_extra():\n    return 1\n"
	mainGreet = "def greet():\n    return 'hi'\n\n\ndef main_extra():\n    return 2\n"
	bothGreet = "def greet():\n    return 'hi'\n\n\ndef cell_extra():\n    return 1\n\n\ndef main_extra():\n    return 2\n"
	cellTest  = "import unittest\nfrom app.greet import cell_extra\n"
	mainTest  = "import unittest\nfrom app.greet import main_extra\n"
)

// passing stands in for the test runner: the suite passes.
func passing(b *core.Build, command string) (*core.Result, error) {
	return &core.Result{Command: command, Passed: true, Seconds: 0.1}, nil
}

// greetSuite stands in for the test runner on the greet project: each side's test fails when its function is gone.
func greetSuite(b *core.Build, command string) (*core.Result, error) {
	data, _ := os.ReadFile(filepath.Join(b.Work(), "app", "greet.py"))
	var failed []string
	for _, name := range []string{"cell_extra", "main_extra"} {
		if !strings.Contains(string(data), "def "+name) {
			failed = append(failed, "FAIL: test_"+name+" (tests.test_"+name+")")
		}
	}
	if len(failed) > 0 {
		return &core.Result{Command: command, ExitCode: 1, OutputTail: strings.Join(failed, "\n") + "\nFAILED (failures=1)\n"}, nil
	}
	return &core.Result{Command: command, Passed: true, Seconds: 0.2}, nil
}

func mustTime(stamp string) time.Time {
	t, ok := store.Time(stamp)
	if !ok {
		panic(stamp)
	}
	return t
}

// conflictAtStart is a planned ticket whose branch and main both add app/greet.py, each with its own function and test,
// and the start refused for it.
func conflictAtStart(t *testing.T) (f *fixture, before, mainHead string) {
	f = newFixture(t, "planned")
	f.config(`{"commands": {"test": "python3 -m unittest discover -s tests"}}`) // a planned ticket has no build.json to name it
	before = f.onBranch("cell work", map[string]string{"app/greet.py": cellGreet, "tests/test_cell_extra.py": cellTest})
	mainHead = f.onMain("main work", map[string]string{"app/greet.py": mainGreet, "tests/test_main_extra.py": mainTest})
	_, err := BringUpToDate(f.open(), AtStart, 0, "", "")
	refused(t, err, "main-conflict")
	return f, before, mainHead
}

func resolve(t *testing.T, f *fixture, opts ResolveOptions, hooks Hooks) Answer {
	t.Helper()
	answer, err := ResolveMain(f.open(), opts, hooks)
	if err != nil {
		t.Fatal(err)
	}
	return answer
}

func TestTheBuilderResolvesAConflictAtStartEndToEnd(t *testing.T) {
	t.Parallel()
	f, before, mainHead := conflictAtStart(t)
	hooks := Hooks{RunSuite: greetSuite}
	// Start: the merge is under way and the conflict is left for the builder, with each side's history.
	started := resolve(t, f, ResolveOptions{}, hooks).(*StartedAnswer)
	eq(t, started.Status, "RESOLVING", "status")
	eq(t, started.Resumed, false, "resumed")
	eq(t, started.UsesARound, false, "uses a round")
	var entry *ConflictFile
	for i := range started.Files {
		if started.Files[i].File == "app/greet.py" {
			entry = &started.Files[i]
		}
	}
	if entry == nil {
		t.Fatalf("app/greet.py not named: %+v", started.Files)
	}
	contains(t, strings.Join(entry.MainChanged, " "), "main work")
	contains(t, strings.Join(entry.TicketChanged, " "), "cell work")
	eq(t, started.Finish, f.open().Command()+" resolve-main LOCAL-001 --done", "finish")
	eq(t, f.merging(), true, "merging")
	contains(t, f.read("app/greet.py"), "<<<<<<<")
	r := ConflictOf(f.cell()).Resolving
	eq(t, r.By, "builder", "by")
	eq(t, r.MainCommit, mainHead, "main_commit")
	eq(t, r.BranchCommit, before, "branch_commit")
	eq(t, strings.Join(r.Files, ","), "app/greet.py", "files")
	// Safe to run again: it resumes the same merge.
	eq(t, resolve(t, f, ResolveOptions{}, hooks).(*StartedAnswer).Resumed, true, "resumed")

	done := func() error { _, err := ResolveMain(f.open(), ResolveOptions{Done: true}, hooks); return err }
	// Finish refuses with markers left...
	contains(t, refused(t, done(), "conflict-markers"), "Conflict markers are still in app/greet.py")
	// ... with the slice spec changed...
	spec := "specs/slices/SLICE-001-invite-teammate.md"
	original := f.read(spec)
	f.put(map[string]string{"app/greet.py": bothGreet, spec: original + "\nOne more line.\n"})
	contains(t, refused(t, done(), "spec-changed"), "changes the slice spec")
	f.put(map[string]string{spec: original})
	// ... with the tests failing, naming the test: main's work deleted to make the conflict go away.
	f.put(map[string]string{"app/greet.py": cellGreet})
	failing := refused(t, done(), "tests-fail")
	contains(t, failing, "The tests fail on the resolved merge")
	contains(t, failing, "Failing: FAIL: test_main_extra")
	eq(t, f.merging(), true, "nothing committed while refused")

	// Both sides kept, and a third file neither side changed: committed with the station's usual message.
	f.put(map[string]string{"app/greet.py": bothGreet, "README.md": "# Sample\n\ngreet() has both extras.\n"})
	resolved := resolve(t, f, ResolveOptions{Done: true}, hooks).(*ResolvedAnswer)
	eq(t, resolved.Status, "RESOLVED", "status")
	eq(t, strings.Join(resolved.Files, ","), "app/greet.py", "files")
	eq(t, resolved.Tests.Passed, true, "tests passed")
	eq(t, strings.Join(resolved.ExtraFiles, ","), "README.md", "extra files")
	contains(t, resolved.ExtraFilesNote, "the resolution changed README.md, which neither main nor this ticket had changed")
	eq(t, f.merging(), false, "merging")
	eq(t, f.lastSubject(), "Merge main into feature/LOCAL-001 before building [LOCAL-001]", "commit message")
	eq(t, f.GitIn(f.work, "log", "-1", "--format=%P"), before+" "+mainHead, "parents")
	cell := f.cell()
	if ConflictOf(cell) != nil {
		t.Error("main_conflict still recorded")
	}
	res := ResolutionOf(cell)
	eq(t, res.MergeCommit, f.head(), "main_resolution.merge_commit")
	eq(t, strings.Join(res.Files, ","), "app/greet.py", "main_resolution.files")
	eq(t, strings.Join(res.ExtraFiles, ","), "README.md", "main_resolution.extra_files")
	b := f.open()
	eq(t, len(b.Record.MainMerges), 1, "main_merges")
	m := b.Record.MainMerges[0]
	eq(t, m.By, "builder", "by")
	eq(t, m.When, AtStart, "when")
	eq(t, val(m.MainCommit), mainHead, "main_commit")
	eq(t, val(m.BranchCommit), before, "branch_commit")
	eq(t, m.MergeCommit, f.head(), "merge_commit")
	var tests TestsAfter
	core.Decode(m.Rest[mergeTestsAfter], &tests)
	eq(t, tests.Passed, true, "tests_after.passed")
	var last map[string]any
	for _, e := range b.Log().Events() {
		if e.Type == "gate.evaluated" && e.Data["gate"] == "build.resolve-main" {
			last = e.Data
		}
	}
	if last == nil || last["outcome"] != "pass" || last["resolved_by_builder"] != true {
		t.Errorf("last resolve-main gate: %v", last)
	}

	// The start takes the builder's merge as its own: no round used, recorded once more by the start itself.
	merge, err := BringUpToDate(f.open(), AtStart, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	contains(t, MergeNote(merge), "The builder brought the branch up to date with main and resolved the conflict in app/greet.py")
	eq(t, merge.MergeCommit, f.head(), "the start's merge")
	if resolvedOf(f.cell()) != nil {
		t.Error("main_resolved still recorded")
	}
}

func TestAbortRestoresTheBranchExactly(t *testing.T) {
	t.Parallel()
	f, before, _ := conflictAtStart(t)
	resolve(t, f, ResolveOptions{}, Hooks{})
	f.put(map[string]string{"app/greet.py": bothGreet, "app/stray.py": "X = 1\n"})
	backed := resolve(t, f, ResolveOptions{Abort: true}, Hooks{}).(*BackedOutAnswer)
	eq(t, backed.Status, "BACKED_OUT", "status")
	eq(t, backed.Restored, true, "restored")
	eq(t, backed.Head, before[:12], "head")
	eq(t, strings.Join(backed.LeftOver, ","), "app/stray.py", "left over")
	eq(t, f.merging(), false, "merging")
	eq(t, f.head(), before, "head")
	eq(t, f.read("app/greet.py"), cellGreet, "greet")
	c := ConflictOf(f.cell())
	if c == nil || c.Resolving != nil {
		t.Errorf("the conflict stays recorded and the resolution does not: %+v", c)
	}
}

func TestResolveRefusesUncommittedChangesAndATicketWithNoConflict(t *testing.T) {
	t.Parallel()
	f, _, _ := conflictAtStart(t)
	f.put(map[string]string{"app/loose.py": "Y = 2\n"})
	_, err := ResolveMain(f.open(), ResolveOptions{}, Hooks{})
	contains(t, refused(t, err, "uncommitted-changes"), "uncommitted changes (app/loose.py)")
	eq(t, f.merging(), false, "merging")
	if err := os.Remove(filepath.Join(f.work, "app", "loose.py")); err != nil {
		t.Fatal(err)
	}
	_, err = ResolveMain(f.open(), ResolveOptions{Done: true}, Hooks{})
	refused(t, err, "not-resolving")
	resolve(t, f, ResolveOptions{}, Hooks{})
	f.put(map[string]string{"app/greet.py": bothGreet})
	_, err = ResolveMain(f.open(), ResolveOptions{Done: true}, Hooks{})
	refused(t, err, "not-joined") // no test runner given
	resolve(t, f, ResolveOptions{Done: true}, Hooks{RunSuite: passing})
	_, err = ResolveMain(f.open(), ResolveOptions{}, Hooks{})
	contains(t, refused(t, err, "no-main-conflict"), "No conflict with the main branch is recorded")
	_, err = ResolveMain(f.open(), ResolveOptions{Again: true, By: "Sam"}, Hooks{})
	refused(t, err, "no-main-conflict")
}

func TestWhenTheBuilderCannotAPersonLetsItTryAgain(t *testing.T) {
	t.Parallel()
	f, before, _ := conflictAtStart(t)
	resolve(t, f, ResolveOptions{}, Hooks{})
	_, err := ResolveMain(f.open(), ResolveOptions{Cannot: "   "}, Hooks{})
	refused(t, err, "reason-missing")
	why := "FR-01 says invitations expire after 7 days; main now keeps them forever."
	stopped := resolve(t, f, ResolveOptions{Cannot: why}, Hooks{}).(*StoppedAnswer)
	eq(t, stopped.Status, "STOPPED", "status")
	eq(t, f.head(), before, "head")
	eq(t, f.merging(), false, "merging")
	c := ConflictOf(f.cell())
	eq(t, c.BuilderStopped.Reason, why, "builder_stopped.reason")
	if c.Resolving != nil {
		t.Error("resolving still recorded")
	}
	for _, phrase := range []string{"by hand", "A person merges", "a person merges", "A person must merge", "a person must merge"} {
		if strings.Contains(stopped.Words(), phrase) {
			t.Errorf("%q in %q", phrase, stopped.Words())
		}
	}

	_, err = ResolveMain(f.open(), ResolveOptions{Again: true}, Hooks{})
	refused(t, err, "by-missing")
	_, err = ResolveMain(f.open(), ResolveOptions{Again: true, By: "Sam", Guidance: strings.Repeat("x", 4001)}, Hooks{})
	refused(t, err, "guidance-unusable")
	words := "Keep main's forever rule; the 7-day expiry moves to a flag."
	asked := resolve(t, f, ResolveOptions{Again: true, By: " Sam   Rivera ", Via: "floor", Guidance: words}, Hooks{}).(*AskedAnswer)
	eq(t, asked.Status, "ASKED", "status")
	eq(t, asked.By, "Sam Rivera", "by")
	eq(t, val(asked.Guidance), GuidanceFile, "guidance")
	c = ConflictOf(f.cell())
	if c.BuilderStopped != nil {
		t.Error("builder_stopped still recorded")
	}
	eq(t, c.AskedAgain.By, "Sam Rivera", "asked_again.by")
	eq(t, val(c.AskedAgain.Via), "floor", "asked_again.via")
	eq(t, c.AskedAgain.After, why, "asked_again.after")
	eq(t, c.AskedAgain.Guidance, GuidanceFile, "asked_again.guidance")
	data, err := os.ReadFile(filepath.Join(f.Dir, ".factory", "worktrees", ticket, GuidanceFile))
	if err != nil {
		t.Fatal(err)
	}
	contains(t, string(data), words)
	// The builder resolves it next, as at the first try.
	eq(t, resolve(t, f, ResolveOptions{}, Hooks{}).(*StartedAnswer).Status, "RESOLVING", "status")
}

func TestAPersonSaysTheyResolvedIt(t *testing.T) {
	t.Parallel()
	f, before, mainHead := conflictAtStart(t)
	// Not yet: said, not refused, and nothing recorded.
	notYet := resolve(t, f, ResolveOptions{PersonResolved: true, By: "Sam"}, Hooks{}).(*NotResolvedAnswer)
	eq(t, notYet.Status, "NOT_RESOLVED", "status")
	contains(t, notYet.Reason, "does not hold main")
	f.try("merge", "-q", mainHead)
	f.put(map[string]string{"app/greet.py": bothGreet})
	f.GitIn(f.work, "add", "-A")
	f.GitIn(f.work, "commit", "-q", "--no-edit")
	resolved := resolve(t, f, ResolveOptions{PersonResolved: true, By: "Sam", Via: "floor"}, Hooks{}).(*ResolvedAnswer)
	eq(t, resolved.By, "person", "by")
	eq(t, val(resolved.Name), "Sam", "name")
	contains(t, resolved.Next, "The build starts next")
	m := f.open().Record.MainMerges[0]
	eq(t, m.By, "person", "by")
	eq(t, val(m.BranchCommit), before, "branch_commit")
	var via string
	core.Decode(m.Rest[mergeVia], &via)
	eq(t, via, "floor", "via")
	eq(t, ResolutionOf(f.cell()).Name, "Sam", "main_resolution.name")
}

func TestAConflictAtReviseIsResolvedAndTheRevisionStartsFromIt(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "built")
	builtHead := f.head()
	mainHead := f.onMain("main work", map[string]string{"README.md": "# Sample\n\nmain side\n"})
	_, err := BringUpToDate(f.open(), AtRevise, 1, "/tmp/findings.md", "")
	refused(t, err, "main-conflict")
	resolve(t, f, ResolveOptions{}, Hooks{})
	f.put(map[string]string{"README.md": "# Sample\n\nAdmins can invite teammates.\n\nmain side\n"})
	done := resolve(t, f, ResolveOptions{Done: true}, Hooks{RunSuite: passing}).(*ResolvedAnswer)
	eq(t, done.Status, "RESOLVED", "status")
	eq(t, f.lastSubject(), "Merge main into feature/LOCAL-001 before revision 1 [LOCAL-001]", "commit message")
	eq(t, f.open().Record.Loop, 0, "resolving uses no round")
	resolved := resolvedOf(f.cell())
	if resolved == nil {
		t.Fatal("main_resolved not recorded")
	}
	if resolved.Findings == nil {
		t.Fatal("main_resolved has no findings")
	}
	eq(t, *resolved.Findings, "/tmp/findings.md", "findings kept for the revision")
	merge, err := BringUpToDate(f.open(), AtRevise, 1, "/tmp/findings.md", "")
	if err != nil {
		t.Fatal(err)
	}
	contains(t, MergeNote(merge), "The builder brought the branch up to date")
	eq(t, val(merge.MainCommit), mainHead, "main_commit")
	eq(t, val(merge.BranchCommit), builtHead, "branch_commit")
}

func TestTheMergeStationsConflictOnABuiltTicketMovesTheReportsHead(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "built")
	builtHead := f.head()
	mainHead := f.onMain("main work", map[string]string{"README.md": "# Sample\n\nmain side\n"})
	// As the merge station records it before landing.
	b := f.open()
	if err := setConflict(b, &Conflict{During: "revalidate", Main: "main", MainCommit: mainHead, MergeWith: mainHead, BranchCommit: builtHead,
		Files: []string{"README.md"}, Folder: f.work, At: b.Stamp()}); err != nil {
		t.Fatal(err)
	}
	resolve(t, f, ResolveOptions{}, Hooks{})
	f.put(map[string]string{"README.md": "# Sample\n\nAdmins can invite teammates.\n\nmain side\n"})
	done := resolve(t, f, ResolveOptions{Done: true}, Hooks{RunSuite: passing}).(*ResolvedAnswer)
	contains(t, done.Next, "verified and reviewed again")
	eq(t, f.lastSubject(), "Merge main into feature/LOCAL-001 before landing [LOCAL-001]", "commit message")
	var report buildReport
	if err := store.Read(filepath.Join(f.Dir, ".factory", "worktrees", ticket, "build-report.json"), &report); err != nil {
		t.Fatal(err)
	}
	eq(t, report.Head, f.head(), "build-report.json head")
	if resolvedOf(f.cell()) != nil {
		t.Error("main_resolved is only for a start or a revision")
	}
}

func TestTheConflictRecordsSurviveAReadAndAWrite(t *testing.T) {
	t.Parallel()
	raw := `{"during": "meeting", "main": "main", "main_commit": "abc", "merge_with": "def", "branch_commit": "123", "behind": null, ` +
		`"files": ["a.py"], "folder": "/x", "findings": null, "at": "2026-12-04T09:00:00+00:00", "landed_as": "xyz", ` +
		`"resolving": {"by": "builder", "started_at": "t", "main_commit": "def", "branch_commit": "123", "files": ["a.py"]}}`
	var c Conflict
	if err := store.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	data, err := store.Marshal(&c)
	if err != nil {
		t.Fatal(err)
	}
	var before, after map[string]any
	store.Unmarshal([]byte(raw), &before)
	store.Unmarshal(data, &after)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("lost in a read and a write:\n%v\n%v", before, after)
	}
}
