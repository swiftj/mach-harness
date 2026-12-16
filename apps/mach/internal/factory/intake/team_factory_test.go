package intake

// 0.38.1's tests/test_team_factory.py: several engineers' Factories, each in its own clone, taking slices from one GitHub
// repository. Two scratch projects stand in for two engineers' computers; both reach one stand-in for GitHub (the same
// issues, labels and comments), as two machines would. The stand-in is this test binary itself, put first on PATH as
// gh (so these tests cannot run in parallel: PATH belongs to the process). Unless a test says otherwise both Factories
// are signed in as the same account: one engineer with two machines is still two Factories, told apart by the random
// value each keeps in .factory/local/.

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
	"time"

	"mach/internal/cli"
	"mach/internal/factory/intake/specs"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/proc"
	"mach/internal/store"
	"mach/internal/testkit"
)

func TestMain(m *testing.M) {
	if state := os.Getenv("MACH_TEAM_GH_STATE"); state != "" {
		os.Exit(teamGHMain(state, os.Args[1:]))
	}
	os.Exit(m.Run())
}

const (
	teamRepo    = "acme/team-space"
	teamAddress = "git@github.com:acme/team-space.git"
	claimedText = "The MACH Factory is taking"
	withdrawn   = "Withdrawn: this MACH Factory is not building"
)

// teamStart is when every test starts: both Factories' clock, GitHub's, and every commit made without a date of its own.
var teamStart = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

// ---- the stand-in for GitHub ----

type teamEvent struct {
	Event string `json:"event"`
	Label string `json:"label"`
	Login string `json:"login"`
	At    string `json:"at"`
}

type teamComment struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type teamIssue struct {
	Number    int64         `json:"number"`
	Author    string        `json:"author"`
	State     string        `json:"state"`
	Title     string        `json:"title"`
	Body      string        `json:"body"`
	Labels    []string      `json:"labels"`
	UpdatedAt string        `json:"updated_at"`
	Events    []teamEvent   `json:"events"`
	Comments  []teamComment `json:"comments"`
	SubIssues []int64       `json:"sub_issues"`
	Assignees []string      `json:"assignees"`
}

type teamAccount struct {
	ID   int64  `json:"id"`
	Role string `json:"role"`
}

type teamPR struct {
	Number int64  `json:"number"`
	URL    string `json:"url"`
	Author string `json:"author"`
	Head   string `json:"head"`
}

// teamFail makes a gh call whose arguments, joined, contain every one of Match fail as GitHub out of reach. Once: only
// the next such call. Lose: the call does what it asks, and its answer is lost on the way back.
type teamFail struct {
	Match []string `json:"match"`
	Once  bool     `json:"once"`
	Lose  bool     `json:"lose"`
}

type teamGH struct {
	Me       string                 `json:"me"`
	Accounts map[string]teamAccount `json:"accounts"`
	Issues   map[string]*teamIssue  `json:"issues"`
	PRs      []teamPR               `json:"prs"`
	Base     int64                  `json:"base"` // GitHub's clock: Base, plus a second for every change
	Clock    int64                  `json:"clock"`
	NextID   int64                  `json:"next_id"`
	Fails    []teamFail             `json:"fails"`
	Calls    [][]string             `json:"calls"`
}

func teamGHMain(path string, args []string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 99
	}
	var g teamGH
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

func (g *teamGH) tick() string {
	g.Clock++
	return time.Unix(g.Base+g.Clock, 0).UTC().Format("2006-01-02T15:04:05Z")
}

func (g *teamGH) account(login string) teamAccount {
	if a, ok := g.Accounts[login]; ok {
		return a
	}
	return teamAccount{ID: 1, Role: "read"}
}

func teamLine(v any) string { data, _ := json.Marshal(v); return string(data) + "\n" }

func teamFlag(args []string, name string) string {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

var teamAPIRE = regexp.MustCompile(`^repos/([^/]+/[^/]+)/(issues|collaborators)/([^/?]+)(?:/([a-z_]+))?`)

func (g *teamGH) answer(args []string) (string, string, int) {
	joined := strings.Join(args, " ")
	lose := false
	for i, f := range g.Fails {
		matched := true
		for _, m := range f.Match {
			matched = matched && strings.Contains(joined, m)
		}
		if !matched {
			continue
		}
		if f.Once {
			g.Fails = slices.Delete(g.Fails, i, i+1)
		}
		if !f.Lose {
			return "", "dial tcp: i/o timeout\n", 1
		}
		lose = true
		break
	}
	out, errOut, code := g.do(args)
	if lose && code == 0 {
		return "", "dial tcp: i/o timeout\n", 1
	}
	return out, errOut, code
}

func (g *teamGH) do(args []string) (string, string, int) {
	switch {
	case len(args) >= 2 && args[0] == "repo" && args[1] == "view":
		return teamLine(map[string]string{"nameWithOwner": teamRepo}), "", 0
	case len(args) >= 1 && args[0] == "api":
		return g.api(args)
	case len(args) >= 2 && args[0] == "label" && args[1] == "create":
		return "", "", 0
	case len(args) >= 2 && args[0] == "pr" && args[1] == "list":
		list := []map[string]any{}
		for _, pr := range g.PRs {
			list = append(list, map[string]any{"number": pr.Number, "url": pr.URL, "author": map[string]string{"login": pr.Author}, "headRefName": pr.Head})
		}
		return teamLine(list), "", 0
	case len(args) >= 2 && args[0] == "issue" && args[1] == "list":
		label, state := teamFlag(args, "--label"), teamFlag(args, "--state")
		list := []map[string]any{}
		keys := make([]int, 0, len(g.Issues))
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
			assignees := []map[string]string{}
			for _, a := range issue.Assignees {
				assignees = append(assignees, map[string]string{"login": a})
			}
			list = append(list, map[string]any{"number": issue.Number, "title": issue.Title, "labels": labels, "updatedAt": issue.UpdatedAt,
				"body": issue.Body, "assignees": assignees})
		}
		return teamLine(list), "", 0
	case len(args) >= 3 && args[0] == "issue":
		issue := g.Issues[args[2]]
		if issue == nil {
			return "", "HTTP 404: Not Found\n", 1
		}
		switch args[1] {
		case "view":
			if teamFlag(args, "--json") == "comments" {
				comments := []map[string]string{}
				for _, c := range issue.Comments {
					comments = append(comments, map[string]string{"body": c.Body})
				}
				return teamLine(map[string]any{"comments": comments}), "", 0
			}
			view := map[string]any{"number": issue.Number, "url": "https://github.com/" + teamRepo + "/issues/" + args[2]}
			if strings.Contains(teamFlag(args, "--json"), "labels") {
				labels := []map[string]string{}
				for _, l := range issue.Labels {
					labels = append(labels, map[string]string{"name": l})
				}
				view["labels"] = labels
			}
			return teamLine(view), "", 0
		case "edit":
			at := g.tick()
			if label := teamFlag(args, "--add-label"); label != "" {
				if !slices.Contains(issue.Labels, label) {
					issue.Labels = append(issue.Labels, label)
					slices.Sort(issue.Labels)
				}
				issue.Events = append(issue.Events, teamEvent{Event: "labeled", Label: label, Login: g.Me, At: at})
			}
			if label := teamFlag(args, "--remove-label"); label != "" {
				issue.Labels = slices.DeleteFunc(issue.Labels, func(l string) bool { return l == label })
				issue.Events = append(issue.Events, teamEvent{Event: "unlabeled", Label: label, Login: g.Me, At: at})
			}
			issue.UpdatedAt = at
			return "", "", 0
		case "comment":
			body, _ := os.ReadFile(teamFlag(args, "--body-file"))
			g.comment(issue, g.Me, string(body))
			return "", "", 0
		case "close":
			issue.State, issue.UpdatedAt = "closed", g.tick()
			return "", "", 0
		case "reopen":
			issue.State, issue.UpdatedAt = "open", g.tick()
			return "", "", 0
		}
	}
	return "", "unknown command\n", 1
}

func (g *teamGH) comment(issue *teamIssue, login, body string) int64 {
	g.NextID++
	at := g.tick()
	issue.Comments = append(issue.Comments, teamComment{ID: g.NextID, Login: login, Body: body, CreatedAt: at, UpdatedAt: at})
	issue.UpdatedAt = at
	return g.NextID
}

func (g *teamGH) api(args []string) (string, string, int) {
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
		return teamLine(map[string]string{"login": g.Me}), "", 0
	}
	if teamFlag(args, "--method") == "PATCH" {
		id, _ := strconv.ParseInt(path[strings.LastIndex(path, "/")+1:], 10, 64)
		data, _ := os.ReadFile(teamFlag(args, "--input"))
		var payload struct {
			Body string `json:"body"`
		}
		_ = json.Unmarshal(data, &payload)
		for _, issue := range g.Issues {
			for i := range issue.Comments {
				if issue.Comments[i].ID == id {
					at := g.tick()
					issue.Comments[i].Body, issue.Comments[i].UpdatedAt, issue.UpdatedAt = payload.Body, at, at
					return "", "", 0
				}
			}
		}
		return "", "HTTP 404: Not Found\n", 1
	}
	m := teamAPIRE.FindStringSubmatch(path)
	if m == nil {
		return "", "HTTP 404: Not Found\n", 1
	}
	if m[2] == "collaborators" {
		a := g.account(m[3])
		permission := map[string]string{"admin": "admin", "maintain": "write", "write": "write", "triage": "read", "read": "read"}[a.Role]
		return teamLine(map[string]string{"permission": permission, "role_name": a.Role}), "", 0
	}
	issue := g.Issues[m[3]]
	if issue == nil {
		return "", "HTTP 404: Not Found\n", 1
	}
	var out strings.Builder
	switch m[4] {
	case "":
		labels := issue.Labels
		if labels == nil {
			labels = []string{}
		}
		a := g.account(issue.Author)
		assignees := issue.Assignees
		if assignees == nil {
			assignees = []string{}
		}
		return teamLine(map[string]any{"number": issue.Number, "state": issue.State, "title": issue.Title, "body": issue.Body, "labels": labels,
			"updated_at": issue.UpdatedAt, "id": a.ID, "login": issue.Author, "type": "User", "created_at": "2026-12-01T00:00:00Z",
			"assignees": assignees}), "", 0
	case "events":
		for _, e := range issue.Events {
			out.WriteString(teamLine(map[string]any{"event": e.Event, "label": e.Label, "login": e.Login, "id": g.account(e.Login).ID, "type": "User",
				"app": false, "at": e.At}))
		}
	case "comments":
		for _, c := range issue.Comments {
			out.WriteString(teamLine(map[string]any{"comment_id": c.ID, "login": c.Login, "id": g.account(c.Login).ID, "type": "User", "app": false,
				"created_at": c.CreatedAt, "updated_at": c.UpdatedAt, "body": c.Body}))
		}
	case "sub_issues":
		for _, n := range issue.SubIssues {
			sub := map[string]any{"number": n}
			if child := g.Issues[fmt.Sprint(n)]; child != nil {
				sub["state"], sub["labels"] = child.State, child.Labels
			}
			out.WriteString(teamLine(sub))
		}
	}
	return out.String(), "", 0
}

// ---- two Factories ----

type team struct {
	t         *testing.T
	state     string
	eng, eng2 *testkit.Project
	at        time.Time // both Factories' clock
	offset    time.Duration
	epic      int64
	why, spec string
}

// newTeam is the shared repository on "GitHub" with an epic issue, and two engineers' clones of it, each set up as a
// Factory (claim_stale_days 365: no claim goes stale unless a test says so).
func newTeam(t *testing.T) *team {
	t.Helper()
	stamp := teamStart.Format(time.RFC3339)
	t.Setenv("GIT_AUTHOR_DATE", stamp)
	t.Setenv("GIT_COMMITTER_DATE", stamp)
	w := &team{t: t, state: filepath.Join(t.TempDir(), "github.json"), at: teamStart, epic: 1,
		why: fixtureText(t, "SLICE-001", "why.md"), spec: fixtureText(t, "SLICE-001", "spec.md")}
	origin := filepath.Join(t.TempDir(), "origin.git")
	if out, err := exec.Command("git", "init", "--quiet", "--bare", "--initial-branch=main", origin).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	w.eng = testkit.New(t)
	w.eng.Write(".gitignore", ".factory/\n")
	w.eng.Commit("Ignore the Factory's records")
	w.eng2 = testkit.New(t)
	for i, p := range []*testkit.Project{w.eng, w.eng2} {
		p.Now = w.now
		p.Git("remote", "add", "origin", teamAddress)
		p.Git("config", "url."+origin+".insteadOf", teamAddress)
		if i == 0 {
			p.Git("push", "-q", "-u", "origin", "main")
		} else {
			p.Git("fetch", "-q", "origin")
			p.Git("reset", "-q", "--hard", "origin/main")
			p.Git("branch", "-q", "--set-upstream-to=origin/main")
		}
		w.quietDays(p, 365)
		p.Root = tree(w.needs())
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w.eng.Program("gh", "MACH_TEAM_GH_STATE="+proc.Quote(w.state)+" exec "+proc.Quote(exe)+` "$@"`)
	epic, err := rules.EpicIssueBody("EPIC-001", []string{"Teams work together"}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	w.save(teamGH{Me: "erin-eng", Base: teamStart.Unix(), NextID: 70000, Accounts: map[string]teamAccount{
		"ada-pm": {ID: 3001, Role: "write"}, "erin-eng": {ID: 3002, Role: "write"}, "ben-pm": {ID: 3003, Role: "write"}},
		Issues: map[string]*teamIssue{"1": {Number: 1, Author: "ada-pm", State: "open", Title: "Team membership", Body: epic, Labels: []string{"mach:epic"},
			UpdatedAt: stamp, SubIssues: []int64{}}}})
	return w
}

func (w *team) now() time.Time {
	w.at = w.at.Add(time.Second)
	return w.at.Add(w.offset)
}

// later moves both Factories and GitHub to days after the start.
func (w *team) later(days float64) {
	w.offset = time.Duration(days * float64(24*time.Hour))
	w.github(func(g *teamGH) { g.Base = teamStart.Add(w.offset).Unix() })
}

func (w *team) quietDays(p *testkit.Project, days int) {
	p.Record(".factory/config.json", map[string]any{"tickets": map[string]any{"provider": "local"}, "factory": map[string]any{"max_parallel": 3},
		"intake": map[string]any{"claim_stale_days": days}})
}

func (w *team) load() teamGH {
	w.t.Helper()
	var g teamGH
	data, err := os.ReadFile(w.state)
	if err != nil || json.Unmarshal(data, &g) != nil {
		w.t.Fatalf("GitHub's stand-in cannot be read: %v", err)
	}
	return g
}

func (w *team) save(g teamGH) {
	w.t.Helper()
	data, err := json.Marshal(g)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(w.state, data, 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *team) github(change func(g *teamGH)) {
	g := w.load()
	change(&g)
	w.save(g)
}

func (w *team) issue(n int64) *teamIssue { return w.load().Issues[fmt.Sprint(n)] }

// ready marks a slice ready on its issue, as Product Studio does: the issue (number 0: a new one) holds the slice's
// revision, a product manager's approval is on it, and ada-pm labels it mach:ready.
func (w *team) ready(slice string, revision int, number int64, depends []int, extra string) int64 {
	w.t.Helper()
	why := strings.ReplaceAll(w.why, "SLICE-001", slice)
	spec := strings.ReplaceAll(w.spec, "SLICE-001", slice) + extra
	body, err := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: slice, Revision: revision, Epic: int(w.epic), Depends: depends, Why: why, Spec: spec})
	if err != nil {
		w.t.Fatal(err)
	}
	approval, err := rules.ApprovalComment(rules.ApprovalFields{SliceID: slice, Revision: revision, Login: "ada-pm", SpecSHA256: rules.SHA256Hex(spec),
		WhySHA256: rules.SHA256Hex(why)})
	if err != nil {
		w.t.Fatal(err)
	}
	w.github(func(g *teamGH) {
		if number == 0 {
			number = int64(len(g.Issues) + 1)
			g.Issues[fmt.Sprint(number)] = &teamIssue{Number: number, Author: "ada-pm", State: "open", Title: slice + ": Invite a teammate", Labels: []string{"mach:slice"}}
			epic := g.Issues[fmt.Sprint(w.epic)]
			epic.SubIssues = append(epic.SubIssues, number)
		}
		issue := g.Issues[fmt.Sprint(number)]
		issue.Body, issue.State = body, "open"
		g.comment(issue, "ada-pm", approval)
		at := g.tick()
		if !slices.Contains(issue.Labels, "mach:ready") {
			issue.Labels = append(issue.Labels, "mach:ready")
			slices.Sort(issue.Labels)
		}
		issue.Events = append(issue.Events, teamEvent{Event: "labeled", Label: "mach:ready", Login: "ada-pm", At: at})
		issue.UpdatedAt = at
	})
	return number
}

// unlabel takes a label off an issue, as a person on GitHub does.
func (w *team) unlabel(n int64, label, by string) {
	w.github(func(g *teamGH) {
		issue := g.Issues[fmt.Sprint(n)]
		at := g.tick()
		issue.Labels = slices.DeleteFunc(issue.Labels, func(l string) bool { return l == label })
		issue.Events = append(issue.Events, teamEvent{Event: "unlabeled", Label: label, Login: by, At: at})
		issue.UpdatedAt = at
	})
}

// postClaim is a claim comment as a Factory signed in as login posts it, straight onto the issue.
func (w *team) postClaim(n int64, login, token string) int64 {
	w.t.Helper()
	body, err := rules.ClaimComment("SLICE-001", 1, token, false)
	if err != nil {
		w.t.Fatal(err)
	}
	var id int64
	w.github(func(g *teamGH) { id = g.comment(g.Issues[fmt.Sprint(n)], login, body) })
	return id
}

func (w *team) fail(once, lose bool, match ...string) {
	w.github(func(g *teamGH) { g.Fails = append(g.Fails, teamFail{Match: match, Once: once, Lose: lose}) })
}

func (w *team) signedIn(login string) { w.github(func(g *teamGH) { g.Me = login }) }

func (w *team) comments(n int64, prefix string) []teamComment {
	var found []teamComment
	for _, c := range w.issue(n).Comments {
		if strings.HasPrefix(c.Body, prefix) {
			found = append(found, c)
		}
	}
	return found
}

// token is the claim token of the Factory in p (its own value is made when it first claims, as here).
func (w *team) token(p *testkit.Project) string {
	w.t.Helper()
	l, err := Open(context.Background(), p.Dir, w.now, os.Getenv, w.needs())
	if err != nil {
		w.t.Fatal(err)
	}
	return l.claimToken("SLICE-001", true)
}

func (w *team) line(p *testkit.Project) *Line {
	w.t.Helper()
	c := &cli.Call{Context: context.Background(), Project: p.Dir, Dir: p.Dir, Env: os.Getenv, Now: w.now}
	l, err := New(c, w.needs())
	if err != nil {
		w.t.Fatal(err)
	}
	return l
}

// needs is intake's neighbours, stood in: the intent station's open makes a real worktree on the ticket's branch.
func (w *team) needs() *Needs {
	n := standIns()
	n.OpenTicket = func(c *cli.Call, ticket, title, branch string) (string, string, error) {
		dir := store.In(c.Project).Ticket(ticket)
		if !isFile(filepath.Join(dir, "cell.json")) {
			if branch == "" {
				branch = "feature/" + ticket
			}
			if out, err := exec.Command("git", "-C", c.Project, "worktree", "add", "-q", "-b", branch, filepath.Join(dir, "repo"), "HEAD").CombinedOutput(); err != nil {
				return "", "", fmt.Errorf("%v: %s", err, out)
			}
			if err := store.Write(filepath.Join(dir, "cell.json"), map[string]any{"ticket_id": ticket, "title": title, "mode": "interactive", "stage": "interview",
				"isolation": "worktree", "branch": branch, "slice_id": nil, "spec_path": nil, "risk": "Medium", "app_type": nil, "contracts": []string{},
				"created_at": store.Stamp(c.Now())}); err != nil {
				return "", "", err
			}
		}
		return filepath.Join(dir, "repo"), filepath.Join(dir, "intent.md"), nil
	}
	n.Finalize = func(c *cli.Call, ticket, spec, from string) error {
		path := store.In(c.Project).Ticket(ticket, "cell.json")
		var cell map[string]any
		_ = store.Read(path, &cell)
		cell["stage"] = "spec-ready"
		return store.Write(path, cell)
	}
	return n
}

func (w *team) hasCell(p *testkit.Project, n int64) bool {
	return p.Exists(fmt.Sprintf(".factory/worktrees/%d/cell.json", n))
}

func intake(t *testing.T, p *testkit.Project, args ...string) Report {
	t.Helper()
	var rep Report
	p.Mach(append([]string{"product", "intake"}, args...)...).OK().Into(&rep)
	return rep
}

func dispatch(t *testing.T, p *testkit.Project, args ...string) DispatchResult {
	t.Helper()
	var res DispatchResult
	p.Mach(append([]string{"product", "dispatch"}, args...)...).OK().Into(&res)
	return res
}

func planOf(t *testing.T, p *testkit.Project) *Plan {
	t.Helper()
	var plan Plan
	p.Mach("product", "plan").OK().Into(&plan)
	return &plan
}

func pullOf(t *testing.T, p *testkit.Project) PullReport {
	t.Helper()
	var rep PullReport
	p.Mach("pull").OK().Into(&rep)
	return rep
}

func ledgerOf(t *testing.T, p *testkit.Project) *Ledger {
	t.Helper()
	var led Ledger
	if err := store.Read(p.Path(".factory", "intake", "ledger.json"), &led); err != nil {
		t.Fatal(err)
	}
	return &led
}

var buildingRE = regexp.MustCompile(`^SLICE-001 is being built by @erin-eng since 2026-12-04 \d\d:\d\d UTC\.$`)

// ---- SameSliceTwiceTest ----

// One Factory dispatched (claimed, then mach:ready replaced by mach:building). Another Factory still sees the slice and
// shows who is building it; its own choice does not build it. An engineer who names it gets it: taken over with a
// warning, on a branch of its own, and the issue says so.
func TestAFactoryThatReadsAfterTheOtherStartedSkipsIt(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	if got := w.issue(n).Labels; !slices.Equal(got, []string{"mach:building", "mach:slice"}) {
		t.Fatalf("labels %v", got)
	}
	if rep := intake(t, w.eng2); len(rep.NotAccepted) != 0 {
		t.Fatalf("%+v", rep.NotAccepted)
	}
	row := planOf(t, w.eng2).Row("SLICE-001")
	if row.State != "blocked" || row.Dispatchable || !buildingRE.MatchString(row.BeingBuiltElsewhere) {
		t.Fatalf("%+v", row)
	}
	var status ProductStatus
	w.eng2.Mach("product", "status").OK().Into(&status)
	if len(status.Discovered.Slices) != 1 || !strings.HasPrefix(status.Discovered.Slices[0].BeingBuiltElsewhere, "SLICE-001 is being built by @erin-eng") {
		t.Fatalf("%+v", status.Discovered.Slices)
	}
	if got := dispatch(t, w.eng2, "--ready"); len(got.Tickets) != 0 {
		t.Fatalf("the Factory's own choice took it: %+v", got)
	}
	if w.eng2.Exists(".factory/worktrees") {
		t.Fatal("a folder was opened on the second machine")
	}
	taken := dispatch(t, w.eng2, "SLICE-001", "--by-person")
	if !slices.Equal(taken.Tickets, []string{fmt.Sprint(n)}) || len(taken.Refused) != 0 {
		t.Fatalf("%+v", taken)
	}
	if len(taken.Warnings) == 0 || !strings.HasPrefix(taken.Warnings[0], "@erin-eng's Factory has been building SLICE-001 since") {
		t.Fatalf("%q", taken.Warnings)
	}
	branch := fmt.Sprintf("feature/%d-erin-eng", n)
	if taken.Dispatched[0].Branch != branch {
		t.Fatalf("%+v", taken.Dispatched[0])
	}
	var cell struct {
		Branch string `json:"branch"`
	}
	_ = store.Read(w.eng2.Path(".factory", "worktrees", fmt.Sprint(n), "cell.json"), &cell)
	if cell.Branch != branch {
		t.Fatalf("the ticket's branch is %q", cell.Branch)
	}
	if len(w.comments(n, "The MACH Factory is taking over SLICE-001")) != 1 {
		t.Fatal("the issue has no take-over comment for the other team to see")
	}
}

// Both Factories read SLICE-001 while it was free. The first claims it and dispatches. The second's dispatch reads the
// comments again just before opening a ticket, sees the earlier claim, posts nothing, opens no ticket and no branch,
// and says who has it. Its next pull takes the next slice nobody is building.
func TestTwoFactoriesReadingAtTheSameMomentBuildItOnce(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	second := w.ready("SLICE-002", 1, 0, nil, "")
	intake(t, w.eng2)
	intake(t, w.eng)
	if got := dispatch(t, w.eng, "SLICE-001"); !slices.Equal(got.Tickets, []string{fmt.Sprint(n)}) {
		t.Fatalf("%+v", got)
	}
	lost := dispatch(t, w.eng2, "--ready", "--limit", "1") // the Factory's own choice, read while it was free
	if len(lost.Tickets) != 0 || len(lost.Refused) != 1 || lost.Refused[0].State != "being_built_elsewhere" {
		t.Fatalf("%+v", lost)
	}
	if why := lost.Refused[0].Why[0]; !regexp.MustCompile(`^SLICE-001 is being built by @erin-eng since 2026-12-04 \d\d:\d\d UTC\. Nothing was started here\.$`).MatchString(why) {
		t.Fatalf("%q", why)
	}
	if !w.hasCell(w.eng, n) || w.hasCell(w.eng2, n) {
		t.Fatal("the ticket is open on the wrong machine")
	}
	if strings.Contains(w.eng2.Git("branch", "--list"), fmt.Sprintf("feature/%d", n)) {
		t.Fatal("a branch was made on the second machine")
	}
	if got := w.comments(n, claimedText); len(got) != 1 {
		t.Fatalf("the second Factory posted a claim: %+v", got)
	}
	var lostTo struct {
		By string `json:"by"`
	}
	if err := json.Unmarshal(ledgerOf(t, w.eng2).Slices["SLICE-001"].ClaimLost, &lostTo); err != nil || lostTo.By != "erin-eng" {
		t.Fatalf("claim_lost %s", ledgerOf(t, w.eng2).Slices["SLICE-001"].ClaimLost)
	}
	report := pullOf(t, w.eng2)
	if len(report.StartNow) != 1 || deref(report.StartNow[0].SliceID) != "SLICE-002" {
		t.Fatalf("%+v", report.StartNow)
	}
	var waitRules []string
	for _, wait := range report.Waits {
		if deref(wait.SliceID) == "SLICE-001" {
			waitRules = append(waitRules, wait.Rule)
		}
	}
	if !slices.Equal(waitRules, []string{"being-built-elsewhere"}) {
		t.Fatalf("%+v", report.Waits)
	}
	if !w.hasCell(w.eng2, second) {
		t.Fatal("the next slice was not started")
	}
}

func TestEverythingReadyBeingBuiltElsewhereIsSaidPlainly(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	report := pullOf(t, w.eng2)
	if len(report.StartNow) != 0 || !report.AllReadyBuiltElsewhere ||
		!slices.Contains(report.InWords, "Everything ready is being built by other Factories, so nothing new starts here.") {
		t.Fatalf("%+v", report)
	}
	if w.hasCell(w.eng2, n) {
		t.Fatal("a ticket was opened")
	}
}

// The product manager reopens a slice one Factory is building and marks revision 2 ready. That Factory holds revision 2
// for a person, as before; any other Factory treats the slice as still being built by it.
func TestAReopenedSliceStaysWithItsBuilder(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	w.unlabel(n, "mach:ready", "ada-pm")
	w.ready("SLICE-001", 2, n, nil, "\nA clarification.\n")
	if got := w.issue(n).Labels; !slices.Equal(got, []string{"mach:building", "mach:ready", "mach:slice"}) {
		t.Fatalf("labels %v", got)
	}
	held := intake(t, w.eng)
	if len(held.NeedsPerson) != 1 || held.NeedsPerson[0].SliceID != "SLICE-001" {
		t.Fatalf("%+v", held)
	}
	intake(t, w.eng2)
	row := planOf(t, w.eng2).Row("SLICE-001")
	if row.Revision != 2 || row.State != "blocked" || !strings.Contains(row.BeingBuiltElsewhere, "is being built by @erin-eng") {
		t.Fatalf("%+v", row)
	}
	if got := dispatch(t, w.eng2, "--ready"); len(got.Tickets) != 0 {
		t.Fatalf("%+v", got)
	}
	if w.hasCell(w.eng2, n) {
		t.Fatal("a ticket was opened")
	}
}

// ---- ClaimTest ----

// Both Factories posted a claim (each read the comments before the other's claim was there). GitHub's comment order
// decides: the later one withdraws its own claim by editing it, so it never counts again, and the earlier one goes on
// without posting twice.
func TestALaterClaimIsWithdrawnAndTheEarliestHolds(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng2)
	intake(t, w.eng)
	first := w.postClaim(n, "erin-eng", w.token(w.eng))
	late := w.postClaim(n, "erin-eng", w.token(w.eng2))
	if got := dispatch(t, w.eng2, "--ready", "--limit", "1"); len(got.Tickets) != 0 {
		t.Fatalf("%+v", got)
	}
	for _, c := range w.issue(n).Comments {
		if c.ID == late && !strings.HasPrefix(c.Body, withdrawn+" SLICE-001 revision 1. Another Factory claimed it first.") {
			t.Fatalf("the later claim was not withdrawn: %q", c.Body)
		}
	}
	if got := dispatch(t, w.eng, "--ready", "--limit", "1"); !slices.Equal(got.Tickets, []string{fmt.Sprint(n)}) {
		t.Fatalf("%+v", got)
	}
	if got := w.comments(n, claimedText); len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	if c := ledgerOf(t, w.eng).Slices["SLICE-001"].Claim; c == nil || deref(c.CommentID) != first {
		t.Fatalf("%+v", c)
	}
}

func TestAClaimByAnAccountWithoutWriteAccessBlocksNobody(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	w.github(func(g *teamGH) { g.Accounts["rae-reader"] = teamAccount{ID: 3009, Role: "read"} })
	w.postClaim(n, "rae-reader", "0123456789abcdef")
	intake(t, w.eng)
	if got := dispatch(t, w.eng, "SLICE-001"); !slices.Equal(got.Tickets, []string{fmt.Sprint(n)}) {
		t.Fatalf("%+v", got)
	}
	var logins []string
	for _, c := range w.comments(n, claimedText) {
		logins = append(logins, c.Login)
	}
	if !slices.Equal(logins, []string{"rae-reader", "erin-eng"}) {
		t.Fatalf("%v", logins)
	}
}

func TestGitHubUnreachableAtClaimTimeStartsNothing(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	w.fail(true, false, "api", "/comments")
	done := dispatch(t, w.eng, "--ready")
	if len(done.Tickets) != 0 || len(done.Refused) != 1 || !strings.Contains(done.Refused[0].Why[0], "GitHub could not be reached to claim SLICE-001") {
		t.Fatalf("the Factory's own choice started it: %+v", done)
	}
	if w.eng.Exists(".factory/worktrees") || strings.TrimSpace(w.eng.Git("branch", "--list")) != "* main" {
		t.Fatal("something was made")
	}
	if len(w.comments(n, claimedText)) != 0 {
		t.Fatal("a claim was posted")
	}
	w.fail(true, false, "api", "/comments")
	named := dispatch(t, w.eng, "SLICE-001", "--by-person")
	if !slices.Equal(named.Tickets, []string{fmt.Sprint(n)}) {
		t.Fatalf("an engineer who names it gets it, GitHub or not: %+v", named)
	}
	if !slices.ContainsFunc(named.Warnings, func(s string) bool {
		return strings.Contains(s, "GitHub could not be reached to claim SLICE-001") && strings.Contains(s, "MACH builds it here anyway")
	}) {
		t.Fatalf("%q", named.Warnings)
	}
}

func TestAClaimWhoseAnswerWasLostIsThisFactorysOwnNextTime(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	w.fail(true, true, "issue comment")
	if got := dispatch(t, w.eng, "--ready"); len(got.Tickets) != 0 {
		t.Fatalf("%+v", got)
	}
	if len(w.comments(n, claimedText)) != 1 {
		t.Fatal("the claim was not posted")
	}
	if got := dispatch(t, w.eng, "--ready"); !slices.Equal(got.Tickets, []string{fmt.Sprint(n)}) {
		t.Fatalf("%+v", got)
	}
	if len(w.comments(n, claimedText)) != 1 {
		t.Fatal("the claim was posted twice")
	}
}

func TestTheClaimHoldsWhileTheBuildingLabelWaitsInTheOutbox(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	w.fail(false, false, "issue edit")
	dispatch(t, w.eng, "SLICE-001")
	if got := w.issue(n).Labels; !slices.Equal(got, []string{"mach:ready", "mach:slice"}) {
		t.Fatalf("labels %v", got)
	}
	intake(t, w.eng2)
	if row := planOf(t, w.eng2).Row("SLICE-001"); !strings.Contains(row.BeingBuiltElsewhere, "is being built by @erin-eng") {
		t.Fatalf("%+v", row)
	}
	if got := dispatch(t, w.eng2, "--ready"); len(got.Tickets) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestTwoEngineersSignedInAsDifferentAccounts(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng2)
	intake(t, w.eng)
	w.signedIn("ada-pm")
	dispatch(t, w.eng2, "SLICE-001")
	w.signedIn("erin-eng")
	done := dispatch(t, w.eng, "--ready", "--limit", "1")
	if len(done.Tickets) != 0 || len(done.Refused) != 1 || !strings.Contains(done.Refused[0].Why[0], "is being built by @ada-pm since") {
		t.Fatalf("%+v", done)
	}
	if w.hasCell(w.eng, n) || !w.hasCell(w.eng2, n) {
		t.Fatal("the ticket is open on the wrong machine")
	}
}

// cleanUp ends a ticket's work as the cleanup station does: its folder and branch are gone and the archive's run
// record says how it ended.
func (w *team) cleanUp(p *testkit.Project, n int64, outcome string) {
	w.t.Helper()
	ticket := fmt.Sprint(n)
	p.Git("worktree", "remove", "--force", p.Path(".factory", "worktrees", ticket, "repo"))
	if err := os.RemoveAll(p.Path(".factory", "worktrees", ticket)); err != nil {
		w.t.Fatal(err)
	}
	p.Git("branch", "-q", "-D", "feature/"+ticket)
	if err := store.Append(store.In(p.Dir).Archive("runs.jsonl"), map[string]any{"ticket_id": ticket, "outcome": outcome}); err != nil {
		w.t.Fatal(err)
	}
}

// Work stopped on the machine that claimed it withdraws its claim. With mach:building removed and the slice marked
// ready again, another Factory takes it and claims it afresh.
func TestStoppedWorkWithdrawsItsClaim(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	w.cleanUp(w.eng, n, "abandoned")
	intake(t, w.eng)
	claims := w.comments(n, "")
	claims = slices.DeleteFunc(claims, func(c teamComment) bool { return !strings.Contains(c.Body, "mach:claim") })
	if len(claims) != 1 || !strings.HasPrefix(claims[0].Body, withdrawn+" SLICE-001 revision 1. Its work there was stopped.") {
		t.Fatalf("%+v", claims)
	}
	w.unlabel(n, "mach:building", "erin-eng")
	w.ready("SLICE-001", 1, n, nil, "")
	intake(t, w.eng2)
	if got := dispatch(t, w.eng2, "SLICE-001"); !slices.Equal(got.Tickets, []string{fmt.Sprint(n)}) {
		t.Fatalf("%+v", got)
	}
	if len(w.comments(n, claimedText)) != 1 {
		t.Fatal("the slice was not claimed afresh, once")
	}
}

func TestAReissueOnTheSameMachineClaimsAgain(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	w.cleanUp(w.eng, n, "abandoned")
	intake(t, w.eng)
	if len(w.comments(n, claimedText)) != 0 {
		t.Fatal("the claim was not withdrawn")
	}
	intake(t, w.eng, "--reissue", "SLICE-001")
	if got := dispatch(t, w.eng, "SLICE-001"); !slices.Equal(got.Tickets, []string{fmt.Sprint(n)}) {
		t.Fatalf("%+v", got)
	}
	if len(w.comments(n, claimedText)) != 1 {
		t.Fatal("the slice was not claimed again")
	}
}

// The supervisor dispatches through the same Dispatch with its authorization; the claim is in dispatch itself, so an
// unattended Factory that read the slice before another took it skips it.
func TestASupervisorDispatchesThroughTheSameClaim(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng2)
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	done, err := w.line(w.eng2).Dispatch(DispatchRequest{Slices: []string{"SLICE-001"}, By: "supervisor",
		Authorize: func(*Plan) (bool, string) { return true, "the test's authorization" }})
	if err != nil {
		t.Fatal(err)
	}
	if len(done.Tickets) != 0 || len(done.Refused) != 1 || done.Refused[0].State != "being_built_elsewhere" {
		t.Fatalf("%+v", done)
	}
	if w.hasCell(w.eng2, n) {
		t.Fatal("a ticket was opened")
	}
}

// ---- ReleaseTest ----

// A claim with no activity for longer than intake.claim_stale_days holds nothing: the plan shows it as free to take and
// the next pull takes it. An open pull request from the slice's branch is mentioned.
func TestAStaleClaimIsTakenByPull(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	w.quietDays(w.eng2, 1)
	w.github(func(g *teamGH) {
		g.PRs = []teamPR{{Head: fmt.Sprintf("feature/%d", n), Number: 77, URL: "https://github.com/acme/team-space/pull/77", Author: "ben-pm"}}
	})
	w.later(3)
	intake(t, w.eng2)
	row := planOf(t, w.eng2).Row("SLICE-001")
	if !row.Dispatchable || !regexp.MustCompile(`^Claimed by @erin-eng, no activity for \d+ days: free to take\.$`).MatchString(row.BeingBuiltElsewhere) {
		t.Fatalf("%+v", row)
	}
	report := pullOf(t, w.eng2)
	if len(report.StartNow) != 1 || deref(report.StartNow[0].SliceID) != "SLICE-001" {
		t.Fatalf("%+v", report)
	}
	if !w.hasCell(w.eng2, n) {
		t.Fatal("no ticket was opened")
	}
	notes := ledgerOf(t, w.eng2).Slices["SLICE-001"].Claim.Notes
	if !slices.ContainsFunc(notes, func(s string) bool { return strings.HasPrefix(s, "Taken from @erin-eng") }) ||
		!slices.ContainsFunc(notes, func(s string) bool {
			return strings.Contains(s, "open pull request for SLICE-001 already exists: #77 by @ben-pm")
		}) {
		t.Fatalf("%q", notes)
	}
}

func TestAnEngineerTakesASliceOverByNamingIt(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	intake(t, w.eng2)
	if got := dispatch(t, w.eng2, "--ready"); len(got.Tickets) != 0 {
		t.Fatalf("%+v", got)
	}
	w.signedIn("ada-pm")
	done := dispatch(t, w.eng2, "SLICE-001", "--by-person") // the engineer named it: no plan first, no second yes
	w.signedIn("erin-eng")
	if !slices.Equal(done.Tickets, []string{fmt.Sprint(n)}) {
		t.Fatalf("%+v", done)
	}
	if got := done.Dispatched[0]; got.Branch != fmt.Sprintf("feature/%d-ada-pm", n) || len(got.Notes) == 0 || !strings.HasPrefix(got.Notes[0], "Taken over from @erin-eng") {
		t.Fatalf("both Factories' branches can be on origin at once: %+v", got)
	}
	var logins []string
	for _, c := range w.comments(n, "The MACH Factory is taking over SLICE-001 revision 1") {
		logins = append(logins, c.Login)
	}
	if !slices.Equal(logins, []string{"ada-pm"}) {
		t.Fatalf("%v", logins)
	}
	// Every Factory now reads the slice as the taker's: the rule itself says so.
	var lines strings.Builder
	for _, c := range w.issue(n).Comments {
		lines.WriteString(teamLine(map[string]any{"comment_id": c.ID, "login": c.Login, "id": 1, "type": "User", "app": false,
			"created_at": c.CreatedAt, "updated_at": c.UpdatedAt, "body": c.Body}))
	}
	found := rules.Claims(rules.IssueComments(rules.RawLines(lines.String())))
	holder, err := rules.ClaimHolder(found, "SLICE-001", 1, true, func(string) (bool, error) { return true, nil }, "", "", "")
	if err != nil || holder == nil || holder.Login != "ada-pm" || !holder.Takeover {
		t.Fatalf("%+v %v", holder, err)
	}
}

func TestATakeOverIsNeverUnattended(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	intake(t, w.eng2)
	_, err := w.line(w.eng2).Dispatch(DispatchRequest{Slices: []string{"SLICE-001"}, By: "supervisor", TakeOver: true,
		Authorize: func(*Plan) (bool, string) { return true, "ok" }})
	if err == nil || !strings.Contains(err.Error(), "engineer's explicit word") {
		t.Fatalf("%v", err)
	}
	w.eng2.Env["MACH_EXECUTION_ID"] = "exec-1"
	w.eng2.Mach("product", "dispatch", "SLICE-001", "--take-over").Refused("supervised") // inside a supervised execution nothing is taken over
	delete(w.eng2.Env, "MACH_EXECUTION_ID")
	w.eng2.Mach("product", "dispatch", "--ready", "--take-over").Refused("name-the-slice")
	if w.hasCell(w.eng2, n) {
		t.Fatal("a ticket was opened")
	}
}

// ---- ShippedOnceTest ----

// integrate lands a ticket's work on the project's main as the merge station does: the approved spec, committed on the
// ticket's branch, is merged into main and the ticket is marked merged. It returns the merge commit.
func (w *team) integrate(p *testkit.Project, n int64) string {
	w.t.Helper()
	ticket := fmt.Sprint(n)
	repo := p.Path(".factory", "worktrees", ticket, "repo")
	p.GitIn(repo, "add", "-A")
	p.GitIn(repo, "commit", "-q", "-m", "Build "+ticket)
	path := p.Path(".factory", "worktrees", ticket, "cell.json")
	var cell map[string]any
	if err := store.Read(path, &cell); err != nil {
		w.t.Fatal(err)
	}
	p.Git("merge", "-q", "--no-ff", "-m", "Merge "+ticket, cell["branch"].(string))
	commit := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	cell["stage"], cell["merged"] = "merged", map[string]any{"commit": commit, "at": store.Stamp(w.now()), "method": "merge", "landed_commit": commit}
	if err := store.Write(path, cell); err != nil {
		w.t.Fatal(err)
	}
	return commit
}

// writesSince are the gh calls from the from-th on that write to an issue.
func (w *team) writesSince(from int) [][]string {
	var found [][]string
	for _, c := range w.load().Calls[from:] {
		if len(c) >= 2 && c[0] == "issue" && slices.Contains([]string{"comment", "edit", "close", "reopen"}, c[1]) || slices.Contains(c, "PATCH") {
			found = append(found, c)
		}
	}
	return found
}

const shippedText = "is merged into the integration branch"

// The backstop. Two copies exist (here because one engineer took the slice over); the first lands on the shared main.
// The other copy is stopped before its merge by the belt (its stop is the routing sheet's, stood in here with the
// sentence specs.LandedMessage makes; internal/factory/belt TestACopyWhoseSliceLandedElsewhereStopsBeforeItsMerge
// tests the stop itself). The other Factory writes nothing to the issue that suggests it shipped.
func TestACopyOfASliceThatAlreadyLandedIsNotMerged(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	intake(t, w.eng2)
	dispatch(t, w.eng2, "SLICE-001", "--take-over")
	landed := w.integrate(w.eng, n)
	w.eng.Git("push", "-q", "origin", "main")
	intake(t, w.eng)
	if w.issue(n).State != "closed" || len(w.comments(n, "")) == 0 {
		t.Fatalf("the issue of the slice that shipped is %s", w.issue(n).State)
	}
	shipped := func() int {
		count := 0
		for _, c := range w.issue(n).Comments {
			if strings.Contains(c.Body, shippedText) {
				count++
			}
		}
		return count
	}
	if shipped() != 1 {
		t.Fatalf("%d shipped comments", shipped())
	}
	w.eng2.Git("fetch", "-q", "origin")
	var cell struct {
		Product struct {
			SpecSHA256 string `json:"spec_sha256"`
		} `json:"product"`
	}
	_ = store.Read(w.eng2.Path(".factory", "worktrees", fmt.Sprint(n), "cell.json"), &cell)
	found, err := specs.AlreadyLanded(context.Background(), w.eng2.Dir, "SLICE-001", cell.Product.SpecSHA256, []string{"refs/heads/main", "refs/remotes/origin/main"})
	if err != nil || found == nil || found.Commit != landed {
		t.Fatalf("%+v %v", found, err)
	}
	said := specs.LandedMessage("SLICE-001", found)
	if !strings.HasPrefix(said, fmt.Sprintf("SLICE-001 was already shipped from another Factory (merged as %s). This copy was not merged.", landed[:12])) {
		t.Fatal(said)
	}
	n2 := w.needs()
	n2.NextStep = func(_ context.Context, _, ticket string, _ bool) Step {
		return Step{Action: "stop", Stop: true, Needs: "landed-elsewhere", Reason: said, Stage: "spec-ready"}
	}
	w.eng2.Root = tree(n2)
	calls := len(w.load().Calls)
	row := planOf(t, w.eng2).Row("SLICE-001")
	if row.State != "active" || !row.NeedsPerson || row.WaitingFor != "landed-elsewhere" {
		t.Fatalf("%+v", row)
	}
	w.eng2.Mach("product", "reconcile").OK()
	if got := w.writesSince(calls); len(got) != 0 {
		t.Fatalf("the second Factory wrote to GitHub: %q", got)
	}
	if shipped() != 1 {
		t.Fatalf("%d shipped comments", shipped())
	}
}

func TestANewerRevisionThanTheOneThatLandedIsNewWork(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	w.integrate(w.eng, n)
	var cell struct {
		Product struct {
			SpecSHA256 string `json:"spec_sha256"`
		} `json:"product"`
	}
	_ = store.Read(w.eng.Path(".factory", "worktrees", fmt.Sprint(n), "cell.json"), &cell)
	ctx, main := context.Background(), []string{"refs/heads/main"}
	if found, _ := specs.AlreadyLanded(ctx, w.eng.Dir, "SLICE-001", cell.Product.SpecSHA256, main); found == nil || found.Ref != "refs/heads/main" {
		t.Fatalf("%+v", found)
	}
	if found, _ := specs.AlreadyLanded(ctx, w.eng.Dir, "SLICE-001", strings.Repeat("0", 64), main); found != nil {
		t.Fatalf("another revision is new work: %+v", found)
	}
	if found, _ := specs.AlreadyLanded(ctx, w.eng.Dir, "SLICE-002", cell.Product.SpecSHA256, main); found != nil {
		t.Fatalf("another slice is new work: %+v", found)
	}
}

// ---- SplitChainTest ----

// The second Factory took in SLICE-001 and SLICE-002 (which depends on it) while both were ready. The first Factory
// built and merged SLICE-001. On the second machine, with the merge pulled, the plan reads SLICE-001's approved spec on
// the integration branch: SLICE-001 is done (built elsewhere, nothing written to its issue from here) and SLICE-002 can
// be dispatched.
func TestASliceWhoseDependencyShippedFromAnotherMachineCanBeBuilt(t *testing.T) {
	w := newTeam(t)
	first := w.ready("SLICE-001", 1, 0, nil, "")
	w.ready("SLICE-002", 1, 0, []int{int(first)}, "")
	intake(t, w.eng2)
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	w.integrate(w.eng, first)
	w.eng.Git("push", "-q", "origin", "main")
	w.eng2.Git("pull", "-q", "--ff-only")
	intake(t, w.eng2)
	calls := len(w.load().Calls)
	plan := planOf(t, w.eng2)
	if row := plan.Row("SLICE-002"); !row.Dispatchable {
		t.Fatalf("SLICE-002 on the second machine: %s: %q", row.State, row.Reasons)
	}
	if row := plan.Row("SLICE-001"); row.State != "completed" || row.Dispatchable || len(row.Reasons) == 0 || !strings.Contains(row.Reasons[0], "Another Factory built it") {
		t.Fatalf("%+v", row)
	}
	intake(t, w.eng2)
	if got := w.writesSince(calls); len(got) != 0 {
		t.Fatalf("the second Factory wrote to GitHub: %q", got)
	}
}

// Only the revision this Factory took in counts: an older spec of the dependency on the branch is not it.
func TestADependencyMergedAtAnotherRevisionStillWaits(t *testing.T) {
	w := newTeam(t)
	first := w.ready("SLICE-001", 1, 0, nil, "")
	w.ready("SLICE-002", 1, 0, []int{int(first)}, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	w.integrate(w.eng, first)
	w.eng.Git("push", "-q", "origin", "main")
	w.eng2.Git("pull", "-q", "--ff-only")
	w.unlabel(first, "mach:building", "erin-eng")
	w.ready("SLICE-001", 2, first, nil, "\nA clarification.\n")
	intake(t, w.eng2)
	plan := planOf(t, w.eng2)
	if row := plan.Row("SLICE-001"); row.State == "completed" {
		t.Fatalf("%+v", row)
	}
	if row := plan.Row("SLICE-002"); row.Dispatchable {
		t.Fatalf("%+v", row)
	}
}

// ---- SignOfLifeTest ----

// A Factory that holds a claim and whose work on the slice has really moved posts a sign of life, at most once per half
// the quiet spell, so a slow build whose branch is not on GitHub keeps its claim. Days pass here: GitHub and both
// Factories' clock move on by the same amount; commits in the ticket are dated in that time.

// signTeam is two Factories with a quiet spell of 3 days (a sign is due once the claim's last activity is a day and a
// half old), and SLICE-001 dispatched on the first.
func signTeam(t *testing.T) (*team, int64) {
	t.Helper()
	w := newTeam(t)
	for _, p := range []*testkit.Project{w.eng, w.eng2} {
		w.quietDays(p, 3)
	}
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	if got := dispatch(t, w.eng, "SLICE-001"); !slices.Equal(got.Tickets, []string{fmt.Sprint(n)}) {
		t.Fatalf("%+v", got)
	}
	return w, n
}

// workMoves is a commit on the slice's branch in the first Factory's ticket, dated days after the start.
func (w *team) workMoves(n int64, days float64) {
	w.t.Helper()
	repo := w.eng.Path(".factory", "worktrees", fmt.Sprint(n), "repo")
	stamp := teamStart.Add(time.Duration(days * float64(24*time.Hour))).Format(time.RFC3339)
	if err := os.WriteFile(filepath.Join(repo, fmt.Sprintf("progress-%v.txt", days)), []byte(stamp+"\n"), 0o644); err != nil {
		w.t.Fatal(err)
	}
	for _, argv := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "work at " + stamp}} {
		cmd := exec.Command("git", append([]string{"-C", repo}, argv...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
		if out, err := cmd.CombinedOutput(); err != nil {
			w.t.Fatalf("%v: %s", err, out)
		}
	}
}

func (w *team) signs(n int64) []teamComment {
	var found []teamComment
	for _, c := range w.issue(n).Comments {
		if strings.Contains(c.Body, "<!-- mach:alive v1 ") {
			found = append(found, c)
		}
	}
	return found
}

func (w *team) alive() Alive {
	c := ledgerOf(w.t, w.eng).Slices["SLICE-001"].Claim
	if c == nil || c.Alive == nil {
		return Alive{}
	}
	return *c.Alive
}

func issuesAlive(token, moved, due string) issues.AliveRequest {
	return issues.AliveRequest{Repository: teamRepo, SliceID: "SLICE-001", Token: token, Revision: 1, MovedAt: moved, DueBefore: due}
}

var signRE = regexp.MustCompile(`^The MACH Factory that claimed SLICE-001 revision 1 is still building it: its work last moved at ` +
	`\d{4}-\d\d-\d\d \d\d:\d\d UTC\.\n\n<!-- mach:alive v1 slice=SLICE-001 revision=1 factory=[0-9a-f]{16} moved=`)

func TestASlowBuildThatKeepsMovingKeepsItsClaim(t *testing.T) {
	w, n := signTeam(t)
	w.workMoves(n, 1.5)
	w.later(2)
	intake(t, w.eng)
	signs := w.signs(n)
	if len(signs) != 1 || signs[0].Login != "erin-eng" || !signRE.MatchString(signs[0].Body) {
		t.Fatalf("%+v", signs)
	}
	w.workMoves(n, 3.5)
	w.later(4) // more than claim_stale_days after the claim
	intake(t, w.eng)
	if len(w.signs(n)) != 2 {
		t.Fatalf("%+v", w.signs(n))
	}
	intake(t, w.eng2)
	row := planOf(t, w.eng2).Row("SLICE-001")
	if row.Dispatchable || !strings.HasPrefix(row.BeingBuiltElsewhere, "SLICE-001 is being built by @erin-eng since ") {
		t.Fatalf("%+v", row)
	}
	if report := pullOf(t, w.eng2); len(report.StartNow) != 0 {
		t.Fatalf("%+v", report.StartNow)
	}
	if w.hasCell(w.eng2, n) || len(w.comments(n, claimedText)) != 1 {
		t.Fatal("the slice was taken by the second Factory")
	}
}

func TestABuildThatHasNotMovedPostsNothingAndGoesStale(t *testing.T) {
	w, n := signTeam(t)
	w.later(2)
	intake(t, w.eng)
	w.later(4)
	intake(t, w.eng)
	if len(w.signs(n)) != 0 {
		t.Fatalf("%+v", w.signs(n))
	}
	intake(t, w.eng2)
	row := planOf(t, w.eng2).Row("SLICE-001")
	if !regexp.MustCompile(`^Claimed by @erin-eng, no activity for \d+ days: free to take\.$`).MatchString(row.BeingBuiltElsewhere) {
		t.Fatalf("%+v", row)
	}
	report := pullOf(t, w.eng2)
	if len(report.StartNow) != 1 || deref(report.StartNow[0].SliceID) != "SLICE-001" {
		t.Fatalf("%+v", report)
	}
	if !w.hasCell(w.eng2, n) {
		t.Fatal("the stale slice was not taken")
	}
}

func TestNoSignOfLifeMoreOftenThanTheInterval(t *testing.T) {
	w, n := signTeam(t)
	w.workMoves(n, 1.5)
	w.later(2)
	intake(t, w.eng)
	checked := deref(w.alive().CheckedAt)
	w.workMoves(n, 2.2)
	w.later(2.5)
	intake(t, w.eng)
	w.eng.Mach("product", "reconcile").OK()
	if len(w.signs(n)) != 1 || deref(w.alive().CheckedAt) != checked || checked == "" {
		t.Fatalf("a sign was looked for before it was due: %d signs, checked %q then %q", len(w.signs(n)), checked, deref(w.alive().CheckedAt))
	}
	// The ticket station refuses too, from what GitHub says: a sign was posted after DueBefore.
	tr, err := w.needs().tickets().Open(context.Background(), w.eng.Dir, os.Getenv, w.now, "github")
	if err != nil {
		t.Fatal(err)
	}
	day := func(d float64) string {
		return teamStart.Add(time.Duration(d * float64(24*time.Hour))).Format("2006-01-02T15:04:05Z")
	}
	done, err := tr.SliceAlive(n, issuesAlive(w.token(w.eng), day(2.4), day(1.9)))
	if err != nil || done.Status != "skipped" || done.Kind != "not_due" || done.Posted {
		t.Fatalf("%+v %v", done, err)
	}
	// Another Factory's token never posts for a claim it does not hold.
	done, err = tr.SliceAlive(n, issuesAlive("0123456789abcdef", day(2.4), day(2.4)))
	if err != nil || done.Kind != "not_held" {
		t.Fatalf("%+v %v", done, err)
	}
	if len(w.signs(n)) != 1 {
		t.Fatalf("%+v", w.signs(n))
	}
}

func TestAFailedPostDoesNotFailThePlan(t *testing.T) {
	w, n := signTeam(t)
	w.workMoves(n, 1.5)
	w.fail(true, false, "issue comment")
	w.later(2)
	intake(t, w.eng)
	if plan := planOf(t, w.eng); plan.Slices[0].State != "active" {
		t.Fatalf("%+v", plan.Slices[0])
	}
	if len(w.signs(n)) != 0 || deref(w.alive().Kind) != "network" || deref(w.alive().NextAt) == "" {
		t.Fatalf("%+v", w.alive())
	}
	w.later(2.01) // within the hour: not tried again
	intake(t, w.eng)
	if len(w.signs(n)) != 0 {
		t.Fatal("tried again within the hour")
	}
	w.later(2.1)
	intake(t, w.eng)
	if len(w.signs(n)) != 1 || w.alive().Kind != nil {
		t.Fatalf("%d signs, %+v", len(w.signs(n)), w.alive())
	}
}
