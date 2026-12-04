package evals

import (
	"context"
	"encoding/json/jsontext"

	"mach/internal/work"
)

// Needs is what the evals use from the Factory (the supervisor's executor, its policy and its provenance), which is
// written in another step: function values that internal/joined fills and a test stands in for. A need left nil
// refuses under not-joined.
type Needs struct {
	// Line is the digest of MACH's own files (skills, agents, workflow) as the configuration under test holds them in
	// folder's .claude: 0.38.1 executor.project_files(folder) then provenance.line over the plugin it makes.
	Line func(ctx context.Context, folder string) (Line, error)

	// DefaultTools is policy.default_tools(): the tools one execution may use, with no project's native rules.
	DefaultTools func() []string

	// ExecutionRisk is policy.execution_risk(tools)["statement"]: what one execution can do on this machine, in words.
	ExecutionRisk func(tools []string) []string

	// MissingFlags is policy.missing_flags: the flags the execution boundary needs that this Claude Code does not
	// offer, from its --help; a problem when it did not answer.
	MissingFlags func(ctx context.Context, claude, dir string) (missing []string, problem string)

	// Seed is evals.seed: in the clone, the case's ticket filed in the local queue (labelled eval-replay), its holdout
	// check copied to .factory/holdouts/<ticket>/escaped-defect.md, and the ticket opened headless and finalized with the
	// case's spec and intent through the intent station. problem says why it could not be made ready (a gate that
	// refuses the spec today is an outcome, not an error).
	Seed func(ctx context.Context, clone string, c *Case, caseDir string) (ticket, problem string)

	// Execute is one supervised execution in the clone, through the supervisor's executor (executor.plugin, command,
	// prepare, wrapper and outcome, with provenance.capture): the belt stopped before review, restricted, no MCP server,
	// permission prompts refused, the given tools and spending limit, and the clone's own ledger naming this execution
	// and its one ticket.
	Execute func(ctx context.Context, e Execution) (Executed, error)
}

// Execution is one replay's execution, as Execute is asked for it.
type Execution struct {
	Clone    string
	Ticket   string
	CaseID   string
	Claude   string // the program
	Tools    []string
	LimitUSD float64
	Minutes  int
	Until    string // the stage the belt stops before: "review"
}

// Executed is what an execution recorded. A value not recorded is nil, never zero.
type Executed struct {
	ExecutionID  string
	SessionID    string
	How          *string
	CostUSD      *float64
	RefusedTools []string
	Seconds      *int
	Provenance   jsontext.Value // provenance.capture's snapshot; nil when none
}

// Line is the digest of MACH's files: one per skill, agent and workflow, named by role ("skill:build"), and one over
// them all.
type Line struct {
	Digest string            `json:"digest"`
	Count  int               `json:"count"`
	Files  map[string]string `json:"files"`
}

func notJoined(what string) error { return work.NotJoinedIn(what) }
