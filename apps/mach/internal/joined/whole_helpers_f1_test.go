package joined_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mach/internal/factory/decide/notify"
	"mach/internal/joined"
	"mach/internal/testkit"
	"mach/internal/tree"
)

// Helpers of the whole-flow tests (whole_belt_test.go, whole_schedule_test.go, whole_walk_test.go). Every name here
// starts with f1, so that the other flow tests' helpers in this package never clash with them.

// f1Notices is decide's notifier as a test sees it: every banner and message it would have sent is recorded here, and
// nothing leaves the test.
type f1Notices struct {
	mu    sync.Mutex
	posts []string
	shown [][]string
}

func (n *f1Notices) machine() *notify.Machine {
	return &notify.Machine{OS: "test", Name: func() (string, error) { return "test-machine", nil }, Env: func(string) string { return "" },
		Post: func(url string, _ []byte) (bool, string) {
			n.mu.Lock()
			defer n.mu.Unlock()
			n.posts = append(n.posts, url)
			return true, ""
		},
		Show: func(_ context.Context, argv []string) (bool, string) {
			n.mu.Lock()
			defer n.mu.Unlock()
			n.shown = append(n.shown, argv)
			return true, ""
		}}
}

func (n *f1Notices) sent() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.posts) + len(n.shown)
}

// f1Fixture is a 0.38.1 fixture with the whole command tree, joined with a stand-in supervisor machine (nothing is
// started or launched) and a stand-in notifier. The clock can be moved on with f1Later.
func f1Fixture(t *testing.T, name string) (*testkit.Project, *machine, *f1Notices) {
	t.Helper()
	p := testkit.Fixture(t, name)
	m, n := &machine{}, &f1Notices{}
	p.Root = tree.RootWith(joined.Options{Version: "test", System: m.system(), Notify: n.machine()})
	for _, env := range []string{"ISSUE_PROVIDER", "MACH_EXECUTION_ID", "CLAUDECODE", "CLAUDE_PID"} {
		p.Env[env] = ""
	}
	return p, m, n
}

// f1Later moves the project's clock on by d from now on.
func f1Later(p *testkit.Project, d time.Duration) {
	now := p.Now
	p.Now = func() time.Time { return now().Add(d) }
}

// f1Install lays out MACH's files in the project's .claude as the installer writes them, and a stand-in Claude Code
// that answers the Factory's readiness probe, so that `factory start` can turn the Factory on. It puts a program on
// PATH: the test calling it must not be parallel.
func f1Install(p *testkit.Project) {
	p.T.Helper()
	p.Write(".claude/skills/mach/SKILL.md", "---\nname: mach\ndescription: the run skill\n---\nRun /mach pull.\n")
	p.Write(".claude/skills/mach-build/SKILL.md", "---\nname: mach-build\ndescription: build\n---\nSee ${CLAUDE_SKILL_DIR}/../mach-verify/SKILL.md\n")
	p.Write(".claude/skills/mach-verify/SKILL.md", "---\nname: mach-verify\n---\nverify\n")
	p.Write(".claude/agents/mach-builder.md", "---\nname: mach-builder\n---\nThe builder.\n")
	p.Write(".claude/workflows/mach-belt.js", "export const meta = {\n  name: 'mach-belt',\n};\n// runs /mach-build then /mach\n")
	p.Program("claude", `case "$1" in
--help) echo "--restricted --strict-mcp-config --plugin-dir --permission-mode --permission-prompts --tools --allowedTools --disallowedTools --add-dir --max-budget-usd --session-id --output-format";;
*) echo '{"type":"system","subtype":"init","permissionMode":"default","mcp_servers":[],"tools":[],"skills":["mach:belt"]}'; echo '{"type":"result","subtype":"success","is_error":false}';;
esac`)
}

// f1Step is a `mach next` answer as the run skill and the belt workflow read it: the conversation's answer (the step
// with its digest) and the belt's (BeltAnswer) both fit.
type f1Step struct {
	TicketID    string    `json:"ticket_id"`
	Stage       *string   `json:"stage"`
	Action      string    `json:"action"`
	Stop        bool      `json:"stop"`
	Reason      string    `json:"reason"`
	Needs       *string   `json:"needs"`
	AgentType   *string   `json:"agent_type"`
	Model       *string   `json:"model"`
	Prompt      *string   `json:"prompt"`
	Holder      string    `json:"holder"`
	Warnings    []string  `json:"warnings"`
	Seats       []f1Seat  `json:"seats"`
	SeatRefused string    `json:"seat_refused"`
	Digest      *struct{} `json:"digest"`
}

type f1Seat struct {
	Role      string `json:"role"`
	Model     string `json:"model"`
	AgentType string `json:"agent_type"`
	Prompt    string `json:"prompt"`
}

func f1Deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

var f1HolderRE = regexp.MustCompile(`pass --holder ([0-9a-f]{32}) to every MACH station command`)

// f1PromptHolder is the holder a worker's prompt tells it to pass to every station command, as the worker reads it.
func f1PromptHolder(t *testing.T, prompt string) string {
	t.Helper()
	m := f1HolderRE.FindStringSubmatch(prompt)
	if m == nil {
		t.Fatalf("the prompt names no holder:\n%s", prompt)
	}
	return m[1]
}

// f1Worker plays the agents a step starts (the builder, the verifier, the review seats) and the skills the
// conversation runs itself (merge, cleanup), by running the station commands each would run, as the skills say.
type f1Worker struct {
	*belt
	// files is what the builder writes for each task of the plan.
	files map[string]map[string]string
	// built is each task completed, in order, as "<task> <step>".
	built []string
	// beforeCleanup is the ticket's lifecycle as it stood just before cleanup removed its folder.
	beforeCleanup []map[string]any
}

func f1OnBelt(t *testing.T, p *testkit.Project) *f1Worker {
	b := &belt{Project: p, t: t, cell: p.Path(".factory", "worktrees", ticketID)}
	b.work = filepath.Join(b.cell, "repo")
	w := &f1Worker{belt: b, files: map[string]map[string]string{}}
	for _, s := range tasks {
		w.files[s.task] = s.files
	}
	return w
}

// f1With is args and the holder flag.
func f1With(holder string, args ...string) []string { return append(args, "--holder", holder) }

// tasksIn completes, test-first, every task the build station's next names (in a lane with lane set), writing the
// task's files in the working copy next names and completing it with the step next says, until no task is left.
func (w *f1Worker) tasksIn(holder string, lane ...string) {
	w.t.Helper()
	for range 12 {
		var next struct {
			Status       string `json:"status"`
			Task         string `json:"task"`
			CompleteWith string `json:"complete_with"`
			Workdir      string `json:"workdir"`
		}
		args := append([]string{"build", "next", ticketID}, lane...)
		w.Mach(f1With(holder, args...)...).OK().Into(&next)
		if next.Task == "" {
			if len(lane) > 0 && next.Status != "LANE_DONE" {
				w.t.Fatalf("lane %v ended with %q", lane, next.Status)
			}
			return
		}
		files, ok := w.files[next.Task]
		if !ok || next.Workdir == "" || next.CompleteWith == "" {
			w.t.Fatalf("build next named %+v, which the builder has no files for", next)
		}
		for name, text := range files {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(next.Workdir, name)), 0o755); err != nil {
				w.t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(next.Workdir, name), []byte(text), 0o644); err != nil {
				w.t.Fatal(err)
			}
		}
		w.ok(f1With(holder, "build", next.CompleteWith, ticketID, next.Task)...)
		w.built = append(w.built, next.Task+" "+next.CompleteWith)
	}
	w.t.Fatal("build next never ran out of tasks")
}

// builder builds the ticket test-first through the build station, as the builder agent does: start (a build already
// started answers already-started, and the builder carries on), each task next names, finish, every command with the
// holder its prompt gave.
func (w *f1Worker) builder(prompt string) {
	w.t.Helper()
	if !strings.HasPrefix(prompt, "Build MACH ticket "+ticketID+".") && !strings.HasPrefix(prompt, "Continue building MACH ticket "+ticketID+".") {
		w.t.Fatalf("not a build prompt:\n%s", prompt)
	}
	h := f1PromptHolder(w.t, prompt)
	if r := w.Mach(f1With(h, "build", "start", ticketID)...); r.Code != 0 {
		r.Refused("already-started")
	}
	w.tasksIn(h)
	w.ok(f1With(h, "build", "finish", ticketID)...)
}

var f1LaneRE = regexp.MustCompile(`^Build lane (L\d+) of MACH ticket (\S+)\. .*run \S+/\.factory/bin/mach build next (\S+) --lane (L\d+) --holder ([0-9a-f]{32}), .*work only in (\S+), and stop when it answers LANE_DONE\.$`)

// f1Lane is one lane lanes-start hands out.
type f1Lane struct {
	Lane      string   `json:"lane"`
	Tasks     []string `json:"tasks"`
	Workdir   string   `json:"workdir"`
	AgentType string   `json:"agent_type"`
	Model     string   `json:"model"`
	Prompt    string   `json:"prompt"`
	Done      int      `json:"done"`
}

// laneBuilder builds one lane as its prompt says (the build skill's "Building one lane"): next in the lane with the
// holder the prompt names, each task in the lane's own working copy, until LANE_DONE.
func (w *f1Worker) laneBuilder(l f1Lane) {
	w.t.Helper()
	m := f1LaneRE.FindStringSubmatch(l.Prompt)
	if m == nil || m[1] != l.Lane || m[2] != ticketID || m[3] != ticketID || m[4] != l.Lane || m[6] != l.Workdir || l.AgentType != "mach-builder" {
		w.t.Fatalf("lane %s: %+v", l.Lane, l)
	}
	w.tasksIn(m[5], "--lane", l.Lane)
}

// verifier proves every check, as the verifier agent does.
func (w *f1Worker) verifier(prompt string) {
	w.t.Helper()
	if !strings.HasPrefix(prompt, "Verify MACH ticket "+ticketID+".") {
		w.t.Fatalf("not a verify prompt:\n%s", prompt)
	}
	h := f1PromptHolder(w.t, prompt)
	w.ok(f1With(h, "verify", "start", ticketID)...)
	if err := os.WriteFile(filepath.Join(w.cell, "evidence", "consumer-run.log"), []byte("AC-01 ok\n"), 0o644); err != nil {
		w.t.Fatal(err)
	}
	for _, check := range checks {
		w.ok(f1With(h, "verify", "record", ticketID, check, "--result", "pass", "--evidence", "consumer-run.log", "--note", verifyNote)...)
	}
	if v := w.ok(f1With(h, "verify", "finish", ticketID)...); v["status"] != "PASS" {
		w.t.Fatalf("verify finish: %v", v)
	}
}

var f1SubmitRE = regexp.MustCompile(`(?m)^Submit with: (\S+) (review submit \S+ --reviewer \S+)$`)

// seat is one reviewer: it reads its packet and submits through the exact command its prompt names, with no finding.
func (w *f1Worker) seat(s f1Seat) {
	w.t.Helper()
	if s.AgentType != "mach-reviewer" || !strings.Contains(s.Prompt, "You are the "+s.Role+" reviewer for MACH ticket "+ticketID) {
		w.t.Fatalf("seat %+v", s)
	}
	m := f1SubmitRE.FindStringSubmatch(s.Prompt)
	if m == nil || m[1] != w.Path(".factory", "bin", "mach") {
		w.t.Fatalf("the seat's prompt names no submit command of this project's mach:\n%s", s.Prompt)
	}
	w.votes++
	path := filepath.Join(filepath.Dir(w.Dir), "f1-findings-"+s.Role+"-"+string(rune('0'+w.votes))+".json")
	data, _ := json.Marshal(map[string]any{"summary": reviewNote, "findings": []any{}})
	if err := os.WriteFile(path, data, 0o644); err != nil {
		w.t.Fatal(err)
	}
	w.ok(append(strings.Fields(m[2]), "--findings", path)...)
}

// panel seats every reviewer of a started round, then the chair tallies (review-tally): the review step.
func (w *f1Worker) panel(seats []f1Seat) {
	w.t.Helper()
	if len(seats) != 3 {
		w.t.Fatalf("seats: %+v", seats)
	}
	for _, s := range seats {
		w.seat(s)
	}
	if tally := w.ok("review-tally", ticketID); tally["outcome"] != "APPROVED" {
		w.t.Fatalf("review-tally: %v", tally)
	}
}

// skill runs the merge or the cleanup skill as the prompt asks (`Use the MACH merge skill: /mach-merge <ticket>`): the
// station's plan, then its run, with the holder.
func (w *f1Worker) skill(station, prompt string) {
	w.t.Helper()
	if !strings.HasPrefix(prompt, "Use the MACH "+station+" skill: /mach-"+station+" "+ticketID) {
		w.t.Fatalf("not a %s prompt:\n%s", station, prompt)
	}
	h := f1PromptHolder(w.t, prompt)
	if plan := w.ok(f1With(h, station, "plan", ticketID)...); plan["allowed"] != true {
		w.t.Fatalf("%s plan: %v", station, plan)
	}
	if station == "cleanup" {
		w.beforeCleanup = w.events()
	}
	w.ok(f1With(h, station, "run", ticketID)...)
}

// f1Files is every file under dir and its digest, leaving out Git's own folders (Git refreshes its index on a read).
func f1Files(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		rel, _ := filepath.Rel(dir, path)
		out[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// f1Changed is every file added, changed or removed between two f1Files.
func f1Changed(before, after map[string]string) []string {
	var out []string
	for name, sum := range after {
		if before[name] != sum {
			out = append(out, name)
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			out = append(out, name+" (removed)")
		}
	}
	slices.Sort(out)
	return out
}
