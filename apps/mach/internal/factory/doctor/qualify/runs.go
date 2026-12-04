package qualify

import (
	"mach/internal/store"
)

// runRecord is what qualification reads of one finished ticket's line of .factory/archive/runs.jsonl, which the cleanup
// station writes: which archive it kept, and which approved commit it landed. Read only.
type runRecord struct {
	TicketID    string  `json:"ticket_id"`
	Archive     *string `json:"archive"`
	Integration *struct {
		ApprovedCommit *string    `json:"approved_commit"`
		Rest           store.Rest `json:"-"`
	} `json:"integration"`
	Rest store.Rest `json:"-"`
}

// runRecords is every run record of a ticket, oldest first (0.38.1 intake.Factory.run_records).
func runRecords(project, ticket string) []runRecord {
	all, _, err := store.Events[runRecord](store.In(project).Archive("runs.jsonl"))
	if err != nil {
		return nil
	}
	var found []runRecord
	for _, r := range all {
		if r.TicketID == ticket {
			found = append(found, r)
		}
	}
	return found
}

// heldHere is the files of this ticket's archive when this machine built it (the run record that names the same approved
// commit), and where its evidence is: "here" (its archive is read), "not_kept" (this machine built it and cleanup kept
// no archive) or "elsewhere" (another machine built it).
func heldHere(project, ticket, approved string) (map[string][]byte, string) {
	if ticket == "" {
		return nil, "elsewhere"
	}
	runs := runRecords(project, ticket)
	for i := len(runs) - 1; i >= 0; i-- {
		r := runs[i]
		if r.Integration == nil || r.Integration.ApprovedCommit == nil || *r.Integration.ApprovedCommit != approved {
			continue
		}
		archive := ""
		if r.Archive != nil {
			archive = *r.Archive
		}
		files := archiveFiles(project, archive, ticket)
		if len(files) > 0 || r.Archive != nil {
			return files, "here"
		}
		return files, "not_kept"
	}
	return nil, "elsewhere"
}
