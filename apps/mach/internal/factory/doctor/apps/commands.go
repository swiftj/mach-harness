package apps

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
)

// The lines a skill's answer stands between, so the model can tell MACH's answer from anything else.
const (
	AnswerBegin = "MACH-ANSWER-BEGIN"
	AnswerEnd   = "MACH-ANSWER-END"
)

// wordsLimit is more than any app form: a longer input is never one.
const wordsLimit = 4096

type form struct{ app, action string }

// skillForms are the words typed after a skill's command that are an app's own form: (skill, words) to (app, action).
var skillForms = map[[2]string]form{
	{"studio", ""}:        {"studio", "open"},
	{"studio", "link"}:    {"studio", "link"},
	{"studio", "stop"}:    {"studio", "stop"},
	{"run", "floor"}:      {"floor", "open"},
	{"run", "floor link"}: {"floor", "link"},
	{"run", "floor stop"}: {"floor", "stop"},
	{"run", "studio"}:     {"studio", "open"},
}

// skillForm is the app and action the person's words name for a skill. Case and spaces do not count; nothing else is
// forgiven.
func skillForm(skill, typed string) (form, bool) {
	f, ok := skillForms[[2]string{skill, strings.Join(strings.Fields(strings.ToLower(typed)), " ")}]
	return f, ok
}

type appFlags struct{ noBrowser bool }

func flags(fs *flag.FlagSet) any {
	f := &appFlags{}
	fs.BoolVar(&f.noBrowser, "no-browser", false, "never open a browser; give the link")
	return f
}

// Commands are `mach app [studio|floor] [open|link|stop]`, `mach app for-skill <studio|run>` and `mach floor [link|stop]`.
func Commands(n Needs) []*cli.Command {
	forSkill := &cli.Command{Name: "for-skill", Args: "<studio|run>", NoProject: true,
		Summary: "what the studio and run skills show first: an app opened for exactly its own words (read from standard input), else nothing",
		Run:     func(c *cli.Call) (any, error) { return runForSkill(c, n), nil }}
	return []*cli.Command{
		{Name: "app", Args: "[studio|floor] [open|link|stop]", NoProject: true, Flags: flags, Sub: []*cli.Command{forSkill},
			Summary: "open Product Studio or the Factory Floor in the browser, give a fresh link, or stop it",
			Run:     func(c *cli.Call) (any, error) { return runApp(c, n, "studio") }},
		{Name: "floor", Args: "[link|stop]", NoProject: true, Flags: flags,
			Summary: "open the Factory Floor in the browser, give a fresh link, or stop it",
			Run:     func(c *cli.Call) (any, error) { return runApp(c, n, "floor") }},
	}
}

// parseWords reads the words after the command, as a person or a skill gives them (several in one argument too).
func parseWords(args []string, app string) (string, string, string) {
	action := "open"
	var unknown []string
	for _, text := range args {
		for _, word := range strings.Fields(strings.ToLower(text)) {
			switch word {
			case "floor", "observer", "factory-floor":
				app = "floor"
			case "studio", "product-studio":
				app = "studio"
			case "open", "link", "stop":
				action = word
			default:
				unknown = append(unknown, word)
			}
		}
	}
	return app, action, strings.Join(unknown, " ")
}

// projectOf is the project an app command acts for: --project, else the one found from the folder it was run in.
func projectOf(c *cli.Call) (string, error) {
	project := c.Project
	if project == "" {
		project = c.Dir
	}
	if info, err := os.Stat(project); err != nil || !info.IsDir() {
		return "", refusal.Newf("no-folder", "%s is not a folder that exists, so MACH cannot work there.", project).
			Then("Run this from the project's own folder, or pass --project with that folder.")
	}
	return filepath.Clean(project), nil
}

func runApp(c *cli.Call, n Needs, app string) (any, error) {
	app, action, unknown := parseWords(c.Args, app)
	project, err := projectOf(c)
	if err != nil {
		return nil, err
	}
	w := &worker{ctx: c, project: project, n: n, sys: n.system(c.Env)}
	if unknown != "" {
		studio, floor := w.commandName(Studio), w.commandName(Floor)
		return nil, cli.Usagef("MACH did not understand '%s'. %s opens Product Studio; %s link gives its link without a browser; %s stop stops it. "+
			"%s, %s link and %s stop do the same for the Factory Floor.", unknown, studio, studio, studio, floor, floor, floor)
	}
	noBrowser := false
	if f, ok := c.Flags.(*appFlags); ok {
		noBrowser = f.noBrowser
	}
	res, err := w.act(appOf(app), action, !noBrowser, true)
	var s *stop
	if errors.As(err, &s) {
		return nil, refusal.New(s.code, s.sentence)
	}
	if err != nil {
		return nil, err
	}
	if action == "stop" && res.Problem != "" {
		message, next, _ := strings.Cut(res.InWords[0], " To stop it yourself, ")
		return nil, refusal.New("app-not-stopped", message).Then("To stop it yourself, " + next)
	}
	return res, nil
}

// runForSkill is what a skill's first line shows before the model replies: MACH's answer between its two lines, or
// nothing at all for any words that are not exactly an app's own form, for bad arguments, for a terminal, and always
// inside a supervised Factory execution. It never fails, so a skill never fails to load because of it.
func runForSkill(c *cli.Call, n Needs) any {
	if len(c.Args) != 1 || (c.Args[0] != "studio" && c.Args[0] != "run") {
		return nil
	}
	skill := c.Args[0]
	typed, ok := readTyped(c.Stdin)
	if !ok {
		return nil
	}
	f, ok := skillForm(skill, typed)
	if !ok || (c.Env != nil && c.Env(ExecutionEnv) != "") {
		return nil
	}
	project := c.Project
	if project == "" {
		project = c.Dir
	}
	w := &worker{ctx: c, project: filepath.Clean(project), n: n, sys: n.system(c.Env)}
	a := appOf(f.app)
	res, err := w.act(a, f.action, true, true)
	said := res.InWords
	if err != nil {
		said = []string{err.Error()}
	}
	if a.Key == "studio" && f.action == "open" {
		studio := w.commandName(Studio)
		said = append(said, fmt.Sprintf("To work here in the terminal instead, type %s status, or say what you want after %s.", studio, studio))
	}
	return strings.Join(append(append([]string{AnswerBegin}, said...), AnswerEnd), "\n")
}

// readTyped is the person's words from standard input; false when there are none to read (a terminal) or too many.
func readTyped(r io.Reader) (string, bool) {
	if r == nil {
		return "", false
	}
	if f, ok := r.(*os.File); ok {
		if info, err := f.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
			return "", false
		}
	}
	data, err := io.ReadAll(io.LimitReader(r, wordsLimit+1))
	if err != nil || len(data) > wordsLimit {
		return "", false
	}
	return string(data), true
}
