package issues

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
)

// githubState is MACH's state of a GitHub issue: closed, or the mach:<state> label an open issue carries, or open.
func githubState(state string, labels []string) string {
	if strings.EqualFold(state, "CLOSED") {
		return "closed"
	}
	for _, l := range labels {
		if s, ok := strings.CutPrefix(l, stateLabel); ok && contains(States, s) {
			return s
		}
	}
	return "open"
}

func labelNames(r rules.Raw) []string {
	names := []string{}
	for _, item := range r.Arr("labels") {
		names = append(names, rules.Object(item).S("name"))
	}
	return names
}

func withoutStateLabels(labels []string) []string {
	plain := []string{}
	for _, l := range labels {
		if !strings.HasPrefix(l, stateLabel) {
			plain = append(plain, l)
		}
	}
	return plain
}

func (t *Tracker) githubTicket(id string) (*Ticket, string, error) {
	argv, err := t.argv("view", map[string]string{"id": t.trackerID(id)})
	if err != nil {
		return nil, "", err
	}
	raw, err := t.run(argv)
	if err != nil {
		return nil, "", err
	}
	data, ok := rules.ParseRaw([]byte(raw))
	if !ok {
		return nil, "", refusal.New("tracker-failed", "gh did not return JSON for this issue.").Then("Check gh and run it again.")
	}
	labels := labelNames(data)
	ticket := t.normalized(id, "github", data.S("title"), data.S("body"), withoutStateLabels(labels), githubState(data.S("state"), labels))
	ticket.URL = data.S("url")
	ticket.TrackerID = t.trackerID(id)
	if n, ok := data.Int("number"); ok && n != 0 {
		ticket.TrackerID = strconv.FormatInt(n, 10)
	}
	count := len(data.Arr("comments"))
	ticket.Comments = &count
	return ticket, raw, nil
}

func (t *Tracker) do(action string, values map[string]string) error {
	argv, err := t.argv(action, values)
	if err != nil {
		return err
	}
	_, err = t.run(argv)
	return err
}

// githubLabel adds a label, creating it first when the repository does not have it yet.
func (t *Tracker) githubLabel(issue, label string) error {
	values := map[string]string{"id": issue, "label": label}
	if err := t.do("add_label", values); err == nil {
		return nil
	} else if _, ok := refusal.As(err); !ok {
		return err
	}
	if err := t.do("ensure_label", values); err != nil {
		return err
	}
	return t.do("add_label", values)
}

func (t *Tracker) githubUpdate(id string, c Change) ([]string, error) {
	issue := t.trackerID(id)
	var changes []string
	if c.State != "" {
		argv, err := t.argv("view", map[string]string{"id": issue})
		if err != nil {
			return nil, err
		}
		out, err := t.run(argv)
		if err != nil {
			return nil, err
		}
		current, ok := rules.ParseRaw([]byte(out))
		if !ok {
			return nil, refusal.New("tracker-failed", "gh did not return JSON for this issue.").Then("Check gh and run it again.")
		}
		labels := labelNames(current)
		closed := strings.EqualFold(current.S("state"), "CLOSED")
		wanted := ""
		if c.State != "open" && c.State != "closed" {
			wanted = stateLabel + c.State
		}
		for _, l := range labels {
			if strings.HasPrefix(l, stateLabel) && l != wanted {
				if err := t.do("remove_label", map[string]string{"id": issue, "label": l}); err != nil {
					return nil, err
				}
			}
		}
		if wanted != "" && !contains(labels, wanted) {
			if err := t.githubLabel(issue, wanted); err != nil {
				return nil, err
			}
		}
		if c.State == "closed" && !closed {
			err = t.do("close", map[string]string{"id": issue})
		} else if c.State != "closed" && closed {
			err = t.do("reopen", map[string]string{"id": issue})
		}
		if err != nil {
			return nil, err
		}
		changes = append(changes, "State set to "+c.State+".")
	}
	for _, l := range c.Add {
		if err := t.githubLabel(issue, l); err != nil {
			return nil, err
		}
		changes = append(changes, "Label added: "+l+".")
	}
	for _, l := range c.Remove {
		if err := t.do("remove_label", map[string]string{"id": issue, "label": l}); err != nil {
			return nil, err
		}
		changes = append(changes, "Label removed: "+l+".")
	}
	if c.Comment != "" {
		if err := t.do("comment", map[string]string{"id": issue, "body": c.Comment}); err != nil {
			return nil, err
		}
		changes = append(changes, "Comment added.")
	}
	return changes, nil
}

// genericUpdate changes a ticket in Gitea, Jira or Fossil. A tracker with only open and closed keeps the other three
// states as a mach:<state> label on an open ticket.
func (t *Tracker) genericUpdate(id string, c Change) ([]string, error) {
	issue := t.trackerID(id)
	var changes []string
	add := c.Add
	if c.State != "" {
		name := t.stateName(c.State)
		if err := t.do("state", map[string]string{"id": issue, "state": name}); err != nil {
			return nil, err
		}
		changes = append(changes, "State set to "+c.State+" ('"+name+"' in "+t.Provider+").")
		if tpl, err := t.template("add_label"); err == nil && tpl != nil && name == t.stateName("open") && c.State != "open" {
			add = append(append([]string(nil), add...), stateLabel+c.State)
		}
	}
	for _, l := range add {
		if err := t.do("add_label", map[string]string{"id": issue, "label": l}); err != nil {
			return nil, err
		}
		changes = append(changes, "Label added: "+l+".")
	}
	for _, l := range c.Remove {
		if err := t.do("remove_label", map[string]string{"id": issue, "label": l}); err != nil {
			return nil, err
		}
		changes = append(changes, "Label removed: "+l+".")
	}
	if c.Comment != "" {
		if err := t.do("comment", map[string]string{"id": issue, "body": c.Comment}); err != nil {
			return nil, err
		}
		changes = append(changes, "Comment added.")
	}
	return changes, nil
}

// keptHereWhy is why a ticket meant for GitHub was kept on this computer, by the kind of gh failure.
var keptHereWhy = map[string]string{
	"no_gh":     "the GitHub CLI (gh) is not installed on this computer",
	"auth":      "the GitHub CLI is not signed in to GitHub on this computer",
	"network":   "GitHub could not be reached",
	"refused":   "GitHub refused it (this account's permission, or a limit)",
	"not_found": "GitHub did not find this project's repository",
	"other":     "GitHub did not accept it",
}

// KeptHere says a ticket was filed on this computer instead of in its tracker, and why.
type KeptHere struct {
	Wanted string `json:"wanted"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

// Created is a ticket filed.
type Created struct {
	TicketID  string    `json:"ticket_id"`
	Provider  string    `json:"provider"`
	Path      string    `json:"path,omitzero"`
	TrackerID string    `json:"tracker_id,omitzero"`
	URL       string    `json:"url,omitzero"`
	KeptHere  *KeptHere `json:"kept_here,omitzero"`
	Note      string    `json:"note,omitzero"`
}

func (c Created) Words() string {
	if c.Note != "" {
		return c.Note
	}
	if c.URL != "" {
		return "Filed " + c.TicketID + ": " + c.URL
	}
	return "Filed " + c.TicketID + "."
}

// keptHere files the ticket on this computer when its tracker cannot take it, so nothing is lost and nothing waits.
// Every later view and update of it finds it here.
func (t *Tracker) keptHere(failure error, title, body string, labels []string, id string) (Created, error) {
	var kind, why string
	var tf *trackerFailed
	errors.As(failure, &tf)
	if t.Provider == "github" {
		switch {
		case tf != nil && tf.missing:
			kind = "no_gh"
		case tf != nil && tf.output != "":
			kind = ghFailureKind(tf.output)
		default:
			kind = ghFailureKind(failure.Error())
		}
		why = keptHereWhy[kind]
		if why == "" {
			why = keptHereWhy["other"]
		}
	} else {
		kind = "failed"
		if tf != nil && tf.missing {
			kind = "missing"
		}
		why = failure.Error()
		if r, ok := refusal.As(failure); ok {
			why = r.Message
		}
		why = strings.TrimRight(why, ".")
	}
	made, err := t.localCreate(title, body, labels, id)
	if err != nil {
		return Created{}, err
	}
	where := "a " + t.Provider + " ticket"
	if t.Provider == "github" {
		where = "a GitHub issue"
	}
	return Created{TicketID: made, Provider: "local", Path: t.localPath(made), KeptHere: &KeptHere{Wanted: t.Provider, Kind: kind, Reason: why},
		Note: "Filed on this computer as " + made + " in .factory/tickets/, not as " + where + ": " + why + ". MACH carries on with it here."}, nil
}

var (
	issueURLNumberRE = regexp.MustCompile(`/issues/(\d+)`)
	jiraLikeKeyRE    = regexp.MustCompile(`\b([A-Z][A-Z0-9]+-\d+)\b`)
	hashNumberRE     = regexp.MustCompile(`#(\d+)`)
	hexIDRE          = regexp.MustCompile(`\b([0-9a-f]{10,40})\b`)
	urlRE            = regexp.MustCompile(`https?://\S+`)
)

// Create files a ticket. id is MACH's own ID for it (AUTO-..., SCAN-...), "" to take the tracker's. When the
// tracker cannot take it, it is filed on this computer instead (Created.KeptHere says so).
func (t *Tracker) Create(title, body string, labels []string, id string) (Created, error) {
	if labels == nil {
		labels = []string{}
	}
	if t.Provider == "local" {
		made, err := t.localCreate(title, body, labels, id)
		if err != nil {
			return Created{}, err
		}
		return Created{TicketID: made, Provider: "local", Path: t.localPath(made)}, nil
	}
	unlabeled := labels
	out, err := func() (string, error) {
		argv, err := t.argv("create", map[string]string{"title": title, "body": body})
		if err != nil {
			return "", err
		}
		extra, err := t.template("create_label")
		if err != nil {
			return "", err
		}
		if extra != nil {
			if t.Provider == "github" {
				for _, l := range labels {
					if err := t.do("ensure_label", map[string]string{"label": l}); err != nil {
						return "", err
					}
				}
			}
			for _, l := range labels {
				for _, part := range extra {
					argv = append(argv, fill(part, map[string]string{"label": l}))
				}
			}
			unlabeled = nil
		}
		out, err := t.run(argv)
		return strings.TrimSpace(stripANSI(out)), err
	}()
	if err != nil {
		if _, ok := refusal.As(err); ok {
			return t.keptHere(err, title, body, labels, id)
		}
		return Created{}, err
	}
	var tracker string
	for _, re := range []*regexp.Regexp{issueURLNumberRE, jiraLikeKeyRE, hashNumberRE, hexIDRE} {
		if m := re.FindStringSubmatch(out); m != nil {
			tracker = m[1]
			break
		}
	}
	if tracker == "" {
		tail := out
		if r := []rune(out); len(r) > 200 {
			tail = string(r[len(r)-200:])
		}
		return Created{}, refusal.Newf("id-unreadable", "The ticket was created, but its ID could not be read from the tracker's output: %s", tail).
			Then("Find it in the tracker; do not file it again.")
	}
	url := urlRE.FindString(out)
	if tpl, _ := t.template("add_label"); tpl != nil {
		for _, l := range unlabeled {
			if err := t.do("add_label", map[string]string{"id": tracker, "label": l}); err != nil {
				return Created{}, err
			}
		}
	}
	if t.Provider == "github" && id == "" {
		// The issue number is the ticket: its inbox record carries the labels the stations read to decide how it is
		// treated, as a local ticket's front matter does, until it is next viewed.
		ticket := t.normalized(tracker, "github", title, body, labels, "open")
		ticket.URL, ticket.TrackerID = url, tracker
		if _, err := t.writeInbox(ticket, nil); err != nil {
			return Created{}, err
		}
	}
	made := id
	if made == "" {
		made = tracker
	}
	return Created{TicketID: made, Provider: t.Provider, TrackerID: tracker, URL: url}, nil
}

// holding is the tracker that holds this ticket. A ticket kept on this computer (a file in .factory/tickets/) is read
// and changed there whatever tickets.provider says.
func (t *Tracker) holding(id string) *Tracker {
	if t.Provider != "local" && isFile(t.localPath(id)) {
		return t.as("local")
	}
	return t
}

// Updated is what an update changed.
type Updated struct {
	TicketID string   `json:"ticket_id"`
	Provider string   `json:"provider"`
	Changes  []string `json:"changes"`
}

func (u Updated) Words() string { return u.TicketID + ": " + strings.Join(u.Changes, " ") }

// Update changes a ticket's state or labels, or adds a comment, in whichever tracker holds it.
func (t *Tracker) Update(id string, c Change) (Updated, error) {
	id, err := checkID(id)
	if err != nil {
		return Updated{}, err
	}
	if c.empty() {
		return Updated{}, refusal.New("nothing-to-change", "Nothing to change.").Then("Pass --state, --label, --remove-label or --comment.")
	}
	if c.State != "" && !contains(States, c.State) {
		return Updated{}, refusal.Newf("bad-state", "'%s' is not a ticket state.", c.State).Then("Use one of: " + strings.Join(States, ", ") + ".")
	}
	h := t.holding(id)
	var changes []string
	switch h.Provider {
	case "local":
		changes, err = h.localUpdate(id, c)
	case "github":
		changes, err = h.githubUpdate(id, c)
	default:
		changes, err = h.genericUpdate(id, c)
	}
	if err != nil {
		return Updated{}, err
	}
	if len(changes) == 0 {
		changes = []string{"Nothing changed; the ticket already matched."}
	}
	return Updated{TicketID: id, Provider: h.Provider, Changes: changes}, nil
}

// RawView is a ticket from a tracker MACH cannot read itself: its raw output, for the calling agent to normalise and
// hand to `save`.
type RawView struct {
	Status   string            `json:"status"` // "RAW"
	TicketID string            `json:"ticket_id"`
	Provider string            `json:"provider"`
	RawPath  string            `json:"raw_path"`
	Next     string            `json:"next"`
	Schema   map[string]string `json:"schema"`
}

func (r RawView) Words() string { return "The tracker's output is at " + r.RawPath + ". " + r.Next }

// View fetches a ticket and normalises it into its inbox record. For a tracker MACH cannot read itself it keeps the
// raw output and answers a RawView.
func (t *Tracker) View(id string) (any, error) {
	id, err := checkID(id)
	if err != nil {
		return nil, err
	}
	h := t.holding(id)
	var ticket *Ticket
	var raw string
	switch h.Provider {
	case "local":
		ticket, raw, err = h.localTicket(id)
	case "github":
		ticket, raw, err = h.githubTicket(id)
	default:
		argv, err := h.argv("view", map[string]string{"id": h.trackerID(id)})
		if err != nil {
			return nil, err
		}
		out, err := h.run(argv)
		if err != nil {
			return nil, err
		}
		path := h.inbox(id + ".raw")
		if err := writeText(path, stripANSI(out)); err != nil {
			return nil, err
		}
		return RawView{Status: "RAW", TicketID: id, Provider: h.Provider, RawPath: path,
			Next: "Read raw_path, normalize it, and pipe the JSON to: mach ticket save " + id,
			Schema: map[string]string{"title": "string", "body": "string", "labels": "[string]", "state": strings.Join(States, "|"),
				"url": "string (optional)", "epic": "string (optional)"}}, nil
	}
	if err != nil {
		return nil, err
	}
	if previous := h.readInbox(id); previous != nil {
		if ticket.Telemetry == nil {
			ticket.Telemetry = previous.Telemetry
		}
		if ticket.Fingerprint == "" {
			ticket.Fingerprint = previous.Fingerprint
		}
		if ticket.TrackerID == "" {
			ticket.TrackerID = previous.TrackerID
		}
	}
	path, err := h.writeInbox(ticket, &raw)
	if err != nil {
		return nil, err
	}
	return Viewed{Ticket: *ticket, InboxPath: path}, nil
}
