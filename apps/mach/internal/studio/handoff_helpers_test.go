package studio

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// Product managers on one GitHub: each a testkit project whose origin is acme/team-space, all sharing one tracker.Fake
// (0.38.1's tests/test_mach_product_issues.py IssuesBase and test_team_studio.py TwoProductManagers). Which account the
// Fake is signed in as is switched with as().

const teamRepo = "acme/team-space"

// hub is the shared GitHub, with the stand-in's three accounts in mind: Ada signed in.
func hub() *tracker.Fake { return tracker.NewFake(teamRepo, "ada-pm") }

// pmOn is a product manager's clone on gh's repository.
func pmOn(t *testing.T, gh tracker.GitHub) *testkit.Project {
	t.Helper()
	p := studioWith(t, gh)
	p.Git("remote", "add", "origin", "https://github.com/"+teamRepo+".git")
	return p
}

// as signs gh in as login and returns p, so a step reads "as(gh, "ben-pm", b)".
func as(gh *tracker.Fake, login string, p *testkit.Project) *testkit.Project {
	gh.Login = login
	return p
}

// projectAndEpic is IssuesBase.project_and_epic.
func projectAndEpic(t *testing.T, p *testkit.Project) {
	t.Helper()
	ok(t, p, "project", "init", "--id", "team-space", "--name", "Team Space", "--vision", "Teams work together.", "--outcome", "Teams can work together")
	ok(t, p, "epic", "add", "--title", "Team membership", "--criterion", "Only invited people can join")
}

// drafted is a new slice of EPIC-001 with its spec and why written: IssuesBase.drafted.
func drafted(t *testing.T, p *testkit.Project, title string, deps ...string) string {
	t.Helper()
	return draftedIn(t, p, "EPIC-001", title, deps...)
}

func draftedIn(t *testing.T, p *testkit.Project, epic, title string, deps ...string) string {
	t.Helper()
	args := []string{"slice", "new", "--epic", epic, "--title", title}
	for _, d := range deps {
		args = append(args, "--depends-on", d)
	}
	id := at(ok(t, p, args...), "slice", "slice_id").(string)
	written(t, p, id, title)
	return id
}

// specPath is the slice's spec file in the draft, as its work order names it, or the one file with its ID before the
// work order names one.
func specPath(t *testing.T, p *testkit.Project, id string) string {
	t.Helper()
	if named := workOrder(t, p, id).SpecPath; named != nil {
		return filepath.ToSlash(filepath.Join(".factory/studio/draft", *named))
	}
	found, _ := filepath.Glob(p.Path(".factory/studio/draft/specs/slices", id+"-*.md"))
	if len(found) != 1 {
		t.Fatalf("%s has %d spec files", id, len(found))
	}
	rel, _ := filepath.Rel(p.Dir, found[0])
	return filepath.ToSlash(rel)
}

// rewrite adds text to the end of a slice's spec.
func rewrite(t *testing.T, p *testkit.Project, id, extra string) {
	t.Helper()
	path := specPath(t, p, id)
	p.Write(path, p.Read(path)+extra)
}

func readyAs(t *testing.T, p *testkit.Project, id string) obj {
	t.Helper()
	return ok(t, p, "slice", "ready", id)
}

// refusedAs is the refusal's message and next step, failing unless the command was refused under code.
func refusedAs(t *testing.T, p *testkit.Project, code string, args ...string) string {
	t.Helper()
	msg, next := p.Mach(append([]string{"studio"}, args...)...).Refused(code)
	return msg + " " + next
}

// refusedAny is a refusal under whatever code, its code and words.
func refusedAny(t *testing.T, p *testkit.Project, args ...string) (code, words string) {
	t.Helper()
	r := p.Mach(append([]string{"studio"}, args...)...)
	if r.Code != 1 {
		t.Fatalf("studio %v: not refused (exit %d): %s %s", args, r.Code, r.Stdout, r.Stderr)
	}
	var out struct {
		Refused struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Next    string `json:"next"`
		} `json:"refused"`
	}
	r.Into(&out)
	return out.Refused.Code, out.Refused.Message + " " + out.Refused.Next
}

func list(v any) []any { l, _ := v.([]any); return l }

// row is the status row of a slice.
func statusRow(t *testing.T, p *testkit.Project, id string) obj {
	t.Helper()
	for _, r := range list(ok(t, p, "status")["slices"]) {
		if at(r, "slice_id") == id {
			return r.(obj)
		}
	}
	t.Fatalf("no status row for %s", id)
	return nil
}

// issuesLabelled are gh's issues carrying label, by number.
func issuesLabelled(gh *tracker.Fake, label string) []*tracker.FakeIssue {
	var out []*tracker.FakeIssue
	for n := 1; n < gh.NextIssue; n++ {
		if i := gh.Issue(n); i != nil && i.HasLabel(label) {
			out = append(out, i)
		}
	}
	return out
}

// sliceIssues are the open slice issues whose marker names id.
func sliceIssues(gh *tracker.Fake, id string) []*tracker.FakeIssue {
	var out []*tracker.FakeIssue
	for _, i := range issuesLabelled(gh, "mach:slice") {
		if m := rules.ParseSliceBody(i.Body); m != nil && m.SliceID == id && i.State == "open" {
			out = append(out, i)
		}
	}
	return out
}

func number(v any) int { f, _ := v.(float64); return int(f) }

// factorySays is the ticket station's status comment and label on a slice's issue, as the Factory posts them.
func factorySays(t *testing.T, gh *tracker.Fake, n int, moment string, question string, createdAt string) {
	t.Helper()
	i := gh.Issue(n)
	m := rules.ParseSliceBody(i.Body)
	var q *string
	if question != "" {
		q = &question
	}
	c, err := rules.StatusCommentFor(moment, []string{m.SliceID + "@r" + itoa(m.Revision)}, strings.Repeat("0", 32), q)
	if err != nil {
		t.Fatal(err)
	}
	i.Comments = append(i.Comments, tracker.Comment{Login: "erin-eng", Body: c.Body, CreatedAt: createdAt})
	i.Labels = []string{"mach:slice", map[string]string{"building": "mach:building", "question": "mach:question", "shipped": "mach:shipped"}[moment]}
	if moment == "shipped" {
		i.State = "closed"
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// ledgerOf is the hand-off ledger, .factory/studio/issues.json, as JSON.
func ledgerObj(t *testing.T, p *testkit.Project) obj {
	t.Helper()
	var l obj
	if !p.Exists(".factory/studio/issues.json") {
		return obj{}
	}
	if err := json.Unmarshal([]byte(p.Read(".factory/studio/issues.json")), &l); err != nil {
		t.Fatal(err)
	}
	return l
}

func record(t *testing.T, p *testkit.Project, rel string) obj {
	t.Helper()
	var v obj
	if err := json.Unmarshal([]byte(p.Read(".factory/studio/draft/"+rel)), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// draftFiles is every file of the draft, by path.
func draftFiles(t *testing.T, p *testkit.Project) map[string]string {
	t.Helper()
	return filesUnder(t, p, ".factory/studio/draft")
}

// filesUnder is every file under a folder of the project, by path inside it.
func filesUnder(t *testing.T, p *testkit.Project, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	root := p.Path(dir)
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, _ := os.ReadFile(path)
			rel, _ := filepath.Rel(root, path)
			out[filepath.ToSlash(rel)] = string(data)
		}
		return nil
	})
	return out
}

func sameFiles(a, b map[string]string) bool {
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

func contains(t *testing.T, what, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("%s: %q does not hold %q", what, got, want)
	}
}

// losing makes the named Fake call do its write and then lose its answer, once: the interrupted case.
type losing struct {
	*tracker.Fake
	lose map[string]int
}

func (l *losing) Comment(ctx context.Context, repository string, number int, body string) *tracker.Failure {
	if f := l.Fake.Comment(ctx, repository, number, body); f != nil {
		return f
	}
	if l.lose["Comment"] > 0 {
		l.lose["Comment"]--
		return &tracker.Failure{Kind: "network", Reason: "Post https://api.github.com/graphql: net/http: request canceled (Client.Timeout exceeded)"}
	}
	return nil
}

// hiding is a GitHub whose listings miss some issues: made a moment after the list was read (TwoProductManagers.hidden).
type hiding struct {
	*tracker.Fake
	hidden map[int]bool
}

func (h *hiding) List(ctx context.Context, repository, label string, limit int) ([]tracker.Issue, bool, *tracker.Failure) {
	found, full, f := h.Fake.List(ctx, repository, label, limit)
	return slices.DeleteFunc(found, func(i tracker.Issue) bool { return h.hidden[i.Number] }), full, f
}

// Create ends the hiding: the look-again after making an issue is a read of its own, a moment later, and sees them.
func (h *hiding) Create(ctx context.Context, repository, title, body string, labels []string) (int, *tracker.Failure) {
	h.hidden = nil
	return h.Fake.Create(ctx, repository, title, body, labels)
}

// hideAll hides every issue gh holds now.
func (h *hiding) hideAll() {
	h.hidden = map[int]bool{}
	for n := range h.Fake.Issues {
		h.hidden[n] = true
	}
}

func failing(kind, reason string) *tracker.Failure {
	return &tracker.Failure{Kind: kind, Reason: reason}
}

// failAlways makes method fail n times.
func failAlways(gh *tracker.Fake, method string, f *tracker.Failure, n int) {
	for range n {
		gh.Fail[method] = append(gh.Fail[method], f)
	}
}
