package notify

import (
	"context"
	"sort"
	"strings"
)

// Row is one wait a channel failed on or gave up on.
type Row struct {
	TicketID  string  `json:"ticket_id"`
	Stage     *string `json:"stage"`
	Attempts  int     `json:"attempts"`
	LastError *string `json:"last_error"`
	LastTryAt string  `json:"last_try_at"`
}

// WebhookStatus is the webhook on its own. Never its address.
type WebhookStatus struct {
	On       bool      `json:"on"`
	WhyOff   *string   `json:"why_off"`
	Host     *string   `json:"host"`
	LastSent *LastSent `json:"last_sent"`
	Failing  []Row     `json:"failing"`
	GivenUp  []Row     `json:"given_up"`
}

// BannerStatus is the banner on its own.
type BannerStatus struct {
	On      bool      `json:"on"`
	WhyOff  *string   `json:"why_off"`
	LastRan *LastSent `json:"last_ran"`
	Failing []Row     `json:"failing"`
	GivenUp []Row     `json:"given_up"`
	Meaning string    `json:"meaning"`
}

// Status is the answer of notify status: each channel on its own. It changes nothing and never shows the address.
type Status struct {
	On          bool           `json:"on"`
	Label       *string        `json:"label"`
	Forbidden   bool           `json:"forbidden_by_project"`
	WhyOff      *string        `json:"why_off"`
	Webhook     WebhookStatus  `json:"webhook"`
	Banner      BannerStatus   `json:"banner"`
	LastTest    map[string]any `json:"last_test"`
	MaxAttempts int            `json:"max_attempts"`
	Sends       string         `json:"sends"`
}

func (s *Status) Words() string {
	var lines []string
	if s.Webhook.On {
		lines = append(lines, "Webhook: on, to "+deref(s.Webhook.Host)+".")
	} else {
		lines = append(lines, "Webhook: off. "+deref(s.Webhook.WhyOff))
	}
	if s.Banner.On {
		lines = append(lines, "Banner: on.")
	} else {
		lines = append(lines, "Banner: off. "+deref(s.Banner.WhyOff))
	}
	return strings.Join(lines, "\n")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// StatusOf is each channel on its own: on or off, the last message, failures.
func StatusOf(ctx context.Context, m Machine, project string) *Status {
	settings := Read(ctx, m, project)
	state := loadState(project)
	rows := func(channel, wanted string) []Row {
		out := []Row{}
		tickets := make([]string, 0, len(state.Waits))
		for t := range state.Waits {
			tickets = append(tickets, t)
		}
		sort.Strings(tickets)
		for _, t := range tickets {
			w := state.Waits[t]
			if w == nil || w.Channels == nil {
				continue
			}
			a := w.Channels[channel]
			if a == nil || a.State != wanted || (wanted == "pending" && a.LastError == nil) {
				continue
			}
			out = append(out, Row{TicketID: t, Stage: w.Stage, Attempts: a.Attempts, LastError: a.LastError, LastTryAt: a.LastTryAt})
		}
		return out
	}
	lastSent := func(channel string) *LastSent {
		if l, ok := state.LastSent[channel]; ok {
			return &l
		}
		return nil
	}
	return &Status{On: settings.On, Label: orNil(settings.Label), Forbidden: settings.Forbidden, WhyOff: orNil(settings.Why),
		Webhook: WebhookStatus{On: settings.Webhook.On, WhyOff: orNil(settings.Webhook.Why), Host: orNil(settings.Webhook.Host),
			LastSent: lastSent("webhook"), Failing: rows("webhook", "pending"), GivenUp: rows("webhook", "given-up")},
		Banner: BannerStatus{On: settings.Banner.On, WhyOff: orNil(settings.Banner.Why), LastRan: lastSent("banner"),
			Failing: rows("banner", "pending"), GivenUp: rows("banner", "given-up"), Meaning: ranMeaning},
		LastTest: state.LastTest, MaxAttempts: MaxAttempts,
		Sends: "One message on each channel that is on when a ticket waits for a person in unattended work, once per wait. It can approve, start or change nothing."}
}
