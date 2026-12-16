package tracker

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"sync"
)

// Fake is an in-memory GitHub for tests and for parts of MACH that want to look at what would be written: one
// repository, its issues with their labels, comments and sub-issues, and the account signed in. Every write is logged
// in Writes. Fail makes the named method ("Create", "Comment", "List", ...) answer a failure, once per entry in the
// list, then succeed.
type Fake struct {
	mu        sync.Mutex
	Repo      string // "" for a project with no GitHub remote
	Login     string
	NoTool    bool // gh is not installed
	Issues    map[int]*FakeIssue
	LabelSet  []string
	NextIssue int
	Fail      map[string][]*Failure
	Writes    []string
	// Moved are issue numbers that answer at another repository's address.
	Moved map[int]bool
	// SubIssuesOff makes the sub-issue calls answer that the feature is not available.
	SubIssuesOff bool
	// Unassignable are logins GitHub refuses as assignees on this repository (0.53.0).
	Unassignable map[string]bool
}

// FakeIssue is one issue in a Fake.
type FakeIssue struct {
	Issue
	Comments []Comment
	Events   []LabelEvent
	ID       int64
	Pinned   bool
	Children []int // sub-issue numbers, in order
	Parent   int
}

// NewFake is a Fake for repository with login signed in.
func NewFake(repository, login string) *Fake {
	return &Fake{Repo: repository, Login: login, Issues: map[int]*FakeIssue{}, NextIssue: 1, Fail: map[string][]*Failure{}, Moved: map[int]bool{}}
}

func (f *Fake) fail(method string) *Failure {
	if list := f.Fail[method]; len(list) > 0 {
		f.Fail[method] = list[1:]
		return list[0]
	}
	return nil
}

func (f *Fake) log(format string, args ...any) {
	f.Writes = append(f.Writes, fmt.Sprintf(format, args...))
}

// Add puts an issue in the repository as someone else would have made it, and returns its number.
func (f *Fake) Add(title, body, state string, labels ...string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.add(title, body, state, labels)
}

func (f *Fake) add(title, body, state string, labels []string) int {
	n := f.NextIssue
	f.NextIssue++
	if state == "" {
		state = "open"
	}
	f.Issues[n] = &FakeIssue{Issue: Issue{Number: n, Title: title, Body: body, State: state, Labels: append([]string{}, labels...),
		URL: fmt.Sprintf("https://github.com/%s/issues/%d", f.Repo, n)}, ID: int64(100000 + n)}
	return n
}

// AddComment adds a comment as login.
func (f *Fake) AddComment(number int, login, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := f.Issues[number]; i != nil {
		i.Comments = append(i.Comments, Comment{Login: login, Body: body, CreatedAt: "2026-12-04T09:00:00Z"})
	}
}

// Issue is one issue by number, or nil.
func (f *Fake) Issue(number int) *FakeIssue {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Issues[number]
}

func (f *Fake) Installed() bool { return !f.NoTool }

func (f *Fake) Repository(ctx context.Context) (string, *Failure) {
	if f.NoTool {
		return "", NoGH()
	}
	if x := f.fail("Repository"); x != nil {
		return "", x
	}
	return f.Repo, nil
}

func (f *Fake) SignedIn(ctx context.Context) (string, *Failure) {
	if x := f.fail("SignedIn"); x != nil {
		return "", x
	}
	if f.Login == "" {
		return "", &Failure{Kind: "auth", Reason: "To get started with GitHub CLI, please run: gh auth login"}
	}
	return f.Login, nil
}

func (f *Fake) here(repository string) *Failure {
	if f.NoTool {
		return NoGH()
	}
	if repository != f.Repo {
		return &Failure{Kind: "not_found", Reason: "Could not resolve to a Repository"}
	}
	return nil
}

func (f *Fake) sorted() []*FakeIssue {
	var all []*FakeIssue
	for _, i := range f.Issues {
		all = append(all, i)
	}
	sort.Slice(all, func(a, b int) bool { return all[a].Number > all[b].Number }) // gh lists newest first
	return all
}

func copyIssue(i *FakeIssue) Issue {
	c := i.Issue
	c.Labels = append([]string{}, i.Labels...)
	c.Assignees = slices.Clone(i.Assignees)
	return c
}

func (f *Fake) List(ctx context.Context, repository, label string, limit int) ([]Issue, bool, *Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.here(repository); x != nil {
		return nil, false, x
	}
	if x := f.fail("List"); x != nil {
		return nil, false, x
	}
	var found []Issue
	n := 0
	for _, i := range f.sorted() {
		if i.HasLabel(label) {
			n++
			if n > limit {
				break
			}
			if !f.Moved[i.Number] {
				found = append(found, copyIssue(i))
			}
		}
	}
	return found, n >= limit, nil
}

func (f *Fake) ListOpen(ctx context.Context, repository, label string, limit int) ([]Issue, *Failure) {
	found, _, x := f.List(ctx, repository, label, limit)
	var open []Issue
	for _, i := range found {
		if i.State == "open" {
			open = append(open, i)
		}
	}
	return open, x
}

func (f *Fake) View(ctx context.Context, repository string, number int) (*Issue, *Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.here(repository); x != nil {
		return nil, x
	}
	if x := f.fail("View"); x != nil {
		return nil, x
	}
	i := f.Issues[number]
	if i == nil {
		return nil, &Failure{Kind: "not_found", Reason: "Could not resolve to an issue"}
	}
	if f.Moved[number] {
		return nil, Moved()
	}
	c := copyIssue(i)
	return &c, nil
}

func (f *Fake) Comments(ctx context.Context, repository string, number int) ([]Comment, *Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.here(repository); x != nil {
		return nil, x
	}
	if x := f.fail("Comments"); x != nil {
		return nil, x
	}
	i := f.Issues[number]
	if i == nil {
		return nil, &Failure{Kind: "not_found", Reason: "Could not resolve to an issue"}
	}
	return append([]Comment{}, i.Comments...), nil
}

func (f *Fake) LabelEvents(ctx context.Context, repository string, number int) ([]LabelEvent, *Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.here(repository); x != nil {
		return nil, x
	}
	if x := f.fail("LabelEvents"); x != nil {
		return nil, x
	}
	if i := f.Issues[number]; i != nil {
		return append([]LabelEvent{}, i.Events...), nil
	}
	return nil, &Failure{Kind: "not_found", Reason: "Not Found (HTTP 404)"}
}

func (f *Fake) Permission(ctx context.Context, repository, login string) (*Permission, *Failure) {
	if x := f.fail("Permission"); x != nil {
		return nil, x
	}
	return &Permission{Permission: "write", RoleName: "write"}, nil
}

func (f *Fake) DatabaseID(ctx context.Context, repository string, number int) (int64, *Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.fail("DatabaseID"); x != nil {
		return 0, x
	}
	if i := f.Issues[number]; i != nil {
		return i.ID, nil
	}
	return 0, &Failure{Kind: "not_found", Reason: "Not Found (HTTP 404)"}
}

func (f *Fake) Labels(ctx context.Context, repository string) ([]string, *Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.here(repository); x != nil {
		return nil, x
	}
	if x := f.fail("Labels"); x != nil {
		return nil, x
	}
	return append([]string{}, f.LabelSet...), nil
}

func (f *Fake) CreateLabel(ctx context.Context, repository, name, color, description string) *Failure {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.fail("CreateLabel"); x != nil {
		return x
	}
	if !slices.Contains(f.LabelSet, name) {
		f.LabelSet = append(f.LabelSet, name)
		f.log("label %s", name)
	}
	return nil
}

func (f *Fake) Create(ctx context.Context, repository, title, body string, labels []string) (int, *Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.here(repository); x != nil {
		return 0, x
	}
	if x := f.fail("Create"); x != nil {
		return 0, x
	}
	n := f.add(title, body, "open", labels)
	f.Issues[n].Author = f.Login
	f.log("create #%d %s", n, title)
	return n, nil
}

func (f *Fake) Rewrite(ctx context.Context, repository string, number int, title, body string) *Failure {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.fail("Rewrite"); x != nil {
		return x
	}
	i := f.Issues[number]
	if i == nil {
		return &Failure{Kind: "not_found", Reason: "not found", NotFound: true}
	}
	i.Title, i.Body = title, body
	f.log("rewrite #%d", number)
	return nil
}

func (f *Fake) AddLabels(ctx context.Context, repository string, number int, names []string) *Failure {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.fail("AddLabels"); x != nil {
		return x
	}
	i := f.Issues[number]
	if i == nil {
		return &Failure{Kind: "not_found", Reason: "not found", NotFound: true}
	}
	for _, name := range names {
		if !i.HasLabel(name) {
			i.Labels = append(i.Labels, name)
			i.Events = append(i.Events, LabelEvent{Event: "labeled", Label: name, Login: f.Login, Type: "User", At: "2026-12-04T09:00:00Z"})
		}
		f.log("label #%d +%s", number, name)
	}
	return nil
}

func (f *Fake) RemoveLabels(ctx context.Context, repository string, number int, names []string) *Failure {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.fail("RemoveLabels"); x != nil {
		return x
	}
	i := f.Issues[number]
	if i == nil {
		return &Failure{Kind: "not_found", Reason: "not found", NotFound: true}
	}
	for _, name := range names {
		i.Labels = slices.DeleteFunc(i.Labels, func(l string) bool { return l == name })
		f.log("label #%d -%s", number, name)
	}
	return nil
}

func (f *Fake) Comment(ctx context.Context, repository string, number int, body string) *Failure {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.fail("Comment"); x != nil {
		return x
	}
	i := f.Issues[number]
	if i == nil || f.Moved[number] {
		return &Failure{Kind: "not_found", Reason: "not found", NotFound: true}
	}
	i.Comments = append(i.Comments, Comment{Login: f.Login, Body: body, CreatedAt: "2026-12-04T09:00:00Z"})
	f.log("comment #%d", number)
	return nil
}

func (f *Fake) Close(ctx context.Context, repository string, number int, completed bool) *Failure {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.fail("Close"); x != nil {
		return x
	}
	i := f.Issues[number]
	if i == nil || f.Moved[number] {
		return &Failure{Kind: "not_found", Reason: "not found", NotFound: true}
	}
	i.State = "closed"
	f.log("close #%d", number)
	return nil
}

func (f *Fake) Pin(ctx context.Context, repository string, number int) *Failure {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.fail("Pin"); x != nil {
		return x
	}
	if i := f.Issues[number]; i != nil {
		i.Pinned = true
	}
	f.log("pin #%d", number)
	return nil
}

func (f *Fake) byID(id int64) *FakeIssue {
	for _, i := range f.Issues {
		if i.ID == id {
			return i
		}
	}
	return nil
}

func (f *Fake) SubIssues(ctx context.Context, repository string, number int) ([]SubIssue, *Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.SubIssuesOff {
		return nil, &Failure{Kind: "not_found", Reason: "Not Found (HTTP 404)"}
	}
	if x := f.fail("SubIssues"); x != nil {
		return nil, x
	}
	i := f.Issues[number]
	if i == nil {
		return nil, &Failure{Kind: "not_found", Reason: "Not Found (HTTP 404)"}
	}
	found := []SubIssue{}
	for _, n := range i.Children {
		found = append(found, SubIssue{ID: f.Issues[n].ID, Number: n})
	}
	return found, nil
}

func (f *Fake) AddSubIssue(ctx context.Context, repository string, number int, child int64) *Failure {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.SubIssuesOff {
		return &Failure{Kind: "not_found", Reason: "Not Found (HTTP 404)"}
	}
	if x := f.fail("AddSubIssue"); x != nil {
		return x
	}
	parent, kid := f.Issues[number], f.byID(child)
	if parent == nil || kid == nil {
		return &Failure{Kind: "not_found", Reason: "Not Found (HTTP 404)"}
	}
	if old := f.Issues[kid.Parent]; old != nil {
		old.Children = slices.DeleteFunc(old.Children, func(n int) bool { return n == kid.Number })
	}
	kid.Parent = number
	if !slices.Contains(parent.Children, kid.Number) {
		parent.Children = append(parent.Children, kid.Number)
	}
	f.log("sub-issue #%d under #%d", kid.Number, number)
	return nil
}

func (f *Fake) PlaceSubIssue(ctx context.Context, repository string, number int, child, after, before int64) *Failure {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.fail("PlaceSubIssue"); x != nil {
		return x
	}
	parent, kid := f.Issues[number], f.byID(child)
	if parent == nil || kid == nil {
		return &Failure{Kind: "not_found", Reason: "Not Found (HTTP 404)"}
	}
	list := slices.DeleteFunc(parent.Children, func(n int) bool { return n == kid.Number })
	at := len(list)
	anchor := after
	if anchor == 0 {
		anchor = before
	}
	if a := f.byID(anchor); a != nil {
		if i := slices.Index(list, a.Number); i >= 0 {
			at = i
			if after != 0 {
				at++
			}
		}
	}
	parent.Children = slices.Insert(list, at, kid.Number)
	f.log("place #%d in #%d", kid.Number, number)
	return nil
}

func (f *Fake) Assign(ctx context.Context, repository string, number int, add, remove []string) *Failure {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.here(repository); x != nil {
		return x
	}
	if x := f.fail("Assign"); x != nil {
		return x
	}
	i := f.Issues[number]
	if i == nil {
		return &Failure{Kind: "not_found", Reason: "not found", NotFound: true}
	}
	for _, login := range add {
		if f.Unassignable[login] {
			return &Failure{Kind: "other", Reason: fmt.Sprintf("failed to update %s: could not assign user: '%s' not found", i.URL, login)}
		}
	}
	for _, login := range add {
		if !slices.Contains(i.Assignees, login) {
			i.Assignees = append(i.Assignees, login)
		}
		f.log("assign #%d +%s", number, login)
	}
	for _, login := range remove {
		i.Assignees = slices.DeleteFunc(i.Assignees, func(a string) bool { return a == login })
		f.log("assign #%d -%s", number, login)
	}
	return nil
}
