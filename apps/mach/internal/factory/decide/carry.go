package decide

import (
	"fmt"
	"strings"

	"mach/internal/cli"
	"mach/internal/factory/decide/explain"
	"mach/internal/factory/decide/loose"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

func gitOut(c *cli.Call, args ...string) (string, error) { return gitx.At(c.Project).Out(c, args...) }

// opt is one --name=value argument: every value is given whole, so none is read as an option.
func opt(name, value string) string { return "--" + name + "=" + value }

// carryOut carries out one option through the station that owns it, with that station's own gates.
func (d *doer) carryOut(t *work.Ticket, item *Ticket, choice Option, key, name string, r *Result, targets []string) (*Result, *next, error) {
	a := d.args
	id := t.ID
	via := opt("via", a.Via)
	reason := explain.Val(a.Reason)
	cell := loose.Read(t.Path("cell.json"))
	var done, what = "", "the next step the line names"
	var err error
	var answer loose.Obj
	finish := func(now string) (*Result, *next, error) { // nothing is left to carry on
		d.remember(id, key, name, a.Via)
		r.Now = now
		return r, nil, nil
	}
	switch key {
	case "park":
		argv := []string{"park", id, opt("by", name), opt("why", reason), via}
		if item.Needs != nil {
			argv = append(argv, opt("needs", *item.Needs))
		}
		if r.Station, _, err = d.station("intent", argv...); err != nil {
			return nil, nil, err
		}
		return finish(fmt.Sprintf("%s parked %s. Its branch, working copy, records and rounds stay exactly as they are, it takes no place, and the "+
			"Factory starts nothing on it; a step already running on it finishes. %s unpark %s, or naming it (%s %s), puts it back where it was.",
			name, id, d.skill(), id, d.skill(), id))
	case "unpark":
		if r.Station, answer, err = d.station("intent", "unpark", id, opt("by", name), via, "--how=decide"); err != nil {
			return nil, nil, err
		}
		d.remember(id, key, name, a.Via)
		was := answer.Obj("was")
		needs := was.S("needs")
		if !answer.IsObj("was") && item.Situation.Parking != nil {
			needs = explain.Val(item.Situation.Parking.Needs)
		}
		done = fmt.Sprintf("%s unparked %s; it is back where it was.", name, id)
		if needs != "" && needs != "dependency" { // a wait for a dependency ends by itself: nobody has to act on it
			r.Now = fmt.Sprintf("%s It had stopped for a person, so it waits for one again: %s decide %s shows its choices.", done, d.skill(), id)
			return r, nil, nil
		}
		return r, &next{done, "it carries on from where it stopped"}, nil
	case "approve":
		argv := []string{"approve-human", id, opt("by", name), via}
		if reason != "" {
			argv = append(argv, opt("note", reason))
		}
		if r.Station, _, err = d.station("review", argv...); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s's approval of %s is recorded.", name, id), "it merges or waits, as the project's merge settings say"
	case "skip-notes":
		if r.Station, answer, err = d.station("review", "skip-notes", id, opt("by", name), via); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s goes on without fixing the review's notes, on %s's word; the panel's approval is in force and the notes stay notes.",
			id, name), "it merges or waits, as the project's merge settings say"
		if answer.S("outcome") == "AWAITING_HUMAN" {
			what = "it waits for a person's approval"
		}
	case "fix-notes":
		if r.Station, _, err = d.station("review", "fix-notes", id, opt("by", name), via); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s's review notes go back to the builder once, on %s's word; it uses no round.", id, name),
			"the builder fixes or answers each note, then it is verified and reviewed again"
	case "send-back":
		if item.landed == "closed" {
			// A closed ticket is opened again first: cleanup restores it and moves it to merged. Its refusal is passed on as it is.
			if _, err := d.n.Station(d.c, "cleanup", "reopen", id); err != nil {
				return nil, nil, err
			}
		}
		argv := []string{"send-back", id, opt("by", name)}
		if reason != "" {
			argv = append(argv, opt("reason", reason))
		}
		switch {
		case a.PRAddress != "":
			argv = append(argv, opt("from-pr", a.PRAddress))
		case a.FromPR || item.State == "changes-requested":
			argv = append(argv, "--from-pr")
		}
		if r.Station, answer, err = d.station("review", append(argv, via)...); err != nil {
			return nil, nil, err
		}
		if item.State == "landed" {
			// The ticket is open and in progress again in the tracker.
			r.Ticket = d.updateTicket(id, "--state=in_progress")
		}
		switch {
		case item.State == "landed" || answer.S("from") == "merged":
			done, what = fmt.Sprintf("%s is sent back to its builder after it landed, on %s's word. How it landed is kept; the fix is reviewed as the "+
				"difference from what landed and lands as a follow-on of the same ticket.", id, name), "the builder fixes it on the same branch"
			if answer.IsObj("carried_on") {
				done += fmt.Sprintf(" It had no rounds left, so the builder gets one more, round %s.", loose.Text(answer.Obj("carried_on").Raw("round")))
			}
		case answer.S("from") == "pr-open":
			done, what = fmt.Sprintf("%s is sent back to its builder while its pull request is open, on %s's word; the fix is pushed to the same pull request.", id, name),
				"the builder fixes it on the same branch"
			if answer.IsObj("carried_on") {
				done += fmt.Sprintf(" It had no rounds left, so the builder gets one more, round %s.", loose.Text(answer.Obj("carried_on").Raw("round")))
			}
		case answer.S("outcome") == "ESCALATE":
			r.Ticket = d.updateTicket(id, "--state=blocked", "--label=blocked-requires-sme")
			done = fmt.Sprintf("%s is sent back with %s's reason. It had no rounds left, so it stops for a person: %s decide do %s carry-on gives the "+
				"builder one more round, with that reason as the finding.", id, name, d.skill(), id)
		case answer.IsObj("carried_on"):
			// The last round: a person's send-back never stops the ticket. Their reason is the guidance for one more round.
			done, what = fmt.Sprintf("%s is sent back with %s's reason. It had no rounds left, so the builder gets one more, round %s, with that reason "+
				"as the finding.", id, name, loose.Text(answer.Obj("carried_on").Raw("round"))), "the builder revises it"
		default:
			done, what = fmt.Sprintf("%s is sent back with %s's reason, which uses one of its rounds.", id, name), "the builder revises it"
		}
	case "merge", "retry-merge", "merge-anyway":
		if d.n.TakeOver != nil && isFile(t.Path("displaced.json")) && isFile(t.Path("claim.json")) {
			// A person's take-over of this ticket stands: a holderless merge would be taken for the worker taken over. The
			// person deciding takes the ticket first, in the same act.
			if _, err := d.n.TakeOver(d.c, id, name, a.Via, false); err != nil {
				return nil, nil, err
			}
		}
		argv := []string{"run", id, "--by-person"}
		if key == "retry-merge" {
			argv = append(argv, "--retry")
		}
		if key == "merge-anyway" {
			argv = append(argv, "--despite-review") // the merge station records who had asked for changes
		}
		r.Station, answer, err = d.station("merge", argv...)
		if rf, ok := refusal.As(err); ok && (rf.Code == "sent-back" || rf.Code == "approval-void") {
			// The merge ran and stopped after recording what it did (sent back to the builder, or the approval voided).
			r.Station = &StationCall{Name: "merge", Command: "run"}
			done, what = fmt.Sprintf("%s is not merged yet: %s", id, explain.Sentence(strings.TrimPrefix(rf.Message, "The merge station refused, and nothing was recorded: "))),
				"the routing sheet says what comes next"
			break
		}
		if err != nil {
			return nil, nil, err
		}
		switch answer.S("status") {
		case "TESTS_FAILED_OUTSIDE":
			// Tried again, and the tests outside this ticket failed twice more: it waits for a person again, no round used.
			return finish(fmt.Sprintf("%s is not merged: %s %s decide %s shows what is on offer.", id, explain.Sentence(answer.S("reason")), d.skill(), id))
		case "ALREADY_ON_MAIN":
			done, what = fmt.Sprintf("Everything in %s is already on the main branch: another copy of its slice landed first, so MACH closes this copy "+
				"out as merged.", id), "cleanup removes its folder"
		case "RENUMBERED":
			done, what = fmt.Sprintf("%s is not merged yet. %s", id, explain.Sentence(answer.S("reason"))), "it is verified and reviewed again on the renamed spec, then merged"
		case "RECHECK":
			done, what = fmt.Sprintf("%s is not merged yet. Another copy of this slice landed first, so MACH brought main in and sent this copy to be "+
				"verified and reviewed again before it lands.", id), "it is verified and reviewed against main, then merged on top"
		case "PR_OPEN":
			done, what = fmt.Sprintf("The pull request for %s is open and not merged yet: %s.", id, orStr(answer.S("pull_request"), "see the merge result")),
				"the merge is checked again until it lands"
		default:
			done, what = id+" is merged.", "cleanup follows"
			if key == "merge-anyway" {
				done = fmt.Sprintf("%s is merged over the review that asked for changes, on %s's word; the merge record names who had asked.", id, name)
			}
		}
	case "send-to-builder":
		if r.Station, _, err = d.station("merge", "send-back", id, "--by-person"); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s sent %s back to the builder with the merge's failure as findings; it uses one of its rounds.", name, id),
			"the builder revises it, then verification and review run again"
	case "after-release":
		argv := []string{"after-release", id}
		for _, check := range a.Checks {
			argv = append(argv, opt("check", check))
		}
		if r.Station, answer, err = d.station("verify", append(argv, opt("by", name), opt("reason", reason), via)...); err != nil {
			return nil, nil, err
		}
		said := fmt.Sprintf("%s marked %s on %s proven after release, with their reason.", name, strings.Join(a.Checks, ", "), id)
		if answer.S("status") != "PASS" {
			left := orStr(strings.Join(answer.Strs("left"), ", "), "Some checks")
			return finish(fmt.Sprintf("%s %s still could not be proven, so %s waits for a person: %s decide %s.", said, left, id, d.skill(), id))
		}
		done, what = said+" Verification counts them as deferred, and the review panel sees each one.", "the review panel reviews it"
	case "verify-again":
		if r.Station, _, err = d.station("verify", "again", id, opt("by", name), via); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s set the last verdict on %s aside. The same build is verified again from the start; no round was used.", name, id),
			"the verifier verifies it"
	case "accept":
		chosen := a.ADRs
		if len(chosen) == 0 {
			chosen = targets
		}
		argv := []string{"adr-accept", id}
		for _, adrID := range chosen {
			argv = append(argv, opt("adr", adrID))
		}
		if r.Station, _, err = d.station("intent", append(argv, opt("by", name), via)...); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s accepted by %s on %s's branch.", strings.Join(chosen, ", "), name, id), "the build may start"
	case "exception":
		if r.Station, _, err = d.station("intent", "adr-exception", id, opt("adr", targets[0]), opt("by", name), opt("reason", reason), via); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s's exception to %s is recorded for %s.", name, targets[0], id), "the contract engineer plans it with the exception"
	case "answer":
		if r.Station, _, err = d.station("intent", "spec-answer", id, opt("by", name), opt("answer", reason), via); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s's answer to the contract engineer's question on %s is recorded.", name, id), "the contract engineer plans it with their answer"
		if loose.Read(t.Path("cell.json")).IsObj("amendment_open") {
			// Unless the setting keeps the product manager deciding, the answer amends the slice's spec.
			done += " It amends the slice's spec: the product manager is told on the slice's issue once the amendment is recorded."
			what = "the contract engineer writes their answer into the spec as an amendment, then plans it"
		}
	case "amend":
		if r.Station, _, err = d.station("intent", "amend-open", id, opt("by", name), opt("words", reason), via); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s's decision to change the scope of %s's slice is recorded. It amends the slice's spec; where the slice came "+
			"from Product Studio, the product manager is told on its issue once the amendment is recorded.", name, id),
			"the contract engineer writes their decision into the spec as an amendment, then plans the ticket again"
	case "amend-undo":
		argv := []string{"amend-undo", id, opt("by", name), via}
		if reason != "" {
			argv = append(argv, opt("words", reason))
		}
		if r.Station, _, err = d.station("intent", argv...); err != nil {
			return nil, nil, err
		}
		if d.n.TellAmendments != nil { // the product manager is told now; a write that fails is tried again on the next pull
			told, err := d.n.TellAmendments(d.c, id)
			if err != nil {
				raw, _ := jsontextOf(map[string]string{"problem": cut(err.Error(), 200)})
				told = raw
			}
			r.Told = told
		}
		done, what = fmt.Sprintf("%s undid the newest amendment of %s's slice: the spec is back as it was before it.", name, id),
			"the contract engineer plans the ticket again from the spec as it is now"
	case "ask":
		if r.Station, _, err = d.station("intent", "spec-question-ask", id, opt("by", name), via); err != nil {
			return nil, nil, err
		}
		said := d.askProduct(id, name, r)
		return finish(fmt.Sprintf("%s %s waits for their answer; %s decide %s still lets a person answer it here.", said, id, d.skill(), id))
	case "build-large":
		if r.Station, _, err = d.station("intent", "size-accept", id, opt("by", name), via); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s's word is recorded: %s is built as planned, and its size does not stop it again unless a later plan grows "+
			"by half again.", name, id), "the builder starts the build"
	case "split":
		if typed, err := t.Cell(); err != nil || !typed.FromStudio() || operatorDecisions(d.cfg) != "product-manager" {
			// The person's decision amends the slice's spec, as any decision about its scope does: the contract engineer
			// moves the requirements they name to another slice (spec-amend --moved) and plans this ticket again.
			if r.Station, _, err = d.station("intent", "amend-open", id, opt("by", name), opt("words", reason), via); err != nil {
				return nil, nil, err
			}
			done, what = fmt.Sprintf("%s's decision to split %s's slice is recorded. It amends the slice's spec; where the slice came from Product "+
				"Studio, the product manager is told on its issue once the amendment is recorded.", name, id),
				"the contract engineer moves the requirements they named to another slice, then plans this ticket again"
			break
		}
		// The project sends decisions about a Product Studio slice's scope to the product manager: the plan is set aside
		// and the question, with MACH's proposed parts, goes on the slice's issue.
		if _, _, err = d.station("intent", "replan", id, opt("reason", name+" chose to split the slice; the product manager decides how."),
			opt("by", name), via); err != nil {
			return nil, nil, err
		}
		if _, _, err = d.station("intent", "spec-question", id, opt("question", splitQuestion(name, item))); err != nil {
			return nil, nil, err
		}
		if r.Station, _, err = d.station("intent", "spec-question-ask", id, opt("by", name), via); err != nil {
			return nil, nil, err
		}
		said := d.askProduct(id, name, r)
		return finish(fmt.Sprintf("%s's choice to split %s's slice is recorded and its plan is set aside. %s %s waits for the product manager's "+
			"new revision; %s decide %s lets a person answer the question here instead.", name, id, said, id, d.skill(), id))
	case "replan":
		if r.Station, _, err = d.station("intent", "replan", id, opt("reason", reason), opt("by", name), via); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s goes back to be planned again, with %s's reason.", id, name), "the contract engineer writes a new plan"
	case "repair":
		argv := []string{"repair", id, opt("by", name), via}
		if reason != "" {
			argv = append(argv, opt("guidance", reason))
		}
		if r.Station, _, err = d.station("build", argv...); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("A repair task is open on %s, on %s's word. Everything already built is kept.", id, name),
			"a builder fixes what the finish found and finishes the build"
	case "carry-on":
		words := strings.TrimSpace(explain.Val(a.Guidance))
		argv := []string{"carry-on", id, opt("by", name), via}
		if words != "" {
			argv = append(argv, opt("guidance", words))
		}
		if r.Station, answer, err = d.station("build", argv...); err != nil {
			return nil, nil, err
		}
		r.Ticket = d.updateTicket(id, "--state=in_progress", "--remove-label=blocked-requires-sme")
		done = fmt.Sprintf("%s carried %s on: round %s, on the same branch, with the last findings", name, id, loose.Text(answer.Raw("round")))
		if words != "" {
			done += " and their guidance."
		} else {
			done += "."
		}
		what = "the builder revises it, then verification and review run again"
	case "resolve-main":
		words := strings.TrimSpace(explain.Val(a.Guidance))
		argv := []string{"resolve-main", id, "--again", opt("by", name), via}
		if words != "" {
			argv = append(argv, opt("guidance", words))
		}
		if r.Station, _, err = d.station("build", argv...); err != nil {
			return nil, nil, err
		}
		done = fmt.Sprintf("%s let the builder resolve %s's conflict with the main branch", name, id)
		if words != "" {
			done += ", with their guidance"
		}
		done += "; it uses no round."
		what = "the builder resolves the conflict and runs the tests, then the ticket is verified and reviewed again"
	case "set-test-command":
		if r.Station, _, err = d.station("build", "set-commands", id, opt("test-cmd", explain.Val(a.TestCmd)), opt("reason", reason), opt("by", name), via); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("The test command for %s is set.", id), "the build carries on from where it is"
	case "take-over":
		factory := a.ToFactory || a.Via == "floor"
		took, err := d.n.TakeOver(d.c, id, name, a.Via, factory)
		if err != nil {
			return nil, nil, err
		}
		r.TookOver = took
		if took.Taken {
			done = fmt.Sprintf("%s took over %s's %s step. %s", name, id, explain.Val(took.Step), explain.Sentence(took.Other))
		} else {
			done = fmt.Sprintf("%s %s is free to carry on.", explain.Sentence(took.Other), id)
		}
		for _, s := range took.Said {
			done += " " + explain.Sentence(s)
		}
		what = "it goes on from where the other worker left it"
		r.keepHere = !factory
	case "build-anyway":
		var slices []string
		for _, w := range item.Situation.Dependencies {
			if w.SliceID != "" {
				slices = append(slices, w.SliceID)
			}
		}
		if len(slices) == 0 {
			return nil, nil, refusal.Newf("no-dependency", "MACH could not tell which slice %s's build waits for, so nothing was recorded.", id).
				Then(fmt.Sprintf("%s decide %s shows it again.", d.skill(), id))
		}
		argv := []string{"dependency-waive", id}
		for _, s := range slices {
			argv = append(argv, opt("slice", s))
		}
		if r.Station, _, err = d.station("intent", append(argv, opt("by", name), opt("why", reason), via)...); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s's word is recorded: %s's build starts now, without waiting for %s to be merged, and that wait is not raised again.",
			name, id, strings.Join(slices, ", ")), "the builder starts the build"
	case "resume":
		if d.n.LiftInterrupted == nil {
			return nil, nil, notJoined("the Factory's record of agents that kept ending on errors outside the work")
		}
		if err := d.n.LiftInterrupted(d.c, id, name); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s carried %s on: the stop is lifted, and no attempt or round is used.", name, id),
			"the same step starts again from where the ticket's records are"
	case "suite-time":
		limited := item.Situation.SuiteTime
		if limited == nil || limited.ProposedSeconds <= 0 {
			return nil, nil, refusal.Newf("no-limit", "MACH could not work out a new time limit for %s's suite, so nothing was recorded.", id).
				Then("Set audit.timeouts.test in .factory/config.json yourself; the build then carries on.")
		}
		if err := setSuiteTime(d.c.Project, limited.ProposedSeconds); err != nil {
			return nil, nil, err
		}
		done, what = fmt.Sprintf("%s gave %s's suite more time: audit.timeouts.test is now %d seconds in .factory/config.json. No round is used.", name, id,
			limited.ProposedSeconds), fmt.Sprintf("the %s runs again with the new limit", orStr(limited.Where, "step"))
	case "retry", "revise":
		done, what = id+" is released to run again.", "it runs from where it stopped"
	case "run":
		if item.State != "main-conflict" {
			done, what = id+" is released to run again.", "it runs from where it stopped"
			break
		}
		// "I resolved it: carry on": the person's own merge is checked and recorded as theirs.
		if d.n.Station == nil {
			return nil, nil, notJoined("mach's own command tree, to run the build station")
		}
		r.Station, answer, err = d.station("build", "resolve-main", id, "--person-resolved", opt("by", name), via)
		if rf, ok := refusal.As(err); ok {
			r.Done, r.Station = false, nil
			r.Now = explain.Sentence(strings.TrimPrefix(rf.Message, "The build station refused, and nothing was recorded: ")) +
				" Nothing was recorded; Let the builder resolve it is still on offer."
			return r, nil, nil
		} else if err != nil {
			return nil, nil, err
		}
		if answer.S("status") != "" && answer.S("status") != "RESOLVED" {
			r.Done = false
			r.Now = explain.Sentence(answer.S("reason")) + " Nothing was recorded; Let the builder resolve it is still on offer."
			return r, nil, nil
		}
		done, what = fmt.Sprintf("%s's resolution of %s's conflict with the main branch is recorded.", name, id), "it is verified and reviewed again on their commit"
	case "answers":
		answers, err := readAnswers(a.AnswersFile, item.Questions)
		if err != nil {
			return nil, nil, err
		}
		path, err := d.writeAnswers(t, answers, name, a.Via)
		if err != nil {
			return nil, nil, err
		}
		r.AnswersFile = relTo(d.c.Project, path)
		answered := 0
		for _, ans := range answers {
			if !ans.LeaveOpen {
				answered++
			}
		}
		done, what = fmt.Sprintf("%s's answers to %d of %d open %s on %s are recorded.", name, answered, len(answers), explain.Plural(len(answers), "question", "questions"), id),
			"grooming folds them into the spec"
	case "abandon":
		plan, err := d.n.Station(d.c, "cleanup", "plan", id, opt("abandon", reason))
		if err != nil {
			if rf, ok := refusal.As(err); ok {
				return nil, nil, refusal.New(rf.Code, fmt.Sprintf("The cleanup station will not abandon %s now, and nothing was recorded: %s", id, rf.Message)).Then(rf.Next)
			}
			return nil, nil, err
		}
		planned, _ := jsontextOf(plan)
		p := loose.Of(planned)
		if !p.True("allowed") {
			var said []string
			for _, s := range p.Strs("refusals") {
				said = append(said, explain.Sentence(s))
			}
			return nil, nil, refusal.Newf("abandon-refused", "The cleanup station will not abandon %s now, and nothing was recorded: %s", id, strings.Join(said, " "))
		}
		ran, err := d.n.Station(d.c, "cleanup", "run", id, opt("abandon", reason))
		if err != nil {
			if rf, ok := refusal.As(err); ok {
				return nil, nil, refusal.New(rf.Code, "The cleanup station stopped, and says what it kept: "+rf.Message).Then(rf.Next)
			}
			return nil, nil, err
		}
		raw, _ := jsontextOf(ran)
		answer = loose.Of(raw)
		r.Station = &StationCall{Name: "cleanup", Command: "run", Answer: raw, Plan: p.Raw("would")}
		if cell.Obj("product").Has("issue") && !cell.Obj("product").Null("issue") {
			r.Ticket = &TicketUpdate{Note: "A slice from Product Studio stays open on its issue, so its slice can be built again."}
		} else {
			r.Ticket = d.updateTicket(id, "--state=closed", "--label=abandoned", opt("comment", reason))
		}
		done = id + " is abandoned: its work is deleted from this machine."
		if restore := answer.S("restore"); restore != "" {
			done = fmt.Sprintf("%s is abandoned and its folder is removed. Its archive is kept, as asked: %s", id, explain.Sentence(restore))
		}
	}
	if key != "take-over" && choice.TakesOver {
		// The Factory is handed the ticket at the stage another worker holds: the step is taken from it, as the person
		// asked for the ticket to run. The decision above is recorded either way.
		took, err := d.n.TakeOver(d.c, id, name, a.Via, true)
		if err != nil {
			said := err.Error()
			if rf, ok := refusal.As(err); ok {
				said = rf.Message
			}
			r.Note = explain.Sentence(said) + " The other worker's claim may hold the Factory until it lapses."
		} else if took != nil {
			r.TookOver = took
			if took.Taken {
				done += fmt.Sprintf(" %s took over its %s step. %s", name, explain.Val(took.Step), explain.Sentence(took.Other))
				for _, s := range took.Said {
					done += " " + explain.Sentence(s)
				}
			}
		}
	}
	d.remember(id, key, name, a.Via)
	unparked, note := d.releaseHold(id, key != "abandon")
	r.Unparked = unparked
	if note != "" {
		r.Note = strings.TrimSpace(r.Note + " " + note)
	}
	escalated := key == "send-back" && answer.S("outcome") == "ESCALATE"
	if key == "abandon" || escalated { // nothing is left for the Factory to run
		r.Now = done
		return r, nil, nil
	}
	return r, &next{done, what}, nil
}

func jsontextOf(v any) ([]byte, error) {
	data, err := store.Marshal(v)
	return []byte(strings.TrimSpace(string(data))), err
}

// askProduct posts the open question about the spec on the slice's issue for the product manager, through intake, and
// says what happened. A post that fails is said, never a refusal: the person's word is recorded and the next pull
// tries again.
func (d *doer) askProduct(id, name string, r *Result) string {
	sent := &Asked{}
	if d.n.AskProduct != nil {
		if got, err := d.n.AskProduct(d.c, id); err != nil {
			sent.Problem = cut(err.Error(), 200)
		} else if got != nil {
			sent = got
		}
	}
	if sent.Issue != nil && sent.Repository != "" {
		sent.URL = fmt.Sprintf("https://github.com/%s/issues/%d", sent.Repository, *sent.Issue)
	}
	r.Sent = sent
	where := "the slice's issue"
	if sent.Issue != nil {
		where = fmt.Sprintf("issue #%d of %s", *sent.Issue, sent.Repository)
	}
	var said string
	switch {
	case sent.Posted:
		said = "MACH posted the question on " + where + " for the product manager"
		if sent.URL != "" {
			said += ": " + sent.URL
		} else {
			said += "."
		}
	case sent.Issue != nil:
		said = fmt.Sprintf("%s's word to send the question to the product manager is recorded, and MACH could not post it on %s yet", name, where)
		if sent.Problem != "" {
			said += " (" + strings.TrimSuffix(explain.Sentence(sent.Problem), ".") + ")"
		}
		said += fmt.Sprintf(". The next %s pull tries again.", d.skill())
	default:
		said = fmt.Sprintf("%s's word to send the question to the product manager is recorded. This slice has no GitHub issue, so it waits for them in Product Studio.", name)
	}
	return said
}
