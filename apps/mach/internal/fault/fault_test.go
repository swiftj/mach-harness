package fault

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/testkit"
)

// demo is a small command tree: `mach demo explode <ticket> [--title t]` panics with a message full of the person's,
// the project's and the machine's values; the other verbs end as a command can without a fault.
func demo(message func(c *cli.Call) string) *cli.Command {
	return &cli.Command{Name: "mach", Sub: []*cli.Command{{Name: "demo", Sub: []*cli.Command{
		{Name: "explode", Flags: func(fs *flag.FlagSet) any { return demoFlags{fs.String("title", "", "")} },
			Run: func(c *cli.Call) (any, error) { panic(errors.New(message(c))) }},
		{Name: "fine", Run: func(*cli.Call) (any, error) { return "all well", nil }},
		{Name: "refuse", Run: func(*cli.Call) (any, error) { return nil, refusal.New("no", "No.") }},
		{Name: "usage", Run: func(*cli.Call) (any, error) { return nil, cli.Usagef("wrong") }},
	}}}}
}

type demoFlags struct{ title *string }

// run runs argv under root from dir with Guard around it, as cmd/mach does, and returns the exit code and stderr.
func run(t *testing.T, root *cli.Command, in Context, dir string, argv ...string) (int, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	in.Command = CommandPath(root, argv)
	in.Args = argv
	if in.Project == "" {
		in.Project = ProjectOf(argv, dir)
	}
	code := Guard(in, &stderr, func() int {
		return cli.Run(context.Background(), root, argv, cli.IO{Stdout: &stdout, Stderr: &stderr, Stdin: strings.NewReader(""),
			Env: func(string) string { return "" }, Now: in.Now, Dir: dir})
	})
	return code, stderr.String()
}

func records(t *testing.T, project string) []string {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(Folder(project), "*.json"))
	return paths
}

func load(t *testing.T, path string) Record {
	t.Helper()
	var r Record
	if err := store.Read(path, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

type person struct{ user, host, home, title, extra, token, hook, spec string }

var dana = person{user: "danaq", host: "lab-quasar.local", home: "/Users/danaq", title: "Orbital invoices for Vantablue",
	extra: "Plumbago-Nightjar-41", token: "gh" + "p_" + strings.Repeat("Q", 36), hook: "https://hooks.example.test/services/T000/B000/zyxwvut",
	spec: "Zebrafish quarterly ledgers reconcile for Quillmont patrons gh" + "p_" + strings.Repeat("R", 36)}

func contextOf(p *testkit.Project) Context {
	return Context{Version: "0.50.0", Environ: []string{"DEMO_EXTRA=" + dana.extra, "DEMO_TOKEN=" + dana.token + " " + dana.extra, "HOME=" + dana.home},
		User: dana.user, Host: dana.host, Home: dana.home, Now: p.Now}
}

func crash(p *testkit.Project) func(c *cli.Call) string {
	return func(c *cli.Call) string {
		return fmt.Sprintf("cannot read %s titled %s for %s with %s via %s in %s for %s on %s below %s",
			c.Arg(0), *c.Flags.(demoFlags).title, dana.spec, dana.token, dana.hook, c.Dir, dana.user, dana.host, dana.home)
	}
}

func TestACrashIsRecordedAndAnsweredAsAFault(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	root := demo(crash(p))
	code, stderr := run(t, root, contextOf(p), p.Dir, "demo", "explode", "ACME-7", "--title", "Orbital invoices")
	if code != 3 || !strings.Contains(stderr, "cannot read ACME-7") || !strings.Contains(stderr, "goroutine") {
		t.Fatalf("code %d, stderr %s", code, stderr)
	}
	paths := records(t, p.Dir)
	if len(paths) != 1 {
		t.Fatal(paths)
	}
	r := load(t, paths[0])
	if r.Schema != 1 || r.Script != "mach" || strings.Join(r.Command, " ") != "demo explode" || r.Exception != "errors.errorString" ||
		r.Count != 1 || r.Reported != nil || r.Supervised || *r.Mach.Version != "0.50.0" || *r.Mach.Install != "project" {
		t.Fatalf("%+v", r)
	}
	if filepath.Base(paths[0]) != r.ID+".json" || r.Fingerprint[:12] != r.ID {
		t.Fatal(r.ID, r.Fingerprint)
	}
	functions := []string{}
	for _, f := range r.Traceback {
		functions = append(functions, f.Function)
		if !strings.HasPrefix(f.File, "apps/mach/internal/") || f.Line <= 0 {
			t.Errorf("frame %+v", f)
		}
	}
	if len(functions) == 0 || !strings.HasPrefix(functions[len(functions)-1], "fault.demo.func") {
		t.Fatalf("the innermost frame is where it panicked: %v", functions)
	}
	if info, _ := os.Stat(paths[0]); info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
	if got := p.Read(".factory/local/faults/.gitignore"); got != "*\n" {
		t.Fatal(got)
	}
	if !strings.HasPrefix(*r.Message, "cannot read <") || r.MessageLeftOut {
		t.Fatal(*r.Message)
	}
}

func TestRefusalsUsageErrorsAndSuccessesAreNotRecorded(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	root := demo(crash(p))
	for argv, want := range map[string]int{"demo fine": 0, "demo refuse": 1, "demo usage": 2, "demo fine --no-such-flag": 2} {
		if code, _ := run(t, root, contextOf(p), p.Dir, strings.Fields(argv)...); code != want {
			t.Errorf("%s: %d, want %d", argv, code, want)
		}
	}
	if got := records(t, p.Dir); len(got) != 0 {
		t.Fatal(got)
	}
	for _, err := range []error{nil, refusal.New("x", "no"), fmt.Errorf("wrapped: %w", refusal.New("x", "no")), cli.Usagef("x"),
		context.Canceled, &fs.PathError{Op: "write", Path: "/dev/stdout", Err: syscall.EPIPE}} {
		if Counts(err) {
			t.Errorf("%v counts as a fault", err)
		}
	}
	if !Counts(errors.New("boom")) {
		t.Error("an ordinary error is a fault")
	}
}

func TestTheSameFaultAgainIsCountedNotFiledTwice(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	root := demo(crash(p))
	run(t, root, contextOf(p), p.Dir, "demo", "explode", "ACME-7")
	first := load(t, records(t, p.Dir)[0])
	in := contextOf(p)
	in.Environ = append(in.Environ, ExecutionEnv+"=x0123456789ab")
	run(t, root, in, p.Dir, "demo", "explode", "ACME-8", "--title", "Other words")
	paths := records(t, p.Dir)
	if len(paths) != 1 {
		t.Fatal(paths)
	}
	r := load(t, paths[0])
	if r.Count != 2 || r.FirstSeen != first.FirstSeen || r.LastSeen == first.LastSeen || !r.Supervised {
		t.Fatalf("%+v", r)
	}
}

func TestAtMostTheCapIsKeptAndReportedOnesGoFirst(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	for i := 0; i < MaxRecords; i++ {
		id := fmt.Sprintf("%012x", i)
		rec := map[string]any{"schema": 1, "id": id, "fingerprint": id + strings.Repeat("0", 52), "count": 1, "first_seen": "2026-01-01T00:00:00Z",
			"last_seen": fmt.Sprintf("2026-01-%02dT00:00:00Z", i%28+1), "reported": nil}
		if i == 40 {
			rec["reported"] = map[string]any{"url": "x"}
		}
		p.Record(".factory/local/faults/"+id+".json", rec)
	}
	run(t, demo(crash(p)), contextOf(p), p.Dir, "demo", "explode", "ACME-7")
	paths := records(t, p.Dir)
	if len(paths) != MaxRecords || p.Exists(fmt.Sprintf(".factory/local/faults/%012x.json", 40)) {
		t.Fatalf("%d records; the reported one went first", len(paths))
	}
	found := false
	for _, r := range Records(p.Dir) {
		found = found || r.Exception == "errors.errorString"
	}
	if !found {
		t.Fatal("the new fault was pruned")
	}
}

func TestNothingIsRecordedWithoutAFactoryFolder(t *testing.T) {
	t.Parallel()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	if got := ProjectOf([]string{"demo", "explode"}, dir); got != "" {
		t.Fatal(got)
	}
	path, err := Write(Context{Project: dir}, Fault{Exception: "x"})
	if path != "" || err != nil {
		t.Fatal(path, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatal(entries)
	}
}

func TestProjectIsFoundFromAWorkingCopyAndFromTheFlag(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	ticket := p.Path(".factory", "worktrees", "ACME-7", "work", "src")
	if err := os.MkdirAll(ticket, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ProjectOf(nil, ticket); got != p.Dir {
		t.Fatal(got)
	}
	if got := ProjectOf([]string{"--project", p.Dir}, "/"); got != p.Dir {
		t.Fatal(got)
	}
	if got := ProjectOf([]string{"--project=" + p.Dir}, "/"); got != p.Dir {
		t.Fatal(got)
	}
}

func TestAFailureToRecordIsSilent(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Write(".factory/local", "in the way")
	code, stderr := run(t, demo(crash(p)), contextOf(p), p.Dir, "demo", "explode", "ACME-7")
	if code != 3 || !strings.Contains(stderr, "cannot read") {
		t.Fatal(code, stderr)
	}
	if got := p.Read(".factory/local"); got != "in the way" {
		t.Fatal(got)
	}
}

func TestARecordHoldsNothingOfThePersonTheProjectOrTheMachine(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Git("remote", "add", "origin", "git@github.com:quorvex-industries/hollowmere-billing.git")
	p.Write(".factory/tickets/ACME-7.md", "---\nid: ACME-7\ntitle: Orbital invoices for Vantablue\nstate: open\n---\nBody of the ticket.\n")
	code, stderr := run(t, demo(crash(p)), contextOf(p), p.Dir, "demo", "explode", "ACME-7", "--title", dana.title)
	if code != 3 || !strings.Contains(stderr, dana.title) || !strings.Contains(stderr, dana.user) {
		t.Fatal("the stack on stderr still says everything", code, stderr)
	}
	paths := records(t, p.Dir)
	if len(paths) != 1 {
		t.Fatal(paths)
	}
	text := strings.ToLower(p.Read(".factory/local/faults/" + filepath.Base(paths[0])))
	for name, value := range map[string]string{"ticket": "ACME-7", "title": dana.title, "spec": "Zebrafish", "spec2": "Quillmont", "token": dana.token,
		"hook": "hooks.example.test", "hook2": "zyxwvut", "env": dana.extra, "org": "quorvex-industries", "repo": "hollowmere-billing",
		"folder": filepath.Base(filepath.Dir(p.Dir)), "project": p.Dir, "user": dana.user, "home": dana.home, "host": "lab-quasar"} {
		if strings.Contains(text, strings.ToLower(value)) {
			t.Errorf("the record holds the %s: %s", name, text)
		}
	}
	if strings.Contains(text, "gh"+"p_") || strings.Contains(text, "body of the ticket") {
		t.Fatal(text)
	}
	r := load(t, paths[0])
	if !strings.Contains(*r.Message, "<value>") || !strings.Contains(*r.Message, "<redacted>") || !strings.Contains(*r.Message, "<address>") {
		t.Fatal(*r.Message)
	}
}

func TestAnErrorIsRecordedByItsInnermostKind(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	in := contextOf(p)
	in.Project, in.Command = p.Dir, []string{"build", "start"}
	err := fmt.Errorf("reading the plan: %w", &fs.PathError{Op: "open", Path: p.Path("secret-plans", "plan.md"), Err: fs.ErrPermission})
	path, werr := Write(in, FromError(err))
	if werr != nil {
		t.Fatal(werr)
	}
	r := load(t, path)
	if r.Exception != "fs.PathError" {
		t.Fatal(r.Exception)
	}
	if strings.Contains(*r.Message, "secret-plans") || !strings.Contains(*r.Message, "<path>") || len(r.Traceback) != 0 {
		t.Fatalf("%+v %s", r, *r.Message)
	}
	other := in
	other.Command = []string{"merge", "start"}
	second, _ := Write(other, FromError(err))
	if second == path {
		t.Fatal("two commands' errors of one kind share a record")
	}
}

func TestScrubKeepsMeaningAndBounds(t *testing.T) {
	t.Parallel()
	s := &Scrubber{vocab: map[string]bool{}, known: []string{"ab"}}
	for _, w := range strings.Fields(errorWords) {
		s.vocab[w] = true
	}
	for _, c := range []struct{ in, want string }{
		{"runtime error: index out of range [5] with length 3", "runtime error: index out of range [5] with length 3"},
		{"open /home/x/y.txt: permission denied", "open <path> permission denied"},
		{"no ab here but abc and ab", "no <value> here but … and <value>"},
		{"see #12 and JIRA-34 at mail me@example.org", "see #<n> and <id> at … <email>"},
		{"open\x00\ue010value", "open value"}, // control and private-use characters are spaces
	} {
		if got := s.Scrub(c.in, MaxMessage); got != c.want {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
	}
	if got := s.Scrub(strings.Repeat("value ", 100), 20); len([]rune(got)) != 20 || !strings.HasSuffix(got, "…") {
		t.Errorf("%q", got)
	}
}

func TestReadingMarkingAndOffering(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	in := contextOf(p)
	in.Project, in.Command = p.Dir, []string{"status"}
	path, err := Write(in, Fault{Exception: "IsADirectoryError", Message: "x"})
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSuffix(filepath.Base(path), ".json")
	r, ok := Load(p.Dir, id)
	if !ok || r.Summary() != id+" (IsADirectoryError in mach status, 1 time)" {
		t.Fatal(ok, r.Summary())
	}
	if got := Offer(1, "/mach:run report"); got != "MACH hit 1 internal error on this machine. /mach:run report shows what would be sent." {
		t.Fatal(got)
	}
	if got := Offer(2, "/mach report"); !strings.HasPrefix(got, "MACH hit 2 internal errors") {
		t.Fatal(got)
	}
	if len(Unreported(p.Dir, "0.50.0")) != 1 {
		t.Fatal("the fault is not offered")
	}
	if err := MarkReported(p.Dir, id, "https://example.test/issues/9", "new", time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	r, _ = Load(p.Dir, id)
	if r.Reported == nil || r.Reported.At != "2026-12-04T10:00:00Z" || r.Reported.As != "new" || r.Reported.Count != 1 {
		t.Fatalf("%+v", r.Reported)
	}
	if len(Unreported(p.Dir, "0.50.0")) != 0 {
		t.Fatal("a reported fault is offered again")
	}
	if _, ok := Load(p.Dir, "../../config"); ok {
		t.Fatal("an id that is not one is read")
	}
}

// 0.38.x recorded an AttributeError when MACH's Python files in a project came from different versions. Once MACH is
// installed again it is not a defect of the version running, so it is not offered.
func TestARecordOfAMixedInstallFromAnEarlierVersionIsNotOffered(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	base := `{"schema": 1, "first_seen": "2026-11-23T10:00:00Z", "last_seen": "2026-11-23T10:00:00Z", "count": 2, "reported": null,
	"script": "ticket/scripts/ticket.py", "command": ["slice-check"], "exception": %q, "message": %q, "traceback": [],
	"mach": {"version": %q, "install": "project"}, "id": %q, "fingerprint": %q, "python": "3.12.1"}`
	for _, r := range []struct{ id, exception, message, version string }{
		{"96424cb9f8c4", "AttributeError", "module 'issue_rules' has no attribute 'slice_ready_event'", "0.19.1"},
		{"aaaaaaaaaaaa", "AttributeError", "module 'issue_rules' has no attribute 'slice_ready_event'", "0.20.0"},
		{"bbbbbbbbbbbb", "KeyError", "'x'", "0.19.1"},
	} {
		p.Write(".factory/local/faults/"+r.id+".json", fmt.Sprintf(base, r.exception, r.message, r.version, r.id, r.id+strings.Repeat("0", 52)))
	}
	var ids []string
	for _, r := range Unreported(p.Dir, "0.20.0") {
		ids = append(ids, r.ID)
	}
	if strings.Join(ids, " ") != "aaaaaaaaaaaa bbbbbbbbbbbb" && strings.Join(ids, " ") != "bbbbbbbbbbbb aaaaaaaaaaaa" {
		t.Fatal(ids)
	}
	// A record 0.38.1 wrote is read and written back with nothing lost.
	if err := MarkReported(p.Dir, "bbbbbbbbbbbb", "u", "comment", time.Now()); err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(p.Read(".factory/local/faults/bbbbbbbbbbbb.json")), &raw); err != nil {
		t.Fatal(err)
	}
	if raw["python"] != "3.12.1" || raw["script"] != "ticket/scripts/ticket.py" || raw["count"] != 2.0 {
		t.Fatal(raw)
	}
}
