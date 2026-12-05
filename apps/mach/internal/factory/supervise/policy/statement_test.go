package policy

import (
	"strings"
	"testing"
)

// The statement a person reads when the Factory starts says what the tool list alone does not: through MACH's program
// an execution runs the project's own test, build and app-start commands, on code it wrote, as this user.
func TestTheStatementSaysAnExecutionRunsTheProjectsOwnCommands(t *testing.T) {
	t.Parallel()
	const said = "Through MACH's program it also runs this project's own test, build and app-start commands, from .factory/config.json, on code it has written, as this user."
	for _, project := range []string{"/p", "/work/my shop"} {
		if lines := ExecutionRisk(DefaultTools(project)).Statement; len(lines) < 2 || lines[1] != said {
			t.Errorf("%s: %q", project, lines)
		}
	}
	if lines := ExecutionRisk(DefaultTools("")).Statement; strings.Contains(strings.Join(lines, " "), "Through MACH's program") {
		t.Errorf("without MACH's program the list runs no project command: %q", lines)
	}
	for _, line := range ExecutionRisk(DefaultTools("/p")).Statement {
		if strings.Contains(line, "—") {
			t.Errorf("no em dashes: %s", line)
		}
	}
}
