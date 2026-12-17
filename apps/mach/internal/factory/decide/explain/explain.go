// Package explain says why a ticket failed, was sent back or is waiting, from its own records (`mach explain <ticket>`),
// and gives the facts `mach decide` builds a ticket's situation from. It gathers facts and nothing else: it writes no
// file, runs no station, starts nothing and records nothing in the lifecycle log.
//
// Sources, all inside .factory/worktrees/<ticket>/ and written by the stations:
//
//	cell.json                     stage and risk; a person's parking; ADR records; amendments and dependencies
//	build.json, build-report.json the revision loop, every gate override with its reason, and a build in lanes
//	lanes/<L>/lane.json           how far each lane has got, while the lanes are open
//	evidence/summary.json         the verification verdict: failed and unproven checks, the suite, the contracts
//	review/decision.json          the latest review decision, a send-back by the merge station or a person, exceptions
//	review/round-N/votes/*.json   each seat's findings
//	review/merge-findings.md      what the merge station sent back
//	lifecycle.jsonl               refused gates
//	spec.json, spec.md            each cited item's words; the spec's open policy concerns
//
// Reviewer, verifier and merge text is data: it appears only in the fields named detail, rule and file (and the few
// others decide lists in its data_fields), made inert by Clean. An archived ticket is reported as archived; the
// archive is never opened.
package explain

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"mach/internal/adr"
	"mach/internal/config"
	"mach/internal/factory/decide/loose"
	"mach/internal/policies"
	"mach/internal/store"
	"mach/internal/work"
)

// SpecIDRE is an item of a spec a finding may cite: FR-01, INV-02, AC-03, R4.
var SpecIDRE = regexp.MustCompile(`\b(?:(?:FR|INV|AC)-\d{2,}|R\d{1,3})\b`)

var wholeSpecID = regexp.MustCompile(`^(?:(?:FR|INV|AC)-\d{2,}|R\d{1,3})$`)

var impacts = []string{"critical", "high", "medium", "low"}

// LastFailureStation is which station a headline is a failure of.
var LastFailureStation = map[string]string{"verification_failed": "verify", "review_rejected": "review", "sent_back_by_person": "person",
	"sent_back_by_merge": "merge", "not_proven": "verify"}

// Headlines are the report's headline, by its code.
var Headlines = map[string]string{
	"verification_failed":     "Verification failed",
	"not_proven":              "MACH could not prove some checks: they could not be driven and no test names them; nothing failed",
	"verification_incomplete": "Verification could not finish: items were left unproven",
	"review_rejected":         "The review panel rejected the build",
	"sent_back_by_merge":      "The merge station sent the build back",
	"sent_back_by_person":     "A person sent the change back after the panel approved it",
	"merge_refused":           "The merge station stopped",
	"build_gate_refused":      "A build gate refused",
	"escalated":               "The ticket failed a round with no rounds left and stopped for a person, who can carry it on with a fix",
	"escalated_no_build":      "The ticket failed a round with no rounds left and stopped for a person; MACH cannot carry it on with a fix until its build record is back",
	"waiting_for_person":      "Nothing failed; the ticket is waiting for a person",
	"waiting_for_dependency":  "Nothing failed; the build waits for a slice it depends on to be merged, and starts by itself once it is",
	"parked":                  "A person parked the ticket; the Factory leaves it exactly as it is until a person unparks it",
	"nothing_failed":          "Nothing failed",
	"notes_pass":              "Nothing failed; the review panel approved, and the builder is fixing the review's notes once, using no round",
	"not_started":             "The ticket has not been groomed yet",
	"finished":                "The ticket is finished",
	"abandoned":               "The ticket was abandoned, and its work deleted from this machine",
	"archived":                "The ticket is finished and archived",
	"unknown_ticket":          "Unknown ticket",
}

// Requirement is the spec item a cause names, with its words where the spec has them.
type Requirement struct {
	ID   string  `json:"id"`
	Text *string `json:"text"`
}

// Cause is one reason a ticket failed or waits. Detail, Rule and File are data.
type Cause struct {
	Kind        string       `json:"kind"`
	ID          *string      `json:"id"`
	Requirement *Requirement `json:"requirement"`
	File        *string      `json:"file"`
	Line        *int         `json:"line"`
	Detail      *string      `json:"detail"`
	SourceFile  string       `json:"source_file"`

	CheckKind *string  `json:"check_kind,omitzero"`
	Evidence  []string `json:"evidence,omitzero"`
	Seat      string   `json:"seat,omitzero"`
	Rule      *string  `json:"rule,omitzero"`
	Cites     []string `json:"cites,omitzero"`
	Class     *string  `json:"class,omitzero"`
	Impact    *string  `json:"impact,omitzero"`
	Veto      bool     `json:"veto,omitzero"`
	Outvoted  bool     `json:"outvoted,omitzero"`
	Round     *int     `json:"round,omitzero"`
	Ref       *string  `json:"ref,omitzero"`
	Excepted  bool     `json:"excepted,omitzero"`
	Task      *string  `json:"task,omitzero"`
	Reasons   []string `json:"reasons,omitzero"`
}

// Override is a gate override the builder recorded, with its reason.
type Override struct {
	Task       *string `json:"task"`
	Type       *string `json:"type"`
	Detail     *string `json:"detail"`
	SourceFile string  `json:"source_file"`
}

// LastFailure is which station failed the ticket last, and in which round.
type LastFailure struct {
	Station *string `json:"station"`
	Round   *int    `json:"round"`
}

// RunRecord is what the archive's run record says of a finished ticket.
type RunRecord struct {
	Outcome              *string `json:"outcome"`
	Rounds               *int    `json:"rounds,omitzero"`
	VerificationFailures *int    `json:"verification_failures,omitzero"`
	ChangeRecord         *string `json:"change_record,omitzero"`
}

// Report is what `mach explain` answers.
type Report struct {
	Digest       *Digest `json:"digest,omitzero"`
	ResolvedFrom string  `json:"resolved_from,omitzero"`

	TicketID         string       `json:"ticket_id"`
	Stage            *string      `json:"stage"`
	Risk             *string      `json:"risk,omitzero"`
	HeadlineCode     string       `json:"headline_code"`
	Headline         string       `json:"headline"`
	Causes           []Cause      `json:"causes"`
	Overrides        []Override   `json:"overrides"`
	OutvotedBlockers []Cause      `json:"outvoted_blockers"`
	FindingsFile     *string      `json:"findings_file"`
	RoundsUsed       int          `json:"rounds_used"`
	RoundsLeft       int          `json:"rounds_left"`
	MaxRounds        int          `json:"max_rounds"`
	Next             Next         `json:"next"`
	LastFailure      *LastFailure `json:"last_failure,omitzero"`

	SecurityExceptions   []ExceptionFact `json:"security_exceptions,omitzero"`
	ExceptionRecount     *Recount        `json:"exception_recount,omitzero"`
	SecurityScan         *ScanFacts      `json:"security_scan,omitzero"`
	Parked               *ParkingFacts   `json:"parked,omitzero"`
	ADRs                 *ADRFacts       `json:"adrs,omitzero"`
	Policies             *PolicyFacts    `json:"policies,omitzero"`
	Lanes                *Lanes          `json:"lanes,omitzero"`
	CarriedOn            []CarriedFact   `json:"carried_on,omitzero"`
	DependenciesAdded    *DependencyFact `json:"dependencies_added,omitzero"`
	StartedBefore        string          `json:"started_before,omitzero"`
	VerificationEvidence *Headless       `json:"verification_evidence,omitzero"`

	// A ticket with no folder: its archive, its run record, or that it is unknown.
	Archive     *string    `json:"archive,omitzero"`
	RunRecord   *RunRecord `json:"run_record,omitzero"`
	AbandonedAt *string    `json:"abandoned_at,omitzero"`
	Evidence    string     `json:"evidence,omitzero"`
	Detail      string     `json:"detail,omitzero"`

	// Unknown is true for a ticket this project does not know: the command refuses it.
	Unknown bool `json:"-"`
}

// Input is what Explain needs besides the ticket's records.
type Input struct {
	Project string
	Ticket  string
	Step    Step
	Config  *config.Config
	Now     time.Time
}

// Of explains one ticket.
func Of(ctx context.Context, in Input) *Report {
	cfg := in.Config
	if cfg == nil {
		cfg = config.Default()
	}
	t := &work.Ticket{Project: in.Project, ID: in.Ticket, Dir: store.In(in.Project).Ticket(in.Ticket), Env: work.Env{Now: func() time.Time { return in.Now }}}
	limit := work.MaxLoops(cfg)
	r := &Report{TicketID: in.Ticket, Causes: []Cause{}, Overrides: []Override{}, OutvotedBlockers: []Cause{}, RoundsLeft: limit, MaxRounds: limit,
		Next: NextOf(in.Step)}
	cell := loose.Read(t.Path("cell.json"))
	if !loose.Exists(t.Path("cell.json")) {
		noCell(in.Project, in.Ticket, r)
		r.Headline = Headlines[r.HeadlineCode]
		return r
	}
	allowance := t.Allowance()
	limit = allowance.Limit(cfg)
	r.MaxRounds = limit
	stage, _ := cell.Str("stage")
	build := loose.Read(t.Path("build.json"))
	buildReport := loose.Read(t.Path("build-report.json"))
	summary := loose.Read(t.Path("evidence", "summary.json"))
	decision := loose.Read(t.Path("review", "decision.json"))
	index := SpecIndex(loose.Read(t.Path("spec.json")))
	records := loose.Lines(t.Path("lifecycle.jsonl"))
	vetoOn := cfg.Review.SecurityVeto

	loop := build.I("loop")
	used := 0
	if isFile(t.Path("build.json")) {
		used = allowance.Used(loop)
	}
	if stage == "blocked" && summary.S("status") != work.NotProven {
		used = max(used, limit) // a check nothing could prove used no round
	}
	if stage != "" {
		r.Stage = &stage
	}
	r.Risk = optStr(cell, "risk", 20)
	r.RoundsUsed, r.RoundsLeft = used, max(limit-used, 0)

	var causes []Cause
	headline := ""
	switch stage {
	case "built", "building", "blocked":
		type candidate struct {
			round, order int
			headline     string
			causes       []Cause
			findings     string
		}
		var candidates []candidate
		if status := summary.S("status"); status == "FAIL_WITH_EVIDENCE" || status == work.NotProven {
			code := "verification_failed"
			if status == work.NotProven {
				code = "not_proven"
			}
			candidates = append(candidates, candidate{summary.I("review_loop") + 1, 0, code, verificationCauses(summary, index), "evidence/findings.md"})
		}
		if outcome := decision.S("outcome"); outcome == "REJECTED" || outcome == "ESCALATE" {
			number := decision.I("round")
			switch by, _ := decision.Str("rejected_by"); {
			case by == "a person":
				sent := decision.Obj("human_send_back")
				where := filepath.ToSlash(filepath.Join(rel(t.Dir, RoundFolder(t.Dir, decision)), "person-findings.md"))
				detail := sent.S("reason")
				if detail == "" {
					detail = "A person sent the change back."
				}
				candidates = append(candidates, candidate{number, 2, "sent_back_by_person",
					[]Cause{cause("person", "sent-back", index, causeArgs{detail: detail, source: where})}, where})
			case by != "":
				text, _ := os.ReadFile(t.Path("review", "merge-findings.md"))
				body := regexp.MustCompile(`(?m)^#.*$`).ReplaceAllStringFunc(string(text), onlyFirst())
				if body == "" {
					body = "The merge station sent the build back."
				}
				candidates = append(candidates, candidate{number, 2, "sent_back_by_merge",
					[]Cause{cause("merge", "sent-back", index, causeArgs{detail: body, source: "review/merge-findings.md"})}, "review/merge-findings.md"})
			default:
				folder := RoundFolder(t.Dir, decision)
				findings := ""
				if isFile(filepath.Join(folder, "findings.md")) {
					findings = filepath.ToSlash(rel(t.Dir, filepath.Join(folder, "findings.md")))
				}
				candidates = append(candidates, candidate{number, 1, "review_rejected", ReviewBlockers(t.Dir, decision, index, vetoOn), findings})
			}
		}
		if len(candidates) > 0 {
			sort.SliceStable(candidates, func(i, j int) bool {
				return candidates[i].round < candidates[j].round || candidates[i].round == candidates[j].round && candidates[i].order < candidates[j].order
			})
			last := candidates[len(candidates)-1]
			headline, causes = last.headline, last.causes
			if last.findings != "" && isFile(t.Path(last.findings)) {
				r.FindingsFile = Ptr(last.findings)
			}
			r.LastFailure = &LastFailure{Round: Ptr(last.round)}
			if s, ok := LastFailureStation[headline]; ok {
				r.LastFailure.Station = &s
			}
		}
		var incomplete loose.Obj
		if stage == "built" {
			incomplete = RefusedGate(records, "verify")
		}
		if incomplete != nil && incomplete.S("reason_code") == "incomplete-evidence" && (len(candidates) == 0 || candidates[len(candidates)-1].round < loop+1) {
			headline = "verification_incomplete"
			r.LastFailure = &LastFailure{Station: Ptr("verify"), Round: Ptr(loop + 1)}
			causes = nil
			for _, id := range incomplete.Strs("unproven") {
				causes = append(causes, cause("verification", id, index, causeArgs{detail: "Not proven: verification finished without evidence for this item.", source: "lifecycle.jsonl"}))
			}
			if len(causes) == 0 {
				causes = []Cause{cause("verification", "verify.finish", index, causeArgs{detail: "Verification could not finish: evidence was incomplete.", source: "lifecycle.jsonl"})}
			}
		}
		if stage == "building" || stage == "blocked" {
			if gate := RefusedGate(records, "build"); gate != nil {
				if stage == "building" {
					headline = "build_gate_refused"
				}
				c := cause("build_gate", Clean(gate.S("gate"), 60), index, causeArgs{source: "lifecycle.jsonl",
					detail: fmt.Sprintf("The builder's last step (%s) was refused, and nothing was recorded after it.", StepWords(gate.S("gate")))})
				c.Task = Opt(gate.S("task"), 20)
				causes = append([]Cause{c}, causes...)
			}
		}
		if stage == "blocked" {
			cannot := t.CannotCarryOn()
			if headline == "not_proven" {
				ids := summary.Strs("unproven")
				fix := cannot
				if fix == "" {
					fix = "A person can carry it on with a fix: the builder gets a round on the same branch with what is unproven and their words, not counted against the ticket."
				}
				causes = append([]Cause{cause("blocked", "not-proven", index, causeArgs{source: "evidence/summary.json",
					detail: fmt.Sprintf("MACH could not prove %s: the check could not be driven and no test names it. Nothing showed it failing, so it stopped for a person. %s",
						orWords(strings.Join(ids, ", "), "some checks"), fix)})}, causes...)
			} else {
				headline = "escalated"
				if cannot != "" {
					headline = "escalated_no_build"
				}
				fix := cannot
				if fix == "" {
					fix = "A person can carry it on with a fix: the builder gets one more round on the same branch, with these findings and their words."
				}
				causes = append([]Cause{cause("blocked", "round-limit", index, causeArgs{source: "cell.json",
					detail: fmt.Sprintf("It failed round %d and had no rounds left, so it stopped for a person. %s", used, fix)})}, causes...)
			}
		}
	case "approved", "pr-open":
		if gate := RefusedGate(records, "merge"); gate != nil {
			headline = "merge_refused"
			code := Clean(gate.S("reason_code"), 60)
			causes = append(causes, cause("merge", code, index, causeArgs{source: "lifecycle.jsonl",
				detail: fmt.Sprintf("The %s gate refused (%s).", Clean(gate.S("gate"), 60), orWords(code, "no reason code"))}))
		}
	}
	outcome := decision.S("outcome")
	if (outcome == "APPROVED" || outcome == "AWAITING_HUMAN") && decision.Null("rejected_by") {
		r.OutvotedBlockers = ReviewBlockers(t.Dir, decision, index, vetoOn)
	}
	r.SecurityExceptions = exceptionFacts(decision, in.Now)
	if len(r.SecurityExceptions) > 0 {
		if after, ok := decision.Int("approvals_after_exception"); ok {
			rc := &Recount{After: &after, SourceFile: "review/decision.json", RejectsCleared: []string{}}
			if before, ok := decision.Int("approvals_before_exception"); ok {
				rc.Before = &before
			}
			for _, s := range first(decision.Strs("rejects_cleared_by_exception"), 3) {
				rc.RejectsCleared = append(rc.RejectsCleared, Clean(s, 40))
			}
			r.ExceptionRecount = rc
		}
	}
	r.SecurityScan = scanFacts(decision)
	// The review's notes pass (0.54.0): an approval whose notes go back to the builder once is not a failure.
	if status := cell.Obj("notes_pass").S("status"); headline == "" && (stage == "built" || stage == "building") &&
		(status == work.NotesToFix || status == work.NotesFixing) {
		headline = "notes_pass"
	}
	if p := ParkingOf(cell); p != nil {
		r.Parked = p
		headline = "parked" // what stopped it before, if anything, is still said in the causes
	}
	if len(causes) == 0 && in.Step.Stop && in.Step.Needs != nil && *in.Step.Needs != "nothing" && *in.Step.Needs != "parked" {
		headline = "waiting_for_person"
		if *in.Step.Needs == "dependency" {
			headline = "waiting_for_dependency"
		}
		c := cause("waiting_for_person", Clean(*in.Step.Needs, 40), index, causeArgs{source: "cell.json", detail: in.Step.Reason})
		c.Reasons = []string{}
		if stage == "awaiting-human" {
			for _, reason := range decision.Strs("human_approval_reasons") {
				c.Reasons = append(c.Reasons, Clean(reason, 200))
			}
		}
		causes = append(causes, c)
	}
	if causes == nil {
		causes = []Cause{}
	}
	r.Causes = causes
	r.HeadlineCode = orWords(headline, "nothing_failed")
	r.Headline = Headlines[r.HeadlineCode]
	for _, item := range first(buildReport.Objs("deviations"), 20) {
		r.Overrides = append(r.Overrides, Override{Task: optStr(item, "task", 20), Type: optStr(item, "type", 60), Detail: optStr(item, "detail", Limit),
			SourceFile: "build-report.json"})
	}
	r.ADRs = adrFacts(ctx, in.Project, t, cell, cfg)
	if in.Step.NeedsIs("adr-baseline") {
		if r.ADRs == nil {
			r.ADRs = &ADRFacts{}
		}
		for _, topic := range first(in.Step.MissingTopics, 20) {
			r.ADRs.BaselineMissing = append(r.ADRs.BaselineMissing, Clean(topic, 40))
		}
	}
	r.Policies = PolicyFactsOf(t.Dir, cell)
	r.Lanes = LanesOf(t.Dir)
	for _, c := range allowance.CarriedOn {
		r.CarriedOn = append(r.CarriedOn, CarriedFact{N: c.N, By: Clean(c.By, 80), At: Clean(c.At, 40), Round: c.Round, MaxRounds: c.MaxRounds,
			Why: Clean(c.Why, 20), GuidanceFile: CleanP(c.Guidance, 60), SourceFile: "rounds.json"})
	}
	if n := len(r.CarriedOn); n > 10 {
		r.CarriedOn = r.CarriedOn[n-10:]
	}
	r.DependenciesAdded = DependencyFacts(cell)
	if early := StartedBefore(cell); early != "" && (used != 0 || r.HeadlineCode != "") {
		r.StartedBefore = early
	}
	if mode := summary.Obj("evidence_mode"); mode.S("mode") == "headless" {
		r.VerificationEvidence = &Headless{Mode: "headless", Said: optStr(mode, "said", 300), Why: optStr(mode, "why", 300), SourceFile: "evidence/summary.json"}
	}
	return r
}

// onlyFirst replaces the first match with "" and leaves the rest (re.sub with count=1).
func onlyFirst() func(string) string {
	done := false
	return func(m string) string {
		if done {
			return m
		}
		done = true
		return ""
	}
}

func orWords(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

func first[T any](list []T, n int) []T {
	if len(list) > n {
		return list[:n]
	}
	return list
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func rel(base, path string) string {
	if r, err := filepath.Rel(base, path); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return path
}

// optStr is a string member made inert, nil when it is not a string.
func optStr(o loose.Obj, k string, limit int) *string {
	if s, ok := o.Str(k); ok {
		c := Clean(s, limit)
		return &c
	}
	if raw := o.Raw(k); raw.Kind() == '0' || raw.Kind() == 't' || raw.Kind() == 'f' {
		c := Clean(string(raw), limit)
		return &c
	}
	return nil
}

// SpecIndex is each requirement, invariant, scenario and decision-matrix rule ID of spec.json with its words.
func SpecIndex(spec loose.Obj) map[string]string {
	index := map[string]string{}
	for _, part := range [][2]string{{"invariants", "text"}, {"functional_requirements", "text"}, {"scenarios", "title"}} {
		for _, entry := range spec.Objs(part[0]) {
			if id, ok := entry.Str("id"); ok {
				index[id] = Clean(loose.Text(entry.Raw(part[1])), Limit)
			}
		}
	}
	for _, rule := range spec.Obj("decision_matrix").Objs("rules") {
		if id, ok := rule.Str("id"); ok {
			index[id] = ""
			if expected := loose.Text(rule.Raw("expected_outcome")); expected != "" {
				index[id] = Clean("Expected: "+expected, Limit)
			}
		}
	}
	return index
}

type causeArgs struct {
	file, detail, source, req string
	line                      *int
	reqSet                    bool
}

func cause(kind, id string, index map[string]string, a causeArgs) Cause {
	c := Cause{Kind: kind, ID: Opt(id, 80), File: Opt(a.file, 200), Line: a.line, Detail: Opt(a.detail, Limit), SourceFile: a.source}
	req := a.req
	if !a.reqSet && wholeSpecID.MatchString(id) {
		req = id
	}
	if req != "" {
		c.Requirement = &Requirement{ID: req}
		if text := index[req]; text != "" {
			c.Requirement.Text = &text
		}
	}
	return c
}

func verificationCauses(summary loose.Obj, index map[string]string) []Cause {
	var found []Cause
	checks := summary.Obj("checks")
	ids := make([]string, 0, len(checks))
	for id := range checks {
		ids = append(ids, id)
	}
	sort.Strings(ids) // 0.38.1 kept the file's order; a sorted one says the same
	for _, id := range ids {
		check := checks.Obj(id)
		if check.S("result") != "fail" {
			continue
		}
		var evidence []string
		for _, name := range check.Strs("evidence") {
			evidence = append(evidence, "evidence/"+Clean(name, 200))
		}
		a := causeArgs{detail: loose.Text(check.Raw("note")), source: "evidence/summary.json"}
		if len(evidence) > 0 {
			a.file = evidence[0]
		}
		c := cause("verification", id, index, a)
		c.CheckKind = optStr(check, "kind", 40)
		c.Evidence = evidence
		if c.Evidence == nil {
			c.Evidence = []string{}
		}
		found = append(found, c)
	}
	if suite := summary.Obj("suite"); suite.False("passed") {
		code := "unknown"
		if n, ok := suite.Int("exit_code"); ok {
			code = fmt.Sprint(n)
		}
		a := causeArgs{detail: fmt.Sprintf("The test suite fails when rerun on the ticket's branch (exit code %s).", code), source: "evidence/summary.json"}
		if log := suite.S("log"); log != "" {
			a.file = "evidence/" + Clean(log, 200)
		}
		found = append(found, cause("verification", "test-suite", index, a))
	}
	if summary.False("contract_valid") {
		found = append(found, cause("verification", "contracts", index, causeArgs{detail: "A contract file is missing or malformed.", source: "evidence/summary.json"}))
	}
	unproven := summary.Obj("unproven_checks")
	for _, id := range summary.Strs("unproven") {
		a := causeArgs{source: "evidence/summary.json", detail: "Not proven: no evidence was recorded for this item."}
		if unproven.IsObj(id) {
			item := unproven.Obj(id)
			if out := item.S("last_output"); out != "" {
				a.file = "evidence/" + Clean(out, 200)
			}
			a.detail = strings.TrimSpace("Not proven: the check could not be driven and no test names it. " + Clean(item.S("reason"), Limit))
		}
		found = append(found, cause("verification", id, index, a))
	}
	return found
}

// RoundFolder is the decided round's folder: from the decision's findings path when it lies inside this ticket's
// review folder, else review/round-<n>.
func RoundFolder(ticketDir string, decision loose.Obj) string {
	review := filepath.Join(ticketDir, "review")
	if findings, ok := decision.Str("findings"); ok && findings != "" && filepath.Base(findings) == "findings.md" {
		if abs, err := filepath.Abs(findings); err == nil {
			realReview, err1 := filepath.EvalSymlinks(review)
			realParent, err2 := filepath.EvalSymlinks(filepath.Dir(abs))
			if err1 == nil && err2 == nil && strings.HasPrefix(realParent, realReview+string(filepath.Separator)) {
				return filepath.Join(review, rel(realReview, realParent))
			}
		}
	}
	number := 1
	if n, ok := decision.Int("round"); ok {
		number = n
	}
	return filepath.Join(review, fmt.Sprintf("round-%d", number))
}

func exceptionRef(item loose.Obj) string {
	return loose.Text(item.Raw("round")) + "/" + loose.Text(item.Raw("seat")) + "/" + loose.Text(item.Raw("index"))
}

// currentExceptions is the security exception in force for each finding: the latest recorded for it.
func currentExceptions(decision loose.Obj) map[string]int {
	found := map[string]int{}
	for i, item := range decision.Objs("exceptions") {
		found[exceptionRef(item)] = i
	}
	return found
}

// exceptionExpired: an exception holds through its expiry day (UTC) and no longer; one with no expiry holds for the
// commit reviewed. An expiry that cannot be read has passed.
func exceptionExpired(item loose.Obj, now time.Time) bool {
	value := loose.Text(item.Raw("expires"))
	if value == "" {
		return false
	}
	day, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return true
	}
	today, _ := time.Parse(time.DateOnly, now.UTC().Format(time.DateOnly))
	return day.Before(today)
}

// ReviewBlockers is every blocker of the decided round's votes, with its seat, the rule it cites, whether it vetoes,
// whether the round outvoted it and whether a person's exception covers it.
func ReviewBlockers(ticketDir string, decision loose.Obj, index map[string]string, seatVetoOn bool) []Cause {
	folder := RoundFolder(ticketDir, decision)
	outcome := decision.S("outcome")
	outvoted := outcome == "APPROVED" || outcome == "AWAITING_HUMAN"
	excepted := currentExceptions(decision)
	label := ""
	if name := filepath.Base(folder); strings.HasPrefix(name, "round-") {
		label = strings.TrimPrefix(name, "round-")
	}
	files, _ := filepath.Glob(filepath.Join(folder, "votes", "*.json"))
	sort.Strings(files)
	found := []Cause{}
	for _, path := range files {
		vote := loose.Read(path)
		stem := strings.TrimSuffix(filepath.Base(path), ".json")
		seat := Clean(orWords(vote.S("reviewer"), stem), 40)
		for number, finding := range vote.Objs("findings") {
			if finding.S("severity") != "blocker" || finding.True("advisory") {
				continue // an advisory seat's blocker (0.52.0) never stopped anything: it counts as an important note
			}
			ref := ""
			if label != "" {
				ref = fmt.Sprintf("%s/%s/%d", label, stem, number+1)
			}
			ruleText := loose.Text(finding.Raw("rule"))
			cited := SpecIDRE.FindAllString(ruleText, -1)
			var impact *string
			if s := finding.S("impact"); slices.Contains(impacts, s) {
				impact = &s
			}
			security := finding.S("class") == "security" || (seat == "security" && impact != nil)
			veto := (security && impact != nil && (*impact == "critical" || *impact == "high")) || (seat == "security" && seatVetoOn)
			title, detail := finding.S("title"), finding.S("detail")
			text := title
			switch {
			case title != "" && detail != "":
				text = title + ". " + detail
			case title == "":
				text = detail
			}
			a := causeArgs{file: loose.Text(finding.Raw("file")), detail: text, source: filepath.ToSlash(rel(ticketDir, path)), reqSet: true}
			if n, ok := finding.Int("line"); ok {
				a.line = &n
			}
			id := ""
			if len(cited) > 0 {
				id, a.req = cited[0], cited[0]
			}
			c := cause("review", id, index, a)
			c.Seat = seat
			c.Rule = Opt(ruleText, Limit)
			c.Cites = uniqueSorted(cited)
			if security {
				c.Class = Ptr("security")
			}
			c.Impact = impact
			c.Veto = veto && !outvoted
			c.Outvoted = outvoted
			if n, ok := decision.Int("round"); ok {
				c.Round = &n
			}
			if ref != "" {
				c.Ref = &ref
				_, c.Excepted = excepted[ref]
			}
			found = append(found, c)
		}
	}
	return found
}

func uniqueSorted(list []string) []string {
	out := slices.Clone(list)
	slices.Sort(out)
	out = slices.Compact(out)
	if out == nil {
		out = []string{}
	}
	return out
}

// RefusedGate is the station's last record in the log when it is a refused gate: its data.
func RefusedGate(records []loose.Obj, station string) loose.Obj {
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].S("station") != station {
			continue
		}
		if records[i].S("type") == "gate.evaluated" && records[i].IsObj("data") && records[i].Obj("data").S("outcome") == "refuse" {
			return records[i].Obj("data")
		}
		return nil
	}
	return nil
}

// StepWords is a build gate's name as a person reads it: "build.edit-task" is "edit task".
func StepWords(gate string) string {
	name := Clean(gate, 60)
	if name == "" {
		return "a step"
	}
	if _, after, ok := strings.Cut(name, "."); ok {
		name = after
	}
	name = strings.NewReplacer("-", " ", "_", " ").Replace(name)
	if name == "" {
		return "a step"
	}
	return name
}

// RoundText is the round a ticket is in, of its limit: "in round 1 of 3".
func RoundText(used, most *int) string {
	if used == nil || most == nil {
		return "not recorded"
	}
	if *used <= 0 {
		return fmt.Sprintf("not started; %d in all", *most)
	}
	return fmt.Sprintf("in round %d of %d", *used, *most)
}

func noCell(project, ticket string, r *Report) {
	layout := store.In(project)
	archive := layout.Archive(ticket + ".tar.gz")
	var record loose.Obj
	runs := loose.Lines(layout.Archive("runs.jsonl"))
	for i := len(runs) - 1; i >= 0; i-- {
		if runs[i].S("ticket_id") == ticket {
			record = runs[i]
			break
		}
	}
	var facts *RunRecord
	if record != nil {
		facts = &RunRecord{Outcome: optStr(record, "outcome", 40)}
		if n, ok := record.Int("rounds"); ok {
			facts.Rounds = &n
		}
		if n, ok := record.Int("verification_failures"); ok {
			facts.VerificationFailures = &n
		}
		if p, ok := record.Obj("change_record").Str("path"); ok {
			facts.ChangeRecord = Ptr(Clean(p, 200))
		}
		if record.Has("archive") { // the archive the run record names, or none kept; never an older life's by its name
			named, ok := record.Str("archive")
			archive = ""
			if ok && strings.HasPrefix(named, ".factory/archive/") && !strings.Contains(named, "..") {
				archive = filepath.Join(project, filepath.FromSlash(named))
			}
		}
	}
	if archive != "" && isFile(archive) {
		r.HeadlineCode = "archived"
		r.Archive = Ptr(filepath.ToSlash(rel(project, archive)))
		r.RunRecord = facts
		return
	}
	if record != nil {
		kept := record.Obj("archive_kept")
		evidence := ""
		if record.Has("archive") {
			evidence = "The evidence files were not kept after cleanup (cleanup.archive)."
		}
		abandoned := record.S("outcome") == "abandoned"
		if abandoned && kept.S("chosen_by") == "abandon" {
			evidence = "The ticket was abandoned: its work was deleted from this machine, as asked."
		} else if reason, ok := kept.Str("reason"); evidence != "" && ok {
			evidence += " " + Clean(reason, 300)
		}
		r.RunRecord, r.Evidence = facts, evidence
		if abandoned {
			r.HeadlineCode = "abandoned"
			r.AbandonedAt = optStr(record, "closed_at", 40)
			return
		}
		r.HeadlineCode = "finished"
		return
	}
	if isFile(filepath.Join(layout.Factory(), "tickets", ticket+".md")) || isFile(filepath.Join(layout.Factory(), "inbox", ticket+".json")) {
		r.HeadlineCode = "not_started"
		return
	}
	r.HeadlineCode = "unknown_ticket"
	r.Unknown = true
	r.Detail = fmt.Sprintf("No work, archive, run record, local ticket or inbox record exists for %s in this project.", ticket)
}

// ParkingFacts is a person's parking as a person reads it. By and Why are a person's words: data.
type ParkingFacts struct {
	By         *string `json:"by"`
	At         *string `json:"at"`
	Why        *string `json:"why"`
	Via        *string `json:"via"`
	Stage      *string `json:"stage"`
	Needs      *string `json:"needs"`
	Words      *string `json:"words"`
	SourceFile string  `json:"source_file,omitzero"`
}

// Parking is cell.json's "parked" when the ticket is parked now, else nil.
func Parking(cell loose.Obj) *work.Parking {
	if !cell.IsObj("parked") {
		return nil
	}
	var p work.Parking
	if store.Unmarshal(cell.Raw("parked"), &p) != nil || p.At == "" {
		return nil
	}
	return &p
}

// ParkingFactsOf is a parking as a person reads it.
func ParkingFactsOf(p *work.Parking) *ParkingFacts {
	c := &work.Cell{Parked: p}
	words := c.ParkedWords()
	return &ParkingFacts{By: Ptr(Clean(p.By, 80)), At: Ptr(Clean(p.At, 40)), Why: Ptr(Clean(p.Why, 2000)), Via: Ptr(Clean(p.Via, 20)),
		Stage: CleanP(p.Stage, 40), Needs: CleanP(p.Needs, 40), Words: Ptr(Clean(words, 500)), SourceFile: "cell.json"}
}

// ParkingOf is the parking of a parked ticket's cell.json as a person reads it, or nil.
func ParkingOf(cell loose.Obj) *ParkingFacts {
	if p := Parking(cell); p != nil {
		return ParkingFactsOf(p)
	}
	return nil
}

// ExceptionFact is a person's exception to a security blocker, as data.
type ExceptionFact struct {
	Ref        string  `json:"ref"`
	Seat       *string `json:"seat"`
	Title      *string `json:"title"`
	Rule       *string `json:"rule"`
	Impact     *string `json:"impact"`
	By         *string `json:"by"`
	Reason     *string `json:"reason"`
	RecordedAt *string `json:"recorded_at"`
	Expires    *string `json:"expires"`
	Expired    bool    `json:"expired"`
	InForce    bool    `json:"in_force"`
	Head       *string `json:"head"`
	SourceFile string  `json:"source_file"`
}

// Recount is how an exception changed a round's count.
type Recount struct {
	Before         *int     `json:"approvals_before"`
	After          *int     `json:"approvals_after"`
	RejectsCleared []string `json:"rejects_cleared"`
	SourceFile     string   `json:"source_file"`
}

func exceptionFacts(decision loose.Obj, now time.Time) []ExceptionFact {
	current := currentExceptions(decision)
	var found []ExceptionFact
	for i, item := range first(decision.Objs("exceptions"), 20) {
		var impact *string
		if s := item.S("impact"); slices.Contains(impacts, s) {
			impact = &s
		}
		found = append(found, ExceptionFact{Ref: Clean(exceptionRef(item), 40), Seat: optStr(item, "seat", 40), Title: optStr(item, "title", 200),
			Rule: optStr(item, "rule", Limit), Impact: impact, By: optStr(item, "by", 80), Reason: optStr(item, "reason", Limit),
			RecordedAt: optStr(item, "recorded_at", 40), Expires: optStr(item, "expires", 10), Expired: exceptionExpired(item, now),
			InForce: current[exceptionRef(item)] == i, Head: optStr(item, "head", 64), SourceFile: "review/decision.json"})
	}
	return found
}

// LapsedExceptions is the approving round's security exceptions that have expired: the veto stands again.
func LapsedExceptions(decision loose.Obj, now time.Time) []string {
	if o := decision.S("outcome"); o != "APPROVED" && o != "AWAITING_HUMAN" {
		return nil
	}
	var refs []string
	items := decision.Objs("exceptions")
	for ref, i := range currentExceptions(decision) {
		if exceptionExpired(items[i], now) {
			refs = append(refs, ref)
		}
	}
	sort.Strings(refs)
	return refs
}

// ScanFacts is what the security scan flagged and how it was answered; never a secret's value.
type ScanFacts struct {
	Enabled      bool             `json:"enabled"`
	Flagged      bool             `json:"flagged,omitzero"`
	Counts       map[string]int   `json:"counts,omitzero"`
	Secrets      []map[string]any `json:"secrets,omitzero"`
	Dependencies []map[string]any `json:"dependencies,omitzero"`
	LockfileOnly []string         `json:"lockfile_only,omitzero"`
	PanelChange  []string         `json:"panel_change,omitzero"`
	SourceFile   string           `json:"source_file"`
}

func scanFacts(decision loose.Obj) *ScanFacts {
	if !decision.IsObj("security_scan") {
		return nil
	}
	s := decision.Obj("security_scan")
	if s.False("enabled") {
		return &ScanFacts{Enabled: false, SourceFile: "review/decision.json"}
	}
	// The scan's own record, shown field by field as data: each value made inert, a secret's value never (the scan
	// never recorded one).
	var secrets, deps []map[string]any
	for _, item := range first(s.Objs("secrets"), 20) {
		row := map[string]any{"id": optStr(item, "id", 10), "file": optStr(item, "file", 200), "kind": optStr(item, "kind", 40),
			"answer": optStr(item, "answer", 20), "reason": optStr(item, "reason", Limit), "overridden_by_builder": item.True("overridden_by_builder"), "line": nil}
		if n, ok := item.Int("line"); ok {
			row["line"] = n
		}
		secrets = append(secrets, row)
	}
	for _, item := range first(s.Objs("dependencies"), 30) {
		row := map[string]any{"id": optStr(item, "id", 10), "name": optStr(item, "name", 120), "version": optStr(item, "version", 60),
			"change": optStr(item, "change", 10), "ecosystem": optStr(item, "ecosystem", 20), "answer": optStr(item, "answer", 20),
			"reason": optStr(item, "reason", Limit), "dev": nil}
		if b, ok := item.Bool("dev"); ok {
			row["dev"] = b
		}
		deps = append(deps, row)
	}
	lockfiles := s.Strs("lockfile_only")
	if len(secrets) == 0 && len(deps) == 0 && len(lockfiles) == 0 {
		return nil
	}
	counts := map[string]int{}
	for k := range s.Obj("counts") {
		if n, ok := s.Obj("counts").Int(k); ok {
			counts[k] = n
		}
	}
	f := &ScanFacts{Enabled: true, Flagged: s.True("flagged"), Counts: counts, Secrets: secrets, Dependencies: deps, SourceFile: "review/decision.json"}
	for _, name := range first(lockfiles, 20) {
		f.LockfileOnly = append(f.LockfileOnly, Clean(name, 200))
	}
	for _, text := range first(s.Strs("panel_change"), 3) {
		f.PanelChange = append(f.PanelChange, Clean(text, 300))
	}
	return f
}

// ADRFacts is what the ticket's record says about architecture decisions.
type ADRFacts struct {
	Conflict             *ADRConflictFact `json:"conflict,omitzero"`
	Exceptions           []ADRException   `json:"exceptions,omitzero"`
	NamedInPlan          []string         `json:"named_in_plan,omitzero"`
	Proposed             []string         `json:"proposed,omitzero"`
	WaitingForAcceptance []string         `json:"waiting_for_acceptance,omitzero"`
	ChangedSincePlan     []ADRDrift       `json:"changed_since_plan,omitzero"`
	ChangedSincePlanNote string           `json:"changed_since_plan_note,omitzero"`
	BaselineMissing      []string         `json:"baseline_missing,omitzero"`
	NotChecked           string           `json:"not_checked,omitzero"`
}

// ADRConflictFact is a plan that cannot follow an accepted ADR.
type ADRConflictFact struct {
	ADR        *string `json:"adr"`
	Title      *string `json:"title"`
	Reason     *string `json:"reason"`
	SourceFile string  `json:"source_file"`
}

// ADRException is a person's exception to an ADR for this ticket.
type ADRException struct {
	ADR    *string `json:"adr"`
	By     *string `json:"by"`
	Reason *string `json:"reason"`
	At     *string `json:"at"`
}

// ADRDrift is one ADR changed on the main branch since the ticket was planned.
type ADRDrift struct {
	ADR    string  `json:"adr"`
	Change string  `json:"change"`
	Title  *string `json:"title"`
}

// Planned is cell.json's "adrs", or the zero Planned.
func Planned(cell loose.Obj) adr.Planned {
	var p adr.Planned
	if cell.IsObj("adrs") {
		_ = store.Unmarshal(cell.Raw("adrs"), &p)
	}
	return p
}

// Acceptances is cell.json's "adr_acceptances".
func Acceptances(cell loose.Obj) []adr.Acceptance {
	var out []adr.Acceptance
	for _, raw := range cell.List("adr_acceptances") {
		var a adr.Acceptance
		if store.Unmarshal(raw, &a) == nil {
			out = append(out, a)
		}
	}
	return out
}

func adrFacts(ctx context.Context, project string, t *work.Ticket, cell loose.Obj, cfg *config.Config) *ADRFacts {
	f := &ADRFacts{}
	found := false
	if cell.IsObj("adr_conflict") {
		c := cell.Obj("adr_conflict")
		f.Conflict = &ADRConflictFact{ADR: optStr(c, "adr", 20), Title: optStr(c, "title", 200), Reason: optStr(c, "reason", Limit), SourceFile: "cell.json"}
		found = true
	}
	for _, item := range first(cell.Objs("adr_exceptions"), 10) {
		f.Exceptions = append(f.Exceptions, ADRException{ADR: optStr(item, "adr", 20), By: optStr(item, "by", 80), Reason: optStr(item, "reason", Limit), At: optStr(item, "at", 40)})
		found = true
	}
	planned := Planned(cell)
	if planned.PlannedAt != "" {
		f.NamedInPlan = []string{}
		for _, id := range first(planned.Named, 20) {
			f.NamedInPlan = append(f.NamedInPlan, Clean(id, 20))
		}
		f.Proposed = []string{}
		for _, p := range first(planned.Proposed, 10) {
			f.Proposed = append(f.Proposed, Clean(p.ID, 20))
		}
		found = true
		if waiting := adr.PendingAcceptance(planned, Acceptances(cell)); len(waiting) > 0 {
			for _, id := range first(waiting, 10) {
				f.WaitingForAcceptance = append(f.WaitingForAcceptance, Clean(id, 20))
			}
		}
		isolation, _ := cell.Str("isolation")
		stage, _ := cell.Str("stage")
		app := cell.S("app_type")
		flags, err := adr.Drift(ctx, project, cfg.ADR, adr.Ticket{Folder: t.Dir, Isolation: isolation, Stage: stage, AppType: app,
			Acceptances: Acceptances(cell), Planned: planned})
		if err != nil {
			f.NotChecked = fmt.Sprintf("Architecture decisions could not be checked (%s).", kindOf(err))
		}
		for _, d := range first(flags, 20) {
			f.ChangedSincePlan = append(f.ChangedSincePlan, ADRDrift{ADR: Clean(d.ID, 20), Change: Clean(d.Change, 40), Title: CleanP(d.Title, 200)})
		}
		if len(f.ChangedSincePlan) > 0 {
			f.ChangedSincePlanNote = "They apply to tickets planned from now on; this ticket goes on under the ADRs it was planned with."
		}
	}
	if !found && f.NotChecked == "" {
		return nil
	}
	return f
}

// kindOf is an error's kind in a word, never its text (which may hold a path).
func kindOf(err error) string {
	name := fmt.Sprintf("%T", err)
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	return strings.TrimPrefix(name, "*")
}

// PolicyFacts is the spec's open policy concerns and the owners' acceptances.
type PolicyFacts struct {
	OpenConcerns []Concern    `json:"open_concerns,omitzero"`
	Acceptances  []PolicyNote `json:"acceptances,omitzero"`
	NotChecked   string       `json:"not_checked,omitzero"`
}

// Concern is one policy statement the spec cannot meet, waiting for its owner.
type Concern struct {
	Pack        string `json:"pack"`
	StatementID string `json:"statement_id"`
	Statement   string `json:"statement"`
	Owner       string `json:"owner"`
	Why         string `json:"why"`
	SourceFile  string `json:"source_file"`
}

// PolicyNote is an owner's acceptance of a concern.
type PolicyNote struct {
	StatementID *string `json:"statement_id"`
	By          *string `json:"by"`
	OwnerCheck  *string `json:"owner_check"`
	Reason      *string `json:"reason"`
	At          *string `json:"at"`
	SourceFile  string  `json:"source_file"`
}

// PolicyFactsOf is the open concerns of the ticket's own copy of the spec and the acceptances cell.json records.
func PolicyFactsOf(ticketDir string, cell loose.Obj) *PolicyFacts {
	f := &PolicyFacts{}
	if text, err := os.ReadFile(filepath.Join(ticketDir, "spec.md")); err == nil {
		for _, c := range first(policies.OpenConcerns(strings.TrimPrefix(string(text), "\xef\xbb\xbf")), 10) {
			f.OpenConcerns = append(f.OpenConcerns, Concern{Pack: Clean(c.Pack, 60), StatementID: Clean(c.StatementID, 60), Statement: Clean(c.Statement, Limit),
				Owner: Clean(c.Owner, 200), Why: Clean(c.Why, Limit), SourceFile: "spec.md"})
		}
	}
	for _, item := range first(cell.Objs("policy_acceptances"), 10) {
		f.Acceptances = append(f.Acceptances, PolicyNote{StatementID: optStr(item, "statement", 60), By: optStr(item, "by", 120),
			OwnerCheck: optStr(item, "owner_check", 60), Reason: optStr(item, "reason", Limit), At: optStr(item, "at", 40), SourceFile: "cell.json"})
	}
	if len(f.OpenConcerns) == 0 && len(f.Acceptances) == 0 {
		return nil
	}
	return f
}

// CarriedFact is one carry-on of a stopped ticket by a person.
type CarriedFact struct {
	N            int     `json:"n"`
	By           string  `json:"by"`
	At           string  `json:"at"`
	Round        int     `json:"round"`
	MaxRounds    int     `json:"max_rounds"`
	Why          string  `json:"why"`
	GuidanceFile *string `json:"guidance_file"`
	SourceFile   string  `json:"source_file"`
}

// DependencyFact is the dependencies a slice's amendments added that stand, and a person's word to build without
// waiting.
type DependencyFact struct {
	Added      []AddedDep `json:"added"`
	SourceFile string     `json:"source_file"`
	Waived     *Waived    `json:"waived,omitzero"`
}

// AddedDep is one slice an amendment says this one depends on.
type AddedDep struct {
	SliceID   string  `json:"slice_id"`
	Amendment *int    `json:"amendment"`
	By        *string `json:"by"`
}

// Waived is a person's word that the build starts without waiting.
type Waived struct {
	Slices []string `json:"slices"`
	By     *string  `json:"by"`
	At     *string  `json:"at"`
	Why    *string  `json:"why"`
}

// DependencyFacts is cell.json's added dependencies and waiver, or nil when it has neither. Read only.
func DependencyFacts(cell loose.Obj) *DependencyFact {
	revision := cell.Obj("product").Raw("revision")
	var added []AddedDep
	for _, item := range cell.Objs("amendments") {
		undone := !item.Null("undone") && !item.False("undone")
		if undone || !sameJSON(item.Raw("base_revision"), revision) {
			continue
		}
		for _, id := range item.Strs("depends_added") {
			d := AddedDep{SliceID: Clean(id, 20), By: optStr(item, "by", 80)}
			if n, ok := item.Int("n"); ok {
				d.Amendment = &n
			}
			added = append(added, d)
		}
	}
	added = first(added, 10)
	if len(added) == 0 && !cell.IsObj("dependency_waived") {
		return nil
	}
	f := &DependencyFact{Added: added, SourceFile: "cell.json"}
	if f.Added == nil {
		f.Added = []AddedDep{}
	}
	if cell.IsObj("dependency_waived") {
		w := cell.Obj("dependency_waived")
		names := w.Strs("slices")
		if !w.IsList("slices") {
			names = []string{}
			if s, ok := w.Str("slice"); ok {
				names = []string{s}
			}
		}
		waived := &Waived{Slices: []string{}, By: optStr(w, "by", 80), At: optStr(w, "at", 40), Why: optStr(w, "why", Limit)}
		for _, s := range first(names, 10) {
			waived.Slices = append(waived.Slices, Clean(s, 20))
		}
		f.Waived = waived
	}
	return f
}

func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return len(a) == 0 && len(b) == 0
	}
	return fmt.Sprint(x) == fmt.Sprint(y)
}

// StartedBefore is the sentence for a ticket a person started before a slice it depends on was merged, or "".
func StartedBefore(cell loose.Obj) string {
	var early []string
	for _, name := range first(cell.Strs("started_before"), 5) {
		early = append(early, Clean(name, 40))
	}
	if len(early) == 0 {
		return ""
	}
	return fmt.Sprintf("It was started before %s, which it depends on, %s merged: a failure may come from that work missing.",
		strings.Join(early, ", "), Plural(len(early), "was", "were"))
}

// Headless is a change verified without screenshots, and why.
type Headless struct {
	Mode       string  `json:"mode"`
	Said       *string `json:"said"`
	Why        *string `json:"why"`
	SourceFile string  `json:"source_file"`
}
