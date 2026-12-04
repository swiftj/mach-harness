// Package observe is the observe station: it learns from finished tickets. It reads the run log the cleanup station
// appends one line to for every finished ticket (.factory/archive/runs.jsonl), the tickets still open and the last
// readiness audit, and from them it
//
//   - measures the Factory's scorecard (judging rounds, first-pass rate, escalations, test-first discipline) and the
//     problems that recur across tickets (review blockers, the builder's deviations, verification failures, test
//     files that are slow in several tickets), and writes them to .factory/observations/metrics.json (Collect);
//   - checks the observer's written report against those numbers and files it, never overwriting an earlier one
//     (FileReport), and files the report's proposals as one factory-tuning ticket, with the slow-test proposals as
//     a ticket of their own (FileTicket);
//   - watches each measure with a control band and the four Western Electric zone rules, records each signal once,
//     says one fixed line when a measure is outside its band, and makes an observe pass due on a tier-3 breach
//     (Bands, RecordBands, Dismiss);
//   - says whether an observe pass is due (Due): observe.every finished tickets since the last pass, or a band.
//
// It measures and files. It never edits REVIEW.md, CLAUDE.md, AGENTS.md or a skill: a proposed rule change becomes a
// ticket and goes through the Factory like any other work. The bands start nothing and file nothing.
//
// The Factory evals (past tickets replayed when the Factory's rules change) are the evals package beneath this one.
//
// 0.38.1: skills/observe/scripts/observe.py, and cleanup.py observe_due with run.py bands_due.
//
// The records this package writes, all under .factory/observations: metrics.json, observation-<date>[-n].md,
// last-pass.json, filed.json, bands-log.jsonl and bands-dismissed.json.
package observe
