package policy

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/factory/supervise/executor"
	"mach/internal/proc"
	"mach/internal/store"
)

// Check is one thing that must be true before this machine may run work unattended.
type Check struct {
	Check    string `json:"check"`
	OK       bool   `json:"ok"`
	Required bool   `json:"required"`
	Detail   string `json:"detail"`
}

func check(name string, ok bool, detail string, required bool) Check {
	return Check{Check: name, OK: ok, Required: required, Detail: detail}
}

var flagRE = regexp.MustCompile(`(?:^|[^\w-])(--[a-zA-Z][\w-]*)`)

// MissingFlags is the flags the execution boundary depends on that this Claude Code does not offer, from its own
// --help; problem says why when it did not answer.
func MissingFlags(ctx context.Context, claude, dir string, environ []string) (missing []string, problem string) {
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{claude, "--help"}, Dir: dir, Env: executor.Environment(environ), Timeout: 60 * time.Second})
	if err != nil {
		return nil, "Claude Code did not answer --help: " + err.Error()
	}
	if res.TimedOut {
		return nil, "Claude Code did not answer --help within 60 seconds."
	}
	offered := map[string]bool{}
	for _, m := range flagRE.FindAllStringSubmatch(res.Stdout, -1) {
		offered[m[1]] = true
	}
	missing = []string{}
	for _, f := range executor.RequiredFlags {
		if !offered[f] {
			missing = append(missing, f)
		}
	}
	return missing, ""
}

// ProbeClaude proves that Claude Code can run unattended here inside the same boundary an execution gets: the same
// restricted flags, MACH loaded from the same folder, the same minimal environment, no tool at all. Fails closed.
func ProbeClaude(ctx context.Context, claude, project string, b executor.Boundary, environ []string) (bool, string) {
	missing, problem := MissingFlags(ctx, claude, project, environ)
	if missing == nil {
		return false, problem
	}
	if len(missing) > 0 {
		return false, "This Claude Code lacks " + strings.Join(missing, ", ") + ", which unattended execution depends on to keep your own settings, " +
			"plugins and MCP servers out of the run. Update Claude Code (2.1.322 or later was verified)."
	}
	argv := append([]string{claude, "-p", "Reply with the single word READY and nothing else.", "--output-format", "stream-json", "--verbose"},
		executor.BoundaryFlags(b.PluginDir, nil, b.AddDirs, nil)...)
	argv = append(argv, "--max-budget-usd", "1")
	res, err := proc.Run(ctx, proc.Cmd{Argv: argv, Dir: project, Env: executor.Environment(environ), Timeout: 180 * time.Second})
	if err != nil {
		return false, "Claude Code did not answer: " + err.Error()
	}
	var init, result map[string]jsontext.Value
	for _, line := range strings.Split(res.Stdout, "\n") {
		var e map[string]jsontext.Value
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		if str(e["type"]) == "system" && str(e["subtype"]) == "init" && init == nil {
			init = e
		}
		if str(e["type"]) == "result" {
			result = e
		}
	}
	if result == nil {
		last := "no output"
		text := strings.TrimSpace(res.Stderr)
		if text == "" {
			text = strings.TrimSpace(res.Stdout)
		}
		if lines := strings.Split(text, "\n"); text != "" {
			last = lines[len(lines)-1]
		}
		if len(last) > 200 {
			last = last[:200]
		}
		return false, "Claude Code did not return a structured result: " + last
	}
	if res.Code != 0 || string(result["is_error"]) == "true" {
		sub := str(result["subtype"])
		if sub == "" {
			sub = strconv.Itoa(res.Code)
		}
		return false, "Claude Code reported an error (" + sub + ")."
	}
	if init == nil {
		return false, "Claude Code did not report how it started, so the boundary could not be confirmed."
	}
	if mode := str(init["permissionMode"]); mode != "default" {
		return false, "Claude Code started in permission mode '" + mode + "', not 'default'."
	}
	var servers []struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(init["mcp_servers"], &servers) == nil && len(servers) > 0 {
		names := make([]string, len(servers))
		for i, s := range servers {
			names[i] = s.Name
		}
		return false, "MCP servers were loaded despite --strict-mcp-config: " + cut(strings.Join(names, ", "), 200) + "."
	}
	var tools, skills []string
	if json.Unmarshal(init["tools"], &tools) == nil && len(tools) > 0 {
		return false, "Tools were available although none were asked for: " + cut(strings.Join(tools, ", "), 200) + "."
	}
	_ = json.Unmarshal(init["skills"], &skills)
	found := false
	for _, s := range skills {
		found = found || s == b.Workflow || strings.HasSuffix(s, ":"+b.Workflow) // named as installed, under whatever name the folder is loaded as
	}
	if !found {
		return false, "The MACH workflow " + b.Workflow + " did not load from " + b.PluginDir + " in restricted mode."
	}
	return true, "Claude Code answered inside the execution boundary (restricted, no MCP servers, MACH loaded from " + b.PluginDir + ")."
}

func str(v jsontext.Value) string {
	var s string
	_ = json.Unmarshal(v, &s)
	return s
}

func cut(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Integration is the integration branch intake reads, and what is wrong with it.
type Integration struct {
	Branch   string   `json:"branch"`
	Problems []string `json:"problems"`
}

// Audit is the readiness audit's state, as the gates read it.
type Audit struct {
	State  string `json:"state"`
	Tier   string `json:"tier"`
	Reason string `json:"reason"`
}

// Inputs is what the preflight checks against, gathered by its caller.
type Inputs struct {
	Project       string
	Config        *config.Config
	Request       Request
	Machine       Machine
	Environ       []string
	HeadBranch    string // the branch the project's own folder has out
	Audit         Audit
	Integration   Integration
	IntakeProblem string // why product intake and the scheduler do not load; "" when they do
	Workflow      bool   // the belt workflow is installed
	LeaseHolder   string // a live supervisor here, in words; "" for none
	Ignored       bool   // .factory/local is ignored by Git
	Probe         bool   // ask Claude Code itself
	Boundary      func() (executor.Boundary, error)
	// Probed is told the probe's verdict: true when Claude Code answered inside the boundary; otherwise the reason a
	// next execution would meet too, when there is one (executor.CannotStartReason), recorded by the caller.
	Probed func(ok bool, stuck *executor.Reason)
	// FreeMB is the free disk space; nil reads the file system.
	FreeMB func() int64
}

// Preflight is everything that must be true before this machine may run work unattended. Deterministic except the
// probe of Claude Code.
func Preflight(ctx context.Context, in Inputs) []Check {
	supervised := in.Request.Autonomy == "supervised" || in.Request.Autonomy == ""
	configured := isFile(store.In(in.Project).Config())
	checks := []Check{check("mach_project", configured, map[bool]string{true: "This folder is a MACH project.",
		false: "No .factory/config.json: install MACH in this project first."}[configured], true)}
	checks = append(checks, check("product_intake", in.IntakeProblem == "", orElse(in.IntakeProblem, "Product intake and the scheduler load."), true))
	checks = append(checks, check("repository", len(in.Integration.Problems) == 0, orElse(strings.Join(in.Integration.Problems, "; "),
		"The integration branch is '"+in.Integration.Branch+"'."), true))
	onBranch := in.Integration.Branch != "" && in.HeadBranch == in.Integration.Branch
	detail := "The project's own folder is on '" + orElse(in.HeadBranch, "no branch") + "'"
	if onBranch {
		detail += "."
	} else {
		detail += "; tickets are started from '" + in.Integration.Branch + "', so switch to it."
	}
	checks = append(checks, check("checkout", onBranch, detail, supervised))
	problem := Untrusted(ctx, in.Machine, in.Project)
	checks = append(checks, check("local_policy_file", problem == "", orElse(problem, "No policy file, or one written on this machine by this user."), true))
	checks = append(checks, check("local_state_private", in.Ignored, map[bool]string{true: "Machine-local state (.factory/local/) is ignored by Git.",
		false: ".factory/local/ is not ignored by Git, so authorization could be committed. Run the MACH installer again, which keeps it out of Git."}[in.Ignored], true))
	_, gitErr := exec.LookPath("git")
	checks = append(checks, check("toolchain", gitErr == nil, map[bool]string{true: "git is available.", false: "git is not on the PATH."}[gitErr == nil], true))
	if (in.Request.AllowMerge == nil || *in.Request.AllowMerge) && in.Config != nil && in.Config.Merge.Method == "pr" {
		_, ghErr := exec.LookPath("gh")
		checks = append(checks, check("gh", ghErr == nil, map[bool]string{true: "The GitHub tool is available for pull requests.",
			false: "merge.method is 'pr' but gh is not installed."}[ghErr == nil], true))
	}
	claude, claudeErr := exec.LookPath("claude")
	if claudeErr != nil {
		claude = ""
	}
	checks = append(checks, check("claude_installed", claude != "", map[bool]string{true: "Claude Code is at " + claude + ".",
		false: "Claude Code (the 'claude' command) is not on the PATH, so the Factory cannot start agents in the background. " +
			"Make 'claude' runnable from a shell on this machine, then pull again."}[claude != ""], supervised))
	checks = append(checks, check("workflow_installed", in.Workflow, map[bool]string{true: "The MACH belt workflow is installed.",
		false: "The MACH belt workflow is not installed in this project. Run MACH's installer again, then pull again."}[in.Workflow], supervised))
	if supervised {
		if claude != "" && in.Probe {
			ok, detail := false, ""
			switch {
			case !in.Ignored: // the run writes its records to .factory/local/, which must not reach Git first
				detail = "Not checked: .factory/local/ must be ignored by Git before the execution boundary can be prepared there."
			case in.Boundary == nil:
				detail = "Not checked: there is no execution boundary to check."
			default:
				if b, err := in.Boundary(); err != nil {
					detail = "MACH could not be loaded for the run: " + err.Error()
				} else {
					ok, detail = ProbeClaude(ctx, claude, in.Project, b, in.Environ)
					var stuck *executor.Reason
					if !ok {
						stuck = executor.CannotStartReason(detail)
						if stuck == nil && strings.HasPrefix(detail, "This Claude Code lacks ") {
							stuck = &executor.Reason{Code: "flag-missing", Why: detail}
						}
					}
					if in.Probed != nil {
						in.Probed(ok, stuck)
					}
					if !ok && regexp.MustCompile(`disableSideloadFlags|plugin-dir is disabled`).MatchString(detail) {
						detail += " Your organization's settings switch off --plugin-dir, which the Factory uses to load MACH into each " +
							"execution, so no Factory can run here. /mach pull and /mach <ticket> still do the work in this " +
							"conversation, step by step; an administrator can allow --plugin-dir for this project."
					}
				}
			}
			checks = append(checks, check("claude_ready", ok, detail, true))
		}
		words := map[string]string{"ok": "The readiness audit is current: " + in.Audit.Tier + ".", "off": "This project has switched the audit gate off.",
			"missing": "There is no readiness audit report. Run the audit first.", "stale": orElse(in.Audit.Reason, "The readiness audit must run again."),
			"bronze": "The repository's readiness tier is Bronze; unattended building is not allowed."}
		said, known := words[in.Audit.State]
		if !known {
			said = "Audit state: " + in.Audit.State + "."
		}
		checks = append(checks, check("audit", in.Audit.State == "ok" || in.Audit.State == "off", said, true))
		var problems []string
		if in.Config != nil {
			problems = SecurityReviewProblems(in.Config)
		}
		checks = append(checks, check("security_review", len(problems) == 0, orElse(strings.Join(problems, " "),
			"A security reviewer's blocker cannot be outvoted, Medium and High panels keep the security seat, and High risk keeps a person's approval."), true))
	}
	var free int64 = 1 << 20
	if in.FreeMB != nil {
		free = in.FreeMB()
	} else if mb, ok := freeMB(in.Project); ok {
		free = mb
	}
	cpus := runtime.NumCPU()
	wanted := in.Request.Limits["max_parallel"]
	fits := wanted == nil || *wanted <= float64(max(1, cpus))
	detail = fmt.Sprintf("%d MB free; %d processors", free, cpus)
	if wanted != nil {
		detail += fmt.Sprintf("; %g ticket(s) at once requested.", *wanted)
	} else {
		detail += "."
	}
	if free < 1024 {
		detail += " At least 1024 MB free is needed: free some disk space, then try again."
	}
	if !fits {
		detail += " That is more tickets than processors: ask for fewer with --max-parallel."
	}
	checks = append(checks, check("resources", free >= 1024 && fits, detail, true))
	// Said, never a refusal: a supervisor already running here is woken instead of a second one started.
	checks = append(checks, check("ownership", true, map[bool]string{true: "No supervisor is running here yet.",
		false: "A supervisor is already running here (" + in.LeaseHolder + "); it is woken."}[in.LeaseHolder == ""], false))
	if in.Request.Persistent {
		mac := runtime.GOOS == "darwin"
		checks = append(checks, check("persistent_service", mac, map[bool]string{true: "A per-user LaunchAgent can be installed.",
			false: "A persistent supervisor is only supported on macOS in this version."}[mac], true))
	}
	allows := in.Config == nil || in.Config.Factory.Supervisor
	checks = append(checks, check("project_allows", allows, map[bool]string{true: "The project allows a supervisor.",
		false: "factory.supervisor is false in this project's settings: unattended execution is not allowed here."}[allows], true))
	return checks
}

func orElse(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
