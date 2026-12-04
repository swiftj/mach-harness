// Package config is a project's settings, .factory/config.json. Every default MACH has is in Default, in this file,
// and nowhere else: code reads a setting from a Config and never supplies its own fallback. A setting the file does
// not give keeps its default; a setting this version does not know is kept as it is when the file is written back.
//
// To add a setting: add the field to its section with its json name, give it its default in Default, and say what it
// does in a comment on the field.
package config

import (
	"encoding/json/jsontext"

	"mach/internal/store"
)

type Config struct {
	Version   int       `json:"version"`
	AppType   *string   `json:"app_type"`
	Tickets   Tickets   `json:"tickets"`
	Telemetry Telemetry `json:"telemetry"`
	Models    Models    `json:"models"`
	Review    Review    `json:"review"`
	Security  Security  `json:"security"`
	Intent    Intent    `json:"intent"`
	Verify    Verify    `json:"verify"`
	Audit     Audit     `json:"audit"`
	Build     Build     `json:"build"`
	Workspace Workspace `json:"workspace"`
	Merge     Merge     `json:"merge"`
	Records   Records   `json:"records"`
	Observe   Observe   `json:"observe"`
	Report    Report    `json:"report"`
	ADR       ADR       `json:"adr"`
	Policies  Policies  `json:"policies"`
	Factory   Factory   `json:"factory"`
	Product   Product   `json:"product"`
	Git       Git       `json:"git"`
	Commands  Commands  `json:"commands"`

	Rest store.Rest `json:"-"`
}

type Tickets struct {
	Provider    string `json:"provider"` // "local", "github" or "jira"
	LocalPrefix string `json:"local_prefix"`
	// Commands replaces a tracker's command for one action ("create", "view", "add_label", ...): the argv, with {field}
	// placeholders. An action not named (or named with null) keeps the provider's own command.
	Commands map[string][]string `json:"commands"`
	// StateNames names MACH's five states ("open", "in_progress", ...) as the tracker calls them.
	StateNames map[string]string `json:"state_names"`
	GitHub     GitHubTickets     `json:"github"`
	Rest       store.Rest        `json:"-"`
}

// GitHubTickets is the GitHub tracker's settings.
type GitHubTickets struct {
	// StatusComments: the Factory comments on a slice issue as its work moves (picked, building, shipped...).
	StatusComments bool `json:"status_comments"`
	// RequestLabel is the label a person applies to ask the Factory to look at a reported fault; blank means the default.
	RequestLabel string `json:"request_label"`
	// MonitorAccounts are the monitoring accounts whose issues count as reports, each {"login", "kind"}. Kept as
	// written: the issue rules read each entry and leave out one they cannot use.
	MonitorAccounts []jsontext.Value `json:"monitor_accounts"`
	Rest            store.Rest       `json:"-"`
}

type Telemetry struct {
	Provider *string    `json:"provider"`
	Rest     store.Rest `json:"-"`
}

// Models names the model each kind of work runs on.
type Models struct {
	Planning  string     `json:"planning"`
	Contracts string     `json:"contracts"`
	Build     string     `json:"build"`
	Utility   string     `json:"utility"`
	Rest      store.Rest `json:"-"`
}

// ReviewLevel is what review asks of a change at one risk level.
type ReviewLevel struct {
	Approvals     int        `json:"approvals"`
	Reviewers     int        `json:"reviewers"`
	HumanApproval bool       `json:"human_approval"`
	Rest          store.Rest `json:"-"`
}

type Review struct {
	MaxLoops            int         `json:"max_loops"`
	NitCap              int         `json:"nit_cap"`
	SecurityExceptionBy []string    `json:"security_exception_by"`
	High                ReviewLevel `json:"high"`
	Medium              ReviewLevel `json:"medium"`
	Low                 ReviewLevel `json:"low"`
	Rest                store.Rest  `json:"-"`
}

// Level is the review rule for a risk ("High", "Medium", "Low", in any case); Medium for anything else.
func (r Review) Level(risk string) ReviewLevel {
	switch risk {
	case "High", "high":
		return r.High
	case "Low", "low":
		return r.Low
	}
	return r.Medium
}

type Security struct {
	Scan struct {
		Enabled bool       `json:"enabled"`
		Rest    store.Rest `json:"-"`
	} `json:"scan"`
	Rest store.Rest `json:"-"`
}

type Intent struct {
	// SmallChange is the most a change may hold and still be a small change.
	SmallChange struct {
		Requirements        int        `json:"requirements"`
		Scenarios           int        `json:"scenarios"`
		Questions           int        `json:"questions"`
		ChangedShippedRules int        `json:"changed_shipped_rules"`
		Rest                store.Rest `json:"-"`
	} `json:"small_change"`
	Rest store.Rest `json:"-"`
}

type Verify struct {
	ScreenEvidence string     `json:"screen_evidence"` // "prefer", "require" or "off"
	Rest           store.Rest `json:"-"`
}

type Audit struct {
	Gold   int `json:"gold"`
	Silver int `json:"silver"`
	// MaxAgeDays is how many days a readiness audit stays good while the main branch moves on.
	MaxAgeDays float64    `json:"max_age_days"`
	Rest       store.Rest `json:"-"`
}

type Build struct {
	UpdateFromMain bool `json:"update_from_main"`
	// Suite says when the builder runs the whole test suite: "checkpoints" or "every-task".
	Suite string `json:"suite"`
	// HeavyTests are globs of test files a checkpoint leaves out unless the task touched what they guard.
	HeavyTests []string `json:"heavy_tests"`
	// Commands are the project's own commands, by name: "test", "test_file", "test_checkpoint", "build", "lint", ...
	Commands map[string]string `json:"commands"`
	// MaxLanes is how many lanes a plan's tasks may run in at once; less than 1 means the default.
	MaxLanes int `json:"max_lanes"`
	// RequireAudit: building starts only after a readiness audit that is still good. false turns the gate off.
	RequireAudit bool       `json:"require_audit"`
	Rest         store.Rest `json:"-"`
}

type Workspace struct {
	Isolation string     `json:"isolation"`
	Rest      store.Rest `json:"-"`
}

type Merge struct {
	Mode   string `json:"mode"`   // "auto" or "manual"
	Method string `json:"method"` // "local" or "pr"
	Auto   struct {
		Low    bool `json:"low"`
		Medium bool `json:"medium"`
		High   bool `json:"high"`
	} `json:"auto"`
	PR struct {
		InlineFindings bool       `json:"inline_findings"`
		Rest           store.Rest `json:"-"`
	} `json:"pr"`
	RevalidateOverlap bool `json:"revalidate_overlap"`
	// Into is the integration branch a ticket lands on; "" means origin's default branch, else main or master.
	Into string     `json:"into"`
	Rest store.Rest `json:"-"`
}

type Records struct {
	Enabled bool       `json:"enabled"`
	Dir     string     `json:"dir"`
	Rest    store.Rest `json:"-"`
}

type Observe struct {
	Every int `json:"every"`
	Bands struct {
		Enabled   bool                `json:"enabled"`
		Window    int                 `json:"window"`
		MinSample int                 `json:"min_sample"`
		Recent    int                 `json:"recent"`
		Measures  []string            `json:"measures"`
		Rules     map[string]int      `json:"rules"`
		Tiers     map[string][]string `json:"tiers"`
		Rest      store.Rest          `json:"-"`
	} `json:"bands"`
	Rest store.Rest `json:"-"`
}

type Report struct {
	Enabled    bool       `json:"enabled"`
	Repository string     `json:"repository"`
	Rest       store.Rest `json:"-"`
}

type ADR struct {
	Dir            string   `json:"dir"`
	Landing        string   `json:"landing"`
	RequiredTopics []string `json:"required_topics"`
	// Overview is the architecture overview's file, relative to the repository root (adr.OverviewOf checks it).
	Overview string     `json:"overview"`
	Rest     store.Rest `json:"-"`
}

type Policies struct {
	Dir      string     `json:"dir"`
	AcceptBy []string   `json:"accept_by"`
	Rest     store.Rest `json:"-"`
}

type Factory struct {
	// MaxParallel is how many tickets the Factory works on at once; MaxParallelHigh, how many of them may be High risk.
	MaxParallel     int `json:"max_parallel"`
	MaxParallelHigh int `json:"max_parallel_high"`
	// ClaimMinutes is how long a claim on a ticket's next step holds without a sign of life; less than 1 means the
	// default.
	ClaimMinutes int        `json:"claim_minutes"`
	Rest         store.Rest `json:"-"`
}

type Product struct {
	OperatorDecisions string     `json:"operator_decisions"`
	Rest              store.Rest `json:"-"`
}

type Git struct {
	AutoCommit bool `json:"auto_commit"`
	// KeepRecords commits MACH's shared records (.factory's tracked files) on the main branch when they change.
	KeepRecords bool       `json:"keep_records"`
	Rest        store.Rest `json:"-"`
}

// Commands is the settings of the project's own commands (tests, builds) as MACH runs them.
type Commands struct {
	// Env is extra environment for every project command: names to values, {project} and {cache} filled in. Kept as
	// written, whatever its shape: commandenv says what it cannot use rather than refusing the settings.
	Env  jsontext.Value `json:"env,omitzero"`
	Rest store.Rest     `json:"-"`
}

// Default is MACH's settings before a project changes any.
func Default() *Config {
	c := &Config{Version: 1}
	c.Tickets = Tickets{Provider: "local", LocalPrefix: "LOCAL", Commands: map[string][]string{}, StateNames: map[string]string{},
		GitHub: GitHubTickets{StatusComments: true, MonitorAccounts: []jsontext.Value{}}}
	c.Models = Models{Planning: "fable", Contracts: "opus", Build: "opus", Utility: "haiku"}
	c.Review = Review{MaxLoops: 3, NitCap: 5, SecurityExceptionBy: []string{},
		High:   ReviewLevel{Approvals: 3, Reviewers: 3, HumanApproval: true},
		Medium: ReviewLevel{Approvals: 2, Reviewers: 3},
		Low:    ReviewLevel{Approvals: 1, Reviewers: 1}}
	c.Security.Scan.Enabled = true
	c.Intent.SmallChange.Requirements, c.Intent.SmallChange.Scenarios = 3, 4
	c.Intent.SmallChange.Questions, c.Intent.SmallChange.ChangedShippedRules = 5, 1
	c.Verify.ScreenEvidence = "prefer"
	c.Audit = Audit{Gold: 90, Silver: 70, MaxAgeDays: 30}
	c.Build = Build{UpdateFromMain: true, Suite: "checkpoints", MaxLanes: 3, RequireAudit: true}
	c.Workspace.Isolation = "auto"
	c.Merge.Mode, c.Merge.Method = "auto", "local"
	c.Merge.Auto.Low, c.Merge.Auto.Medium, c.Merge.Auto.High = true, true, true
	c.Merge.PR.InlineFindings, c.Merge.RevalidateOverlap = true, true
	c.Records = Records{Enabled: true, Dir: "docs/changes"}
	c.Observe.Every = 5
	b := &c.Observe.Bands
	b.Enabled, b.Window, b.MinSample, b.Recent = true, 30, 20, 8
	b.Measures = []string{"average_rounds", "first_pass_rate", "escalation_rate", "abandonment_rate", "tests_failing_first_share", "deviations_per_ticket"}
	b.Rules = map[string]int{"1": 2, "2": 2, "3": 3, "4": 3}
	b.Tiers = map[string][]string{"1": {"record"}, "2": {"record", "say"}, "3": {"record", "say", "observe-pass"}}
	c.Report = Report{Enabled: true, Repository: "swiftj/mach-harness"}
	c.ADR = ADR{Dir: "docs/adr", Landing: "pull-request",
		RequiredTopics: []string{"language", "framework", "storage", "testing", "deployment", "coding-standards"},
		Overview:       "docs/architecture/overview.md"}
	c.Policies = Policies{Dir: "policies", AcceptBy: []string{}}
	c.Factory = Factory{MaxParallel: 4, MaxParallelHigh: 3, ClaimMinutes: 90}
	c.Product.OperatorDecisions = "notify"
	c.Git.AutoCommit = true
	return c
}

// Load is the project's settings: the defaults, changed by whatever .factory/config.json gives. A project with no
// settings file has the defaults. A file that cannot be read as settings is an error; MACH does not guess past it.
func Load(project string) (*Config, error) {
	c := Default()
	if _, err := store.ReadOr(store.In(project).Config(), c); err != nil {
		return nil, err
	}
	return c, nil
}

// Save writes the settings back, keeping what this version does not know.
func Save(project string, c *Config) error { return store.Write(store.In(project).Config(), c) }
