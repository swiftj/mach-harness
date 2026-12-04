package joined

import (
	"context"
	"strings"

	"mach/internal/station/audit"
	"mach/internal/station/build/core"
	"mach/internal/station/build/suite"
	"mach/internal/work"
)

// PlanTests is what the plan brief says of a project's tests (work.Needs.Tests): the test command the build station
// would run, found where its start looks for it (build.commands, audit.commands, the readiness audit's report), else
// the one the audit detects in the project; and which files the build station's suite recognises as tests.
func PlanTests(ctx context.Context, t *work.Ticket, cell *work.Cell, files []string) work.TestFacts {
	cfg, err := settings(t.Project)
	if err != nil {
		return work.TestFacts{}
	}
	var facts work.TestFacts
	switch found := core.ReadAuditReport(t.Project).Commands["test"].Command; {
	case core.BuildCommand(cfg, "test") != "":
		facts.Command, facts.Source = core.BuildCommand(cfg, "test"), "build.commands.test in .factory/config.json"
	case strings.TrimSpace(core.AuditCommand(cfg, "test")) != "":
		facts.Command, facts.Source = core.AuditCommand(cfg, "test"), "audit.commands.test in .factory/config.json"
	case found != "" && !strings.HasPrefix(found, "builtin:"):
		facts.Command, facts.Source = found, "the readiness audit (.factory/audit-report.json)"
	default:
		if command, source := audit.DetectCommand(ctx, t.Work(cell), cfg, "test"); command != "" && !strings.HasPrefix(command, "builtin:") {
			facts.Command, facts.Source = command, "what the readiness audit detects in the project ("+source+")"
		}
	}
	s := suite.New(&core.Build{Ctx: ctx, Project: t.Project, ID: t.ID, Ticket: t, Info: cell, Config: cfg}, suite.Hooks{})
	facts.Files = map[string]string{}
	for _, f := range files {
		if kind := s.TestKind(f, false); kind != "" {
			facts.Files[f] = kind
		}
	}
	return facts
}
