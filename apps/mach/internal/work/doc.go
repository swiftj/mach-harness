// Package work is a ticket's own record and everything that moves it: the ticket's folder
// (.factory/worktrees/<ticket>/) and its cell.json, the stages and what may follow what, the lifecycle log the Factory
// Floor reads, the judging rounds and a person's carry-on, the claim on a ticket's next step, parking, the dependencies a
// plan or an amendment adds, whether the readiness audit still lets building start, a small change's fixed rules, and
// the intent station's own commands (`mach intent <verb>`).
//
// Every other station imports this package to read and move a ticket:
//
//	t, err := work.Find(c, "LOCAL-001")           // refuses no-cell, ticket-id-invalid
//	cell, err := t.Update(func(c *work.Cell) error { c.Stage = work.Built; return nil })
//	t.Log().Record(work.Exited, "build", map[string]any{"outcome": "built"})
//
// Every station runs each command on a ticket through Ticket.RunStation (station.go): the take-over stop, the take-over
// watch, the ticket's clone kept in line with the project, and a refusal recorded as a gate, each station's differences
// given as a StationCall.
//
// This package is the one writer of cell.json, rounds.json, claim.json, displaced.json, takeover.json and
// lifecycle.jsonl. A change to cell.json goes through Ticket.Update, which holds the record's lock from the read to the
// write. The fields each other station owns (such as "verification" or "merged") are typed in stations.go and named on
// the Cell, so a station reads and writes them as fields; any other field of cell.json survives in Cell.Rest, which
// Cell.Extra and Cell.SetExtra read and write.
//
// The records of decision records it holds are the adr package's types, and the pure rules of the packages beside it
// (adr, policies, slice, scan, workspace, the issue rules) are called directly. What reads Git, a tracker or another
// station is a function value in needs.go, which internal/joined fills from the real packages and a test fills with
// stand-ins.
package work
