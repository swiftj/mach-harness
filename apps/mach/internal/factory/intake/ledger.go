package intake

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
)

// LedgerVersion is the ledger's schema: slices from issues and ready folders, keyed by source and revision.
const LedgerVersion = 2

// EventVersion is the event log's schema: epic_id and issue where a slice belongs.
const EventVersion = 3

// EventTypes is every event the intake log holds, the supervisor's own included. The Factory Floor reads them.
var EventTypes = []string{
	"intake.validated", "intake.refused", "slice.materialized", "slice.integrated", "dependency.resolved", "dependency.blocked",
	"work.scheduled", "revision.superseded", "human.required",
	"factory.activated", "factory.disabled", "factory.paused", "factory.resumed", "revision.discovered", "scheduling.decided",
	"work.claimed", "execution.started", "station.observed", "recovery.started", "execution.completed", "execution.failed",
}

const (
	lockStale    = 15 * time.Minute
	ignoreLine   = ".factory/intake/"
	statusTries  = 20 // a status write GitHub could not be reached for is given up after this many tries
	epicViewKind = "epic-view"
	withdrawKind = "claim-withdraw"
	// RiskFloor: product-sourced work is never reviewed below this tier.
	RiskFloor = "Medium"
	// Engineer is the only caller that may dispatch without an authorization.
	Engineer = "engineer"
)

var giveUpKinds = []string{"auth", "refused", "not_found", "moved", "no_github", "no_gh"}

// zstamp is a time as the intake ledger and its log hold it: UTC, to the second, with a "Z".
func zstamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// Dep is one slice a slice depends on: by issue (a GitHub slice) or by slice ID (a ready folder).
type Dep struct {
	Issue   *int       `json:"issue,omitzero"`
	SliceID *string    `json:"slice_id,omitzero"`
	Rest    store.Rest `json:"-"`
}

// EpicRef is a slice's epic as the ledger holds it.
type EpicRef struct {
	EpicID *string    `json:"epic_id"`
	Issue  *int       `json:"issue"`
	Title  *string    `json:"title"`
	Rest   store.Rest `json:"-"`
}

// Claim is this Factory's claim on a slice's issue (M20).
type Claim struct {
	Revision  int        `json:"revision"`
	CommentID *int64     `json:"comment_id"`
	Login     *string    `json:"login"`
	At        *string    `json:"at"`
	ClaimedAt string     `json:"claimed_at"`
	Notes     []string   `json:"notes"`
	Withdrawn *string    `json:"withdrawn,omitzero"`
	Alive     *Alive     `json:"alive,omitzero"`
	Rest      store.Rest `json:"-"`
}

// Alive is the state of this Factory's signs of life for a claim.
type Alive struct {
	CheckedAt *string    `json:"checked_at,omitzero"`
	Kind      *string    `json:"kind"`
	NextAt    *string    `json:"next_at"`
	PostedAt  *string    `json:"posted_at,omitzero"`
	MovedAt   *string    `json:"moved_at,omitzero"`
	ActiveAt  *string    `json:"active_at,omitzero"`
	FailedAt  *string    `json:"failed_at,omitzero"`
	Problem   *string    `json:"problem,omitzero"`
	Rest      store.Rest `json:"-"`
}

// Holder is another Factory building a slice.
type Holder struct {
	Login    *string    `json:"login"`
	Since    *string    `json:"since"`
	ActiveAt *string    `json:"active_at"`
	Revision *int       `json:"revision"`
	Issue    *int       `json:"issue"`
	Rest     store.Rest `json:"-"`
}

// Integrated is where a slice's work was verified on the integration branch.
type Integrated struct {
	Commit     *string    `json:"commit"`
	VerifiedAt string     `json:"verified_at"`
	Elsewhere  bool       `json:"elsewhere,omitzero"`
	Rest       store.Rest `json:"-"`
}

// Pending is a newer revision that waits behind work in progress.
type Pending struct {
	Revision int        `json:"revision"`
	Digest   string     `json:"digest"`
	Key      string     `json:"key"`
	Row      Definition `json:"row"`
	Amended  *Amended   `json:"amended,omitzero"`
	Rest     store.Rest `json:"-"`
}

// Amended is the amendment a ticket carries that a new revision does not include.
type Amended struct {
	N     *int       `json:"n"`
	By    *string    `json:"by"`
	Count int        `json:"count"`
	Rest  store.Rest `json:"-"`
}

// Definition is a slice revision as Product Studio defined it and intake verified it.
type Definition struct {
	Source            string       `json:"source"`
	Repository        *string      `json:"repository"`
	Issue             *int         `json:"issue"`
	Title             *string      `json:"title"`
	Epic              EpicRef      `json:"epic"`
	Revision          int          `json:"revision"`
	Digest            string       `json:"digest"`
	SpecSHA256        string       `json:"spec_sha256"`
	WhySHA256         string       `json:"why_sha256"`
	Depends           []Dep        `json:"depends"`
	Follows           *int         `json:"follows"`
	Jira              *string      `json:"jira"`
	Order             *int         `json:"order"`
	ReadyAt           string       `json:"ready_at"`
	ApprovedBy        *string      `json:"approved_by"`
	IntakeKey         string       `json:"intake_key"`
	Stored            string       `json:"stored"`
	Available         bool         `json:"available"`
	UnavailableReason *string      `json:"unavailable_reason"`
	Mocks             []rules.Mock `json:"mocks,omitzero"`
	MocksSHA256       string       `json:"mocks_sha256,omitzero"`
	Small             *rules.Small `json:"small,omitzero"`
	Rest              store.Rest   `json:"-"`
}

// Entry is one slice in the ledger: its revision now, its ticket, and where its work stands.
type Entry struct {
	SliceID string `json:"slice_id"`
	Definition
	TicketID       *string          `json:"ticket_id"`
	PendingTicket  bool             `json:"pending_ticket"`
	EarlierRuns    int              `json:"earlier_runs"`
	TakenAt        *string          `json:"taken_at"`
	DispatchedAt   *string          `json:"dispatched_at"`
	Owner          *string          `json:"owner"`
	Integrated     *Integrated      `json:"integrated"`
	BuiltAgainst   *map[string]int  `json:"built_against"`
	LastState      *string          `json:"last_state"`
	LastReasons    []string         `json:"last_reasons"`
	LastAttention  *[]string        `json:"last_attention"`
	History        []jsontext.Value `json:"history"`
	FollowsTicket  jsontext.Value   `json:"follows_ticket,omitzero"`
	ProductPending *Pending         `json:"product_pending,omitzero"`
	HeldBy         *Holder          `json:"held_by,omitzero"`
	Claim          *Claim           `json:"claim,omitzero"`
	ClaimLost      jsontext.Value   `json:"claim_lost,omitzero"`
	ClaimRefused   *bool            `json:"claim_refused,omitzero"`
	Reissued       jsontext.Value   `json:"reissued,omitzero"`
	StageSeen      *StageSeen       `json:"stage_seen,omitzero"`
	Rest           store.Rest       `json:"-"`
}

// StageSeen is when a ticket's stage was seen to change.
type StageSeen struct {
	Stage *string    `json:"stage"`
	At    *string    `json:"at"`
	Rest  store.Rest `json:"-"`
}

// Ticket is the entry's ticket, "" when it has none yet.
func (e *Entry) Ticket() string {
	if e.TicketID == nil || e.PendingTicket {
		return ""
	}
	return *e.TicketID
}

// IntakeRecord is one revision taken in, keyed by its source.
type IntakeRecord struct {
	SliceID  string     `json:"slice_id"`
	Revision int        `json:"revision"`
	Digest   string     `json:"digest"`
	At       string     `json:"at"`
	State    string     `json:"state"`
	TicketID *string    `json:"ticket_id,omitzero"`
	Rest     store.Rest `json:"-"`
}

// Refused is one refusal said once per distinct reason.
type Refused struct {
	Reason   *string    `json:"reason"`
	SliceID  *string    `json:"slice_id"`
	Revision *int       `json:"revision"`
	Issue    *int       `json:"issue"`
	Rest     store.Rest `json:"-"`
}

// ProposedSeen is a dependency that was a proposal when GitHub was last read: the slice ID its marker names, if any.
type ProposedSeen struct {
	SliceID *string    `json:"slice_id"`
	Rest    store.Rest `json:"-"`
}

// Checked is a slice issue's check, cached while the issue has not changed.
type Checked struct {
	UpdatedAt     string           `json:"updated_at"`
	Decision      jsontext.Value   `json:"decision"`
	Title         *string          `json:"title"`
	Epic          jsontext.Value   `json:"epic"`
	Transient     bool             `json:"transient"`
	At            string           `json:"at"`
	Building      bool             `json:"building"`
	BuildingSince *string          `json:"building_since"`
	BuildingBy    *string          `json:"building_by"`
	Claims        []jsontext.Value `json:"claims"`
	// Moments are the status comments seen on the issue when it was checked (moment, account, time), for
	// `mach progress`. A check recorded by an earlier MACH has none.
	Moments []rules.StatusSeen `json:"moments,omitzero"`
	Rest    store.Rest         `json:"-"`
}

// StatusWrite is one write to a slice's issue in the outbox: recorded before it is tried, retried until it is done.
type StatusWrite struct {
	Moment        string     `json:"moment"`
	Repository    string     `json:"repository"`
	Issue         int        `json:"issue"`
	EpicID        string     `json:"epic_id,omitzero"`
	Refs          []string   `json:"refs"`
	SliceID       *string    `json:"slice_id"`
	Revision      *int       `json:"revision,omitzero"`
	CommentID     *int64     `json:"comment_id,omitzero"`
	Why           string     `json:"why,omitzero"`
	Question      *string    `json:"question,omitzero"`
	State         string     `json:"state"` // pending, done, refused, gave_up, superseded
	QueuedAt      string     `json:"queued_at"`
	Attempts      int        `json:"attempts"`
	LastAttemptAt *string    `json:"last_attempt_at"`
	Kind          *string    `json:"kind"`
	DoneAt        *string    `json:"done_at"`
	Outcome       string     `json:"outcome,omitzero"`
	GaveUpAt      string     `json:"gave_up_at,omitzero"`
	Rest          store.Rest `json:"-"`
}

// Source is the integration branch's commit intake last read.
type Source struct {
	Branch *string    `json:"branch"`
	Commit *string    `json:"commit"`
	At     string     `json:"at"`
	Rest   store.Rest `json:"-"`
}

// Event is one line of .factory/intake/events.jsonl, as the Factory Floor reads it.
type Event struct {
	SchemaVersion int            `json:"schema_version"`
	Seq           int            `json:"seq"`
	At            string         `json:"at"`
	Type          string         `json:"type"`
	SourceCommit  *string        `json:"source_commit"`
	EpicID        *string        `json:"epic_id"`
	Issue         *int           `json:"issue"`
	SliceID       *string        `json:"slice_id"`
	Revision      *int           `json:"revision"`
	TicketID      *string        `json:"ticket_id"`
	RunnerID      *string        `json:"runner_id"`
	ExecutionID   *string        `json:"execution_id"`
	Source        string         `json:"source"`
	Cause         jsontext.Value `json:"cause"`
	Refs          jsontext.Value `json:"refs"`
	Data          map[string]any `json:"data"`
	Rest          store.Rest     `json:"-"`
}

// Ledger is .factory/intake/ledger.json, the one source of truth of what this Factory took in. Supervisor is the
// supervisor's own part, kept as its writer wrote it.
type Ledger struct {
	SchemaVersion int                      `json:"schema_version"`
	Repository    *string                  `json:"repository"`
	Source        *Source                  `json:"source"`
	Slices        map[string]*Entry        `json:"slices"`
	Intakes       map[string]*IntakeRecord `json:"intakes"`
	Refused       map[string]*Refused      `json:"refused"`
	Checked       map[string]*Checked      `json:"checked"`
	// Proposed is, by issue number, each slice issue a slice here depends on that was a proposal at the last read of
	// GitHub (0.53.0), so the plan can say plainly what a ready slice waits for. Only the dependency's identifiers are
	// kept, and only while it is a proposal: nothing else of a proposal is ever recorded.
	Proposed      map[string]*ProposedSeen `json:"proposed,omitzero"`
	Status        map[string]*StatusWrite  `json:"status"`
	StatusNonce   string                   `json:"status_nonce,omitzero"`
	StatusSynced  map[string]string        `json:"status_synced,omitzero"`
	NextSeq       int                      `json:"next_seq"`
	PendingEvents []*Event                 `json:"pending_events"`
	Supervisor    jsontext.Value           `json:"supervisor"`
	Rest          store.Rest               `json:"-"`
}

func (l *Ledger) fill() {
	if l.SchemaVersion != LedgerVersion {
		*l = Ledger{SchemaVersion: LedgerVersion}
	}
	if l.Slices == nil {
		l.Slices = map[string]*Entry{}
	}
	if l.Intakes == nil {
		l.Intakes = map[string]*IntakeRecord{}
	}
	if l.Refused == nil {
		l.Refused = map[string]*Refused{}
	}
	if l.Checked == nil {
		l.Checked = map[string]*Checked{}
	}
	if l.Status == nil {
		l.Status = map[string]*StatusWrite{}
	}
	if l.NextSeq < 1 {
		l.NextSeq = 1
	}
	if l.PendingEvents == nil {
		l.PendingEvents = []*Event{}
	}
	if len(l.Supervisor) == 0 || string(l.Supervisor) == "null" {
		l.Supervisor = jsontext.Value(`{"executions":{},"attempts":{},"parked":{},"observed":{}}`)
	}
	for id, e := range l.Slices {
		if e == nil {
			delete(l.Slices, id)
			continue
		}
		if e.LastReasons == nil {
			e.LastReasons = []string{}
		}
		if e.History == nil {
			e.History = []jsontext.Value{}
		}
		if e.Depends == nil {
			e.Depends = []Dep{}
		}
	}
}

// Line is the intake of one project, as one command uses it. It holds no state between commands.
type Line struct {
	Ctx      context.Context
	Project  string
	Now      func() time.Time
	Getenv   func(string) string
	n        *Needs
	held     int
	RunnerID *string // set by the supervisor; nil when an engineer is at the controls
	Source   string  // who writes the events: "intake" unless set
	named    string
	maxPar   int
	maxHigh  int
	cfgStale int
	notes    []string // said on standard error by the command
	call     *cli.Call
	cfg      *config.Config
}

func (l *Line) home(name ...string) string {
	return filepath.Join(append([]string{store.In(l.Project).Factory(), "intake"}, name...)...)
}

func (l *Line) now() string { return zstamp(l.Now()) }

// LedgerPath is .factory/intake/ledger.json.
func (l *Line) LedgerPath() string { return l.home("ledger.json") }

// Read is the ledger as it is, or an empty one.
func (l *Line) Read() *Ledger {
	led := &Ledger{}
	if store.Read(l.LedgerPath(), led) != nil {
		led = &Ledger{}
	}
	led.fill()
	return led
}

// Emit queues an event for a ledger transition; Save writes it to the log. about holds the slice's identifiers (nil for
// an event about no slice); data is the event's own fields. The supervisor sets source, runner and execution with
// EmitAs.
func (l *Line) Emit(led *Ledger, kind string, about *About, data map[string]any) {
	l.EmitAs(led, kind, about, l.source(), l.RunnerID, nil, data)
}

// About is the identifiers an event about a slice carries.
type About struct {
	EpicID   *string
	Issue    *int
	SliceID  *string
	Revision *int
	TicketID *string
}

// AboutEntry is the identifiers of an entry.
func AboutEntry(e *Entry) *About {
	a := &About{EpicID: e.Epic.EpicID, Issue: e.Issue, SliceID: ptr(e.SliceID), Revision: ptr(e.Revision)}
	if t := e.Ticket(); t != "" {
		a.TicketID = ptr(t)
	}
	return a
}

func (l *Line) source() string {
	if l.Source != "" {
		return l.Source
	}
	return "intake"
}

// EmitAs is Emit with who wrote it said in full.
func (l *Line) EmitAs(led *Ledger, kind string, about *About, source string, runner, execution *string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	e := &Event{SchemaVersion: EventVersion, Seq: led.NextSeq, At: l.now(), Type: kind, RunnerID: runner, ExecutionID: execution, Source: source,
		Cause: jsontext.Value("null"), Refs: jsontext.Value("null"), Data: data}
	if led.Source != nil {
		e.SourceCommit = led.Source.Commit
	}
	if about != nil {
		e.EpicID, e.Issue, e.SliceID, e.Revision, e.TicketID = about.EpicID, about.Issue, about.SliceID, about.Revision, about.TicketID
	}
	led.NextSeq++
	led.PendingEvents = append(led.PendingEvents, e)
}

// Save writes the ledger, then appends its queued events to the log, then clears the queue. The events are part of the
// ledger until they are in the log, so a crash loses none and, by their sequence numbers, repeats none.
func (l *Line) Save(led *Ledger) error {
	l.ensureIgnored()
	if err := store.Write(l.LedgerPath(), led); err != nil {
		return err
	}
	if len(led.PendingEvents) == 0 {
		return nil
	}
	type seqOnly struct {
		Seq int `json:"seq"`
	}
	logged, _, err := store.Events[seqOnly](l.home("events.jsonl"))
	if err != nil {
		return err
	}
	last := 0
	for _, e := range logged {
		last = max(last, e.Seq)
	}
	for _, e := range led.PendingEvents {
		if e.Seq > last {
			if err := store.Append(l.home("events.jsonl"), e); err != nil {
				return err
			}
		}
	}
	led.PendingEvents = []*Event{}
	return store.Write(l.LedgerPath(), led)
}

// Events is the log's events after seq since.
func (l *Line) Events(since int) ([]jsontext.Value, error) {
	all, _, err := store.Events[jsontext.Value](l.home("events.jsonl"))
	if err != nil {
		return nil, err
	}
	out := []jsontext.Value{}
	for _, raw := range all {
		var e struct {
			Seq int `json:"seq"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Seq > since {
			out = append(out, raw)
		}
	}
	return out, nil
}

// ensureIgnored keeps the ledger out of the project's own folder's status: execution state never travels by Git.
func (l *Line) ensureIgnored() {
	g := gitx.At(l.Project)
	if !g.Has(l.Ctx, "rev-parse", "--is-inside-work-tree") || g.Has(l.Ctx, "check-ignore", "-q", ".factory/intake/probe") {
		return
	}
	common, err := g.Common(l.Ctx)
	if err != nil {
		return
	}
	exclude := filepath.Join(common, "info", "exclude")
	existing, _ := os.ReadFile(exclude)
	for _, line := range strings.Split(string(existing), "\n") {
		if line == ignoreLine {
			return
		}
	}
	text := string(existing)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	_ = store.WriteFile(exclude, []byte(text+ignoreLine+"\n"), 0o644)
}

type lockHolder struct {
	PID     int    `json:"pid"`
	Host    string `json:"host"`
	At      string `json:"at"`
	Purpose string `json:"purpose"`
}

// Locked runs fn holding the ledger for one intake, reconcile or dispatch: two processes deciding at once would both see
// the same free places. The lock is .factory/intake/lock, created exclusively and naming its holder; it is taken over
// only when its holder is gone (this machine, no such process) or it is older than fifteen minutes. A Line already
// holding it runs fn at once. When the outermost hold ends, git.keep_records commits the records that changed.
func (l *Line) Locked(purpose string, fn func() error) error {
	if l.held > 0 {
		l.held++
		defer func() { l.held-- }()
		return fn()
	}
	if err := os.MkdirAll(l.home(), 0o755); err != nil {
		return err
	}
	host, _ := os.Hostname()
	path := l.home("lock")
	for attempt := 1; ; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			data, _ := json.Marshal(lockHolder{PID: os.Getpid(), Host: host, At: l.now(), Purpose: purpose})
			_, _ = f.Write(data)
			f.Close()
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		var other lockHolder
		data, _ := os.ReadFile(path)
		_ = json.Unmarshal(data, &other)
		if attempt == 1 && l.stale(other, host) {
			_ = os.Remove(path)
			continue
		}
		what := other.Purpose
		if what == "" {
			what = "intake or dispatch"
		}
		return refusal.Newf("intake-busy", "Another %s is running on this Factory (process %d on %s, since %s).", what, other.PID, other.Host, other.At).
			Then("The ledger takes one writer at a time: run this again in a moment, once that one has finished.")
	}
	l.held = 1
	defer func() {
		l.held = 0
		if note := issues.KeepRecords(l.Ctx, l.Project); note != "" {
			l.notes = append(l.notes, note)
		}
		_ = os.Remove(path)
	}()
	return fn()
}

func (l *Line) stale(other lockHolder, host string) bool {
	at, err := time.Parse("2006-01-02T15:04:05Z", other.At)
	if err != nil {
		return true
	}
	if l.Now().Sub(at) > lockStale {
		return true
	}
	return other.Host == host && other.PID > 0 && !processAlive(other.PID)
}

// Update reads the ledger under the lock, changes it and saves it with its events: the way another part of the Factory
// (the supervisor) writes its part of the ledger and its events.
func (l *Line) Update(purpose string, change func(led *Ledger) error) error {
	return l.Locked(purpose, func() error {
		led := l.Read()
		if err := change(led); err != nil {
			return err
		}
		return l.Save(led)
	})
}

func ptr[T any](v T) *T { return &v }

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func refused(code, format string, args ...any) *refusal.Refusal {
	return refusal.Newf(code, format, args...)
}

// intakeError is intake's plain refusal: the caller can fix it, and what to do next is in the message.
func intakeError(format string, args ...any) error {
	return refusal.Newf("intake-refused", format, args...)
}
