// Package config is a project's settings, .factory/config.json. Every default MACH has is in Default, in this file,
// and nowhere else: code reads a setting from a Config and never supplies its own fallback. A setting the file does
// not give keeps its default; a setting this version does not know is kept as it is when the file is written back.
// A setting of the wrong JSON type keeps its default too, and Read reports it as a Problem (load.go): a wrong setting
// never stops MACH. A map or a list the file gives replaces the default whole; it is not merged key by key.
//
// To add a setting: add the field to its section with its json name, give it its default in Default, and say what it
// does in a comment on the field.
package config

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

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
	Plan      Plan      `json:"plan"`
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
	Cleanup   Cleanup   `json:"cleanup"`
	Risk      Risk      `json:"risk"`
	Intake    Intake    `json:"intake"`
	Release   Release   `json:"release"`
	Studio    Studio    `json:"studio"`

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
	// Jira is the Jira settings the merge station reads: where a Jira key links to.
	Jira JiraTickets `json:"jira,omitzero"`
	Rest store.Rest  `json:"-"`
}

// JiraTickets is tickets.jira.
type JiraTickets struct {
	// BrowseURL is where a Jira key is shown ("https://example.atlassian.net/browse/"); the change record and the pull
	// request link a slice's key through it. nil: the key is shown as text. The merge station checks its form.
	BrowseURL *string    `json:"browse_url,omitzero"`
	Rest      store.Rest `json:"-"`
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
	Provider *string `json:"provider"`
	// MaxGroomedPerPass is how many monitoring requests an unattended pass moves to grooming: 1 to 3 (GroomedPerPass).
	// 0.38.1: issue_rules.groomed_per_pass, default 3.
	MaxGroomedPerPass int        `json:"max_groomed_per_pass"`
	Rest              store.Rest `json:"-"`
}

// GroomedPerPass is telemetry.max_groomed_per_pass as it is used: a larger value reads as 3, a smaller one as 1.
func (t Telemetry) GroomedPerPass() int { return max(1, min(3, t.MaxGroomedPerPass)) }

// Models names the model each kind of work runs on.
type Models struct {
	Planning  string `json:"planning"`
	Contracts string `json:"contracts"`
	Build     string `json:"build"`
	Utility   string `json:"utility"`
	// Review is the model of a Low or Medium risk review seat (High risk seats are Opus); never models.build, which is
	// the builder's. Blank means the default.
	Review string `json:"review"`
	// Verify is the verifier's model and Audit the readiness audit's: each keeps its own, so moving the builder to
	// another model changes neither. Blank means the default.
	Verify string     `json:"verify"`
	Audit  string     `json:"audit"`
	Rest   store.Rest `json:"-"`
}

// ReviewLevel is what review asks of a change at one risk level.
type ReviewLevel struct {
	Approvals     int  `json:"approvals"`
	Reviewers     int  `json:"reviewers"`
	HumanApproval bool `json:"human_approval"`
	// FixNotes is review.<tier>.fix_notes (0.54.0): this tier's own review.fix_notes; "" (left out) means the project's.
	FixNotes string     `json:"fix_notes,omitzero"`
	Rest     store.Rest `json:"-"`
}

type Review struct {
	MaxLoops int `json:"max_loops"`
	NitCap   int `json:"nit_cap"`
	// FixNotes is review.fix_notes (0.54.0): "none" (the default) records a round's notes and never holds a ticket;
	// "important" has the notes of weight important fixed once before an approved ticket goes on; "all" has nits fixed
	// too. A tier's own fix_notes overrides it for that tier; FixNotesFor reads the one in force (fix_notes.go).
	FixNotes string `json:"fix_notes"`
	// LargeChangeLines is how many lines of product code (added and deleted) one review takes in; past it the review
	// packet says the change is large, and a person's approval is told so. Never a refusal.
	LargeChangeLines    int      `json:"large_change_lines"`
	SecurityExceptionBy []string `json:"security_exception_by"`
	// SecurityVeto: any blocker of the security seat rejects the round. false leaves only a security-class blocker of
	// high or critical impact vetoing.
	SecurityVeto bool        `json:"security_veto"`
	High         ReviewLevel `json:"high"`
	Medium       ReviewLevel `json:"medium"`
	Low          ReviewLevel `json:"low"`
	// ExtraSeats are the project's own review seats (0.52.0): each runs MACH's reviewer agent with a skill the project
	// installed, beside MACH's panel. review_seats.go checks them; a seat whose setting cannot be used is not seated.
	ExtraSeats []ExtraSeat `json:"extra_seats"`
	Rest       store.Rest  `json:"-"`
}

// DefaultLargeChangeLines is review.large_change_lines when a project does not set it to a whole number above 0.
const DefaultLargeChangeLines = 2000

// LargeChange is review.large_change_lines, or DefaultLargeChangeLines when it is not a whole number above 0.
func (r Review) LargeChange() int {
	if r.LargeChangeLines > 0 {
		return r.LargeChangeLines
	}
	return DefaultLargeChangeLines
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
	// LanesFromTasks is the fewest tasks a plan skeleton holds before the plan brief asks the contract engineer to
	// look for parts to build at the same time. Two lanes need two test-then-code pairs (four tasks) and nothing to
	// share; below six there is at most one pair to overlap with another, which seldom pays for a second checkout, a
	// second builder and the join. Less than 1 means the default.
	LanesFromTasks int        `json:"lanes_from_tasks"`
	Rest           store.Rest `json:"-"`
}

// Plan is plan.*: what MACH says, and when it stops, about how big a checked plan is.
type Plan struct {
	Size PlanSize   `json:"size"`
	Rest store.Rest `json:"-"`
}

// PlanSize is plan.size: past any of these a plan is too big for one review, and its answer says so. 0 (or less)
// turns one off. MACH measures what the plan names and never guesses lines.
type PlanSize struct {
	Files        int `json:"files"`        // product files in the plan's file touch map (test files are not counted)
	Tasks        int `json:"tasks"`        // tasks in the plan
	Requirements int `json:"requirements"` // functional requirements plus invariants in the spec
	// Stop: a plan past one of them waits for a person once, before its build. false: it is only said.
	Stop bool       `json:"stop"`
	Rest store.Rest `json:"-"`
}

type Verify struct {
	// ScreenEvidence: "prefer" (verify from logs and saved pages when no screen can be captured), "require" (stop
	// instead) or "never" (do not try to capture the screen). Anything else reads as "prefer".
	ScreenEvidence string `json:"screen_evidence"`
	// Proof is how a slice's checks are proven: "drive" (the app is driven) or "tests", or one per app type
	// ({"web": "tests", "default": "drive"}). Kept as written because it holds either shape; nil means "drive".
	Proof jsontext.Value `json:"proof,omitzero"`
	// MaxTries is how many failed captures of one check MACH makes before it marks the check unproven: 1 to 20.
	MaxTries int `json:"max_tries"`
	// Run is how to start the app for a capture: one recipe ({"start", "ready", ...}) or one per app type. Kept as
	// written because it holds either shape (verify saves it with save-run).
	Run jsontext.Value `json:"run,omitzero"`
	// RequiredEvidence names, per app type, the evidence files a check needs (globs); it wins over everything else.
	RequiredEvidence map[string][]string `json:"required_evidence,omitzero"`
	// MergeWithUnproven: a check that could not be proven (never a failed one) is let through, owed after release.
	MergeWithUnproven bool `json:"merge_with_unproven"`
	// Neighbours is how many shipped scenarios near the change are driven again: a whole number from 0 to 10. Not set,
	// they are driven only for a High-risk change, 2 of them. Kept as written: the verify station tells a value that
	// is set from one that is not, reads 2 (what the template shipped before 0.29.0) as not set, and says what it
	// cannot use.
	Neighbours jsontext.Value `json:"neighbours,omitzero"`
	// NeighboursEveryRisk: verify.neighbours applies at every risk, even when it is 2.
	NeighboursEveryRisk bool `json:"neighbours_every_risk"`
	// SignIn is how a check signs in when the app is run for verification (0.53.0), in the project's own words. MACH
	// hands it to the verifier and signs in to nothing itself. nil (null in the file): the project has not said.
	SignIn *SignIn    `json:"sign_in"`
	Rest   store.Rest `json:"-"`
}

type Audit struct {
	Gold   int `json:"gold"`
	Silver int `json:"silver"`
	// MaxAgeDays is how many days a readiness audit stays good while the main branch moves on.
	MaxAgeDays float64 `json:"max_age_days"`
	// Commands are the project's commands the audit runs, by kind ("build", "test", "lint", "setup", "test_file"),
	// when it should not find them itself.
	Commands map[string]string `json:"commands,omitzero"`
	// Timeouts are the audit's limits on the project's commands, in seconds.
	Timeouts Timeouts   `json:"timeouts,omitzero"`
	Rest     store.Rest `json:"-"`
}

// Timeouts are how long the project's commands may run, in seconds, by kind. A kind not given (nil), or given as
// nothing above 0, has the limit Limit says.
type Timeouts struct {
	Build *float64   `json:"build,omitzero"`
	Test  *float64   `json:"test,omitzero"`
	Lint  *float64   `json:"lint,omitzero"`
	Setup *float64   `json:"setup,omitzero"`
	Rest  store.Rest `json:"-"`
}

// Set is the limit the project gave for a kind ("build", "test", "lint", "setup"), in seconds; 0 when it gave none
// above 0.
func (t Timeouts) Set(kind string) float64 {
	var given *float64
	switch kind {
	case "build":
		given = t.Build
	case "test":
		given = t.Test
	case "lint":
		given = t.Lint
	case "setup":
		given = t.Setup
	}
	if given == nil || *given <= 0 {
		return 0
	}
	return *given
}

// CommandLimit is the limit on a project command of a kind when no setting gives one, in seconds: the audit's build 600,
// test 300 and lint 300 (0.38.1 audit.py TIMEOUTS), and setup 1800 (build.py and merge.py DEFAULT_SETUP_TIMEOUT). 0
// for another kind.
func CommandLimit(kind string) int {
	switch kind {
	case "build":
		return 600
	case "test", "lint":
		return 300
	case "setup":
		return 1800
	}
	return 0
}

type Build struct {
	UpdateFromMain bool `json:"update_from_main"`
	// Suite says when the builder runs the whole test suite: "checkpoints" or "every-task".
	Suite string `json:"suite"`
	// HeavyTests are the test files a checkpoint leaves out unless the task touched what they guard: each a glob of test
	// files, or {"tests": [globs], "guards": [globs]}.
	HeavyTests []HeavyTest `json:"heavy_tests"`
	// Commands are the project's own commands, by name: "test", "test_file", "test_checkpoint", "build", "lint", ...
	Commands map[string]string `json:"commands"`
	// MaxLanes is how many lanes a plan's tasks may run in at once; less than 1 means the default.
	MaxLanes int `json:"max_lanes"`
	// RequireAudit: building starts only after a readiness audit that is still good. false turns the gate off.
	RequireAudit bool `json:"require_audit"`
	// FetchMain: the main branch's upstream is fetched before a branch is brought up to date with it.
	FetchMain bool `json:"fetch_main"`
	// Timeouts are the build's limits on the project's commands; only setup is read (else audit.timeouts.setup).
	Timeouts Timeouts `json:"timeouts,omitzero"`
	// TestFilePattern is a regular expression for test files of a kind no test runner MACH knows; used only with
	// build.commands.test_file. Blank: none.
	TestFilePattern string     `json:"test_file_pattern,omitzero"`
	Rest            store.Rest `json:"-"`
}

// HeavyTest is one entry of build.heavy_tests: a glob of test files (Glob), or {"tests": [globs], "guards": [globs]}.
// An entry of either shape loads; an entry of another shape loads too, with nothing read from it, so the build station
// can say what it could not use. It is written back as it was given.
type HeavyTest struct {
	Glob   string
	Tests  []string
	Guards []string
	raw    jsontext.Value
}

// HeavyGlob is an entry that is one glob.
func HeavyGlob(glob string) HeavyTest { return HeavyTest{Glob: glob} }

func (h *HeavyTest) UnmarshalJSON(data []byte) error {
	*h = HeavyTest{raw: jsontext.Value(data).Clone()}
	switch h.raw.Kind() {
	case '"':
		return json.Unmarshal(data, &h.Glob)
	case '{':
		var entry struct {
			Tests  jsontext.Value `json:"tests"`
			Guards jsontext.Value `json:"guards"`
		}
		if json.Unmarshal(data, &entry) == nil {
			_ = json.Unmarshal(entry.Tests, &h.Tests)
			_ = json.Unmarshal(entry.Guards, &h.Guards)
		}
	}
	return nil
}

func (h HeavyTest) MarshalJSON() ([]byte, error) {
	if len(h.raw) > 0 {
		return h.raw, nil
	}
	if h.Tests != nil || h.Guards != nil {
		return json.Marshal(map[string][]string{"tests": h.Tests, "guards": h.Guards})
	}
	return json.Marshal(h.Glob)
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
		InlineFindings bool `json:"inline_findings"`
		// WaitForReview: the Factory merges an opened pull request only once a person's approving review is on it; a
		// person's own merge (--by-person) does not wait. Off by default, and left out of the file while off.
		WaitForReview bool       `json:"wait_for_review"`
		Rest          store.Rest `json:"-"`
	} `json:"pr"`
	RevalidateOverlap bool `json:"revalidate_overlap"`
	// Into is the integration branch a ticket lands on; "" means origin's default branch, else main or master.
	Into string     `json:"into"`
	Rest store.Rest `json:"-"`
}

type Records struct {
	Enabled bool   `json:"enabled"`
	Dir     string `json:"dir"`
	// PublishCommand is the team's own command that takes a closed ticket's archive: a list of strings run without a
	// shell, {archive} the archive's path and {ticket} the ticket ID (with no {archive}, the path is the last
	// argument). nil: the archive stays on this machine.
	PublishCommand []string   `json:"publish_command,omitzero"`
	Rest           store.Rest `json:"-"`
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
	ClaimMinutes int `json:"claim_minutes"`
	// MaxBuilders is how many builders may run on this machine across tickets; less than 1 means max_parallel +
	// build.max_lanes - 1, so one ticket can open all its lanes while the others build.
	MaxBuilders int `json:"max_builders,omitzero"`
	// IntegrationBranch is the branch the Factory reads slices from and lands on; "" means merge.into (and then
	// origin's default branch).
	IntegrationBranch string `json:"integration_branch,omitzero"`

	// What the project allows the Factory to do unattended. These only narrow what a person granted on one machine
	// (.factory/local/runner.json); nothing tracked in Git can widen it. By default they narrow nothing: 0.38.1 read
	// only an explicit false, an "observe", a lower tier or a lower limit as a restriction.

	// Supervisor: false means this project allows no supervisor; its tickets run in the conversation.
	Supervisor bool `json:"supervisor"`
	// AutonomyCeiling: "observe" keeps the Factory to observing (it starts no work); anything else leaves the machine's
	// own autonomy as it is.
	AutonomyCeiling string `json:"autonomy_ceiling"`
	// AllowMerge: false means the Factory never merges unattended, whatever the machine allows.
	AllowMerge bool `json:"allow_merge"`
	// MaxRisk is the highest risk tier the Factory runs unattended: "Low", "Medium" or "High". Anything else limits
	// nothing.
	MaxRisk string `json:"max_risk"`
	// MonitoringRequests: false means issues from monitoring accounts are never taken in unattended. true grants
	// nothing by itself: only a person's grant on a machine does.
	MonitoringRequests bool `json:"monitoring_requests"`
	// Notifications: false means the Factory sends no notification from this project (no webhook, no banner).
	Notifications bool `json:"notifications"`
	// The project's own limits on unattended executions, each applied only when above 0 (Limits). nil sets none, and
	// the machine's own limit, if any, is in force. Fractions are allowed, as 0.38.1 allowed them.
	MaxExecutionMinutes *float64 `json:"max_execution_minutes,omitzero"` // one execution is stopped after this long
	MaxRunsPerDay       *float64 `json:"max_runs_per_day,omitzero"`      // executions started in any 24 hours
	MaxBudgetUSDPerRun  *float64 `json:"max_budget_usd_per_run,omitzero"`
	MaxBudgetUSDPerDay  *float64 `json:"max_budget_usd_per_day,omitzero"`
	// MaxAttempts is how many executions may end without moving a ticket before a person is asked.
	MaxAttempts *float64   `json:"max_attempts,omitzero"`
	Rest        store.Rest `json:"-"`
}

// Parallel is factory.max_parallel as it is used: at least 1, else the default.
func (f Factory) Parallel() int {
	if f.MaxParallel >= 1 {
		return f.MaxParallel
	}
	return Default().Factory.MaxParallel
}

// ParallelHigh is factory.max_parallel_high as it is used: at least 1, else the default. Keeping it at or below
// Parallel is the line's rule, not this one's: the settings are reported as given.
func (f Factory) ParallelHigh() int {
	if f.MaxParallelHigh >= 1 {
		return f.MaxParallelHigh
	}
	return Default().Factory.MaxParallelHigh
}

// LimitNames are the factory settings that limit unattended executions, in the order they are said.
var LimitNames = []string{"max_parallel", "max_execution_minutes", "max_runs_per_day", "max_budget_usd_per_run", "max_budget_usd_per_day", "max_attempts"}

// Limits are the project's limits on unattended executions that are above 0, by setting name (LimitNames).
// max_parallel is always one of them, as it always has a value.
func (f Factory) Limits() map[string]float64 {
	out := map[string]float64{}
	for name, v := range map[string]*float64{"max_execution_minutes": f.MaxExecutionMinutes, "max_runs_per_day": f.MaxRunsPerDay,
		"max_budget_usd_per_run": f.MaxBudgetUSDPerRun, "max_budget_usd_per_day": f.MaxBudgetUSDPerDay, "max_attempts": f.MaxAttempts} {
		if v != nil && *v > 0 {
			out[name] = *v
		}
	}
	if f.MaxParallel > 0 {
		out["max_parallel"] = float64(f.MaxParallel)
	}
	return out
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

// Cleanup is the cleanup station's settings.
type Cleanup struct {
	// Archive is which closed tickets' archives are kept on this machine: "none", "raised" (those a problem was raised
	// on) or "all". The cleanup station reads anything else as the default and says so.
	Archive string     `json:"archive"`
	Rest    store.Rest `json:"-"`
}

// Risk is how a change's risk tier is told from the files it touches (the risk package). High is kept for the place a
// rule is enforced; these name this project's own such places, and places that never count.
type Risk struct {
	// EnforcementPoints are folders or patterns where this project enforces its rules (a policy folder, a gateway, a
	// custom guard): a change to a file there is always High risk. Patterns are gitignore-like: "src/policies/" is a
	// folder and everything in it, "app/guards/*.ts" is matched from the project's root, "*.policy.ts" against any
	// file's name.
	EnforcementPoints []string `json:"enforcement_points"`
	// NotEnforcementPoints are folders or patterns that never make a change High by themselves, such as screens that
	// only show sign-in or billing ("src/features/billing/components/"). EnforcementPoints wins where both name a file.
	NotEnforcementPoints []string   `json:"not_enforcement_points"`
	Rest                 store.Rest `json:"-"`
}

// Intake is how the Factory takes work in.
type Intake struct {
	// ClaimStaleDays is how many whole days a person's claim on a slice issue may show no activity before it holds
	// nothing: 1 to 365 (StaleDays).
	ClaimStaleDays int        `json:"claim_stale_days"`
	Rest           store.Rest `json:"-"`
}

// StaleDays is intake.claim_stale_days as it is used: from 1 to 365, else the default.
func (i Intake) StaleDays() int {
	if i.ClaimStaleDays >= 1 && i.ClaimStaleDays <= 365 {
		return i.ClaimStaleDays
	}
	return Default().Intake.ClaimStaleDays
}

// Release is what a release qualification (release qualify) runs besides the test suite.
type Release struct {
	// IntegrationCommand and PerformanceCommand are the project's integration-test and performance commands, run at the
	// release's commit; blank means none is declared, and that check is not configured.
	IntegrationCommand string     `json:"integration_command,omitzero"`
	PerformanceCommand string     `json:"performance_command,omitzero"`
	Rest               store.Rest `json:"-"`
}

// Studio is Product Studio's settings.
type Studio struct {
	// Handoff is where Product Studio hands slices to the Factory: "folder" always uses the ready folder; "auto" uses
	// GitHub when it can be used here and the ready folder otherwise. Any other value is read as "auto" (HandoffTo).
	Handoff string     `json:"handoff"`
	Rest    store.Rest `json:"-"`
}

// HandoffTo is studio.handoff as it is used: "folder", or "auto" for anything else. 0.38.1: handoff.py handoff_setting.
func (s Studio) HandoffTo() string {
	if s.Handoff == "folder" {
		return "folder"
	}
	return "auto"
}

// DefaultLanesFromTasks is intent.lanes_from_tasks when a project sets none.
const DefaultLanesFromTasks = 6

// LanesFrom is intent.lanes_from_tasks: a whole number of at least 1, else the default.
func (c *Config) LanesFrom() int {
	if c.Intent.LanesFromTasks >= 1 {
		return c.Intent.LanesFromTasks
	}
	return DefaultLanesFromTasks
}

// Default is MACH's settings before a project changes any.
func Default() *Config {
	c := &Config{Version: 1}
	c.Tickets = Tickets{Provider: "local", LocalPrefix: "LOCAL", Commands: map[string][]string{}, StateNames: map[string]string{},
		GitHub: GitHubTickets{StatusComments: true, MonitorAccounts: []jsontext.Value{}}}
	c.Models = Models{Planning: "fable", Contracts: "opus", Build: "opus", Utility: "haiku", Review: "sonnet", Verify: "sonnet", Audit: "sonnet"}
	c.Telemetry.MaxGroomedPerPass = 3 // 0.38.1: issue_rules.MAX_GROOMED_PER_PASS
	c.Review = Review{MaxLoops: 3, NitCap: 5, FixNotes: FixNotesNone, LargeChangeLines: DefaultLargeChangeLines, SecurityExceptionBy: []string{}, SecurityVeto: true,
		High:   ReviewLevel{Approvals: 3, Reviewers: 3, HumanApproval: true},
		Medium: ReviewLevel{Approvals: 2, Reviewers: 3},
		Low:    ReviewLevel{Approvals: 1, Reviewers: 1}, ExtraSeats: []ExtraSeat{}}
	c.Security.Scan.Enabled = true
	c.Intent.SmallChange.Requirements, c.Intent.SmallChange.Scenarios = 3, 4
	c.Intent.SmallChange.Questions, c.Intent.SmallChange.ChangedShippedRules = 5, 1
	c.Intent.LanesFromTasks = DefaultLanesFromTasks
	c.Plan.Size = PlanSize{Files: 40, Tasks: 15, Requirements: 20, Stop: true}
	c.Verify.ScreenEvidence, c.Verify.MaxTries = "prefer", 3
	c.Audit = Audit{Gold: 90, Silver: 70, MaxAgeDays: 30}
	c.Build = Build{UpdateFromMain: true, Suite: "checkpoints", MaxLanes: 3, RequireAudit: true, FetchMain: true}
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
	c.Factory = Factory{MaxParallel: 4, MaxParallelHigh: 3, ClaimMinutes: 90,
		Supervisor: true, AutonomyCeiling: "supervised", AllowMerge: true, MaxRisk: "High", MonitoringRequests: true, Notifications: true}
	c.Intake.ClaimStaleDays = 3 // 0.38.1: intake.py DEFAULT_CLAIM_STALE_DAYS
	c.Product.OperatorDecisions = "notify"
	c.Git.AutoCommit = true
	c.Cleanup.Archive = "none"
	c.Risk = Risk{EnforcementPoints: []string{}, NotEnforcementPoints: []string{}}
	c.Studio.Handoff = "auto" // 0.38.1: handoff.py handoff_setting
	return c
}

// Load is the project's settings: the defaults, changed by whatever .factory/config.json gives. A project with no
// settings file has the defaults. A setting of the wrong type keeps its default (Read says which); a file that is not
// JSON is an error, and MACH does not guess past it.
func Load(project string) (*Config, error) {
	c, _, err := Read(project)
	return c, err
}

// Save writes the settings back, keeping what this version does not know.
func Save(project string, c *Config) error { return store.Write(store.In(project).Config(), c) }
