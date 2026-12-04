package adr

import (
	"encoding/json/v2"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"mach/internal/config"
)

// The architecture overview: one Markdown map of the accepted and proposed ADRs, for people,
// docs/architecture/overview.md by default (adr.overview moves it). The ADRs are the authority; no station reads the
// overview and no plan is checked against it. It is written with a marker naming the ADRs (ID and digest) it was
// written from, so a later run can say whether it is behind.

const (
	DefaultOverview   = "docs/architecture/overview.md"
	overviewAuthority = "The accepted architecture decisions (ADRs) in %s are the authority. This document is a map of them: " +
		"where the two differ, the ADR is right."
)

// PartsKinds and DataFlowKinds are the diagram kinds the overview's two pictures may be.
var (
	PartsKinds    = []string{"flowchart", "graph"}
	DataFlowKinds = []string{"sequenceDiagram", "flowchart", "graph"}
)

var markerRE = regexp.MustCompile(`(?m)^<!-- mach:overview written-from:((?: ADR-\d{4}@[0-9a-f]{16})*) -->$`)

// OverviewOf is where the overview goes, relative to the repository root, and a problem when adr.overview cannot be
// used: like adr.dir, a path inside the repository, outside .factory and the ADR folder, ending in .md. The setting
// is not one config knows by name, so it is read from what config keeps of the adr section.
func OverviewOf(c config.ADR) (string, string) {
	raw, ok := c.Rest["overview"]
	if !ok {
		return DefaultOverview, ""
	}
	var value string
	isText := json.Unmarshal(raw, &value) == nil
	text := strings.TrimSpace(value)
	var parts []string
	if text != "" {
		parts = strings.Split(text, "/")
	}
	folder, _ := FolderOf(c)
	if !isText || text == "" || strings.HasPrefix(text, "/") || strings.HasPrefix(text, "~") || strings.ContainsAny(text, `\:`) ||
		slices.ContainsFunc(parts, func(p string) bool { return p == "" || p == "." || p == ".." }) || parts[0] == ".factory" ||
		!strings.HasSuffix(text, ".md") || InFolder(text, folder) {
		shown := string(raw)
		if isText {
			shown = fmt.Sprintf("%q", value)
		}
		return DefaultOverview, fmt.Sprintf("adr.overview in .factory/config.json (%s) is not a Markdown file inside the repository "+
			"and outside the ADR folder, such as %s; nothing is written until it is fixed.", cut(shown, 80), DefaultOverview)
	}
	return text, ""
}

// OverviewRecords are the ADRs an overview maps: every accepted and proposed one with an ID, in ID order.
func OverviewRecords(records []*Record) []*Record {
	var out []*Record
	for _, r := range records {
		if s := r.StatusText(); r.ID != nil && (s == "accepted" || s == "proposed") {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b *Record) int { return strings.Compare(*a.ID, *b.ID) })
	return out
}

// OverviewMarker is the line naming the ADRs an overview was written from.
func OverviewMarker(records []*Record) string {
	var b strings.Builder
	b.WriteString("<!-- mach:overview written-from:")
	for _, r := range records {
		fmt.Fprintf(&b, " %s@%s", r.IDText(), r.Digest[:16])
	}
	b.WriteString(" -->")
	return b.String()
}

// OverviewChange is one ADR added, changed or gone since the overview was written.
type OverviewChange struct {
	ID     string `json:"id"`
	Change string `json:"change"`
}

// Behind is whether an existing overview is behind the ADRs.
type Behind struct {
	Exists  bool             `json:"exists"`
	Behind  bool             `json:"behind"`
	Changes []OverviewChange `json:"changes"`
	Problem *string          `json:"problem"`
}

// OverviewBehind judges, from its marker, whether an overview is behind the ADRs: one accepted, superseded, changed
// or added since it was written. exists is false when there is no overview yet.
func OverviewBehind(text string, exists bool, records []*Record) Behind {
	if !exists {
		return Behind{Changes: []OverviewChange{}}
	}
	found := markerRE.FindAllStringSubmatch(text, -1)
	if len(found) != 1 {
		return Behind{Exists: true, Behind: true, Changes: []OverviewChange{},
			Problem: ptr("it has no single marker MACH wrote, so what it was written from is unknown")}
	}
	written := map[string]string{}
	var writtenOrder []string
	for _, item := range strings.Fields(found[0][1]) {
		id, digest, _ := strings.Cut(item, "@")
		written[id] = digest
		writtenOrder = append(writtenOrder, id)
	}
	now := map[string]string{}
	for _, r := range records {
		now[r.IDText()] = r.Digest[:16]
	}
	changes := []OverviewChange{}
	for _, r := range records {
		if d, ok := written[r.IDText()]; !ok {
			changes = append(changes, OverviewChange{r.IDText(), "added"})
		} else if d != now[r.IDText()] {
			changes = append(changes, OverviewChange{r.IDText(), "changed"})
		}
	}
	for _, id := range writtenOrder {
		if _, ok := now[id]; !ok {
			changes = append(changes, OverviewChange{id, "gone"})
		}
	}
	slices.SortStableFunc(changes, func(a, b OverviewChange) int { return strings.Compare(a.ID, b.ID) })
	return Behind{Exists: true, Behind: len(changes) > 0, Changes: changes}
}

// tableCell is people's text made safe for one cell of a Markdown table.
func tableCell(text string, limit int) string {
	return strings.ReplaceAll(Bounded(strings.Join(strings.Fields(text), " "), limit), "|", `\|`)
}

// OverviewNeed is one published active need, as the overview lists it.
type OverviewNeed struct {
	NeedID    string
	Kind      string // "given" names who said it and when
	Revision  int
	Statement string
	SaidBy    string
	SaidOn    string
}

// Overview is what the overview is written from. The caller has checked both diagrams (DiagramProblems).
type Overview struct {
	Folder   string
	Context  string
	Needs    []OverviewNeed
	Parts    string // Mermaid: the parts and how they connect
	DataFlow string // Mermaid: how data moves
	Records  []*Record
	Topics   []string // the required topics, in the order their rows come
	Note     string
}

// RenderOverview is the overview's text.
func RenderOverview(o Overview) string {
	out := []string{OverviewMarker(o.Records), "", "# Architecture overview", "", fmt.Sprintf(overviewAuthority, o.Folder), "",
		"## Context", "", strings.TrimSpace(o.Context), "", "## What the product needs", ""}
	if len(o.Needs) == 0 {
		out = append(out, "No technical needs are published on the main branch.")
	}
	for _, n := range o.Needs {
		said := ""
		if n.Kind == "given" {
			said = fmt.Sprintf(" (said by %s on %s)", n.SaidBy, n.SaidOn)
		}
		out = append(out, fmt.Sprintf("- **%s** (%s, revision %d): %s%s", n.NeedID, n.Kind, n.Revision, strings.Join(strings.Fields(n.Statement), " "), said))
	}
	out = append(out, "", "## The parts and how they connect", "", "```mermaid", strings.Trim(o.Parts, "\n"), "```", "",
		"## How data moves", "", "```mermaid", strings.Trim(o.DataFlow, "\n"), "```", "",
		"## Decisions by topic", "", "| Topic | ADR | Title | Status | Serves |", "|---|---|---|---|---|")
	type row struct {
		rank  int
		topic string
		id    string
		line  string
	}
	var rows []row
	for _, r := range o.Records {
		var named []string
		for _, item := range r.AppliesTo {
			if t, ok := strings.CutPrefix(item, "topic:"); ok {
				named = append(named, t)
			}
		}
		if named == nil {
			named = []string{""}
		}
		var serves []string
		for _, s := range r.Serves {
			serves = append(serves, fmt.Sprintf("%s@%d", s.NeedID, s.Revision))
		}
		served := strings.Join(serves, ", ")
		if served == "" {
			served = "-"
		}
		for _, topic := range named {
			rank := slices.Index(o.Topics, topic)
			if rank < 0 {
				rank = len(o.Topics)
			}
			key, cell := topic, tableCell(topic, 160)
			if key == "" {
				key = "~" // a row with no topic comes after every named one
			}
			if cell == "" {
				cell = "other"
			}
			rows = append(rows, row{rank, key, r.IDText(), fmt.Sprintf("| %s | %s | %s | %s | %s |", cell, r.IDText(), tableCell(r.TitleText(), 160), r.StatusText(), served)})
		}
	}
	slices.SortStableFunc(rows, func(a, b row) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		if c := strings.Compare(a.topic, b.topic); c != 0 {
			return c
		}
		if c := strings.Compare(a.id, b.id); c != 0 {
			return c
		}
		return strings.Compare(a.line, b.line)
	})
	for _, r := range rows {
		out = append(out, r.line)
	}
	if note := strings.TrimSpace(o.Note); note != "" {
		out = append(out, "", "## Notes", "", note)
	}
	return strings.Join(out, "\n") + "\n"
}
