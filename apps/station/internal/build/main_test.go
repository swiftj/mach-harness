package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

func TestMainRecordsRefusals(t *testing.T) {
	project := cellFixture(t, 0)
	var code int
	stdout, stderr := capture(func() { code = Main([]string{"--project", project, "start", "T-1"}) })
	// start is ported (PART B): the fixture's cell has no stage, so it is refused with wrong-stage, printed and recorded the same way.
	if code != 1 || stdout != "" || stderr != "refused: The ticket's stage is 'None', not 'planned'. The intent skill must finish the spec, contracts and plan first.\n" {
		t.Fatalf("%d %q %q", code, stdout, stderr)
	}
	log, err := os.ReadFile(filepath.Join(project, ".factory", "worktrees", "T-1", "lifecycle.jsonl"))
	if err != nil || !strings.Contains(string(log), `"reason_code":"wrong-stage"`) || !strings.Contains(string(log), `"gate":"build.start"`) {
		t.Fatalf("telemetry: %v %s", err, log)
	}
	// next, status and lanes record no refusal
	before := string(log)
	out, _ := capture(func() { code = Main([]string{"--project", project, "next", "T-1"}) })
	after, _ := os.ReadFile(filepath.Join(project, ".factory", "worktrees", "T-1", "lifecycle.jsonl"))
	if code != 0 || out != "{\n  \"status\": \"ALL_TASKS_DONE\",\n  \"next\": \"build.py finish T-1\"\n}\n" || string(after) != before {
		t.Fatalf("next: %d\n%s", code, after)
	}
	// no cell: the refusal comes from Cell()
	_, stderr = capture(func() { code = Main([]string{"--project", project, "status", "T-2"}) })
	if code != 1 || !strings.Contains(stderr, "MACH has no work on this machine for T-2.") {
		t.Fatalf("%d %q", code, stderr)
	}
	// a folder that does not exist: exit 2
	_, stderr = capture(func() { code = Main([]string{"--project", filepath.Join(project, "gone"), "start", "5"}) })
	if code != 2 || !strings.Contains(stderr, "is not a folder that exists") {
		t.Fatalf("%d %q", code, stderr)
	}
	// argparse's own refusal
	_, stderr = capture(func() { code = Main([]string{"strat"}) })
	if code != 2 || !strings.Contains(stderr, "build.py: error: argument command: invalid choice: 'strat', maybe you meant 'start'?") {
		t.Fatalf("%d %q", code, stderr)
	}
}

func TestLib(t *testing.T) {
	project := cellFixture(t, 0)
	saved := Stdin
	defer func() { Stdin = saved }()
	call := func(input string, argv ...string) (int, string, string) {
		Stdin = strings.NewReader(input)
		var code int
		out, errs := capture(func() { code = Main(argv) })
		return code, out, errs
	}
	code, out, _ := call(`{"text": "## Tasks\n- [ ] T01 [impl] a — `+"`a.py`"+` (FR-01)\n"}`, "--project", project, "lib", "parse-plan")
	want, _ := ParsePlanAny("## Tasks\n- [ ] T01 [impl] a — `a.py` (FR-01)\n")
	if code != 0 || out != pyjson.Dumps(want)+"\n" {
		t.Fatalf("%d %q", code, out)
	}
	if code, _, errs := call(`{}`, "--project", project, "lib", "nothing"); code != 2 || errs == "" {
		t.Fatalf("unknown name: %d", code)
	}
	if code, _, errs := call(`[1]`, "lib", "parse-plan"); code != 2 || errs == "" {
		t.Fatalf("not an object: %d", code)
	}
	code, out, _ = call(`{"ticket": "nope", "when": "between tasks"}`, "--project", project, "lib", "freshest-main")
	if code != 1 || out != `{"refusal": {"code": "no-cell", "message": "MACH has no work on this machine for nope. Groom the ticket with the intent skill first."}}`+"\n" {
		t.Fatalf("%d %q", code, out)
	}
	code, out, _ = call(`{"argv": ["next", "T-1"]}`, "--project", project, "lib", "run")
	if code != 0 || out != `{"code": 0, "stdout": "{\n  \"status\": \"ALL_TASKS_DONE\",\n  \"next\": \"build.py finish T-1\"\n}\n", "stderr": "", "refusal": null}`+"\n" {
		t.Fatalf("%d %q", code, out)
	}
}
