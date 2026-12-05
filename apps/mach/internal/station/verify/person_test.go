package verify

import (
	"encoding/json/v2"
	"mach/internal/testkit"
	"os"
	"strings"
	"testing"

	"mach/internal/store"
)

// From tests/test_after_release.py (PersonDecidesTest, SettingTest) and tests/test_verify_again.py (RoutingTest,
// CannotDriveTest): what a person decides about a verification, and an app that cannot be driven here.

const reason = "Only the live payment provider shows the receipt; it is checked on the first real order."
const why = "No company sign-in is set up for the app here, so every address answers 503."

var tried = []string{"--tried", "Read evidence/app-run.log: it says the sign-in settings are missing.",
	"--tried", "Asked /auth/login directly: it answered 503 with no redirect."}

// stopFor records every check but the unproven ones (and fails the failed), marks those unproven as MACH would at the
// cap, and finishes.
func (f *fx) stopFor(unproven, failed []string, verify map[string]any) map[string]any {
	f.t.Helper()
	if verify != nil {
		f.configure(verify)
	}
	for _, c := range targets {
		switch {
		case contains(failed, c):
			f.recordFail(c, "The receipt page showed the wrong total for the order.")
		case !contains(unproven, c):
			f.record(c)
		}
	}
	r := f.results()
	r.Unproven = map[string]Unproven{}
	for _, c := range append(append([]string{}, unproven...), failed...) {
		last := "checks/" + c + "/run.log"
		r.Unproven[c] = Unproven{Tries: 3, FailedTries: 3, LastOutput: &last, Reason: "its driver reached no verdict"}
	}
	if err := store.Write(f.ev(ResultsFile), r); err != nil {
		f.t.Fatal(err)
	}
	done, msg := f.finish()
	if done == nil {
		f.t.Fatal(msg)
	}
	return done
}

func TestAPersonMarksTheNamedChecksAndVerificationCountsThemAsDeferred(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	done := f.stopFor([]string{"R1", "R2"}, nil, nil)
	eq(t, done["status"], any(NeedsPerson))
	has(t, done["next"].(string), "after-release")
	// One check at a time: R2 still could not be proven, so the ticket still waits.
	first := f.ok("after-release", ticket, "--check", "R1", "--by", "Dana Smith", "--reason", reason)
	eq(t, first["status"], any(NeedsPerson))
	eq(t, join(strs(first["deferred"])), "R1")
	eq(t, join(strs(first["left"])), "R2")
	eq(t, f.cellJSON()["stage"], any("blocked"))
	second := f.ok("after-release", ticket, "--check", "R2", "--by", "Dana Smith", "--reason", reason, "--via", "floor")
	eq(t, second["status"], any(Pass))
	eq(t, len(strs(second["left"])), 0)
	s := f.summary()
	eq(t, s.Status, Pass)
	eq(t, join(s.OwedAfterRelease), "R1,R2")
	for _, c := range []string{"R1", "R2"} {
		d := s.Deferred[c]
		if d.Route != "person" || d.By != "Dana Smith" || d.Reason != reason {
			t.Fatal(d)
		}
		if _, ok := s.Checks[c]; ok {
			t.Fatal("a deferred check is recorded as passed")
		}
	}
	for _, line := range s.Failures {
		if strings.HasPrefix(line, "R1 (") || strings.HasPrefix(line, "R2 (") {
			t.Fatal("a deferred check is listed as failed")
		}
	}
	cell := f.cellJSON()
	eq(t, cell["stage"], any("verified"))
	eq(t, cell["verification"], any(Pass))
	eq(t, cell["proven_after_release"].(map[string]any)["R2"].(map[string]any)["via"], any("floor"))
	has(t, strs(second["owed_after_release"])[0], "R1 is owed after release: Dana Smith marked it proven after release")
}

func TestAFailedCheckOrOneThatIsNotUnprovenIsNeverLetThrough(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	eq(t, f.stopFor([]string{"R1"}, nil, nil)["status"], any(NeedsPerson))
	has(t, f.refused("unknown-item", "after-release", ticket, "--check", "AC-01", "--by", "Dana", "--reason", reason), "not among the checks that could not be proven")
	has(t, f.refused("no-reason", "after-release", ticket, "--check", "R1", "--by", "Dana", "--reason", " "), "--reason must give the person's reason")
	has(t, f.refused("by-missing", "after-release", ticket, "--check", "R1", "--reason", reason), "--by must name the person")
	f.p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	has(t, f.refused("not-a-person", "after-release", ticket, "--check", "R1", "--by", "Dana", "--reason", reason), "a person's decision")
	delete(f.p.Env, "MACH_EXECUTION_ID")
	eq(t, f.summary().Status, NeedsPerson) // nothing was recorded
	if _, ok := f.cellJSON()["proven_after_release"]; ok {
		t.Fatal("a refused decision was recorded")
	}
}

func TestAFailureBesideItIsAFailureAndNothingIsOfferedToDefer(t *testing.T) {
	f := built(t)
	f.start()
	eq(t, f.stopFor([]string{"R1"}, []string{"R2"}, nil)["status"], any(FailWithEvidence))
	has(t, f.refused("not-unproven", "after-release", ticket, "--check", "R2", "--by", "Dana", "--reason", reason), "is not stopped for checks that could not be proven")
}

func TestALaterVerificationKeepsThePersonsDecision(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	f.stopFor([]string{"R1"}, nil, nil)
	f.ok("after-release", ticket, "--check", "R1", "--by", "Dana Smith", "--reason", reason)
	f.setCell(map[string]any{"stage": "built"})
	f.start()
	done := f.stopFor([]string{"R1"}, nil, nil)
	eq(t, done["status"], any(Pass))
	has(t, strs(done["owed_after_release"])[0], "R1 is owed after release: Dana")
}

func TestOffByDefault(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	eq(t, f.stopFor([]string{"R1"}, nil, map[string]any{})["status"], any(NeedsPerson))
}

func TestOnItLetsUnprovenChecksThroughMarkedAsTheSetting(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	done := f.stopFor([]string{"R1"}, nil, map[string]any{"merge_with_unproven": true})
	eq(t, done["status"], any(Pass))
	eq(t, f.summary().Deferred["R1"].Route, "setting")
	has(t, strs(done["owed_after_release"])[0], "verify.merge_with_unproven let it through")
	for _, line := range owedWords(map[string]Deferred{"R1": {Route: "setting"}}) {
		hasNot(t, line, "—")
	}
}

func TestOnAFailedCheckStillFails(t *testing.T) {
	f := built(t)
	f.start()
	eq(t, f.stopFor([]string{"R1"}, []string{"R2"}, map[string]any{"merge_with_unproven": true})["status"], any(FailWithEvidence))
	if _, ok := f.summary().Deferred["R2"]; ok {
		t.Fatal("a failed check was deferred")
	}
}

func TestAPersonSetsAFailedVerdictAsideAndTheSameBuildIsVerifiedAgain(t *testing.T) {
	f := built(t)
	f.start()
	f.stopFor(nil, []string{"R2"}, nil)
	has(t, f.refused("by-missing", "again", ticket), "--by must name the person")
	f.p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	has(t, f.refused("not-a-person", "again", ticket, "--by", "Dana Smith"), "a person's decision")
	delete(f.p.Env, "MACH_EXECUTION_ID")
	done := f.ok("again", ticket, "--by", "Dana Smith")
	eq(t, done["status"], any("SET_ASIDE"))
	eq(t, done["was"], any(FailWithEvidence))
	eq(t, f.cellJSON()["stage"], any("built"))
	eq(t, f.cellJSON()["verification"], any(SetAside))
	has(t, f.refused("no-verdict", "again", ticket, "--by", "Dana Smith"), "has no verdict to set aside")
	f.start() // the earlier evidence is kept beside the new
	if _, err := os.Stat(f.ev("previous-1", SummaryFile)); err != nil {
		t.Fatal("the set-aside verdict was not kept")
	}
}

func TestOpenDrivenChecksBecomeUnprovenAndTheTicketStopsForAPerson(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	has(t, f.refused("no-reason", "cannot-drive", ticket, "--why", "503"), "--why must say")
	has(t, f.refused("not-tried", "cannot-drive", ticket, "--why", why), "One failed capture does not show")
	has(t, f.refused("not-tried", append([]string{"cannot-drive", ticket, "--why", why}, tried[:2]...)...), "One failed capture does not show")
	done := f.ok(append([]string{"cannot-drive", ticket, "--why", why}, tried...)...)
	eq(t, len(strs(done["tried"])), 2)
	eq(t, done["status"], any("RECORDED"))
	driven := strs(done["unproven"])
	if len(driven) == 0 {
		t.Fatal("nothing was marked")
	}
	for _, c := range targets {
		if !contains(driven, c) {
			f.record(c)
		}
	}
	finished, _ := f.finish()
	eq(t, finished["status"], any(NeedsPerson))
	has(t, finished["next"].(string), "verify-again")
	has(t, finished["next"].(string), "which MACH did not check")
	eq(t, f.cellJSON()["stage"], any("blocked"))
	eq(t, f.summary().CannotDrive.Why, why)
	findings := f.read(f.ev(FindingsFile))
	has(t, findings, "What stopped the app being driven")
	has(t, findings, "The verifier's explanation, which MACH did not check")
	// A person has the same build verified again, with no round used.
	again := f.ok("again", ticket, "--by", "Dana Smith")
	has(t, again["next"].(string), "No round was used")
	eq(t, f.cellJSON()["stage"], any("built"))
}

func TestTheSettingThatLetsUnprovenChecksMergeNeverLetsTheseThrough(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	f.configure(map[string]any{"merge_with_unproven": true})
	done := f.ok(append([]string{"cannot-drive", ticket, "--why", why}, tried...)...)
	for _, c := range targets {
		if !contains(strs(done["unproven"]), c) {
			f.record(c)
		}
	}
	finished, _ := f.finish()
	eq(t, finished["status"], any(NeedsPerson))
}

func TestMACHSaysWhichNamedSettingsAreSetWhereItStartsTheAppAndNeverTheirValues(t *testing.T) {
	f := fromSerial(t, "built")
	f.start()
	said := "MACH keeps EXPLORER_OIDC_CLIENT_SECRET from the app, so the sign-in gives no session cookie."
	words := []string{"--tried", "Captured AC-01: the sign-in came back with no session cookie.",
		"--tried", "Asked /load directly: 503. EXPLORER_OIDC_ISSUER may be missing too."}
	t.Setenv("EXPLORER_OIDC_CLIENT_SECRET", "placeholder-not-shown")
	t.Setenv("EXPLORER_OIDC_ISSUER", "")
	os.Unsetenv("EXPLORER_OIDC_ISSUER")
	done := f.ok(append([]string{"cannot-drive", ticket, "--why", said}, words...)...)
	has(t, done["mach_saw"].(string), "Set where MACH starts the app: EXPLORER_OIDC_CLIENT_SECRET.")
	has(t, done["mach_saw"].(string), "Not set there: EXPLORER_OIDC_ISSUER.")
	has(t, done["check_your_words"].(string), "EXPLORER_OIDC_CLIENT_SECRET is set where MACH starts the app")
	data, _ := json.Marshal(done)
	hasNot(t, string(data)+f.read(f.ev(ResultsFile)), "placeholder-not-shown")
	// A later sentence replaces the first.
	again := f.ok(append([]string{"cannot-drive", ticket, "--why", why}, tried...)...)
	if _, ok := again["check_your_words"]; ok {
		t.Fatal("the later sentence was checked against the earlier one's names")
	}
	eq(t, f.results().CannotDrive.Why, why)
}

func TestACheckRecordedAsFailedStaysFailed(t *testing.T) {
	f := built(t)
	f.start()
	for _, c := range targets {
		f.recordFail(c, "The receipt page showed the wrong total for the order.")
	}
	has(t, f.refused("nothing-open", append([]string{"cannot-drive", ticket, "--why", why}, tried...)...), "already has a result")
}
