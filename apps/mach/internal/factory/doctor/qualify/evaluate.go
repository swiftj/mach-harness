package qualify

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mach/internal/slice"
	"mach/internal/station/merge/record"
	"mach/internal/store"
)

// user is one slice of the release that names a contract, for judging the contract across the release.
type user struct {
	sliceID, ticketID string
	approved, landed  string
	row               *SliceRow
	then              []byte
	touched           bool
}

// evaluate is the whole evaluation: the decision, where the evidence was checked, and how long each command took.
func (q *run) evaluate(source Integration, commit, releaseID, folder string, sc *scope, specs map[string]*spec,
	entries map[string]Slice) (*Readiness, EvidenceCount, map[string]*float64, error) {
	if len(sc.slices) == 0 && len(sc.listedIssues) == 0 {
		q.check("scope", "product", "missing", "The epic holds no slice this Factory knows of, and none is merged.")
	}
	for _, issue := range sc.listedIssues {
		q.check(fmt.Sprintf("issue.%d", issue), "slice", "missing",
			fmt.Sprintf("The epic lists issue #%d, which this Factory never took in, and no spec at this commit names it.", issue))
	}
	if sc.epic != nil && sc.epic.Issue != nil && (sc.github == nil || sc.github.Epic == nil) {
		c := q.check("scope.github", "product", "missing", fmt.Sprintf("The epic's issue #%d could not be read, so slices it lists but this Factory never "+
			"took in may be missing from this release.", *sc.epic.Issue))
		c.Reason = "its issue could not be read"
	}

	settings := record.SettingsOf(q.cfg)
	committed := q.git.committedRecords(commit, settings.Dir)
	integrated := map[string]bool{}
	var rows []*SliceRow
	scenarios := []ScenarioRow{}
	approvals := []Approval{}
	openBlockers := []OpenBlocker{}
	shared := map[string][]*user{}
	inScope := map[string]bool{}
	var counts EvidenceCount

	for _, sliceID := range sc.slices {
		entry, known := entries[sliceID]
		sp := specs[sliceID]
		var written []*changeRecord
		for _, r := range committed {
			if r.facts.Get("slice_id").S() == sliceID {
				written = append(written, r)
			}
		}
		// A ticket a person sent back after it landed has a record for each landing; the later one says which it follows.
		// The slice is judged by the latest: the record no other one follows. The earlier ones are the same slice's, in scope.
		followed := map[string]bool{}
		for _, r := range written {
			if earlier := r.facts.Get("follows").S(); earlier != "" {
				followed[earlier] = true
			}
		}
		var rec *changeRecord
		for i := len(written) - 1; i >= 0 && sp != nil; i-- {
			if written[i].specFacts().Get("sha256").S() != sp.sha {
				continue
			}
			if rec == nil || followed[rec.path] && !followed[written[i].path] {
				rec = written[i]
			}
		}
		b := &bound{}
		if rec != nil {
			b = q.git.bind(rec, commit)
			inScope[rec.path] = true
			for _, r := range written {
				if followed[r.path] {
					inScope[r.path] = true
				}
			}
		}
		facts := record.V{}
		if rec != nil && b.problem == "" {
			facts = rec.facts
		}
		hasFacts := rec != nil && b.problem == ""
		var ticketID *string
		if rec != nil {
			ticketID = strPtr(rec.facts.Get("ticket_id"))
		}

		// What this Factory's own ledger knows of the slice: a newer approved revision, who approved it, work still here.
		var lives []Life
		if known {
			lives = append(lives, entry.life())
			for i := len(entry.History) - 1; i >= 0; i-- {
				lives = append(lives, entry.History[i])
			}
		}
		lifeAt := -1
		for i, l := range lives {
			if sp != nil && l.SpecSHA256 == sp.sha {
				lifeAt = i
				break
			}
		}
		// 0.34.0: a spec a person's decision amended in the line no longer has the text product approved; the change
		// record still names the revision it started from, so that revision's approval is found by its number.
		amended := false
		if lifeAt < 0 && hasFacts {
			if rev, ok := facts.Get("revision").Int(); ok {
				for i, l := range lives {
					if l.Revision != nil && *l.Revision == int64(rev) {
						lifeAt, amended = i, true
						break
					}
				}
			}
		}
		deps := []string{}
		if hasFacts {
			deps = append(deps, facts.Get("depends_on").Strings()...)
		} else {
			for _, d := range entry.Depends {
				if d.SliceID != "" {
					deps = append(deps, d.SliceID)
				} else if d.Issue != nil {
					deps = append(deps, fmt.Sprintf("#%d", *d.Issue))
				} else {
					deps = append(deps, "#None")
				}
			}
		}
		row := &SliceRow{SliceID: sliceID, TicketID: ticketID, Dependencies: deps, Contracts: []ContractRow{}}
		if sp != nil {
			row.Issue, row.SpecPath, row.SpecSHA256 = sp.issue, ptr(sp.path), ptr(sp.sha)
			if sp.epicID != "" {
				row.EpicID = ptr(sp.epicID)
			}
		}
		if row.Issue == nil && rec != nil {
			row.Issue = intPtr(rec.facts.Get("issue"))
		}
		if row.EpicID == nil && rec != nil {
			row.EpicID = strPtr(rec.facts.Get("epic_id"))
		}
		if row.EpicID == nil && entry.Epic != nil {
			row.EpicID = entry.Epic.EpicID
		}
		if rec != nil {
			row.Revision = intPtr(rec.facts.Get("revision"))
			var added *string
			if b.added != "" {
				added = ptr(b.added)
			}
			row.ChangeRecord = &RecordRef{Path: rec.path, SHA256: rec.sha, Commit: added}
		}

		if sp == nil {
			status := "missing"
			if known && entry.DispatchedAt != nil {
				status = "fail"
			}
			q.check("slice."+sliceID+".spec", "slice", status, "Its spec is not on the integration branch at this commit.")
		} else {
			findings, _ := slice.Analyze(sp.text, filepath.Base(sp.path), slice.Options{Others: map[string]string{}, Ready: true})
			var problems []string
			for _, f := range findings {
				if f.Severity == "error" {
					problems = append(problems, fmt.Sprintf("%s [%s]", f.Message, f.Rule))
				}
			}
			if len(problems) > 0 {
				if len(problems) > 5 {
					problems = problems[:5]
				}
				q.check("slice."+sliceID+".spec", "slice", "fail", strings.Join(problems, "; "))
			} else {
				q.check("slice."+sliceID+".spec", "slice", "pass", "Its spec at this commit passes the intent station's gates.")
			}
		}
		switch {
		case rec != nil:
			q.check("slice."+sliceID+".ticket", "slice", "pass", fmt.Sprintf("Ticket %s built revision %s; its change record is %s.",
				textOf(rec.facts.Get("ticket_id")), textOf(rec.facts.Get("revision")), rec.path))
		case len(written) > 0 && sp != nil:
			last := written[len(written)-1]
			q.check("slice."+sliceID+".ticket", "slice", "fail", fmt.Sprintf("The spec at this commit is not the one a change record on the branch was "+
				"written for (%s, revision %s).", last.path, textOf(last.facts.Get("revision"))))
		default:
			q.check("slice."+sliceID+".ticket", "slice", "missing",
				"No change record for this slice is on the integration branch at this commit, so no execution of it is known.")
		}
		// A newer approved revision supersedes this one unless it is the entry itself and integrated at this commit.
		var newer *Life
		newerIsEntry := false
		if known && entry.ProductPending != nil {
			newer = entry.ProductPending
		} else if lifeAt > 0 && !sameRevision(entry.Revision, lives[lifeAt].Revision) {
			l := entry.life()
			newer, newerIsEntry = &l, true
		}
		if newer != nil && !(newerIsEntry && entry.Integrated != nil && q.git.contains(entry.Integrated.Commit, commit)) {
			q.check("slice."+sliceID+".current", "slice", "fail", fmt.Sprintf("A newer revision (%s) was approved and is not part of this release.",
				intText(newer.Revision)))
		} else {
			q.check("slice."+sliceID+".current", "slice", "pass", "No newer approved revision supersedes this one.")
		}

		integrated[sliceID] = hasFacts
		landed := ""
		if hasFacts {
			landed = b.landedIn
			row.Integration = IntegrationRow{Status: "integrated", Commit: ptr(landed),
				EstablishedBy: ptr(fmt.Sprintf("git merge-base --is-ancestor %s %s", b.added, commit)), RecordedIn: ptr(rec.path)}
			q.check("slice."+sliceID+".integrated", "slice", "pass", fmt.Sprintf("Its change record was added by %s and merged in %s, "+
				"and is unchanged at the release commit.", short(b.added), short(landed)))
		} else {
			row.Integration = IntegrationRow{Status: "not integrated"}
			switch {
			case rec != nil:
				q.check("slice."+sliceID+".integrated", "slice", "fail", fmt.Sprintf("Its change record %s does not count: %s.", rec.path, b.problem))
			case known && entry.DispatchedAt != nil && entry.TicketID != nil:
				// Work still in the line on this machine is a fact to say, never "unticketed".
				state := "not known"
				if q.needs.WorkStatus != nil {
					state = q.needs.WorkStatus(q.ctx, q.project, *entry.TicketID, commit, entry.EarlierRuns)
				}
				q.check("slice."+sliceID+".integrated", "slice", "fail",
					fmt.Sprintf("Its work is not on the integration branch with a change record at this commit (here it is %s).", state))
			default:
				q.check("slice."+sliceID+".integrated", "slice", "missing", "No change record binds its work to the integration branch at this commit.")
			}
		}

		verification := facts.Get("verification")
		decision := facts.Get("review")
		approved := facts.Get("commits").Get("approved").S()
		var where *string
		if hasFacts {
			where = ptr(rec.path)
		}
		row.Verification = Verification{Verdict: strPtr(verification.Get("status")), Head: strPtr(verification.Get("head")), Source: where}
		row.Review = ReviewRow{Decision: strPtr(decision.Get("outcome")), Risk: strPtr(decision.Get("risk")), Round: intPtr(decision.Get("round")),
			Source: where}
		if a, ok := facts.Get("commits").Get("approved").Str(); ok {
			row.Review.ApprovedCommit = &a
		}
		if v, ok := decision.Get("human_approval_required").Bool(); ok {
			row.Review.HumanApprovalRequired = &v
		}
		if !hasFacts {
			note := "No change record on the integration branch: its verdicts are not on record."
			if rec != nil {
				note = "Its change record does not count, so its verdicts are not shown."
			}
			q.check("slice."+sliceID+".verification", "slice", "missing", note)
			q.check("slice."+sliceID+".review", "slice", "missing", note)
		} else {
			q.judgeVerdicts(sliceID, ticketID, rec.path, verification, decision, approved, facts, &approvals, &openBlockers)
		}
		if lifeAt >= 0 && lives[lifeAt].ApprovedBy != nil && *lives[lifeAt].ApprovedBy != "" {
			l := lives[lifeAt]
			subject := fmt.Sprintf("%s revision %s", sliceID, intText(l.Revision))
			if amended {
				subject += ", amended since in the factory by a person's decision"
			}
			src := "the ready folder"
			if l.Issue != nil {
				src = fmt.Sprintf("the approval comment on issue #%d", *l.Issue)
			}
			approvals = append(approvals, Approval{Kind: "product.slice_approval", Subject: subject, By: l.ApprovedBy, At: l.ReadyAt, Source: &src})
		}

		// Required acceptance scenarios: every AC of the spec at this commit, with its recorded evidence.
		var ids []string
		if sp != nil {
			_, model := slice.Analyze(sp.text, filepath.Base(sp.path), slice.Options{Others: map[string]string{}})
			if model != nil {
				for _, s := range model.Scenarios {
					if s.ID != nil && acRE.MatchString(*s.ID) {
						ids = append(ids, *s.ID)
					}
				}
			}
		}
		if len(ids) == 0 {
			q.check("scenario."+sliceID, "scenario", "missing", "No acceptance scenarios could be read from the spec at this commit.")
		}
		files, kept := map[string][]byte(nil), "elsewhere"
		if hasFacts {
			tid := ""
			if ticketID != nil {
				tid = *ticketID
			}
			files, kept = heldHere(q.project, tid, approved)
		}
		hashes := map[string]string{}
		for _, e := range verification.Get("evidence_files").Objects() {
			if f, ok := e.Get("file").Str(); ok {
				hashes[f] = e.Get("sha256").S()
			}
		}
		for _, id := range ids {
			recorded := verification.Get("checks").Get(id)
			evidence := []EvidenceFile{}
			var differs []string
			for _, name := range recorded.Get("evidence").Strings() {
				var h *string
				if v, ok := hashes[name]; ok && v != "" {
					h = ptr(v)
				}
				evidence = append(evidence, EvidenceFile{File: "evidence/" + name, SHA256: h})
				data, held := files["evidence/"+name]
				switch {
				case !held && kept == "not_kept":
					counts.BuiltHereNotKept++ // built here; cleanup kept no archive: the recorded hash stands
				case !held:
					counts.HeldElsewhere++
				default:
					counts.CheckedHere++
					if digest(data) != hashes[name] {
						differs = append(differs, name)
					}
				}
			}
			status, detail := "pass", "Proven by the verifier, with the evidence the change record names by SHA-256."
			allHashed := true
			for _, e := range evidence {
				allHashed = allHashed && e.SHA256 != nil
			}
			switch {
			case !recorded.Obj() || len(evidence) == 0:
				status, detail = "missing", "No recorded evidence for this scenario."
			case recorded.Get("result").S() != "pass":
				status, detail = "fail", fmt.Sprintf("Recorded as %s: %s", textOf(recorded.Get("result")), textOf(recorded.Get("note")))
			case !allHashed:
				status, detail = "missing", "The change record names an evidence file without its SHA-256."
			case len(differs) > 0:
				status, detail = "missing", fmt.Sprintf("An evidence file in this machine's archive differs from the SHA-256 the change record names (%s).",
					strings.Join(differs, ", "))
			}
			scenarios = append(scenarios, ScenarioRow{SliceID: sliceID, ScenarioID: id, Status: status, Evidence: evidence})
			q.check("scenario."+sliceID+"."+id, "scenario", status, detail)
		}

		// Contracts: gathered here, judged across the release below (a contract can be shared by slices).
		for _, name := range facts.Get("contracts").Strings() {
			tid := ""
			if ticketID != nil {
				tid = *ticketID
			}
			shared[name] = append(shared[name], &user{sliceID: sliceID, ticketID: tid, approved: approved, landed: landed, row: row})
		}
		rows = append(rows, row)
	}

	var outside []*changeRecord
	for _, r := range committed {
		if !inScope[r.path] {
			outside = append(outside, r)
		}
	}
	contractNames := make([]string, 0, len(shared))
	for name := range shared {
		contractNames = append(contractNames, name)
	}
	sort.Strings(contractNames)
	for _, name := range contractNames {
		q.judgeContract(name, shared[name], commit, outside)
	}

	for _, row := range rows {
		entry := entries[row.SliceID]
		var depends []Dep
		if row.Integration.Commit != nil {
			for _, name := range row.Dependencies {
				depends = append(depends, Dep{SliceID: name})
			}
		} else {
			depends = entry.Depends
		}
		for _, dep := range depends {
			label, found := resolveDep(dep, entries)
			if found == "" {
				found = dep.SliceID
			}
			var ok bool
			var detail string
			if is, in := integrated[found]; in {
				ok = is
				detail = label + " is not integrated at this commit."
				if ok {
					detail = label + " is integrated at this commit."
				}
			} else {
				ok = q.dependencyIntegrated(dep, found, committed, specs, commit)
				detail = label + " is outside this release; whether it is integrated was checked the same way."
			}
			id := found
			if id == "" {
				id = strings.TrimPrefix(label, "#")
			}
			status := "fail"
			if ok {
				status = "pass"
			}
			q.check("dependency."+row.SliceID+"."+id, "dependency", status, detail)
		}
	}

	// The project's commands at exactly this commit, on a clean tree from Git's objects.
	logs := filepath.Join(folder, "logs")
	commands, seconds, err := q.runCommands(commit, logs)
	if err != nil {
		return nil, counts, nil, err
	}
	suite := commands["test_suite"]
	suiteStatus := suite.Status
	if suiteStatus == "not_configured" {
		suiteStatus = "not_run"
	}
	suiteDetail := "The suite could not be run, so it is not a pass."
	switch suite.Status {
	case "pass":
		suiteDetail = "The whole suite passed at this commit."
	case "fail":
		suiteDetail = fmt.Sprintf("The suite failed (exit code %s).", exitText(suite.ExitCode))
	}
	q.check("suite", "test", suiteStatus, suiteDetail)
	integ := commands["integration_tests"]
	if integ.Status == "not_configured" {
		q.check("integration_tests", "test", integ.Status, "No integration test command is declared (release.integration_command).")
	} else {
		q.check("integration_tests", "test", integ.Status, fmt.Sprintf("Integration tests: %s.", integ.Status))
	}
	perf := commands["performance"]
	if perf.Status == "not_configured" {
		q.check("performance", "test", perf.Status, "No performance command is declared; not assessed.").Required = false
	} else {
		q.check("performance", "test", perf.Status, fmt.Sprintf("Performance: %s.", perf.Status))
	}

	reports, ignored := q.scans(commit)
	if len(reports) == 0 {
		q.check("security.scan", "security", "not_run", "No scanner report for this commit under .factory/release/scans/.").Reason =
			"no scanner report for this commit"
	}
	for _, r := range reports {
		id := "security.scan." + r.Tool
		if r.NotRun != nil {
			q.check(id, "security", "not_run", fmt.Sprintf("Not a scan result: %s.", *r.NotRun)).Reason = *r.NotRun
			continue
		}
		severe := 0
		for _, f := range r.Findings {
			if f.Severity == "critical" || f.Severity == "high" {
				severe++
			}
		}
		if severe > 0 {
			q.check(id, "security", "fail", fmt.Sprintf("%d critical or high finding(s).", severe))
		} else {
			q.check(id, "security", "pass", fmt.Sprintf("No critical or high findings (%d lower).", len(r.Findings)))
		}
	}

	// Exceptions: a person's, for a check at exactly this commit. Any other is listed and ignored.
	applied, notApplied := []Exception{}, []Exception{}
	for _, item := range readExceptions(q.project, releaseID) {
		target := q.checks[item.Check]
		why := ""
		switch {
		case item.Commit != commit:
			why = "recorded for another commit"
		case target == nil:
			why = "no such check in this evaluation"
		case target.Status == "pass":
			why = "the check passes"
		}
		if why != "" {
			item.NotAppliedBecause = why
			notApplied = append(notApplied, item)
			continue
		}
		target.Exception = &Excepted{By: ptr(item.By), Reason: ptr(item.Reason), RecordedAt: ptr(item.RecordedAt), Commit: ptr(item.Commit)}
		applied = append(applied, item)
	}

	ids := make([]string, 0, len(q.checks))
	for id := range q.checks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	blocking, incomplete, excepted, unassessed := []string{}, []string{}, []string{}, []string{}
	var gaps []string
	words := map[string]string{"not_configured": "not configured", "not_run": "not run", "missing": "missing"}
	checks := make([]*Check, 0, len(ids))
	for _, id := range ids {
		c := q.checks[id]
		checks = append(checks, c)
		if c.Status == "fail" && c.Exception == nil {
			blocking = append(blocking, id)
		}
		if c.Required && incompleteStatus[c.Status] && c.Exception == nil {
			incomplete = append(incomplete, id)
		}
		if c.Exception != nil {
			excepted = append(excepted, id)
		}
		if !c.Required && c.Status != "pass" {
			unassessed = append(unassessed, id)
		}
		if incompleteStatus[c.Status] {
			why := c.Reason
			if why == "" && c.Status != "not_configured" {
				why = strings.TrimRight(c.Detail, ".")
			}
			gap := id + " (" + words[c.Status]
			if why != "" {
				gap += ": " + why
			}
			gaps = append(gaps, gap+")")
		}
	}
	outcome := Qualified
	switch {
	case len(blocking) > 0:
		outcome = Blocked
	case len(incomplete) > 0:
		outcome = Incomplete
	case len(excepted) > 0:
		outcome = QualifiedWithExceptions
	}
	summary := outcome
	if len(gaps) > 0 {
		summary += "; not assessed: " + strings.Join(gaps, ", ")
	}
	securityBlockers := []OpenBlocker{}
	for _, b := range openBlockers {
		if b.Security {
			securityBlockers = append(securityBlockers, b)
		}
	}
	shown := map[string]Command{}
	for k, v := range commands {
		shown[k] = v
	}
	if rows == nil {
		rows = []*SliceRow{}
	}
	body := &Readiness{
		Schema: Schema, SchemaVersion: SchemaVersion,
		Release: ReleaseRef{ReleaseID: releaseID, Commit: commit, IntegrationBranch: source.Branch},
		Scope:   ScopeRecord{Epic: sc.epic, Slices: append([]string{}, sc.slices...), IssuesNotTakenIn: append([]int64{}, sc.listedIssues...)},
		Slices:  rows, AcceptanceScenarios: scenarios, Commands: shown,
		Security:           Security{OpenReviewBlockers: securityBlockers, ScannerReports: reports, ScannerReportsIgnored: ignored},
		UnresolvedBlockers: blocking, Incomplete: incomplete, NotAssessed: unassessed, OutcomeSummary: summary, Checks: checks,
		Exceptions: applied, ExceptionsNotApplied: notApplied, HumanApprovals: approvals,
		ProductAcceptance: q.acceptance(sc, releaseID, commit),
		Outcome:           outcome,
	}
	return body, counts, seconds, nil
}

func sameRevision(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func intText(n *int64) string {
	if n == nil {
		return "None"
	}
	return fmt.Sprint(*n)
}

func exitText(n *int) string {
	if n == nil {
		return "None"
	}
	return fmt.Sprint(*n)
}

// textOf is a recorded value as words, "None" when it is not there (as 0.38.1 wrote it).
func textOf(v record.V) string {
	if v.Null() {
		return "None"
	}
	return v.Text()
}

// judgeVerdicts is the verification and review checks of a slice whose change record counts, its open blockers and the
// person's approval it rests on.
func (q *run) judgeVerdicts(sliceID string, ticketID *string, where string, verification, decision record.V, approved string, facts record.V,
	approvals *[]Approval, open *[]OpenBlocker) {
	verdict := verification.Get("status").S()
	switch {
	case verdict == "":
		q.check("slice."+sliceID+".verification", "slice", "missing", "The change record holds no verification verdict.")
	case verdict != "PASS":
		q.check("slice."+sliceID+".verification", "slice", "fail", fmt.Sprintf("The last verification verdict is %s.", verdict))
	case verification.Get("head").S() != approved:
		q.check("slice."+sliceID+".verification", "slice", "fail", fmt.Sprintf("Verification passed %s, but review approved %s.",
			short(textOf(verification.Get("head"))), short(approved)))
	default:
		q.check("slice."+sliceID+".verification", "slice", "pass", fmt.Sprintf("PASS at %s.", short(verification.Get("head").S())))
	}
	outcome := decision.Get("outcome").S()
	switch {
	case outcome == "":
		q.check("slice."+sliceID+".review", "slice", "missing", "The change record holds no review decision.")
	case outcome != "APPROVED":
		q.check("slice."+sliceID+".review", "slice", "fail", fmt.Sprintf("The last review decision is %s.", outcome))
	case decision.Get("head").S() != approved:
		q.check("slice."+sliceID+".review", "slice", "fail", fmt.Sprintf("Review decided on %s, but the record was written for %s.",
			short(textOf(decision.Get("head"))), short(approved)))
	case decision.Get("human_approval_required").Truthy() && !decision.Get("human_approval").Truthy():
		q.check("slice."+sliceID+".review", "slice", "fail", "Review required a person's approval and none is recorded.")
	default:
		q.check("slice."+sliceID+".review", "slice", "pass", fmt.Sprintf("APPROVED in round %s (%s risk).", textOf(decision.Get("round")),
			textOf(decision.Get("risk"))))
	}
	subject := sliceID + " (" + derefOr(ticketID, "None") + ")"
	if human := decision.Get("human_approval"); human.Obj() {
		*approvals = append(*approvals, Approval{Kind: "review.human_approval", Subject: subject, By: strPtr(human.Get("by")),
			At: strPtr(human.Get("recorded_at")), Source: ptr(where)})
	}
	round := intPtr(decision.Get("round"))
	stood := facts.Get("blockers").Objects()
	type blocker struct {
		round                              *int64
		reviewer, rule, title, file, class *string
	}
	var list []blocker
	for _, b := range stood {
		list = append(list, blocker{intPtr(b.Get("round")), strPtr(b.Get("reviewer")), strPtr(b.Get("rule")), strPtr(b.Get("title")),
			strPtr(b.Get("file")), strPtr(b.Get("class"))})
	}
	if outcome == "APPROVED" && decision.Get("blockers").Truthy() && len(list) == 0 {
		list = append(list, blocker{round: round, title: ptr(fmt.Sprintf("%s blocker(s) outvoted; details not in the change record",
			textOf(decision.Get("blockers"))))})
	}
	excepted := reviewExceptions(decision)
	for i, b := range list {
		id := fmt.Sprintf("blocker.%s.r%s.%d", sliceID, intText(round), i+1)
		security := derefOr(b.reviewer, "") == "security" || derefOr(b.class, "") == "security"
		kind := "review"
		if security {
			kind = "security"
		}
		var given *record.V
		for j := range excepted {
			e := excepted[j]
			if same(e.Get("seat"), b.reviewer) && same(e.Get("title"), b.title) && same(e.Get("rule"), b.rule) && same(e.Get("file"), b.file) {
				given = &excepted[j]
				break
			}
		}
		found := OpenBlocker{Check: id, SliceID: sliceID, TicketID: ticketID, Security: security, Round: b.round, Reviewer: b.reviewer,
			Rule: b.rule, Title: b.title, File: b.file, Class: b.class}
		what := fmt.Sprintf("%s (%s; breaks %s)", derefOr(b.title, "None"), derefOr(b.reviewer, "None"), derefOr(b.rule, "None"))
		if given == nil {
			*open = append(*open, found)
			q.check(id, kind, "fail", fmt.Sprintf("Outvoted, still open: %s.", what))
			continue
		}
		// A person's exception from review: listed with who and why, counted as an exception (a gap a person accepted),
		// never as a pass. It lapses at its expiry like the review approval it allowed.
		g := *given
		exception := &Excepted{Source: "review", Finding: fmt.Sprintf("%s/%s/%s", textOf(g.Get("round")), textOf(g.Get("seat")), textOf(g.Get("index"))),
			By: strPtr(g.Get("by")), Reason: strPtr(g.Get("reason")), RecordedAt: strPtr(g.Get("recorded_at")), Commit: strPtr(g.Get("head")),
			Expires: strPtr(g.Get("expires"))}
		if lapsed(g, q.now) {
			found.ExceptionExpired = exception
			*open = append(*open, found)
			q.check(id, kind, "fail", fmt.Sprintf("Still open: %s. A person excepted it in review until %s, and that has passed.", what,
				textOf(g.Get("expires"))))
		} else {
			found.Excepted = exception
			*open = append(*open, found)
			q.check(id, kind, "fail", fmt.Sprintf("Excepted in review by a person, still open: %s.", what)).Exception = exception
		}
	}
}

func derefOr(s *string, or string) string {
	if s == nil {
		return or
	}
	return *s
}

func same(v record.V, s *string) bool {
	if s == nil {
		return v.Null()
	}
	t, ok := v.Str()
	return ok && t == *s
}

// reviewExceptions is the security exceptions in force on the approving review decision: the latest for each finding.
func reviewExceptions(decision record.V) []record.V {
	var order []string
	latest := map[string]record.V{}
	for _, item := range decision.Get("exceptions").Objects() {
		key := textOf(item.Get("round")) + "/" + textOf(item.Get("seat")) + "/" + textOf(item.Get("index"))
		if _, ok := latest[key]; !ok {
			order = append(order, key)
		}
		latest[key] = item
	}
	out := make([]record.V, 0, len(order))
	for _, k := range order {
		out = append(out, latest[k])
	}
	return out
}

// lapsed is whether a review exception's expiry (the last day it holds, UTC) has passed. None never lapses; an
// unreadable one has.
func lapsed(item record.V, now time.Time) bool {
	if !item.Get("expires").Truthy() {
		return false
	}
	day, err := time.Parse("2006-01-02", item.Get("expires").Text())
	if err != nil {
		return true
	}
	today := now.UTC().Truncate(24 * time.Hour)
	return day.Before(time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC))
}

// reviewedChange is the contract as a slice's review approved it, and whether that slice changed it: it differs from the
// slice's base, where its branch meets the integration branch as it was just before the slice landed.
func (q *run) reviewedChange(name, approved, landed string) ([]byte, bool) {
	then := q.git.fileAt(approved, name)
	if then == nil || landed == "" {
		return then, false
	}
	base := q.git.out("merge-base", approved, landed+"^1")
	var before []byte
	if base != "" {
		before = q.git.fileAt(base, name)
	}
	return then, before == nil || !bytes.Equal(before, then)
}

// judgeContract: a contract shared by slices must be, at the release, the version approved by the latest integrated
// review that changed it. An earlier slice's version is then superseded, not failed. It fails when no reviewed version
// matches (changed outside review); it is incomplete when the latest change came from a slice outside this release.
func (q *run) judgeContract(name string, users []*user, commit string, outside []*changeRecord) {
	now := q.git.fileAt(commit, name)
	for _, u := range users {
		u.then, u.touched = q.reviewedChange(name, u.approved, u.landed)
	}
	var latest *user
	for _, u := range users {
		if u.landed != "" && u.then != nil && u.touched && (latest == nil || q.git.contains(latest.landed, u.landed)) {
			latest = u
		}
	}
	elsewhere := ""
	if now != nil && (latest == nil || !bytes.Equal(latest.then, now)) {
		elsewhere = q.outsideChange(name, now, commit, outside)
	}
	for _, u := range users {
		id := "contract." + u.sliceID + "." + name
		item := ContractRow{Path: name}
		if now != nil {
			item.SHA256AtRelease = ptr(digest(now))
		}
		if u.then != nil {
			item.SHA256Approved = ptr(digest(u.then))
		}
		switch {
		case now == nil:
			q.check(id, "contract", "fail", "The contract file does not exist at the release commit.")
		case u.then == nil:
			q.check(id, "contract", "missing", "The contract as this slice's review approved it cannot be read.")
		case latest != nil && bytes.Equal(latest.then, now):
			if u == latest || bytes.Equal(u.then, now) {
				detail := "Identical to the latest reviewed change to it in this release."
				if u != latest {
					detail = fmt.Sprintf("Identical to the latest reviewed change to it in this release (%s).", latest.sliceID)
				}
				q.check(id, "contract", "pass", detail)
			} else {
				item.SupersededBy = ptr(latest.sliceID)
				q.check(id, "contract", "pass", fmt.Sprintf("Superseded by %s's reviewed change (%s).", latest.sliceID, latest.ticketID))
			}
		case latest == nil && bytes.Equal(u.then, now):
			q.check(id, "contract", "pass", "Unchanged since this slice's review approved it.")
		case elsewhere != "":
			q.check(id, "contract", "missing", fmt.Sprintf("The latest change to it came from %s outside this release, so the release would ship a "+
				"contract not reviewed within it. Qualify with that slice included.", elsewhere))
		default:
			q.check(id, "contract", "fail", "The integrated file matches no version a review in this release approved: it was changed outside review.")
		}
		u.row.Contracts = append(u.row.Contracts, item)
	}
}

// outsideChange is an integrated ticket outside the release whose reviewed change made the contract what it is now.
func (q *run) outsideChange(name string, now []byte, commit string, outside []*changeRecord) string {
	for _, r := range outside {
		named := false
		for _, c := range r.facts.Get("contracts").Strings() {
			named = named || c == name
		}
		if !named {
			continue
		}
		b := q.git.bind(r, commit)
		if b.problem != "" {
			continue
		}
		then, touched := q.reviewedChange(name, r.commits().Get("approved").S(), b.landedIn)
		if touched && bytes.Equal(then, now) {
			sliceID := r.facts.Get("slice_id").S()
			if sliceID == "" {
				sliceID = "a slice"
			}
			return fmt.Sprintf("%s (%s)", sliceID, textOf(r.facts.Get("ticket_id")))
		}
	}
	return ""
}

// dependencyIntegrated: a dependency outside the release is integrated at this commit when its spec is there with a
// change record that counts for it, or, for one built before records carried facts or named only by its issue, when its
// spec is there.
func (q *run) dependencyIntegrated(dep Dep, found string, committed []*changeRecord, specs map[string]*spec, commit string) bool {
	if found != "" {
		sp := specs[found]
		var written []*changeRecord
		for _, r := range committed {
			if r.facts.Get("slice_id").S() == found {
				written = append(written, r)
			}
		}
		if len(written) > 0 {
			if sp == nil {
				return false
			}
			for _, r := range written {
				if r.specFacts().Get("sha256").S() == sp.sha && q.git.bind(r, commit).problem == "" {
					return true
				}
			}
			return false
		}
		return sp != nil
	}
	for _, sp := range specs {
		if sp.issue != nil && dep.Issue != nil && *sp.issue == *dep.Issue {
			return true
		}
	}
	return false
}

// scans is the scanner reports left under .factory/release/scans/; only a report for this commit counts.
func (q *run) scans(commit string) ([]ScanReport, []string) {
	reports, ignored := []ScanReport{}, []string{}
	folder := filepath.Join(home(q.project), "scans")
	if info, err := os.Lstat(folder); err != nil || !info.IsDir() {
		return reports, ignored
	}
	paths, _ := filepath.Glob(filepath.Join(folder, "*.json"))
	sort.Strings(paths)
	for _, path := range paths {
		name := filepath.Base(path)
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		data := record.Parse(raw)
		tool, toolOK := data.Get("tool").Str()
		if !data.Obj() || data.Get("findings").List() == nil && !isList(data.Get("findings")) || !toolOK {
			ignored = append(ignored, name+": not a scanner report (expected tool, commit and findings)")
			continue
		}
		if data.Get("commit").S() != commit {
			ignored = append(ignored, fmt.Sprintf("%s: for commit %s, not this one", name, short(textOf(data.Get("commit")))))
			continue
		}
		// A report MACH cannot check is not evidence: it must say what ran, how it ended, what it read and when.
		code, codeOK := data.Get("exit_code").Int()
		scanned, scannedOK := data.Get("scanned").Int()
		var lacking []string
		if strings.TrimSpace(data.Get("version").S()) == "" {
			lacking = append(lacking, "version")
		}
		if !codeOK {
			lacking = append(lacking, "exit_code")
		}
		if !scannedOK {
			lacking = append(lacking, "scanned")
		}
		if strings.TrimSpace(data.Get("scanned_at").S()) == "" {
			lacking = append(lacking, "scanned_at")
		}
		var reason *string
		switch {
		case len(lacking) > 0:
			reason = ptr("report lacks " + strings.Join(lacking, ", "))
		case data.Get("error").Truthy():
			said := strings.Join(strings.Fields(data.Get("error").Text()), " ")
			if len(said) > 200 {
				said = said[:200]
			}
			reason = ptr("the scanner reported an error: " + said)
		case code != 0 && code != 1:
			reason = ptr(fmt.Sprintf("the scanner exited with code %d", code))
		case scanned <= 0:
			reason = ptr("the scanner scanned no sources")
		}
		report := ScanReport{File: name, SHA256: digest(raw), Tool: tool, NotRun: reason, Version: strPtr(data.Get("version")),
			ScannedAt: strPtr(data.Get("scanned_at")), ExitCode: intPtr(data.Get("exit_code")), Scanned: intPtr(data.Get("scanned")),
			Findings: []ScanFinding{}}
		for _, f := range data.Get("findings").Objects() {
			report.Findings = append(report.Findings, ScanFinding{ID: f.Get("id").Text(), Severity: strings.ToLower(f.Get("severity").Text()),
				Title: f.Get("title").Text()})
		}
		reports = append(reports, report)
	}
	return reports, ignored
}

func isList(v record.V) bool { _, ok := v.Any().([]any); return ok }

// readExceptions is every exception a person recorded for the release.
func readExceptions(project, releaseID string) []Exception {
	found, _, err := store.Events[Exception](filepath.Join(home(project), releaseID, "exceptions.jsonl"))
	if err != nil {
		return nil
	}
	return found
}

// acceptance is product's decision on this release of the epic, as an acceptance comment on the epic's issue records
// it, bound to this release ID and this commit, written by the account it names, unedited, by someone with the triage
// role or above. The latest such comment decides. Never inferred.
func (q *run) acceptance(sc *scope, releaseID, commit string) Acceptance {
	if sc.epic == nil {
		return Acceptance{Decision: "not_recorded", Reason: "Product acceptance is recorded per epic; this release names slices."}
	}
	if sc.epic.Issue == nil {
		return Acceptance{Decision: "not_recorded", Reason: "The epic has no issue to record a decision on.", Epic: sc.epic}
	}
	issue := *sc.epic.Issue
	unread := Acceptance{Decision: "not_recorded", Reason: fmt.Sprintf("The epic's issue #%d could not be read.", issue), Epic: sc.epic}
	if q.needs.EpicCheck == nil {
		return unread
	}
	read := q.needs.EpicCheck(q.ctx, q.project, q.env, q.now, issue, releaseID, commit)
	if read == nil || read.Acceptances == nil {
		return unread
	}
	ignored := []Ignored{}
	var last *Acceptance
	lastAt := ""
	for _, item := range read.Acceptances {
		if item.Problem != "" {
			ignored = append(ignored, Ignored{By: item.By, Why: item.Problem})
			continue
		}
		if item.Decision != "accepted" && item.Decision != "rejected" {
			continue
		}
		if last == nil || item.At >= lastAt {
			last = &Acceptance{Decision: item.Decision, By: ptr(item.By), At: ptr(item.At), ReadinessSHA256: ptr(item.ReadinessSHA256),
				Source: fmt.Sprintf("an acceptance comment on issue #%d", issue), Epic: sc.epic}
			lastAt = item.At
		}
	}
	if last == nil {
		return Acceptance{Decision: "not_recorded", Reason: fmt.Sprintf("No acceptance comment for release %s at %s on issue #%d.", releaseID,
			short(commit), issue), Epic: sc.epic, Ignored: ignored}
	}
	last.Ignored = ignored
	return *last
}
