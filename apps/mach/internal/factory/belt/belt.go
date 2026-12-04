// Package belt is the Factory's conveyor belt: what a ticket needs next and why, and the commands that drive one ticket
// or a batch through its stations in a conversation (`/mach 14`, `/mach 13 14 16`, `pull --here`) or in the belt
// workflow.
//
// Every station records where it left a ticket (cell.json's stage, the audit report, the verification and review
// decisions, the build's lanes). Next reads those records and names the single next step, who does it and on which
// model, so the order of the Factory is decided here and not by whoever drives it. A step is work (an action from
// Actions, with the agent, model and prompt that does it) or a stop that says what it waits for (Step.Needs). The places
// where the driving agent must act (writing code, a reviewer's vote, a person's decision) are exactly 0.38.1's: the belt
// names the step and the driver starts the agent; what the belt itself hands to a station (a review round's start and
// tally, the lanes' opening and join) is a function call in this process.
//
// One worker per ticket, and a person's request is always carried out: `next --holder H` claims the step it names for
// H (work.Ticket.Take); a person who names the ticket takes over whatever another worker holds, with warnings said
// first, and the holders taken over are displaced, so every station refuses them at their next call. Inside a
// supervised execution (MACH_EXECUTION_ID) the plain one-worker rule stands and nothing is taken over.
//
// Commands: next, status, where, preflight, review-start, review-tally, lanes-start, lanes-join, lanes-hand-back,
// interrupted, model-used, adr, policy, help. 0.38.1: skills/run/scripts/run.py (its other verbs are the other
// Factory parts'), models.py, pickup.py and commands.py.
package belt

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// Belt is the conveyor belt with what it needs from the other parts of the Factory.
type Belt struct{ n Needs }

// New is the belt with its needs.
func New(n Needs) *Belt { return &Belt{n: n} }

// run is one command's view of the project: its settings and clock, read once.
type run struct {
	c       *cli.Call
	project string
	cfg     *config.Config
	env     work.Env
	names   work.Names // the skills' and agents' names where this command runs
	ledger  *ledger    // read once, when first asked
}

func (b *Belt) open(c *cli.Call) (*run, error) {
	if !isDir(store.In(c.Project).Factory()) {
		return nil, refusal.Newf("not-a-mach-project", "%s is not a MACH project (it has no .factory folder).", c.Project).
			Then("Run this from the project's folder, or pass --project.")
	}
	cfg, err := config.Load(c.Project)
	if err != nil {
		return nil, refusal.Newf("config-unreadable", "The project's settings cannot be read: %v", err).Then("Fix .factory/config.json, then run this again.")
	}
	return &run{c: c, project: c.Project, cfg: cfg, env: work.EnvOf(c), names: work.NamesFor(c.Env)}, nil
}

func (r *run) now() time.Time { return r.c.Now().UTC() }

func (r *run) ticket(id string) (*work.Ticket, error) { return work.At(r.project, id, r.env) }

func (r *run) git(dir string, args ...string) (string, bool) {
	res, err := gitx.At(dir).Run(r.c, args...)
	if err != nil || !res.OK() {
		return "", false
	}
	return strings.TrimSpace(res.Stdout), true
}

func (r *run) gitOK(dir string, args ...string) bool { _, ok := r.git(dir, args...); return ok }

// supervised reports whether this runs inside an execution the Factory supervises.
func (r *run) supervised() bool { return r.env.Supervised() }

// defaultBranch is the project's main branch: origin's HEAD, else the branch checked out, else main.
func (r *run) defaultBranch() string {
	if remote, ok := r.git(r.project, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); ok && remote != "" {
		if _, after, found := strings.Cut(remote, "/"); found {
			return after
		}
		return remote
	}
	if cur, ok := r.git(r.project, "branch", "--show-current"); ok && cur != "" {
		return cur
	}
	return "main"
}

// merged reports whether a ticket's branch has reached the main branch (a true merge or a fast-forward), locally or on
// origin as last fetched.
func (r *run) merged(branch *string) bool {
	if branch == nil || *branch == "" || !r.gitOK(r.project, "show-ref", "--verify", "-q", "refs/heads/"+*branch) {
		return false
	}
	main := r.defaultBranch()
	return r.gitOK(r.project, "merge-base", "--is-ancestor", *branch, main) || r.gitOK(r.project, "merge-base", "--is-ancestor", *branch, "origin/"+main)
}

// labels are a ticket's labels as the inbox record and the local ticket file give them.
func (r *run) labels(id string) []string {
	var inbox struct {
		Labels []string `json:"labels"`
	}
	_ = store.Read(filepath.Join(store.In(r.project).Factory(), "inbox", id+".json"), &inbox)
	labels := append([]string{}, inbox.Labels...)
	if front, ok := localFront(r.project, id); ok {
		if line, found := frontValue(front, "labels"); found {
			labels = append(labels, listItems(line)...)
		}
	}
	return labels
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// skillDir is where a station's skill is installed in the project.
func skillDir(project, name string) string {
	return filepath.Join(project, ".claude", "skills", "mach-"+name)
}

var _ context.Context = (*cli.Call)(nil)
