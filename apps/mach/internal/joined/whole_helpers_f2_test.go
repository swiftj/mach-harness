package joined_test

import (
	"context"
	"encoding/json/v2"
	"slices"
	"sync"
	"testing"

	"mach/internal/factory/decide/notify"
	"mach/internal/joined"
	"mach/internal/testkit"
	"mach/internal/tree"
)

// f2Notes records what decide's notifier would have sent: nothing leaves the test.
type f2Notes struct {
	mu    sync.Mutex
	posts []string
	shown [][]string
}

// f2Project is a 0.38.1 fixture on the whole command tree, with a stand-in supervisor machine (nothing is launched or
// started: every launch is refused) and a stand-in notify machine (every post and banner is only recorded).
func f2Project(t *testing.T, name string) (*testkit.Project, *f2Notes) {
	t.Helper()
	p := testkit.Fixture(t, name)
	notes := &f2Notes{}
	m := &machine{}
	n := notify.Machine{OS: "test", Name: func() (string, error) { return "test-machine", nil }, Now: p.Now, Env: func(string) string { return "" },
		Post: func(url string, _ []byte) (bool, string) {
			notes.mu.Lock()
			defer notes.mu.Unlock()
			notes.posts = append(notes.posts, url)
			return true, ""
		},
		Show: func(_ context.Context, argv []string) (bool, string) {
			notes.mu.Lock()
			defer notes.mu.Unlock()
			notes.shown = append(notes.shown, argv)
			return true, ""
		}}
	p.Root = tree.RootWith(joined.Options{Version: "test", System: m.system(), Notify: &n})
	for _, env := range []string{"ISSUE_PROVIDER", "MACH_EXECUTION_ID", "CLAUDECODE", "CLAUDE_PID"} {
		p.Env[env] = ""
	}
	t.Cleanup(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if len(m.launched) > 0 {
			t.Errorf("an execution was launched: %v", m.launched)
		}
	})
	return p, notes
}

// f2Option is one option of `decide --json`, with every field the Factory Floor reads (web/apps/factory-floor
// src/needs/model.ts readOption).
type f2Option struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Does        string   `json:"does"`
	Route       *string  `json:"route"`
	NeedsReason bool     `json:"needs_reason"`
	Recommended bool     `json:"recommended"`
	Do          bool     `json:"do"`
	Needs       []string `json:"needs"`
	Takes       []string `json:"takes"`
	Confirm     bool     `json:"confirm"`
	TakesOver   bool     `json:"takes_over"`
}

// f2Item is one waiting ticket of `decide --json`, with the fields the Floor and the run skill read.
type f2Item struct {
	TicketID       string         `json:"ticket_id"`
	State          string         `json:"state"`
	Situation      map[string]any `json:"situation"`
	ShowFirst      []string       `json:"show_first"`
	Options        []f2Option     `json:"options"`
	Needs          *string        `json:"needs"`
	DecideCommand  string         `json:"decide_command"`
	Warnings       []string       `json:"warnings"`
	Questions      []any          `json:"questions"`
	Recommendation struct {
		Basis string `json:"basis"`
	} `json:"recommendation"`
}

type f2Listing struct {
	Tickets []f2Item `json:"tickets"`
	Parked  []f2Item `json:"parked"`
}

// f2Decide is `decide --json` (all tickets, as the Floor runs it); item is the ticket's entry under tickets or parked.
func f2Decide(t *testing.T, p *testkit.Project, ticket string) f2Item {
	t.Helper()
	var l f2Listing
	p.Mach("decide").OK().Into(&l)
	for _, item := range append(l.Tickets, l.Parked...) {
		if item.TicketID == ticket {
			return item
		}
	}
	t.Fatalf("%s is not waiting for a person: %+v", ticket, l)
	return f2Item{}
}

func f2Keys(item f2Item) []string {
	var out []string
	for _, o := range item.Options {
		out = append(out, o.Key)
	}
	return out
}

func f2OptionOf(t *testing.T, item f2Item, key string) f2Option {
	t.Helper()
	i := slices.IndexFunc(item.Options, func(o f2Option) bool { return o.Key == key })
	if i < 0 {
		t.Fatalf("%s: %s is not on offer: %v", item.State, key, f2Keys(item))
	}
	return item.Options[i]
}

// f2Done is `decide do`'s answer, with every field the Factory Floor reads (apps/observer/internal/act ParseDecided)
// and the station's own answer.
type f2Done struct {
	TicketID       string   `json:"ticket_id"`
	Option         string   `json:"option"`
	Done           bool     `json:"done"`
	InConversation bool     `json:"in_conversation"`
	Now            string   `json:"now"`
	Command        string   `json:"command"`
	Why            string   `json:"why"`
	Note           string   `json:"note"`
	Supervisor     string   `json:"supervisor"`
	WhyNot         *string  `json:"why_not"`
	Unparked       *bool    `json:"unparked"`
	Warnings       []string `json:"warnings"`
	AlreadyDecided bool     `json:"already_decided"`
	By             *string  `json:"by"`
	Via            string   `json:"via"`
	AnswersFile    string   `json:"answers_file"`
	Station        *struct {
		Name    string         `json:"name"`
		Command string         `json:"command"`
		Answer  map[string]any `json:"answer"`
	} `json:"station"`
	TookOver *struct {
		Taken bool `json:"taken"`
	} `json:"took_over"`
}

// f2Do is `decide do <ticket> <option> ... --via=floor`, as the Factory Floor runs it (act.Decision.Argv).
func f2Do(t *testing.T, p *testkit.Project, ticket, option string, args ...string) f2Done {
	t.Helper()
	var d f2Done
	raw := map[string]any{}
	r := p.Mach(append(append([]string{"decide", "do", ticket, option, "--by=Dana Smith"}, args...), "--via=floor")...).OK()
	r.Into(&d)
	r.Into(&raw)
	// Each field the Floor reads is there, under its name.
	for _, key := range []string{"ticket_id", "option", "done", "now", "supervisor", "why_not", "unparked", "warnings", "by"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("decide do %s %s: no %q in %v", ticket, option, key, raw)
		}
	}
	if d.TicketID != ticket || d.Option != option || !d.Done || d.Via != "floor" || d.Now == "" || d.Supervisor != "none" ||
		d.By == nil || *d.By != "Dana Smith" || d.Warnings == nil {
		t.Errorf("decide do %s %s: %+v", ticket, option, d)
	}
	return d
}

// f2JSON reads a record of the project into a map.
func f2JSON(t *testing.T, p *testkit.Project, name string) map[string]any {
	t.Helper()
	m := map[string]any{}
	if err := json.Unmarshal([]byte(p.Read(name)), &m); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m
}
