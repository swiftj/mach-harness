package intake

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mach/internal/factory/intake/specs"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/proc"
	"mach/internal/testkit"
)

// From 0.38.1's tests/test_epic_view.py: the Factory's one comment on an epic's issue saying how the epic works today, written
// through the intake's outbox when a slice from an issue ships. GitHub is a stand-in gh: this test binary itself, started
// by a script testkit puts on PATH, keeping one repository's issues and comments in a JSON file. The Factory is signed
// in as erin-eng.

const epicViewGHEnv = "MACH_EPICVIEW_GH"

func init() {
	if path := os.Getenv(epicViewGHEnv); path != "" {
		os.Exit(epicViewGH(path, os.Args[1:]))
	}
}

type evComment struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Body  string `json:"body"`
}

type evIssue struct {
	Number   int64       `json:"number"`
	State    string      `json:"state"`
	Title    string      `json:"title"`
	Body     string      `json:"body"`
	Labels   []string    `json:"labels"`
	Comments []evComment `json:"comments"`
}

type evState struct {
	Repo        string              `json:"repo"`
	Me          string              `json:"me"`
	Issues      map[string]*evIssue `json:"issues"`
	NextComment int64               `json:"next_comment"`
	Calls       [][]string          `json:"calls"`
	Fail        map[string]string   `json:"fail"` // "api user" -> what gh says on stderr, once
}

// epicViewGH answers one gh call from the state file.
func epicViewGH(path string, argv []string) int {
	var s evState
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &s) != nil {
		fmt.Fprintln(os.Stderr, "the stand-in's state cannot be read")
		return 3
	}
	s.Calls = append(s.Calls, argv)
	defer func() {
		out, _ := json.Marshal(s)
		_ = os.WriteFile(path, out, 0o644)
	}()
	var args []string
	for i := 0; i < len(argv); i++ {
		switch argv[i] {
		case "-H":
			i++
		case "--paginate":
		default:
			args = append(args, argv[i])
		}
	}
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "unknown command")
		return 1
	}
	if msg, ok := s.Fail[args[0]+" "+args[1]]; ok {
		delete(s.Fail, args[0]+" "+args[1])
		fmt.Fprintln(os.Stderr, msg)
		return 1
	}
	value := func(flag string) string {
		if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
			return args[i+1]
		}
		return ""
	}
	print := func(v any) int {
		out, _ := json.Marshal(v)
		fmt.Println(string(out))
		return 0
	}
	issue := func(n string) *evIssue {
		if is := s.Issues[n]; is != nil {
			return is
		}
		fmt.Fprintln(os.Stderr, "GraphQL: Could not resolve to an issue")
		return nil
	}
	switch args[0] {
	case "repo":
		return print(map[string]any{"nameWithOwner": s.Repo})
	case "issue":
		if len(args) < 3 {
			return 1
		}
		is := issue(args[2])
		if is == nil {
			return 1
		}
		switch args[1] {
		case "view":
			if value("--json") == "comments" {
				list := []map[string]any{}
				for _, c := range is.Comments {
					list = append(list, map[string]any{"body": c.Body})
				}
				return print(map[string]any{"comments": list})
			}
			return print(map[string]any{"number": is.Number, "url": "https://github.com/" + s.Repo + "/issues/" + args[2]})
		case "edit":
			if add := value("--add-label"); add != "" && !slices.Contains(is.Labels, add) {
				is.Labels = append(is.Labels, add)
			}
			if remove := value("--remove-label"); remove != "" {
				is.Labels = slices.DeleteFunc(is.Labels, func(l string) bool { return l == remove })
			}
			return 0
		case "comment":
			body, err := os.ReadFile(value("--body-file"))
			if err != nil {
				return 1
			}
			s.NextComment++
			is.Comments = append(is.Comments, evComment{ID: s.NextComment, Login: s.Me, Body: string(body)})
			return 0
		case "close":
			is.State = "CLOSED"
			return 0
		}
	case "api":
		if args[1] == "--method" && len(args) > 3 && args[2] == "PATCH" {
			id, _ := strconv.ParseInt(args[3][strings.LastIndex(args[3], "/")+1:], 10, 64)
			var payload struct {
				Body string `json:"body"`
			}
			data, err := os.ReadFile(value("--input"))
			if err != nil || json.Unmarshal(data, &payload) != nil {
				return 1
			}
			for _, is := range s.Issues {
				for i := range is.Comments {
					if is.Comments[i].ID == id {
						is.Comments[i].Body = payload.Body
						return 0
					}
				}
			}
			fmt.Fprintln(os.Stderr, "HTTP 404: Not Found")
			return 1
		}
		if args[1] == "user" {
			return print(map[string]any{"login": s.Me})
		}
		rest, ok := strings.CutPrefix(args[1], "repos/"+s.Repo+"/issues/")
		if !ok {
			break
		}
		number, tail, _ := strings.Cut(rest, "/")
		is := issue(number)
		if is == nil {
			return 1
		}
		switch {
		case strings.HasPrefix(tail, "comments"):
			for _, c := range is.Comments {
				print(map[string]any{"comment_id": c.ID, "login": c.Login, "body": c.Body})
			}
			return 0
		case strings.HasPrefix(tail, "sub_issues"):
			return 0
		case tail == "":
			return print(map[string]any{"number": is.Number, "state": is.State, "title": is.Title, "body": is.Body, "labels": is.Labels,
				"updated_at": "2026-12-01T00:00:00Z"})
		}
	}
	fmt.Fprintln(os.Stderr, "unknown command")
	return 1
}

// epicViewWorld is a project whose origin is acme/app on GitHub, the stand-in gh holding EPIC-001's issue #41, and the
// project's intake.
type epicViewWorld struct {
	t     *testing.T
	p     *testkit.Project
	l     *Line
	state string
}

const evRepo = "acme/app"

func newEpicViewWorld(t *testing.T, config map[string]any) *epicViewWorld {
	t.Helper()
	p := testkit.New(t)
	p.Git("remote", "add", "origin", "git@github.com:"+evRepo+".git")
	if config != nil {
		p.Record(".factory/config.json", config)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w := &epicViewWorld{t: t, p: p, state: filepath.Join(t.TempDir(), "gh.json")}
	w.save(evState{Repo: evRepo, Me: "erin-eng", Issues: map[string]*evIssue{}, NextComment: 9000, Fail: map[string]string{}})
	w.epic(41, "EPIC-001", "Team membership")
	p.Program("gh", epicViewGHEnv+"="+proc.Quote(w.state)+" exec "+proc.Quote(exe)+` "$@"`)
	w.l = open(t, p, standIns())
	return w
}

func (w *epicViewWorld) load() evState {
	w.t.Helper()
	var s evState
	data, err := os.ReadFile(w.state)
	if err != nil || json.Unmarshal(data, &s) != nil {
		w.t.Fatalf("the stand-in's state cannot be read: %v", err)
	}
	return s
}

func (w *epicViewWorld) save(s evState) {
	w.t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(w.state, data, 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *epicViewWorld) change(f func(s *evState)) {
	s := w.load()
	f(&s)
	w.save(s)
}

// epic puts an epic's issue on GitHub as Product Studio writes it.
func (w *epicViewWorld) epic(number int64, epicID, title string) {
	body, err := rules.EpicIssueBody(epicID, []string{"Only invited people can join"}, nil, false)
	if err != nil {
		w.t.Fatal(err)
	}
	w.change(func(s *evState) {
		s.Issues[fmt.Sprint(number)] = &evIssue{Number: number, State: "OPEN", Title: title, Body: body, Labels: []string{"mach:epic"}, Comments: []evComment{}}
	})
}

func (w *epicViewWorld) head() string { return strings.TrimSpace(w.p.Git("rev-parse", "main")) }

// shipSpec commits a slice's spec on main, as merging its ticket leaves it. effects replaces the spec's "None." under
// "Effects on shipped behaviour" when it is not "".
func (w *epicViewWorld) shipSpec(sliceID, title string, epic specs.Epic, issue int, effects string) {
	w.t.Helper()
	spec := strings.ReplaceAll(fixtureText(w.t, "SLICE-001", "spec.md"), "SLICE-001", sliceID)
	if effects != "" {
		spec = strings.Replace(spec, "## Effects on shipped behaviour\n\nNone.", "## Effects on shipped behaviour\n\n"+effects, 1)
	}
	headed, err := specs.WithHeader(spec, specs.Header(epic, issue, nil))
	if err != nil {
		w.t.Fatal(err)
	}
	w.p.Write("specs/slices/"+sliceID+"-"+strings.ToLower(strings.ReplaceAll(title, " ", "-"))+".md", headed)
	w.p.Commit("Ship " + sliceID)
}

// ship is a slice from an issue merged: its spec on main, its entry in the ledger, the plan seeing it completed, and
// one pass of the outbox. epicIssue 0 is an epic with no issue; sliceIssue 0 is a slice from a ready folder.
func (w *epicViewWorld) ship(sliceID, title, epicID, epicTitle string, epicIssue, sliceIssue int, effects string) {
	w.t.Helper()
	w.shipSpec(sliceID, title, specs.Epic{ID: epicID, Title: epicTitle, Issue: epicIssue}, sliceIssue, effects)
	e := &Entry{SliceID: sliceID, Definition: Definition{Revision: 1, Title: ptr(title), Epic: EpicRef{EpicID: ptr(epicID), Title: ptr(epicTitle)}}}
	if epicIssue != 0 {
		e.Epic.Issue = ptr(epicIssue)
	}
	if sliceIssue != 0 {
		e.Source, e.Repository, e.Issue, e.TicketID = "github", ptr(evRepo), ptr(sliceIssue), ptr(fmt.Sprint(sliceIssue))
		w.change(func(s *evState) {
			s.Issues[fmt.Sprint(sliceIssue)] = &evIssue{Number: int64(sliceIssue), State: "OPEN", Title: title, Body: "slice",
				Labels: []string{"mach:slice", "mach:ready"}, Comments: []evComment{}}
		})
	} else {
		e.Source, e.TicketID = "folder", ptr("LOCAL-001")
	}
	led := w.l.Read()
	led.Slices[sliceID] = e
	rows := map[string]*Row{}
	head := w.head()
	for id := range led.Slices {
		rows[id] = &Row{SliceID: id, State: "completed", IntegratedCommit: ptr(head)}
	}
	if err := w.l.record(led, rows); err != nil {
		w.t.Fatal(err)
	}
	w.l.SendStatus(nil)
}

// views is the comments on an issue that carry the epic view's marker.
func (w *epicViewWorld) views(issue int) []evComment {
	var out []evComment
	for _, c := range w.load().Issues[fmt.Sprint(issue)].Comments {
		if rules.EpicViewMarker(c.Body) != nil {
			out = append(out, c)
		}
	}
	return out
}

func (w *epicViewWorld) epicWrites() map[string]*StatusWrite {
	out := map[string]*StatusWrite{}
	for k, s := range w.l.Read().Status {
		if s.Moment == epicViewKind {
			out[k] = s
		}
	}
	return out
}

func (w *epicViewWorld) writeStates() []string {
	var out []string
	for _, k := range sortedMapKeys(w.epicWrites()) {
		s := w.epicWrites()[k]
		out = append(out, s.State+"/"+deref(s.Kind))
	}
	return out
}

// The first ship posts the comment as the Factory's account; the next ship edits that comment in place. A pass again,
// or a write whose answer was lost, writes nothing twice. The epic's issue only ever gets these calls.
// 0.38.1's tests/test_epic_view.py FactoryCommentTest and BoundariesTest.
func TestEpicViewTheFirstShipPostsItAndTheNextReplacesIt(t *testing.T) {
	w := newEpicViewWorld(t, nil)
	w.ship("SLICE-001", "Invite a teammate", "EPIC-001", "Team membership", 41, 57, "")
	views := w.views(41)
	if len(views) != 1 || views[0].Login != "erin-eng" {
		t.Fatalf("views: %+v", views)
	}
	m := rules.EpicViewMarker(views[0].Body)
	if m.EpicID != "EPIC-001" || m.Commit != w.head() || !m.Intact {
		t.Fatalf("marker %+v, head %s", m, w.head())
	}
	for _, want := range []string{rules.EpicViewHeading, rules.EpicViewLead, "`SLICE-001/FR-01`"} {
		if !strings.Contains(views[0].Body, want) {
			t.Errorf("the view lacks %q", want)
		}
	}
	if w.load().Issues["57"].State != "CLOSED" {
		t.Error("the slice's own issue is not closed")
	}
	first := views[0].ID
	before := len(w.load().Issues["41"].Comments)

	w.ship("SLICE-002", "Second", "EPIC-001", "Team membership", 41, 58, "")
	s := w.load()
	if len(s.Issues["41"].Comments) != before {
		t.Fatalf("a second comment: %+v", s.Issues["41"].Comments)
	}
	again := w.views(41)
	if len(again) != 1 || again[0].ID != first || rules.EpicViewMarker(again[0].Body).Commit != w.head() || !strings.Contains(again[0].Body, "`SLICE-002/FR-01`") {
		t.Fatalf("not replaced in place: %+v", again)
	}
	var patches [][]string
	for _, c := range s.Calls {
		if len(c) > 2 && c[0] == "api" && c[1] == "--method" && c[2] == "PATCH" {
			patches = append(patches, c)
		}
	}
	if len(patches) != 1 || !slices.Contains(patches[0], fmt.Sprintf("repos/%s/issues/comments/%d", evRepo, first)) {
		t.Fatalf("patches: %v", patches)
	}
	if got := w.writeStates(); !slices.Equal(got, []string{"done/", "done/"}) {
		t.Fatalf("epic writes: %v", got)
	}
	// The epic's issue is read, commented on and its own comment edited; never closed, edited, labelled or deleted.
	for _, c := range s.Calls {
		joined := strings.Join(c, " ")
		if strings.Contains(joined, "DELETE") || strings.HasPrefix(joined, "issue edit 41") || strings.HasPrefix(joined, "issue close 41") || strings.HasPrefix(joined, "label") {
			t.Errorf("a call the epic view never makes: %v", c)
		}
	}

	// Another pass writes nothing.
	calls := len(s.Calls)
	w.l.SendStatus(nil)
	for _, c := range w.load().Calls[calls:] {
		if strings.HasPrefix(strings.Join(c, " "), "issue comment") || slices.Contains(c, "PATCH") {
			t.Fatalf("a pass again wrote: %v", c)
		}
	}
	// The write happened but its answer was lost: the ledger still says pending, and the next try finds it by its marker.
	led := w.l.Read()
	var key string
	for k, s := range led.Status {
		if s.Moment == epicViewKind && deref(s.SliceID) == "SLICE-002" {
			key = k
		}
	}
	led.Status[key].State, led.Status[key].DoneAt = "pending", nil
	if err := w.l.Save(led); err != nil {
		t.Fatal(err)
	}
	w.l.SendStatus(nil)
	if len(w.views(41)) != 1 || w.l.Read().Status[key].Outcome != "already_done" || w.l.Read().Status[key].State != "done" {
		t.Fatalf("%+v", w.l.Read().Status[key])
	}
}

// GitHub out of reach at the view's write: the slice ships all the same, the write waits, and the next pass makes it.
func TestEpicViewAFailedWriteIsTriedAgainAndBlocksNothing(t *testing.T) {
	w := newEpicViewWorld(t, nil)
	w.change(func(s *evState) { s.Fail["api user"] = "error connecting to api.github.com" })
	w.ship("SLICE-001", "Invite a teammate", "EPIC-001", "Team membership", 41, 57, "")
	if w.load().Issues["57"].State != "CLOSED" {
		t.Fatal("the slice did not ship")
	}
	writes := w.epicWrites()
	if len(writes) != 1 {
		t.Fatalf("%v", writes)
	}
	for _, s := range writes {
		if s.State != "pending" || deref(s.Kind) != "network" || s.Attempts != 1 {
			t.Fatalf("%+v", s)
		}
	}
	if len(w.views(41)) != 0 {
		t.Fatal("a view was written")
	}
	w.l.SendStatus(nil)
	if got := w.writeStates(); !slices.Equal(got, []string{"done/"}) || len(w.views(41)) != 1 {
		t.Fatalf("%v, %d views", got, len(w.views(41)))
	}
}

// tickets.github.status_comments false: no view is queued, the slice still ships, and the ticket station writes none
// whoever asks.
func TestEpicViewCommentsOffWritesNoView(t *testing.T) {
	w := newEpicViewWorld(t, map[string]any{"tickets": map[string]any{"provider": "local", "github": map[string]any{"status_comments": false}}})
	w.ship("SLICE-001", "Invite a teammate", "EPIC-001", "Team membership", 41, 57, "")
	if len(w.views(41)) != 0 || len(w.epicWrites()) != 0 {
		t.Fatalf("a view with comments off: %v", w.writeStates())
	}
	if !slices.Contains(w.load().Issues["57"].Labels, "mach:shipped") {
		t.Fatalf("labels %v", w.load().Issues["57"].Labels)
	}
	tr, err := issues.New().Open(w.l.Ctx, w.p.Dir, os.Getenv, w.p.Now, "github")
	if err != nil {
		t.Fatal(err)
	}
	got, err := tr.EpicView(41, evRepo, "EPIC-001", w.head(), "### How it works\n")
	if err != nil || got.Comment != "off" {
		t.Fatalf("%+v %v", got, err)
	}
	if len(w.views(41)) != 0 {
		t.Fatal("the ticket station wrote a view")
	}
}

// A slice that replaces another epic's rule refreshes that epic's view too, and each view says what replaced what.
func TestEpicViewAReplacedRuleRefreshesTheOtherEpicsView(t *testing.T) {
	w := newEpicViewWorld(t, nil)
	w.epic(42, "EPIC-002", "Returns")
	w.ship("SLICE-001", "Invite a teammate", "EPIC-001", "Lending", 41, 57, "")
	before := w.views(41)[0].Body
	w.ship("SLICE-002", "Returns replace the seat rule", "EPIC-002", "Returns", 42, 58,
		"| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n| SLICE-001/FR-01 | replaced | FR-01 | |")
	lent, returned := w.views(41), w.views(42)
	if len(lent) != 1 || len(returned) != 1 || lent[0].Body == before {
		t.Fatalf("lending %d, returns %d, changed %v", len(lent), len(returned), lent[0].Body != before)
	}
	for _, want := range []string{"No longer in force", "replaced by `SLICE-002/FR-01` (EPIC-002)"} {
		if !strings.Contains(lent[0].Body, want) {
			t.Errorf("the lending view lacks %q:\n%s", want, lent[0].Body)
		}
	}
	if !strings.Contains(returned[0].Body, "replaces `SLICE-001/FR-01` (EPIC-001)") {
		t.Errorf("the returns view:\n%s", returned[0].Body)
	}
	var epics []string
	for _, s := range w.epicWrites() {
		if deref(s.SliceID) == "SLICE-002" {
			epics = append(epics, s.EpicID)
		}
	}
	slices.Sort(epics)
	if !slices.Equal(epics, []string{"EPIC-001", "EPIC-002"}) {
		t.Fatalf("%v", epics)
	}
}

// An epic issue Product Studio did not write gets nothing, and the write is given up as refused; a slice from a ready
// folder queues no view and reads no comments; another account's comment with the marker is never touched.
func TestEpicViewOnlyOnAStudioEpicAndOnlyItsOwnComment(t *testing.T) {
	t.Run("not Product Studio's epic", func(t *testing.T) {
		w := newEpicViewWorld(t, nil)
		w.change(func(s *evState) { s.Issues["41"].Labels = []string{} })
		w.ship("SLICE-001", "Invite a teammate", "EPIC-001", "Team membership", 41, 57, "")
		if len(w.views(41)) != 0 || !slices.Equal(w.writeStates(), []string{"gave_up/refused"}) {
			t.Fatalf("%v", w.writeStates())
		}
	})
	t.Run("a ready folder", func(t *testing.T) {
		w := newEpicViewWorld(t, nil)
		w.ship("SLICE-001", "Invite a teammate", "EPIC-001", "Team membership", 41, 0, "")
		if len(w.epicWrites()) != 0 {
			t.Fatalf("%v", w.writeStates())
		}
		for _, c := range w.load().Calls {
			if c[0] == "api" && strings.Contains(strings.Join(c, " "), "comments") {
				t.Fatalf("comments read: %v", c)
			}
		}
	})
	t.Run("another account's comment", func(t *testing.T) {
		w := newEpicViewWorld(t, nil)
		forged, err := rules.EpicViewComment("EPIC-001", strings.Repeat("0", 40), "### Not the Factory's\n", rules.IssueBodyLimit)
		if err != nil {
			t.Fatal(err)
		}
		w.change(func(s *evState) {
			s.Issues["41"].Comments = append(s.Issues["41"].Comments, evComment{ID: 1, Login: "ada-pm", Body: forged})
		})
		w.ship("SLICE-001", "Invite a teammate", "EPIC-001", "Team membership", 41, 57, "")
		views := w.views(41)
		if len(views) != 2 || views[0].Login != "ada-pm" || views[0].Body != forged || views[1].Login != "erin-eng" || views[1].Body == forged {
			t.Fatalf("%+v", views)
		}
	})
}
