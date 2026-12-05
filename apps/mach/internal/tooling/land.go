package tooling

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/station/audit"
	"mach/internal/store"
)

// Refusal codes.
const (
	CodeNotTooling   = "not-tooling"           // a named file is not a tooling file
	CodeNothing      = "tooling-nothing"       // a named file has no change
	CodeChecksFailed = "tooling-checks-failed" // the project's lint or test command failed with the change in place
	CodeNotGit       = "tooling-no-repository"
)

// LogFile is the record of the tooling changes landed here, one line each: .factory/tooling.jsonl.
func LogFile(project string) string {
	return filepath.Join(store.In(project).Factory(), "tooling.jsonl")
}

// File is one named file: what kind of tooling file it is, or why it is not one.
type File struct {
	Path string `json:"path"`
	Kind string `json:"kind"` // "" when it is not a tooling file
	Why  string `json:"why,omitzero"`
}

// Checked is `mach tooling check`'s answer.
type Checked struct {
	Tooling bool   `json:"tooling"` // every named file is a tooling file
	Files   []File `json:"files"`
}

func (c Checked) Words() string {
	var b strings.Builder
	for _, f := range c.Files {
		if f.Kind != "" {
			fmt.Fprintf(&b, "%s: %s. It needs no ticket.\n", f.Path, KindWords(f.Kind))
		} else {
			fmt.Fprintf(&b, "%s: not a tooling file. %s\n", f.Path, f.Why)
		}
	}
	if c.Tooling {
		b.WriteString("Make the change in the project's own folder, then land it with: mach tooling land <file>... --why \"<what it does>\"")
	} else {
		b.WriteString("A change to a file that is not a tooling file goes through a ticket.")
	}
	return b.String()
}

// Landed is one tooling change that landed, as LogFile keeps it and `mach tooling land` answers.
type Landed struct {
	At     string   `json:"at"`
	Files  []string `json:"files"`
	Why    string   `json:"why"`
	By     string   `json:"by"`
	Commit string   `json:"commit"`
	Branch string   `json:"branch"`
	// Lint and Test are how the project's commands ended with the change in place: pass, fail, missing, unavailable or
	// timeout. Anyway is the person's reason when the change landed with one of them not passing.
	Lint        string     `json:"lint"`
	Test        string     `json:"test"`
	Anyway      string     `json:"anyway,omitzero"`
	PullRequest string     `json:"pull_request,omitzero"`
	Next        string     `json:"next,omitzero"`
	Rest        store.Rest `json:"-"`
}

func (l Landed) Words() string {
	s := fmt.Sprintf("Landed as %s on %s: %s (%s). Lint: %s. Tests: %s.", short(l.Commit), l.Branch, l.Why, strings.Join(l.Files, ", "), l.Lint, l.Test)
	if l.Anyway != "" {
		s += " Landed on a person's word: " + l.Anyway + "."
	}
	if l.PullRequest != "" {
		s += " Pull request: " + l.PullRequest
	}
	if l.Next != "" {
		s += "\n" + l.Next
	}
	return s
}

func short(commit string) string {
	if len(commit) > 9 {
		return commit[:9]
	}
	return commit
}

type landFlags struct{ why, anyway *string }

// Commands is `mach tooling check` and `mach tooling land`.
func Commands() []*cli.Command {
	return []*cli.Command{{Name: "tooling", Summary: "change the project's tooling (ignore files, lint and format settings, build scripts, CI) without a ticket",
		Sub: []*cli.Command{
			{Name: "check", Summary: "say whether each file is a tooling file, which needs no ticket", Args: "<file>...",
				Run: func(c *cli.Call) (any, error) {
					if len(c.Args) == 0 {
						return nil, cli.Usagef("name the files to check")
					}
					files, err := classify(c, c.Args)
					if err != nil {
						return nil, err
					}
					out := Checked{Tooling: true, Files: files}
					for _, f := range files {
						if f.Kind == "" {
							out.Tooling = false
						}
					}
					return out, nil
				}},
			{Name: "land", Summary: "check a change to tooling files with the project's lint and tests, and commit it", Args: "<file>...",
				Flags: func(fs *flag.FlagSet) any {
					return &landFlags{why: fs.String("why", "", "what the change does, in one sentence (the commit's message)"),
						anyway: fs.String("anyway", "", "a person's reason to land it though lint or the tests do not pass")}
				},
				Run: land},
		}}}
}

// rel is a named file as a path inside the project, with forward slashes; "" when it is outside it.
func rel(c *cli.Call, name string) string {
	p := name
	if !filepath.IsAbs(p) {
		p = filepath.Join(c.Dir, p)
	}
	r, err := filepath.Rel(c.Project, p)
	if err != nil || r == "." || strings.HasPrefix(r, "..") {
		return ""
	}
	return filepath.ToSlash(r)
}

// classify says what each named file is. package.json is a tooling file only when nothing but its scripts and tool
// settings differ from the committed one.
func classify(c *cli.Call, names []string) ([]File, error) {
	git := gitx.At(c.Project)
	var files []File
	for _, name := range names {
		r := rel(c, name)
		if r == "" {
			files = append(files, File{Path: name, Why: "It is not in this project."})
			continue
		}
		f := File{Path: r, Kind: KindOf(r)}
		switch f.Kind {
		case "":
			f.Why = "Tooling files are ignore files, a formatter's, linter's or editor's settings, a tool's version, build scripts " +
				"(a Makefile, a justfile), CI workflows, and package.json's scripts."
		case "package-scripts":
			before, err := git.Raw(c, "show", "HEAD:"+r)
			after, readErr := os.ReadFile(filepath.Join(c.Project, filepath.FromSlash(r)))
			if err != nil || readErr != nil {
				f.Kind, f.Why = "", "Only a change to a committed package.json's scripts and tool settings is a tooling change; this one is new or removed."
				break
			}
			if other, ok := PackageChange(before, string(after)); !ok {
				f.Kind, f.Why = "", "It cannot be read as JSON."
			} else if len(other) > 0 {
				f.Kind, f.Why = "", fmt.Sprintf("The change also touches %s. Only its scripts and tool settings (%s) are tooling; the rest is the product's.",
					strings.Join(other, ", "), strings.Join(PackageKeys, ", "))
			}
		}
		files = append(files, f)
	}
	return files, nil
}

func land(c *cli.Call) (any, error) {
	f := c.Flags.(*landFlags)
	why := strings.Join(strings.Fields(*f.why), " ")
	if len(c.Args) == 0 || why == "" {
		return nil, cli.Usagef("%s", `name the files and say what the change does: mach tooling land <file>... --why "<one sentence>"`)
	}
	cfg, err := config.Load(c.Project)
	if err != nil {
		return nil, refusal.New("bad-settings", fmt.Sprintf("The project's settings cannot be read: %v.", err)).Then("Correct .factory/config.json, then land the change again.")
	}
	git := gitx.At(c.Project)
	branch := git.Branch(c)
	if git.Head(c) == "" || branch == "" {
		return nil, refusal.New(CodeNotGit, "The project's own folder is not on a branch of a Git repository with a commit.").
			Then("Check out the project's main branch here, then land the change again.")
	}
	files, err := classify(c, c.Args)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, file := range files {
		if file.Kind == "" {
			return nil, refusal.New(CodeNotTooling, fmt.Sprintf("%s is not a tooling file. %s", file.Path, file.Why)).
				Then("Land the tooling files without it. A change to this file goes through a ticket: /mach ticket \"<what to change>\".")
		}
		paths = append(paths, file.Path)
	}
	changed, err := git.Lines(c, append([]string{"-c", "core.quotepath=off", "status", "--porcelain", "--untracked-files=all", "--"}, paths...)...)
	if err != nil {
		return nil, err
	}
	if len(changed) == 0 {
		return nil, refusal.New(CodeNothing, "None of the named files has a change to land.").
			Then("Make the change in the project's own folder first, then land it.")
	}

	// The project's own checks, with the change in place.
	lint := audit.RunCommand(c, c.Project, cfg, "lint", c.Environ, c.Now)
	test := audit.RunCommand(c, c.Project, cfg, "test", c.Environ, c.Now)
	anyway := strings.Join(strings.Fields(*f.anyway), " ")
	if anyway == "" {
		for _, run := range []struct {
			kind string
			run  audit.CommandRun
		}{{"lint", lint}, {"test", test}} {
			if run.run.Status == "pass" || run.run.Status == "missing" {
				continue
			}
			said := strings.Join(run.run.Failing, "\n  ")
			if said == "" {
				said = strings.TrimSpace(run.run.OutputTail)
			}
			command := ""
			if run.run.Command != nil {
				command = " (" + *run.run.Command + ")"
			}
			return nil, refusal.New(CodeChecksFailed, fmt.Sprintf("With the change in place the project's %s command%s did not pass (%s). Nothing was committed.\n  %s",
				run.kind, command, run.run.Status, said)).
				Then(`Correct the change and land it again. If the failure is not this change's to fix, a person can land it anyway: add --anyway "<why>".`)
		}
	}

	message := "Tooling: " + why
	pr := cfg.Merge.Method == "pr"
	work := branch
	if pr {
		work = "tooling/" + c.Now().UTC().Format("20060102-150405")
		if err := git.Do(c, "switch", "--quiet", "-c", work); err != nil {
			return nil, err
		}
	}
	back := func() {
		if pr {
			_ = git.Do(c, "switch", "--quiet", branch)
		}
	}
	if err := git.Do(c, append([]string{"add", "--all", "--"}, paths...)...); err != nil {
		back()
		return nil, err
	}
	if err := git.Do(c, append([]string{"commit", "--quiet", "-m", message, "--only", "--"}, paths...)...); err != nil {
		back()
		return nil, err
	}
	by, _ := git.Out(c, "log", "-1", "--format=%an")
	out := Landed{At: store.Stamp(c.Now()), Files: paths, Why: why, By: by, Commit: git.Head(c), Branch: work, Lint: lint.Status, Test: test.Status, Anyway: anyway}
	if pr {
		out.Next = openPullRequest(c, git, &out, branch, message)
		back()
	}
	if err := store.Append(LogFile(c.Project), out); err != nil {
		return nil, err
	}
	return out, nil
}

// openPullRequest pushes the change's branch and opens its pull request, as the project's merge.method "pr" asks, and
// returns what is left for a person when either could not be done. The project's own rules merge it.
func openPullRequest(c *cli.Call, git gitx.Repo, out *Landed, base, title string) string {
	byHand := fmt.Sprintf("Push it and open the pull request yourself: git push -u origin %s, then gh pr create --head %s --base %s --fill.", out.Branch, out.Branch, base)
	if err := git.Do(c, "push", "--quiet", "-u", "origin", out.Branch); err != nil {
		return "The change is committed on " + out.Branch + ", and the push did not go through. " + byHand
	}
	body := "A change to the project's tooling, landed with `mach tooling land`. It changes no product behaviour, so it has no ticket.\n\nFiles: " +
		strings.Join(out.Files, ", ") + "\nLint: " + out.Lint + ". Tests: " + out.Test + "."
	res, err := proc.Run(c, proc.Cmd{Argv: []string{"gh", "pr", "create", "--head", out.Branch, "--base", base, "--title", title, "--body", body},
		Dir: c.Project, Env: c.Environ, Timeout: time.Minute})
	if err != nil || !res.OK() {
		return "The change is pushed as " + out.Branch + ", and the pull request could not be opened. Open it yourself: gh pr create --head " +
			out.Branch + " --base " + base + " --fill."
	}
	out.PullRequest = strings.TrimSpace(res.Stdout)
	return "The change is on " + out.Branch + " and this folder is back on " + base + ". It reaches " + base + " when the pull request is merged, by the project's own rules."
}
