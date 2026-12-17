// Package review is the review station (`mach review <verb>`): whether review may start, who sits on the panel and on
// which model, the packet and the diffs for each round, each reviewer's vote, the tally and the outcome (approved,
// rejected and sent back for a fix, waiting for a person on High risk, escalated after the last round, or
// approved with notes that go back to the builder once: the notes pass, notes.go), a person's exception to a security blocker, nits and their cap, and a person's rating of a finding.
//
// Reviewers are models in fresh contexts; this package decides everything a program can decide. A reviewer never
// states a vote: a submission with a blocker is a REJECT, one without is an APPROVE. A security-class blocker of high or
// critical impact, from any seat, rejects the round whatever the count, at every tier; a blocker from the security seat
// does too unless the project switched review.security_veto off.
//
// This package is the one writer of a ticket's review/ folder (decision.json; round-<n>/packet.json, diff.patch,
// delta.patch, findings.md, notes-to-fix.md, person-findings.md, decision.json, ratings.json and votes/<seat>.json) and of
// review-findings-<n>.md, the copy of a round's findings the build station's revision works from (CopyFindings). The
// merge station voids an approval and sends a ticket back through Void and MergeSendBack, and writes its notes in
// review/ (merge-findings.md, merge-retry.md, merge-recheck.md) through MergeNote, so those records keep one writer. Rounds themselves (how many a ticket has, a person's carry-on) are work's.
//
// Other parts of MACH call the Station's methods directly: Start, Submit, Tally, ApproveHuman, SendBack, Except, Rate,
// Status, SkipNotes, FixNotesFirst, and ExceptionState (the run station's walkthrough offers an exception only where Except would accept it).
// The build station records the builder's answers to a notes pass through WaitingNotes, NotesFixing and RecordNoteAnswers.
package review
