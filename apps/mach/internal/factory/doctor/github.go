package doctor

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"mach/internal/issues"
	"mach/internal/proc"
	"mach/internal/team"
)

// MACH reads and writes GitHub Issues on github.com only, so only that host's sign-in is asked about. Without the host,
// `gh auth status` fails when any other configured host has a bad token, though this one is fine.
const ghHost = "github.com"

const ghLimit = 15 * time.Second

// networkWords in `gh auth status` output mean the network, not the sign-in, failed. The output is only searched for
// them; it is never printed, stored or returned.
var networkWords = []string{"error connecting", "could not resolve", "dial tcp", "timeout", "timed out", "no such host",
	"network is unreachable", "connection refused"}

func network(text string) bool {
	for _, w := range networkWords {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

// providerPrograms are the program each tracker needs (0.38.1 ticket.py PROVIDERS).
var providerPrograms = map[string]string{"local": "", "github": "gh", "gitea-cli": "gt", "jira": "jira", "fossil": "fossil"}

// keptHere is what the ticket station does when the tracker cannot take a ticket: said, never a refusal.
const keptHere = "Until it is, MACH's own tickets are kept on this computer, in .factory/tickets/."

func (s *session) gh(args ...string) ran {
	if s.ghPath() == "" {
		return ran{Code: -1, Why: "is not installed"}
	}
	return s.ask(context.Background(), s.project, ghLimit, append([]string{s.ghPath()}, args...)...)
}

func (s *session) ghPath() string { return s.ghProgram }

// auth is `gh auth status` for github.com, asked once for every row that needs it.
func (s *session) auth() ran {
	if s.ghAuth == nil {
		got := s.gh("auth", "status", "--hostname", ghHost)
		s.ghAuth = &got
	}
	return *s.ghAuth
}

// provider is the tracker in use and where that was said.
func (s *session) provider() (name, source string) {
	if p := s.env("ISSUE_PROVIDER"); p != "" {
		return p, "the ISSUE_PROVIDER environment variable"
	}
	if s.rawTickets != "" {
		return s.rawTickets, "tickets.provider in " + configName
	}
	return "local", "the default"
}

func (s *session) checkTracker() []Row {
	const id, title = "tracker", "Ticket tracker"
	provider, source := s.provider()
	program, known := providerPrograms[provider]
	if !known {
		return []Row{row(id, title, Fail, fmt.Sprintf("Unknown ticket provider '%s' (from %s).", provider, source),
			"Use one of: "+strings.Join(issues.Providers, ", ")+".")}
	}
	if provider == "local" {
		if !s.factory {
			return []Row{row(id, title, NotChecked, "MACH is not installed here, so there is no local ticket queue yet.",
				"Install MACH in this project with install.sh.")}
		}
		return []Row{row(id, title, OK, fmt.Sprintf("Local Markdown tickets in .factory/tickets/ (from %s).", source), "")}
	}
	for _, action := range []string{"view", "list"} {
		if argv := s.cfg.Tickets.Commands[action]; len(argv) > 0 && argv[0] != "" {
			program = argv[0]
			break
		}
	}
	path := s.which(program)
	if path == "" {
		status := Warn
		if provider == "github" {
			status = Fail
		}
		return []Row{row(id, title, status, fmt.Sprintf("The %s tracker (from %s) needs '%s', which is not on PATH. %s", provider, source, program, keptHere),
			fmt.Sprintf("Install '%s' or change tickets.provider in %s.", program, configName))}
	}
	if provider != "github" || program != "gh" {
		return []Row{row(id, title, OK, fmt.Sprintf("The %s tracker (from %s); '%s' is on PATH. Sign-in was not checked.", provider, source, program), "")}
	}
	if s.opts.Quick {
		return []Row{row(id, title, NotChecked, fmt.Sprintf("GitHub tracker (from %s); the sign-in is not checked in a quick look.", source),
			"Run /mach doctor to check it.")}
	}
	got := s.auth()
	switch {
	case !got.answered():
		return []Row{row(id, title, NotChecked, fmt.Sprintf("GitHub tracker (from %s); 'gh auth status' %s.", source, got.Why),
			"Run 'gh auth status' yourself when the network is available.")}
	case got.ok():
		return []Row{row(id, title, OK, fmt.Sprintf("GitHub tracker (from %s); the GitHub CLI is signed in.", source), "")}
	case network(got.both()):
		return []Row{row(id, title, NotChecked, fmt.Sprintf("GitHub tracker (from %s); GitHub could not be reached to check the sign-in.", source),
			"Run 'gh auth status' yourself when the network is available.")}
	}
	return []Row{row(id, title, Fail, fmt.Sprintf("GitHub tracker (from %s); the GitHub CLI is not signed in. %s", source, keptHere),
		"Run 'gh auth login', then 'gh auth status' to confirm.")}
}

// checkGH: merge.method "pr" opens, watches and merges pull requests with gh, so it must be here. (A GitHub tracker
// is the tracker row's.)
func (s *session) checkGH() []Row {
	if s.cfg.Merge.Method != "pr" {
		return nil
	}
	const id, title = "gh", "GitHub CLI"
	if s.ghPath() == "" {
		return []Row{row(id, title, Fail, "merge.method is \"pr\", which merges each ticket through a pull request with the GitHub CLI ('gh'), "+
			"and gh is not on PATH, so no ticket can be merged.",
			"Install the GitHub CLI and run 'gh auth login', or set merge.method to \"local\" in "+configName+".")}
	}
	return []Row{row(id, title, OK, "merge.method is \"pr\", and the GitHub CLI ('gh') is on PATH to open and merge each ticket's pull request.", "")}
}

// loginRE is a GitHub account name: letters, digits and hyphens, and for an account an enterprise manages, an
// underscore and the enterprise's short code after it (CVL288_cof).
var loginRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})(?:_[A-Za-z0-9-]{1,39})?$`)

// checkRequests: GitHub Issues as requests. Only for a github.com origin; read only; creates nothing.
func (s *session) checkRequests() []Row {
	repo := s.githubRepo()
	if repo == "" {
		return nil
	}
	const title = "Requests"
	github := s.cfg.Tickets.GitHub
	var rows []Row
	ready := false
	switch {
	case s.ghPath() == "":
		rows = append(rows, row("requests.signin", title+": sign-in", NotChecked, fmt.Sprintf("The GitHub CLI ('gh') is not on PATH, so %s cannot be asked.", repo),
			"Install the GitHub CLI and run 'gh auth login' to use GitHub Issues as requests."))
	case s.opts.Quick:
		rows = append(rows, row("requests.signin", title+": sign-in", NotChecked, "Not checked in a quick look.", "Run /mach doctor to check it."))
	default:
		got := s.auth()
		switch {
		case !got.answered():
			rows = append(rows, row("requests.signin", title+": sign-in", NotChecked, "'gh auth status' did not answer.",
				"Run 'gh auth status' yourself when the network is available."))
		case got.ok():
			ready = true
			rows = append(rows, row("requests.signin", title+": sign-in", OK, fmt.Sprintf("The GitHub CLI is signed in; requests would be read from %s.", repo), ""))
		case network(got.both()):
			rows = append(rows, row("requests.signin", title+": sign-in", NotChecked, "GitHub could not be reached to check the sign-in.",
				"Run 'gh auth status' yourself when the network is available."))
		default:
			rows = append(rows, row("requests.signin", title+": sign-in", Warn, fmt.Sprintf("The GitHub CLI is not signed in, so requests in %s cannot be read.", repo),
				"Run 'gh auth login', then 'gh auth status' to confirm."))
		}
	}
	const skipped = "Needs the GitHub CLI signed in first."
	const signIn = "Run 'gh auth login', then run this check again."
	requestLabel := strings.TrimSpace(github.RequestLabel)
	if requestLabel == "" {
		requestLabel = "mach:request"
	}
	wanted := []string{requestLabel, "mach:slice", "mach:ready", "mach:building", "mach:question", "mach:shipped"}
	if !ready {
		rows = append(rows, row("requests.labels", title+": labels", NotChecked, skipped, signIn))
	} else {
		got := s.gh("label", "list", "--repo", repo, "--limit", "200", "--json", "name")
		var labels []struct {
			Name string `json:"name"`
		}
		if !got.ok() || json.Unmarshal([]byte(got.Out), &labels) != nil {
			why := "could not list the labels"
			if !got.answered() {
				why = got.Why
			}
			rows = append(rows, row("requests.labels", title+": labels", NotChecked, fmt.Sprintf("%s: 'gh label list' %s.", repo, why),
				"Run 'gh label list' yourself when the network is available."))
		} else {
			have := map[string]bool{}
			for _, l := range labels {
				have[l.Name] = true
			}
			var missing, lines []string
			for _, w := range wanted {
				if !have[w] {
					missing = append(missing, w)
					lines = append(lines, fmt.Sprintf("    gh label create %s --repo %s", proc.Quote(w), repo))
				}
			}
			if len(missing) > 0 {
				rows = append(rows, row("requests.labels", title+": labels", Warn, fmt.Sprintf("%s lacks the label(s): %s.", repo, strings.Join(missing, ", ")),
					"To create them now, run these yourself (the doctor creates none; Product Studio and the Factory add a missing label of "+
						"their own when they first need it, and never the request label):\n"+strings.Join(lines, "\n")))
			} else {
				rows = append(rows, row("requests.labels", title+": labels", OK, fmt.Sprintf("The request label and MACH's slice labels exist in %s.", repo), ""))
			}
		}
	}
	if !ready {
		rows = append(rows, row("requests.permission", title+": permission", NotChecked, skipped, signIn))
	} else {
		user := s.gh("api", "user", "--jq", ".login")
		login := strings.TrimSpace(user.Out)
		if !user.ok() || !loginRE.MatchString(login) {
			rows = append(rows, row("requests.permission", title+": permission", NotChecked, "The signed-in account's name could not be read.",
				"Run 'gh api user' yourself when the network is available."))
		} else {
			got := s.gh("api", fmt.Sprintf("repos/%s/collaborators/%s/permission", repo, login), "--jq", ".permission")
			level := strings.ToLower(strings.TrimSpace(got.Out))
			switch {
			case !got.ok():
				rows = append(rows, row("requests.permission", title+": permission", NotChecked,
					fmt.Sprintf("This account's permission on %s could not be read.", repo), "Check that the account can see the repository."))
			case level == "admin" || level == "write" || level == "maintain":
				rows = append(rows, row("requests.permission", title+": permission", OK,
					fmt.Sprintf("This account can write to %s, so it can confirm who labelled a request.", repo), ""))
			case level == "read" || level == "none" || level == "triage":
				rows = append(rows, row("requests.permission", title+": permission", Warn,
					fmt.Sprintf("This account has %s access to %s: requests can be listed but this account may not be able to confirm who "+
						"labelled them, or to send.", level, repo),
					"Sign in with an account that has write access ('gh auth login')."))
			default:
				rows = append(rows, row("requests.permission", title+": permission", NotChecked,
					fmt.Sprintf("This account's permission on %s was not recognised.", repo), "Check the account's access to the repository on GitHub."))
			}
		}
	}
	if github.MonitorAccounts != nil {
		bad := false
		for _, raw := range github.MonitorAccounts {
			if !monitorAccount(raw) {
				bad = true
			}
		}
		if bad {
			rows = append(rows, row("requests.monitors", title+": monitoring accounts", Fail, "A monitoring account is matched on its numeric id; add it.",
				`Write each entry in tickets.github.monitor_accounts of .factory/config.json as {"login": "name", "id": 12345}.`))
		} else {
			n := len(github.MonitorAccounts)
			rows = append(rows, row("requests.monitors", title+": monitoring accounts", OK, fmt.Sprintf("%d monitoring account(s), each with a login and a numeric id.", n), ""))
		}
	}
	return rows
}

// monitorAccount reports whether one entry of tickets.github.monitor_accounts has a login and a whole-number id.
func monitorAccount(raw jsontext.Value) bool {
	var entry struct {
		Login any `json:"login"`
		ID    any `json:"id"`
	}
	if json.Unmarshal(raw, &entry) != nil {
		return false
	}
	login, ok := entry.Login.(string)
	if !ok || login == "" {
		return false
	}
	n, ok := entry.ID.(float64)
	return ok && n == float64(int64(n))
}

const protectionFix = "On GitHub, protect %[1]s (Settings, then Branches or Rules): require a pull request, require status checks to pass, " +
	"and require branches to be up to date before merging. Then GitHub refuses a merge onto a %[1]s that moved since the checks ran. " +
	"The doctor changes no setting."

// checkMergeProtection: whether GitHub refuses a merge onto an integration branch that moved since the checks ran. Two
// `gh api` reads (the branch's active rules, then its classic protection). Only for a github.com origin.
func (s *session) checkMergeProtection() []Row {
	repo := s.githubRepo()
	if repo == "" {
		return nil
	}
	branch := s.integrationBranch()
	id, title, fix := "merge.protection", "Merge protection on "+branch, fmt.Sprintf(protectionFix, branch)
	if s.ghPath() == "" {
		return []Row{row(id, title, NotChecked, fmt.Sprintf("The GitHub CLI ('gh') is not on PATH, so %s's settings for %s cannot be read.", repo, branch), fix)}
	}
	if s.opts.Quick {
		return []Row{row(id, title, NotChecked, "Not checked in a quick look.", "Run /mach doctor to check it.")}
	}
	if !s.auth().ok() {
		return []Row{row(id, title, NotChecked, "Needs the GitHub CLI signed in first.", "Run 'gh auth login', then run this check again. "+fix)}
	}
	var ruled *[2]bool
	if got := s.gh("api", fmt.Sprintf("repos/%s/rules/branches/%s", repo, branch)); got.ok() {
		var rules []struct {
			Type       string `json:"type"`
			Parameters struct {
				Strict bool  `json:"strict_required_status_checks_policy"`
				Checks []any `json:"required_status_checks"`
			} `json:"parameters"`
		}
		if json.Unmarshal([]byte(got.Out), &rules) == nil {
			var r [2]bool
			for _, rule := range rules {
				if rule.Type == "required_status_checks" {
					r[0] = r[0] || rule.Parameters.Strict
					r[1] = r[1] || len(rule.Parameters.Checks) > 0
				}
			}
			ruled = &r
		}
	}
	if ruled != nil && ruled[0] && ruled[1] {
		return []Row{row(id, title, OK, fmt.Sprintf("%s requires %s to be up to date and its checks to pass before a merge (a ruleset).", repo, branch), "")}
	}
	got := s.gh("api", fmt.Sprintf("repos/%s/branches/%s/protection/required_status_checks", repo, branch))
	if !got.answered() {
		return []Row{row(id, title, NotChecked, "'gh api' "+got.Why+".", fix)}
	}
	if !got.ok() {
		said := got.both()
		if strings.Contains(said, "branch not protected") || strings.Contains(said, "required status checks not enabled") {
			missing := "requires no status checks"
			if strings.Contains(said, "branch not protected") {
				missing = "is not protected"
			}
			return []Row{row(id, title, Warn, fmt.Sprintf("%s in %s %s, so GitHub can merge a pull request onto a %s that moved since its checks ran.",
				branch, repo, missing, branch), fix)}
		}
		return []Row{row(id, title, NotChecked, fmt.Sprintf("%s's protection for %s could not be read (reading it needs admin access to the repository).", repo, branch), fix)}
	}
	var data struct {
		Strict   *bool `json:"strict"`
		Contexts []any `json:"contexts"`
		Checks   []any `json:"checks"`
	}
	if json.Unmarshal([]byte(got.Out), &data) != nil {
		return []Row{row(id, title, NotChecked, fmt.Sprintf("%s's protection for %s was not recognised.", repo, branch), fix)}
	}
	strict := (data.Strict != nil && *data.Strict) || (ruled != nil && ruled[0])
	checks := len(data.Contexts) > 0 || len(data.Checks) > 0 || (ruled != nil && ruled[1])
	if strict && checks {
		return []Row{row(id, title, OK, fmt.Sprintf("%s requires %s to be up to date and its checks to pass before a merge.", repo, branch), "")}
	}
	var lacking []string
	if !strict {
		lacking = append(lacking, "branches to be up to date")
	}
	if !checks {
		lacking = append(lacking, "any status check")
	}
	return []Row{row(id, title, Warn, fmt.Sprintf("%s in %s does not require %s before merging, so GitHub can merge a pull request onto a %s "+
		"that moved since its checks ran.", branch, repo, strings.Join(lacking, " and "), branch), fix)}
}

const localMethodFix = "For a team, set merge.method to \"pr\" in .factory/config.json: MACH then tests each ticket against origin's %s " +
	"and merges it through a pull request. A person working alone can keep \"local\"."

// checkMergeMethod: merge.method "local" merges on this machine and never pushes, which suits one person, not a team.
// The signal is GitHub's: more than one collaborator with write access.
func (s *session) checkMergeMethod() []Row {
	if s.cfg.Merge.Method == "pr" {
		return nil
	}
	repo := s.githubRepo()
	if repo == "" {
		return nil
	}
	branch := s.integrationBranch()
	id, title, fix := "merge.method", "Merge method for a team", fmt.Sprintf(localMethodFix, branch)
	if s.ghPath() == "" {
		return []Row{row(id, title, NotChecked, fmt.Sprintf("merge.method is local; the GitHub CLI ('gh') is not on PATH, so who can push to %s cannot be read.", repo), fix)}
	}
	if s.opts.Quick {
		return []Row{row(id, title, NotChecked, "merge.method is local; who can push is not read in a quick look.", "Run /mach doctor to check it.")}
	}
	if !s.auth().ok() {
		return []Row{row(id, title, NotChecked, "merge.method is local; needs the GitHub CLI signed in first to see who can push.", "Run 'gh auth login', then run this check again.")}
	}
	writers, err := team.Pushers(context.Background(), s.ghPath(), s.project, s.environ, repo)
	if err != nil {
		return []Row{row(id, title, NotChecked, fmt.Sprintf("merge.method is local; who can push to %s could not be read.", repo), fix)}
	}
	if writers > 1 {
		return []Row{row(id, title, Warn, fmt.Sprintf("merge.method is local, and %d people can push to %s. A local merge lands on this machine only "+
			"and is never pushed by MACH.", writers, repo), fix)}
	}
	return []Row{row(id, title, OK, fmt.Sprintf("merge.method is local, and only one person can push to %s.", repo), "")}
}

var failedConclusions = []string{"failure", "timed_out", "startup_failure"}

// checkCI: the latest finished run of each GitHub Actions workflow on the branch tickets merge into, and a warning
// naming each one whose latest run failed, with its link. One `gh run list`. Only for a github.com origin.
func (s *session) checkCI() []Row {
	repo := s.githubRepo()
	if repo == "" {
		return nil
	}
	branch := s.integrationBranch()
	id, title := "ci", "Latest CI on "+branch
	if s.ghPath() == "" {
		return []Row{row(id, title, NotChecked, fmt.Sprintf("The GitHub CLI ('gh') is not on PATH, so %s's workflow runs on %s cannot be read.", repo, branch),
			"Install the GitHub CLI and run 'gh auth login' to have the doctor read them.")}
	}
	if s.opts.Quick {
		return []Row{row(id, title, NotChecked, "Not checked in a quick look.", "Run /mach doctor to check it.")}
	}
	if !s.auth().ok() {
		return []Row{row(id, title, NotChecked, "Needs the GitHub CLI signed in first.", "Run 'gh auth login', then run this check again.")}
	}
	got := s.gh("run", "list", "--repo", repo, "--branch", branch, "--limit", "30", "--json", "workflowName,status,conclusion,url,createdAt,displayTitle")
	type run struct {
		WorkflowName string `json:"workflowName"`
		Status       string `json:"status"`
		Conclusion   string `json:"conclusion"`
		URL          string `json:"url"`
		CreatedAt    string `json:"createdAt"`
	}
	var runs []run
	if !got.ok() || json.Unmarshal([]byte(got.Out), &runs) != nil {
		why := "could not be read"
		if !got.answered() {
			why = got.Why
		}
		return []Row{row(id, title, NotChecked, fmt.Sprintf("%s's workflow runs on %s %s.", repo, branch, why), "Run 'gh run list' yourself when the network is available.")}
	}
	latest := map[string]run{}
	for _, r := range runs { // newest first: the first finished run of each workflow is its latest result
		if r.Status != "completed" {
			continue
		}
		name := r.WorkflowName
		if name == "" {
			name = "a workflow"
		}
		if len(name) > 80 {
			name = name[:80]
		}
		if _, seen := latest[name]; !seen {
			latest[name] = r
		}
	}
	if len(latest) == 0 {
		return []Row{row(id, title, OK, fmt.Sprintf("%s has no finished workflow run on %s among its latest 30.", repo, branch), "")}
	}
	var names, failed []string
	for name, r := range latest {
		names = append(names, name)
		if contains(failedConclusions, r.Conclusion) {
			failed = append(failed, name)
		}
	}
	sort.Strings(names)
	sort.Strings(failed)
	if len(failed) == 0 {
		return []Row{row(id, title, OK, fmt.Sprintf("The latest finished run of each workflow on %s in %s passed or was not a failure (%s).", branch, repo, strings.Join(names, ", ")), "")}
	}
	var parts []string
	for _, name := range failed {
		r := latest[name]
		link := "(no link recorded)"
		if githubRunURL.MatchString(r.URL) {
			link = r.URL
		}
		date := r.CreatedAt
		if len(date) > 10 {
			date = date[:10]
		}
		if date == "" {
			date = "date not recorded"
		}
		parts = append(parts, fmt.Sprintf("%s (%s, %s): %s", name, r.Conclusion, date, link))
	}
	return []Row{row(id, title, Warn, fmt.Sprintf("The latest run of %d %s on %s in %s failed: %s. Tickets merged onto %s until it passes again are not "+
		"tested the way GitHub tests them.", len(failed), plural(len(failed), "workflow", "workflows"), branch, repo, strings.Join(parts, "; "), branch),
		"Open the run to see which step failed. If the project's test command or setup changed, change the workflow to match, push, and run this check again.")}
}

// checkUnpushed: with merge.method "local" and an origin remote, the tickets merged on main here that origin's main
// lacks, as the last fetch left it. Local Git only; no row where it does not apply or origin's branch was never fetched.
func (s *session) checkUnpushed() []Row {
	const id, title = "merge.unpushed", "Merged tickets only on this computer"
	u, ok := team.ReadUnpushed(context.Background(), s.project, s.cfg)
	switch {
	case !ok:
		return nil
	case u == nil:
		return []Row{row(id, title, OK, "Every ticket merged on this computer is on origin too, as the last fetch shows.", "")}
	}
	return []Row{row(id, title, Warn, u.Said, u.Then)}
}
