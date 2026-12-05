package adr

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Mermaid diagrams in the Markdown an agent writes for engineers: a plan, and an ADR a ticket proposes. A diagram is
// allowed only where a picture carries the decision. Slice specs carry none (the decision table and the requirements
// are the authority, and Product Studio does not draw Markdown). GitHub draws a ```mermaid block, so an ADR's diagram
// is seen where ADRs are read.
//
// Mermaid is not parsed here. DiagramProblems checks what can be checked without drawing: each block is closed, opens
// with a kind MACH allows, is small enough to read, carries no link, script hook or renderer directive, and the
// document has few of them. A diagram that passes can still be drawn wrongly; the reviewers read it as they read the
// prose. ADRs people write are theirs: these checks apply to what an agent wrote, never to an ADR on the main branch.

// DiagramKinds are the kinds of diagram MACH allows.
var DiagramKinds = []string{"flowchart", "graph", "sequenceDiagram", "stateDiagram-v2", "stateDiagram", "erDiagram", "classDiagram"}

const (
	MaxDiagrams     = 2
	MaxDiagramLines = 40
	MaxDiagramWidth = 200
	// DiagramWhen says when a diagram belongs.
	DiagramWhen = "A diagram belongs only where the structure or the sequence is the decision (component boundaries, a data flow, " +
		"a sequence between parts, a state machine, a data model); everything else is prose."
)

var (
	mermaidOpenRE = regexp.MustCompile("(?i)^\\s*(```+|~~~+)\\s*mermaid\\s*$")
	anyFenceRE    = regexp.MustCompile("^\\s*(```+|~~~+)")
	forbidden     = []struct {
		re   *regexp.Regexp
		what string
	}{
		{regexp.MustCompile(`(?i)^\s*click\s`), "a click action"},
		{regexp.MustCompile(`%%\s*\{`), "a renderer directive (%%{ ... }%%)"},
		{regexp.MustCompile(`(?i)https?://|javascript:`), "a link"},
		{regexp.MustCompile(`(?i)<\s*(script|img|iframe|a)\b`), "HTML other than a line break"},
	}
)

// Diagram is one ```mermaid block: the line of its opening fence (1 for the first line) and its lines.
type Diagram struct {
	Line int
	Body []string
}

// Diagrams are a text's closed ```mermaid blocks, and the opening lines of those never closed. A fenced block of
// another language is skipped whole, so a fence inside it is not taken for a diagram.
func Diagrams(text string) ([]Diagram, []int) {
	var found []Diagram
	var unclosed []int
	all := lines(text)
	for i := 0; i < len(all); {
		opened := mermaidOpenRE.FindStringSubmatch(all[i])
		other := anyFenceRE.FindStringSubmatch(all[i])
		if opened == nil && other == nil {
			i++
			continue
		}
		marker := other[1]
		if opened != nil {
			marker = opened[1]
		}
		closeRE := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(marker[:1]) + `{` + fmt.Sprint(len(marker)) + `,}\s*$`)
		var body []string
		j := i + 1
		for ; j < len(all) && !closeRE.MatchString(all[j]); j++ {
			body = append(body, all[j])
		}
		if opened != nil {
			if j >= len(all) {
				unclosed = append(unclosed, i+1)
			} else {
				found = append(found, Diagram{Line: i + 1, Body: body})
			}
		}
		i = j + 1
	}
	return found, unclosed
}

// diagramKind is the first word of a diagram's first line that is not blank or a comment.
func diagramKind(body []string) string {
	for _, line := range body {
		if bare := strings.TrimSpace(line); bare != "" && !strings.HasPrefix(bare, "%%") {
			return strings.TrimRight(strings.Fields(bare)[0], ";")
		}
	}
	return ""
}

// DiagramProblems is what is wrong with the Mermaid diagrams in text, in plain words, each starting with where (the
// file's name) when it is given; empty when there is none or all are in order.
func DiagramProblems(text, where string) []string {
	prefix := ""
	if where != "" {
		prefix = where + ": "
	}
	found, unclosed := Diagrams(text)
	out := []string{}
	for _, line := range unclosed {
		out = append(out, fmt.Sprintf("%sline %d: the mermaid block is never closed; end it with a line of ```", prefix, line))
	}
	if n := len(found) + len(unclosed); n > MaxDiagrams {
		out = append(out, fmt.Sprintf("%s%d diagrams, and at most %d are allowed in one document. %s", prefix, n, MaxDiagrams, DiagramWhen))
	}
	for _, d := range found {
		at := fmt.Sprintf("%sthe diagram at line %d", prefix, d.Line)
		kind := diagramKind(d.Body)
		if kind == "" {
			out = append(out, at+" is empty")
			continue
		}
		if !slices.Contains(DiagramKinds, kind) {
			out = append(out, fmt.Sprintf("%s opens with '%s', which is not a kind MACH allows (%s)", at, cut(kind, 40), strings.Join(DiagramKinds, ", ")))
		}
		meaningful := 0
		for _, line := range d.Body {
			if strings.TrimSpace(line) != "" {
				meaningful++
			}
		}
		if meaningful > MaxDiagramLines {
			out = append(out, fmt.Sprintf("%s has %d lines, and at most %d are allowed: draw the part that carries the decision, and say the rest in prose",
				at, meaningful, MaxDiagramLines))
		}
		if slices.ContainsFunc(d.Body, func(l string) bool { return len([]rune(l)) > MaxDiagramWidth }) {
			out = append(out, fmt.Sprintf("%s has a line over %d characters", at, MaxDiagramWidth))
		}
		for _, f := range forbidden {
			if slices.ContainsFunc(d.Body, f.re.MatchString) {
				out = append(out, fmt.Sprintf("%s carries %s, which a diagram in a plan or an ADR never does", at, f.what))
			}
		}
	}
	return out
}
