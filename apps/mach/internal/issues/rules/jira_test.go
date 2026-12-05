package rules

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// 0.38.1's tests/test_jira.py::NoNetworkTest: nothing that carries a slice's Jira key can reach Jira. The packages that carry
// it (these rules, intake, the merge station and its change record, cleanup) import no network library; they start
// only git and gh through proc, which their own tests hold to.
func TestNothingThatCarriesAJiraKeyImportsANetworkLibrary(t *testing.T) {
	network := map[string]bool{"net": true, "net/http": true, "net/smtp": true, "net/rpc": true, "net/mail": true, "crypto/tls": true}
	for _, dir := range []string{".", "../../factory/intake", "../../station/merge", "../../station/merge/record", "../../station/cleanup"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no Go files in %s", dir)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				if network[path] || strings.HasPrefix(path, "net/http/") {
					t.Errorf("%s imports %s", name, path)
				}
			}
		}
	}
}

// 0.38.1's tests/test_jira.py::RulesTest: a Jira key is an identifier in Jira's form, carried in a slice's marker, in one
// visible line and in the approval; a slice without one reads exactly as before.

func TestTheFormOfAJiraKey(t *testing.T) {
	for _, good := range []string{"AB-1", "ABC-123", "A1_B-99", "Z" + strings.Repeat("Y", 31) + "-123456789"} {
		if !IsJiraKey(good) {
			t.Errorf("%q is a key", good)
		}
	}
	for _, bad := range []string{"", "abc-1", "A-1", "AB-0", "AB-01", "1AB-2", "AB_1", "AB-1234567890", "Z" + strings.Repeat("Y", 32) + "-1",
		"AB-1 ", " AB-1", "AB-1\n", "AB-1)", "[AB-1](x)", "AB-1/../x", "ÄB-1", "ABC-" + strings.Repeat("1", 400)} {
		if IsJiraKey(bad) {
			t.Errorf("%q is not a key", bad)
		}
	}
}

func jiraBody(t *testing.T, jira string, follows int) string {
	t.Helper()
	return must(SliceIssueBody(SliceBodyFields{SliceID: "SLICE-001", Revision: 2, Epic: 7, Depends: []int{3}, Why: "why\n", Spec: "spec\n", Follows: follows, Jira: jira}))
}

func TestASliceWithoutAJiraKeyReadsAsBefore(t *testing.T) {
	body := must(SliceIssueBody(SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 7, Why: "why\n", Spec: "spec\n"}))
	if !strings.HasPrefix(body, "<!-- mach:slice id=SLICE-001 revision=1 epic=#7 depends=none\n     spec-sha256=") || !strings.Contains(body, " -->\n## Why\nwhy\n") {
		t.Errorf("body %q", body)
	}
	if strings.Contains(strings.ToLower(body), "jira") {
		t.Error("no key, no Jira in the body")
	}
	comment := must(ApprovalComment(ApprovalFields{SliceID: "SLICE-001", Revision: 1, Login: "ada-pm", SpecSHA256: strings.Repeat("a", 64), WhySHA256: strings.Repeat("b", 64)}))
	if strings.Contains(strings.ToLower(comment), "jira") || Approvals(comment)[0].Jira != "" {
		t.Errorf("an approval without a key reads as before: %q", comment)
	}
	parsed := ParseSliceBody(body)
	if !parsed.Intact || parsed.Jira != nil || parsed.JiraInvalid {
		t.Errorf("parsed %+v", parsed)
	}
}

func TestAJiraKeyIsInTheMarkerOneLineAndTheApproval(t *testing.T) {
	body := jiraBody(t, "ABC-12", 5)
	if !strings.Contains(body, " jira=ABC-12 -->\nChanges #5, which has shipped.\nJira: ABC-12\n## Why\n") {
		t.Errorf("body %q", body)
	}
	parsed := ParseSliceBody(body)
	if !parsed.Intact || parsed.Jira == nil || *parsed.Jira != "ABC-12" || *parsed.Follows != 5 || *parsed.Why != "why\n" || *parsed.Spec != "spec\n" {
		t.Errorf("parsed %+v", parsed)
	}
	comment := must(ApprovalComment(ApprovalFields{SliceID: "SLICE-001", Revision: 2, Login: "ada-pm", SpecSHA256: strings.Repeat("a", 64), WhySHA256: strings.Repeat("b", 64), Jira: "ABC-12"}))
	if !strings.Contains(comment, "- Jira: `ABC-12`\n") || Approvals(comment)[0].Jira != "ABC-12" {
		t.Errorf("approval %q", comment)
	}
	if _, err := SliceIssueBody(SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 7, Why: "w", Spec: "s", Jira: "abc-1"}); err == nil {
		t.Error("a body with a key not in Jira's form is refused")
	}
	if _, err := ApprovalComment(ApprovalFields{SliceID: "SLICE-001", Revision: 1, Login: "ada-pm", SpecSHA256: strings.Repeat("a", 64), WhySHA256: strings.Repeat("b", 64), Jira: "ABC-01"}); err == nil {
		t.Error("an approval with a key not in Jira's form is refused")
	}
}

func TestTheVisibleJiraLineMustSayTheMarkersKey(t *testing.T) {
	body := jiraBody(t, "ABC-12", 0)
	for what, changed := range map[string]string{
		"another key": strings.Replace(body, "Jira: ABC-12\n", "Jira: ABC-13\n", 1),
		"no line":     strings.Replace(body, "Jira: ABC-12\n", "", 1),
		"a line with no key in the marker": strings.Replace(must(SliceIssueBody(SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 7, Why: "why\n", Spec: "spec\n"})),
			"## Why\n", "Jira: ABC-12\n## Why\n", 1),
	} {
		if ParseSliceBody(changed).Intact {
			t.Errorf("%s: the body reads as changed", what)
		}
	}
}

// 0.38.1's tests/test_jira.py::IntakeTest (the slice issue's refusals): a key that is not in Jira's form, or not the approved
// one, keeps the slice out; the bad key is never carried on.
func TestASliceIssuesJiraKeyIsCheckedAgainstItsApproval(t *testing.T) {
	why, spec := "Why.\n", "Spec.\n"
	events := []LabelEvent{{Event: "labeled", Label: "mach:ready", Login: "ada-pm", ID: id(1), Type: "User", At: "t1"}}
	write := &Permission{Permission: "write", RoleName: "write"}
	decide := func(jira, markerKey, lineKey, approvedKey string) SliceDecision {
		body := must(SliceIssueBody(SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 5, Why: why, Spec: spec, Jira: jira}))
		body = strings.Replace(body, " jira="+jira+" -->", " jira="+markerKey+" -->", 1)
		body = strings.Replace(body, "Jira: "+jira+"\n", "Jira: "+lineKey+"\n", 1)
		approval := must(ApprovalComment(ApprovalFields{SliceID: "SLICE-001", Revision: 1, Login: "ada-pm", SpecSHA256: SHA256Hex(spec), WhySHA256: SHA256Hex(why), Jira: approvedKey}))
		issue := Issue{State: "open", Labels: []string{"mach:slice", "mach:ready"}, Body: body}
		return SliceAcceptance(issue, events, []Comment{{Login: "ada-pm", ID: id(1), Type: "User", CreatedAt: "t", UpdatedAt: "t", Body: approval}}, write, nil, false)
	}
	huge := "ABC-" + strings.Repeat("1", 400)
	cases := []struct {
		what                               string
		jira, markerKey, lineKey, approved string
		reason                             string
	}{
		{"the key reaches the decision", "ABC-12", "ABC-12", "ABC-12", "ABC-12", ""},
		{"a malformed key", "ABC-12", "abc-12)", "abc-12)", "", SliceNotAccepted["bad_jira"]},
		{"an oversized key", "ABC-12", huge, huge, "", SliceNotAccepted["bad_jira"]},
		{"a key changed after approval", "ABC-12", "ABC-13", "ABC-13", "ABC-12", SliceNotAccepted["jira_changed"]},
		{"the visible line changed", "ABC-12", "ABC-12", "ABC-99", "ABC-12", SliceNotAccepted["edited"]},
		{"a key added to an approval without one", "ABC-12", "ABC-12", "ABC-12", "", SliceNotAccepted["jira_changed"]},
	}
	for _, c := range cases {
		d := decide(c.jira, c.markerKey, c.lineKey, c.approved)
		if c.reason == "" {
			if d.State != "accepted" || d.Marker.Jira == nil || *d.Marker.Jira != "ABC-12" {
				t.Errorf("%s: %+v", c.what, d)
			}
			continue
		}
		if d.State != "not_accepted" || d.Reason != c.reason {
			t.Errorf("%s: %s %q", c.what, d.State, d.Reason)
		}
		if d.Marker != nil && d.Marker.Jira != nil && !IsJiraKey(*d.Marker.Jira) {
			t.Errorf("%s: a bad key is carried on: %q", c.what, *d.Marker.Jira)
		}
	}
}
