package merge

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mach/internal/cli"
	"mach/internal/commandenv"
	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/station/merge/record"
	"mach/internal/store"
	"mach/internal/work"
)

const (
	station   = "merge"
	browseMax = 200
)

var (
	// tickets.jira.browse_url: an https address with no user name, password, query or fragment, ending in "/".
	browseURLRE = regexp.MustCompile(`^https://[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?(?::[0-9]{1,5})?(?:/[A-Za-z0-9._~-]+)*/$`)
	commitRE    = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
	sliceIDRE   = regexp.MustCompile(`^SLICE-[0-9]{3,}$`)
	byproductRE = regexp.MustCompile(`(^|/)(__pycache__|\.pytest_cache|\.mypy_cache|\.ruff_cache|\.tox|\.nox|htmlcov|\.hypothesis|node_modules|\.gradle|\.next|\.turbo|coverage)(/|$)` +
		`|\.py[co]$|(^|/)\.coverage(\..*)?$|(^|/)\.DS_Store$|\.egg-info(/|$)|\.tsbuildinfo$`)
)

// job is one merge command on one ticket: the ticket, the project's settings, and what the other stations recorded,
// read afresh after each change.
type job struct {
	c   *cli.Call
	n   Needs
	t   *work.Ticket
	cfg *config.Config

	work, branch string
	cell         *work.Cell
	info         record.V // cell.json as the change record and the review records quote it
	decision     record.V // review/decision.json, the review station's
	build        record.V // build-report.json, the build station's
	summary      record.V // evidence/summary.json, the verify station's

	auto        bool // merge.mode is "auto"
	method      string
	records     record.Settings
	jira        string // the slice's Jira key, checked
	jiraURL     string
	jiraProblem string
	env         *commandenv.Env
}

func open(c *cli.Call, n Needs, id string) (*job, error) {
	t, err := work.Find(c, id)
	if err != nil {
		return nil, err
	}
	cfg, err := t.Config()
	if err != nil {
		return nil, err
	}
	j := &job{c: c, n: n, t: t, cfg: cfg, work: t.Path("repo"), env: commandenv.New(c.Project, c.Environ, c.Now)}
	if err := j.refresh(); err != nil {
		return nil, err
	}
	if j.cell.Isolation != "worktree" || work.Val(j.cell.Branch) == "" {
		return nil, refusal.New("no-branch", "This ticket has no branch of its own, so there is nothing to merge: its work was done in the project folder.")
	}
	j.branch = work.Val(j.cell.Branch)
	j.auto = cfg.Merge.Mode == "auto"
	j.method = "local"
	if cfg.Merge.Method == "pr" {
		j.method = "pr"
	}
	j.records = record.SettingsOf(cfg)
	j.jira, j.jiraURL, j.jiraProblem = jiraSettings(j.info, cfg)
	return j, nil
}

// refresh reads the ticket's records again.
func (j *job) refresh() error {
	cell, err := j.t.Cell()
	if err != nil {
		return err
	}
	j.cell = cell
	j.info = record.Load(j.t.Path("cell.json"))
	j.decision = record.Load(j.t.Path("review", "decision.json"))
	j.build = record.Load(j.t.Path("build-report.json"))
	j.summary = record.Load(j.t.Path("evidence", "summary.json"))
	return nil
}

// update changes cell.json under its lock and reads the records again.
func (j *job) update(change func(*work.Cell) error) error {
	if _, err := j.t.Update(change); err != nil {
		return err
	}
	return j.refresh()
}

func (j *job) ctx() context.Context { return j.c }
func (j *job) now() string          { return store.Stamp(j.c.Now()) }
func (j *job) head() string         { return gitx.At(j.work).Head(j.c) }
func (j *job) approved() string     { return j.decision.Get("head").S() }
func (j *job) log() *work.Log       { return j.t.Log() }

// extra reads one of cell.json's fields this package owns.
func (j *job) extra(key string, v any) bool {
	ok, err := j.cell.Extra(key, v)
	return ok && err == nil
}

func jiraSettings(info record.V, cfg *config.Config) (key, url, problem string) {
	if k := info.Get("product").Get("jira").S(); rules.IsJiraKey(k) {
		key = k
	}
	raw, ok := cfg.Tickets.Rest["jira"]
	if !ok {
		return key, "", ""
	}
	given := record.Parse(raw).Get("browse_url")
	if given.Null() {
		return key, "", ""
	}
	s, isString := given.Str()
	if !isString || len(s) > browseMax || !browseURLRE.MatchString(s) {
		return key, "", fmt.Sprintf("tickets.jira.browse_url in .factory/config.json must be an https address with no user name, password, query or "+
			"fragment, ending in /, such as https://example.atlassian.net/browse/ (at most %d characters). Fix it or remove it.", browseMax)
	}
	return key, s, ""
}

// jiraText is the key as Markdown: a link through the browse_url when one is set.
func (j *job) jiraText() string {
	if j.jiraURL != "" {
		return fmt.Sprintf("[%s](%s%s)", j.jira, j.jiraURL, j.jira)
	}
	return j.jira
}

// ---- Git ----

func run(ctx context.Context, dir string, args ...string) (stdout string, ok bool) {
	res, err := gitx.At(dir).Run(ctx, args...)
	if err != nil {
		return "", false
	}
	return res.Stdout, res.OK()
}

func out(ctx context.Context, dir string, args ...string) string {
	s, _ := run(ctx, dir, args...)
	return strings.TrimSpace(s)
}

func has(ctx context.Context, dir string, args ...string) bool { return gitx.At(dir).Has(ctx, args...) }

func lastLine(res string, fallback string) string {
	lines := strings.Split(strings.TrimSpace(res), "\n")
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return l
	}
	return fallback
}

// gitSaid is the last line Git said, error first.
func gitSaid(ctx context.Context, dir, fallback string, args ...string) (string, bool) {
	res, err := gitx.At(dir).Run(ctx, args...)
	if err != nil {
		return fallback, false
	}
	if res.OK() {
		return "", true
	}
	text := strings.TrimSpace(res.Stderr)
	if text == "" {
		text = strings.TrimSpace(res.Stdout)
	}
	return lastLine(text+"\n", fallback), false
}

// intoBranch is the branch tickets land on: merge.into, origin's default branch, else main or master.
func intoBranch(ctx context.Context, project string, cfg *config.Config) string {
	if into := strings.TrimSpace(cfg.Merge.Into); into != "" {
		return into
	}
	if remote := out(ctx, project, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); remote != "" {
		_, after, found := strings.Cut(remote, "/")
		if found {
			return after
		}
		return remote
	}
	for _, name := range []string{"main", "master"} {
		if has(ctx, project, "show-ref", "--verify", "-q", "refs/heads/"+name) {
			return name
		}
	}
	if b := gitx.At(project).Branch(ctx); b != "" {
		return b
	}
	return "main"
}

func hasOrigin(ctx context.Context, project string) bool {
	for _, name := range strings.Fields(out(ctx, project, "remote")) {
		if name == "origin" {
			return true
		}
	}
	return false
}

// dirty is uncommitted work in a folder, leaving out MACH's own files and what test runs leave behind.
func dirty(ctx context.Context, folder string) []string {
	text, _ := run(ctx, folder, "status", "--porcelain", "--untracked-files=all")
	var names []string
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" || len(line) < 4 {
			continue
		}
		name := strings.Trim(strings.TrimSpace(line[3:]), `"`)
		if strings.HasPrefix(name, ".factory/") || strings.HasPrefix(name, ".claude/") || byproductRE.MatchString(name) {
			continue
		}
		names = append(names, name)
	}
	return names
}

func conflicts(ctx context.Context, dir string) []string {
	var files []string
	for _, l := range strings.Split(out(ctx, dir, "diff", "--name-only", "--diff-filter=U"), "\n") {
		if strings.TrimSpace(l) != "" {
			files = append(files, l)
		}
	}
	return files
}

// ---- writing other stations' records ----

// rest is a record this station changes a few fields of and otherwise leaves as it found it: review/decision.json
// (the review station's) when an approval is voided or the merge sends a ticket back, build-report.json (the build
// station's) whose head moves to the commit that is to be verified next. 0.38.1's merge station wrote both the same
// way; the field names are theirs.
type rest struct {
	Rest store.Rest `json:"-"`
}

func (r *rest) set(key string, v any) error {
	data, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return err
	}
	if r.Rest == nil {
		r.Rest = store.Rest{}
	}
	r.Rest[key] = jsontext.Value(data)
	return nil
}

func patch(path string, change func(r *rest) error) error {
	var r rest
	return store.Update(path, &r, change)
}

func exists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func writeText(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return store.WriteFile(path, []byte(text), 0o644)
}

func short(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
