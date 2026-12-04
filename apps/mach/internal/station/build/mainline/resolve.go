package mainline

import (
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/store"
	"mach/internal/work"
)

// Hooks are what resolve-main needs from other parts of the build station; the commands supply them.
type Hooks struct {
	// RunSuite runs the project's test command (the whole suite) on the resolved merge in the build's working copy,
	// with the whole suite's time limit. 0.38.1: build.py run_command(cell, command, suite_limit(cell)) in resolve_done.
	RunSuite func(b *core.Build, command string) (*core.Result, error)
}

// What each source of a conflict with main was doing, for the merge commit's message (the station's usual words for
// bringing main in), and what happens once it is resolved.
var (
	resolvePurpose = map[string]string{"start": "before building", "renumber": "to renumber a spec main holds",
		"meeting": "after another copy of its slice landed first", "revalidate": "before landing", "between tasks": "between tasks"}
	resolveNext = map[string]string{
		"start":         "The build starts next, from this merge (" + core.Cmd + " start).",
		"between tasks": "The build carries on from this merge: " + core.Cmd + " next gives the next task.",
		"revise":        "The revision starts next, from this merge, with the same findings (" + core.Cmd + " revise).",
		"renumber":      "The ticket is verified and reviewed again against main as it now is; then the merge station carries on.",
		"meeting":       "The ticket is verified and reviewed again against main as it now is; then the merge station lands what it still changes.",
		"revalidate":    "The ticket is verified and reviewed again against main as it now is; then the merge station carries on."}
)

var (
	markerStart = regexp.MustCompile(`^<{7}(?: |$)`)
	markerEnd   = regexp.MustCompile(`^>{7}(?: |$)`)
	markerMid   = regexp.MustCompile(`^={7}$`)
	// A failing test as the common runners name it: unittest, pytest, go test, jest, TAP.
	failedTest = regexp.MustCompile(`(?m)^(?:FAIL|ERROR): .+|^FAILED [^(\n].*|^--- FAIL: .+|^[ \t]*✕ .+|^not ok .+`)
)

func nextAfter(during string) string {
	if s, ok := resolveNext[during]; ok {
		return s
	}
	return "The line names the next step."
}

// MergingCommit is the commit an unfinished merge in the build's working copy is bringing in; "" when none is under way.
func MergingCommit(b *core.Build) string {
	return b.GitOut(b.Work(), "rev-parse", "-q", "--verify", "MERGE_HEAD")
}

// FilesBetween are the files changed between two commits, renames as a deletion and an addition.
func FilesBetween(b *core.Build, older, newer string) []string {
	return lines(b.Git(b.Work(), "diff", "--name-only", "--no-renames", older, newer).Stdout)
}

// sides is, for each side of a merge, the files it changed since the two met.
type sides struct {
	Base, Head, Theirs string
	Ticket, Main       []string
}

func conflictSides(b *core.Build, headNow, theirs string) sides {
	s := sides{Base: b.GitOut(b.Work(), "merge-base", headNow, theirs), Head: headNow, Theirs: theirs}
	if s.Base != "" {
		s.Ticket, s.Main = FilesBetween(b, s.Base, headNow), FilesBetween(b, s.Base, theirs)
	}
	return s
}

func sideLog(b *core.Build, base, tip, name string) []string {
	return lines(b.Git(b.Work(), "log", "--oneline", "--no-decorate", "-n", "10", base+".."+tip, "--", name).Stdout)
}

func unmergedFiles(b *core.Build) []string {
	return lines(b.Git(b.Work(), "diff", "--name-only", "--diff-filter=U").Stdout)
}

// MarkerFiles are the files, of those named, that still hold conflict markers: a line starting <<<<<<<, or >>>>>>>,
// or (after a <<<<<<<) a line of seven = alone.
func MarkerFiles(b *core.Build, names []string) []string {
	var held []string
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(b.Work(), filepath.FromSlash(name)))
		if err != nil {
			continue
		}
		text := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
		inside := false
		for _, line := range strings.Split(text, "\n") {
			if markerStart.MatchString(line) {
				inside = true
				held = append(held, name)
				break
			}
			if markerEnd.MatchString(line) || inside && markerMid.MatchString(line) {
				held = append(held, name)
				break
			}
		}
	}
	return held
}

// ConflictFile is one file of a conflict as the builder reads it: whether it is still unmerged and each side's commits
// that changed it.
type ConflictFile struct {
	File          string   `json:"file"`
	StillUnmerged bool     `json:"still_unmerged"`
	MainChanged   []string `json:"main_changed"`
	TicketChanged []string `json:"ticket_changed"`
}

// ResolveOptions say what resolve-main is asked to do; none set starts (or resumes) the builder's resolution.
type ResolveOptions struct {
	Done           bool   // finish: check, test and commit the resolution
	Abort          bool   // back the merge out exactly
	Cannot         string // the builder's reason it cannot be resolved without changing what the spec asks
	Again          bool   // a person lets the builder try again (By, Via, Guidance)
	PersonResolved bool   // a person says they resolved it themself (By, Via)
	By             string
	Via            string // "terminal" (the default) or "floor"
	Guidance       string
}

// Answer is what resolve-main and update answer: words for a person, JSON for a program.
type Answer interface{ Words() string }

// ResolveMain is resolve-main: the builder resolves a conflict with main recorded in cell.json's main_conflict (by any
// of its sources). It uses none of the ticket's rounds and works when the ticket has none left. Refused under
// no-main-conflict, no-worktree, main-commit-missing, and each step's own codes. 0.38.1: build.py cmd_resolve_main.
func ResolveMain(b *core.Build, opts ResolveOptions, hooks Hooks) (Answer, error) {
	conflict := ConflictOf(b.Info)
	if conflict == nil {
		if opts.Again {
			return nil, refusal.Newf("no-main-conflict", "No conflict with the main branch is recorded for %s now, so there is nothing for the builder "+
				"to resolve; the line carries the ticket on from where it is.", b.ID)
		}
		return nil, refusal.Newf("no-main-conflict", "No conflict with the main branch is recorded for %s, so there is nothing to resolve.", b.ID).
			Then("The line names the next step.")
	}
	if b.Info.Isolation != "worktree" {
		return nil, refusal.Newf("no-worktree", "%s has no checkout of its own, so the builder cannot resolve a conflict with main in it.", b.ID)
	}
	main := conflict.Main
	if main == "" {
		main = MainName(b)
	}
	theirs := firstOf(conflict.MergeWith, conflict.MainCommit)
	if theirs == "" || !b.GitOK(b.Work(), "cat-file", "-e", theirs+"^{commit}") {
		named := short(theirs, 12)
		if named == "" {
			named = "none recorded"
		}
		return nil, refusal.Newf("main-commit-missing", "The %s commit the conflict was found with (%s) cannot be read in the ticket's checkout.", main, named).
			Then("The line brings the branch up to date again at its next build or revision step.")
	}
	via := opts.Via
	if via == "" {
		via = "terminal"
	}
	switch {
	case opts.Again:
		return resolveAgain(b, conflict, opts.By, via, opts.Guidance)
	case opts.PersonResolved:
		return AcceptPersonResolution(b, conflict, theirs, main, strings.Join(strings.Fields(opts.By), " "), via)
	case opts.Cannot != "":
		return resolveCannot(b, conflict, opts.Cannot, main)
	case opts.Abort:
		return resolveAbort(b, conflict, main)
	case opts.Done:
		return resolveDone(b, conflict, main, theirs, hooks)
	}
	return resolveStart(b, conflict, main, theirs)
}

// StartedAnswer is resolve-main's answer when the merge is under way and the conflict is the builder's.
type StartedAnswer struct {
	Status          string         `json:"status"` // "RESOLVING"
	Resumed         bool           `json:"resumed"`
	TicketID        string         `json:"ticket_id"`
	Workdir         string         `json:"workdir"`
	Branch          string         `json:"branch"`
	Main            string         `json:"main"`
	MainCommit      string         `json:"main_commit"`
	BranchCommit    string         `json:"branch_commit"`
	During          string         `json:"during"`
	Base            string         `json:"base"`
	Files           []ConflictFile `json:"files"`
	MainSideFiles   []string       `json:"main_side_files"`
	TicketSideFiles []string       `json:"ticket_side_files"`
	Rules           string         `json:"rules"`
	Finish          string         `json:"finish"`
	BackOut         string         `json:"back_out"`
	UsesARound      bool           `json:"uses_a_round"`
}

func (a *StartedAnswer) Words() string {
	var out strings.Builder
	verb := "Merging"
	if a.Resumed {
		verb = "Still merging"
	}
	fmt.Fprintf(&out, "%s %s (%s) into %s in %s. Conflicted files:\n", verb, a.Main, a.MainCommit, a.Branch, a.Workdir)
	for _, f := range a.Files {
		state := "resolved"
		if f.StillUnmerged {
			state = "unmerged"
		}
		fmt.Fprintf(&out, "  %s (%s)\n", f.File, state)
		for _, c := range f.MainChanged {
			fmt.Fprintf(&out, "    %s: %s\n", a.Main, c)
		}
		for _, c := range f.TicketChanged {
			fmt.Fprintf(&out, "    ticket: %s\n", c)
		}
	}
	fmt.Fprintf(&out, "%s\nFinish: %s\nBack out: %s\nThis uses no round.", a.Rules, a.Finish, a.BackOut)
	return out.String()
}

func resolveStart(b *core.Build, conflict *Conflict, main, theirs string) (Answer, error) {
	underWay := MergingCommit(b)
	headNow := b.Head()
	branch := Branch(b)
	if underWay != "" && underWay != theirs {
		return nil, refusal.Newf("other-merge", "Another merge is under way in %s (of %s), not the %s commit the conflict was found with (%s). Nothing was changed.",
			b.Work(), short(underWay, 12), main, short(theirs, 12)).Then(fmt.Sprintf("Back it out first: %s resolve-main %s --abort.", core.Cmd, b.ID))
	}
	resumed := underWay != "" && conflict.Resolving != nil
	if underWay == "" {
		if b.IsAncestor(theirs, "") {
			// A person already merged main in and resolved it: their commit is checked and recorded, and the ticket goes on.
			return AcceptPersonResolution(b, conflict, theirs, main, "", "")
		}
		if dirty := b.ChangedFiles(); len(dirty) > 0 {
			return nil, refusal.Newf("uncommitted-changes", "The ticket's checkout has uncommitted changes (%s), so the builder cannot start merging %s into it. "+
				"Nothing was changed.", strings.Join(head(dirty, 5), ", "), main).Then(fmt.Sprintf("The builder commits them with the step they belong to, or "+
				"backs them out, then runs %s resolve-main %s again.", core.Cmd, b.ID))
		}
		merged := b.Git(b.Work(), "merge", "--no-commit", "--no-ff", theirs)
		if MergingCommit(b) == "" {
			// A clean merge needs no resolving: it is committed the usual way, by the station that brings main in.
			b.Git(b.Work(), "merge", "--abort")
			if merged.OK() && len(b.ChangedFiles()) == 0 {
				return nil, refusal.Newf("already-up-to-date", "Merging %s (%s) into %s changes nothing now, so there is nothing to resolve.", main, short(theirs, 12), branch).
					Then("The line carries the ticket on from where it is.")
			}
			return nil, refusal.Newf("main-merge-failed", "git could not start merging %s into %s, so nothing was changed: %s", main, branch, said(merged.Stdout, merged.Stderr))
		}
		conflict.Resolving = &Resolving{By: "builder", StartedAt: b.Stamp(), MainCommit: theirs, BranchCommit: headNow, Files: head(unmergedFiles(b), 50)}
		if err := setConflict(b, conflict); err != nil {
			return nil, err
		}
		b.Gate("build.resolve-main", "pass", "", false, map[string]any{"started": true, "files": len(conflict.Resolving.Files)})
	}
	s := conflictSides(b, headNow, theirs)
	unmerged := unmergedFiles(b)
	var files []ConflictFile
	for _, name := range head(unique(append(slices.Clone(conflict.Files), unmerged...)), 50) {
		files = append(files, ConflictFile{File: name, StillUnmerged: slices.Contains(unmerged, name),
			MainChanged: sideLog(b, s.Base, theirs, name), TicketChanged: sideLog(b, s.Base, headNow, name)})
	}
	return &StartedAnswer{Status: "RESOLVING", Resumed: resumed, TicketID: b.ID, Workdir: b.Work(), Branch: branch, Main: main,
		MainCommit: short(theirs, 12), BranchCommit: short(headNow, 12), During: conflict.During, Base: s.Base, Files: files,
		MainSideFiles: head(s.Main, 100), TicketSideFiles: head(s.Ticket, 100),
		Rules: "Keep both sides' intent. Where the spec does not require otherwise, main's behaviour wins. Never delete the other side's work " +
			"to make the conflict go away. Never edit the slice spec. Run the tests. If it cannot be resolved without changing what the " +
			fmt.Sprintf("spec asks, stop: %s resolve-main %s --cannot \"<why>\".", core.Cmd, b.ID),
		Finish: fmt.Sprintf("%s resolve-main %s --done", core.Cmd, b.ID), BackOut: fmt.Sprintf("%s resolve-main %s --abort", core.Cmd, b.ID)}, nil
}

// BackedOutAnswer is resolve-main --abort's answer.
type BackedOutAnswer struct {
	Status   string   `json:"status"` // "BACKED_OUT"
	TicketID string   `json:"ticket_id"`
	Branch   string   `json:"branch"`
	Head     string   `json:"head"`
	Restored bool     `json:"restored"`
	LeftOver []string `json:"left_over"`
	Next     string   `json:"next"`
}

func (a *BackedOutAnswer) Words() string {
	s := fmt.Sprintf("Backed out: %s is at %s.", a.Branch, a.Head)
	if len(a.LeftOver) > 0 {
		s += " Files left changed: " + strings.Join(a.LeftOver, ", ") + "."
	}
	return s + " " + a.Next
}

func resolveAbort(b *core.Build, conflict *Conflict, main string) (Answer, error) {
	before := conflict.BranchCommit
	if conflict.Resolving != nil && conflict.Resolving.BranchCommit != "" {
		before = conflict.Resolving.BranchCommit
	}
	if MergingCommit(b) != "" {
		if done := b.Git(b.Work(), "merge", "--abort"); !done.OK() {
			return nil, refusal.Newf("abort-failed", "git could not back out the merge of %s: %s", main, said(done.Stdout, done.Stderr))
		}
	}
	headNow := b.Head()
	conflict.Resolving = nil
	if err := setConflict(b, conflict); err != nil {
		return nil, err
	}
	b.Gate("build.resolve-main", "pass", "backed-out", false, map[string]any{"backed_out": true})
	return &BackedOutAnswer{Status: "BACKED_OUT", TicketID: b.ID, Branch: Branch(b), Head: short(headNow, 12), Restored: before == "" || headNow == before,
		LeftOver: head(b.ChangedFiles(), 20),
		Next: fmt.Sprintf("The branch is as it was before the merge of %s started. The conflict is still recorded: %s resolve-main %s starts it again.",
			main, core.Cmd, b.ID)}, nil
}

// StoppedAnswer is resolve-main --cannot's answer: the ticket stops for a person.
type StoppedAnswer struct {
	Status   string `json:"status"` // "STOPPED"
	TicketID string `json:"ticket_id"`
	Reason   string `json:"reason"`
	Next     string `json:"next"`
}

func (a *StoppedAnswer) Words() string { return "Stopped: " + a.Reason + " " + a.Next }

func resolveCannot(b *core.Build, conflict *Conflict, why, main string) (Answer, error) {
	why = firstRunes(strings.Join(strings.Fields(why), " "), 2000)
	if why == "" {
		return nil, refusal.New("reason-missing", "Say why the conflict cannot be resolved without changing what the spec asks: --cannot \"<why>\".")
	}
	if MergingCommit(b) != "" {
		b.Git(b.Work(), "merge", "--abort")
	}
	conflict.Resolving = nil
	conflict.BuilderStopped = &Stopped{Reason: why, At: b.Stamp()}
	if err := setConflict(b, conflict); err != nil {
		return nil, err
	}
	b.Gate("build.resolve-main", "refuse", "needs-the-spec-changed", false, map[string]any{"builder_stopped": true})
	return &StoppedAnswer{Status: "STOPPED", TicketID: b.ID, Reason: why,
		Next: fmt.Sprintf("The merge of %s is backed out and the branch is as it was. The ticket stops for a person with this reason: they can have it "+
			"planned again, or let the builder try again.", main)}, nil
}

// AskedAnswer is resolve-main --again's answer: the builder resolves it next.
type AskedAnswer struct {
	Status   string  `json:"status"` // "ASKED"
	TicketID string  `json:"ticket_id"`
	By       string  `json:"by"`
	Via      string  `json:"via"`
	Guidance *string `json:"guidance"`
	Next     string  `json:"next"`
}

func (a *AskedAnswer) Words() string { return a.By + " lets the builder try again. " + a.Next }

// GuidanceFile is the file in the ticket's folder that keeps a person's words for the builder's next try.
const GuidanceFile = "resolve-main-guidance.md"

func resolveAgain(b *core.Build, conflict *Conflict, by, via, guidance string) (Answer, error) {
	name := strings.Join(strings.Fields(by), " ")
	if name == "" {
		return nil, refusal.New("by-missing", "--again is a person's word: give their name with --by.")
	}
	words := strings.TrimSpace(guidance)
	if strings.ContainsRune(words, 0) || len([]rune(words)) > 4000 {
		return nil, refusal.New("guidance-unusable", "The guidance must be plain text of at most 4000 characters.")
	}
	asked := &Asked{By: name, Via: &via, At: b.Stamp()}
	if conflict.BuilderStopped != nil {
		asked.After = conflict.BuilderStopped.Reason
	}
	conflict.BuilderStopped = nil
	if words != "" {
		// Kept as the person's words, in their own file, as carry-on keeps its guidance; the builder reads it with its own
		// earlier reason.
		text := fmt.Sprintf("# What %s said about resolving the conflict with main\n\n%s\n", name, words)
		if err := store.WriteFile(b.File(GuidanceFile), []byte(text), 0o644); err != nil {
			return nil, err
		}
		asked.Guidance = GuidanceFile
	}
	conflict.AskedAgain = asked
	if err := setConflict(b, conflict); err != nil {
		return nil, err
	}
	var file *string
	if asked.Guidance != "" {
		file = &asked.Guidance
	}
	return &AskedAnswer{Status: "ASKED", TicketID: b.ID, By: name, Via: via, Guidance: file,
		Next: fmt.Sprintf("The builder resolves the conflict with main next: %s resolve-main %s. It uses none of the ticket's rounds.", core.Cmd, b.ID)}, nil
}

// ResolvedAnswer is resolve-main's answer once the conflict is resolved, by the builder (--done) or by a person.
type ResolvedAnswer struct {
	Status         string      `json:"status"` // "RESOLVED"
	TicketID       string      `json:"ticket_id"`
	By             string      `json:"by,omitzero"` // "person" for a person's resolution
	Name           *string     `json:"name,omitzero"`
	MergeCommit    string      `json:"merge_commit"`
	Files          []string    `json:"files,omitzero"`
	ExtraFiles     []string    `json:"extra_files,omitzero"`
	ExtraFilesNote string      `json:"extra_files_note,omitzero"`
	Tests          *TestsAfter `json:"tests,omitzero"`
	UsesARound     bool        `json:"uses_a_round"`
	Next           string      `json:"next"`
}

func (a *ResolvedAnswer) Words() string {
	who := "The builder"
	if a.By == "person" {
		who = "A person"
	}
	s := fmt.Sprintf("%s resolved the conflict with main (merge commit %s). It used no round.", who, a.MergeCommit)
	if a.ExtraFilesNote != "" {
		s += " " + a.ExtraFilesNote
	}
	return s + " " + a.Next
}

func resolveDone(b *core.Build, conflict *Conflict, main, theirs string, hooks Hooks) (Answer, error) {
	underWay := MergingCommit(b)
	if conflict.Resolving == nil || underWay == "" {
		return nil, refusal.Newf("not-resolving", "No resolution of the conflict with %s is under way in %s.", main, b.Work()).
			Then(fmt.Sprintf("Start it with %s resolve-main %s.", core.Cmd, b.ID))
	}
	if underWay != theirs {
		return nil, refusal.Newf("other-merge", "The merge under way in %s is of %s, not the %s commit the conflict was found with (%s). Nothing was committed.",
			b.Work(), short(underWay, 12), main, short(theirs, 12)).Then(fmt.Sprintf("Back it out: %s resolve-main %s --abort.", core.Cmd, b.ID))
	}
	headNow := b.Head()
	branch := Branch(b)
	again := fmt.Sprintf("then run %s resolve-main %s --done again. Nothing was committed.", core.Cmd, b.ID)
	// Every file the merge touched, staged or not: none may still hold a conflict marker. Only then is the result staged
	// (the builder runs no git command), and nothing may be left unmerged.
	touched := lines(b.Git(b.Work(), "diff", "--name-only", "--no-renames", "HEAD").Stdout)
	untracked := lines(b.Git(b.Work(), "ls-files", "--others", "--exclude-standard").Stdout)
	names := unique(slices.Concat(conflict.Resolving.Files, unmergedFiles(b), touched, untracked))
	if held := MarkerFiles(b, names); len(held) > 0 {
		return nil, refusal.Newf("conflict-markers", "Conflict markers are still in %s.", strings.Join(head(held, 10), ", ")).Then("Resolve them, " + again)
	}
	b.Git(b.Work(), "add", "-A")
	if unmerged := unmergedFiles(b); len(unmerged) > 0 {
		return nil, refusal.Newf("still-unmerged", "%d file(s) are still unresolved: %s.", len(unmerged), strings.Join(head(unmerged, 10), ", ")).
			Then("Resolve each one, " + again)
	}
	if !SpecUnchanged(b) {
		return nil, refusal.Newf("spec-changed", "The merge as it stands changes the slice spec (%s), and the builder never edits the spec.", work.Val(b.Info.SpecPath)).
			Then(fmt.Sprintf("Put the spec back as it is on %s, or, if the conflict cannot be resolved without changing what the spec asks, stop: "+
				"%s resolve-main %s --cannot \"<why>\". Nothing was committed.", branch, core.Cmd, b.ID))
	}
	s := conflictSides(b, headNow, theirs)
	// Fitting the two sides together may need a file neither changed: allowed, recorded and named for the verifier and
	// the reviewers.
	extra := []string{}
	if s.Base != "" {
		for _, name := range lines(b.Git(b.Work(), "diff", "--cached", "--name-only", "--no-renames", s.Base).Stdout) {
			if !slices.Contains(s.Ticket, name) && !slices.Contains(s.Main, name) {
				extra = append(extra, name)
			}
		}
	}
	slices.Sort(extra)
	command := val(b.Record.TestCmd)
	if command == "" {
		command = b.FindCommand("test", "")
	}
	if command == "" {
		return nil, refusal.Newf("no-test-command", "No test command is known for %s, so the resolved merge cannot be tested and is not committed.", b.ID).
			Then(core.SetCommandsHint(b.ID))
	}
	if hooks.RunSuite == nil {
		return nil, refusal.New("not-joined", "The build station's test runner is not joined to resolve-main in this program.")
	}
	ran, err := hooks.RunSuite(b, command)
	if err != nil {
		return nil, err
	}
	tests := &TestsAfter{Passed: ran.Passed, ExitCode: ran.ExitCode, Seconds: ran.Seconds, Command: ran.Command}
	if !ran.Passed {
		b.Gate("build.resolve-main", "refuse", "tests-fail", false, map[string]any{"tests_passed": false})
		failing := ""
		if found := failedTest.FindAllString(ran.OutputTail, 10); len(found) > 0 {
			for i := range found {
				found[i] = strings.TrimSpace(found[i])
			}
			failing = ". Failing: " + strings.Join(found, "; ")
		}
		return nil, refusal.Newf("tests-fail", "The tests fail on the resolved merge (%s), so it is not committed%s.", command, failing).
			Then(fmt.Sprintf("Fix the resolution so both sides' tests pass, then run %s resolve-main %s --done again.\n%s", core.Cmd, b.ID, ran.OutputTail))
	}
	during := conflict.During
	if during == "" {
		during = AtStart
	}
	loop := b.Record.Loop
	if conflict.Loop != nil {
		loop = *conflict.Loop
	}
	purpose, known := resolvePurpose[during]
	if during == AtRevise {
		purpose = fmt.Sprintf("before revision %d", loop)
	} else if !known {
		purpose = "before building"
	}
	if done := b.Git(b.Work(), "commit", "-q", "--no-edit", "-m", fmt.Sprintf("Merge %s into %s %s [%s]", main, branch, purpose, b.ID)); !done.OK() {
		return nil, refusal.Newf("main-merge-failed", "git could not commit the resolved merge of %s; nothing was committed: %s", main, said(done.Stdout, done.Stderr))
	}
	mergeCommit := b.Head()
	files := conflict.Resolving.Files
	if len(files) == 0 {
		files = conflict.Files
	}
	files = append([]string{}, head(files, 50)...)
	extra = head(extra, 50)
	record := core.MainMerge{When: during, Loop: loop, By: "builder", Main: main, MainCommit: strp(theirs), BranchCommit: strp(headNow),
		MergeCommit: mergeCommit, Behind: conflict.Behind, At: b.Stamp()}
	setRest(&record, mergeFiles, files)
	setRest(&record, mergeExtraFiles, extra)
	setRest(&record, mergeTestsAfter, tests)
	setRest(&record, mergeStartedAt, conflict.Resolving.StartedAt)
	if err := RecordResolution(b, conflict, record); err != nil {
		return nil, err
	}
	b.Gate("build.resolve-main", "pass", "", false, map[string]any{"resolved_by_builder": true, "synced_with_main": true, "files": len(files),
		"extra_files": len(extra), "tests_passed": true})
	answer := &ResolvedAnswer{Status: "RESOLVED", TicketID: b.ID, MergeCommit: short(mergeCommit, 12), Files: files, ExtraFiles: extra, Tests: tests,
		Next: nextAfter(during)}
	if len(extra) > 0 {
		answer.ExtraFilesNote = fmt.Sprintf("Besides the conflicted files, the resolution changed %s, which neither %s nor this ticket had changed. "+
			"They are named in the build report for the verifier and the reviewers.", strings.Join(head(extra, 10), ", "), main)
	}
	return answer, nil
}

// RecordResolution records a conflict with main resolved (by the builder, or by a person) in build.json and cell.json,
// and the ticket goes on as after any merge of main. A start or revision that found it takes it as its own merge
// (main_resolved); between tasks, a person's merge makes the whole suite due at the next judged step; for the merge
// station's conflicts on a built ticket, the build report's head moves to the merge. 0.38.1: build.py record_resolution.
func RecordResolution(b *core.Build, conflict *Conflict, record core.MainMerge) error {
	b.Record.MainMerges = append(b.Record.MainMerges, record)
	if err := b.Save(); err != nil {
		return err
	}
	resolution := Resolution{When: record.When, By: record.By, Main: record.Main, MainCommit: record.MainCommit, BranchCommit: record.BranchCommit,
		MergeCommit: record.MergeCommit, Files: restStrings(&record, mergeFiles), At: record.At}
	core.Decode(restValue(&record, mergeName), &resolution.Name)
	if raw := restValue(&record, mergeExtraFiles); raw != nil {
		resolution.ExtraFiles = []string{}
		core.Decode(raw, &resolution.ExtraFiles)
	}
	if raw := restValue(&record, mergeTestsAfter); raw != nil {
		resolution.TestsAfter = &TestsAfter{}
		core.Decode(raw, resolution.TestsAfter)
	}
	switch record.When {
	case AtStart, AtRevise:
	case BetweenTasks:
		// The build carries on from the merge. The builder's --done ran the whole suite on it; a person's merge was not
		// tested by the station, so the whole suite runs at the next green or done step.
		if record.By != "builder" {
			MarkWholeSuiteDue(b, &record)
			if err := b.Save(); err != nil {
				return err
			}
		}
	default:
		if b.Info.Stage == work.Built {
			if err := moveReportHead(b, record); err != nil {
				return err
			}
		}
	}
	return b.UpdateInfo(func(c *work.Cell) error {
		if err := c.SetExtra(conflictKey, nil); err != nil {
			return err
		}
		if err := setRecord(c, resolutionKey, resolution); err != nil {
			return err
		}
		if record.When == AtStart || record.When == AtRevise {
			// The start or the revision that found the conflict runs next and takes this merge as its own (BringUpToDate).
			resolved := record
			resolved.Rest = cloneRest(record.Rest)
			setRest(&resolved, mergeFindings, conflict.Findings)
			return setRecord(c, resolvedKey, resolved)
		}
		return nil
	})
}

// buildReport is the part of build-report.json a resolution changes: its head, and its list of merges of main.
type buildReport struct {
	Head       string        `json:"head"`
	MainMerges *reportMerges `json:"main_merges,omitzero"`
	Rest       store.Rest    `json:"-"`
}

type reportMerges struct {
	Merges []jsontext.Value `json:"merges"`
	Rest   store.Rest       `json:"-"`
}

func moveReportHead(b *core.Build, record core.MainMerge) error {
	path := b.File("build-report.json")
	var report buildReport
	if found, err := store.ReadOr(path, &report); err != nil || !found {
		return nil // no report to move; one that cannot be read is left for finish to write again
	}
	report.Head = record.MergeCommit
	if report.MainMerges != nil {
		entry, err := raw(record)
		if err != nil {
			return err
		}
		report.MainMerges.Merges = append(report.MainMerges.Merges, entry)
	}
	return store.Write(path, report)
}

// PersonResolutionProblem is why a person's own resolution of the conflict cannot be taken yet, in one plain sentence;
// "" when it can. 0.38.1: build.py person_resolution_problem.
func PersonResolutionProblem(b *core.Build, conflict *Conflict, theirs, main string) string {
	if MergingCommit(b) != "" {
		return fmt.Sprintf("A merge of %s is still under way in the ticket's checkout, so it is not resolved yet.", main)
	}
	if !b.IsAncestor(theirs, "") {
		return fmt.Sprintf("The ticket's branch does not hold %s (%s) yet, so the conflict is not resolved there.", main, short(theirs, 12))
	}
	if dirty := b.ChangedFiles(); len(dirty) > 0 {
		return fmt.Sprintf("The ticket's checkout has uncommitted changes (%s), so the resolution is not committed yet.", strings.Join(head(dirty, 5), ", "))
	}
	var changed []string
	if before := conflict.BranchCommit; before != "" && b.IsAncestor(before, "") {
		changed = FilesBetween(b, before, "HEAD")
	}
	if held := MarkerFiles(b, changed); len(held) > 0 {
		return fmt.Sprintf("Conflict markers are still in %s on the ticket's branch.", strings.Join(head(held, 10), ", "))
	}
	if !SpecUnchanged(b) {
		return fmt.Sprintf("The resolution on the ticket's branch changes the slice spec (%s), which only planning changes.", work.Val(b.Info.SpecPath))
	}
	return ""
}

// NotResolvedAnswer is the answer when a person's resolution cannot be taken yet: said, never refused, since the
// builder can still resolve it.
type NotResolvedAnswer struct {
	Status   string `json:"status"` // "NOT_RESOLVED"
	TicketID string `json:"ticket_id"`
	Reason   string `json:"reason"`
	Next     string `json:"next"`
}

func (a *NotResolvedAnswer) Words() string { return a.Reason + " " + a.Next }

// AcceptPersonResolution takes a person's own resolution of the conflict (the option "I resolved it: carry on", or a
// commit the builder's step finds already on the branch): checked, then recorded as a person's. name "" is no name
// given; via is kept only with a name. 0.38.1: build.py accept_person_resolution.
func AcceptPersonResolution(b *core.Build, conflict *Conflict, theirs, main, name, via string) (Answer, error) {
	if problem := PersonResolutionProblem(b, conflict, theirs, main); problem != "" {
		return &NotResolvedAnswer{Status: "NOT_RESOLVED", TicketID: b.ID, Reason: problem,
			Next: fmt.Sprintf("Nothing was recorded. Let the builder resolve it: mach decide do %s resolve-main.", b.ID)}, nil
	}
	headNow := b.Head()
	during := conflict.During
	if during == "" {
		during = AtStart
	}
	loop := b.Record.Loop
	if conflict.Loop != nil {
		loop = *conflict.Loop
	}
	var before *string
	if conflict.BranchCommit != "" {
		before = strp(conflict.BranchCommit)
	}
	record := core.MainMerge{When: during, Loop: loop, By: "person", Main: main, MainCommit: strp(theirs), BranchCommit: before, MergeCommit: headNow,
		Behind: conflict.Behind, At: b.Stamp()}
	if name != "" {
		setRest(&record, mergeName, name)
		if via != "" {
			setRest(&record, mergeVia, via)
		}
	}
	setRest(&record, mergeFiles, append([]string{}, head(conflict.Files, 50)...))
	if err := RecordResolution(b, conflict, record); err != nil {
		return nil, err
	}
	b.Gate("build.resolve-main", "pass", "", false, map[string]any{"resolved_by_person": true, "synced_with_main": true})
	var named *string
	if name != "" {
		named = &name
	}
	return &ResolvedAnswer{Status: "RESOLVED", TicketID: b.ID, By: "person", Name: named, MergeCommit: short(headNow, 12), Next: nextAfter(during)}, nil
}

// MarkWholeSuiteDue makes the next green or done step run the whole suite after main was brought in between tasks:
// the ticket's tests alone cannot say whether what main brought still fits. 0.38.1: build.py mark_whole_suite_due.
func MarkWholeSuiteDue(b *core.Build, merge *core.MainMerge) {
	if merge.MergeCommit != "" {
		b.Record.Whole().AfterMain = core.Raw(merge.MergeCommit)
	} else {
		b.Record.Whole().AfterMain = core.Raw(true)
	}
}

func unique(items []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range items {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func cloneRest(rest store.Rest) store.Rest {
	out := store.Rest{}
	for k, v := range rest {
		out[k] = v
	}
	return out
}
