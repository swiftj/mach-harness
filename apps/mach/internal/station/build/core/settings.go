package core

import (
	"strings"

	"mach/internal/config"
	"mach/internal/store"
)

const (
	DefaultMaxLanes    = 3  // build.max_lanes
	DefaultMaxParallel = 4  // factory.max_parallel
	DefaultClaimMins   = 90 // factory.claim_minutes
)

// MaxLanes is build.max_lanes: how many lanes one ticket may run at once. 1 builds one task at a time.
func MaxLanes(c *config.Config) int {
	if c.Build.MaxLanes >= 1 {
		return c.Build.MaxLanes
	}
	return DefaultMaxLanes
}

// MaxBuilders is factory.max_builders: builders on this machine across tickets. Set, it is used as written; otherwise
// factory.max_parallel + build.max_lanes - 1, so one ticket can open all its lanes while the others build.
func MaxBuilders(c *config.Config) int {
	if n := c.Factory.MaxBuilders; n > 0 {
		return n
	}
	parallel := c.Factory.MaxParallel
	if parallel < 1 {
		parallel = DefaultMaxParallel
	}
	return parallel + MaxLanes(c) - 1
}

// ClaimLimit is factory.claim_minutes.
func ClaimLimit(c *config.Config) int {
	if c.Factory.ClaimMinutes >= 1 {
		return c.Factory.ClaimMinutes
	}
	return DefaultClaimMins
}

// FetchMain is build.fetch_main: whether the main branch's upstream is fetched before the branch is brought up to date.
func FetchMain(c *config.Config) bool { return c.Build.FetchMain }

// TestLimitSet is audit.timeouts.test, when the project set it to a positive number of seconds; 0 otherwise.
func TestLimitSet(c *config.Config) int { return int(c.Audit.Timeouts.Set("test")) }

// SetupLimitSet is build.timeouts.setup, else audit.timeouts.setup, in seconds; 0 when neither is set.
func SetupLimitSet(c *config.Config) int {
	if n := c.Build.Timeouts.Set("setup"); n > 0 {
		return int(n)
	}
	return int(c.Audit.Timeouts.Set("setup"))
}

// AuditCommand is audit.commands.<kind> in the settings, or "".
func AuditCommand(c *config.Config, kind string) string {
	return c.Audit.Commands[kind]
}

// BuildCommand is build.commands.<kind>, or "".
func BuildCommand(c *config.Config, kind string) string {
	if s := c.Build.Commands[kind]; strings.TrimSpace(s) != "" {
		return s
	}
	return ""
}

// AuditReport is the part of .factory/audit-report.json the build station reads.
type AuditReport struct {
	Head     string                    `json:"head,omitzero"`
	Commands map[string]AuditedCommand `json:"commands,omitzero"`
	Rest     store.Rest                `json:"-"`
}

// AuditedCommand is one command the audit ran.
type AuditedCommand struct {
	Command string     `json:"command,omitzero"`
	Status  string     `json:"status,omitzero"`
	Seconds *float64   `json:"seconds,omitzero"`
	Rest    store.Rest `json:"-"`
}

// ReadAuditReport reads the project's audit report; none, or one that cannot be read, is an empty one.
func ReadAuditReport(project string) AuditReport {
	var r AuditReport
	if _, err := store.ReadOr(store.In(project).Factory()+"/audit-report.json", &r); err != nil {
		return AuditReport{}
	}
	return r
}

// FindCommand is the project's command of a kind ("test", "lint", "format", "setup", ...): the one given, else
// build.commands, else audit.commands, else the one the audit found (not one of its built-in checks). "" for none.
func (b *Build) FindCommand(kind, given string) string {
	if given != "" {
		return given
	}
	if s := BuildCommand(b.Config, kind); s != "" {
		return s
	}
	if s := AuditCommand(b.Config, kind); strings.TrimSpace(s) != "" {
		return s
	}
	found := ReadAuditReport(b.Project).Commands[kind].Command
	if strings.HasPrefix(found, "builtin:") {
		return ""
	}
	return found
}
