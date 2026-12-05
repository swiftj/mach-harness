package issues

import (
	"os"
	"regexp"
	"strings"

	"mach/internal/issues/rules"
	"mach/internal/store"
)

// Ticket is a ticket as MACH keeps it in .factory/inbox/<id>.json: normalised from whichever tracker holds it. Other
// stations read it (labels, telemetry, the seeded intent).
type Ticket struct {
	TicketID           string   `json:"ticket_id"`
	Provider           string   `json:"provider"`
	Title              string   `json:"title"`
	Summary            string   `json:"summary"`
	Labels             []string `json:"labels"`
	State              string   `json:"state"`
	AcceptanceCriteria []string `json:"acceptance_criteria"`
	Body               string   `json:"body"`
	RawPayloadPath     *string  `json:"raw_payload_path"`
	FetchedAt          string   `json:"fetched_at"`

	URL       string `json:"url,omitzero"`
	TrackerID string `json:"tracker_id,omitzero"`
	Comments  *int   `json:"comments,omitzero"`
	Epic      string `json:"epic,omitzero"`
	Parent    string `json:"parent,omitzero"`
	Goal      string `json:"goal,omitzero"`
	Reporter  string `json:"reporter,omitzero"`

	Telemetry           *Telemetry `json:"telemetry,omitzero"`
	Fingerprint         string     `json:"fingerprint,omitzero"`
	OccurrencesIngested int        `json:"occurrences_ingested,omitzero"`
	LastSeen            string     `json:"last_seen,omitzero"`
	TrackerProvider     string     `json:"tracker_provider,omitzero"`
	SecurityScan        *ScanFacts `json:"security_scan,omitzero"`

	Rest store.Rest `json:"-"`
}

// Words says the ticket to a person.
func (t Ticket) Words() string {
	var b strings.Builder
	b.WriteString(t.TicketID + ": " + t.Title + "\nState: " + t.State)
	if len(t.Labels) > 0 {
		b.WriteString("\nLabels: " + strings.Join(t.Labels, ", "))
	}
	if t.Summary != "" {
		b.WriteString("\n\n" + t.Summary)
	}
	if len(t.AcceptanceCriteria) > 0 {
		b.WriteString("\n\nAcceptance criteria:")
		for _, c := range t.AcceptanceCriteria {
			b.WriteString("\n- " + c)
		}
	}
	return b.String()
}

// Viewed is a ticket viewed or saved, and where its inbox record is.
type Viewed struct {
	Ticket
	InboxPath string `json:"inbox_path"`
}

func (v Viewed) Words() string { return v.Ticket.Words() + "\n\nKept at " + v.InboxPath + "." }

var (
	headingRE     = regexp.MustCompile(`\A#{1,6}\s+(.*)\z`)
	boldHeadingRE = regexp.MustCompile(`\A\*\*(.+?):?\*\*:?\z`)
	boxRE         = regexp.MustCompile(`\A[-*+]\s+\[[ xX]\]\s+(.*)\z`)
	bulletRE      = regexp.MustCompile(`\A(?:[-*+]|\d+[.)])\s+(.*)\z`)
	blankLineRE   = regexp.MustCompile(`\n\s*\n`)
)

// AcceptanceCriteria are checklist items anywhere, or bullets under a heading that mentions acceptance.
func AcceptanceCriteria(body string) []string {
	found := []string{}
	inSection := false
	for _, line := range rules.SplitLines(body) {
		stripped := strings.TrimSpace(line)
		if m := headingRE.FindStringSubmatch(stripped); m != nil {
			inSection = strings.Contains(strings.ToLower(m[1]), "acceptance")
			continue
		}
		if m := boldHeadingRE.FindStringSubmatch(stripped); m != nil {
			inSection = strings.Contains(strings.ToLower(m[1]), "acceptance")
			continue
		}
		if m := boxRE.FindStringSubmatch(stripped); m != nil {
			found = append(found, strings.TrimSpace(m[1]))
		} else if m := bulletRE.FindStringSubmatch(stripped); m != nil && inSection {
			found = append(found, strings.TrimSpace(m[1]))
		}
	}
	return found
}

// summarize is the first paragraph of a body that is not only headings, at most 400 characters.
func summarize(body string) string {
	for _, block := range blankLineRE.Split(strings.TrimSpace(body), -1) {
		var parts []string
		for _, line := range rules.SplitLines(block) {
			if !strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
				parts = append(parts, strings.TrimSpace(line))
			}
		}
		if text := strings.TrimSpace(strings.Join(parts, " ")); text != "" {
			return rules.Cut(text, 400)
		}
	}
	return ""
}

// normalized is a ticket from its tracker's parts.
func (t *Tracker) normalized(id, provider, title, body string, labels []string, state string) *Ticket {
	if !contains(States, state) {
		state = "open"
	}
	if labels == nil {
		labels = []string{}
	}
	return &Ticket{TicketID: id, Provider: provider, Title: rules.OneLine(title), Summary: summarize(body), Labels: labels, State: state,
		AcceptanceCriteria: AcceptanceCriteria(body), Body: strings.TrimSpace(body), FetchedAt: t.stamp()}
}

// writeInbox writes the ticket's inbox record, and the tracker's raw output beside it when there is one.
func (t *Tracker) writeInbox(ticket *Ticket, raw *string) (string, error) {
	if raw != nil {
		if err := store.WriteFile(t.inbox(ticket.TicketID+".raw"), []byte(*raw), 0o644); err != nil {
			return "", err
		}
		path := ".factory/inbox/" + ticket.TicketID + ".raw"
		ticket.RawPayloadPath = &path
	}
	path := t.inbox(ticket.TicketID + ".json")
	return path, store.Write(path, ticket)
}

// readInbox is a ticket's inbox record; nil when there is none or it cannot be read.
func (t *Tracker) readInbox(id string) *Ticket {
	var ticket Ticket
	if found, err := store.ReadOr(t.inbox(id+".json"), &ticket); !found || err != nil {
		return nil
	}
	return &ticket
}

// trackerID is the ID the tracker knows: a ticket filed remotely under MACH's own ID carries it in its inbox record.
func (t *Tracker) trackerID(id string) string {
	if t.Provider == "local" {
		return id
	}
	if ticket := t.readInbox(id); ticket != nil && ticket.TrackerID != "" {
		return ticket.TrackerID
	}
	return id
}

func readFile(path string) (string, bool) {
	data, err := os.ReadFile(path)
	return string(data), err == nil
}
