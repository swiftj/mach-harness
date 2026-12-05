package executor

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"mach/internal/work"
)

// argsOf is the workflow arguments an execution's prompt carries, as the Workflow tool is given them.
func argsOf(t *testing.T, prompt string) map[string]any {
	t.Helper()
	_, rest, ok := strings.Cut(prompt, " with args ")
	text, _, ok2 := strings.Cut(rest, ". Use the Workflow tool.")
	if !ok || !ok2 {
		t.Fatalf("no workflow arguments in %q", prompt)
	}
	args := map[string]any{}
	if err := json.Unmarshal([]byte(text), &args); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	return args
}

// An execution's belt is told where MACH is, in the shape pull gives a belt run (work.Place): the project, the program
// by the absolute path its tool rule allows, and the execution's own holder. Without it the belt would look for the
// program with a relative command no rule of an execution allows.
func TestAnExecutionsBeltIsGivenWhereMACHIs(t *testing.T) {
	id := "x0123456789ab"
	argv, err := Command("claude", Workflow, []string{"LOCAL-001"}, "merge", PlaceFor("/work/shop", id), []string{"Read", MachRule("/work/shop")}, nil, "s", boundary(t))
	if err != nil {
		t.Fatal(err)
	}
	args := argsOf(t, argv[2])
	want := work.Place{Project: "/work/shop", Mach: "/work/shop/.factory/bin/mach", Holder: work.ExecutionHolder(id)}.Args()
	for k, v := range want {
		if args[k] != v {
			t.Errorf("%s: %v, want %v", k, args[k], v)
		}
	}
	if args["until"] != "merge" || len(args["tickets"].([]any)) != 1 {
		t.Errorf("tickets and until: %v", args)
	}
	if !RuleAllows(MachRule("/work/shop"), work.MachCommand("/work/shop")+" where") {
		t.Error("the program the belt is given is the one its rule allows")
	}
	spaced, err := Prompt(Workflow, []string{"1"}, "", PlaceFor("/work/my shop", id))
	if err != nil || argsOf(t, spaced)["mach"] != "/work/my shop/.factory/bin/mach" {
		t.Errorf("a folder with a space is passed as it is; the belt quotes it: %v", err)
	}
}

// A folder the belt would not put on a command line is refused before anything starts, saying what to do.
func TestAProjectFolderTheBeltCannotUseIsRefusedBeforeAnythingStarts(t *testing.T) {
	for _, project := range []string{"/work/shop$(x)", "/work/sh\"op", "relative/shop", "/work/../shop", "/work/ünï"} {
		if _, err := Prompt(Workflow, []string{"1"}, "", PlaceFor(project, "x0123456789ab")); err == nil || !strings.Contains(err.Error(), "Move the project") {
			t.Errorf("%s: %v", project, err)
		}
	}
	if _, err := Prompt(Workflow, []string{"1"}, "", work.Place{Project: "/p", Mach: "/p/.factory/bin/mach"}); err == nil {
		t.Error("no holder, no execution")
	}
}
