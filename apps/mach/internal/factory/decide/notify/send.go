package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"mach/internal/proc"
	"mach/internal/store"
)

// errRedirect stops a redirect: the message is never carried to another host.
var errRedirect = errors.New("redirect refused")

// Client is the production sender: five seconds, no redirect followed.
func Client() *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return errRedirect }}
}

func post(address string, body []byte) (bool, string) { return PostWith(Client(), address, body) }

// PostWith sends one POST with client. It answers whether it was sent and, if not, the kind of error: never the
// address, never the response.
func PostWith(client *http.Client, address string, body []byte) (bool, string) {
	req, err := http.NewRequest(http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return false, "error"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "MACH-notify")
	resp, err := client.Do(req)
	if err != nil {
		var ne net.Error
		var tlsErr *tls.CertificateVerificationError
		var recordErr tls.RecordHeaderError
		var ue *url.Error
		switch {
		case errors.Is(err, errRedirect):
			return false, "redirect-refused"
		case errors.As(err, &ne) && ne.Timeout():
			return false, "timeout"
		case errors.As(err, &tlsErr), errors.As(err, &recordErr):
			return false, "tls-error"
		case errors.As(err, &ue):
			return false, "network-error"
		}
		return false, "error"
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return false, "redirect-refused"
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, "http-" + strconv.Itoa(resp.StatusCode)
	}
	return true, ""
}

func runOsascript(ctx context.Context, argv []string) (bool, string) {
	res, err := proc.Run(ctx, proc.Cmd{Argv: argv, Timeout: timeout})
	switch {
	case err != nil:
		return false, "osascript-failed-to-start"
	case res.TimedOut:
		return false, "timeout"
	case res.Code != 0:
		return false, "exit-" + strconv.Itoa(res.Code)
	}
	return true, ""
}

// Channels are the two channels, in the order they are tried.
var Channels = []string{"webhook", "banner"}

// Attempt is one channel's record of one wait.
type Attempt struct {
	Attempts  int        `json:"attempts"`
	State     string     `json:"state"` // "pending", "sent" or "given-up"
	LastError *string    `json:"last_error"`
	LastTryAt string     `json:"last_try_at,omitzero"`
	SentAt    string     `json:"sent_at,omitzero"`
	GivenUpAt string     `json:"given_up_at,omitzero"`
	Rest      store.Rest `json:"-"`
}

// Wait is one ticket's wait at one stage.
type Wait struct {
	Stage       *string             `json:"stage"`
	Kind        string              `json:"kind"`
	FirstSeenAt string              `json:"first_seen_at"`
	Channels    map[string]*Attempt `json:"channels"`
	Rest        store.Rest          `json:"-"`
}

// LastSent is the last message a channel sent.
type LastSent struct {
	TicketID string     `json:"ticket_id"`
	Stage    *string    `json:"stage"`
	At       string     `json:"at"`
	Rest     store.Rest `json:"-"`
}

// State is notify-state.json: each wait, the last message of each channel, the last test.
type State struct {
	Version  int                 `json:"version"`
	Waits    map[string]*Wait    `json:"waits"`
	LastSent map[string]LastSent `json:"last_sent"`
	LastTest map[string]any      `json:"last_test"`
	Rest     store.Rest          `json:"-"`
}

func loadState(project string) *State {
	path := statePath(project)
	s := &State{Version: Version}
	if isLink(path) || !isRegular(path) || store.Read(path, s) != nil || s.Waits == nil {
		s = &State{Version: Version}
	}
	if s.Waits == nil {
		s.Waits = map[string]*Wait{}
	}
	if s.LastSent == nil {
		s.LastSent = map[string]LastSent{}
	}
	return s
}

func saveState(project string, s *State) error { return writePrivate(statePath(project), s) }

func locked(project string, do func()) {
	_ = os.MkdirAll(localDir(project), 0o700)
	unlock, err := store.Lock(lockPath(project))
	if err == nil {
		defer unlock()
	}
	do()
}

// Notifier sends the once-per-wait message on each channel that is on. Its words are fixed: NeedsText is the sentence
// per kind of wait, Command the decide command as installed.
type Notifier struct {
	Project   string
	Machine   Machine
	NeedsText map[string]string
	Command   string
}

// Sent is what one announcement did.
type Sent struct {
	Sent     bool                      `json:"sent"`
	Why      string                    `json:"why,omitzero"`
	Channels map[string]ChannelOutcome `json:"channels,omitzero"`
}

// ChannelOutcome is one channel's try.
type ChannelOutcome struct {
	Sent  bool   `json:"sent"`
	Error string `json:"error,omitzero"`
}

func (n *Notifier) middle(kind string) string {
	sort, value, _ := strings.Cut(kind, ":")
	if sort == "parked" {
		if text, ok := ParkText[value]; ok {
			return text
		}
		return ParkText["general"]
	}
	if text, ok := n.NeedsText[value]; ok {
		return text
	}
	return "A person is needed."
}

// Wait announces a ticket stopped for a person (the step's needs). Stops nobody has to act on send nothing.
func (n *Notifier) Wait(ctx context.Context, ticket string, stage *string, needs string) Sent {
	if slices.Contains(QuietNeeds, needs) {
		return Sent{Why: "nobody has to act"}
	}
	return n.Announce(ctx, ticket, stage, "needs:"+needs)
}

// Parked announces a ticket the supervisor stopped for a person, by reason code (the kind keeps its stored name,
// "parked:<code>").
func (n *Notifier) Parked(ctx context.Context, ticket string, stage *string, code string) Sent {
	if _, ok := ParkText[code]; !ok {
		code = "general"
	}
	return n.Announce(ctx, ticket, stage, "parked:"+code)
}

func sameStage(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// Announce sends a wait's message on each channel that is on and has not sent it or given up. A wait is recorded
// before it is sent, so a second caller sees it. It never fails its caller.
func (n *Notifier) Announce(ctx context.Context, ticket string, stage *string, kind string) (out Sent) {
	defer func() {
		if recover() != nil {
			out = Sent{Why: "error"}
		}
	}()
	if !ticketRE.MatchString(ticket) {
		return Sent{Why: "not a ticket"}
	}
	settings := Read(ctx, n.Machine, n.Project)
	var on []string
	if settings.Webhook.On {
		on = append(on, "webhook")
	}
	if settings.Banner.On {
		on = append(on, "banner")
	}
	if len(on) == 0 {
		return Sent{Why: "off"}
	}
	var todo []string
	locked(n.Project, func() {
		state := loadState(n.Project)
		w := state.Waits[ticket]
		if w == nil || !sameStage(w.Stage, stage) || w.Channels == nil {
			w = &Wait{Stage: stage, Kind: kind, FirstSeenAt: n.Machine.stamp(), Channels: map[string]*Attempt{}}
			state.Waits[ticket] = w
		}
		for _, channel := range on { // each channel keeps its own attempts and give-up
			a := w.Channels[channel]
			if a == nil {
				a = &Attempt{State: "pending"}
				w.Channels[channel] = a
			}
			if a.State == "sent" {
				continue
			}
			if a.State == "given-up" || a.Attempts >= MaxAttempts {
				a.State = "given-up"
				continue
			}
			a.Attempts++
			a.LastTryAt = n.Machine.stamp()
			todo = append(todo, channel)
		}
		_ = saveState(n.Project, state)
	})
	if len(todo) == 0 {
		return Sent{Why: "already sent or given up for this wait"}
	}
	results := map[string]ChannelOutcome{}
	middle := n.middle(kind)
	for _, channel := range todo {
		var ok bool
		var kindOf string
		if channel == "webhook" {
			ok, kindOf = n.Machine.post(settings.Webhook.URL, Message(settings.Label, ticket, middle, n.Command))
		} else {
			body, title, subtitle := BannerTexts(settings.Label, ticket, middle, n.Command)
			ok, kindOf = n.Machine.showBanner(ctx, body, title, subtitle)
		}
		results[channel] = ChannelOutcome{Sent: ok, Error: kindOf}
	}
	locked(n.Project, func() {
		state := loadState(n.Project)
		w := state.Waits[ticket]
		if w == nil || !sameStage(w.Stage, stage) || w.Channels == nil {
			return
		}
		for channel, r := range results {
			a := w.Channels[channel]
			if a == nil {
				continue
			}
			if r.Sent {
				a.State, a.SentAt, a.LastError = "sent", n.Machine.stamp(), nil
				state.LastSent[channel] = LastSent{TicketID: ticket, Stage: stage, At: a.SentAt}
				continue
			}
			e := r.Error
			a.LastError = &e
			if a.Attempts >= MaxAttempts {
				a.State, a.GivenUpAt = "given-up", n.Machine.stamp()
			}
		}
		_ = saveState(n.Project, state)
	})
	sent := false
	for _, r := range results {
		sent = sent || r.Sent
	}
	return Sent{Sent: sent, Channels: results}
}

// Pending is a wait with a channel not yet sent nor given up.
type Pending struct {
	Ticket string
	Stage  *string
	Kind   string
}

// Pendings is every pending wait, from the state file only (never the setting).
func (n *Notifier) Pendings() []Pending {
	state := loadState(n.Project)
	var out []Pending
	for ticket, w := range state.Waits {
		if w == nil || w.Channels == nil {
			continue
		}
		for _, a := range w.Channels {
			if a != nil && a.State == "pending" {
				kind := w.Kind
				if kind == "" {
					kind = "parked:general"
				}
				out = append(out, Pending{ticket, w.Stage, kind})
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ticket < out[j].Ticket })
	return out
}

// Retry gives each pending wait its next occasion, where the caller confirms it still waits at the same stage.
func (n *Notifier) Retry(ctx context.Context, stillWaiting func(ticket string, stage *string) bool) {
	for _, p := range n.Pendings() {
		if stillWaiting(p.Ticket, p.Stage) {
			n.Announce(ctx, p.Ticket, p.Stage, p.Kind)
		}
	}
}

// Tested is the answer of notify test.
type Tested struct {
	Label   string         `json:"label"`
	Webhook map[string]any `json:"webhook"`
	Banner  map[string]any `json:"banner"`
}

func (t *Tested) Words() string {
	said := "The test message was "
	switch {
	case t.Webhook["sent"] == true:
		said += "sent to " + t.Webhook["host"].(string) + "."
	case t.Webhook["on"] == true:
		said += "not accepted by " + t.Webhook["host"].(string) + " (" + t.Webhook["error"].(string) + ")."
	default:
		said = "No webhook is on here."
	}
	if t.Banner["on"] == true {
		if t.Banner["ran"] == true {
			said += " The banner ran (" + ranMeaning + ")"
		} else {
			said += " The banner did not run."
		}
	}
	return said
}

// Test sends one test message on each channel that is on, on a person's word.
func (n *Notifier) Test(ctx context.Context, command string) (*Tested, error) {
	if IsForbidden(n.Project) {
		return nil, fail(Forbidden)
	}
	s := Read(ctx, n.Machine, n.Project)
	if !s.On {
		reasons := s.Why
		if reasons == "" {
			reasons = s.Webhook.Why + " " + s.Banner.Why
		}
		return nil, fail("Notifications are off here: %s Nothing was sent.", reasons)
	}
	t := &Tested{Label: s.Label}
	last := map[string]any{"at": n.Machine.stamp()}
	if s.Webhook.On {
		ok, kind := n.Machine.post(s.Webhook.URL, trialMessage(s.Label, command))
		t.Webhook = map[string]any{"on": true, "sent": ok, "error": nilIfEmpty(kind), "host": s.Webhook.Host}
		last["webhook"] = map[string]any{"sent": ok, "error": nilIfEmpty(kind)}
	} else {
		t.Webhook = map[string]any{"on": false, "why_off": s.Webhook.Why}
	}
	if s.Banner.On {
		body, title, subtitle := trialBannerTexts(s.Label, command)
		ran, kind := n.Machine.showBanner(ctx, body, title, subtitle)
		t.Banner = map[string]any{"on": true, "ran": ran, "error": nilIfEmpty(kind), "meaning": ranMeaning}
		last["banner"] = map[string]any{"ran": ran, "error": nilIfEmpty(kind)}
	} else {
		t.Banner = map[string]any{"on": false, "why_off": s.Banner.Why}
	}
	locked(n.Project, func() {
		state := loadState(n.Project)
		state.LastTest = last
		_ = saveState(n.Project, state)
	})
	return t, nil
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
