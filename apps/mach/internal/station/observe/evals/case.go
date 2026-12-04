// Package evals is the Factory evals (M14 part B): past tickets kept as a suite of cases, replayed when the Factory's own
// rules, skills or models change, and two runs compared.
//
// Cases live in .factory/evals/cases/<case-id>/ (case.json, spec.md, spec.json, intent.md, holdout.md): shareable,
// redacted with the issue rules, never evidence media. Runs live in .factory/evals/runs/: <run-id>/run.json,
// compare-<a>-<b>.json and the plan waiting for a person's yes (pending.json); machine-local.
//
// A replay goes from planning through verification (never review, never merge) in a throwaway clone outside the
// project, filled by one git fetch from the project's folder, with no remote and git's transports switched off after
// that fetch, the configuration under test laid over the case's base commit and the eval's own safety settings. Each
// case is one execution through the supervisor's executor (Needs.Execute). Nothing here reads the machine's Factory
// authorization. Collecting, adding and running are a person's commands, refused inside a supervised execution.
//
// 0.38.1: skills/observe/scripts/evals.py, reached through run.py eval.
package evals

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

const (
	CaseSchema    = 1
	RunSchema     = 1
	CompareSchema = 1
	memberLimit   = 2 * 1024 * 1024
	specLimit     = 256 * 1024
	reasonLimit   = 2000
	titleLimit    = 200
	intentLimit   = 20000
	// NotEvaluated is the tuning packet's note when no comparison evaluated the change under review.
	NotEvaluated = "not evaluated"
	redactedBy   = "the ticket station's shared redaction (issue_rules.redact)"
	stampLayout  = "2006-01-02T15:04:05Z" // the evals' records keep 0.38.1's time form, with a Z
)

var (
	idRE        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$`)
	runIDRE     = regexp.MustCompile(`^eval-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{4}$`)
	compareRE   = regexp.MustCompile(`^compare-(eval-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{4})-(eval-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{4})$`)
	shaRE       = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
	sliceNameRE = regexp.MustCompile(`^SLICE-[0-9]{3,}[A-Za-z0-9_.-]*\.md$`)
	sliceIDRE   = regexp.MustCompile(`^SLICE-[0-9]{3,}$`)
	appTypeRE   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	// archiveMembers is what a case keeps from an archive: the ticket's own records, never media, never the bundle.
	archiveMembers = []string{"cell.json", "spec.md", "spec.json", "intent.md", "build.json", "build-report.json", "evidence/summary.json"}
	verdicts       = []string{"PASS", "FAIL_WITH_EVIDENCE", "INCOMPLETE_EVIDENCE"}
)

// Case is case.json.
type Case struct {
	Schema         int        `json:"schema"`
	CaseID         string     `json:"case_id"`
	Kind           string     `json:"kind"` // archive, escaped-defect or by-hand
	Source         Source     `json:"source"`
	Title          string     `json:"title"`
	Risk           *string    `json:"risk"`
	AppType        *string    `json:"app_type"`
	BaseCommit     *string    `json:"base_commit"`
	BaseCommitFrom *string    `json:"base_commit_from"`
	Spec           CaseSpec   `json:"spec"`
	Intent         *string    `json:"intent"`
	Holdout        *string    `json:"holdout"`
	Recorded       Recorded   `json:"recorded"`
	MustPass       bool       `json:"must_pass"`
	Reason         *string    `json:"reason"`
	Redaction      Redaction  `json:"redaction"`
	CollectedAt    string     `json:"collected_at"`
	Rest           store.Rest `json:"-"`
}

type Source struct {
	TicketID      *string    `json:"ticket_id"`
	Archive       *string    `json:"archive"`
	ArchiveSHA256 *string    `json:"archive_sha256"`
	SliceID       *string    `json:"slice_id"`
	Rest          store.Rest `json:"-"`
}

type CaseSpec struct {
	File   string     `json:"file"`
	Name   *string    `json:"name"`
	SHA256 string     `json:"sha256"`
	Data   *string    `json:"data"`
	Rest   store.Rest `json:"-"`
}

type Redaction struct {
	Rules            string `json:"rules"`
	ChangedSomething bool   `json:"changed_something"`
}

// Recorded is what happened the first time, from the run record and the archived ticket. A value not recorded is nil.
type Recorded struct {
	Outcome          *string              `json:"outcome"`
	Verdict          *string              `json:"verdict"`
	Rounds           *int                 `json:"rounds"`
	FirstPass        *bool                `json:"first_pass"`
	VerifyFailures   *int                 `json:"verify_failures"`
	ReviewRejections *int                 `json:"review_rejections"`
	Deviations       *[]RecordedDeviation `json:"deviations"`
	Tests            RecordedTests        `json:"tests"`
	Rest             store.Rest           `json:"-"`
}

type RecordedDeviation struct {
	Type string  `json:"type"`
	Task *string `json:"task"`
}

type RecordedTests struct {
	Files *[]string `json:"files"`
	Names *[]string `json:"names"`
}

func ptr[T any](v T) *T { return &v }

func sha(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// Evals is the eval suite of one project, as one command uses it.
type Evals struct {
	Project string
	Env     work.Env
	Needs   Needs
	TempDir string // where throwaway folders are made: the system's temporary folder
}

func (e *Evals) casesDir() string {
	return filepath.Join(store.In(e.Project).Factory(), "evals", "cases")
}
func (e *Evals) runsDir() string {
	return filepath.Join(store.In(e.Project).Factory(), "evals", "runs")
}
func (e *Evals) archiveDir() string       { return filepath.Join(store.In(e.Project).Factory(), "archive") }
func (e *Evals) stamp(t time.Time) string { return t.UTC().Format(stampLayout) }

func failed(format string, args ...any) error { return refusal.Newf("eval-refused", format, args...) }

// personOnly refuses eval work inside a supervised execution (or inside a replay itself).
func (e *Evals) personOnly(what string) error {
	if e.Env.Supervised() {
		return refusal.New("person-only", what+" is a person's command, in conversation; it is refused inside a supervised Factory "+
			"execution, and a replay cannot start another.")
	}
	return nil
}

// redact is text with the issue rules' redaction, bounded to limit characters when limit > 0, and whether it changed.
func redact(text string, limit int) (string, bool) {
	cleaned := rules.Redact(text)
	changed := cleaned != text
	if limit > 0 {
		var cut bool
		cleaned, cut = rules.BoundText(cleaned, limit, false)
		changed = changed || cut
	}
	return cleaned, changed
}

// redactJSON redacts every string inside a JSON value.
func redactJSON(v jsontext.Value) (jsontext.Value, bool) {
	var x any
	if json.Unmarshal(v, &x) != nil {
		return v, false
	}
	changed := false
	var walk func(any) any
	walk = func(x any) any {
		switch t := x.(type) {
		case string:
			s, c := redact(t, 0)
			changed = changed || c
			return s
		case []any:
			for i := range t {
				t[i] = walk(t[i])
			}
		case map[string]any:
			for k := range t {
				t[k] = walk(t[k])
			}
		}
		return x
	}
	x = walk(x)
	out, err := json.Marshal(x, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return v, false
	}
	return out, changed
}

// runRecord is one line of runs.jsonl, read leniently: only what the evals use.
type runRecord struct {
	TicketID string
	fields   map[string]jsontext.Value
}

func (r runRecord) str(k string) (string, bool) {
	var s string
	if r.fields[k].Kind() != '"' || json.Unmarshal(r.fields[k], &s) != nil {
		return "", false
	}
	return s, true
}

func (r runRecord) whole(k string) *int {
	var f float64
	if r.fields[k].Kind() != '0' || json.Unmarshal(r.fields[k], &f) != nil || f != float64(int(f)) {
		return nil
	}
	return ptr(int(f))
}

func (e *Evals) runsLog() []runRecord {
	data, err := os.ReadFile(filepath.Join(e.archiveDir(), "runs.jsonl"))
	if err != nil {
		return nil
	}
	var out []runRecord
	for _, line := range strings.Split(string(data), "\n") {
		var fields map[string]jsontext.Value
		if json.Unmarshal([]byte(line), &fields) != nil {
			continue
		}
		r := runRecord{fields: fields}
		if id, ok := r.str("ticket_id"); ok && idRE.MatchString(id) {
			r.TicketID = id
			out = append(out, r)
		}
	}
	return out
}

// CaseIDs is every readable case's folder name.
func (e *Evals) CaseIDs() []string {
	entries, _ := os.ReadDir(e.casesDir())
	var ids []string
	for _, d := range entries {
		if d.IsDir() && d.Type()&os.ModeSymlink == 0 && idRE.MatchString(d.Name()) {
			if _, err := os.Stat(filepath.Join(e.casesDir(), d.Name(), "case.json")); err == nil {
				ids = append(ids, d.Name())
			}
		}
	}
	sort.Strings(ids)
	return ids
}

// Case reads one case.
func (e *Evals) Case(id string) (*Case, error) {
	if !idRE.MatchString(id) {
		return nil, failed("'%s' is not a case ID.", id)
	}
	var c Case
	if err := store.Read(filepath.Join(e.casesDir(), id, "case.json"), &c); err != nil || c.Schema != CaseSchema {
		return nil, failed("There is no readable case '%s' (version %d) in .factory/evals/cases.", id, CaseSchema)
	}
	return &c, nil
}

func (e *Evals) caseOrNil(id string) *Case {
	c, _ := e.Case(id)
	return c
}

func (e *Evals) archivePath(r runRecord) string {
	dir, _ := filepath.Abs(e.archiveDir())
	var candidates []string
	if named, ok := r.str("archive"); ok && named != "" {
		if filepath.IsAbs(named) {
			candidates = append(candidates, named)
		} else {
			candidates = append(candidates, filepath.Join(e.Project, named))
		}
	}
	if _, ok := r.fields["archive"]; !ok { // an old record naming none; a null archive was not kept
		candidates = append(candidates, filepath.Join(dir, r.TicketID+".tar.gz"))
	}
	for _, p := range candidates {
		fi, err := os.Lstat(p)
		if err == nil && fi.Mode().IsRegular() && inside(p, dir) {
			return p
		}
	}
	return ""
}

// inside reports whether path is in folder (or is it), both made absolute with links resolved.
func inside(p, folder string) bool {
	a, err1 := filepath.EvalSymlinks(p)
	b, err2 := filepath.EvalSymlinks(folder)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(b, a)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// readArchive is the ticket's own records, read straight from the archive and never extracted.
func readArchive(p, ticket string) (map[string][]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, failed("The archive %s could not be read: %v", filepath.Base(p), err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, failed("The archive %s could not be read: %v", filepath.Base(p), err)
	}
	tr := tar.NewReader(zr)
	found := map[string][]byte{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, failed("The archive %s could not be read: %v", filepath.Base(p), err)
		}
		if h.Typeflag != tar.TypeReg || !strings.HasPrefix(h.Name, ticket+"/") || h.Size > memberLimit {
			continue
		}
		name := strings.TrimPrefix(h.Name, ticket+"/")
		for _, m := range archiveMembers {
			if m == name {
				data, err := io.ReadAll(io.LimitReader(tr, memberLimit+1))
				if err != nil {
					return nil, failed("The archive %s could not be read: %v", filepath.Base(p), err)
				}
				found[name] = data
			}
		}
	}
	return found, nil
}

func (e *Evals) commit(ctx context.Context, dir, ref string) string {
	out, err := gitx.At(dir).Out(ctx, "rev-parse", "--verify", "-q", "--end-of-options", ref+"^{commit}")
	if err != nil || !shaRE.MatchString(out) {
		return ""
	}
	return out
}

// baseCommit is where the work started. With a merge commit: where the branch left the default branch (the
// merge-base of the spec commit and the merge's first parent). Otherwise the spec commit's parent. Never guessed.
func (e *Evals) baseCommit(ctx context.Context, cell map[string]jsontext.Value, r runRecord) (base, how string) {
	var specCommit string
	_ = json.Unmarshal(cell["spec_commit"], &specCommit)
	if !shaRE.MatchString(specCommit) {
		return "", ""
	}
	var integration struct {
		MergeCommit *string `json:"merge_commit"`
	}
	_ = json.Unmarshal(r.fields["integration"], &integration)
	start := e.commit(ctx, e.Project, specCommit)
	if start == "" {
		return "", ""
	}
	if m := integration.MergeCommit; m != nil && shaRE.MatchString(*m) && e.commit(ctx, e.Project, *m) != "" && e.commit(ctx, e.Project, *m+"^2") != "" {
		if before := e.commit(ctx, e.Project, *m+"^1"); before != "" {
			fork, _ := gitx.At(e.Project).Out(ctx, "merge-base", start, before)
			if shaRE.MatchString(fork) && fork != start {
				return fork, "where the branch left the default branch (merge-base of the spec commit and the merge's first parent)"
			}
		}
	}
	if parent := e.commit(ctx, e.Project, start+"^1"); parent != "" {
		return parent, "the parent of the commit that added the spec"
	}
	return "", ""
}

func recorded(r runRecord, members map[string][]byte) Recorded {
	member := func(name string) map[string]jsontext.Value {
		var m map[string]jsontext.Value
		_ = json.Unmarshal(members[name], &m)
		return m
	}
	summary, build, report := member("evidence/summary.json"), member("build.json"), member("build-report.json")
	out := Recorded{Rounds: r.whole("rounds"), VerifyFailures: r.whole("verify_failures"), ReviewRejections: r.whole("review_rejections")}
	if s, ok := r.str("outcome"); ok {
		out.Outcome = &s
	}
	var status string
	if json.Unmarshal(summary["status"], &status) == nil && contains(verdicts, status) {
		out.Verdict = &status
	}
	var first bool
	if k := r.fields["first_pass"].Kind(); (k == 't' || k == 'f') && json.Unmarshal(r.fields["first_pass"], &first) == nil {
		out.FirstPass = &first
	}
	if r.fields["deviations"].Kind() == '[' {
		var items []jsontext.Value
		_ = json.Unmarshal(r.fields["deviations"], &items)
		devs := []RecordedDeviation{}
		for _, item := range items {
			var d map[string]jsontext.Value
			if item.Kind() != '{' || json.Unmarshal(item, &d) != nil {
				continue
			}
			var typ, task string
			_ = json.Unmarshal(d["type"], &typ)
			rd := RecordedDeviation{Type: cutRunes(typ, 60)}
			if json.Unmarshal(d["task"], &task) == nil && task != "" {
				rd.Task = ptr(cutRunes(task, 20))
			}
			devs = append(devs, rd)
		}
		out.Deviations = &devs
	}
	names := map[string]bool{}
	var tasks []struct {
		TestsFirstRun map[string]jsontext.Value `json:"tests_first_run"`
	}
	_ = json.Unmarshal(build["tasks"], &tasks)
	for _, t := range tasks {
		for _, key := range []string{"failed", "passed"} {
			var list []jsontext.Value
			_ = json.Unmarshal(t.TestsFirstRun[key], &list)
			for _, v := range list {
				var s string
				if json.Unmarshal(v, &s) == nil {
					names[cutRunes(s, 200)] = true
				}
			}
		}
	}
	if len(names) > 0 {
		out.Tests.Names = ptr(sortedKeys(names))
	}
	files := report["test_files"]
	if files.Kind() != '[' {
		files = build["test_files"]
	}
	if files.Kind() == '[' {
		var list []jsontext.Value
		_ = json.Unmarshal(files, &list)
		got := []string{}
		for _, v := range list {
			var s string
			if json.Unmarshal(v, &s) == nil {
				got = append(got, cutRunes(s, 300))
			}
		}
		sort.Strings(got)
		out.Tests.Files = &got
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func cutRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (e *Evals) newCaseID(wanted string) string {
	id := wanted
	for n := 2; ; n++ {
		if _, err := os.Lstat(filepath.Join(e.casesDir(), id)); err != nil {
			return id
		}
		id = fmt.Sprintf("%s-%d", wanted, n)
	}
}

func (e *Evals) writeCase(id string, c *Case, files map[string]string) error {
	dir := filepath.Join(e.casesDir(), id)
	for _, p := range []string{e.casesDir(), dir} {
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return failed("%s is a symbolic link; no case is written through one.", p)
		}
	}
	for name, text := range files {
		if err := store.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			return err
		}
	}
	return store.Write(filepath.Join(dir, "case.json"), c)
}

func (e *Evals) caseFromArchive(ctx context.Context, r runRecord) (*Case, map[string]string, error) {
	t := r.TicketID
	p := e.archivePath(r)
	if p == "" {
		if v, ok := r.fields["archive"]; ok && v.Kind() == 'n' {
			return nil, nil, failed("%s's archive was not kept after cleanup (cleanup.archive), so no case can be made from it. To keep the "+
				"next one's, set cleanup.archive to \"all\" or clean it up with --keep-archive.", t)
		}
		return nil, nil, failed("%s has no archive in .factory/archive, so no case can be made from it.", t)
	}
	members, err := readArchive(p, t)
	if err != nil {
		return nil, nil, err
	}
	var cell map[string]jsontext.Value
	if members["cell.json"] == nil || members["spec.md"] == nil {
		return nil, nil, failed("The archive of %s holds no cell.json or spec.md, so there is no spec to replay.", t)
	}
	if json.Unmarshal(members["cell.json"], &cell) != nil || cell == nil {
		return nil, nil, failed("The archive of %s holds a cell.json that cannot be read.", t)
	}
	if len(members["spec.md"]) > specLimit {
		return nil, nil, failed("The spec of %s is larger than %d KB; it is not kept as a case.", t, specLimit/1024)
	}
	spec, changed := redact(string(members["spec.md"]), 0)
	files := map[string]string{"spec.md": spec}
	var data *string
	if raw := members["spec.json"]; raw != nil && jsontext.Value(raw).IsValid() {
		v, c := redactJSON(raw)
		changed = changed || c
		files["spec.json"] = string(v) + "\n"
		data = ptr("spec.json")
	}
	var intent *string
	if raw := members["intent.md"]; raw != nil {
		text, c := redact(string(raw), intentLimit)
		changed = changed || c
		files["intent.md"] = text
		intent = ptr("intent.md")
	}
	str := func(k string) string {
		var s string
		_ = json.Unmarshal(cell[k], &s)
		return s
	}
	title, _ := r.str("title")
	if title == "" {
		title = str("title")
	}
	title, c := redact(title, titleLimit)
	changed = changed || c
	c2 := &Case{Schema: CaseSchema, Kind: "archive", Title: strings.Join(strings.Fields(title), " "),
		Source:    Source{TicketID: ptr(t), Archive: ptr(filepath.Base(p))},
		Spec:      CaseSpec{File: "spec.md", SHA256: sha([]byte(spec)), Data: data},
		Intent:    intent,
		Recorded:  recorded(r, members),
		Redaction: Redaction{redactedBy, changed}, CollectedAt: e.stamp(e.Env.Now())}
	if raw, err := os.ReadFile(p); err == nil {
		c2.Source.ArchiveSHA256 = ptr(sha(raw))
	}
	if id := str("slice_id"); sliceIDRE.MatchString(id) {
		c2.Source.SliceID = ptr(id)
	}
	if risk := str("risk"); risk == "Low" || risk == "Medium" || risk == "High" {
		c2.Risk = ptr(risk)
	}
	if a := str("app_type"); appTypeRE.MatchString(a) {
		c2.AppType = ptr(a)
	}
	if name := path.Base(str("spec_path")); str("spec_path") != "" && sliceNameRE.MatchString(name) {
		c2.Spec.Name = ptr(name)
	} else if c2.Source.SliceID != nil {
		c2.Spec.Name = ptr(*c2.Source.SliceID + "-replay.md")
	}
	if base, how := e.baseCommit(ctx, cell, r); base != "" {
		c2.BaseCommit, c2.BaseCommitFrom = &base, &how
	}
	return c2, files, nil
}

// Collected is what collect did.
type Collected struct {
	Collected    []CollectedCase `json:"collected"`
	AlreadyCases []Known         `json:"already_cases"`
	NotCollected []NotCollected  `json:"not_collected"`
	Cases        string          `json:"cases"`
	Note         string          `json:"note"`
}

type CollectedCase struct {
	CaseID     string  `json:"case_id"`
	BaseCommit *string `json:"base_commit"`
	Runnable   bool    `json:"runnable"`
}

type Known struct {
	TicketID string `json:"ticket_id"`
	CaseID   string `json:"case_id"`
}

type NotCollected struct {
	TicketID string `json:"ticket_id"`
	Why      string `json:"why"`
}

func (c *Collected) Words() string {
	return fmt.Sprintf("%d new case(s), %d already cases, %d not collected. %s", len(c.Collected), len(c.AlreadyCases), len(c.NotCollected), c.Note)
}

// known is each case's source ticket.
func (e *Evals) known() map[string]string {
	out := map[string]string{}
	for _, id := range e.CaseIDs() {
		if c := e.caseOrNil(id); c != nil && c.Source.TicketID != nil {
			out[*c.Source.TicketID] = id
		}
	}
	return out
}

// Collect makes a case of every merged ticket's archive that is not one yet (only of the tickets given, if any).
func (e *Evals) Collect(ctx context.Context, tickets []string) (*Collected, error) {
	if err := e.personOnly("Collecting eval cases"); err != nil {
		return nil, err
	}
	out := &Collected{Collected: []CollectedCase{}, AlreadyCases: []Known{}, NotCollected: []NotCollected{}, Cases: ".factory/evals/cases",
		Note: "Cases are redacted and carry no evidence media. They are shareable: commit them so the team keeps one suite."}
	wanted := map[string]bool{}
	for _, t := range tickets {
		wanted[t] = true
	}
	seen := map[string]bool{}
	known := e.known()
	for _, r := range e.runsLog() {
		t := r.TicketID
		if len(wanted) > 0 && !wanted[t] {
			continue
		}
		seen[t] = true
		if outcome, _ := r.str("outcome"); outcome != "merged" {
			if outcome == "" {
				outcome = "not recorded"
			}
			out.NotCollected = append(out.NotCollected, NotCollected{t, "its outcome was " + outcome + "; only merged tickets become cases"})
			continue
		}
		if id, ok := known[t]; ok {
			out.AlreadyCases = append(out.AlreadyCases, Known{t, id})
			continue
		}
		c, files, err := e.caseFromArchive(ctx, r)
		if err != nil {
			if rf, ok := refusal.As(err); ok {
				out.NotCollected = append(out.NotCollected, NotCollected{t, rf.Message})
				continue
			}
			return nil, err
		}
		c.CaseID = e.newCaseID(t)
		if err := e.writeCase(c.CaseID, c, files); err != nil {
			return nil, err
		}
		known[t] = c.CaseID
		out.Collected = append(out.Collected, CollectedCase{c.CaseID, c.BaseCommit, c.BaseCommit != nil})
	}
	var missing []string
	for t := range wanted {
		if !seen[t] {
			missing = append(missing, t)
		}
	}
	sort.Strings(missing)
	for _, t := range missing {
		out.NotCollected = append(out.NotCollected, NotCollected{t, "no run record for it in .factory/archive/runs.jsonl"})
	}
	return out, nil
}

// AddRequest is one of three ways to add: from a finished ticket (an escaped defect), a spec by hand, or a must-pass
// change on an existing case.
type AddRequest struct {
	FromTicket, Spec, Base, Intent, Title, Reason, CaseID string
	MustPass                                              *bool
}

// Added is what add did.
type Added struct {
	CaseID     string  `json:"case_id"`
	Kind       string  `json:"kind,omitzero"`
	MustPass   bool    `json:"must_pass"`
	BaseCommit *string `json:"base_commit,omitzero"`
	Note       string  `json:"note,omitzero"`
}

func (a *Added) Words() string { return "Case " + a.CaseID + ". " + a.Note }

// Add adds or marks a case.
func (e *Evals) Add(ctx context.Context, q AddRequest) (*Added, error) {
	if err := e.personOnly("Adding an eval case"); err != nil {
		return nil, err
	}
	chosen := 0
	for _, s := range []string{q.FromTicket, q.Spec, q.CaseID} {
		if s != "" {
			chosen++
		}
	}
	if chosen != 1 {
		return nil, failed("Give exactly one of --from-ticket TICKET, --spec FILE (with --base), or --case CASE.")
	}
	if q.CaseID != "" {
		if q.MustPass == nil {
			return nil, failed("With --case, say --must-pass or --no-must-pass.")
		}
		c, err := e.Case(q.CaseID)
		if err != nil {
			return nil, err
		}
		c.MustPass = *q.MustPass
		if err := store.Write(filepath.Join(e.casesDir(), q.CaseID, "case.json"), c); err != nil {
			return nil, err
		}
		return &Added{CaseID: q.CaseID, MustPass: c.MustPass}, nil
	}
	reason := strings.Join(strings.Fields(q.Reason), " ")
	if len([]rune(reason)) < 10 {
		return nil, failed("--reason needs the person's own words, at least 10 characters: why this case is kept.")
	}
	reason, _ = redact(reason, reasonLimit)
	if q.FromTicket != "" {
		return e.addEscaped(ctx, q, reason)
	}
	return e.addByHand(ctx, q, reason)
}

func (e *Evals) addEscaped(ctx context.Context, q AddRequest, reason string) (*Added, error) {
	t := q.FromTicket
	if !idRE.MatchString(t) {
		return nil, failed("'%s' is not a ticket ID.", t)
	}
	var record *runRecord
	for _, r := range e.runsLog() {
		if r.TicketID == t {
			r := r
			record = &r
		}
	}
	if record == nil {
		return nil, failed("%s has no run record in .factory/archive/runs.jsonl: only a finished ticket's archive can become a case.", t)
	}
	if outcome, _ := record.str("outcome"); outcome != "merged" {
		if outcome == "" {
			outcome = "not merged"
		}
		return nil, failed("%s was %s; an escaped defect is in merged work.", t, outcome)
	}
	var c *Case
	files := map[string]string{}
	if id, ok := e.known()[t]; ok {
		var err error
		if c, err = e.Case(id); err != nil {
			return nil, err
		}
	} else {
		var err error
		if c, files, err = e.caseFromArchive(ctx, *record); err != nil {
			return nil, err
		}
		c.CaseID = e.newCaseID(t)
	}
	c.Kind, c.Reason, c.Holdout = "escaped-defect", &reason, ptr("holdout.md")
	if q.MustPass != nil {
		c.MustPass = *q.MustPass
	}
	files["holdout.md"] = "# A defect that escaped this ticket\n\nA person reported, in their words:\n\n" + reason + "\n\n" +
		"Check, with data you choose yourself, that this defect does not occur in what was built. Report a failure if it does.\n"
	if err := e.writeCase(c.CaseID, c, files); err != nil {
		return nil, err
	}
	return &Added{CaseID: c.CaseID, Kind: c.Kind, MustPass: c.MustPass, BaseCommit: c.BaseCommit,
		Note: "The reason becomes a holdout check the verifier carries out on the replay; the builder never sees it."}, nil
}

var sliceStartRE = regexp.MustCompile(`^(SLICE-[0-9]{3,})`)

func (e *Evals) addByHand(ctx context.Context, q AddRequest, reason string) (*Added, error) {
	if q.Base == "" {
		return nil, failed("A case written by hand needs --base COMMIT: the commit the work starts from.")
	}
	base := e.commit(ctx, e.Project, q.Base)
	if base == "" {
		return nil, failed("--base '%s' is not a commit in this repository.", q.Base)
	}
	raw, err := os.ReadFile(q.Spec)
	if err != nil {
		return nil, failed("The spec file cannot be read: %v", err)
	}
	if len(raw) > specLimit {
		return nil, failed("The spec is larger than %d KB.", specLimit/1024)
	}
	name := filepath.Base(q.Spec)
	m := sliceStartRE.FindStringSubmatch(name)
	if m == nil || !sliceNameRE.MatchString(name) {
		return nil, failed("The spec file must be named like a slice spec: SLICE-NNN-name.md.")
	}
	text, changed := redact(string(raw), 0)
	files := map[string]string{"spec.md": text}
	var intent *string
	if q.Intent != "" {
		data, err := os.ReadFile(q.Intent)
		if err != nil {
			return nil, failed("The intent file cannot be read: %v", err)
		}
		t, c := redact(string(data), intentLimit)
		files["intent.md"], changed, intent = t, changed || c, ptr("intent.md")
	}
	title := q.Title
	if title == "" {
		title = m[1]
	}
	title, _ = redact(strings.Join(strings.Fields(title), " "), titleLimit)
	c := &Case{Schema: CaseSchema, CaseID: e.newCaseID("hand-" + strings.ToLower(m[1])), Kind: "by-hand",
		Source: Source{SliceID: ptr(m[1])}, Title: title, BaseCommit: &base, BaseCommitFrom: ptr("given by a person"),
		Spec: CaseSpec{File: "spec.md", Name: &name, SHA256: sha([]byte(text))}, Intent: intent,
		MustPass: q.MustPass != nil && *q.MustPass, Reason: &reason, Redaction: Redaction{redactedBy, changed}, CollectedAt: e.stamp(e.Env.Now())}
	if err := e.writeCase(c.CaseID, c, files); err != nil {
		return nil, err
	}
	return &Added{CaseID: c.CaseID, Kind: c.Kind, MustPass: c.MustPass, BaseCommit: c.BaseCommit,
		Note: "Nothing was recorded for a case written by hand, so it has no first outcome to compare with."}, nil
}
