package workspace

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mach/station/internal/pyjson"
)

// Stderr is where Around's warning goes (sys.stderr); tests set it.
var Stderr io.Writer = os.Stderr

// IsClone is whether a ticket's checkout is a clone: its .git is a folder (a worktree's .git is a file).
func IsClone(repo string) bool {
	return isDir(filepath.Join(repo, ".git"))
}

// CheckoutOf is how a ticket's checkout was made, from its cell.json: "worktree" or "clone"; "" (None) when it has no checkout.
func CheckoutOf(cell *pyjson.Map) string {
	if cell.Get("isolation") != "worktree" {
		return ""
	}
	if cell.Get("checkout") == "clone" {
		return "clone"
	}
	return "worktree"
}

// GitHome is where the Git that holds a ticket's branch runs: the clone itself for a clone, the project for a worktree.
func GitHome(project, repo string) string {
	if IsClone(repo) {
		return repo
	}
	return project
}

func ticketOf(repo string) string {
	return filepath.Base(filepath.Dir(repo))
}

func checkedOut(repo string) []string {
	var names []string
	for _, line := range pySplitlines(Git([]string{"worktree", "list", "--porcelain"}, repo).Stdout) {
		if strings.HasPrefix(line, "branch refs/heads/") {
			names = append(names, line[len("branch refs/heads/"):])
		}
	}
	return names
}

func fetch(cwd, source string, refspecs []string, what string, prune bool) error {
	argv := []string{"fetch", "--quiet", "--no-tags", "--no-write-fetch-head"}
	if prune {
		argv = append(argv, "--prune")
	}
	argv = append(append(argv, "--", resolve(source)), refspecs...)
	done := Git(argv, cwd)
	if done.ReturnCode != 0 {
		return &WorkspaceError{Message: fmt.Sprintf("MACH could not %s: Git said: %s. Nothing else was changed; run the step again, and if Git says the "+
			"same, fix what it reports.", what, said(done)), Step: "sync", Said: said(done)}
	}
	return nil
}

// SyncIn: a clone takes what the stations read from the project (its branches but the ones the clone has checked out and this
// ticket's lane branches, origin's branches as the project last fetched them, refs/mach/, and the project's own folder's HEAD).
// refs adds other remote-tracking refs by full name. main is accepted for the callers' sake and unused. Nothing for a worktree.
func SyncIn(project, repo, main string, refs []string) error {
	if !IsClone(repo) {
		return nil
	}
	ticket := ticketOf(repo)
	seen := map[string]bool{}
	var keep []string
	for _, name := range checkedOut(repo) {
		if !seen[name] {
			seen[name] = true
			keep = append(keep, name)
		}
	}
	sort.Strings(keep)
	var extra []string
	for _, ref := range refs {
		if strings.HasPrefix(ref, "refs/remotes/") && !strings.HasPrefix(ref, "refs/remotes/origin/") && !strings.Contains(ref, "..") &&
			!strings.ContainsAny(ref, " ~^:?*[\\") {
			extra = append(extra, "+"+ref+":"+ref)
		}
	}
	refspecs := []string{"+refs/heads/*:refs/heads/*"}
	for _, name := range keep {
		refspecs = append(refspecs, "^refs/heads/"+name)
	}
	refspecs = append(refspecs, "^refs/heads/mach-lane/"+ticket+"/*", "+refs/remotes/origin/*:refs/remotes/origin/*", "+refs/mach/*:refs/mach/*")
	refspecs = append(refspecs, extra...)
	if err := fetch(repo, project, refspecs, "bring the project's main branch and MACH's refs into the ticket's clone", false); err != nil {
		return err
	}
	head := pyStrip(Git([]string{"rev-parse", "--verify", "-q", "HEAD^{commit}"}, project).Stdout)
	if head != "" && Git([]string{"cat-file", "-e", head + "^{commit}"}, repo).ReturnCode != 0 {
		done := Git([]string{"fetch", "--quiet", "--no-tags", "--", resolve(project), "HEAD"}, repo)
		if done.ReturnCode != 0 {
			return &WorkspaceError{Message: fmt.Sprintf("MACH could not bring the commit in the project's own folder into the ticket's clone: Git said: %s.", said(done)),
				Step: "sync", Said: said(done)}
		}
	}
	return nil
}

// SyncOut: the project takes the ticket's branch from its clone, its lane branches and its refs under refs/mach/<kind>/<ticket>/.
// Nothing for a worktree. branch "" is None (the clone's own branch is used).
func SyncOut(project, repo, branch string) error {
	if !IsClone(repo) {
		return nil
	}
	ticket := ticketOf(repo)
	if branch == "" {
		branch = pyStrip(Git([]string{"symbolic-ref", "-q", "--short", "HEAD"}, repo).Stdout)
	}
	var refspecs []string
	for _, kind := range []string{"replan", "lane-files", "lanes-set-aside", "cell-files"} {
		refspecs = append(refspecs, fmt.Sprintf("+refs/mach/%s/%s/*:refs/mach/%s/%s/*", kind, ticket, kind, ticket))
	}
	if branch != "" && Git([]string{"show-ref", "--verify", "-q", "refs/heads/" + branch}, repo).ReturnCode == 0 {
		refspecs = append([]string{"+refs/heads/" + branch + ":refs/heads/" + branch}, refspecs...)
	}
	named := ""
	if branch != "" {
		named = " " + branch
	}
	if err := fetch(project, repo, refspecs, "bring the ticket's branch"+named+" from its clone into the project", false); err != nil {
		return err
	}
	return fetch(project, repo, []string{fmt.Sprintf("+refs/heads/mach-lane/%s/*:refs/heads/mach-lane/%s/*", ticket, ticket)},
		"bring the ticket's lane branches from its clone into the project", true)
}

func readCell(root string) *pyjson.Map {
	data, ok := loadJSON(filepath.Join(root, "cell.json"))
	if !ok {
		return nil
	}
	return pyjson.Dict(data)
}

// Restore makes a ticket's checkout again when its folder is gone (see workspace.py restore). Returns {"checkout", "notice",
// "said"} when it made one, else nil. project "" is None.
func Restore(project, ticketID string) (*pyjson.Map, error) {
	if project == "" || ticketID == "" {
		return nil, nil
	}
	root := filepath.Join(project, ".factory", "worktrees", ticketID)
	data, ok := loadJSON(filepath.Join(root, "cell.json"))
	if !ok {
		return nil, nil
	}
	repo := filepath.Join(root, "repo")
	cell := pyjson.Dict(data)
	if cell == nil || CheckoutOf(cell) == "" || cell.Get("stage") == "merged" || exists(repo) || isSymlink(repo) {
		return nil, nil
	}
	branch, _ := cell.Get("branch").(string)
	if branch == "" || Git([]string{"show-ref", "--verify", "-q", "refs/heads/" + branch}, project).ReturnCode != 0 {
		return nil, nil
	}
	Git([]string{"worktree", "prune"}, project)
	result, err := CreateCheckout(project, repo, branch, "")
	if err != nil {
		return nil, err
	}
	if result.Get("checkout") != CheckoutOf(cell) {
		cell.Set("checkout", result.Get("checkout"))
		temporary := filepath.Join(root, "cell.json.tmp")
		if err := os.WriteFile(temporary, []byte(pyjson.DumpsWith(cell, pyjson.Options{Indent: 2, EnsureASCII: true})+"\n"), 0o666); err != nil {
			return nil, err
		}
		if err := os.Rename(temporary, filepath.Join(root, "cell.json")); err != nil {
			return nil, err
		}
	}
	tail := "."
	if result.Get("checkout") == "clone" {
		tail = ", as a clone."
	}
	result.Set("said", fmt.Sprintf("The ticket's checkout folder was missing, so MACH made it again on the branch %s at its last commit", branch)+tail)
	return result, nil
}

// Settle: for a station step on a ticket whose checkout is a clone, sync_out then sync_in before the step, sync_out after it.
// Nothing for a worktree, or when there is no such ticket.
func Settle(project, ticketID string, before, restoring bool) error {
	if project == "" || ticketID == "" {
		return nil
	}
	if before && restoring {
		if _, err := Restore(project, ticketID); err != nil {
			return err
		}
	}
	root := filepath.Join(project, ".factory", "worktrees", ticketID)
	cell := readCell(root)
	if cell == nil {
		return nil
	}
	repo := filepath.Join(root, "repo")
	if CheckoutOf(cell) != "clone" || isSymlink(repo) || !IsClone(repo) {
		return nil
	}
	branch, _ := cell.Get("branch").(string)
	if err := SyncOut(project, repo, branch); err != nil {
		return err
	}
	if before {
		return SyncIn(project, repo, "", nil)
	}
	return nil
}

// Around runs one station step with Settle before and after it. A failed sync before the step stops it (returned as
// makeError(message, "checkout-sync-failed")); one after a step that went through is returned the same way, and one after a
// step that itself failed (returned an error, or panicked) is said on Stderr as a warning, so the step's own error is what the
// caller sees.
func Around[T any](project, ticketID string, run func() (T, error), makeError func(message, code string) error, restoring bool) (result T, err error) {
	if exc := Settle(project, ticketID, true, restoring); exc != nil {
		return result, makeError(exc.Error(), "checkout-sync-failed")
	}
	finished := false
	defer func() {
		if exc := Settle(project, ticketID, false, true); exc != nil {
			if finished {
				err = makeError(exc.Error(), "checkout-sync-failed")
				return
			}
			fmt.Fprintf(Stderr, "warning: %s\n", exc.Error())
		}
	}()
	result, err = run()
	finished = err == nil
	return result, err
}
