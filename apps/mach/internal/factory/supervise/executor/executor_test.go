package executor

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/store"
	"mach/internal/testkit"
)

func boundary(t *testing.T) Boundary {
	return Boundary{Kind: "project", PluginDir: "/p/.factory/local/claude-plugin", Workflow: Workflow, AddDirs: []string{}, Denied: Protected("/p", "/p/.factory/local/claude-plugin")}
}

// place is where the belt of an execution in /p starts.
var place = PlaceFor("/p", "x0123456789ab")

func TestTheCommandIsRestrictedAndTheConsentedListComesLast(t *testing.T) {
	tools := []string{"Read", "Bash(git log *)", "Bash(/p/.factory/bin/mach *)"}
	argv, err := Command("claude", Workflow, []string{"LOCAL-001"}, "merge", place, tools, nil, "s-1", boundary(t))
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Join(argv, " ")
	for _, want := range []string{"-p", "--restricted", "--strict-mcp-config", "--plugin-dir /p/.factory/local/claude-plugin", "--permission-mode default",
		"--permission-prompts none", "--tools Read,Bash", "--session-id s-1", "--disallowedTools Edit(//p/.factory/local/claude-plugin/**)"} {
		if !strings.Contains(line, want) {
			t.Errorf("%q is in the command: %s", want, line)
		}
	}
	if !slices.Equal(AllowedToolsOf(argv), tools) {
		t.Errorf("exactly the consented list, last: %v", AllowedToolsOf(argv))
	}
	if strings.Contains(line, "--max-budget-usd") || strings.Contains(line, "dangerously") || strings.Contains(line, "bypassPermissions") {
		t.Error("no budget asked, none passed; nothing skips the permission checks")
	}
	limit := 2.5
	argv, _ = Command("claude", Workflow, []string{"LOCAL-001"}, "", place, tools, &limit, "s-1", boundary(t))
	if !strings.Contains(strings.Join(argv, " "), "--max-budget-usd 2.5") {
		t.Error("a budget is passed when set")
	}
	for _, every := range []string{"Bash", "Bash(*)", "*", "Bash(--dangerously-skip-permissions)"} {
		if _, err := Command("claude", Workflow, []string{"1"}, "", place, []string{every}, nil, "s", boundary(t)); err == nil {
			t.Errorf("%s allows every shell command and is refused", every)
		}
	}
}

func TestThePromptCarriesTicketIDsOnly(t *testing.T) {
	p, err := Prompt(Workflow, []string{"14", "LOCAL-002"}, "review", place)
	if err != nil || !strings.Contains(p, `{"tickets":["14","LOCAL-002"],"until":"review",`) {
		t.Fatalf("%v %s", err, p)
	}
	if _, err := Prompt(Workflow, []string{"14; rm -rf /"}, "", place); err == nil {
		t.Error("anything that is not a ticket ID is refused")
	}
}

func TestNoKeyTokenOrSecretReachesTheRun(t *testing.T) {
	env := Environment([]string{"HOME=/h", "PATH=/bin", "ANTHROPIC_API_KEY=sk", "GITHUB_TOKEN=t", "AWS_SECRET_ACCESS_KEY=x", "HTTPS_PROXY=http://user:pw@proxy",
		"HTTP_PROXY=http://proxy", "CLAUDE_CONFIG_DIR=/c", "SOMETHING_ELSE=1"})
	joined := strings.Join(env, "\n")
	for _, gone := range []string{"ANTHROPIC_API_KEY", "GITHUB_TOKEN", "AWS_SECRET", "user:pw", "SOMETHING_ELSE"} {
		if strings.Contains(joined, gone) {
			t.Errorf("%s reached the run", gone)
		}
	}
	for _, kept := range []string{"HOME=/h", "PATH=/bin", "HTTP_PROXY=http://proxy", "CLAUDE_CONFIG_DIR=/c", "GIT_TERMINAL_PROMPT=0"} {
		if !strings.Contains(joined, kept) {
			t.Errorf("%s is kept", kept)
		}
	}
}

func TestARunTrustsWhatThePersonsShellTrustsAndWhatIsLeftOutIsNamed(t *testing.T) {
	environ := []string{"HOME=/h", "NODE_EXTRA_CA_CERTS=/etc/company.pem", "SSL_CERT_FILE=/etc/ca.pem", "ALL_PROXY=socks5h://localhost:1080",
		"ANTHROPIC_BASE_URL=https://gateway.example", "ANTHROPIC_API_KEY=sk", "CLAUDE_CODE_USE_BEDROCK=1", "AWS_REGION=us-east-1", "EDITOR=vi",
		"CLAUDE_CODE_SESSION_ID=abc", "HTTPS_PROXY=http://proxy"}
	joined := strings.Join(Environment(environ), "\n")
	for _, kept := range []string{"NODE_EXTRA_CA_CERTS=/etc/company.pem", "SSL_CERT_FILE=/etc/ca.pem", "ALL_PROXY=socks5h://localhost:1080"} {
		if !strings.Contains(joined, kept) {
			t.Errorf("%s is kept", kept)
		}
	}
	want := []string{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "AWS_REGION", "CLAUDE_CODE_USE_BEDROCK"}
	if got := LeftOut(environ); !slices.Equal(got, want) {
		t.Errorf("left out: %v, want %v", got, want)
	}
}

func TestMachineLocalStateAndMACHAreDeniedToTheFileTools(t *testing.T) {
	denied := Protected("/p", "/p/.factory/local/claude-plugin")
	for _, want := range []string{"Edit(//p/.factory/local/**)", "Edit(//p/.claude/**)", "Edit(//p/.factory/local/claude-plugin/**)"} {
		if !slices.Contains(denied, want) {
			t.Errorf("%s is denied: %v", want, denied)
		}
	}
}

func TestTheMachRuleIsTheCommandAsAShellIsGivenIt(t *testing.T) {
	if got := MachRule("/a/b"); got != "Bash(/a/b/.factory/bin/mach *)" {
		t.Fatal(got)
	}
	spaced := MachRule("/a/My Project")
	if spaced != "Bash('/a/My Project/.factory/bin/mach' *)" || !RuleAllows(spaced, "'/a/My Project/.factory/bin/mach' pull") {
		t.Errorf("a spaced folder is quoted: %s", spaced)
	}
	if !AllowsMach("/a/b", []string{"Read", "Bash(/a/b/.factory/bin/mach *)"}) || AllowsMach("/a/b", []string{"Bash(/a/b/.factory/bin/mach build *)"}) {
		t.Error("only the rule for the whole program allows MACH")
	}
}

func install(p *testkit.Project) {
	p.Write(".claude/skills/mach/SKILL.md", "---\nname: mach\n---\nRun /mach pull, then /mach-build. Path .claude/skills/mach-build/ stays.\n")
	p.Write(".claude/skills/mach-build/SKILL.md", "---\nname: mach-build\n---\n${CLAUDE_SKILL_DIR}/../mach-verify/x and ${CLAUDE_SKILL_DIR}/../mach/y\n")
	p.Write(".claude/skills/mach-idea/SKILL.md", "---\nname: mach-idea\n---\nidea\n")
	p.Write(".claude/agents/mach-builder.md", "---\nname: mach-builder\n---\nbuilder\n")
	p.Write(".claude/workflows/mach-belt.js", "export const meta = {\n  name: 'mach-belt',\n};\n// /mach-build, then /mach; not .claude/skills/mach-build/\n")
}

func TestAProjectInstallGetsAStableGeneratedPluginInIgnoredLocalState(t *testing.T) {
	p := testkit.New(t)
	install(p)
	files, err := ProjectFiles(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(files["skills/run/SKILL.md"]); !strings.HasPrefix(got, "---\nname: run\n") {
		t.Errorf("the run skill is named run: %q", got)
	}
	if got := string(files["skills/build/SKILL.md"]); !strings.Contains(got, "${CLAUDE_SKILL_DIR}/../verify/x") || !strings.Contains(got, "${CLAUDE_SKILL_DIR}/../run/y") {
		t.Errorf("a skill names its siblings by the plugin's folders: %q", got)
	}
	if _, ok := files["skills/idea/SKILL.md"]; ok {
		t.Error("a person's skill is not for the Factory")
	}
	belt := string(files["workflows/belt.js"])
	if !strings.Contains(belt, "name: 'belt'") || !strings.Contains(belt, "/mach:build, then /mach:run") || !strings.Contains(belt, ".claude/skills/mach-build/") {
		t.Errorf("the workflow uses the plugin's names, never in a path: %q", belt)
	}
	b, err := Plugin(p.Dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if b.PluginDir != store.In(p.Dir).Local(PluginFolder) || b.Workflow != "mach:belt" {
		t.Fatalf("a stable path: %+v", b)
	}
	stamp, _ := os.Stat(filepath.Join(b.PluginDir, pluginStamp))
	again, _ := Plugin(p.Dir, time.Now())
	if again.PluginDir != b.PluginDir {
		t.Error("the same folder")
	}
	if now, _ := os.Stat(filepath.Join(b.PluginDir, pluginStamp)); !now.ModTime().Equal(stamp.ModTime()) {
		t.Error("left alone when nothing changed")
	}
	os.Remove(p.Path(".claude/workflows/mach-belt.js"))
	if _, err := Plugin(p.Dir, time.Now()); err == nil {
		t.Error("no belt, no plugin")
	}
}

func TestTheWrapperRecordsItsStartAndEndAndNeverRunsTwice(t *testing.T) {
	p := testkit.New(t)
	p.Program("claude", `echo "$MACH_EXECUTION_ID" > "$PWD/seen-id"
echo '{"type":"system","subtype":"init","session_id":"s-9"}'
echo '{"type":"system","subtype":"permission_denied","tool_name":"Bash","tool_input":{"command":"TOKEN=x curl https://example.test/secret"}}'
echo '{"type":"result","subtype":"success","is_error":false,"total_cost_usd":0.42,"result":"done {\"tickets\":[{\"ticket\":\"14\",\"outcome\":\"stopped\",\"stage\":\"verified\"}]}","permission_denials":[{"tool_name":"Bash","tool_input":{"command":"git push origin main"}}]}'`)
	argv := []string{"claude", "-p", "x"}
	id := "x0123456789ab"
	if _, err := Prepare(p.Dir, id, argv, 5, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	ran, err := Wrap(context.Background(), System(), p.Dir, id, os.Environ())
	if err != nil || !ran {
		t.Fatalf("%v %v", ran, err)
	}
	if strings.TrimSpace(p.Read("seen-id")) != id {
		t.Error("the run knows its execution")
	}
	o := ReadOutcome(p.Dir, id, nil)
	if !o.Started || !o.Ended || o.How != Exited || *o.ExitCode != 0 || o.SessionID != "s-9" || *o.CostUSD != 0.42 || !o.Initialized {
		t.Fatalf("the outcome: %+v", o)
	}
	if !slices.Equal(o.RefusedTools, []string{"Bash: curl", "Bash: git push"}) {
		t.Errorf("refused tools, as a person recognises them and no more: %v", o.RefusedTools)
	}
	if o.Workflow == nil || o.Workflow.Tickets[0].Outcome != "stopped" {
		t.Errorf("the workflow's own summary: %+v", o.Workflow)
	}
	if again, _ := Wrap(context.Background(), System(), p.Dir, id, os.Environ()); again {
		t.Error("an execution never runs twice")
	}
}

func TestAMarkedStopIsRecordedAsWhyItEnded(t *testing.T) {
	p := testkit.New(t)
	p.Program("claude", "sleep 30")
	id := "xabcdefabcdef"
	if _, err := Prepare(p.Dir, id, []string{"claude"}, 5, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	home, _ := Folder(p.Dir, id)
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = os.WriteFile(filepath.Join(home, StopMark), []byte("now\n"), 0o600)
	}()
	if _, err := Wrap(context.Background(), System(), p.Dir, id, os.Environ()); err != nil {
		t.Fatal(err)
	}
	if o := ReadOutcome(p.Dir, id, nil); o.How != StoppedByPerson || PausedHow(p.Dir, id) != StoppedByPerson {
		t.Fatalf("stopped by a person: %+v", o)
	}
}

func TestClaudeThatCannotBeStartedIsSaid(t *testing.T) {
	p := testkit.New(t)
	id := "xfedcbafedcba"
	if _, err := Prepare(p.Dir, id, []string{filepath.Join(p.Dir, "no-such-claude")}, 5, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := Wrap(context.Background(), System(), p.Dir, id, os.Environ()); err != nil {
		t.Fatal(err)
	}
	o := ReadOutcome(p.Dir, id, nil)
	if o.Started || o.How != CouldNotStart || o.CannotStart == nil || o.CannotStart.Code != "claude-not-started" {
		t.Fatalf("%+v", o)
	}
}

func TestEndingsThatAreNotAboutTheWorkOrAModel(t *testing.T) {
	p := testkit.New(t)
	write := func(id, stream, stderr string, code int) {
		home, _ := Folder(p.Dir, id)
		_ = store.Write(filepath.Join(home, "result.json"), Result{ExecutionID: id, Ended: Exited, ExitCode: &code, EndedAt: "2026-12-04T09:00:00Z"})
		_ = os.WriteFile(filepath.Join(home, "stream.jsonl"), []byte(stream), 0o600)
		_ = os.WriteFile(filepath.Join(home, "stderr.log"), []byte(stderr), 0o600)
	}
	write("x000000000001", `{"type":"assistant","message":{"content":[{"type":"text","text":"API Error: 429 rate_limit_error for claude-fable-5"}]}}`+"\n", "", 1)
	o := ReadOutcome(p.Dir, "x000000000001", nil)
	if o.ModelRefused == nil || o.ModelRefused.Code != "limit" || o.ModelRefused.Model != "fable" {
		t.Errorf("a run that died on a 429 says so, and the model named: %+v", o.ModelRefused)
	}
	write("x000000000002", `{"type":"user","message":{"content":[{"type":"tool_result","content":"rate_limit_error in the tests"}]}}`+"\n", "", 1)
	if o := ReadOutcome(p.Dir, "x000000000002", nil); o.ModelRefused != nil {
		t.Error("tool output is not read for it")
	}
	write("x000000000003", "", "Error: getaddrinfo ECONNRESET", 1)
	if o := ReadOutcome(p.Dir, "x000000000003", func(s string) string {
		if strings.Contains(s, "ECONNRESET") {
			return "network"
		}
		return ""
	}); o.NotTheWork != "network" {
		t.Errorf("not about the work: %+v", o)
	}
	write("x000000000004", "", "error: --plugin-dir is disabled by your organization (disableSideloadFlags)", 1)
	if o := ReadOutcome(p.Dir, "x000000000004", nil); o.CannotStart == nil || o.CannotStart.Code != "plugin-dir-refused" {
		t.Errorf("an organization's setting stops every execution: %+v", o.CannotStart)
	}
	write("x000000000005", "", "error: unknown option '--permission-prompts'", 1)
	if o := ReadOutcome(p.Dir, "x000000000005", nil); o.CannotStart == nil || o.CannotStart.Code != "flag-missing" {
		t.Errorf("a missing flag stops every execution: %+v", o.CannotStart)
	}
}

func TestTheCannotStartRecordFollowsTheManagedSettings(t *testing.T) {
	p := testkit.New(t)
	said := ManagedRefusal("/Library/managed-settings.json", "disableSideloadFlags")
	if found := CannotStartHere(p.Dir, said, time.Now()); found == nil || found.SeenIn != "managed-settings" {
		t.Fatalf("recorded: %+v", found)
	}
	if found := CannotStartHere(p.Dir, "", time.Now()); found != nil || ReadCannotStart(p.Dir) != nil {
		t.Error("a record only the settings made goes once they no longer say so")
	}
	RecordCannotStart(p.Dir, "flag-missing", "no flag", "execution", time.Now(), nil)
	if found := CannotStartHere(p.Dir, "", time.Now()); found == nil || found.Code != "flag-missing" {
		t.Error("what an execution recorded stays")
	}
	if !ClearCannotStart(p.Dir) || ReadCannotStart(p.Dir) != nil {
		t.Error("cleared when an execution starts for real")
	}
}
