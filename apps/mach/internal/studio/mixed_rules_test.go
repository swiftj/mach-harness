package studio

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mach/internal/issues/rules"
)

// The issue rules Product Studio and the Factory share, as Product Studio writes and reads them: design mocks, a Jira
// key, technical needs and a small change's record, each beside the approved text and outside its hashes.

func mixedPNG(t testing.TB, w, h int, shade uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, color.RGBA{R: shade, G: 100, B: 200, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func mixedJPEG(t testing.TB, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func mixedMock(t *testing.T, data []byte, scenario string, binding bool, note string) rules.Mock {
	t.Helper()
	facts, problem := rules.ImageFactsOf(data)
	if facts == nil {
		t.Fatal(problem)
	}
	m := rules.Mock{SHA256: facts.SHA256, Format: facts.Format, Width: facts.Width, Height: facts.Height, Bytes: facts.Bytes, Binding: binding}
	if scenario != "" {
		m.For = &scenario
	}
	if note != "" {
		m.Note = &note
	}
	return m
}

// mustOf is a template's text; a template that refuses its arguments fails the test.
func mustOf(t *testing.T) func(string, error) string {
	return func(s string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
}

var (
	specSHA = strings.Repeat("a", 64)
	whySHA  = strings.Repeat("b", 64)
)

// TestMixedDesignMockRules: a picture is judged by its content; a slice with mocks lists them by hash in its issue and
// its approval approves their digest; a slice without mocks is written as before. (test_design_mocks RulesTest)
func TestMixedDesignMockRules(t *testing.T) {
	t.Parallel()
	must := mustOf(t)
	if f, _ := rules.ImageFactsOf(mixedPNG(t, 4, 3, 0)); f == nil || f.Format != "png" || f.Width != 4 || f.Height != 3 {
		t.Fatalf("a PNG: %+v", f)
	}
	shot := mixedJPEG(t, 5, 2)
	if f, _ := rules.ImageFactsOf(shot); f == nil || *f != (rules.ImageFacts{SHA256: f.SHA256, Format: "jpeg", Width: 5, Height: 2, Bytes: len(shot)}) {
		t.Fatalf("a JPEG: %+v", f)
	}
	good := mixedPNG(t, 2, 2, 0)
	for _, bad := range [][]byte{nil, []byte("hello, this is text renamed to .png"), good[:len(good)-12], append(slices.Clone(good), 'x'),
		shot[:len(shot)-2], append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 30)...)} {
		if f, problem := rules.ImageFactsOf(bad); f != nil || problem == "" {
			t.Errorf("not a picture MACH takes: %.20q", bad)
		}
	}
	if _, problem := rules.ImageFactsOf(mixedPNG(t, 10001, 1, 0)); !strings.Contains(problem, "pixels") {
		t.Errorf("too wide: %q", problem)
	}
	if _, problem := rules.ImageFactsOf(append(slices.Clone(good), make([]byte, 5*1024*1024)...)); !strings.Contains(problem, "larger than 5 MB") {
		t.Errorf("too large: %q", problem)
	}

	plain := must(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 7, Why: "why\n", Spec: "spec\n"}))
	if strings.Contains(plain, "mocks") || rules.ParseSliceBody(plain).MocksSHA256 != "" {
		t.Errorf("a slice without mocks: %s", plain)
	}
	if approval := must(rules.ApprovalComment(rules.ApprovalFields{SliceID: "SLICE-001", Revision: 1, Login: "ada-pm", SpecSHA256: specSHA, WhySHA256: whySHA})); strings.Contains(approval, "mocks") {
		t.Errorf("an approval without mocks: %s", approval)
	}

	items := []rules.Mock{mixedMock(t, mixedPNG(t, 3, 3, 0), "AC-02", true, "The invite form"), mixedMock(t, shot, "", false, "")}
	slices.SortFunc(items, func(a, b rules.Mock) int { return strings.Compare(a.SHA256, b.SHA256) })
	body := must(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 7, Why: "why\n", Spec: "spec\n", Jira: "ABC-1", Mocks: items}))
	digest := rules.MocksSHA256(items)
	for _, want := range []string{" jira=ABC-1 mocks=" + digest + " -->\nJira: ABC-1\nDesign mocks (the pictures are files in product/ready/SLICE-001/mocks/",
		"for AC-02, binding. Note: The invite form\n", "for the whole slice.\n", "\n## Why\nwhy\n"} {
		if !strings.Contains(body, want) {
			t.Errorf("the body lacks %q:\n%s", want, body)
		}
	}
	parsed := rules.ParseSliceBody(body)
	if !parsed.Intact || !reflect.DeepEqual(parsed.Mocks, items) || parsed.MocksSHA256 != digest || *parsed.Why != "why\n" {
		t.Errorf("read back: %+v", parsed)
	}
	for _, edited := range []string{strings.Replace(body, ", binding.", ".", 1), strings.Replace(body, " Note: The invite form", " Note: Another form", 1),
		strings.Replace(body, "for AC-02", "for AC-03", 1)} {
		if rules.ParseSliceBody(edited).Intact {
			t.Errorf("an edited list reads as intact")
		}
	}
	comment := must(rules.ApprovalComment(rules.ApprovalFields{SliceID: "SLICE-001", Revision: 1, Login: "ada-pm", SpecSHA256: specSHA, WhySHA256: whySHA, MocksSHA256: digest}))
	if !strings.Contains(comment, "- Design mocks SHA-256: `"+digest+"`\n") || rules.Approvals(comment)[0].MocksSHA256 != digest {
		t.Errorf("the approval approves the mocks: %s", comment)
	}

	one := mixedMock(t, good, "AC-01", true, "")
	if problems := rules.MockProblems([]rules.Mock{one}); len(problems) != 0 {
		t.Errorf("a good list: %v", problems)
	}
	with := func(change func(*rules.Mock)) []rules.Mock { m := one; change(&m); return []rules.Mock{m} }
	five := make([]rules.Mock, 5)
	for i := range five {
		five[i] = mixedMock(t, mixedPNG(t, 2, 2, uint8(i)), "", false, "")
	}
	slices.SortFunc(five, func(a, b rules.Mock) int { return strings.Compare(a.SHA256, b.SHA256) })
	r1, code := "R1", "a `b`"
	for i, bad := range [][]rules.Mock{{}, {one, one}, with(func(m *rules.Mock) { m.For = nil }), with(func(m *rules.Mock) { m.For = &r1 }),
		with(func(m *rules.Mock) { m.Note = &code }), with(func(m *rules.Mock) { m.Format = "gif" }), five} {
		if len(rules.MockProblems(bad)) == 0 {
			t.Errorf("bad list %d passes", i)
		}
	}
	if _, err := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 7, Why: "w", Spec: "s", Mocks: with(func(m *rules.Mock) { m.Width = 0 })}); err == nil {
		t.Error("a mock out of its form is refused")
	}
}

// TestMixedJiraKeyRules: Jira's form of a key; a key is in the marker, one visible line and the approval, and the line
// must say the marker's key. (test_jira RulesTest)
func TestMixedJiraKeyRules(t *testing.T) {
	t.Parallel()
	must := mustOf(t)
	for _, good := range []string{"AB-1", "ABC-123", "A1_B-99", "Z" + strings.Repeat("Y", 31) + "-123456789"} {
		if !rules.IsJiraKey(good) {
			t.Errorf("%q is a key", good)
		}
	}
	for _, bad := range []string{"", "abc-1", "A-1", "AB-0", "AB-01", "1AB-2", "AB_1", "AB-1234567890", "Z" + strings.Repeat("Y", 32) + "-1", "AB-1 ", " AB-1",
		"AB-1\n", "AB-1)", "[AB-1](x)", "AB-1/../x", "ÄB-1"} {
		if rules.IsJiraKey(bad) {
			t.Errorf("%q is not a key", bad)
		}
	}

	plain := must(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 7, Why: "why\n", Spec: "spec\n"}))
	if !strings.HasPrefix(plain, "<!-- mach:slice id=SLICE-001 revision=1 epic=#7 depends=none\n     spec-sha256=") ||
		!strings.Contains(plain, " -->\n## Why\nwhy\n") || strings.Contains(strings.ToLower(plain), "jira") {
		t.Errorf("a slice without a key: %s", plain)
	}
	approval := must(rules.ApprovalComment(rules.ApprovalFields{SliceID: "SLICE-001", Revision: 1, Login: "ada-pm", SpecSHA256: specSHA, WhySHA256: whySHA}))
	if strings.Contains(strings.ToLower(approval), "jira") || rules.Approvals(approval)[0].Jira != "" {
		t.Errorf("an approval without a key: %s", approval)
	}
	if p := rules.ParseSliceBody(plain); !p.Intact || p.Jira != nil || p.JiraInvalid {
		t.Errorf("read back without a key: %+v", p)
	}

	body := must(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-001", Revision: 2, Epic: 7, Depends: []int{3}, Why: "why\n", Spec: "spec\n", Follows: 5, Jira: "ABC-12"}))
	if !strings.Contains(body, " jira=ABC-12 -->\nChanges #5, which has shipped.\nJira: ABC-12\n## Why\n") {
		t.Errorf("the key's places: %s", body)
	}
	if p := rules.ParseSliceBody(body); !p.Intact || *p.Jira != "ABC-12" || *p.Follows != 5 || *p.Why != "why\n" || *p.Spec != "spec\n" {
		t.Errorf("read back: %+v", p)
	}
	keyed := must(rules.ApprovalComment(rules.ApprovalFields{SliceID: "SLICE-001", Revision: 2, Login: "ada-pm", SpecSHA256: specSHA, WhySHA256: whySHA, Jira: "ABC-12"}))
	if !strings.Contains(keyed, "- Jira: `ABC-12`\n") || rules.Approvals(keyed)[0].Jira != "ABC-12" {
		t.Errorf("the approval's key: %s", keyed)
	}
	if _, err := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 7, Why: "w", Spec: "s", Jira: "abc-1"}); err == nil {
		t.Error("a body with a key out of Jira's form")
	}
	if _, err := rules.ApprovalComment(rules.ApprovalFields{SliceID: "SLICE-001", Revision: 1, Login: "ada-pm", SpecSHA256: specSHA, WhySHA256: whySHA, Jira: "ABC-01"}); err == nil {
		t.Error("an approval with a key out of Jira's form")
	}

	once := must(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 7, Why: "why\n", Spec: "spec\n", Jira: "ABC-12"}))
	for what, edited := range map[string]string{
		"another key on the line":          strings.Replace(once, "Jira: ABC-12\n", "Jira: ABC-13\n", 1),
		"no line":                          strings.Replace(once, "Jira: ABC-12\n", "", 1),
		"a line with no key in the marker": strings.Replace(plain, "## Why\n", "Jira: ABC-12\n## Why\n", 1),
	} {
		if rules.ParseSliceBody(edited).Intact {
			t.Errorf("%s reads as intact", what)
		}
	}
}

func mixedNeed(id, kind, statement string) rules.Need {
	return rules.Need{NeedID: id, Kind: kind, Statement: statement, Why: "It sets the size.", Status: "active", Revision: 1}
}

func mixedGiven(id string) rules.Need {
	n := mixedNeed(id, "given", "It runs on the company's PostgreSQL cluster.")
	by, on := "Jo Bloggs, CTO", "2026-11-20"
	n.SaidBy, n.SaidOn = &by, &on
	return n
}

// TestMixedTechnicalNeedsRules: the needs section beside the principles on the project's issue, its hash, its approval
// and the take check, the folder form and the shape of a need. (test_mach_technical_needs RulesTest; the technology
// check is the validator's own: internal/slice TestStatementAndNeedFindings)
func TestMixedTechnicalNeedsRules(t *testing.T) {
	t.Parallel()
	must := mustOf(t)
	items := []rules.Need{mixedNeed("TN-01", "people", "About two hundred staff use it from two offices, busiest on Monday mornings."), mixedGiven("TN-02")}
	principles := []rules.Principle{{ID: "PP-01", Title: "Versions stay", Statement: "A published version MUST NOT be edited in place.", Reason: "Trust.", Status: "active", Revision: 1}}
	body := must(rules.ProjectIssueBody("team-space", "Teams work.", []string{"Teams can work"}, &rules.PublishedPrinciples{Revision: 2, Principles: principles},
		&rules.PublishedNeeds{Revision: 3, Needs: items, None: []string{"connections", "never"}}))
	parsed := rules.ParseNeedsSection(body)
	if !parsed.Intact || parsed.Revision != 3 || !reflect.DeepEqual(parsed.Needs, items) || !reflect.DeepEqual(parsed.None, []string{"connections", "never"}) ||
		parsed.SHA256 != rules.NeedsSHA256(items) {
		t.Fatalf("the needs read back: %+v", parsed)
	}
	if !strings.Contains(body, "## Technical needs\n\n<!-- mach:needs revision=3 sha256=") || strings.Index(body, "## Product principles") > strings.Index(body, "## Technical needs") ||
		!rules.ParsePrinciplesSection(body).Intact || !strings.HasSuffix(body, "\n\nWritten by MACH Product Studio.\n") {
		t.Errorf("both sections, the principles first:\n%s", body)
	}
	if rules.ParseNeedsSection(must(rules.ProjectIssueBody("team-space", "Teams work.", []string{"Teams can work"}, nil, nil))) != nil {
		t.Error("a body without needs has no needs section")
	}
	only := must(rules.ProjectIssueBody("team-space", "Teams work.", []string{"Teams can work"}, nil, &rules.PublishedNeeds{Revision: 1, Needs: items}))
	if !rules.ParseNeedsSection(only).Intact || rules.ParsePrinciplesSection(only) != nil {
		t.Errorf("needs without principles:\n%s", only)
	}

	for _, edited := range []string{strings.Replace(body, "Monday", "Friday", 1), strings.Replace(body, "(people, revision 1", "(data, revision 1", 1),
		strings.Replace(body, "on 2026-11-20", "on 2026-11-19", 1)} {
		if edited == body || rules.ParseNeedsSection(edited).Intact {
			t.Errorf("an edit on GitHub is caught")
		}
	}
	if rules.NeedsSHA256(items) != rules.NeedsSHA256([]rules.Need{items[1], items[0]}) {
		t.Error("the hash does not depend on the order")
	}

	sha := rules.NeedsSHA256(items)
	approval := must(rules.NeedsApprovalComment(3, "ada-pm", sha))
	if !strings.HasSuffix(approval, "<!-- mach:needs-approval revision=3 by=ada-pm sha256="+sha+" -->") {
		t.Errorf("the approval: %s", approval)
	}
	comment := rules.Comment{Login: "ada-pm", Body: approval}
	if got := rules.Needs.TakeCheck(body, []rules.Comment{comment}); got.Problem != "" || !reflect.DeepEqual(got.Items, items) {
		t.Errorf("taken: %+v", got)
	}
	if got := rules.Needs.TakeCheck(body, []rules.Comment{{Login: "mallory", Body: approval}}); got.Problem != "no_approval" {
		t.Errorf("another's approval: %+v", got)
	}
	if got := rules.Needs.TakeCheck(strings.Replace(body, "Monday", "Friday", 1), []rules.Comment{comment}); got.Problem != "edited" {
		t.Errorf("edited: %+v", got)
	}
	principlesApproval := must(rules.PrinciplesApprovalComment(3, "ada-pm", sha))
	if got := rules.Needs.TakeCheck(body, []rules.Comment{{Login: "ada-pm", Body: principlesApproval}}); got.Problem != "no_approval" {
		t.Errorf("a principles approval is not a needs approval: %+v", got)
	}

	record := func(needs []rules.Need, none []string, sha string) jsontext.Value {
		r := map[string]any{"schema_version": 1, "revision": 2, "sha256": sha, "needs": needs}
		if none != nil {
			r["none"] = none
		}
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if got := rules.NeedsFolderCheck(record(items, []string{"never"}, sha)); got.State != "accepted" {
		t.Errorf("the folder form: %+v", got)
	}
	if got := rules.NeedsFolderCheck(record([]rules.Need{mixedNeed("TN-01", "people", "Ten people.")}, []string{"never"}, sha)); !strings.Contains(got.Reason, "SHA-256 does not match") {
		t.Errorf("another hash: %+v", got)
	}
	if got := rules.NeedsFolderCheck(record(items, nil, sha)); got.State != "not_accepted" {
		t.Errorf("without none: %+v", got)
	}

	jo, date, badDate := "Jo", "2026-11-20", "2026-13-01"
	saidBy := mixedNeed("TN-01", "people", "Ten people.")
	saidBy.SaidBy, saidBy.SaidOn = &jo, &date
	noDate := mixedGiven("TN-02")
	noDate.SaidOn = nil
	wrongDate := mixedGiven("TN-02")
	wrongDate.SaidOn = &badDate
	for i, bad := range []rules.Need{mixedNeed("TN-01", "speed", "Ten people."), saidBy, noDate, wrongDate,
		mixedNeed("TN-01", "people", "It holds <!-- x -->."), mixedNeed("TN-01", "people", "Two\nlines.")} {
		if len(rules.NeedProblems([]rules.Need{bad})) == 0 {
			t.Errorf("bad need %d passes", i)
		}
	}
	if len(rules.NeedsNoneProblems([]rules.Need{mixedNeed("TN-01", "people", "Ten.")}, []string{"people"})) == 0 ||
		len(rules.NeedsNoneProblems(nil, []string{"never", "data"})) == 0 {
		t.Error("'nothing to say' about a kind that has a need, or out of order")
	}
	retired := mixedNeed("TN-01", "people", "Ten.")
	retired.Status = "retired"
	if problems := rules.NeedsNoneProblems([]rules.Need{retired}, []string{"people"}); len(problems) != 0 {
		t.Errorf("a retired need leaves its kind free: %v", problems)
	}
}

// TestMixedSmallChangeHandoffRules: a small change's record travels in the marker and the approval as identifiers,
// outside the text's hashes; a slice that is not small is written as before; a record out of its form is refused; an
// approval of another kind does not accept the slice. (test_small_change_factory HandoffRulesTest; the rule a
// question quotes: internal/work TestSmallRules; intake.digest_of is the Factory's intake)
func TestMixedSmallChangeHandoffRules(t *testing.T) {
	t.Parallel()
	must := mustOf(t)
	why, spec := "## Why\n\nA reason.\n", "# SLICE-004: A spec\n"
	rule, requirements, when := "SLICE-003/FR-02", "requirements", "2026-11-22T10:00:00Z"
	fix := rules.Small{Kind: "small", Change: "fix", ShippedRule: &rule}
	adjustment := rules.Small{Kind: "small", Change: "adjustment"}
	widened := adjustment
	widened.Widened = &rules.Widened{Rule: &requirements, At: when}
	asked := fix
	asked.Widened = &rules.Widened{At: when}
	for _, record := range []rules.Small{fix, adjustment, widened, asked} {
		body := must(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-004", Revision: 2, Epic: 7, Depends: []int{5}, Why: why, Spec: spec, Jira: "ABC-12", Small: &record}))
		p := rules.ParseSliceBody(body)
		if !p.Intact || !p.Small.Equal(&record) || *p.Why != why || *p.Spec != spec || *p.Jira != "ABC-12" {
			t.Errorf("read back %+v: %+v", record, p)
		}
		if p.SpecSHA256 != rules.SHA256Hex(spec) || p.WhySHA256 != rules.SHA256Hex(why) {
			t.Error("the text's hashes are the text's alone")
		}
		approval := must(rules.ApprovalComment(rules.ApprovalFields{SliceID: "SLICE-004", Revision: 2, Login: "ada-pm", SpecSHA256: p.SpecSHA256, WhySHA256: p.WhySHA256, Jira: "ABC-12", Small: &record}))
		if !rules.Approvals(approval)[0].Small.Equal(&record) || !strings.Contains(approval, "- Small change: ") {
			t.Errorf("the approval carries %+v: %s", record, approval)
		}
	}
	if body := must(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-004", Revision: 1, Epic: 7, Why: why, Spec: spec, Small: &asked})); !strings.Contains(body,
		" kind=small change=fix rule=SLICE-003/FR-02 widened=asked@2026-11-22T10:00:00Z -->") {
		t.Errorf("the marker: %s", body)
	}

	plain := must(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-004", Revision: 1, Epic: 7, Why: why, Spec: spec}))
	if strings.Contains(plain, "kind=") || rules.ParseSliceBody(plain).Small != nil {
		t.Errorf("not small: %s", plain)
	}
	if approval := must(rules.ApprovalComment(rules.ApprovalFields{SliceID: "SLICE-004", Revision: 1, Login: "ada-pm", SpecSHA256: strings.Repeat("0", 64), WhySHA256: strings.Repeat("1", 64)})); strings.Contains(approval, "kind=") ||
		strings.Contains(approval, "Small change") || rules.Approvals(approval)[0].Small != nil {
		t.Errorf("an approval that is not small: %s", approval)
	}

	risky, bang, yesterday, askedWord := "risk", "Risk!", "yesterday", rules.SmallAsked
	out := []rules.Small{{Kind: "small", Change: "fix"}, {Kind: "small", Change: "adjustment", ShippedRule: &rule}, {Kind: "small", Change: "rewrite", ShippedRule: &rule},
		{Kind: "small", Change: "fix", ShippedRule: &rule, Widened: &rules.Widened{Rule: &bang, At: when}},
		{Kind: "small", Change: "fix", ShippedRule: &rule, Widened: &rules.Widened{Rule: &risky, At: yesterday}},
		{Kind: "small", Change: "fix", ShippedRule: &rule, Widened: &rules.Widened{Rule: &askedWord, At: when}}}
	for _, bad := range out {
		if rules.IsSmallRecord(&bad) {
			t.Errorf("%+v is out of its form", bad)
		}
		if _, err := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-004", Revision: 1, Epic: 7, Why: why, Spec: spec, Small: &bad}); err == nil {
			t.Errorf("a body with %+v", bad)
		}
	}
	body := must(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-004", Revision: 1, Epic: 7, Why: why, Spec: spec, Small: &fix}))
	if rules.ParseSliceBody(strings.Replace(body, " rule=SLICE-003/FR-02", "", 1)).Intact {
		t.Error("a fix with no rule is not intact")
	}

	body = must(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-004", Revision: 1, Epic: 7, Why: why, Spec: spec, Small: &adjustment}))
	p := rules.ParseSliceBody(body)
	issue := rules.Issue{State: "open", Labels: []string{"mach:slice", "mach:ready"}, Body: body}
	one := int64(3001)
	events := []rules.LabelEvent{{Event: "labeled", Label: "mach:ready", Login: "ada-pm", ID: &one, Type: "User", At: when}}
	commented := func(record *rules.Small) []rules.Comment {
		text := must(rules.ApprovalComment(rules.ApprovalFields{SliceID: "SLICE-004", Revision: 1, Login: "ada-pm", SpecSHA256: p.SpecSHA256, WhySHA256: p.WhySHA256, Small: record}))
		return []rules.Comment{{Login: "ada-pm", ID: &one, Type: "User", CreatedAt: when, UpdatedAt: when, Body: text}}
	}
	write := &rules.Permission{Permission: "write", RoleName: "write"}
	if d := rules.SliceAcceptance(issue, events, commented(&adjustment), write, nil, false); d.State != "accepted" {
		t.Errorf("the approval of this kind: %+v", d)
	}
	riskWidened := adjustment
	riskWidened.Widened = &rules.Widened{Rule: &risky, At: when}
	for _, other := range []*rules.Small{nil, &riskWidened} {
		if d := rules.SliceAcceptance(issue, events, commented(other), write, nil, false); d.Reason != rules.SliceNotAccepted["small_changed"] {
			t.Errorf("an approval of another kind (%+v): %+v", other, d)
		}
	}

}
