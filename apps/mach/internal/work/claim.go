package work

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/jsontext"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/store"
)

// One worker per ticket, and a person's word always wins: the claim on a ticket's next step.
//
// A claim (claim.json) says that one driver (a conversation, a belt workflow run, a station that starts its own worker)
// was handed this step and may be working on it. It is fresh while the ticket is still at the stage it was made at and
// it was made or renewed less than factory.claim_minutes ago (90 by default); otherwise it counts for nothing. Moving to
// a new stage makes the old claim stale; nothing needs releasing. A holder is a random token a driver gets once and
// passes back: a guard against accidents between honest drivers, not a security boundary. No station reads a claim to
// decide its result.
//
// A person who names a ticket is never refused because another worker has it: the step is taken over at once and the
// other holder is recorded as displaced (displaced.json). Every station refuses a displaced holder at its next call
// (StationStop), so two workers never go on in one ticket. Only a supervised execution keeps the one-worker rule and
// waits.

const (
	claimFile     = "claim.json"
	displacedFile = "displaced.json"
	takeoverFile  = "takeover.json"
	// DefaultClaimMinutes is factory.claim_minutes when a project does not set it.
	DefaultClaimMinutes = 90
	skew                = time.Minute // a time further ahead than this is not believed
)

// Steps are the steps a claim can be made for.
var Steps = []string{"audit", "groom", "plan", "build", "build-lanes", "revise", "resolve-main", "verify", "review", "merge", "cleanup"}

var (
	holderRE = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
	fullSHA  = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// Claim is claim.json.
type Claim struct {
	Step      string `json:"step"`
	Stage     string `json:"stage"`
	Holder    string `json:"holder"`
	At        string `json:"at"`
	RenewedAt string `json:"renewed_at"`
}

// NewHolder is a fresh holder token: 32 hex characters.
func NewHolder() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ValidHolder reports whether s can be a holder token.
func ValidHolder(s string) bool { return holderRE.MatchString(s) }

// ClaimMinutes is factory.claim_minutes: a whole number of at least 1, else the default.
func ClaimMinutes(cfg *config.Config) int {
	if n, ok := restInt(cfg.Factory.Rest, "claim_minutes"); ok && n >= 1 {
		return n
	}
	return DefaultClaimMinutes
}

// ReadClaim is the ticket's claim if it is well formed, else nil (a malformed file counts for nothing).
func (t *Ticket) ReadClaim() *Claim {
	var raw struct {
		Step      string  `json:"step"`
		Stage     *string `json:"stage"`
		Holder    string  `json:"holder"`
		At        string  `json:"at"`
		RenewedAt string  `json:"renewed_at"`
	}
	if store.Read(t.Path(claimFile), &raw) != nil {
		return nil
	}
	if !contains(Steps, raw.Step) || raw.Stage == nil || !ValidHolder(raw.Holder) {
		return nil
	}
	if _, ok := store.Time(raw.At); !ok {
		return nil
	}
	c := &Claim{Step: raw.Step, Stage: *raw.Stage, Holder: raw.Holder, At: raw.At, RenewedAt: raw.At}
	if _, ok := store.Time(raw.RenewedAt); ok {
		c.RenewedAt = raw.RenewedAt
	}
	return c
}

func (c *Claim) last() (time.Time, bool) {
	at, okAt := store.Time(c.At)
	renewed, okRenewed := store.Time(c.RenewedAt)
	switch {
	case okAt && okRenewed:
		if renewed.After(at) {
			return renewed, true
		}
		return at, true
	case okAt:
		return at, true
	case okRenewed:
		return renewed, true
	}
	return time.Time{}, false
}

// LapsesAt is when the claim stops counting, unless the ticket moves first.
func (c *Claim) LapsesAt(limit int) string {
	if last, ok := c.last(); ok {
		return store.Stamp(last.Add(time.Duration(limit) * time.Minute))
	}
	return ""
}

// Fresh reports whether the claim still counts at the moment at: the ticket is at the stage it was made at, and it was
// made or renewed less than limit minutes before. A time further in the future than a minute is not believed.
func (c *Claim) Fresh(stage string, limit int, at time.Time) bool {
	if c == nil || stage == "" || c.Stage != stage {
		return false
	}
	last, ok := c.last()
	if !ok || last.After(at.Add(skew)) {
		return false
	}
	return at.Sub(last) < time.Duration(limit)*time.Minute
}

// stageNow is the ticket's stage as cell.json says it, or "" when there is no readable record.
func (t *Ticket) stageNow() string {
	c, err := t.Cell()
	if err != nil {
		return ""
	}
	return string(c.Stage)
}

// CurrentClaim is the ticket's claim if it is fresh now, else nil. Reads only.
func (t *Ticket) CurrentClaim(limit int) *Claim {
	if c := t.ReadClaim(); c.Fresh(t.stageNow(), limit, t.Env.now()) {
		return c
	}
	return nil
}

// ClaimView is what may be shown of a claim: never the holder, unless it is shown to its own holder.
type ClaimView struct {
	Step      string `json:"step"`
	Stage     string `json:"stage"`
	Holder    string `json:"holder,omitzero"`
	At        string `json:"at"`
	RenewedAt string `json:"renewed_at"`
	LapsesAt  string `json:"lapses_at"`
}

// Public is what anyone may be shown.
func (c *Claim) Public(limit int) ClaimView {
	return ClaimView{Step: c.Step, Stage: c.Stage, At: c.At, RenewedAt: c.RenewedAt, LapsesAt: c.LapsesAt(limit)}
}

// Shown is what its own holder is shown.
func (c *Claim) Shown(limit int) ClaimView {
	v := c.Public(limit)
	v.Holder = c.Holder
	return v
}

// InWords is a plain sentence about someone else's fresh claim, without its holder.
func (c *Claim) InWords(limit int) string {
	renewed := ""
	if c.RenewedAt != c.At {
		renewed = ", last renewed " + c.RenewedAt
	}
	return fmt.Sprintf("Another worker was handed the %s step for this ticket at %s%s. The claim lapses at %s, or as soon as the ticket moves to a new stage.",
		c.Step, c.At, renewed, c.LapsesAt(limit))
}

// Clock is a record's time the way a person reads it: "02:47 UTC" on the day of now, "2026-11-24 02:47 UTC" another day.
func Clock(value string, now time.Time) string {
	moment, ok := store.Time(value)
	if !ok {
		if value == "" {
			return "an unknown time"
		}
		return value
	}
	if moment.Format(time.DateOnly) == now.UTC().Format(time.DateOnly) {
		return moment.Format("15:04 UTC")
	}
	return moment.Format("2006-01-02 15:04 UTC")
}

// TakenOverWarning is what a person is told first when MACH took a step over for them from another worker's claim.
func (t *Ticket) TakenOverWarning(c *Claim) string {
	return fmt.Sprintf("Another worker was handed the %s step for this ticket at %s and may still be at work. You have taken it over; that worker is stopped at its next step.",
		c.Step, Clock(c.At, t.Env.now()))
}

// Taken is what Take did: the claim now recorded, or the other holder's fresh claim that refused it, and the fresh claim
// a take-over replaced.
type Taken struct {
	Claim    *Claim
	Refused  *Claim
	Replaced *Claim
}

// ClaimError is a claim that cannot be made at all: no ticket, an unusable step or holder.
type ClaimError struct{ Message string }

func (e *ClaimError) Error() string { return e.Message }

// Take claims step for holder, or renews the holder's own claim. Another holder's fresh claim refuses it unless takeOver
// (a person named the ticket). Writes only when not refused.
func (t *Ticket) Take(step, holder string, limit int, takeOver bool) (Taken, error) {
	if !contains(Steps, step) {
		return Taken{}, &ClaimError{fmt.Sprintf("'%s' is not a step that can be claimed. Use one of: %s.", step, strings.Join(Steps, ", "))}
	}
	if !ValidHolder(holder) {
		return Taken{}, &ClaimError{"The holder must be the hex token a claim command printed."}
	}
	stage := t.stageNow()
	if stage == "" {
		return Taken{}, &ClaimError{"MACH has not started this ticket yet, so there is nothing to claim."}
	}
	moment := t.Env.now()
	var live *Claim
	if existing := t.ReadClaim(); existing.Fresh(stage, limit, moment) {
		live = existing
	}
	if live != nil && live.Holder != holder && !takeOver {
		return Taken{Refused: live}, nil
	}
	var replaced *Claim
	if live != nil && live.Holder != holder {
		replaced = live
	}
	var claim Claim
	if live != nil && live.Holder == holder && live.Step == step {
		claim = *live
		claim.RenewedAt = store.Stamp(moment)
	} else {
		claim = Claim{Step: step, Stage: stage, Holder: holder, At: store.Stamp(moment), RenewedAt: store.Stamp(moment)}
	}
	if err := store.Write(t.Path(claimFile), claim); err != nil {
		return Taken{}, err
	}
	return Taken{Claim: &claim, Replaced: replaced}, nil
}

// Displacement is a holder a person's take-over displaced.
type Displacement struct {
	At   string `json:"at"`
	Step string `json:"step"`
	By   string `json:"by"`
}

type displacedRecord struct {
	Holders map[string]Displacement `json:"holders"`
}

// DisplacedAll is every holder a person's take-over displaced in this ticket. Empty when none or unreadable.
func (t *Ticket) DisplacedAll() map[string]Displacement {
	var d displacedRecord
	if store.Read(t.Path(displacedFile), &d) != nil {
		return map[string]Displacement{}
	}
	found := map[string]Displacement{}
	for k, v := range d.Holders {
		if ValidHolder(k) {
			found[k] = v
		}
	}
	return found
}

// Displaced is the record of this holder's displacement, or nil.
func (t *Ticket) Displaced(holder string) *Displacement {
	if !ValidHolder(holder) {
		return nil
	}
	if d, ok := t.DisplacedAll()[holder]; ok {
		return &d
	}
	return nil
}

// Takeover is takeover.json: the take-over that stands, and the branch commit every station call ends on.
type Takeover struct {
	Taker  *string    `json:"taker"`
	Known  *string    `json:"known"`
	At     string     `json:"at"`
	Warned []string   `json:"warned"`
	Rest   store.Rest `json:"-"`
}

func (t *Ticket) readTakeover() *Takeover {
	var r Takeover
	if store.Read(t.Path(takeoverFile), &r) != nil {
		return nil
	}
	return &r
}

// Displace records that a person took this ticket's work over from these holders: when, and the branch's commit then
// (head, a full commit, or "" when unknown). taker is the person's own holder.
func (t *Ticket) Displace(holders []string, step, by, head, taker string) error {
	var names []string
	for _, h := range holders {
		if ValidHolder(h) && !slices.Contains(names, h) {
			names = append(names, h)
		}
	}
	if len(names) == 0 {
		return nil
	}
	if by == "" {
		by = "person"
	}
	at := t.Env.stamp()
	known := t.DisplacedAll()
	for _, name := range names {
		known[name] = Displacement{At: at, Step: step, By: by}
	}
	if err := store.Write(t.Path(displacedFile), displacedRecord{Holders: known}); err != nil {
		return err
	}
	r := Takeover{At: at, Warned: []string{}}
	if fullSHA.MatchString(head) {
		r.Known = &head
	}
	if ValidHolder(taker) {
		r.Taker = &taker
	}
	return store.Write(t.Path(takeoverFile), r)
}

// OpenTakeover leaves the take-over to whoever carries the ticket on next (a decision recorded outside a run).
func (t *Ticket) OpenTakeover() error {
	r := t.readTakeover()
	if r == nil {
		return nil
	}
	r.Taker = nil
	return store.Write(t.Path(takeoverFile), r)
}

// InClaimWindow reports whether the displaced worker's own claim window since the take-over has not passed yet. It is
// counted once, from the take-over, and never starts again.
func (t *Ticket) InClaimWindow(limit int) bool {
	r := t.readTakeover()
	if r == nil {
		return false
	}
	at, ok := store.Time(r.At)
	return ok && t.Env.now().Sub(at) < time.Duration(limit)*time.Minute
}

// Reinstate is a person naming the ticket again for a holder displaced before: it holds the work again.
func (t *Ticket) Reinstate(holder string) error {
	known := t.DisplacedAll()
	if _, ok := known[holder]; !ok {
		return nil
	}
	delete(known, holder)
	return store.Write(t.Path(displacedFile), displacedRecord{Holders: known})
}

// StoppedWords is what a displaced worker is told at its next station call.
func (t *Ticket) StoppedWords(d *Displacement) string {
	return fmt.Sprintf("This ticket was taken over by a person at %s. This worker's part stops here; nothing it had not committed is used. "+
		"Stop now and report that the ticket was taken over.", Clock(d.At, t.Env.now()))
}

// StationStop is the refusal's words for a worker whose holder a person's take-over displaced, or "". Every station's
// command asks it first.
//
// A call with no holder cannot be told from the worker taken over, so while a take-over stands (a holder is displaced,
// and someone's claim on the step is fresh) a holderless call of a command that changes something (changes) is refused
// too, until the displaced worker's claim window since the take-over has passed.
func (t *Ticket) StationStop(holder string, changes bool, limit int) string {
	if holder != "" {
		if !ValidHolder(holder) {
			return ""
		}
		if d := t.Displaced(holder); d != nil {
			return t.StoppedWords(d)
		}
		return ""
	}
	if !changes {
		return ""
	}
	gone := t.DisplacedAll()
	if len(gone) == 0 || t.CurrentClaim(limit) == nil || !t.InClaimWindow(limit) {
		return ""
	}
	latest := ""
	for _, d := range gone {
		if d.At > latest {
			latest = d.At
		}
	}
	return fmt.Sprintf("This ticket was taken over by a person at %s, and this call names no holder, so MACH cannot tell it from the worker "+
		"taken over. Pass --holder <the holder your step's prompt names>. A person running a station by hand takes the ticket first with "+
		"mach next %s --by-person --holder new and passes the holder it prints.", Clock(latest, t.Env.now()), t.ID)
}

// HeadOf is the commit a checkout is at, or "" when it is not a Git checkout.
func HeadOf(ctx context.Context, work string) string {
	if !isDir(work) {
		return ""
	}
	return gitx.At(work).Head(ctx)
}

// Watch is said at the start of a station call after a take-over: commits on the branch that no station call ended on
// since the take-over were made outside MACH's stations. Nothing is reset; they are part of the change, said once each,
// and recorded for the reviewers as a deviation in the build's records. Returns the sentence, or "".
func (t *Ticket) Watch(ctx context.Context) string {
	r := t.readTakeover()
	if r == nil {
		return ""
	}
	work := t.Path("repo")
	tip := HeadOf(ctx, work)
	if r.Known == nil || *r.Known == "" || tip == "" || tip == *r.Known {
		return ""
	}
	listed, err := gitx.At(work).Lines(ctx, "rev-list", "--reverse", *r.Known+".."+tip)
	var found []string
	if err == nil {
		for _, sha := range listed {
			if !slices.Contains(r.Warned, sha) {
				found = append(found, sha)
			}
		}
	}
	r.Known = &tip
	r.Warned = append(r.Warned, found...)
	slices.Sort(r.Warned)
	r.Warned = slices.Compact(r.Warned)
	_ = store.Write(t.Path(takeoverFile), r)
	if len(found) == 0 {
		return ""
	}
	var short []string
	for _, sha := range found[:min(10, len(found))] {
		short = append(short, sha[:min(10, len(sha))])
	}
	more := ""
	if len(found) > 10 {
		more = " and more"
	}
	said := fmt.Sprintf("%d commit(s) were made on this branch outside MACH's stations since the take-over at %s (%s%s). They are part of this "+
		"change now: reviewers see them. If they are not wanted, remove them before the next step.", len(found), Clock(r.At, t.Env.now()),
		strings.Join(short, ", "), more)
	for _, name := range []string{"build.json", "build-report.json"} {
		t.addDeviation(name, said, found[:min(50, len(found))])
	}
	return said
}

// addDeviation records commits made outside the stations in one of the build station's records, as 0.38.1 did.
func (t *Ticket) addDeviation(name, said string, commits []string) {
	var record struct {
		Loop       *int             `json:"loop,omitzero"`
		ReviewLoop *int             `json:"review_loop,omitzero"`
		Deviations []jsontext.Value `json:"deviations"`
		Rest       store.Rest       `json:"-"`
	}
	path := t.Path(name)
	if store.Read(path, &record) != nil {
		return
	}
	loop := 0
	if record.Loop != nil {
		loop = *record.Loop
	} else if record.ReviewLoop != nil {
		loop = *record.ReviewLoop
	}
	entry, err := store.Marshal(map[string]any{"task": nil, "type": "commits-outside-stations", "detail": said, "commits": commits,
		"by": "MACH", "at": t.Env.stamp(), "loop": loop})
	if err != nil {
		return
	}
	record.Deviations = append(record.Deviations, jsontext.Value(strings.TrimSpace(string(entry))))
	_ = store.Write(path, &record)
}

// AfterStation is said at the end of any station call after a take-over: the branch commit it ended on is a station's,
// so the commits it made are never warned about.
func (t *Ticket) AfterStation(ctx context.Context) {
	r := t.readTakeover()
	if r == nil {
		return
	}
	if tip := HeadOf(ctx, t.Path("repo")); tip != "" && (r.Known == nil || tip != *r.Known) {
		r.Known = &tip
		_ = store.Write(t.Path(takeoverFile), r)
	}
}
