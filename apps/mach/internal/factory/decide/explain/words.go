package explain

import (
	"fmt"
	"strings"
)

// Words is the report as a short plain list. Quoted text came from a reviewer, the verifier, a test run or a person
// and is shown as data.
func (r *Report) Words() string {
	var lines []string
	if d := r.Digest; d != nil {
		for _, l := range [][2]string{{d.Where, "Where"}, {d.NeedsPerson, "A person must decide"}, {d.TimeAndCost, "Time and cost"}, {d.Lanes, "Lanes"}} {
			if l[0] != "" {
				lines = append(lines, l[1]+": "+l[0])
			}
		}
		if d.Faults != "" {
			lines = append(lines, d.Faults)
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
	}
	if r.ResolvedFrom != "" {
		lines = append(lines, fmt.Sprintf("(%s is %s.)", r.ResolvedFrom, r.TicketID))
	}
	head := r.TicketID + ": " + r.Headline + "."
	if r.Stage != nil {
		head += " Stage: " + *r.Stage + "."
	}
	lines = append(lines, head)
	if r.Parked != nil {
		lines = append(lines, "- [parked] "+orWords(Val(r.Parked.Words), "Parked by a person."))
	}
	for _, c := range r.Causes {
		h := fmt.Sprintf("- [%s] %s", c.Kind, orWords(Val(c.ID), "-"))
		if c.Seat != "" {
			h += ", " + c.Seat + " seat"
		}
		if c.Veto {
			h += ", security veto"
		}
		if c.Requirement != nil && c.Requirement.Text != nil {
			h += ": " + *c.Requirement.Text
		}
		lines = append(lines, h)
		where := orWords(Val(c.File), c.SourceFile)
		if c.Line != nil {
			where += fmt.Sprintf(":%d", *c.Line)
		}
		rule := ""
		if c.Rule != nil && *c.Rule != "" {
			rule = fmt.Sprintf(" cites %q;", *c.Rule)
		}
		detail := ""
		if c.Detail != nil && *c.Detail != "" {
			detail = `"` + *c.Detail + `"`
		}
		lines = append(lines, "    "+where+";"+rule+" "+detail)
	}
	for _, c := range r.OutvotedBlockers {
		kind := "outvoted blocker"
		if c.Excepted {
			kind = "excepted security blocker"
		}
		line := fmt.Sprintf("- %s from the %s seat: %s", kind, c.Seat, orWords(Val(c.File), "-"))
		if c.Rule != nil && *c.Rule != "" {
			line += fmt.Sprintf(" cites %q", *c.Rule)
		}
		lines = append(lines, line)
	}
	for _, e := range r.SecurityExceptions {
		state := "renewed"
		switch {
		case e.Expired:
			state = "expired"
		case e.InForce:
			state = "in force"
		}
		line := fmt.Sprintf("- [security exception] %s accepted by %s", e.Ref, Val(e.By))
		if Val(e.Expires) != "" {
			line += " until " + *e.Expires
		}
		lines = append(lines, line+fmt.Sprintf(" (%s): %q", state, Val(e.Reason)))
	}
	if rc := r.ExceptionRecount; rc != nil {
		line := fmt.Sprintf("- [security exception] approvals %s before, %s after", intText(rc.Before), intText(rc.After))
		if len(rc.RejectsCleared) > 0 {
			line += "; reject votes cleared: " + strings.Join(rc.RejectsCleared, ", ")
		}
		lines = append(lines, line)
	}
	if s := r.SecurityScan; s != nil {
		if !s.Enabled {
			lines = append(lines, "- [security scan] switched off for this review (security.scan.enabled is false)")
		}
		for _, item := range s.Secrets {
			line := fmt.Sprintf("- [security scan] %s possible secret (%s) at %s:%v: answered %s", show(item["id"]), show(item["kind"]), show(item["file"]),
				orNone(item["line"]), orWords(show(item["answer"]), "none"))
			if item["overridden_by_builder"] == true {
				line += " (the builder recorded it as not a secret)"
			}
			if reason := show(item["reason"]); reason != "" {
				line += fmt.Sprintf(": %q", reason)
			}
			lines = append(lines, line)
		}
		for _, item := range s.Dependencies {
			line := fmt.Sprintf("- [security scan] %s %s %s %s %s: answered %s", show(item["id"]), show(item["ecosystem"]), show(item["name"]),
				show(item["version"]), show(item["change"]), orWords(show(item["answer"]), "none"))
			if reason := show(item["reason"]); reason != "" {
				line += fmt.Sprintf(": %q", reason)
			}
			lines = append(lines, line)
		}
	}
	if n := len(r.Overrides); n > 0 {
		lines = append(lines, fmt.Sprintf("Gate overrides recorded by the builder: %d (see build-report.json).", n))
	}
	if a := r.ADRs; a != nil {
		if a.Conflict != nil {
			lines = append(lines, fmt.Sprintf("- [adr] the plan cannot follow %s: %q", Val(a.Conflict.ADR), Val(a.Conflict.Reason)))
		}
		for _, e := range a.Exceptions {
			lines = append(lines, fmt.Sprintf("- [adr] exception to %s recorded by %s: %q", Val(e.ADR), Val(e.By), Val(e.Reason)))
		}
		if len(a.WaitingForAcceptance) > 0 {
			lines = append(lines, "- [adr] proposed and waiting for an engineer to accept: "+strings.Join(a.WaitingForAcceptance, ", "))
		}
		for _, d := range a.ChangedSincePlan {
			lines = append(lines, fmt.Sprintf("- [adr] %s %s: it applies to tickets planned from now on; this one goes on as planned", d.ADR, d.Change))
		}
		if len(a.BaselineMissing) > 0 {
			lines = append(lines, "- [adr] required topics with no accepted ADR on the main branch: "+strings.Join(a.BaselineMissing, ", ")+
				"; no ticket is planned until each has one")
		}
		if a.NotChecked != "" {
			lines = append(lines, "- [adr] "+a.NotChecked)
		}
	}
	if p := r.Policies; p != nil {
		for _, c := range p.OpenConcerns {
			lines = append(lines, fmt.Sprintf("- [policy] %s of %s waits for its owner, %s: %q cannot be met: %q", c.StatementID, c.Pack,
				orWords(c.Owner, "not named"), c.Statement, c.Why))
		}
		for _, a := range p.Acceptances {
			lines = append(lines, fmt.Sprintf("- [policy] %s accepted by %s (%s): %q", Val(a.StatementID), Val(a.By),
				orWords(Val(a.OwnerCheck), "how the name was checked is not recorded"), Val(a.Reason)))
		}
		if p.NotChecked != "" {
			lines = append(lines, "- [policy] "+p.NotChecked)
		}
	}
	if d := r.Digest; d != nil {
		for _, l := range d.RulesChanged {
			lines = append(lines, "- [older rules] "+l)
		}
	}
	if h := r.VerificationEvidence; h != nil {
		lines = append(lines, strings.TrimRight("- [verification] "+Val(h.Said)+" "+Val(h.Why), " "))
	}
	if l := r.Lanes; l != nil {
		if r.Digest == nil || r.Digest.Lanes != l.Summary {
			lines = append(lines, "- [lanes] "+l.Summary)
		}
		if l.Waiting != "" {
			lines = append(lines, "- [lanes] "+l.Waiting)
		}
		if Val(l.State) == "open" {
			for _, lane := range l.Lanes {
				done := "not recorded"
				if lane.Done != nil {
					done = fmt.Sprint(*lane.Done)
				}
				line := fmt.Sprintf("- [lanes] %s (%s): %s of %s done, %s", lane.Lane, strings.Join(lane.Tasks, ", "), done, intText(lane.Of),
					orWords(Val(lane.Status), "status not recorded"))
				if lane.LastStepAt != nil {
					line += ", last step at " + *lane.LastStepAt
				}
				lines = append(lines, line)
			}
		}
		for _, s := range l.SetAside {
			lines = append(lines, "- [lanes] "+s.Text)
		}
		if l.Interaction != nil {
			lines = append(lines, "- [lanes] "+l.Interaction.Text)
		}
		for _, rec := range l.Recorded {
			lines = append(lines, "- [lanes] "+rec.Text)
		}
	}
	if r.Evidence != "" {
		lines = append(lines, r.Evidence)
	}
	switch r.HeadlineCode {
	case "unknown_ticket", "archived", "finished", "abandoned":
	default:
		lines = append(lines, "Rounds: "+RoundText(&r.RoundsUsed, &r.MaxRounds)+".")
	}
	if r.Next.Action != "" {
		line := "Next: " + r.Next.Action
		if r.Next.Reason != "" {
			line += " (" + r.Next.Reason + ")"
		}
		lines = append(lines, line)
	} else if r.Detail != "" {
		lines = append(lines, r.Detail)
	}
	return strings.Join(lines, "\n")
}

func intText(n *int) string {
	if n == nil {
		return "not recorded"
	}
	return fmt.Sprint(*n)
}

func show(v any) string {
	switch x := v.(type) {
	case *string:
		return Val(x)
	case string:
		return x
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

func orNone(v any) any {
	if v == nil {
		return "-"
	}
	return v
}
