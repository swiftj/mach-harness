package verify

import (
	"encoding/json/v2"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/gitx"
	"mach/internal/store"
	"mach/internal/work"
)

const neighbourFindings = "A shipped scenario of a neighbouring slice no longer holds on this build. Either this change broke behaviour that " +
	"has shipped, and the builder fixes the code so the scenario holds again (never by changing the shipped scenario, its " +
	"tests or this spec); or this spec should have declared an effect on that slice's rule in '## Effects on shipped " +
	"behaviour', which is the product manager's decision, not the builder's. In that case the builder makes no change for " +
	"it and says so in the revision, and a person sends the ticket back to planning (/mach replan <ticket> \"<why>\"), where " +
	"the contract engineer records the question (mach intent spec-question) and a person answers it or sends it to the product " +
	"manager (product-answer)."

func matches(name string, patterns []string) bool {
	base := strings.ToLower(path.Base(name))
	for _, p := range patterns {
		if ok, _ := path.Match(strings.ToLower(p), base); ok {
			return true
		}
	}
	return false
}

// checkExitCodes checks a command-line slice's exit-codes.json files: they must really list what was run, for every
// check that was driven.
func (v *vt) checkExitCodes(targets []Target) []string {
	var paths []string
	for _, name := range v.evidenceFiles() {
		if path.Base(name) == exitCodesFile {
			paths = append(paths, name)
		}
	}
	if len(paths) == 0 {
		return nil // its absence is already reported as a missing kind of evidence
	}
	shape := `exit-codes.json must be a list of {"command": "<what was run>", "exit_code": <number>, "check": "<ID>"} entries.`
	covered := map[string]bool{}
	for _, name := range paths {
		var entries []map[string]any
		data, _ := readFile(v.ev(name))
		if json.Unmarshal([]byte(data), &entries) != nil || len(entries) == 0 {
			return []string{shape}
		}
		for _, e := range entries {
			cmd, ok := e["command"].(string)
			code, isNum := e["exit_code"].(float64)
			if e == nil || !ok || strings.TrimSpace(cmd) == "" || !isNum || code != float64(int(code)) {
				return []string{shape}
			}
			switch c := e["check"].(type) {
			case string:
				covered[c] = true
			case []any:
				for _, item := range c {
					if s, ok := item.(string); ok && s != "" {
						covered[s] = true
					}
				}
			}
		}
	}
	var missing []string
	for _, t := range targets {
		// A check marked unproven with no try (the app cannot be driven here, said before its driver ran) has no
		// command to show: the mark is its answer, and the finish stops for a person over it. Asking for an exit code
		// there left a verification that could neither finish nor be set aside.
		if u, unproven := v.res.Unproven[t.ID]; unproven && u.Tries == 0 {
			continue
		}
		if t.Proof == "drive" && !covered[t.ID] {
			missing = append(missing, t.ID)
		}
	}
	if len(missing) > 0 {
		return []string{fmt.Sprintf("exit-codes.json has no command for: %s. Every check needs the command that was run and its exit code.", strings.Join(missing, ", "))}
	}
	return nil
}

// tagFindingsOf is [proof: ...] tags the builder's own commits added: a person's choice made by the builder, for the
// review panel to see.
func (v *vt) tagFindingsOf() []string {
	if v.tagFindings != nil {
		return *v.tagFindings
	}
	found := []string{}
	head := v.res.Head
	if head == "" {
		head = v.build.Head
	}
	if v.build.Baseline != "" && head != "" {
		diff, _ := gitx.At(v.work).Raw(v.c, "diff", "-U0", v.build.Baseline+".."+head)
		current := ""
		for _, line := range strings.Split(diff, "\n") {
			switch {
			case strings.HasPrefix(line, "+++ "):
				current = strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")
			case strings.HasPrefix(line, "+") && proofTagRE.MatchString(line):
				found = append(found, current+": "+cut(strings.TrimSpace(line[1:]), 200))
			}
		}
	}
	v.tagFindings = &found
	return found
}

func notProvenLine(id, kind string, u Unproven) string {
	reason := u.Reason
	if reason == "" {
		reason = "its driver reached no verdict"
	}
	s := fmt.Sprintf("%s (%s): not proven. It was not driven (%s), and no test names it.", id, kind, reason)
	if u.LastOutput != nil && *u.LastOutput != "" {
		s += " Its last output is evidence/" + *u.LastOutput + "."
	}
	return s
}

// deferredChecks is the unproven checks (none failed) owed after release: by a person's decision first, then the
// project's setting, never for an app that could not be driven at all.
func (v *vt) deferredChecks(unproven map[string]Unproven) map[string]Deferred {
	decided := v.cell.ProvenAfterRelease
	out := map[string]Deferred{}
	for _, id := range sortedKeys(unproven) {
		if e, ok := decided[id]; ok && e.By != "" && e.Reason != "" {
			d := Deferred{Route: "person", By: e.By, Reason: e.Reason}
			at, via := e.At, e.Via
			d.At, d.Via = &at, &via
			out[id] = d
		} else if v.set.mergeWithUnproven && !unproven[id].Environment {
			out[id] = Deferred{Route: "setting", Setting: "verify.merge_with_unproven",
				Reason: "The project's setting verify.merge_with_unproven lets a check that could not be proven merge, owed after release."}
		}
	}
	return out
}

func sortedKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// owedWords is each deferred check in one plain sentence.
func owedWords(deferred map[string]Deferred) []string {
	var out []string
	for _, id := range sortedKeys(deferred) {
		d := deferred[id]
		if d.Route == "person" {
			out = append(out, fmt.Sprintf("%s is owed after release: %s marked it proven after release, because: %s", id, d.By, d.Reason))
		} else {
			out = append(out, id+" is owed after release: the project's setting verify.merge_with_unproven let it through unproven.")
		}
	}
	return out
}

func (s *station) finish() verb {
	return verb{name: "finish", args: "<ticket>", summary: "give the verdict and write summary.json",
		run: func(v *vt, _ any) (any, error) { return v.finish() }}
}

func (v *vt) finish() (any, error) {
	if err := v.requireStarted(); err != nil {
		return nil, err
	}
	records := v.res.Records
	targets := v.targets()
	suite, contracts := v.res.Suite, v.res.Contracts
	var incomplete []string
	if len(v.changedFiles()) > 0 {
		incomplete = append(incomplete, "The ticket's code has uncommitted changes. A verifier never edits the ticket's code; discard them and start again.")
	}
	allUnproven := v.res.Unproven
	if allUnproven == nil {
		allUnproven = map[string]Unproven{}
	}
	unproven := map[string]Unproven{}
	for id, u := range allUnproven {
		if r, ok := records[id]; !ok || r.Result != "fail" {
			unproven[id] = u
		}
	}
	missing := []string{}
	var waiting []string
	for _, t := range targets {
		if _, ok := records[t.ID]; !ok {
			missing = append(missing, t.ID)
			if _, un := unproven[t.ID]; !un {
				waiting = append(waiting, t.ID) // a check MACH stopped trying is not waited for
			}
		}
	}
	if len(waiting) > 0 {
		incomplete = append(incomplete, "Not proven yet: "+strings.Join(waiting, ", ")+".")
	}
	byID := v.targetByID()
	for _, id := range sortedKeys(records) { // a pass MACH's own output contradicts never stands, whenever it was recorded
		r := records[id]
		if t, ok := byID[id]; ok && r.Result == "pass" && r.Kind != kindMock {
			if problem := v.passProblem(id, t.Proof); problem != "" {
				incomplete = append(incomplete, id+" is recorded as a pass, but MACH's own output says otherwise. "+problem)
			}
		}
	}
	files := v.evidenceFiles()
	var captured []string
	for _, name := range files {
		if contains(autoFiles, name) || (len(v.res.Mocks) > 0 && strings.Split(name, "/")[0] == mocksDir) ||
			(strings.Split(name, "/")[0] == checksDir && path.Base(name) == testsLog) {
			continue // MACH wrote those: no evidence of driving
		}
		captured = append(captured, name)
	}
	lacking := func(kinds []evidenceKind) []evidenceKind {
		var out []evidenceKind
		for _, k := range kinds {
			found := false
			for _, name := range captured {
				if matches(name, k.Match) {
					found = true
					break
				}
			}
			if !found {
				out = append(out, k)
			}
		}
		return out
	}
	// A screen was wanted and is missing: check again whether one can be captured here now (the browser may have
	// stopped starting during the run). When it cannot, the slice is verified without one, by the rule start uses.
	mode := v.evidenceMode()
	if mode != nil && mode.Mode == "screen" && len(lacking(v.required())) > 0 && (v.res.BrowserCheck == nil || v.res.BrowserCheck.CanCapture) {
		if check := v.screenCheck(v.c); check != nil {
			v.res.BrowserCheck = check
			mode = v.evidenceMode()
		}
	}
	if mode != nil {
		v.res.EvidenceMode = mode
		if err := v.save(); err != nil {
			return nil, err
		}
	}
	mockIncomplete, mockShown, mockFindings := v.mockVerdict()
	incomplete = append(incomplete, mockIncomplete...)
	// Nothing could be driven here (cannot-drive): there is no capture to ask for, and the verdict is never a pass.
	var missingKinds []evidenceKind
	if v.res.CannotDrive == nil {
		missingKinds = lacking(v.required())
	}
	for _, k := range missingKinds {
		incomplete = append(incomplete, fmt.Sprintf("No %s was captured (expected a file like %s).", k.Kind, strings.Join(k.Match, ", ")))
	}
	if len(missingKinds) > 0 && mode != nil && mode.Mode == "headless" {
		incomplete = append(incomplete, mode.Why+" Capture it without a screen, from outside, then run finish again. This is the verifier's own next step; "+
			"nothing goes back to the builder.")
	} else if len(missingKinds) > 0 && mode != nil && mode.Reason == "require" && v.res.BrowserCheck != nil {
		incomplete = append(incomplete, v.requireStop(v.res.BrowserCheck))
	}
	if v.res.AppType == "cli" {
		incomplete = append(incomplete, v.checkExitCodes(targets)...)
	}
	for _, id := range sortedKeys(records) {
		for _, e := range records[id].Evidence {
			if p := v.ev(e.File); !isFile(p) || sha(p) != e.SHA256 {
				incomplete = append(incomplete, fmt.Sprintf("Evidence for %s changed or disappeared after it was recorded: %s. Record it again.", id, e.File))
			}
		}
	}

	shippedFrom := map[string]Neighbour{}
	if v.res.Neighbours != nil {
		for _, n := range v.res.Neighbours.Chosen {
			shippedFrom[n.ID] = n
		}
	}
	failures := []string{}
	for _, id := range sortedRecordIDs(v, records) {
		r := records[id]
		if r.Result != "fail" {
			continue
		}
		if n, ok := shippedFrom[id]; ok && r.Kind == kindNeighbour {
			failures = append(failures, fmt.Sprintf("%s: a shipped scenario of %s (%s) no longer holds: %s", id, n.SliceID, n.Scenario, r.Note))
		} else {
			failures = append(failures, fmt.Sprintf("%s (%s): %s", id, r.Kind, r.Note))
		}
	}
	failures = append(failures, v.res.BuildFindings...)
	// A check that could not be proven may be owed after release: deferred, neither failed nor passed.
	deferred := v.deferredChecks(unproven)
	kinds := map[string]string{}
	for _, t := range targets {
		kinds[t.ID] = t.Kind
	}
	var notProven []string
	for _, id := range sortedKeys(unproven) {
		if _, d := deferred[id]; !d {
			kind := kinds[id]
			if kind == "" {
				kind = "check"
			}
			notProven = append(notProven, notProvenLine(id, kind, unproven[id]))
		}
	}
	if !suite.Passed {
		failures = append(failures, fmt.Sprintf("The test suite fails when rerun on the ticket's branch (exit code %d); see evidence/%s.", suite.ExitCode, suite.Log))
	}
	if !contracts.Valid {
		failures = append(failures, "A contract file is missing or malformed; see evidence/"+contracts.Log+".")
	}

	status := Pass
	switch {
	case len(failures) > 0:
		status = FailWithEvidence
	case len(incomplete) > 0:
		status = IncompleteEvidence
	case len(notProven) > 0:
		status = NeedsPerson
	}
	if status == IncompleteEvidence {
		code := "incomplete-evidence"
		v.t.Log().Gate("verify", "verify.finish", "refuse", &code, false, map[string]any{"problems": len(incomplete), "unproven": missing})
		return nil, refused("incomplete-evidence", "INCOMPLETE_EVIDENCE:\n- %s", strings.Join(incomplete, "\n- "))
	}
	failures = append(failures, notProven...)

	proofs := map[string]string{}
	for _, t := range targets {
		proofs[t.ID] = t.Proof
	}
	holdoutsPassed := len(missing) == 0
	checks := map[string]SummaryCheck{}
	for id, r := range records {
		if (r.Kind == kindRule || r.Kind == kindHoldout) && r.Result != "pass" {
			holdoutsPassed = false
		}
		ev := []string{}
		for _, e := range r.Evidence {
			ev = append(ev, e.File)
		}
		checks[id] = SummaryCheck{Kind: r.Kind, Result: r.Result, Note: r.Note, Evidence: ev, Proof: proofs[id]}
	}
	p := v.proof()
	sp := SummaryProof{Proof: p.Proof, Source: p.Source, Why: p.Why, Said: p.Said, At: p.At, ByTests: []string{}, Driven: []string{}, NotDriven: map[string]string{}}
	for _, t := range targets {
		if t.Proof == "tests" {
			sp.ByTests = append(sp.ByTests, t.ID)
			sp.NotDriven[t.ID] = t.ProofWhy
		} else {
			sp.Driven = append(sp.Driven, t.ID)
		}
	}
	if v.res.Proof.Source == "fallback" {
		sp.Fallback = &Fallback{Why: v.res.Proof.Why, Said: v.res.Proof.Said, At: v.res.Proof.At}
	}
	sp.TagsAddedByBuild = v.tagFindingsOf()
	tries := map[string]TryCount{}
	for id, list := range v.res.Tries {
		c := TryCount{Tries: len(list)}
		for _, t := range list {
			if t.ExitCode != 0 {
				c.Failed++
			}
		}
		tries[id] = c
	}
	var hashed []HashedFile
	for _, name := range files {
		if name != SummaryFile && name != ResultsFile {
			hashed = append(hashed, HashedFile{File: name, SHA256: sha(v.ev(name))})
		}
	}
	if hashed == nil {
		hashed = []HashedFile{}
	}
	kindsFound := map[string][]string{}
	for _, k := range v.required() {
		list := []string{}
		for _, name := range captured {
			if matches(name, k.Match) {
				list = append(list, name)
			}
		}
		kindsFound[k.Kind] = list
	}
	_, points := v.entryPoints()
	summary := &Summary{TicketID: v.t.ID, SliceID: v.cell.SliceID, AppType: v.res.AppType, Status: status, ContractValid: contracts.Valid,
		HoldoutTestsPassed: holdoutsPassed, Head: v.res.Head, ReviewLoop: v.res.ReviewLoop, Suite: suite, Checks: checks, Unproven: missing,
		Proof: sp, UnprovenChecks: allUnproven, Tries: tries, AppStartTries: v.res.RunTries, NotDrivenAtTheCap: v.res.NotDriven,
		BuildFindings: v.res.BuildFindings, TestsProof: v.res.TestsProof, SuiteReused: suite.Reused, RunRecipe: v.recipeInForce(),
		RecipeSaved: v.res.RecipeSaved, KitAdded: v.res.KitAdded, EntryPoints: points, EvidenceFiles: hashed, EvidenceKinds: kindsFound,
		ToolsAvailable: v.res.ToolsAvailable, Failures: failures, Timestamp: v.now(), Mocks: mockShown, MockFindings: mockFindings,
		EvidenceMode: mode, BrowserCheck: v.res.BrowserCheck, CannotDrive: v.res.CannotDrive}
	if summary.ToolsAvailable == nil {
		summary.ToolsAvailable = []string{}
	}
	if len(deferred) > 0 {
		summary.Deferred, summary.OwedAfterRelease = deferred, sortedKeys(deferred)
	}
	if len(mockShown) > 0 && summary.MockFindings == nil {
		summary.MockFindings = []string{}
	}
	summary.NeighbourSummary, summary.NeighbourFailures = v.neighbourSummary(records)
	said := ""
	if mode != nil && mode.Mode == "headless" {
		said = mode.Said
	}
	if len(failures) > 0 {
		lines := []string{fmt.Sprintf("# Verification findings for %s (review loop %d)", v.t.ID, v.res.ReviewLoop), "",
			"Each item is a behavior that does not match the spec. Evidence is in the ticket's evidence/ folder.", ""}
		if said != "" {
			lines = append(lines, said, "")
		}
		for i, f := range failures {
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, f))
		}
		var open []string
		for _, id := range sortedKeys(unproven) {
			if _, d := deferred[id]; !d {
				open = append(open, id)
			}
		}
		if len(open) > 0 {
			lines = append(lines, "", "## Not proven", "", fmt.Sprintf("MACH stopped driving these checks after the verifier's driver reached no verdict "+
				"%d times, and no test names them. Nothing showed them failing either. A person decides how to carry "+
				"on: for example, a test that names each one, or an entry point the driver can use.", v.set.maxTries), "")
			for _, id := range open {
				u := unproven[id]
				if u.LastOutput != nil && *u.LastOutput != "" {
					lines = append(lines, "- "+id+": last output in evidence/"+*u.LastOutput)
				} else {
					lines = append(lines, "- "+id+": no output was captured")
				}
			}
		}
		if v.res.CannotDrive != nil {
			lines = append(lines, "", "## What stopped the app being driven", "", cannotDriveWords(v.res.CannotDrive), "",
				"Nothing here says the build is wrong. A person puts right what stopped it, then has the same build verified "+
					"again: mach decide do "+v.t.ID+" verify-again. No round is used. For a check only the live platform can show, a person "+
					"may instead mark it proven after release: mach decide do "+v.t.ID+" after-release --check <ID> --reason \"<why>\".")
		}
		if len(summary.NeighbourFailures) > 0 {
			lines = append(lines, "", "## A shipped scenario no longer holds", "", neighbourFindings)
		}
		text := strings.Join(lines, "\n") + "\n"
		if err := store.WriteFile(v.ev(FindingsFile), []byte(text), 0o644); err != nil {
			return nil, err
		}
		summary.EvidenceFiles = append(summary.EvidenceFiles, HashedFile{File: FindingsFile, SHA256: sha(v.ev(FindingsFile))})
	}
	if err := store.Write(v.ev(SummaryFile), summary); err != nil {
		return nil, err
	}
	stage := work.Built
	switch status {
	case Pass:
		stage = work.Verified
	case NeedsPerson:
		stage = work.Blocked
	}
	if err := v.setCell(stage, status); err != nil {
		return nil, err
	}
	passed := 0
	for _, r := range records {
		if r.Result == "pass" {
			passed++
		}
	}
	outcome := "refuse"
	if status == Pass {
		outcome = "pass"
	}
	code := status
	log := v.t.Log()
	log.Gate("verify", "verify.verdict", outcome, &code, false, nil)
	log.Exit("verify", map[string]any{"outcome": status, "stage": string(stage), "checks_passed": passed, "checks_failed": len(records) - passed,
		"suite_passed": suite.Passed, "contracts_valid": contracts.Valid})

	out := fields{"status": status, "summary": v.ev(SummaryFile), "checks_passed": passed, "checks_failed": len(records) - passed,
		"evidence_files": len(summary.EvidenceFiles), "failures": failures, "proof": sp.Proof, "run_recipe": summary.RunRecipe.Said}
	if said != "" {
		out["evidence_mode"], out["evidence"] = "headless", said
	}
	if sp.Said != "" {
		out["proof_said"] = sp.Said
	}
	if len(unproven) > 0 {
		out["unproven"] = sortedKeys(unproven)
	}
	if len(deferred) > 0 {
		out["owed_after_release"] = owedWords(deferred)
	}
	if len(sp.NotDriven) > 0 {
		out["not_driven"] = sp.NotDriven
	}
	if len(v.res.KitAdded) > 0 {
		var kit []string
		for _, k := range v.res.KitAdded {
			kit = append(kit, fmt.Sprintf("%s (%s)", k.Name, cut(k.SHA256, 12)))
		}
		out["kit_added"] = kit
	}
	switch {
	case status == Pass:
		out["next"] = "Ready for the review station."
	case status == NeedsPerson && v.res.CannotDrive != nil:
		out["next"] = "This ticket stops for a person: the verifier could not drive the app here, and nothing showed the build failing. " +
			cannotDriveWords(v.res.CannotDrive) + " A person puts right what stopped it and has the same build verified again, with no round used: " +
			"mach decide do " + v.t.ID + " verify-again. For a check only the live platform can show, a person may instead mark it proven after " +
			"release: mach decide do " + v.t.ID + " after-release --check <ID> --reason \"<why>\"."
	case status == NeedsPerson:
		var open []string
		for _, id := range sortedKeys(unproven) {
			if _, d := deferred[id]; !d {
				open = append(open, id)
			}
		}
		out["next"] = fmt.Sprintf("This ticket stops for a person: nothing could prove %s, and nothing showed it failing. A person carries it on with "+
			"guidance: mach decide do %s carry-on, saying what the builder should add (a test that names it, or an entry point the driver can use). "+
			"For a check only the live platform can show, a person may instead mark it proven after release: mach decide do %s after-release "+
			"--check <ID> --reason \"<why>\".", strings.Join(open, ", "), v.t.ID, v.t.ID)
	default:
		out["next"] = "Return the ticket to the build station with its findings: " + v.ev(FindingsFile)
	}
	say := []string{fmt.Sprintf("%s: %s (%d passed, %d failed).", v.t.ID, status, passed, len(records)-passed)}
	for _, f := range failures {
		say = append(say, "- "+f)
	}
	say = append(say, out["next"].(string))
	return &work.Answer{Fields: out, Say: say}, nil
}

// sortedRecordIDs is the recorded checks in the order of what must be proven, then any other.
func sortedRecordIDs(v *vt, records map[string]Record) []string {
	var out []string
	for _, t := range v.targets() {
		if _, ok := records[t.ID]; ok {
			out = append(out, t.ID)
		}
	}
	for _, id := range sortedKeys(records) {
		if !contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

var _ = filepath.Join
