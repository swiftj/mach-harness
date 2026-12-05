// Package pickup is picking work up again after an agent ends on something that is not about the work (MACH 0.36.0).
//
// A builder, verifier or reviewer agent can end because the API or the network could not be reached, because the API
// answered that it was rate-limited, overloaded or failing, or because the agent was cut off. Nothing in the ticket's
// work is wrong then, and its records still say where it was. So the same step is started again, without asking a person
// and without counting against the ticket's attempts or rounds: up to Tries times, after Waits (1, 5 and 15 minutes).
// After the last try the ticket stops and says plainly that it stopped, why, when, and that it waits for a person; "Carry
// on" lifts the stop.
//
// The belt and the conversation record each ending here (`mach interrupted`, the belt package's command) and wait with
// `mach interrupted --wait`; the supervisor recognises endings in its executions' output with Classify and keeps its own
// count in the intake ledger. This package writes one
// file per ticket, .factory/local/interrupted/<ticket>.json, and is its only writer. Each try is recorded as it
// happened; nothing is recorded that did not happen. 0.38.1: skills/run/scripts/pickup.py.
package pickup

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

const (
	// Tries is how many times the same step is started again.
	Tries = 3
	// WaitAtMost is the longest one `--wait` call waits, inside a shell command's usual limit.
	WaitAtMost = 110 * time.Second
)

// Waits are the waits before the first, second and third start again.
var Waits = []time.Duration{60 * time.Second, 300 * time.Second, 900 * time.Second}

// By is who saw an agent end.
var By = []string{"conversation", "belt", "factory"}

// Codes are what each ending was, in a fixed order, as the end of "the <step> step ended because ...".
var Codes = []string{"network", "rate-limit", "overloaded", "server-error", "cut-off", "no-answer"}

var codeWords = map[string]string{
	"network":      "the API or the network could not be reached",
	"rate-limit":   "the API answered that too many requests were being made (a rate limit)",
	"overloaded":   "the API answered that it was overloaded",
	"server-error": "the API answered with a server error",
	"cut-off":      "its agent was cut off before it finished",
	"no-answer":    "its agent ended without an answer, which is how an agent that could not reach the API ends in the belt",
}

// Because is the sentence for a code; an unknown code is said as no-answer.
func Because(code string) string {
	if w, ok := codeWords[code]; ok {
		return w
	}
	return codeWords["no-answer"]
}

var (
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
	// Credits, billing and quota are about the account, not a passing failure: never counted here (models steps a model
	// down for those).
	account = regexp.MustCompile(`(?i)credit balance|out of credits|insufficient (credits|balance|funds)|usage limit|quota|billing`)
	stepRE  = regexp.MustCompile(`^[a-z][a-z-]{1,30}$`)
)

// Classify is the code for an error's words when they say the ending was not about the work; "" otherwise.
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

// Record is .factory/local/interrupted/<ticket>.json.
type Record struct {
	Ticket    string     `json:"ticket"`
	CarriedOn []Carried  `json:"carried_on"`
	Step      string     `json:"step,omitzero"`
	Where     string     `json:"where,omitzero"`
	Tries     []Try      `json:"tries,omitzero"`
	RetryAt   *string    `json:"retry_at,omitzero"`
	Stopped   *Stop      `json:"stopped,omitzero"`
	Rest      store.Rest `json:"-"`
}

// Try is one ending recorded.
type Try struct {
	At   string     `json:"at"`
	Why  string     `json:"why"`
	By   string     `json:"by"`
	Rest store.Rest `json:"-"`
}

// Stop is the stop after the last try.
type Stop struct {
	At   string     `json:"at"`
	Why  string     `json:"why"`
	Step string     `json:"step"`
	Rest store.Rest `json:"-"`
}

// Carried is a person's word to carry on, and the stop it lifted.
type Carried struct {
	By    string     `json:"by"`
	At    string     `json:"at"`
	After *Stop      `json:"after"`
	Rest  store.Rest `json:"-"`
}

// stamp is this record's time form, "2026-12-04T09:15:02Z" (0.38.1 pickup.stamp).
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// Path is a ticket's record.
func Path(project, ticket string) string {
	return store.In(project).Local("interrupted", ticket+".json")
}

func load(project, ticket string) Record {
	var r Record
	if _, err := store.ReadOr(Path(project, ticket), &r); err != nil {
		return Record{}
	}
	return r
}

// where is where the ticket's records say it is: its stage, how many build tasks are done, and its revision. A try counts
// against the same place only; once the work moves on (a task done, a new stage), the count starts again.
func where(project, ticket string) string {
	stage := "none"
	var cell struct {
		Stage string `json:"stage"`
	}
	dir := store.In(project).Ticket(ticket)
	if store.Read(filepath.Join(dir, "cell.json"), &cell) == nil && cell.Stage != "" {
		stage = cell.Stage
	}
	var build struct {
		Loop  any `json:"loop"`
		Tasks []struct {
			Status any `json:"status"`
		} `json:"tasks"`
	}
	_ = store.Read(filepath.Join(dir, "build.json"), &build)
	done := 0
	for _, t := range build.Tasks {
		if t.Status == "done" {
			done++
		}
	}
	loop := 0
	if f, ok := build.Loop.(float64); ok && f == float64(int(f)) {
		loop = int(f)
	}
	return fmt.Sprintf("%s|%d|%d", stage, done, loop)
}

func waitWords(d time.Duration) string {
	minutes := max(int(d.Minutes()+0.5), 1)
	if minutes == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", minutes)
}

// SaidStopped is the sentence for a ticket stopped after its last try.
func SaidStopped(ticket, step, why, at, runSkill string, now time.Time) string {
	return fmt.Sprintf("%s stopped at %s: the %s step ended because %s. That is not about the work, and MACH had already started the same "+
		"step again %d times, after 1, 5 and 15 minutes. Nothing done so far is lost. It waits for a person: %s decide %s, where Carry on "+
		"starts the same step again.", ticket, work.Clock(at, now), step, Because(why), Tries, runSkill, ticket)
}

// Answer is what recording an ending says happens now.
type Answer struct {
	TicketID    string  `json:"ticket_id"`
	Retry       bool    `json:"retry"`
	Stopped     bool    `json:"stopped"`
	Try         int     `json:"try"`
	Of          int     `json:"of"`
	WaitSeconds int     `json:"wait_seconds,omitzero"`
	RetryAt     *string `json:"retry_at,omitzero"`
	Why         string  `json:"why"`
	Said        string  `json:"said"`
}

func (a *Answer) Words() string { return a.Said }

// RecordEnding records one ending that was not about the work, and says what happens now: start again after a wait, or
// stop for a person. Refused (interrupted-invalid) for a step, code or witness it does not know.
func RecordEnding(project, ticket, step, why, by, runSkill string, now time.Time) (*Answer, error) {
	if err := work.CheckID(ticket); err != nil {
		return nil, err
	}
	if !stepRE.MatchString(step) {
		return nil, refusal.Newf("interrupted-invalid", "'%s' is not a step name such as build or verify.", step)
	}
	if _, ok := codeWords[why]; !ok {
		return nil, refusal.Newf("interrupted-invalid", "--why is one of %s.", strings.Join(Codes, ", "))
	}
	if !contains(By, by) {
		return nil, refusal.Newf("interrupted-invalid", "--by is one of %s.", strings.Join(By, ", "))
	}
	here := where(project, ticket)
	var answer *Answer
	var r Record
	err := store.Update(Path(project, ticket), &r, func(r *Record) error {
		if r.Where != here || r.Step != step {
			*r = Record{Ticket: ticket, CarriedOn: r.CarriedOn} // the work moved on: the count starts again
		}
		r.Ticket, r.Step, r.Where = ticket, step, here
		r.Tries = append(r.Tries, Try{At: stamp(now), Why: why, By: by})
		count := len(r.Tries)
		if count <= Tries {
			wait := Waits[count-1]
			at := stamp(now.Add(wait))
			r.RetryAt, r.Stopped = &at, nil
			answer = &Answer{TicketID: ticket, Retry: true, Try: count, Of: Tries, WaitSeconds: int(wait.Seconds()), RetryAt: &at, Why: why,
				Said: fmt.Sprintf("The %s step of %s ended at %s because %s. That is not about the work, so MACH starts the same step again in %s "+
					"(start %d of %d); nothing done so far is lost, and no attempt or round is used.", step, ticket, work.Clock(stamp(now), now),
					Because(why), waitWords(wait), count, Tries)}
			return nil
		}
		r.RetryAt, r.Stopped = nil, &Stop{At: stamp(now), Why: why, Step: step}
		answer = &Answer{TicketID: ticket, Stopped: true, Try: count, Of: Tries, Why: why, Said: SaidStopped(ticket, step, why, r.Stopped.At, runSkill, now)}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("recording that %s's agent ended: %w", ticket, err)
	}
	return answer, nil
}

// Waited is the answer of a wait.
type Waited struct {
	TicketID    string `json:"ticket_id"`
	Ready       bool   `json:"ready"`
	SecondsLeft int    `json:"seconds_left"`
}

func (w *Waited) Words() string {
	if w.Ready {
		return "The time to start the step again has come."
	}
	return fmt.Sprintf("%d seconds are left before the step starts again; wait again.", w.SecondsLeft)
}

// Wait waits until the recorded time to start again, at most most in one call and no longer than ctx allows. Ready once
// the time has come. sleep is how it waits; nil waits in real time (a test passes one that moves its clock).
func Wait(ctx context.Context, project, ticket string, most time.Duration, now func() time.Time, sleep func(context.Context, time.Duration)) *Waited {
	r := load(project, ticket)
	if r.RetryAt == nil {
		return &Waited{TicketID: ticket, Ready: true}
	}
	due, ok := store.Time(*r.RetryAt)
	if !ok {
		return &Waited{TicketID: ticket, Ready: true}
	}
	left := due.Sub(now())
	if left > 0 {
		if sleep == nil {
			sleep = sleepFor
		}
		sleep(ctx, min(left, most))
		left = due.Sub(now())
	}
	secs := 0
	if left > 0 {
		secs = int((left + time.Second - 1) / time.Second)
	}
	return &Waited{TicketID: ticket, Ready: left <= 0, SecondsLeft: secs}
}

func sleepFor(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// Stopped is the stop after the last try while the ticket is still where it stopped, and how many tries there were; nil
// otherwise.
func Stopped(project, ticket string) (*Stop, int) {
	r := load(project, ticket)
	if r.Stopped == nil || r.Where != where(project, ticket) {
		return nil, 0
	}
	return r.Stopped, len(r.Tries)
}

// CarryOn is a person's word to carry on: the stop is lifted and the count starts again. True when there was a stop or a
// count to clear.
func CarryOn(project, ticket, by string, now time.Time) (bool, error) {
	cleared := false
	var r Record
	err := store.Update(Path(project, ticket), &r, func(r *Record) error {
		if len(r.Tries) == 0 && r.Stopped == nil {
			return errNothing
		}
		carried := r.CarriedOn
		if len(carried) > 9 {
			carried = carried[len(carried)-9:]
		}
		name := strings.Join(strings.Fields(by), " ")
		if name == "" {
			name = "a person"
		}
		if len([]rune(name)) > 80 {
			name = string([]rune(name)[:80])
		}
		carried = append(carried, Carried{By: name, At: stamp(now), After: r.Stopped})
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

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
