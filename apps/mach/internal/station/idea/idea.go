// Package idea is the idea station: it files one idea, in MACH's idea template, as a GitHub issue with no label (M14
// part D), so that anyone, not only an engineer, can send a product team an idea.
//
//	mach idea check --title <title> --body-file <file>                  what would be filed, and whether it can be; changes nothing
//	mach idea file  --title <title> --body-file <file> --sha256 <digest> files it, only for the exact text the person said yes to
//
// The body must be exactly the idea template (rules.IdeaBody): the hidden marker and five headed parts. Text shaped like
// a credential is refused, never filed and never printed. Everything else is cleaned, redacted and bounded with the
// issue rules, and check gives exactly the text file sends. The issue goes only to the repository the origin remote
// names, as GitHub confirms it, and carries no label: someone with write access adds mach:request for a product
// manager to see it, which keeps the request acceptance rule as it is.
//
// 0.38.1: skills/idea/scripts/idea.py.
package idea

import (
	"context"
	"encoding/json/v2"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/scan"
)

const (
	bodyFileLimit = 70000 // bytes read from the body file; the issue rules bound the text itself
	// LabelNote and NotAPromise are said with every answer.
	LabelNote = "It has no label yet: someone with the right on the repository must add the mach:request label before a " +
		"product manager sees it as a request."
	NotAPromise = "Filing an idea does not mean it will be built; a product manager decides what is made from it."
	ghTimeout   = 2 * time.Minute
)

var (
	remoteRE     = regexp.MustCompile(`^(?:https://(?:[^/@\s]+@)?github\.com/|ssh://git@github\.com/|git@github\.com:)([A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}?)(?:\.git)?/?$`)
	repositoryRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)
	issueURLRE   = regexp.MustCompile(`^https://github\.com/([^/\s]+/[^/\s]+)/issues/([0-9]{1,9})$`)
	userinfoRE   = regexp.MustCompile(`(https?://)[^/@\s]+@`)
)

// Prepared is the exact title and body that would be filed.
type Prepared struct {
	Title         string `json:"title"`
	Body          string `json:"body"`
	Changed       bool   `json:"changed"` // cleaning, redaction or the template's spacing changed the text: show it again
	SHA256        string `json:"sha256"`
	OpenQuestions int    `json:"open_questions"`
}

// Prepare is the text that would be filed, or a refusal in plain words.
func Prepare(title string, raw []byte) (*Prepared, error) {
	if len(raw) > bodyFileLimit {
		return nil, refusal.New("idea-too-long", "The idea is too long to file as one issue.").Then("Shorten it.")
	}
	body := strings.ReplaceAll(strings.ToValidUTF8(string(raw), "�"), "\r\n", "\n")
	if kinds := scan.InText(title + "\n" + body); len(kinds) > 0 {
		return nil, refusal.New("idea-secret", "The idea holds something shaped like a password, key or token ("+strings.Join(kinds, ", ")+
			"). It was not filed.").Then("Take it out, then show the person the text again.")
	}
	parts := rules.ParseIdeaBody(body)
	if parts == nil {
		var headings []string
		for _, s := range rules.IdeaSections {
			headings = append(headings, s[1])
		}
		return nil, refusal.New("idea-not-template", "The text is not in the idea template: it must start with "+rules.IdeaMarker+
			" and then have exactly these headings, in this order, each with something under it: "+strings.Join(headings, ", ")+".").
			Then("Put the text in the template and run check again.")
	}
	final, _ := rules.BoundText(title, rules.TitleLimit, true)
	if strings.TrimSpace(final) == "" {
		return nil, refusal.New("idea-no-title", "The idea needs a short title.").Then("Give it one in the person's words.")
	}
	filed, err := rules.IdeaBody(parts)
	if err != nil {
		return nil, refusal.New("idea-not-template", "The text is not in the idea template: "+err.Error()+".").
			Then("Put the text in the template and run check again.")
	}
	return &Prepared{Title: final, Body: filed, SHA256: rules.TextSHA256(final, filed),
		Changed:       final != strings.Join(strings.Fields(title), " ") || strings.TrimSpace(filed) != strings.TrimSpace(body),
		OpenQuestions: len(rules.IdeaQuestions(parts["open_questions"]))}, nil
}

// Where is the repository an idea would be filed in, or why it cannot be filed from here.
type Where struct {
	Repository *string `json:"repository"`
	CanFile    bool    `json:"can_file"`
	WhyNot     *string `json:"why_not"`
}

func cannot(why string) Where { return Where{WhyNot: &why} }

// Env is what the station runs gh and git with.
type Env struct {
	Project string
	Environ []string // nil for this process's own
}

func (e Env) run(ctx context.Context, argv ...string) (proc.Result, error) {
	return proc.Run(ctx, proc.Cmd{Argv: argv, Dir: e.Project, Env: e.Environ, Timeout: ghTimeout})
}

// Repository is the repository the origin remote names, as GitHub confirms it. Only OWNER/REPO is handed to gh, never
// the address itself, which may carry a credential.
func Repository(ctx context.Context, e Env) Where {
	if _, err := e.run(ctx, "gh", "--version"); err != nil {
		return cannot("The GitHub tool (gh) is not installed here.")
	}
	address, _ := gitx.At(e.Project).Out(ctx, "config", "--get", "remote.origin.url")
	m := remoteRE.FindStringSubmatch(strings.TrimSpace(address))
	if m == nil {
		return cannot("This folder has no GitHub repository as its origin.")
	}
	done, err := e.run(ctx, "gh", "repo", "view", m[1], "--json", "nameWithOwner")
	var view struct {
		NameWithOwner string `json:"nameWithOwner"`
	}
	if err == nil && done.OK() && json.Unmarshal([]byte(done.Stdout), &view) == nil && repositoryRE.MatchString(view.NameWithOwner) {
		return Where{Repository: &view.NameWithOwner, CanFile: true}
	}
	lowered := strings.ToLower(done.Stderr)
	switch {
	case containsAny(lowered, "gh auth login", "not logged in", "http 401", "bad credentials"):
		return cannot("gh is not signed in to GitHub on this computer.")
	case containsAny(lowered, "could not resolve host", "error connecting", "timed out", "dial tcp"):
		return cannot("GitHub could not be reached.")
	}
	return cannot("GitHub did not confirm the repository.")
}

func containsAny(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// Checked is check's answer: what would be filed, and where.
type Checked struct {
	Prepared
	Where
	Filed       bool   `json:"filed"`
	LabelNote   string `json:"label_note"`
	NotAPromise string `json:"not_a_promise"`
}

func (c *Checked) Words() string {
	s := "Title: " + c.Title + "\n\n" + c.Body + "\nsha256: " + c.SHA256
	if c.CanFile {
		return s + "\nIt can be filed in " + *c.Repository + "."
	}
	return s + "\nIt cannot be filed from here: " + *c.WhyNot
}

// Check says what would be filed and whether it can be filed here; it changes nothing.
func Check(ctx context.Context, e Env, title string, body []byte) (*Checked, error) {
	p, err := Prepare(title, body)
	if err != nil {
		return nil, err
	}
	return &Checked{Prepared: *p, Where: Repository(ctx, e), LabelNote: LabelNote, NotAPromise: NotAPromise}, nil
}

// Issue is file's answer: the issue made.
type Issue struct {
	Filed       bool   `json:"filed"`
	Repository  string `json:"repository"`
	Number      int    `json:"number"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	LabelNote   string `json:"label_note"`
	NotAPromise string `json:"not_a_promise"`
}

func (i *Issue) Words() string { return "Filed " + i.URL + ". " + i.LabelNote + " " + i.NotAPromise }

// said is what gh said, on one line, bounded, with no credential inside an address.
func said(r proc.Result) string {
	text := r.Stderr
	if text == "" {
		text = r.Stdout
	}
	text = userinfoRE.ReplaceAllString(text, "$1")
	text = strings.Join(strings.Fields(strings.Map(func(c rune) rune {
		if unicode.IsPrint(c) {
			return c
		}
		return ' '
	}, text)), " ")
	if text == "" {
		return "no reason given"
	}
	if r := []rune(text); len(r) > 300 {
		return string(r[:299]) + "…"
	}
	return text
}

// File creates the issue, only for the text whose digest the person said yes to.
func File(ctx context.Context, e Env, title string, body []byte, digest, tempDir string) (*Issue, error) {
	p, err := Prepare(title, body)
	if err != nil {
		return nil, err
	}
	if digest != p.SHA256 {
		return nil, refusal.New("idea-not-agreed", "This is not the text the person said yes to (its sha256 differs from the one check "+
			"printed). Nothing was filed.").Then("Run check again, show the person the exact title and body, and ask again.")
	}
	where := Repository(ctx, e)
	if !where.CanFile {
		return nil, refusal.New("idea-cannot-file", *where.WhyNot+" Nothing was filed.").
			Then("Give the person the text to paste into a new issue instead.")
	}
	f, err := os.CreateTemp(tempDir, "mach-idea-*.md")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(p.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	// No --label: the person, or someone with the right, labels it as a request.
	done, err := e.run(ctx, "gh", "issue", "create", "--repo", *where.Repository, "--title", p.Title, "--body-file", f.Name())
	if err != nil || !done.OK() {
		return nil, refusal.New("idea-not-created", fmt.Sprintf("GitHub did not create the issue. GitHub said: %q", said(done))).
			Then("Look on GitHub before filing it again, so it is not filed twice.")
	}
	url := ""
	lines := strings.Split(done.Stdout, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); strings.HasPrefix(l, "https://") {
			url = l
			break
		}
	}
	m := issueURLRE.FindStringSubmatch(url)
	if m == nil || !strings.EqualFold(m[1], *where.Repository) {
		return nil, refusal.New("idea-no-address", "GitHub did not give the new issue's address.").
			Then("Look on GitHub before filing it again, so it is not filed twice.")
	}
	n, _ := strconv.Atoi(m[2])
	return &Issue{Filed: true, Repository: *where.Repository, Number: n, URL: url, Title: p.Title, LabelNote: LabelNote, NotAPromise: NotAPromise}, nil
}

type flags struct{ title, bodyFile, sha *string }

func readBody(c *cli.Call, f *flags) ([]byte, error) {
	if *f.title == "" || *f.bodyFile == "" {
		return nil, cli.Usagef("give --title and --body-file")
	}
	path := *f.bodyFile
	if !isAbs(path) {
		path = join(c.Dir, path)
	}
	h, err := os.Open(path)
	if err != nil {
		return nil, refusal.New("idea-unreadable", "Could not read "+*f.bodyFile+".").Then("Write the text to a file and name it with --body-file.")
	}
	defer h.Close()
	buf := make([]byte, bodyFileLimit+1)
	n, _ := readFull(h, buf)
	return buf[:n], nil
}

// Commands is `mach idea check|file`.
func Commands() []*cli.Command {
	declare := func(withSHA bool) func(fs *flag.FlagSet) any {
		return func(fs *flag.FlagSet) any {
			f := &flags{title: fs.String("title", "", "the idea's short title"), bodyFile: fs.String("body-file", "", "the filled idea template")}
			if withSHA {
				f.sha = fs.String("sha256", "", "the sha256 check printed for the text the person said yes to")
			}
			return f
		}
	}
	env := func(c *cli.Call) Env { return Env{Project: c.Project, Environ: c.Environ} }
	return []*cli.Command{{Name: "idea", Summary: "file one idea as a GitHub issue in MACH's idea template, with no label", Sub: []*cli.Command{
		{Name: "check", Summary: "what would be filed, and whether it can be filed here; changes nothing", Flags: declare(false),
			Run: func(c *cli.Call) (any, error) {
				body, err := readBody(c, c.Flags.(*flags))
				if err != nil {
					return nil, err
				}
				return Check(c, env(c), *c.Flags.(*flags).title, body)
			}},
		{Name: "file", Summary: "create the issue, only after the person said yes to the exact text", Flags: declare(true),
			Run: func(c *cli.Call) (any, error) {
				f := c.Flags.(*flags)
				if *f.sha == "" {
					return nil, cli.Usagef("give --sha256: the digest check printed for the text the person said yes to")
				}
				body, err := readBody(c, f)
				if err != nil {
					return nil, err
				}
				tmp := c.Env("TMPDIR")
				return File(c, env(c), *f.title, body, *f.sha, tmp)
			}},
	}}}
}
