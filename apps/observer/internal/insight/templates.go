package insight

import "strings"

// Every word an insight shows is here, so the wording can be reviewed in one place. A template is
// fixed text with {name} placeholders that the rules fill with numbers, identifiers and labels from
// this file only; no text from the Factory's records is ever placed in one.
//
// Wording rules (enforced by TestTemplatesWording): an insight states what was recorded and how it
// compares with a stated threshold; it never claims a cause, never treats two figures seen together
// as one depending on the other, never claims a trend on two windows, and never suggests changing,
// removing or loosening verification, security review or a person's approval. It is read by a
// product owner (TestTemplatesSayNoCode): no metric code, record field, rule id, file name or
// comparison sign; a check and a station by the name the Factory Floor gives them.

// InvestigationLabel heads every possible investigation.
const InvestigationLabel = "Possible investigation (a suggestion to look further, not a conclusion)"

// Notice is stated on every reply.
const Notice = "Improvement opportunities are fixed rules over recorded figures. They are advisory and read-only: " +
	"they describe what was recorded and where to look, they do not establish why it happened, and none of them is a reason " +
	"to change verification, security review or a person's approval."

// gatesStay closes every investigation that touches throughput.
const gatesStay = " Verification, security review and a person's approval stay as they are whatever this shows."

// tuning closes every investigation that could end in a change to the Factory's rules.
const tuning = " Any change to the Factory's rules goes through a ticket the observe station files to tune the Factory, and that ticket's review."

// Text is one rule's wording.
type Text struct {
	Title         string
	Condition     string
	Why           string
	Investigation string
}

// Templates are every rule's wording, by rule id. A condition states what was found, once; the
// rule's threshold is said apart (Finding.Threshold, in words) and is not repeated in it.
var Templates = map[string]Text{
	RuleStationShare: {
		Title:     "{Station} holds {share} of the measured station time",
		Condition: "{Station} holds {share} of the measured station time in this selection ({station_time} of {total_time}), over {visits} visits, {measured} of them measured. A visit the records show was not continuous (its execution ended before it left the station) has no measured length and is in neither figure.",
		Why: "Time at one station is spent again for every visit to it, so a station with a large share of the measured time " +
			"is where the selection's measured time sits. Visits whose length was not measured are counted apart and are not in the share.",
		Investigation: "Open the longest visits to {Station} and compare them with its middle visit ({median}) and with the slowest one in ten ({p90} or more); " +
			"check whether a few tickets or many hold the time." + gatesStay,
	},
	RuleWaitP90: {
		Title:     "One in ten {wait} lasted {p90} or more",
		Condition: "Of {measured} measured {wait}{also_recorded}, one in ten lasted {p90} or more; the middle one lasted {median}.",
		Why: "A long tail means some tickets or slices spent much longer waiting than the typical one. " +
			"A wait is recorded time in which no station was working on the item.",
		Investigation: "Open the longest {wait} and read when each began and ended, and what the item waited on." + gatesStay,
	},
	RuleWaitShare: {
		Title:     "Measured {wait} add up to {share} of the measured time from dispatch to merge",
		Condition: "Measured {wait} total {wait_time} over {measured} waits; the measured time from dispatch to merge in the same selection totals {c3_time} over {c3_count} merged tickets. That is {share}.",
		Why: "Both totals are recorded in the same selection, but they are not the same set of tickets: some waits belong to tickets " +
			"not merged in it. The ratio places the waits beside the delivery time; it does not measure how much shorter delivery would have been.",
		Investigation: "Open the {wait} by length and see which tickets they belong to and which station each ticket entered next." + gatesStay,
	},
	RuleRemediationShare: {
		Title:     "Visits after the first judging round hold {share} of the measured station time",
		Condition: "Station visits in round 2 or later total {later_time} of {total_time} measured station time ({share}), over {later_visits} of {visits} measured visits with a recorded round.",
		Why: "A round after the first is a revision after a failed verification or a rejected review, so this share is the measured time " +
			"the selection spent on revisions. Visits with no recorded round are counted apart.",
		Investigation: "Open the visits in round 2 by length and read the verification failures and review decisions that came before them." + gatesStay,
	},
	RuleFirstPass: {
		Title:     "First-pass rate {value}, below the observe station's target",
		Condition: "{num} of {den} merged tickets passed on the first round ({value}).",
		Why: "The observe station tracks this target for every finished ticket; a ticket that does not pass first goes through build, " +
			"verification and review again.",
		Investigation: "Read the verification failures and review rejections of the tickets that needed more than one round, grouped by what failed." + tuning,
	},
	RuleRounds: {
		Title:         "Average judging rounds {value}, above the observe station's target",
		Condition:     "Merged tickets took {num} judging rounds over {den} tickets ({value} on average).",
		Why:           "The observe station tracks this target; each round past the first repeats build, verification and review for the same slice.",
		Investigation: "Open the review rounds that were rejected and the verifications that failed, and look for failures that repeat." + tuning,
	},
	RuleEscalation: {
		Title:     "Escalation rate {value}, above the observe station's target",
		Condition: "{num} of {den} finished tickets were escalated to a person ({value}).",
		Why: "An escalated ticket reached the three-round limit or a question only a person can answer. " +
			"Escalation is the line working as designed; the rate says how often it was needed.",
		Investigation: "Open the escalated tickets and read the findings of the round each stopped in." + gatesStay,
	},
	RuleTrendRejections: {
		Title:         "Review rejection rate higher in the later window",
		Condition:     "Review rounds rejected or escalated: {later} of decided rounds in the later window ({later_num} of {later_den}), {earlier} in the earlier window ({earlier_num} of {earlier_den}).",
		Why:           "Two windows are two observations, not a trend. The difference is recorded; whether it continues is not known from them.",
		Investigation: "Open the rejected rounds of the later window and compare their findings with the earlier window's." + gatesStay,
	},
	RuleTrendVerification: {
		Title:         "Failed verification rate higher in the later window",
		Condition:     "Verification verdicts that did not pass: {later} in the later window ({later_num} of {later_den}), {earlier} in the earlier window ({earlier_num} of {earlier_den}).",
		Why:           "Two windows are two observations, not a trend. The difference is recorded; whether it continues is not known from them.",
		Investigation: "Open the failed verifications of the later window and read which checks failed, grouped by what they check." + gatesStay,
	},
	RuleRecurringFailure: {
		Title:         "Failed {kind} checks recur across {tickets} tickets",
		Condition:     "Failed {kind} verification checks were recorded on {tickets} tickets ({count} checks), {share} of the {analyzed} tickets that visited verification.",
		Why:           "The observe station treats a problem seen on several tickets as a pattern worth a rule proposal; this is the same test over the failed checks, grouped by what they check.",
		Investigation: "Read the failed {kind} checks ticket by ticket and look for what they share." + tuning,
	},
	RuleRecurringGate: {
		Title:         "{Gate} refused work on {tickets} tickets",
		Condition:     "{Gate} refused work on {tickets} tickets ({count} refusals), {share} of the {analyzed} tickets with a recorded station history.",
		Why:           "A check that refuses work on several tickets is a condition the line met again and again; each refusal is the check doing its work.",
		Investigation: "Open the refusals of {gate} and read, ticket by ticket, why each was refused." + gatesStay,
	},
	RuleRecurringBlocker: {
		Title:         "Review blockers citing {rule} recur across {tickets} tickets",
		Condition:     "Review blocker findings citing rule {rule} were recorded on {tickets} tickets ({count} findings), {share} of the {analyzed} tickets that visited review.",
		Why:           "The observe station treats blockers that cite one rule on several tickets as a pattern worth a rule proposal; this is the same test over the rules the blockers cite.",
		Investigation: "Read the blocker findings that cite {rule}, ticket by ticket." + tuning,
	},
	RuleCapacityHeld: {
		Title:     "Work was recorded waiting for a free place on {days} days",
		Condition: "The scheduler recorded work held for a free place (the Factory's recorded limit is {limit} executions at once) on {days} days of this selection: {waits} waits of {items} tickets or slices.",
		Why: "Each of these waits is the scheduler's own record that every place was in use while the item was ready. " +
			"It is not read from how busy the Factory looked.",
		Investigation: "Open the waits and the work in parallel over the same days, and see which executions held the places." + gatesStay,
	},
	RuleExecShare: {
		Title:     "{measure}: {value} of {population}",
		Condition: "{measure}: {num} of {den} {population} ({value}).",
		Why: "Each of these executions needed a recovery, ended without moving the ticket, or ended in a way the supervisor could not tell; " +
			"the recorded outcome of the work is in the ticket's own records.",
		Investigation: "Open these executions and read how each ended and what the next execution of the same ticket did." + gatesStay,
	},
	RuleExecLater: {
		Title:         "{measure} higher in the later window",
		Condition:     "{measure}: {later} in the later window ({later_num} of {later_den}), {earlier} in the earlier window ({earlier_num} of {earlier_den}).",
		Why:           "Two windows are two observations, not a trend. The difference is recorded; whether it continues is not known from them.",
		Investigation: "Open the later window's executions of this sort and compare how they ended with the earlier window's." + gatesStay,
	},
	RuleCostLater: {
		Title:     "Recorded cost higher in the later window, with no more integrated slices",
		Condition: "Recorded cost: {later_cost} over {later_den} executions in the later window, {earlier_cost} over {earlier_den} in the earlier window ({ratio} of it). Integrated slices recorded: {later_t2} later, {earlier_t2} earlier. Recorded cost covers {later_cov} and {earlier_cov} of the executions expected to record one (failed executions record none and are not counted).",
		Why: "Recorded cost only, as Claude reported it and MACH recorded it; nothing is estimated. The two figures are seen together; " +
			"that does not show that one depends on the other, and integrated slices differ in size.",
		Investigation: "Open the later window's executions by recorded cost and see which tickets and stages they ran.",
	},
	RuleUsageMissing: {
		Title:     "{missing} of {population_short} have no {record}",
		Condition: "{without} of {eligible} {population} in this selection carry no {record} ({missing}).",
		Why: "Figures read from this record leave these executions out, so every total read from it in this selection is a lower bound. " +
			"This is a note on the records, not on the work.",
		Investigation: "List the executions without it and read how each ended.",
	},
	RuleLifecycleCoverage: {
		Title:         "{share} of tickets have a recorded station history",
		Condition:     "{with} of {tickets} tickets in this selection have a recorded station history ({share}); station visits, checks and waits are read only from it.",
		Why:           "Tickets without a station history are missing from every station figure, so those figures describe part of the work. This is a note on the records, not on the work.",
		Investigation: "Open the tickets without a station history and check whether they ran before MACH recorded one, or were run by hand.",
	},
}

// Labels for subjects (fixed words, never record text).
var waitLabels = map[string]string{
	"dependency": "waits on a dependency", "queue": "waits in the queue (ready, not dispatched)", "capacity": "waits for execution capacity",
	"capacity-slice": "waits for slice capacity", "human-approval": "waits for a person's approval", "person": "waits while stopped for a person",
}

var execMeasures = map[string]string{
	"S1":          "Recoveries per claimed execution",
	"S2":          "Executions with an unknown outcome",
	"X1":          "Failed executions",
	"interrupted": "Interrupted, timed-out or could-not-start executions",
}

// stationNames are the stations as the Factory Floor names them (web src/sim/human.ts STATION_NAMES).
var stationNames = map[string]string{
	"intake": "Intake", "groom": "Groom", "plan": "Plan", "audit": "Audit", "build": "Build", "verify": "Verify", "review": "Review",
	"human-approval": "Person's approval", "merge": "Merge", "cleanup": "Clean-up", "observe": "Observe",
}

// stationName is a station in words; one this table does not know reads as words.
func stationName(id string) string {
	if n, ok := stationNames[id]; ok {
		return n
	}
	return upperFirst(codeWords(id))
}

// gateNames are the checks a recurring refusal can name, as a sentence says them. They follow the
// Factory Floor's names (web src/sim/human.ts GATE_WORDS): its "Test seen failing first" is "the
// check that tests fail first" here.
var gateNames = map[string]string{
	"build.red":             "the check that tests fail first",
	"build.green":           "the check that tests pass",
	"red-before-green.task": "the check that tests fail before they pass",
	"frozen-tests":          "the check that tests are left unchanged",
	"verify.verdict":        "the verification verdict",
	"verify.check":          "the verification checks",
	"verify.compare":        "the comparison with the design",
	"audit.readiness":       "the readiness check",
	"groom.finalize":        "the spec sign-off",
	"groom.policy":          "the grooming rules",
	"plan.check":            "the plan check",
	"plan.spec":             "the spec questions",
	"plan.adr":              "the architecture decision check",
	"review.verdict":        "a reviewer's vote",
	"review.decide":         "the review's decision",
	"merge.land":            "landing on main",
	"merge.main_moved":      "the check that main has not moved on",
	"merge.landed_overlap":  "the check for overlap with work already landed",
	"round-limit":           "the round limit",
	"build.start":           "starting the build",
	"build.revise":          "starting a revision",
	"build.task":            "a task step",
	"build.finish":          "finishing the build",
	"build.join":            "joining the lanes",
	"verify.start":          "starting verification",
	"verify.finish":         "finishing verification",
	"review.start":          "starting the review",
	"merge.run":             "starting the merge",
	"cleanup.run":           "the clean-up",
}

// gateName is a check in words; one this table does not know reads by its station and its step
// (the Build check “lanes close”).
func gateName(gate string) string {
	if n, ok := gateNames[gate]; ok {
		return n
	}
	if st, step, ok := strings.Cut(gate, "."); ok {
		if n, known := stationNames[st]; known {
			return "the " + n + " check “" + codeWords(step) + "”"
		}
	}
	return "the check “" + codeWords(gate) + "”"
}

// codeWords reads a code as words: "matrix-rule" is "matrix rule".
func codeWords(code string) string {
	return strings.TrimSpace(strings.NewReplacer("-", " ", "_", " ", ".", " ").Replace(code))
}

// filterNames are the filters a rule may not honour, in words.
var filterNames = map[string]string{"risk": "risk", "app_type": "app type", "model": "model", "station": "station", "outcome": "outcome", "provenance": "configuration", "epic": "epic"}

// filterName is a filter in words.
func filterName(k string) string {
	if n, ok := filterNames[k]; ok {
		return n
	}
	return codeWords(k)
}

// NotEvaluated reasons (fixed text with numbers).
const (
	reasonNoFlow         = "the station, wait and coverage figures were not read: {why}"
	reasonFewVisits      = "needs at least {min} measured station visits; {n} recorded"
	reasonFewStations    = "needs measured time at two stations or more; {n} recorded"
	reasonStationFilter  = "a station filter leaves one station, so a share among stations has no meaning"
	reasonFewSubject     = "needs at least {min} measured {what}; {n} recorded"
	reasonNoWaits        = "no wait was recorded in this selection"
	reasonFewDen         = "needs at least {min} {what}; {n} recorded"
	reasonNoValue        = "the figure has no value: {why}"
	reasonNoCompare      = "needs a comparison window: {why}"
	reasonPrevFew        = "needs at least {min} {what} in each window; {later} later, {earlier} earlier"
	reasonCoverage       = "coverage is below {min} in a window ({later} later, {earlier} earlier), too low to compare"
	reasonSuspect        = "a recorded history gap makes one of the windows suspect"
	reasonFewAnalyzed    = "needs at least {min} tickets looked at (the observe station's minimum); {n} recorded"
	reasonLastRuns       = "this rule reads a period of days; when the observe station's last finished tickets are chosen, only its three target rules are checked"
	reasonNoLimit        = "no Factory limit on executions at once is recorded, so no wait for a free place can be read"
	reasonNoCapWaits     = "no wait for a free place was recorded in this selection"
	reasonFilter         = "this rule cannot honour the {filter} filter"
	reasonHistoryUnknown = "the start of the recorded history is not known, so the earlier window cannot be shown to lie inside it"
	reasonBeforeHistory  = "the earlier window starts {from}, before the recorded history ({history}): it would compare a window the observer holds only in part"
)
