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

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/replaced"
	"mach/internal/studio/shape/tracker"
)

// SetKind is what differs between the sets Product Studio publishes on the project's issue: the product principles
// (M13) and the technical needs (M17). The items travel as JSON (jsontext.Value) because the two sets' items have
// different shapes; each kind reads them with the issue rules' own set.
type SetKind struct {
	Name       string // "principles" or "needs": the record's key and the folder file's name
	Folder     string // product/ready/<Folder>/
	Words      string // "the principles"
	HasExtra   bool   // the needs carry "none": the kinds with nothing to say
	AlwaysSeen bool   // the principles are always read at a refresh
	FolderToo  bool   // also written to the ready folder when published on GitHub (the needs: the baseline reads committed files)

	problems        func(items jsontext.Value) []string
	sha             func(items jsontext.Value) string
	canonical       func(items jsontext.Value) jsontext.Value
	parse           func(body string) *parsedSet
	takeCheck       func(body string, comments []rules.Comment) takeChecked
	approvals       func(bodies []string) []rules.SetApproval
	approvalComment func(revision int, login, sha string) (string, error)
	section         func(s *Sections, revision int, items jsontext.Value, extra []string)
	record          func(l *Ledger) **SetRecord
	seen            func(l *Ledger) **SeenSet
	seenItems       func(s *SeenSet) jsontext.Value
	setSeenItems    func(s *SeenSet, items jsontext.Value)
}

type parsedSet struct {
	Revision int
	SHA256   string
	Items    jsontext.Value
	Extra    []string
	Intact   bool
}

type takeChecked struct {
	Problem    string
	ApprovedBy string
	Items      jsontext.Value
	Extra      []string
}

// Sections are the published sets a project issue's body is written with.
type Sections struct {
	Principles *rules.PublishedPrinciples
	Needs      *rules.PublishedNeeds
}

func decode[T any](items jsontext.Value) ([]T, bool) {
	var out []T
	if len(items) == 0 {
		return []T{}, true
	}
	if json.Unmarshal(items, &out) != nil {
		return nil, false
	}
	return out, true
}

func encode(v any) jsontext.Value {
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return data
}

func setKind[T any](set *rules.PublishedSet[T], canonical func([]T) string) SetKind {
	return SetKind{
		problems: func(items jsontext.Value) []string {
			list, ok := decode[T](items)
			if !ok {
				return []string{"not a list in the form Product Studio writes"}
			}
			return set.Problems(list)
		},
		sha: func(items jsontext.Value) string {
			list, _ := decode[T](items)
			return set.SHA256(list)
		},
		canonical: func(items jsontext.Value) jsontext.Value {
			list, _ := decode[T](items)
			return jsontext.Value(canonical(list))
		},
		parse: func(body string) *parsedSet {
			p := set.Parse(body)
			if p == nil {
				return nil
			}
			return &parsedSet{Revision: p.Revision, SHA256: p.SHA256, Items: encode(p.Items), Extra: p.Extra, Intact: p.Intact}
		},
		takeCheck: func(body string, comments []rules.Comment) takeChecked {
			c := set.TakeCheck(body, comments)
			return takeChecked{Problem: c.Problem, ApprovedBy: c.ApprovedBy, Items: encode(c.Items), Extra: c.Extra}
		},
		approvals:       func(b []string) []rules.SetApproval { return set.Approvals(b...) },
		approvalComment: set.ApprovalComment,
	}
}

// Principles and Needs are the two published sets.
var (
	Principles = func() SetKind {
		k := setKind(rules.Principles, rules.PrinciplesCanonical)
		k.Name, k.Folder, k.Words, k.AlwaysSeen = "principles", "PRINCIPLES", "the principles", true
		k.section = func(s *Sections, revision int, items jsontext.Value, _ []string) {
			list, _ := decode[rules.Principle](items)
			s.Principles = &rules.PublishedPrinciples{Revision: revision, Principles: list}
		}
		k.record = func(l *Ledger) **SetRecord { return &l.Principles }
		k.seen = func(l *Ledger) **SeenSet { return &l.Seen.Principles }
		k.seenItems = func(s *SeenSet) jsontext.Value { return encode(s.Principles) }
		k.setSeenItems = func(s *SeenSet, items jsontext.Value) { s.Principles, _ = decode[rules.Principle](items) }
		return k
	}()
	Needs = func() SetKind {
		k := setKind(rules.Needs, rules.NeedsCanonical)
		k.Name, k.Folder, k.Words, k.HasExtra, k.FolderToo = "needs", "NEEDS", "the technical needs", true, true
		k.section = func(s *Sections, revision int, items jsontext.Value, extra []string) {
			list, _ := decode[rules.Need](items)
			s.Needs = &rules.PublishedNeeds{Revision: revision, Needs: list, None: append([]string{}, extra...)}
		}
		k.record = func(l *Ledger) **SetRecord { return &l.Needs }
		k.seen = func(l *Ledger) **SeenSet { return &l.Seen.Needs }
		k.seenItems = func(s *SeenSet) jsontext.Value { return encode(s.Needs) }
		k.setSeenItems = func(s *SeenSet, items jsontext.Value) { s.Needs, _ = decode[rules.Need](items) }
		return k
	}()
	Sets = []SetKind{Principles, Needs}
)

// SHA256 is the set's digest of items.
func (k SetKind) SHA256(items jsontext.Value) string { return k.sha(items) }

// same reports whether two versions of the set are the same: the same SHA-256, and the same extra part when the set
// has one.
func (k SetKind) same(sha string, extra []string, otherSHA string, otherExtra []string) bool {
	return sha == otherSHA && (!k.HasExtra || slices.Equal(nonNil(extra), nonNil(otherExtra)))
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (k SetKind) extra(extra []string) []string {
	if !k.HasExtra {
		return nil
	}
	return nonNil(extra)
}

// Record is the ledger's record of the set, made empty when it has none.
func (k SetKind) Record(l *Ledger) *SetRecord {
	p := k.record(l)
	if *p == nil {
		*p = &SetRecord{}
	}
	return *p
}

// Folder is where the set is written without GitHub: product/ready/<FOLDER>/.
func (h *Handoff) SetFolder(k SetKind) string {
	return filepath.Join(h.Draft, "product", "ready", k.Folder)
}

// Published is what publishing a set did.
type Published struct {
	SavedTo    string `json:"saved_to"`
	Revision   int    `json:"revision"`
	SHA256     string `json:"sha256"`
	Folder     string `json:"folder,omitempty"`
	WhyFolder  string `json:"why_folder,omitempty"`
	Issue      int    `json:"issue,omitzero"`
	URL        string `json:"url,omitempty"`
	ApprovedBy string `json:"approved_by,omitempty"`
	Warned
}

// PublishSet saves a set: on the project's GitHub issue, in its fixed section, with an approval comment carrying its
// SHA-256 and the product manager's login; or, where GitHub cannot be used, as product/ready/<FOLDER>/<name>.json in
// the workspace. Each step on GitHub is recorded before it is tried and looks before it writes. The other set's
// section is kept as it is.
func (h *Handoff) PublishSet(ctx context.Context, k SetKind, project Project, items jsontext.Value, extra []string) (*Published, error) {
	sha := k.sha(items)
	extra = k.extra(extra)
	var result *Published
	err := h.Exclusive(func() error {
		l := h.Load()
		channel, err := h.Channel(ctx)
		if err != nil {
			return err
		}
		record := k.Record(l)
		if channel.Kind == "folder" {
			if savedIn(record, "github") || record.Run.Ptr() != nil {
				return refusal.Newf("saved-on-github", "%s are already saved on GitHub, and GitHub cannot be used from here: %s Nothing was saved.",
					capitalize(k.Words), channel.Why).Then("Publish them on a computer signed in to GitHub.")
			}
			revision := record.BaseRevision + 1
			if record.SHA256 != nil && k.same(*record.SHA256, record.None, sha, extra) && savedIn(record, "folder") && record.Revision != nil {
				revision = *record.Revision
			}
			if err := h.writeSetFolder(k, revision, sha, items, extra); err != nil {
				return err
			}
			*record = SetRecord{Saved: ptr("folder"), Revision: ptr(revision), BaseRevision: revision, SHA256: ptr(sha), Published: items,
				ApprovedBy: product.Keep[string](nil), PublishedAt: product.KeepValue(h.utcNow()), Issue: product.Keep[int](nil), Run: product.Keep[SetRun](nil),
				None: extra, Rest: record.Rest}
			result = &Published{SavedTo: "folder", Revision: revision, SHA256: sha, Folder: h.SetFolder(k), WhyFolder: channel.Why}
			return h.Save(l)
		}
		repository := channel.Repository
		l.ForRepository(repository)
		record = k.Record(l)
		snapshot, err := h.snapshot(ctx, repository)
		if err != nil {
			return err
		}
		remember(l, snapshot)
		number, err := h.FindProject(l, snapshot, project)
		if err != nil {
			return err
		}
		bodyNow := projectBody(snapshot, number)
		theirs := k.parse(bodyNow)
		run := record.Run.Ptr()
		base := record.BaseRevision
		var revision int
		switch {
		case theirs != nil && theirs.Intact && k.same(theirs.SHA256, theirs.Extra, sha, extra):
			revision = theirs.Revision
		case run != nil && k.same(run.SHA256, run.None, sha, extra) && run.Revision != 0:
			revision = run.Revision
		default:
			revision = base
			if theirs != nil && theirs.Revision > revision {
				revision = theirs.Revision
			}
			revision++
		}
		if theirs != nil && theirs.Intact && theirs.Revision > base && revision > theirs.Revision {
			// Never blocked: the product manager asked to publish their own set, so it replaces the newer one someone
			// else published. Theirs is kept whole first; reconcile --take theirs brings it back.
			if err := h.keepNewerSet(ctx, k, l, repository, number, theirs, revision); err != nil {
				return err
			}
		}
		sections := h.kept(l, bodyNow)
		k.section(&sections, revision, items, extra)
		keepSeen := false
		if item := productItem(snapshot.Projects, number); item != nil {
			plan, theirsText := h.projectChoice(l, item, project)
			if plan == "changed" && theirsText == nil {
				// Never blocked: someone else's text on the project issue is not in MACH's form, so it cannot be kept
				// beside the published set. Yours is written; theirs is kept whole and stays in the edit history.
				where, err := h.KeepReplaced(fmt.Sprintf("project-issue-%d", number), map[string]string{"issue.md": item.Body},
					replaced.Meta{What: "project_issue", Issue: number})
				if err != nil {
					return err
				}
				h.Replaced = append(h.Replaced, ReplacedRow{What: "project", Issue: number, Kept: where})
				h.Warnings = append(h.Warnings, fmt.Sprintf("Someone else changed the project's issue on GitHub (#%d), and its text is not in the form "+
					"MACH writes, so MACH wrote your project's text with %s. Theirs is kept in the edit history of #%d on GitHub and at %s.",
					number, k.Words, number, where))
				plan = "write"
			}
			if plan != "write" {
				if err := h.settleText(l, "project", "", number, plan, theirsText, RawSHA(item.Title, item.Body)); err != nil {
					return err
				}
				if theirsText != nil {
					project.Name, project.Vision, project.Outcomes = theirsText.Name, theirsText.Vision, theirsText.Outcomes
				}
				keepSeen = plan == "changed"
			}
		}
		body, err := rules.ProjectIssueBody(project.ProjectID, project.Vision, project.Outcomes, sections.Principles, sections.Needs)
		if err != nil {
			return refusal.New("not-in-form", "The project's issue cannot be written: "+err.Error()+". Nothing was saved.").Then("Check the project and the set.")
		}
		if rules.Runes(body) > rules.IssueBodyLimit {
			return refusal.Newf("too-large", "%s are too large to save: with the project's vision and outcomes the issue is %s characters, and "+
				"GitHub takes at most %s in one issue. Nothing was saved.", capitalize(k.Words), thousands(rules.Runes(body)), thousands(rules.IssueBodyLimit)).
				Then("Shorten them.")
		}
		same := run != nil && run.Revision == revision && k.same(run.SHA256, run.None, sha, extra)
		steps := map[string]string{}
		started := h.utcNow()
		if same {
			for key, v := range run.Steps {
				steps[key] = v
			}
			started = run.StartedAt
		}
		record.Run = product.KeepValue(SetRun{Revision: revision, SHA256: sha, Login: channel.Login, Steps: steps, StartedAt: started, None: extra})
		if err := h.Save(l); err != nil {
			return err
		}
		stop := func(f *tracker.Failure) error {
			_ = h.Save(l)
			return refusal.Newf("unfinished", "Publishing %s to GitHub stopped part way. %s", k.Words, tracker.Explain(f)).
				Then("Publish them again to finish; nothing will be made twice.")
		}
		step := func(name string) bool {
			if steps[name] == "done" {
				return false
			}
			steps[name] = "trying"
			_ = h.Save(l)
			return true
		}
		if step("labels") {
			have, f := h.GitHub.Labels(ctx, repository)
			if f != nil {
				return stop(f)
			}
			if !slices.Contains(have, "mach:project") {
				spec := rules.ProductLabels["mach:project"]
				if f := h.GitHub.CreateLabel(ctx, repository, "mach:project", spec.Color, spec.Description); f != nil {
					return stop(f)
				}
			}
			steps["labels"] = "done"
		}
		if step("project") {
			target := number
			if target == 0 && l.Project != nil {
				target = l.Project.Number
			}
			if f, err := h.writeProject(ctx, l, repository, target, project, sections, keepSeen); err != nil {
				return err
			} else if f != nil {
				return stop(f)
			}
			steps["project"] = "done"
		}
		number = l.Project.Number
		if step("approval") {
			found, f := h.GitHub.Comments(ctx, repository, number)
			if f != nil {
				return stop(f)
			}
			var mine []string
			for _, c := range found {
				if c.Login == channel.Login {
					mine = append(mine, c.Body)
				}
			}
			wanted := rules.SetApproval{Revision: revision, By: channel.Login, SHA256: sha}
			if !slices.Contains(k.approvals(mine), wanted) {
				text, err := k.approvalComment(revision, channel.Login, sha)
				if err != nil {
					return err
				}
				if f := h.GitHub.Comment(ctx, repository, number, text); f != nil {
					return stop(f)
				}
			}
			steps["approval"] = "done"
		}
		*record = SetRecord{Saved: ptr("github"), Revision: ptr(revision), BaseRevision: revision, SHA256: ptr(sha), Published: items,
			ApprovedBy: product.KeepValue(channel.Login), PublishedAt: product.KeepValue(h.utcNow()), Issue: product.KeepValue(number),
			Run: product.Keep[SetRun](nil), None: extra, Rest: record.Rest}
		seen := &SeenSet{Issue: ptr(number), Revision: ptr(revision), SHA256: sha, Intact: true, Approved: true, ApprovedBy: channel.Login,
			None: extra, ReadAt: h.utcNow()}
		k.setSeenItems(seen, items)
		*k.seen(l) = seen
		if err := h.Save(l); err != nil {
			return err
		}
		result = &Published{SavedTo: "github", Revision: revision, SHA256: sha, Issue: number, URL: IssueURL(repository, number),
			ApprovedBy: channel.Login, Warned: h.Warned()}
		if k.FolderToo {
			if err := h.writeSetFolder(k, revision, sha, items, extra); err != nil {
				return err
			}
			result.Folder = h.SetFolder(k)
		}
		return nil
	})
	return result, err
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func productItem(items []ProductItem, number int) *ProductItem {
	if number == 0 {
		return nil
	}
	for i := range items {
		if items[i].Number == number {
			return &items[i]
		}
	}
	return nil
}

func projectBody(s *Snapshot, number int) string {
	if item := productItem(s.Projects, number); item != nil {
		return item.Body
	}
	return ""
}

// setFile is product/ready/<FOLDER>/<name>.json and a kept set: the revision, the digest, the items and the extra
// part. The items' key is the set's name, so it is written by hand around the typed parts.
func setFile(k SetKind, revision int, sha string, items jsontext.Value, extra []string, kept func(*SetFile)) ([]byte, error) {
	record := &SetFile{Revision: revision, SchemaVersion: 1, SHA256: sha}
	switch k.Name {
	case "needs":
		record.Needs = k.canonical(items)
	default:
		record.Principles = k.canonical(items)
	}
	if k.HasExtra {
		record.None = nonNil(extra)
	}
	if kept != nil {
		kept(record)
	}
	return store.Marshal(record)
}

// SetFile is a published set in the form the builders read: product/ready/PRINCIPLES/principles.json or
// product/ready/NEEDS/needs.json, and a newer version someone else published, kept whole
// (replaced/<name>-version-N-<time>/<name>.json, with who published it and on which issue, each null when not known).
// handoff is its one writer (setFile). Fields in sorted order, as 0.38.1 wrote them. 0.38.1: handoff.py
// write_set_folder and keep_newer_set.
type SetFile struct {
	Issue         product.Kept[int]    `json:"issue,omitzero"` // a kept version only
	Needs         jsontext.Value       `json:"needs,omitzero"`
	None          []string             `json:"none,omitzero"` // the needs' kinds with nothing to say; the needs only
	Principles    jsontext.Value       `json:"principles,omitzero"`
	PublishedBy   product.Kept[string] `json:"published_by,omitzero"` // a kept version only
	Revision      int                  `json:"revision"`
	SchemaVersion int                  `json:"schema_version"`
	SHA256        string               `json:"sha256"`
	Rest          store.Rest           `json:"-"`
}

// writeSetFolder writes product/ready/<FOLDER>/<name>.json, in a temporary folder first and then renamed.
func (h *Handoff) writeSetFolder(k SetKind, revision int, sha string, items jsontext.Value, extra []string) error {
	data, err := setFile(k, revision, sha, items, extra, nil)
	if err != nil {
		return err
	}
	return replaceFolder(h.SetFolder(k), map[string][]byte{k.Name + ".json": data})
}

// replaceFolder writes files into a new folder beside target and renames it over target, so a reader sees the old
// folder or the new one, never half of each.
func replaceFolder(target string, files map[string][]byte) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(filepath.Dir(target), "."+filepath.Base(target)+".")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	for name, data := range files {
		path := filepath.Join(staging, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	return os.Rename(staging, target)
}

// keepNewerSet keeps, whole, the newer version of a set someone else published, which this product manager's
// publish replaces, and says who, when and where.
func (h *Handoff) keepNewerSet(ctx context.Context, k SetKind, l *Ledger, repository string, number int, theirs *parsedSet, revision int) error {
	var by, at *string
	if seen := *k.seen(l); seen != nil && seen.Revision != nil && *seen.Revision == theirs.Revision && seen.ApprovedBy != "" {
		by = ptr(seen.ApprovedBy)
	}
	if number != 0 {
		found, _ := h.GitHub.Comments(ctx, repository, number)
		for _, c := range found {
			for _, a := range k.approvals([]string{c.Body}) {
				if a.Revision == theirs.Revision && a.SHA256 == theirs.SHA256 {
					if by == nil {
						by = ptr(a.By)
					}
					if c.CreatedAt != "" {
						at = ptr(c.CreatedAt)
					}
				}
			}
		}
	}
	data, err := setFile(k, theirs.Revision, theirs.SHA256, theirs.Items, theirs.Extra, func(f *SetFile) {
		f.PublishedBy, f.Issue = product.Keep(by), product.Keep[int](nil)
		if number != 0 {
			f.Issue = product.KeepValue(number)
		}
	})
	if err != nil {
		return err
	}
	where, err := h.KeepReplaced(fmt.Sprintf("%s-version-%d", k.Name, theirs.Revision), map[string]string{k.Name + ".json": string(data)},
		replaced.Meta{What: k.Name, Issue: number, Revision: theirs.Revision, By: product.Keep(by), At: product.Keep(at)})
	if err != nil {
		return err
	}
	h.Replaced = append(h.Replaced, ReplacedRow{What: k.Name, Issue: number, Revision: theirs.Revision, By: product.Keep(by), At: product.Keep(at), Kept: where,
		ReplacedByRevision: revision})
	who := "Someone else"
	if by != nil {
		who = "@" + *by
	}
	back := h.say(fmt.Sprintf(" To use theirs instead, take it (reconcile %s --take theirs).", k.Name), " You can take theirs instead.")
	onIssue := ""
	if number != 0 {
		onIssue = fmt.Sprintf(" (#%d)", number)
	}
	h.Warnings = append(h.Warnings, fmt.Sprintf("%s published version %d of %s on GitHub%s. Yours is now version %d and replaces it. "+
		"Theirs is kept in the edit history of the project's issue%s and at %s.%s", who, theirs.Revision, k.Words, when(at), revision, onIssue, where, back))
	return nil
}

// when is " at 13:06 UTC on 2026-11-24" for a recorded time, "" for none.
func when(at *string) string {
	if at == nil || len(*at) < 16 {
		return ""
	}
	return fmt.Sprintf(" at %s UTC on %s", (*at)[11:16], (*at)[:10])
}

// TakeSet records that this workspace now holds the set GitHub holds (taken at refresh, or the product manager chose
// theirs).
func (h *Handoff) TakeSet(k SetKind, revision int, sha string, items jsontext.Value, extra []string, approvedBy string) error {
	return h.Exclusive(func() error {
		l := h.Load()
		record := k.Record(l)
		*record = SetRecord{Saved: ptr("github"), Revision: ptr(revision), BaseRevision: revision, SHA256: ptr(sha), Published: items,
			ApprovedBy: product.Keep(nilIfEmpty(approvedBy)), PublishedAt: product.Keep[string](nil), Issue: record.Issue, Run: product.Keep[SetRun](nil),
			None: k.extra(extra), Rest: record.Rest} // the issue as it was: 0.38.1 take_set updated the record without it
		return h.Save(l)
	})
}

// KeepMine records that the product manager keeps their set: their next publish replaces the version GitHub holds.
func (h *Handoff) KeepMine(k SetKind, revision int) error {
	return h.Exclusive(func() error {
		l := h.Load()
		record := k.Record(l)
		record.BaseRevision = max(record.BaseRevision, revision)
		return h.Save(l)
	})
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// readSet reads, for a refresh, the set on the project's issue: whether it is intact, and whether it carries an
// approval for exactly that revision and SHA-256 by the account it names. A failure to read keeps what was known.
func (h *Handoff) readSet(ctx context.Context, k SetKind, l *Ledger, repository string, s *Snapshot) {
	number := 0
	if l.Project != nil && productItem(s.Projects, l.Project.Number) != nil {
		number = l.Project.Number
	} else {
		for _, p := range s.Projects {
			if p.State == "open" && (number == 0 || p.Number < number) {
				number = p.Number
			}
		}
	}
	body := projectBody(s, number)
	parsed := k.parse(body)
	if parsed == nil {
		if k.AlwaysSeen || *k.seen(l) != nil {
			*k.seen(l) = &SeenSet{Issue: optional(number), ReadAt: h.utcNow()}
		}
		return
	}
	found, f := h.GitHub.Comments(ctx, repository, number)
	if f != nil {
		return
	}
	check := k.takeCheck(body, ruleComments(found))
	seen := &SeenSet{Issue: optional(number), Revision: ptr(parsed.Revision), SHA256: parsed.SHA256, Intact: parsed.Intact,
		Approved: check.Problem == "", ApprovedBy: check.ApprovedBy, None: k.extra(check.Extra), ReadAt: h.utcNow()}
	k.setSeenItems(seen, check.Items)
	*k.seen(l) = seen
}

func optional(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

// SeenItems is the set's items as GitHub held them at the last refresh, with their revision and approver; ok is
// false when there are none.
func (k SetKind) SeenItems(l *Ledger) (items jsontext.Value, revision int, sha string, extra []string, approvedBy string, ok bool) {
	seen := *k.seen(l)
	if seen == nil || seen.Revision == nil {
		return nil, 0, "", nil, "", false
	}
	items = k.seenItems(seen)
	if string(items) == "null" || string(items) == "[]" || len(items) == 0 {
		return nil, 0, "", nil, "", false
	}
	return items, *seen.Revision, seen.SHA256, seen.None, seen.ApprovedBy, true
}

// PublishedView is where a set is saved and what GitHub held at the last refresh, from the record alone.
type PublishedView struct {
	Saved           *string       `json:"saved"`
	Unfinished      bool          `json:"unfinished"`
	Revision        *int          `json:"revision"`
	SHA256          *string       `json:"sha256"`
	ApprovedBy      *string       `json:"approved_by"`
	PublishedAt     *string       `json:"published_at"`
	Issue           *int          `json:"issue"`
	URL             *string       `json:"url"`
	GitHub          *SeenSetBrief `json:"github"`
	NewerElsewhere  bool          `json:"newer_elsewhere"`
	ChangedOnGitHub bool          `json:"changed_on_github"`
}

// SeenSetBrief is what GitHub held of a set at the last refresh.
type SeenSetBrief struct {
	Revision   *int    `json:"revision"`
	Approved   *bool   `json:"approved"` // null when the issue holds no set: nothing was there to approve
	ApprovedBy *string `json:"approved_by"`
	ReadAt     string  `json:"read_at"`
}

// View is where the set is saved and what GitHub held at the last refresh.
func (k SetKind) View(l *Ledger) PublishedView {
	record := *k.record(l)
	if record == nil {
		record = &SetRecord{}
	}
	seen := *k.seen(l)
	v := PublishedView{Unfinished: record.Run.Ptr() != nil, Revision: record.Revision, SHA256: record.SHA256, ApprovedBy: record.ApprovedBy.Ptr(),
		PublishedAt: record.PublishedAt.Ptr(), Issue: record.Issue.Ptr()}
	if record.Run.Ptr() == nil {
		v.Saved = record.Saved
	}
	if v.Issue == nil && seen != nil {
		v.Issue = seen.Issue
	}
	if v.Issue != nil {
		if url := IssueURL(l.Repo(), *v.Issue); url != "" {
			v.URL = &url
		}
	}
	if seen == nil {
		return v
	}
	v.GitHub = &SeenSetBrief{Revision: seen.Revision, ApprovedBy: nilIfEmpty(seen.ApprovedBy), ReadAt: seen.ReadAt}
	if seen.Revision != nil { // 0.38.1 wrote approved only when the issue held a set
		v.GitHub.Approved = ptr(seen.Approved)
	}
	onGitHub := seen.Revision != nil
	differs := !k.same(seen.SHA256, seen.None, deref(record.SHA256), record.None)
	runRevision := 0
	if record.Run.Ptr() != nil {
		runRevision = record.Run.Ptr().Revision
	}
	v.NewerElsewhere = onGitHub && seen.Approved && *seen.Revision > record.BaseRevision && differs && *seen.Revision != runRevision
	v.ChangedOnGitHub = onGitHub && !v.NewerElsewhere && (!seen.Intact || (savedIn(record, "github") && differs && *seen.Revision >= deref(record.Revision)))
	return v
}
