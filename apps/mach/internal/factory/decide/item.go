package decide

import (
	"fmt"
	"slices"
	"strings"

	"mach/internal/adr"
	"mach/internal/config"
	"mach/internal/factory/decide/explain"
	"mach/internal/factory/decide/loose"
	"mach/internal/factory/decide/timing"
	"mach/internal/station/review"
	"mach/internal/work"
)

// SizeFact is the size of a change awaiting a person's approval (0.52.0), from the round's review packet, and the
// sentence that says it: past the project's size for one review, it says where a reading order is.
type SizeFact struct {
	ProductLines int    `json:"product_lines"`
	ProductFiles int    `json:"product_files"`
	TotalLines   int    `json:"total_lines"`
	Large        bool   `json:"large"`
	Words        string `json:"words"`
}

// sizeFact is the size of the change the round in folder reviewed; nil when its packet has none.
func sizeFact(folder string) *SizeFact {
	a := review.RoundSize(folder)
	if a == nil {
		return nil
	}
	return &SizeFact{ProductLines: a.ProductLines, ProductFiles: a.ProductFiles, TotalLines: a.TotalLines, Large: a.Large, Words: review.SizeWords(a)}
}

// record is one waiting ticket's situation and options. At most three options that move the ticket on, then "Park
// it" (offered for every ticket described here, never recommended, never the option dropped). Abandoning is never
// listed: where 0.38.1 listed it, it is kept apart for decide do, on the person's own explicit request. "Skip for now"
// is the skill's own and never listed here.
func (l *lister) record(id, state string, step explain.Step, report *explain.Report) *Ticket {
	t := l.ticket(id)
	cell := loose.Read(t.Path("cell.json"))
	hasCell := loose.Exists(t.Path("cell.json"))
	stage := cell.S("stage")
	facts := l.situation(state, step, report, cell, hasCell)
	item := &Ticket{TicketID: id, State: state, Situation: facts, ShowFirst: []string{}, DecideCommand: l.n.runSkill() + " decide " + id, Warnings: []string{}}
	var options []Option
	rule := ""

	// Another worker's fresh claim is said, never a reason to hold a decision back. A claim a stopped Factory
	// execution left is nobody's, so it is not said.
	var claim *ClaimFact
	if hasCell {
		claim = l.freshClaim(t, stage, l.mine)
	}
	if claim != nil && l.n.HeldBy != nil && l.n.HeldBy(l.c, id) == "" {
		claim = nil
	}
	if claim != nil && state == "product-answer" && claim.Step == "plan" {
		claim = nil // the contract engineer's own claim, left when it stopped with its question
	}
	if claim != nil {
		facts.Claim = claim
		item.Warnings = append(item.Warnings, claimWarning(claim))
	}
	showFirst := func(path string) { item.ShowFirst = append(item.ShowFirst, relTo(l.project, path)) }

	switch state {
	case "approval":
		decision := loose.Read(t.Path("review", "decision.json"))
		findings := explain.RoundFolder(t.Dir, decision) + "/findings.md"
		for _, reason := range first(decision.Strs("human_approval_reasons"), 5) {
			facts.ApprovalReasons = append(facts.ApprovalReasons, explain.Clean(reason, 200))
		}
		facts.Size = sizeFact(explain.RoundFolder(t.Dir, decision))
		if c, err := t.Cell(); err == nil {
			facts.NotesPass = review.NotesFactOf(t, c)
		}
		if isFile(findings) {
			showFirst(findings)
			options = append(options, option("approve", "Approve the change",
				"The review station records the person's approval of this round, and the line carries the ticket on to its next step.", "approve "+id, false))
			// 0.54.0: the round's important notes fixed first, once, using no round (the setting being off, or this life's
			// pass made earlier, is why they were not).
			if n := review.NotesOffer(t); n > 0 {
				options = append(options, option("fix-notes", "Have the notes fixed first", fmt.Sprintf("The builder fixes or answers each of the "+
					"round's %d important notes once, using no round: the change is verified and reviewed again and comes back for approval.", n),
					"decide do "+id+" fix-notes", false))
			}
		} else {
			// A person approves only after reading what the panel found. A missing findings file is not rewritten here;
			// sending it back gets a new round with new findings.
			facts.Note = "Approving is not offered because the review findings for this round are missing from the ticket's folder, and a person " +
				"reads the findings before approving. Send it back with what you want looked at: the builder revises it, and the review panel " +
				"reviews it again and writes new findings for you to read."
		}
		a := t.Allowance()
		round, isRound := decision.Int("round")
		last := isRound && round-a.RoundsBase >= a.Limit(l.cfg)
		does := "The review station records the person's reason as the finding to answer, and the builder revises; it uses one of the ticket's rounds."
		if last {
			does = "The review station records the person's reason, and as the ticket has no rounds left the builder also gets one more round, " +
				"with the reason as the finding and the guidance."
		}
		options = append(options, option("send-back", "Send it back", does, fmt.Sprintf(`send-back %s "<why>"`, id), true), abandonOption(id, ""))
	case "notes-pass":
		if c, err := t.Cell(); err == nil {
			facts.NotesPass = review.NotesFactOf(t, c)
			if facts.NotesPass != nil && isFile(facts.NotesPass.File) {
				showFirst(facts.NotesPass.File)
			}
		}
		o := option("wait", "Let the builder fix them", "Nothing changes: the builder fixes or answers each note once, then the change is verified "+
			"and reviewed again. It uses no round.", "", false)
		o.Recommended = true
		options = append(options, o, option("skip-notes", "Go on without fixing them", "The review station records the person's word under "+
			"their name, and the panel's approval of the round is in force again: the ticket goes on to the merge, or to a person's approval where "+
			"one is needed. The notes stay notes, shown on the pull request and in the change record.", "decide do "+id+" skip-notes", false))
	case "merge":
		options = append(options, option("merge", "Merge it now", "The merge station, run for a person, lands exactly the approved commit, or refuses.",
			"merge "+id, false), abandonOption(id, ""))
	case "pull-request":
		facts.PullRequest = optStr(cell, "pull_request", 200)
		if l.mergeKeptForAPerson(cell.S("risk")) {
			options = append(options, option("merge", "Merge the pull request",
				"The merge station, run for a person, merges the pull request at the approved commit, or refuses.", "merge "+id, false))
		} else {
			options = append(options, runAgain(id, "The merge station checks the pull request again and lands it if it can.", "Check it again"))
		}
		options = append(options, sendBackWithReview(id, "pull-request", ""), abandonOption(id, "; the pull request stays open on the platform"))
	case "changes-requested":
		review := cell.Obj("pull_request_review")
		facts.PullRequest = optStr(cell, "pull_request", 200)
		facts.ReviewBy = []string{}
		for _, name := range first(review.Strs("by"), 10) {
			facts.ReviewBy = append(facts.ReviewBy, explain.Clean(name, 80))
		}
		o := sendBackWithReview(id, state, "")
		o.Recommended = true
		options = append(options, o, option("merge-anyway", "Merge anyway", "The merge station, run for a person, merges the pull request as it is, "+
			"over the review that asked for changes, and its merge record names who had asked for them.", "decide do "+id+" merge-anyway", false))
	case "landed":
		item.landed = stage
		if stage != "merged" {
			item.landed = "closed"
		}
		facts.PullRequest = optStr(cell, "pull_request", 200)
		options = append(options, sendBackWithReview(id, state, item.landed))
	case "landed-elsewhere":
		if stage == "approved" {
			options = append(options, option("merge", "Merge this copy as well", "The merge station, run for a person, brings main into this copy and lands "+
				"only what it still changes, or closes it out as merged when everything in it is already on main.", "merge "+id, false))
		} else {
			options = append(options, runAgain(id, "The line builds this copy to the end in this conversation, then lands only what it still changes on top "+
				"of main, or closes it out when everything in it is already on main.", "Carry this copy on"))
		}
		options = append(options, abandonOption(id, ""))
	case "already-on-main":
		options = append(options, runAgain(id, "Cleanup closes this copy out as merged, as the commit that landed first, and removes its folder.", "Close it out"))
	case "merge-stopped":
		retry := cell.Obj("merge_retry")
		if step.NeedsIs("merge-retry") && cell.IsObj("merge_retry") {
			// The merge's tests failed twice, every failing test outside this ticket's files: no round was used.
			facts.Summary = "The merge stopped: with the current main merged in, the tests failed twice, and every failing test is outside the " +
				"files this ticket changed. It was not sent back, and no round was used."
			mr := &MergeRetryFact{Tests: []string{}, At: optStr(retry, "at", 40)}
			for _, name := range first(retry.Strs("tests"), 10) {
				mr.Tests = append(mr.Tests, explain.Clean(name, 200))
			}
			if n, ok := retry.Int("stops"); ok {
				mr.Stops = &n
			}
			facts.MergeRetry = mr
			if note := t.Path("review", "merge-retry.md"); isFile(note) {
				showFirst(note)
			}
			o := option("retry-merge", "Try the merge again", "The merge station, run for a person, runs the tests again on the branch as the merge left it, "+
				"and merges if they pass; a failure in this ticket's own files sends it back to the builder as before.", "decide do "+id+" retry-merge", false)
			o.Recommended = true
			options = append(options, o, option("send-to-builder", "Send it back to the builder", "The merge station gives the failure to the builder as "+
				"findings, as it did before this stop: the builder revises the ticket, which uses one of its rounds.", "decide do "+id+" send-to-builder", false))
		} else {
			options = append(options, runAgain(id, "The merge station tries again under the same checks.", ""))
		}
		options = append(options, abandonOption(id, ""))
	case "answers":
		var questions []Question
		if !cell.IsObj("product") {
			questions = OpenQuestions(t.Path("spec.md"))
		}
		options = append(options, option("interview", "Answer the questions", "The intent skill continues the interview in this conversation, one question at a time.",
			l.n.intentSkill()+" "+id, false))
		if len(questions) > 0 {
			// Each open question answered in writing (or left open): grooming folds them in as the person's answers.
			item.Questions = questions
			options = append(options, option("answers", "Write the answers", "The person writes an answer to each open question, or leaves it open, and "+
				"grooming folds them into the spec as their answers.", "answers "+id, false))
		}
		options = append(options, abandonOption(id, ""))
		rule = "Only the product owner's answers settle open questions; nothing else moves this ticket."
	case "policy-owner":
		if held := explain.PolicyFactsOf(t.Dir, cell); held != nil {
			facts.Concerns = first(held.OpenConcerns, maxCauses)
		}
		if spec := t.Path("spec.md"); isFile(spec) {
			showFirst(spec)
		}
		var named []string
		for _, c := range facts.Concerns {
			if polIDRE.MatchString(c.StatementID) {
				named = append(named, c.StatementID)
			}
		}
		if cell.IsObj("product") {
			facts.Note = "This slice came from Product Studio: its product manager records the owner's acceptance there, or changes the spec, in a new revision of the slice."
			options = append(options, option("wait", "Wait for the new revision",
				"Nothing changes here; the next intake gives the ticket the slice's new revision from Product Studio.", "", false))
		} else {
			pol := "<POL-id>"
			if len(named) == 1 {
				pol = named[0]
			}
			options = append(options, option("accept", "Record the owner's acceptance", "The intent station records the policy owner's acceptance of the "+
				"concern in their words, under the name given, checked against the pack's owner where the pack names GitHub logins; the spec is then "+
				"finalized again.", fmt.Sprintf(`policy accept %s %s "<their words>"`, id, pol), true),
				option("interview", "Change the spec", "The intent skill continues the interview so the spec meets the statement; the concern is then "+
					"marked 'spec changed' and the spec is finalized again.", l.n.intentSkill()+" "+id, false))
		}
		options = append(options, abandonOption(id, ""))
	case "product-answer":
		options, rule = l.productAnswer(id, cell, facts)
	case "build-gate":
		gate := explain.RefusedGate(loose.Lines(t.Path("lifecycle.jsonl")), "build")
		facts.Gate = &GateFact{Gate: optStr(gate, "gate", 60), ReasonCode: optStr(gate, "reason_code", 60), Task: optStr(gate, "task", 20)}
		if gate.S("reason_code") == "suite-time-limit" {
			// The whole suite ran into its time limit. That is not a test failure and it used no round.
			limited := l.suiteTimeFacts(t, gate)
			facts.SuiteTime, facts.Summary = limited, limited.Summary
			options = append(options, option("suite-time", "Give the suite more time", fmt.Sprintf("MACH sets audit.timeouts.test in .factory/config.json to "+
				"%d seconds (%s), on your word, and the %s runs again with it, using no round.", limited.ProposedSeconds, limited.ProposedBasis, limited.Where),
				"decide do "+id+" suite-time", false))
			rule = "The suite was stopped by its time limit, not by a failing test: more time lets the same run finish, and nothing in the work has to change."
		}
		options = append(options, buildGateOptions(t, stage, gate)...)
	case "escalated", "stuck":
		options = l.stuck(t, state, report, facts, showFirst)
	case "security-veto":
		veto := exceptionState(l.c, t)
		if veto == nil {
			veto = &ExceptionOffer{Mode: "new"}
		}
		facts.Vetoing = append([]string{}, veto.Open...)
		if report.FindingsFile != nil {
			showFirst(t.Path(*report.FindingsFile))
		}
		options = append(options, option("revise", "Let the builder fix it",
			"The builder revises the change to answer the findings, which uses one of the ticket's rounds.", id, false))
		if len(veto.Open) > 0 {
			options = append(options, exceptionOption(id, veto.Mode, veto.Open))
		}
		options = append(options, abandonOption(id, ""))
	case "main-conflict":
		conflict := cell.Obj("main_conflict")
		cf := &ConflictFact{Files: []string{}, Folder: optStr(conflict, "folder", 300), During: optStr(conflict, "during", 20)}
		for _, f := range first(conflict.Strs("files"), 10) {
			cf.Files = append(cf.Files, explain.Clean(f, 200))
		}
		stopped := conflict.IsObj("builder_stopped")
		if stopped { // the builder's reason, said once, as its words (data)
			cf.BuilderSaid = optStr(conflict.Obj("builder_stopped"), "reason", 600)
		}
		facts.Conflict = cf
		// The Factory's own way first, and recommended: the builder resolves it. A person who resolved it themself may
		// say so (never suggested: MACH never asks a person to fix a branch by hand). Then planning again, then abandon.
		between := conflict.S("during") == "between tasks"
		then := "The ticket is then verified and reviewed again."
		if between {
			then = "The build then carries on from the merge."
		}
		label, does, route := "Let the builder resolve it", "The builder merges the main branch into the ticket's branch, resolves the conflict keeping "+
			"both changes, and runs the tests. "+then, "resolve-main "+id
		if stopped {
			label, does, route = "Let the builder try again", "The builder tries again with its earlier reason and what the person says to do: it merges "+
				"the main branch into the ticket's branch, resolves the conflict keeping both changes, and runs the tests. "+then,
				fmt.Sprintf(`resolve-main %s "<guidance>"`, id)
		}
		o := option("resolve-main", label, does, route, false)
		o.Recommended = true
		after := "the ticket is verified and reviewed again."
		if between {
			after = "the build carries on."
		}
		options = append(options, o, runAgain(id, "MACH checks the person's merge on the ticket's branch (main in it, nothing left unresolved, the spec "+
			"unchanged), records it as theirs, and "+after, "I resolved it: carry on"))
		if replanAllowed(t, stage) {
			options = append(options, replanOption(id))
		}
		options = append(options, abandonOption(id, ""))
	case "exception-expired":
		veto := exceptionState(l.c, t)
		for _, ref := range first(step.Exceptions, 10) {
			facts.Expired = append(facts.Expired, explain.Clean(ref, 40))
		}
		if facts.Expired == nil {
			facts.Expired = []string{}
		}
		if veto != nil && veto.Mode == "renew" {
			options = append(options, exceptionOption(id, veto.Mode, veto.Open))
		}
		if cannot := t.CannotCarryOn(); cannot != "" {
			facts.Note = cannot // said, so the fix the summary leads to is never dropped in silence
		} else {
			o := carryOnOption(id)
			o.Label = "Let the builder fix it"
			o.Does = "The builder gets a round on the same branch to fix the security finding, with what the person says to do; nothing already built " +
				"is redone, and verification and review then run again as normal."
			options = append([]Option{o}, options...) // carry-on first
			facts.Stopped = stoppedFacts(l.project, t, report)
			if facts.Stopped.Station == nil {
				facts.Stopped.Station = explain.Ptr("review") // the security veto stands again
			}
		}
		options = append(options, abandonOption(id, ""))
	case "bronze":
		options = append(options, option("audit", "Audit the repository again",
			"The audit station measures the project's own folder again; only a Gold or Silver tier lets this ticket build.", "audit", false), abandonOption(id, ""))
	case "interrupted":
		facts.Interrupted = &InterruptedFact{At: explain.Opt(step.StoppedAt, 40), Why: explain.Opt(step.Why, 40)}
		facts.Summary = orStr(explain.Clean(step.Reason, 1000), Summary[state])
		options = append(options, option("resume", "Carry on", "MACH lifts the stop and the same step starts again from where the ticket's records are; "+
			"nothing done so far is redone, and no attempt or round is used.", "decide do "+id+" resume", false), abandonOption(id, ""))
		rule = "The stop was caused by errors outside the work (the API or the network), not by the work itself, so carrying on is the way forward once the connection is back."
	case "parked":
		standing := explain.Parking(cell)
		if standing == nil {
			standing = step.Parked
		}
		if standing == nil {
			standing = &work.Parking{}
		}
		facts.Parking = explain.ParkingFactsOf(standing)
		facts.Parking.SourceFile = ""
		facts.Reason = nil // the next step's sentence repeats the parking's: said once, in parking.words
		options = append(options, unparkOption(id, explain.Val(standing.Stage)), abandonOption(id, ""))
	case "stopped":
		hold := l.held[id]
		facts.Parked = &HeldFact{Reason: optStr(hold, "reason", explain.Limit), At: optStr(hold, "at", 40)}
		if hold.S("code") == "not-the-work" {
			facts.Summary = orStr(explain.Clean(hold.S("reason"), 1000), Summary["interrupted"])
			options = append(options, option("retry", "Carry on", "The Factory clears this ticket's hold and starts the same step again on its next pass, "+
				"from where the ticket's records are; nothing done so far is redone, and no round is used.", "factory resume --retry "+id, false),
				runAgain(id, "The line runs the ticket in this conversation, station by station, stopping wherever a person is needed.", "Run it here"),
				abandonOption(id, ""))
			rule = "The Factory stopped it for errors outside the work (the API or the network), not for the work itself, so carrying on is the way " +
				"forward once the connection is back."
		} else {
			if !strings.HasPrefix(hold.S("reason"), "Its risk tier") {
				// A ticket stopped for its risk tier is stopped again on the next pass: retrying it unattended cannot help.
				options = append(options, option("retry", "Let the Factory retry", "The Factory clears this ticket's hold and its attempt count, and the "+
					"supervisor may run it again on a later pass.", "factory resume --retry "+id, false))
			}
			options = append(options, runAgain(id, "The line runs the ticket in this conversation, station by station, stopping wherever a person is needed.",
				"Run it here"), abandonOption(id, ""))
		}
	case "dependency":
		// Nothing is wrong; the build starts by itself once what it depends on is merged. Neither choice is recommended.
		var names []string
		for _, w := range first(step.WaitsFor, 10) {
			if w.SliceID == "" {
				continue
			}
			facts.Dependencies = append(facts.Dependencies, DependencyWait{SliceID: explain.Clean(w.SliceID, 20), TicketID: explain.CleanP(w.TicketID, 40),
				State: explain.Clean(w.State, 40), From: explain.Clean(w.From, 200)})
			names = append(names, w.SliceID)
		}
		waitsOn := orStr(strings.Join(names, ", "), "the slice it depends on")
		options = append(options, option("build-anyway", "Build it now anyway", fmt.Sprintf("MACH records the person's word, with their reason, that the "+
			"build starts now without waiting for %s to be merged; the wait is not raised again for it, and the builder may meet work that is not on "+
			"the main branch yet.", waitsOn), fmt.Sprintf(`decide do %s build-anyway --reason "<why>"`, id), true))
	case "large-slice":
		options, rule = l.largeSlice(t, facts)
	case "worker-in-cell":
		held := claim
		if held == nil {
			held = l.freshClaim(t, stage, "")
		}
		if len(item.Warnings) == 0 {
			if held != nil {
				facts.Claim = held
				item.Warnings = append(item.Warnings, claimWarning(held))
			} else {
				item.Warnings = append(item.Warnings, "Another worker was handed this ticket's step and may still be at work.")
			}
		}
		step := ""
		if held != nil {
			step = held.Step
		}
		factoryRun := l.n.FactoryRun != nil && l.n.FactoryRun(l.c, id)
		options = append(options, option("wait", "Let it carry on", "Nothing changes: the other worker carries on, and its claim lapses by itself if it stops.", "", false),
			option("take-over", "Take it over", takeOverDoes(step, factoryRun), id+" --take-over", false))
	case "adr-conflict":
		options = l.adrConflict(t, cell, facts, &item.ShowFirst)
	case "adr-acceptance":
		planned := explain.Planned(cell)
		var waiting []string
		for _, w := range adr.PendingAcceptance(planned, explain.Acceptances(cell)) {
			if adrIDRE.MatchString(w) {
				waiting = append(waiting, w)
			}
		}
		proposed := map[string]adr.PlannedADR{}
		for _, p := range planned.Proposed {
			proposed[p.ID] = p
		}
		for _, w := range waiting {
			if p, ok := proposed[w]; ok {
				facts.Proposed = append(facts.Proposed, ProposedADR{ID: w, Title: explain.Opt(p.Title, 200), File: explain.Opt(p.File, 200)})
				if file := t.Path("repo", p.File); p.File != "" && isFile(file) {
					showFirst(file)
				}
			}
		}
		if facts.Proposed == nil {
			facts.Proposed = []ProposedADR{}
		}
		if len(waiting) > 0 {
			label := "Accept the ADRs"
			if len(waiting) == 1 {
				label = "Accept the ADR"
			}
			options = append(options, option("accept", label, fmt.Sprintf("The intent station sets %s to accepted on this ticket's branch, under the person's "+
				"name, and commits it; it lands on the main branch with the change, and the build may start.", strings.Join(waiting, ", ")),
				"adr accept "+id+" "+strings.Join(waiting, " "), false))
		}
		if replanAllowed(t, stage) {
			options = append(options, replanOption(id))
		}
		options = append(options, abandonOption(id, ""))
	case "adr-fix":
		facts.ADRProblems = []string{}
		if listing, err := adr.MainListing(l.c, l.project, l.cfg.ADR, ""); err == nil { // the facts are advice; the options stand without them
			for _, p := range first(listing.Problems, 5) {
				facts.ADRProblems = append(facts.ADRProblems, explain.Clean(p, 300))
			}
		}
		options = append(options, runAgain(id, "The line reads the architecture decisions again and, once they can be read, the contract engineer plans the ticket.",
			"Check again"), abandonOption(id, ""))
	case "adr-baseline":
		facts.MissingTopics = []Topic{}
		for _, topic := range first(step.MissingTopics, 20) {
			facts.MissingTopics = append(facts.MissingTopics, Topic{Topic: explain.Clean(topic, 40), Description: adr.DescribeTopic(topic)})
		}
		options = append(options, option("draft", "Draft the baseline", "The run skill reads the repository's committed files and drafts one proposed "+
			"ADR per missing topic in the project's own folder's working tree; an engineer corrects, accepts and commits them by pull request.", "adr baseline", false),
			option("new", "Write one decision", "The run skill asks a few questions and writes one decision as a proposed ADR; it covers a topic once it "+
				"names it, is accepted and is committed on the main branch.", `adr new "<decision>"`, true),
			runAgain(id, "The line reads the architecture decisions again and, once every required topic is covered, the contract engineer plans the ticket.",
				"Check again"))
	}
	// Where a planned, building or built ticket's time went, as data, never a choice.
	if stage == "planned" || stage == "building" || stage == "built" {
		if timed := timing.Of(t.Dir); len(timed.Lines) > 0 {
			facts.Time = &timed
		}
	}
	// A person's amendments of the slice's spec are said wherever the ticket is described, as data. Undoing the newest
	// one, and changing the slice's scope here, are offered where the intent station accepts them; never recommended.
	if hasCell {
		facts.Amendments = amendmentFacts(l.project, t, cell)
	}
	pending := cell.IsObj("amendment_open")
	if pending {
		o := cell.Obj("amendment_open")
		facts.AmendmentOpen = &OpenDecision{By: explain.Clean(o.S("by"), 80), At: explain.Clean(o.S("at"), 40), Words: explain.Clean(o.S("words"), 4000)}
	}
	if hasCell && amendAllowed(t, cell) && state != "worker-in-cell" && state != "parked" && state != "dependency" && state != "large-slice" {
		var extra []Option
		all := []loose.Obj{}
		for _, a := range cell.Objs("amendments") {
			if _, ok := a.Int("n"); ok {
				all = append(all, a)
			}
		}
		if n := len(all); n > 0 && (all[n-1].Null("undone") || all[n-1].False("undone")) {
			extra = append(extra, amendUndoOption(id, all[n-1].I("n")))
		}
		if state != "product-answer" && !pending { // answering the question is how its scope changes there
			extra = append(extra, amendOption(id, cell.IsObj("product")))
		}
		at := slices.IndexFunc(options, func(o Option) bool { return o.Key == "abandon" })
		if at < 0 {
			at = len(options)
		}
		options = slices.Insert(options, at, extra...)
	}
	if hold, ok := l.held[id]; ok && state != "stopped" {
		facts.Parked = &HeldFact{Reason: optStr(hold, "reason", explain.Limit), At: optStr(hold, "at", 40),
			Note: "The Factory also stopped this ticket for a person; it runs it again only after a person says so (factory resume --retry)."}
	}
	// Never a state with no way forward but abandoning.
	if len(options) > 0 && !slices.ContainsFunc(options, func(o Option) bool { return o.Key != "abandon" }) {
		options = append([]Option{runAgain(id, "The line reads the ticket's records again and carries it on from where they say it is.", "Check it again")}, options...)
	}
	// Park is offered for every ticket described here, after the choices that move it on. At most three that move the
	// ticket on, then Park.
	var ahead, givenUp []Option
	for _, o := range options {
		switch o.Key {
		case "abandon":
			givenUp = append(givenUp, o)
		case "park":
		default:
			ahead = append(ahead, o)
		}
	}
	room := 4
	var parks []Option
	if state != "parked" && state != "landed" { // a landed ticket waits for nothing: there is nothing to park
		parks = []Option{parkOption(id)}
		room = 3
	}
	// Abandon is never offered (the owner's rule: a stopped ticket gets a targeted fix on its existing work). It is
	// kept off the list; decide do carries it out only on the person's own explicit request, where 0.38.1 listed it.
	options = append(first(ahead, room), parks...)
	if rule != "" && len(options) > 0 && !slices.Contains([]string{"amend", "amend-undo", "park", "unpark"}, options[0].Key) {
		options[0].Recommended = true
	}
	mark(options, state, claim != nil)
	item.Options = options
	if len(givenUp) > 0 {
		unlisted := []Option{givenUp[0]}
		mark(unlisted, state, claim != nil)
		item.abandon = &unlisted[0]
	}
	if step.Stop && step.Needs != nil && *step.Needs != "parked" {
		item.Needs = step.Needs
	}
	item.Recommendation = Recommendation{Basis: "judgement"}
	if rule != "" {
		item.Recommendation = Recommendation{Basis: "rule", Why: rule}
	}
	return item
}

// stuck is the options of a ticket stopped for a person after its rounds (escalated), or in a stage MACH does not
// know (stuck).
func (l *lister) stuck(t *work.Ticket, state string, report *explain.Report, facts *Situation, showFirst func(string)) []Option {
	id := t.ID
	var options []Option
	if report.FindingsFile != nil {
		showFirst(t.Path(*report.FindingsFile))
	}
	facts.Stopped = stoppedFacts(l.project, t, report)
	verified := loose.Read(t.Path("evidence", "summary.json"))
	notProven := state == "escalated" && verified.S("status") == work.NotProven
	var ids []string
	if notProven { // nothing failed: say what is true, never that verification failed it
		checks, deferred := verified.Obj("checks"), verified.Obj("deferred")
		for key := range verified.Obj("unproven_checks") {
			if checks.Obj(key).S("result") != "fail" && !deferred.Has(key) {
				ids = append(ids, key)
			}
		}
		slices.Sort(ids)
		which := orStr(strings.Join(ids, ", "), "some checks")
		facts.Summary = "MACH could not prove " + which + ": the check could not be driven and no test names it. Nothing showed it failing. A person " +
			"can carry it on with a fix: the builder gets a round on the same branch with exactly what is unproven and their words, not counted " +
			"against the ticket. For a check only the live platform can show, a person can mark it proven after release instead."
		facts.Unproven = append([]string{}, ids...)
		if verified.IsObj("cannot_drive") {
			here := verified.Obj("cannot_drive")
			facts.CannotDrive = explain.Ptr(explain.Clean(here.S("why"), 600))
			var tried []string
			for _, s := range first(here.Strs("tried"), 6) {
				tried = append(tried, explain.Clean(s, 300))
			}
			seen := here.Obj("seen")
			names := func(k string) []string {
				var out []string
				for _, s := range first(seen.Strs(k), 20) {
					out = append(out, explain.Clean(s, 80))
				}
				return out
			}
			var saw []string
			if set := names("set"); len(set) > 0 {
				saw = append(saw, "Set where MACH starts the app: "+strings.Join(set, ", ")+".")
			}
			if notSet := names("not_set"); len(notSet) > 0 {
				saw = append(saw, "Not set there: "+strings.Join(notSet, ", ")+".")
			}
			if log := seen.S("app_log"); log != "" {
				saw = append(saw, "The app's own output is in the ticket's evidence, "+explain.Clean(log, 80)+".")
			}
			if len(tried) > 0 {
				facts.CannotDriveTried = tried
			}
			facts.CannotDriveSeen = strings.Join(saw, " ")
			summary := "The verifier could not drive the app where verification ran, so " + which + " could not be proven. Its explanation, which " +
				"MACH did not check: " + *facts.CannotDrive
			if len(tried) > 0 {
				var each []string
				for i, s := range tried {
					each = append(each, fmt.Sprintf("(%d) %s", i+1, s))
				}
				summary += " It tried: " + strings.Join(each, " ")
			}
			if facts.CannotDriveSeen != "" {
				summary += " What MACH saw: " + facts.CannotDriveSeen
			}
			if here.S("sign_in") != "" && l.signInUnset() {
				// The verify station recorded that signing in is what stopped it while the project had not said how. The
				// words are MACH's own, made here, never read from the ticket's files.
				facts.CannotDriveSignIn = config.SignInUnsetWords()
				summary += " " + facts.CannotDriveSignIn
			}
			facts.Summary = summary + " Nothing showed the build failing. If the explanation holds, put that right and choose Verify again: the same " +
				"build is verified from the start and no round is used. If it does not hold, Verify again still costs no round. If the build itself " +
				"must change, carry it on with a fix instead. For a check only the live platform can show, mark it proven after release."
		}
	}
	if cannot := t.CannotCarryOn(); cannot == "" {
		o := carryOnOption(id)
		if notProven {
			o.Does = "The builder gets a round on the same branch with exactly what MACH could not prove and what the person says to do (for example, " +
				"a test that names each check, or a way in the driver can use); nothing already built is redone, the round is not counted against the " +
				"ticket, and verification and review then run again as normal."
		}
		options = append(options, o)
		if notProven && len(ids) > 0 {
			options = append(options, afterReleaseOption(id))
		}
		if notProven {
			options = append(options, verifyAgainOption(id))
		}
	} else {
		// Never dropped in silence: the summary no longer promises a carry-on, and says what is missing and what to do.
		summary := summaryNotCarried[state]
		if notProven {
			summary = "MACH could not prove some checks and stopped for a person; nothing showed them failing."
		}
		facts.Summary = summary + " " + cannot
		if replanAllowed(t, explain.Val(facts.Stage)) {
			options = append(options, replanOption(id))
		}
		options = append(options, runAgain(id, "MACH reads the ticket's records again in this conversation and carries it on from where they say it is; "+
			"once its build record is back, Carry on with a fix is offered first.", "Look at it again"))
		if notProven && len(facts.Unproven) > 0 {
			options = append(options, afterReleaseOption(id))
		}
	}
	if state == "escalated" {
		if veto := exceptionState(l.c, t); veto != nil && veto.Mode == "new" {
			facts.Vetoing = append([]string{}, veto.Open...)
			options = append(options, exceptionOption(id, veto.Mode, veto.Open))
		}
	}
	return append(options, abandonOption(id, ""))
}

// productAnswer is the options for the contract engineer's question. Whoever runs the Factory is asked first; nothing
// is written to the slice's issue until a person says so here.
func (l *lister) productAnswer(id string, cell loose.Obj, facts *Situation) ([]Option, string) {
	question := cell.Obj("spec_question")
	issue := cell.Obj("product").Obj("issue")
	number, isNumber := issue.Int("number")
	repository := issue.S("repository")
	onGitHub := isNumber && repoRE.MatchString(repository)
	where := "the slice in Product Studio"
	if onGitHub {
		where = fmt.Sprintf("issue #%d of %s", number, repository)
	}
	small := question.S("small_change") != "" || question.True("small_change")
	facts.Question = explain.Ptr(explain.Clean(question.S("text"), 4000))
	facts.AskedAt = explain.Ptr(explain.Clean(question.S("at"), 40))
	if onGitHub {
		facts.Issue = &Issue{Repository: repository, Number: number, URL: fmt.Sprintf("https://github.com/%s/issues/%d", repository, number)}
	}
	setting := operatorDecisions(l.cfg)
	var askItem Option
	asked := question.IsObj("ask")
	if asked {
		a := question.Obj("ask")
		posted := a.S("posted_at") != ""
		facts.Sent = &SentFact{By: optStr(a, "by", 80), At: optStr(a, "at", 40), Posted: posted, Problem: explain.Opt(a.S("problem"), 300)}
		note := orStr(a.S("by"), "A person") + " sent this question to the product manager on " + where
		if posted || !onGitHub {
			note += "."
		} else {
			note += ", and MACH has not been able to post it yet; it tries again on each pull."
		}
		facts.Note = note + " Their answer comes back as a new revision of the slice, which the next pull takes."
		askItem = option("wait", "Wait for the product manager", "Nothing changes here. The product manager answers with a new revision of the slice in "+
			"Product Studio and marks it ready again; the next pull gives the ticket the new revision and the plan is written again.", "", false)
	} else {
		facts.Note = "Nothing has been sent to " + where + " yet. MACH asks here first."
		does := "The question waits for the slice's product manager, who sees it in Product Studio."
		if onGitHub {
			does = "MACH posts this question as a comment on " + where + " and labels the issue mach:question, so the product manager sees it there."
		}
		askItem = option("ask", "Ask the product manager", does+" They answer with a new revision of the slice; this ticket waits until a pull "+
			"takes it. You can still answer it here later.", "decide do "+id+" ask", false)
	}
	var answerItem *Option
	if !small {
		does := "Your answer is recorded on the ticket under your name, as the answer to this question. The contract engineer plans the ticket with " +
			"it, and the builder and the reviewers are shown it. Nothing is written to the slice's issue."
		if setting != "product-manager" {
			told := "This slice has no GitHub issue, so nothing is posted; the amendment is kept in the ticket's record."
			if onGitHub {
				told = "MACH tells the product manager in one comment on " + where + ", with what changed, and takes the mach:question label off."
			}
			does = "Your answer is recorded under your name and amends the slice's spec: the contract engineer writes the change into the spec as a " +
				"recorded amendment, and every station works from the amended spec. " + told + " The work carries on at once."
		}
		o := option("answer", "Answer it here", does, fmt.Sprintf(`decide do %s answer --reason "<your answer>"`, id), true)
		answerItem = &o
	}
	var options []Option
	rule := ""
	if setting == "notify" && answerItem != nil && !asked {
		// The person running the Factory decides; the product manager is told, not asked. Sending it stays a choice.
		options = append(options, *answerItem, askItem)
		rule = "The person running the Factory decides what a slice in the line does: their answer amends the slice's spec, the product manager is " +
			"told on the issue, and the work carries on at once. Sending it to the product manager stays a choice."
	} else {
		options = append(options, askItem)
		if answerItem != nil {
			options = append(options, *answerItem)
		}
		if setting == "product-manager" || answerItem == nil {
			rule = "A question about what the product should do is the product manager's to settle, so MACH recommends sending it to them; anyone on " +
				"the project may answer it here instead, and the work carries on with their answer."
		}
	}
	return append(options, abandonOption(id, "")), rule
}

// adrConflict is the options for a plan that cannot follow an accepted ADR.
func (l *lister) adrConflict(t *work.Ticket, cell loose.Obj, facts *Situation, showFirst *[]string) []Option {
	id := t.ID
	conflict := cell.Obj("adr_conflict")
	var ident string
	if a := conflict.S("adr"); adrIDRE.MatchString(a) {
		ident = a
	}
	facts.ADR = &ADRFact{Title: optStr(conflict, "title", 200), Reason: optStr(conflict, "reason", explain.Limit), File: optStr(conflict, "file", 200)}
	if ident != "" {
		facts.ADR.ID = &ident
	}
	if file := conflict.S("file"); file != "" && isFile(l.project+"/"+file) {
		*showFirst = append(*showFirst, file)
	}
	var options []Option
	if ident != "" {
		options = append(options, option("exception", "Record an exception", fmt.Sprintf("The intent station records the person's exception to %s for this "+
			"ticket, with their reason; the contract engineer plans again with it, and the builder and the reviewers are shown it.", ident),
			fmt.Sprintf(`adr except %s %s "<why>"`, id, ident), true))
		var current *adr.Record
		if listing, err := adr.MainListing(l.c, l.project, l.cfg.ADR, ""); err == nil {
			current = adr.ByID(listing.ADRs)[ident]
		}
		if current == nil || !current.Binding || current.Digest != conflict.S("digest") {
			options = append(options, option("replan", "Plan it again", ident+" has changed on the main branch since the plan stopped; the contract "+
				"engineer plans the ticket again under the ADRs as they are now.", fmt.Sprintf(`replan %s "<why>"`, id), true))
		} else {
			facts.Note = "To plan it again without an exception, an engineer first supersedes or changes " + ident + " by pull request; then planning again is offered."
		}
	}
	return append(options, abandonOption(id, ""))
}
