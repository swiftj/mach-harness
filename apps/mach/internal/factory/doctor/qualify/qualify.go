// Package qualify is release qualification: does the integrated capability work, at one exact commit?
//
// Each slice is verified and reviewed in its own ticket. Nothing in the line says whether the slices of an epic, or of a
// named list of slices, work together once they are on the integration branch. This package measures that and records a
// decision in .factory/release/<release-id>/readiness.json: the same inputs give the same bytes, with no clock time in
// it. When it ran, how long it took and the suite's output sit beside it in run.json and logs/.
//
// A slice's execution is read from the change record the merge station committed with the ticket, on the integration
// branch at the release commit, so a machine that built none of the slices reads what the machines that built them
// recorded. A record counts only when it is bound: the last commit to touch it adds only the record, on top of the commit
// review approved (or that commit brought up to date and tested again); that commit came in through a merge, never as a
// commit made on the integration branch itself; and the spec on its branch and the spec at the release commit both have
// the SHA-256 the record names. Evidence files are checked against the recorded SHA-256 where this machine holds the
// ticket's archive; elsewhere the recorded hash stands, and run.json says how many were checked where.
//
// It never lands, publishes or labels a commit, changes a checkout, writes to GitHub, starts a station, an agent or a
// workflow, or reads the machine-local Factory settings. Product acceptance is read from the epic issue's acceptance
// comments; it is never inferred from a merge or a passing suite.
//
// 0.38.1: skills/run/scripts/qualify.py, reached as `run.py release ...`.
package qualify

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/station/merge/record"
	"mach/internal/store"
)

var (
	releaseRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`)
	sliceRE   = regexp.MustCompile(`^SLICE-[0-9]{3,}$`)
	epicRE    = regexp.MustCompile(`^EPIC-[0-9]{3,}$`)
	roleRE    = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)
	acRE      = regexp.MustCompile(`^AC-[0-9]+$`)
	numberRE  = regexp.MustCompile(`(\d+)$`)
)

// SuiteLimit is the limit on each of the project's commands at the release commit.
const SuiteLimit = 600 * time.Second

var incompleteStatus = map[string]bool{"missing": true, "not_run": true, "not_configured": true}

// stamp is a time as 0.38.1's qualification wrote it in run.json and exceptions.jsonl.
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

func number(id string) int {
	m := numberRE.FindStringSubmatch(id)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func sortByNumber(ids []string) {
	sort.SliceStable(ids, func(i, j int) bool {
		if a, b := number(ids[i]), number(ids[j]); a != b {
			return a < b
		}
		return ids[i] < ids[j]
	})
}

func ptr[T any](v T) *T { return &v }

func strPtr(v record.V) *string {
	if s, ok := v.Str(); ok {
		return &s
	}
	return nil
}

func intPtr(v record.V) *int64 {
	if n, ok := v.Int(); ok {
		m := int64(n)
		return &m
	}
	return nil
}

func home(project string) string { return filepath.Join(store.In(project).Factory(), "release") }

func checkHome(project string) error {
	for _, path := range []string{store.In(project).Factory(), home(project)} {
		if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return refusal.Newf("release-symlink", "%s is a symbolic link. Release records must be a real folder inside the project.", path).
				Then("Replace the link with a real folder, then run release qualify again.")
		}
	}
	return nil
}

func refuse(code, format string, args ...any) *refusal.Refusal {
	return refusal.Newf(code, format, args...)
}

// Request is what one qualification evaluates.
type Request struct {
	Slices  []string // the slices to evaluate, or none with Epic
	Epic    string   // an epic's ID (EPIC-001) or its issue number
	Release string   // the release ID; "" for the epic or the slices, and the commit
	Commit  string   // a commit on the integration branch; "" for its local head
	Environ []string // the environment the project's commands run in; nil for this process's
	// Env is the command's environment by name (the ticket station's provider and login); nil for none.
	Env func(string) string
}

// Result is what a qualification answers.
type Result struct {
	ReleaseID          string        `json:"release_id"`
	Commit             string        `json:"commit"`
	Outcome            string        `json:"outcome"`
	OutcomeSummary     string        `json:"outcome_summary"`
	NotAssessed        []string      `json:"not_assessed"`
	Readiness          string        `json:"readiness"`
	UnresolvedBlockers []string      `json:"unresolved_blockers"`
	Incomplete         []string      `json:"incomplete"`
	Exceptions         []string      `json:"exceptions"`
	EvidenceFiles      EvidenceCount `json:"evidence_files"`
	ProductAcceptance  string        `json:"product_acceptance"`
	Released           bool          `json:"released"`
}

// Words is the outcome for a person.
func (r *Result) Words() string {
	lines := []string{fmt.Sprintf("Release %s at %s: %s.", r.ReleaseID, short(r.Commit), r.OutcomeSummary)}
	if len(r.UnresolvedBlockers) > 0 {
		lines = append(lines, "Blocking: "+strings.Join(r.UnresolvedBlockers, ", ")+".")
	}
	if len(r.Incomplete) > 0 {
		lines = append(lines, "Not shown to pass: "+strings.Join(r.Incomplete, ", ")+".")
	}
	lines = append(lines, "Product acceptance: "+strings.ReplaceAll(r.ProductAcceptance, "_", " ")+".",
		fmt.Sprintf("Each check's detail: mach release show %s. Nothing was released.", r.ReleaseID))
	return strings.Join(lines, "\n")
}

// run is one qualification in progress.
type run struct {
	ctx     context.Context
	project string
	cfg     *config.Config
	needs   Needs
	now     time.Time
	git     *reader
	environ []string
	env     func(string) string
	checks  map[string]*Check
}

func (q *run) check(id, kind, status, detail string) *Check {
	c := &Check{ID: id, Kind: kind, Status: status, Required: true, Detail: detail}
	q.checks[id] = c
	return c
}

// releaseSetting is release.<name> in the settings ("integration_command", "performance_command"), when it is a
// command line that is not blank.
func releaseSetting(cfg *config.Config, name string) string {
	s := ""
	switch name {
	case "integration_command":
		s = cfg.Release.IntegrationCommand
	case "performance_command":
		s = cfg.Release.PerformanceCommand
	}
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return s
}

// resolve is the integration branch and the commit to evaluate.
func (q *run) resolve(commit string) (Integration, string, error) {
	if q.needs.Integration == nil {
		return Integration{}, "", notJoined("intake's reading of the integration branch")
	}
	source, err := q.needs.Integration(q.ctx, q.project, q.cfg)
	if err != nil {
		return source, "", err
	}
	if len(source.Problems) > 0 {
		return source, "", refusal.New("no-integration-branch", strings.Join(source.Problems, " ")).
			Then("Fix the integration branch as it says, then run release qualify again.")
	}
	if commit == "" {
		return source, source.Commit, nil
	}
	resolved := q.git.out("rev-parse", "--verify", "-q", commit+"^{commit}")
	if !commitRE.MatchString(resolved) {
		return source, "", refuse("not-a-commit", "'%s' is not a commit in this repository.", commit).
			Then("Give a commit of the integration branch with --commit, or leave it out for the branch's head.")
	}
	if !q.git.contains(resolved, source.Commit) {
		return source, "", refuse("not-on-integration-branch", "%s is not on the integration branch '%s'. Only integrated work can be qualified.",
			short(resolved), source.Branch).Then("Give a commit on " + source.Branch + ", or merge the work first.")
	}
	return source, resolved, nil
}

func (q *run) ledger() (map[string]Slice, error) {
	if q.needs.Ledger == nil {
		return nil, notJoined("intake's ledger")
	}
	entries, err := q.needs.Ledger(q.project)
	if entries == nil {
		entries = map[string]Slice{}
	}
	return entries, err
}

// Qualify evaluates the integration branch at one commit and writes .factory/release/<release-id>/readiness.json and
// run.json. It refuses what a person can fix: a scope it cannot read, a commit off the branch, a release ID that already
// names another commit.
func Qualify(ctx context.Context, project string, cfg *config.Config, n Needs, req Request, now time.Time) (*Result, error) {
	if err := checkHome(project); err != nil {
		return nil, err
	}
	q := &run{ctx: ctx, project: project, cfg: cfg, needs: n, now: now, git: &reader{ctx: ctx, root: project, repo: gitx.At(project)},
		checks: map[string]*Check{}, environ: req.Environ, env: req.Env}
	if q.env == nil {
		q.env = func(string) string { return "" }
	}
	source, commit, err := q.resolve(req.Commit)
	if err != nil {
		return nil, err
	}
	entries, err := q.ledger()
	if err != nil {
		return nil, err
	}
	specs := q.git.specsAt(commit)
	sc, err := q.scope(req.Epic, req.Slices, specs, entries)
	if err != nil {
		return nil, err
	}
	releaseID := req.Release
	if releaseID == "" {
		label := ""
		if sc.epic != nil {
			label = sc.epic.EpicID
		} else {
			first := sc.slices
			if len(first) > 3 {
				first = first[:3]
			}
			label = strings.Join(first, "-")
			if len(sc.slices) > 3 {
				label += "-and-more"
			}
		}
		releaseID = label + "-" + commit[:12]
	}
	if !releaseRE.MatchString(releaseID) {
		return nil, refuse("not-a-release-id", "'%s' is not a usable release ID (letters, digits, '.', '_' and '-').", releaseID).
			Then("Name the release with --release, such as r1 or 2026-12-q4.")
	}
	folder := filepath.Join(home(project), releaseID)
	var earlier Readiness
	if found, err := store.ReadOr(filepath.Join(folder, "readiness.json"), &earlier); err == nil && found && earlier.Release.Commit != "" && earlier.Release.Commit != commit {
		return nil, refuse("release-commit-taken", "Release %s was qualified at %s. A release ID names one commit; choose another ID for %s.",
			releaseID, short(earlier.Release.Commit), short(commit)).Then("Run release qualify again with another --release.")
	}

	body, counts, seconds, err := q.evaluate(source, commit, releaseID, folder, sc, specs, entries)
	if err != nil {
		return nil, err
	}
	data, err := store.Marshal(body)
	if err != nil {
		return nil, err
	}
	if err := store.WriteFile(filepath.Join(folder, "readiness.json"), data, 0o644); err != nil {
		return nil, fmt.Errorf("writing the readiness snapshot of %s: %w", releaseID, err)
	}
	logs, _ := filepath.Glob(filepath.Join(folder, "logs", "*.log"))
	names := []string{}
	for _, l := range logs {
		names = append(names, "logs/"+filepath.Base(l))
	}
	sort.Strings(names)
	ran := Run{ReleaseID: releaseID, Commit: commit, EvaluatedAt: stamp(now), ReadinessSHA256: digest(data), Seconds: seconds,
		EvidenceFiles: counts, Logs: names}
	if err := store.Write(filepath.Join(folder, "run.json"), ran); err != nil {
		return nil, fmt.Errorf("writing run.json of %s: %w", releaseID, err)
	}
	excepted := []string{}
	for _, c := range body.Checks {
		if c.Exception != nil {
			excepted = append(excepted, c.ID)
		}
	}
	return &Result{ReleaseID: releaseID, Commit: commit, Outcome: body.Outcome, OutcomeSummary: body.OutcomeSummary, NotAssessed: body.NotAssessed,
		Readiness: filepath.Join(folder, "readiness.json"), UnresolvedBlockers: body.UnresolvedBlockers, Incomplete: body.Incomplete,
		Exceptions: excepted, EvidenceFiles: counts, ProductAcceptance: body.ProductAcceptance.Decision}, nil
}
