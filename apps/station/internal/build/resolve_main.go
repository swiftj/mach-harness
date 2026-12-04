package build

// build.py's "resolving a conflict with main": resolve-main and the record of a resolution, by the builder or by a person.

import (
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/station/internal/pyjson"
)

// ResolvePurpose is RESOLVE_PURPOSE: what each source of a conflict with main was doing, for the merge commit's message.
var ResolvePurpose = map[string]string{"start": "before building", "renumber": "to renumber a spec main holds",
	"meeting": "after another copy of its slice landed first", "revalidate": "before landing", "between tasks": "between tasks"}

// ResolveNext is RESOLVE_NEXT: what happens next after a resolution, by the source of the conflict.
var ResolveNext = map[string]string{"start": "The build starts next, from this merge (build.py start).",
	"between tasks": "The build carries on from this merge: build.py next gives the next task.",
	"revise":        "The revision starts next, from this merge, with the same findings (build.py revise).",
	"renumber":      "The ticket is verified and reviewed again against main as it now is; then the merge station carries on.",
	"meeting":       "The ticket is verified and reviewed again against main as it now is; then the merge station lands what it still changes.",
	"revalidate":    "The ticket is verified and reviewed again against main as it now is; then the merge station carries on."}

// MARKER_START_RE, MARKER_END_RE and MARKER_MID_RE (.match on one line, which holds no line break).
var (
	MarkerStartRe = regexp.MustCompile(`\A<{7}(?: |\z)`)
	MarkerEndRe   = regexp.MustCompile(`\A>{7}(?: |\z)`)
	MarkerMidRe   = regexp.MustCompile(`\A={7}\z`)
)

// FailedTestRe is FAILED_TEST_RE (re.MULTILINE, findall). Python's `^FAILED (?!\().+` is written `^FAILED [^(\n].*`: the
// look-ahead only refuses a "(" as the first character of what `.+` takes, and `.` never takes a line break. Python's
// Unicode \s (which takes line breaks too) is S.
var FailedTestRe = regexp.MustCompile(`(?m)^(?:FAIL|ERROR): .+|^FAILED [^(\n].*|^--- FAIL: .+|^` + S + `*✕ .+|^not ok .+`)

// MergingCommit is merging_commit(cell): the commit an unfinished merge in the ticket's checkout is bringing in, or "" (None).
func MergingCommit(cell *Cell) string {
	found := Git(cell.Work(), "rev-parse", "-q", "--verify", "MERGE_HEAD")
	if found.ReturnCode != 0 {
		return ""
	}
	return pyjson.Strip(found.Stdout)
}

// FilesBetween is files_between(cell, older, newer).
func FilesBetween(cell *Cell, older, newer string) []string {
	return bLines(Git(cell.Work(), "diff", "--name-only", "--no-renames", older, newer).Stdout)
}

// ConflictSides is conflict_sides(cell, head, theirs): {"base", "ticket": its files, "main": main's files}.
func ConflictSides(cell *Cell, head, theirs string) *pyjson.Map {
	base := pyjson.Strip(Git(cell.Work(), "merge-base", head, theirs).Stdout)
	ticket, main := []string{}, []string{}
	if base != "" {
		ticket = FilesBetween(cell, base, head)
		main = FilesBetween(cell, base, theirs)
	}
	return pyjson.M("base", base, "ticket", bAnyList(ticket), "main", bAnyList(main))
}

// SideLog is side_log(cell, base, tip, name).
func SideLog(cell *Cell, base, tip, name string) []string {
	return bLines(Git(cell.Work(), "log", "--oneline", "--no-decorate", "-n", "10", base+".."+tip, "--", name).Stdout)
}

// MarkerFiles is marker_files(cell, names): the files that still hold conflict markers.
func MarkerFiles(cell *Cell, names []string) []string {
	held := []string{}
	for _, name := range names {
		path := pyjson.Join(cell.Work(), name)
		text := ""
		if pyjson.IsFile(path) {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			text = pyjson.UniversalNewlines(pyjson.DecodeReplace(data))
		}
		inside := false
		for _, line := range pyjson.Splitlines(text) {
			if MarkerStartRe.MatchString(line) {
				inside = true
				held = append(held, name)
				break
			}
			if MarkerEndRe.MatchString(line) || (inside && MarkerMidRe.MatchString(line)) {
				held = append(held, name)
				break
			}
		}
	}
	return held
}

// ResolveReport is resolve_report(cell, conflict, head, theirs): each conflicted file, what each side did to it.
func ResolveReport(cell *Cell, conflict *pyjson.Map, head, theirs string) *pyjson.Map {
	sides := ConflictSides(cell, head, theirs)
	base := pyjson.PyStr(sides.Get("base"))
	unmerged := bLines(Git(cell.Work(), "diff", "--name-only", "--diff-filter=U").Stdout)
	files := []any{}
	for _, item := range bHead(bFromKeys(append(pyList(conflict.Get("files")), bAnyList(unmerged)...)), 50) {
		name := pyjson.PyStr(item)
		files = append(files, pyjson.M("file", item, "still_unmerged", containsValue(bAnyList(unmerged), item),
			"main_changed", bAnyList(SideLog(cell, base, theirs, name)), "ticket_changed", bAnyList(SideLog(cell, base, head, name))))
	}
	return pyjson.M("base", base, "files", files, "main_side_files", bHead(pyjson.List(sides.Get("main")), 100),
		"ticket_side_files", bHead(pyjson.List(sides.Get("ticket")), 100))
}

// CmdResolveMain is cmd_resolve_main: the builder resolves a conflict with main (start or resume the merge, --done, --abort,
// --cannot, --again, --person-resolved). It uses none of the ticket's rounds.
func CmdResolveMain(cell *Cell, args *Args) (int, error) {
	conflict := pyjson.Dict(cell.Info.Get("main_conflict"))
	if conflict == nil {
		if args.Again {
			return 0, Refuse("No conflict with the main branch is recorded for "+cell.TicketID+" now, so there is nothing for the builder to "+
				"resolve; the line carries the ticket on from where it is.", "no-main-conflict")
		}
		return 0, Refuse("No conflict with the main branch is recorded for "+cell.TicketID+", so there is nothing to resolve. The line names "+
			"the next step.", "no-main-conflict")
	}
	if !pyjson.Equal(cell.Info.Get("isolation"), "worktree") {
		return 0, Refuse(cell.TicketID+" has no checkout of its own, so the builder cannot resolve a conflict with main in it.", "no-worktree")
	}
	var main string
	if m := conflict.Get("main"); pyjson.Truthy(m) {
		main = pyjson.PyStr(m)
	} else {
		main = MainName(cell)
	}
	branch := pyjson.PyStr(bFirstTruthy(cell.Info.Get("branch"), "feature/"+cell.TicketID))
	theirs := pyjson.PyStr(bFirstTruthy(conflict.Get("merge_with"), conflict.Get("main_commit"), ""))
	if theirs == "" || Git(cell.Work(), "cat-file", "-e", theirs+"^{commit}").ReturnCode != 0 {
		shown := bFirst(theirs, 12)
		if shown == "" {
			shown = "none recorded"
		}
		return 0, Refuse("The "+main+" commit the conflict was found with ("+shown+") cannot be read in the ticket's "+
			"checkout. The line brings the branch up to date again at its next build or revision step.", "main-commit-missing")
	}
	if args.Again {
		return ResolveAgain(cell, conflict, args)
	}
	if args.PersonResolved {
		return AcceptPersonResolution(cell, conflict, theirs, main, strings.Join(pyjson.Split(Str(args.By)), " "), args.Via)
	}
	if Given(args.Cannot) {
		return ResolveCannot(cell, conflict, *args.Cannot, main)
	}
	if args.Abort {
		return ResolveAbort(cell, conflict, main, branch)
	}
	if args.Done {
		return ResolveDone(cell, conflict, main, branch, theirs)
	}
	return ResolveStart(cell, conflict, main, branch, theirs)
}

// ResolveStart is resolve_start: start (or resume) the merge of main and leave the conflict for the builder.
func ResolveStart(cell *Cell, conflict *pyjson.Map, main, branch, theirs string) (int, error) {
	underWay := MergingCommit(cell)
	resolving := pyjson.Dict(conflict.Get("resolving"))
	head := pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout)
	if underWay != "" && underWay != theirs {
		return 0, Refuse("Another merge is under way in "+cell.Work()+" (of "+bFirst(underWay, 12)+"), not the "+main+" commit the conflict was found with "+
			"("+bFirst(theirs, 12)+"). Nothing was changed. Back it out first: build.py resolve-main "+cell.TicketID+" --abort.", "other-merge")
	}
	resumed := underWay != "" && pyjson.Truthy(resolving)
	if underWay == "" {
		if isAncestor(cell, theirs) {
			// A person already merged main in and resolved it: their commit is checked and recorded, and the ticket goes on.
			return AcceptPersonResolution(cell, conflict, theirs, main, "", "")
		}
		if dirty := needChangedFiles(cell); len(dirty) > 0 {
			return 0, Refuse("The ticket's checkout has uncommitted changes ("+strings.Join(bHead(dirty, 5), ", ")+"), so the builder cannot start merging "+main+" "+
				"into it. Nothing was changed. The builder commits them with the step they belong to, or backs them out, then "+
				"runs build.py resolve-main "+cell.TicketID+" again.", "uncommitted-changes")
		}
		merged := Git(cell.Work(), "merge", "--no-commit", "--no-ff", theirs)
		if MergingCommit(cell) == "" {
			// A clean merge needs no resolving: it is committed the usual way, by the station that brings main in.
			Git(cell.Work(), "merge", "--abort")
			if merged.ReturnCode == 0 && len(needChangedFiles(cell)) == 0 {
				return 0, Refuse("Merging "+main+" ("+bFirst(theirs, 12)+") into "+branch+" changes nothing now, so there is nothing to resolve. The line "+
					"carries the ticket on from where it is.", "already-up-to-date")
			}
			return 0, Refuse("git could not start merging "+main+" into "+branch+", so nothing was changed: "+bLast(bSaid(merged), 600), "main-merge-failed")
		}
		files := bHead(bLines(Git(cell.Work(), "diff", "--name-only", "--diff-filter=U").Stdout), 50)
		resolving = pyjson.M("by", "builder", "started_at", NowISO(), "main_commit", theirs, "branch_commit", head, "files", bAnyList(files))
		conflict.Set("resolving", resolving)
		cell.Info.Set("main_conflict", conflict)
		if err := cell.SaveInfo(); err != nil {
			return 0, err
		}
		count := len(files)
		Telemetry(cell.Root, "gate.evaluated", "build", func() any {
			return pyjson.M("gate", "build.resolve-main", "outcome", "pass", "reason_code", nil, "overridden_by_reason", false, "started", true, "files", count)
		})
	}
	report := ResolveReport(cell, conflict, head, theirs)
	answer := pyjson.M("status", "RESOLVING", "resumed", resumed, "ticket_id", cell.TicketID, "workdir", cell.Work(), "branch", branch, "main", main,
		"main_commit", bFirst(theirs, 12), "branch_commit", bFirst(head, 12), "during", conflict.Get("during"))
	answer.Update(report)
	answer.Update(pyjson.M(
		"rules", "Keep both sides' intent. Where the spec does not require otherwise, main's behaviour wins. Never delete the other side's work "+
			"to make the conflict go away. Never edit the slice spec. Run the tests. If it cannot be resolved without changing what the "+
			"spec asks, stop: build.py resolve-main "+cell.TicketID+" --cannot \"<why>\".",
		"finish", "build.py resolve-main "+cell.TicketID+" --done",
		"back_out", "build.py resolve-main "+cell.TicketID+" --abort",
		"uses_a_round", false))
	Answer(answer, false)
	return 0, nil
}

// ResolveAbort is resolve_abort: back the merge out exactly; the conflict stays recorded.
func ResolveAbort(cell *Cell, conflict *pyjson.Map, main, branch string) (int, error) {
	resolving := pyjson.Dict(conflict.Get("resolving"))
	if resolving == nil {
		resolving = pyjson.NewMap()
	}
	before := pyjson.PyStr(bFirstTruthy(resolving.Get("branch_commit"), conflict.Get("branch_commit"), ""))
	if MergingCommit(cell) != "" {
		done := Git(cell.Work(), "merge", "--abort")
		if done.ReturnCode != 0 {
			return 0, Refuse("git could not back out the merge of "+main+": "+bLast(bSaid(done), 600), "abort-failed")
		}
	}
	head := pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout)
	conflict.Pop("resolving")
	cell.Info.Set("main_conflict", conflict)
	if err := cell.SaveInfo(); err != nil {
		return 0, err
	}
	left := needChangedFiles(cell)
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		return pyjson.M("gate", "build.resolve-main", "outcome", "pass", "reason_code", "backed-out", "overridden_by_reason", false, "backed_out", true)
	})
	Answer(pyjson.M("status", "BACKED_OUT", "ticket_id", cell.TicketID, "branch", branch, "head", bFirst(head, 12),
		"restored", before == "" || head == before, "left_over", bAnyList(bHead(left, 20)),
		"next", "The branch is as it was before the merge of "+main+" started. The conflict is still recorded: build.py resolve-main "+
			cell.TicketID+" starts it again."), false)
	return 0, nil
}

// ResolveCannot is resolve_cannot: the builder says why the conflict cannot be resolved without changing what the spec asks.
func ResolveCannot(cell *Cell, conflict *pyjson.Map, why, main string) (int, error) {
	why = bFirst(strings.Join(pyjson.Split(why), " "), 2000)
	if why == "" {
		return 0, Refuse("Say why the conflict cannot be resolved without changing what the spec asks: --cannot \"<why>\".", "reason-missing")
	}
	if MergingCommit(cell) != "" {
		Git(cell.Work(), "merge", "--abort")
	}
	conflict.Pop("resolving")
	conflict.Set("builder_stopped", pyjson.M("reason", why, "at", NowISO()))
	cell.Info.Set("main_conflict", conflict)
	if err := cell.SaveInfo(); err != nil {
		return 0, err
	}
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		return pyjson.M("gate", "build.resolve-main", "outcome", "refuse", "reason_code", "needs-the-spec-changed", "overridden_by_reason", false,
			"builder_stopped", true)
	})
	Answer(pyjson.M("status", "STOPPED", "ticket_id", cell.TicketID, "reason", why,
		"next", "The merge of "+main+" is backed out and the branch is as it was. The ticket stops for a person with this reason: they "+
			"can have it planned again, or let the builder try again."), false)
	return 0, nil
}

// ResolveAgain is resolve_again: a person's word to let the builder try again after it stopped.
func ResolveAgain(cell *Cell, conflict *pyjson.Map, args *Args) (int, error) {
	name := strings.Join(pyjson.Split(Str(args.By)), " ")
	if name == "" {
		return 0, Refuse("--again is a person's word: give their name with --by.", "by-missing")
	}
	words := pyjson.Strip(Str(args.Guidance))
	if strings.Contains(words, "\x00") || pyjson.Len(words) > 4000 {
		return 0, Refuse("The guidance must be plain text of at most 4000 characters.", "guidance-unusable")
	}
	stopped := conflict.Pop("builder_stopped")
	asked := pyjson.M("by", name, "via", args.Via, "at", NowISO())
	if m := pyjson.Dict(stopped); m != nil {
		asked.Set("after", m.Get("reason"))
	}
	if words != "" {
		// Kept as the person's words, in their own file, as carry-on keeps its guidance.
		path := pyjson.Join(cell.Root, "resolve-main-guidance.md")
		if err := WriteText(path, "# What "+name+" said about resolving the conflict with main\n\n"+words+"\n"); err != nil {
			return 0, err
		}
		asked.Set("guidance", "resolve-main-guidance.md")
	}
	conflict.Set("asked_again", asked)
	cell.Info.Set("main_conflict", conflict)
	if err := cell.SaveInfo(); err != nil {
		return 0, err
	}
	Answer(pyjson.M("status", "ASKED", "ticket_id", cell.TicketID, "by", name, "via", args.Via, "guidance", asked.Get("guidance"),
		"next", "The builder resolves the conflict with main next: build.py resolve-main "+cell.TicketID+". It uses none of the ticket's rounds."), false)
	return 0, nil
}

// ResolveDone is resolve_done: check the builder's resolution (no markers, nothing unmerged, the spec unchanged, the tests
// passing) and commit it.
func ResolveDone(cell *Cell, conflict *pyjson.Map, main, branch, theirs string) (int, error) {
	resolving := pyjson.Dict(conflict.Get("resolving"))
	underWay := MergingCommit(cell)
	if resolving == nil || underWay == "" {
		return 0, Refuse("No resolution of the conflict with "+main+" is under way in "+cell.Work()+". Start it with build.py resolve-main "+cell.TicketID+".",
			"not-resolving")
	}
	if underWay != theirs {
		return 0, Refuse("The merge under way in "+cell.Work()+" is of "+bFirst(underWay, 12)+", not the "+main+" commit the conflict was found with ("+bFirst(theirs, 12)+"). "+
			"Nothing was committed. Back it out: build.py resolve-main "+cell.TicketID+" --abort.", "other-merge")
	}
	head := pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout)
	// Every file the merge touched, staged or not: none may still hold a conflict marker.
	unmerged := bLines(Git(cell.Work(), "diff", "--name-only", "--diff-filter=U").Stdout)
	touched := bLines(Git(cell.Work(), "diff", "--name-only", "--no-renames", "HEAD").Stdout)
	untracked := bLines(Git(cell.Work(), "ls-files", "--others", "--exclude-standard").Stdout)
	all := append(pyList(resolving.Get("files")), bAnyList(unmerged)...)
	all = append(append(all, bAnyList(touched)...), bAnyList(untracked)...)
	var names []string
	for _, item := range bFromKeys(all) {
		names = append(names, pyjson.PyStr(item))
	}
	if held := MarkerFiles(cell, names); len(held) > 0 {
		return 0, Refuse("Conflict markers are still in "+strings.Join(bHead(held, 10), ", ")+". Resolve them, then run build.py resolve-main "+cell.TicketID+" "+
			"--done again. Nothing was committed.", "conflict-markers")
	}
	Git(cell.Work(), "add", "-A")
	unmerged = bLines(Git(cell.Work(), "diff", "--name-only", "--diff-filter=U").Stdout)
	if len(unmerged) > 0 {
		return 0, Refuse(strconv.Itoa(len(unmerged))+" file(s) are still unresolved: "+strings.Join(bHead(unmerged, 10), ", ")+". Resolve each one, then run "+
			"build.py resolve-main "+cell.TicketID+" --done again. Nothing was committed.", "still-unmerged")
	}
	unchanged, err := SpecUnchanged(cell)
	if err != nil {
		return 0, err
	}
	if !unchanged {
		return 0, Refuse("The merge as it stands changes the slice spec ("+pyjson.PyStr(cell.Info.Get("spec_path"))+"), and the builder never edits the spec. "+
			"Put the spec back as it is on "+branch+", or, if the conflict cannot be resolved without changing what the spec asks, stop: "+
			"build.py resolve-main "+cell.TicketID+" --cannot \"<why>\". Nothing was committed.", "spec-changed")
	}
	sides := ConflictSides(cell, head, theirs)
	allowed := append(bStrList(sides.Get("ticket")), bStrList(sides.Get("main"))...)
	base := pyjson.PyStr(sides.Get("base"))
	var result []string
	if base != "" {
		result = bLines(Git(cell.Work(), "diff", "--cached", "--name-only", "--no-renames", base).Stdout)
	}
	// Fitting the two sides together may need a file neither changed: allowed, recorded and named for the verifier and the reviewers.
	extra := []string{}
	for _, name := range result {
		if !bContains(allowed, name) {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	command := ""
	if v := cell.State.Get("test_cmd"); pyjson.Truthy(v) {
		command = pyjson.PyStr(v)
	} else {
		command = FindCommand(cell, "test", "")
	}
	if command == "" {
		return 0, Refuse("No test command is known for "+cell.TicketID+", so the resolved merge cannot be tested and is not committed. "+
			SetCommandsHint(cell.TicketID), "no-test-command")
	}
	ran, err := RunCommand(cell, command, SuiteLimit(cell), "")
	if err != nil {
		return 0, err
	}
	tests := pyjson.M("passed", Key(ran, "passed"), "exit_code", Key(ran, "exit_code"), "seconds", Key(ran, "seconds"), "command", Key(ran, "command"))
	if !pyjson.Truthy(Key(ran, "passed")) {
		tail := pyjson.PyStr(Key(ran, "output_tail"))
		failed := FailedTestRe.FindAllString(tail, -1)
		Telemetry(cell.Root, "gate.evaluated", "build", func() any {
			return pyjson.M("gate", "build.resolve-main", "outcome", "refuse", "reason_code", "tests-fail", "overridden_by_reason", false, "tests_passed", false)
		})
		failing := ""
		if len(failed) > 0 {
			stripped := make([]string, 0, 10)
			for _, line := range bHead(failed, 10) {
				stripped = append(stripped, pyjson.Strip(line))
			}
			failing = ". Failing: " + strings.Join(stripped, "; ")
		}
		return 0, Refuse("The tests fail on the resolved merge ("+command+"), so it is not committed"+failing+
			". Fix the resolution so both sides' tests pass, then run build.py resolve-main "+cell.TicketID+" --done again.\n"+tail, "tests-fail")
	}
	during := pyjson.PyStr(bFirstTruthy(conflict.Get("during"), "start"))
	loop := conflictLoop(cell, conflict)
	purpose, known := ResolvePurpose[during]
	if during == "revise" {
		purpose = "before revision " + pyjson.PyStr(loop)
	} else if !known {
		purpose = "before building"
	}
	done := Git(cell.Work(), "commit", "-q", "--no-edit", "-m", "Merge "+main+" into "+branch+" "+purpose+" ["+cell.TicketID+"]")
	if done.ReturnCode != 0 {
		return 0, Refuse("git could not commit the resolved merge of "+main+"; nothing was committed: "+bLast(bSaid(done), 600), "main-merge-failed")
	}
	mergeCommit := pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout)
	files := bHead(pyList(bFirstTruthy(resolving.Get("files"), conflict.Get("files"), []any{})), 50)
	record := pyjson.M("when", during, "loop", loop, "by", "builder", "main", main, "main_commit", theirs, "branch_commit", head, "merge_commit", mergeCommit,
		"behind", conflict.Get("behind"), "files", files, "extra_files", bAnyList(bHead(extra, 50)), "tests_after", tests,
		"started_at", resolving.Get("started_at"), "at", NowISO())
	if err := RecordResolution(cell, conflict, record); err != nil {
		return 0, err
	}
	fileCount, extraCount := len(files), len(extra)
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		return pyjson.M("gate", "build.resolve-main", "outcome", "pass", "reason_code", nil, "overridden_by_reason", false,
			"resolved_by_builder", true, "synced_with_main", true, "files", fileCount, "extra_files", extraCount, "tests_passed", true)
	})
	answer := pyjson.M("status", "RESOLVED", "ticket_id", cell.TicketID, "merge_commit", bFirst(mergeCommit, 12), "files", files, "extra_files", bAnyList(bHead(extra, 50)))
	if len(extra) > 0 {
		answer.Set("extra_files_note", "Besides the conflicted files, the resolution changed "+strings.Join(bHead(extra, 10), ", ")+", which neither "+main+" nor "+
			"this ticket had changed. They are named in the build report for the verifier and the reviewers.")
	}
	next, ok := ResolveNext[during]
	if !ok {
		next = "The line names the next step."
	}
	answer.Update(pyjson.M("tests", tests, "uses_a_round", false, "next", next))
	Answer(answer, false)
	return 0, nil
}

// conflictLoop is `conflict.get("loop") if isinstance(conflict.get("loop"), int) else int(cell.state.get("loop") or 0)`.
func conflictLoop(cell *Cell, conflict *pyjson.Map) any {
	if v := conflict.Get("loop"); bIsInt(v) {
		return v
	}
	return bInt(bFirstTruthy(cell.State.Get("loop"), int64(0)))
}

// RecordResolution is record_resolution(cell, conflict, record): a conflict with main resolved, recorded in build.json and
// cell.json; the ticket goes on as after any merge of main.
func RecordResolution(cell *Cell, conflict *pyjson.Map, record *pyjson.Map) error {
	during := Key(record, "when")
	bAppendTo(cell.State, "main_merges", record)
	if err := cell.Save(); err != nil {
		return err
	}
	cell.Info.Pop("main_conflict")
	resolution := pyjson.NewMap()
	for _, k := range []string{"when", "by", "name", "main", "main_commit", "branch_commit", "merge_commit", "files", "extra_files", "tests_after", "at"} {
		if record.Has(k) {
			resolution.Set(k, record.Get(k))
		}
	}
	cell.Info.Set("main_resolution", resolution)
	switch {
	case pyjson.Equal(during, "start") || pyjson.Equal(during, "revise"):
		// The start or the revision that found the conflict runs next and takes this merge as its own (bring_up_to_date).
		cell.Info.Set("main_resolved", record.Copy().Set("findings", conflict.Get("findings")))
	case pyjson.Equal(during, "between tasks"):
		// The build carries on from the merge. A person's merge was not tested by the station, so the whole suite runs at the
		// next green or done step.
		if !pyjson.Equal(record.Get("by"), "builder") {
			needMarkWholeSuiteDue(cell, record)
			if err := cell.Save(); err != nil {
				return err
			}
		}
	case pyjson.Equal(cell.Info.Get("stage"), "built"):
		path := pyjson.Join(cell.Root, "build-report.json")
		loaded := LoadJSON(path, pyjson.NewMap())
		if report := pyjson.Dict(loaded); report != nil && report.Len() > 0 {
			report.Set("head", Key(record, "merge_commit"))
			if merges := pyjson.Dict(report.Get("main_merges")); merges != nil {
				bAppendTo(merges, "merges", record)
			}
			if err := WriteText(path, pyjson.Pretty(report)+"\n"); err != nil {
				return err
			}
		}
	}
	return cell.SaveInfo()
}

// PersonResolutionProblem is person_resolution_problem(cell, conflict, theirs, main): why a person's own resolution cannot be
// taken yet, in one sentence; "" (None) when it can.
func PersonResolutionProblem(cell *Cell, conflict *pyjson.Map, theirs, main string) (string, error) {
	if MergingCommit(cell) != "" {
		return "A merge of " + main + " is still under way in the ticket's checkout, so it is not resolved yet.", nil
	}
	if !isAncestor(cell, theirs) {
		return "The ticket's branch does not hold " + main + " (" + bFirst(theirs, 12) + ") yet, so the conflict is not resolved there.", nil
	}
	if dirty := needChangedFiles(cell); len(dirty) > 0 {
		return "The ticket's checkout has uncommitted changes (" + strings.Join(bHead(dirty, 5), ", ") + "), so the resolution is not committed yet.", nil
	}
	before := bStrOr(conflict.Get("branch_commit"))
	var changed []string
	if before != "" && isAncestor(cell, before) {
		changed = FilesBetween(cell, before, "HEAD")
	}
	if held := MarkerFiles(cell, changed); len(held) > 0 {
		return "Conflict markers are still in " + strings.Join(bHead(held, 10), ", ") + " on the ticket's branch.", nil
	}
	unchanged, err := SpecUnchanged(cell)
	if err != nil {
		return "", err
	}
	if !unchanged {
		return "The resolution on the ticket's branch changes the slice spec (" + pyjson.PyStr(cell.Info.Get("spec_path")) + "), which only planning changes.", nil
	}
	return "", nil
}

// AcceptPersonResolution is accept_person_resolution(cell, conflict, theirs, main, name, via): a person resolved the conflict
// themself; checked, then recorded. Not resolved yet is said in one sentence, never refused. name and via "" are None.
func AcceptPersonResolution(cell *Cell, conflict *pyjson.Map, theirs, main, name, via string) (int, error) {
	problem, err := PersonResolutionProblem(cell, conflict, theirs, main)
	if err != nil {
		return 0, err
	}
	if problem != "" {
		Answer(pyjson.M("status", "NOT_RESOLVED", "ticket_id", cell.TicketID, "reason", problem,
			"next", "Nothing was recorded. Let the builder resolve it: run.py decide do "+cell.TicketID+" resolve-main."), false)
		return 0, nil
	}
	head := pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout)
	during := pyjson.PyStr(bFirstTruthy(conflict.Get("during"), "start"))
	loop := conflictLoop(cell, conflict)
	before := bStrOr(conflict.Get("branch_commit"))
	record := pyjson.M("when", during, "loop", loop, "by", "person")
	if name != "" {
		record.Set("name", name)
		if via != "" {
			record.Set("via", via)
		}
	}
	record.Update(pyjson.M("main", main, "main_commit", theirs, "branch_commit", bNoneIfEmpty(before), "merge_commit", head, "behind", conflict.Get("behind"),
		"files", bHead(pyList(conflict.Get("files")), 50), "at", NowISO()))
	if err := RecordResolution(cell, conflict, record); err != nil {
		return 0, err
	}
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		return pyjson.M("gate", "build.resolve-main", "outcome", "pass", "reason_code", nil, "overridden_by_reason", false,
			"resolved_by_person", true, "synced_with_main", true)
	})
	next, ok := ResolveNext[during]
	if !ok {
		next = "The line names the next step."
	}
	Answer(pyjson.M("status", "RESOLVED", "ticket_id", cell.TicketID, "by", "person", "name", bNoneIfEmpty(name), "merge_commit", bFirst(head, 12),
		"uses_a_round", false, "next", next), false)
	return 0, nil
}
