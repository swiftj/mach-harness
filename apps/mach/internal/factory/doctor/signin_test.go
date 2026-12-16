package doctor

import (
	"strings"
	"testing"
)

// 0.53.0: a project whose app has users and has not said how a check signs in for verification gets a note saying what
// to add; never a warning. A setting that cannot be used (a secret in it) is a warning with what to do.
func TestTheSignInRow(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(map[string]any{"app_type": "web"})
	rows := w.session(Options{}).checkSignIn()
	if len(rows) != 1 || rows[0].Status != OK || !strings.Contains(rows[0].Detail, "verify.sign_in is not set in .factory/config.json") ||
		!strings.Contains(rows[0].Detail, `"sign_in": {"kind": "stand-in"`) {
		t.Fatalf("%+v", rows)
	}
	if strings.ContainsAny(rows[0].Detail, "—–") {
		t.Fatal(rows[0].Detail)
	}
	w.config(map[string]any{"app_type": "web", "verify": map[string]any{"sign_in": map[string]any{"kind": "test-accounts",
		"how": "Sign in at /login with the token ghp_" + strings.Repeat("d", 36) + "."}}})
	rows = w.session(Options{}).checkSignIn()
	if len(rows) != 1 || rows[0].Status != Warn || rows[0].Fix == "" || !strings.Contains(rows[0].Detail, "verify.sign_in.env") ||
		strings.Contains(rows[0].Detail, "ghp_") {
		t.Fatalf("%+v", rows)
	}
	w.config(map[string]any{"app_type": "web", "verify": map[string]any{"sign_in": map[string]any{"kind": "stand-in",
		"how": "Open /test/sign-in?user=pat.", "users": []map[string]string{{"name": "pat", "role": "member"}}}}})
	if rows = w.session(Options{}).checkSignIn(); len(rows) != 1 || rows[0].Status != OK || !strings.Contains(rows[0].Detail, "1 test identity") {
		t.Fatalf("%+v", rows)
	}
	// An app with no users, or whose type cannot be told, says nothing.
	w.config(map[string]any{"app_type": "library"})
	if rows = w.session(Options{}).checkSignIn(); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
}
