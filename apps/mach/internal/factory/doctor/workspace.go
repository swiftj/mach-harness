package doctor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mach/internal/store"
	"mach/internal/workspace"
)

// checkWorkspace makes and removes a throwaway ticket checkout under .factory/worktrees the way a ticket's is made
// (sparse, never holding .claude or .mcp.json; detached, so no branch is made), as workspace.isolation says: a
// worktree, and where Git refuses one, a clone. Under "auto" it records what it found, exactly as a first ticket would,
// or clears that record when a worktree works again.
func (s *session) checkWorkspace() []Row {
	const id, title = "workspace", "Ticket workspaces"
	folder := s.layout().Tickets()
	if !s.hasCommit() || !isDir(folder) {
		return []Row{row(id, title, NotChecked, "It needs a Git repository with a commit and MACH's .factory/worktrees folder.",
			"Make a first commit and install MACH in this project, then run this check again.")}
	}
	if s.opts.Quick {
		return []Row{row(id, title, NotChecked, "Not checked in a quick look: it makes and removes a throwaway checkout.",
			"Run /mach doctor to check it.")}
	}
	ctx := context.Background()
	version, known := workspace.GitVersion(ctx, s.project)
	if problem := workspace.VersionProblem(version, known); problem != "" {
		return []Row{row(id, title, Fail, problem, "Install a newer Git, then run this check again.")}
	}
	setting := workspace.IsolationSetting(s.project)
	leftOut := "without " + workspace.LeftOut

	probe := func() string {
		b := make([]byte, 3)
		_, _ = rand.Read(b)
		return filepath.Join(folder, fmt.Sprintf(".doctor-%d-%s", os.Getpid(), hex.EncodeToString(b)))
	}
	held := func(dir string) []string {
		var found []string
		for _, name := range []string{".claude", ".mcp.json"} {
			if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
				found = append(found, name)
			}
		}
		return found
	}
	// try makes one throwaway checkout: Git's words when it was refused for a sandbox's reason (refused), or a finished
	// row for any other outcome but success (done).
	try := func(clone bool) (refused string, done *Row) {
		dir := probe()
		var err error
		if clone {
			err = workspace.CreateClone(ctx, s.project, dir, "", "")
		} else {
			err = workspace.Create(ctx, s.project, dir, "", "")
		}
		if err != nil {
			said := err.Error()
			var we *workspace.Error
			if errors.As(err, &we) && we.Said != "" {
				said = we.Said
			}
			if clone || workspace.RefusedBySandbox(err) {
				return said, nil
			}
			r := row(id, title, Fail, err.Error(), "Fix what Git reports; until then no ticket can be opened.")
			return "", &r
		}
		kept := held(dir)
		what, undo := "workspace", "Run: git worktree remove --force "+dir
		if clone {
			what, undo = "clone", "Delete the folder "+dir+"."
		}
		if err := workspace.Remove(ctx, s.project, dir); err != nil {
			r := row(id, title, Warn, fmt.Sprintf("A throwaway %s was made, but it could not be removed: %v.", what, err), undo)
			return "", &r
		}
		if len(kept) > 0 {
			r := row(id, title, Fail, fmt.Sprintf("A throwaway %s still held %s.", what, strings.Join(kept, ", ")),
				"Install a newer Git, then run this check again.")
			return "", &r
		}
		return "", nil
	}
	// turnOn names the setting only while it is off: when it is on already, turning it on changes nothing, so what
	// Git was refused is what to allow.
	turnOn := func() string {
		if fix := workspace.WorktreesFolderFix(ctx, s.project); fix != "" {
			return fix + " Until then no ticket can be opened."
		}
		if workspace.SettingOn(ctx, s.project) {
			return workspace.Setting + " is already on in this repository, so turning it on would change nothing. Git itself was " +
				"refused a write it needs, in its own words above: let Git write in this repository's .git/worktrees folder and " +
				"under .factory/worktrees (a sandbox that protects the repository's Git folders refuses those; allow them in " +
				"Claude Code's sandbox settings), then run this check again; until then no ticket can be opened."
		}
		return "Run this once in the project, in a terminal outside Claude Code: " + workspace.TurnOn + ", then run this check " +
			"again. A worktree then needs no write a sandbox refuses. If it still fails, let Git write under .factory/worktrees " +
			"in this project; until then no ticket can be opened."
	}

	if setting == workspace.Clone {
		said, done := try(true)
		if done != nil {
			return []Row{*done}
		}
		if said != "" {
			refused, done := try(false)
			if done == nil && refused == "" {
				return []Row{row(id, title, Fail, fmt.Sprintf("Git could not make a clone for a ticket here (%s), and workspace.isolation is "+
					"\"clone\", so no ticket can be opened. A Git worktree works here.", said),
					`Set workspace.isolation to "auto" or "worktree" in .factory/config.json. A sandbox that protects Git's settings file `+
						"refuses every new clone its own .git/config; a worktree needs no such write.")}
			}
			also := "."
			if refused != "" {
				also = " (" + refused + ")."
			}
			return []Row{row(id, title, Fail, fmt.Sprintf("Git could not make a clone for a ticket here (%s), and workspace.isolation is "+
				"\"clone\". A worktree could not be made here either%s", said, also), turnOn())}
		}
		return []Row{row(id, title, OK, fmt.Sprintf("Git %s makes each ticket's work its own clone under .factory/worktrees, %s, "+
			"as workspace.isolation \"clone\" says.", version, leftOut), "")}
	}

	refused, done := try(false)
	if done != nil {
		return []Row{*done}
	}
	if refused == "" {
		cleared := ""
		if setting == workspace.Auto && workspace.Remembered(s.project) != nil {
			workspace.Forget(s.project)
			cleared = " MACH had been keeping each ticket's work in its own clone on this machine, because Git could not make " +
				"worktrees here before; it can now, so new tickets get a worktree again."
		}
		return []Row{row(id, title, OK, fmt.Sprintf("Git %s makes each ticket's workspace as a Git worktree, %s.%s", version, leftOut, cleared), "")}
	}
	cloneSaid, done := try(true)
	if done != nil {
		return []Row{*done}
	}
	if setting == workspace.Worktree {
		if cloneSaid != "" {
			return []Row{row(id, title, Fail, fmt.Sprintf("Git could not make a worktree here (%s), and workspace.isolation is \"worktree\", "+
				"so no ticket can be opened. A clone could not be made here either (%s).", refused, cloneSaid), turnOn())}
		}
		keep := "To keep worktrees, run this once in the project, in a terminal outside Claude Code: " + workspace.TurnOn + "."
		if workspace.SettingOn(ctx, s.project) {
			keep = "To keep worktrees instead, let Git write in this repository's .git/worktrees folder and under .factory/worktrees " +
				"(" + workspace.Setting + " is already on, so turning it on would change nothing)."
		}
		return []Row{row(id, title, Fail, fmt.Sprintf("Git could not make a worktree here (%s), and workspace.isolation is \"worktree\", so no "+
			"ticket can be opened. A clone for each ticket works here.", refused),
			`Set workspace.isolation to "auto" or "clone" in .factory/config.json, and MACH keeps each ticket's work in its own clone. `+keep)}
	}
	if cloneSaid != "" {
		return []Row{row(id, title, Fail, fmt.Sprintf("Git could neither make a worktree here (%s) nor a clone for a ticket (%s).", refused, cloneSaid), turnOn())}
	}
	first := workspace.Remembered(s.project) == nil
	lead := "Git cannot make a worktree here, so "
	if first {
		workspace.Remember(s.project, refused, s.now())
		lead = fmt.Sprintf("Git could not make a worktree here (%s), which is what a sandbox protecting the repository's Git folders "+
			"produces, so ", refused)
	}
	return []Row{row(id, title, OK, lead+"MACH keeps each ticket's work in its own clone under .factory/worktrees, "+leftOut+". Nothing needs doing.", "")}
}

// worktreesWarn: leftover worktrees are reported to grow Claude Code's sandbox profile until a session fails, at 50 or
// more, so they are named long before that.
const worktreesWarn = 25

// checkWorktreeCount says how many worktrees Git lists for this project, and whose they are. A record whose folder is
// gone is dropped (git worktree prune, which touches no file). Nothing else is removed: a merged ticket's is removed by
// its cleanup, and one MACH did not make is the person's to remove.
func (s *session) checkWorktreeCount() []Row {
	const id, title = "workspace.count", "Worktrees Git lists"
	type entry struct {
		path  string
		stale bool
	}
	read := func() ([]entry, bool) {
		got := s.git("worktree", "list", "--porcelain")
		if !got.ok() {
			return nil, false
		}
		var found []entry
		for _, line := range strings.Split(got.Out, "\n") {
			if p, ok := strings.CutPrefix(line, "worktree "); ok {
				found = append(found, entry{path: p})
			} else if strings.HasPrefix(line, "prunable") && len(found) > 0 {
				found[len(found)-1].stale = true
			}
		}
		if len(found) > 0 {
			found = found[1:] // the first is the project itself
		}
		return found, true
	}
	entries, ok := read()
	if !ok {
		return []Row{row(id, title, NotChecked, "Git could not list this project's worktrees.", "Check that Git works in this folder.")}
	}
	pruned := 0
	if !s.opts.Quick {
		for _, e := range entries {
			if e.stale {
				before := len(entries)
				if s.git("worktree", "prune").ok() {
					if again, ok := read(); ok {
						entries, pruned = again, before-len(again)
					}
				}
				break
			}
		}
	}
	base := resolved(s.layout().Tickets())
	var open, finished, unknown, others, stale []string
	tickets := map[string]bool{}
	for _, e := range entries {
		if e.stale {
			stale = append(stale, e.path)
			continue
		}
		rel, err := filepath.Rel(base, resolved(e.path))
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			others = append(others, e.path)
			continue
		}
		ticket, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		var cell struct {
			Stage string     `json:"stage"`
			Rest  store.Rest `json:"-"`
		}
		if ticket == "." || ticket == "" || store.Read(s.layout().Ticket(ticket, "cell.json"), &cell) != nil {
			unknown = append(unknown, e.path)
		} else if cell.Stage == "merged" {
			if !contains(finished, ticket) {
				finished = append(finished, ticket)
			}
		} else {
			open = append(open, ticket)
			tickets[ticket] = true
		}
	}
	total := len(entries)
	var parts []string
	if len(open) > 0 {
		parts = append(parts, fmt.Sprintf("%d open %s (%d %s, lanes included)", len(tickets), plural(len(tickets), "ticket", "tickets"),
			len(open), plural(len(open), "worktree", "worktrees")))
	}
	if len(finished) > 0 {
		parts = append(parts, fmt.Sprintf("%d merged %s waiting for cleanup (%s)", len(finished), plural(len(finished), "ticket", "tickets"), listed(finished, 6)))
	}
	if len(unknown) > 0 {
		parts = append(parts, fmt.Sprintf("%d under .factory/worktrees with no ticket (%s)", len(unknown), listed(unknown, 3)))
	}
	if len(others) > 0 {
		parts = append(parts, fmt.Sprintf("%d that MACH did not make (%s)", len(others), listed(others, 3)))
	}
	if len(stale) > 0 {
		parts = append(parts, fmt.Sprintf("%d whose folder is gone and whose record Git could not drop", len(stale)))
	}
	detail := "Git lists no worktree besides the project."
	if total > 0 {
		detail = fmt.Sprintf("Git lists %d %s besides the project: %s.", total, plural(total, "worktree", "worktrees"), strings.Join(parts, "; "))
	}
	if pruned > 0 {
		detail += fmt.Sprintf(" MACH dropped %d %s whose folder was gone.", pruned, plural(pruned, "record", "records"))
	}
	var fixes []string
	if len(finished) > 0 {
		more := "."
		if len(finished) > 1 {
			more = ", and the same for the others."
		}
		fixes = append(fixes, fmt.Sprintf("Let MACH clean up the merged %s: /mach %s carries on to cleanup%s",
			plural(len(finished), "ticket", "tickets"), finished[0], more))
	}
	if len(unknown) > 0 {
		fixes = append(fixes, "Remove a leftover with: git worktree remove --force "+unknown[0])
	}
	if len(stale) > 0 {
		if s.opts.Quick {
			fixes = append(fixes, "Run /mach doctor, which drops them, or in a terminal: git worktree prune")
		} else {
			fixes = append(fixes, "Run in a terminal outside Claude Code: git worktree prune")
		}
	}
	crowded := total >= worktreesWarn
	if crowded && len(others) > 0 {
		fixes = append(fixes, "Remove the ones you no longer need with: git worktree remove <folder> (for example "+others[0]+")")
	}
	if crowded {
		detail += " That is many: Claude Code's sandbox is reported to stop working when a project has too many worktrees (at 50 or more), " +
			"until they are removed and the session is started again."
	}
	status := OK
	if crowded || len(unknown) > 0 || len(stale) > 0 || len(finished) > 0 {
		status = Warn
	}
	return []Row{row(id, title, status, detail, strings.Join(fixes, " "))}
}

// resolved is a path with its links followed, as far as they can be (a folder that is gone keeps its name).
func resolved(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	dir, base := filepath.Split(filepath.Clean(path))
	if dir != "" && dir != path {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(r, base)
		}
	}
	return path
}
