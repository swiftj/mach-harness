package merge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mach/internal/changesize"
	"mach/internal/config"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/station/merge/record"
	"mach/internal/work"
)

// Result is what run, send-back and status answer. Status says what happened: MERGED, PR_OPEN, CHANGES_REQUESTED (a
// person's review on the pull request asks for changes, so nothing was merged; requested_by names who), ALREADY_ON_MAIN,
// RECHECK, RENUMBERED, TESTS_FAILED_OUTSIDE or SENT_BACK. (0.38.1 gave PR_OPEN, RECHECK, RENUMBERED and
// TESTS_FAILED_OUTSIDE exit code 3; here 3 is only a fault, and the status alone says the merge did not land.)
type Result struct {
	TicketID         string             `json:"ticket_id"`
	Status           string             `json:"status"`
	Branch           string             `json:"branch,omitzero"`
	Into             string             `json:"into,omitzero"`
	Method           string             `json:"method,omitzero"`
	ApprovedCommit   *string            `json:"approved_commit,omitzero"`
	LandedCommit     string             `json:"landed_commit,omitzero"`
	Revalidated      *Revalidated       `json:"revalidated"`
	Jira             *string            `json:"jira,omitzero"`
	ComparedWith     string             `json:"compared_with,omitzero"`
	TestedOn         string             `json:"tested_on,omitzero"`
	ChangeRecord     *RecordShown       `json:"change_record,omitzero"`
	Size             *changesize.Totals `json:"size,omitzero"` // what landed, by kind of file (0.52.0)
	MainMovedAgain   []string           `json:"main_moved_again,omitzero"`
	RequestedBy      []string           `json:"requested_by,omitzero"`
	SuspectedFlaky   *Flaky             `json:"suspected_flaky,omitzero"`
	OwedAfterRelease []Owed             `json:"owed_after_release,omitzero"`
	Caches           []string           `json:"caches,omitzero"`
	MergeCommit      *string            `json:"merge_commit,omitzero"`
	PullRequest      string             `json:"pull_request,omitzero"`
	CheckoutUpdated  *bool              `json:"main_checkout_updated,omitzero"`
	FindingsPosted   *Posted            `json:"findings_posted,omitzero"`
	UntestedBase     string             `json:"untested_base,omitzero"`
	Warning          string             `json:"warning,omitzero"`
	Note             string             `json:"note,omitzero"`
	LandedFirst      *LandedFirst       `json:"landed_first,omitzero"`
	Findings         string             `json:"findings,omitzero"`
	Reason           string             `json:"reason,omitzero"`
	Dependencies     *Dependencies      `json:"dependencies,omitzero"`
	Next             string             `json:"next,omitzero"`
}

// Words is the result for a person.
func (r *Result) Words() string {
	var lines []string
	switch r.Status {
	case "MERGED":
		lines = append(lines, fmt.Sprintf("%s is merged into %s.", r.TicketID, r.Into))
		if r.ChangeRecord != nil && r.ChangeRecord.Path != "" {
			lines = append(lines, "Change record: "+r.ChangeRecord.Path)
		}
	case "PR_OPEN":
		lines = append(lines, fmt.Sprintf("The pull request for %s is open: %s", r.TicketID, r.PullRequest))
	default:
		if r.Reason != "" {
			lines = append(lines, r.Reason)
		}
	}
	for _, s := range []string{r.Warning, r.Note} {
		if s != "" {
			lines = append(lines, s)
		}
	}
	if r.Dependencies != nil {
		lines = append(lines, r.Dependencies.Note)
	}
	for _, o := range r.OwedAfterRelease {
		lines = append(lines, "Owed after release: "+o.Check)
	}
	if r.Next != "" {
		lines = append(lines, r.Next)
	}
	return strings.Join(lines, "\n")
}

// RecordShown is the change record in the answer.
type RecordShown struct {
	Path    string  `json:"path,omitzero"`
	SHA256  string  `json:"sha256,omitzero"`
	Commit  *string `json:"commit,omitzero"`
	Written bool    `json:"written"`
	Reason  string  `json:"reason,omitzero"`
}

// Owed is a check verification deferred as owed after release, with who let it through and why.
type Owed struct {
	Check  string `json:"check"`
	Route  string `json:"route,omitzero"`
	By     string `json:"by,omitzero"`
	Reason string `json:"reason,omitzero"`
	At     string `json:"at,omitzero"`
}

func (j *job) owedAfterRelease() []Owed {
	deferred := j.summary.Get("deferred")
	var out []Owed
	for _, key := range deferred.Keys() {
		e := deferred.Get(key)
		if !e.Obj() {
			continue
		}
		get := func(k string) string {
			if v := e.Get(k); v.Truthy() {
				return v.Text()
			}
			return ""
		}
		out = append(out, Owed{Check: key, Route: get("route"), By: get("by"), Reason: get("reason"), At: get("at")})
	}
	return out
}

// writeRecord is the station's last act before landing: the change record written on the ticket's branch and
// committed alone. Once a commit of it is in the branch's history (a pull request still open from an earlier run),
// it is not written again. Refused, committing nothing, when the text would still carry something shaped like a secret.
func (j *job) writeRecord(reval *Revalidated) (*RecordShown, error) {
	if earlier, on := j.recordOnBranch(); on {
		return &RecordShown{Path: earlier.Path, SHA256: earlier.SHA256, Commit: earlier.Commit, Reason: "Already on the branch from an earlier run of this station."}, nil
	}
	var earlier record.Entry
	if j.cell.ChangeRecord != nil {
		earlier = *j.cell.ChangeRecord
	}
	for _, l := range j.cell.LandedBefore { // a record that landed is never written again: the fix gets its own
		if l.ChangeRecord != nil && l.ChangeRecord.Path == earlier.Path {
			earlier = record.Entry{}
		}
	}
	base := j.head()
	if known := j.cell.Revalidated; reval == nil && known != nil && known.Head == base {
		reval = known
	}
	refused := func(msg string) error { return refusal.New("record-refused", msg) }
	path, err := record.PathFor(j.records.Dir, j.t.ID, func(p string) bool { return has(j.c, j.work, "cat-file", "-e", base+":"+p) }, earlier.Path)
	if err != nil {
		return nil, refused(err.Error() + "; no change record was written.")
	}
	in := record.Input{Root: j.t.Dir, Ticket: j.t.ID, Cell: j.info, JiraURL: j.jiraURL,
		Commits: record.Commits{Approved: j.approved(), Base: base}, Size: j.totals()}
	if reval != nil {
		in.Commits.Revalidated, in.Commits.Onto = reval.Head, reval.Onto
	}
	if spec := work.Val(j.cell.SpecPath); spec != "" && j.n.SpecSHA256 != nil {
		if text, ok := run(j.c, j.work, "show", base+":"+spec); ok {
			in.SpecSHA256 = j.n.SpecSHA256(strings.TrimPrefix(text, "\ufeff"))
		}
	}
	text, err := record.Mask(record.Render(in), path, record.ScanLine)
	if err != nil {
		return nil, refused(strings.TrimPrefix(err.Error(), record.Refused.Error()+": ") + ".")
	}
	target := filepath.Join(j.work, filepath.FromSlash(path))
	for dir := target; dir != j.work && strings.HasPrefix(dir, j.work); dir = filepath.Dir(dir) {
		if info, err := os.Lstat(dir); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return nil, refused(path + " does not lie plainly inside the ticket's checkout (a symbolic link is in the way); no change record was written.")
		}
	}
	if err := writeText(target, text); err != nil {
		return nil, fmt.Errorf("writing the change record: %w", err)
	}
	entry := record.Entry{Version: record.Version, Path: path, SHA256: record.Digest(text), Parent: base, At: j.now()}
	if _, ok := run(j.c, j.work, "add", "--", path); !ok {
		return nil, refusal.Newf("record-failed", "git could not stage the change record %s; nothing was merged.", path)
	}
	if !has(j.c, j.work, "diff", "--cached", "--quiet", "--", path) {
		if said, ok := gitSaid(j.c, j.work, "commit failed", "commit", "-q", "-m", "Change record for "+j.t.ID, "--", path); !ok {
			return nil, refusal.New("record-failed", "git could not commit the change record: "+said)
		}
		head := j.head()
		entry.Commit = &head
	}
	if err := j.update(func(c *work.Cell) error { c.ChangeRecord = &entry; return nil }); err != nil {
		return nil, err
	}
	if entry.Commit != nil && !record.Holds(j.c, j.work, &entry, *entry.Commit, base) {
		return nil, refusal.Newf("record-failed", "The change record commit %s changed more than %s, so the approval no longer covers the branch. "+
			"Nothing was merged; the next run of this station voids the approval.", short(*entry.Commit, 12), path)
	}
	return &RecordShown{Path: path, SHA256: entry.SHA256, Commit: entry.Commit, Written: true}, nil
}

// land brings the branch up to date, writes the record and merges, locally or through a pull request.
func (j *job) land(p *Plan, byPerson bool) (*Result, error) {
	main := p.Into
	testedOn := ""
	if p.MainCommit != nil {
		testedOn = *p.MainCommit
	}
	if testedOn == "" {
		return nil, refusal.Newf("no-shared-main", "%s could not be read, so there is nothing to test this ticket against. Nothing was merged.", p.ComparedWith)
	}
	var reval *Revalidated
	var moves []string
	var pr prLanding
	var rec *RecordShown
	mainBefore := out(j.c, j.t.Project, "rev-parse", "HEAD")
	for {
		r, err := j.revalidate(main, testedOn)
		if err != nil {
			return nil, err
		}
		if r != nil {
			reval = r
		}
		j.measure(testedOn)
		if j.records.Enabled {
			if rec, err = j.writeRecord(reval); err != nil {
				return nil, err
			}
		}
		if j.method == "local" {
			break
		}
		if pr, err = j.landByPR(main, byPerson, testedOn); err != nil {
			return nil, refusal.New("pr-failed", err.Error()+".")
		}
		if pr.mainMoved == "" {
			break
		}
		moves = append(moves, fmt.Sprintf("origin/%s moved again (now %s); re-validating.", main, short(pr.mainMoved, 10)))
		code := "main-moved"
		j.log().Gate(station, "merge.main_moved", "refuse", &code, false, map[string]any{"times": len(moves)})
		if len(moves) > maxMainMoves {
			return nil, refusal.Newf("main-moving", "origin/%s moved %d times while this ticket was being merged, each time after it had been tested. "+
				"Nothing was merged; the pull request stays open (%s).", main, len(moves), pr.url).Then("Run the merge again later.")
		}
		if testedOn, err = j.fetchShared(main); err != nil {
			return nil, err
		}
		if err := j.syncIn(main); err != nil {
			return nil, err
		}
		landed, err := j.refuseDuplicates(main, byPerson) // what moved the shared main may be this slice, from another Factory
		if err != nil {
			return nil, err
		}
		if landed != nil {
			if res, err := j.landOnTop(main, testedOn, landed, byPerson); res != nil || err != nil {
				return res, err
			}
		}
	}
	head := j.head()
	res := &Result{TicketID: j.t.ID, Branch: j.branch, Into: main, Method: j.method, ApprovedCommit: p.ApprovedCommit, LandedCommit: head,
		Revalidated: reval, Jira: strp(j.jira), ComparedWith: p.ComparedWith, TestedOn: testedOn, MainMovedAgain: moves, OwedAfterRelease: j.owedAfterRelease(),
		Size: j.totals()}
	if rec != nil {
		res.ChangeRecord = rec
	} else {
		res.ChangeRecord = &RecordShown{Reason: "records.enabled is false in .factory/config.json."}
	}
	if reval != nil {
		res.SuspectedFlaky = reval.SuspectedFlaky
	}
	res.Caches = j.env.Notices()
	if j.method == "local" {
		title := j.info.Get("title").Text()
		if title == "" {
			title = j.info.Get("slice_id").Text()
		}
		if title == "" {
			title = "change"
		}
		message := fmt.Sprintf("Merge %s: %s", j.t.ID, title)
		if e := j.earlierLanding(); e != nil {
			message = fmt.Sprintf("Merge %s again: %s, a fix after %s's review", j.t.ID, title, inert(e.SentBackBy, 80))
		}
		if j.jira != "" {
			message = j.jira + " " + message
		}
		if err := j.syncOut(); err != nil {
			return nil, err
		}
		if said, ok := gitSaid(j.c, j.t.Project, "merge failed", "merge", "--no-ff", "-m", message, j.branch); !ok {
			run(j.c, j.t.Project, "merge", "--abort")
			return nil, refusal.New("merge-failed", "git could not merge the branch into the project's own folder: "+said)
		}
		res.Status, res.MergeCommit = "MERGED", strp(out(j.c, j.t.Project, "rev-parse", "HEAD"))
		if hasOrigin(j.c, j.t.Project) {
			res.Note = fmt.Sprintf("Merged on this machine only. Push %s to origin for others to get it; MACH does not push.", main)
		}
	} else {
		res.PullRequest, res.FindingsPosted, res.Note = pr.url, &pr.posted, joinNotes(pr.note, pr.reviewNote)
		res.Status = "PR_OPEN"
		if pr.merged {
			res.Status, res.MergeCommit, res.CheckoutUpdated = "MERGED", pr.mergeCommit, &pr.checkoutLevel
			res.UntestedBase, res.Warning = pr.untested, pr.warning
		}
	}
	number := prNumber(res.PullRequest)
	if len(pr.changesRequested) > 0 {
		res.Status, res.RequestedBy = "CHANGES_REQUESTED", pr.changesRequested
		res.Reason = fmt.Sprintf("%s asked for changes on the pull request, so nothing was merged. A person sends it back with the review, or "+
			"merges it anyway: /mach decide %s.", names(pr.changesRequested), j.t.ID)
		res.Next = fmt.Sprintf("A person decides: /mach decide %s.", j.t.ID)
		j.log().Exit(station, map[string]any{"outcome": "changes-requested", "stage": string(j.cell.Stage), "pull_request": number})
		return res, nil
	}
	if res.Status != "MERGED" {
		j.log().Exit(station, map[string]any{"outcome": "pr-open", "stage": string(j.cell.Stage), "pull_request": number})
		res.Next = "The pull request is open. Run this again once it can be merged, or merge it on the platform; then clean up."
		return res, nil
	}
	merged := Merged{Commit: res.MergeCommit, At: j.now(), Method: j.method, LandedCommit: head, ByPerson: byPerson, DespiteReview: pr.despite}
	if err := j.update(func(c *work.Cell) error {
		c.Stage = work.Merged
		c.Merged = &merged
		c.PullRequestReview = nil
		return nil
	}); err != nil {
		return nil, err
	}
	mergeCommit := ""
	if res.MergeCommit != nil {
		mergeCommit = *res.MergeCommit
	}
	j.log().Record("merge.completed", station, map[string]any{"method": j.method, "approved_commit": work.Short(j.approved()),
		"landed_commit": work.Short(head), "merge_commit": work.Short(mergeCommit), "revalidated": reval != nil, "pull_request": number})
	j.log().Exit(station, map[string]any{"outcome": "merged", "stage": "merged"})
	res.Next = fmt.Sprintf("Merged. Clean up with the cleanup skill for %s.", j.t.ID)
	res.Dependencies = j.setupAfterMerge(mainBefore) // after the merge is recorded: nothing here can undo or fail it
	return res, nil
}

func joinNotes(notes ...string) string {
	var kept []string
	for _, n := range notes {
		if n != "" {
			kept = append(kept, n)
		}
	}
	return strings.Join(kept, " ")
}

var prNumberRE = regexp.MustCompile(`/pull/(\d+)`)

func prNumber(url string) any {
	if m := prNumberRE.FindStringSubmatch(url); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return nil
}

// ---- dependencies after the merge ----

var (
	setupManifests = []string{"package.json", "pyproject.toml", "setup.py", "setup.cfg", "Pipfile", "go.mod", "Cargo.toml", "Gemfile", "pom.xml",
		"build.gradle", "build.gradle.kts", "composer.json", "mix.exs", "pubspec.yaml", "Package.swift", "pnpm-workspace.yaml"}
	setupLockfiles = []string{"package-lock.json", "yarn.lock", "pnpm-lock.yaml", "bun.lockb", "poetry.lock", "Pipfile.lock", "uv.lock", "go.sum",
		"Cargo.lock", "Gemfile.lock", "composer.lock", "mix.lock", "pubspec.lock"}
	requirementsRE = regexp.MustCompile(`^requirements(?:[-_.][\w.-]*)?\.(?:txt|in)$`)
	vendoredRE     = regexp.MustCompile(`(?:^|/)(?:node_modules|vendor|\.venv|venv)/`)
)

// Dependencies is what the merge did about dependency files it changed in the project's own folder.
type Dependencies struct {
	Files      []string `json:"files,omitzero"`
	Command    string   `json:"command,omitzero"`
	Ran        bool     `json:"ran"`
	Passed     *bool    `json:"passed,omitzero"`
	OutputTail string   `json:"output_tail,omitzero"`
	Note       string   `json:"note"`
}

func (j *job) dependencyFilesChanged(before, after string) []string {
	if before == "" || after == "" || before == after {
		return nil
	}
	var found []string
	for _, name := range strings.Split(out(j.c, j.t.Project, "diff", "--name-only", before, after), "\n") {
		base := filepath.Base(name)
		if name != "" && (contains(setupManifests, base) || contains(setupLockfiles, base) || requirementsRE.MatchString(base)) && !vendoredRE.MatchString(name) {
			found = append(found, name)
		}
	}
	sort.Strings(found)
	return found
}

func contains(items []string, s string) bool {
	for _, i := range items {
		if i == s {
			return true
		}
	}
	return false
}

// recordedSetup is the setup command and its time limit: the ticket's build recorded it, else the settings name it.
func (j *job) recordedSetup() (string, time.Duration) {
	command := strings.TrimSpace(loadV(j.t.Path("build.json")).Get("setup_cmd").S())
	if command == "" {
		command = strings.TrimSpace(j.cfg.Build.Commands["setup"])
	}
	if command == "" {
		command = strings.TrimSpace(j.cfg.Audit.Commands["setup"])
	}
	limit := j.cfg.Build.Timeouts.Set("setup")
	if limit == 0 {
		limit = j.cfg.Audit.Timeouts.Set("setup")
	}
	if limit == 0 {
		limit = float64(config.CommandLimit("setup"))
	}
	return command, time.Duration(int(limit)) * time.Second
}

// setupAfterMerge runs the recorded setup command in the project's own folder when the merge changed its dependency
// files. Nil when nothing needs saying. The merge stands whatever happens here.
func (j *job) setupAfterMerge(before string) *Dependencies {
	changed := j.dependencyFilesChanged(before, out(j.c, j.t.Project, "rev-parse", "HEAD"))
	if len(changed) == 0 {
		return nil
	}
	shown := strings.Join(first(changed, 5), ", ")
	command, limit := j.recordedSetup()
	if command == "" {
		return &Dependencies{Files: changed, Note: fmt.Sprintf("Dependencies changed (%s), and no setup command is recorded, so nothing was installed in "+
			"the project's checkout. Install them there before the next audit or build; build.commands.setup in .factory/config.json makes the merge do it.", shown)}
	}
	fail := func(ran bool, why, tail string) *Dependencies {
		f := false
		return &Dependencies{Files: changed, Command: command, Ran: ran, Passed: &f, OutputTail: tail, Note: fmt.Sprintf("Dependencies changed; the "+
			"setup command did not finish: %s. The merge stands; run %s in %s once what stopped it is put right.", why, command, j.t.Project)}
	}
	argv, err := proc.Split(command)
	if err != nil || len(argv) == 0 {
		return fail(false, "it cannot be read as a command", "")
	}
	environ, argv := j.env.For("", argv)
	res, err := proc.Run(j.c, proc.Cmd{Argv: argv, Dir: j.t.Project, Env: environ, Timeout: limit})
	var missing *proc.NotFound
	switch {
	case errors.As(err, &missing):
		return fail(false, fmt.Sprintf("'%s' is not installed or not on PATH", argv[0]), "")
	case err != nil:
		return fail(false, err.Error(), "")
	case res.TimedOut:
		return fail(true, fmt.Sprintf("it was still running after %d seconds", int(limit.Seconds())), "")
	case !res.OK():
		return fail(true, fmt.Sprintf("it ended with exit code %d", res.Code), tailOf(strings.TrimSpace(res.Output()), 1500))
	}
	t := true
	return &Dependencies{Files: changed, Command: command, Ran: true, Passed: &t,
		Note: fmt.Sprintf("Dependencies changed (%s), so the setup command ran in the project's checkout and finished.", shown)}
}
