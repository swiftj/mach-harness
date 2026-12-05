package cli

import (
	"bytes"
	"context"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mach/internal/refusal"
)

type startFlags struct {
	Task string
	ADR  List
	Dry  bool
}

type started struct {
	Ticket string   `json:"ticket"`
	Task   string   `json:"task"`
	ADR    []string `json:"adr"`
	Rest   []string `json:"rest"`
}

func (s started) Words() string { return "Started " + s.Ticket + "." }

func tree() *Command {
	return &Command{Name: "mach", Summary: "an agentic software factory", Sub: []*Command{
		{Name: "version", Summary: "say which version this is", NoProject: true, Run: func(*Call) (any, error) { return "mach test", nil }},
		{Name: "build", Summary: "the build station", Sub: []*Command{{
			Name: "start", Summary: "start building a ticket", Args: "<ticket>",
			Flags: func(fs *flag.FlagSet) any {
				f := &startFlags{}
				fs.StringVar(&f.Task, "task", "", "the task to start at")
				fs.Var(&f.ADR, "adr", "a decision record the build follows (may be given more than once)")
				fs.BoolVar(&f.Dry, "dry", false, "change nothing")
				return f
			},
			Run: func(c *Call) (any, error) {
				f := c.Flags.(*startFlags)
				switch c.Arg(0) {
				case "":
					return nil, Usagef("name the ticket to start")
				case "99":
					return nil, refusal.New("no-cell", "MACH has no work here for 99.").Then("Run /mach 99 to groom it.")
				case "boom":
					return nil, os.ErrPermission
				}
				return started{Ticket: c.Arg(0), Task: f.Task, ADR: f.ADR, Rest: c.Args[1:]}, nil
			},
		}}},
	}}
}

func run(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := Run(context.Background(), tree(), args, IO{Stdout: &out, Stderr: &errs, Stdin: strings.NewReader(""), Env: os.Getenv, Now: time.Now, Dir: dir})
	return code, out.String(), errs.String()
}

func project(t *testing.T) string {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	if err := os.MkdirAll(filepath.Join(dir, ".factory", "worktrees", "14", "work", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFlagsAndArgumentsInAnyOrder(t *testing.T) {
	dir := project(t)
	for _, args := range [][]string{
		{"build", "start", "14", "--task", "T2", "--adr", "0003", "--adr=0007", "--json"},
		{"build", "start", "--json", "--adr", "0003", "14", "--task=T2", "--adr", "0007"},
	} {
		code, out, errs := run(t, dir, args...)
		if code != 0 || !strings.Contains(out, `"ticket": "14"`) || !strings.Contains(out, `"task": "T2"`) || !strings.Contains(out, "0007") {
			t.Fatalf("%v: %d %s %s", args, code, out, errs)
		}
	}
	code, out, _ := run(t, dir, "build", "start", "14", "--", "--task", "x")
	if code != 0 || out != "Started 14.\n" {
		t.Fatalf("words for a person without --json: %d %q", code, out)
	}
	if got, _ := parse(flag.NewFlagSet("", flag.ContinueOnError), []string{"a", "--", "--b", "c"}); !reflect.DeepEqual(got, []string{"a", "--b", "c"}) {
		t.Fatal(got)
	}
}

func TestExitCodes(t *testing.T) {
	dir := project(t)
	if code, out, _ := run(t, dir, "build", "start", "99", "--json"); code != 1 || !strings.Contains(out, `"code": "no-cell"`) || !strings.Contains(out, "groom") {
		t.Fatalf("a refusal as JSON: %d %s", code, out)
	}
	if code, out, errs := run(t, dir, "build", "start", "99"); code != 1 || out != "" || !strings.HasPrefix(errs, "Refused: MACH has no work here for 99.\nRun /mach 99") {
		t.Fatalf("a refusal in words: %d %q %q", code, out, errs)
	}
	if code, _, errs := run(t, dir, "build", "start"); code != 2 || !strings.Contains(errs, "name the ticket") || !strings.Contains(errs, "--task") {
		t.Fatalf("usage: %d %q", code, errs)
	}
	if code, _, errs := run(t, dir, "build", "start", "14", "--nope"); code != 2 || !strings.Contains(errs, "nope") {
		t.Fatalf("an unknown flag: %d %q", code, errs)
	}
	if code, _, errs := run(t, dir, "build", "finish"); code != 2 || !strings.Contains(errs, "'finish' is not a command of mach build") {
		t.Fatalf("an unknown command: %d %q", code, errs)
	}
	if code, _, errs := run(t, dir, "build", "start", "boom"); code != 3 || !strings.Contains(errs, "mach failed") {
		t.Fatalf("a fault: %d %q", code, errs)
	}
	if code, out, _ := run(t, dir, "build", "--help"); code != 0 || !strings.Contains(out, "start building a ticket") {
		t.Fatalf("help: %d %q", code, out)
	}
}

// An unknown command is a usage error whether or not --help follows it; help for the program, a group or a command
// is not.
func TestHelpForAnUnknownCommandIsAUsageError(t *testing.T) {
	dir := project(t)
	for _, c := range []struct {
		word string
		args []string
	}{{"nope", []string{"nope", "--help"}}, {"nope", []string{"nope", "-h"}}, {"finish", []string{"build", "finish", "--help"}}, {"nope", []string{"nope"}}} {
		if code, out, errs := run(t, dir, c.args...); code != 2 || out != "" || !strings.Contains(errs, "'"+c.word+"' is not a command") {
			t.Errorf("%v: %d %q %q", c.args, code, out, errs)
		}
	}
	for _, args := range [][]string{{"--help"}, {"help"}, {"build", "--help"}, {"build", "start", "--help"}, {"version", "-h"}} {
		if code, out, _ := run(t, dir, args...); code != 0 || out == "" {
			t.Errorf("%v: %d %q", args, code, out)
		}
	}
}

// A project named through a link (macOS's /var for /private/var) is the folder it links to, as a project found from
// the current folder is, so every answer names one path for it.
func TestAProjectNamedThroughALinkIsTheFolderItself(t *testing.T) {
	dir := project(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	var got string
	root := &Command{Name: "mach", Sub: []*Command{{Name: "where", Summary: "say the project", Run: func(c *Call) (any, error) {
		got = c.Project
		return "ok", nil
	}}}}
	var out, errs bytes.Buffer
	code := Run(context.Background(), root, []string{"where", "--project", link}, IO{Stdout: &out, Stderr: &errs, Stdin: strings.NewReader(""), Env: os.Getenv, Now: time.Now, Dir: t.TempDir()})
	if code != 0 || got != dir {
		t.Fatalf("--project through a link: %d %q, want %q (%s)", code, got, dir, errs.String())
	}
}

func TestTheProject(t *testing.T) {
	dir := project(t)
	inside := filepath.Join(dir, ".factory", "worktrees", "14", "work", "src")
	_ = os.MkdirAll(filepath.Join(dir, ".factory", "worktrees", "14", "work", ".git"), 0o755)
	if got, ok := FindProject(inside); !ok || got != dir {
		t.Fatalf("from inside a ticket's working copy: %q", got)
	}
	outside := t.TempDir()
	if code, out, _ := run(t, outside, "build", "start", "14", "--json"); code != 1 || !strings.Contains(out, "no-project") {
		t.Fatalf("outside any project: %d %s", code, out)
	}
	if code, out, _ := run(t, outside, "version"); code != 0 || out != "mach test\n" {
		t.Fatalf("a command that needs no project: %d %q", code, out)
	}
	if code, _, _ := run(t, outside, "build", "start", "14", "--project", dir); code != 0 {
		t.Fatal("--project was not used")
	}
}

// A setting of the wrong type is said as a note on standard error, and the command still runs; a settings file that
// is not JSON is left to the command that reads it.
func TestAWrongSettingIsANote(t *testing.T) {
	dir := project(t)
	settings := filepath.Join(dir, ".factory", "config.json")
	if err := os.WriteFile(settings, []byte(`{"factory": {"max_parallel": "four"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs := run(t, dir, "build", "start", "14", "--json")
	if code != 0 || !strings.Contains(out, `"ticket": "14"`) {
		t.Fatalf("the command did not run: %d %s %s", code, out, errs)
	}
	if !strings.Contains(errs, "Note: factory.max_parallel") || !strings.Contains(errs, `"four"`) || !strings.Contains(errs, "default, 4") {
		t.Fatalf("no note: %q", errs)
	}
	if err := os.WriteFile(settings, []byte(`{"factory": `), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := run(t, dir, "build", "start", "14"); code != 0 || errs != "" {
		t.Fatalf("a file that is not JSON: %d %q", code, errs)
	}
}
