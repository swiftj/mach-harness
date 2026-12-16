package verify

import (
	"regexp"
	"strings"

	"mach/internal/config"
)

// Signing in for verification (0.53.0). A project says in verify.sign_in how a check signs in when the app is run for
// verification; MACH hands that to the verifier in verify-start.json and signs in to nothing itself. When the app could
// not be driven and signing in is what stopped it, while the project has not said how, the person's stop says so and
// names the setting.

// SignInBrief is verify.sign_in as the verifier gets it: the project's words, the names of the settings the way in
// needs and which of them are set where MACH starts the app (names only, never a value), and what to do.
type SignInBrief struct {
	Set       bool                `json:"set"`
	Kind      string              `json:"kind,omitzero"`
	How       string              `json:"how,omitzero"`
	Env       []string            `json:"env,omitzero"`
	EnvSet    []string            `json:"env_set,omitzero"`
	EnvNotSet []string            `json:"env_not_set,omitzero"`
	Users     []config.SignInUser `json:"users,omitzero"`
	Refused   []string            `json:"refused,omitzero"`
	Said      string              `json:"said"`
}

// signInRE is how the verifier's words, or a check's own lines, say that signing in is involved.
var signInRE = regexp.MustCompile(`(?i)\b(?:sign(?:s|ed|ing)?[ -]?(?:in|on)|log(?:s|ged|ging)?[ -]?in|login|signin|logon|authenticat\w*|` +
	`identity provider|idp|oauth\w*|openid|oidc|sso|single sign-on|session cookie|unauthori[sz]ed|401)\b`)

// signInBrief is what start tells the verifier about signing in.
func (v *vt) signInBrief() *SignInBrief {
	s := v.cfg.Verify.SignIn
	if s == nil {
		return &SignInBrief{Said: "This project has not told MACH how a check signs in (verify.sign_in). If a check needs a signed-in user, look for " +
			"a way in first: the entry points note and the verify kit. If there is none, run cannot-drive and say that signing in is what stops it."}
	}
	if problems := s.Problems(); len(problems) > 0 {
		return &SignInBrief{Set: true, Refused: problems, Said: "verify.sign_in in .factory/config.json cannot be used as it is written, so it is " +
			"not passed on: " + strings.Join(problems, " ") + " Drive the checks as if it were not set."}
	}
	if s.Kind == "none" {
		return &SignInBrief{Set: true, Kind: s.Kind, Said: "verify.sign_in says this app has no sign-in: no check needs to sign in."}
	}
	b := &SignInBrief{Set: true, Kind: s.Kind, How: s.How, Env: s.Env, Users: s.Users}
	seen := v.namesSeen(s.Env)
	b.EnvSet, b.EnvNotSet = seen.Set, seen.NotSet
	said := "Sign a check in as the project says (verify.sign_in, " + s.Kind + "): " + s.How + " MACH signs in to nothing itself."
	if len(s.Users) > 0 {
		var who []string
		for _, u := range s.Users {
			who = append(who, u.Name+" ("+u.Role+")")
		}
		said += " Test identities: " + strings.Join(who, ", ") + "."
	}
	if len(b.EnvNotSet) > 0 {
		said += " Not set where MACH starts the app: " + strings.Join(b.EnvNotSet, ", ") + ". A check that needs it cannot sign in here: " +
			"say so with cannot-drive, naming the setting."
	}
	b.Said = said
	return b
}

// signInNote is MACH's sentence for a stop over checks that could not be driven, "" when it has none to add: the
// project has not said how to sign in (verify.sign_in unset, or not usable as written), and the verifier's words
// mention signing in, or every check left open needs a signed-in user.
func (v *vt) signInNote(why string, tried []string, open []string) string {
	if s := v.cfg.Verify.SignIn; s != nil && len(s.Problems()) == 0 {
		return ""
	}
	if signInRE.MatchString(why + "\n" + strings.Join(tried, "\n")) {
		return config.SignInUnsetWords()
	}
	if len(open) == 0 {
		return ""
	}
	byID := map[string]Target{}
	for _, t := range v.targets() {
		byID[t.ID] = t
	}
	for _, id := range open {
		t := byID[id]
		text := string(t.Conditions)
		if t.Title != nil {
			text += "\n" + *t.Title
		}
		for _, s := range t.Steps {
			text += "\n" + s.Text
		}
		if !signInRE.MatchString(text) {
			return ""
		}
	}
	return config.SignInUnsetWords()
}
