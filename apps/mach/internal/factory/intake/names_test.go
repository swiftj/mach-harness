package intake

import "testing"

// pull and schedule name the belt workflow and the run skill as whoever reads them can use them: the project install's
// in a person's conversation, the generated plugin's inside a supervised execution.
func TestTheWorkflowIsNamedByWhereThePullRuns(t *testing.T) {
	t.Parallel()
	n := &Needs{}
	person := func(string) string { return "" }
	execution := func(name string) string {
		if name == "MACH_EXECUTION_ID" {
			return "x0123456789ab"
		}
		return ""
	}
	if n.workflow(person) != "mach-belt" || n.runSkill(person) != "/mach" {
		t.Errorf("a person: %s %s", n.workflow(person), n.runSkill(person))
	}
	if n.workflow(execution) != "mach:belt" || n.runSkill(execution) != "/mach:run" {
		t.Errorf("an execution: %s %s", n.workflow(execution), n.runSkill(execution))
	}
}
