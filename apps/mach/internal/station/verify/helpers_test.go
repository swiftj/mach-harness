package verify

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	answerpkg "mach/internal/answer"
	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/testkit"
)

const ticket = "LOCAL-001"

var targets = []string{"AC-01", "AC-02", "AC-03", "R1", "R2", "R3", "R4", "R5"}

const note = "Called invite() as a consumer and observed the expected outcome and unchanged seat count."

const sandboxSaid = "browserType.launch: Failed to launch chromium because executable doesn't start\nError: spawn EPERM: Operation not permitted\n"
const headlessSaid = "No browser could start here, so there are no screenshots; this was verified from logs and saved pages."

// screen is a stand-in machine: which tools are installed, and what starting a browser answers. Nothing real starts.
type screen struct {
	tools    []string
	code     int
	timedOut bool
	out      string
	calls    [][]string
}

func (s *screen) system() System {
	return System{
		Which: func(name string) string {
			if contains(s.tools, name) {
				return "/fake/bin/" + name
			}
			return ""
		},
		Launch: func(_ context.Context, argv []string, _ string, _ []string, _ time.Duration) (int, bool, string) {
			s.calls = append(s.calls, argv)
			return s.code, s.timedOut, s.out
		},
	}
}

// set says how the next browser start answers.
func (s *screen) set(code int, timedOut bool, out string, tools ...string) {
	s.code, s.timedOut, s.out, s.calls = code, timedOut, out, nil
	if tools != nil {
		s.tools = tools
	}
}

// fx is a verification test: a project from a 0.38.1 fixture, the verify commands, a stand-in machine.
type fx struct {
	t      *testing.T
	p      *testkit.Project
	screen *screen
	needs  *Needs
}

// driver writes a check's driver, a shell script.
func (f *fx) driver(check, text string) { f.write(f.ev(checksDir, check, driverFile), text) }

// built is the 0.38.1 "built" fixture: LOCAL-001 built and not yet verified. By default a browser "starts" through a
// Playwright on PATH, as in 0.38.1's tests.
func built(t *testing.T) *fx { return from(t, "built") }

func from(t *testing.T, fixture string) *fx {
	t.Helper()
	t.Parallel()
	return fromSerial(t, fixture)
}

// fromSerial is from for a test that changes the process's environment, which cannot run beside others.
func fromSerial(t *testing.T, fixture string) *fx {
	t.Helper()
	p := testkit.Fixture(t, fixture)
	f := &fx{t: t, p: p, screen: &screen{tools: []string{"node", "playwright", "python3"}, out: "A headless browser started and closed."}}
	f.needs = &Needs{}
	f.needs.System = f.screen.system()
	mach := machStandIn(t)
	f.needs.System.Self = func() (string, error) { return mach, nil }
	p.Root = &cli.Command{Name: "mach", Sub: Commands(*f.needs)}
	return f
}

// rebuild makes the command tree again after the needs changed.
func (f *fx) rebuild() { f.p.Root = &cli.Command{Name: "mach", Sub: Commands(*f.needs)} }

func (f *fx) cell(name ...string) string {
	return f.p.Path(append([]string{".factory", "worktrees", ticket}, name...)...)
}
func (f *fx) ev(name ...string) string { return f.cell(append([]string{"evidence"}, name...)...) }
func (f *fx) work() string             { return f.cell("repo") }

// v runs a verify command and returns how it ended.
func (f *fx) v(args ...string) *testkit.Ran {
	f.t.Helper()
	return f.p.Mach(append([]string{"verify"}, args...)...)
}

// ok runs a verify command that must be done and returns its answer.
func (f *fx) ok(args ...string) map[string]any {
	f.t.Helper()
	got := map[string]any{}
	f.v(args...).OK().Into(&got)
	return got
}

// refused runs a verify command that must be refused under code and returns its message.
func (f *fx) refused(code string, args ...string) string {
	f.t.Helper()
	msg, next := f.v(args...).Refused(code)
	return msg + " " + next
}

// start starts verification and returns verify-start.json.
func (f *fx) start() map[string]any {
	f.t.Helper()
	f.ok("start", ticket)
	return f.readJSON(f.cell(StartFile))
}

func (f *fx) readJSON(path string) map[string]any {
	f.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(data, &m); err != nil {
		f.t.Fatal(err)
	}
	return m
}

func (f *fx) results() *Results {
	f.t.Helper()
	r := &Results{}
	if err := store.Read(f.ev(ResultsFile), r); err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *fx) summary() *Summary {
	f.t.Helper()
	s := &Summary{}
	if err := store.Read(f.ev(SummaryFile), s); err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fx) cellJSON() map[string]any { return f.readJSON(f.cell("cell.json")) }

// setCell changes fields of cell.json, as a test reaches into the record.
func (f *fx) setCell(changes map[string]any) {
	f.t.Helper()
	m := f.cellJSON()
	for k, v := range changes {
		m[k] = v
	}
	f.write(f.cell("cell.json"), m)
}

func (f *fx) write(path string, v any) {
	f.t.Helper()
	var data []byte
	if s, ok := v.(string); ok {
		data = []byte(s)
	} else {
		var err error
		if data, err = json.Marshal(v); err != nil {
			f.t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// configure writes the project's settings with this verify section.
func (f *fx) configure(verify map[string]any) {
	f.t.Helper()
	f.write(f.p.Path(".factory", "config.json"), map[string]any{"verify": verify})
}

// capture writes a file in the evidence folder and returns its name there.
func (f *fx) capture(name, text string) string {
	f.t.Helper()
	f.write(f.ev(name), text)
	return name
}

func (f *fx) record(target string) map[string]any {
	f.t.Helper()
	return f.ok("record", ticket, target, "--result", "pass", "--evidence", f.capture("consumer-run.log", "AC-01 ok\n"), "--note", note)
}

func (f *fx) recordFail(target, why string) {
	f.t.Helper()
	f.ok("record", ticket, target, "--result", "fail", "--evidence", f.capture("consumer-run.log", "AC-01 ok\n"), "--note", why)
}

func (f *fx) proveAll(failing ...string) {
	f.t.Helper()
	for _, t := range targets {
		if contains(failing, t) {
			f.recordFail(t, "The spec expects the invitation to be refused; "+t+" was accepted and a seat was taken.")
		} else {
			f.record(t)
		}
	}
}

// finish runs finish and returns the verdict's answer; an INCOMPLETE_EVIDENCE refusal is returned as its message.
func (f *fx) finish() (map[string]any, string) {
	f.t.Helper()
	r := f.v("finish", ticket)
	if r.Code == 0 {
		got := map[string]any{}
		r.Into(&got)
		return got, ""
	}
	msg, _ := r.Refused("incomplete-evidence")
	return nil, msg
}

func (f *fx) status() map[string]any { return f.ok("status", ticket) }

func (f *fx) read(path string) string {
	f.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

func has(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Fatalf("wanted %q in:\n%s", want, text)
	}
}

func hasNot(t *testing.T, text, want string) {
	t.Helper()
	if strings.Contains(text, want) {
		t.Fatalf("did not want %q in:\n%s", want, text)
	}
}

func eq[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func strs(v any) []string {
	var out []string
	if list, ok := v.([]any); ok {
		for _, x := range list {
			s, _ := x.(string)
			out = append(out, s)
		}
	}
	return out
}

func ids(prove any) []string {
	var out []string
	for _, item := range prove.([]any) {
		out = append(out, item.(map[string]any)["id"].(string))
	}
	return out
}

func join(l []string) string { return strings.Join(l, ",") }

// exact runs a command line as given, without the --json testkit adds at the end (which would land after "--").
func (f *fx) exact(args ...string) map[string]any {
	f.t.Helper()
	var stdout, stderr bytes.Buffer
	code := cli.Run(context.Background(), f.p.Root, args, cli.IO{Stdout: &stdout, Stderr: &stderr, Stdin: strings.NewReader(""),
		Env: os.Getenv, Now: f.p.Now, Dir: f.p.Dir})
	if code != 0 {
		f.t.Fatalf("ended with %d: %s %s", code, stdout.String(), stderr.String())
	}
	got := map[string]any{}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		f.t.Fatal(err, stdout.String())
	}
	return got
}

// words runs a command as a person does, without --json, and returns what it said on standard output.
func (f *fx) words(args ...string) string {
	f.t.Helper()
	var stdout, stderr bytes.Buffer
	code := cli.Run(context.Background(), f.p.Root, append([]string{"verify"}, args...), cli.IO{Stdout: &stdout, Stderr: &stderr,
		Stdin: strings.NewReader(""), Env: os.Getenv, Now: f.p.Now, Dir: f.p.Dir})
	if code != 0 {
		f.t.Fatalf("ended with %d: %s %s", code, stdout.String(), stderr.String())
	}
	return stdout.String()
}

// old makes a file an hour older than now.
func old(t *testing.T, path string) {
	t.Helper()
	at := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// newVT is the station's view of the fixture's ticket, for a test that looks at it directly.
func newVT(t *testing.T, f *fx) *vt {
	t.Helper()
	var out bytes.Buffer
	c := &cli.Call{Context: context.Background(), Project: f.p.Dir, Out: &answerpkg.Out{Stdout: &out, Stderr: &out}, Env: os.Getenv, Now: f.p.Now, Dir: f.p.Dir}
	v, err := open(c, f.needs, ticket)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
