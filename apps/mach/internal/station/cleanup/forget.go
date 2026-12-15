package cleanup

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
)

// Forgotten is what cleanup kept for one finished ticket, and with --confirm what was deleted.
type Forgotten struct {
	TicketID string       `json:"ticket_id"`
	Refs     []RefCommit  `json:"refs"`
	Branch   *NamedCommit `json:"branch"`
	Archives []string     `json:"archives"`
	Left     []string     `json:"left"`
	Deleted  []string     `json:"deleted,omitzero"`
}

// ForgetResult is the answer of forget.
type ForgetResult struct {
	Status    string              `json:"status"` // "LISTED" or "FORGOTTEN"
	Confirmed bool                `json:"confirmed"`
	Tickets   []Forgotten         `json:"tickets"`
	Skipped   []map[string]string `json:"skipped"`
	Note      string              `json:"note"`
}

func (f *ForgetResult) Words() string {
	var b strings.Builder
	for _, t := range f.Tickets {
		fmt.Fprintf(&b, "%s: %d ref(s)", t.TicketID, len(t.Refs))
		if t.Branch != nil {
			fmt.Fprintf(&b, ", the branch %s", t.Branch.Name)
		}
		fmt.Fprintf(&b, ", %d archive(s)\n", len(t.Archives))
		for _, l := range t.Left {
			b.WriteString("  " + l + "\n")
		}
	}
	b.WriteString(f.Note)
	return b.String()
}

// runRecords are the run log's records by ticket, in file order.
func runRecords(project string) map[string][]RunRecord {
	by := map[string][]RunRecord{}
	data, err := os.ReadFile(filepath.Join(archiveFolder(project), RunLog))
	if err != nil {
		return by
	}
	for _, line := range strings.Split(string(data), "\n") {
		var r RunRecord
		if strings.TrimSpace(line) == "" || store.Unmarshal([]byte(line), &r) != nil {
			// a record of another shape still names its ticket
			var loose struct {
				TicketID string `json:"ticket_id"`
				ClosedAt string `json:"closed_at"`
			}
			if json.Unmarshal([]byte(line), &loose) != nil || loose.TicketID == "" {
				continue
			}
			r = RunRecord{TicketID: loose.TicketID, ClosedAt: loose.ClosedAt}
			var arch struct {
				Archive *string `json:"archive"`
			}
			_ = json.Unmarshal([]byte(line), &arch)
			r.Archive = arch.Archive
		}
		if ticketIDRE.MatchString(r.TicketID) {
			by[r.TicketID] = append(by[r.TicketID], r)
		}
	}
	return by
}

func forgetOne(ctx context.Context, project, id string, records []RunRecord) Forgotten {
	entry := Forgotten{TicketID: id, Refs: []RefCommit{}, Archives: []string{}, Left: []string{}}
	for _, r := range keptRefs(ctx, project, id) {
		entry.Refs = append(entry.Refs, RefCommit{Ref: r.name, Commit: r.sha})
	}
	// The way back a merged ticket's cleanup kept: the branch's last commit and the copy of its folder.
	if sha, _ := gitx.At(project).Out(ctx, "rev-parse", "--verify", "-q", landedRef(id)); sha != "" {
		entry.Refs = append(entry.Refs, RefCommit{Ref: landedRef(id), Commit: sha})
	}
	var recorded *NamedCommit
	for i := len(records) - 1; i >= 0 && recorded == nil; i-- {
		if k := records[i].KeptInGit; k != nil && k.Branch != nil {
			recorded = k.Branch
		}
	}
	if recorded != nil && ownBranch(id, recorded.Name) {
		name := recorded.Name
		tip, _ := gitx.At(project).Out(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+name)
		checkedOut := map[string]string{}
		for _, w := range worktrees(ctx, project) {
			if w.branch != "" {
				checkedOut[w.branch] = w.path
			}
		}
		switch {
		case tip == "": // gone already
		case tip != recorded.Commit:
			entry.Left = append(entry.Left, fmt.Sprintf("The branch %s is not deleted: it moved after cleanup kept it (it was at %s, it is at %s), so it may "+
				"hold work done since. Look at it with git log %s; delete it with git branch -D %s if nobody needs it.", name, recorded.Commit[:min(12, len(recorded.Commit))], tip[:12], name, name))
		case checkedOut[name] != "":
			entry.Left = append(entry.Left, fmt.Sprintf("The branch %s is not deleted: %s has it checked out.", name, checkedOut[name]))
		default:
			entry.Branch = &NamedCommit{Name: name, Commit: tip}
		}
	}
	folder := archiveFolder(project)
	var candidates []string
	for _, r := range records {
		if r.Archive != nil {
			candidates = append(candidates, *r.Archive)
		}
	}
	for _, name := range append(candidates, ".factory/archive/"+id+".tar.gz") {
		path := filepath.Join(project, name)
		info, err := os.Lstat(path)
		if err == nil && info.Mode().IsRegular() && filepath.Dir(path) == folder && strings.HasSuffix(name, ".tar.gz") && !slices.Contains(entry.Archives, rel(project, path)) {
			entry.Archives = append(entry.Archives, rel(project, path))
		}
	}
	if regular(keptCopy(project, id)) {
		entry.Archives = append(entry.Archives, rel(project, keptCopy(project, id)))
	}
	return entry
}

// Forget lists what cleanup kept for finished tickets (MACH's refs for them, a branch an older cleanup kept, their
// archives), and deletes exactly that with confirm. Never a ticket still open in the line, never the run log. id is
// one ticket, or "" with olderThan the days since a ticket was cleaned up.
func Forget(ctx context.Context, project, id string, olderThan *int, confirm bool, now time.Time) (*ForgetResult, error) {
	if (id == "") == (olderThan == nil) {
		return nil, refusal.New("forget-what", "Name one ticket (mach cleanup forget <ticket>) or give --older-than <days>, not both and not neither.")
	}
	if olderThan != nil && *olderThan < 0 {
		return nil, refusal.New("forget-days", "--older-than takes a number of days, 0 or more.")
	}
	byTicket := runRecords(project)
	open := func(ticket string) bool { return exists(filepath.Join(store.In(project).Tickets(), ticket)) }
	result := &ForgetResult{Tickets: []Forgotten{}, Skipped: []map[string]string{}, Confirmed: confirm}
	var tickets []string
	if id != "" {
		if err := checkID(id); err != nil {
			return nil, err
		}
		if open(id) {
			return nil, refusal.Newf("ticket-open", "%s is still open in the line (it has a folder, .factory/worktrees/%s), so nothing of it is listed or deleted. "+
				"Forget is for finished tickets.", id, id)
		}
		tickets = []string{id}
	} else {
		limit := now.Add(-time.Duration(*olderThan) * 24 * time.Hour)
		var all []string
		for t := range byTicket {
			all = append(all, t)
		}
		slices.Sort(all)
		for _, t := range all {
			records := byTicket[t]
			when, ok := store.Time(records[len(records)-1].ClosedAt)
			if !ok || when.After(limit) {
				continue
			}
			if open(t) {
				result.Skipped = append(result.Skipped, map[string]string{"ticket_id": t, "why": "still open in the line: it has a folder again"})
				continue
			}
			tickets = append(tickets, t)
		}
	}
	git := gitx.At(project)
	for _, t := range tickets {
		entry := forgetOne(ctx, project, t, byTicket[t])
		if len(entry.Refs) == 0 && entry.Branch == nil && len(entry.Archives) == 0 && len(entry.Left) == 0 && id == "" {
			continue
		}
		if confirm {
			entry.Deleted = []string{}
			var failed []string
			for _, r := range entry.Refs {
				if git.Do(ctx, "update-ref", "-d", r.Ref, r.Commit) == nil {
					entry.Deleted = append(entry.Deleted, r.Ref)
				} else {
					failed = append(failed, r.Ref)
				}
			}
			if entry.Branch != nil {
				if git.Do(ctx, "update-ref", "-d", "refs/heads/"+entry.Branch.Name, entry.Branch.Commit) == nil {
					entry.Deleted = append(entry.Deleted, entry.Branch.Name)
				} else {
					failed = append(failed, entry.Branch.Name)
				}
			}
			for _, name := range entry.Archives {
				if os.Remove(filepath.Join(project, name)) == nil {
					entry.Deleted = append(entry.Deleted, name)
				} else {
					failed = append(failed, name)
				}
			}
			if len(failed) > 0 {
				entry.Left = append(entry.Left, "Not deleted, because Git or the file system refused (it may have changed since it was listed): "+strings.Join(failed, ", ")+".")
			}
		}
		result.Tickets = append(result.Tickets, entry)
	}
	anything := slices.ContainsFunc(result.Tickets, func(f Forgotten) bool { return len(f.Refs) > 0 || f.Branch != nil || len(f.Archives) > 0 })
	switch {
	case confirm:
		result.Status, result.Note = "FORGOTTEN", "Deleted what is listed under deleted. runs.jsonl is kept."
	case anything:
		again := "mach cleanup forget " + id
		if id == "" {
			again = fmt.Sprintf("mach cleanup forget --older-than %d", *olderThan)
		}
		result.Status, result.Note = "LISTED", "Nothing was deleted. To delete exactly what is listed: "+again+" --confirm. runs.jsonl is kept either way."
	default:
		what := id
		if id == "" {
			what = fmt.Sprintf("a ticket finished %d or more days ago", *olderThan)
		}
		result.Status, result.Note = "LISTED", "Nothing is kept for "+what+"; nothing to delete."
	}
	return result, nil
}
