package audit

import (
	"maps"
	"regexp"

	"mach/internal/commandenv"
	"mach/internal/config"
	"mach/internal/store"
)

// ContractRE is what makes a file a typed boundary contract: Protocol Buffers, OpenAPI or Swagger, JSON Schema,
// GraphQL, Avro, Thrift or TypeScript declarations (0.38.1 audit.py CONTRACT_RE). The issue tracker's scans and the
// audit's contracts check read it.
var ContractRE = regexp.MustCompile(`(?i)(\.proto$|(^|/)(openapi|swagger)[^/]*\.(ya?ml|json)$|\.schema\.json$|\.graphql$|\.avsc$|\.thrift$|\.d\.ts$)`)

// IsContract reports whether a path, relative to the repository's root, is a contract file.
func IsContract(path string) bool { return ContractRE.MatchString(path) }

// ReportFile is the audit report's place in the project: .factory/audit-report.json, read by the routing sheet and the
// build's start (work.Audit) and by the doctor.
func ReportFile(project string) string {
	return store.In(project).AuditReport()
}

// Report is .factory/audit-report.json. Its timestamp, head, readiness_tier and blockers are what work.AuditReport
// reads to judge whether building may start; keep the two in step.
type Report struct {
	Timestamp           string                `json:"timestamp"`
	Repository          string                `json:"repository"`
	Head                *string               `json:"head"`
	Stacks              []string              `json:"stacks"`
	ReadinessScore      int                   `json:"readiness_score"`
	ReadinessTier       string                `json:"readiness_tier"` // Gold, Silver or Bronze
	PipelineStatus      string                `json:"pipeline_status"`
	HumanReviewRequired bool                  `json:"human_review_required"`
	Blockers            []string              `json:"blockers"`
	Pillars             map[string]Pillar     `json:"pillars"`
	Checks              []Check               `json:"checks"`
	Commands            map[string]CommandRun `json:"commands"`
	Unverified          []string              `json:"unverified"`
	Recommendations     []string              `json:"recommendations"`
	Fixed               []string              `json:"fixed"`
	Notes               []string              `json:"notes"`
	// Present only when something was found, so a report without one reads as before.
	FixedPorts   []Port             `json:"fixed_ports,omitzero"`
	SlowCommands []SlowEntry        `json:"slow_commands,omitzero"`
	Caches       []commandenv.Moved `json:"caches,omitzero"`
	Rest         store.Rest         `json:"-"`
}

// Pillar is one of the five pillars' score.
type Pillar struct {
	Score  int        `json:"score"`
	Max    int        `json:"max"`
	Status string     `json:"status"` // pass, warning or fail
	Note   string     `json:"note,omitzero"`
	Rest   store.Rest `json:"-"`
}

// Check is one check of the scorecard.
type Check struct {
	Pillar string     `json:"pillar"`
	Check  string     `json:"check"`
	Score  int        `json:"score"`
	Max    int        `json:"max"`
	Status string     `json:"status"` // pass, warning, fail or unknown (could not be verified here)
	Note   string     `json:"note"`
	Fix    string     `json:"fix"`
	Rest   store.Rest `json:"-"`
}

// CommandRun is how one of the project's commands was found and how it ran.
type CommandRun struct {
	Command    *string  `json:"command"`
	Source     *string  `json:"source"` // argument, config, Makefile, or the stack it came from
	Status     string   `json:"status"` // pass, fail, missing, skipped, unavailable, timeout
	ExitCode   *int     `json:"exit_code"`
	Seconds    *float64 `json:"seconds"`
	OutputTail string   `json:"output_tail"`
	Hint       string   `json:"hint,omitzero"`
	// Failing is the lines of a failed command's whole output that name a failure, in order, a few at most.
	Failing []string   `json:"failing,omitzero"`
	Rest    store.Rest `json:"-"`
}

// Port is a fixed port the project's test or server setup names.
type Port struct {
	File  string `json:"file"`
	Where string `json:"where"`
	Port  int    `json:"port"`
}

// SlowEntry is a slow command as the report lists it.
type SlowEntry struct {
	Kind    string `json:"kind"`
	Command string `json:"command"`
	Flag    string `json:"flag"`
	Tool    string `json:"tool"`
	Line    string `json:"line"`
	Where   string `json:"where"`
	Instead string `json:"instead"`
}

// ReadReport is the last audit report, or nil when there is none that can be read.
func ReadReport(project string) *Report {
	var r Report
	if store.Read(ReportFile(project), &r) != nil {
		return nil
	}
	return &r
}

// auditCommands is audit.commands in the settings: the project's build, test and lint commands by kind.
func auditCommands(cfg *config.Config) map[string]string {
	found := map[string]string{}
	if cfg != nil {
		maps.Copy(found, cfg.Audit.Commands)
	}
	return found
}

// commandLimits are each command's limit, in seconds: audit.timeouts where it gives a whole number above 0 (0.38.1
// read only whole numbers there), else config.CommandLimit.
func commandLimits(cfg *config.Config) map[string]int {
	limits := map[string]int{}
	for _, kind := range []string{"build", "test", "lint"} {
		limits[kind] = config.CommandLimit(kind)
		if cfg == nil {
			continue
		}
		if n := cfg.Audit.Timeouts.Set(kind); n == float64(int(n)) && n > 0 {
			limits[kind] = int(n)
		}
	}
	return limits
}
