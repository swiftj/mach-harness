package cleanup

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"mach/internal/issues/rules"
	"mach/internal/store"
	"mach/internal/work"
)

// RunLog is the run log's name in .factory/archive: one RunRecord per cleaned ticket, which the observe station learns
// from. Its field names are read by the observe station and the Factory Floor's analytics; do not rename them.
const RunLog = "runs.jsonl"

// RecordVersion is the run record's version: 2 added what landed and where, and the product slice.
const RecordVersion = 2

// RunRecord is one line of the run log. The fields 0.38.1 always writes are always written; every optional one is
// present only for a ticket that has it, so every other record keeps its shape.
type RunRecord struct {
	RecordVersion          int          `json:"record_version"`
	Integration            *Integration `json:"integration"`
	Product                *Product     `json:"product"`
	TicketID               string       `json:"ticket_id"`
	SliceID                *string      `json:"slice_id"`
	Title                  string       `json:"title"`
	Risk                   *string      `json:"risk"`
	AppType                *string      `json:"app_type"`
	Mode                   *string      `json:"mode"`
	Outcome                string       `json:"outcome"` // "merged" or "abandoned"
	AbandonReason          *string      `json:"abandon_reason"`
	Rounds                 int          `json:"rounds"`
	FirstPass              bool         `json:"first_pass"`
	VerifyFailures         int          `json:"verify_failures"`
	ReviewRejections       int          `json:"review_rejections"`
	Escalated              bool         `json:"escalated"`
	HumanApproval          bool         `json:"human_approval"`
	SentBackByPerson       int          `json:"sent_back_by_person"`
	Deviations             []Deviation  `json:"deviations"`
	Blockers               []Blocker    `json:"blockers"`
	Notes                  []Note       `json:"notes"`
	VerifyFindings         []string     `json:"verify_findings"`
	TestsSeenFailingFirst  int          `json:"tests_seen_failing_first"`
	TestsPassingOnFirstRun int          `json:"tests_passing_on_first_run"`
	CreatedAt              *string      `json:"created_at"`
	ClosedAt               string       `json:"closed_at"`
	Archive                *string      `json:"archive"`
	RaisedToPerson         []string     `json:"raised_to_person"`
	ArchiveKept            ArchiveKept  `json:"archive_kept"`
	SecurityExceptions     []Exception  `json:"security_exceptions,omitzero"`
	FindingRatings         []Rating     `json:"finding_ratings,omitzero"`
	NitsDropped            int          `json:"nits_dropped,omitzero"`
	SecurityScan           *ScanCounts  `json:"security_scan,omitzero"`
	ChangeRecord           *ChangeRef   `json:"change_record,omitzero"`
	Jira                   string       `json:"jira,omitzero"`
	SlowTests              *SlowTests   `json:"slow_tests,omitzero"`
	RecordsPublish         *Published   `json:"records_publish,omitzero"`
	Deleted                *Deleted     `json:"deleted,omitzero"`
	KeptInGit              *KeptInGit   `json:"kept_in_git,omitzero"`
	// FollowOn is how many earlier landings of this ticket a person sent back (cell.json's landed_before): this record is
	// of a landing after a review that arrived once the ticket had landed. Left out for a ticket's first landing.
	FollowOn int `json:"follow_on,omitzero"`
	// NotesPass is the review's notes pass for this landing (0.54.0), left out for a ticket that had none: whether it was
	// made (false when a person let the ticket go on without it), how many notes went to the builder, and how many it
	// fixed with a change and answered with a reason. It used no judging round, so rounds and first_pass do not count it.
	NotesPass *NotesPassRun `json:"notes_pass,omitzero"`
	Rest      store.Rest    `json:"-"`
}

// NotesPassRun is the run record's notes_pass.
type NotesPassRun struct {
	Made     bool `json:"made"`
	Passes   int  `json:"passes"`
	Notes    int  `json:"notes"`
	Fixed    int  `json:"fixed"`
	Answered int  `json:"answered"`
	Skipped  bool `json:"skipped,omitzero"`
}

// Integration is what landed, and where. Every commit named was checked against the default branch before the ticket
// was removed; a reader should still check it in Git.
type Integration struct {
	Branch         *string `json:"branch"`
	Into           *string `json:"into"`
	Method         string  `json:"method"` // "squash-or-rebase", the merge station's method, or "manual"
	ApprovedCommit *string `json:"approved_commit"`
	LandedCommit   *string `json:"landed_commit"`
	MergeCommit    *string `json:"merge_commit"`
	PullRequest    *string `json:"pull_request"`
	MergedAt       *string `json:"merged_at"`
}

// Product is the slice a ticket came from (M11): identifiers only, each as cell.json holds it.
type Product struct {
	SliceID      jsontext.Value `json:"slice_id"`
	Revision     jsontext.Value `json:"revision"`
	EpicID       jsontext.Value `json:"epic_id"`
	Digest       jsontext.Value `json:"digest"`
	Source       jsontext.Value `json:"source"`
	SourceCommit jsontext.Value `json:"source_commit"`
	Issue        *IssueRef      `json:"issue,omitzero"`
}

type IssueRef struct {
	Repository string `json:"repository"`
	Number     int64  `json:"number"`
}

type Deviation struct {
	Type   string  `json:"type"`
	Task   *string `json:"task"`
	Detail string  `json:"detail"`
}

type Blocker struct {
	Round    int     `json:"round"`
	Reviewer string  `json:"reviewer"`
	Rule     *string `json:"rule"`
	Title    string  `json:"title"`
	File     *string `json:"file"`
	Class    string  `json:"class,omitzero"`
	Impact   string  `json:"impact,omitzero"`
	Excepted bool    `json:"excepted,omitzero"`
}

type Note struct {
	Round    int     `json:"round"`
	Reviewer string  `json:"reviewer"`
	Title    string  `json:"title"`
	File     *string `json:"file"`
	Weight   string  `json:"weight,omitzero"`
	// Advisory: from the project's advisory seat (0.52.0), whose findings never change the outcome; its blocker is
	// recorded here as an important note.
	Advisory bool `json:"advisory,omitzero"`
}

// Exception is a person's exception to a security blocker: identifiers and codes; who decided and why stay in the
// archived decision.json.
type Exception struct {
	Round      int     `json:"round"`
	Seat       *string `json:"seat"`
	Index      *int    `json:"index"`
	Title      string  `json:"title"`
	Rule       *string `json:"rule"`
	File       *string `json:"file"`
	Class      *string `json:"class"`
	Impact     *string `json:"impact"`
	Head       *string `json:"head"`
	Expires    *string `json:"expires"`
	Renewal    bool    `json:"renewal"`
	RecordedAt *string `json:"recorded_at"`
}

// Rating is a person's rating of a finding (M15): never who rated.
type Rating struct {
	Round    int     `json:"round"`
	Finding  *string `json:"finding"`
	Rating   *string `json:"rating"`
	Seat     *string `json:"seat"`
	Severity *string `json:"severity"`
	Weight   *string `json:"weight"`
	Rule     *string `json:"rule"`
}

// ScanCounts are the security scan's counts, or {"enabled": false} when it was switched off.
type ScanCounts struct {
	SecretCandidates  *int `json:"secret_candidates,omitzero"`
	Real              *int `json:"real,omitzero"`
	DependenciesAdded *int `json:"dependencies_added,omitzero"`
	Concerns          *int `json:"concerns,omitzero"`
	Enabled           bool `json:"enabled"`
}

type ChangeRef struct {
	Path   string  `json:"path"`
	SHA256 string  `json:"sha256"`
	Commit *string `json:"commit"`
}

// SlowTests is the last whole run's slowest test files: paths and seconds only.
type SlowTests struct {
	Seconds float64    `json:"seconds"`
	Files   []SlowFile `json:"files"`
}

type SlowFile struct {
	File    string  `json:"file"`
	Seconds float64 `json:"seconds"`
}

// Published is what records.publish_command did with the archive.
type Published struct {
	Ran      bool    `json:"ran"`
	OK       bool    `json:"ok"`
	ExitCode *int    `json:"exit_code,omitzero"`
	Note     *string `json:"note"`
}

type Deleted struct {
	Cell             bool     `json:"cell"`
	Branch           bool     `json:"branch"`
	Refs             int      `json:"refs"`
	Archives         []string `json:"archives"`
	UnmergedCommits  int      `json:"unmerged_commits"`
	UncommittedFiles int      `json:"uncommitted_files"`
}

type ArchiveKept struct {
	Kept      bool   `json:"kept"`
	Setting   string `json:"setting"`
	ChosenBy  string `json:"chosen_by"`
	Published *bool  `json:"published"`
	Reason    string `json:"reason"`
}

type KeptInGit struct {
	Branch *NamedCommit `json:"branch"`
	Refs   []RefCommit  `json:"refs"`
}

type NamedCommit struct {
	Name   string `json:"name"`
	Commit string `json:"commit"`
}

type RefCommit struct {
	Ref    string `json:"ref"`
	Commit string `json:"commit"`
}

var risks, modes = []string{"High", "Medium", "Low"}, []string{"interactive", "headless"}

func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func oneOf(s string, allowed []string) *string {
	if slices.Contains(allowed, s) {
		return &s
	}
	return nil
}

var nullValue = jsontext.Value("null")

func orNull(v jsontext.Value) jsontext.Value {
	if len(v) == 0 {
		return nullValue
	}
	return v
}

type buildReport struct {
	ReviewLoop            *int             `json:"review_loop"`
	Deviations            []map[string]any `json:"deviations"`
	TestsPassingFirstRun  []any            `json:"tests_passing_on_first_run"`
	TestsSeenFailingFirst *int             `json:"tests_seen_failing_first"`
	Tests                 *struct {
		Slowest *slowest `json:"slowest"`
	} `json:"tests"`
}

type slowest struct {
	Seconds *float64         `json:"seconds"`
	Files   []map[string]any `json:"files"`
}

type decision struct {
	Outcome       string           `json:"outcome"`
	HumanApproval jsontext.Value   `json:"human_approval"`
	RejectedBy    string           `json:"rejected_by"`
	Head          string           `json:"head"`
	Exceptions    []map[string]any `json:"exceptions"`
	SecurityScan  *struct {
		Enabled *bool          `json:"enabled"`
		Counts  map[string]any `json:"counts"`
	} `json:"security_scan"`
}

type vote struct {
	Reviewer    string           `json:"reviewer"`
	Findings    []map[string]any `json:"findings"`
	NitsDropped *int             `json:"nits_dropped"`
}

func s(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

// readLoose reads a JSON record into v, leaving v as it was when the record is missing or not that shape: one damaged
// record never stops a cleanup.
func readLoose(path string, v any) bool {
	data, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(data, v) == nil
}

// runRecord is the run log's line for this ticket. p is nil for an abandoned ticket's integration (nothing landed).
func runRecord(c *cell, p *Plan, closedAt, archive string) *RunRecord {
	var build buildReport
	hasBuild := readLoose(filepath.Join(c.root, "build-report.json"), &build)
	rounds := 0
	if hasBuild {
		rounds = 1
		if build.ReviewLoop != nil {
			rounds = *build.ReviewLoop + 1
		}
	}
	r := &RunRecord{RecordVersion: RecordVersion, TicketID: c.id, SliceID: ptr(c.info.SliceID), Title: c.info.Title, Risk: oneOf(c.info.Risk, risks),
		AppType: ptr(c.info.AppType), Mode: oneOf(c.info.Mode, modes), Outcome: p.Outcome, AbandonReason: p.AbandonReason, Rounds: rounds,
		CreatedAt: ptr(c.info.CreatedAt), ClosedAt: closedAt, Archive: ptr(archive), Deviations: []Deviation{}, Blockers: []Blocker{}, Notes: []Note{},
		VerifyFindings: []string{}, RaisedToPerson: []string{}}
	r.FirstPass = p.Outcome == "merged" && rounds == 1

	type summary struct {
		Status   string `json:"status"`
		Failures []any  `json:"failures"`
	}
	evidence := filepath.Join(c.root, "evidence")
	var summaries []summary
	for _, prev := range numbered(evidence, "previous-") {
		var s summary
		readLoose(filepath.Join(prev.Path, "summary.json"), &s)
		summaries = append(summaries, s)
	}
	var last summary
	readLoose(filepath.Join(evidence, "summary.json"), &last)
	for _, s := range append(summaries, last) {
		if s.Status == "FAIL_WITH_EVIDENCE" {
			r.VerifyFailures++
			for _, f := range s.Failures {
				if text, ok := f.(string); ok {
					r.VerifyFindings = append(r.VerifyFindings, text)
				} else {
					b, _ := json.Marshal(f)
					r.VerifyFindings = append(r.VerifyFindings, string(b))
				}
			}
		}
	}

	var decisions []decision
	for _, round := range numbered(filepath.Join(c.root, "review"), "round-") {
		var d decision
		readLoose(filepath.Join(round.Path, "decision.json"), &d)
		decisions = append(decisions, d)
		label := filepath.Base(round.Path)[len("round-"):]
		excepted := map[string]bool{}
		for _, item := range d.Exceptions {
			excepted[jsonText(item["round"])+"/"+jsonText(item["seat"])+"/"+jsonText(item["index"])] = true
			e := Exception{Round: round.N, Seat: ptr(s(item, "seat")), Title: textOf(item["title"]), Rule: ptr(s(item, "rule")), File: ptr(s(item, "file")),
				Class: ptr(s(item, "class")), Impact: ptr(s(item, "impact")), Head: ptr(s(item, "head")), Expires: ptr(s(item, "expires")),
				Renewal: item["renews"] != nil, RecordedAt: ptr(s(item, "recorded_at"))}
			if n, ok := item["index"].(float64); ok && n == float64(int(n)) {
				i := int(n)
				e.Index = &i
			}
			r.SecurityExceptions = append(r.SecurityExceptions, e)
		}
		votes, _ := filepath.Glob(filepath.Join(round.Path, "votes", "*.json"))
		slices.Sort(votes)
		for _, path := range votes {
			var v vote
			readLoose(path, &v)
			stem := filepath.Base(path)
			stem = stem[:len(stem)-len(".json")]
			reviewer := or(v.Reviewer, stem)
			for i, f := range v.Findings {
				severity := s(f, "severity")
				if f["advisory"] == true && severity == "blocker" {
					severity = "note" // an advisory seat's blocker (0.52.0) counts as an important note, marked advisory
				}
				switch severity {
				case "blocker":
					b := Blocker{Round: round.N, Reviewer: reviewer, Rule: ptr(s(f, "rule")), Title: textOf(f["title"]), File: ptr(s(f, "file")),
						Class: s(f, "class"), Impact: s(f, "impact")}
					b.Excepted = excepted[label+"/"+stem+"/"+jsonText(i+1)]
					r.Blockers = append(r.Blockers, b)
				case "note":
					n := Note{Round: round.N, Reviewer: reviewer, Title: textOf(f["title"]), File: ptr(s(f, "file")), Advisory: f["advisory"] == true}
					if w := s(f, "weight"); w == "important" || w == "nit" {
						n.Weight = w
					}
					if s(f, "severity") == "blocker" {
						n.Weight = "important"
					}
					r.Notes = append(r.Notes, n)
				}
			}
			if v.NitsDropped != nil {
				r.NitsDropped += *v.NitsDropped
			}
		}
		var ratings struct {
			Ratings []map[string]any `json:"ratings"`
		}
		readLoose(filepath.Join(round.Path, "ratings.json"), &ratings)
		for _, item := range ratings.Ratings {
			r.FindingRatings = append(r.FindingRatings, Rating{Round: round.N, Finding: ptr(s(item, "finding")), Rating: ptr(s(item, "rating")),
				Seat: ptr(s(item, "seat")), Severity: ptr(s(item, "severity")), Weight: ptr(s(item, "weight")), Rule: ptr(s(item, "rule"))})
		}
	}
	for _, d := range decisions {
		if d.Outcome == "REJECTED" || d.Outcome == "ESCALATE" {
			r.ReviewRejections++
		}
		r.Escalated = r.Escalated || d.Outcome == "ESCALATE"
		r.HumanApproval = r.HumanApproval || present(d.HumanApproval)
		if d.RejectedBy == "a person" {
			r.SentBackByPerson++
		}
	}
	r.Escalated = r.Escalated || c.info.Stage == "blocked"
	for _, d := range build.Deviations {
		r.Deviations = append(r.Deviations, Deviation{Type: textOf(d["type"]), Task: ptr(s(d, "task")), Detail: textOf(d["detail"])})
	}
	if build.TestsSeenFailingFirst != nil {
		r.TestsSeenFailingFirst = *build.TestsSeenFailingFirst
	}
	r.TestsPassingOnFirstRun = len(build.TestsPassingFirstRun)

	approved := ""
	for i := len(decisions) - 1; i >= 0 && approved == ""; i-- {
		approved = decisions[i].Head
	}
	if approved == "" {
		var top decision
		readLoose(filepath.Join(c.root, "review", "decision.json"), &top)
		approved = top.Head
	}
	r.Integration = integration(c, p, approved)
	if pv := c.info.Product; pv != nil {
		r.Product = &Product{SliceID: orNull(pv.SliceID), Revision: orNull(pv.Revision), EpicID: orNull(pv.EpicID), Digest: orNull(pv.Digest),
			Source: orNull(pv.Source), SourceCommit: orNull(pv.SourceCommit)}
		var n int64
		if pv.Issue != nil && pv.Issue.Repository != "" && json.Unmarshal(pv.Issue.Number, &n) == nil {
			r.Product.Issue = &IssueRef{Repository: pv.Issue.Repository, Number: n}
		}
		if key := str(pv.Jira); key != "" && rules.IsJiraKey(key) {
			r.Jira = key
		}
	}
	r.SecurityScan = scanCounts(decisions)
	if p.Outcome == "merged" {
		r.ChangeRecord = changeRef(c.info.ChangeRecord)
	}
	r.SlowTests = slowTests(c, build)
	r.FollowOn = len(c.info.LandedBefore)
	r.NotesPass = notesPassRun(c)
	return r
}

// notesPassRun is the notes passes made for this landing, from cell.json; nil when there were none.
func notesPassRun(c *cell) *NotesPassRun {
	passes := append([]work.NotesPass{}, c.info.NotesPassesBefore...)
	if c.info.NotesPass != nil {
		passes = append(passes, *c.info.NotesPass)
	}
	var out *NotesPassRun
	for _, p := range passes {
		if p.Landing != len(c.info.LandedBefore) {
			continue
		}
		if out == nil {
			out = &NotesPassRun{}
		}
		if p.Status == work.NotesSkipped {
			out.Skipped = true
			continue
		}
		out.Made = true
		out.Passes++
		out.Notes += p.Notes
		out.Fixed += p.Changed
		out.Answered += p.Reasoned
	}
	return out
}

func textOf(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func jsonText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return jsonInt(int64(x))
		}
	case int:
		return jsonInt(int64(x))
	case nil:
		return "None"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func jsonInt(n int64) string { b, _ := json.Marshal(n); return string(b) }

func integration(c *cell, p *Plan, approved string) *Integration {
	if p.Outcome != "merged" {
		return nil
	}
	m := c.info.Merged
	if m == nil {
		m = &merged{}
	}
	tip := ""
	if c.info.Branch != "" {
		tip = p.branchTip
	}
	method := "manual"
	if p.MergedAs != nil {
		method = "squash-or-rebase"
	} else if m.Method != "" {
		method = m.Method
	}
	landed := ptr(m.LandedCommit)
	if p.MergedAs != nil {
		landed = p.MergedAs
	} else if landed == nil {
		landed = ptr(tip)
	}
	into := p.MergedInto
	if into == nil {
		into = p.DefaultBranch
	}
	return &Integration{Branch: ptr(c.info.Branch), Into: into, Method: method, ApprovedCommit: ptr(approved), LandedCommit: landed,
		MergeCommit: ptr(m.Commit), PullRequest: ptr(c.info.PullRequest), MergedAt: ptr(m.At)}
}

func scanCounts(decisions []decision) *ScanCounts {
	for i := len(decisions) - 1; i >= 0; i-- {
		scan := decisions[i].SecurityScan
		if scan == nil {
			continue
		}
		if scan.Enabled != nil && !*scan.Enabled {
			return &ScanCounts{Enabled: false}
		}
		get := func(key string) *int {
			n := 0
			if f, ok := scan.Counts[key].(float64); ok && f == float64(int(f)) {
				n = int(f)
			}
			return &n
		}
		sc := &ScanCounts{SecretCandidates: get("secret_candidates"), Real: get("real"), DependenciesAdded: get("dependencies_added"), Concerns: get("concerns"), Enabled: true}
		if *sc.SecretCandidates+*sc.Real+*sc.DependenciesAdded+*sc.Concerns == 0 && !truthy(scan.Counts["dependencies"]) {
			return nil
		}
		return sc
	}
	return nil
}

var sha256RE, commitRE = regexp.MustCompile(`^[0-9a-f]{64}$`), regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// changeRef is where the merge station's change record is, its SHA-256 and the commit that added it.
func changeRef(raw jsontext.Value) *ChangeRef {
	var e struct {
		Path   *string `json:"path"`
		SHA256 *string `json:"sha256"`
		Commit *string `json:"commit"`
	}
	if json.Unmarshal(raw, &e) != nil || e.Path == nil || e.SHA256 == nil || !sha256RE.MatchString(*e.SHA256) {
		return nil
	}
	ref := &ChangeRef{Path: *e.Path, SHA256: *e.SHA256}
	if e.Commit != nil && commitRE.MatchString(*e.Commit) {
		ref.Commit = e.Commit
	}
	return ref
}

// slowTests is the last whole run's slowest test files and its seconds: the finish's run (build-report.json's
// tests.slowest), else build.json's whole_suite.slowest. The observe station's slow-tests evidence reads it.
func slowTests(c *cell, build buildReport) *SlowTests {
	var state struct {
		WholeSuite *struct {
			Slowest *slowest `json:"slowest"`
		} `json:"whole_suite"`
	}
	readLoose(filepath.Join(c.root, "build.json"), &state)
	var candidates []*slowest
	if build.Tests != nil {
		candidates = append(candidates, build.Tests.Slowest)
	}
	if state.WholeSuite != nil {
		candidates = append(candidates, state.WholeSuite.Slowest)
	}
	for _, found := range candidates {
		if found == nil || found.Seconds == nil || found.Files == nil {
			continue
		}
		var files []SlowFile
		for _, item := range found.Files[:min(10, len(found.Files))] {
			name, ok := item["file"].(string)
			seconds, ok2 := item["seconds"].(float64)
			if ok && ok2 {
				files = append(files, SlowFile{File: string([]rune(name)[:min(200, len([]rune(name)))]), Seconds: seconds})
			}
		}
		if len(files) > 0 {
			return &SlowTests{Seconds: *found.Seconds, Files: files}
		}
	}
	return nil
}

// truthy is what Python counts as true in a JSON value: not null, false, 0, "" or empty.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}
