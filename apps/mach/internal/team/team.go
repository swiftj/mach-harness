// Package team answers two questions about a project more than one person works on, for the doctor, the installer and
// the Factory's status: how many people GitHub lets push to the repository, and which tickets MACH merged on this
// computer's main that origin does not have yet. Both only read; neither fetches, pushes or changes a setting.
//
// merge.method "local" merges each ticket on this computer and never pushes. That suits one person. With a team, the
// merged tickets pile up on one machine's main until someone pushes them, or opens one pull request that carries them
// all, which nobody can review. These are the two facts that say so before it happens.
package team

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/proc"
)

// Limit is the time one question to GitHub may take: the doctor's limit for each gh call. A GitHub that does not answer
// in time counts as one that could not be asked.
const Limit = 15 * time.Second

// pushersJQ counts the collaborators GitHub shows with push access.
const pushersJQ = "[.[] | select(.permissions.push)] | length"

// Pushers asks GitHub, with the GitHub CLI at gh, how many people can push to repo (OWNER/REPO). An error means GitHub
// could not be asked: gh is not there, is not signed in, the network failed, or it did not answer within Limit. One
// read-only `gh api` call; whether people push without GitHub knowing cannot be seen.
func Pushers(ctx context.Context, gh, dir string, environ []string, repo string) (int, error) {
	if gh == "" {
		return 0, errors.New("the GitHub CLI ('gh') is not on PATH")
	}
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{gh, "api", fmt.Sprintf("repos/%s/collaborators?per_page=100", repo), "--jq", pushersJQ},
		Dir: dir, Env: environ, Timeout: Limit})
	switch {
	case err != nil:
		return 0, fmt.Errorf("gh could not be started: %w", err)
	case res.TimedOut:
		return 0, fmt.Errorf("gh did not answer within %d seconds", int(Limit/time.Second))
	case !res.OK():
		return 0, errors.New("gh could not read who can push")
	}
	n, err := strconv.Atoi(strings.TrimSpace(res.Stdout))
	if err != nil || n < 0 {
		return 0, errors.New("gh's answer was not a number")
	}
	return n, nil
}

// Unpushed is the tickets MACH merged on this computer's main that origin's main does not have, as the last fetch left
// origin's branch. Counted from MACH's own merge commits ("Merge <ticket>: <title>", the merge station's message for
// merge.method "local", with a Jira key before it when there is one) on main's first-parent line in
// origin/<main>..<main>. The merge commits, not the change records: a merge commit is made for every local merge, while
// a change record is not written when records.enabled is false and its folder is a setting.
type Unpushed struct {
	Branch  string   `json:"branch"`   // the branch tickets land on
	Tickets []string `json:"tickets"`  // each ticket once, oldest merge first
	Commits int      `json:"commits"`  // every commit on main here that origin's main lacks
	GitHub  bool     `json:"github"`   // origin is on github.com
	Said    string   `json:"said"`     // the fact, one sentence
	Then    string   `json:"then"`     // what to do, one sentence
	InWords string   `json:"in_words"` // both
}

// landing is the subject of the merge station's local merge commit: "Merge 13: title", "Merge 13 again: title, a fix
// after ...", either after a Jira key ("SHOP-12 Merge 13: title"). The merges the station makes on a ticket's branch
// ("Merge main into ... [13]") are not on main's first-parent line, and "Merge main into x:" does not match.
var landing = regexp.MustCompile(`^(?:[A-Z][A-Z0-9_]*-[0-9]+ )?Merge ([A-Za-z0-9][A-Za-z0-9_.-]*)(?: again)?: `)

var githubOrigin = regexp.MustCompile(`(?i)^(?:https://(?:[^/@\s]+@)?github\.com/|ssh://git@github\.com/|git@github\.com:)`)

// shown is how many tickets a sentence names before "and N more".
const shown = 10

// ReadUnpushed reads, for a project whose origin is a remote and whose merge.method is "local", what main here holds
// that origin's main does not. ok is false when it does not apply or cannot be read (no origin, merge.method "pr", the
// branch or origin's copy of it not there: never fetched); then u is nil. ok with a nil u: nothing is waiting. No fetch:
// a handful of local Git reads, cheap enough for every status.
func ReadUnpushed(ctx context.Context, project string, cfg *config.Config) (u *Unpushed, ok bool) {
	if cfg == nil || cfg.Merge.Method == "pr" {
		return nil, false
	}
	git := gitx.At(project)
	origin, err := git.Out(ctx, "config", "--get", "remote.origin.url")
	if err != nil || origin == "" {
		return nil, false
	}
	branch := into(ctx, git, cfg)
	if !git.Has(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch) ||
		!git.Has(ctx, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch) {
		return nil, false
	}
	span := "refs/remotes/origin/" + branch + "..refs/heads/" + branch
	subjects, err := git.Lines(ctx, "log", "--first-parent", "--merges", "--reverse", "--format=%s", span)
	if err != nil {
		return nil, false
	}
	var tickets []string
	seen := map[string]bool{}
	for _, s := range subjects {
		if m := landing.FindStringSubmatch(s); m != nil && !seen[m[1]] {
			seen[m[1]] = true
			tickets = append(tickets, m[1])
		}
	}
	if len(tickets) == 0 {
		return nil, true
	}
	count, _ := git.Out(ctx, "rev-list", "--count", span)
	commits, _ := strconv.Atoi(count)
	u = &Unpushed{Branch: branch, Tickets: tickets, Commits: commits, GitHub: githubOrigin.MatchString(origin)}
	u.Said, u.Then = u.words()
	u.InWords = u.Said + " " + u.Then
	return u, true
}

func (u *Unpushed) words() (said, then string) {
	where := "origin"
	if u.GitHub {
		where = "GitHub"
	}
	names := strings.Join(u.Tickets[:min(shown, len(u.Tickets))], ", ")
	if len(u.Tickets) > shown {
		names += fmt.Sprintf(" and %d more", len(u.Tickets)-shown)
	}
	if len(u.Tickets) == 1 {
		said = fmt.Sprintf("1 merged ticket (%s) is on %s on this computer and not on %s.", names, u.Branch, where)
	} else {
		said = fmt.Sprintf("%d merged tickets (%s) are on %s on this computer and not on %s.", len(u.Tickets), names, u.Branch, where)
	}
	then = fmt.Sprintf("Push %s, or open a pull request for it, so others get them; with merge.method \"pr\" in .factory/config.json "+
		"each ticket gets its own pull request and is reviewed on its own.", u.Branch)
	return said, then
}

var branchName = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)

// into is the branch tickets land on, as the merge station reads it: merge.into, origin's default branch, else main or
// master, else the branch checked out.
func into(ctx context.Context, git gitx.Repo, cfg *config.Config) string {
	if b := strings.TrimSpace(cfg.Merge.Into); branchName.MatchString(b) {
		return b
	}
	if remote, err := git.Out(ctx, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if rest, found := strings.CutPrefix(remote, "origin/"); found && branchName.MatchString(rest) {
			return rest
		}
	}
	for _, name := range []string{"main", "master"} {
		if git.Has(ctx, "show-ref", "--verify", "--quiet", "refs/heads/"+name) {
			return name
		}
	}
	if b := git.Branch(ctx); branchName.MatchString(b) {
		return b
	}
	return "main"
}
