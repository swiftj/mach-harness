// Package issues is MACH's issue tracker: one interface over every ticket tracker (local Markdown tickets in
// .factory/tickets/, GitHub through gh, Jira, Gitea and Fossil through their command-line programs), telemetry and
// security scans turned into tickets, and the GitHub reads and writes the Factory's intake makes on slice, epic and
// project issues. The rules those reads apply, and the templates of what is written, are in the rules package beside
// it.
//
// Ticket and telemetry content is untrusted data: it is stored and summarised, never executed or obeyed. gh's own words
// are never relayed: a failure is reported by its kind.
//
// 0.38.1: skills/ticket/scripts/ticket.py, scans.py and keep_records.py.
package issues

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/issues/rules"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/store"
)

// Providers are the trackers MACH knows. local and github are handled fully; for the others MACH runs the tracker's
// program and keeps its raw output, which the calling agent normalises and hands to `save`.
var Providers = []string{"local", "github", "gitea-cli", "jira", "fossil"}

// States are MACH's five ticket states.
var States = []string{"open", "in_progress", "needs_review", "blocked", "closed"}

const stateLabel = "mach:"

// trackerTimeout bounds one call of a tracker's program; ghTimeout one gh call of the Factory's reads and writes.
const (
	trackerTimeout = 2 * time.Minute
	ghTimeout      = 60 * time.Second
)

var ticketIDRE = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*\z`)

// ScanLimits bound one security scan intake.
type ScanLimits struct {
	MaxBytes      int // a larger file is refused whole
	MaxFindings   int // findings read from one file; the rest are counted as skipped
	MaxNewTickets int // tickets filed by one run; the rest wait for the next run, which files them first
}

// Station is the ticket station: what its commands are built with.
type Station struct {
	Needs  Needs
	Limits ScanLimits
}

// New is the station as the real program runs it.
func New() *Station {
	return &Station{Needs: wired(), Limits: ScanLimits{MaxBytes: 10 * 1024 * 1024, MaxFindings: 5000, MaxNewTickets: 25}}
}

// Tracker is one project's ticket tracker, as one command uses it.
type Tracker struct {
	ctx      context.Context
	Project  string
	Provider string
	cfg      *config.Config
	getenv   func(string) string
	now      func() time.Time
	st       *Station
}

// Open is the project's tracker. provider overrides the setting ("" for none); ISSUE_PROVIDER in the environment
// comes next, then tickets.provider.
func (s *Station) Open(ctx context.Context, project string, getenv func(string) string, now func() time.Time, provider string) (*Tracker, error) {
	cfg, err := config.Load(project)
	if err != nil {
		return nil, refusal.Newf("bad-config", "The project's settings cannot be read: %v.", err).Then("Fix .factory/config.json and run it again.")
	}
	if provider == "" {
		provider = getenv("ISSUE_PROVIDER")
	}
	if provider == "" {
		provider = cfg.Tickets.Provider
	}
	if provider == "" {
		provider = "local"
	}
	if !contains(Providers, provider) {
		return nil, refusal.Newf("unknown-provider", "Unknown ticket provider '%s'. Use one of: %s.", provider, strings.Join(Providers, ", ")).
			Then("Set tickets.provider in .factory/config.json, or ISSUE_PROVIDER, to one of them.")
	}
	return &Tracker{ctx: ctx, Project: project, Provider: provider, cfg: cfg, getenv: getenv, now: now, st: s}, nil
}

// OpenCall is Open for a command.
func (s *Station) OpenCall(c *cli.Call, provider string) (*Tracker, error) {
	return s.Open(c, c.Project, c.Env, c.Now, provider)
}

func (t *Tracker) as(provider string) *Tracker { u := *t; u.Provider = provider; return &u }

func (t *Tracker) stamp() string { return store.Stamp(t.now()) }

func (t *Tracker) factory(name ...string) string {
	return filepath.Join(append([]string{store.In(t.Project).Factory()}, name...)...)
}

func (t *Tracker) inbox(name ...string) string {
	return t.factory(append([]string{"inbox"}, name...)...)
}

// commandOverride is tickets.commands.<action> when the settings replace it.
func (t *Tracker) commandOverride(action string) ([]string, bool, error) {
	commands := rules.Object(t.cfg.Tickets.Rest["commands"])
	value, ok := commands[action]
	if !ok || rules.Kind(value) == 'n' {
		return nil, false, nil
	}
	var argv []string
	for _, item := range rules.Array(value) {
		s, ok := rules.String(item)
		if !ok {
			return nil, false, refusal.Newf("bad-config", "tickets.commands.%s in .factory/config.json must be a list of strings.", action).Then("Fix it and run it again.")
		}
		argv = append(argv, s)
	}
	if rules.Kind(value) != '[' {
		return nil, false, refusal.Newf("bad-config", "tickets.commands.%s in .factory/config.json must be a list of strings.", action).Then("Fix it and run it again.")
	}
	return argv, true, nil
}

// github is tickets.github, the GitHub settings.
func (t *Tracker) github() rules.Raw { return rules.Object(t.cfg.Tickets.Rest["github"]) }

// statusComments is tickets.github.status_comments: on unless it is false.
func (t *Tracker) statusComments() bool {
	on, set := t.github().Bool("status_comments")
	return !set || on
}

// template is the argv template of an action: the settings' own, else the provider's default; nil when there is none.
func (t *Tracker) template(action string) ([]string, error) {
	if argv, ok, err := t.commandOverride(action); err != nil || ok {
		return argv, err
	}
	return defaultCommands[t.Provider][action], nil
}

func (t *Tracker) argv(action string, values map[string]string) ([]string, error) {
	tpl, err := t.template(action)
	if err != nil {
		return nil, err
	}
	if tpl == nil {
		return nil, refusal.Newf("no-command", "The %s provider has no default command for '%s'.", t.Provider, action).
			Then(fmt.Sprintf(`Set tickets.commands.%s in .factory/config.json to a list such as ["tool", "{id}"].`, action))
	}
	out := make([]string, len(tpl))
	for i, part := range tpl {
		out[i] = fill(part, values)
	}
	return out, nil
}

// fill fills {field} placeholders in one pass, so a value that contains "{body}" is never filled again.
func fill(part string, values map[string]string) string {
	var b strings.Builder
	for i := 0; i < len(part); {
		if part[i] == '{' {
			if end := strings.IndexByte(part[i:], '}'); end > 0 {
				if v, ok := values[part[i+1:i+end]]; ok {
					b.WriteString(v)
					i += end + 1
					continue
				}
			}
		}
		b.WriteByte(part[i])
		i++
	}
	return b.String()
}

func (t *Tracker) stateName(state string) string {
	if names := rules.Object(t.cfg.Tickets.Rest["state_names"]); names != nil {
		if s, ok := names.Str(state); ok {
			return s
		}
	}
	if s, ok := stateNames[t.Provider][state]; ok {
		return s
	}
	return state
}

// trackerFailed is a tracker's program that is missing or did not do what was asked. It is a refusal for the person;
// missing and output let a failure meant for GitHub be told by its kind without relaying gh's words.
type trackerFailed struct {
	r       *refusal.Refusal
	missing bool
	output  string
}

func (e *trackerFailed) Error() string { return e.r.Error() }
func (e *trackerFailed) Unwrap() error { return e.r }

// run runs a tracker's program from the project's folder and returns what it printed.
func (t *Tracker) run(argv []string) (string, error) {
	res, err := proc.Run(t.ctx, proc.Cmd{Argv: argv, Dir: t.Project, Timeout: trackerTimeout})
	var nf *proc.NotFound
	if errors.As(err, &nf) {
		return "", &trackerFailed{missing: true, r: refusal.Newf("tracker-missing",
			"'%s' is not installed or not on PATH, so the ticket tracker cannot be reached.", argv[0]).Then("Install it, or set tickets.provider to local.")}
	}
	if err != nil {
		return "", &trackerFailed{r: refusal.Newf("tracker-failed", "'%s' could not be run from %s.", argv[0], t.Project).Then("Run this from the project's own folder.")}
	}
	if !res.OK() {
		detail := strings.TrimSpace(res.Stderr)
		if detail == "" {
			detail = strings.TrimSpace(res.Stdout)
		}
		lines := strings.Split(detail, "\n")
		last := lines[len(lines)-1]
		if detail == "" {
			last = fmt.Sprintf("exit %d", res.Code)
		}
		head := argv
		if len(head) > 3 {
			head = head[:3]
		}
		return "", &trackerFailed{output: res.Stderr + "\n" + res.Stdout, r: refusal.Newf("tracker-failed", "'%s ...' failed: %s", strings.Join(head, " "), last).
			Then("Check the tracker and run it again.")}
	}
	return res.Stdout, nil
}

func checkID(id string) (string, error) {
	id = strings.TrimLeft(id, "#")
	if !ticketIDRE.MatchString(id) {
		return "", refusal.Newf("bad-ticket-id", "'%s' is not a usable ticket ID.", id).Then("Use letters, digits, '-', '_' and '.'.")
	}
	return id, nil
}

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func stripANSI(s string) string { return ansiRE.ReplaceAllString(s, "") }

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// defaultCommands are each provider's argv templates; {id} {title} {body} {label} {state} are filled in. A missing
// action has no default.
var defaultCommands = map[string]map[string][]string{
	"github": {
		"view":         {"gh", "issue", "view", "{id}", "--json", "number,title,body,labels,state,url,comments"},
		"list":         {"gh", "issue", "list", "--state", "open", "--limit", "200", "--json", "number,title,labels,state"},
		"list_label":   {"--label", "{label}"},
		"create":       {"gh", "issue", "create", "--title", "{title}", "--body", "{body}"},
		"create_label": {"--label", "{label}"},
		"comment":      {"gh", "issue", "comment", "{id}", "--body", "{body}"},
		"close":        {"gh", "issue", "close", "{id}"},
		"reopen":       {"gh", "issue", "reopen", "{id}"},
		"add_label":    {"gh", "issue", "edit", "{id}", "--add-label", "{label}"},
		"remove_label": {"gh", "issue", "edit", "{id}", "--remove-label", "{label}"},
		"ensure_label": {"gh", "label", "create", "{label}", "--force"},
	},
	"gitea-cli": {
		"view":         {"gt", "issue", "view", "{id}"},
		"list":         {"gt", "issue", "list", "--state", "open"},
		"list_label":   {"--label", "{label}"},
		"create":       {"gt", "issue", "create", "--title", "{title}", "--body", "{body}"},
		"comment":      {"gt", "issue", "comment", "{id}", "--body", "{body}"},
		"state":        {"gt", "issue", "edit", "{id}", "--state", "{state}"},
		"add_label":    {"gt", "issue", "label", "add", "{id}", "{label}"},
		"remove_label": {"gt", "issue", "label", "remove", "{id}", "{label}"},
	},
	"jira": {
		"view":         {"jira", "issue", "view", "{id}", "--raw"},
		"list":         {"jira", "issue", "list", "-sOpen", "--plain"},
		"list_label":   {"-l", "{label}"},
		"create":       {"jira", "issue", "create", "-tTask", "-s", "{title}", "-b", "{body}", "--no-input"},
		"create_label": {"-l", "{label}"},
		"comment":      {"jira", "issue", "comment", "add", "{id}", "{body}"},
		"state":        {"jira", "issue", "move", "{id}", "{state}"},
		"add_label":    {"jira", "issue", "edit", "{id}", "-l", "{label}", "--no-input"},
		"remove_label": {"jira", "issue", "edit", "{id}", "-l", "-{label}", "--no-input"},
	},
	"fossil": {
		"view":    {"fossil", "ticket", "show", "{id}"},
		"list":    {"fossil", "ticket", "ls"},
		"create":  {"fossil", "ticket", "add", "title", "{title}", "comment", "{body}", "status", "Open"},
		"comment": {"fossil", "ticket", "set", "{id}", "+icomment", "{body}"},
		"state":   {"fossil", "ticket", "set", "{id}", "status", "{state}"},
	},
}

// stateNames are how MACH's states are named in trackers that have their own workflow.
var stateNames = map[string]map[string]string{
	"gitea-cli": {"open": "open", "in_progress": "open", "needs_review": "open", "blocked": "open", "closed": "closed"},
	"jira":      {"open": "To Do", "in_progress": "In Progress", "needs_review": "In Review", "blocked": "Blocked", "closed": "Done"},
	"fossil":    {"open": "Open", "in_progress": "Open", "needs_review": "Review", "blocked": "Deferred", "closed": "Closed"},
}
