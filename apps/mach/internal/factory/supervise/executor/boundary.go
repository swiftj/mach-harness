// Package executor is the Factory's execution adapter: it builds one unattended Claude Code run for a ticket, starts
// it detached behind a small wrapper (`mach factory exec`), and turns its output into facts a supervisor can act on.
//
// One execution is one `claude -p` process that launches MACH's belt workflow for one ticket. The command is fixed:
//
//	claude -p "<a fixed prompt naming the workflow, the ticket and where MACH is (Prompt)>"
//	    --output-format stream-json --verbose     structured events and a final result
//	    --restricted                              the person's own settings, plugins, agents and hooks are not loaded
//	    --strict-mcp-config                       no MCP server is loaded at all
//	    --plugin-dir <MACH, at a stable path>     the only skills, agents and workflow the run has
//	    --permission-mode default                 nothing is allowed unless it is listed
//	    --permission-prompts none                 anything that would ask is refused, never asked
//	    --tools <the built-in tools the list names>
//	    [--max-budget-usd <limit>]  --session-id <a new id>  [--add-dir ...]
//	    --disallowedTools <edits to MACH itself, the Factory's local state, MACH's records and Git's folders>
//	    --allowedTools <the list a person consented to>
//
// # What the file tools may write
//
// The run has Write and Edit. In a ticket's folder (.factory/worktrees/<ticket>/) some files are an agent's to write
// with them and the rest are MACH's records, which only `mach` writes and the gates read (review/decision.json is the
// approval the merge station takes). The table is read from the skills, their references and the agents (what an agent
// is told to write) and from the stations (what `mach` writes); Protected denies the right-hand column, one rule each
// (ticketRecords), and nothing in the left-hand one. A deny rule wins over any allow rule.
//
//	an agent writes, with the file tools            | only mach writes
//	------------------------------------------------+-----------------------------------------------------------------
//	repo/** and lanes/<L>/repo/**, the working      | repo/.git, lanes/<L>/repo/.git (a working copy's Git folder or
//	  copies (code, tests, contracts, the slice     |   its pointer to one), lanes/join/**
//	  spec in <specs_dir>, a proposed ADR)          |
//	intent.md (intent skill)                        | cell.json, lifecycle.jsonl, rounds.json, claim.json,
//	plan.md (contract engineer; mach writes its     |   displaced.json, takeover.json, takeovers.jsonl, *.lock
//	  skeleton and ticks tasks)                     | spec.json, spec.md, principles.json, policies/**, adrs/**,
//	entry-points-draft.md (builder)                 |   amendments/**, plan-brief.md, plan-history/**
//	verify-records.json (verifier, for `verify      | build.json, build-report.json, build-brief.md, build-suite.log,
//	  record --from`)                               |   entry-points.md, resolve-main-guidance.md,
//	evidence/checks/<ID>/driver.sh, run.json and    |   person-guidance-<n>.md, review-findings-<n>.md
//	  any other file of the verifier's under        | lanes/<L>/lane.json, lanes/*.lock
//	  evidence/ but the names on the right          | verify-start.json, evidence/results.json, evidence/summary.json,
//	review/<round>/findings-<seat>.json (a          |   evidence/findings.md, evidence/*.log, evidence/previous-*/**,
//	  reviewer, for `review submit`)                |   evidence/mocks/**, evidence/checks/<ID>/{run.log, app.log,
//	                                                |   tests.log, observed.txt, exit-codes.json}
//	                                                | review/decision.json, review/merge-*.md, and in each round's
//	                                                |   folder packet.json, diff.patch, delta.patch, votes/**,
//	                                                |   decision.json, findings.md, ratings.json, person-findings.md
//
// Outside a ticket's folder no agent is told to write anything of MACH's or Git's, and the file tools are denied: the
// project's .git (its hooks and config run the next time anyone runs Git), .factory/config.json (it names the test,
// build and app-start commands the stations run: they change only through mach, as `build set-commands` and `verify
// save-run` change them, with their own checks), .factory/intake/** (the ledger that says which ticket an execution is for), .factory/audit-report.json
// and audit-due.json (the readiness gate), .factory/inbox/** and .factory/tickets/** (the tickets as taken in),
// .factory/local/** (MACH's machine-local state and the plugin the run loads), .factory/bin/** (the program the run is
// allowed to run) and .claude/**. Files `mach verify do` and `capture` write under evidence/checks/<ID>/ are written by
// the program the run runs, not by the file tools, so these rules do not reach them. A second layer only: the stations
// check what they read.
//
// Nothing here ever passes a flag that skips permission checks. The run gets a minimal environment (Environment): it
// signs in with the person's own Claude Code login, and no API key, token or other credential reaches it.
//
// The wrapper exists so that an execution outlives the supervisor that started it and still leaves a record: it writes
// started.json when the process is running and result.json when it ends. Where the ticket stands afterwards is never
// taken from this output; it is read from the ticket's own records.
package executor

import (
	"encoding/json/v2"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mach/internal/proc"
	"mach/internal/store"
	"mach/internal/work"
)

var (
	ticketIDRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$`)
	executionIDRE = regexp.MustCompile(`^x[0-9a-f]{12}$`)
	toolNameRE    = regexp.MustCompile(`^[A-Z][A-Za-z]*$`)
	credentialRE  = regexp.MustCompile(`(?i)KEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL|AUTH|COOKIE`)
)

// Workflow is the belt as the run's plugin names it: MACH is always loaded as the plugin named mach.
const Workflow = "mach:belt"

// ExecutionEnv carries the execution's own ID to the commands the run starts, so the stations can stamp their
// lifecycle records with it and scope themselves to its one ticket. An identifier, never a credential.
const ExecutionEnv = "MACH_EXECUTION_ID"

// Grace is how long Claude Code has to end once the wrapper asks it to.
const Grace = 20 // seconds

// passedEnv is what the run inherits from the supervisor's environment, and nothing else. CLAUDE_CONFIG_DIR is a folder,
// needed to find the person's login. The last four say which certificate authorities to trust: where a company's
// network reads its own traffic, Claude Code reaches nothing without them and tries again until it is stopped.
var passedEnv = []string{"HOME", "USER", "LOGNAME", "PATH", "LANG", "LC_ALL", "LC_CTYPE", "TMPDIR", "SHELL", "TERM", "CLAUDE_CONFIG_DIR",
	"NODE_EXTRA_CA_CERTS", "NODE_USE_SYSTEM_CA", "SSL_CERT_FILE", "SSL_CERT_DIR"}

// proxyEnv is passed only without a user:password part.
var proxyEnv = []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"}

// reachRE is the names of variables Claude Code may read to reach its models: which service to ask and where, the
// network between, and what to trust.
var reachRE = regexp.MustCompile(`^(ANTHROPIC_|AWS_|CLAUDE_CODE_USE_|CLOUD_ML_|NODE_|SSL_)|PROXY|CA_CERT|CA_BUNDLE`)

// LeftOut is the names, never the values, of the variables set in environ that Claude Code may read to reach its
// models and that Environment does not pass on, in order. It is what to look at when Claude Code answers in a
// person's shell and not in a run.
func LeftOut(environ []string) []string {
	passed := map[string]bool{}
	for _, kv := range Environment(environ) {
		name, _, _ := strings.Cut(kv, "=")
		passed[name] = true
	}
	var names []string
	for _, kv := range environ {
		if name, value, ok := strings.Cut(kv, "="); ok && value != "" && !passed[name] && reachRE.MatchString(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// RequiredFlags are the flags the boundary depends on. A Claude Code whose --help lacks any of them cannot run an
// execution.
var RequiredFlags = []string{"--restricted", "--strict-mcp-config", "--plugin-dir", "--permission-mode", "--permission-prompts", "--tools",
	"--allowedTools", "--disallowedTools", "--add-dir", "--max-budget-usd", "--session-id", "--output-format"}

// ValidExecutionID reports whether id is an execution's ID ("x" and 12 hex digits).
func ValidExecutionID(id string) bool { return executionIDRE.MatchString(id) }

// ValidTicketID reports whether id can be put in a run's prompt.
func ValidTicketID(id string) bool { return ticketIDRE.MatchString(id) }

// Folder is an execution's own folder, .factory/local/executions/<id>.
func Folder(project, id string) (string, error) {
	if !ValidExecutionID(id) {
		return "", errors.New("'" + id + "' is not an execution ID")
	}
	return store.In(project).Local("executions", id), nil
}

// PlaceFor is where an execution's belt run finds MACH: the project's folder, its program by its absolute path (the one
// the execution's MachRule allows) and the execution's own holder, the one `where` would answer inside it.
func PlaceFor(project, executionID string) work.Place {
	return work.Place{Project: project, Mach: MachProgram(project), Holder: work.ExecutionHolder(executionID)}
}

// plainPathRE is a path the belt workflow puts on a command line (belt.js cleanPlace): absolute, and only characters a
// shell reads as they are or inside single quotes.
var (
	plainPathRE = regexp.MustCompile(`^/[A-Za-z0-9 _.,@+=:~/-]{1,1000}$`)
	holderRE    = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
)

func plainPath(p string) bool {
	return plainPathRE.MatchString(p) && !slices.Contains(strings.Split(p, "/"), ".") && !slices.Contains(strings.Split(p, "/"), "..")
}

// Prompt is the whole instruction given to the unattended run. It contains ticket IDs, the place the belt starts from
// (PlaceFor) and nothing a product manager or a ticket wrote.
//
// The place is not optional. Without it the belt asks an agent to run `pwd` and then `.factory/bin/mach where`, a
// relative command no rule of an execution allows, and the run stops before its first step. So a project folder the
// belt would not put on a command line is refused here, before anything is started.
func Prompt(workflow string, tickets []string, until string, place work.Place) (string, error) {
	for _, t := range tickets {
		if !ValidTicketID(t) {
			return "", errors.New("'" + t + "' is not a usable ticket ID")
		}
	}
	if !plainPath(place.Project) || !plainPath(place.Mach) || !strings.HasSuffix(place.Mach, "/mach") {
		return "", errors.New("the project's folder, " + place.Project + ", has a character the belt workflow does not put on a command line " +
			"(it takes letters, digits, spaces and _ . , @ + = : ~ / -), so an execution could not find MACH there. Move the project to a folder " +
			"whose path has only those, or run its tickets in Claude Code with /mach")
	}
	if !holderRE.MatchString(place.Holder) { // belt.js cleanHolder
		return "", errors.New("the execution has no usable holder")
	}
	// The place's three fields as work.Place names them, beside the tickets.
	args := struct {
		Tickets []string `json:"tickets"`
		Until   string   `json:"until,omitzero"`
		Project string   `json:"project"`
		Mach    string   `json:"mach"`
		Holder  string   `json:"holder"`
	}{tickets, until, place.Project, place.Mach, place.Holder}
	data, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	return "Run the workflow named " + workflow + " with args " + string(data) + ". Use the Workflow tool. " +
		"When it has finished, reply with only the JSON it returned. If you are refused, say so and stop.", nil
}

// BuiltinTools is the built-in tools a run is given: exactly those the consented list names ("Bash(git log *)" names
// Bash). Restricted mode removes every other built-in tool, so nothing outside the list even exists in the run.
func BuiltinTools(tools []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range tools {
		name, _, _ := strings.Cut(strings.TrimSpace(t), "(")
		if toolNameRE.MatchString(name) && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// ticketRecords is the right-hand column of the package comment's table: in a ticket's folder, what only mach writes.
// Each is a pattern relative to the ticket's folder, as Claude Code reads a permission rule's path (gitignore patterns:
// `*` is one path segment or part of one, `**` any number of segments).
var ticketRecords = []string{
	"repo/.git", "repo/.git/**", "lanes/*/repo/.git", "lanes/*/repo/.git/**", "lanes/join/**",
	"cell.json", "lifecycle.jsonl", "rounds.json", "claim.json", "displaced.json", "takeover.json", "takeovers.jsonl", "*.lock",
	"spec.json", "spec.md", "principles.json", "policies/**", "adrs/**", "amendments/**", "plan-brief.md", "plan-history/**",
	"build.json", "build-report.json", "build-brief.md", "build-suite.log", "entry-points.md", "resolve-main-guidance.md",
	"person-guidance-*.md", "review-findings-*.md",
	"lanes/*/lane.json", "lanes/*.lock",
	"verify-start.json", "evidence/results.json", "evidence/summary.json", "evidence/findings.md", "evidence/*.log", "evidence/*.lock",
	"evidence/previous-*/**", "evidence/mocks/**", "evidence/checks/*/run.log", "evidence/checks/*/app.log", "evidence/checks/*/tests.log",
	"evidence/checks/*/observed.txt", "evidence/checks/*/exit-codes.json",
	"review/decision.json", "review/*.lock", "review/merge-*.md", "review/*/packet.json", "review/*/diff.patch", "review/*/delta.patch",
	"review/*/votes/**", "review/*/decision.json", "review/*/findings.md", "review/*/ratings.json", "review/*/person-findings.md", "review/*/*.lock",
}

// projectRecords is what the file tools may not edit in the project outside a ticket's folder, relative to the project:
// Git's folder, and MACH's records no agent is told to write.
var projectRecords = []string{".git", ".git/**", ".factory/config.json", ".factory/intake/**", ".factory/audit-report.json",
	".factory/audit-due.json", ".factory/inbox/**", ".factory/tickets/**"}

// Protected is the edits no run may make with the file tools, whatever the allow list says: MACH's own files, the
// Factory's machine-local state, the folder that holds mach itself, MACH's records and Git's folders (the package
// comment's table). The program's folder matters because a run is allowed to run .factory/bin/mach: a run that could
// write there could replace the program and then run its replacement. A second layer only.
func Protected(project, pluginDir string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(path string) {
		rule := "Edit(/" + filepath.ToSlash(path) + ")"
		if !seen[rule] {
			seen[rule] = true
			out = append(out, rule)
		}
	}
	for _, p := range []string{pluginDir, store.In(project).Local(), store.In(project).Bin(), filepath.Join(project, ".claude")} {
		add(p + "/**")
	}
	for _, p := range projectRecords {
		add(project + "/" + p)
	}
	tickets := store.In(project).Tickets() + "/*/"
	for _, p := range ticketRecords {
		add(tickets + p)
	}
	return out
}

// BoundaryFlags is everything that makes the allow list a real boundary. Shared with the check that Claude Code can
// run here, so what is checked is what is run.
func BoundaryFlags(pluginDir string, tools, addDirs, denied []string) []string {
	flags := []string{"--restricted", "--strict-mcp-config", "--plugin-dir", pluginDir,
		"--permission-mode", "default", "--permission-prompts", "none", "--tools", strings.Join(BuiltinTools(tools), ",")}
	for _, d := range addDirs {
		flags = append(flags, "--add-dir", d)
	}
	if len(denied) > 0 {
		flags = append(append(flags, "--disallowedTools"), denied...)
	}
	return flags
}

// AllowsEveryShellCommand reports whether a tool rule would let any shell command run.
func AllowsEveryShellCommand(tool string) bool {
	t := strings.TrimSpace(tool)
	return t == "Bash" || t == "Bash(*)" || t == "*" || strings.Contains(tool, "dangerously")
}

// Command is one execution's argv. budget nil: no spending limit was set on this machine or in the project, so Claude
// is given none.
func Command(claude, workflow string, tickets []string, until string, place work.Place, tools []string, budget *float64, sessionID string, b Boundary) ([]string, error) {
	for _, t := range tools {
		if AllowsEveryShellCommand(t) {
			return nil, errors.New("the tool list may not allow every shell command")
		}
	}
	if !filepath.IsAbs(b.PluginDir) {
		return nil, errors.New("the MACH plugin folder must be an absolute path")
	}
	prompt, err := Prompt(workflow, tickets, until, place)
	if err != nil {
		return nil, err
	}
	argv := []string{claude, "-p", prompt, "--output-format", "stream-json", "--verbose"}
	argv = append(argv, BoundaryFlags(b.PluginDir, tools, b.AddDirs, b.Denied)...)
	if budget != nil {
		argv = append(argv, "--max-budget-usd", strconv.FormatFloat(*budget, 'g', -1, 64))
	}
	// --allowedTools stays last: it takes every word after it, and it is exactly the tool list in the authorization.
	argv = append(argv, "--session-id", sessionID, "--allowedTools")
	return append(argv, tools...), nil
}

// AllowedToolsOf is the allowed tools in an execution's command: every word after --allowedTools.
func AllowedToolsOf(argv []string) []string {
	for i, w := range argv {
		if w == "--allowedTools" {
			return append([]string{}, argv[i+1:]...)
		}
	}
	return nil
}

// Environment is the run's whole environment, from environ ("NAME=value"): what it needs to find its programs and the
// person's own login, and nothing that carries a credential.
func Environment(environ []string) []string {
	have := map[string]string{}
	for _, kv := range environ {
		if name, value, ok := strings.Cut(kv, "="); ok {
			have[name] = value
		}
	}
	var env []string
	add := func(name, value string) {
		if !credentialRE.MatchString(name) {
			env = append(env, name+"="+value)
		}
	}
	for _, name := range passedEnv {
		if v := have[name]; v != "" {
			add(name, v)
		}
	}
	for _, name := range proxyEnv {
		if v := have[name]; v != "" && !strings.Contains(v, "@") {
			add(name, v)
		}
	}
	add("CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS", "0") // wait for the workflow however long it runs
	add("GIT_TERMINAL_PROMPT", "0")                  // a Git command that wants a password fails instead of hanging
	return env
}

// MachProgram is the one program an execution may run: <project>/.factory/bin/mach.
func MachProgram(project string) string { return work.MachProgram(project) }

// MachRule is the allowed-tool rule that lets an execution run MACH: `Bash(<project>/.factory/bin/mach *)`, the
// program's path written as a shell is given it (quoted only when it needs to be), so the rule's prefix is exactly that
// command.
func MachRule(project string) string { return "Bash(" + proc.Quote(MachProgram(project)) + " *)" }

var bashRuleRE = regexp.MustCompile(`^Bash\((.+) \*\)$`)

// RuleAllows reports whether one `Bash(<prefix> *)` rule lets this command line run: the prefix alone, or followed by
// a space.
func RuleAllows(rule, commandLine string) bool {
	m := bashRuleRE.FindStringSubmatch(strings.TrimSpace(rule))
	return m != nil && (commandLine == m[1] || strings.HasPrefix(commandLine, m[1]+" "))
}

// AllowsMach reports whether a tool list lets an execution run every command of MACH's one program in this project.
func AllowsMach(project string, tools []string) bool {
	for _, t := range tools {
		if strings.TrimSpace(t) == MachRule(project) {
			return true
		}
	}
	return false
}
