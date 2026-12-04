package work

import (
	"os"
	"strings"
	"testing"

	"mach/internal/risk"
	"mach/internal/testkit"
)

// groomedAt grooms and finalizes LOCAL-001 with intent.md's '## Risk' section as given.
func groomedAt(t *testing.T, p *testkit.Project, riskSection string) *Ticket {
	t.Helper()
	info := groom(t, p)
	intent := strings.Replace(testIntent, "- **Tier:** Medium\n- **Reason:** Ordinary product behaviour.\n", riskSection, 1)
	if err := os.WriteFile(info["intent_path"].(string), []byte(intent), 0o644); err != nil {
		t.Fatal(err)
	}
	answerOf(p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/SLICE-001-invite-teammate.md"))
	return ticket(t, p, "LOCAL-001")
}

const highSection = "- **Tier:** High\n- **Rule:** server-auth\n- **Reason:** It changes the server's check of who may invite.\n"

// Every High says why: the ticket's record holds the rule's code and its reason, and status shows them.
func TestAHighTierSaysWhy(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := groomedAt(t, p, highSection)
	cell := cellOf(t, tk)
	why := cell.RiskReason
	if Val(cell.Risk) != "High" || why == nil || why.Code != risk.CodeServerAuth || why.SetBy != "grooming" ||
		why.Reason != "It changes the server's check of who may invite." || why.At == "" {
		t.Fatalf("%+v %+v", cell.Risk, why)
	}
	status := answerOf(p.Mach("intent", "status", "LOCAL-001"))
	if words, _ := status["risk_words"].(string); !strings.Contains(words, "High risk (server-auth)") {
		t.Errorf("status says %q", words)
	}
	if reason, _ := status["risk_reason"].(map[string]any); reason["code"] != risk.CodeServerAuth {
		t.Errorf("status holds %v", status["risk_reason"])
	}
}

// Grooming that names no rule is recorded as grooming's own judgement; a rule MACH does not know is a problem.
func TestAGroomedTierWithoutARule(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := groomedAt(t, p, "- **Tier:** High\n- **Reason:** It deletes old invitations.\n")
	if why := cellOf(t, tk).RiskReason; why == nil || why.Code != risk.CodeGroomed || why.Reason != "It deletes old invitations." {
		t.Fatalf("%+v", why)
	}
	path := tk.Path("intent.md")
	os.WriteFile(path, []byte(strings.Replace(testIntent, "- **Tier:** Medium\n", "- **Tier:** High\n- **Rule:** login-page\n", 1)), 0o644)
	problems, _ := (&station{n: standIns()}).checkIntent(path, intentFields)
	if !strings.Contains(strings.Join(problems, "\n"), "Rule must be one of") {
		t.Errorf("%v", problems)
	}
}

// A person lowers a tier, with who, when and why on the record; never inside a supervised Factory execution.
func TestAPersonLowersATier(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := groomedAt(t, p, highSection)

	p.Env[ExecutionEnv] = "exec-1"
	p.Mach("intent", "risk", "LOCAL-001", "Medium", "--by", "Dana Smith", "--why", "Only the invite screen changes.").Refused("person-only")
	delete(p.Env, ExecutionEnv)
	if Val(cellOf(t, tk).Risk) != "High" || len(cellOf(t, tk).RiskByPerson) != 0 {
		t.Fatal("a refused lowering changed the ticket")
	}
	for _, args := range [][]string{{"Medium", "--by", "Dana Smith"}, {"Lowest", "--by", "Dana Smith", "--why", "Only the screen."}} {
		if r := p.Mach(append([]string{"intent", "risk", "LOCAL-001"}, args...)...); r.Code != 2 {
			t.Errorf("%v: ended with %d, not a usage error: %s", args, r.Code, r.Stdout)
		}
	}
	p.Mach("intent", "risk", "LOCAL-001", "Medium", "--by", "Dana Smith", "--why", "ok").Refused("why-missing")
	p.Mach("intent", "risk", "LOCAL-001", "high", "--by", "Dana Smith", "--why", "Still the same.").Refused("risk-unchanged")

	got := answerOf(p.Mach("intent", "risk", "LOCAL-001", "medium", "--by", "Dana Smith", "--why", "Only the invite screen changes."))
	if got["status"] != "RECORDED" || got["risk"] != "Medium" || got["from"] != "High" {
		t.Fatalf("%v", got)
	}
	cell := cellOf(t, tk)
	p0 := cell.PersonTier()
	if Val(cell.Risk) != "Medium" || p0 == nil || p0.From != "High" || p0.To != "Medium" || p0.By != "Dana Smith" ||
		p0.Why != "Only the invite screen changes." || p0.Via != "terminal" || !strings.HasPrefix(p0.At, "2026-12-04T09:") {
		t.Fatalf("%+v %+v", cell.Risk, p0)
	}
	if cell.RiskReason == nil || cell.RiskReason.Code != risk.CodePersonLower || cell.RiskReason.SetBy != "person" ||
		!strings.Contains(cell.RiskReason.Reason, "Only the invite screen changes.") {
		t.Errorf("%+v", cell.RiskReason)
	}
	// Finalizing the spec again keeps the person's tier over grooming's.
	answerOf(p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/SLICE-001-invite-teammate.md"))
	if cell := cellOf(t, tk); Val(cell.Risk) != "Medium" || cell.RiskReason.Code != risk.CodePersonLower {
		t.Errorf("finalizing again undid the person's tier: %v %+v", Val(cell.Risk), cell.RiskReason)
	}
}

// The plan check accepts a tier lower than grooming's only when a person lowered it; the plan may still raise it.
func TestThePlanMayGoBelowGroomingOnlyOnAPersonsWord(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := groomedAt(t, p, highSection)
	medium := testPlan // its tier is Medium
	high := strings.Replace(testPlan, "**Risk tier:** Medium", "**Risk tier:** High", 1)
	low := strings.Replace(testPlan, "**Risk tier:** Medium", "**Risk tier:** Low", 1)

	os.WriteFile(tk.Path("plan.md"), []byte(medium), 0o644)
	msg, _ := p.Mach("intent", "check-plan", "LOCAL-001").Refused("plan-invalid")
	if !strings.Contains(msg, "never lower it") || !strings.Contains(msg, "Only a person lowers it") {
		t.Errorf("%s", msg)
	}
	answerOf(p.Mach("intent", "risk", "LOCAL-001", "Medium", "--by", "Dana Smith", "--why", "Only the invite screen changes."))
	got := answerOf(p.Mach("intent", "check-plan", "LOCAL-001"))
	if got["status"] != "PLANNED" || got["risk"] != "Medium" {
		t.Fatalf("%v", got)
	}
	if reason, _ := got["risk_reason"].(map[string]any); reason["code"] != risk.CodePersonLower {
		t.Errorf("the answer says %v", got["risk_reason"])
	}
	// A plan that asks for High again asks for no more than the person lowered it from: their tier holds.
	os.WriteFile(tk.Path("plan.md"), []byte(high), 0o644)
	got = answerOf(p.Mach("intent", "check-plan", "LOCAL-001"))
	if got["risk"] != "Medium" || got["risk_held"] == nil || Val(cellOf(t, tk).Risk) != "Medium" {
		t.Errorf("%v", got)
	}
	// Below the person's tier is the plan lowering it, and refused.
	os.WriteFile(tk.Path("plan.md"), []byte(low), 0o644)
	msg, _ = p.Mach("intent", "check-plan", "LOCAL-001").Refused("plan-invalid")
	if !strings.Contains(msg, "Dana Smith set the tier to Medium") {
		t.Errorf("%s", msg)
	}
}

// A plan that raises the tier records why: the first High file by the risk rule, or the project's own enforcement
// point named in its settings.
func TestAPlanRaisesTheTierWithTheRuleThatMadeItHigh(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, settings, file, code string
	}{
		{"a server check", "", "app/auth/session.py", risk.CodeServerAuth},
		{"an enforcement point", `{"risk": {"enforcement_points": ["app/gates/"]}}`, "app/gates/invite.py", risk.CodeProjectPoint},
		{"no High file", "", "app/invite.py", risk.CodePlanned},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := project(t)
			if c.settings != "" {
				p.Write(".factory/config.json", c.settings)
			}
			tk := checkPlanReady(t, p, strings.NewReplacer("**Risk tier:** Medium", "**Risk tier:** High", "app/invite.py", c.file).Replace(testPlan))
			got := answerOf(p.Mach("intent", "check-plan", "LOCAL-001"))
			why := cellOf(t, tk).RiskReason
			if got["risk"] != "High" || why == nil || why.Code != c.code || why.SetBy != "plan" {
				t.Fatalf("%v %+v", got, why)
			}
			if c.code != risk.CodePlanned && why.File != c.file {
				t.Errorf("the file is %q", why.File)
			}
		})
	}
}

// A security scan's label holds the tier up until a person lowers it.
func TestAScanFloorHoldsUntilAPersonLowersIt(t *testing.T) {
	t.Parallel()
	p := project(t)
	p.Write(".factory/inbox/LOCAL-001.json", `{"labels": ["security-scan", "risk-high"]}`)
	tk := groomedAt(t, p, "- **Tier:** Medium\n- **Reason:** A missing check on the invite form.\n")
	cell := cellOf(t, tk)
	if Val(cell.Risk) != "High" || cell.RiskFloor == nil || cell.RiskReason == nil || cell.RiskReason.Code != risk.CodeScanFloor {
		t.Fatalf("%v %+v %+v", Val(cell.Risk), cell.RiskFloor, cell.RiskReason)
	}
	answerOf(p.Mach("intent", "risk", "LOCAL-001", "Medium", "--by", "Dana Smith", "--why", "The finding is in a client-side form check."))
	answerOf(p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/SLICE-001-invite-teammate.md"))
	cell = cellOf(t, tk)
	if Val(cell.Risk) != "Medium" || cell.RiskFloor != nil || cell.RiskReason.Code != risk.CodePersonLower {
		t.Errorf("%v %+v %+v", Val(cell.Risk), cell.RiskFloor, cell.RiskReason)
	}
}

// A record 0.38.1 wrote has no risk_reason and no risk_by_person, and reads and writes back as it was.
func TestOldRecordsReadWithoutAReason(t *testing.T) {
	t.Parallel()
	p := fixture(t, "waiting-on-dependency")
	tk := ticket(t, p, "2")
	cell := cellOf(t, tk)
	if Val(cell.Risk) != "High" || cell.RiskReason != nil || cell.PersonTier() != nil || cell.RiskWords() != "High risk." {
		t.Fatalf("%+v", cell)
	}
	if _, err := tk.Update(func(*Cell) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p.Read(".factory/worktrees/2/cell.json"), "risk_reason") {
		t.Error("an old record gained a reason nobody gave")
	}
}

// The small-change rule carries each High file's code.
func TestSmallPlanRulesCarryTheCode(t *testing.T) {
	t.Parallel()
	f := risk.Facts{AppType: "web"}
	judge := func(file string) risk.Judgement { return risk.Judge(file, f, risk.Settings{}) }
	v := JudgePlanBy([]string{"src/pages/Login.tsx", "src/auth/tokenStorage.ts"}, nil, nil, judge, defaultLimits)
	if Val(v.Rule) != "high-risk-file" || len(v.HighRisk) != 1 || v.HighRisk[0].File != "src/auth/tokenStorage.ts" || v.HighRisk[0].Code != risk.CodeClientToken {
		t.Errorf("%+v", v)
	}
	if v := JudgePlanBy([]string{"src/pages/Login.tsx", "src/hooks/useSession.ts"}, nil, nil, judge, defaultLimits); !v.Small {
		t.Errorf("a login screen in a single-page app keeps a change small: %+v", v)
	}
}
