package intake

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/proc"
	"mach/internal/store"
	"mach/internal/testkit"
)

// 0.38.1's tests/test_mach_product_intake.py: slices handed over as GitHub issues, taken in, dispatched and followed.
//
// The stand-in for gh is this test binary itself, started by a small script testkit puts on PATH (piWorld): a model
// of one GitHub repository's issues, labels with their events, comments with their times, accounts with their roles
// and sub-issues, kept in a JSON file the test reads and changes. Nothing reaches the network.

func init() {
	if state := os.Getenv("MACH_PI_FAKE_STATE"); state != "" {
		os.Exit(piFakeMain(state, os.Args[1:]))
	}
}

const piRepo = "acme/app"

type piAccount struct {
	ID   int64  `json:"id"`
	Role string `json:"role"`
}

type piEvent struct {
	Event string `json:"event"`
	Label string `json:"label"`
	Login string `json:"login"`
	Type  string `json:"type"`
	At    string `json:"at"`
}

type piComment struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type piIssue struct {
	Number    int64       `json:"number"`
	Author    string      `json:"author"`
	State     string      `json:"state"`
	Title     string      `json:"title"`
	Body      string      `json:"body"`
	Labels    []string    `json:"labels"`
	UpdatedAt string      `json:"updated_at"`
	Events    []piEvent   `json:"events"`
	Comments  []piComment `json:"comments"`
	SubIssues []int64     `json:"sub_issues"`
}

type piGH struct {
	Me       string               `json:"me"`
	Accounts map[string]piAccount `json:"accounts"`
	Labels   []string             `json:"labels"`
	Issues   map[string]*piIssue  `json:"issues"`
	Next     int64                `json:"next"`
	NextID   int64                `json:"next_id"`
	Clock    int                  `json:"clock"`
	Fail     map[string]string    `json:"fail"` // a call whose joined arguments contain the key fails with the value as gh's words
	Calls    [][]string           `json:"calls"`
}

func (g *piGH) tick() string {
	g.Clock++
	return fmt.Sprintf("2026-11-17T%02d:%02d:%02dZ", 10+g.Clock/3600, (g.Clock/60)%60, g.Clock%60)
}

func (g *piGH) account(login string) piAccount {
	if a, ok := g.Accounts[login]; ok {
		return a
	}
	return piAccount{ID: 7777, Role: "read"}
}

func (g *piGH) comment(issue *piIssue, login, body string) {
	g.NextID++
	at := g.tick()
	issue.Comments = append(issue.Comments, piComment{ID: g.NextID, Login: login, Body: body, CreatedAt: at, UpdatedAt: at})
	issue.UpdatedAt = at
}

func (g *piGH) label(issue *piIssue, kind, name, by, userType string) {
	if kind == "labeled" && !slices.Contains(issue.Labels, name) {
		issue.Labels = append(issue.Labels, name)
	}
	if kind == "unlabeled" {
		issue.Labels = slices.DeleteFunc(issue.Labels, func(l string) bool { return l == name })
	}
	if userType == "" {
		userType = "User"
	}
	at := g.tick()
	issue.Events = append(issue.Events, piEvent{Event: kind, Label: name, Login: by, Type: userType, At: at})
	issue.UpdatedAt = at
}

func piLine(v any) string { data, _ := json.Marshal(v); return string(data) + "\n" }

func piFlag(args []string, name string) string {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func piFakeMain(path string, args []string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 99
	}
	var g piGH
	if err := json.Unmarshal(data, &g); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 99
	}
	g.Calls = append(g.Calls, args)
	out, errOut, code := g.answer(args)
	data, _ = json.Marshal(g)
	_ = os.WriteFile(path, data, 0o644)
	fmt.Fprint(os.Stdout, out)
	fmt.Fprint(os.Stderr, errOut)
	return code
}

var piAPIPath = regexp.MustCompile(`^repos/([^/]+/[^/]+)/(issues|collaborators)/([^/?]+)(?:/([a-z_]+))?`)

func (g *piGH) answer(args []string) (string, string, int) {
	joined := strings.Join(args, " ")
	for match, words := range g.Fail {
		if strings.Contains(joined, match) {
			return "", words + "\n", 1
		}
	}
	notFound := func() (string, string, int) { return "", "HTTP 404: Not Found\n", 1 }
	switch {
	case len(args) >= 2 && args[0] == "repo" && args[1] == "view":
		return piLine(map[string]string{"nameWithOwner": piRepo}), "", 0
	case len(args) >= 1 && args[0] == "api":
		return g.api(args)
	case len(args) >= 2 && args[0] == "label" && args[1] == "create":
		g.Labels = append(g.Labels, args[2])
		return "", "", 0
	case len(args) >= 2 && args[0] == "pr" && args[1] == "list":
		return "[]\n", "", 0
	case len(args) >= 2 && args[0] == "issue" && args[1] == "list":
		label, state := piFlag(args, "--label"), piFlag(args, "--state")
		list := []map[string]any{}
		keys := []int{}
		for k := range g.Issues {
			n, _ := strconv.Atoi(k)
			keys = append(keys, n)
		}
		slices.Sort(keys)
		for _, k := range keys {
			issue := g.Issues[strconv.Itoa(k)]
			if !slices.Contains(issue.Labels, label) || state == "open" && issue.State != "open" {
				continue
			}
			labels := []map[string]string{}
			for _, l := range issue.Labels {
				labels = append(labels, map[string]string{"name": l})
			}
			list = append(list, map[string]any{"number": issue.Number, "labels": labels, "updatedAt": issue.UpdatedAt, "body": issue.Body})
		}
		return piLine(list), "", 0
	case len(args) >= 3 && args[0] == "issue":
		issue := g.Issues[args[2]]
		if issue == nil {
			return notFound()
		}
		switch args[1] {
		case "view":
			if piFlag(args, "--json") == "comments" {
				comments := []map[string]string{}
				for _, c := range issue.Comments {
					comments = append(comments, map[string]string{"body": c.Body})
				}
				return piLine(map[string]any{"comments": comments}), "", 0
			}
			return piLine(map[string]any{"number": issue.Number, "url": "https://github.com/" + piRepo + "/issues/" + args[2]}), "", 0
		case "edit":
			if label := piFlag(args, "--add-label"); label != "" {
				if !slices.Contains(g.Labels, label) {
					return "", "could not add label: '" + label + "' not found\n", 1
				}
				g.label(issue, "labeled", label, g.Me, "")
			}
			if label := piFlag(args, "--remove-label"); label != "" {
				g.label(issue, "unlabeled", label, g.Me, "")
			}
			return "", "", 0
		case "comment":
			body, _ := os.ReadFile(piFlag(args, "--body-file"))
			g.comment(issue, g.Me, string(body))
			return "", "", 0
		case "close":
			issue.State = "closed"
			issue.UpdatedAt = g.tick()
			return "", "", 0
		}
	}
	return "", "unknown command\n", 1
}

func (g *piGH) api(args []string) (string, string, int) {
	var path string
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "-H", "--jq", "--method", "--input":
			i++
		case "--paginate":
		default:
			path = args[i]
		}
	}
	if path == "user" {
		return piLine(map[string]string{"login": g.Me}), "", 0
	}
	if piFlag(args, "--method") == "PATCH" {
		id, _ := strconv.ParseInt(path[strings.LastIndex(path, "/")+1:], 10, 64)
		data, _ := os.ReadFile(piFlag(args, "--input"))
		var payload struct {
			Body string `json:"body"`
		}
		_ = json.Unmarshal(data, &payload)
		for _, issue := range g.Issues {
			for i := range issue.Comments {
				if issue.Comments[i].ID == id {
					issue.Comments[i].Body, issue.Comments[i].UpdatedAt = payload.Body, g.tick()
					return "", "", 0
				}
			}
		}
		return "", "HTTP 404: Not Found\n", 1
	}
	m := piAPIPath.FindStringSubmatch(path)
	if m == nil {
		return "", "HTTP 404: Not Found\n", 1
	}
	if m[2] == "collaborators" {
		a := g.account(m[3])
		permission := map[string]string{"admin": "admin", "maintain": "write", "write": "write", "triage": "read", "read": "read"}[a.Role]
		return piLine(map[string]string{"permission": permission, "role_name": a.Role}), "", 0
	}
	issue := g.Issues[m[3]]
	if issue == nil {
		return "", "HTTP 404: Not Found\n", 1
	}
	var out strings.Builder
	switch m[4] {
	case "":
		if strings.Contains(piFlag(args, "--jq"), ".user.id") {
			a := g.account(issue.Author)
			return piLine(map[string]any{"id": a.ID, "login": issue.Author, "type": "User", "created_at": "2026-11-17T09:00:00Z", "state": issue.State,
				"title": issue.Title, "body": issue.Body}), "", 0
		}
		return piLine(map[string]any{"number": issue.Number, "state": issue.State, "title": issue.Title, "body": issue.Body, "labels": issue.Labels,
			"updated_at": issue.UpdatedAt}), "", 0
	case "events":
		for _, e := range issue.Events {
			out.WriteString(piLine(map[string]any{"event": e.Event, "label": e.Label, "login": e.Login, "id": g.account(e.Login).ID, "type": e.Type,
				"app": false, "at": e.At}))
		}
	case "comments":
		for _, c := range issue.Comments {
			out.WriteString(piLine(map[string]any{"comment_id": c.ID, "login": c.Login, "id": g.account(c.Login).ID, "type": "User", "app": false,
				"created_at": c.CreatedAt, "updated_at": c.UpdatedAt, "body": c.Body}))
		}
	case "sub_issues":
		for _, n := range issue.SubIssues {
			out.WriteString(piLine(map[string]int64{"number": n}))
		}
	}
	return out.String(), "", 0
}

// ---- the world: an engineer's project whose origin is acme/app, signed in to gh as erin-eng ----

type piWorld struct {
	t     *testing.T
	p     *testkit.Project
	state string
	n     *Needs
}

func newPIWorld(t *testing.T) *piWorld {
	t.Helper()
	p := testkit.New(t)
	p.Git("remote", "add", "origin", "git@github.com:"+piRepo+".git")
	p.Record(".factory/config.json", map[string]any{"tickets": map[string]any{"provider": "local"}, "factory": map[string]any{"max_parallel": 3}})
	p.Write(".gitignore", ".factory/\n")
	p.Commit("Ignore execution state")
	p.Env["MACH_EXECUTION_ID"] = ""
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w := &piWorld{t: t, p: p, state: filepath.Join(t.TempDir(), "gh.json")}
	w.save(&piGH{Me: "erin-eng", Accounts: map[string]piAccount{"ada-pm": {ID: 3001, Role: "write"}, "erin-eng": {ID: 3003, Role: "write"}},
		Labels: []string{"mach:project", "mach:epic", "mach:slice", "mach:ready", "mach:question", "mach:shipped"}, Issues: map[string]*piIssue{},
		Next: 1, NextID: 50000})
	p.Program("gh", "MACH_PI_FAKE_STATE="+proc.Quote(w.state)+" exec "+proc.Quote(exe)+` "$@"`)
	w.n = piNeeds(p)
	p.Root = tree(w.n)
	return w
}

// piNeeds is standIns with the intent station's open and finalize (a ticket's folder and a cell at spec-ready), and the
// routing sheet's next step: a ticket waiting for a person stops; any other plans.
func piNeeds(p *testkit.Project) *Needs {
	n := standIns()
	n.NextStep = func(_ context.Context, project, ticket string, _ bool) Step {
		var cell struct {
			Stage string `json:"stage"`
		}
		_ = store.Read(store.In(project).Ticket(ticket, "cell.json"), &cell)
		if cell.Stage == "awaiting-human" {
			return Step{Action: "stop", Stop: true, Needs: "human", Stage: cell.Stage}
		}
		return Step{Action: "plan", Stage: cell.Stage}
	}
	n.OpenTicket = func(_ *cli.Call, ticket, title, branch string) (string, string, error) {
		dir := store.In(p.Dir).Ticket(ticket)
		if !isFile(filepath.Join(dir, "cell.json")) {
			p.Record(".factory/worktrees/"+ticket+"/cell.json", map[string]any{"ticket_id": ticket, "title": title, "mode": "interactive", "stage": "interview",
				"isolation": "worktree", "branch": "feature/" + ticket, "slice_id": nil, "spec_path": nil, "risk": "Medium", "app_type": nil,
				"contracts": []string{}, "created_at": "2026-12-04T09:00:00+00:00"})
		}
		return filepath.Join(dir, "repo"), filepath.Join(dir, "intent.md"), nil
	}
	n.Finalize = func(_ *cli.Call, ticket, spec, from string) error {
		path := store.In(p.Dir).Ticket(ticket, "cell.json")
		var cell map[string]any
		if err := store.Read(path, &cell); err != nil {
			return err
		}
		cell["stage"] = "spec-ready"
		delete(cell, "spec_question")
		return store.Write(path, cell)
	}
	return n
}

func (w *piWorld) load() *piGH {
	w.t.Helper()
	data, err := os.ReadFile(w.state)
	var g piGH
	if err != nil || json.Unmarshal(data, &g) != nil {
		w.t.Fatalf("the stand-in gh's state cannot be read: %v", err)
	}
	return &g
}

func (w *piWorld) save(g *piGH) {
	w.t.Helper()
	data, err := json.Marshal(g)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(w.state, data, 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// gh changes the stand-in's GitHub.
func (w *piWorld) gh(change func(g *piGH)) {
	w.t.Helper()
	g := w.load()
	change(g)
	w.save(g)
}

func (w *piWorld) issue(n int) *piIssue { return w.load().Issues[strconv.Itoa(n)] }

func (w *piWorld) labels(n int) []string {
	l := slices.Clone(w.issue(n).Labels)
	slices.Sort(l)
	return l
}

func (w *piWorld) comments(n int) []string {
	var out []string
	for _, c := range w.issue(n).Comments {
		out = append(out, c.Body)
	}
	return out
}

func (w *piWorld) calls() int { return len(w.load().Calls) }

func (w *piWorld) callsSince(n int) [][]string { return w.load().Calls[n:] }

func (g *piGH) newIssue(title, body string, labels ...string) *piIssue {
	n := g.Next
	g.Next++
	for _, l := range labels {
		if !slices.Contains(g.Labels, l) {
			g.Labels = append(g.Labels, l)
		}
	}
	i := &piIssue{Number: n, Author: "ada-pm", State: "open", Title: title, Body: body, Labels: slices.Clone(labels), Events: []piEvent{},
		Comments: []piComment{}, SubIssues: []int64{}, UpdatedAt: g.tick()}
	g.Issues[strconv.FormatInt(n, 10)] = i
	return i
}

func piMust(s string, err error) string {
	if err != nil {
		panic(err)
	}
	return s
}

// epic is an epic issue as Product Studio writes it.
func (w *piWorld) epic() int {
	var n int
	w.gh(func(g *piGH) {
		n = int(g.newIssue("Team membership", piMust(rules.EpicIssueBody("EPIC-001", []string{"Only invited people can join"}, nil, false)), "mach:epic").Number)
	})
	return n
}

func (w *piWorld) epicNumber() int {
	for _, i := range w.load().Issues {
		if slices.Contains(i.Labels, "mach:epic") {
			return int(i.Number)
		}
	}
	return w.epic()
}

// piWhy and piSpec are a slice's why and spec that pass the intent station's gates; extra is added to the spec.
func (w *piWorld) why(slice string) string {
	return strings.ReplaceAll(fixtureText(w.t, "SLICE-001", "why.md"), "SLICE-001", slice)
}

func (w *piWorld) spec(slice, extra string) string {
	return strings.ReplaceAll(fixtureText(w.t, "SLICE-001", "spec.md"), "SLICE-001", slice) + extra
}

type piReady struct {
	epic     int
	depends  []int
	revision int
	by       string
	extra    string
	follows  int
	number   int // the issue to mark ready again; 0 makes a new one
	spec     string
}

// ready is Product Studio's `slice ready`: the issue (made or replaced whole), the approval comment, then mach:ready.
func (w *piWorld) ready(slice string, o piReady) int {
	w.t.Helper()
	if o.epic == 0 {
		o.epic = w.epicNumber()
	}
	if o.revision == 0 {
		o.revision = 1
	}
	if o.by == "" {
		o.by = "ada-pm"
	}
	why, spec := w.why(slice), w.spec(slice, o.extra)
	if o.spec != "" {
		spec = o.spec
	}
	body := piMust(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: slice, Revision: o.revision, Epic: o.epic, Depends: o.depends, Why: why, Spec: spec,
		Follows: o.follows}))
	approval := piMust(rules.ApprovalComment(rules.ApprovalFields{SliceID: slice, Revision: o.revision, Login: o.by, SpecSHA256: rules.SHA256Hex(spec),
		WhySHA256: rules.SHA256Hex(why)}))
	var n int
	w.gh(func(g *piGH) {
		var issue *piIssue
		if o.number == 0 {
			issue = g.newIssue("Invite a teammate", body, "mach:slice")
			g.label(issue, "labeled", "mach:slice", o.by, "")
			epic := g.Issues[strconv.Itoa(o.epic)]
			epic.SubIssues = append(epic.SubIssues, issue.Number)
		} else {
			issue = g.Issues[strconv.Itoa(o.number)]
			issue.Body = body
		}
		g.comment(issue, o.by, approval)
		g.label(issue, "labeled", "mach:ready", o.by, "")
		n = int(issue.Number)
	})
	return n
}

// change edits an issue as a person would on GitHub.
func (w *piWorld) change(n int, edit func(i *piIssue)) {
	w.gh(func(g *piGH) {
		i := g.Issues[strconv.Itoa(n)]
		edit(i)
		i.UpdatedAt = g.tick()
	})
}

// ---- the Factory's commands ----

func (w *piWorld) intake(args ...string) Report {
	w.t.Helper()
	var rep Report
	w.p.Mach(append([]string{"product", "intake"}, args...)...).OK().Into(&rep)
	return rep
}

func (w *piWorld) dispatch(args ...string) DispatchResult {
	w.t.Helper()
	var res DispatchResult
	w.p.Mach(append([]string{"product", "dispatch"}, args...)...).OK().Into(&res)
	return res
}

func (w *piWorld) plan() *Plan {
	w.t.Helper()
	var plan Plan
	w.p.Mach("product", "plan").OK().Into(&plan)
	return &plan
}

// refused runs a product command that must be refused, and returns its message.
func (w *piWorld) refused(args ...string) string {
	w.t.Helper()
	ran := w.p.Mach(append([]string{"product"}, args...)...)
	if ran.Code != 1 {
		w.t.Fatalf("wanted a refusal of %v; it ended with %d\n%s%s", args, ran.Code, ran.Stdout, ran.Stderr)
	}
	return ran.Stdout + ran.Stderr
}

func (w *piWorld) ledger() map[string]any {
	w.t.Helper()
	var led map[string]any
	if err := json.Unmarshal([]byte(w.p.Read(".factory/intake/ledger.json")), &led); err != nil {
		w.t.Fatal(err)
	}
	return led
}

func (w *piWorld) entry(slice string) map[string]any {
	slices, _ := w.ledger()["slices"].(map[string]any)
	e, _ := slices[slice].(map[string]any)
	return e
}

type piEventRec struct {
	Seq      int            `json:"seq"`
	Type     string         `json:"type"`
	Issue    *int           `json:"issue"`
	SliceID  *string        `json:"slice_id"`
	TicketID *string        `json:"ticket_id"`
	Data     map[string]any `json:"data"`
}

func (w *piWorld) events() []piEventRec {
	w.t.Helper()
	var out struct {
		Events []piEventRec `json:"events"`
	}
	w.p.Mach("product", "events").OK().Into(&out)
	return out.Events
}

func (w *piWorld) eventTypes() []string {
	var types []string
	for _, e := range w.events() {
		types = append(types, e.Type)
	}
	return types
}

func (w *piWorld) cell(ticket string) map[string]any {
	w.t.Helper()
	var cell map[string]any
	if err := json.Unmarshal([]byte(w.p.Read(".factory/worktrees/"+ticket+"/cell.json")), &cell); err != nil {
		w.t.Fatal(err)
	}
	return cell
}

func (w *piWorld) setCell(ticket string, changes map[string]any) {
	w.t.Helper()
	cell := w.cell(ticket)
	for k, v := range changes {
		cell[k] = v
	}
	w.p.Record(".factory/worktrees/"+ticket+"/cell.json", cell)
}

// integrate is the line finishing a ticket for real: a commit on the integration branch, and the cell merged with it.
func (w *piWorld) integrate(ticket string) string {
	w.p.Write("t"+ticket+".py", "print('built')\n")
	commit := w.p.Commit("Merge feature/" + ticket)
	w.setCell(ticket, map[string]any{"stage": "merged", "merged": map[string]any{"commit": commit, "landed_commit": commit, "method": "local"}})
	return commit
}

// cleanUp is what the cleanup station leaves: a run record and no ticket folder.
func (w *piWorld) cleanUp(ticket, outcome string) {
	w.t.Helper()
	rec := map[string]any{"ticket_id": ticket, "outcome": outcome, "archive": nil}
	if merged, ok := w.cell(ticket)["merged"].(map[string]any); ok {
		rec["integration"] = map[string]any{"merge_commit": merged["commit"], "landed_commit": merged["landed_commit"], "approved_commit": nil}
	}
	line, _ := json.Marshal(rec)
	path := w.p.Path(".factory", "archive", "runs.jsonl")
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		w.t.Fatal(err)
	}
	_, _ = f.Write(append(line, '\n'))
	_ = f.Close()
	if err := os.RemoveAll(w.p.Path(".factory", "worktrees", ticket)); err != nil {
		w.t.Fatal(err)
	}
}

func piPtrInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func piStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ---- IssueIntakeTest ----

func TestAReadyIssueIsTakenInAsItsOwnTicket(t *testing.T) {
	w := newPIWorld(t)
	epic := w.epic()
	number := w.ready("SLICE-001", piReady{epic: epic})
	before := w.p.Git("status", "--porcelain") + w.p.Git("rev-parse", "HEAD")
	var status ProductStatus
	w.p.Mach("product", "status").OK().Into(&status)
	if len(status.Slices) != 1 || status.Slices[0].SliceID != "SLICE-001" || piPtrInt(status.Slices[0].Issue) != number || status.Slices[0].Status != "new" ||
		len(status.NotAccepted) != 0 {
		t.Fatalf("%+v", status.Discovered)
	}
	dry := w.intake("--dry-run")
	if len(dry.Created) != 1 || piStr(dry.Created[0].TicketID) != strconv.Itoa(number) || piPtrInt(dry.Created[0].Issue) != number {
		t.Fatalf("%+v", dry.Created)
	}
	if w.p.Exists(".factory/intake") {
		t.Fatal("looking changed something")
	}
	calls := w.calls()
	taken := w.intake()
	if len(taken.Created) != 1 || piStr(taken.Created[0].TicketID) != strconv.Itoa(number) || taken.Created[0].Adopted == nil || *taken.Created[0].Adopted ||
		taken.FactoryStarted {
		t.Fatalf("%+v", taken)
	}
	if w.p.Exists(".factory/tickets") {
		t.Fatal("the issue is the ticket: nothing is filed")
	}
	e := w.entry("SLICE-001")
	if e["ticket_id"] != strconv.Itoa(number) || e["issue"] != float64(number) || e["repository"] != piRepo || e["source"] != "github" ||
		e["revision"] != float64(1) || e["approved_by"] != "ada-pm" {
		t.Fatalf("%v", e)
	}
	if ep := e["epic"].(map[string]any); ep["epic_id"] != "EPIC-001" || ep["issue"] != float64(epic) || ep["title"] != "Team membership" {
		t.Fatalf("%v", ep)
	}
	if _, ok := w.ledger()["intakes"].(map[string]any)[fmt.Sprintf("github:%s#%d@r1", piRepo, number)]; !ok {
		t.Fatalf("%v", w.ledger()["intakes"])
	}
	if got := w.p.Read(e["stored"].(string) + "/spec.md"); got != w.spec("SLICE-001", "") {
		t.Fatal("the received spec is not the approved one")
	}
	if got := w.eventTypes(); !slices.Equal(got, []string{"intake.validated", "slice.materialized", "dependency.resolved"}) {
		t.Fatalf("%v", got)
	}
	// Nothing else: no cell, no branch, no change to the checkout, no write to GitHub.
	if w.p.Exists(".factory/worktrees") || strings.TrimSpace(w.p.Git("branch", "--list")) != "* main" ||
		w.p.Git("status", "--porcelain")+w.p.Git("rev-parse", "HEAD") != before {
		t.Fatal("intake changed more than its ledger")
	}
	shapes := map[string]bool{}
	for _, c := range w.callsSince(calls) {
		if c[0] != "api" && !(c[0] == "repo" && c[1] == "view") && !(c[0] == "issue" && c[1] == "list") {
			t.Errorf("not a read: %v", c)
		}
		if piFlag(c, "--method") != "" {
			t.Errorf("a write: %v", c)
		}
		if c[0] == "api" {
			for _, a := range c {
				if strings.HasPrefix(a, "repos/") {
					shapes["api "+strings.TrimPrefix(strings.Split(a, "?")[0], "repos/"+piRepo+"/")] = true
				}
			}
		} else {
			shapes[c[0]+" "+c[1]] = true
		}
		if c[0] == "issue" && c[1] == "list" && (piFlag(c, "--repo") != piRepo || piFlag(c, "--state") != "open" || piFlag(c, "--limit") != "200") {
			t.Errorf("%v", c)
		}
	}
	for _, want := range []string{"repo view", "issue list", fmt.Sprintf("api issues/%d", number), fmt.Sprintf("api issues/%d/events", number),
		fmt.Sprintf("api issues/%d/comments", number), "api collaborators/ada-pm/permission", fmt.Sprintf("api issues/%d", epic),
		fmt.Sprintf("api issues/%d/sub_issues", epic)} {
		if !shapes[want] {
			t.Errorf("no %s among %v", want, shapes)
		}
	}
}

func TestRepeatedIntakeTakesNothingTwiceAndDoesNotCheckAnUnchangedIssueAgain(t *testing.T) {
	w := newPIWorld(t)
	w.ready("SLICE-001", piReady{})
	w.intake()
	before, events, calls := w.ledger(), w.events(), w.calls()
	for range 3 {
		again := w.intake()
		if len(again.Created) != 0 || len(again.Updated) != 0 || !slices.Equal(again.Unchanged, []string{"SLICE-001"}) {
			t.Fatalf("%+v", again)
		}
	}
	if len(w.events()) != len(events) {
		t.Fatal("an unchanged intake wrote events")
	}
	after := w.ledger()
	for _, led := range []map[string]any{before, after} {
		delete(led, "checked")
		delete(led["source"].(map[string]any), "at")
	}
	a, _ := json.Marshal(before, json.Deterministic(true))
	b, _ := json.Marshal(after, json.Deterministic(true))
	if string(a) != string(b) {
		t.Fatalf("the ledger changed:\n%s\n%s", a, b)
	}
	for _, c := range w.callsSince(calls) {
		if strings.Contains(strings.Join(c, " "), "/events") {
			t.Fatalf("an unchanged issue was checked again: %v", c)
		}
	}
}

func TestSeveralIssuesAndAnIssueNumberNamesTheTicket(t *testing.T) {
	w := newPIWorld(t)
	epic := w.epic()
	first, second := w.ready("SLICE-001", piReady{epic: epic}), w.ready("SLICE-002", piReady{epic: epic})
	taken := w.intake()
	if len(taken.Created) != 2 || piStr(taken.Created[0].TicketID) != strconv.Itoa(first) || taken.Created[1].SliceID != "SLICE-002" ||
		piStr(taken.Created[1].TicketID) != strconv.Itoa(second) {
		t.Fatalf("%+v", taken.Created)
	}
	if got := w.plan().Dispatchable; !slices.Equal(got, []string{"SLICE-001", "SLICE-002"}) {
		t.Fatalf("%v", got)
	}
}

// An Enterprise Managed User's login ends in an underscore and the enterprise's short code: the approval and the
// Factory's checks take it.
func TestAnEnterpriseManagedAccountMarksASliceReadyAndTheFactoryAcceptsIt(t *testing.T) {
	w := newPIWorld(t)
	w.gh(func(g *piGH) {
		g.Me = "erin-eng_cof"
		g.Accounts["CGR273_cof"] = piAccount{ID: 4001, Role: "write"}
	})
	number := w.ready("SLICE-001", piReady{by: "CGR273_cof"})
	taken := w.intake()
	if len(taken.Created) != 1 || piStr(taken.Created[0].TicketID) != strconv.Itoa(number) || len(taken.NotAccepted) != 0 {
		t.Fatalf("%+v", taken)
	}
	if w.entry("SLICE-001")["approved_by"] != "CGR273_cof" {
		t.Fatalf("%v", w.entry("SLICE-001"))
	}
}

// ---- AcceptanceTest: only an issue that passes every check is taken in; anything else is listed with its reason ----

func TestAnIssueThatFailsACheckIsListedWithItsReasonAndNotTakenIn(t *testing.T) {
	cases := []struct {
		name   string
		setUp  func(w *piWorld) int
		reason string
	}{
		{"a body edited after approval", func(w *piWorld) int {
			n := w.ready("SLICE-001", piReady{})
			w.change(n, func(i *piIssue) { i.Body = strings.Replace(i.Body, "Workspace admin", "Anyone", 1) })
			return n
		}, "its body was changed after it was approved"},
		{"marked ready by an account without the role", func(w *piWorld) int {
			w.gh(func(g *piGH) { g.Accounts["rae-reader"] = piAccount{ID: 3009, Role: "read"} })
			return w.ready("SLICE-001", piReady{by: "rae-reader"})
		}, "without the triage, write, maintain or admin role"},
		{"marked ready by an automated account", func(w *piWorld) int {
			n := w.ready("SLICE-001", piReady{})
			w.gh(func(g *piGH) {
				i := g.Issues[strconv.Itoa(n)]
				g.label(i, "unlabeled", "mach:ready", "ada-pm", "")
				g.label(i, "labeled", "mach:ready", "ada-pm", "Bot")
			})
			return n
		}, "automated account"},
		{"the last ready label decides who marked it", func(w *piWorld) int {
			n := w.ready("SLICE-001", piReady{})
			w.gh(func(g *piGH) {
				g.Accounts["ben-pm"] = piAccount{ID: 3002, Role: "write"}
				i := g.Issues[strconv.Itoa(n)]
				g.label(i, "unlabeled", "mach:ready", "ada-pm", "")
				g.label(i, "labeled", "mach:ready", "ben-pm", "") // Ben marked it ready again, but the approval is Ada's
			})
			return n
		}, "no approval comment for this revision by the account that marked it ready"},
		{"an edited approval comment", func(w *piWorld) int {
			n := w.ready("SLICE-001", piReady{})
			w.change(n, func(i *piIssue) { i.Comments[0].UpdatedAt = "2026-11-18T09:00:00Z" })
			return n
		}, "the approval comment was edited after it was written"},
		{"an approval of other text", func(w *piWorld) int {
			n := w.ready("SLICE-001", piReady{})
			other := piMust(rules.ApprovalComment(rules.ApprovalFields{SliceID: "SLICE-001", Revision: 1, Login: "ada-pm", SpecSHA256: strings.Repeat("0", 64),
				WhySHA256: strings.Repeat("1", 64)}))
			w.change(n, func(i *piIssue) { i.Comments[0].Body = other })
			return n
		}, "no approval comment for this revision"},
		{"a spec that fails the intent gates", func(w *piWorld) int {
			return w.ready("SLICE-001", piReady{spec: strings.Replace(w.spec("SLICE-001", ""), "## Invariants", "## Invariant notes", 1)})
		}, "does not pass the intent station's gates"},
		{"an epic not written by Product Studio", func(w *piWorld) int {
			var epic int
			w.gh(func(g *piGH) { epic = int(g.newIssue("Somebody's epic", "Just text", "mach:epic").Number) })
			return w.ready("SLICE-001", piReady{epic: epic})
		}, "is not an epic written by MACH Product Studio"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newPIWorld(t)
			number := c.setUp(w)
			taken := w.intake()
			var found []NotAccepted
			for _, na := range taken.NotAccepted {
				if piPtrInt(na.Issue) == number {
					found = append(found, na)
				}
			}
			if len(taken.Created) != 0 || len(found) != 1 || !strings.Contains(found[0].Reason, c.reason) {
				t.Fatalf("%+v", taken)
			}
			if w.entry("SLICE-001") != nil {
				t.Fatal("a slice not accepted is in the ledger")
			}
		})
	}
}

func TestTheTriageRoleCounts(t *testing.T) {
	w := newPIWorld(t)
	w.gh(func(g *piGH) { g.Accounts["tess-triage"] = piAccount{ID: 3010, Role: "triage"} })
	w.ready("SLICE-001", piReady{by: "tess-triage"})
	if taken := w.intake(); len(taken.Created) != 1 {
		t.Fatalf("%+v", taken)
	}
}

func TestEachRefusalIsSaidOnceAndAGoodSliceStillGoesIn(t *testing.T) {
	w := newPIWorld(t)
	epic := w.epic()
	bad := w.ready("SLICE-001", piReady{epic: epic})
	w.change(bad, func(i *piIssue) { i.Body += "\nEdited.\n" })
	good := w.ready("SLICE-002", piReady{epic: epic})
	taken := w.intake()
	if len(taken.Created) != 1 || piStr(taken.Created[0].TicketID) != strconv.Itoa(good) {
		t.Fatalf("%+v", taken)
	}
	refusedEvents := func() []piEventRec {
		var out []piEventRec
		for _, e := range w.events() {
			if e.Type == "intake.refused" {
				out = append(out, e)
			}
		}
		return out
	}
	if r := refusedEvents(); len(r) != 1 || piPtrInt(r[0].Issue) != bad || piStr(r[0].SliceID) != "SLICE-001" {
		t.Fatalf("%+v", r)
	}
	w.intake()
	if len(refusedEvents()) != 1 {
		t.Fatal("a refusal was said twice")
	}
	var status ProductStatus
	w.p.Mach("product", "status").OK().Into(&status)
	if len(status.NotAccepted) == 0 || piPtrInt(status.NotAccepted[0].Issue) != bad {
		t.Fatalf("%+v", status.NotAccepted)
	}
}

func TestGitHubOutOfReachKeepsWhatWasTakenIn(t *testing.T) {
	w := newPIWorld(t)
	number := w.ready("SLICE-001", piReady{})
	w.intake()
	w.gh(func(g *piGH) { g.Fail = map[string]string{"": "error connecting to api.github.com"} })
	taken := w.intake()
	if !strings.Contains(strings.Join(taken.Notes, " "), "GitHub could not be read (network)") {
		t.Fatalf("%v", taken.Notes)
	}
	row := w.plan().Row("SLICE-001")
	if row.State != "ready" || piStr(row.TicketID) != strconv.Itoa(number) {
		t.Fatalf("%+v", row)
	}
}

// ---- StatusTest: what the Factory says on a slice's issue ----

func TestAStatusWriteIsRecordedBeforeItIsTriedAndRetried(t *testing.T) {
	w := newPIWorld(t)
	number := w.ready("SLICE-001", piReady{})
	w.intake()
	w.gh(func(g *piGH) { g.Fail = map[string]string{"issue edit": "error connecting to api.github.com"} })
	sent := w.dispatch("SLICE-001")
	if len(sent.IssueStatus) != 1 || sent.IssueStatus["pending"] != 1 {
		t.Fatalf("%+v", sent)
	}
	status := w.ledger()["status"].(map[string]any)
	if len(status) != 1 {
		t.Fatalf("%v", status)
	}
	for _, v := range status {
		write := v.(map[string]any)
		if write["moment"] != "building" || write["state"] != "pending" || write["kind"] != "network" || write["attempts"] != float64(1) {
			t.Fatalf("%v", write)
		}
	}
	if !w.p.Exists(".factory/worktrees/" + strconv.Itoa(number) + "/cell.json") {
		t.Fatal("the line was held up")
	}
	w.gh(func(g *piGH) { g.Fail = nil })
	w.intake()
	for _, v := range w.ledger()["status"].(map[string]any) {
		if v.(map[string]any)["state"] != "done" {
			t.Fatalf("%v", w.ledger()["status"])
		}
	}
	if !slices.Contains(w.labels(number), "mach:building") {
		t.Fatalf("%v", w.labels(number))
	}
}

func TestShippedClosesTheIssueOnceTheMergeIsOnTheBranch(t *testing.T) {
	w := newPIWorld(t)
	number := w.ready("SLICE-001", piReady{})
	ticket := strconv.Itoa(number)
	w.intake()
	w.dispatch("SLICE-001")
	w.setCell(ticket, map[string]any{"stage": "approved"})
	w.intake()
	if w.issue(number).State != "open" {
		t.Fatal("approved is not shipped")
	}
	w.integrate(ticket)
	w.intake()
	if w.issue(number).State != "closed" || !slices.Equal(w.labels(number), []string{"mach:shipped", "mach:slice"}) {
		t.Fatalf("%s %v", w.issue(number).State, w.labels(number))
	}
	comments := w.comments(number)
	if !strings.HasPrefix(comments[len(comments)-1], "SLICE-001 revision 1 is merged into the integration branch.") {
		t.Fatalf("%q", comments[len(comments)-1])
	}
	w.intake()
	if len(w.comments(number)) != 4 { // once each: the approval, the claim, building, shipped
		t.Fatalf("%q", w.comments(number))
	}
}

func TestStatusCommentsOffStopsCommentsNotLabels(t *testing.T) {
	w := newPIWorld(t)
	w.p.Record(".factory/config.json", map[string]any{"tickets": map[string]any{"provider": "local", "github": map[string]any{"status_comments": false}}})
	number := w.ready("SLICE-001", piReady{})
	w.intake()
	w.dispatch("SLICE-001")
	// The claim is posted all the same: it is how Factories keep out of each other's way, not a status note.
	if !slices.Equal(w.labels(number), []string{"mach:building", "mach:slice"}) || len(w.comments(number)) != 2 {
		t.Fatalf("%v %q", w.labels(number), w.comments(number))
	}
}

func TestABlockedTicketIsSaidOnItsIssue(t *testing.T) {
	w := newPIWorld(t)
	number := w.ready("SLICE-001", piReady{})
	w.intake()
	w.dispatch("SLICE-001")
	w.setCell(strconv.Itoa(number), map[string]any{"stage": "blocked"})
	w.intake()
	comments := w.comments(number)
	if !strings.HasPrefix(comments[len(comments)-1], "Work on SLICE-001 revision 1 is blocked and waits for an engineer.") {
		t.Fatalf("%q", comments[len(comments)-1])
	}
}

func piQuestionComments(w *piWorld, number int) int {
	n := 0
	for _, c := range w.comments(number) {
		if strings.Contains(c, "need the product manager's answer") {
			n++
		}
	}
	return n
}

// The builders' question (the intent station's spec-question) is written to the issue only on a person's word
// (decide do <ticket> ask, which is AskProduct), once, without what could leak; the product manager's answer is a new
// revision on the same issue, taken into the ticket, which plans again.
func TestTheBuildersQuestionAndTheProductManagersAnswer(t *testing.T) {
	w := newPIWorld(t)
	epic := w.epic()
	number := w.ready("SLICE-001", piReady{epic: epic})
	ticket := strconv.Itoa(number)
	w.intake()
	w.dispatch("SLICE-001")
	w.setCell(ticket, map[string]any{"spec_question": map[string]any{"text": "FR-02 and INV-01 disagree about seats for @ben-pm, see #12; password=hunter2. Which wins?",
		"at": "2026-12-04T09:10:00Z", "revision": 1}})
	w.intake()
	if slices.Contains(w.labels(number), "mach:question") || piQuestionComments(w, number) != 0 {
		t.Fatal("an intake wrote the question before a person said so")
	}
	asked, err := open(t, w.p, w.n).AskProduct(ticket)
	if err != nil || !asked.Posted || piPtrInt(asked.Issue) != number {
		t.Fatalf("%+v %v", asked, err)
	}
	if !slices.Contains(w.labels(number), "mach:question") {
		t.Fatalf("%v", w.labels(number))
	}
	comments := w.comments(number)
	question := comments[len(comments)-1]
	if !strings.HasPrefix(question, "The builders need the product manager's answer before SLICE-001 revision 1 can be planned.") ||
		!strings.Contains(question, "> FR-02 and INV-01 disagree") {
		t.Fatalf("%q", question)
	}
	for _, leaked := range []string{"@ben-pm", "#12", "hunter2"} {
		if strings.Contains(question, leaked) {
			t.Errorf("%q is in the question", leaked)
		}
	}
	w.intake()
	if piQuestionComments(w, number) != 1 {
		t.Fatal("the question was posted twice")
	}
	// The product manager answers in Product Studio: revision 2 is marked ready on the same issue.
	w.ready("SLICE-001", piReady{epic: epic, revision: 2, extra: "\nSeats win.\n", number: number})
	taken := w.intake()
	if len(taken.Applied) != 1 || piPtrInt(taken.Applied[0].ToRevision) != 2 {
		t.Fatalf("%+v", taken)
	}
	cell := w.cell(ticket)
	if cell["stage"] != "spec-ready" || cell["spec_question"] != nil || cell["product"].(map[string]any)["revision"] != float64(2) {
		t.Fatalf("%v", cell)
	}
	if !strings.Contains(w.p.Read(".factory/worktrees/"+ticket+"/repo/specs/slices/SLICE-001-invite-a-teammate-by-email.md"), "Seats win.") {
		t.Fatal("the new revision's spec is not in the ticket")
	}
	if !slices.Equal(w.labels(number), []string{"mach:building", "mach:slice"}) {
		t.Fatalf("%v", w.labels(number))
	}
}

// A person answers the builders' question in conversation (the intent station's spec-answer): nothing is written to
// the issue, then or on the next intake.
func TestAQuestionAnsweredHereWritesNothingToTheIssue(t *testing.T) {
	w := newPIWorld(t)
	number := w.ready("SLICE-001", piReady{})
	ticket := strconv.Itoa(number)
	w.intake()
	w.dispatch("SLICE-001")
	w.setCell(ticket, map[string]any{"spec_question": map[string]any{"text": "FR-02 and INV-01 disagree about seats. Which one wins?", "at": "2026-12-04T09:10:00Z",
		"revision": 1}})
	before := len(w.comments(number))
	w.setCell(ticket, map[string]any{"spec_question": nil, "spec_answers": []any{map[string]any{"by": "Erin Eng", "answer": "Seats win: plan it as FR-02 says.",
		"question": "FR-02 and INV-01 disagree about seats. Which one wins?", "at": "2026-12-04T09:11:00Z"}}})
	w.intake()
	if len(w.comments(number)) != before || slices.Contains(w.labels(number), "mach:question") {
		t.Fatalf("%v %q", w.labels(number), w.comments(number))
	}
}

// ---- RevisionTest: a slice that changes after it was taken in ----

func TestWaitingWorkTakesTheNewRevision(t *testing.T) {
	w := newPIWorld(t)
	epic := w.epic()
	number := w.ready("SLICE-001", piReady{epic: epic})
	ticket := strconv.Itoa(number)
	w.intake()
	w.ready("SLICE-001", piReady{epic: epic, revision: 2, extra: "\nRevised.\n", number: number})
	taken := w.intake()
	if len(taken.Updated) != 1 {
		t.Fatalf("%+v", taken)
	}
	u := taken.Updated[0]
	if u.SliceID != "SLICE-001" || piPtrInt(u.FromRevision) != 1 || piPtrInt(u.ToRevision) != 2 || piStr(u.TicketID) != ticket ||
		u.Effect != "the waiting ticket carries the new revision" {
		t.Fatalf("%+v", u)
	}
	if w.entry("SLICE-001")["revision"] != float64(2) {
		t.Fatalf("%v", w.entry("SLICE-001"))
	}
	w.dispatch("SLICE-001")
	if w.cell(ticket)["product"].(map[string]any)["revision"] != float64(2) {
		t.Fatalf("%v", w.cell(ticket)["product"])
	}
}

func TestWorkInProgressIsNeverChangedAndIsFlagged(t *testing.T) {
	w := newPIWorld(t)
	epic := w.epic()
	number := w.ready("SLICE-001", piReady{epic: epic})
	ticket := strconv.Itoa(number)
	w.intake()
	w.dispatch("SLICE-001")
	w.setCell(ticket, map[string]any{"stage": "building"})
	before := w.p.Read(".factory/worktrees/" + ticket + "/cell.json")
	w.ready("SLICE-001", piReady{epic: epic, revision: 2, extra: "\nRevised.\n", number: number})
	taken := w.intake()
	if len(taken.NeedsPerson) != 1 || piStr(taken.NeedsPerson[0].TicketID) != ticket {
		t.Fatalf("%+v", taken)
	}
	if w.p.Read(".factory/worktrees/"+ticket+"/cell.json") != before {
		t.Fatal("work in progress was changed underneath the line")
	}
	comments := w.comments(number)
	if !strings.HasPrefix(comments[len(comments)-1], "SLICE-001 changed to revision 2 while revision 1 was being built.") {
		t.Fatalf("%q", comments[len(comments)-1])
	}
	if !w.plan().Row("SLICE-001").NeedsPerson {
		t.Fatal("the plan does not say a person is needed")
	}
	// The engineer abandons the work in progress: the new revision is taken on the same ticket.
	w.cleanUp(ticket, "abandoned")
	taken = w.intake()
	if len(taken.Updated) != 1 || piPtrInt(taken.Updated[0].ToRevision) != 2 {
		t.Fatalf("%+v", taken)
	}
	e := w.entry("SLICE-001")
	history := e["history"].([]any)
	if e["ticket_id"] != ticket || e["revision"] != float64(2) || history[len(history)-1].(map[string]any)["outcome"] != "abandoned" {
		t.Fatalf("%v", e)
	}
	if state := w.plan().Row("SLICE-001").State; state != "ready" {
		t.Fatal(state)
	}
}

func TestAShippedSliceChangedIsANewIssueAndNewWork(t *testing.T) {
	w := newPIWorld(t)
	epic := w.epic()
	number := w.ready("SLICE-001", piReady{epic: epic})
	ticket := strconv.Itoa(number)
	w.intake()
	w.dispatch("SLICE-001")
	w.integrate(ticket)
	w.cleanUp(ticket, "merged")
	w.intake()
	if w.issue(number).State != "closed" {
		t.Fatal("the shipped issue is open")
	}
	follow := w.ready("SLICE-001", piReady{epic: epic, revision: 2, extra: "\nVersion two.\n", follows: number})
	taken := w.intake()
	if len(taken.Updated) != 1 || piStr(taken.Updated[0].TicketID) != strconv.Itoa(follow) || taken.Updated[0].Effect != "new work after shipping" {
		t.Fatalf("%+v", taken)
	}
	e := w.entry("SLICE-001")
	history := e["history"].([]any)
	if e["ticket_id"] != strconv.Itoa(follow) || e["issue"] != float64(follow) || e["follows"] != float64(number) || len(e["depends"].([]any)) != 0 ||
		history[len(history)-1].(map[string]any)["ticket_id"] != ticket {
		t.Fatalf("%v", e)
	}
	if got := w.plan().Dispatchable; !slices.Equal(got, []string{"SLICE-001"}) {
		t.Fatalf("%v", got)
	}
}

func TestASliceTakenBackByTheProductManagerWaits(t *testing.T) {
	w := newPIWorld(t)
	epic := w.epic()
	number := w.ready("SLICE-001", piReady{epic: epic})
	w.intake()
	w.gh(func(g *piGH) { g.label(g.Issues[strconv.Itoa(number)], "unlabeled", "mach:ready", "ada-pm", "") }) // slice reopen
	taken := w.intake()
	if len(taken.Withdrawn) != 1 || taken.Withdrawn[0].SliceID != "SLICE-001" {
		t.Fatalf("%+v", taken)
	}
	plan := w.plan()
	row := plan.Row("SLICE-001")
	if row.State != "blocked" || len(plan.Dispatchable) != 0 || !strings.Contains(row.Reasons[0], "It is not ready any more: Issue") {
		t.Fatalf("%+v", row)
	}
	w.ready("SLICE-001", piReady{epic: epic, number: number})
	w.intake()
	if got := w.plan().Dispatchable; !slices.Equal(got, []string{"SLICE-001"}) {
		t.Fatalf("%v", got)
	}
}

func TestAbandonedWorkIsReissuedOnTheSameTicket(t *testing.T) {
	w := newPIWorld(t)
	number := w.ready("SLICE-001", piReady{})
	w.intake()
	w.dispatch("SLICE-001")
	w.cleanUp(strconv.Itoa(number), "abandoned")
	if r := w.plan().Row("SLICE-001"); !strings.Contains(r.Reasons[0], "product intake --reissue SLICE-001") {
		t.Fatalf("%+v", r)
	}
	w.intake("--reissue", "SLICE-001")
	if state := w.plan().Row("SLICE-001").State; state != "ready" {
		t.Fatal(state)
	}
	if sent := w.dispatch("SLICE-001"); !slices.Equal(sent.Tickets, []string{strconv.Itoa(number)}) {
		t.Fatalf("%+v", sent)
	}
}

// ---- ReissueTest: `product intake --reissue` acts on the ledger's entry; what a product manager took back stays out ----

// abandoned is SLICE-001 from GitHub, dispatched (its issue now mach:building, not mach:ready), its work abandoned.
func (w *piWorld) abandoned() int {
	w.t.Helper()
	number := w.ready("SLICE-001", piReady{})
	w.intake()
	w.dispatch("SLICE-001")
	w.cleanUp(strconv.Itoa(number), "abandoned")
	if got := w.labels(number); !slices.Equal(got, []string{"mach:building", "mach:slice"}) {
		w.t.Fatalf("%v", got)
	}
	return number
}

func (w *piWorld) notDispatched() {
	w.t.Helper()
	sent := w.dispatch("SLICE-001")
	if len(sent.Tickets) != 0 || len(sent.Refused) != 1 || sent.Refused[0].SliceID != "SLICE-001" || sent.Refused[0].State != "blocked" {
		w.t.Fatalf("%+v", sent)
	}
}

func TestAReissuedSliceWaitsThroughLaterIntakesUntilItIsDispatchedAgain(t *testing.T) {
	w := newPIWorld(t)
	number := w.abandoned()
	ticket := strconv.Itoa(number)
	history := len(w.entry("SLICE-001")["history"].([]any))
	dry := w.intake("--dry-run", "--reissue", "SLICE-001")
	if len(dry.Updated) != 1 || dry.Updated[0].SliceID != "SLICE-001" || piStr(dry.Updated[0].TicketID) != ticket || dry.Updated[0].Effect != "would be reissued" {
		t.Fatalf("%+v", dry)
	}
	if len(w.entry("SLICE-001")["history"].([]any)) != history {
		t.Fatal("a dry run changed the history")
	}
	taken := w.intake("--reissue", "#"+ticket)
	if len(taken.Updated) != 1 || piStr(taken.Updated[0].TicketID) != ticket || taken.Updated[0].Effect != "reissued" {
		t.Fatalf("%+v", taken)
	}
	if again := w.intake(); len(again.Withdrawn) != 0 {
		t.Fatalf("%+v", again)
	}
	if state := w.plan().Row("SLICE-001").State; state != "ready" {
		t.Fatal(state)
	}
	if slices.Contains(w.labels(number), "mach:ready") {
		t.Fatal("the Factory never marks a slice ready")
	}
	if sent := w.dispatch("SLICE-001"); !slices.Equal(sent.Tickets, []string{ticket}) {
		t.Fatalf("%+v", sent)
	}
	e := w.entry("SLICE-001")
	last := e["history"].([]any)[len(e["history"].([]any))-1].(map[string]any)
	if _, ok := e["reissued"]; ok || last["outcome"] != "abandoned" || last["why"] != "reissued by an engineer" {
		t.Fatalf("%v", e)
	}
	if w.cell(ticket)["product"].(map[string]any)["revision"] != float64(1) {
		t.Fatalf("%v", w.cell(ticket)["product"])
	}
}

func TestAReissueItCannotActOnIsRefusedWithTheReason(t *testing.T) {
	w := newPIWorld(t)
	number := w.ready("SLICE-001", piReady{})
	w.intake()
	for _, c := range []struct{ slice, want string }{
		{"SLICE-009", "SLICE-009 cannot be reissued: this Factory has not taken it in. Nothing was done."},
		{"SLICE-001", fmt.Sprintf("SLICE-001 cannot be reissued: its ticket %d is queued, not abandoned.", number)},
	} {
		if got := w.refused("intake", "--reissue", c.slice); !strings.Contains(got, c.want) {
			t.Errorf("%s", got)
		}
	}
	w.dispatch("SLICE-001")
	if got := w.refused("intake", "--reissue", "SLICE-001"); !strings.Contains(got, fmt.Sprintf("its ticket %d is active, not abandoned.", number)) {
		t.Errorf("%s", got)
	}
	if _, ok := w.entry("SLICE-001")["reissued"]; ok {
		t.Fatal("reissued")
	}
}

func TestAClosedIssueIsNotReissued(t *testing.T) {
	w := newPIWorld(t)
	number := w.abandoned()
	w.change(number, func(i *piIssue) { i.State = "closed" })
	got := w.refused("intake", "--reissue", "SLICE-001")
	if !strings.Contains(got, fmt.Sprintf("SLICE-001 cannot be reissued: it is not ready any more: Issue #%d: ", number)) ||
		!strings.Contains(got, rules.SliceNotAccepted["not_taken"]) {
		t.Fatalf("%s", got)
	}
	if state := w.plan().Row("SLICE-001").State; state != "blocked" {
		t.Fatal(state)
	}
	w.notDispatched()
	if w.p.Exists(".factory/worktrees/" + strconv.Itoa(number)) {
		t.Fatal("a ticket was opened")
	}
}

func TestAnIssueEditedAfterItsApprovalIsNotReissued(t *testing.T) {
	w := newPIWorld(t)
	number := w.abandoned()
	w.change(number, func(i *piIssue) { i.Body = strings.Replace(i.Body, "## Why", "## Why\nSlipped in.", 1) })
	if got := w.refused("intake", "--reissue", "SLICE-001"); !strings.Contains(got, rules.SliceNotAccepted["edited"]) {
		t.Fatalf("%s", got)
	}
	if _, ok := w.entry("SLICE-001")["reissued"]; ok {
		t.Fatal("reissued")
	}
}

func TestAReceivedCopyThatChangedIsNotReissued(t *testing.T) {
	w := newPIWorld(t)
	w.abandoned()
	stored := w.entry("SLICE-001")["stored"].(string)
	w.p.Write(stored+"/spec.md", w.spec("SLICE-001", "\nSlipped in.\n"))
	if got := w.refused("intake", "--reissue", "SLICE-001"); !strings.Contains(got,
		"SLICE-001 cannot be reissued: the received copy of SLICE-001 revision 1 no longer matches what was approved.") {
		t.Fatalf("%s", got)
	}
}

func TestGitHubOutOfReachRefusesAReissueAndChangesNothing(t *testing.T) {
	w := newPIWorld(t)
	w.abandoned()
	before := w.entry("SLICE-001")
	w.gh(func(g *piGH) { g.Fail = map[string]string{"issue list": "error connecting to api.github.com"} })
	if got := w.refused("intake", "--reissue", "SLICE-001"); !strings.Contains(got,
		"GitHub could not be read, so whether the product manager still offers it cannot be checked. Nothing was changed.") {
		t.Fatalf("%s", got)
	}
	after := w.entry("SLICE-001")
	a, _ := json.Marshal([]any{before["history"], before["reissued"], before["earlier_runs"]})
	b, _ := json.Marshal([]any{after["history"], after["reissued"], after["earlier_runs"]})
	if string(a) != string(b) {
		t.Fatalf("%s\n%s", a, b)
	}
}

func TestAReissuedSliceClosedBeforeItIsDispatchedIsWithdrawn(t *testing.T) {
	w := newPIWorld(t)
	number := w.abandoned()
	w.intake("--reissue", "SLICE-001")
	w.change(number, func(i *piIssue) { i.State = "closed" })
	taken := w.intake()
	if len(taken.Withdrawn) != 1 || taken.Withdrawn[0].SliceID != "SLICE-001" {
		t.Fatalf("%+v", taken)
	}
	plan := w.plan()
	row := plan.Row("SLICE-001")
	if row.State != "blocked" || len(plan.Dispatchable) != 0 ||
		!strings.Contains(row.Reasons[len(row.Reasons)-1], fmt.Sprintf("It is not ready any more: Issue #%d: ", number)) {
		t.Fatalf("%+v", row)
	}
	w.notDispatched()
	if w.p.Exists(".factory/worktrees/" + strconv.Itoa(number)) {
		t.Fatal("a ticket was opened")
	}
}

func TestAReissuedSliceTakenBackByTheProductManagerIsWithdrawn(t *testing.T) {
	w := newPIWorld(t)
	number := w.abandoned()
	w.intake("--reissue", "SLICE-001")
	w.gh(func(g *piGH) {
		i := g.Issues[strconv.Itoa(number)]
		g.label(i, "labeled", "mach:ready", "ada-pm", "") // marked ready again, then taken back: mach:ready removed by a person
		g.label(i, "unlabeled", "mach:ready", "ada-pm", "")
	})
	taken := w.intake()
	if len(taken.Withdrawn) != 1 || taken.Withdrawn[0].Reason != fmt.Sprintf("Issue #%d: ", number)+rules.SliceNotAccepted["taken_back"] {
		t.Fatalf("%+v", taken.Withdrawn)
	}
	if state := w.plan().Row("SLICE-001").State; state != "blocked" {
		t.Fatal(state)
	}
	w.notDispatched()
}

func TestANewRevisionMarkedReadyAfterAReissueIsTheOneBuilt(t *testing.T) {
	w := newPIWorld(t)
	number := w.abandoned()
	ticket := strconv.Itoa(number)
	w.intake("--reissue", "SLICE-001")
	w.ready("SLICE-001", piReady{revision: 2, extra: "\nRevised.\n", number: number})
	taken := w.intake()
	if len(taken.Updated) != 1 || piPtrInt(taken.Updated[0].ToRevision) != 2 || piStr(taken.Updated[0].TicketID) != ticket {
		t.Fatalf("%+v", taken)
	}
	if _, ok := w.entry("SLICE-001")["reissued"]; ok {
		t.Fatal("reissued")
	}
	w.dispatch("SLICE-001")
	if w.cell(ticket)["product"].(map[string]any)["revision"] != float64(2) {
		t.Fatalf("%v", w.cell(ticket)["product"])
	}
}

func TestOnlyAnEngineerReissues(t *testing.T) {
	w := newPIWorld(t)
	w.abandoned()
	w.p.Mach("product", "reconcile").OK() // the supervisor's step never reissues
	if state := w.plan().Row("SLICE-001").State; state != "blocked" {
		t.Fatal(state)
	}
	w.p.Env["MACH_EXECUTION_ID"] = "x000000000001"
	msg, _ := w.p.Mach("product", "intake", "--reissue", "SLICE-001").Refused("supervised")
	if !strings.Contains(msg, "Reissuing abandoned work is an engineer's act, in conversation; a supervised execution does not reissue.") {
		t.Fatal(msg)
	}
	if _, ok := w.entry("SLICE-001")["reissued"]; ok {
		t.Fatal("reissued")
	}
}

// ---- SupervisorReadinessTest: one reconcile step, one guarded way into the line, one writer at a time ----

// piChain is SLICE-001; SLICE-002 needs 001; SLICE-003 needs 002, in ready folders on main. With intake, taken in.
func piChain(t *testing.T, intake bool) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	readyFolder(t, p, "SLICE-001", []string{})
	readyFolder(t, p, "SLICE-002", []string{"SLICE-001"})
	readyFolder(t, p, "SLICE-003", []string{"SLICE-002"})
	p.Commit("Ready three slices")
	p.Env["MACH_EXECUTION_ID"] = ""
	p.Root = tree(piNeeds(p))
	if intake {
		p.Mach("product", "intake").OK()
	}
	return p
}

func piEventCount(t *testing.T, p *testkit.Project) int {
	t.Helper()
	var out struct {
		Events []piEventRec `json:"events"`
	}
	p.Mach("product", "events").OK().Into(&out)
	return len(out.Events)
}

func TestReconcileIsIntakeAndARecordedPlanAndNeverDispatches(t *testing.T) {
	t.Parallel()
	p := piChain(t, false)
	var first Reconciled
	p.Mach("product", "reconcile").OK().Into(&first)
	var created []string
	for _, c := range first.Intake.Created {
		created = append(created, c.SliceID)
	}
	if !slices.Equal(created, []string{"SLICE-001", "SLICE-002", "SLICE-003"}) || !slices.Equal(first.Plan.Dispatchable, []string{"SLICE-001"}) ||
		first.FactoryStarted || first.LastEvent != piEventCount(t, p) {
		t.Fatalf("%+v", first)
	}
	var again Reconciled
	p.Mach("product", "reconcile").OK().Into(&again)
	if len(again.Intake.Created) != 0 || again.LastEvent != first.LastEvent {
		t.Fatalf("%+v", again)
	}
	if p.Exists(".factory/worktrees") || p.Exists(".factory/intake/lock") {
		t.Fatal("reconcile dispatched, or left its lock")
	}
}

func TestThePlanListsWhatADriverWouldRun(t *testing.T) {
	t.Parallel()
	p := piChain(t, true)
	var plan Plan
	if p.Mach("product", "plan").OK().Into(&plan); len(plan.Runnable) != 0 {
		t.Fatalf("%+v", plan.Runnable)
	}
	p.Mach("product", "dispatch", "SLICE-001").OK()
	p.Mach("product", "plan").OK().Into(&plan)
	if len(plan.Runnable) != 1 || plan.Runnable[0].SliceID != "SLICE-001" || piStr(plan.Runnable[0].TicketID) != "LOCAL-001" || plan.Runnable[0].Next != "plan" {
		t.Fatalf("%+v", plan.Runnable)
	}
	var cell map[string]any
	_ = json.Unmarshal([]byte(p.Read(".factory/worktrees/LOCAL-001/cell.json")), &cell)
	cell["stage"] = "awaiting-human"
	p.Record(".factory/worktrees/LOCAL-001/cell.json", cell)
	plan = Plan{}
	p.Mach("product", "plan").OK().Into(&plan)
	if len(plan.Runnable) != 0 || !slices.Equal(plan.NeedsPerson, []string{"SLICE-001"}) {
		t.Fatalf("%+v %v", plan.Runnable, plan.NeedsPerson)
	}
}

func TestOnlyAnEngineerDispatchesWithoutAuthorization(t *testing.T) {
	t.Parallel()
	p := piChain(t, true)
	l := open(t, p, piNeeds(p))
	_, err := l.Dispatch(DispatchRequest{Slices: []string{"SLICE-001"}, By: "supervisor"})
	if err == nil || !strings.Contains(err.Error(), "brought no authorization") {
		t.Fatalf("%v", err)
	}
	var seen [][]string
	paused := func(plan *Plan) (bool, string) {
		seen = append(seen, slices.Clone(plan.Dispatchable))
		return false, "the Factory is paused"
	}
	_, err = l.Dispatch(DispatchRequest{Slices: []string{"SLICE-001"}, By: "supervisor", Authorize: paused})
	if err == nil || !strings.Contains(err.Error(), "not authorized: the Factory is paused") {
		t.Fatalf("%v", err)
	}
	if len(seen) != 1 || !slices.Equal(seen[0], []string{"SLICE-001"}) || p.Exists(".factory/worktrees") {
		t.Fatalf("%v", seen)
	}
	done, err := l.Dispatch(DispatchRequest{Slices: []string{"SLICE-001"}, By: "supervisor",
		Authorize: func(*Plan) (bool, string) { return true, "enabled; supervised; preflight passed" }})
	if err != nil || !slices.Equal(done.Tickets, []string{"LOCAL-001"}) || done.FactoryStarted {
		t.Fatalf("%+v %v", done, err)
	}
	var out struct {
		Events []piEventRec `json:"events"`
	}
	p.Mach("product", "events").OK().Into(&out)
	for _, e := range out.Events {
		if e.Type == "work.scheduled" {
			if e.Data["by"] != "supervisor" || e.Data["authorization"] != "enabled; supervised; preflight passed" {
				t.Fatalf("%v", e.Data)
			}
			return
		}
	}
	t.Fatal("no work.scheduled event")
}

func piLock(t *testing.T, p *testkit.Project, pid int, host, at, purpose string) string {
	t.Helper()
	data, _ := json.Marshal(lockHolder{PID: pid, Host: host, At: at, Purpose: purpose})
	p.Write(".factory/intake/lock", string(data))
	return string(data)
}

func TestOneWriterAtATime(t *testing.T) {
	t.Parallel()
	p := piChain(t, true)
	host, _ := os.Hostname()
	held := piLock(t, p, os.Getpid(), host, zstamp(p.Now()), "dispatch")
	for _, args := range [][]string{{"intake"}, {"reconcile"}, {"dispatch", "SLICE-001"}} {
		msg, _ := p.Mach(append([]string{"product"}, args...)...).Refused("intake-busy")
		if !strings.Contains(msg, "Another dispatch is running on this Factory") {
			t.Errorf("%v: %s", args, msg)
		}
	}
	p.Mach("product", "plan").OK()
	p.Mach("product", "status").OK()
	p.Mach("product", "intake", "--dry-run").OK()
	if p.Read(".factory/intake/lock") != held {
		t.Fatal("the lock changed")
	}
}

func TestALockLeftByADeadProcessIsTakenOver(t *testing.T) {
	t.Parallel()
	p := piChain(t, true)
	gone := exec.Command("git", "--version")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	piLock(t, p, gone.Process.Pid, host, zstamp(p.Now()), "intake")
	var res DispatchResult
	p.Mach("product", "dispatch", "SLICE-001").OK().Into(&res)
	if !slices.Equal(res.Tickets, []string{"LOCAL-001"}) || p.Exists(".factory/intake/lock") {
		t.Fatalf("%+v", res)
	}
}

func TestALockOnAnotherMachineIsRespectedUntilItIsOld(t *testing.T) {
	t.Parallel()
	p := piChain(t, true)
	piLock(t, p, 1, "another-machine", zstamp(p.Now()), "reconcile")
	if msg, _ := p.Mach("product", "intake").Refused("intake-busy"); !strings.Contains(msg, "another-machine") {
		t.Fatal(msg)
	}
	piLock(t, p, 1, "another-machine", "2026-01-01T00:00:00Z", "reconcile")
	p.Mach("product", "intake").OK()
	p.Write(".factory/intake/lock", "not json")
	p.Mach("product", "intake").OK()
	if p.Exists(".factory/intake/lock") {
		t.Fatal("the lock was left behind")
	}
}

// A step that fails part way lets the lock go: here the local ticket cannot be filed (its folder is a file).
func TestTheLockIsReleasedWhenAStepFails(t *testing.T) {
	t.Parallel()
	p := piChain(t, false)
	p.Write(".factory/tickets", "not a folder")
	if ran := p.Mach("product", "intake"); ran.Code == 0 {
		t.Fatalf("the intake did not fail: %s", ran.Stdout)
	}
	if p.Exists(".factory/intake/lock") {
		t.Fatal("the lock was left behind")
	}
	if err := os.Remove(p.Path(".factory", "tickets")); err != nil {
		t.Fatal(err)
	}
	p.Mach("product", "intake").OK()
}

func TestEventsSurviveACrashBetweenTheLedgerAndTheLog(t *testing.T) {
	t.Parallel()
	p := piChain(t, true)
	l := open(t, p, piNeeds(p))
	led := l.Read()
	l.Emit(led, "human.required", &About{SliceID: ptr("SLICE-001")}, map[string]any{"reason": "test"})
	if err := store.Write(l.LedgerPath(), led); err != nil { // the ledger is written; the process stops before the log
		t.Fatal(err)
	}
	before := piEventCount(t, p)
	for range 2 {
		if err := l.Save(l.Read()); err != nil {
			t.Fatal(err)
		}
	}
	var out struct {
		Events []piEventRec `json:"events"`
	}
	p.Mach("product", "events").OK().Into(&out)
	if len(out.Events) != before+1 {
		t.Fatalf("%d events, %d before", len(out.Events), before)
	}
	for i, e := range out.Events {
		if e.Seq != i+1 {
			t.Fatalf("event %d has seq %d", i+1, e.Seq)
		}
	}
}
