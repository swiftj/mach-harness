// Package merge is the merge station, `mach merge <verb> <ticket>`: it lands exactly what review approved, or refuses.
//
// An approval covers one commit. Before anything lands the station checks that the ticket's branch is still that
// commit (or that commit with the station's own change record on top); if anything else was added, the approval is
// void and the ticket goes back to be verified and reviewed. If the main branch moved on since the approval, main is
// merged into the branch and the project's whole test suite runs on the result, as a merge queue does, so two tickets
// approved alone cannot break main together; what landed in between is then checked against this ticket's ground
// (merge.revalidate_overlap). The change record (package record) is written on the branch as the last act before
// landing. Landing is a merge commit in the project's own folder (merge.method "local") or a pull request through gh
// ("pr"). Whether the line may merge at all is merge.mode and merge.auto per risk tier; a person's own merge
// (--by-person) overrides those, never the approval checks.
//
// This package writes the merge's fields of cell.json (merged, revalidated, merge_retry, main_conflict,
// change_record, pull_request, pull_request_findings, landed_first, renumbered, renumbered_other). When it voids an
// approval or sends a ticket back, the review decision and the merge's notes in review/ are written by the review
// station (review.Void, review.MergeSendBack, review.MergeNote) and the build report's head by the build station's
// records package.
//
// 0.38.1: skills/merge/scripts/merge.py and change_record.py.
package merge

import (
	"errors"
	"flag"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/work"
	"mach/internal/workspace"
)

type flags struct {
	byPerson, retry, despite *bool
	holder                   *string
}

// Commands is the merge station's commands, `mach merge <verb>`, joined to what it needs from other areas.
func Commands(n Needs) []*cli.Command {
	verb := func(name, summary string, retry, changes bool, do func(j *job, f flags) (any, error)) *cli.Command {
		return &cli.Command{Name: name, Summary: summary, Args: "<ticket>",
			Flags: func(fs *flag.FlagSet) any {
				f := flags{byPerson: fs.Bool("by-person", false, "a person is merging: allowed whatever merge.mode and merge.auto say"),
					holder: fs.String("holder", "", "the holder this step was claimed for")}
				if retry {
					f.retry = fs.Bool("retry", false, "a person's decision to try again a merge that stopped for tests outside the ticket")
					f.despite = fs.Bool("despite-review", false, "with --by-person: merge the pull request although a person's review on it asks for changes")
				} else {
					f.retry, f.despite = new(bool), new(bool)
				}
				return f
			},
			Run: func(c *cli.Call) (any, error) { return start(c, n, c.Flags.(flags), name, changes, do) }}
	}
	return []*cli.Command{{Name: "merge", Summary: "land an approved ticket: check the approval, bring it up to date, merge it", Sub: []*cli.Command{
		verb("plan", "say what run would do and whether it is allowed; changes nothing", true, false, (*job).plan),
		verb("run", "bring the branch up to date, test it, write the change record and merge", true, true, (*job).runMerge),
		verb("send-back", "a person's decision: a merge stopped for tests outside the ticket goes to the builder", false, true, (*job).sendBackCmd),
		verb("status", "show the ticket's merge state", false, false, (*job).status),
		reviewsCommand(),
	}}}
}

// start runs one merge command through work's station call (0.38.1 merge.main and guarded): a person's merge inside a
// Factory execution is refused first, then a displaced holder; the ticket is opened inside the call, with its clone in
// line with the project; a refusal of run not yet on the lifecycle log is recorded as the gate merge.run.
func start(c *cli.Call, n Needs, f flags, name string, changes bool, do func(*job, flags) (any, error)) (any, error) {
	if len(c.Args) != 1 {
		return nil, cli.Usagef("name one ticket: mach merge <verb> <ticket>")
	}
	if *f.byPerson && c.Env(work.ExecutionEnv) != "" {
		return nil, refusal.New("not-a-person", "--by-person is a person's word, and this runs inside a supervised Factory execution. Nothing was merged; "+
			"the project's merge settings decide what the Factory merges.")
	}
	t, err := work.At(c.Project, c.Args[0], work.EnvOf(c))
	if err != nil {
		return nil, err
	}
	call := work.StationCall{Holder: *f.holder, Changes: changes, Station: station, Settle: workspace.Settle}
	if name == "run" {
		call.Gate = "merge.run"
	}
	return t.RunStation(c, call, func() (any, error) {
		j, err := open(c, n, t.ID)
		if err != nil {
			return nil, err
		}
		j.despite = *f.despite
		return do(j, f)
	})
}

func (j *job) plan(f flags) (any, error) {
	p := j.survey(*f.byPerson, *f.retry)
	// What run would refuse after its fetch, said here too against main as last fetched. Reads only.
	if landed, err := j.landedCopy(p.Into); err != nil {
		p.Refusals = append(p.Refusals, err.Error())
	} else if landed != nil {
		p.Refusals = append(p.Refusals, j.landedWords(landed))
	}
	if c := j.sliceIDClash(p.Into); c != nil {
		p.Refusals = append(p.Refusals, j.clashWords(p.Into, c))
	}
	p.Allowed = len(p.Refusals) == 0
	return p, nil
}

func joined(refusals []string) string {
	if len(refusals) == 1 {
		return refusals[0]
	}
	return "\n- " + strings.Join(refusals, "\n- ")
}

// gate refuses on the survey's refusals; a void approval is recorded as void first.
func (j *job) gate(p *Plan) error {
	if p.ApprovalVoid {
		if err := voidApproval(j.c, j.t, Void{}, nil); err != nil {
			return err
		}
		_ = j.refresh()
		code := "approval-void"
		j.log().Enter(station, map[string]any{"stage": p.Stage, "method": j.method, "behind_main": p.BehindMain})
		j.log().Gate(station, "merge.run", "refuse", &code, false, nil)
		j.log().Exit(station, map[string]any{"outcome": code, "stage": string(j.cell.Stage)})
		return recorded{Refusal: refusal.New(code, joined(p.Refusals)).Then("The ticket is verified and reviewed again.")}
	}
	if len(p.Refusals) > 0 {
		code := "merge-refused"
		if len(p.ExceptionExpiry) > 0 {
			code = "exception-expired"
		}
		return refusal.New(code, joined(p.Refusals))
	}
	return nil
}

// recorded is a refusal already in the lifecycle log, which the station call does not record again.
type recorded = work.Recorded

func (j *job) runMerge(f flags) (any, error) {
	res, err := j.runSteps(*f.byPerson, *f.retry)
	return j.outcome(res, err)
}

// outcome turns a stop that is not a refusal into the merge's answer; a refusal not yet logged is logged by the station
// call.
func (j *job) outcome(res *Result, err error) (any, error) {
	var carried *carriedOn
	if errors.As(err, &carried) {
		return &Result{TicketID: j.t.ID, Status: carried.status, Reason: carried.reason,
			Next: "The change goes back to be verified and reviewed; check the routing sheet (next) and carry on."}, nil
	}
	if r, ok := refusal.As(err); ok && r.Code == codeOutside {
		return &Result{TicketID: j.t.ID, Status: "TESTS_FAILED_OUTSIDE", Reason: r.Message + " " + r.Next,
			Next: "A person decides: mach decide do " + j.t.ID + " retry-merge tries the merge again."}, nil
	}
	if res == nil {
		return nil, err
	}
	return res, err
}

func (j *job) runSteps(byPerson, retry bool) (*Result, error) {
	p := j.survey(byPerson, retry)
	if err := j.gate(p); err != nil {
		return nil, err
	}
	origin := hasOrigin(j.c, j.t.Project)
	if origin { // see the shared main as it is now, then survey again against it; unreachable: nothing is merged
		if _, err := j.fetchShared(p.Into); err != nil {
			return nil, err
		}
		if err := j.syncIn(p.Into); err != nil {
			return nil, err
		}
	}
	landed, err := j.refuseDuplicates(p.Into, byPerson)
	if err != nil {
		return nil, err
	}
	if origin {
		_ = j.refresh()
		p = j.survey(byPerson, retry)
		if err := j.gate(p); err != nil {
			return nil, err
		}
	}
	if landed != nil && p.MainCommit != nil {
		if res, err := j.landOnTop(p.Into, *p.MainCommit, landed, byPerson); res != nil || err != nil {
			return res, err
		}
	}
	j.log().Gate(station, "merge.run", "pass", nil, false, map[string]any{"by_person": byPerson})
	j.log().Write(work.Entered, station, map[string]any{"stage": p.Stage, "method": j.method, "behind_main": p.BehindMain}, work.AutoRound, false)
	res, err := j.land(p, byPerson)
	var carried *carriedOn
	code := ""
	if r, ok := refusal.As(err); ok {
		code = r.Code
	} else if errors.As(err, &carried) {
		code = strings.ToLower(carried.status)
	}
	if code != "" {
		_ = j.refresh()
		j.log().Gate(station, "merge.land", "refuse", &code, false, nil)
		j.log().Exit(station, map[string]any{"outcome": code, "stage": string(j.cell.Stage)})
		if r, ok := refusal.As(err); ok {
			return nil, recorded{Refusal: r}
		}
	}
	return res, err
}

func (j *job) sendBackCmd(f flags) (any, error) {
	if !*f.byPerson || j.c.Env(work.ExecutionEnv) != "" {
		return nil, refusal.New("not-a-person", "Sending a stopped merge back to the builder is a person's decision: run it with --by-person, outside a "+
			"Factory execution (mach decide do <ticket> send-to-builder does). Nothing was changed.")
	}
	pending := j.retryPending()
	if pending == nil {
		return nil, refusal.New("no-stopped-merge", "There is no stopped merge to send back: the last merge did not stop for tests outside this ticket, "+
			"or the branch changed since. Nothing was changed.")
	}
	path, err := j.sendBack("The test suite fails twice once main is merged in.",
		"With the current main merged into it, `"+pending.Command+"` failed twice; the failing tests are outside this ticket's files ("+
			strings.Join(first(pending.Tests, 5), ", ")+"), and a person sent it back to be fixed:\n\n```\n"+pending.OutputTail+"\n```")
	if err != nil {
		return nil, err
	}
	code := "sent-back"
	j.log().Gate(station, "merge.send_back", "pass", &code, false, nil)
	return &Result{TicketID: j.t.ID, Status: "SENT_BACK", Findings: path,
		Next: "The builder revises it with the failure as findings; it uses one of the ticket's rounds."}, nil
}

// Status is the ticket's merge state.
type Status struct {
	TicketID            string  `json:"ticket_id"`
	Stage               string  `json:"stage"`
	Branch              string  `json:"branch"`
	Risk                any     `json:"risk"`
	PullRequest         any     `json:"pull_request"`
	PullRequestFindings any     `json:"pull_request_findings"`
	Revalidated         any     `json:"revalidated"`
	ChangeRecord        any     `json:"change_record"`
	Merged              any     `json:"merged"`
	Mode                string  `json:"mode"`
	Method              string  `json:"method"`
	ApprovedCommit      *string `json:"approved_commit"`
	BranchCommit        string  `json:"branch_commit"`
	// What people's reviews on the pull request said when they asked for changes, and each earlier landing a person
	// sent back (0.51.0).
	PullRequestReview any `json:"pull_request_review,omitzero"`
	LandedBefore      any `json:"landed_before,omitzero"`
}

// Words is the state for a person.
func (s *Status) Words() string {
	words := s.TicketID + " is " + s.Stage + " on " + s.Branch + " (merge " + s.Method + ", " + s.Mode + ")."
	if s.PullRequestReview != nil {
		words += " A person's review on the pull request asks for changes, so it is not merged."
	}
	return words
}

func (j *job) status(flags) (any, error) {
	s := &Status{TicketID: j.t.ID, Stage: string(j.cell.Stage), Branch: j.branch, Risk: j.info.Get("risk").Any(),
		PullRequest: j.info.Get("pull_request").Any(), PullRequestFindings: j.info.Get("pull_request_findings").Any(),
		Revalidated: j.info.Get("revalidated").Any(), ChangeRecord: j.info.Get("change_record").Any(), Merged: j.info.Get("merged").Any(),
		Mode: "manual", Method: j.method, BranchCommit: j.head(),
		PullRequestReview: j.info.Get("pull_request_review").Any(), LandedBefore: j.info.Get("landed_before").Any()}
	if j.auto {
		s.Mode = "auto"
	}
	if h, ok := j.decision.Get("head").Str(); ok {
		s.ApprovedCommit = &h
	}
	return s, nil
}
