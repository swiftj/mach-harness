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
// change_record, pull_request, pull_request_findings, landed_first, renumbered, renumbered_other) and, as 0.38.1's
// merge station did, the outcome of review/decision.json and the head of build-report.json when it voids an approval
// or sends a ticket back.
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
	byPerson, retry *bool
	holder          *string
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
				} else {
					f.retry = new(bool)
				}
				return f
			},
			Run: func(c *cli.Call) (any, error) { return start(c, n, c.Flags.(flags), changes, do) }}
	}
	return []*cli.Command{{Name: "merge", Summary: "land an approved ticket: check the approval, bring it up to date, merge it", Sub: []*cli.Command{
		verb("plan", "say what run would do and whether it is allowed; changes nothing", true, false, (*job).plan),
		verb("run", "bring the branch up to date, test it, write the change record and merge", true, true, (*job).runMerge),
		verb("send-back", "a person's decision: a merge stopped for tests outside the ticket goes to the builder", false, true, (*job).sendBackCmd),
		verb("status", "show the ticket's merge state", false, false, (*job).status),
	}}}
}

func start(c *cli.Call, n Needs, f flags, changes bool, do func(*job, flags) (any, error)) (any, error) {
	if len(c.Args) != 1 {
		return nil, cli.Usagef("name one ticket: mach merge <verb> <ticket>")
	}
	if *f.byPerson && c.Env(work.ExecutionEnv) != "" {
		return nil, refusal.New("not-a-person", "--by-person is a person's word, and this runs inside a supervised Factory execution. Nothing was merged; "+
			"the project's merge settings decide what the Factory merges.")
	}
	j, err := open(c, n, c.Args[0])
	if err != nil {
		return nil, err
	}
	if stop := j.t.StationStop(*f.holder, changes, work.ClaimMinutes(j.cfg)); stop != "" {
		return nil, refusal.New("taken-over", stop)
	}
	if watched := j.t.Watch(c); watched != "" {
		c.Out.Note("warning: %s", watched)
	}
	var value any
	err = workspace.Around(c, c.Project, j.wsTicket(), true, c.Now(), func(s string) { c.Out.Note("warning: %s", s) }, func() error {
		if e := j.refresh(); e != nil {
			return e
		}
		var e error
		value, e = do(j, f)
		return e
	})
	j.t.AfterStation(c)
	var e *workspace.Error
	if errors.As(err, &e) {
		return nil, refusal.New(workspace.SyncFailed, e.Message)
	}
	return value, err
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
		return recorded{refusal.New(code, joined(p.Refusals)).Then("The ticket is verified and reviewed again.")}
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

// recorded is a refusal already in the lifecycle log.
type recorded struct{ *refusal.Refusal }

func (r recorded) Unwrap() error { return r.Refusal }

func (j *job) runMerge(f flags) (any, error) {
	res, err := j.runSteps(*f.byPerson, *f.retry)
	return j.outcome(res, err, true)
}

// outcome turns a stop that is not a refusal into the merge's answer, and logs a refusal not yet logged.
func (j *job) outcome(res *Result, err error, logRefusal bool) (any, error) {
	var carried *carriedOn
	if errors.As(err, &carried) {
		return &Result{TicketID: j.t.ID, Status: carried.status, Reason: carried.reason,
			Next: "The change goes back to be verified and reviewed; check the routing sheet (next) and carry on."}, nil
	}
	if r, ok := refusal.As(err); ok && r.Code == codeOutside {
		return &Result{TicketID: j.t.ID, Status: "TESTS_FAILED_OUTSIDE", Reason: r.Message + " " + r.Next,
			Next: "A person decides: mach decide do " + j.t.ID + " retry-merge tries the merge again."}, nil
	}
	var rec recorded
	if r, ok := refusal.As(err); ok && logRefusal && !errors.As(err, &rec) {
		code := r.Code
		j.log().Gate(station, "merge.run", "refuse", &code, false, nil)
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
			return nil, recorded{r}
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
}

// Words is the state for a person.
func (s *Status) Words() string {
	return s.TicketID + " is " + s.Stage + " on " + s.Branch + " (merge " + s.Method + ", " + s.Mode + ")."
}

func (j *job) status(flags) (any, error) {
	s := &Status{TicketID: j.t.ID, Stage: string(j.cell.Stage), Branch: j.branch, Risk: j.info.Get("risk").Any(),
		PullRequest: j.info.Get("pull_request").Any(), PullRequestFindings: j.info.Get("pull_request_findings").Any(),
		Revalidated: j.info.Get("revalidated").Any(), ChangeRecord: j.info.Get("change_record").Any(), Merged: j.info.Get("merged").Any(),
		Mode: "manual", Method: j.method, BranchCommit: j.head()}
	if j.auto {
		s.Mode = "auto"
	}
	if h, ok := j.decision.Get("head").Str(); ok {
		s.ApprovedCommit = &h
	}
	return s, nil
}
