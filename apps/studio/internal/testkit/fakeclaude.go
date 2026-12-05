package testkit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"
)

// Turn is one scripted turn for the stand-in.
type Turn struct {
	Kind        string     `json:"kind,omitempty"` // question (default), slow, crash, budget
	Text        string     `json:"text,omitempty"`
	Tools       []FakeTool `json:"tools,omitempty"`
	Sleep       float64    `json:"sleep,omitempty"`
	Cost        float64    `json:"cost,omitempty"`
	SessionCost float64    `json:"session_cost,omitempty"`
}

// FakeTool is one tool call in a scripted turn.
type FakeTool struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Input  map[string]any `json:"input"`
	Denied bool           `json:"denied,omitempty"`
	Write  string         `json:"write,omitempty"` // a file the stand-in writes, relative to its working folder
	Error  string         `json:"error,omitempty"` // the tool fails with this text (is_error)
}

// FakeClaude puts the stand-in for claude (the program in ./fakeclaude) in a fresh folder and
// returns its path. It answers --version, --help and auth status, and for a turn it plays the next
// scripted turn as recorded stream-json, recording its arguments, environment and working folder in
// calls/<n>.json.
func FakeClaude(t testing.TB, turns ...Turn) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "claude")
	// A copy of its own in this folder: the stand-in keeps its scenario and calls beside itself.
	program, err := os.ReadFile(build(t, "fakeclaude", HostRoot(t), "./internal/testkit/fakeclaude"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, program, 0o755); err != nil {
		t.Fatal(err)
	}
	SetScenario(t, path, turns...)
	return path
}

// SetScenario replaces the stand-in's scripted turns (counted from its first recorded call).
func SetScenario(t testing.TB, claude string, turns ...Turn) {
	t.Helper()
	data, _ := json.Marshal(turns)
	if err := os.WriteFile(filepath.Join(filepath.Dir(claude), "scenario.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// SetFakeFile overrides version.txt, help.txt or auth.json for the stand-in.
func SetFakeFile(t testing.TB, claude, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(filepath.Dir(claude), name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Call is one recorded turn process.
type Call struct {
	Argv []string          `json:"argv"`
	Env  map[string]string `json:"env"`
	Cwd  string            `json:"cwd"`
}

// Calls returns the stand-in's recorded turn processes, in order.
func Calls(t testing.TB, claude string) []Call {
	t.Helper()
	dir := filepath.Join(filepath.Dir(claude), "calls")
	entries, _ := os.ReadDir(dir)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	var calls []Call
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		var c Call
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatalf("call %s: %v", name, err)
		}
		calls = append(calls, c)
	}
	return calls
}

// QuestionText is a well-formed interview question with a preface.
func QuestionText(n int, title string) string {
	return "Facts from your notes: seats are limited by plan.\n\n❓ **Q" + strconv.Itoa(n) + "** - **" + title +
		"**: Is this slice for a workspace admin who invites one teammate by email?\n\n➡️ Yes. The slice is done when the invitation is sent."
}
