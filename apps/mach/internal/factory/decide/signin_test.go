package decide

import (
	"strings"
	"testing"
)

// 0.53.0: a ticket stopped because the app could not be driven while nobody could sign in. Its situation says, in MACH's
// own words, that the project has not said how to sign in for verification and names the setting, beside the
// verifier's explanation (marked as the verifier's) and the usual choices.
func (f *fx) cannotDriveSigningIn(signIn string) {
	f.escalated()
	f.write(ticket, "evidence/summary.json", map[string]any{"status": "NEEDS_PERSON", "checks": map[string]any{},
		"unproven_checks": map[string]any{"AC-01": map[string]any{"reason": "the app could not be driven here"}},
		"cannot_drive": map[string]any{"why": "No company sign-in is set up here, so every address answers 503.", "tried": []string{"Asked /login: 503."},
			"seen": map[string]any{"set": []string{}, "not_set": []string{}}, "sign_in": signIn}})
}

func TestTheSituationNamesTheSignInSettingWhenNobodyCouldSignIn(t *testing.T) {
	f := newFx(t)
	f.cannotDriveSigningIn("recorded by the verify station")
	item := f.one(ticket)
	s := item.Situation
	if !strings.Contains(s.CannotDriveSignIn, "has not told MACH how to sign in for verification") || !strings.Contains(s.CannotDriveSignIn, `"sign_in": {"kind": "stand-in"`) {
		t.Fatalf("%q", s.CannotDriveSignIn)
	}
	for _, want := range []string{"Its explanation, which MACH did not check", "verify.sign_in", "Verify again", "proven after release"} {
		if !strings.Contains(s.Summary, want) {
			t.Fatalf("no %q in %q", want, s.Summary)
		}
	}
	if strings.Contains(s.Summary, "recorded by the verify station") {
		t.Fatal("text from the ticket's files was said as MACH's")
	}
	have := map[string]bool{}
	for _, o := range item.Options {
		have[o.Key] = true
	}
	if !have["verify-again"] || !have["after-release"] {
		t.Fatalf("%v", keys(item))
	}

	// Once the project has said how, the sentence is not said again.
	g := newFx(t)
	g.cannotDriveSigningIn("recorded by the verify station")
	g.config(map[string]any{"verify": map[string]any{"sign_in": map[string]any{"kind": "stand-in", "how": "Open /test/sign-in to be signed in."}}})
	if s := g.one(ticket).Situation; s.CannotDriveSignIn != "" || strings.Contains(s.Summary, "verify.sign_in") {
		t.Fatalf("%q", s.Summary)
	}
	// A stop the verify station did not tie to signing in says nothing of it.
	h := newFx(t)
	h.cannotDriveSigningIn("")
	if s := h.one(ticket).Situation; s.CannotDriveSignIn != "" {
		t.Fatalf("%q", s.CannotDriveSignIn)
	}
}
