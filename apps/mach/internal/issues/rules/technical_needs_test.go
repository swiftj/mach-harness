package rules

import (
	"encoding/json/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	needsPeople    = "About two hundred staff use it from two offices, busiest on Monday mornings."
	needsGiven     = "It runs on the company's PostgreSQL cluster."
	needsStatement = "A published version MUST NOT be edited in place."
)

func needOf(id, kind, statement, status string, revision int) Need {
	return Need{NeedID: id, Kind: kind, Statement: statement, Why: "It sets the size.", Status: status, Revision: revision}
}

func givenNeed() Need {
	n := needOf("TN-02", "given", needsGiven, "active", 1)
	by, on := "Jo Bloggs, CTO", "2026-11-20"
	n.SaidBy, n.SaidOn = &by, &on
	return n
}

// needsBody is a project body holding the principles (revision 2) and the needs (revision 3) with two kinds answered
// "nothing to say".
func needsBody() (string, []Need) {
	items := []Need{needOf("TN-01", "people", needsPeople, "active", 1), givenNeed()}
	principles := []Principle{{ID: "PP-01", Title: "Versions stay", Statement: needsStatement, Reason: "Trust.", Status: "active", Revision: 1}}
	body := must(ProjectIssueBody("team-space", "Teams work.", []string{"Teams can work"}, &PublishedPrinciples{Revision: 2, Principles: principles},
		&PublishedNeeds{Revision: 3, Needs: items, None: []string{"connections", "never"}}))
	return body, items
}

// 0.38.1's tests/test_mach_technical_needs.py::RulesTest
func TestBothProjectSectionsReadBackExactly(t *testing.T) {
	body, items := needsBody()
	parsed := ParseNeedsSection(body)
	if parsed == nil || !parsed.Intact || parsed.Revision != 3 || !reflect.DeepEqual(parsed.Needs, items) ||
		!slices.Equal(parsed.None, []string{"connections", "never"}) {
		t.Fatalf("%+v\n%s", parsed, body)
	}
	eq(t, parsed.SHA256, NeedsSHA256(items), "the section's SHA-256")
	if !strings.Contains(body, "## Technical needs\n\n<!-- mach:needs revision=3 sha256=") {
		t.Error(body)
	}
	if strings.Index(body, "## Product principles") >= strings.Index(body, "## Technical needs") {
		t.Error("the principles come before the needs")
	}
	if p := ParsePrinciplesSection(body); p == nil || !p.Intact {
		t.Errorf("principles beside the needs: %+v", p)
	}
	if !strings.HasSuffix(body, "\n\nWritten by MACH Product Studio.\n") {
		t.Error(body)
	}
	plain := must(ProjectIssueBody("team-space", "Teams work.", []string{"Teams can work"}, nil, nil))
	if ParseNeedsSection(plain) != nil {
		t.Error("a body without needs has no needs section")
	}
	only := must(ProjectIssueBody("team-space", "Teams work.", []string{"Teams can work"}, nil, &PublishedNeeds{Revision: 1, Needs: items}))
	if n := ParseNeedsSection(only); n == nil || !n.Intact {
		t.Errorf("needs alone: %+v", n)
	}
	if ParsePrinciplesSection(only) != nil {
		t.Error("needs alone have no principles section")
	}
}

func TestAnEditOnGitHubIsCaughtAndTheHashBindsTheNeeds(t *testing.T) {
	body, items := needsBody()
	for _, edited := range []string{strings.Replace(body, "Monday", "Friday", 1), strings.Replace(body, "(people, revision 1", "(data, revision 1", 1),
		strings.Replace(body, "on 2026-11-20", "on 2026-11-19", 1)} {
		if edited == body {
			t.Fatal("the edit changed nothing")
		}
		if p := ParseNeedsSection(edited); p == nil || p.Intact {
			t.Errorf("an edit is caught: %+v\n%s", p, edited)
		}
	}
	reversed := slices.Clone(items)
	slices.Reverse(reversed)
	eq(t, NeedsSHA256(reversed), NeedsSHA256(items), "the hash ignores order")
}

func TestTheNeedsApprovalAndTheTakeCheck(t *testing.T) {
	body, items := needsBody()
	sha := NeedsSHA256(items)
	approval := must(NeedsApprovalComment(3, "ada-pm", sha))
	if !strings.HasSuffix(approval, "<!-- mach:needs-approval revision=3 by=ada-pm sha256="+sha+" -->") {
		t.Error(approval)
	}
	comment := Comment{Login: "ada-pm", Body: approval}
	if got := Needs.TakeCheck(body, []Comment{comment}); got.Problem != "" || !reflect.DeepEqual(got.Items, items) || got.ApprovedBy != "ada-pm" {
		t.Errorf("%+v", got)
	}
	eq(t, Needs.TakeCheck(body, []Comment{{Login: "mallory", Body: approval}}).Problem, "no_approval", "an approval by another account")
	eq(t, Needs.TakeCheck(strings.Replace(body, "Monday", "Friday", 1), []Comment{comment}).Problem, "edited", "an edited section")
	principlesApproval := must(PrinciplesApprovalComment(3, "ada-pm", sha))
	eq(t, Needs.TakeCheck(body, []Comment{{Login: "ada-pm", Body: principlesApproval}}).Problem, "no_approval", "a principles approval is not a needs approval")
}

func TestTheNeedsFolderForm(t *testing.T) {
	_, items := needsBody()
	record := func(needs []Need, withNone bool) []byte {
		r := map[string]any{"schema_version": 1, "revision": 2, "sha256": NeedsSHA256(items), "needs": needs}
		if withNone {
			r["none"] = []string{"never"}
		}
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if got := NeedsFolderCheck(record(items, true)); got.State != "accepted" || !reflect.DeepEqual(got.Needs, items) {
		t.Errorf("%+v", got)
	}
	other := []Need{needOf("TN-01", "people", "Ten people.", "active", 1)}
	if got := NeedsFolderCheck(record(other, true)); got.State != "not_accepted" || !strings.Contains(got.Reason, "SHA-256 does not match") {
		t.Errorf("%+v", got)
	}
	eq(t, NeedsFolderCheck(record(items, false)).State, "not_accepted", "a record without its none list")
}

func TestTheNeedsShapeRules(t *testing.T) {
	people := func() Need { return needOf("TN-01", "people", needsPeople, "active", 1) }
	speed := people()
	speed.Kind = "speed"
	saidOnAPeopleNeed := people()
	by, on := "Jo", "2026-11-20"
	saidOnAPeopleNeed.SaidBy, saidOnAPeopleNeed.SaidOn = &by, &on
	noDay := givenNeed()
	noDay.SaidOn = nil
	badDay := givenNeed()
	day := "2026-13-01"
	badDay.SaidOn = &day
	marker := people()
	marker.Statement = "It holds <!-- x -->."
	twoLines := people()
	twoLines.Statement = "Two\nlines."
	for _, bad := range []Need{speed, saidOnAPeopleNeed, noDay, badDay, marker, twoLines} {
		if len(NeedProblems([]Need{bad})) == 0 {
			t.Errorf("%+v is not in Product Studio's shape", bad)
		}
	}
	if len(NeedProblems([]Need{people(), givenNeed()})) != 0 {
		t.Error("good needs have no problems")
	}
	if len(NeedsNoneProblems([]Need{people()}, []string{"people"})) == 0 {
		t.Error("a kind with an active need is not 'nothing to say'")
	}
	if len(NeedsNoneProblems(nil, []string{"never", "data"})) == 0 {
		t.Error("the kinds are listed in their own order")
	}
	retired := people()
	retired.Status = "retired"
	if got := NeedsNoneProblems([]Need{retired}, []string{"people"}); len(got) != 0 {
		t.Errorf("a retired need leaves its kind free: %v", got)
	}
}
