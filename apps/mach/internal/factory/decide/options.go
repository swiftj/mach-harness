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
	Label       string   `json:"label"` // one to five words
	Does        string   `json:"does"`  // one sentence
	Route       *string  `json:"route"` // the run skill's input that carries it out; nil for "wait"
	NeedsReason bool     `json:"needs_reason"`
	Recommended bool     `json:"recommended"`
	Do          bool     `json:"do"`         // decide do carries it out by itself
	Needs       []string `json:"needs"`      // the other inputs it needs: "test_cmd", "answers", "checks"
	Takes       []string `json:"takes"`      // optional free text it takes: "guidance"
	Confirm     bool     `json:"confirm"`    // a person confirms it first: it cannot be undone, or it stops another worker
	TakesOver   bool     `json:"takes_over"` // decide do takes the step from another worker as it records this

	extra string // abandon: what else it does, said at the end of its sentence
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
var carriedOut = []string{"approve", "send-back", "merge", "abandon", "replan", "retry", "run", "revise", "answers", "wait", "take-over",
	"carry-on", "resolve-main", "answer", "ask", "retry-merge", "after-release", "send-to-builder", "verify-again", "amend", "amend-undo",
	"resume", "suite-time", "park", "unpark", "build-anyway"}

// confirmFirst are decisions a person confirms first: they cannot be undone, or they stop another worker.
var confirmFirst = []string{"approve", "merge", "abandon", "take-over", "retry-merge", "after-release"}

// takesOverKeys hand the ticket to the Factory at the stage it is at. While another worker's claim on that stage is
// fresh the Factory would be held by it, so decide do takes the step over as it records the decision: the person asked
// for it to run.
var takesOverKeys = []string{"retry", "run", "revise", "set-test-command", "carry-on", "resolve-main", "resume", "suite-time"}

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
		o.Confirm = slices.Contains(confirmFirst, o.Key)
		o.TakesOver = o.Key == "take-over" || (claimed && can && slices.Contains(takesOverKeys, o.Key))
	}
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

// abandonOption: never the only option, never first and never recommended. Its sentence gets what is deleted later.
func abandonOption(ticket, extra string) Option {
	o := option("abandon", "Abandon the ticket", abandonDoes(nil, extra), fmt.Sprintf(`abandon %s "<why>"`, ticket), true)
	o.extra = extra
	return o
}

// AtStake is what abandoning a ticket deletes that is nowhere else.
type AtStake struct {
	UnmergedCommits  int `json:"unmerged_commits"`
	UncommittedFiles int `json:"uncommitted_files"`
}

// abandonDoes: the work is deleted for good, how much of it is nowhere else, and that nothing is archived.
func abandonDoes(stake *AtStake, extra string) string {
	counted := ""
	if stake != nil {
		counted = fmt.Sprintf(", with its %d unmerged %s and %d uncommitted %s", stake.UnmergedCommits, explain.Plural(stake.UnmergedCommits, "commit", "commits"),
			stake.UncommittedFiles, explain.Plural(stake.UncommittedFiles, "file", "files"))
	}
	return "The cleanup station deletes the ticket's work from this machine for good (its folder, worktrees, local branch and the refs MACH " +
		"kept for it" + counted + "), keeps no archive, and closes the ticket as abandoned" + extra + "."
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

var exceptionRefRE = regexp.MustCompile(`^\d{1,3}(?:\.\d{1,3})?/[a-z]+/\d{1,3}$`)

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

func amendOption(ticket string) Option {
	return option("amend", "Change the slice's scope here", "Your decision is recorded under your name and amends the slice's spec: the contract "+
		"engineer writes the change into the spec as a recorded amendment and plans the ticket again from it, and the product manager is told on "+
		"the slice's issue.", fmt.Sprintf(`decide do %s amend --reason "<your decision>"`, ticket), true)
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
