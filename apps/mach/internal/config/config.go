// Package config is a project's settings, .factory/config.json. Every default MACH has is in Default, in this file,
// and nowhere else: code reads a setting from a Config and never supplies its own fallback. A setting the file does
// not give keeps its default; a setting this version does not know is kept as it is when the file is written back.
//
// To add a setting: add the field to its section with its json name, give it its default in Default, and say what it
// does in a comment on the field.
package config

import "mach/internal/store"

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

	Rest store.Rest `json:"-"`
}

type Tickets struct {
	Provider    string     `json:"provider"` // "local", "github" or "jira"
	LocalPrefix string     `json:"local_prefix"`
	Rest        store.Rest `json:"-"`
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
	Gold   int        `json:"gold"`
	Silver int        `json:"silver"`
	Rest   store.Rest `json:"-"`
}

type Build struct {
	UpdateFromMain bool `json:"update_from_main"`
	// Suite says when the builder runs the whole test suite: "checkpoints" or "every-task".
	Suite string `json:"suite"`
	// HeavyTests are globs of test files a checkpoint leaves out unless the task touched what they guard.
	HeavyTests []string `json:"heavy_tests"`
	// Commands are the project's own commands, by name: "test", "test_file", "test_checkpoint", "build", "lint", ...
	Commands map[string]string `json:"commands"`
	Rest     store.Rest        `json:"-"`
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
	RevalidateOverlap bool       `json:"revalidate_overlap"`
	Rest              store.Rest `json:"-"`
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
	Dir            string     `json:"dir"`
	Landing        string     `json:"landing"`
	RequiredTopics []string   `json:"required_topics"`
	Rest           store.Rest `json:"-"`
}

type Policies struct {
	Dir      string     `json:"dir"`
	AcceptBy []string   `json:"accept_by"`
	Rest     store.Rest `json:"-"`
}

type Factory struct {
	// MaxParallel is how many tickets the Factory works on at once; MaxParallelHigh, how many of them may be High risk.
	MaxParallel     int        `json:"max_parallel"`
	MaxParallelHigh int        `json:"max_parallel_high"`
	Rest            store.Rest `json:"-"`
}

type Product struct {
	OperatorDecisions string     `json:"operator_decisions"`
	Rest              store.Rest `json:"-"`
}

type Git struct {
	AutoCommit bool       `json:"auto_commit"`
	Rest       store.Rest `json:"-"`
}

// Default is MACH's settings before a project changes any.
func Default() *Config {
	c := &Config{Version: 1}
	c.Tickets = Tickets{Provider: "local", LocalPrefix: "LOCAL"}
	c.Models = Models{Planning: "fable", Contracts: "opus", Build: "opus", Utility: "haiku"}
	c.Review = Review{MaxLoops: 3, NitCap: 5, SecurityExceptionBy: []string{},
		High:   ReviewLevel{Approvals: 3, Reviewers: 3, HumanApproval: true},
		Medium: ReviewLevel{Approvals: 2, Reviewers: 3},
		Low:    ReviewLevel{Approvals: 1, Reviewers: 1}}
	c.Security.Scan.Enabled = true
	c.Intent.SmallChange.Requirements, c.Intent.SmallChange.Scenarios = 3, 4
	c.Intent.SmallChange.Questions, c.Intent.SmallChange.ChangedShippedRules = 5, 1
	c.Verify.ScreenEvidence = "prefer"
	c.Audit = Audit{Gold: 90, Silver: 70}
	c.Build = Build{UpdateFromMain: true, Suite: "checkpoints"}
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
		RequiredTopics: []string{"language", "framework", "storage", "testing", "deployment", "coding-standards"}}
	c.Policies = Policies{Dir: "policies", AcceptBy: []string{}}
	c.Factory = Factory{MaxParallel: 4, MaxParallelHigh: 3}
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
