package config

import (
	"strings"
	"testing"

	"mach/internal/store"
)

// verify.sign_in is read as given; not set, it is nil. A secret's value, or a field that is not a name or a role, is
// refused with what to do; the values themselves are never repeated.
func TestSignInIsReadAndASecretIsRefused(t *testing.T) {
	if Default().Verify.SignIn != nil {
		t.Fatal("verify.sign_in is set by default")
	}
	project := t.TempDir()
	write := func(text string) *SignIn {
		t.Helper()
		if err := store.WriteFile(store.In(project).Config(), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		c, problems, err := Read(project)
		if err != nil || len(problems) > 0 {
			t.Fatalf("%v %v", err, problems)
		}
		return c.Verify.SignIn
	}
	s := write(`{"verify": {"sign_in": {"kind": "stand-in", "how": "Open /test/sign-in?user=pat to be signed in as pat.", "env": ["TEST_SIGN_IN_KEY"],
		"users": [{"name": "pat", "role": "member"}, {"name": "ada", "role": "admin"}]}}}`)
	if s == nil || s.Kind != "stand-in" || len(s.Users) != 2 || s.Users[1].Role != "admin" || len(s.Problems()) != 0 {
		t.Fatalf("%+v %v", s, s.Problems())
	}
	if write(`{"verify": {"sign_in": null}}`) != nil {
		t.Fatal("null is set")
	}
	cases := map[string]string{
		`{"kind": "magic"}`:    "must be one of none, stand-in, test-accounts",
		`{"kind": "stand-in"}`: "verify.sign_in.how is empty",
		`{"kind": "stand-in", "how": "POST /login with token ghp_` + strings.Repeat("a", 36) + `"}`:                                             "Put the value in the environment",
		`{"kind": "test-accounts", "how": "Sign in at /login.", "env": ["PASSWORD=hunter2"]}`:                                                   "names only",
		`{"kind": "test-accounts", "how": "Sign in at /login.", "users": [{"name": "pat", "password": "x"}]}`:                                   "holds password",
		`{"kind": "test-accounts", "how": "Sign in at /login.", "users": [{"name": "pat", "role": "sk-live-` + strings.Repeat("b", 24) + `"}]}`: "looks like it holds a secret",
	}
	for given, want := range cases {
		s := write(`{"verify": {"sign_in": ` + given + `}}`)
		said := strings.Join(s.Problems(), " ")
		if !strings.Contains(said, want) {
			t.Errorf("%s: %q", given, said)
		}
		if strings.Contains(said, "hunter2") || strings.Contains(said, "ghp_") || strings.Contains(said, "sk-live") {
			t.Errorf("a value was repeated: %q", said)
		}
	}
	if none := write(`{"verify": {"sign_in": {"kind": "none"}}}`); len(none.Problems()) != 0 {
		t.Fatal(none.Problems())
	}
}
