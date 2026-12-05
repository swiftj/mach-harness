// Package brief is what a builder reads before building: the ADRs a ticket is held to, and the build brief
// (build-brief.md), one short file per ticket that every builder of the ticket (the ticket's, each lane's, each
// revision's) reads once instead of every ADR, the whole plan and every contract; and, for one task, the ADRs it falls
// under and the spec text its IDs name.
//
// The brief is written from the ticket's own files and never decides anything: the ADR copies in adrs/, plan.md, the
// contracts and spec.json stay the authority, and every gate is as it was. It holds no time of day, so the same inputs
// give the same file: it is written again only when what it says changes.
package brief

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

	"mach/internal/adr"
	"mach/internal/station/build/core"
	"mach/internal/store"
)

// File is the brief's name in the ticket's folder.
const File = "build-brief.md"

const (
	adrLines     = 12 // lines of one ADR's decision in the brief, fewer when the ticket has many ADRs
	adrChars     = 1200
	TaskLines    = 4 // lines of one ADR's decision in next's adrs_for_task
	taskChars    = 500
	sectionLines = 20 // the plan's Engineering decisions
	maxContracts = 15
)

// Rules are what a builder most often needs, said at the end of every brief.
var Rules = []string{
	"Test first: a [test] task writes only the test, and `" + core.Cmd + " red` must see it fail before any code is written.",
	"Do one task's worth: never write a later task's tests or code early.",
	"A committed test is frozen: if it fails, the code is wrong.",
	"Change only the files `" + core.Cmd + " next` names for the task.",
	"The station makes every commit: never commit, stage, stash or switch branches yourself.",
	"One plain `" + core.Cmd + "` command per call; never run the project's whole test command yourself: `" + core.Cmd + " try` runs a task's tests alone.",
	"Every ADR in this brief binds exactly as its file says, and no override covers one. Never change a file in the ADR folder.",
	"Never commit a credential: read a real one at run time, and build a fake one in a test at run time.",
	"The spec is the truth: assert its exact messages. If it or the plan cannot be followed, stop and report a spec or plan defect.",
}

// InForce is what the builder is held to: the accepted ADRs the plan was made under that apply to it, each with the copy
// of its text kept in the ticket's folder, the exceptions a person recorded, and this ticket's own proposals. There is
// no override for them.
type InForce struct {
	Apply      []Applied  `json:"apply"`
	Exceptions []Excepted `json:"exceptions"`
	Proposed   []Proposal `json:"proposed"`
	Note       string     `json:"note"`
}

// Applied is one ADR in force: Read is the full path of its copy in the ticket's folder, nil when none was kept.
type Applied struct {
	ID     string  `json:"id"`
	Title  string  `json:"title"`
	Read   *string `json:"read"`
	File   string  `json:"file"`
	Digest string  `json:"digest"`
}

// Excepted is a person's exception to one ADR for this ticket.
type Excepted struct {
	ADR    string `json:"adr"`
	By     string `json:"by"`
	Reason string `json:"reason"`
	At     string `json:"at"`
}

// Proposal is an ADR this ticket proposed.
type Proposal struct {
	ID    string `json:"id"`
	File  string `json:"file"`
	Title string `json:"title"`
}

// ADRsInForce is what the builder is held to. 0.38.1: build.py adrs_in_force.
func ADRsInForce(b *core.Build) InForce {
	out := InForce{Apply: []Applied{}, Exceptions: []Excepted{}, Proposed: []Proposal{},
		Note: adr.DataNote + " No gate override covers an ADR, and no task changes an ADR file."}
	if planned := b.Info.ADRs; planned != nil {
		for _, item := range planned.PlannedUnder {
			if !slices.Contains(planned.Applied, item.ID) && item.Origin != "ticket" {
				continue
			}
			a := Applied{ID: item.ID, Title: item.Title, File: item.File, Digest: item.Digest}
			if item.Copy != "" {
				read := filepath.Join(b.Root(), item.Copy)
				a.Read = &read
			}
			out.Apply = append(out.Apply, a)
		}
		for _, item := range planned.Proposed {
			out.Proposed = append(out.Proposed, Proposal{ID: item.ID, File: item.File, Title: item.Title})
		}
	}
	for _, e := range b.Info.ADRExceptions {
		out.Exceptions = append(out.Exceptions, Excepted{ADR: e.ADR, By: e.By, Reason: e.Reason, At: e.At})
	}
	return out
}

// BoundedLines is at most lines lines and chars characters of text, made inert (adr.Bounded), with rest said where it
// was cut. 0.38.1: build.py bounded_lines.
func BoundedLines(text string, lines, chars int, rest string) string {
	clean := strings.Trim(adr.Bounded(text, 1_000_000), "\n")
	kept := strings.Split(clean, "\n")
	cut := len(kept) > lines || len([]rune(clean)) > chars
	shown := strings.Join(kept[:min(lines, len(kept))], "\n")
	if r := []rune(shown); len(r) > chars {
		shown = string(r[:chars])
	}
	shown = strings.TrimRight(shown, " \t\n\r\f\v")
	if cut {
		shown += "\n[cut here; " + rest + "]"
	}
	return shown
}

var backticksRE = regexp.MustCompile("`+")

// DataFence is a fence no run of backticks in text can close. 0.38.1: build.py data_fence.
func DataFence(text string) string {
	longest := 0
	for _, run := range backticksRE.FindAllString(text, -1) {
		longest = max(longest, len(run))
	}
	return strings.Repeat("`", max(3, longest+1))
}

// ADRRecord is one ADR the brief shows, read from the copy kept in the ticket's folder.
type ADRRecord struct {
	ID        string
	Title     string
	File      string   // its path in the repository
	Copy      string   // its copy, relative to the ticket's folder when it is there; "" when none was kept
	AppliesTo []string // as the copy's header says; ["all"] when it cannot be read
	// Decision is its '## Decision Outcome' (with the points settled with the engineer); "" when the copy has no such
	// section or cannot be read.
	Decision string
}

// where is how the brief names the ADR's full text.
func (r ADRRecord) where() string {
	if r.Copy != "" {
		return r.Copy
	}
	return r.File
}

// ADRRecords are the ADRs the brief shows (those ADRsInForce applies), each read from its copy. A copy that cannot be
// read is shown by its file. 0.38.1: build.py brief_adr_records.
func ADRRecords(b *core.Build) []ADRRecord {
	var found []ADRRecord
	for _, item := range ADRsInForce(b).Apply {
		text := ""
		if item.Read != nil {
			if data, err := os.ReadFile(*item.Read); err == nil {
				text = string(data)
			}
		}
		r := ADRRecord{ID: item.ID, File: item.File, AppliesTo: []string{"all"}}
		parsedTitle := ""
		if text != "" {
			parsed := adr.Parse(text, item.File)
			if len(parsed.AppliesTo) > 0 {
				r.AppliesTo = parsed.AppliesTo
			}
			parsedTitle = parsed.TitleText()
			if parts, err := adr.DecisionPartsOf(text); err == nil {
				r.Decision = parts.Decision
				if len(parts.Settled) > 0 {
					points := make([]string, len(parts.Settled))
					for i, p := range parts.Settled {
						points[i] = "- " + p
					}
					r.Decision += "\n" + adr.SettledMark + "\n" + strings.Join(points, "\n")
				}
			}
		}
		title := item.Title
		if title == "" {
			title = parsedTitle
		}
		r.Title = adr.Bounded(title, 200)
		if item.Read != nil {
			r.Copy = *item.Read
			if rel, err := filepath.Rel(b.Root(), *item.Read); err == nil && !strings.HasPrefix(rel, "..") {
				r.Copy = filepath.ToSlash(rel)
			}
		}
		found = append(found, r)
	}
	return found
}

var (
	headingRE = regexp.MustCompile(`(?m)^##\s`)
	commentRE = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// PlanSection is the text under the plan's `## <heading>` (its name in any letter case) up to the next `## ` heading,
// without HTML comments, trimmed; "" when the plan has no such section. 0.38.1: build.py plan_section.
func PlanSection(text, heading string) string {
	head := regexp.MustCompile(`(?mi)^##\s+` + regexp.QuoteMeta(heading) + `[ \t\r\f\v]*$`)
	at := head.FindStringIndex(text)
	if at == nil {
		return ""
	}
	body := text[at[1]:]
	if next := headingRE.FindStringIndex(body); next != nil {
		body = body[:next[0]]
	}
	return strings.TrimSpace(commentRE.ReplaceAllString(body, ""))
}

// Contract is one contract the plan lists, with its one line from the plan's '## Contracts' section.
type Contract struct {
	Name string `json:"name"`
	Line string `json:"line"`
}

// Contracts are the ticket's contracts (at most 15), each with what the plan says of it. 0.38.1: build.py
// brief_contracts.
func Contracts(b *core.Build, plan string) []Contract {
	lines := strings.Split(PlanSection(plan, "Contracts"), "\n")
	var out []Contract
	names := b.Info.Contracts
	for _, name := range names[:min(len(names), maxContracts)] {
		said := ""
		quoted := "`" + name + "`"
		for _, line := range lines {
			if strings.Contains(line, quoted) {
				_, after, _ := strings.Cut(line, quoted)
				said = strings.TrimSpace(strings.TrimLeft(after, " :"))
				break
			}
		}
		said = cutRunes(strings.Join(strings.Fields(said), " "), 200)
		if said == "" {
			said = "(the plan gives no line for it)"
		}
		out = append(out, Contract{Name: name, Line: said})
	}
	return out
}

// ExceptionWords is a person's exception to one ADR for this ticket, with their reason in their words (as data).
// 0.38.1: build.py exception_words.
func ExceptionWords(id string, e adr.Exception) string {
	reason := strings.Join(strings.Fields(adr.Bounded(e.Reason, 300)), " ")
	by := strings.Join(strings.Fields(adr.Bounded(e.By, 80)), " ")
	return fmt.Sprintf("Exception to %s for this ticket, recorded by %s. Their reason: \"%s\" It allows a departure only as far as that reason says.", id, by, reason)
}

// ticketRecord is the ticket's build.json, whichever view b is.
func ticketRecord(b *core.Build) *core.Record {
	if b.Parent != nil {
		return b.Parent.Record
	}
	return b.Record
}

// Render is the brief's text, and the IDs of the ADRs it shows. 0.38.1: build.py render_brief.
func Render(b *core.Build) (string, []string, error) {
	plan := ""
	if data, err := os.ReadFile(b.File("plan.md")); err == nil {
		plan = string(data)
	} else if !os.IsNotExist(err) {
		return "", nil, fmt.Errorf("reading plan.md: %w", err)
	}
	var spec struct {
		Title string `json:"title"`
	}
	_, _ = store.ReadOr(b.File("spec.json"), &spec) // a spec that cannot be read gives no title
	records := ADRRecords(b)
	type pending struct {
		id string
		e  adr.Exception
	}
	var exceptions []pending // one per ADR, the last recorded, in the order first recorded
	for _, e := range b.Info.ADRExceptions {
		if i := slices.IndexFunc(exceptions, func(p pending) bool { return p.id == e.ADR }); i >= 0 {
			exceptions[i].e = e
		} else {
			exceptions = append(exceptions, pending{e.ADR, e})
		}
	}
	per := max(3, min(adrLines, 72/max(1, len(records))))
	titled := spec.Title
	if titled == "" && b.Info.SliceID != nil {
		titled = *b.Info.SliceID
	}
	title := cutRunes(strings.Join(strings.Fields(titled), " "), 120)
	first := "# Build brief: " + b.ID
	if title != "" {
		first += " (" + title + ")"
	}
	out := []string{first, "",
		"MACH's build station wrote this from the ticket's own files, as a reading aid. It is not the authority: plan.md, spec.json, " +
			"the contracts and the ADR copies in adrs/ are, and every gate holds as before. Every ADR below binds exactly as its file says. " +
			"Read it once at the start; read a full ADR, a contract or a plan section only when the task in hand needs it.", "",
		"## Architecture decisions in force", ""}
	if len(records) == 0 {
		out = append(out, "None: the plan was made under no ADR that applies to it.", "")
	} else {
		out = append(out, adr.DataNote+" Each decision below is fenced as data.", "")
	}
	for _, r := range records {
		out = append(out, fmt.Sprintf("### %s: %s", r.ID, r.Title), fmt.Sprintf("Applies to: %s. Full text: %s.", strings.Join(r.AppliesTo, ", "), r.where()))
		if r.Decision != "" {
			shown := BoundedLines(r.Decision, per, adrChars, "read "+r.where()+" for the rest")
			fence := DataFence(shown)
			out = append(out, fence+"text", shown, fence)
		} else {
			out = append(out, "Its decision could not be read as a '## Decision Outcome' section: read "+r.where()+".")
		}
		if i := slices.IndexFunc(exceptions, func(p pending) bool { return p.id == r.ID }); i >= 0 {
			out = append(out, ExceptionWords(r.ID, exceptions[i].e))
			exceptions = slices.Delete(exceptions, i, i+1)
		}
		out = append(out, "")
	}
	for _, p := range exceptions {
		out = append(out, ExceptionWords(p.id, p.e), "")
	}
	decisions := "None recorded in plan.md."
	if said := PlanSection(plan, "Engineering decisions"); said != "" {
		decisions = BoundedLines(said, sectionLines, 3000, "read plan.md for the rest")
	}
	out = append(out, "## The plan's engineering decisions", "", decisions, "", "## Contracts", "")
	contracts := Contracts(b, plan)
	if len(contracts) == 0 {
		out = append(out, "None: the plan lists no contract.")
	}
	for _, c := range contracts {
		out = append(out, fmt.Sprintf("- `%s`: %s", c.Name, c.Line))
	}
	if more := len(b.Info.Contracts) - len(contracts); more > 0 {
		out = append(out, fmt.Sprintf("- and %d more: see the plan's Contracts section.", more))
	}
	out = append(out, "")
	rec := ticketRecord(b)
	out = append(out, "## Commands", "")
	if c := text(rec.TestCmd); c != "" {
		out = append(out, "- Tests: `"+c+"` (the station runs it; never run it yourself).")
	} else {
		out = append(out, "- Tests: no test command is recorded yet.")
	}
	out = append(out, fmt.Sprintf("- One task's tests alone: `%s try %s <task>` (in a lane, add `--lane <L>`); it records nothing.", b.Command(), b.ID))
	if c := text(rec.LintCmd); c != "" {
		out = append(out, "- Lint: `"+c+"`.")
	} else {
		out = append(out, "- Lint: none recorded.")
	}
	if c := text(rec.FormatCmd); c != "" {
		out = append(out, fmt.Sprintf("- Format: `%s` (`%s format %s <task>`).", c, b.Command(), b.ID))
	}
	out = append(out, fmt.Sprintf("- Each task: `%s next %s` names it, its files and its spec text; complete it with the step it names.", b.Command(), b.ID), "",
		"## Rules a builder most often needs", "")
	for _, rule := range Rules {
		out = append(out, "- "+rule)
	}
	ids := make([]string, len(records))
	for i, r := range records {
		ids[i] = r.ID
	}
	return strings.TrimRight(strings.Join(out, "\n"), " \t\n\r\f\v") + "\n", ids, nil
}

// Ensure writes build-brief.md when what it says has changed (or it is missing), and sets the record's brief (the
// caller saves). Unchanged inputs leave the file and the record as they were. A brief that cannot be written never stops
// a build: it is a reading aid, so nil is returned and the builder reads the files themselves. previous is the brief
// recorded before (a start that begins the record again keeps it); nil reads the record's. 0.38.1: build.py
// ensure_brief.
func Ensure(b *core.Build, previous *core.Brief) *core.Brief {
	rec := ticketRecord(b)
	text, ids, err := Render(b)
	if err != nil {
		return nil
	}
	sum := sha256.Sum256([]byte(text))
	digest := hex.EncodeToString(sum[:])
	path := b.File(File)
	earlier := previous
	if earlier == nil {
		earlier = rec.Brief
	}
	onDisk := ""
	if data, err := os.ReadFile(path); err == nil {
		s := sha256.Sum256(data)
		onDisk = hex.EncodeToString(s[:])
	}
	if earlier != nil && earlier.SHA256 == digest && onDisk == digest {
		rec.Brief = earlier
		return earlier
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return nil
	}
	if ids == nil {
		ids = []string{}
	}
	rec.Brief = &core.Brief{Path: File, SHA256: digest, At: b.Stamp(), ADRs: ids}
	return rec.Brief
}

// Refresh writes the brief again if what it says changed since (an ADR accepted on the branch mid-build, say), and
// saves build.json when its record changed (under the lanes' lock when the build has lanes). It is the ticket's brief:
// a lane's view refreshes the ticket's. 0.38.1: build.py refresh_brief.
func Refresh(b *core.Build) (*core.Brief, error) {
	ticket := b
	if b.Parent != nil {
		ticket = b.Parent
	}
	before := ticket.Record.Brief
	var record *core.Brief
	save := func() error {
		record = Ensure(ticket, nil)
		if record != nil && !sameBrief(record, before) {
			return ticket.Save()
		}
		return nil
	}
	if ticket.Record.Lanes != nil {
		return record, ticket.WithLanesLock(false, save)
	}
	return record, save()
}

func sameBrief(a, b *core.Brief) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Path == b.Path && a.SHA256 == b.SHA256 && a.At == b.At && slices.Equal(a.ADRs, b.ADRs)
}

// Path is the brief's full path when it exists, else "". 0.38.1: build.py brief_path.
func Path(b *core.Build) string {
	path := b.File(File)
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return path
	}
	return ""
}

// TaskADR is one ADR a task falls under, with its decision bounded to a few lines.
type TaskADR struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Decision string `json:"decision"`
}

// ForTask are the brief's ADRs this task falls under, by the adr package's own selection: those whose path globs cover
// a file the task may change, and those that apply by topic, app type or to all. A task that names no file may change
// any, so every ADR applies. 0.38.1: build.py adrs_for_task.
func ForTask(b *core.Build, task *core.Task) []TaskADR {
	records := ADRRecords(b)
	if len(task.Files) > 0 {
		var candidates []*adr.Record
		for _, r := range records {
			id := r.ID
			candidates = append(candidates, &adr.Record{ID: &id, File: r.File, AppliesTo: r.AppliesTo, Binding: true})
		}
		appType := ""
		if b.Info.AppType != nil {
			appType = *b.Info.AppType
		}
		chosen := map[string]bool{}
		for _, r := range adr.Select(candidates, adr.Selection{Files: task.Files, AppType: appType, Topics: adr.TicketTopics(b.Root())}) {
			chosen[*r.ID] = true
		}
		records = slices.DeleteFunc(records, func(r ADRRecord) bool { return !chosen[r.ID] })
	}
	out := []TaskADR{}
	for _, r := range records {
		decision := "Read " + r.where() + "."
		if r.Decision != "" {
			decision = BoundedLines(r.Decision, TaskLines, taskChars, "read "+r.where()+" for the rest")
		}
		out = append(out, TaskADR{ID: r.ID, Title: r.Title, Decision: decision})
	}
	return out
}

// Excerpt is the part of spec.json a task's IDs name: its requirements and invariants, its scenarios, and the
// decision-matrix rules that cover them (counted, not copied: the cases stay in spec.json).
type Excerpt struct {
	Requirements []jsontext.Value `json:"requirements"`
	Scenarios    []jsontext.Value `json:"scenarios"`
	Matrix       *Matrix          `json:"matrix,omitzero"`
}

// Matrix names the decision-matrix rules that cover a task's IDs, and how many cases they have.
type Matrix struct {
	Rules []string `json:"rules"`
	Cases int      `json:"cases"`
	Read  string   `json:"read"`
}

// SpecExcerpt is the requirements, scenarios and decision-matrix rules of spec.json the IDs name, each entry as the
// spec writes it. A spec that cannot be read gives an empty excerpt. 0.38.1: build.py spec_excerpt.
func SpecExcerpt(b *core.Build, ids []string) Excerpt {
	var spec struct {
		Invariants   []jsontext.Value `json:"invariants"`
		Requirements []jsontext.Value `json:"functional_requirements"`
		Scenarios    []jsontext.Value `json:"scenarios"`
		Matrix       struct {
			Rules []struct {
				ID     string   `json:"id"`
				Covers []string `json:"covers"`
			} `json:"rules"`
			Cases []struct {
				Rule string `json:"rule"`
			} `json:"cases"`
		} `json:"decision_matrix"`
	}
	_, _ = store.ReadOr(b.File("spec.json"), &spec)
	wanted := func(raw jsontext.Value) bool {
		var e struct {
			ID string `json:"id"`
		}
		return store.Unmarshal(raw, &e) == nil && e.ID != "" && slices.Contains(ids, e.ID)
	}
	out := Excerpt{Requirements: []jsontext.Value{}, Scenarios: []jsontext.Value{}}
	for _, e := range append(append([]jsontext.Value{}, spec.Invariants...), spec.Requirements...) {
		if wanted(e) {
			out.Requirements = append(out.Requirements, e)
		}
	}
	for _, s := range spec.Scenarios {
		if wanted(s) {
			out.Scenarios = append(out.Scenarios, s)
		}
	}
	var rules []string
	for _, r := range spec.Matrix.Rules {
		if slices.ContainsFunc(r.Covers, func(id string) bool { return slices.Contains(ids, id) }) {
			rules = append(rules, r.ID)
		}
	}
	if len(rules) > 0 {
		cases := 0
		for _, c := range spec.Matrix.Cases {
			if slices.Contains(rules, c.Rule) {
				cases++
			}
		}
		out.Matrix = &Matrix{Rules: rules, Cases: cases, Read: "decision_matrix.cases in spec.json"}
	}
	return out
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
