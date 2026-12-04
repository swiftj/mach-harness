package idea

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/testkit"
)

var parts = map[string]string{
	"problem":        "Admins email support to bring a colleague in, and wait a day.",
	"outcome":        "An admin adds a colleague themselves, the same day.",
	"affected":       "Team admins; new colleagues; the support team.",
	"constraints":    "Only people in the company may be added.\nNot part of this idea: removing people.",
	"open_questions": "- Should the colleague have to accept?\n- Is there a limit on team size?",
}

const secret = "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789AB"

// gh is a stand-in for GitHub's tool: it confirms acme/app, records every issue create (its arguments and the body it
// was given) under the log folder, and answers with the new issue's address. signedOut makes repo view fail as gh does.
const gh = `
log="$GH_LOG"
case "$1 $2" in
  "--version "*) echo "gh version 2" ;;
  "repo view") if [ -n "$GH_SIGNED_OUT" ]; then echo "To get started with GitHub CLI, please run:  gh auth login" >&2; exit 4; fi
               echo '{"nameWithOwner":"acme/app"}' ;;
  "issue create")
    n=$(ls "$log" 2>/dev/null | wc -l | tr -d ' '); n=$((n + 43))
    printf '%s\n' "$@" > "$log/$n.args"
    while [ $# -gt 0 ]; do if [ "$1" = "--body-file" ]; then cp "$2" "$log/$n.body"; fi; shift; done
    echo "Creating issue in acme/app"
    echo "https://github.com/acme/app/issues/$n" ;;
  *) echo "unexpected: $*" >&2; exit 1 ;;
esac
`

type ideaProject struct {
	*testkit.Project
	log string
}

func setup(t *testing.T) *ideaProject {
	t.Helper()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands()}
	p.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	log := filepath.Join(filepath.Dir(p.Dir), "gh-log")
	if err := os.MkdirAll(log, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_LOG", log) // testkit gives p.Env to c.Env only; a program started sees the process environment
	p.Program("gh", gh)
	body, err := rules.IdeaBody(parts)
	if err != nil {
		t.Fatal(err)
	}
	p.Write("idea.md", body)
	return &ideaProject{p, log}
}

func (p *ideaProject) check(title string) Checked {
	var c Checked
	p.Mach("idea", "check", "--title", title, "--body-file", "idea.md").OK().Into(&c)
	return c
}

func (p *ideaProject) created() []string {
	found, _ := filepath.Glob(filepath.Join(p.log, "*.args"))
	return found
}

func body(t *testing.T, change map[string]string) string {
	m := map[string]string{}
	for k, v := range parts {
		m[k] = v
	}
	for k, v := range change {
		m[k] = v
	}
	b, err := rules.IdeaBody(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCheckChangesNothingAndFileCreatesOneIssueWithNoLabel(t *testing.T) {
	p := setup(t)
	c := p.check("Admins add colleagues themselves")
	if c.Repository == nil || *c.Repository != "acme/app" || !c.CanFile || c.Filed || c.Changed || c.Body != body(t, nil) ||
		!strings.Contains(c.LabelNote, "mach:request label") || c.OpenQuestions != 2 {
		t.Fatalf("check: %+v", c)
	}
	if len(p.created()) != 0 {
		t.Fatal("check files nothing")
	}
	var issue Issue
	p.Mach("idea", "file", "--title", "Admins add colleagues themselves", "--body-file", "idea.md", "--sha256", c.SHA256).OK().Into(&issue)
	if !issue.Filed || issue.Number != 43 || issue.URL != "https://github.com/acme/app/issues/43" {
		t.Fatalf("file: %+v", issue)
	}
	calls := p.created()
	if len(calls) != 1 {
		t.Fatalf("one issue: %v", calls)
	}
	args, _ := os.ReadFile(calls[0])
	if strings.Contains(string(args), "--label") || !strings.Contains(string(args), "Admins add colleagues themselves") {
		t.Errorf("arguments: %s", args)
	}
	sent, _ := os.ReadFile(filepath.Join(p.log, "43.body"))
	if string(sent) != body(t, nil) {
		t.Errorf("the body sent: %q", sent)
	}
}

func TestASecretIsRefusedAndNeverPrinted(t *testing.T) {
	p := setup(t)
	p.Write("idea.md", body(t, map[string]string{"constraints": "Use the key " + secret + " for it."}))
	for _, args := range [][]string{{"check"}, {"file", "--sha256", strings.Repeat("0", 64)}} {
		r := p.Mach(append([]string{"idea"}, append(args, "--title", "Keys", "--body-file", "idea.md")...)...)
		msg, _ := r.Refused("idea-secret")
		if !strings.Contains(msg, "password, key or token") || strings.Contains(r.Stdout+r.Stderr, secret[4:12]) {
			t.Errorf("%v: %s", args, r.Stdout)
		}
	}
	p.Write("idea.md", body(t, nil))
	r := p.Mach("idea", "check", "--title", "Keys "+secret, "--body-file", "idea.md")
	r.Refused("idea-secret")
	if strings.Contains(r.Stdout+r.Stderr, secret) {
		t.Error("the title's secret is never printed")
	}
	if len(p.created()) != 0 {
		t.Error("nothing was filed")
	}
}

func TestNotTheTemplateOrNotTheTextShownIsRefused(t *testing.T) {
	p := setup(t)
	p.Write("other.md", "I would like admins to add colleagues.")
	msg, _ := p.Mach("idea", "check", "--title", "Admins", "--body-file", "other.md").Refused("idea-not-template")
	if !strings.Contains(msg, "not in the idea template") {
		t.Error(msg)
	}
	p.Mach("idea", "file", "--title", "Admins", "--body-file", "idea.md", "--sha256", strings.Repeat("f", 64)).Refused("idea-not-agreed")
	if len(p.created()) != 0 {
		t.Error("nothing was filed")
	}
}

func TestRedactionIsShownBeforeFiling(t *testing.T) {
	p := setup(t)
	p.Write("idea.md", body(t, map[string]string{"problem": "Mail ann@example.com to be added."}))
	c := p.check("Admins add colleagues themselves")
	if !c.Changed || !strings.Contains(c.Body, "Mail <email> to be added.") {
		t.Fatalf("check: %+v", c)
	}
	p.Mach("idea", "file", "--title", "Admins add colleagues themselves", "--body-file", "idea.md", "--sha256", c.SHA256).OK()
	sent, _ := os.ReadFile(filepath.Join(p.log, "43.body"))
	if strings.Contains(string(sent), "ann@example.com") {
		t.Error("the address is never sent")
	}
}

func TestWithoutAGitHubOriginOrSignedOutItCannotFile(t *testing.T) {
	p := setup(t)
	p.Git("remote", "set-url", "origin", "https://example.com/team/space.git")
	c := p.check("Admins")
	if c.CanFile || !strings.Contains(*c.WhyNot, "no GitHub repository") {
		t.Errorf("%+v", c)
	}
	msg, _ := p.Mach("idea", "file", "--title", "Admins", "--body-file", "idea.md", "--sha256", c.SHA256).Refused("idea-cannot-file")
	if !strings.Contains(msg, "Nothing was filed") {
		t.Error(msg)
	}
	p.Git("remote", "set-url", "origin", "git@github.com:acme/app.git")
	t.Setenv("GH_SIGNED_OUT", "1")
	if c := p.check("Admins"); c.CanFile || !strings.Contains(*c.WhyNot, "not signed in") {
		t.Errorf("signed out: %+v", c)
	}
	if len(p.created()) != 0 {
		t.Error("nothing was filed")
	}
}

func TestTheTemplateRoundTrips(t *testing.T) {
	t.Parallel()
	b := body(t, nil)
	got := rules.ParseIdeaBody(b)
	for k, v := range parts {
		if got[k] != v {
			t.Errorf("%s: %q", k, got[k])
		}
	}
	p, err := Prepare("  Admins   add colleagues ", []byte(strings.ReplaceAll(b, "\n", "\r\n")))
	if err != nil || p.Title != "Admins add colleagues" || p.Body != b || p.SHA256 != rules.TextSHA256(p.Title, p.Body) {
		t.Errorf("prepared: %+v %v", p, err)
	}
	if _, err := Prepare("x", []byte(strings.Repeat("a", bodyFileLimit+1))); err == nil {
		t.Error("too long")
	}
}
