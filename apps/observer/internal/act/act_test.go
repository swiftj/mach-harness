package act

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fake struct {
	dir, program, project, scratch string
}

// newFake: the test binary as the project's mach (a link to it at .factory/bin/mach; fake_test.go).
func newFake(t *testing.T) (*fake, *Runner) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	f := &fake{dir: dir, project: filepath.Join(dir, "project")}
	f.program = filepath.Join(f.project, ".factory", "bin", ProgramName())
	f.scratch = filepath.Join(f.project, ".factory", "local", "observer")
	os.MkdirAll(filepath.Dir(f.program), 0o755)
	os.MkdirAll(f.scratch, 0o700)
	if err := os.Symlink(self, f.program); err != nil {
		t.Skip("no symbolic link to the test binary:", err)
	}
	f.mode(t, map[string]any{"stdout": `{"ok": 1}`})
	located, err := LocateProgram("", "", f.project)
	if err != nil || located.Program != f.program || located.Install != "project" {
		t.Fatalf("%+v %v", located, err)
	}
	r, err := New(Config{Mach: located.Program, Project: f.project, Scratch: f.scratch})
	if err != nil {
		t.Fatal(err)
	}
	return f, r
}

func (f *fake) mode(t *testing.T, m map[string]any) {
	t.Helper()
	b, _ := json.Marshal(m)
	os.WriteFile(filepath.Join(filepath.Dir(f.program), "mode.json"), b, 0o644)
}

type call struct {
	Argv    []string `json:"argv"`
	Cwd     string   `json:"cwd"`
	Git     []string `json:"git"`
	Exec    bool     `json:"exec"`
	Answers any      `json:"answers"`
}

func (f *fake) calls(t *testing.T) []call {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(f.program), "calls.jsonl"))
	var out []call
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var c call
		json.Unmarshal([]byte(line), &c)
		out = append(out, c)
	}
	return out
}

func str(s string) *string { return &s }

// The four requests run exactly these vectors, with values as --name=value, in the project, without
// Git's variables or the execution's ID.
func TestFixedVectors(t *testing.T) {
	f, r := newFake(t)
	t.Setenv("GIT_DIR", "/elsewhere")
	t.Setenv("GIT_SSH_COMMAND", "ssh")
	t.Setenv("MACH_EXECUTION_ID", "x0123456789ab")
	ctx := context.Background()
	for _, reply := range []Reply{r.Needs(ctx), r.Status(ctx), r.Stop(ctx),
		r.Decide(ctx, Decision{Ticket: "T-1", Option: "send-back", Body: Body{By: str("-rf A"), Reason: str("--json because\nit is wrong")}}, nil),
		r.Decide(ctx, Decision{Ticket: "T-2", Option: "accept", Body: Body{ADRs: []string{"ADR-0007", "ADR-0008"}}}, nil),
		r.Decide(ctx, Decision{Ticket: "T-3", Option: "set-test-command", Body: Body{TestCmd: str("make test"), Reason: str("the old one is gone")}}, nil),
		r.Decide(ctx, Decision{Ticket: "6", Option: "carry-on", Body: Body{Guidance: str("--json; rm -rf / `x` $(y)\nKeep the date in UTC.")}}, nil),
		r.Decide(ctx, Decision{Ticket: "6", Option: "carry-on"}, nil),
		r.Decide(ctx, Decision{Ticket: "7", Option: "resolve-main"}, nil),
	} {
		if !reply.OK() || string(reply.Data) != `{"ok": 1}` {
			t.Fatalf("%+v", reply)
		}
	}
	want := [][]string{
		{"decide", "--json"},
		{"factory", "status", "--json"},
		{"factory", "stop", "--json"},
		{"decide", "do", "T-1", "send-back", "--by=-rf A", "--reason=--json because\nit is wrong", "--via=floor", "--json"},
		{"decide", "do", "T-2", "accept", "--adr=ADR-0007", "--adr=ADR-0008", "--via=floor", "--json"},
		{"decide", "do", "T-3", "set-test-command", "--reason=the old one is gone", "--test-cmd=make test", "--via=floor", "--json"},
		// The guidance is one argument, as written: never a shell string, never read as another option.
		{"decide", "do", "6", "carry-on", "--guidance=--json; rm -rf / `x` $(y)\nKeep the date in UTC.", "--via=floor", "--json"},
		{"decide", "do", "6", "carry-on", "--via=floor", "--json"},
		// 0.31.0: the builder resolves a conflict with main, carried out by decide do like carry-on.
		{"decide", "do", "7", "resolve-main", "--via=floor", "--json"},
	}
	calls := f.calls(t)
	if len(calls) != len(want) {
		t.Fatalf("%d calls", len(calls))
	}
	for i, c := range calls {
		// The command words first, the project last: mach walks its command tree from the first word.
		if strings.Join(c.Argv, "\x00") != strings.Join(append(want[i], "--project="+f.project), "\x00") {
			t.Errorf("call %d: %q", i, c.Argv)
		}
		if c.Cwd != f.project || len(c.Git) != 0 || c.Exec {
			t.Errorf("call %d ran in %s with Git variables %v, execution %v", i, c.Cwd, c.Git, c.Exec)
		}
	}
	if r.Program() != f.program {
		t.Fatalf("%s", r.Program())
	}
}

// Answers go through a private file in the observer's folder, removed afterwards.
func TestAnswersFile(t *testing.T) {
	f, r := newFake(t)
	reply := r.Decide(context.Background(), Decision{Ticket: "T-1", Option: "answers", Body: Body{Answers: []Answer{{N: 1, Answer: str("Yes, weekly.")}, {N: 2, LeaveOpen: true}}}}, nil)
	if !reply.OK() {
		t.Fatalf("%+v", reply)
	}
	c := f.calls(t)[0]
	file := ""
	for _, a := range c.Argv {
		if v, ok := strings.CutPrefix(a, "--answers-file="); ok {
			file = v
		}
	}
	if filepath.Dir(file) != f.scratch {
		t.Fatalf("answers file %q", file)
	}
	if b, _ := json.Marshal(c.Answers); string(b) != `[{"answer":"Yes, weekly.","n":1},{"leave_open":true,"n":2}]` {
		t.Fatalf("answers %s", b)
	}
	if _, err := os.Lstat(file); err == nil {
		t.Fatal("the answers file outlived the run")
	}
	entries, _ := os.ReadDir(f.scratch)
	if len(entries) != 0 {
		t.Fatalf("left behind: %v", entries)
	}
}

// How mach ends: 0 done, 1 refused ({"refused": ...} on stdout), 2 not understood ("mach: ..." on
// stderr), 3 a fault ({"fault": ...} on stdout); anything else, or no JSON, a failure.
func TestResultsMapped(t *testing.T) {
	f, r := newFake(t)
	ctx := context.Background()
	f.mode(t, map[string]any{"code": 1, "stdout": `{"refused": {"code": "not-on-offer", "message": "\"merge\" is not on offer for T-1 now, so nothing was recorded.", "next": "/mach decide T-1 lists what is."}}`,
		"stderr": ""})
	if got := r.Needs(ctx); got.Kind != KindRefused || got.Message != `"merge" is not on offer for T-1 now, so nothing was recorded. /mach decide T-1 lists what is.` {
		t.Fatalf("%+v", got)
	}
	f.mode(t, map[string]any{"code": 1, "stdout": `{"refused": {"code": "x", "message": "Not here."}}`})
	if got := r.Needs(ctx); got.Kind != KindRefused || got.Message != "Not here." {
		t.Fatalf("a refusal with no next: %+v", got)
	}
	// Without --json (never sent) mach writes its refusal on stderr: it is read too.
	f.mode(t, map[string]any{"code": 1, "stdout": " ", "stderr": "Refused: Not now.\nTry later.\n"})
	if got := r.Needs(ctx); got.Kind != KindRefused || got.Message != "Not now. Try later." {
		t.Fatalf("%+v", got)
	}
	f.mode(t, map[string]any{"code": 1, "stdout": "{}"})
	if got := r.Needs(ctx); got.Kind != KindFailed || !strings.Contains(got.Message, "exit code 1") {
		t.Fatalf("exit 1 with no refusal: %+v", got)
	}
	f.mode(t, map[string]any{"code": 2, "stdout": " ", "stderr": "mach: flag provided but not defined: -bogus\n\nmach decide [<ticket>...]\n"})
	if got := r.Needs(ctx); got.Kind != KindInvalid || got.Message != "MACH did not accept the request: flag provided but not defined: -bogus" {
		t.Fatalf("%+v", got)
	}
	f.mode(t, map[string]any{"stdout": "not json"})
	if got := r.Needs(ctx); got.Kind != KindFailed {
		t.Fatalf("%+v", got)
	}
	f.mode(t, map[string]any{"code": 3, "stdout": `{"fault": {"message": "open .factory/x: permission denied"}}`})
	if got := r.Needs(ctx); got.Kind != KindFailed || !strings.Contains(got.Message, "open .factory/x: permission denied.") || !strings.Contains(got.Message, "/mach report") {
		t.Fatalf("%+v", got)
	}
	f.mode(t, map[string]any{"code": 3, "stdout": "{}"})
	if got := r.Needs(ctx); got.Kind != KindFailed || !strings.Contains(got.Message, "MACH failed") {
		t.Fatalf("%+v", got)
	}
	f.mode(t, map[string]any{"code": 4, "stdout": "{}"})
	if got := r.Needs(ctx); got.Kind != KindFailed || !strings.Contains(got.Message, "exit code 4") {
		t.Fatalf("%+v", got)
	}
	f.mode(t, map[string]any{"flood": 5 << 20})
	if got := r.Needs(ctx); got.Kind != KindFailed || !strings.Contains(got.Message, "larger") {
		t.Fatalf("%+v", got)
	}
}

// A time limit kills the whole process group, children included.
func TestTimeoutKillsTheGroup(t *testing.T) {
	f, r := newFake(t)
	r.cfg.ReadTimeout = 500 * time.Millisecond
	child := filepath.Join(f.dir, "child.pid")
	f.mode(t, map[string]any{"child": child})
	started := time.Now()
	got := r.Needs(context.Background())
	if got.Kind != KindFailed || !strings.Contains(got.Message, "did not finish") || time.Since(started) > 10*time.Second {
		t.Fatalf("%+v after %s", got, time.Since(started))
	}
	b, err := os.ReadFile(child)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if out, _ := exec.Command("ps", "-p", strings.TrimSpace(string(b)), "-o", "stat=").Output(); strings.TrimSpace(string(out)) == "" || strings.HasPrefix(strings.TrimSpace(string(out)), "Z") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the child outlived the time limit")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// One decision at a time: a second waits its turn for BusyWait, then is a conflict that says it is
// recorded after the first (never "nothing was recorded"), and nothing of it runs.
func TestOneDecisionAtATime(t *testing.T) {
	f, r := newFake(t)
	r.cfg.BusyWait = 200 * time.Millisecond
	f.mode(t, map[string]any{"sleep": 1.5, "stdout": "{}"})
	done := make(chan Reply)
	go func() { done <- r.Decide(context.Background(), Decision{Ticket: "T-1", Option: "retry"}, nil) }()
	time.Sleep(400 * time.Millisecond)
	if got := r.Decide(context.Background(), Decision{Ticket: "T-2", Option: "retry"}, nil); got.Kind != KindConflict || got.Message != BusyMessage {
		t.Fatalf("%+v", got)
	}
	if got := r.Stop(context.Background()); got.Kind != KindConflict || strings.Contains(got.Message, "again") {
		t.Fatalf("stop while deciding: %+v", got)
	}
	if got := <-done; !got.OK() {
		t.Fatalf("%+v", got)
	}
	if n := len(f.calls(t)); n != 1 {
		t.Fatalf("%d runs", n)
	}
}

// A second decision that comes while the first is nearly done waits for it and is then run.
func TestASecondDecisionWaitsItsTurn(t *testing.T) {
	f, r := newFake(t)
	r.cfg.BusyWait = 5 * time.Second
	f.mode(t, map[string]any{"sleep": 0.6, "stdout": "{}"})
	done := make(chan Reply)
	go func() { done <- r.Decide(context.Background(), Decision{Ticket: "T-1", Option: "retry"}, nil) }()
	time.Sleep(200 * time.Millisecond)
	if got := r.Decide(context.Background(), Decision{Ticket: "T-2", Option: "retry"}, nil); !got.OK() {
		t.Fatalf("the second decision: %+v", got)
	}
	if got := <-done; !got.OK() {
		t.Fatalf("%+v", got)
	}
	if n := len(f.calls(t)); n != 2 {
		t.Fatalf("%d runs", n)
	}
}

// mach waited for a decision made elsewhere (a terminal's) and recorded nothing yet: a conflict,
// with the same sentence, so the page asks again.
func TestMachBusyIsAConflict(t *testing.T) {
	f, r := newFake(t)
	f.mode(t, map[string]any{"stdout": `{"ticket_id": "T-1", "option": "approve", "done": false, "busy": true, "now": "Recording after another decision finishes."}`})
	if got := r.Decide(context.Background(), Decision{Ticket: "T-1", Option: "approve"}, nil); got.Kind != KindConflict || got.Message != BusyMessage {
		t.Fatalf("%+v", got)
	}
}

// decide do exits 0 with done: false when it recorded nothing for a reason that is not a refusal:
// someone's decision came first, the option needs Claude Code, or a person's own resolution did not
// pass its check. Each is an answer the page shows, never a refusal or a failure.
func TestNotDoneIsAnAnswer(t *testing.T) {
	f, r := newFake(t)
	for _, answer := range []string{
		`{"ticket_id": "T-1", "option": "approve", "done": false, "already_decided": true, "decided": {"option": "approve", "at": "2026-12-01T10:00:00Z", "via": "floor"}, "now": "Approved at 10:00 UTC.", "warnings": [], "supervisor": "none"}`,
		`{"ticket_id": "T-1", "option": "exception", "done": false, "in_conversation": true, "command": "/mach decide T-1", "why": "Read with an agent first.", "warnings": [], "supervisor": "none"}`,
		`{"ticket_id": "T-1", "option": "run", "done": false, "now": "The branch does not hold main yet. Nothing was recorded; Let the builder resolve it is still on offer.", "warnings": [], "supervisor": "none"}`,
	} {
		f.mode(t, map[string]any{"stdout": answer})
		got := r.Decide(context.Background(), Decision{Ticket: "T-1", Option: "run"}, nil)
		if !got.OK() {
			t.Fatalf("%s: %+v", answer, got)
		}
		if d := ParseDecided(got.Data); d.Done || d.Now == nil && d.Why == nil {
			t.Fatalf("%+v", d)
		}
	}
}

// What a decision on a ticket another worker holds, a take-over and a decision another person made
// moot give the page.
func TestDecidedWarningsTakeOverAndAlreadyDecided(t *testing.T) {
	d := ParseDecided([]byte(`{"ticket_id": "T-1", "option": "approve", "done": true, "by": "Ann Lee",
		"warnings": ["Another worker was handed this ticket's review step at 02:47 UTC and may still be at work."],
		"now": "Ann Lee's approval of T-1 is recorded."}`))
	if !d.Done || len(d.Warnings) != 1 || !strings.HasPrefix(d.Warnings[0], "Another worker was handed") || d.AlreadyDecided {
		t.Fatalf("%+v", d)
	}
	d = ParseDecided([]byte(`{"ticket_id": "T-1", "option": "take-over", "done": true, "by": "Ann Lee", "took_over": {"taken": true, "step": "build"},
		"now": "Ann Lee took over T-1's build step. The other worker is stopped at its next step."}`))
	if !d.TookOver || d.Now == nil || !strings.HasPrefix(*d.Now, "You took over T-1's build step.") {
		t.Fatalf("%+v %v", d, *d.Now)
	}
	d = ParseDecided([]byte(`{"ticket_id": "T-1", "option": "approve", "done": false, "already_decided": true, "by": "Bo Ek",
		"decided": {"option": "approve", "at": "2026-11-25T14:02:00Z", "via": "floor"},
		"now": "Approved by Dana at 14:02 UTC. It is now waiting for the merge."}`))
	if !d.AlreadyDecided || d.Done || d.DecidedAt == nil || *d.DecidedAt != "2026-11-25T14:02:00Z" || *d.Now != "Approved by Dana at 14:02 UTC. It is now waiting for the merge." {
		t.Fatalf("%+v", d)
	}
	if d = ParseDecided([]byte(`{"done": false, "already_decided": true, "decided": {"at": "<script>"}}`)); d.DecidedAt != nil || d.Warnings == nil {
		t.Fatalf("%+v", d)
	}
}

// What is refused before mach sees it.
func TestDecisionChecks(t *testing.T) {
	_, r := newFake(t)
	long := strings.Repeat("x", MaxReason+1)
	for name, d := range map[string]Decision{
		"ticket with a dash first": {Ticket: "-T", Option: "retry"},
		"ticket with a slash":      {Ticket: "T/1", Option: "retry"},
		"ticket with dots":         {Ticket: "T..1", Option: "retry"},
		"unknown option":           {Ticket: "T-1", Option: "audit"},
		"option shape":             {Ticket: "T-1", Option: "--json"},
		"interview":                {Ticket: "T-1", Option: "interview"},
		"abandon, never offered":   {Ticket: "T-1", Option: "abandon", Body: Body{Reason: str("Not needed.")}},
		"name with a newline":      {Ticket: "T-1", Option: "retry", Body: Body{By: str("A\nB")}},
		"empty name":               {Ticket: "T-1", Option: "retry", Body: Body{By: str("  ")}},
		"reason with NUL":          {Ticket: "T-1", Option: "send-back", Body: Body{Reason: str("a\x00b")}},
		"reason with ESC":          {Ticket: "T-1", Option: "send-back", Body: Body{Reason: str("a\x1b[2Jb")}},
		"reason too long":          {Ticket: "T-1", Option: "send-back", Body: Body{Reason: &long}},
		"bad ADR":                  {Ticket: "T-1", Option: "accept", Body: Body{ADRs: []string{"ADR-7"}}},
		"test command with a line": {Ticket: "T-1", Option: "set-test-command", Body: Body{TestCmd: str("make\nrm -rf /")}},
		"answers elsewhere":        {Ticket: "T-1", Option: "retry", Body: Body{Answers: []Answer{{N: 1, LeaveOpen: true}}}},
		"no answers":               {Ticket: "T-1", Option: "answers"},
		"answer twice":             {Ticket: "T-1", Option: "answers", Body: Body{Answers: []Answer{{N: 1, LeaveOpen: true}, {N: 1, Answer: str("a")}}}},
		"answer and open":          {Ticket: "T-1", Option: "answers", Body: Body{Answers: []Answer{{N: 1, LeaveOpen: true, Answer: str("a")}}}},
		"guidance elsewhere":       {Ticket: "T-1", Option: "retry", Body: Body{Guidance: str("do it better")}},
		"guidance with ESC":        {Ticket: "T-1", Option: "carry-on", Body: Body{Guidance: str("a\x1b[2Jb")}},
		"guidance blank":           {Ticket: "T-1", Option: "carry-on", Body: Body{Guidance: str("  \n ")}},
		"guidance too long":        {Ticket: "T-1", Option: "carry-on", Body: Body{Guidance: str(strings.Repeat("y", MaxGuidance+1))}},
	} {
		if got := r.Decide(context.Background(), d, nil); got.Kind != KindInvalid {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// "wait" only when the list offers it now with do: true.
	if got := r.Decide(context.Background(), Decision{Ticket: "T-1", Option: "wait"}, func(t, o string) bool { return t == "T-1" && o == "wait" }); !got.OK() {
		t.Fatalf("%+v", got)
	}
	if got := r.Decide(context.Background(), Decision{Ticket: "T-1", Option: "wait"}, nil); got.Kind != KindInvalid {
		t.Fatalf("%+v", got)
	}
	// Guidance on another option only when the list offered it with takes: ["guidance"].
	takes := func(t, o string) bool { return t == "T-1" && (o == "revise" || o == TakesKey("revise", "guidance")) }
	if got := r.Decide(context.Background(), Decision{Ticket: "T-1", Option: "revise", Body: Body{Guidance: str("smaller steps")}}, takes); !got.OK() {
		t.Fatalf("%+v", got)
	}
}

func TestDecodeBody(t *testing.T) {
	for _, bad := range []string{`[]`, `{"by": 1}`, `{"who": "a"}`, `{} {}`, `{"by": "a"`} {
		if _, err := DecodeBody([]byte(bad)); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	b, err := DecodeBody([]byte(`{"by": "Ann", "answers": [{"n": 1, "answer": "x"}, {"n": 2, "leave_open": true}]}`))
	if err != nil || *b.By != "Ann" || len(b.Answers) != 2 {
		t.Fatalf("%+v %v", b, err)
	}
}

func TestParseDecidedTakesTheNameOut(t *testing.T) {
	d := ParseDecided([]byte(`{"ticket_id": "T-1", "option": "approve", "done": true, "by": "Ann  Lee", "via": "floor",
		"now": "Ann Lee's approval of T-1 is recorded. The Factory carries it on in the background: it merges or waits.",
		"station": {"answer": {"by": "Ann Lee"}}, "supervisor": "woken", "unparked": false, "pid": 4242}`))
	b, _ := json.Marshal(d)
	if strings.Contains(string(b), "Ann") || strings.Contains(string(b), "4242") || d.Now == nil || !strings.HasPrefix(*d.Now, "Your approval of T-1") || *d.Supervisor != "woken" {
		t.Fatalf("%s", b)
	}
	c := ParseDecided([]byte(`{"ticket_id": "T-1", "option": "exception", "done": false, "in_conversation": true, "command": "/mach decide T-1", "why": "A security exception is read with an agent."}`))
	if !c.InConversation || *c.Command != "/mach decide T-1" || c.Why == nil {
		t.Fatalf("%+v", c)
	}
}

// The name is taken out only where it stands as words of its own: git's user.name may be one
// letter ("t"), and "with" must stay "with".
func TestParseDecidedReplacesTheNameAsAWord(t *testing.T) {
	d := ParseDecided([]byte(`{"ticket_id": "T-1", "option": "carry-on", "done": false, "by": "t", "already_decided": true,
		"now": "Carried on with a fix by t in the Factory Floor at 21:34 UTC. t's guidance is kept; T-1 is not waiting."}`))
	if d.Now == nil || *d.Now != "Carried on with a fix by you in the Factory Floor at 21:34 UTC. your guidance is kept; T-1 is not waiting." {
		t.Fatalf("%v", *d.Now)
	}
	d = ParseDecided([]byte(`{"done": true, "by": "Ann", "now": "Ann's approval is recorded; Annabel's is not needed."}`))
	if *d.Now != "Your approval is recorded; Annabel's is not needed." {
		t.Fatalf("%v", *d.Now)
	}
}

func TestParseStatusIsDefensive(t *testing.T) {
	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	got := ParseStatus([]byte(`{"factory": "supervised", "supervisor": {"running": true, "pid": 9, "since": "2026-11-24T09:00:00Z", "lifetime": "session"}, "executions": [{}, {}]}`), now)
	if !got.Known || !*got.Running || *got.Lifetime != "session" || *got.Executions != 2 || *got.Since != "2026-11-24T09:00:00Z" || *got.Mode != "supervised" {
		t.Fatalf("%+v", got)
	}
	odd := ParseStatus([]byte(`{"supervisor": {"running": "yes", "lifetime": "forever", "since": "<script>"}}`), now)
	if odd.Known || odd.Running != nil || odd.Lifetime != nil || odd.Since != nil || odd.Executions != nil {
		t.Fatalf("%+v", odd)
	}
	if s := ParseStop([]byte(`{"stopped": [{"execution_id": "x"}], "supervisor_stopped": true, "note": "Stopped."}`)); *s.Stopped != 1 || !*s.SupervisorStopped || *s.Note != "Stopped." {
		t.Fatalf("%+v", s)
	}
	if got.Unpushed != nil || odd.Unpushed != nil {
		t.Fatalf("unpushed without mach saying so: %+v %+v", got.Unpushed, odd.Unpushed)
	}
}

// The merged tickets only on this computer pass on as identifiers and numbers; mach's sentence does not.
func TestParseStatusReadsTheUnpushedTicketsAsFactsOnly(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	got := ParseStatus([]byte(`{"factory": "disabled", "supervisor": {"running": false}, "unpushed": {"branch": "main", "tickets": ["13", "16", "<b>x</b>", 7], "commits": 9, "github": true, "in_words": "<script>"}}`), now)
	u := got.Unpushed
	if u == nil || u.Count != 2 || len(u.Tickets) != 2 || u.Tickets[1] != "16" || *u.Commits != 9 || *u.Branch != "main" || !u.GitHub {
		t.Fatalf("%+v", u)
	}
	data, _ := json.Marshal(got)
	if strings.Contains(string(data), "script") || strings.Contains(string(data), "in_words") {
		t.Fatalf("passed on: %s", data)
	}
	odd := ParseStatus([]byte(`{"unpushed": {"branch": "main; rm", "tickets": ["13"], "commits": -1}}`), now)
	if odd.Unpushed == nil || odd.Unpushed.Branch != nil || odd.Unpushed.Commits != nil || odd.Unpushed.GitHub {
		t.Fatalf("%+v", odd.Unpushed)
	}
	if none := ParseStatus([]byte(`{"unpushed": {"tickets": []}}`), now); none.Unpushed != nil {
		t.Fatalf("%+v", none.Unpushed)
	}
}

// mach is found as --mach names it, else in the project's .factory/bin, else beside this program,
// else in MACH's repository; never a script or an interpreter, never on PATH.
func TestLocate(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	repo := filepath.Join(dir, "mach")
	bin := filepath.Join(repo, "apps", "observer", "bin", "mach-observer")
	program := func(path string, mode os.FileMode) {
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte("#!/bin/sh\n"), mode)
	}
	program(bin, 0o755)
	project := filepath.Join(dir, "project")
	os.MkdirAll(project, 0o755)
	if _, err := LocateProgram("", bin, project); err == nil {
		t.Fatal("found where nothing is")
	}
	built := filepath.Join(repo, "apps", "mach", "bin", ProgramName())
	program(built, 0o755)
	if got, err := LocateProgram("", bin, project); err != nil || got.Program != built || got.Install != "checkout" {
		t.Fatalf("MACH's repository: %+v %v", got, err)
	}
	installed := filepath.Join(project, ".factory", "bin", ProgramName())
	program(installed, 0o644) // not a program this user may run
	if got, err := LocateProgram("", bin, project); err != nil || got.Program != built {
		t.Fatalf("a file that cannot be run was taken: %+v %v", got, err)
	}
	os.Chmod(installed, 0o755)
	if got, err := LocateProgram("", bin, project); err != nil || got.Program != installed || got.Install != "project" {
		t.Fatalf("the project's own: %+v %v", got, err)
	}
	// A project's own observer, with no project named: the mach beside it.
	projBin := filepath.Join(project, ".factory", "bin", "mach-observer")
	program(projBin, 0o755)
	if got, err := LocateProgram("", projBin, ""); err != nil || got.Program != installed || got.Install != "beside" {
		t.Fatalf("beside this program: %+v %v", got, err)
	}
	// --mach wins, used as given, and must be a program.
	other := filepath.Join(dir, "elsewhere", ProgramName())
	program(other, 0o755)
	if got, err := LocateProgram(other, bin, project); err != nil || got.Program != other || got.Install != "explicit" {
		t.Fatalf("--mach: %+v %v", got, err)
	}
	if _, err := LocateProgram(filepath.Join(dir, "elsewhere"), bin, project); err == nil {
		t.Fatal("a folder was accepted as the program")
	}
	if _, err := New(Config{Mach: filepath.Join(dir, "elsewhere"), Project: project, Scratch: project}); err == nil {
		t.Fatal("New took a folder as the program")
	}
}
