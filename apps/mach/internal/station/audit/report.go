package audit

import (
	"encoding/json/jsontext"
	"path/filepath"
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
	return filepath.Join(store.In(project).Factory(), "audit-report.json")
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
	Command    *string    `json:"command"`
	Source     *string    `json:"source"` // argument, config, Makefile, or the stack it came from
	Status     string     `json:"status"` // pass, fail, missing, skipped, unavailable, timeout
	ExitCode   *int       `json:"exit_code"`
	Seconds    *float64   `json:"seconds"`
	OutputTail string     `json:"output_tail"`
	Hint       string     `json:"hint,omitzero"`
	Rest       store.Rest `json:"-"`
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

// auditCommands is audit.commands in the settings: the project's build, test and lint commands by kind. Kept by
// config as written (it has no field for it); a value that is not a string is not a command.
func auditCommands(cfg *config.Config) map[string]string {
	found := map[string]string{}
	if cfg == nil {
		return found
	}
	var commands map[string]jsontext.Value
	if store.Unmarshal(cfg.Audit.Rest["commands"], &commands) != nil {
		return found
	}
	for kind, raw := range commands {
		var s string
		if store.Unmarshal(raw, &s) == nil {
			found[kind] = s
		}
	}
	return found
}

// auditTimeouts is audit.timeouts: seconds per command kind; a value that is not a whole number above 0 is left out.
func auditTimeouts(cfg *config.Config) map[string]int {
	found := map[string]int{}
	var given map[string]jsontext.Value
	if cfg == nil || store.Unmarshal(cfg.Audit.Rest["timeouts"], &given) != nil {
		return found
	}
	for kind, raw := range given {
		var n int
		if store.Unmarshal(raw, &n) == nil && n > 0 {
			found[kind] = n
		}
	}
	return found
}
