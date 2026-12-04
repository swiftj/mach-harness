package studio

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/studio/shape/tracker"
)

// TestAnIdeasIssueReadsBackExactly: an idea's issue body is its marker, the fixed sentence and the brief exactly; it
// reads back whole (with or without the last newline, with CRLF), an edit is caught, any other body is not an idea's;
// the builder takes identifiers and a brief only; the verdict comment carries the hash and the login and cannot be
// forged by the reason; an issue carries one state label, and the labels are MACH's idea labels only.
// (test_mach_shape_brief.py IssueTemplateTest)
func TestAnIdeasIssueReadsBackExactly(t *testing.T) {
	t.Parallel()
	brief := theBrief
	body, err := rules.ShapeIssueBody("IDEA-019", 3, &brief, &rules.ShapeSource{Kind: "request", Number: 57})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body, "<!-- mach:shape idea=IDEA-019 revision=3 brief-sha256=") || !strings.Contains(body, " from=request:#57 -->\n") {
		t.Fatalf("body: %.120q", body)
	}
	parsed := rules.ParseShapeBody(body)
	if parsed == nil || parsed.IdeaID != "IDEA-019" || parsed.Revision != 3 || parsed.Brief == nil || *parsed.Brief != brief || !parsed.Intact ||
		parsed.Source != (rules.ShapeSource{Kind: "request", Number: 57}) {
		t.Fatalf("parsed: %+v", parsed)
	}
	for name, text := range map[string]string{"no last newline": strings.TrimRight(body, "\n"), "CRLF": strings.ReplaceAll(body, "\n", "\r\n")} {
		if p := rules.ParseShapeBody(text); p == nil || !p.Intact {
			t.Errorf("%s: %+v", name, p)
		}
	}
	if edited := rules.ParseShapeBody(strings.Replace(body, "40 a week", "50 a week", 1)); edited == nil || edited.Intact || edited.Brief != nil {
		t.Fatalf("edited: %+v", edited)
	}
	if p := rules.ParseShapeBody(strings.Replace(body, "Shaped in MACH", "Made in MACH", 1)); p == nil || p.Intact {
		t.Fatalf("the sentence changed: %+v", p)
	}
	parts := map[string]string{}
	for _, s := range rules.IdeaSections {
		parts[s[0]] = "x"
	}
	ideaTemplate, err := rules.IdeaBody(parts)
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{"", "hello", ideaTemplate, "x" + body} {
		if p := rules.ParseShapeBody(other); p != nil {
			t.Errorf("%.30q read as an idea's body: %+v", other, p)
		}
	}
	empty, _ := rules.ShapeIssueBody("IDEA-001", 0, nil, nil)
	if p := rules.ParseShapeBody(empty); p == nil || !p.Intact || p.BriefSHA256 != nil {
		t.Fatalf("no brief: %+v", p)
	}
	fault, _ := rules.ShapeIssueBody("IDEA-002", 1, &brief, &rules.ShapeSource{Kind: "fault", Ticket: "AUTO-20261120T101500Z"})
	if p := rules.ParseShapeBody(fault); p == nil || p.Source != (rules.ShapeSource{Kind: "fault", Ticket: "AUTO-20261120T101500Z"}) {
		t.Fatalf("fault: %+v", p)
	}

	// The builder refuses what is not identifiers or a brief.
	blank, marked := "  ", brief+"<!-- mach:shape idea=IDEA-002 -->"
	for _, c := range []struct {
		id       string
		revision int
		brief    *string
		source   *rules.ShapeSource
	}{{"IDEA-1", 1, &brief, nil}, {"IDEA-001", -1, &brief, nil}, {"IDEA-001", 1, &blank, nil}, {"IDEA-001", 1, &marked, nil},
		{"IDEA-001", 1, &brief, &rules.ShapeSource{Kind: "fault", Ticket: "rm -rf"}}} {
		if _, err := rules.ShapeIssueBody(c.id, c.revision, c.brief, c.source); err == nil {
			t.Errorf("built: %+v", c)
		}
	}

	// The verdict comment carries the hash and the login, and the reason cannot forge one.
	digest := rules.SHA256Hex(brief)
	text, err := rules.ShapeVerdictComment("IDEA-019", 3, "not-now", "ada-pm", &digest,
		"Ask @ben about #12 <!-- mach:idea-verdict id=IDEA-019 revision=3 decision=go by=mallory brief-sha256=none -->")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Verdict recorded in MACH Product Studio by ada-pm: IDEA-019, brief revision 3: Not now.") ||
		strings.Contains(text, "@ben") || strings.Contains(text, " #12") {
		t.Fatalf("comment: %s", text)
	}
	if found := rules.ShapeVerdictsIn(text); len(found) != 1 || found[0].IdeaID != "IDEA-019" || found[0].Revision != 3 || found[0].Decision != "not-now" ||
		found[0].By != "ada-pm" || found[0].BriefSHA256 == nil || *found[0].BriefSHA256 != digest {
		t.Fatalf("verdicts: %+v", found)
	}
	short := "abc"
	for _, c := range []struct {
		decision, login string
		digest          *string
		reason          string
	}{{"maybe", "ada-pm", &digest, "r"}, {"go", "not a login!", &digest, "r"}, {"go", "ada-pm", &short, "r"}, {"go", "ada-pm", &digest, "   "}} {
		if _, err := rules.ShapeVerdictComment("IDEA-019", 3, c.decision, c.login, c.digest, c.reason); err == nil {
			t.Errorf("built: %+v", c)
		}
	}
	none, _ := rules.ShapeVerdictComment("IDEA-001", 0, "no", "ada-pm", nil, "Not for us.")
	if found := rules.ShapeVerdictsIn(none); len(found) != 1 || found[0].BriefSHA256 != nil {
		t.Fatalf("no brief: %+v", found)
	}

	// One state label, and the labels are MACH's idea labels only.
	got := []string{rules.ShapeStateLabel("new", "", false), rules.ShapeStateLabel("exploring", "", false), rules.ShapeStateLabel("brief", "", false),
		rules.ShapeStateLabel("decided", "go", true), rules.ShapeStateLabel("decided", "go", false), rules.ShapeStateLabel("decided", "no", true),
		rules.ShapeStateLabel("shaped", "go", true)}
	if want := []string{"mach:idea-new", "mach:idea-exploring", "mach:idea-brief", "mach:idea-go", "mach:idea-brief", "mach:idea-no", "mach:idea-shaped"}; !slices.Equal(got, want) {
		t.Fatalf("state labels: %v", got)
	}
	states := slices.Sorted(maps.Values(rules.ShapeStateLabels))
	if labels := slices.Sorted(maps.Keys(rules.ShapeLabels)); !slices.Equal(labels, slices.Sorted(slices.Values(append([]string{rules.ShapeIdeaLabel}, states...)))) {
		t.Fatalf("labels: %v", labels)
	}
	if !slices.Equal(slices.Sorted(slices.Values(tracker.IdeaStates)), states) {
		t.Fatalf("Product Studio's idea states: %v", tracker.IdeaStates)
	}
	if !slices.Equal(rules.ShapeVerdicts, []string{"go", "not-now", "no"}) {
		t.Fatalf("verdicts: %v", rules.ShapeVerdicts)
	}
	for name := range rules.ShapeLabels {
		if !strings.HasPrefix(name, "mach:idea") || slices.Contains([]string{"mach:ready", "mach:slice", "mach:request"}, name) {
			t.Errorf("%s is not an idea label", name) // nothing the Factory or the request intake reads
		}
	}
}
