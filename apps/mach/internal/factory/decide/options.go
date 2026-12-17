package decide

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"mach/internal/factory/decide/explain"
)

// Option is one choice a person has for a waiting ticket. Label and Does are MACH's own words, never a record's text.
type Option struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"` // one to six words
	Does        string   `json:"does"`  // one sentence
	Route       *string  `json:"route"` // the run skill's input that carries it out; nil for "wait"
	NeedsReason bool     `json:"needs_reason"`
	Recommended bool     `json:"recommended"`
	Do          bool     `json:"do"`         // decide do carries it out by itself
	Needs       []string `json:"needs"`      // the other inputs it needs: "test_cmd", "answers", "checks"
	Takes       []string `json:"takes"`      // optional free text it takes: "guidance"
	Confirm     bool     `json:"confirm"`    // a person confirms it first: it cannot be undone, or it stops another worker
	TakesOver   bool     `json:"takes_over"` // decide do takes the step from another worker as it records this
}

func option(key, label, does, route string, needsReason bool) Option {
	o := Option{Key: key, Label: label, Does: does, NeedsReason: needsReason}
	if route != "" {
		o.Route = &route
	}
	return o
}

// carriedOut is what decide do carries out by itself, per option key. The rest need an agent or a conversation:
// decide do answers them with the command to run, and changes nothing.
var carriedOut = []string{"approve", "send-back", "merge", "abandon", "replan", "repair", "retry", "run", "revise", "answers", "wait", "take-over",
	"carry-on", "resolve-main", "answer", "ask", "retry-merge", "after-release", "send-to-builder", "verify-again", "amend", "amend-undo",
	"resume", "suite-time", "park", "unpark", "build-anyway", "merge-anyway", "build-large", "split", "skip-notes", "fix-notes"}

// confirmFirst are decisions a person confirms first: they cannot be undone, or they stop another worker.
var confirmFirst = []string{"approve", "merge", "abandon", "take-over", "retry-merge", "after-release", "merge-anyway"}

// takesOverKeys hand the ticket to the Factory at the stage it is at. While another worker's claim on that stage is
// fresh the Factory would be held by it, so decide do takes the step over as it records the decision: the person asked
// for it to run.
var takesOverKeys = []string{"retry", "run", "revise", "set-test-command", "carry-on", "resolve-main", "resume", "suite-time"}

// fromPRStates are where a send-back may read the review on the ticket's pull request (--from-pr).
var fromPRStates = []string{"pull-request", "changes-requested", "landed"}

// takes is the optional free text an option takes besides its required needs.
var takes = map[string][]string{"carry-on": {"guidance"}, "resolve-main": {"guidance"}}

// mark sets, for each option, whether decide do carries it out, the inputs it needs, whether a person confirms it
// first and whether it takes the step from another worker. The Factory Floor draws a row from these without guessing.
func mark(options []Option, state string, claimed bool) {
	for i := range options {
		o := &options[i]
		route := explain.Val(o.Route)
		can := slices.Contains(carriedOut, o.Key)
		switch {
		case o.Key == "exception": // an exception to an ADR is the intent station's; one to a security blocker is read with an agent
			can = state == "adr-conflict"
		case o.Key == "accept": // a proposed ADR is the intent station's; a policy owner's acceptance is checked in conversation
			can = state == "adr-acceptance"
		case o.Key == "set-test-command": // a build in progress takes it; a build not yet started is the builder's first step
			can = strings.HasPrefix(route, "build set-commands")
		case o.Key == "run" && (state == "stopped" || state == "landed-elsewhere"): // in a conversation, station by station
			can = false
		}
		o.Needs = []string{}
		switch o.Key {
		case "set-test-command":
			o.Needs = []string{"test_cmd"}
		case "answers":
			o.Needs = []string{"answers"}
		case "after-release":
			o.Needs = []string{"checks"}
		}
		o.Do = can
		o.Takes = append([]string{}, takes[o.Key]...)
		if o.Key == "send-back" && slices.Contains(fromPRStates, state) {
			o.Takes = append(o.Takes, "from_pr")
		}
		o.Confirm = slices.Contains(confirmFirst, o.Key)
		o.TakesOver = o.Key == "take-over" || (claimed && can && slices.Contains(takesOverKeys, o.Key))
	}
}

// sendBackWithReview is a person sending the ticket back to its builder with a review from outside MACH: while its pull
// request is open (state pull-request or changes-requested) or after it landed (state landed; landed says merged or
// closed). Never abandoning: the ticket gets a targeted fix on its existing work.
func sendBackWithReview(ticket, state, landed string) Option {
	rounds := " It uses one of the ticket's rounds, and when none is left the builder gets one more."
	if state == "changes-requested" {
		return option("send-back", "Send back with the review", "The review station records the review on the pull request as findings, "+
			"with the person's words first when they give any, and the builder fixes it on the same branch; the fix is verified, reviewed and "+
			"pushed to the same pull request."+rounds, "decide do "+ticket+" send-back", false)
	}
	does := "The review station records the person's reason, and the review on the pull request when they ask for it, as findings, " +
		"and the builder fixes it on the same branch; the fix is verified, reviewed and pushed to the same pull request." + rounds
	if state == "landed" {
		does = "The review station keeps how the ticket landed, and records the person's reason, and the review on its pull request when they ask " +
			"for it, as findings. The builder makes a targeted fix on the same branch, which is verified, reviewed as the difference " +
			"from what landed, and lands as a follow-on of the same ticket." + rounds
		if landed == "closed" {
			does = "Cleanup opens the closed ticket again from its branch first. " + does
		}
	}
	return option("send-back", "Send back with a review", does, fmt.Sprintf(`decide do %s send-back --from-pr --reason "<why>"`, ticket), true)
}

func parkOption(ticket string) Option {
	return option("park", "Park it", "MACH sets the ticket aside with your reason: its branch, working copy, records and rounds stay exactly as "+
		"they are, it takes no place, and the Factory starts nothing on it until a person unparks it or names it.", fmt.Sprintf(`park %s "<why>"`, ticket), true)
}

func unparkOption(ticket, stage string) Option {
	where := ""
	if stage = explain.Clean(stage, 40); stage != "" {
		where = " (" + stage + ")"
	}
	return option("unpark", "Unpark it", "MACH takes the parking off and the ticket is back where it was"+where+": it carries on from there, and a ticket "+
		"that had stopped for a person is offered the choices it had.", "unpark "+ticket, false)
}

// abandonOption is never listed: decide do carries it out only on the person's own explicit request, where 0.38.1
// offered it. Cleanup's own plan says what is deleted before it runs.
func abandonOption(ticket, extra string) Option {
	return option("abandon", "Abandon the ticket", "The cleanup station deletes the ticket's work from this machine for good (its folder, worktrees, "+
		"local branch and the refs MACH kept for it), keeps no archive, and closes the ticket as abandoned"+extra+".", fmt.Sprintf(`abandon %s "<why>"`, ticket), true)
}

// carryOnOption: wherever carry-on is offered it is the first option and the recommended one, before a security
// exception and before anything else. A fix keeps the work moving whatever is decided about the finding.
func carryOnOption(ticket string) Option {
	o := option("carry-on", "Carry on with a fix", "The builder gets one more round on the same branch, with the last findings and what the person "+
		"says to do; nothing already built is redone, and verification and review then run again as normal.", fmt.Sprintf(`carry-on %s "<guidance>"`, ticket), false)
	o.Recommended = true
	return o
}

// verifyAgainOption: the app could not be driven where verification ran; nothing is wrong with the build. A person puts
// the environment right and has the same build verified again.
func verifyAgainOption(ticket string) Option {
	return option("verify-again", "Verify again", "The last verdict is set aside and the same build is verified again from the start; the earlier "+
		"evidence is kept. For when what stopped the checks was where they ran (a sign-in or a service that was not set up), and you have put that "+
		"right. No round is used and nothing is rebuilt.", "decide do "+ticket+" verify-again", false)
}

// afterReleaseOption: a check only the live platform can show; a person marks it, check by check, proven after release.
func afterReleaseOption(ticket string) Option {
	return option("after-release", "Proven after release", "The checks you name, from those MACH could not prove, are recorded as proven after "+
		"release, under your name and with your reason. Verification counts them as deferred, neither failed nor passed; every reviewer sees each "+
		"one, and the merge record lists them as owed after release. A failed check is never let through.",
		fmt.Sprintf(`decide do %s after-release --check <ID> --reason "<why>"`, ticket), true)
}

func runAgain(ticket, does, label string) Option {
	if label == "" {
		label = "Run it again"
	}
	return option("run", label, does, ticket, false)
}

func replanOption(ticket string) Option {
	return option("replan", "Plan it again", "The intent station returns the ticket to spec-ready, keeping the old plan, branch tip and any uncommitted "+
		"files, and the contract engineer writes a new plan.", fmt.Sprintf(`replan %s "<why>"`, ticket), true)
}

// The seat may be one of the project's own (0.52.0), such as 1/team-panel/2.
var exceptionRefRE = regexp.MustCompile(`^\d{1,3}(?:\.\d{1,3})?/[a-z][a-z0-9-]{0,30}/\d{1,3}$`)

func exceptionOption(ticket, mode string, open []string) Option {
	var refs []string
	for _, ref := range open {
		if exceptionRefRE.MatchString(ref) {
			refs = append(refs, ref)
		}
	}
	does := fmt.Sprintf("The review station records the person's exception to %s for the reviewed commit, with their reason. A reject vote that "+
		"rested only on those findings counts as an approval, and the round takes the outcome that recount gives; a person's approval is still "+
		"needed wherever the tier asks for one.", strings.Join(refs, ", "))
	if mode == "renew" {
		does = fmt.Sprintf("The review station records the person's new exception to %s for the approved commit, with their reason, in place of the expired one.",
			strings.Join(refs, ", "))
	}
	return option("exception", "Record a security exception", does, fmt.Sprintf(`except %s %s "<why>"`, ticket, strings.Join(refs, " ")), true)
}

func amendOption(ticket string, fromStudio bool) Option {
	told := " There is no return to the interview."
	if fromStudio {
		told = " The product manager is told on the slice's issue."
	}
	return option("amend", "Change the slice's scope here", "Your decision is recorded under your name and amends the slice's spec: the contract "+
		"engineer writes the change into the spec as a recorded amendment and plans the ticket again from it."+told,
		fmt.Sprintf(`decide do %s amend --reason "<your decision>"`, ticket), true)
}

func amendUndoOption(ticket string, n int) Option {
	return option("amend-undo", "Undo the amendment", fmt.Sprintf("The spec goes back to what it was before amendment %d, in a new commit on the "+
		"ticket's branch, and the ticket is planned again; the amendment stays in the ticket's record as undone, and the product manager is told "+
		"it was undone.", n), "decide do "+ticket+" amend-undo", false)
}

// TakeOverEffect is, as the end of a sentence, what a take-over means for the other worker; TakeOverEffectFactory
// when the other worker is a Factory run.
const (
	TakeOverEffect        = "the other worker stops at its next step."
	TakeOverEffectFactory = "the Factory's run on it is ended, and the other worker stops at its next step."
)

func takeOverDoes(step string, factoryRun bool) string {
	effect := TakeOverEffect
	if factoryRun {
		effect = TakeOverEffectFactory
	}
	if step == "" {
		step = "current"
	}
	return fmt.Sprintf("MACH takes the %s step from the other worker for you and carries the ticket on: %s", step, effect)
}
