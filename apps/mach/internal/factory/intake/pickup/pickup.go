// Package pickup is picking work up again after an agent ends on something that is not about the work (MACH 0.36.0):
// the API or the network could not be reached, the API was rate-limited, overloaded or failing, or the agent was cut
// off. Nothing in the ticket is wrong then, so the same step is started again, without asking a person and without
// counting against the ticket's attempts or rounds: up to Tries times, after 1, 5 and 15 minutes. After the last try the
// ticket stops for a person; "Carry on" lifts the stop.
//
// This package is the one writer of .factory/local/interrupted/<ticket>.json. Each try is recorded as it happened.
//
// 0.38.1: skills/run/scripts/pickup.py and run.py cmd_interrupted.
package pickup

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"mach/internal/store"
)

// Tries is how many times the same step is started again before the ticket stops for a person.
const Tries = 3

// Waits are the seconds before the first, second and third start again.
var Waits = [Tries]int{60, 300, 900}

// WaitAtMost is the longest one --wait call waits, inside a shell command's usual limit.
const WaitAtMost = 110 * time.Second

var (
	ticketRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$`)
	stepRE   = regexp.MustCompile(`^[a-z][a-z-]{1,30}$`)
	// By is who saw the ending.
	By = []string{"conversation", "belt", "factory"}
	// Codes are each ending, as the end of "the <step> step ended because ...", in the order they are listed.
	Codes = []string{"network", "rate-limit", "overloaded", "server-error", "cut-off", "no-answer"}
	why   = map[string]string{
		"network":      "the API or the network could not be reached",
		"rate-limit":   "the API answered that too many requests were being made (a rate limit)",
		"overloaded":   "the API answered that it was overloaded",
		"server-error": "the API answered with a server error",
		"cut-off":      "its agent was cut off before it finished",
		"no-answer":    "its agent ended without an answer, which is how an agent that could not reach the API ends in the belt",
	}
	patterns = []struct {
		code string
		re   *regexp.Regexp
	}{
		{"network", regexp.MustCompile(`(?i)ENOTFOUND|EAI_AGAIN|ECONNREFUSED|ECONNRESET|ETIMEDOUT|EHOSTUNREACH|ENETUNREACH|EPIPE|getaddrinfo|socket hang up` +
			`|fetch failed|connection error|network error|unable to connect|could not connect|request timed out|connect timeout`)},
		{"overloaded", regexp.MustCompile(`(?i)\b529\b|overloaded`)},
		{"rate-limit", regexp.MustCompile(`(?i)\b429\b|rate[_ ]limit|too many requests`)},
		{"server-error", regexp.MustCompile(`(?i)API Error: 5\d\d|\bapi_error\b|internal server error|service unavailable|bad gateway|gateway timeout`)},
	}
	account = regexp.MustCompile(`(?i)credit balance|out of credits|insufficient (credits|balance|funds)|usage limit|quota|billing`)
)

// Classify is the code for an error's words when they say the ending was not about the work; "" otherwise. Credits,
// billing and quota are about the account, never counted here.
func Classify(text string) string {
	if strings.TrimSpace(text) == "" || account.MatchString(text) {
		return ""
	}
	for _, p := range patterns {
		if p.re.MatchString(text) {
			return p.code
		}
	}
	return ""
}

// Try is one ending recorded.
type Try struct {
	At  string `json:"at"`
	Why string `json:"why"`
	By  string `json:"by"`
}

// Stop is the stop after the last try.
type Stop struct {
	At   string `json:"at"`
	Why  string `json:"why"`
	Step string `json:"step"`
}

// CarriedOn is a person's word to carry on.
type CarriedOn struct {
	By    string     `json:"by"`
	At    string     `json:"at"`
	After *Stop      `json:"after"`
	Rest  store.Rest `json:"-"`
}

// Record is .factory/local/interrupted/<ticket>.json.
type Record struct {
	Ticket    string      `json:"ticket"`
	CarriedOn []CarriedOn `json:"carried_on"`
	Step      string      `json:"step,omitzero"`
	Where     string      `json:"where,omitzero"`
	Tries     []Try       `json:"tries,omitzero"`
	RetryAt   *string     `json:"retry_at,omitzero"`
	Stopped   *Stop       `json:"stopped,omitzero"`
	Rest      store.Rest  `json:"-"`
}

// Path is where a ticket's record is.
func Path(project, ticket string) string {
	return store.In(project).Local("interrupted", ticket+".json")
}

func load(project, ticket string) Record {
	var r Record
	if store.Read(Path(project, ticket), &r) != nil {
		return Record{}
	}
	return r
}

func zstamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// Clock is a recorded time as a person reads it: 14:02 UTC today, else with its date.
func Clock(value string, now time.Time) string {
	at, ok := store.Time(value)
	if !ok {
		return "an unrecorded time"
	}
	if at.Format(time.DateOnly) == now.UTC().Format(time.DateOnly) {
		return at.Format("15:04 UTC")
	}
	return at.Format("2006-01-02 15:04 UTC")
}

func waitWords(seconds int) string {
	minutes := max(int(math.Round(float64(seconds)/60)), 1)
	if minutes == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", minutes)
}

type cellStage struct {
	Stage string     `json:"stage"`
	Rest  store.Rest `json:"-"`
}

type buildTasks struct {
	Tasks []struct {
		Status string     `json:"status"`
		Rest   store.Rest `json:"-"`
	} `json:"tasks"`
	Loop *int       `json:"loop"`
	Rest store.Rest `json:"-"`
}

// Where is where a ticket's records say it is: its stage, how many build tasks are done, and its loop. A try counts
// against the same place only; once the work moves on, the count starts again.
func Where(project, ticket string) string {
	var c cellStage
	_, _ = store.ReadOr(store.In(project).Ticket(ticket, "cell.json"), &c)
	var b buildTasks
	_, _ = store.ReadOr(store.In(project).Ticket(ticket, "build.json"), &b)
	done := 0
	for _, t := range b.Tasks {
		if t.Status == "done" {
			done++
		}
	}
	loop := 0
	if b.Loop != nil {
		loop = *b.Loop
	}
	stage := c.Stage
	if stage == "" {
		stage = "none"
	}
	return fmt.Sprintf("%s|%d|%d", stage, done, loop)
}

// SaidStopped is the sentence for a ticket stopped after its last start again.
func SaidStopped(ticket, step, code, at, runSkill string, now time.Time) string {
	because, ok := why[code]
	if !ok {
		because = why["no-answer"]
	}
	return fmt.Sprintf("%s stopped at %s: the %s step ended because %s. That is not about the work, and MACH had already started the same step again %d times, "+
		"after 1, 5 and 15 minutes. Nothing done so far is lost. It waits for a person: %s decide %s, where Carry on starts the same step again.",
		ticket, Clock(at, now), step, because, Tries, runSkill, ticket)
}

// Answer is what record says happens now.
type Answer struct {
	TicketID    string `json:"ticket_id"`
	Retry       bool   `json:"retry"`
	Stopped     bool   `json:"stopped"`
	Try         int    `json:"try"`
	Of          int    `json:"of"`
	WaitSeconds int    `json:"wait_seconds,omitzero"`
	RetryAt     string `json:"retry_at,omitzero"`
	Why         string `json:"why"`
	Said        string `json:"said"`
}

// Words is the answer's sentence.
func (a *Answer) Words() string { return a.Said }

// BadInput is a value that cannot be recorded.
type BadInput struct{ Message string }

func (e *BadInput) Error() string { return e.Message }

// Record records one ending that was not about the work, and says what happens now.
func RecordEnding(project, ticket, step, code, by, runSkill string, now time.Time) (*Answer, error) {
	switch {
	case !ticketRE.MatchString(ticket):
		return nil, &BadInput{fmt.Sprintf("'%s' is not a usable ticket ID.", ticket)}
	case !stepRE.MatchString(step):
		return nil, &BadInput{fmt.Sprintf("'%s' is not a step name such as build or verify.", step)}
	case why[code] == "":
		return nil, &BadInput{"--why is one of " + strings.Join(Codes, ", ") + "."}
	case !slices.Contains(By, by):
		return nil, &BadInput{"--by is one of " + strings.Join(By, ", ") + "."}
	}
	var out *Answer
	err := store.Update(Path(project, ticket), &Record{}, func(r *Record) error {
		here := Where(project, ticket)
		if r.Where != here || r.Step != step {
			*r = Record{Ticket: ticket, CarriedOn: r.CarriedOn}
		}
		if r.CarriedOn == nil {
			r.CarriedOn = []CarriedOn{}
		}
		r.Tries = append(r.Tries, Try{At: zstamp(now), Why: code, By: by})
		r.Ticket, r.Step, r.Where = ticket, step, here
		count := len(r.Tries)
		if count <= Tries {
			wait := Waits[count-1]
			at := zstamp(now.Add(time.Duration(wait) * time.Second))
			r.RetryAt, r.Stopped = &at, nil
			out = &Answer{TicketID: ticket, Retry: true, Try: count, Of: Tries, WaitSeconds: wait, RetryAt: at, Why: code,
				Said: fmt.Sprintf("The %s step of %s ended at %s because %s. That is not about the work, so MACH starts the same step again in %s "+
					"(start %d of %d); nothing done so far is lost, and no attempt or round is used.", step, ticket, Clock(zstamp(now), now), why[code],
					waitWords(wait), count, Tries)}
			return nil
		}
		r.RetryAt = nil
		r.Stopped = &Stop{At: zstamp(now), Why: code, Step: step}
		out = &Answer{TicketID: ticket, Stopped: true, Try: count, Of: Tries, Why: code, Said: SaidStopped(ticket, step, code, r.Stopped.At, runSkill, now)}
		return nil
	})
	return out, err
}

// Waited is what one wait call says.
type Waited struct {
	TicketID    string `json:"ticket_id"`
	Ready       bool   `json:"ready"`
	SecondsLeft int    `json:"seconds_left"`
}

// Wait waits until the recorded time to start again, at most most in one call (and no longer than ctx allows). sleep
// is how it waits; nil for real time.
func Wait(ctx context.Context, project, ticket string, most time.Duration, now func() time.Time, sleep func(context.Context, time.Duration)) Waited {
	r := load(project, ticket)
	if r.RetryAt == nil {
		return Waited{TicketID: ticket, Ready: true}
	}
	due, ok := store.Time(*r.RetryAt)
	if !ok {
		return Waited{TicketID: ticket, Ready: true}
	}
	left := due.Sub(now())
	if left > 0 {
		if sleep == nil {
			sleep = func(ctx context.Context, d time.Duration) {
				select {
				case <-ctx.Done():
				case <-time.After(d):
				}
			}
		}
		sleep(ctx, min(left, most))
		left = due.Sub(now())
	}
	return Waited{TicketID: ticket, Ready: left <= 0, SecondsLeft: max(int(math.Ceil(left.Seconds())), 0)}
}

// StoppedNow is the stop after the last try, while the ticket is still where it stopped; nil otherwise.
func StoppedNow(project, ticket string) (*Stop, int) {
	r := load(project, ticket)
	if r.Stopped == nil || r.Where != Where(project, ticket) {
		return nil, 0
	}
	return r.Stopped, len(r.Tries)
}

// CarryOn lifts the stop and starts the count again on a person's word. True when there was a stop or a count to clear.
func CarryOn(project, ticket, by string, now time.Time) (bool, error) {
	cleared := false
	err := store.Update(Path(project, ticket), &Record{}, func(r *Record) error {
		if len(r.Tries) == 0 && r.Stopped == nil {
			return errNothing
		}
		carried := r.CarriedOn
		if len(carried) > 9 {
			carried = carried[len(carried)-9:]
		}
		who := strings.Join(strings.Fields(by), " ")
		if who == "" {
			who = "a person"
		}
		if r := []rune(who); len(r) > 80 {
			who = string(r[:80])
		}
		carried = append(carried, CarriedOn{By: who, At: zstamp(now), After: r.Stopped})
		*r = Record{Ticket: ticket, CarriedOn: carried}
		cleared = true
		return nil
	})
	if err == errNothing {
		return false, nil
	}
	return cleared, err
}

var errNothing = fmt.Errorf("nothing to carry on")
