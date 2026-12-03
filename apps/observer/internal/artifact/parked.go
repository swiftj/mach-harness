package artifact

import (
	"encoding/json"
	"os"
)

// A ticket a person parked (0.37.0): the "parked" record MACH keeps in the live cell's cell.json
// (skills/intent/scripts/parking.py), read so the Factory Floor can say who parked it, when and why.
//
// The lifecycle event ticket.parked carries codes only, by design: the name and the person's words
// are read here. Only the live cell is read; a finished ticket is not parked. Nothing here writes.

// Parking is the record of a ticket a person parked.
type Parking struct {
	// By is the name MACH recorded (one line, at most MaxApproverName characters); nil when none.
	By *string
	// At is when, as MACH wrote it.
	At *string
	// Why is the person's words, raw: the server scrubs and bounds them.
	Why *string
	// Via is "terminal" or "floor"; "" when the record says neither.
	Via string
	// Stage is the stage it was at, as recorded (the server keeps only a known stage).
	Stage string
	// Needs is what it waited for when it was parked (run.py next's needs), as recorded.
	Needs string
}

const maxCellJSON = 4 << 20

// ReadParked reads a ticket's parking record from its live cell.json; nil when the ticket is not
// parked, has no live cell, or its cell.json cannot be read.
func ReadParked(root, ticket string) *Parking {
	if !ticketRe.MatchString(ticket) || len(ticket) > 128 || root == "" {
		return nil
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer r.Close()
	data, _, err := readFile(r, ".factory/worktrees/"+ticket+"/cell.json", maxCellJSON)
	if err != nil {
		return nil
	}
	var cell struct {
		Parked map[string]any `json:"parked"`
	}
	if json.Unmarshal(data, &cell) != nil || cell.Parked == nil {
		return nil
	}
	p := cell.Parked
	at := textOf(p["at"])
	if at == nil {
		return nil // parking.of: a record without its moment is not a parking
	}
	word := func(k string) string {
		s, _ := p[k].(string)
		if len(s) > 40 {
			return ""
		}
		return s
	}
	return &Parking{By: nameOf(p["by"]), At: at, Why: textOf(p["why"]), Via: word("via"), Stage: word("stage"), Needs: word("needs")}
}
