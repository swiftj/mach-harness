package decide

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/factory/decide/explain"
	"mach/internal/testkit"
)

const ticket = "LOCAL-001"

// parallel is the tests that made their first fixture: each runs alongside the others.
var parallel sync.Map

// fx is a project with this area's commands and stand-ins for the Factory's other parts. Stations are a stand-in that
// records each command and answers as the test says (0.38.1 test_mach_decide_do FakeStation), unless the test joins
// the real tree.
type fx struct {
	t        *testing.T
	p        *testkit.Project
	n        Needs
	steps    map[string]explain.Step
	calls    [][]string
	answers  map[string]any   // by "area verb": the station's answer
	refuse   map[string]error // by "area verb": the station refuses
	tookOff  []string
	going    *Going
	held     map[string]string
	ledger   []AnswersEntry
	released []string
}

func newFx(t *testing.T) *fx {
	t.Helper()
	if _, again := parallel.LoadOrStore(t, true); !again {
		t.Parallel()
	}
	f := &fx{t: t, p: testkit.New(t), steps: map[string]explain.Step{}, answers: map[string]any{}, refuse: map[string]error{}}
	f.n = Needs{
		NextStep: f.nextStep,
		Station: func(c *cli.Call, argv ...string) (any, error) {
			f.calls = append(f.calls, append([]string{}, argv...))
			key := strings.Join(argv[:2], " ")
			if err := f.refuse[key]; err != nil {
				return nil, err
			}
			if a, ok := f.answers[key]; ok {
				return a, nil
			}
			return map[string]any{"ok": true}, nil
		},
		TakeOver: func(c *cli.Call, id, by, via string, toFactory bool) (*TookOver, error) {
			f.tookOff = append(f.tookOff, id)
			step := "build"
			return &TookOver{Taken: true, Step: &step, Other: "Another worker had been handed the build step at 09:00 UTC: it stops at its next step.", Said: []string{}}, nil
		},
		CarryOn: func(c *cli.Call, id string, start bool) (*Going, error) {
			if f.going != nil {
				return f.going, nil
			}
			return &Going{Supervisor: "none", WhyNot: explain.Ptr("No Factory supervisor runs here.")}, nil
		},
		HeldBy: func(c *cli.Call, id string) string {
			if f.held == nil {
				return "a worker"
			}
			return f.held[id]
		},
		RecordAnswers: func(c *cli.Call, id string, e AnswersEntry) error {
			f.ledger = append(f.ledger, e)
			f.p.Record(".factory/intake/ledger.json", map[string]any{"decisions": map[string]any{"answers": map[string]any{id: e}}})
			return nil
		},
		ReleaseHold: func(c *cli.Call, id string, announce bool) (bool, error) {
			f.released = append(f.released, id)
			return true, nil
		},
	}
	f.p.Root = &cli.Command{Name: "mach", Sub: Commands(f.n)}
	return f
}

// rebuild puts the needs the test changed on the tree.
func (f *fx) rebuild() { f.p.Root = &cli.Command{Name: "mach", Sub: Commands(f.n)} }

// nextStep stands in for the belt: the next step a ticket's stage gives, as 0.38.1's next_step gives it for these
// records, unless the test set one.
func (f *fx) nextStep(c *cli.Call, id string) (explain.Step, error) {
	if s, ok := f.steps[id]; ok {
		s.TicketID = id
		return s, nil
	}
	var cell struct {
		Stage *string `json:"stage"`
	}
	data, err := os.ReadFile(f.p.Path(".factory", "worktrees", id, "cell.json"))
	if err != nil {
		return explain.Step{TicketID: id, Action: "stop", Stop: true, Needs: explain.Ptr("nothing"), Reason: id + " is finished."}, nil
	}
	_ = json.Unmarshal(data, &cell)
	stage := explain.Val(cell.Stage)
	stop := func(needs, reason string) explain.Step {
		return explain.Step{TicketID: id, Stage: cell.Stage, Action: "stop", Stop: true, Needs: &needs, Reason: reason}
	}
	switch stage {
	case "awaiting-human":
		return stop("human-approval", "The change waits for a person's approval."), nil
	case "approved":
		cfg := f.read(".factory/config.json")
		if strings.Contains(cfg, `"mode": "auto"`) || strings.Contains(cfg, `"mode":"auto"`) {
			return explain.Step{TicketID: id, Stage: cell.Stage, Action: "merge", Reason: "Merge it."}, nil
		}
		return stop("merge", "The settings keep merging for a person."), nil
	case "blocked", "sideways":
		return stop("person-to-take-over", "It stopped for a person."), nil
	case "spec-open":
		return explain.Step{TicketID: id, Stage: cell.Stage, Action: "groom", Reason: "Groom it."}, nil
	case "pr-open":
		return explain.Step{TicketID: id, Stage: cell.Stage, Action: "merge", Reason: "Check the pull request."}, nil
	}
	return explain.Step{TicketID: id, Stage: cell.Stage, Action: "build", Reason: "Build it."}, nil
}

func (f *fx) read(name string) string {
	data, _ := os.ReadFile(f.p.Path(name))
	return string(data)
}

// cell writes a ticket's cell.json with a Medium risk, as 0.38.1's tests did.
func (f *fx) cell(id string, fields map[string]any) {
	cell := map[string]any{"ticket_id": id, "risk": "Medium"}
	for k, v := range fields {
		cell[k] = v
	}
	f.p.Record(".factory/worktrees/"+id+"/cell.json", cell)
}

func (f *fx) write(id, name string, data any) {
	path := ".factory/worktrees/" + id + "/" + name
	if s, ok := data.(string); ok {
		f.p.Write(path, s)
		return
	}
	f.p.Record(path, data)
}

func (f *fx) lifecycle(id string, records ...map[string]any) {
	var lines []string
	for _, r := range records {
		r["at"] = "2026-11-16T10:00:00Z"
		data, _ := json.Marshal(r)
		lines = append(lines, string(data))
	}
	f.write(id, "lifecycle.jsonl", strings.Join(lines, "\n")+"\n")
}

func (f *fx) config(data map[string]any) { f.p.Record(".factory/config.json", data) }

// snapshot is every file of the project with its bytes' digest and time, to prove a command changed nothing.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	found := map[string]string{}
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || strings.HasSuffix(path, ".lock") || strings.Contains(path, string(filepath.Separator)+".git"+string(filepath.Separator)) {
			return nil
		}
		data, _ := os.ReadFile(path)
		sum := sha256.Sum256(data)
		found[path] = hex.EncodeToString(sum[:]) + info.ModTime().String()
		return nil
	})
	return found
}

// decide lists, proves nothing was changed, and holds every record to decide's rules.
func (f *fx) decide(args ...string) *Listing {
	f.t.Helper()
	before := snapshot(f.t, f.p.Dir)
	local := f.p.Exists(".factory/local")
	var l Listing
	f.p.Mach(append([]string{"decide"}, args...)...).OK().Into(&l)
	if after := snapshot(f.t, f.p.Dir); !mapsEqual(before, after) {
		f.t.Fatalf("decide changed a file")
	}
	if !local && f.p.Exists(".factory/local") {
		f.t.Fatalf("decide made .factory/local")
	}
	for _, item := range l.Tickets {
		checkRecord(f.t, item)
	}
	return &l
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// one is the one ticket listed: waiting, or at work when none is named.
func (f *fx) one(args ...string) *Ticket {
	f.t.Helper()
	l := f.decide(args...)
	all := append(append([]*Ticket{}, l.Tickets...), l.AtWork...)
	if len(all) != 1 {
		f.t.Fatalf("want one ticket, got %d: %+v", len(all), l)
	}
	return all[0]
}

// keys is the options' keys without Park (checkRecord holds it to its place).
func keys(item *Ticket) []string {
	var out []string
	for _, o := range item.Options {
		if o.Key != "park" {
			out = append(out, o.Key)
		}
	}
	return out
}

func routes(item *Ticket) []string {
	var out []string
	for _, o := range item.Options {
		if o.Key != "park" {
			out = append(out, explain.Val(o.Route))
		}
	}
	return out
}

func optionOf(item *Ticket, key string) *Option {
	for i := range item.Options {
		if item.Options[i].Key == key {
			return &item.Options[i]
		}
	}
	return nil
}

// checkRecord holds a record to decide's rules (0.38.1 test_mach_decide Base.check_record): at most three options
// that move the ticket on, then Park, never recommended, just before abandon; abandon never first nor recommended;
// at most one recommended; each label one to five words; each "does" one sentence.
func checkRecord(t *testing.T, item *Ticket) {
	t.Helper()
	var ks []string
	for _, o := range item.Options {
		ks = append(ks, o.Key)
	}
	if item.State == "parked" {
		if slices.Contains(ks, "park") || ks[0] != "unpark" {
			t.Errorf("%s: a parked ticket offers Unpark first and no Park: %v", item.TicketID, ks)
		}
	} else {
		at := slices.Index(ks, "park")
		want := len(ks) - 1
		if ks[len(ks)-1] == "abandon" {
			want = len(ks) - 2
		}
		if at != want || item.Options[at].Recommended {
			t.Errorf("%s: park comes just before abandon and is never recommended: %v", item.TicketID, ks)
		}
	}
	if len(ks) < 1 || len(ks) > 5 {
		t.Errorf("%s: %d options", item.TicketID, len(ks))
	}
	moving := 0
	recommended := 0
	for i, o := range item.Options {
		if o.Key != "abandon" && o.Key != "park" {
			moving++
		}
		if o.Recommended {
			recommended++
		}
		if o.Key == "abandon" && (i != len(item.Options)-1 || i == 0 || o.Recommended) {
			t.Errorf("%s: abandon comes last, never first nor recommended: %v", item.TicketID, ks)
		}
		if n := len(strings.Fields(o.Label)); n < 1 || n > 5 {
			t.Errorf("%s: label %q", item.TicketID, o.Label)
		}
		if !strings.HasSuffix(o.Does, ".") {
			t.Errorf("%s: %s does not end as a sentence: %q", item.TicketID, o.Key, o.Does)
		}
		if o.NeedsReason != strings.Contains(explain.Val(o.Route), "<why>") && o.Key != "answer" && o.Key != "amend" && o.Key != "accept" &&
			o.Key != "new" && o.Key != "after-release" && o.Key != "set-test-command" {
			t.Errorf("%s: %s needs_reason %v for route %q", item.TicketID, o.Key, o.NeedsReason, explain.Val(o.Route))
		}
		if o.Key == "approve" && o.Recommended {
			t.Errorf("%s: approving is never recommended", item.TicketID)
		}
		if o.Key == "abandon" && (!strings.Contains(o.Does, "deletes the ticket's work from this machine for good") || !strings.Contains(o.Does, "keeps no archive")) {
			t.Errorf("%s: abandon says what it deletes: %q", item.TicketID, o.Does)
		}
		wantTakes := []string{}
		if o.Key == "carry-on" || o.Key == "resolve-main" {
			wantTakes = []string{"guidance"}
		}
		if !slices.Equal(o.Takes, wantTakes) {
			t.Errorf("%s: %s takes %v", item.TicketID, o.Key, o.Takes)
		}
	}
	if moving > 3 {
		t.Errorf("%s: more than three options move it on: %v", item.TicketID, ks)
	}
	if recommended > 1 {
		t.Errorf("%s: more than one recommended", item.TicketID)
	}
	if item.DecideCommand != "/mach decide "+item.TicketID {
		t.Errorf("%s: decide_command %q", item.TicketID, item.DecideCommand)
	}
	for _, w := range item.Warnings {
		if !strings.HasSuffix(w, ".") {
			t.Errorf("%s: warning %q", item.TicketID, w)
		}
	}
	switch {
	case item.Options[0].Key == "carry-on":
		if !item.Options[0].Recommended {
			t.Errorf("%s: carrying a stopped ticket on is recommended", item.TicketID)
		}
	case item.Recommendation.Basis == "rule":
		if !item.Options[0].Recommended || item.Recommendation.Why == "" {
			t.Errorf("%s: a rule recommends the first option", item.TicketID)
		}
	default:
		if item.Recommendation.Basis != "judgement" {
			t.Errorf("%s: recommendation %+v", item.TicketID, item.Recommendation)
		}
	}
}

// refusedCode runs a command that must be refused under code and returns its message.
func (f *fx) refusedCode(code string, args ...string) string {
	f.t.Helper()
	msg, next := f.p.Mach(args...).Refused(code)
	return msg + " " + next
}

func (f *fx) do(args ...string) *Result {
	f.t.Helper()
	var r Result
	f.p.Mach(append([]string{"decide", "do"}, args...)...).OK().Into(&r)
	return &r
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05+00:00") }
