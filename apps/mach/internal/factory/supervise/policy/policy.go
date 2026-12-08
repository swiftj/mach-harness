// Package policy is the Factory's machine-local authorization: who may run work unattended here, and within what
// limits.
//
// The record is .factory/local/runner.json. It is git-ignored and never leaves the machine. A fresh clone has none,
// and no record means the Factory is disabled. Everything here fails closed: a missing, unreadable, symlinked or
// malformed file; one written for another machine or another folder; one other users can write; one Git tracks: each
// reads as disabled.
//
// The record is written by a person's pull (the first time it hands work to the supervisor here) or by `factory
// start`, in one step. A person's `factory disable` writes enabled: false, and that sticks: pull never turns it back
// on.
//
// The local grant is an upper bound. The project's tracked settings (.factory/config.json, "factory") can only
// restrict it. Nothing tracked in Git can widen what this file allows.
//
// A grant recorded by MACH 0.38.x allowed Python scripts that 0.50.0 no longer has, and not the one program it runs
// now. It is never widened here: it reads as not usable, saying so, and a person enables the Factory again.
package policy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/factory/supervise/executor"
	"mach/internal/gitx"
	"mach/internal/store"
)

// Version is the record's schema_version.
const Version = 2

// Autonomy values: observe discovers, reconciles and plans; supervised also runs eligible work, stopping at every
// human gate.
var Autonomy = []string{"observe", "supervised"}

// Risks in order.
var Risks = []string{"Low", "Medium", "High"}

// RiskIndex is a tier's place in Risks; -1 for none.
func RiskIndex(r string) int { return slices.Index(Risks, r) }

// Limit is one limit's default (nil: absent means no limit of this machine's own) and its range.
type Limit struct {
	Name     string
	Default  *float64
	Min, Max float64
}

func f(v float64) *float64 { return &v }

// Limits are every limit this machine can set, in order.
var Limits = []Limit{
	{"max_parallel", nil, 1, 8},               // tickets in the line at once; absent: the project's own ceiling governs
	{"max_execution_minutes", f(120), 5, 720}, // one execution is stopped after this long
	{"max_runs_per_day", nil, 1, 500},         // executions started in any 24 hours
	{"max_budget_usd_per_run", nil, 1, 500},   // Claude's spending limit for one execution; absent: none is passed
	{"max_budget_usd_per_day", nil, 1, 5000},
	{"max_attempts", f(2), 1, 5},       // executions that end without moving a ticket, before a person is asked
	{"poll_seconds", f(300), 30, 3600}, // how often a running supervisor looks again without being woken
}

// LimitNamed is the limit called name.
func LimitNamed(name string) (Limit, bool) {
	for _, l := range Limits {
		if l.Name == name {
			return l, true
		}
	}
	return Limit{}, false
}

// MinRunBudgetUSD is the least an execution is started with: the lowest per-run limit a person can set.
const MinRunBudgetUSD = 1.0

// baseTools are the tools one execution may use without asking, before the project's own program. Everything else is
// refused and reported for a person. Extra entries are added only by a person (factory start --allow-tool).
var baseTools = []string{"Workflow", "Skill", "Agent", "Read", "Write", "Edit", "Glob", "Grep",
	"Bash(git status *)", "Bash(git log *)", "Bash(git diff *)", "Bash(git show *)"}

// DefaultTools is the tools one execution may use. Given the project, one rule more: MACH's one program there
// (`Bash(<project>/.factory/bin/mach *)`, executor.MachRule), through which every station runs. Without a project, the
// base list alone.
func DefaultTools(project string) []string {
	tools := append([]string{}, baseTools...)
	if project != "" {
		tools = append(tools, executor.MachRule(project))
	}
	return tools
}

// Record is runner.json.
type Record struct {
	SchemaVersion      int                `json:"schema_version"`
	Enabled            bool               `json:"enabled"`
	Paused             bool               `json:"paused"`
	Autonomy           string             `json:"autonomy"`
	AutoSync           bool               `json:"auto_sync"`
	AllowMerge         bool               `json:"allow_merge"`
	Persistent         bool               `json:"persistent"`
	MaxRisk            string             `json:"max_risk"`
	Limits             map[string]float64 `json:"limits"`
	AllowedTools       []string           `json:"allowed_tools"`
	ExcludedSlices     []string           `json:"excluded_slices"`
	SourceBranch       string             `json:"source_branch"`
	Claude             string             `json:"claude"`
	RunnerID           string             `json:"runner_id"`
	Machine            string             `json:"machine"`
	ProjectRoot        string             `json:"project_root"`
	EnabledBy          string             `json:"enabled_by"`
	EnabledAt          string             `json:"enabled_at"`
	MonitoringRequests *bool              `json:"monitoring_requests,omitzero"` // written only when granted
	Rest               store.Rest         `json:"-"`
}

// Limit is one limit in force; ok false when there is none (an optional limit nobody set).
func (r *Record) Limit(name string) (float64, bool) {
	v, ok := r.Limits[name]
	return v, ok
}

// Sources of a read policy.
const (
	DefaultDisabled = "default-disabled" // no record: the Factory has not been turned on here
	InvalidFile     = "invalid-file"     // a record that cannot be a grant
	LocalFile       = "local-file"       // a valid grant for this machine and folder
)

// Policy is the authorization as read, and (after Effective) as the project's settings narrow it.
type Policy struct {
	Record
	Source   string   `json:"source"`
	Problems []string `json:"problems"`
	// Outdated: a grant 0.38.x recorded, which names Python scripts and not the one program; a person enables again.
	Outdated               bool     `json:"-"`
	RestrictedByProject    []string `json:"-"`
	SecurityReviewProblems []string `json:"-"`
	Granted                bool     `json:"-"` // monitoring requests in force (Effective)
}

// Machine is what reading a policy asks of this computer; replaced in tests.
type Machine struct {
	Host func() string // the computer's name, as runner.json's machine holds it
	UID  func() int    // this user's ID; -1 where there is none
}

// System is this computer.
func System() Machine {
	return Machine{Host: func() string { h, _ := os.Hostname(); return h }, UID: os.Getuid}
}

// Path is runner.json.
func Path(project string) string { return store.In(project).Local("runner.json") }

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&fs.ModeSymlink != 0
}

// TrackedByGit reports whether a file is in Git's index or in HEAD's tree. A grant that arrived through Git is no
// grant.
func TrackedByGit(ctx context.Context, project, path string) bool {
	rel, err := filepath.Rel(project, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return false
	}
	rel = filepath.ToSlash(rel)
	g := gitx.At(project)
	return g.Has(ctx, "ls-files", "--error-unmatch", "--", rel) || g.Has(ctx, "cat-file", "-e", "HEAD:"+rel)
}

// Untrusted is why the record on disk cannot be a local grant, whatever it says; "" when nothing is wrong with where it
// came from.
func Untrusted(ctx context.Context, m Machine, project string) string {
	path, l := Path(project), store.In(project)
	if isLink(path) || isLink(l.Local()) || isLink(l.Factory()) {
		return "The policy file or its folder is a symbolic link."
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	if TrackedByGit(ctx, project, path) {
		return "The policy file is tracked by Git, so it came from the repository, not from a person on this machine. " +
			"Remove it from Git (git rm --cached .factory/local/runner.json), then enable the Factory here."
	}
	if uid := m.UID(); uid >= 0 && ownerOf(info) >= 0 && ownerOf(info) != uid {
		return "The policy file is not owned by the current user."
	}
	if info.Mode().Perm()&0o022 != 0 {
		return "The policy file can be changed by other users of this machine."
	}
	return ""
}

// OutdatedConsent is what is said of a grant MACH 0.38.x recorded: what it allowed names Python scripts that are gone.
const OutdatedConsent = "The Factory was turned on here by an earlier MACH, and the tools it was allowed then name Python scripts that " +
	"this version no longer has. MACH does not change what you allowed by itself: /mach factory start turns the Factory on again with the " +
	"tools this version runs with, and says what they allow."

// Renew carries an outdated grant over to the tools this version runs with: every rule that names a Python script goes,
// MACH's one program takes their place, and whatever else a person allowed is kept, as are the limits and every other
// choice. It is only ever a person's own step (mach install, which an upgrade runs), never the Factory's: reading a grant
// widens nothing. It reports whether the grant was renewed.
func Renew(ctx context.Context, m Machine, project string) (bool, error) {
	p := Read(ctx, m, project)
	if !p.Outdated {
		return false, nil
	}
	r := p.Record
	tools := DefaultTools(project)
	for _, t := range r.AllowedTools {
		lower := strings.ToLower(t)
		if t = strings.TrimSpace(t); t == "" || strings.Contains(lower, ".py") || strings.Contains(lower, "python") || slices.Contains(tools, t) {
			continue
		}
		tools = append(tools, t)
	}
	r.Enabled, r.AllowedTools = true, tools
	if err := Save(ctx, project, r); err != nil {
		return false, err
	}
	return true, nil
}

// RenewedConsent is what install says after Renew.
const RenewedConsent = "factory  the Factory was turned on here by an earlier MACH, and the tools it was allowed named Python scripts this " +
	"version no longer has. They are replaced by MACH's one program (.factory/bin/mach), which does the same work; the limits and " +
	"everything else you allowed are as they were. /mach factory status says what is allowed, and /mach factory disable turns it off."

// Read is the policy in force on this machine for this project folder: disabled unless everything checks out.
func Read(ctx context.Context, m Machine, project string) Policy {
	disabled := Policy{Record: Record{Autonomy: "observe"}, Source: DefaultDisabled, Problems: []string{}}
	refuse := func(problem string) Policy {
		p := disabled
		p.Source, p.Problems = InvalidFile, []string{problem}
		return p
	}
	if problem := Untrusted(ctx, m, project); problem != "" {
		return refuse(problem)
	}
	data, err := os.ReadFile(Path(project))
	if err != nil {
		if store.Missing(err) {
			return disabled
		}
		return refuse("The policy file cannot be read: " + err.Error())
	}
	var raw map[string]jsontext.Value
	if json.Unmarshal(data, &raw) != nil {
		return refuse("The policy file cannot be read: it is not a JSON object.")
	}
	if v, ok := wholeNumber(raw["schema_version"]); !ok || v != Version {
		return refuse(fmt.Sprintf("The policy file is not version %d.", Version))
	}
	if problems := validate(raw); len(problems) > 0 {
		return refuse("The policy file is not valid: " + strings.Join(problems, "; ") + ".")
	}
	var r Record
	if err := store.Unmarshal(data, &r); err != nil {
		return refuse("The policy file cannot be read: " + err.Error())
	}
	r.Limits = limitsOf(raw["limits"])
	if r.Machine != m.Host() {
		return refuse("The policy was written on another machine ('" + r.Machine + "'). Authorization does not travel: enable the Factory here.")
	}
	if filepath.Clean(r.ProjectRoot) != filepath.Clean(project) {
		return refuse("The policy was written for a different folder. Authorization does not follow a copied or moved project: enable the Factory here.")
	}
	if r.Enabled && !executor.AllowsMach(project, r.AllowedTools) {
		p := refuse(OutdatedConsent)
		p.Outdated, p.Record = true, r
		p.Enabled = false
		return p
	}
	return Policy{Record: r, Source: LocalFile, Problems: []string{}}
}

func wholeNumber(v jsontext.Value) (int, bool) {
	if v.Kind() != '0' {
		return 0, false
	}
	n, err := strconv.Atoi(string(v))
	return n, err == nil
}

func number(v jsontext.Value) (float64, bool) {
	if v.Kind() != '0' {
		return 0, false
	}
	n, err := strconv.ParseFloat(string(v), 64)
	return n, err == nil
}

func validate(raw map[string]jsontext.Value) []string {
	var problems []string
	for _, field := range []string{"enabled", "paused", "auto_sync", "allow_merge", "persistent"} {
		if k := raw[field].Kind(); k != 't' && k != 'f' {
			problems = append(problems, "'"+field+"' must be true or false")
		}
	}
	var autonomy, maxRisk string
	if json.Unmarshal(raw["autonomy"], &autonomy) != nil || !slices.Contains(Autonomy, autonomy) {
		problems = append(problems, "'autonomy' must be observe or supervised")
	}
	for _, field := range []string{"runner_id", "machine", "project_root", "source_branch", "claude", "enabled_by", "enabled_at"} {
		var s string
		if json.Unmarshal(raw[field], &s) != nil || strings.TrimSpace(s) == "" {
			problems = append(problems, "'"+field+"' is missing")
		}
	}
	if v, ok := raw["monitoring_requests"]; ok && v.Kind() != 't' && v.Kind() != 'f' {
		problems = append(problems, "'monitoring_requests' must be true or false")
	}
	if json.Unmarshal(raw["max_risk"], &maxRisk) != nil || RiskIndex(maxRisk) < 0 {
		problems = append(problems, "'max_risk' must be Low, Medium or High")
	}
	var limits map[string]jsontext.Value
	if raw["limits"].Kind() != '{' || json.Unmarshal(raw["limits"], &limits) != nil {
		problems = append(problems, "'limits' is missing")
	} else {
		for _, l := range Limits {
			value, ok := limits[l.Name]
			if (!ok || value.Kind() == 'n') && l.Default == nil {
				continue // absent or null: no limit of this machine's own
			}
			n, isNumber := number(value)
			if !isNumber || n < l.Min || n > l.Max {
				said := fmt.Sprintf("limit '%s' must be a number from %g to %g", l.Name, l.Min, l.Max)
				if l.Default == nil {
					said += ", or absent"
				}
				problems = append(problems, said)
			}
		}
		var unknown []string
		for name := range limits {
			if _, ok := LimitNamed(name); !ok {
				unknown = append(unknown, name)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			problems = append(problems, "unknown limit(s): "+strings.Join(unknown, ", "))
		}
	}
	var tools []jsontext.Value
	if raw["allowed_tools"].Kind() != '[' || json.Unmarshal(raw["allowed_tools"], &tools) != nil || len(tools) == 0 || !allStrings(tools) {
		problems = append(problems, "'allowed_tools' must be a list of tool names")
	} else {
		for _, t := range tools {
			var s string
			_ = json.Unmarshal(t, &s)
			if executor.AllowsEveryShellCommand(s) {
				problems = append(problems, "'allowed_tools' may not allow every shell command")
				break
			}
		}
	}
	var excluded []jsontext.Value
	if raw["excluded_slices"].Kind() != '[' || json.Unmarshal(raw["excluded_slices"], &excluded) != nil || !anyStrings(excluded) {
		problems = append(problems, "'excluded_slices' must be a list")
	}
	return problems
}

func allStrings(items []jsontext.Value) bool {
	for _, v := range items {
		var s string
		if json.Unmarshal(v, &s) != nil || strings.TrimSpace(s) == "" || strings.Contains(s, "\n") {
			return false
		}
	}
	return true
}

func anyStrings(items []jsontext.Value) bool {
	for _, v := range items {
		if v.Kind() != '"' {
			return false
		}
	}
	return true
}

func limitsOf(raw jsontext.Value) map[string]float64 {
	var limits map[string]jsontext.Value
	_ = json.Unmarshal(raw, &limits)
	out := map[string]float64{}
	for name, v := range limits {
		if n, ok := number(v); ok {
			out[name] = n
		}
	}
	return out
}

// Running reports whether the policy is an enabled local grant.
func (p Policy) Running() bool { return p.Enabled && p.Source == LocalFile }

// byHand is what is still possible when unattended execution is refused.
const byHand = "a person can still run that ticket by hand (/mach)"

// SecurityReviewProblems is the tracked review settings that take the security check away from unattended work. Each
// one refuses unattended execution; none changes a threshold or the manual path.
func SecurityReviewProblems(cfg *config.Config) []string {
	var problems []string
	r := cfg.Review
	if !r.SecurityVeto {
		problems = append(problems, "review.security_veto is false: a security blocker could be outvoted. Unattended execution is refused while that is so; "+byHand+".")
	}
	for _, tier := range []struct {
		name  string
		level config.ReviewLevel
	}{{"medium", r.Medium}, {"high", r.High}} {
		if tier.level.Reviewers == 1 { // exactly the value review turns into a single general seat
			problems = append(problems, fmt.Sprintf("review.%s.reviewers is 1: %s-risk tickets would be reviewed without the security seat. "+
				"Unattended execution is refused while that is so; %s.", tier.name, strings.ToUpper(tier.name[:1])+tier.name[1:], byHand))
		}
	}
	if !r.High.HumanApproval {
		problems = append(problems, "review.high.human_approval is false: High-risk tickets would merge without a person's approval. Unattended execution is refused while that is so; "+byHand+".")
	}
	if !cfg.Security.Scan.Enabled {
		problems = append(problems, "security.scan.enabled is false: no commit would be checked for a secret and no new dependency shown to the security seat. "+
			"Unattended execution is refused while that is so; "+byHand+".")
	}
	return problems
}

// Effective is the policy after the project's own restrictions: the project can narrow the local grant, never widen
// it. cfg is the project's settings as they are on disk now, so a change made after enabling is seen on the next pass.
func Effective(p Policy, cfg *config.Config) Policy {
	out := p
	out.RestrictedByProject = []string{}
	if p.Source != LocalFile {
		return out
	}
	section := cfg.Factory
	project := section.Limits()
	limits := map[string]float64{}
	for k, v := range p.Limits {
		limits[k] = v
	}
	if !section.Supervisor && p.Enabled {
		out.Enabled = false
		out.RestrictedByProject = append(out.RestrictedByProject, "factory.supervisor is false: this project does not allow unattended execution")
	}
	if section.AutonomyCeiling == "observe" {
		out.Autonomy = "observe"
		out.RestrictedByProject = append(out.RestrictedByProject, "factory.autonomy_ceiling is observe")
	}
	for _, name := range config.LimitNames {
		value, set := project[name]
		if !set {
			continue
		}
		mine, have := limits[name]
		switch {
		case !have:
			if name != "max_parallel" { // the project's own ceiling already governs the line: one number, not two
				limits[name] = value // this machine set no limit of its own, so the project's is the limit
			}
		case value < mine:
			limits[name] = value
			out.RestrictedByProject = append(out.RestrictedByProject, "factory."+name+" is "+strconv.FormatFloat(value, 'g', -1, 64))
		}
	}
	if !section.AllowMerge && p.AllowMerge {
		out.AllowMerge = false
		out.RestrictedByProject = append(out.RestrictedByProject, "factory.allow_merge is false")
	}
	if c := RiskIndex(section.MaxRisk); c >= 0 && c < RiskIndex(p.MaxRisk) {
		out.MaxRisk = section.MaxRisk
		out.RestrictedByProject = append(out.RestrictedByProject, "factory.max_risk is "+section.MaxRisk)
	}
	out.Limits = limits
	granted := p.MonitoringRequests != nil && *p.MonitoringRequests
	if granted && !section.MonitoringRequests {
		granted = false
		out.RestrictedByProject = append(out.RestrictedByProject, "factory.monitoring_requests is false: issues from monitoring accounts are not taken in unattended")
	}
	out.Granted = granted && out.Autonomy == "supervised"
	out.SecurityReviewProblems = SecurityReviewProblems(cfg)
	out.RestrictedByProject = append(out.RestrictedByProject, out.SecurityReviewProblems...)
	return out
}

// MayExecute is whether agents may be started right now under this (effective) policy, and why.
func (p Policy) MayExecute() (bool, string) {
	switch {
	case p.Source != LocalFile:
		why := "the Factory is not enabled on this machine"
		if len(p.Problems) > 0 {
			why += " (" + p.Problems[0] + ")"
		}
		return false, why
	case !p.Enabled:
		why := "the Factory is disabled"
		if len(p.RestrictedByProject) > 0 {
			why += " (" + p.RestrictedByProject[0] + ")"
		}
		return false, why
	case p.Paused:
		return false, "the Factory is paused"
	case len(p.SecurityReviewProblems) > 0:
		return false, p.SecurityReviewProblems[0]
	case p.Autonomy != "supervised":
		return false, "the Factory is in observe mode, which never starts work"
	}
	return true, "runner " + p.RunnerID + "; supervised"
}

// ---- what an execution can do on this machine, in plain words ----

// unrestrictedRE: a Bash pattern that runs one of these with any arguments runs any program: an interpreter, a shell,
// or a launcher.
var unrestrictedRE = regexp.MustCompile(`^Bash\((?:\S*/)?(python[0-9.]*|pypy[0-9.]*|node|nodejs|deno|bun|ruby|perl|php|lua|sh|bash|zsh|dash|ksh|fish|env|xargs|exec|` +
	`npx|npm|pnpm|yarn|uv|uvx|pip[0-9.]*|make|osascript|open|sudo|su|ssh|docker|podman) \*\)$`)

// machRuleRE is a rule for MACH's one program in some project (executor.MachRule), its path quoted or not.
var machRuleRE = regexp.MustCompile(`^Bash\('?/.*/\.factory/bin/mach'? \*\)$`)

// ToolsDigest is the SHA-256 of the exact allowed-tool list a person accepted (order kept), over its JSON as 0.38.1
// wrote it (json.dumps(list, ensure_ascii=False): ", " between items).
func ToolsDigest(tools []string) string {
	parts := make([]string, len(tools))
	for i, t := range tools {
		data, _ := json.Marshal(t, jsontext.EscapeForHTML(false), jsontext.EscapeForJS(false))
		parts[i] = string(data)
	}
	sum := sha256.Sum256([]byte("[" + strings.Join(parts, ", ") + "]"))
	return hex.EncodeToString(sum[:])
}

// Risk is what one execution can do on this machine, worked out from the allowed tools at this moment.
type Risk struct {
	UnrestrictedTools []string `json:"unrestricted_tools"`
	Statement         []string `json:"statement"`
	ToolsDigest       string   `json:"tools_digest"`
}

// ExecutionRisk says it.
func ExecutionRisk(tools []string) Risk {
	unrestricted := []string{}
	for _, t := range tools {
		if unrestrictedRE.MatchString(strings.TrimSpace(t)) {
			unrestricted = append(unrestricted, t)
		}
	}
	var lines []string
	if len(unrestricted) > 0 {
		lines = append(lines, "With "+strings.Join(unrestricted, ", ")+" allowed, an execution can run any program as this user, read and change this user's files "+
			"(not only this project's), and use the network.")
	} else {
		var shells []string
		for _, t := range tools {
			if strings.HasPrefix(t, "Bash(") {
				shells = append(shells, t)
			}
		}
		if len(shells) > 0 {
			lines = append(lines, "An execution can run these commands as this user: "+strings.Join(shells, ", ")+".")
			if slices.ContainsFunc(shells, func(t string) bool { return machRuleRE.MatchString(strings.TrimSpace(t)) }) {
				// The stations run the project's own commands on code the execution wrote: a program is a program.
				lines = append(lines, "Through MACH's program it also runs this project's own test, build and app-start commands, "+
					"from .factory/config.json, on code it has written, as this user.")
			}
		} else {
			lines = append(lines, "An execution can run no shell command.")
		}
	}
	lines = append(lines, "MACH's gates (tests, verification, review, merge) check what is merged, not what an execution does outside the repository while it runs.",
		"There is no operating-system sandbox: nothing but the tool list stands between an execution and this machine.")
	return Risk{UnrestrictedTools: unrestricted, Statement: lines, ToolsDigest: ToolsDigest(tools)}
}

// Request is what a person asked for when enabling.
type Request struct {
	Autonomy           string
	Limits             map[string]*float64 // nil value: asked to have none
	AllowMerge         *bool               // nil: merge as the project's settings allow
	AutoSync           bool
	Persistent         bool
	Hooks              bool
	MaxRisk            string
	ExtraTools         []string
	MonitoringRequests bool
}

// Build is the authorization for this machine and folder: supervised, merging as the project's settings allow, with no
// spending limit unless one is asked for. runnerID keeps an earlier one's identity ("" for a new one).
func Build(m Machine, project string, req Request, enabledBy, claude, sourceBranch, runnerID string, now time.Time) (Record, error) {
	limits := map[string]float64{}
	for _, l := range Limits {
		if l.Default != nil {
			limits[l.Name] = *l.Default
		}
	}
	names := make([]string, 0, len(req.Limits))
	for name := range req.Limits {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value := req.Limits[name]
		l, ok := LimitNamed(name)
		if !ok {
			all := make([]string, len(Limits))
			for i, l := range Limits {
				all[i] = l.Name
			}
			return Record{}, fmt.Errorf("'%s' is not a limit. Limits: %s.", name, strings.Join(all, ", "))
		}
		if value == nil && l.Default == nil {
			delete(limits, name)
			continue
		}
		if value == nil || math.IsNaN(*value) || *value < l.Min || *value > l.Max {
			return Record{}, fmt.Errorf("'%s' must be a number from %g to %g.", name, l.Min, l.Max)
		}
		limits[name] = *value
	}
	autonomy := req.Autonomy
	if autonomy == "" {
		autonomy = "supervised"
	}
	if req.MonitoringRequests && autonomy != "supervised" {
		return Record{}, fmt.Errorf("--monitoring-requests needs --autonomy supervised: monitoring requests are groomed and built by executions.")
	}
	tools := DefaultTools(project)
	for _, t := range req.ExtraTools {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(tools, t) {
			tools = append(tools, t)
		}
	}
	maxRisk := req.MaxRisk
	if maxRisk == "" {
		maxRisk = "High"
	}
	if runnerID == "" {
		runnerID = newUUID()
	}
	r := Record{SchemaVersion: Version, Enabled: true, Autonomy: autonomy, AutoSync: req.AutoSync, AllowMerge: req.AllowMerge == nil || *req.AllowMerge,
		Persistent: req.Persistent, MaxRisk: maxRisk, Limits: limits, AllowedTools: tools, ExcludedSlices: []string{}, SourceBranch: sourceBranch,
		Claude: claude, RunnerID: runnerID, Machine: m.Host(), ProjectRoot: project, EnabledBy: enabledBy, EnabledAt: stampZ(now)}
	if req.MonitoringRequests {
		yes := true
		r.MonitoringRequests = &yes
	}
	return r, nil
}

// Save writes the record, only this user able to read or change it, never over a file Git tracks.
func Save(ctx context.Context, project string, r Record) error {
	path := Path(project)
	if TrackedByGit(ctx, project, path) {
		return &Error{"The policy file .factory/local/runner.json is tracked by Git; nothing was written over it. " +
			"Remove it from Git (git rm --cached .factory/local/runner.json) and enable the Factory again."}
	}
	return WritePrivate(path, r)
}

// Error is a problem the caller can fix.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// WritePrivate writes a record only this user can read or change, whole or not at all, its folder private too.
func WritePrivate(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	_ = os.Chmod(filepath.Dir(path), 0o700)
	data, err := store.Marshal(v)
	if err != nil {
		return err
	}
	return store.WriteFile(path, data, 0o600)
}

// ForgetPending removes the code earlier versions left while a two-step enable waited to be confirmed. Nothing reads it.
func ForgetPending(project string) {
	path := store.In(project).Local("pending-enable.json")
	if info, err := os.Lstat(path); err == nil && (info.Mode().IsRegular() || info.Mode()&fs.ModeSymlink != 0) {
		_ = os.Remove(path)
	}
}

func stampZ(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("runner-%d", time.Now().UnixNano())
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
