package record

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/issues/rules"
	"mach/internal/scan"
)

// The block of facts: this heading, this marker line, then one fenced JSON document, as the record's last section.
// Free text elsewhere in the record cannot make the marker line: every "<" taken from the ticket is written "&lt;".
const (
	FactsHeading = "## For MACH"
	factsLimit   = 400_000 // characters of JSON read back; a larger block is not a record
)

// FactsMark is the marker line before the facts.
var FactsMark = fmt.Sprintf("<!-- mach:change-record version=%d -->", Version)

// Facts is what release qualification needs to know of the ticket, as data. Identifiers, verdicts, hashes and
// commits are kept as recorded; a title, reason or note is redacted, bounded and made inert like the prose, the same
// way on a blocker and on the exception that names it, so the two still match.
func Facts(in Input) map[string]any {
	var t text
	wordsOf := func(v V, limit int) any {
		s, ok := v.Str()
		if !ok || strings.TrimSpace(s) == "" {
			return nil
		}
		out, _ := rules.BoundText(s, limit, true)
		return Inert(out)
	}
	commit := func(s string) any {
		if IsCommit(s) {
			return s
		}
		return nil
	}
	intOrNil := func(v V) any {
		if n, ok := v.Int(); ok {
			return n
		}
		return nil
	}
	strOrNil := func(v V) any {
		if s, ok := v.Str(); ok {
			return s
		}
		return nil
	}
	info := in.Cell
	product := info.Get("product")
	summary := Load(filepath.Join(in.Root, "evidence", "summary.json"))
	decision := Load(filepath.Join(in.Root, "review", "decision.json"))

	blockers := []any{}
	if rounds := numbered(filepath.Join(in.Root, "review"), "round"); len(rounds) > 0 {
		seats, votes := votesIn(rounds[len(rounds)-1])
		for _, seat := range seats {
			vote := votes[seat]
			reviewer := vote.Get("reviewer").Text()
			if !vote.Get("reviewer").Truthy() {
				reviewer = seat
			}
			for _, f := range vote.Get("findings").Objects() {
				if f.Get("severity").S() != "blocker" || f.Get("advisory").Truthy() {
					continue // an advisory seat's blocker counts as an important note (0.52.0)
				}
				var class any
				if f.Get("class").S() == "security" {
					class = "security"
				}
				title := wordsOf(f.Get("title"), TitleLimit)
				if title == nil {
					title = ""
				}
				blockers = append(blockers, map[string]any{"round": decision.Get("round").Any(), "reviewer": wordsOf(Of(reviewer), 40),
					"rule": wordsOf(f.Get("rule"), LineLimit), "title": title, "file": wordsOf(f.Get("file"), 200), "class": class})
			}
		}
	}
	recorded := len(blockers)
	blockers = first(blockers, MaxFindings)

	checks := summary.Get("checks")
	shownChecks := map[string]any{}
	for _, key := range first(sortNatural(checks.Keys()), MaxChecks) {
		c := checks.Get(key)
		if !c.Obj() {
			continue
		}
		var result any
		if r := c.Get("result").S(); r == "pass" || r == "fail" {
			result = r
		}
		evidence := c.Get("evidence").Strings()
		sort.Strings(evidence)
		shownChecks[key] = map[string]any{"result": result, "note": wordsOf(c.Get("note"), NoteLimit), "evidence": nonNil(first(evidence, 20))}
	}
	var files []map[string]any
	for _, e := range summary.Get("evidence_files").Objects() {
		f, ok := e.Get("file").Str()
		if !ok {
			continue
		}
		var digest any
		if IsSHA256(e.Get("sha256").S()) {
			digest = e.Get("sha256").S()
		}
		files = append(files, map[string]any{"file": f, "sha256": digest})
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i]["file"].(string) < files[j]["file"].(string) })
	verification := map[string]any{"status": strOrNil(summary.Get("status")), "head": commit(summary.Get("head").S()), "checks": shownChecks,
		"checks_recorded": checks.Len(), "evidence_files": nonNil(first(files, MaxFiles*4))}
	if mode := summary.Get("evidence_mode"); mode.Get("mode").S() == "headless" {
		verification["evidence_mode"] = map[string]any{"mode": "headless", "reason": wordsOf(mode.Get("reason"), 40), "why": wordsOf(mode.Get("why"), NoteLimit)}
	}

	var human any
	if h := decision.Get("human_approval"); h.Obj() {
		human = map[string]any{"by": t.one(h.Get("by"), 80), "recorded_at": wordsOf(h.Get("recorded_at"), 40)}
	}
	exceptions := []any{}
	for _, e := range first(decision.Get("exceptions").Objects(), MaxItems) {
		title := wordsOf(e.Get("title"), TitleLimit)
		if title == nil {
			title = ""
		}
		exceptions = append(exceptions, map[string]any{"round": e.Get("round").Any(), "seat": wordsOf(e.Get("seat"), 40), "index": e.Get("index").Any(),
			"title": title, "rule": wordsOf(e.Get("rule"), LineLimit), "file": wordsOf(e.Get("file"), 200), "by": wordsOf(e.Get("by"), 80),
			"reason": wordsOf(e.Get("reason"), ReasonLimit), "recorded_at": wordsOf(e.Get("recorded_at"), 40), "head": commit(e.Get("head").S()),
			"expires": wordsOf(e.Get("expires"), 12)})
	}

	sliceID := product.Get("slice_id").Any()
	if !product.Get("slice_id").Truthy() {
		sliceID = info.Get("slice_id").Any()
	}
	contracts := info.Get("contracts").Strings()
	sort.Strings(contracts)
	var specSHA any
	if IsSHA256(in.SpecSHA256) {
		specSHA = in.SpecSHA256
	}
	facts := map[string]any{
		"version":    Version,
		"ticket_id":  in.Ticket,
		"slice_id":   sliceID,
		"revision":   intOrNil(product.Get("revision")),
		"epic_id":    product.Get("epic_id").Any(),
		"issue":      intOrNil(product.Get("issue").Get("number")),
		"depends_on": nonNil(sortNatural(product.Get("depends_on").Strings())),
		"spec":       map[string]any{"path": strOrNil(info.Get("spec_path")), "sha256": specSHA},
		"contracts":  nonNil(contracts),
		"commits": map[string]any{"approved": commit(in.Commits.Approved), "revalidated": commit(in.Commits.Revalidated),
			"base": commit(in.Commits.Base)},
		"verification": verification,
		"review": map[string]any{"outcome": strOrNil(decision.Get("outcome")), "round": decision.Get("round").Any(), "risk": strOrNil(decision.Get("risk")),
			"head": commit(decision.Get("head").S()), "blockers": intOrNil(decision.Get("blockers")),
			"human_approval_required": decision.Get("human_approval_required").True(), "human_approval": human, "exceptions": exceptions},
		"blockers":          blockers,
		"blockers_recorded": recorded,
	}
	// What the change adds and deletes by kind of file (0.52.0); null when it could not be measured.
	if in.Size != nil {
		facts["size"] = *in.Size
	} else {
		facts["size"] = nil
	}
	// A second landing of the ticket names the record of the landing a person sent back, which is never edited.
	if f := followsOf(info); f != nil && f.record != "" {
		facts["follows"] = f.record
	}
	return facts
}

func nonNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

// factsSection is the block as the record's last section: one JSON value per line, so a fence mark inside a string
// can never close the fence.
func factsSection(facts map[string]any) []string {
	data, err := json.Marshal(facts, json.Deterministic(true), jsontext.WithIndent(" "))
	if err != nil {
		data = []byte("{}")
	}
	lines := []string{FactsHeading, "", "Facts for release qualification, read by MACH from the main branch. Do not edit: a record changed after it " +
		"landed no longer counts.", "", FactsMark, "```json"}
	lines = append(lines, strings.Split(string(data), "\n")...)
	return append(lines, "```", "")
}

// ReadFacts is the facts a version 2 record carries, or nil: no block, more than one, a block that is not the record's
// last section, or JSON that is not this version's. An earlier record (version 1) has none.
func ReadFacts(text string) map[string]any {
	lines := strings.Split(text, "\n")
	mark := -1
	for i, line := range lines {
		if line == FactsMark {
			if mark >= 0 {
				return nil
			}
			mark = i
		}
	}
	if mark < 0 || len(lines) < mark+3 || lines[mark+1] != "```json" {
		return nil
	}
	start, end := mark+2, -1
	for i := start; i < len(lines); i++ {
		if lines[i] == "```" {
			end = i
			break
		}
	}
	if end < 0 {
		return nil
	}
	for _, line := range lines[end+1:] {
		if strings.TrimSpace(line) != "" {
			return nil
		}
	}
	body := strings.Join(lines[start:end], "\n")
	if len(body) > factsLimit {
		return nil
	}
	var data map[string]any
	if json.Unmarshal([]byte(body), &data) != nil {
		return nil
	}
	if v, ok := data["version"].(float64); !ok || v != Version {
		return nil
	}
	for _, key := range []string{"spec", "commits", "verification", "review"} {
		if _, ok := data[key].(map[string]any); !ok {
			return nil
		}
	}
	for _, key := range []string{"contracts", "depends_on", "blockers"} {
		if _, ok := data[key].([]any); !ok {
			return nil
		}
	}
	return data
}

// Refused is a record that cannot be written as it stands. Nothing is committed.
var Refused = errors.New("the change record cannot be written")

// SecretsIn finds what the security scan's shapes see on each line of text, for path.
type SecretsIn func(path, line string) []scan.Found

// ScanLine is the security scan's own reading of one line.
func ScanLine(path, line string) []scan.Found { found, _ := scan.InLine(path, line); return found }

// Mask masks every value the security scan's shapes find in the record, and refuses (an error wrapping Refused)
// when any is still there afterwards.
func Mask(text, path string, secrets SecretsIn) (string, error) {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		found := secrets(path, line)
		sort.SliceStable(found, func(a, b int) bool { return len(found[a].Value) > len(found[b].Value) })
		for _, f := range found {
			if f.Value != "" {
				line = strings.ReplaceAll(line, f.Value, mask)
			}
		}
		lines[i] = line
	}
	masked := strings.Join(lines, "\n")
	kinds := map[string]bool{}
	for _, line := range lines {
		for _, f := range secrets(path, line) {
			kinds[f.Kind] = true
		}
	}
	if len(kinds) > 0 {
		var names []string
		for k := range kinds {
			names = append(names, k)
		}
		sort.Strings(names)
		return "", fmt.Errorf("%w: the change record would still carry something shaped like a secret (%s) after masking, so it was not "+
			"written and nothing was merged. Look at the ticket's files for the value", Refused, strings.Join(names, ", "))
	}
	if strings.Contains(text, FactsMark) && ReadFacts(masked) == nil {
		return "", fmt.Errorf("%w: masking a likely secret left the change record's facts for MACH unreadable, so it was not written and "+
			"nothing was merged. Look at the ticket's files for the value", Refused)
	}
	return masked, nil
}
