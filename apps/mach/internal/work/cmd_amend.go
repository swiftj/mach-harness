package work

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
)

// A question about a spec Product Studio handed over, a person's answer, and a person's decision that amends the spec
// (0.34.0). The spec's own '## Amendments' table is written here and nowhere else; the spec before and after each
// amendment is kept in the ticket's folder (amendments/<n>/before.md, after.md), so an amendment is undone exactly, by a
// new commit.

const (
	amendmentsHeading  = "Amendments"
	amendmentWordsMax  = 4000
	amendmentDiffMax   = 20000
	tableWordsMax      = 600
	tableSummaryMax    = 400
	amendUnattended    = "Inside a supervised Factory execution nobody is here to decide: a person changes a slice's scope, or undoes an amendment, with /mach decide or in the Factory Floor."
	questionUnattended = "Inside a supervised Factory execution nobody is here to decide: a person answers the question, or has it sent to the product manager, with /mach decide or in the Factory Floor."
	sliceFirst         = "(built and merged first)"
)

var (
	movedRE     = regexp.MustCompile(`^\s*([^=]+?)\s*=\s*(\S+)\s*$`)
	movableIDRE = regexp.MustCompile(`^(?:(?:FR|INV|AC)-\d{2,}|R\d+)$`)
	FieldRE     = regexp.MustCompile(`^[-*+]\s+\*\*([A-Za-z ]+):\*\*\s*(.*)$`)
	sliceAnyRE  = regexp.MustCompile(`\bSLICE-\d{3,}\b`)
	amendStages = []Stage{SpecReady, Planned, Building}
	// replanStages are the stages a person may have a ticket planned again from, or change its scope in: any from the
	// plan to a person's approval. A ticket that was verified or reviewed has those records kept with the old plan
	// (setAsideBuild) and starts fresh; once it is approved for merge, merging or merged, the change is a new ticket's.
	replanStages = []Stage{Planned, Building, Built, Verified, AwaitingHuman, Blocked}
)

func textSHA(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// tableText is a person's words made safe for one cell of a Markdown table: one line, no pipe, nothing read as a tag
// or code, bounded.
func tableText(text string, limit int) string {
	flat := strings.NewReplacer(`\`, "/", "|", "/", "<", "(", ">", ")", "`", "'").Replace(words(text))
	if len([]rune(flat)) <= limit {
		return flat
	}
	return strings.TrimRight(string([]rune(flat)[:limit-3]), " \t") + "..."
}

// SpecBase is "SLICE-009 r1": the slice and the product manager's revision an amendment is made to.
func (c *Cell) SpecBase() string {
	base := Val(c.SliceID)
	if base == "" {
		base = "The slice"
	}
	if rev := c.Product.RevisionText(); rev != "" {
		base += " r" + rev
	}
	return base
}

// SpecLabel is "SLICE-009 r1 + amendment 1": the spec as the ticket has it now.
func (c *Cell) SpecLabel() string {
	if in := c.AmendmentsInForce(); len(in) > 0 {
		return fmt.Sprintf("%s + amendment %d", c.SpecBase(), in[len(in)-1].N)
	}
	return c.SpecBase()
}

func (c *Cell) revision() jsontext.Value {
	if c.Product == nil || len(c.Product.Revision) == 0 {
		return jsontext.Value("null")
	}
	return c.Product.Revision
}

// OperatorDecisions is product.operator_decisions: notify (the default), ask, or product-manager.
func operatorDecisions(t *Ticket) string {
	cfg, err := t.Config()
	if err == nil && contains([]string{"notify", "ask", "product-manager"}, cfg.Product.OperatorDecisions) {
		return cfg.Product.OperatorDecisions
	}
	return "notify"
}

// openAmendment sets amendment_open from a person's decision. A decision already open stays part of it: both are the
// people's word, so the new one is added after it.
func openAmendment(t *Ticket, c *Cell, name, said, where string, question *string) *Decision {
	said = strings.TrimSpace(said)
	if earlier := c.AmendmentOpen; earlier != nil {
		if earlier.By != "" && earlier.By != name {
			name = earlier.By + " and " + name
		}
		if earlier.Words != "" {
			said = earlier.Words + "\n\n" + name + ", later: " + said
		}
		if question == nil {
			question = earlier.Question
		}
	}
	if question != nil {
		question = Str(Cut(*question, amendmentWordsMax))
	}
	c.AmendmentOpen = &Decision{By: name, At: t.Env.stamp(), Words: Cut(said, amendmentWordsMax), RecordedBy: recordedVia[where], Question: question}
	return c.AmendmentOpen
}

func (s *station) specQuestion() verb {
	return verb{name: "spec-question", args: "<ticket>", ticket: true, changes: true, station: "plan", gate: "plan.spec",
		summary: "record that a spec Product Studio handed over has a defect the plan cannot work around; the ticket stops for a person's answer",
		flags:   flagSet("question", "what in the spec contradicts itself or cannot be built, and what needs deciding"),
		run: func(c *cli.Call) (any, error) {
			if err := required(c, "question"); err != nil {
				return nil, err
			}
			t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			question := strings.TrimSpace(fl(c).str("question"))
			_, err = t.Update(func(cell *Cell) error {
				if cell.Stage != SpecReady {
					return stageRefusal(t.ID, cell.Stage, "A question about the spec is asked while the plan is written, when the ticket is spec-ready")
				}
				if len([]rune(question)) < 20 {
					return refusal.New("question-missing", "--question must say what in the spec contradicts itself or cannot be built, and what needs deciding.")
				}
				cell.SpecQuestion = &SpecQuestion{Text: Cut(question, 4000), At: t.Env.stamp(), Revision: cell.revision()}
				return nil
			})
			if err != nil {
				return nil, err
			}
			code := "spec-question"
			t.Log().Gate("plan", "plan.spec", "refuse", &code, false, nil)
			return answer(map[string]any{"status": "STOPPED", "ticket_id": t.ID,
				"next": "Stop: do not patch the spec or plan around it, and write nothing to the slice's issue. The question is put to the person running " +
					"the Factory: they answer it here, or have MACH post it on the slice's issue for the product manager. The plan is written again with their answer."}), nil
		}}
}

func openQuestion(c *Cell, id string) (*SpecQuestion, error) {
	if c.Stage != SpecReady || c.SpecQuestion == nil {
		return nil, refusal.Newf("no-question", "%s has no question about its spec waiting for an answer.", id)
	}
	return c.SpecQuestion, nil
}

func (s *station) specAnswer() verb {
	return verb{name: "spec-answer", args: "<ticket>", ticket: true, changes: true,
		summary: "a person's own answer to the contract engineer's question about the spec",
		flags:   viaFlags("by", "the name of the person who answers", "answer", "their answer, in their own words", "reason", "the same as --answer"),
		run: func(c *cli.Call) (any, error) {
			f := fl(c)
			said := f.str("answer")
			if said == "" {
				said = f.str("reason")
			}
			if f.str("by") == "" || said == "" {
				return nil, cli.Usagef("--by and --answer are required")
			}
			t, err := At(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			name, err := person(t.Env, f.str("by"), questionUnattended)
			if err != nil {
				return nil, err
			}
			where, err := via(f.str("via"))
			if err != nil {
				return nil, err
			}
			if !t.Started() {
				return nil, noCell(t.ID)
			}
			amends := operatorDecisions(t) != "product-manager"
			_, err = t.Update(func(cell *Cell) error {
				q, err := openQuestion(cell, t.ID)
				if err != nil {
					return err
				}
				if q.SmallChange != "" {
					return refusal.Newf("not-answerable", "%s waits because its slice is not a small change, which an answer here does not settle: the slice "+
						"is made a full slice in Product Studio (slice widen) and marked ready again.", t.ID)
				}
				answer := strings.TrimSpace(said)
				if len([]rune(answer)) < 10 {
					return refusal.New("answer-missing", "--answer must say, in the person's own words, what the contract engineer should plan.")
				}
				cell.SpecAnswers = append(cell.SpecAnswers, SpecAnswer{Question: q.Text, AskedAt: q.At, Revision: rawOrNull(q.Revision), Answer: Cut(answer, 4000),
					By: name, At: t.Env.stamp(), RecordedBy: recordedVia[where], AskedOnIssue: q.Ask})
				cell.SpecQuestion = nil
				// The person's answer is a decision about the slice, so the contract engineer may amend the spec to carry it
				// out, unless the project sends such decisions to the product manager.
				if amends {
					text := q.Text
					openAmendment(t, cell, name, answer, where, &text)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			code := "spec-answer"
			t.Log().Gate("plan", "plan.spec", "override", &code, true, nil)
			next := "The contract engineer plans the ticket with this answer; the builder and the reviewers are shown it."
			if amends {
				next = "The contract engineer amends the spec where this answer changes it (mach intent spec-amend), then plans the ticket from the amended " +
					"spec; the builder and the reviewers are shown the answer and the amendment."
			}
			return answer(map[string]any{"status": "RECORDED", "ticket_id": t.ID, "by": name, "amendment_open": amends, "next": next}), nil
		}}
}

func rawOrNull(v jsontext.Value) jsontext.Value {
	if len(v) == 0 {
		return jsontext.Value("null")
	}
	return v
}

func (s *station) specQuestionAsk() verb {
	return verb{name: "spec-question-ask", args: "<ticket>", ticket: true, changes: true,
		summary: "a person's word that the question is posted on the slice's issue for the product manager",
		flags:   viaFlags("by", "the name of the person who said so"),
		run: func(c *cli.Call) (any, error) {
			if err := required(c, "by"); err != nil {
				return nil, err
			}
			f := fl(c)
			t, err := At(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			name, err := person(t.Env, f.str("by"), questionUnattended)
			if err != nil {
				return nil, err
			}
			where, err := via(f.str("via"))
			if err != nil {
				return nil, err
			}
			if !t.Started() {
				return nil, noCell(t.ID)
			}
			cell, err := t.Update(func(cell *Cell) error {
				q, err := openQuestion(cell, t.ID)
				if err != nil {
					return err
				}
				if q.Ask != nil {
					return errUnchanged
				}
				q.Ask = &Person{By: name, At: t.Env.stamp(), RecordedBy: recordedVia[where]}
				return nil
			})
			if err == errUnchanged {
				cell, err = t.Cell()
			}
			if err != nil {
				return nil, err
			}
			return answer(map[string]any{"status": "RECORDED", "ticket_id": t.ID, "by": cell.SpecQuestion.Ask.By,
				"next": "MACH posts the question on the slice's issue. The product manager's answer comes back as a new revision of the slice."}), nil
		}}
}

func (s *station) amendOpen() verb {
	return verb{name: "amend-open", args: "<ticket>", ticket: true, changes: true, station: "plan", gate: "plan.spec",
		summary: "a person's own decision to change a Product Studio slice's scope, with no question open",
		flags:   viaFlags("by", "the name of the person who decided", "words", "their decision, in their own words"),
		run: func(c *cli.Call) (any, error) {
			if err := required(c, "by", "words"); err != nil {
				return nil, err
			}
			f := fl(c)
			t, err := At(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			name, err := person(t.Env, f.str("by"), amendUnattended)
			if err != nil {
				return nil, err
			}
			where, err := via(f.str("via"))
			if err != nil {
				return nil, err
			}
			if !t.Started() {
				return nil, noCell(t.ID)
			}
			cell, err := t.Cell()
			if err != nil {
				return nil, err
			}
			switch {
			// A person decides about any ticket's scope, a locally groomed one as much as a Product Studio slice: the
			// decision is recorded and the spec amended to it, with no return to the interview.
			case cell.FromStudio() && operatorDecisions(t) == "product-manager":
				return nil, refusal.New("decisions-to-product-manager", "This project sends decisions about a slice's scope to the product manager "+
					"(product.operator_decisions is 'product-manager' in .factory/config.json), so the spec is not amended here and nothing was changed.").
					Then("To decide in the Factory, set it to 'notify' or 'ask'.")
			case cell.SpecQuestion != nil:
				return nil, refusal.Newf("question-open", "%s has a question about its spec open.", t.ID).
					Then("Give the decision as the answer to it (mach intent spec-answer): that answer amends the spec the same way.")
			}
			said := strings.TrimSpace(f.str("words"))
			if len([]rune(said)) < 10 {
				return nil, refusal.New("words-missing", "--words must say, in the person's own words, what they decided about the slice.")
			}
			replanned, err := s.planAgain(c, t, cell, name+" decided to change the slice: "+Cut(words(said), 300), "amend-open",
				map[string]any{"by": name, "recorded_by": recordedVia[where]})
			if err != nil {
				return nil, err
			}
			var decision *Decision
			cell, err = t.Update(func(fresh *Cell) error {
				fresh.Stage, fresh.Replans, fresh.SpecCommit = cell.Stage, cell.Replans, cell.SpecCommit
				decision = openAmendment(t, fresh, name, said, where, nil)
				return nil
			})
			if err != nil {
				return nil, err
			}
			code := "amend-open"
			t.Log().Gate("plan", "plan.spec", "override", &code, true, nil)
			out := map[string]any{"status": "RECORDED", "ticket_id": t.ID, "by": decision.By, "stage": cell.Stage,
				"amendment_open": map[string]any{"by": decision.By, "at": decision.At, "recorded_by": decision.RecordedBy},
				"next":           "The contract engineer amends the spec to carry out exactly this decision (mach intent spec-amend), then plans the ticket from the amended spec."}
			if replanned != nil {
				out["replanned"] = replanned
			}
			return answer(out), nil
		}}
}

// withDependencyLines names each slice under '## Dependencies and permissions', 'External dependencies', the way a spec
// names a slice it builds on. A slice already named is left as it is; a spec with no such line is unchanged.
func withDependencyLines(text string, ids []string) string {
	if len(ids) == 0 {
		return text
	}
	lines := strings.SplitAfter(text, "\n")
	fenced, section := false, ""
	for i, line := range lines {
		bare := strings.TrimSuffix(line, "\n")
		if FenceRE.MatchString(line) {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		if m := SectionRE.FindStringSubmatch(bare); m != nil {
			section = strings.TrimSpace(m[1])
			continue
		}
		m := FieldRE.FindStringSubmatchIndex(bare)
		if section != "Dependencies and permissions" || m == nil || bare[m[2]:m[3]] != "External dependencies" {
			continue
		}
		value := strings.TrimSpace(bare[m[4]:m[5]])
		named := sliceAnyRE.FindAllString(value, -1)
		var adding []string
		for _, id := range ids {
			if !contains(named, id) {
				adding = append(adding, id+" "+sliceFirst)
			}
		}
		if len(adding) == 0 {
			return text
		}
		if value == "" || strings.HasPrefix(strings.ToLower(value), "none") {
			value = strings.Join(adding, "; ")
		} else {
			value += "; " + strings.Join(adding, "; ")
		}
		ending := ""
		if strings.HasSuffix(line, "\n") {
			ending = "\n"
		}
		lines[i] = bare[:m[4]] + value + ending
		return strings.Join(lines, "")
	}
	return text
}

// stripAmendments is the spec without its '## Amendments' section, which MACH writes.
func stripAmendments(text string) string {
	var kept []string
	skipping, fenced := false, false
	for _, line := range strings.SplitAfter(text, "\n") {
		if FenceRE.MatchString(line) {
			fenced = !fenced
		}
		if !fenced {
			if m := SectionRE.FindStringSubmatch(strings.TrimSuffix(line, "\n")); m != nil {
				skipping = strings.EqualFold(strings.TrimSpace(m[1]), amendmentsHeading)
			}
		}
		if !skipping {
			kept = append(kept, line)
		}
	}
	return strings.TrimRight(strings.Join(kept, ""), "\n") + "\n"
}

func amendmentsSection(entries []Amendment) string {
	lines := []string{"## " + amendmentsHeading, "",
		"Decisions a person made in the Factory that amended this spec, recorded by MACH. Each amends the product manager's revision named in it.", "",
		"| Amendment | Date | Decided by | Their words | What changed |", "|---|---|---|---|---|"}
	for _, e := range entries {
		when := e.DecidedAt
		if when == "" {
			when = e.At
		}
		rev := strings.Trim(string(rawOrNull(e.BaseRevision)), `"`)
		if rev == "null" {
			rev = "None"
		}
		lines = append(lines, fmt.Sprintf("| %d (r%s) | %s | %s | %s | %s |", e.N, rev, Cut(when, 10), tableText(e.By, 120),
			tableText(e.Words, tableWordsMax), tableText(e.Summary, tableSummaryMax)))
	}
	return strings.Join(lines, "\n") + "\n"
}

func withAmendments(text string, entries []Amendment) string {
	body := stripAmendments(text)
	if len(entries) == 0 {
		return body
	}
	return strings.TrimRight(body, "\n") + "\n\n" + amendmentsSection(entries)
}

func parseMoved(values []string, sliceID string) ([]Move, error) {
	var moved []Move
	for _, value := range values {
		m := movedRE.FindStringSubmatch(value)
		var ids []string
		if m != nil {
			for _, item := range strings.Split(m[1], ",") {
				if item = strings.TrimSpace(item); item != "" {
					ids = append(ids, item)
				}
			}
		}
		ok := m != nil && len(ids) > 0
		for _, id := range ids {
			ok = ok && movableIDRE.MatchString(id)
		}
		if !ok {
			return nil, refusal.Newf("moved-invalid", "--moved '%s' must name the IDs and the slice they moved to, such as 'FR-07,FR-08=SLICE-008'.", Cut(value, 80))
		}
		if !sliceIDRE.MatchString(m[2]) {
			return nil, refusal.Newf("moved-invalid", "--moved: '%s' is not a slice ID, such as SLICE-008.", Cut(m[2], 40))
		}
		if m[2] == sliceID {
			return nil, refusal.Newf("moved-invalid", "--moved: %s is this slice. IDs move to another slice; an ID dropped from this one is just removed.", m[2])
		}
		moved = append(moved, Move{IDs: ids, To: m[2], Told: jsontext.Value("null")})
	}
	return moved, nil
}

func parseDependsOn(values []string, c *Cell) ([]string, error) {
	own, record := Val(c.SliceID), c.DependsOn()
	var found []string
	for _, value := range values {
		id := strings.ToUpper(strings.TrimSpace(value))
		switch {
		case !sliceIDRE.MatchString(id):
			return nil, refusal.Newf("depends-invalid", "--depends-on: '%s' is not a slice ID, such as SLICE-004. Nothing was recorded.", Cut(value, 40))
		case id == own:
			return nil, refusal.Newf("depends-invalid", "--depends-on: %s is this slice; a slice cannot depend on itself. Nothing was recorded.", id)
		case contains(record, id):
			return nil, refusal.Newf("depends-already", "--depends-on: %s already depends on %s, and the scheduler already waits for it.", own, id).
				Then("Leave it out and run spec-amend again. Nothing was recorded.")
		}
		if !contains(found, id) {
			found = append(found, id)
		}
	}
	return found, nil
}

// finalizedText is the spec as it was finalized last: the ticket's copy, else the branch's HEAD.
func finalizedText(c cliContext, t *Ticket, cell *Cell) (string, error) {
	if text, err := os.ReadFile(t.Path("spec.md")); err == nil && textSHA(string(text)) == cell.SpecSHA256 {
		return string(text), nil
	}
	if cell.Isolation == "worktree" && cell.SpecPath != nil {
		if shown, err := gitx.At(t.Work(cell)).Run(c, "show", "HEAD:"+*cell.SpecPath); err == nil && shown.OK() && textSHA(shown.Stdout) == cell.SpecSHA256 {
			return shown.Stdout, nil
		}
	}
	return "", refusal.New("spec-before-unknown", "The spec as it was finalized last cannot be found in the ticket's folder or on its branch, so what an "+
		"amendment changes cannot be measured, and nothing was recorded.").
		Then("Put the spec back as it was, run 'mach intent finalize' on it, then make the edit and amend again.")
}

// unifiedDiff is a unified diff of two texts, line by line, bounded.
func unifiedDiff(before, after, path string, n int) string {
	a, b := strings.SplitAfter(before, "\n"), strings.SplitAfter(after, "\n")
	diff := lineDiff(a, b, "a/"+path, "b/"+path)
	if len(diff) <= amendmentDiffMax {
		return diff
	}
	return diff[:amendmentDiffMax] + fmt.Sprintf("\n... (the diff is longer than %d characters and is cut here; the whole spec before and after is kept in "+
		"the ticket's folder, amendments/%d/)\n", amendmentDiffMax, n)
}

// lineDiff is a unified diff with three lines of context, from the longest common subsequence of lines.
func lineDiff(a, b []string, from, to string) string {
	if len(a) > 0 && a[len(a)-1] == "" {
		a = a[:len(a)-1]
	}
	if len(b) > 0 && b[len(b)-1] == "" {
		b = b[:len(b)-1]
	}
	n, m := len(a), len(b)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	type op struct {
		kind byte
		text string
		ai   int
		bi   int
	}
	var ops []op
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			ops = append(ops, op{' ', a[i], i, j})
			i, j = i+1, j+1
		case i < n && (j == m || lcs[i+1][j] >= lcs[i][j+1]):
			ops = append(ops, op{'-', a[i], i, j}) // a removed line comes before the line that replaces it
			i++
		default:
			ops = append(ops, op{'+', b[j], i, j})
			j++
		}
	}
	var out strings.Builder
	for k := 0; k < len(ops); {
		if ops[k].kind == ' ' {
			k++
			continue
		}
		start := max(k-3, 0)
		end := k
		for end < len(ops) {
			if ops[end].kind != ' ' {
				end++
				continue
			}
			run := end
			for run < len(ops) && ops[run].kind == ' ' {
				run++
			}
			if run-end > 6 || run == len(ops) {
				end = min(end+3, len(ops))
				break
			}
			end = run
		}
		if out.Len() == 0 {
			fmt.Fprintf(&out, "--- %s\n+++ %s\n", from, to)
		}
		aCount, bCount := 0, 0
		for _, o := range ops[start:end] {
			if o.kind != '+' {
				aCount++
			}
			if o.kind != '-' {
				bCount++
			}
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", ops[start].ai+1, aCount, ops[start].bi+1, bCount)
		for _, o := range ops[start:end] {
			text := o.text
			if !strings.HasSuffix(text, "\n") {
				text += "\n\\ No newline at end of file\n"
			}
			out.WriteString(string(o.kind) + text)
		}
		k = end
	}
	return out.String()
}

func (s *station) specAmend() verb {
	return verb{name: "spec-amend", args: "<ticket>", ticket: true, changes: true, station: "plan", gate: "plan.spec",
		summary: "the contract engineer records the spec edit that carries out a person's open decision, checked as finalize checks it",
		flags: flagSet("summary", "what changed in the spec, in a sentence or two", "moved*", "IDs that moved to another slice, such as 'FR-07,FR-08=SLICE-008'",
			"depends-on*", "a slice the person decided this one needs built and merged first", "no-commit!", "do not commit the spec on the ticket's branch"),
		run: s.runSpecAmend}
}

func (s *station) runSpecAmend(c *cli.Call) (any, error) {
	if err := required(c, "summary"); err != nil {
		return nil, err
	}
	f := fl(c)
	t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
	if err != nil {
		return nil, err
	}
	cell, err := t.Cell()
	if err != nil {
		return nil, err
	}
	decision := cell.AmendmentOpen
	if decision == nil {
		return nil, refusal.Newf("no-decision", "Only a person's decision amends a spec, and none is open for %s, so nothing was recorded.", t.ID).
			Then("Put the spec back as it was. If the spec cannot be planned as it is, ask a question about it (mach intent spec-question) so a person decides.")
	}
	if cell.Stage != SpecReady {
		return nil, refusal.Newf("wrong-stage", "A spec is amended while the ticket is planned, at spec-ready; %s is '%s'. A person's decision (amend-open) returns it there.", t.ID, cell.Stage)
	}
	summary := words(f.str("summary"))
	if len([]rune(summary)) < 10 {
		return nil, refusal.New("summary-missing", "--summary must say in a sentence or two what changed in the spec.")
	}
	moved, err := parseMoved(f.list("moved"), Val(cell.SliceID))
	if err != nil {
		return nil, err
	}
	depends, err := parseDependsOn(f.list("depends-on"), cell)
	if err != nil {
		return nil, err
	}
	spec, err := t.resolveSpec(cell, "")
	if err != nil {
		return nil, err
	}
	var beforeModel SpecModel
	if err := store.Read(t.Path("spec.json"), &beforeModel); err != nil {
		return nil, refusal.New("spec-not-ready", "spec.json is missing: the spec was not finalized.").Then("Run 'mach intent finalize' first, then amend it.")
	}
	before, err := finalizedText(c, t, cell)
	if err != nil {
		return nil, err
	}
	typed, err := readText(spec)
	if err != nil {
		return nil, err
	}
	edited := withDependencyLines(typed, depends)
	if stripAmendments(edited) == stripAmendments(before) && len(depends) == 0 {
		return nil, refusal.New("spec-unchanged", "The spec file is unchanged, so there is nothing to amend and nothing was recorded.").
			Then("If the decision changes nothing in the spec, plan without amending: check-plan clears the open decision when it accepts the plan.")
	}
	n := 1
	for _, a := range cell.Amendments {
		n = max(n, a.N+1)
	}
	entry := Amendment{N: n, By: decision.By, At: t.Env.stamp(), DecidedAt: decision.At, Words: decision.Words, Summary: Cut(summary, 1000),
		DraftedBy: "the contract engineer", BaseRevision: cell.revision(), RecordedBy: decision.RecordedBy, Question: decision.Question,
		DependsAdded: depends, Told: jsontext.Value("null")}
	after := withAmendments(edited, append(cell.AmendmentsInForce(), entry))
	checked, problems, err := s.checkedAsFinalize(c, t, cell, spec, after, typed)
	if err != nil {
		return nil, err
	}
	afterIDs := checked.model.IDs()
	beforeIDs := beforeModel.IDs()
	for _, move := range moved {
		for _, id := range move.IDs {
			if !contains(beforeIDs, id) {
				problems = append(problems, fmt.Sprintf("--moved names %s, which the spec did not have before this amendment", id))
			} else if contains(afterIDs, id) {
				problems = append(problems, fmt.Sprintf("--moved says %s moved to %s, but the amended spec still has it: take it out of the spec", id, move.To))
			}
		}
	}
	if len(problems) > 0 {
		if now, _ := readText(spec); now != typed {
			_ = os.WriteFile(spec, []byte(typed), 0o644)
		}
		code := "amendment-invalid"
		t.Log().Gate("plan", "plan.spec", "refuse", &code, false, map[string]any{"errors": len(problems)})
		return nil, refusal.Newf("amendment-invalid", "%d problem(s): %s. Nothing was recorded: the spec file is as you edited it.", len(problems), strings.Join(problems, "; ")).
			Then("Change the edit so the spec passes, carrying out the person's decision and nothing more, and run spec-amend again.")
	}
	entry.FromSHA256, entry.ToSHA256 = textSHA(before), textSHA(after)
	entry.Diff = unifiedDiff(before, after, Val(cell.SpecPath), n)
	entry.IDsRemoved = []string{}
	for _, id := range beforeIDs {
		if !contains(afterIDs, id) {
			entry.IDsRemoved = append(entry.IDsRemoved, id)
		}
	}
	entry.IDsAdded = []string{}
	for _, id := range afterIDs {
		if !contains(beforeIDs, id) && !contains(entry.IDsAdded, id) {
			entry.IDsAdded = append(entry.IDsAdded, id)
		}
	}
	slices.Sort(entry.IDsAdded)
	entry.Moved = moved
	if entry.Moved == nil {
		entry.Moved = []Move{}
	}
	entry.EffectsAdded = []string{}
	for _, row := range effectRows(checked.model) {
		if !contains(effectRows(&beforeModel), row) {
			entry.EffectsAdded = append(entry.EffectsAdded, row)
		}
	}
	keep := t.Path("amendments", fmt.Sprint(n))
	if err := store.WriteFile(filepath.Join(keep, "before.md"), []byte(before), 0o644); err != nil {
		return nil, err
	}
	if err := store.WriteFile(filepath.Join(keep, "after.md"), []byte(after), 0o644); err != nil {
		return nil, err
	}
	commit, err := s.recordSpec(c, t, cell, after, checked, fmt.Sprintf("%s + amendment %d: %s", cell.SpecBase(), n, Cut(summary, 200)), f.bool("no-commit"))
	if err != nil {
		return nil, err
	}
	entry.Commit = commit
	cell.Amendments = append(cell.Amendments, entry)
	cell.AmendmentOpen = nil
	if err := s.writeSpecJSON(t, cell, checked); err != nil {
		return nil, err
	}
	if _, err := t.Update(func(fresh *Cell) error { *fresh = *cell; return nil }); err != nil {
		return nil, err
	}
	code := "spec-amended"
	movedCount := 0
	for _, m := range moved {
		movedCount += len(m.IDs)
	}
	t.Log().Gate("plan", "plan.spec", "pass", &code, false, map[string]any{"amendment": n, "ids_removed": len(entry.IDsRemoved), "ids_moved": movedCount,
		"effects_added": len(entry.EffectsAdded)})
	var movedOut []map[string]any
	for _, m := range moved {
		movedOut = append(movedOut, map[string]any{"ids": m.IDs, "to": m.To})
	}
	out := map[string]any{"status": "AMENDED", "ticket_id": t.ID, "slice_id": cell.SliceID, "amendment": n, "label": cell.SpecLabel(), "by": entry.By,
		"summary": entry.Summary, "commit": entry.Commit, "ids_removed": entry.IDsRemoved, "ids_added": entry.IDsAdded, "moved": movedOut,
		"effects_added": entry.EffectsAdded, "findings": checked.findings,
		"next": "Plan the ticket from the amended spec (spec.json): write plan.md and run 'mach intent check-plan'."}
	if len(depends) > 0 {
		verb := "they are"
		if len(depends) == 1 {
			verb = "it is"
		}
		out["depends_added"] = depends
		out["depends_note"] = fmt.Sprintf("%s now depends on %s: the build does not start until %s merged, and then carries on by itself.",
			Val(cell.SliceID), strings.Join(depends, ", "), verb)
	}
	return answer(out), nil
}

func effectRows(m *SpecModel) []string {
	var rows []string
	for _, r := range m.Effects {
		rows = append(rows, r.ShippedRule+" "+r.Effect)
	}
	return rows
}

func (s *station) amendUndo() verb {
	return verb{name: "amend-undo", args: "<ticket>", ticket: true, changes: true, station: "plan", gate: "plan.spec",
		summary: "a person undoes the newest amendment of the spec",
		flags:   viaFlags("by", "the name of the person who decided", "words", "why, in their own words", "no-commit!", "do not commit the spec on the ticket's branch"),
		run: func(c *cli.Call) (any, error) {
			if err := required(c, "by"); err != nil {
				return nil, err
			}
			f := fl(c)
			t, err := At(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			name, err := person(t.Env, f.str("by"), amendUnattended)
			if err != nil {
				return nil, err
			}
			where, err := via(f.str("via"))
			if err != nil {
				return nil, err
			}
			if !t.Started() {
				return nil, noCell(t.ID)
			}
			cell, err := t.Cell()
			if err != nil {
				return nil, err
			}
			amended := cell.AmendmentsInForce()
			if len(amended) == 0 {
				return nil, refusal.Newf("no-amendment", "%s's spec has no amendment in force, so there is nothing to undo and nothing was changed.", t.ID)
			}
			last := amended[len(amended)-1]
			n := last.N
			kept, err := os.ReadFile(t.Path("amendments", fmt.Sprint(n), "before.md"))
			if err != nil || textSHA(string(kept)) != last.FromSHA256 {
				return nil, refusal.Newf("before-missing", "The spec as it was before amendment %d is not kept in the ticket's folder (amendments/%d/before.md), "+
					"so it cannot be put back exactly, and nothing was changed.", n, n).Then("The change can be carried back by a new decision (mach intent amend-open).")
			}
			restored := string(kept)
			if !cell.Stage.In(amendStages...) {
				if _, err := s.planAgain(c, t, cell, "", "amend-undo", nil); err != nil {
					return nil, err
				}
			}
			spec, err := t.resolveSpec(cell, "")
			if err != nil {
				return nil, err
			}
			current, err := readText(spec)
			if err != nil {
				return nil, err
			}
			checked, problems, err := s.checkedAsFinalize(c, t, cell, spec, restored, current)
			if err != nil {
				return nil, err
			}
			if len(problems) > 0 {
				code := "amendment-undo-invalid"
				t.Log().Gate("plan", "plan.spec", "refuse", &code, false, map[string]any{"errors": len(problems)})
				return nil, refusal.Newf("amendment-undo-invalid", "The spec as it was before amendment %d no longer passes finalize's checks, so nothing was undone: %s.",
					n, strings.Join(problems, "; ")).Then("A new decision (mach intent amend-open) can amend the spec to carry the change back in a form that passes.")
			}
			if err := os.WriteFile(spec, []byte(current), 0o644); err != nil {
				return nil, err
			}
			said := Cut(words(f.str("words")), amendmentWordsMax)
			reason := fmt.Sprintf("%s undid amendment %d of the spec.", name, n)
			if said != "" {
				reason = fmt.Sprintf("%s undid amendment %d of the spec: %s", name, n, Cut(said, 300))
			}
			replanned, err := s.planAgain(c, t, cell, reason, "amend-undo", map[string]any{"by": name, "recorded_by": recordedVia[where]})
			if err != nil {
				return nil, err
			}
			if err := os.WriteFile(spec, []byte(restored), 0o644); err != nil {
				return nil, err
			}
			before := cell.DependenciesInForce()
			undone := &Undone{By: name, At: t.Env.stamp(), Words: Str(said), RecordedBy: recordedVia[where]}
			for i := range cell.Amendments {
				if cell.Amendments[i].N == n && cell.Amendments[i].Undone == nil {
					cell.Amendments[i].Undone = undone
				}
			}
			if _, err := s.recordSpec(c, t, cell, restored, checked, fmt.Sprintf("%s + amendment %d undone: by %s", cell.SpecBase(), n, tableText(name, 120)), f.bool("no-commit")); err != nil {
				return nil, err
			}
			if cell.Isolation == "worktree" {
				undone.Commit = cell.SpecCommit
			}
			if err := s.writeSpecJSON(t, cell, checked); err != nil {
				return nil, err
			}
			if _, err := t.Update(func(fresh *Cell) error { *fresh = *cell; return nil }); err != nil {
				return nil, err
			}
			code := "amend-undo"
			t.Log().Gate("plan", "plan.spec", "override", &code, true, map[string]any{"amendment": n})
			out := map[string]any{"status": "UNDONE", "ticket_id": t.ID, "amendment": n, "by": name, "label": cell.SpecLabel(), "stage": cell.Stage,
				"commit": undone.Commit, "next": "The contract engineer plans the ticket again from the spec as it is now (spec.json): plan.md, then 'mach intent check-plan'."}
			if replanned != nil {
				out["replanned"] = replanned
			}
			var gone []string
			now := cell.DependenciesInForce()
			for _, d := range before {
				still := false
				for _, x := range now {
					still = still || x.SliceID == d.SliceID
				}
				if !still && contains(last.DependsAdded, d.SliceID) {
					gone = append(gone, d.SliceID)
				}
			}
			if len(gone) > 0 {
				out["depends_removed"] = gone
				out["depends_note"] = fmt.Sprintf("%s no longer waits for %s: that dependency came from this amendment.", Val(cell.SliceID), strings.Join(gone, ", "))
			}
			return answer(out), nil
		}}
}
