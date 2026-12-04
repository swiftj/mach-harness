// fakeclaude is a stand-in for the claude command, for the host's tests (testkit.FakeClaude builds
// it and puts a copy in each test's own folder). It answers --version, --help and auth status, and
// for a turn it plays the next scripted turn from scenario.json beside it as recorded stream-json,
// recording its arguments, environment and working folder in calls/<n>.json.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type tool struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Input  map[string]any `json:"input"`
	Denied bool           `json:"denied"`
	Write  string         `json:"write"`
	Error  string         `json:"error"`
}

type turn struct {
	Kind        string   `json:"kind"`
	Text        *string  `json:"text"`
	Tools       []tool   `json:"tools"`
	Sleep       *float64 `json:"sleep"`
	Cost        *float64 `json:"cost"`
	SessionCost *float64 `json:"session_cost"`
}

var here string

func read(name, fallback string) string {
	data, err := os.ReadFile(filepath.Join(here, name))
	if err != nil {
		return fallback
	}
	return string(data)
}

func out(v any) {
	data, _ := json.Marshal(v)
	os.Stdout.Write(append(data, '\n'))
}

// say streams a message in two halves, split by characters.
func say(id, text string) {
	out(map[string]any{"type": "stream_event", "event": map[string]any{"type": "message_start", "message": map[string]any{"id": id, "role": "assistant"}}, "parent_tool_use_id": nil})
	half := utf8.RuneCountInString(text) / 2
	runes := []rune(text)
	for _, part := range []string{string(runes[:half]), string(runes[half:])} {
		out(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_delta", "index": 0,
			"delta": map[string]any{"type": "text_delta", "text": part}}, "parent_tool_use_id": nil, "api_message_id": id})
	}
}

func use(t tool) {
	out(map[string]any{"type": "assistant", "message": map[string]any{"id": "msg_t" + t.ID,
		"content": []any{map[string]any{"type": "tool_use", "id": t.ID, "name": t.Name, "input": t.Input}}}, "parent_tool_use_id": nil})
	if t.Denied {
		out(map[string]any{"type": "system", "subtype": "permission_denied", "tool_name": t.Name, "tool_use_id": t.ID, "decision_reason": "denied"})
	}
	if t.Write != "" {
		cwd, _ := os.Getwd()
		// Written outside the draft and moved into place, so a reader never finds the file empty and
		// reports one change as two.
		writing := filepath.Join(cwd, ".fake-claude-writing")
		os.WriteFile(writing, fmt.Appendf(nil, "# changed at %f\n", float64(time.Now().UnixNano())/1e9), 0o644)
		os.Rename(writing, filepath.Join(cwd, t.Write))
	}
	content := "SECRET FILE CONTENT"
	if t.Error != "" {
		content = t.Error
	}
	result := map[string]any{"type": "tool_result", "tool_use_id": t.ID, "content": content}
	if t.Error != "" {
		result["is_error"] = true
	}
	out(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{result}},
		"tool_use_result": map[string]any{"originalFile": "SECRET FILE CONTENT"}, "parent_tool_use_id": nil})
}

func after(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func main() {
	self, err := os.Executable()
	if err != nil {
		os.Exit(70)
	}
	here = filepath.Dir(self)
	args := os.Args[1:]
	switch {
	case len(args) == 1 && args[0] == "--version":
		fmt.Println(strings.TrimSpace(read("version.txt", "2.1.322 (Claude Code)")))
		return
	case len(args) == 1 && args[0] == "--help":
		fmt.Println(read("help.txt", "Usage: claude [options]\n  --restricted  Restricted mode\n  --permission-prompts <target>  Who answers"))
		return
	case len(args) >= 2 && args[0] == "auth" && args[1] == "status":
		fmt.Println(read("auth.json", `{"loggedIn": true, "email": "someone@example.com"}`))
		return
	}

	calls := filepath.Join(here, "calls")
	os.MkdirAll(calls, 0o755)
	entries, _ := os.ReadDir(calls)
	n := len(entries)
	env := map[string]string{}
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		env[name] = value
	}
	cwd, _ := os.Getwd()
	record, _ := json.Marshal(map[string]any{"argv": args, "env": env, "cwd": cwd})
	os.WriteFile(filepath.Join(calls, fmt.Sprintf("%03d.json", n)), record, 0o644)

	var turns []turn
	json.Unmarshal([]byte(read("scenario.json", "[]")), &turns)
	t := turn{Kind: "question"}
	if n < len(turns) {
		t = turns[n]
	}
	if t.Kind == "" {
		t.Kind = "question"
	}
	session := after(args, "--session-id")
	if slices.Contains(args, "--resume") {
		session = after(args, "--resume")
	}

	out(map[string]any{"type": "system", "subtype": "init", "cwd": cwd, "apiKeySource": "none", "session_id": session})
	out(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_delta",
		"delta": map[string]any{"type": "text_delta", "text": "sub-agent text"}}, "parent_tool_use_id": "toolu_sub", "api_message_id": "msg_sub"})
	denials := []any{}
	for _, tl := range t.Tools {
		use(tl)
		if tl.Denied {
			denials = append(denials, map[string]any{"tool_name": tl.Name, "tool_input": tl.Input})
		}
	}
	switch t.Kind {
	case "slow":
		say("msg_slow", "Let me think about ")
		sleep := 60.0
		if t.Sleep != nil {
			sleep = *t.Sleep
		}
		time.Sleep(time.Duration(sleep * float64(time.Second)))
		return
	case "crash":
		say("msg_crash", "I was saying something")
		os.Exit(1)
	}
	say(fmt.Sprintf("msg_n%d", n), "Let me look first.")
	text := "Q?"
	if t.Text != nil {
		text = *t.Text
	}
	say(fmt.Sprintf("msg_f%d", n), text)
	sessionCost := 0.1 * float64(n+1)
	if t.SessionCost != nil {
		sessionCost = *t.SessionCost
	}
	cost := 0.01
	if t.Cost != nil {
		cost = *t.Cost
	}
	result := map[string]any{"type": "result", "subtype": "success", "is_error": false, "total_cost_usd": sessionCost,
		"model_usage_since_last_result": map[string]any{"claude-sonnet-5-5": map[string]any{"costUSD": cost}},
		"permission_denials":            denials, "session_id": session}
	if t.Kind == "budget" {
		result["subtype"], result["is_error"] = "error_max_budget_usd", true
	}
	out(result)
}
