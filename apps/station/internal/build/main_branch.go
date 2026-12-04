package build

// build.py's "commands" (ensure_isolated, update_from_main_enabled, main_name, is_ancestor) and "the freshest main (0.38.0)":
// fetching main's upstream, bringing the ticket's branch up to date with main, and the record's words.
//
// "main" is the HEAD of the project's own folder, a local branch. When that branch has an upstream on a remote, the station
// fetches that one branch first (it changes only the remote-tracking ref, never the person's main or their checkout) and
// brings the ticket up to date with the remote's commit when local main is behind it. At start, revise and update it fetches
// every time; between tasks at most once every 10 minutes. A fetch that fails is said once, the build uses local main, and it
// is not tried again for 30 minutes. build.fetch_main: false turns the fetch off.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mach/station/internal/pyjson"
	"mach/station/internal/workspace"
)

// EnsureIsolated is ensure_isolated(cell): a cell groomed before the repository had history gets its worktree now.
func EnsureIsolated(cell *Cell) error {
	if pyjson.Equal(cell.Info.Get("isolation"), "worktree") {
		return nil
	}
	if Git(cell.Project, "rev-parse", "--verify", "-q", "HEAD").ReturnCode != 0 {
		return Refuse("The repository has no commits, so the ticket cannot have a checkout of its own. Commit the project, including specs/slices/ and any contracts, then start the build.", "no-history")
	}
	spec := cell.Info.Get("spec_path")
	tracked := pyjson.Truthy(spec) && Git(cell.Project, "ls-files", "--error-unmatch", "--", pyjson.PyStr(spec)).ReturnCode == 0
	if !tracked || pyjson.Strip(Git(cell.Project, "status", "--porcelain", "--", pyjson.PyStr(spec)).Stdout) != "" {
		return Refuse("This ticket was groomed before the repository had history. Commit "+pyjson.PyStr(spec)+" and its contracts on the main branch, then start the build.", "spec-uncommitted")
	}
	if Git(cell.Project, "check-ignore", "-q", ".factory/worktrees/probe").ReturnCode != 0 {
		common := pyjson.Strip(Git(cell.Project, "rev-parse", "--git-common-dir").Stdout)
		resolved, err := pyjson.Resolve(pyjson.Join(cell.Project, common))
		if err != nil {
			return err
		}
		exclude := pyjson.Join(resolved, "info", "exclude")
		if err := os.MkdirAll(filepath.Dir(exclude), 0o777); err != nil {
			return err
		}
		handle, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
		if err != nil {
			return err
		}
		_, err = handle.WriteString("\n" + ExcludeLine + "\n")
		if closed := handle.Close(); err == nil {
			err = closed
		}
		if err != nil {
			return err
		}
	}
	branch := pyjson.PyStr(bFirstTruthy(cell.Info.Get("branch"), "feature/"+cell.TicketID))
	made, err := workspace.CreateCheckout(cell.Project, pyjson.Join(cell.Root, "repo"), branch, "")
	if err != nil {
		var exc *workspace.WorkspaceError
		if errors.As(err, &exc) {
			return Refuse("The build did not start, and no work happens in the project root instead. "+exc.Error(), "worktree-failed")
		}
		return err
	}
	if notice := made.Get("notice"); pyjson.Truthy(notice) {
		Warn("note: " + pyjson.PyStr(notice))
	}
	cell.Info.Update(pyjson.M("isolation", "worktree", "branch", branch, "checkout", made.Get("checkout")))
	cell.Info.Pop("note")
	return cell.SaveInfo()
}

// UpdateFromMainEnabled is update_from_main_enabled(cell): build.update_from_main in .factory/config.json; anything but an
// explicit false is on.
func UpdateFromMainEnabled(cell *Cell) bool {
	return cell.Section("build").Get("update_from_main") != false
}

// MainName is main_name(cell): the project's own folder's branch, or "main".
func MainName(cell *Cell) string {
	if name := pyjson.Strip(Git(cell.Project, "branch", "--show-current").Stdout); name != "" {
		return name
	}
	return "main"
}

// IsAncestor is is_ancestor(cell, older, newer="HEAD"), in the ticket's checkout.
func IsAncestor(cell *Cell, older, newer string) bool {
	return older != "" && Git(cell.Work(), "merge-base", "--is-ancestor", older, newer).ReturnCode == 0
}

// isAncestor is IsAncestor with newer "HEAD", the default.
func isAncestor(cell *Cell, older string) bool { return IsAncestor(cell, older, "HEAD") }

// FETCH_EVERY_SECONDS, FETCH_RETRY_SECONDS and FETCH_LIMIT_SECONDS.
const (
	FetchEverySeconds = 600
	FetchRetrySeconds = 1800
	FetchLimitSeconds = 20
)

// FetchMainEnabled is fetch_main_enabled(cell): build.fetch_main; anything but an explicit false is on.
func FetchMainEnabled(cell *Cell) bool {
	return cell.Section("build").Get("fetch_main") != false
}

// Upstream is what upstream_of returns: the remote, its branch, and the remote-tracking name (origin/main).
type Upstream struct {
	Remote, Branch, Name string
}

// UpstreamOf is upstream_of(cell, main): nil (None) when the project's main branch has no upstream on a remote, or tracks
// another local branch.
func UpstreamOf(cell *Cell, main string) *Upstream {
	if main == "" || strings.HasPrefix(main, "-") {
		return nil
	}
	found := Git(cell.Project, "rev-parse", "--abbrev-ref", main+"@{upstream}")
	name := ""
	if found.ReturnCode == 0 {
		name = pyjson.Strip(found.Stdout)
	}
	if name == "" {
		return nil
	}
	remote := pyjson.Strip(Git(cell.Project, "config", "--get", "branch."+main+".remote").Stdout)
	merge := pyjson.Strip(Git(cell.Project, "config", "--get", "branch."+main+".merge").Stdout)
	if remote == "" || remote == "." || strings.HasPrefix(remote, "-") || !strings.HasPrefix(merge, "refs/heads/") {
		return nil
	}
	return &Upstream{Remote: remote, Branch: merge[len("refs/heads/"):], Name: name}
}

// FetchDue is fetch_due(cell, when): always at start, revise and update; between tasks once every 10 minutes; and, after a
// fetch that failed, not again for 30 minutes (an update tries at once).
func FetchDue(cell *Cell, when string) bool {
	record := pyjson.Dict(cell.State.Get("main_fetch"))
	if record == nil {
		record = pyjson.NewMap()
	}
	if !pyjson.Truthy(record.Get("at")) {
		return true
	}
	since, ok := SecondsBetween(record.Get("at"), NowISO())
	if !ok {
		return true
	}
	if record.Get("ok") == false && when != "update" {
		return since >= FetchRetrySeconds
	}
	if when == "between tasks" {
		return since >= FetchEverySeconds
	}
	return true
}

// FetchUpstream is fetch_upstream(cell, remote, branch): git fetch of one branch in the project's own folder, bounded in
// time, never waiting for a password prompt, writing nothing but the remote-tracking ref.
func FetchUpstream(cell *Cell, remote, branch string) Completed {
	argv := []string{"git", "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", remote, branch}
	env := []string{}
	replaced := false
	for _, item := range pyjson.Environ() {
		if strings.HasPrefix(item, "GIT_TERMINAL_PROMPT=") {
			if replaced {
				continue
			}
			item, replaced = "GIT_TERMINAL_PROMPT=0", true
		}
		env = append(env, item)
	}
	if !replaced {
		env = append(env, "GIT_TERMINAL_PROMPT=0")
	}
	done, err := Run(argv, cell.Project, RunOpts{Env: env, Timeout: FetchLimitSeconds * time.Second, Devnull: true, Replace: true})
	if errors.Is(err, ErrTimeout) {
		return Completed{Args: argv, ReturnCode: 124, Stdout: "", Stderr: fmt.Sprintf("no answer within %d seconds", FetchLimitSeconds)}
	}
	if err != nil {
		if IsOSError(err) {
			return Completed{Args: argv, ReturnCode: 1, Stdout: "", Stderr: err.Error()}
		}
		Raise(err)
	}
	return done
}

// FreshestMain is freshest_main(cell, when): what "main" is when the branch is brought up to date: {"main", "local",
// "commit", "source", "local_behind", "note", "said"}. The fetch is recorded in build.json (main_fetch). lib freshest-main.
func FreshestMain(cell *Cell, when string) (*pyjson.Map, error) {
	main := MainName(cell)
	local := pyjson.Strip(Git(cell.Project, "rev-parse", "--verify", "-q", "HEAD").Stdout)
	fresh := pyjson.M("main", main, "local", local, "commit", local, "source", nil, "local_behind", 0, "note", nil, "said", nil)
	if local == "" || !FetchMainEnabled(cell) {
		return fresh, nil
	}
	record := pyjson.NewMap()
	if earlier := pyjson.Dict(cell.State.Get("main_fetch")); earlier != nil {
		record = earlier.Copy()
	}
	due := FetchDue(cell, when)
	var upstream *Upstream
	if due || record.Get("ok") == true {
		upstream = UpstreamOf(cell, main)
	}
	if due {
		if upstream == nil {
			record = pyjson.M("at", NowISO(), "ok", nil, "upstream", nil)
		} else {
			done := FetchUpstream(cell, upstream.Remote, upstream.Branch)
			if done.ReturnCode == 0 {
				record = pyjson.M("at", NowISO(), "ok", true, "remote", upstream.Name)
			} else {
				why := pyjson.Strip(done.Stderr)
				if why == "" {
					why = pyjson.Strip(done.Stdout)
				}
				if why == "" {
					why = "git fetch failed"
				}
				lines := pyjson.Splitlines(why)
				why = bFirst(lines[len(lines)-1], 300)
				if !pyjson.Truthy(record.Get("said")) || record.Get("ok") != false {
					fresh.Set("said", "MACH could not reach "+upstream.Remote+" to see whether "+upstream.Name+" has moved ("+why+"), so the build uses your local "+main+"; "+
						"it tries again in 30 minutes.")
				}
				record = pyjson.M("at", NowISO(), "ok", false, "remote", upstream.Name, "why", why, "said", true)
			}
		}
		cell.State.Set("main_fetch", record)
		if pyjson.IsFile(cell.StatePath) { // kept at once: a step refused after it (a conflict) still remembers the fetch
			kept := LoadJSON(cell.StatePath, pyjson.NewMap())
			if !pyjson.Truthy(kept) {
				kept = pyjson.NewMap()
			}
			keptMap := pyjson.Dict(kept)
			if keptMap == nil {
				Raise(&ValueError{Msg: "TypeError: build.json is not a dict"})
			}
			keptMap.Set("main_fetch", record)
			if err := needWriteJSON(cell.StatePath, keptMap); err != nil {
				return nil, err
			}
		}
	}
	if upstream == nil || record.Get("ok") != true {
		return fresh, nil
	}
	name := upstream.Name
	tip := pyjson.Strip(Git(cell.Project, "rev-parse", "--verify", "-q", name+"^{commit}").Stdout)
	if tip == "" || tip == local {
		return fresh, nil
	}
	if Git(cell.Project, "merge-base", "--is-ancestor", local, tip).ReturnCode == 0 {
		behind := countOf(Git(cell.Project, "rev-list", "--count", local+".."+tip).Stdout)
		plural := "s"
		if behind == 1 {
			plural = ""
		}
		fresh.Update(pyjson.M("commit", tip, "source", name, "local_behind", behind,
			"note", fmt.Sprintf("Your local %s is %d commit%s behind %s; the ticket was brought up to date with %s.", main, behind, plural, name, name)))
	} else if Git(cell.Project, "merge-base", "--is-ancestor", tip, local).ReturnCode != 0 {
		fresh.Set("note", "Your local "+main+" and "+name+" have diverged, so the build uses your local "+main+".")
	}
	return fresh, nil
}

// countOf is int(out.strip() or 0).
func countOf(out string) int64 {
	text := pyjson.Strip(out)
	if text == "" {
		return 0
	}
	return bInt(text)
}

// SpecUnchanged is spec_unchanged(cell): the slice spec in the ticket's checkout is the one that was finalized.
func SpecUnchanged(cell *Cell) (bool, error) {
	spec := pyjson.Join(cell.Work(), pyjson.PyStr(cell.Info.Get("spec_path")))
	if !pyjson.IsFile(spec) {
		return false, nil
	}
	digest, err := specDigest(spec)
	if err != nil {
		return false, err
	}
	return pyjson.Equal(digest, cell.Info.Get("spec_sha256")), nil
}

// specDigest is hashlib.sha256(spec.read_text(encoding="utf-8-sig").encode("utf-8")).hexdigest().
func specDigest(path string) (string, error) {
	text, err := pyjson.ReadText(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(strings.TrimPrefix(text, "\uFEFF")))
	return hex.EncodeToString(sum[:]), nil
}

// BringUpToDate is bring_up_to_date(cell, when, loop, findings=None, fetch_as=None): bring the ticket's branch up to date
// with main (at the start, at a revision, and between tasks). nil (None) when already up to date; a merge's record when
// one was made; a refusal for a conflict, a spec the merge would change, or uncommitted changes. findings nil is None;
// fetchAs "" is None.
func BringUpToDate(cell *Cell, when string, loop int64, findings *string, fetchAs string) (*pyjson.Map, error) {
	if !UpdateFromMainEnabled(cell) || !pyjson.Equal(cell.Info.Get("isolation"), "worktree") {
		return nil, nil
	}
	as := fetchAs
	if as == "" {
		as = when
	}
	fresh, err := FreshestMain(cell, as)
	if err != nil {
		return nil, err
	}
	cell.FreshMain = fresh
	source0 := fresh.Get("source")
	var refs []string
	if pyjson.Truthy(source0) {
		refs = []string{"refs/remotes/" + pyjson.PyStr(source0)}
	}
	if err := workspace.SyncIn(cell.Project, cell.Work(), "", refs); err != nil {
		var exc *workspace.WorkspaceError
		if errors.As(err, &exc) {
			return nil, Refuse(exc.Error()+" The branch was not brought up to date with main, and nothing was changed.", "checkout-sync-failed")
		}
		return nil, err
	}
	mainHead := pyjson.PyStr(fresh.Get("commit"))
	head := pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout)
	main := MainName(cell)
	source := pyjson.PyStr(bFirstTruthy(fresh.Get("source"), main))
	branch := pyjson.PyStr(bFirstTruthy(cell.Info.Get("branch"), "feature/"+cell.TicketID))
	waiting := pyjson.Dict(cell.Info.Get("main_conflict"))
	resolved := pyjson.Dict(cell.Info.Get("main_resolved"))
	if resolved != nil {
		// The builder resolved a conflict with main (resolve-main --done): its merge commit is this start's or revision's merge.
		cell.Info.Pop("main_resolved")
		if err := cell.SaveInfo(); err != nil {
			return nil, err
		}
		if isAncestor(cell, bStrOr(resolved.Get("merge_commit"))) && (mainHead == "" || isAncestor(cell, mainHead)) {
			return resolved.Copy().Update(pyjson.M("when", when, "loop", loop)), nil
		}
	}
	if mainHead == "" || isAncestor(cell, mainHead) {
		if waiting == nil {
			return nil, nil
		}
		if pyjson.Equal(head, waiting.Get("branch_commit")) || !isAncestor(cell, bStrOr(waiting.Get("branch_commit"))) {
			cell.Info.Pop("main_conflict")
			return nil, cell.SaveInfo()
		}
		// A person merged main into the branch and resolved the conflict; the revision or build starts from their commit, once
		// it is checked as the option "I resolved it: carry on" checks it.
		theirs := pyjson.PyStr(bFirstTruthy(waiting.Get("merge_with"), waiting.Get("main_commit"), mainHead))
		problem, err := PersonResolutionProblem(cell, waiting, theirs, main)
		if err != nil {
			return nil, err
		}
		if problem != "" {
			return nil, Refuse(problem+" Nothing was changed. Let the builder resolve it: run.py decide do "+cell.TicketID+" resolve-main.", "main-conflict")
		}
		cell.Info.Pop("main_conflict")
		if err := cell.SaveInfo(); err != nil {
			return nil, err
		}
		return pyjson.M("when", when, "loop", loop, "by", "person", "main", main,
			"main_commit", bNoneIfEmpty(pyjson.Strip(Git(cell.Work(), "merge-base", "HEAD", mainHead).Stdout)),
			"branch_commit", waiting.Get("branch_commit"), "merge_commit", head, "behind", waiting.Get("behind"), "at", NowISO()), nil
	}
	dirty := needChangedFiles(cell)
	if len(dirty) > 0 && waiting != nil && pyjson.Dict(waiting.Get("resolving")) != nil {
		return nil, Refuse("The builder's resolution of the conflict with "+main+" is under way in "+cell.Work()+", so the branch is not brought up to "+
			"date again here. The builder finishes it (build.py resolve-main "+cell.TicketID+" --done) or backs it out "+
			"(build.py resolve-main "+cell.TicketID+" --abort).", "main-conflict")
	}
	if len(dirty) > 0 {
		then := "run build.py update " + cell.TicketID + " again"
		if when == "start" {
			then = "start the build again"
		} else if when == "revise" {
			then = "start the revision again (build.py revise)"
		}
		return nil, Refuse("The ticket's checkout has uncommitted changes ("+strings.Join(bHead(dirty, 5), ", ")+"), so it cannot be brought up to date with "+source+". Nothing was "+
			"changed. A person commits them on "+branch+" in "+cell.Work()+", or "+SetAsideHint(cell.Work(), cell.TicketID, "before "+when)+
			"; then "+then+".", "uncommitted-changes")
	}
	behind := countOf(Git(cell.Work(), "rev-list", "--count", "HEAD.."+mainHead).Stdout)
	merged := Git(cell.Work(), "merge", "--no-ff", "--no-commit", mainHead)
	if merged.ReturnCode != 0 {
		conflicts := bLines(Git(cell.Work(), "diff", "--name-only", "--diff-filter=U").Stdout)
		Git(cell.Work(), "merge", "--abort")
		if len(conflicts) == 0 {
			return nil, Refuse("git could not merge "+source+" into "+branch+", so nothing was changed: "+bLast(bSaid(merged), 600), "main-merge-failed")
		}
		// main_commit is the project's own folder's HEAD, as the merge station records it; merge_with is the remote's commit when
		// that is the one brought in, and resolve-main merges it.
		hasSource := pyjson.Truthy(fresh.Get("source"))
		conflict := pyjson.M("during", when, "main", main)
		if hasSource {
			conflict.Set("main_commit", fresh.Get("local"))
			conflict.Set("merge_with", mainHead)
			conflict.Set("source", fresh.Get("source"))
		} else {
			conflict.Set("main_commit", mainHead)
		}
		conflict.Update(pyjson.M("branch_commit", head, "behind", behind, "files", bAnyList(bHead(conflicts, 50)), "folder", cell.Work(),
			"findings", bStrOrNil(findings), "loop", loop, "at", NowISO()))
		cell.Info.Set("main_conflict", conflict)
		if err := cell.SaveInfo(); err != nil {
			return nil, err
		}
		then := "then the build carries on from build.py next " + cell.TicketID
		if when == "start" {
			then = "then the build starts"
		} else if when == "revise" {
			then = "then the revision starts"
		}
		lead := ""
		if hasSource {
			lead = pyjson.PyStr(fresh.Get("note")) + " "
		}
		more := ""
		if len(conflicts) > 10 {
			more = " and " + strconv.Itoa(len(conflicts)-10) + " more"
		}
		return nil, Refuse(lead+source+" has moved on since this ticket's branch was last brought up to date, and bringing the branch up to date conflicts in "+
			strings.Join(bHead(conflicts, 10), ", ")+more+". Nothing was changed. "+
			"The builder resolves it next: build.py resolve-main "+cell.TicketID+" merges "+source+" in and leaves the conflict for the builder, "+
			"who keeps both sides' changes and finishes with build.py resolve-main "+cell.TicketID+" --done; "+then+". Resolving it uses no round.",
			"main-conflict")
	}
	unchanged, err := SpecUnchanged(cell)
	if err != nil {
		return nil, err
	}
	if !unchanged {
		Git(cell.Work(), "merge", "--abort")
		return nil, Refuse("Bringing the ticket's branch up to date with "+source+" would change its slice spec, so nothing was changed. "+
			"Regroom the ticket with the intent skill before building.", "spec-changed")
	}
	purpose := "between tasks"
	if when == "start" {
		purpose = "before building"
	} else if when == "revise" {
		purpose = fmt.Sprintf("before revision %d", loop)
	}
	done := Git(cell.Work(), "commit", "-q", "--no-edit", "-m", "Merge "+source+" into "+branch+" "+purpose+" ["+cell.TicketID+"]")
	if done.ReturnCode != 0 {
		Git(cell.Work(), "merge", "--abort")
		return nil, Refuse("git could not commit the merge of "+source+", so nothing was changed: "+bLast(bSaid(done), 600), "main-merge-failed")
	}
	if waiting != nil {
		cell.Info.Pop("main_conflict")
		if err := cell.SaveInfo(); err != nil {
			return nil, err
		}
	}
	record := pyjson.M("when", when, "loop", loop, "by", "build station", "main", main, "main_commit", mainHead, "branch_commit", head,
		"merge_commit", pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout), "behind", behind, "at", NowISO())
	if pyjson.Truthy(fresh.Get("source")) {
		record.Update(pyjson.M("source", fresh.Get("source"), "local_main", fresh.Get("local"), "local_behind", fresh.Get("local_behind")))
	}
	if pyjson.Truthy(fresh.Get("note")) {
		record.Set("note", fresh.Get("note"))
	}
	return record, nil
}

// MergeNote is merge_note(record): the sentence for an answer about a merge of main; nil (None) for no record.
func MergeNote(record *pyjson.Map) any {
	if !pyjson.Truthy(record) {
		return nil
	}
	by := record.Get("by")
	if pyjson.Equal(by, "person") || pyjson.Equal(by, "a person") {
		return "A person brought the branch up to date with " + pyjson.PyStr(record.Get("main")) + " and resolved the conflict; work continues from " +
			bFirst(pyjson.PyStr(record.Get("merge_commit")), 10) + "."
	}
	if pyjson.Equal(by, "builder") {
		files := bHead(pyList(record.Get("files")), 10)
		names := make([]string, len(files))
		for i, name := range files {
			names[i] = pyjson.PyStr(name)
		}
		joined := strings.Join(names, ", ")
		if joined == "" {
			joined = "its files"
		}
		return "The builder brought the branch up to date with " + pyjson.PyStr(record.Get("main")) + " and resolved the conflict in " +
			joined + "; the tests passed on the result, and work continues from " + bFirst(pyjson.PyStr(record.Get("merge_commit")), 10) + "."
	}
	lead := ""
	if pyjson.Truthy(record.Get("note")) {
		lead = pyjson.PyStr(record.Get("note")) + " "
	}
	return lead + "The branch was " + pyjson.PyStr(record.Get("behind")) + " commit(s) behind " + pyjson.PyStr(bFirstTruthy(record.Get("source"), record.Get("main"))) +
		" and has been brought up to date (" + bFirst(pyjson.PyStr(record.Get("main_commit")), 10) + ", merge commit " +
		bFirst(pyjson.PyStr(record.Get("merge_commit")), 10) + ")."
}
