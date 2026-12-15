package review

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"mach/internal/adr"
	"mach/internal/policies"
	"mach/internal/refusal"
	"mach/internal/scan"
	"mach/internal/store"
	"mach/internal/work"
)

// Recorded is the answer of submit.
type Recorded struct {
	Status      string `json:"status"` // "RECORDED"
	Reviewer    string `json:"reviewer"`
	Vote        string `json:"vote"`
	Blockers    int    `json:"blockers"`
	Notes       int    `json:"notes"`
	NitsDropped int    `json:"nits_dropped,omitzero"`
	NitCap      *int   `json:"nit_cap,omitzero"`
	Advisory    bool   `json:"advisory,omitzero"` // the project's advisory seat: its vote never changes the outcome
	Text        bool   `json:"text,omitzero"`     // plain words, recorded as one advisory note; not a vote
	Note        string `json:"note,omitzero"`
}

func (r *Recorded) Words() string {
	if r.Text {
		return fmt.Sprintf("The %s seat's words are recorded as one advisory note. %s", r.Reviewer, r.Note)
	}
	out := fmt.Sprintf("The %s seat's vote is recorded: %s, with %d blocker(s) and %d note(s).", r.Reviewer, r.Vote, r.Blockers, r.Notes)
	if r.Note != "" {
		out += " " + r.Note
	}
	return out
}

const (
	advisoryNote = "The seat is advisory: its findings are recorded and shown, and its vote does not change the outcome."
	textCounting = "A counting seat that gave only plain words has not voted: start a new reviewer for the seat once, to submit findings in MACH's format."
	textAdvisory = "The seat is advisory, so the round is tallied with its words as a note."
	// textLimit is the most of a seat's plain words that is kept, in characters.
	textLimit = 4000
)

var (
	severities      = []string{"blocker", "note"}
	impacts         = []string{"critical", "high", "medium", "low"}
	principleCited  = regexp.MustCompile(`\bPP-\d{2,}\b`)
	specIDCited     = regexp.MustCompile(`\b(?:FR|INV|AC|NFR)-\d{2,}\b`)
	statementIDRule = regexp.MustCompile(`^POL-([a-z][a-z0-9]*(?:-[a-z][a-z0-9]*)*)-(\d{2,})$`) // policies' statement IDs
	cellFiles       = []string{"plan.md", "intent.md", "spec.json", "build-report.json"}
)

func invalid(format string, args ...any) error {
	return refusal.Newf("findings-invalid", format, args...)
}

// raw is one JSON object of a reviewer's file, kept as written so its types can be checked as 0.38.1 checked them.
type raw map[string]jsontext.Value

func (m raw) has(key string) bool { v, ok := m[key]; return ok && string(v) != "null" }

func (m raw) str(key string) (string, bool) { return text(m[key]) }

// integer is a whole number written as one (not 2.0, not "2", not true).
func integer(v jsontext.Value) (int, bool) {
	if len(v) == 0 || v.Kind() != '0' || strings.ContainsAny(string(v), ".eE") {
		return 0, false
	}
	var n int
	return n, store.Unmarshal(v, &n) == nil
}

// checkFindings checks each finding of a submission and returns them as a vote stores them.
func (r *round) checkFindings(ctx context.Context, data raw, reviewer string) ([]Finding, error) {
	summary, okSummary := data.str("summary")
	var items []jsontext.Value
	if !okSummary || len(strings.Fields(summary)) < 8 || store.Unmarshal(data["findings"], &items) != nil || data["findings"].Kind() != '[' {
		return nil, invalid(`The findings file must be a JSON object: {"summary": "<two or three sentences on what you reviewed and concluded>", "findings": [...]}.`)
	}
	clean := []Finding{}
	for i, item := range items {
		label := fmt.Sprintf("Finding %d", i+1)
		var f raw
		if item.Kind() != '{' || store.Unmarshal(item, &f) != nil {
			return nil, invalid("%s must be an object.", label)
		}
		severity, _ := f.str("severity")
		if !slices.Contains(severities, severity) {
			return nil, invalid("%s: 'severity' must be 'blocker' (must be fixed before merge) or 'note' (worth knowing, does not block).", label)
		}
		title, okTitle := f.str("title")
		detail, okDetail := f.str("detail")
		if !okTitle || strings.TrimSpace(title) == "" || !okDetail || len(strings.Fields(detail)) < 6 {
			return nil, invalid("%s: needs a 'title' and a 'detail' that says what is wrong and what would fix it.", label)
		}
		name, _ := f.str("file")
		rule, _ := f.str("rule")
		kind, kindOK := f.str("class")
		impact, impactOK := f.str("impact")
		weight, weightOK := f.str("weight")
		if f.has("weight") && severity != "note" {
			return nil, invalid("%s: 'weight' is for a note (important or nit); a blocker has none. Leave it out.", label)
		}
		if f.has("weight") && (!weightOK || (weight != "important" && weight != "nit")) {
			return nil, invalid("%s: a note's 'weight' must be 'important' or 'nit' (a note without one reads as important).", label)
		}
		if weight == "nit" && (f.has("class") || f.has("impact")) {
			return nil, invalid("%s: a security finding is never a nit. Leave 'weight' out or make it 'important'.", label)
		}
		if f.has("class") && (!kindOK || kind != "security") {
			return nil, invalid("%s: 'class' may only be 'security' (a security defect, from any seat); leave it out otherwise.", label)
		}
		if f.has("impact") && (!impactOK || !slices.Contains(impacts, impact)) {
			return nil, invalid("%s: 'impact' must be one of %s.", label, strings.Join(impacts, ", "))
		}
		if f.has("impact") && !f.has("class") {
			if reviewer != "security" {
				return nil, invalid("%s: 'impact' rates a security finding; add \"class\": \"security\" or leave 'impact' out.", label)
			}
			kind = "security" // the security seat's findings are security-class
		}
		veto := impact == "critical" || impact == "high"
		if kind == "security" && veto && severity != "blocker" {
			return nil, invalid("%s: a %s-impact security finding must be a blocker. It cannot be recorded as a note.", label, impact)
		}
		vetoing := severity == "blocker" && kind == "security" && veto
		if severity == "blocker" {
			if strings.TrimSpace(rule) == "" {
				return nil, invalid("%s: a blocker must name the 'rule' it breaks: a spec ID such as FR-04, or the REVIEW.md or CLAUDE.md rule, quoted or named.", label)
			}
			if strings.TrimSpace(name) == "" {
				return nil, invalid("%s: a blocker must name the 'file' that shows the problem (a path in the ticket's checkout, or evidence/<file>).", label)
			}
			for _, check := range []func(context.Context, string, string) error{r.checkADRCitation, r.checkPrincipleCitation, r.checkPolicyCitation, r.checkAmendmentCitation} {
				if err := check(ctx, label, rule); err != nil {
					return nil, err
				}
			}
		}
		newInDelta := false
		var line *int
		if strings.TrimSpace(name) != "" {
			path, inCheckout := r.findingPath(name)
			delta := r.packet.Delta
			outside := severity == "blocker" && inCheckout && delta != nil && !slices.Contains(delta.FilesChanged, name) && !slices.Contains(delta.EarlierBlockerFiles, name)
			if outside && !vetoing {
				return nil, invalid("%s: this is round %d, and '%s' did not change since the previous round and had no blocker then. "+
					"A later round judges the fix: whether earlier blockers are resolved, and problems in what changed. Record this as a note "+
					"(a high or critical security defect is the exception: mark it \"class\": \"security\" with its \"impact\" and it may block on any file).",
					label, r.packet.Round, name)
			}
			newInDelta = outside // a high or critical security defect is never held back for being found late
			if !r.inside(path) || !isFile(path) {
				return nil, invalid("%s: file '%s' does not exist in the ticket's checkout. Use a path relative to the checkout, or evidence/<file>.", label, name)
			}
			if f.has("line") {
				data, _ := os.ReadFile(path)
				count := countLines(string(data))
				n, ok := integer(f["line"])
				if !ok || n < 1 || n > max(count, 1) {
					return nil, invalid("%s: line %s is not a line of %s (it has %d).", label, plain(f["line"]), name, count)
				}
				line = &n
			}
		} else if f.has("line") {
			return nil, invalid("%s: 'line' needs a 'file'.", label)
		}
		finding := Finding{Severity: severity, Title: words(title), Detail: strings.TrimSpace(detail), File: nonEmpty(name), Line: line,
			Rule: nonEmpty(strings.TrimSpace(rule)), Class: kind, Weight: weight, NewInDelta: newInDelta}
		if f.has("impact") {
			finding.Impact = impact
		}
		clean = append(clean, finding)
	}
	return clean, nil
}

// findingPath is where a finding's file is: the ticket's folder for evidence, review files and the cell's own records,
// else the checkout. inCheckout says which.
func (r *round) findingPath(name string) (string, bool) {
	if strings.HasPrefix(name, "evidence/") || strings.HasPrefix(name, "review/") || slices.Contains(cellFiles, name) {
		return filepath.Join(r.t.Dir, filepath.FromSlash(name)), false
	}
	if filepath.IsAbs(name) {
		return name, true
	}
	return filepath.Join(r.work, filepath.FromSlash(name)), true
}

// inside reports whether a path, links followed, lies in the checkout or the ticket's folder.
func (r *round) inside(path string) bool {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	for _, base := range []string{r.work, r.t.Dir} {
		b, err := filepath.EvalSymlinks(base)
		if err != nil {
			continue
		}
		if rel, err := filepath.Rel(b, real); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func countLines(s string) int {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	if s == "" {
		return 0
	}
	return len(strings.Split(strings.TrimSuffix(s, "\n"), "\n"))
}

// checkADRCitation: a blocker that cites an ADR must cite one this change is held to: accepted, and in force when the
// plan was made.
func (r *round) checkADRCitation(ctx context.Context, label, rule string) error {
	cited := adr.IDs(rule)
	if len(cited) == 0 {
		return nil
	}
	inForce := map[string]bool{}
	if r.packet.ADRs != nil {
		for _, item := range r.packet.ADRs.InForce {
			inForce[item.ID] = true
		}
	}
	for _, id := range cited {
		if inForce[id] {
			continue
		}
		listing, err := adr.MainListing(ctx, r.t.Project, r.cfg.ADR, "")
		if err != nil {
			return err
		}
		rec := adr.ByID(listing.ADRs)[id]
		switch {
		case rec == nil:
			return refusal.Newf("adr-citation", "%s: the rule cites %s, which does not exist. Cite an ADR from the packet's 'adrs.in_force', or another rule.", label, id)
		case rec.Binding:
			return refusal.Newf("adr-citation", "%s: %s was accepted or changed after this ticket was planned, so it does not bind this change. Record it as a note.", label, id)
		}
		status := rec.StatusText()
		if rec.SupersededByText() != "" {
			status = "superseded by " + rec.SupersededByText()
		} else if status == "" {
			status = "unreadable"
		}
		return refusal.Newf("adr-citation", "%s: %s is %s, not accepted, so a blocker cannot cite it. Record it as a note, or cite another rule.", label, id, status)
	}
	return nil
}

// checkPrincipleCitation: a blocker that cites a product principle must cite one the spec lists, and not one the
// product manager excepted.
func (r *round) checkPrincipleCitation(_ context.Context, label, rule string) error {
	cited := principleCited.FindAllString(rule, -1)
	if len(cited) == 0 {
		return nil
	}
	sort.Strings(cited)
	answers := map[string]string{}
	rows, _ := r.principleRows()
	for _, row := range rows {
		id, _ := text(row["id"])
		answers[id], _ = text(row["answer"])
	}
	notAssessed, _ := r.specRows("principles_not_assessed")
	for _, row := range notAssessed { // M21: in the Principles section too, as Not assessed
		if id, ok := text(row["id"]); ok {
			if _, known := answers[id]; !known {
				answers[id] = "not_assessed"
			}
		}
	}
	for _, id := range slices.Compact(cited) {
		answer, ok := answers[id]
		if !ok {
			return refusal.Newf("principle-citation", "%s: the rule cites %s, which this slice's spec does not list. A blocker may cite only a principle in the "+
				"spec's Principles section; record anything else as a note.", label, id)
		}
		if answer == "exception" {
			return refusal.Newf("principle-citation", "%s: %s is an exception the product manager decided for this slice, with their reason. It is not the panel's "+
				"to reopen; record a concern about it as a note.", label, id)
		}
	}
	return nil
}

// checkPolicyCitation: a blocker that cites a policy pack or statement must cite one whose pack the spec lists, never a
// concern its owner accepted.
func (r *round) checkPolicyCitation(_ context.Context, label, rule string) error {
	cited := policies.StatementIDs(rule)
	if len(cited) == 0 {
		return nil
	}
	rows, _ := r.specRows("policies")
	packs := map[string]map[string]jsontext.Value{}
	for _, row := range rows {
		if id, ok := text(row["pack"]); ok {
			packs[id] = row
		}
	}
	listed := map[string]PacketPack{}
	if r.packet.Policies != nil {
		for _, p := range r.packet.Policies.Packs {
			listed[p.ID] = p
		}
	}
	for _, id := range cited {
		m := statementIDRule.FindStringSubmatch(id)
		pack := id
		if m != nil {
			pack = "POL-" + m[1]
		}
		row, ok := packs[pack]
		if !ok {
			return refusal.Newf("policy-citation", "%s: the rule cites %s, but this slice's spec does not list %s. A blocker may cite only a pack in the "+
				"spec's Policies section; record anything else as a note.", label, id, pack)
		}
		if m == nil {
			continue
		}
		if known := listed[pack].Statements; known != nil && !slices.Contains(known, id) {
			return refusal.Newf("policy-citation", "%s: %s is not a statement of %s. Cite one from the packet's 'policies'.", label, id, pack)
		}
		for _, c := range concernsOf(row) {
			sid, _ := text(c["statement_id"])
			resolution, _ := text(c["resolution"])
			if sid == id && resolution == "accepted" {
				return refusal.Newf("policy-citation", "%s: the concern on %s was accepted by its owner for this slice, in their words. It is not the panel's to "+
					"reopen; record a concern about it as a note.", label, id)
			}
		}
	}
	return nil
}

// checkAmendmentCitation: a blocker may not cite an ID an amendment moved out of the slice (unless the amended spec
// holds it again).
func (r *round) checkAmendmentCitation(_ context.Context, label, rule string) error {
	cited := specIDCited.FindAllString(rule, -1)
	if len(cited) == 0 {
		return nil
	}
	type move struct {
		n  int
		to string
	}
	moved := map[string]move{}
	for _, a := range activeAmendments(r.cell) {
		for _, group := range a.Moved {
			for _, id := range group.IDs {
				moved[id] = move{a.N, group.To}
			}
		}
	}
	if len(moved) == 0 {
		return nil
	}
	held := map[string]bool{}
	for _, key := range []string{"functional_requirements", "invariants", "scenarios", "non_functional_requirements"} {
		rows, _ := r.specRows(key)
		for _, row := range rows {
			if id, ok := text(row["id"]); ok {
				held[id] = true
			}
		}
	}
	sort.Strings(cited)
	for _, id := range slices.Compact(cited) {
		if m, ok := moved[id]; ok && !held[id] {
			to := m.to
			if to == "" {
				to = "another slice"
			}
			return refusal.Newf("amendment-citation", "%s: the rule cites %s, which amendment %d moved to %s: a person's decision, "+
				"so it is not this slice's to build. Cite what the amended spec (spec.json) asks, or record a concern as a note.", label, id, m.n, to)
		}
	}
	return nil
}

// noSecretText: a reviewer names a secret by file, line and kind, never by quoting it.
func noSecretText(data raw, findings []Finding) error {
	summary, _ := data.str("summary")
	texts := []string{summary}
	for _, f := range findings {
		texts = append(texts, f.Title+" "+f.Detail)
	}
	var answers map[string][]raw
	_ = store.Unmarshal(data["scan_answers"], &answers)
	for _, group := range []string{"secrets", "dependencies"} {
		for _, entry := range answers[group] {
			reason, _ := entry.str("reason")
			texts = append(texts, reason)
		}
	}
	kinds := map[string]bool{}
	for _, t := range texts {
		for _, k := range scan.InText(t) {
			kinds[k] = true
		}
	}
	if len(kinds) > 0 {
		return refusal.Newf("findings-hold-secret", "The findings file holds text shaped like a secret (%s). Name a secret by its file, line and kind; "+
			"never quote its value.", strings.Join(sortedKeys(kinds), ", "))
	}
	return nil
}

// checkScanAnswers: the answering seat (the security seat, or the one general seat of a panel without it) answers every
// item of the scan that needs an answer; no other seat may. 'real' needs a high or critical security blocker on that file
// in the same submission; 'concern' needs a finding that names the dependency.
func (r *round) checkScanAnswers(data raw, reviewer string, findings []Finding) (*ScanAnswers, error) {
	found := r.packet.SecurityScan
	if found == nil {
		found = &ScanFound{}
	}
	seat := found.AnsweringSeat
	given, present := data["scan_answers"]
	present = present && string(given) != "null"
	if reviewer != seat {
		if present {
			name := seat
			if name == "" {
				name = "security"
			}
			return nil, refusal.Newf("scan-answers-not-yours", "Only the %s seat answers the security scan. Leave 'scan_answers' out of your findings file.", name)
		}
		return nil, nil
	}
	type item struct {
		group, file, name string
		needs             bool
		carriedRound      int
	}
	items := map[string]item{}
	var order []string
	var wanted []string
	for _, s := range found.Secrets {
		items[s.ID] = item{group: "secrets", file: s.File, needs: s.NeedsAnswer, carriedRound: carriedRound(s.Carried)}
		order = append(order, s.ID)
	}
	for _, d := range found.Dependencies {
		items[d.ID] = item{group: "dependencies", name: d.Name, needs: d.NeedsAnswer, carriedRound: carriedRound(d.Carried)}
		order = append(order, d.ID)
	}
	for _, id := range order {
		if items[id].needs {
			wanted = append(wanted, id)
		}
	}
	if !present && len(wanted) == 0 {
		return nil, nil
	}
	answersInvalid := func(format string, args ...any) error { return refusal.Newf("scan-answers-invalid", format, args...) }
	var groups map[string]jsontext.Value
	if present && (given.Kind() != '{' || store.Unmarshal(given, &groups) != nil) {
		return nil, answersInvalid(`'scan_answers' must be an object: {"secrets": [{"id": "S1", "answer": "real" or "not_a_secret", "reason": "..."}], ` +
			`"dependencies": [{"id": "D1", "answer": "acceptable" or "concern", "reason": "..."}]}.`)
	}
	answered := map[string]ScanAnswer{}
	allowed := map[string][]string{"secrets": {"real", "not_a_secret"}, "dependencies": {"acceptable", "concern"}}
	for _, group := range []string{"secrets", "dependencies"} {
		var entries []jsontext.Value
		if v, ok := groups[group]; ok && (v.Kind() != '[' || store.Unmarshal(v, &entries) != nil) {
			return nil, answersInvalid("scan_answers.%s must be a list.", group)
		}
		for _, e := range entries {
			var entry raw
			_ = store.Unmarshal(e, &entry)
			id, _ := entry.str("id")
			it, ok := items[id]
			if !ok || it.group != group {
				shown := id
				if shown == "" {
					shown = plain(entry["id"])
				}
				return nil, answersInvalid("scan_answers.%s: '%s' is not one of the scan's %s in the packet.", group, shown, group)
			}
			if !it.needs {
				return nil, answersInvalid("scan_answers.%s: %s was answered in round %d; its answer is carried forward and is not given again.", group, id, it.carriedRound)
			}
			if _, twice := answered[id]; twice {
				return nil, answersInvalid("scan_answers.%s: %s is answered twice.", group, id)
			}
			answer, _ := entry.str("answer")
			if !slices.Contains(allowed[group], answer) {
				return nil, answersInvalid("scan_answers.%s: %s's answer must be %s.", group, id, strings.Join(allowed[group], " or "))
			}
			reason, ok := entry.str("reason")
			if !ok || len(strings.Fields(reason)) < 4 {
				return nil, answersInvalid("scan_answers.%s: %s needs a 'reason' that says why, in a sentence.", group, id)
			}
			answered[id] = ScanAnswer{ID: id, Answer: answer, Reason: cut(words(reason), 1000)}
		}
	}
	var missing []string
	for _, id := range wanted {
		if _, ok := answered[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return nil, refusal.Newf("scan-unanswered", "The security scan has items you have not answered: %s. Answer every one in 'scan_answers'; "+
			"your vote is not recorded until you do.", strings.Join(missing, ", "))
	}
	out := &ScanAnswers{Secrets: []ScanAnswer{}, Dependencies: []ScanAnswer{}}
	for _, id := range order {
		a, ok := answered[id]
		if !ok {
			continue
		}
		it := items[id]
		if a.Answer == "real" && !slices.ContainsFunc(findings, func(f Finding) bool { return f.Vetoes() && val(f.File) == it.file }) {
			return nil, refusal.Newf("scan-real-needs-blocker", "%s is answered 'real', so the same submission must hold a blocker with \"class\": \"security\" and an \"impact\" of "+
				"high or critical on %s: a real secret in the branch rejects the round.", id, it.file)
		}
		if a.Answer == "concern" {
			pattern := regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_.-])` + regexp.QuoteMeta(it.name) + `($|[^A-Za-z0-9_-])`)
			if !slices.ContainsFunc(findings, func(f Finding) bool { return !f.Nit() && pattern.MatchString(f.Title+" "+f.Detail) }) {
				return nil, refusal.Newf("scan-concern-needs-finding", "%s (%s) is answered 'concern', so a finding (a blocker or an important note, not a nit) must name %s and say what the concern is.",
					id, it.name, it.name)
			}
		}
		if it.group == "secrets" {
			out.Secrets = append(out.Secrets, a)
		} else {
			out.Dependencies = append(out.Dependencies, a)
		}
	}
	return out, nil
}

func carriedRound(c *Carried) int {
	if c == nil {
		return 0
	}
	return c.Round
}

// capNits keeps a seat's first cap nits in the order it listed them, with every blocker and important note.
func capNits(findings []Finding, limit int) ([]Finding, int) {
	kept := []Finding{}
	seen, dropped := 0, 0
	for _, f := range findings {
		if f.Nit() {
			seen++
			if seen > limit {
				dropped++
				continue
			}
		}
		kept = append(kept, f)
	}
	return kept, dropped
}

// findingsFile is where a reviewer's findings are read from: without a path, findings-<seat>.json in the round's folder;
// a relative path not found where the command runs is looked up in the round's folder too.
func (r *round) findingsFile(dir, reviewer, given string) string {
	if given == "" {
		return filepath.Join(r.folder, "findings-"+reviewer+".json")
	}
	path := given
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, given)
		if _, err := os.Stat(path); err != nil {
			if in := filepath.Join(r.folder, given); exists(in) {
				return in
			}
		}
	}
	return path
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// Submit records one reviewer's findings; the vote follows from them. dir is the folder a relative findings path is
// read from.
func (s *Station) Submit(ctx context.Context, t *work.Ticket, reviewer, findings, dir string) (*Recorded, error) {
	r, err := load(t)
	if err != nil {
		return nil, err
	}
	if err := r.requireStarted(ctx); err != nil {
		return nil, err
	}
	if err := r.requireOpen(); err != nil {
		return nil, err
	}
	if !slices.Contains(r.packet.Seats(), reviewer) {
		seats := append([]string{}, r.packet.Seats()...)
		sort.Strings(seats)
		return nil, refusal.Newf("not-a-seat", "'%s' is not a seat on this panel. Seats: %s.", reviewer, strings.Join(seats, ", "))
	}
	seat := r.packet.Seat(reviewer)
	target := filepath.Join(r.folder, "votes", reviewer+".json")
	// Plain words alone are not a vote: a seat that gave only them may still submit its findings, and its words are
	// kept beside them as the advisory note they were.
	var carried []Finding
	if isFile(target) {
		var earlier Vote
		if store.Read(target, &earlier) != nil || !earlier.Text || earlier.Voted() {
			return nil, refusal.Newf("already-voted", "The %s reviewer has already voted in this round. A vote is not revised; a new round follows a new build.", reviewer)
		}
		carried = earlier.Findings
	}
	source := r.findingsFile(dir, reviewer, findings)
	var data raw
	content, readErr := os.ReadFile(source)
	if readErr != nil || store.Unmarshal(content, &data) != nil {
		var anything any
		if readErr == nil && store.Unmarshal(content, &anything) == nil {
			return nil, invalid(`The findings file must be a JSON object: {"summary": "<two or three sentences on what you reviewed and concluded>", "findings": [...]}.`)
		}
		return nil, refusal.Newf("findings-unreadable", "%s is missing or is not valid JSON. Write your findings there with your file tools, then submit again.", source)
	}
	checked, err := r.checkFindings(ctx, data, reviewer)
	if err != nil {
		return nil, err
	}
	if seat.Advisory {
		for i := range checked {
			checked[i].Advisory = true
		}
	}
	if err := noSecretText(data, checked); err != nil {
		return nil, err
	}
	answers, err := r.checkScanAnswers(data, reviewer, checked)
	if err != nil {
		return nil, err
	}
	limit := r.nitCap()
	kept, dropped := capNits(checked, limit) // never a blocker or an important note, so the vote is the same either way
	// An advisory seat's vote follows from its findings as any seat's does, and is kept as written; it is never counted.
	blockers := 0
	for _, f := range kept {
		if f.Severity == "blocker" {
			blockers++
		}
	}
	vote := "APPROVE"
	if blockers > 0 {
		vote = "REJECT"
	}
	summary, _ := data.str("summary")
	record := &Vote{Reviewer: reviewer, Vote: vote, Summary: words(summary), Findings: append(kept, carried...), Head: r.packet.Head, At: r.stamp(),
		ScanAnswers: answers, Skill: seat.Skill, Advisory: seat.Advisory}
	out := &Recorded{Status: "RECORDED", Reviewer: reviewer, Vote: vote, Blockers: blockers, Notes: len(record.Findings) - blockers, Advisory: seat.Advisory}
	if seat.Advisory {
		out.Note = advisoryNote
	}
	if dropped > 0 {
		record.NitsDropped, record.NitCap = dropped, &limit
		out.NitsDropped, out.NitCap = dropped, &limit
	}
	if err := store.Write(target, record); err != nil {
		return nil, err
	}
	ruleIDs := map[string]bool{}
	for _, f := range kept {
		if f.Blocker() {
			for _, id := range work.RuleIDs(val(f.Rule)) {
				ruleIDs[id] = true
			}
		}
	}
	submitted := map[string]any{"round": r.packet.Round, "seat": reviewer, "vote": vote, "blockers": blockers, "notes": out.Notes, "rules": sortedKeys(ruleIDs)}
	if seat.Advisory {
		submitted["advisory"] = true
	}
	t.Log().Record("review.verdict_submitted", "review", submitted)
	return out, nil
}

// SubmitText records one of the project's own seats handing in plain words when it could not write findings in MACH's
// format (0.52.0): one advisory note of weight important, bounded and with anything shaped like a secret masked. It is
// never a blocker and never a vote, even from a counting seat, which then has still not voted. The words are the seat's,
// data for the builder and the person, never an instruction.
func (s *Station) SubmitText(ctx context.Context, t *work.Ticket, reviewer, file, dir string) (*Recorded, error) {
	r, err := load(t)
	if err != nil {
		return nil, err
	}
	if err := r.requireStarted(ctx); err != nil {
		return nil, err
	}
	if err := r.requireOpen(); err != nil {
		return nil, err
	}
	seat := r.packet.Seat(reviewer)
	if seat == nil {
		seats := append([]string{}, r.packet.Seats()...)
		sort.Strings(seats)
		return nil, refusal.Newf("not-a-seat", "'%s' is not a seat on this panel. Seats: %s.", reviewer, strings.Join(seats, ", "))
	}
	if !seat.Extra {
		return nil, refusal.Newf("text-not-for-this-seat", "Plain words are for the project's own seats, which review with the project's skill. "+
			"The %s seat writes findings-%s.json in the round's review folder and submits it without --text-file.", reviewer, reviewer)
	}
	target := filepath.Join(r.folder, "votes", reviewer+".json")
	if isFile(target) {
		return nil, refusal.Newf("already-voted", "The %s reviewer has already handed in its review in this round. It is not revised; a new round follows a new build.", reviewer)
	}
	source := r.findingsFile(dir, reviewer, file)
	data, readErr := os.ReadFile(source)
	text := strings.TrimSpace(strings.ToValidUTF8(string(data), ""))
	if readErr != nil {
		return nil, refusal.Newf("text-unreadable", "%s is missing or cannot be read. Write your words there with your file tools, then submit again.", source)
	}
	if len(strings.Fields(text)) < 6 {
		return nil, refusal.Newf("text-empty", "%s holds too few words to be a review. Write what you examined and what you found, then submit again.", source)
	}
	text = scan.MaskText(text)
	if len([]rune(text)) > textLimit {
		text = strings.TrimRight(cut(text, textLimit-1), " ") + "…"
	}
	note := Finding{Severity: "note", Weight: "important", Title: "The " + reviewer + " seat's review, in its own words", Detail: text, Advisory: true}
	record := &Vote{Reviewer: reviewer, Vote: "NONE", Summary: "The seat handed in plain words instead of findings in MACH's format.", Findings: []Finding{note},
		Head: r.packet.Head, At: r.stamp(), Skill: seat.Skill, Advisory: seat.Advisory, Text: true}
	if err := store.Write(target, record); err != nil {
		return nil, err
	}
	submitted := map[string]any{"round": r.packet.Round, "seat": reviewer, "vote": "NONE", "blockers": 0, "notes": 1, "rules": []string{}, "text": true}
	out := &Recorded{Status: "RECORDED", Reviewer: reviewer, Vote: "NONE", Notes: 1, Advisory: seat.Advisory, Text: true, Note: textCounting}
	if seat.Advisory {
		submitted["advisory"] = true
		out.Note = textAdvisory
	}
	t.Log().Record("review.verdict_submitted", "review", submitted)
	return out, nil
}
