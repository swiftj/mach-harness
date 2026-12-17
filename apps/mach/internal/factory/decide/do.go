package decide

import (
	"encoding/json/jsontext"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/factory/decide/explain"
	"mach/internal/factory/decide/loose"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// What `mach decide do <ticket> <option>` does: it records one person's decision on one waiting ticket, then lets the
// Factory carry it on. The terminal (the run skill, on the person's word) and the Factory Floor both call it, so a
// decision is recorded one way wherever it is made.
//
// It adds no power. It reads the list `mach decide` gives for the ticket now and carries out only an option that list
// offers, through the station that owns it, with that station's own gates. An option that needs an agent or a
// conversation (do: false) is answered with the command to run, and nothing changes. After a decision that moves the
// ticket, the supervisor's hold on it is lifted and the Factory supervisor is woken or started.
//
// Another worker's claim on the ticket never stops a person's decision: it is said in the answer's warnings, and an
// option marked takes_over takes the step from that worker as it is recorded.
//
// Two people deciding at once: the decision lock keeps two decisions apart. A second decision waits for it (nine
// minutes from the terminal, five seconds from the Factory Floor, which asks again by itself). If the lock is still held
// then, the answer is busy and nothing is recorded yet. A decision the first made moot is answered, not refused, with
// what was decided, by whom and when, and what is on offer now (already_decided).

const (
	// LockWait is how long a decision from the terminal waits for another to finish: inside the longest command
	// Claude Code runs, as a merge with the project's tests is the longest station call.
	LockWait = 540 * time.Second
	// LockWaitFloor is how long a decision from the Factory Floor waits: the page asks again by itself.
	LockWaitFloor = 5 * time.Second
	busyNow       = "Recording after another decision finishes."
	guidanceLimit = 4000
)

var (
	checkRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._#/-]{0,59}$`)
	adrRE   = regexp.MustCompile(`^ADR-\d{4}$`)
)

// Args is what a person gave with their decision. A person's reason, answers and name are passed on exactly as given.
type Args struct {
	By          string   // the person who decided; "" for git config user.name
	Reason      *string  // their reason, in their own words
	ADRs        []string // the ADRs an accept is for
	TestCmd     *string  // set-test-command: the command that runs the tests
	AnswersFile string   // answers: a JSON file
	Guidance    *string  // carry-on, resolve-main: what the builder should do differently
	Checks      []string // after-release: the unproven checks
	Via         string   // "terminal" (default) or "floor"
	FromPR      bool     // send-back: the review on the ticket's pull request is read as findings
	PRAddress   string   // send-back --from-pr=<address>: another pull request than the ticket's own
	ToFactory   bool     // take-over: the Factory carries the ticket on afterwards
	Holder      string   // this conversation's holder: its own claim is not another worker's
	LockWait    *time.Duration
	OnWait      func() // told once when the decision waits for another
}

// StationCall is what a station did with a decision.
type StationCall struct {
	Name    string         `json:"name"`
	Command string         `json:"command"`
	Answer  jsontext.Value `json:"answer"`
	Plan    jsontext.Value `json:"plan,omitzero"`
}

// TicketUpdate is the tracker's change after a decision. A failure here is said, never a refusal: the decision stands.
type TicketUpdate struct {
	Updated bool   `json:"updated"`
	Note    string `json:"note,omitzero"`
	Then    string `json:"then,omitzero"`
}

// Earlier is the decision another person recorded first.
type Earlier struct {
	Option string `json:"option"`
	At     string `json:"at"`
	Via    string `json:"via"`
}

// Offered is an option on offer now.
type Offered struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Do    bool   `json:"do"`
}

// Result is what decide do answers. The Factory Floor reads ticket_id, option, done, now, in_conversation, command,
// why, note, supervisor, why_not, unparked, warnings, busy, already_decided, decided.at and took_over.taken.
type Result struct {
	TicketID string       `json:"ticket_id"`
	Option   string       `json:"option"`
	Done     bool         `json:"done"`
	By       *string      `json:"by"`
	Via      string       `json:"via,omitzero"`
	Station  *StationCall `json:"station,omitzero"`
	Warnings []string     `json:"warnings"`

	Unparked       bool           `json:"unparked"`
	Supervisor     string         `json:"supervisor"`
	Pid            *int           `json:"pid"`
	WhyNot         *string        `json:"why_not"`
	Lifetime       *string        `json:"lifetime,omitzero"`
	Given          []string       `json:"given,omitzero"`
	NotGiven       []NotGiven     `json:"not_given,omitzero"`
	AlreadyRunning jsontext.Value `json:"already_running,omitzero"`
	Now            string         `json:"now"`
	Note           string         `json:"note,omitzero"`

	Ticket      *TicketUpdate  `json:"ticket,omitzero"`
	TookOver    *TookOver      `json:"took_over,omitzero"`
	AnswersFile string         `json:"answers_file,omitzero"`
	Told        jsontext.Value `json:"told,omitzero"`
	Sent        *Asked         `json:"sent,omitzero"`

	Busy bool   `json:"busy,omitzero"`
	Then string `json:"then,omitzero"`

	InConversation bool   `json:"in_conversation,omitzero"`
	Command        string `json:"command,omitzero"`
	Why            string `json:"why,omitzero"`

	AlreadyDecided bool      `json:"already_decided,omitzero"`
	Decided        *Earlier  `json:"decided,omitzero"`
	Same           bool      `json:"same,omitzero"`
	State          *string   `json:"state,omitzero"`
	OnOffer        []Offered `json:"on_offer,omitzero"`

	keepHere bool // take-over from the terminal without the Factory: the ticket is the person's, carried on in Claude Code
}

// Words is the answer as a person reads it.
func (r *Result) Words() string {
	if r.InConversation {
		return r.Why
	}
	if r.Busy {
		return r.Now + " " + r.Then
	}
	var lines []string
	if r.Done {
		for _, w := range r.Warnings {
			lines = append(lines, "Warning: "+w)
		}
	}
	lines = append(lines, r.Now)
	if r.Note != "" {
		lines = append(lines, r.Note)
	}
	if r.Ticket != nil && r.Ticket.Note != "" {
		lines = append(lines, r.Ticket.Note)
	}
	return strings.Join(lines, "\n")
}

// wordsDecided is how a decision is said to a second person whose own decision it made moot.
var decidedWords = map[string]string{
	"approve": "Approved", "send-back": "Sent back", "merge": "Merged", "abandon": "Abandoned", "replan": "Sent back to be planned again", "repair": "Repaired in place",
	"accept": "Its ADR was accepted", "exception": "An exception to its ADR was recorded", "set-test-command": "Its test command was set",
	"retry": "Released to run again", "run": "Released to run again", "revise": "Released to be revised", "answers": "Its open questions were answered",
	"answer": "Its question about the spec was answered", "ask": "Its question was sent to the product manager",
	"take-over": "Taken over", "carry-on": "Carried on with a fix", "resolve-main": "Given to the builder to resolve the conflict with main",
	"retry-merge": "Its merge was tried again", "send-to-builder": "Its stopped merge was sent back to the builder",
	"after-release": "Some of its checks were marked proven after release", "verify-again": "Its last verdict was set aside, to be verified again",
	"amend": "Its slice's scope was changed by a person's decision", "amend-undo": "The amendment of its slice's spec was undone",
	"resume": "Carried on after errors outside the work", "suite-time": "Its suite was given more time",
	"park": "Parked", "unpark": "Unparked", "build-anyway": "Its build was let start before what it depends on was merged",
	"merge-anyway": "Merged over the review that asked for changes",
	"skip-notes":   "Let go on without fixing the review's notes", "fix-notes": "Sent to have the review's notes fixed first",
	"build-large": "Its plan was let be built at its size", "split": "Its slice was split",
}

// waitingFor is what a ticket waits for now, by its state.
var waitingFor = map[string]string{
	"approval": "a person's approval", "merge": "the merge", "pull-request": "its pull request to land",
	"merge-stopped": "a person to decide on the stopped merge", "answers": "answers to its open questions",
	"build-gate": "a person to decide on the stopped build", "stopped": "a person to say it may run again", "parked": "a person to unpark it",
	"worker-in-cell": "the other worker, or for someone to take it over", "main-conflict": "a person to decide on the conflict with the main branch",
	"escalated": "a person to carry it on with a fix", "stuck": "a person to carry it on", "landed-elsewhere": "a person's merge of this copy",
	"already-on-main": "this copy to be closed out", "security-veto": "a person to decide on the security finding",
	"interrupted": "a person to carry it on after errors outside the work", "dependency": "a slice it depends on to be merged",
	"changes-requested": "a person to decide on the review that asked for changes",
	"large-slice":       "a person to build its large plan as it is, or split the slice",
	"notes-pass":        "the builder to fix the review's notes",
}

// inConversation is why an option is left to a conversation, said with the command to run.
var inConversation = map[string]string{
	"interview":        "The interview continues in a conversation, one question at a time.",
	"exception":        "A security exception is a person's acceptance of a real finding, read with an agent in a conversation first.",
	"accept":           "A policy owner's acceptance is checked against the pack's owner in a conversation.",
	"audit":            "The audit station measures the repository with an agent, in a conversation.",
	"draft":            "The baseline decisions are drafted and settled with an engineer, in a conversation.",
	"new":              "A decision is written with an engineer, in a conversation.",
	"set-test-command": "The build has not started, and its first step is the builder's: a conversation starts it with the command.",
	"run":              "Running it here goes station by station, in a conversation.",
}

// doer is one decision being recorded.
type doer struct {
	c    *cli.Call
	n    *Needs
	now  time.Time
	cfg  *config.Config
	args Args
}

func (d *doer) stamp() string { return d.now.Format("2006-01-02T15:04:05Z") }

func (d *doer) skill() string { return d.n.runSkill() }

// Do records one person's decision on one waiting ticket under the decision lock, then carries the ticket on (outside
// the lock: starting a supervisor may take a moment).
func Do(c *cli.Call, n *Needs, ticket, key string, a Args) (*Result, error) {
	if a.Via == "" {
		a.Via = "terminal"
	}
	if a.Via != "terminal" && a.Via != "floor" {
		return nil, cli.Usagef("--via is terminal or floor, not '%s'.", a.Via)
	}
	cfg, err := config.Load(c.Project)
	if err != nil {
		return nil, refusal.Newf("config-unreadable", "The project's settings cannot be read: %v", err).Then("Fix .factory/config.json, then decide again.")
	}
	d := &doer{c: c, n: n, now: c.Now().UTC(), cfg: cfg, args: a}
	wait := LockWait
	if a.Via == "floor" {
		wait = LockWaitFloor
	}
	if a.LockWait != nil {
		wait = *a.LockWait
	}
	release, held, err := deciding(c, c.Project, wait, a.OnWait)
	if err != nil {
		return nil, fmt.Errorf("waiting for the decision lock: %w", err)
	}
	if !held {
		return &Result{TicketID: ticket, Option: key, By: nameOf(a.By), Via: a.Via, Busy: true, Warnings: []string{}, Supervisor: "none", Now: busyNow,
			Then: "Nothing is recorded yet. The same decide do records it once the other decision has finished."}, nil
	}
	result, next, err := d.record(ticket, key)
	release()
	if err != nil || next == nil {
		return result, err
	}
	if result.keepHere {
		result.Supervisor, result.Pid, result.WhyNot = "none", nil, nil
		result.Now = fmt.Sprintf("%s %s %s in Claude Code carries it on: %s.", next.done, d.skill(), ticket, next.what)
		return result, nil
	}
	going := d.carry(ticket)
	result.Supervisor, result.Pid, result.WhyNot, result.Lifetime = going.Supervisor, going.Pid, going.WhyNot, going.Lifetime
	result.Given, result.NotGiven, result.AlreadyRunning = going.Given, going.NotGiven, going.AlreadyRunning
	result.Now = next.done + " " + d.carried(ticket, going, next.what)
	return result, nil
}

func nameOf(by string) *string {
	name := strings.Join(strings.Fields(by), " ")
	if name == "" {
		return nil
	}
	return &name
}

// carry wakes or starts the Factory supervisor. A failure is said, never undone: the decision is recorded.
func (d *doer) carry(ticket string) *Going {
	if d.n.CarryOn == nil {
		return &Going{Supervisor: "none", WhyNot: explain.Ptr("This MACH does not start the Factory supervisor after a decision.")}
	}
	going, err := d.n.CarryOn(d.c, ticket, d.args.Via != "floor")
	if err != nil {
		return &Going{Supervisor: "none", WhyNot: explain.Ptr(err.Error())}
	}
	if going == nil {
		going = &Going{}
	}
	if going.Supervisor != "started" && going.Supervisor != "woken" {
		going.Supervisor = "none"
		going.Lifetime = nil
	}
	return going
}

// carried is what happens to the ticket now, as it really is: the Factory's (and how long it runs), or nobody's yet.
func (d *doer) carried(ticket string, going *Going, what string) string {
	for _, ng := range going.NotGiven {
		if ng.TicketID == ticket {
			return fmt.Sprintf("It is not given to the Factory: %s Next: %s.", explain.Sentence(ng.Why), what)
		}
	}
	if (going.Supervisor == "started" || going.Supervisor == "woken") && (going.Given == nil || slices.Contains(going.Given, ticket)) {
		while := "in the background"
		if explain.Val(going.Lifetime) == "session" {
			while = "while Claude Code is open"
		}
		return fmt.Sprintf("The Factory carries it on %s: %s.", while, what)
	}
	why := explain.Sentence(explain.Val(going.WhyNot))
	if why == "" {
		why = "No Factory supervisor runs here."
	}
	return fmt.Sprintf("%s %s %s in Claude Code carries it on: %s.", why, d.skill(), ticket, what)
}

type next struct{ done, what string }

func onOffer(item *Ticket) string {
	var parts []string
	for _, o := range item.Options {
		parts = append(parts, o.Key+" ("+o.Label+")")
	}
	if len(parts) == 0 {
		return "nothing"
	}
	return strings.Join(parts, "; ")
}

// listed is decide's list for this one ticket, computed now.
func (d *doer) listed(ticket string) (*Listing, *Ticket, error) {
	listing, err := List(d.c, d.n, []string{ticket}, d.args.Holder)
	if err != nil {
		return nil, nil, err
	}
	for _, item := range listing.Tickets {
		if item.TicketID == ticket {
			return listing, item, nil
		}
	}
	return listing, nil, nil
}

func (d *doer) alreadyDecided(ticket, key, name string, earlier *Decided, item *Ticket, listing *Listing) *Result {
	who := strings.Join(strings.Fields(earlier.By), " ")
	if who == "" {
		who = "a person"
	}
	where := ""
	if earlier.Via == "floor" {
		where = " in the Factory Floor" // a person who decided in the Factory Floor and is then asked in Claude Code knows it counted
	}
	said := fmt.Sprintf("%s by %s%s at %s.", decidedWords[earlier.Option], who, where, work.Clock(earlier.At, d.now))
	r := &Result{TicketID: ticket, Option: key, By: nameOf(name), AlreadyDecided: true, Decided: &Earlier{Option: earlier.Option, At: earlier.At, Via: earlier.Via},
		Same: key == earlier.Option, Warnings: []string{}, Supervisor: "none", Command: d.skill() + " decide " + ticket, OnOffer: []Offered{}}
	if item == nil {
		answer := ""
		for _, nw := range listing.NotWaiting {
			if nw.TicketID == ticket {
				answer = nw.Answer
			}
		}
		if answer == "" {
			answer = ticket + " is not waiting for a person now."
		}
		said += " " + explain.Sentence(answer)
	} else {
		r.State = &item.State
		r.Warnings = append(r.Warnings, item.Warnings...)
		if waits := waitingFor[item.State]; waits != "" {
			said += " It is now waiting for " + waits + "."
		} else {
			said += " Now: " + explain.Sentence(item.Situation.Summary)
		}
		for _, o := range item.Options {
			r.OnOffer = append(r.OnOffer, Offered{Key: o.Key, Label: o.Label, Do: o.Do})
		}
		if len(item.Options) > 0 {
			said += " On offer now: " + onOffer(item) + "."
		}
	}
	r.Now = said
	return r
}

func (d *doer) gitName() string {
	res, err := gitxName(d.c)
	if err != nil {
		return ""
	}
	return res
}

// record is the decision itself: the answer, and what was done and what happens next (nil when nothing is left to
// carry on).
func (d *doer) record(ticket, key string) (*Result, *next, error) {
	a := d.args
	a.ADRs = slices.Compact(slices.Clone(a.ADRs))
	a.Checks = slices.Compact(slices.Clone(a.Checks))
	for _, id := range a.Checks {
		if !checkRE.MatchString(id) {
			return nil, nil, refuse("check-id-invalid", "'%s' is not a check ID such as AC-03. Nothing was recorded.", cut(id, 60))
		}
	}
	for _, id := range a.ADRs {
		if !adrRE.MatchString(id) {
			return nil, nil, refuse("adr-id-invalid", "'%s' is not an ADR ID such as ADR-0007. Nothing was recorded.", id)
		}
	}
	by := a.By
	if strings.TrimSpace(by) == "" {
		by = d.gitName()
	}
	name := strings.Join(strings.Fields(by), " ")
	listing, item, err := d.listed(ticket)
	if err != nil {
		return nil, nil, err
	}
	if item != nil && key == "abandon" && item.abandon != nil {
		// Never offered, carried out only on the person's own explicit request, where 0.38.1 offered it: the run skill's
		// abandon row goes through cleanup, and this answers a person who names it here.
		item.Options = append(slices.Clone(item.Options), *item.abandon)
	}
	if item == nil || !slices.ContainsFunc(item.Options, func(o Option) bool { return o.Key == key }) {
		// Another person's decision, recorded first, may have made this one moot: say what they decided, not "refused".
		if earlier := lastDecided(d.c.Project, ticket, d.now); earlier != nil {
			return d.alreadyDecided(ticket, key, name, earlier, item, listing), nil, nil
		}
	}
	if item == nil {
		for _, nw := range listing.NotWaiting {
			if nw.TicketID == ticket {
				return nil, nil, refusal.New("not-waiting", nw.Answer+" Nothing was recorded.").Then(d.skill() + " decide lists what is waiting for a person.")
			}
		}
		return nil, nil, refusal.Newf("not-waiting", "%s is not waiting for a person now, so nothing was recorded.", ticket).Then(d.skill() + " decide lists what is waiting.")
	}
	idx := slices.IndexFunc(item.Options, func(o Option) bool { return o.Key == key })
	if idx < 0 {
		return nil, nil, refusal.Newf("not-on-offer", "\"%s\" is not on offer for %s now, so nothing was recorded. On offer: %s.", key, ticket, onOffer(item)).
			Then(fmt.Sprintf("%s decide %s shows each one.", d.skill(), ticket))
	}
	choice := item.Options[idx]
	if !choice.Do {
		command := orStr(item.DecideCommand, d.skill()+" decide "+ticket)
		why := inConversation[key]
		if why == "" {
			why = "This needs a conversation."
		}
		return &Result{TicketID: ticket, Option: key, InConversation: true, Command: command, Warnings: []string{}, Supervisor: "none",
			Why: why + " Nothing was changed; run " + command + " in Claude Code."}, nil, nil
	}
	targets := optionADRs(item, key)
	var unproven []string
	if key == "after-release" {
		unproven = item.Situation.Unproven
	}
	if err := checkInputs(choice, key, name, a, targets, unproven); err != nil {
		return nil, nil, err
	}
	r := &Result{TicketID: ticket, Option: key, Done: true, By: nameOf(name), Via: a.Via, Warnings: append([]string{}, item.Warnings...), Supervisor: "none"}
	if key == "wait" {
		r.Now = fmt.Sprintf("Nothing changed: %s waits as it is.", ticket)
		if item.State == "worker-in-cell" {
			r.Now = fmt.Sprintf("Nothing changed: the other worker carries on with %s.", ticket)
		}
		return r, nil, nil
	}
	if (key == "take-over" || choice.TakesOver) && d.n.TakeOver == nil {
		return nil, nil, refusal.New("cannot-take-over", "This MACH cannot take a step over from here, so nothing was recorded.").
			Then(fmt.Sprintf("/mach %s in Claude Code takes it over there.", ticket))
	}
	if d.n.Station == nil && key != "take-over" && key != "resume" && key != "suite-time" && key != "answers" && !slices.Contains([]string{"retry", "run", "revise"}, key) {
		return nil, nil, notJoined("mach's own command tree, to run the station that carries this decision out")
	}
	t := &work.Ticket{Project: d.c.Project, ID: ticket, Dir: store.In(d.c.Project).Ticket(ticket), Env: work.EnvOf(d.c)}
	return d.carryOut(t, item, choice, key, name, r, targets)
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// optionADRs is the ADRs an option acts on: a proposed ADR to accept, or the ADR an exception is to.
func optionADRs(item *Ticket, key string) []string {
	var out []string
	switch {
	case key == "accept" && item.State == "adr-acceptance":
		for _, p := range item.Situation.Proposed {
			if adrRE.MatchString(p.ID) {
				out = append(out, p.ID)
			}
		}
	case key == "exception" && item.State == "adr-conflict" && item.Situation.ADR != nil:
		if id := explain.Val(item.Situation.ADR.ID); adrRE.MatchString(id) {
			out = append(out, id)
		}
	}
	return out
}

// checkInputs refuses inputs an option does not take, and an option without the inputs it needs.
func checkInputs(choice Option, key, name string, a Args, optionADRs, optionChecks []string) error {
	label := choice.Label
	nothing := " Nothing was recorded."
	has := func(s *string) bool { return s != nil && strings.TrimSpace(*s) != "" }
	if key != "wait" && name == "" {
		return refusal.New("no-name", "No name to record the decision under: git config user.name is not set here."+nothing).
			Then(`Give the person's name with --by "<name>", or set it once with git config user.name "<name>".`)
	}
	if key == "answer" && !has(a.Reason) {
		return refusal.Newf("needs-reason", "\"%s\" needs the answer, in the person's own words: give it with --reason \"<their answer>\".%s", label, nothing)
	}
	fromPR := slices.Contains(choice.Takes, "from_pr")
	if (a.FromPR || a.PRAddress != "") && !fromPR {
		return refusal.Newf("takes-no-pull-request", "\"%s\" does not read a pull request's review: leave --from-pr out.%s", label, nothing)
	}
	if choice.NeedsReason && !has(a.Reason) && !(fromPR && a.FromPR) {
		if fromPR {
			return refusal.Newf("needs-reason", "\"%s\" needs the person's reason, in their own words, or the review on the pull request: give "+
				"--reason \"<their words>\", --from-pr, or both.%s", label, nothing)
		}
		return refusal.Newf("needs-reason", "\"%s\" needs the person's reason, in their own words: give it with --reason \"<their words>\".%s", label, nothing)
	}
	if has(a.Reason) && !choice.NeedsReason && key != "approve" && key != "amend-undo" && key != "send-back" {
		return refusal.Newf("takes-no-reason", "\"%s\" records no reason, so --reason would be lost: leave it out.%s", label, nothing)
	}
	needs := func(what string) bool { return slices.Contains(choice.Needs, what) }
	if needs("test_cmd") && !has(a.TestCmd) {
		return refusal.Newf("needs-test-command", "\"%s\" needs the command that runs the tests: give it with --test-cmd \"<command>\".%s", label, nothing)
	}
	if has(a.TestCmd) && !needs("test_cmd") {
		return refusal.Newf("takes-no-test-command", "\"%s\" takes no test command: leave --test-cmd out.%s", label, nothing)
	}
	if needs("answers") && a.AnswersFile == "" {
		return refusal.Newf("needs-answers", "\"%s\" needs the answers: give a JSON file with --answers-file, [{\"n\": 1, \"answer\": \"...\"}, ...], one "+
			"entry per question, each answered or marked leave open.%s", label, nothing)
	}
	if a.AnswersFile != "" && !needs("answers") {
		return refusal.Newf("takes-no-answers", "\"%s\" takes no answers: leave --answers-file out.%s", label, nothing)
	}
	if needs("checks") && len(a.Checks) == 0 {
		from := strings.Join(optionChecks, ", ")
		if from == "" {
			from = "the checks listed"
		}
		return refusal.Newf("needs-checks", "\"%s\" needs the checks it is for: name each with --check <ID>, from %s.%s", label, from, nothing)
	}
	if len(a.Checks) > 0 && !needs("checks") {
		return refusal.Newf("takes-no-checks", "\"%s\" takes no checks: leave --check out.%s", label, nothing)
	}
	if len(a.Checks) > 0 {
		var stray []string
		for _, id := range a.Checks {
			if !slices.Contains(optionChecks, id) {
				stray = append(stray, id)
			}
		}
		if len(stray) > 0 {
			return refusal.Newf("not-unproven", "%s %s not among the checks MACH could not prove: %s. A failed check is never let through.%s",
				strings.Join(stray, ", "), explain.Plural(len(stray), "is", "are"), orStr(strings.Join(optionChecks, ", "), "none"), nothing)
		}
	}
	if a.Guidance != nil && !slices.Contains(choice.Takes, "guidance") {
		return refusal.Newf("takes-no-guidance", "\"%s\" takes no guidance: leave --guidance out.%s", label, nothing)
	}
	if a.Guidance != nil && (strings.ContainsRune(*a.Guidance, 0) || len([]rune(*a.Guidance)) > guidanceLimit) {
		return refusal.Newf("guidance-too-long", "The guidance must be plain text of at most %d characters.%s", guidanceLimit, nothing)
	}
	if len(a.ADRs) > 0 {
		if len(optionADRs) == 0 {
			return refusal.Newf("takes-no-adr", "\"%s\" is not about an architecture decision: leave --adr out.%s", label, nothing)
		}
		var stray []string
		for _, id := range a.ADRs {
			if !slices.Contains(optionADRs, id) {
				stray = append(stray, id)
			}
		}
		if len(stray) > 0 {
			return refusal.Newf("not-this-adr", "%s %s not what \"%s\" is about now: it is about %s.%s", strings.Join(stray, ", "),
				explain.Plural(len(stray), "is", "are"), label, strings.Join(optionADRs, ", "), nothing)
		}
	}
	return nil
}

// station runs one station command for the decision; a refusal is passed on as the station's, saying nothing was
// recorded.
func (d *doer) station(name string, argv ...string) (*StationCall, loose.Obj, error) {
	value, err := d.n.Station(d.c, append([]string{name}, argv...)...)
	if err != nil {
		if r, ok := refusal.As(err); ok {
			return nil, nil, refusal.New(r.Code, fmt.Sprintf("The %s station refused, and nothing was recorded: %s", stationWord(name), r.Message)).Then(r.Next)
		}
		return nil, nil, err
	}
	raw := jsontext.Value("null")
	if value != nil {
		if data, err := store.Marshal(value); err == nil {
			raw = jsontext.Value(strings.TrimSpace(string(data)))
		}
	}
	return &StationCall{Name: stationWord(name), Command: argv[0], Answer: raw}, loose.Of(raw), nil
}

func stationWord(area string) string {
	if area == "intent" {
		return "intent"
	}
	return area
}

// updateTicket is the tracker's change after the station's own step. A failure is said, never a refusal.
func (d *doer) updateTicket(ticket string, argv ...string) *TicketUpdate {
	if d.n.Station == nil {
		return &TicketUpdate{Note: "The ticket could not be updated here.", Then: fmt.Sprintf("Update the ticket with: mach ticket update %s %s.", ticket, strings.Join(first(argv, 2), " "))}
	}
	if _, err := d.n.Station(d.c, append([]string{"ticket", "update", ticket}, argv...)...); err != nil {
		said := err.Error()
		if r, ok := refusal.As(err); ok {
			said = r.Message
		}
		return &TicketUpdate{Note: said, Then: fmt.Sprintf("Update the ticket with: mach ticket update %s %s.", ticket, strings.Join(first(argv, 2), " "))}
	}
	return &TicketUpdate{Updated: true}
}

// releaseHold removes the supervisor's hold on the ticket and its attempt count. The decision stands either way; a
// hold that could not be lifted is said, with how to lift it.
func (d *doer) releaseHold(ticket string, announce bool) (bool, string) {
	ledger := loose.Read(store.In(d.c.Project).Factory() + "/intake/ledger.json")
	sup := ledger.Obj("supervisor")
	if !sup.Obj("parked").Has(ticket) && !sup.Obj("attempts").Has(ticket) {
		return false, ""
	}
	if d.n.ReleaseHold == nil {
		return false, fmt.Sprintf("The Factory still holds %s from earlier. %s factory resume --retry %s lets it run again.", ticket, d.skill(), ticket)
	}
	removed, err := d.n.ReleaseHold(d.c, ticket, announce)
	if err != nil {
		return false, fmt.Sprintf("The Factory still holds %s from earlier (%s). %s factory resume --retry %s lets it run again.", ticket, err, d.skill(), ticket)
	}
	return removed, ""
}

// setSuiteTime writes audit.timeouts.test into the project's settings, keeping every other setting as it is.
func setSuiteTime(project string, seconds int) error {
	err := config.Edit(project, func(r *config.Raw) error {
		_, err := r.Set("audit.timeouts.test", seconds)
		return err
	})
	if err != nil {
		return refusal.New("config-unreadable", ".factory/config.json cannot be read as settings, so the time limit was not changed. Nothing was recorded.").
			Then("Fix .factory/config.json, then decide again.")
	}
	return nil
}

func gitxName(c *cli.Call) (string, error) {
	out, err := gitOut(c, "config", "user.name")
	return strings.Join(strings.Fields(out), " "), err
}
