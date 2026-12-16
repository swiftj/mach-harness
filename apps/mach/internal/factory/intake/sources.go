package intake

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	utf8pkg "unicode/utf8"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/factory/intake/specs"
	"mach/internal/gitx"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/slice"
	"mach/internal/store"
)

const (
	principlesFolder = "PRINCIPLES" // product/ready/PRINCIPLES/: the published product principles, never a slice
	ideasFolder      = "IDEAS"
	needsFolder      = "NEEDS"
	designFolder     = "DESIGN"
	aliveRetry       = time.Hour
)

var (
	studioReady = []string{".factory", "studio", "draft", "product", "ready"}
	folderKeys  = []string{"dependencies", "epic", "revision", "schema_version", "slice_id", "spec_sha256", "title", "why_sha256"}
	hex32RE     = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// New is the intake of the project a command runs in.
func New(c *cli.Call, n *Needs) (*Line, error) {
	l, err := Open(c, c.Project, c.Now, c.Env, n)
	if l != nil {
		l.call = c
	}
	return l, err
}

func (l *Line) config() *config.Config {
	if l.cfg == nil {
		return config.Default()
	}
	return l.cfg
}

// Open is the intake of a project. The ledger's folder must be a real folder inside it.
func Open(ctx context.Context, project string, now func() time.Time, getenv func(string) string, n *Needs) (*Line, error) {
	if n == nil {
		n = &Needs{}
	}
	l := &Line{Ctx: ctx, Project: project, Now: now, Getenv: getenv, n: n}
	for _, p := range []string{store.In(project).Factory(), l.home()} {
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return nil, intakeError("%s is a symbolic link. The intake ledger must be a real folder inside the project.", l.home())
		}
	}
	cfg, err := config.Load(project)
	if err != nil {
		return nil, refused("bad-config", "The project's settings cannot be read: %v.", err).Then("Fix .factory/config.json and run it again.")
	}
	l.cfg = cfg
	l.maxPar, l.maxHigh = cfg.Factory.Parallel(), cfg.Factory.ParallelHigh()
	l.named = specs.NamedBranch(cfg)
	l.cfgStale = cfg.Intake.StaleDays()
	return l, nil
}

// MaxParallel is factory.max_parallel; MaxParallelHigh factory.max_parallel_high, never above it.
func (l *Line) MaxParallel() int     { return l.maxPar }
func (l *Line) MaxParallelHigh() int { return min(l.maxHigh, l.maxPar) }

// SetMaxParallel holds the line to n tickets at once for every plan made after it: the supervisor's ceiling on this
// machine, the smaller of the project's setting and the machine's policy. 0.38.1: the supervisor set line.max_parallel.
func (l *Line) SetMaxParallel(n int) {
	if n >= 1 {
		l.maxPar = n
	}
}

// Notes are what the command says on standard error (a record that could not be committed).
func (l *Line) Notes() []string { return l.notes }

// Integration is the integration branch as intake names it.
func (l *Line) Integration() specs.Integration {
	return specs.ReadIntegration(l.Ctx, l.Project, l.named)
}

// row is one slice revision a source offers, with its text: for intake only, never reported.
type row struct {
	Source     string
	Repository *string
	Issue      *int
	SliceID    string
	Revision   int
	Title      *string
	Epic       EpicRef
	Depends    []Dep
	Follows    *int
	Jira       *string
	Order      *int
	ReadyAt    string
	ApprovedBy *string
	Why, Spec  string
	WhySHA     string
	SpecSHA    string
	Digest     string
	Mocks      []rules.Mock
	MocksSHA   string
	Small      *rules.Small
	MockFiles  map[string][]byte
	Key        string
	HeldBy     *Holder
	checked    *Checked // what the issue said when it was checked: for progress, never written from here
}

// NotAccepted is a slice issue or folder that is not accepted, with the reason. It is never built.
type NotAccepted struct {
	Issue    *int    `json:"issue,omitzero"`
	Folder   string  `json:"folder,omitzero"`
	SliceID  *string `json:"slice_id"`
	Revision *int    `json:"revision,omitzero"`
	Reason   string  `json:"reason"`
	Waiting  string  `json:"waiting,omitzero"`
}

func sourceKey(source string, repository *string, issue *int, sliceID string, revision int) string {
	if source == "github" {
		return fmt.Sprintf("github:%s#%d@r%d", deref(repository), deref(issue), revision)
	}
	return fmt.Sprintf("%s:%s@r%d", source, sliceID, revision)
}

// gates is what the intent station's gates say against a slice: the spec validator's errors and the why's problems.
func (l *Line) gates(sliceID, why, spec string) []string {
	var problems []string
	findings, model := slice.Analyze(spec, specs.SpecName(sliceID, spec), slice.Options{Ready: true})
	for _, f := range findings {
		if f.Severity == "error" {
			problems = append(problems, fmt.Sprintf("%s [%s]", f.Message, f.Rule))
		}
	}
	if model != nil && model.SliceID != "" && model.SliceID != sliceID {
		problems = append(problems, "its spec is titled "+model.SliceID)
	}
	if l.n.CheckIntent == nil {
		return append(problems, "its why cannot be checked: the intent station is not joined to this program")
	}
	dir, err := os.MkdirTemp("", "mach-intake-")
	if err != nil {
		return append(problems, "its why could not be checked: "+err.Error())
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, sliceID+".md")
	if err := os.WriteFile(path, []byte(why), 0o644); err != nil {
		return append(problems, "its why could not be checked: "+err.Error())
	}
	found := l.n.CheckIntent(path, []string{"Slice", "Status"})
	for i, p := range found {
		if i == 3 {
			break
		}
		problems = append(problems, "its why is incomplete ("+p+")")
	}
	return problems
}

func notAcceptedGates(problems []string) string {
	if len(problems) > 5 {
		problems = problems[:5]
	}
	return "Not accepted: its spec does not pass the intent station's gates: " + strings.Join(problems, "; ")
}

type githubFound struct {
	read        bool
	repository  *string
	rows        []*row
	notAccepted []NotAccepted
	problem     string
	listed      []int
	notes       []string
	// proposed are the open proposals (0.53.0), read for what a ready slice waits for and what is coming, never to be
	// built; nil when they could not be read.
	proposed       []issues.ProposedSlice
	proposedFailed string
}

func (l *Line) tracker(provider string) (*issues.Tracker, error) {
	return l.n.tickets().Open(l.Ctx, l.Project, l.Getenv, l.Now, provider)
}

func decisionOf(raw jsontext.Value) rules.SliceDecision {
	var d rules.SliceDecision
	if len(raw) == 0 || json.Unmarshal(raw, &d) != nil || d.State == "" {
		return rules.SliceDecision{State: "not_accepted", Reason: "Not accepted: the ticket station could not check it."}
	}
	return d
}

func withoutText(d rules.SliceDecision) jsontext.Value {
	d.Why, d.Spec = nil, nil
	data, _ := json.Marshal(d)
	var m map[string]jsontext.Value
	_ = json.Unmarshal(data, &m)
	delete(m, "why")
	delete(m, "spec")
	out, _ := json.Marshal(m, json.Deterministic(true))
	return out
}

// fromGitHub is the ready slice issues, each checked by the ticket station (cached while the issue has not changed).
func (l *Line) fromGitHub(led *Ledger, dryRun bool) githubFound {
	found := githubFound{}
	t, err := l.tracker("github")
	if err != nil {
		found.problem = "The ticket station could not list slice issues."
		return found
	}
	listed := t.SliceList()
	if listed.Repository != "" {
		found.repository = ptr(listed.Repository)
	}
	if listed.Issues == nil {
		kind := listed.Failure.KindOf()
		if kind != "no_github" && kind != "no_gh" {
			found.problem = fmt.Sprintf("GitHub could not be read (%s); what was taken in before is kept.", kind)
		}
		return found
	}
	found.read = true
	if listed.LimitReached {
		found.problem = "200 or more issues are marked ready; only the first 200 were read this time."
	}
	if proposals := t.ProposedIn(listed.Repository); proposals.Issues != nil {
		found.proposed = proposals.Issues
	} else {
		found.proposedFailed = proposals.Failure.KindOf()
	}
	for _, item := range listed.Issues {
		issue := int(item.Number)
		found.listed = append(found.listed, issue)
		if item.Proposed {
			// A slice caught part-way through being marked ready: its approval decides, as for any ready slice.
			found.notes = append(found.notes, fmt.Sprintf("Issue #%d carries %s as well as %s; its approval decides whether it is built, as for any "+
				"slice marked ready. Product Studio takes %s off when it marks a slice ready; if it stays, take it off the issue on GitHub.",
				issue, rules.ProposedLabel, rules.ReadyLabel, rules.ProposedLabel))
		}
		key := fmt.Sprint(issue)
		cached := led.Checked[key]
		var checked *Checked
		var why, spec *string
		// A check an earlier MACH cached has no status comments at all (nil, where one with none has an empty list): it is
		// made again, so a slice's stage is not shown as "building" until its issue next changes.
		if cached != nil && cached.UpdatedAt == item.UpdatedAt && !cached.Transient && len(cached.Decision) > 0 && cached.Moments != nil {
			checked = cached
		} else {
			answer := t.SliceCheck(item.Number, item.Taken)
			checked = &Checked{UpdatedAt: item.UpdatedAt, Title: answer.Title, Transient: answer.Transient, At: l.now(),
				BuildingSince: nilIfEmpty(answer.BuildingSince), BuildingBy: nilIfEmpty(answer.BuildingBy), Claims: []jsontext.Value{}, Moments: answer.Moments}
			checked.Building = answer.Building != nil && *answer.Building
			if checked.Moments == nil {
				checked.Moments = []rules.StatusSeen{} // none seen, which is not the same as never looked for
			}
			checked.Epic = jsontext.Value("null")
			if answer.Epic != nil {
				checked.Epic, _ = json.Marshal(answer.Epic)
			}
			for _, c := range answer.Claims {
				raw, _ := json.Marshal(c)
				checked.Claims = append(checked.Claims, raw)
			}
			if answer.Decision.State == "accepted" {
				why, spec = answer.Decision.Why, answer.Decision.Spec
			}
			checked.Decision = withoutText(answer.Decision)
			if !dryRun {
				led.Checked[key] = checked
			}
		}
		decision := decisionOf(checked.Decision)
		marker := decision.Marker
		if marker == nil {
			marker = &rules.SliceMarkerInfo{}
		}
		na := NotAccepted{Issue: ptr(issue), SliceID: nilIfEmpty(marker.SliceID), Revision: nilIfZero(marker.Revision), Reason: decision.Reason}
		if decision.State != "accepted" {
			found.notAccepted = append(found.notAccepted, na)
			continue
		}
		if why == nil || spec == nil { // accepted earlier: the text is in received/ if it was taken in
			entry := led.Slices[marker.SliceID]
			skey := sourceKey("github", found.repository, ptr(issue), marker.SliceID, marker.Revision)
			if _, taken := led.Intakes[skey]; taken && entry != nil && entry.IntakeKey == skey {
				w, s, err := l.stored(entry)
				if err != nil {
					na.Reason = "Not accepted: " + err.Error()
					found.notAccepted = append(found.notAccepted, na)
					continue
				}
				why, spec = &w, &s
			} else {
				again := t.SliceCheck(item.Number, item.Taken)
				why, spec = again.Decision.Why, again.Decision.Spec
				if why == nil || spec == nil {
					na.Reason = again.Decision.Reason
					if na.Reason == "" {
						na.Reason = "Not accepted: it could not be read again."
					}
					found.notAccepted = append(found.notAccepted, na)
					continue
				}
			}
		}
		held := l.heldElsewhere(led, found.repository, issue, marker, checked)
		if problems := l.gates(marker.SliceID, *why, *spec); len(problems) > 0 {
			na.Reason = notAcceptedGates(problems)
			found.notAccepted = append(found.notAccepted, na)
			continue
		}
		if marker.Jira != nil && !rules.IsJiraKey(*marker.Jira) {
			na.Reason = rules.SliceNotAccepted["bad_jira"]
			found.notAccepted = append(found.notAccepted, na)
			continue
		}
		var mocks []rules.Mock
		if marker.MocksSHA256 != "" {
			mocks = marker.Mocks
			if len(rules.MockProblems(mocks)) > 0 || rules.MocksSHA256(mocks) != marker.MocksSHA256 {
				na.Reason = rules.SliceNotAccepted["edited"]
				found.notAccepted = append(found.notAccepted, na)
				continue
			}
		}
		if marker.Small != nil && !rules.IsSmallRecord(marker.Small) {
			na.Reason = rules.SliceNotAccepted["edited"]
			found.notAccepted = append(found.notAccepted, na)
			continue
		}
		var epic struct {
			EpicID *string `json:"epic_id"`
			Title  *string `json:"title"`
			Order  []int   `json:"order"`
		}
		_ = json.Unmarshal(checked.Epic, &epic)
		r := &row{Source: "github", Repository: found.repository, Issue: ptr(issue), SliceID: marker.SliceID, Revision: marker.Revision,
			Title: checked.Title, Epic: EpicRef{EpicID: epic.EpicID, Issue: nilIfZero(marker.Epic), Title: epic.Title}, Follows: marker.Follows,
			Jira: marker.Jira, ReadyAt: decision.ReadyAt, ApprovedBy: nilIfEmpty(decision.ApprovedBy), Why: *why, Spec: *spec,
			WhySHA: specs.TextSHA(*why), SpecSHA: specs.TextSHA(*spec), Small: marker.Small, HeldBy: held, checked: checked}
		for _, dep := range marker.Depends {
			r.Depends = append(r.Depends, Dep{Issue: ptr(dep)})
		}
		if i := slices.Index(epic.Order, issue); i >= 0 {
			r.Order = ptr(i)
		}
		small := ""
		if marker.Small != nil {
			small, _ = rules.SmallSuffix(marker.Small)
		}
		if mocks != nil {
			r.Mocks, r.MocksSHA = mocks, marker.MocksSHA256
		}
		r.Digest = specs.DigestOf(r.Why, r.Spec, r.MocksSHA, small)
		r.Key = sourceKey("github", found.repository, r.Issue, r.SliceID, r.Revision)
		found.rows = append(found.rows, r)
	}
	return found
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nilIfZero(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

// readFolder is one ready folder's three files, verified by their hashes and the intent gates: (row, "") or (nil,
// reason). A slice with design mocks also holds mocks/<sha256>.<ext>, exactly the pictures its slice.json lists.
func (l *Line) readFolder(files map[string][]byte, where, source string, mockFiles map[string][]byte) (*row, string) {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"slice.json", "spec.md", "why.md"}) {
		if len(mockFiles) > 0 {
			return nil, "Not accepted: " + where + " must hold exactly slice.json, spec.md and why.md, and its design mocks in mocks/."
		}
		return nil, "Not accepted: " + where + " must hold exactly slice.json, spec.md and why.md."
	}
	for _, data := range files {
		if len(data) > specs.MaxTextBytes {
			return nil, "Not accepted: a file in " + where + " is too large to be a slice."
		}
	}
	var raw map[string]jsontext.Value
	if json.Unmarshal(files["slice.json"], &raw) != nil || !utf8(files["why.md"]) || !utf8(files["spec.md"]) {
		return nil, "Not accepted: " + where + " could not be read as text and JSON."
	}
	why, spec := string(files["why.md"]), string(files["spec.md"])
	var rec struct {
		SchemaVersion *int                      `json:"schema_version"`
		SliceID       *string                   `json:"slice_id"`
		Title         *string                   `json:"title"`
		Revision      *int                      `json:"revision"`
		Epic          map[string]jsontext.Value `json:"epic"`
		Dependencies  []string                  `json:"dependencies"`
		SpecSHA256    *string                   `json:"spec_sha256"`
		WhySHA256     *string                   `json:"why_sha256"`
		Jira          *string                   `json:"jira"`
		Mocks         []rules.Mock              `json:"mocks"`
		Small         *rules.Small              `json:"small"`
	}
	shapeOK := json.Unmarshal(files["slice.json"], &rec) == nil
	if j, ok := raw["jira"]; ok {
		var key string
		if json.Unmarshal(j, &key) != nil || !rules.IsJiraKey(key) {
			return nil, "Not accepted: the Jira key in " + where + "/slice.json is not in Jira's form (such as ABC-123)."
		}
	}
	_, hasMocks := raw["mocks"]
	if hasMocks || len(mockFiles) > 0 {
		if reason := folderMocks(rec.Mocks, hasMocks && shapeOK, mockFiles, where); reason != "" {
			return nil, reason
		}
	}
	if s, ok := raw["small"]; ok && (rec.Small == nil || !rules.IsSmallJSON(s)) {
		return nil, "Not accepted: the small-change record in " + where + "/slice.json is not in the form Product Studio writes."
	}
	var keys []string
	for k := range raw {
		if k != "jira" && k != "mocks" && k != "small" {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var epicID, epicTitle string
	epicOK := rec.Epic != nil && len(rec.Epic) == 2 && json.Unmarshal(rec.Epic["epic_id"], &epicID) == nil && json.Unmarshal(rec.Epic["title"], &epicTitle) == nil
	depsOK := rec.Dependencies != nil
	for _, d := range rec.Dependencies {
		depsOK = depsOK && specs.SliceIDRE.MatchString(d)
	}
	if !shapeOK || !slices.Equal(keys, folderKeys) || rec.SchemaVersion == nil || *rec.SchemaVersion != 1 || rec.SliceID == nil ||
		!specs.SliceIDRE.MatchString(*rec.SliceID) || rec.Revision == nil || *rec.Revision < 1 || rec.Title == nil || !epicOK ||
		!rules.EpicIDRE.MatchString(epicID) || !depsOK {
		return nil, "Not accepted: " + where + "/slice.json is not in the form Product Studio writes."
	}
	if specs.TextSHA(spec) != deref(rec.SpecSHA256) || specs.TextSHA(why) != deref(rec.WhySHA256) {
		return nil, "Not accepted: the spec or the why in " + where + " is not the text that was approved (its SHA-256 does not match)."
	}
	if problems := l.gates(*rec.SliceID, why, spec); len(problems) > 0 {
		return nil, notAcceptedGates(problems)
	}
	r := &row{Source: source, SliceID: *rec.SliceID, Revision: *rec.Revision, Title: ptr(rules.IssueTitle(*rec.Title)),
		Epic: EpicRef{EpicID: ptr(epicID), Title: ptr(rules.IssueTitle(epicTitle))}, Jira: rec.Jira, Why: why, Spec: spec,
		WhySHA: *rec.WhySHA256, SpecSHA: *rec.SpecSHA256, Small: rec.Small, Depends: []Dep{}}
	for _, d := range rec.Dependencies {
		r.Depends = append(r.Depends, Dep{SliceID: ptr(d)})
	}
	small := ""
	if rec.Small != nil {
		small, _ = rules.SmallSuffix(rec.Small)
	}
	if len(rec.Mocks) > 0 {
		r.Mocks, r.MocksSHA, r.MockFiles = rec.Mocks, rules.MocksSHA256(rec.Mocks), mockFiles
	}
	r.Digest = specs.DigestOf(why, spec, r.MocksSHA, small)
	r.Key = sourceKey(source, nil, nil, r.SliceID, r.Revision)
	return r, ""
}

func utf8(b []byte) bool { return utf8pkg.Valid(b) }

// folderMocks is why a folder's design mocks are not accepted, or "": the folder holds exactly the listed pictures, each
// checked by its SHA-256 and its content.
func folderMocks(mocks []rules.Mock, listed bool, mockFiles map[string][]byte, where string) string {
	if !listed || len(rules.MockProblems(mocks)) > 0 {
		if listed {
			return "Not accepted: " + where + "/slice.json lists design mocks that are not in the form Product Studio writes."
		}
		return "Not accepted: " + where + "/mocks/ holds pictures that its slice.json does not list."
	}
	names := map[string]rules.Mock{}
	var sorted []string
	for _, m := range mocks {
		names[rules.MockFileName(m)] = m
		sorted = append(sorted, rules.MockFileName(m))
	}
	slices.Sort(sorted)
	var have []string
	for name := range mockFiles {
		have = append(have, name)
	}
	slices.Sort(have)
	if !slices.Equal(have, sorted) {
		return fmt.Sprintf("Not accepted: %s/mocks/ must hold exactly the design mocks its slice.json lists (%s).", where, strings.Join(sorted, ", "))
	}
	for _, name := range sorted {
		if problem := rules.CheckMockFile(names[name], mockFiles[name]); problem != "" {
			return fmt.Sprintf("Not accepted: the design mock %s/mocks/%s is not the approved picture: %s.", where, name, problem)
		}
	}
	return ""
}

type foldersFound struct {
	rows        []*row
	notAccepted []NotAccepted
	present     []string
	mockFiles   map[string]map[string][]byte
}

// fromFolders is the ready folders committed on the integration branch, read from Git objects at commit.
func (l *Line) fromFolders(commit string) foldersFound {
	found := foldersFound{mockFiles: map[string]map[string][]byte{}}
	if commit == "" {
		return found
	}
	listing, _ := gitx.At(l.Project).Lines(l.Ctx, "ls-tree", "-r", "--name-only", commit, "--", specs.ReadyDir)
	folders := map[string]map[string][]byte{}
	read := func(path string) []byte {
		data, ok := specs.Blob(l.Ctx, l.Project, commit, path)
		if !ok {
			return []byte{}
		}
		return data
	}
	for _, path := range listing {
		parts := strings.Split(path, "/")
		if len(parts) > 3 && (parts[2] == ideasFolder || parts[2] == needsFolder || parts[2] == designFolder) {
			continue
		}
		where := strings.Join(parts[:min(3, len(parts))], "/")
		if len(parts) == 5 && parts[3] == "mocks" {
			if found.mockFiles[where] == nil {
				found.mockFiles[where] = map[string][]byte{}
			}
			found.mockFiles[where][parts[4]] = read(path)
			continue
		}
		if folders[where] == nil {
			folders[where] = map[string][]byte{}
		}
		if len(parts) != 4 {
			folders[where]["(unexpected)"] = []byte{}
			continue
		}
		folders[where][parts[3]] = read(path)
	}
	wheres := make([]string, 0, len(folders))
	for w := range folders {
		wheres = append(wheres, w)
	}
	slices.Sort(wheres)
	for _, where := range wheres {
		name := where[strings.LastIndex(where, "/")+1:]
		if name == principlesFolder {
			continue
		}
		r, reason := l.readFolder(folders[where], where, "folder", found.mockFiles[where])
		if r != nil && r.SliceID != name {
			r, reason = nil, fmt.Sprintf("Not accepted: %s holds %s.", where, r.SliceID)
		}
		found.present = append(found.present, name)
		if r == nil {
			na := NotAccepted{Folder: where, Reason: reason}
			if specs.SliceIDRE.MatchString(name) {
				na.SliceID = ptr(name)
			}
			found.notAccepted = append(found.notAccepted, na)
		} else {
			found.rows = append(found.rows, r)
		}
	}
	return found
}

// folderFiles is a ready folder's files and its design mocks, read from disk: plain files only, each bounded.
func folderFiles(folder string) (map[string][]byte, map[string][]byte, error) {
	if fi, err := os.Lstat(folder); err != nil || !fi.IsDir() {
		return nil, nil, intakeError("%s is not a folder.", folder)
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, nil, err
	}
	files, mocks := map[string][]byte{}, map[string][]byte{}
	for _, e := range entries {
		path := filepath.Join(folder, e.Name())
		if e.Name() == "mocks" && e.IsDir() && e.Type()&os.ModeSymlink == 0 {
			pictures, _ := os.ReadDir(path)
			for _, p := range pictures {
				info, err := p.Info()
				if err != nil || !info.Mode().IsRegular() || info.Size() > rules.MockMaxBytes {
					return nil, nil, intakeError("%s must hold only the slice's design mocks, as plain files of at most %d MB.", path, rules.MockMaxBytes/(1024*1024))
				}
				data, err := os.ReadFile(filepath.Join(path, p.Name()))
				if err != nil {
					return nil, nil, err
				}
				mocks[p.Name()] = data
			}
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil, nil, intakeError("%s must hold exactly slice.json, spec.md and why.md, as plain files.", folder)
		}
		if info.Size() > specs.MaxTextBytes {
			return nil, nil, intakeError("%s in %s is too large to be a slice.", e.Name(), folder)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, err
		}
		files[e.Name()] = data
	}
	return files, mocks, nil
}

// fromStudioHere is the ready folders this computer's Product Studio wrote when it did not use GitHub
// (.factory/studio/draft/product/ready/SLICE-NNN/), taken in as `product import` takes a folder in.
func (l *Line) fromStudioHere() ([]*row, []NotAccepted) {
	var rows []*row
	var na []NotAccepted
	ready := filepath.Join(append([]string{l.Project}, studioReady...)...)
	for depth := 1; depth <= len(studioReady); depth++ {
		if fi, err := os.Lstat(filepath.Join(append([]string{l.Project}, studioReady[:depth]...)...)); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return nil, nil
		}
	}
	entries, err := os.ReadDir(ready)
	if err != nil {
		return nil, nil
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int {
		if x, y := specs.Number(a.Name()), specs.Number(b.Name()); x != y {
			return x - y
		}
		return strings.Compare(a.Name(), b.Name())
	})
	for _, e := range entries {
		if !specs.SliceIDRE.MatchString(e.Name()) || !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		where := strings.Join(studioReady, "/") + "/" + e.Name()
		files, mocks, err := folderFiles(filepath.Join(ready, e.Name()))
		if err != nil {
			na = append(na, NotAccepted{Folder: where, SliceID: ptr(e.Name()), Reason: "Not accepted: " + messageOf(err)})
			continue
		}
		r, reason := l.readFolder(files, where, "import", mocks)
		if r != nil && r.SliceID != e.Name() {
			r, reason = nil, fmt.Sprintf("Not accepted: %s holds %s.", where, r.SliceID)
		}
		if r == nil {
			na = append(na, NotAccepted{Folder: where, SliceID: ptr(e.Name()), Reason: reason})
		} else {
			rows = append(rows, r)
		}
	}
	return rows, na
}

func messageOf(err error) string {
	if msg, ok := asRefusal(err); ok {
		return msg
	}
	return err.Error()
}

// withMocks: a slice issue names its design mocks by SHA-256 only; the pictures come from product/ready/SLICE-NNN/mocks/
// on the integration branch. Until every one is there and is that picture, the slice waits.
func withMocks(rows []*row, mockFiles map[string]map[string][]byte) ([]*row, []NotAccepted) {
	var kept []*row
	var waiting []NotAccepted
	for _, r := range rows {
		if len(r.Mocks) == 0 {
			kept = append(kept, r)
			continue
		}
		where := specs.ReadyDir + "/" + r.SliceID
		files := mockFiles[where]
		var problems []string
		picked := map[string][]byte{}
		for _, m := range r.Mocks {
			name := rules.MockFileName(m)
			data, ok := files[name]
			problem := "it is not there"
			if ok {
				problem = rules.CheckMockFile(m, data)
			}
			if problem != "" {
				problems = append(problems, fmt.Sprintf("%s/mocks/%s: %s", where, name, problem))
			}
			picked[name] = data
		}
		if len(problems) > 0 {
			if len(problems) > 4 {
				problems = problems[:4]
			}
			waiting = append(waiting, NotAccepted{Issue: r.Issue, SliceID: ptr(r.SliceID), Revision: ptr(r.Revision), Waiting: "mocks",
				Reason: "Waiting for its design mocks: the approved pictures must be committed to the integration branch at " + where + "/mocks/. " +
					strings.Join(problems, "; ") + "."})
			continue
		}
		r.MockFiles = picked
		kept = append(kept, r)
	}
	return kept, waiting
}

// Classified is where one ready slice revision stands against the ledger: new, known, modified or refused.
type Classified struct {
	Source              string  `json:"source"`
	Issue               *int    `json:"issue"`
	SliceID             string  `json:"slice_id"`
	Revision            int     `json:"revision"`
	Title               *string `json:"title"`
	Epic                EpicRef `json:"epic"`
	Depends             []Dep   `json:"depends"`
	Follows             *int    `json:"follows"`
	Digest              string  `json:"digest"`
	ReadyAt             string  `json:"ready_at"`
	Key                 string  `json:"key"`
	Status              string  `json:"status"`
	TicketID            *string `json:"ticket_id,omitzero"`
	Reason              string  `json:"reason,omitzero"`
	WasRevision         *int    `json:"was_revision,omitzero"`
	Work                string  `json:"work,omitzero"`
	BeingBuiltElsewhere string  `json:"being_built_elsewhere,omitzero"`
}

// Discovered is what the sources offer against what the ledger knows. Reads only.
type Discovered struct {
	Source           map[string]any `json:"source"`
	GitHub           map[string]any `json:"github"`
	Notes            []string       `json:"notes"`
	Refused          []string       `json:"refused"`
	Slices           []Classified   `json:"slices"`
	NotAccepted      []NotAccepted  `json:"not_accepted"`
	PreviousIntake   *string        `json:"previous_intake"`
	ListedIssues     []int          `json:"listed_issues"`
	Withdrawn        []Withdrawn    `json:"withdrawn"`
	rows             []*row
	githubRead       bool
	githubRepository *string
	// proposed are the open proposals as GitHub gave them (0.53.0): for `mach progress` only, never taken in, never
	// among NotAccepted. nil when they were not read.
	proposed       []issues.ProposedSlice
	proposedFailed string
}

// Withdrawn is a slice the ledger holds that its source no longer offers.
type Withdrawn struct {
	SliceID string `json:"slice_id"`
	Issue   *int   `json:"issue"`
	Reason  string `json:"reason"`
}

func sameIssue(a, b *int) bool     { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
func sameString(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// Discover is what is ready to be taken in, what is not accepted and why, against what the ledger knows.
func (l *Line) Discover(led *Ledger, dryRun bool) *Discovered {
	source := l.Integration()
	gh := l.fromGitHub(led, dryRun)
	commit := ""
	if len(source.Problems) == 0 {
		commit = source.ProductCommit
	}
	folders := l.fromFolders(commit)
	d := &Discovered{
		Source: map[string]any{"branch": nilIfEmpty(source.Branch), "commit": nilIfEmpty(source.ProductCommit), "has_remote": source.HasRemote},
		GitHub: map[string]any{"repository": gh.repository, "read": gh.read, "problem": nilIfEmpty(gh.problem)},
		Notes:  append([]string{}, source.Notes...), Refused: append([]string{}, source.Problems...), Slices: []Classified{},
		ListedIssues: nonNil(gh.listed), githubRead: gh.read, githubRepository: gh.repository}
	if led.Source != nil {
		d.PreviousIntake = led.Source.Commit
	}
	if gh.problem != "" {
		d.Notes = append(d.Notes, gh.problem)
	}
	d.Notes = append(d.Notes, gh.notes...)
	d.proposed, d.proposedFailed = gh.proposed, gh.proposedFailed
	ghRows, waiting := withMocks(gh.rows, folders.mockFiles)
	offered := map[string]bool{}
	for _, r := range ghRows {
		offered[r.SliceID] = true
	}
	for _, na := range append(append([]NotAccepted{}, gh.notAccepted...), waiting...) {
		if na.SliceID != nil {
			offered[*na.SliceID] = true
		}
	}
	for _, p := range folders.present {
		offered[p] = true
	}
	hereRows, hereNA := l.fromStudioHere()
	var keptHere []*row
	for _, r := range hereRows {
		if !offered[r.SliceID] {
			keptHere = append(keptHere, r)
		}
	}
	d.NotAccepted = append(append(append([]NotAccepted{}, gh.notAccepted...), waiting...), folders.notAccepted...)
	for _, na := range hereNA {
		if na.SliceID == nil || !offered[*na.SliceID] {
			d.NotAccepted = append(d.NotAccepted, na)
		}
	}
	seen := map[string]*row{}
	var order []string
	type epicSeen struct{ title, sliceID string }
	epics := map[string]epicSeen{}
	for _, r := range append(append(append([]*row{}, ghRows...), folders.rows...), keptHere...) {
		epicID, title := deref(r.Epic.EpicID), deref(r.Epic.Title)
		if (r.Source == "folder" || r.Source == "import") && seen[r.SliceID] == nil {
			if known, ok := epics[epicID]; ok && known.title != title {
				d.NotAccepted = append(d.NotAccepted, NotAccepted{Folder: specs.ReadyDir + "/" + r.SliceID, SliceID: ptr(r.SliceID), Revision: ptr(r.Revision),
					Reason: fmt.Sprintf("Not accepted: its epic is %s \"%s\", but %s's epic %s is \"%s\". Two computers numbered two epics alike, or one epic has "+
						"two titles. The product manager gives this slice's epic its own ID in Product Studio, or one title, and publishes it again.",
						epicID, title, known.sliceID, epicID, known.title)})
				continue
			}
		}
		if r.Epic.EpicID != nil && r.Epic.Title != nil && seen[r.SliceID] == nil {
			if _, ok := epics[epicID]; !ok {
				epics[epicID] = epicSeen{title, r.SliceID}
			}
		}
		if other := seen[r.SliceID]; other != nil {
			na := NotAccepted{SliceID: ptr(r.SliceID), Revision: ptr(r.Revision)}
			if r.Issue != nil {
				na.Issue = r.Issue
			} else {
				na.Folder = specs.ReadyDir + "/" + r.SliceID
			}
			where := specs.ReadyDir + "/" + other.SliceID
			if other.Issue != nil {
				where = fmt.Sprintf("#%d", *other.Issue)
			}
			na.Reason = fmt.Sprintf("Not accepted: %s is also marked ready in %s; a slice is handed over once.", r.SliceID, where)
			d.NotAccepted = append(d.NotAccepted, na)
			continue
		}
		seen[r.SliceID] = r
		order = append(order, r.SliceID)
		c := l.classify(led, r, source)
		if r.HeldBy != nil {
			_, c.BeingBuiltElsewhere = l.heldReason(r.SliceID, r.HeldBy)
		}
		d.Slices = append(d.Slices, c)
	}
	for _, id := range order {
		d.rows = append(d.rows, seen[id])
	}
	d.Withdrawn = []Withdrawn{}
	for _, id := range sortedSlices(led) {
		e := led.Slices[id]
		if seen[id] != nil || e.Source == "import" || e.DispatchedAt != nil || e.Integrated != nil {
			continue
		}
		reason := ""
		switch {
		case e.Source == "github" && (!gh.read || !sameString(e.Repository, gh.repository)):
			continue
		case e.Source == "github" && e.Issue != nil && slices.Contains(gh.listed, *e.Issue) && len(e.Reissued) == 0:
			for _, na := range gh.notAccepted {
				if sameIssue(na.Issue, e.Issue) {
					reason = na.Reason
					break
				}
			}
		case e.Source == "github" && len(e.Reissued) > 0:
			why, known := l.takenBack(e)
			if !known {
				continue
			}
			reason = why
		case e.Source == "github" && e.Issue != nil && proposalAt(gh.proposed, *e.Issue) != nil:
			reason = fmt.Sprintf("Issue #%d is a proposal again: product took it back to refine it. It is taken in again once product marks it "+
				"ready in Product Studio.", *e.Issue)
		case e.Source == "github":
			reason = fmt.Sprintf("Issue #%d is no longer open and marked ready.", deref(e.Issue))
		case slices.Contains(folders.present, id):
			for _, na := range folders.notAccepted {
				if deref(na.SliceID) == id {
					reason = na.Reason
					break
				}
			}
		default:
			reason = fmt.Sprintf("%s/%s is no longer on the integration branch.", specs.ReadyDir, id)
		}
		if reason != "" {
			d.Withdrawn = append(d.Withdrawn, Withdrawn{SliceID: id, Issue: e.Issue, Reason: reason})
		}
	}
	d.NotAccepted = nonNil(d.NotAccepted)
	if gh.read && gh.proposed != nil {
		led.Proposed = proposedDependencies(led, d.rows, gh.proposed)
	}
	return d
}

// proposalAt is the proposal on issue n, nil when n is not one.
func proposalAt(proposed []issues.ProposedSlice, n int) *issues.ProposedSlice {
	for i := range proposed {
		if proposed[i].Number == int64(n) {
			return &proposed[i]
		}
	}
	return nil
}

// proposedDependencies is, of the proposals GitHub gave, those a slice offered now or held in the ledger depends on by
// issue: what the plan needs to say a ready slice waits for a slice product has not marked ready yet. nil when there is
// none, so a ledger with no such dependency records nothing about proposals.
func proposedDependencies(led *Ledger, rows []*row, proposed []issues.ProposedSlice) map[string]*ProposedSeen {
	var out map[string]*ProposedSeen
	note := func(deps []Dep) {
		for _, d := range deps {
			if d.Issue == nil {
				continue
			}
			if p := proposalAt(proposed, *d.Issue); p != nil {
				if out == nil {
					out = map[string]*ProposedSeen{}
				}
				out[fmt.Sprint(*d.Issue)] = &ProposedSeen{SliceID: nilIfEmpty(p.SliceID)}
			}
		}
	}
	for _, r := range rows {
		note(r.Depends)
	}
	for _, id := range sortedSlices(led) {
		note(led.Slices[id].Depends)
	}
	return out
}

func nonNil[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

func sortedSlices(led *Ledger) []string {
	ids := make([]string, 0, len(led.Slices))
	for id := range led.Slices {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int {
		if x, y := specs.Number(a), specs.Number(b); x != y {
			return x - y
		}
		return strings.Compare(a, b)
	})
	return ids
}

// takenBack is why a GitHub slice the builders took is no longer offered ("" when its issue still carries, unedited,
// the approval of exactly the revision this ledger holds), and false when GitHub could not say.
func (l *Line) takenBack(e *Entry) (string, bool) {
	t, err := l.tracker("github")
	if err != nil || e.Issue == nil {
		return "", false
	}
	answer := t.SliceCheck(int64(*e.Issue), true)
	d := answer.Decision
	if d.State == "" || answer.Transient || (answer.Failure != nil && d.State != "accepted") {
		return "", false
	}
	if answer.Repository != deref(e.Repository) {
		return fmt.Sprintf("Issue #%d is not in %s, the repository it was taken in from.", *e.Issue, deref(e.Repository)), true
	}
	if d.State != "accepted" {
		reason := d.Reason
		if reason == "" {
			reason = "Not accepted."
		}
		return fmt.Sprintf("Issue #%d: %s", *e.Issue, reason), true
	}
	m := d.Marker
	same := m != nil && m.SliceID == e.SliceID && m.Revision == e.Revision && d.Why != nil && d.Spec != nil &&
		specs.TextSHA(*d.Why) == e.WhySHA256 && specs.TextSHA(*d.Spec) == e.SpecSHA256 && m.MocksSHA256 == e.MocksSHA256 && m.Small.Equal(e.Small)
	if !same {
		return fmt.Sprintf("Issue #%d no longer carries revision %d of %s as it was approved.", *e.Issue, e.Revision, e.SliceID), true
	}
	return "", true
}

// classify is where one ready slice revision stands against the ledger.
func (l *Line) classify(led *Ledger, r *row, source specs.Integration) Classified {
	c := Classified{Source: r.Source, Issue: r.Issue, SliceID: r.SliceID, Revision: r.Revision, Title: r.Title, Epic: r.Epic, Depends: nonNil(r.Depends),
		Follows: r.Follows, Digest: r.Digest, ReadyAt: r.ReadyAt, Key: r.Key}
	e := led.Slices[r.SliceID]
	if e == nil {
		c.Status = "new"
		return c
	}
	same := e.Source == r.Source && sameIssue(e.Issue, r.Issue) && sameString(e.Repository, r.Repository)
	byHand := (e.Source == "folder" || e.Source == "import") && (r.Source == "folder" || r.Source == "import") && r.Issue == nil
	if e.Digest == r.Digest && (same || byHand) {
		c.Status, c.TicketID = "known", e.TicketID
		return c
	}
	if in := led.Intakes[r.Key]; in != nil && in.Digest != r.Digest {
		c.Status = "refused"
		c.Reason = fmt.Sprintf("Revision %d of %s was taken in before with other text. A changed slice must be approved as a new revision.", r.Revision, r.SliceID)
		return c
	}
	state := l.Work(e.Ticket(), source.Ref, e.EarlierRuns, true).Status
	if !same && state != "integrated" {
		where := "its " + e.Source
		if e.Issue != nil {
			where = fmt.Sprintf("#%d", *e.Issue)
		}
		c.Status = "refused"
		c.Reason = fmt.Sprintf("%s is already taken in from %s and is not shipped; a slice is handed over once.", r.SliceID, where)
		return c
	}
	if r.Revision < e.Revision && same {
		c.Status = "refused"
		c.Reason = fmt.Sprintf("Revision %d is older than revision %d, which was taken in already.", r.Revision, e.Revision)
		return c
	}
	c.Status, c.WasRevision, c.TicketID, c.Work = "modified", ptr(e.Revision), e.TicketID, state
	return c
}

// ---- M20 A1: the claim on GitHub, so one Factory builds a slice ----

type factoryJSON struct {
	SchemaVersion int        `json:"schema_version"`
	FactoryID     string     `json:"factory_id"`
	MadeAt        string     `json:"made_at"`
	Rest          store.Rest `json:"-"`
}

// FactorySecret is this Factory's own random value, made once (when it first claims; never by a read) and kept on this
// machine only, in .factory/local/factory.json.
func (l *Line) FactorySecret(make bool) (string, error) {
	folder := store.In(l.Project).Local()
	path := filepath.Join(folder, "factory.json")
	for _, p := range []string{folder, path} {
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return "", intakeError("%s is a symbolic link. This Factory's own value must be a real file inside the project.", path)
		}
	}
	var f factoryJSON
	if store.Read(path, &f) == nil && hex32RE.MatchString(f.FactoryID) {
		return f.FactoryID, nil
	}
	if !make {
		return "", nil
	}
	b := make16()
	if _, err := os.Stat(filepath.Join(folder, ".gitignore")); err != nil {
		_ = store.WriteFile(filepath.Join(folder, ".gitignore"), []byte("*\n"), 0o644)
	}
	if err := store.Write(path, factoryJSON{SchemaVersion: 1, FactoryID: b, MadeAt: l.now()}); err != nil {
		return "", err
	}
	return b, nil
}

func make16() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (l *Line) claimToken(sliceID string, make bool) string {
	secret, err := l.FactorySecret(make)
	if err != nil || secret == "" {
		return ""
	}
	token, _ := rules.ClaimToken(secret, sliceID)
	return token
}

func (l *Line) holds(led *Ledger, repository *string, issue int, sliceID string) bool {
	e := led.Slices[sliceID]
	return e != nil && e.Source == "github" && e.Issue != nil && *e.Issue == issue && sameString(e.Repository, repository) && (e.DispatchedAt != nil || e.Claim != nil)
}

func (l *Line) staleBefore() string {
	return zstamp(l.Now().Add(-time.Duration(l.cfgStale) * 24 * time.Hour))
}

// branchActiveAt is the last commit time of the slice's branches on GitHub, as last fetched: feature/<issue> and
// feature/<issue>-<name>.
func (l *Line) branchActiveAt(issue int) string {
	lines, _ := gitx.At(l.Project).Lines(l.Ctx, "for-each-ref", "--format=%(committerdate:unix) %(refname)", "refs/remotes/origin/feature/")
	latest := int64(-1)
	for _, line := range lines {
		stamp, name, _ := strings.Cut(line, " ")
		short := strings.TrimPrefix(name, "refs/remotes/origin/feature/")
		var n int64
		if _, err := fmt.Sscan(stamp, &n); err != nil {
			continue
		}
		if short == fmt.Sprint(issue) || strings.HasPrefix(short, fmt.Sprintf("%d-", issue)) {
			latest = max(latest, n)
		}
	}
	if latest < 0 {
		return ""
	}
	return zstamp(time.Unix(latest, 0))
}

func (l *Line) heldElsewhere(led *Ledger, repository *string, issue int, marker *rules.SliceMarkerInfo, checked *Checked) *Holder {
	if marker.SliceID == "" || l.holds(led, repository, issue, marker.SliceID) {
		return nil
	}
	mine := l.claimToken(marker.SliceID, false)
	holder := claimHolding(checkedClaims(checked, marker.SliceID), marker.SliceID, marker.Revision, checked.Building)
	if holder != nil && holder.Token == mine {
		return nil
	}
	if holder != nil {
		return &Holder{Login: nilIfEmpty(holder.Login), Since: nilIfEmpty(holder.At), ActiveAt: nilIfEmpty(holder.ActiveAt), Revision: ptr(holder.Revision), Issue: ptr(issue)}
	}
	if checked.Building {
		return &Holder{Login: checked.BuildingBy, Since: checked.BuildingSince, ActiveAt: checked.BuildingSince, Issue: ptr(issue)}
	}
	return nil
}

// checkedClaims are the claims on a slice that its issue's check recorded.
func checkedClaims(checked *Checked, sliceID string) []rules.Claim {
	var listed []rules.Claim
	if checked == nil {
		return listed
	}
	for _, raw := range checked.Claims {
		var c issues.ClaimView
		if json.Unmarshal(raw, &c) == nil && c.SliceID == sliceID {
			listed = append(listed, claimOf(c))
		}
	}
	return listed
}

func claimOf(c issues.ClaimView) rules.Claim {
	return rules.Claim{SliceID: c.SliceID, Revision: c.Revision, Token: c.Token, Login: c.Login, At: c.At, ActiveAt: c.ActiveAt,
		Takeover: c.Takeover, CommentID: c.CommentID}
}

// claimHolding is the claim that holds a slice revision among those listed, for showing who has it: staleness is not
// judged here, and every author's role counts (it may hold, so it is shown).
func claimHolding(listed []rules.Claim, sliceID string, revision int, building bool) *rules.Claim {
	holder, _ := rules.ClaimHolder(listed, sliceID, revision, building, func(string) (bool, error) { return true, nil }, "", "", "")
	return holder
}

func takeItWords(sliceID string, issue *int) string {
	name := sliceID
	if issue != nil {
		name = fmt.Sprint(*issue)
	}
	return fmt.Sprintf("An engineer who names it builds it here as well: /mach %s, or product dispatch %s --by-person.", name, sliceID)
}

func heldWarning(sliceID string, h *Holder) string {
	who := "Another Factory"
	if h.Login != nil {
		who = "@" + *h.Login + "'s Factory"
	}
	return fmt.Sprintf("%s has been building %s since %s. You have taken it over: its issue says so, both copies can be pushed and opened as pull "+
		"requests, and they meet at the merge.", who, sliceID, rules.ClaimTime(deref(h.Since)))
}

// heldReason is (the reason the plan skips the slice, "" when its holder went quiet; a line for a person about the holder).
func (l *Line) heldReason(sliceID string, h *Holder) (string, string) {
	who := "another Factory"
	if h.Login != nil {
		who = "@" + *h.Login
	}
	last := max(deref(h.ActiveAt), l.branchActiveAt(deref(h.Issue)))
	if last != "" && last < l.staleBefore() {
		days := l.cfgStale
		if t, ok := store.Time(last); ok {
			days = int(l.Now().Sub(t).Hours() / 24)
		}
		return "", fmt.Sprintf("Claimed by %s, no activity for %d days: free to take.", who, days)
	}
	line := fmt.Sprintf("%s is being built by %s since %s.", sliceID, who, rules.ClaimTime(deref(h.Since)))
	return line, line
}
