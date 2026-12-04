package build

// build.py's revise, carry-on and status.

import (
	"mach/station/internal/pyjson"
	"mach/station/internal/rounds"
)

// CmdRevise is cmd_revise: a revision round starts from a built ticket that review or verification sent back; at the
// last round the ticket stops for a person instead.
func CmdRevise(cell *Cell, args *Args) (int, error) {
	if err := cell.RequireStarted(); err != nil {
		return 0, err
	}
	if !pyjson.Equal(cell.Info.Get("stage"), "built") {
		return 0, Refuse("A revision round starts from a built ticket that review or verification sent back.", "wrong-stage")
	}
	limit := rounds.Limit(cell.Config, cell.Root)
	loop := loopOf(cell.State) + 1
	counted := loop - rounds.Base(cell.Root) // the round just failed, as it counts (rounds_base: rounds a person's start set aside)
	if loop >= rounds.Last(cell.Config, cell.Root) {
		cell.Info.Set("stage", "blocked")
		if err := cell.SaveInfo(); err != nil {
			return 0, err
		}
		Telemetry(cell.Root, "gate.evaluated", "build", func() any {
			return pyjson.M("gate", "round-limit", "outcome", "refuse", "reason_code", "round-limit", "overridden_by_reason", false, "rounds", limit)
		})
		Telemetry(cell.Root, "station.entered", "build", func() any { return pyjson.M("stage", "blocked", "revision", loop) })
		Telemetry(cell.Root, "station.exited", "build", func() any { return pyjson.M("outcome", "escalated", "stage", "blocked") })
		Answer(pyjson.M("status", "ESCALATE", "loops_used", counted,
			"action", "This ticket failed round "+pyjson.PyStr(counted)+" and has no rounds left, so it stops here for a person. A person carries it on with a fix: "+
				"run.py decide do "+cell.TicketID+" carry-on, with what the builder should do differently, or the same from the Factory Floor. "+
				"The builder then gets one more round on this branch, with the findings and the person's words, and nothing already "+
				"built is redone. Do not build again until then. Label the ticket 'blocked-requires-sme', set its state to blocked, "+
				"and give the person the findings."), true)
		return 1, nil
	}
	findingsGiven := Given(args.Findings)
	if findingsGiven && !pyjson.IsFile(*args.Findings) {
		return 0, Refuse(pyjson.Path(*args.Findings)+": findings file not found.", "findings-missing")
	}
	// Bring the branch up to date with main before any revision work. A conflict refuses here and changes nothing.
	resolvedFindings := ""
	if findingsGiven {
		var err error
		if resolvedFindings, err = pyjson.Resolve(*args.Findings); err != nil {
			Raise(err)
		}
	}
	synced, err := needBringUpToDate(cell, "revise", loop, resolvedFindings, "")
	if err != nil {
		return 0, err
	}
	var afterMerge any
	if pyjson.Truthy(synced) {
		if pyjson.Truthy(cell.State.Get("test_cmd")) {
			ran, err := runTests(cell)
			if err != nil {
				exc, ok := AsBuildError(err)
				if !ok {
					return 0, err
				}
				synced.Set("tests_after", pyjson.M("passed", nil, "not_run", exc.Message))
			} else {
				synced.Set("tests_after", pyjson.M("passed", Key(ran, "passed"), "exit_code", Key(ran, "exit_code"), "seconds", Key(ran, "seconds"),
					"command", Key(ran, "command")))
				if pyjson.Truthy(Key(ran, "passed")) {
					cell.State.Set("suite", "green")
				} else {
					cell.State.Set("suite", "red")
				}
				if pyjson.Equal(Key(ran, "exit_code"), int64(124)) {
					afterMerge = needLimitWords(cell, ran, "carry on with the revision; its steps run the tests again", "the whole suite")
				} else if !pyjson.Truthy(Key(ran, "passed")) {
					main := pyjson.PyStr(Key(synced, "main"))
					afterMerge = "The test suite passed when this ticket was last built and fails now that " + main + " is merged in: the newer code on " +
						main + " and this ticket's work do not fit together yet. This revision must make the whole suite pass again.\n" +
						pyjson.PyStr(Key(ran, "output_tail"))
				}
			}
		}
		known := false
		for _, raw := range pyjson.List(cell.State.Get("main_merges")) {
			if item := pyjson.Dict(raw); item != nil && pyjson.Equal(item.Get("merge_commit"), synced.Get("merge_commit")) {
				known = true
				break
			}
		}
		if !known {
			merges, ok := cell.State.SetDefault("main_merges", []any{}).([]any)
			if !ok {
				Raise(&ValueError{Msg: "AttributeError: main_merges is not a list"})
			}
			cell.State.Set("main_merges", append(merges, synced))
		}
	}
	var findings any
	if findingsGiven {
		target := pyjson.Join(cell.Root, "review-findings-"+pyjson.PyStr(loop)+".md")
		text, err := pyjson.ReadText(*args.Findings)
		if err != nil {
			Raise(err)
		}
		if err := WriteText(target, text); err != nil {
			Raise(err)
		}
		findings = target
	}
	cell.State.Set("loop", loop)
	cell.Info.Set("stage", "building")
	brief := EnsureBrief(cell, nil) // a revision's builder reads the same brief, written again if the plan, ADRs or commands changed
	if err := cell.Save(); err != nil {
		return 0, err
	}
	if err := cell.SaveInfo(); err != nil {
		return 0, err
	}
	carried := rounds.Current(cell.Root, loop)
	guidance := ""
	if carried != nil {
		if g, ok := carried.Get("guidance").(string); ok {
			guidance = pyjson.Join(cell.Root, g)
		}
	}
	guided := guidance != "" && pyjson.IsFile(guidance)
	Telemetry(cell.Root, "station.entered", "build", func() any {
		data := pyjson.M("stage", "building", "revision", loop, "findings_copied", findings != nil, "synced_with_main", pyjson.Truthy(synced))
		if pyjson.Truthy(synced) && pyjson.Equal(synced.Get("by"), "builder") {
			data.Set("resolved_by_builder", true)
		}
		if carried != nil {
			data.Set("carried_on_by_person", true)
			data.Set("guidance", guided)
		}
		return data
	})
	steps := "Add one task per finding with 'add-task' (a [test] task first for any behavior that was wrong), then work them with red, green and done."
	if carried != nil {
		who := rounds.Who(carried)
		var lead string
		if guided {
			lead = who + ", and wrote what to do in " + guidance + ". Read it first, as that person's words about this ticket. " + rounds.GuidanceFence + " "
		} else {
			lead = who + "; the findings alone say what to fix. "
		}
		also := ""
		if guided {
			also = " and the person's guidance"
		}
		steps = lead + "Make the smallest change that answers the findings" + also +
			". Keep everything already proven: do not redo, rewrite or rebuild work the findings do not name. " + steps
	}
	counted = rounds.Used(cell.Root, loop)
	shown := pyjson.M("status", "REVISING", "loop", loop, "round", counted, "rounds_left", max(limit-counted, 0), "findings", findings)
	if rounds.Base(cell.Root) != 0 || rounds.Extra(cell.Root) != 0 { // a person carried it on or started the line afresh
		shown.Update(pyjson.M("round_number", loop+1, "max_rounds", limit))
	}
	if carried != nil {
		var shownGuidance any
		if guided {
			shownGuidance = guidance
		}
		shown.Update(pyjson.M("guidance", shownGuidance, "carried_on_by", carried.Get("by")))
	}
	if brief != nil {
		shown.Set("brief", pyjson.Join(cell.Root, Brief))
	}
	var note any
	if pyjson.Truthy(synced) {
		if words := needMergeNote(synced); words != "" {
			note = words
		}
	}
	shown.Set("synced_with_main", note)
	if words := needMainWords(cell, synced); words != nil {
		shown.Update(words)
	}
	shown.Update(pyjson.M("suite", cell.State.Get("suite"), "tests_after_merge", afterMerge, "next", steps))
	Answer(shown, true)
	return 0, nil
}

// loopOf is state.get("loop", 0) as a whole number (the revision round).
func loopOf(state *pyjson.Map) int64 {
	loop, _ := pyjson.Int(state.GetOr("loop", int64(0)))
	return loop
}

// CmdCarryOn is cmd_carry_on: a person carries a stopped ticket on (rounds.carry_on, the shared writer).
func CmdCarryOn(cell *Cell, args *Args) (int, error) {
	done, err := rounds.CarryOn(cell.Root, cell.Config, rounds.CarryOnOpts{By: Str(args.By), Via: args.Via, Guidance: Str(args.Guidance)})
	if err != nil {
		if exc, ok := err.(*rounds.RoundsError); ok {
			return 0, Refuse(exc.Message, exc.Code)
		}
		Raise(err)
	}
	findings := done.Get("findings")
	also := ""
	if pyjson.Truthy(findings) {
		also = " --findings " + pyjson.PyStr(findings)
	}
	answer := done.Copy()
	answer.Set("next", "The builder revises it in round "+pyjson.PyStr(Key(done, "round"))+": build.py revise "+cell.TicketID+also+
		". Take the label 'blocked-requires-sme' off the ticket and set its state to in_progress, with the ticket skill.")
	Answer(answer, false)
	return 0, nil
}

// CmdStatus is cmd_status: the build's progress, its ADRs and brief, and its lanes.
func CmdStatus(cell *Cell, args *Args) (int, error) {
	tasksValue := cell.State.Get("tasks")
	tasks := pyjson.List(tasksValue)
	done := int64(0)
	for _, raw := range tasks {
		if pyjson.Equal(Key(pyjson.Dict(raw), "status"), "done") {
			done++
		}
	}
	var next any
	if pyjson.Truthy(tasksValue) {
		if task := cell.NextTask(); task != nil {
			next = task.Get("id")
		}
	}
	adrs, err := AdrsInForce(cell)
	if err != nil {
		Raise(err)
	}
	var brief any
	if path := BriefPath(cell); path != "" {
		brief = path
	}
	answer := pyjson.M("ticket_id", cell.TicketID, "stage", cell.Info.Get("stage"), "loop", cell.State.GetOr("loop", int64(0)), "suite", cell.State.Get("suite"),
		"done", done, "tasks", int64(len(tasks)), "deviations", int64(len(pyjson.List(cell.State.Get("deviations")))),
		"next", next, "workdir", cell.Work(), "adrs", adrs, "brief", brief)
	if record := laneRecord(cell); record != nil {
		lanes := []any{}
		for _, raw := range pyjson.List(record.Get("lanes")) {
			entry := pyjson.Dict(raw)
			if entry == nil {
				Raise(&ValueError{Msg: "TypeError: a lane entry is not a dict"})
			}
			lanes = append(lanes, pyjson.M("lane", Key(entry, "lane"), "status", needLaneStatus(cell, entry)))
		}
		shown := pyjson.M("state", record.Get("state"), "lanes", lanes)
		if waiting := pyjson.Dict(record.Get("waiting")); waiting != nil {
			shown.Set("waiting", waiting.Get("why"))
		}
		answer.Set("lanes", shown)
	}
	Answer(answer, false)
	return 0, nil
}
