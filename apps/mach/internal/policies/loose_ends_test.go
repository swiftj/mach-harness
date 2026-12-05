package policies

// 0.38.1's tests/test_mach_loose_ends.py::OwnerCheckTest: the name given for an acceptance, checked against the pack's owner
// where that can be done without GitHub. The command's side (recorded, exported, the project's list read from the
// settings) is in internal/work.

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/config"
	"mach/internal/refusal"
)

const loginsOwner = "Data protection officer (@Dana, @lee)"

func TestTheOwnerGrammarTakesAListOfLogins(t *testing.T) {
	record := Parse(packText(pack{owner: loginsOwner}), "p", "privacy")
	if len(record.Problems) != 0 || record.OwnerHandle == nil || *record.OwnerHandle != "@Dana, @lee" {
		t.Fatalf("%v %v", record.Problems, record.OwnerHandle)
	}
	for _, c := range []struct {
		owner string
		want  []string
	}{
		{loginsOwner, []string{"dana", "lee"}},
		{owner, nil},                            // a team cannot be checked without GitHub
		{"Privacy (@acme/privacy, @dana)", nil}, // nor a team beside logins
		{"Brand team", nil},
	} {
		if got := OwnerLogins(c.owner); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", c.owner, got)
		}
	}
	if problems := Parse(packText(pack{owner: "DPO (@dana,, @lee)"}), "p", "privacy").Problems; !strings.Contains(strings.Join(problems, " "), "not a role or team") {
		t.Fatal(problems)
	}
}

func TestOwnerCheckRules(t *testing.T) {
	for _, c := range []struct {
		owner, by string
		allowed   []string
		want      string
	}{
		{loginsOwner, "DANA", nil, CheckedOwner},
		{loginsOwner, "@lee", nil, CheckedOwner},
		{loginsOwner, "privacy-lead", []string{"@Privacy-Lead"}, CheckedList},
		{owner, "Anyone at all", nil, NotChecked},
		{owner, "Privacy-Lead", []string{"privacy-lead"}, CheckedList},
	} {
		if got, err := OwnerCheck(c.owner, c.by, c.allowed); err != nil || got != c.want {
			t.Errorf("%s by %s: %q %v", c.owner, c.by, got, err)
		}
	}
	_, err := OwnerCheck(loginsOwner, "Data protection officer", nil)
	if r, ok := refusal.As(err); !ok || r.Code != "policy-acceptance-invalid" || !strings.Contains(r.Message, "@dana, @lee") {
		t.Fatal(err)
	}
	if _, err := OwnerCheck(owner, "Someone else", []string{"privacy-lead"}); !refusal.Is(err, "policy-acceptance-invalid") {
		t.Fatal(err)
	}

	if got, err := AcceptBy(config.Policies{}); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if got, err := AcceptBy(config.Policies{AcceptBy: []string{" privacy  lead "}}); err != nil || !slices.Equal(got, []string{"privacy lead"}) {
		t.Fatal(got, err)
	}
	// A blank name is refused. A value that is not a list of text ("dana", [3]) is the typed settings' to report;
	// internal/work TestTheProjectsAcceptByListIsReadFromTheSettings shows what the command does with it.
	if _, err := AcceptBy(config.Policies{AcceptBy: []string{""}}); !refusal.Is(err, "policy-setting") {
		t.Fatal(err)
	}
	if !strings.Contains(AcceptGuard, "accident, not forgery") {
		t.Fatal(AcceptGuard)
	}
}

func TestANameInBracketsIsRefusedSoOnlyAcceptWritesTheCheck(t *testing.T) {
	text := concernWith(fixture(t), loginsOwner, packText(pack{owner: loginsOwner}))
	if _, _, err := Accept(text, "POL-privacy-02", "dana (checked against the pack's owner)", "Accepted for the pilot only.", on, nil); !refusal.Is(err, "policy-acceptance-invalid") {
		t.Fatal(err)
	}
	accepted, check, err := Accept(text, "POL-privacy-02", "dana", "Accepted for the pilot only.", on, nil)
	if err != nil || check != CheckedOwner || !strings.Contains(accepted, "accepted by dana (checked against the pack's owner) on 2026-11-20") {
		t.Fatal(check, err)
	}
}

// concernWith is test_mach_policy_packs.py concern(text, owner=..., pack=...): the concern naming this owner, citing this
// pack's digest.
func concernWith(text, owner, packText string) string {
	return withSection(text, "- **POL-privacy** (sha256 "+shortOf(packText)+"): Concerns.\n  - **POL-privacy-02**: \""+statement2+
		"\" **Cannot be met:** The email service sits outside the EU. **Owner:** "+owner+". **Resolution:** open.")
}
