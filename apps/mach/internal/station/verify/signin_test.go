package verify

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"mach/internal/testkit"
)

// 0.53.0: verify.sign_in, how a check signs in when the app is run for verification. MACH hands it to the verifier and
// signs in to nothing itself; a stop over checks that could not be driven because nobody could sign in names it.

var signInStandIn = map[string]any{"kind": "stand-in", "how": "Open /test/sign-in?user=pat to be signed in as pat.", "env": []string{"MACH_TEST_SIGN_IN_KEY"},
	"users": []map[string]string{{"name": "pat", "role": "member"}}}

func TestStartHandsTheVerifierHowToSignIn(t *testing.T) {
	f := built(t)
	f.configure(map[string]any{"sign_in": signInStandIn})
	started := f.start()
	if started["driver_tools"] == nil {
		t.Skip("this fixture drives nothing")
	}
	brief, _ := started["sign_in"].(map[string]any)
	if brief["set"] != true || brief["kind"] != "stand-in" || brief["how"] != signInStandIn["how"] || !strings.Contains(brief["said"].(string), "MACH signs in to nothing itself") {
		t.Fatalf("%v", brief)
	}
	if notSet := strs(brief["env_not_set"]); len(notSet) != 1 || notSet[0] != "MACH_TEST_SIGN_IN_KEY" {
		t.Fatalf("%v", brief)
	}

	f.configure(map[string]any{})
	brief, _ = f.start()["sign_in"].(map[string]any)
	if brief["set"] != false || !strings.Contains(brief["said"].(string), "has not told MACH how a check signs in (verify.sign_in)") {
		t.Fatalf("%v", brief)
	}

	secret := "ghp_" + strings.Repeat("c", 36)
	f.configure(map[string]any{"sign_in": map[string]any{"kind": "test-accounts", "how": "POST /login with the token " + secret + "."}})
	started = f.start()
	brief, _ = started["sign_in"].(map[string]any)
	if brief["how"] != nil || len(strs(brief["refused"])) == 0 || !strings.Contains(brief["said"].(string), "name the setting in verify.sign_in.env") {
		t.Fatalf("%v", brief)
	}
	if strings.Contains(f.read(f.cell(StartFile)), secret) {
		t.Fatal("a secret reached the verifier's brief")
	}
}

// Nobody could sign in and the project never said how: MACH's own sentence names the setting, beside the verifier's
// explanation, which stays marked as the verifier's and is recorded exactly as given.
func TestAStopOverSigningInNamesTheSetting(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.start()
	done := f.ok(append([]string{"cannot-drive", ticket, "--why", why}, tried...)...)
	note, _ := done["sign_in"].(string)
	if !strings.Contains(note, "This project has not told MACH how to sign in for verification") || !strings.Contains(note, `"sign_in": {"kind": "stand-in"`) {
		t.Fatalf("%q", note)
	}
	for _, c := range targets {
		if !contains(strs(done["unproven"]), c) {
			f.record(c)
		}
	}
	finished, _ := f.finish()
	next := finished["next"].(string)
	for _, want := range []string{"which MACH did not check", "verify.sign_in", "verify-again", "after-release"} {
		has(t, next, want)
	}
	has(t, f.read(f.ev(FindingsFile)), "This project has not told MACH how to sign in")
	summary := f.summary()
	if summary.CannotDrive.Why != why || summary.CannotDrive.SignIn != note {
		t.Fatalf("%+v", summary.CannotDrive)
	}
	data, _ := json.Marshal(summary.CannotDrive)
	if strings.Contains(summary.CannotDrive.Why, "verify.sign_in") || !strings.Contains(string(data), `"sign_in":`) {
		t.Fatalf("the verifier's words and MACH's are mixed: %s", data)
	}
	for _, word := range []string{"—", "–"} {
		if strings.Contains(next+note, word) {
			t.Fatalf("a dash in %q", next)
		}
	}
}

// The project said how to sign in, or nothing about signing in stopped the app: nothing is added.
func TestNoSignInSentenceWhenTheProjectSaidHow(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.configure(map[string]any{"sign_in": signInStandIn})
	f.start()
	if done := f.ok(append([]string{"cannot-drive", ticket, "--why", why}, tried...)...); done["sign_in"] != nil {
		t.Fatalf("%v", done["sign_in"])
	}
}

func TestNoSignInSentenceWhenSigningInIsNotTheCause(t *testing.T) {
	testkit.NeedsPython(t)
	g := built(t)
	g.start()
	other := []string{"--tried", "Read evidence/app-run.log: the payment service did not answer.", "--tried", "Asked /health directly: it answered 503."}
	done := g.ok(append([]string{"cannot-drive", ticket, "--why", "The payment service the app needs does not answer here, so every address answers 503."}, other...)...)
	if done["sign_in"] != nil {
		t.Fatalf("%v", done["sign_in"])
	}
}
