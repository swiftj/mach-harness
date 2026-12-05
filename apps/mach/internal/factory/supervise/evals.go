package supervise

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/factory/supervise/provenance"
	"mach/internal/station/observe/evals"
	"mach/internal/store"
)

// What the evals station needs from the supervisor (evals.Needs): MACH's line as a configuration holds it, the default
// tools and what they let an execution do, the flags this Claude Code offers, and one supervised execution.

// EvalLine is the digest of MACH's own files as folder's .claude holds them: the plugin an execution would load there
// (executor.ProjectFiles), written aside and measured (provenance.LineOf).
func EvalLine(_ context.Context, folder string) (evals.Line, error) {
	files, err := executor.ProjectFiles(folder)
	if err != nil {
		return evals.Line{}, fmt.Errorf("MACH's files in .claude cannot be read as the run's plugin: %w", err)
	}
	plugin, err := os.MkdirTemp("", "mach-eval-plugin-")
	if err != nil {
		return evals.Line{}, err
	}
	defer os.RemoveAll(plugin)
	for name, data := range files {
		if err := store.WriteFile(filepath.Join(plugin, filepath.FromSlash(name)), data, 0o644); err != nil {
			return evals.Line{}, err
		}
	}
	line, err := provenance.LineOf(plugin)
	if err != nil {
		return evals.Line{}, fmt.Errorf("MACH's files could not be measured for the configuration's digest (%v)", err)
	}
	return evals.Line{Digest: line.Digest, Count: line.Count, Files: line.Files}, nil
}

// EvalDefaultTools is policy.DefaultTools without a project: the base list. EvalExecute adds the clone's own program.
func EvalDefaultTools() []string { return policy.DefaultTools("") }

// EvalExecutionRisk is what one execution with these tools can do on this machine, in words.
func EvalExecutionRisk(tools []string) []string { return policy.ExecutionRisk(tools).Statement }

// EvalMissingFlags is the flags the boundary needs that this Claude Code does not offer.
func EvalMissingFlags(ctx context.Context, claude, dir string) ([]string, string) {
	return policy.MissingFlags(ctx, claude, dir, os.Environ())
}

// EvalExecute is one supervised execution in a clone, through the executor: the belt stopped where asked, restricted,
// no MCP server, permission prompts refused, the given tools (and the clone's own program, through which every station
// runs) and spending limit, and the clone's own ledger naming this execution and its one ticket, so the stations scope
// the replay to it exactly as they scope a supervised execution. The wrapper runs in this process, to its end.
func EvalExecute(ctx context.Context, e evals.Execution) (evals.Executed, error) {
	now := time.Now()
	b, err := executor.Plugin(e.Clone, now)
	if err != nil {
		return evals.Executed{}, err
	}
	tools := append([]string{}, e.Tools...)
	if rule := executor.MachRule(e.Clone); !slices.Contains(tools, rule) {
		tools = append(tools, rule)
	}
	id, session := newExecutionID(), newSessionID()
	limit := e.LimitUSD
	argv, err := executor.Command(e.Claude, b.Workflow, []string{e.Ticket}, e.Until, executor.PlaceFor(e.Clone, id), tools, &limit, session, b)
	if err != nil {
		return evals.Executed{}, err
	}
	for _, part := range argv {
		if strings.Contains(part, "dangerously") || part == "bypassPermissions" || part == "acceptEdits" {
			return evals.Executed{}, fmt.Errorf("the command would skip permission checks; nothing was run")
		}
	}
	ledger := map[string]any{"schema_version": 2, "supervisor": map[string]any{"executions": map[string]any{id: map[string]any{
		"execution_id": id, "ticket_id": e.Ticket, "state": "started", "eval_case": e.CaseID, "budget_usd": limit}}}}
	if err := store.Write(filepath.Join(store.In(e.Clone).Factory(), "intake", "ledger.json"), ledger); err != nil {
		return evals.Executed{}, err
	}
	merge := false
	captured := provenance.Capture(ctx, e.Clone, b.PluginDir, b.Kind, provenance.PolicyIn{AllowMerge: &merge, AllowedTools: tools}, e.Ticket, provenance.SourceIn{})
	if _, err := executor.Prepare(e.Clone, id, argv, float64(e.Minutes), nil, now); err != nil {
		return evals.Executed{}, err
	}
	if _, err := executor.Wrap(ctx, executor.System(), e.Clone, id, os.Environ()); err != nil {
		return evals.Executed{}, err
	}
	facts := executor.ReadOutcome(e.Clone, id, nil)
	out := evals.Executed{ExecutionID: id, SessionID: session, CostUSD: facts.CostUSD, RefusedTools: facts.RefusedTools, Seconds: facts.Seconds}
	if facts.How != "" {
		out.How = &facts.How
	}
	if captured.Provenance != nil {
		out.Provenance, _ = json.Marshal(captured.Provenance)
	}
	return out, nil
}
