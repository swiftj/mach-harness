package cleanup

import (
	"path/filepath"
	"sort"

	"mach/internal/store"
)

// KeptLanded is a ticket cleanup closed out as merged and kept a way back for: `cleanup reopen` can open it again, so a
// person's review that arrives later can still send it back to its builder.
type KeptLanded struct {
	TicketID string
	ClosedAt string // when cleanup closed it out, as the run log says
}

// Landed lists the tickets cleanup closed out as merged whose folder is kept (the kept copy, or an archive in
// .factory/archive), newest first, at most limit (0: all). A ticket whose folder is here again is left out: it is open.
// It reads the run log and looks for files only, never Git, so the Factory Floor can ask for it on every read. Whether
// the branch's last commit is still there is checked by reopen itself, which says what to do when it is not.
func Landed(project string, limit int) []KeptLanded {
	var out []KeptLanded
	for id, records := range runRecords(project) {
		last := records[len(records)-1]
		if last.Outcome != "merged" || exists(filepath.Join(store.In(project).Tickets(), id)) {
			continue
		}
		kept := regular(keptCopy(project, id))
		if !kept && last.Archive != nil {
			path := filepath.Join(project, *last.Archive)
			kept = regular(path) && filepath.Dir(path) == archiveFolder(project)
		}
		if kept {
			out = append(out, KeptLanded{TicketID: id, ClosedAt: last.ClosedAt})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, aok := store.Time(out[i].ClosedAt)
		b, bok := store.Time(out[j].ClosedAt)
		if aok && bok && !a.Equal(b) {
			return a.After(b)
		}
		if aok != bok {
			return aok
		}
		return out[i].TicketID > out[j].TicketID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}
