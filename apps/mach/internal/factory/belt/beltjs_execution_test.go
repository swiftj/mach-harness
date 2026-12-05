package belt_test

import (
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"

	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/work"
)

// executionArgs is the workflow arguments the executor puts in an execution's prompt, read back out of the prompt as
// the Workflow tool is given them.
func executionArgs(t *testing.T, project, id, until string) js {
	t.Helper()
	prompt, err := executor.Prompt(executor.Workflow, []string{ticketID}, until, executor.PlaceFor(project, id))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(prompt, " with args ")
	text, _, ok := strings.Cut(rest, ". Use the Workflow tool.")
	args := js{}
	if !ok || json.Unmarshal([]byte(text), &args) != nil {
		t.Fatalf("no workflow arguments in %q", prompt)
	}
	return args
}

// plainCommand is why Claude Code would not run this line as one plain command under a `Bash(<prefix> *)` rule, or "":
// nothing a shell reads outside quotes but words.
func plainCommand(line string) string {
	quote := rune(0)
	for _, c := range line {
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case c == '\'' && quote == 0, c == '"' && quote == 0:
			quote = c
		case c == '"' && quote == '"':
			quote = 0
		case c == '$' || c == '`' || c == '\n':
			return "a shell expansion or a second line"
		case quote == 0 && strings.ContainsRune(";&|<>()", c):
			return "more than one plain command"
		}
	}
	return ""
}

// The belt started exactly as an execution starts it, every relay held to the execution's own tool rules: it finds MACH
// from its arguments (no agent looks for it), every command it has a relay run is one the rules allow, and the ticket is
// worked on under the execution's own holder, by the builder as the execution's plugin names it. 0.50.0 gave an
// execution only its tickets: the belt then asked an agent to run `.factory/bin/mach where`, which no rule allows, and
// stopped before its first step; and it knew the workers only as a project install names them (mach-builder), so it
// started the default worker in the builder's place and could seat no reviewer.
func TestBeltJSInAnExecutionFindsMACHAndRunsOnlyWhatItsRulesAllow(t *testing.T) {
	needNode(t)
	p := fixture(t, "building")
	id := "x0123456789ab"
	p.Record(".factory/intake/ledger.json", map[string]any{
		"supervisor": map[string]any{"executions": map[string]any{id: map[string]any{"execution_id": id, "ticket_id": ticketID, "state": "started"}}}})
	p.Env["MACH_EXECUTION_ID"] = id
	rules := policy.DefaultTools(p.Dir)
	r := &realRun{t: t, p: p, program: executor.MachProgram(p.Dir)}
	r.refuse = func(line string) string {
		if why := plainCommand(line); why != "" {
			return why
		}
		for _, rule := range rules {
			if executor.RuleAllows(rule, line) {
				return ""
			}
		}
		return "no rule of the execution allows it"
	}
	builders := 0
	r.worker = func(q beltRequest) any {
		switch q.AgentType {
		case "mach:builder": // the builder as the execution's plugin names it
			builders++
		case "":
		default:
			t.Errorf("a worker of another name: %+v", q)
		}
		return "done"
	}
	r.run(executionArgs(t, p.Dir, id, "verify")) // a request to look for the program fails the run (realRun)
	if len(r.refused) > 0 {
		t.Fatalf("relays the execution's rules refuse: %v", r.refused)
	}
	if builders == 0 {
		t.Fatalf("the belt reached the ticket's builder: %v\nlogs %v\nrelays %v", r.result, r.logs, r.relays)
	}
	holder := work.ExecutionHolder(id)
	nexts := r.asked("next")
	if len(nexts) == 0 || !strings.Contains(nexts[0], "--holder "+holder) {
		t.Errorf("each step is claimed for the execution's own holder: %v", nexts)
	}
	if !slices.ContainsFunc(r.asked("schedule"), func(l string) bool { return strings.Contains(l, "--holder "+holder) }) {
		t.Errorf("the schedule is asked under the execution's holder: %v", r.asked("schedule"))
	}
	if e := str(r.result["error"]); e != "" {
		t.Errorf("the run ended on %s", e)
	}
}
