// Package brief is the brief side of Product Studio: the verbs of `mach studio` that define the product and each slice
// of it, on the product package's model, and the checks of what a product manager writes.
//
//	where, status, validate
//	project init|set; epic add|set|link|current
//	slice new|set|link|resume|pause|check|show|widen; slice mock add|remove|list
//	principle add|set|retire|list|publish; need add|set|retire|none|list|publish
//	prd import|list|show|map|settle|status|apply|draft|confirm
//	design import|list|show|map|settle|publish
//	policy list|accept
//
// Also exported for the other parts of Product Studio: the brief's and the case's grammar (Analyze, AnalyzeCase), the
// steps of epic add and slice new (AddEpic, StartSlice), a proposed map checked and applied (CheckMap, ApplyMap),
// publishing the principles (PublishPrinciples), a slice's design mocks for marking it ready (MocksForReady), and
// FenceLines, how any document is shown to a model, and whether a slice still holds the version it last agreed on
// with GitHub (UnchangedHere).
//
// It calls the hand-off and its ledger (shape/handoff), GitHub (shape/tracker) and the request cache
// (shape/requests) directly; publishing writes through the hand-off, the ready folder's one writer. What it needs from
// shaping, moving a project and the Factory is in needs.go.
//
// 0.38.1: skills/studio/scripts/prd.py, validate_brief.py, needs.py, design.py, mocks.py, small_change.py and those
// verbs of studio.py.
package brief
