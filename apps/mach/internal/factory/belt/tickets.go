package belt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// What the belt reads of the records other parts of the Factory write: the intake ledger (its slices and the
// supervisor's executions), the local tickets, the inbox and the run log. Read only, and leniently: an entry of another
// shape counts for nothing, as 0.38.1 read them.

var (
	executionIDRE = regexp.MustCompile(`^x[0-9a-f]{12}$`)
	numberedIDRE  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*-0*(\d+)$`)
	frontRE       = regexp.MustCompile(`(?s)^---\n(.*?)\n---`)
	listItemRE    = regexp.MustCompile(`"([^"]*)"|([^\s,\[\]"]+)`)
)

// nativeNumbers are the trackers whose own ticket ID is the issue number itself.
var nativeNumbers = []string{"github", "gitea"}

// ledger is the part of .factory/intake/ledger.json the belt reads.
type ledger struct {
	SchemaVersion int
	Slices        map[string]ledgerSlice
	Executions    map[string]execution
}

type ledgerSlice struct {
	TicketID      string
	PendingTicket bool
	Integrated    bool
	DispatchedAt  bool
}

type execution struct {
	TicketID   string
	State      string
	RunnerID   string
	Cost       *float64
	WrapperPid *int
}

// truthy is a JSON value as Python's truth reads it.
func truthy(v jsontext.Value) bool {
	switch s := strings.TrimSpace(string(v)); s {
	case "", "null", "false", "0", `""`, "[]", "{}":
		return false
	}
	return true
}

// text is a JSON string or number as words; "" for anything else.
func text(v jsontext.Value) string {
	var s string
	if store.Unmarshal(v, &s) == nil {
		return s
	}
	var f float64
	if store.Unmarshal(v, &f) == nil {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return ""
}

func (r *run) intake() *ledger {
	if r.ledger != nil {
		return r.ledger
	}
	l := &ledger{Slices: map[string]ledgerSlice{}, Executions: map[string]execution{}}
	r.ledger = l
	var raw struct {
		SchemaVersion jsontext.Value            `json:"schema_version"`
		Slices        map[string]jsontext.Value `json:"slices"`
		Supervisor    struct {
			Executions map[string]jsontext.Value `json:"executions"`
		} `json:"supervisor"`
	}
	if store.Read(filepath.Join(store.In(r.project).Factory(), "intake", "ledger.json"), &raw) != nil {
		return l
	}
	l.SchemaVersion, _ = strconv.Atoi(text(raw.SchemaVersion))
	for id, v := range raw.Slices {
		var e struct {
			TicketID      jsontext.Value `json:"ticket_id"`
			PendingTicket jsontext.Value `json:"pending_ticket"`
			Integrated    jsontext.Value `json:"integrated"`
			DispatchedAt  jsontext.Value `json:"dispatched_at"`
		}
		if store.Unmarshal(v, &e) == nil {
			l.Slices[id] = ledgerSlice{TicketID: text(e.TicketID), PendingTicket: truthy(e.PendingTicket), Integrated: truthy(e.Integrated),
				DispatchedAt: truthy(e.DispatchedAt)}
		}
	}
	for id, v := range raw.Supervisor.Executions {
		var e struct {
			TicketID jsontext.Value `json:"ticket_id"`
			State    jsontext.Value `json:"state"`
			RunnerID jsontext.Value `json:"runner_id"`
			Cost     jsontext.Value `json:"cost_usd"`
			Pid      jsontext.Value `json:"wrapper_pid"`
		}
		if store.Unmarshal(v, &e) != nil {
			continue
		}
		x := execution{TicketID: text(e.TicketID), State: text(e.State), RunnerID: text(e.RunnerID)}
		var cost float64
		// Only a JSON number is a cost: null (decoded as 0) and true are an execution with no cost recorded.
		if e.Cost.Kind() == '0' && store.Unmarshal(e.Cost, &cost) == nil && cost >= 0 {
			x.Cost = &cost
		}
		var pid int
		if store.Unmarshal(e.Pid, &pid) == nil {
			x.WrapperPid = &pid
		}
		l.Executions[id] = x
	}
	return l
}

// handedOver is the slice the intake ledger took in from Product Studio for this ticket, while it has no ticket folder
// and is not dispatched; "" otherwise.
func (r *run) handedOver(id string) string {
	l := r.intake()
	if l.SchemaVersion != 2 {
		return ""
	}
	for _, sliceID := range sortedKeys(l.Slices) {
		e := l.Slices[sliceID]
		if e.TicketID == id && !e.PendingTicket && !e.Integrated && !e.DispatchedAt {
			return sliceID
		}
	}
	return ""
}

// ExecutionHolder is the holder token of a supervised execution: one per execution, worked out from its ID, so the
// supervisor's next execution of the same ticket can tell its predecessor's claims and lanes from anyone else's. A holder
// is a coordination token, not a secret.
func ExecutionHolder(executionID string) string {
	sum := sha256.Sum256([]byte("mach execution holder " + executionID))
	return hex.EncodeToString(sum[:])[:32]
}

// executionHolders is every supervised execution's holder on this machine: holder -> execution ID. A holder in here is
// never a person's.
func (r *run) executionHolders() map[string]string {
	found := map[string]string{}
	for id := range r.intake().Executions {
		if executionIDRE.MatchString(id) {
			found[ExecutionHolder(id)] = id
		}
	}
	return found
}

// scope is the one ticket a supervised execution was started for; "" when a person drives. An execution the ledger
// does not record may work on nothing: refused.
func (r *run) scope() (string, error) {
	value := r.c.Env(work.ExecutionEnv)
	if value == "" {
		return "", nil
	}
	if executionIDRE.MatchString(value) {
		if x, ok := r.intake().Executions[value]; ok && work.CheckID(x.TicketID) == nil {
			return x.TicketID, nil
		}
	}
	return "", refusal.Newf("unknown-execution", "This runs inside Factory execution '%s', which the intake ledger does not record, so it may work on no ticket.", value).
		Then("A person runs the ticket from Claude Code instead: /mach <ticket>.")
}

// outOfScope is the stop for a ticket outside the supervised execution's own, or nil.
func (r *run) outOfScope(id string) (*Step, error) {
	scope, err := r.scope()
	if err != nil || scope == "" || scope == id {
		return nil, err
	}
	s := stop(id, nil, "person", fmt.Sprintf("This Factory execution was started for %s only. %s needs its own dispatch; nothing was done to it.", scope, id))
	return s, nil
}

// endedHolders are, inside a supervised execution, the holders of the same supervisor's earlier executions of this ticket
// that the ledger records as ended: their claims and lanes are this execution's to carry on at once. Empty anywhere
// else, so a person's driver and a live execution are never taken over without a person's word.
func (r *run) endedHolders(id string) []string {
	value := r.c.Env(work.ExecutionEnv)
	if !executionIDRE.MatchString(value) {
		return nil
	}
	l := r.intake()
	me, ok := l.Executions[value]
	if !ok || me.TicketID != id {
		return nil
	}
	var found []string
	for _, other := range sortedKeys(l.Executions) {
		x := l.Executions[other]
		if other != value && executionIDRE.MatchString(other) && x.TicketID == id && x.RunnerID == me.RunnerID &&
			slices.Contains([]string{"finished", "unknown", "released"}, x.State) {
			found = append(found, ExecutionHolder(other))
		}
	}
	return found
}

// newHolder is a new holder for a driver; inside a supervised execution the ledger records, that execution's own, the
// same every time it is asked.
func (r *run) newHolder() string {
	value := r.c.Env(work.ExecutionEnv)
	if executionIDRE.MatchString(value) {
		if _, ok := r.intake().Executions[value]; ok {
			return ExecutionHolder(value)
		}
	}
	return work.NewHolder()
}

// personDriving reports whether a person's conversation (or a belt workflow a person started) is asking: no supervised
// execution, and the holder is no execution's.
func (r *run) personDriving(holder string) bool {
	if r.supervised() {
		return false
	}
	_, factory := r.executionHolders()[holder]
	return holder == "" || !factory
}

// localFront is the front matter of a local ticket file, .factory/tickets/<id>.md.
func localFront(project, id string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(store.In(project).Factory(), "tickets", id+".md"))
	if err != nil {
		return "", false
	}
	m := frontRE.FindStringSubmatch(string(data))
	if m == nil {
		return "", false
	}
	return m[1], true
}

// frontValue is one "key: value" line of front matter.
func frontValue(front, key string) (string, bool) {
	for _, line := range strings.Split(front, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && k == key {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func listItems(line string) []string {
	var out []string
	for _, m := range listItemRE.FindAllStringSubmatch(line, -1) {
		if m[1] != "" {
			out = append(out, m[1])
		} else {
			out = append(out, m[2])
		}
	}
	return out
}

// finished is why a ticket with no ticket folder needs nothing more: it was cleaned up, or its local ticket is closed.
// "" otherwise.
func (r *run) finished(id string) string {
	type runLine struct {
		TicketID string         `json:"ticket_id"`
		Outcome  string         `json:"outcome"`
		ClosedAt string         `json:"closed_at"`
		Archive  jsontext.Value `json:"archive"`
	}
	lines, _, _ := store.Events[runLine](store.In(r.project).Archive("runs.jsonl"))
	for i := len(lines) - 1; i >= 0; i-- {
		l := lines[i]
		if l.TicketID != id {
			continue
		}
		if l.Outcome == "abandoned" {
			at := l.ClosedAt
			if at == "" {
				at = "an earlier time"
			}
			return "This ticket was abandoned at " + at + ": its work was deleted from this machine."
		}
		outcome := l.Outcome
		if outcome == "" {
			outcome = "closed"
		}
		var archive string
		// Only a string names an archive: a null (no archive kept) reads as "" without an error.
		if l.Archive.Kind() == '"' && store.Unmarshal(l.Archive, &archive) == nil {
			return fmt.Sprintf("This ticket is finished: it was %s and cleaned up (%s).", outcome, archive)
		}
		return fmt.Sprintf("This ticket is finished: it was %s and cleaned up (no archive kept, cleanup.archive).", outcome)
	}
	if front, ok := localFront(r.project, id); ok {
		if state, found := frontValue(front, "state"); found && state == "closed" {
			return "This ticket is closed."
		}
	}
	return ""
}

// knownTickets is every ticket ID this project knows here: ticket folders, local tickets, inbox records and the intake
// ledger's tickets.
func (r *run) knownTickets() []string {
	seen := map[string]bool{}
	for _, e := range r.intake().Slices {
		if e.TicketID != "" {
			seen[e.TicketID] = true
		}
	}
	factory := store.In(r.project).Factory()
	if entries, err := os.ReadDir(filepath.Join(factory, "worktrees")); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				seen[e.Name()] = true
			}
		}
	}
	for folder, ext := range map[string]string{"tickets": ".md", "inbox": ".json"} {
		matches, _ := filepath.Glob(filepath.Join(factory, folder, "*"+ext))
		for _, m := range matches {
			seen[strings.TrimSuffix(filepath.Base(m), ext)] = true
		}
	}
	var out []string
	for id := range seen {
		if work.CheckID(id) == nil {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// ResolveTicket is a bare number a person typed, resolved to the one known ticket with that number; anything else is
// returned as it is. typed is what was typed when a number was resolved to another ID, else "". A full ID, or a number
// that is itself a known ID, is never read another way. No match, or more than one, is refused: nothing is guessed.
func ResolveTicket(given string, known []string, nativeNumbers bool) (id, typed string, err error) {
	if _, convErr := strconv.Atoi(given); convErr != nil || strings.TrimLeft(given, "0123456789") != "" || given == "" {
		return given, "", nil
	}
	if slices.Contains(known, given) {
		return given, "", nil
	}
	number, _ := strconv.Atoi(given)
	matches := map[string]bool{}
	for _, name := range known {
		if m := numberedIDRE.FindStringSubmatch(name); m != nil {
			if n, _ := strconv.Atoi(m[1]); n == number {
				matches[name] = true
			}
		}
	}
	if nativeNumbers {
		matches[strconv.Itoa(number)] = true
	}
	switch len(matches) {
	case 0:
		return "", "", refusal.Newf("ticket-unknown", "No known ticket has the number %s: no open ticket, local ticket or inbox record matches it.", given).
			Then("Use the ticket's full ID.")
	case 1:
		for found := range matches {
			if found != given {
				return found, given, nil
			}
			return found, "", nil
		}
	}
	names := sortedKeys(matches)
	return "", "", refusal.Newf("ticket-ambiguous", "%s could be more than one ticket: %s. Nothing was done.", given, strings.Join(names, ", ")).
		Then("Use the full ID.")
}

// resolve is ResolveTicket with this project's tickets and tracker, and the ID checked.
func (r *run) resolve(given string) (id, typed string, err error) {
	provider := r.c.Env("ISSUE_PROVIDER")
	if provider == "" {
		provider = r.cfg.Tickets.Provider
	}
	id, typed, err = ResolveTicket(given, r.knownTickets(), slices.Contains(nativeNumbers, provider))
	if err != nil {
		return "", "", err
	}
	if err := work.CheckID(id); err != nil {
		return "", "", err
	}
	return id, typed, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
