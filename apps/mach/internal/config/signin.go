package config

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"mach/internal/scan"
	"mach/internal/store"
)

// SignIn is verify.sign_in: how a check signs in when the app is run for verification. It is small on purpose: what
// kind of way in the project has, one or two sentences saying it in the project's words, the names of the settings
// that way needs, and the test identities a check may sign in as. Never a value: a password, a key or a token stays in
// the environment of the session MACH runs in, and only its name is written here.
type SignIn struct {
	// Kind is "none" (the app has no sign-in), "stand-in" (a local stand-in signs a test user in, in place of the
	// real identity provider) or "test-accounts" (test identities sign in through the app's own sign-in).
	Kind string `json:"kind"`
	// How is the route or command that signs a test user in, in one or two sentences.
	How string `json:"how,omitzero"`
	// Env are the names of the environment settings the way in needs. Names only.
	Env []string `json:"env,omitzero"`
	// Users are the test identities a check may sign in as, each with a role. No secret.
	Users []SignInUser `json:"users,omitzero"`
	Rest  store.Rest   `json:"-"`
}

// SignInUser is one test identity: a name and a role, nothing else.
type SignInUser struct {
	Name string     `json:"name"`
	Role string     `json:"role"`
	Rest store.Rest `json:"-"`
}

// SignInKinds are the kinds verify.sign_in may have.
var SignInKinds = []string{"none", "stand-in", "test-accounts"}

const signInTextLimit = 600

var envNameRE = regexp.MustCompile(`\A[A-Za-z_][A-Za-z0-9_]{0,63}\z`)

// SignInExample is the two lines a person adds to .factory/config.json's verify section, said wherever MACH asks for
// the setting.
const SignInExample = `"sign_in": {"kind": "stand-in", "how": "Open /test/sign-in?user=pat to be signed in as pat.",` + "\n" +
	`            "env": ["TEST_SIGN_IN_KEY"], "users": [{"name": "pat", "role": "member"}]}`

// SignInUnsetWords is MACH's own sentence, never the verifier's, for a stop over checks that could not be driven
// because nobody could sign in: this project has not said how to sign in for verification, with the setting and a
// two-line example. The verify station records it and `mach decide` says it.
func SignInUnsetWords() string {
	return "This project has not told MACH how to sign in for verification. Add verify.sign_in to .factory/config.json, for example:\n" +
		SignInExample + "\n" +
		"Names of settings only, never their values: a password or key stays in the environment of the session MACH runs in."
}

// Problems are why verify.sign_in cannot be used as written, each saying what to do; none when it can. A value that
// looks like a secret (by the secrets scan's shapes) is refused: it belongs in the environment, named in env.
func (s *SignIn) Problems() []string {
	if s == nil {
		return nil
	}
	var out []string
	known := false
	for _, k := range SignInKinds {
		known = known || s.Kind == k
	}
	if !known {
		out = append(out, fmt.Sprintf("verify.sign_in.kind is %q; it must be one of %s.", s.Kind, strings.Join(SignInKinds, ", ")))
	}
	if s.Kind != "none" && strings.TrimSpace(s.How) == "" {
		out = append(out, "verify.sign_in.how is empty; say in one or two sentences the route or command that signs a test user in.")
	}
	if len([]rune(s.How)) > signInTextLimit {
		out = append(out, fmt.Sprintf("verify.sign_in.how is longer than %d characters; say it in one or two sentences.", signInTextLimit))
	}
	if kinds := scan.InText(s.How); len(kinds) > 0 {
		out = append(out, fmt.Sprintf("verify.sign_in.how looks like it holds a secret (%s). Put the value in the environment of the session MACH "+
			"runs in, and name the setting in verify.sign_in.env instead.", strings.Join(kinds, ", ")))
	}
	for i, name := range s.Env {
		if !envNameRE.MatchString(name) {
			// Not repeated: an entry that is not a name may hold a value.
			out = append(out, fmt.Sprintf("verify.sign_in.env[%d] is not a setting's name. List names only, such as TEST_SIGN_IN_KEY; "+
				"the values stay in the environment of the session MACH runs in.", i))
		}
	}
	for i, u := range s.Users {
		where := fmt.Sprintf("verify.sign_in.users[%d]", i)
		if strings.TrimSpace(u.Name) == "" || strings.TrimSpace(u.Role) == "" {
			out = append(out, where+" needs a name and a role, such as {\"name\": \"pat\", \"role\": \"member\"}.")
		}
		if len(u.Rest) > 0 {
			out = append(out, fmt.Sprintf("%s holds %s; a test identity holds a name and a role only. Put any password or key in the "+
				"environment of the session MACH runs in, and name the setting in verify.sign_in.env.", where, strings.Join(slices.Sorted(maps.Keys(u.Rest)), ", ")))
		}
		if kinds := scan.InText(u.Name + "\n" + u.Role); len(kinds) > 0 {
			out = append(out, fmt.Sprintf("%s looks like it holds a secret (%s). Put the value in the environment of the session MACH runs in, "+
				"and name the setting in verify.sign_in.env instead.", where, strings.Join(kinds, ", ")))
		}
	}
	return out
}
