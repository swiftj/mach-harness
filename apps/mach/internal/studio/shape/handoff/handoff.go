package handoff

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/replaced"
	"mach/internal/studio/shape/tracker"
)

// Handoff is one command's hand-off: where the workspace is, the GitHub it uses, and what this command did over
// someone else's work (said first as a warning, never a stop).
type Handoff struct {
	Project string // the project's own folder
	Home    string // .factory/studio
	Draft   string // .factory/studio/draft
	GitHub  tracker.GitHub
	Now     func() time.Time
	App     bool // words for the local web app: no terminal commands

	// Adopt takes the project's or an epic's text from GitHub into the workspace (M20): kind "project" or "epic". Nil:
	// MACH never takes text in, and so never writes over GitHub's either.
	Adopt func(kind, epicID string, fields Text) error

	TextNotes []TextNote      // what happened to the project's and epics' text in this command
	Replaced  []ReplacedRow   // each version of someone else's that this command replaced, with where it is kept
	Warnings  []string        // the sentences that say so
	Building  *Building       // a Factory is building an earlier version of the slice being marked ready
	chosen    map[string]Epic // each epic as decided in this command
	pending   string          // the warning for a replaced slice version, waiting for its new revision
	comments  map[int][]tracker.Comment
}

// New is the hand-off of the workspace under project.
func New(project string, gh tracker.GitHub, now func() time.Time) (*Handoff, error) {
	home := filepath.Join(project, ".factory", "studio")
	h := &Handoff{Project: project, Home: home, Draft: filepath.Join(home, "draft"), GitHub: gh, Now: now,
		chosen: map[string]Epic{}, comments: map[int][]tracker.Comment{}}
	for _, p := range []string{Path(home), filepath.Join(home, "outgoing"), filepath.Join(h.Draft, "product", "ready")} {
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return nil, refusal.Newf("symbolic-link", "%s is a symbolic link. Product Studio only works in a real folder inside the project.", p).
				Then("Replace it with a real folder.")
		}
	}
	return h, nil
}

// Project is the project's own text, as the hand-off writes it to its issue.
type Project struct {
	ProjectID string
	Name      string
	Vision    string
	Outcomes  []string
}

// Epic is an epic's own text.
type Epic struct {
	EpicID             string
	Title              string
	AcceptanceCriteria []string
}

// Text is the project's (Name, Vision, Outcomes) or an epic's (Title, AcceptanceCriteria) text as GitHub holds it.
type Text struct {
	Name               string   `json:"name,omitempty"`
	Vision             string   `json:"vision,omitempty"`
	Outcomes           []string `json:"outcomes,omitempty"`
	Title              string   `json:"title,omitempty"`
	AcceptanceCriteria []string `json:"acceptance_criteria,omitempty"`
}

// TextNote is what happened to the project's or an epic's text in this command.
type TextNote struct {
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	Issue   int    `json:"issue"`
	Taken   bool   `json:"taken,omitzero"`
	Changed bool   `json:"changed,omitzero"`
}

// ReplacedRow is one version of someone else's this command replaced.
type ReplacedRow struct {
	What               string               `json:"what"`
	Issue              int                  `json:"issue,omitzero"`
	Revision           int                  `json:"revision,omitzero"`
	By                 product.Kept[string] `json:"by,omitzero"` // null when not known; no key for the project issue
	At                 product.Kept[string] `json:"at,omitzero"`
	Kept               string               `json:"kept"`
	ReplacedByRevision int                  `json:"replaced_by_revision,omitzero"`
}

// Building is a Factory building an earlier version of the slice being marked ready.
type Building struct {
	Revision           int     `json:"revision"`
	At                 *string `json:"at"`
	ReplacedByRevision int     `json:"replaced_by_revision"`
}

// Warned is what this command did over someone else's work, for the result.
type Warned struct {
	Warned   []string      `json:"warned,omitempty"`
	Replaced []ReplacedRow `json:"replaced,omitempty"`
	Building *Building     `json:"building,omitempty"`
}

// Warned is what this command did over someone else's work; empty when nothing was.
func (h *Handoff) Warned() Warned {
	return Warned{Warned: slices.Clone(h.Warnings), Replaced: slices.Clone(h.Replaced), Building: h.Building}
}

func (h *Handoff) now() time.Time {
	if h.Now == nil {
		return time.Now()
	}
	return h.Now()
}

// utcNow is a time as Product Studio's records hold it: "2026-12-04T09:15:02Z".
func (h *Handoff) utcNow() string { return h.now().UTC().Format("2006-01-02T15:04:05Z") }

func (h *Handoff) say(terminal, app string) string {
	if h.App {
		return app
	}
	return terminal
}

// Load is the ledger.
func (h *Handoff) Load() *Ledger { return LoadLedger(h.Home) }

// Save writes the ledger.
func (h *Handoff) Save(l *Ledger) error { return l.Save(h.Home) }

// Exclusive holds the ledger's lock while do runs.
func (h *Handoff) Exclusive(do func() error) error { return Exclusive(h.Home, do) }

// KeepReplaced keeps someone else's version that the product manager's act replaces, whole, before anything replaces
// it; it returns where, relative to the project.
func (h *Handoff) KeepReplaced(name string, files map[string]string, meta replaced.Meta) (string, error) {
	folder, err := replaced.Keep(h.Home, h.now(), name, files, meta)
	if err != nil {
		return "", err
	}
	return h.WhereKept(folder), nil
}

// WhereKept is a kept folder as a person reads it: relative to the project, ending in "/".
func (h *Handoff) WhereKept(folder string) string {
	if rel, err := filepath.Rel(h.Project, folder); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel) + "/"
	}
	return folder + "/"
}

// ---- where it goes ----

// Channel is where a slice marked ready goes: GitHub (with the repository and the account signed in) or the folder,
// and why the folder.
type Channel struct {
	Kind       string // "github" or "folder"
	Repository string
	Login      string
	Why        string
}

// ForcedFolder is said when the project's settings send the hand-off to the ready folder.
const ForcedFolder = `This project's settings send Product Studio's hand-off to the ready folder (studio.handoff is "folder" in ` +
	`.factory/config.json), so GitHub is not used for it.`

// ForcedToFolder reports whether studio.handoff is "folder": the hand-off always uses the ready folder and GitHub is
// not asked. An unreadable or unknown value means "auto".
func (h *Handoff) ForcedToFolder() bool {
	return StudioSetting(h.Project, "handoff") == "folder"
}

// StudioSetting is one setting of the "studio" section of .factory/config.json as text, "" when it is not there or
// not text. The config package has no studio section yet, so it is read from the settings' kept fields.
func StudioSetting(project, name string) string {
	settings, err := config.Load(project)
	if err != nil {
		return ""
	}
	var section map[string]jsontext.Value
	if raw, ok := settings.Rest["studio"]; !ok || json.Unmarshal(raw, &section) != nil {
		return ""
	}
	var value string
	if raw, ok := section[name]; !ok || json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return value
}

// Channel decides GitHub or the folder before anything is written. A GitHub tool that is installed but cannot be
// used for what Product Studio needs is treated exactly as no GitHub tool: the folder, with what GitHub said. One
// exception keeps a team's slices in one place: a failure that passes by itself in a workspace that already saves to
// GitHub is refused, to be tried again.
func (h *Handoff) Channel(ctx context.Context) (Channel, error) {
	if h.ForcedToFolder() {
		return Channel{Kind: "folder", Why: ForcedFolder}, nil
	}
	if !h.GitHub.Installed() {
		return Channel{Kind: "folder", Why: "The GitHub tool (gh) is not installed on this computer."}, nil
	}
	repository, f := h.GitHub.Repository(ctx)
	if repository == "" && f == nil {
		return Channel{Kind: "folder", Why: "This project is not connected to a GitHub repository."}, nil
	}
	if f != nil {
		return h.unusable(f)
	}
	login, f := h.GitHub.SignedIn(ctx)
	if f != nil || login == "" {
		if f == nil {
			f = &tracker.Failure{Kind: "other", Reason: "GitHub did not say which account is signed in."}
		}
		return h.unusable(f)
	}
	return Channel{Kind: "github", Repository: repository, Login: login}, nil
}

func (h *Handoff) unusable(f *tracker.Failure) (Channel, error) {
	if f.Passing() && h.SavesToGitHub() {
		return Channel{}, refusal.New("github-unreachable", "Nothing was saved. "+tracker.Explain(f)+
			" This product is saved on GitHub, so Product Studio waits for it rather than use the ready folder.").Then("Try again in a moment.")
	}
	return Channel{Kind: "folder", Why: tracker.UnusableWords(f)}, nil
}

// SavesToGitHub reports whether this workspace has saved something to GitHub: the project, an epic, a slice, a
// published set, or one of Shape's ideas (kept in ideas.json beside issues.json). Reads only.
func (h *Handoff) SavesToGitHub() bool {
	l := h.Load()
	if l.Project != nil {
		return true
	}
	if len(l.Epics) > 0 {
		return true
	}
	for _, e := range l.Slices {
		if e.Number != nil || (e.Saved != nil && *e.Saved == "github") {
			return true
		}
	}
	if savedIn(l.Principles, "github") || savedIn(l.Needs, "github") {
		return true
	}
	var ideas struct {
		Ideas map[string]struct {
			Number *int    `json:"number"`
			Saved  *string `json:"saved"`
		} `json:"ideas"`
	}
	if store.Read(filepath.Join(h.Home, "ideas.json"), &ideas) == nil {
		for _, i := range ideas.Ideas {
			if i.Number != nil || (i.Saved != nil && *i.Saved == "github") {
				return true
			}
		}
	}
	return false
}

// Reachable is the repository when GitHub can be read from here; "" and why not otherwise, or "" and "" when the
// project is not on GitHub at all or its settings send the hand-off to the ready folder. Never fails.
func (h *Handoff) Reachable(ctx context.Context) (repository, why string) {
	if !h.GitHub.Installed() || h.ForcedToFolder() {
		return "", ""
	}
	repository, f := h.GitHub.Repository(ctx)
	if repository == "" {
		if f != nil {
			return "", tracker.Explain(f)
		}
		return "", ""
	}
	return repository, ""
}

// ---- reading what is on GitHub ----

// SliceItem is a slice issue as a snapshot holds it.
type SliceItem struct {
	Number     int
	State      string
	Labels     []string
	Title      string
	Marker     *rules.SliceBody
	URL        string
	BodySHA256 *string
	Body       string
}

// HasLabel reports whether the issue carries the label.
func (s SliceItem) HasLabel(name string) bool { return slices.Contains(s.Labels, name) }

// ProductItem is a project or epic issue as a snapshot holds it.
type ProductItem struct {
	Number int
	ID     string
	Kind   string // "project" or "epic"
	Title  string
	Body   string
	State  string
	Labels []string
}

// Snapshot is the project, epic and slice issues, read once.
type Snapshot struct {
	Slices   []SliceItem
	Projects []ProductItem
	Epics    []ProductItem
}

// Read lists the project, epic and slice issues (each up to the listing limit).
func (h *Handoff) Read(ctx context.Context, repository string) (*Snapshot, *tracker.Failure) {
	found := map[string][]tracker.Issue{}
	for _, label := range SnapshotLabels {
		listed, _, f := h.GitHub.List(ctx, repository, label, tracker.ListLimit)
		if f != nil {
			return nil, f
		}
		found[label] = listed
	}
	return SnapshotOf(found), nil
}

// snapshot is Read that refuses on any failure: nothing is written on a partial picture.
func (h *Handoff) snapshot(ctx context.Context, repository string) (*Snapshot, error) {
	s, f := h.Read(ctx, repository)
	if f != nil {
		return nil, refusal.New("github-unreachable", "Nothing was saved. "+tracker.Explain(f)).Then("Try again when GitHub can be reached.")
	}
	return s, nil
}

// SnapshotOf is the snapshot of the issues listed under each of SnapshotLabels.
func SnapshotOf(found map[string][]tracker.Issue) *Snapshot {
	s := &Snapshot{}
	for _, item := range found["mach:slice"] {
		if marker := rules.ParseSliceBody(item.Body); marker != nil {
			s.Slices = append(s.Slices, SliceItem{Number: item.Number, State: strings.ToLower(item.State), Labels: item.Labels, Title: item.Title,
				Marker: marker, URL: item.URL, BodySHA256: BodyDigest(&item.Body), Body: item.Body})
		}
	}
	for _, pair := range []struct{ label, kind string }{{"mach:project", "project"}, {"mach:epic", "epic"}} {
		for _, item := range found[pair.label] {
			kind, id, _ := rules.ProductMarker(item.Body)
			if kind != pair.kind {
				continue
			}
			p := ProductItem{Number: item.Number, ID: id, Kind: kind, Title: item.Title, Body: item.Body, State: strings.ToLower(item.State), Labels: item.Labels}
			if kind == "project" {
				s.Projects = append(s.Projects, p)
			} else {
				s.Epics = append(s.Epics, p)
			}
		}
	}
	return s
}

// remember keeps the slice IDs GitHub uses, so a new draft never takes one of them.
func remember(l *Ledger, s *Snapshot) {
	taken := map[string]bool{}
	for _, item := range s.Slices {
		taken[item.Marker.SliceID] = true
	}
	l.Seen.Taken = sortedKeys(taken)
}

// rememberEpics keeps the epic IDs GitHub's epic issues hold.
func (h *Handoff) rememberEpics(l *Ledger, s *Snapshot) {
	l.Seen.Epics = []SeenEpic{}
	for _, e := range s.Epics {
		l.Seen.Epics = append(l.Seen.Epics, SeenEpic{Number: e.Number, EpicID: e.ID, Title: rules.ListTitle(e.Title)})
	}
}

// listedNow is one label's issues read again, in the snapshot's shape.
func (h *Handoff) listedNow(ctx context.Context, repository, label string) (*Snapshot, *tracker.Failure) {
	listed, _, f := h.GitHub.List(ctx, repository, label, tracker.ListLimit)
	if f != nil {
		return nil, f
	}
	return SnapshotOf(map[string][]tracker.Issue{label: listed}), nil
}

// readComments is an issue's comments, read once per command.
func (h *Handoff) readComments(ctx context.Context, repository string, number int) ([]tracker.Comment, *tracker.Failure) {
	if found, ok := h.comments[number]; ok {
		return found, nil
	}
	found, f := h.GitHub.Comments(ctx, repository, number)
	if f == nil {
		h.comments[number] = found
	}
	return found, f
}

// IssueURL is an issue's address, built from identifiers; "" when either is not one.
func IssueURL(repository string, number int) string {
	url, err := rules.IssueURL(repository, number)
	if err != nil {
		return ""
	}
	return url
}

func bodies(found []tracker.Comment) []string {
	out := make([]string, 0, len(found))
	for _, c := range found {
		out = append(out, c.Body)
	}
	return out
}

func ruleComments(found []tracker.Comment) []rules.Comment {
	out := make([]rules.Comment, 0, len(found))
	for _, c := range found {
		out = append(out, rules.Comment{Login: c.Login, Body: c.Body, CreatedAt: c.CreatedAt})
	}
	return out
}

func ptr[T any](v T) *T { return &v }

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func issueList(numbers []int) string {
	parts := make([]string, len(numbers))
	for i, n := range numbers {
		parts[i] = fmt.Sprintf("#%d", n)
	}
	return strings.Join(parts, ", ")
}
