package core

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"mach/internal/config"
	"mach/internal/store"
)

// The settings the build station reads that config.Config does not name yet; each is read from the section's Rest, with
// its default here. (Reported to the lead: config should gain build.fetch_main, build.timeouts, audit.timeouts,
// audit.commands and factory.max_builders.)

const (
	DefaultMaxLanes    = 3  // build.max_lanes
	DefaultMaxParallel = 4  // factory.max_parallel
	DefaultClaimMins   = 90 // factory.claim_minutes
)

// RestValue is the value at a path below a section's Rest ("timeouts", "test"), or nil.
func RestValue(rest store.Rest, path ...string) jsontext.Value {
	if len(path) == 0 {
		return nil
	}
	raw, ok := rest[path[0]]
	for _, name := range path[1:] {
		if !ok {
			return nil
		}
		var obj map[string]jsontext.Value
		if json.Unmarshal(raw, &obj) != nil {
			return nil
		}
		raw, ok = obj[name]
	}
	if !ok {
		return nil
	}
	return raw
}

// RestNumber is a positive number at a path, or 0.
func RestNumber(rest store.Rest, path ...string) float64 {
	var n float64
	raw := RestValue(rest, path...)
	if raw == nil || raw.Kind() != '0' || json.Unmarshal(raw, &n) != nil || n <= 0 {
		return 0
	}
	return n
}

// RestWhole is a whole number of at least 1 at a path, or 0.
func RestWhole(rest store.Rest, path ...string) int {
	n := RestNumber(rest, path...)
	if n < 1 || n != float64(int(n)) {
		return 0
	}
	return int(n)
}

// RestFalse reports whether the value at a path is an explicit false (a setting that is on unless turned off).
func RestFalse(rest store.Rest, path ...string) bool {
	raw := RestValue(rest, path...)
	return raw != nil && string(raw) == "false"
}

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
	if n := RestWhole(c.Factory.Rest, "max_builders"); n > 0 {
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
func FetchMain(c *config.Config) bool { return !RestFalse(c.Build.Rest, "fetch_main") }

// TestLimitSet is audit.timeouts.test, when the project set it to a positive number of seconds; 0 otherwise.
func TestLimitSet(c *config.Config) int { return int(RestNumber(c.Audit.Rest, "timeouts", "test")) }

// SetupLimitSet is build.timeouts.setup, else audit.timeouts.setup, in seconds; 0 when neither is set.
func SetupLimitSet(c *config.Config) int {
	if n := RestNumber(c.Build.Rest, "timeouts", "setup"); n > 0 {
		return int(n)
	}
	return int(RestNumber(c.Audit.Rest, "timeouts", "setup"))
}

// AuditCommand is audit.commands.<kind> in the settings, or "".
func AuditCommand(c *config.Config, kind string) string {
	var s string
	if raw := RestValue(c.Audit.Rest, "commands", kind); raw != nil && json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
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
