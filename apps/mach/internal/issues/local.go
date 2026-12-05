package issues

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
)

// Local tickets are Markdown files in .factory/tickets/<id>.md: front matter (id, title, state, labels, created, and
// optionally epic, parent, goal, reporter), the body, and an activity log. The intent station writes them too.

var (
	frontRE      = regexp.MustCompile(`(?s)\A---\n(.*?)\n---\n?`)
	labelTokenRE = regexp.MustCompile(`"([^"]*)"|([^\s,\[\]"]+)`)
	titleLineRE  = regexp.MustCompile(`\A\s*# .*\n`)
)

// LocalPath is where a local ticket is kept.
func LocalPath(project, id string) string {
	return filepath.Join(store.In(project).Factory(), "tickets", id+".md")
}

func (t *Tracker) localPath(id string) string { return LocalPath(t.Project, id) }

func parseLabels(value string) []string {
	labels := []string{}
	for _, m := range labelTokenRE.FindAllStringSubmatch(value, -1) {
		if m[1] != "" {
			labels = append(labels, m[1])
		} else {
			labels = append(labels, m[2])
		}
	}
	return labels
}

func labelList(labels []string) string {
	quoted := make([]string, len(labels))
	for i, l := range labels {
		quoted[i] = jsonString(l)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// jsonString is s as a JSON string, as the front matter has always written titles and labels.
func jsonString(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}

// front is a ticket's front matter, keeping its order.
type front struct {
	keys   []string
	values map[string]string
}

func (f *front) get(key string) string { return f.values[key] }

func (f *front) set(key, value string) {
	if _, ok := f.values[key]; !ok {
		f.keys = append(f.keys, key)
	}
	f.values[key] = value
}

func (t *Tracker) readLocal(id string) (*front, string, error) {
	path := t.localPath(id)
	text, ok := readFile(path)
	if !ok || !isFile(path) {
		return nil, "", refusal.Newf("no-ticket", "No local ticket %s (%s does not exist).", id, path).Then("Check the ticket's ID with `mach ticket list --all`.")
	}
	m := frontRE.FindStringSubmatchIndex(text)
	if m == nil {
		return nil, "", refusal.Newf("ticket-unreadable", "%s has no YAML front matter (--- id, title, state, labels ---).", path).Then("Add the front matter, or file the ticket again.")
	}
	f := &front{values: map[string]string{}}
	for _, line := range strings.Split(text[m[2]:m[3]], "\n") {
		key, value, ok := strings.Cut(line, ":")
		if ok {
			f.set(strings.TrimSpace(key), strings.TrimSpace(value))
		}
	}
	return f, text[m[1]:], nil
}

func unquote(value string) string {
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		var s string
		if json.Unmarshal([]byte(value), &s) == nil {
			return s
		}
	}
	return strings.Trim(value, `'"`)
}

func (t *Tracker) localTicket(id string) (*Ticket, string, error) {
	f, rest, err := t.readLocal(id)
	if err != nil {
		return nil, "", err
	}
	raw, _ := readFile(t.localPath(id))
	body, _, _ := strings.Cut(rest, "\n## Activity Log")
	if loc := titleLineRE.FindStringIndex(body); loc != nil {
		body = body[loc[1]:]
	}
	title := unquote(f.get("title"))
	if title == "" {
		title = id
	}
	ticket := t.normalized(id, "local", title, body, parseLabels(f.get("labels")), f.get("state"))
	ticket.Epic, ticket.Parent, ticket.Goal, ticket.Reporter = unquote(f.get("epic")), unquote(f.get("parent")), unquote(f.get("goal")), unquote(f.get("reporter"))
	return ticket, raw, nil
}

func (t *Tracker) writeLocal(id string, f *front, rest string) error {
	var keys []string
	for _, k := range []string{"id", "title", "state", "labels", "created"} {
		if _, ok := f.values[k]; ok {
			keys = append(keys, k)
		}
	}
	for _, k := range f.keys {
		if !contains(keys, k) {
			keys = append(keys, k)
		}
	}
	var head []string
	for _, k := range keys {
		head = append(head, k+": "+f.values[k])
	}
	return store.WriteFile(t.localPath(id), []byte("---\n"+strings.Join(head, "\n")+"\n---\n"+rest), 0o644)
}

func (t *Tracker) localLog(rest, message string) string {
	if !strings.Contains(rest, "## Activity Log") {
		rest = strings.TrimRight(rest, "\n") + "\n\n## Activity Log\n"
	}
	lines := strings.Split(strings.TrimSpace(message), "\n")
	entry := "- " + t.stamp() + " " + lines[0]
	for _, line := range lines[1:] {
		entry += "\n  " + line
	}
	return strings.TrimRight(rest, "\n") + "\n" + entry + "\n"
}

// UsedNumbers is every number already taken for a prefix: open and closed tickets, tickets' folders, inbox records,
// finished tickets in the run log, and ticket branches (feature/<id>) in this clone or on a remote as last fetched. The
// branches matter on a fresh clone or a second machine, where none of the local records exist but the ticket's branch
// name is already in use.
func (t *Tracker) UsedNumbers(prefix string) []int {
	pattern := regexp.MustCompile(`\A` + regexp.QuoteMeta(prefix) + `-(\d+)\z`)
	var names []string
	glob := func(dir, suffix string, dirs bool) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			name := e.Name()
			if !strings.HasPrefix(name, prefix+"-") || e.IsDir() != dirs || !strings.HasSuffix(name, suffix) {
				continue
			}
			names = append(names, strings.TrimSuffix(name, suffix))
		}
	}
	glob(t.factory("tickets"), ".md", false)
	glob(t.factory("inbox"), ".json", false)
	glob(t.factory("worktrees"), "", true)
	type run struct {
		TicketID any `json:"ticket_id"`
	}
	runs, _, _ := store.Events[run](store.In(t.Project).Archive("runs.jsonl"))
	for _, r := range runs {
		if s, ok := r.TicketID.(string); ok {
			names = append(names, s)
		}
	}
	refs, _ := gitx.At(t.Project).Lines(t.ctx, "for-each-ref", "--format=%(refname)", "refs/heads/feature", "refs/remotes")
	for _, ref := range refs {
		if i := strings.LastIndex(ref, "/feature/"); i >= 0 {
			names = append(names, ref[i+len("/feature/"):])
		}
	}
	var numbers []int
	for _, name := range names {
		if m := pattern.FindStringSubmatch(name); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				numbers = append(numbers, n)
			}
		}
	}
	return numbers
}

// localCreate files a ticket on this computer, under id or the next local number.
func (t *Tracker) localCreate(title, body string, labels []string, id string) (string, error) {
	if id == "" {
		prefix := t.cfg.Tickets.LocalPrefix
		if prefix == "" {
			prefix = "LOCAL"
		}
		next := 0
		for _, n := range t.UsedNumbers(prefix) {
			next = max(next, n)
		}
		id = fmt.Sprintf("%s-%03d", prefix, next+1)
	} else if exists(t.localPath(id)) {
		return "", refusal.Newf("ticket-exists", "Local ticket %s already exists.", id).Then("View it with `mach ticket view " + id + "`.")
	}
	title = strings.Join(strings.Fields(title), " ")
	f := &front{values: map[string]string{}}
	f.set("id", id)
	f.set("title", jsonString(title))
	f.set("state", "open")
	f.set("labels", labelList(labels))
	f.set("created", t.stamp())
	body = strings.TrimSpace(body)
	if body != "" {
		body += "\n\n"
	}
	rest := "\n# " + title + "\n\n" + body + "## Activity Log\n\n- " + t.stamp() + " Created.\n"
	return id, t.writeLocal(id, f, rest)
}

// Change is what an update does to a ticket.
type Change struct {
	State   string // "" to leave it
	Add     []string
	Remove  []string
	Comment string
}

func (c Change) empty() bool {
	return c.State == "" && len(c.Add) == 0 && len(c.Remove) == 0 && c.Comment == ""
}

func (t *Tracker) localUpdate(id string, c Change) ([]string, error) {
	f, rest, err := t.readLocal(id)
	if err != nil {
		return nil, err
	}
	var changes []string
	if c.State != "" && f.get("state") != c.State {
		f.set("state", c.State)
		changes = append(changes, "State set to "+c.State+".")
	}
	labels := parseLabels(f.get("labels"))
	for _, l := range c.Add {
		if !contains(labels, l) {
			labels = append(labels, l)
			changes = append(changes, "Label added: "+l+".")
		}
	}
	for _, l := range c.Remove {
		for i, have := range labels {
			if have == l {
				labels = append(labels[:i], labels[i+1:]...)
				changes = append(changes, "Label removed: "+l+".")
				break
			}
		}
	}
	f.set("labels", labelList(labels))
	if len(changes) > 0 || c.Comment != "" {
		message := strings.Join(changes, " ")
		if c.Comment != "" {
			message = strings.TrimSpace(message + "\n" + strings.TrimSpace(c.Comment))
			changes = append(changes, "Comment added.")
		}
		if err := t.writeLocal(id, f, t.localLog(rest, message)); err != nil {
			return nil, err
		}
	}
	return changes, nil
}
