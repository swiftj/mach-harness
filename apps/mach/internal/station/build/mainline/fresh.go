// Package mainline brings a ticket's branch up to date with the main branch: at the start of a build, at the start of
// a revision, between tasks (next, update), and when the builder or a person resolves a conflict with main
// (resolve-main).
//
// "main" is the HEAD of the project's own folder, a local branch. When that branch has an upstream on a remote, the
// station fetches that one branch first (it changes only the remote-tracking ref, never the person's main or their
// checkout) and brings the ticket up to date with the remote's commit when local main is behind it. At start, revise and
// update it fetches every time; between tasks at most once every 10 minutes. A fetch that fails is said once, the build
// uses local main, and it is not tried again for 30 minutes. build.fetch_main: false turns the fetch off;
// build.update_from_main: false turns the whole of it off.
//
// A clean merge is one merge commit made by the station, recorded in build.json's main_merges. A conflict aborts the
// merge, changes nothing, records main_conflict in cell.json for the routing sheet and refuses; the builder then
// resolves it with resolve-main, which uses no round. The merge is not a task: the gates judge only what the builder
// changes after it.
package mainline

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"mach/internal/proc"
	"mach/internal/station/build/core"
	"mach/internal/store"
)

// The pace of the fetches of main's upstream.
const (
	FetchEvery = 10 * time.Minute // between tasks, at most once in this time
	FetchRetry = 30 * time.Minute // after a fetch that failed, not again for this long (update tries at once)
	FetchLimit = 20 * time.Second // one fetch's time limit
)

// The moments main is brought in, as records name them (main_merges[].when, main_conflict.during).
const (
	AtStart      = "start"
	AtRevise     = "revise"
	BetweenTasks = "between tasks"
	AtUpdate     = "update" // only as a fetch's pace: an update is recorded as between tasks
)

// Enabled is build.update_from_main. 0.38.1: build.py update_from_main_enabled.
func Enabled(b *core.Build) bool { return b.Config.Build.UpdateFromMain }

// FetchEnabled is build.fetch_main. 0.38.1: build.py fetch_main_enabled.
func FetchEnabled(b *core.Build) bool { return core.FetchMain(b.Config) }

// MainName is the branch the project's own folder has out, or "main" when it has none (a detached HEAD).
func MainName(b *core.Build) string {
	if name := b.GitOut(b.Project, "branch", "--show-current"); name != "" {
		return name
	}
	return "main"
}

// Upstream is the main branch's upstream on a remote.
type Upstream struct {
	Remote string // "origin"
	Branch string // its branch there: "main"
	Name   string // the remote-tracking name: "origin/main"
}

// UpstreamOf is the main branch's upstream on a remote; nil when it has none, or tracks another local branch.
// 0.38.1: build.py upstream_of.
func UpstreamOf(b *core.Build, main string) *Upstream {
	if main == "" || strings.HasPrefix(main, "-") {
		return nil
	}
	name := b.GitOut(b.Project, "rev-parse", "--abbrev-ref", main+"@{upstream}")
	if name == "" {
		return nil
	}
	remote := b.GitOut(b.Project, "config", "--get", "branch."+main+".remote")
	merge := b.GitOut(b.Project, "config", "--get", "branch."+main+".merge")
	branch, ok := strings.CutPrefix(merge, "refs/heads/")
	if remote == "" || remote == "." || strings.HasPrefix(remote, "-") || !ok {
		return nil
	}
	return &Upstream{Remote: remote, Branch: branch, Name: name}
}

// FetchDue reports whether main's upstream is fetched now, given the last fetch: always at start, revise and update;
// between tasks once every 10 minutes; after a fetch that failed, not again for 30 minutes (an update, which a person
// or a builder asks for, tries at once). 0.38.1: build.py fetch_due.
func FetchDue(last *core.MainFetch, now time.Time, when string) bool {
	if last == nil || last.At == "" {
		return true
	}
	at, ok := store.Time(last.At)
	if !ok {
		return true
	}
	since := max(now.Sub(at), 0)
	if last.OK != nil && !*last.OK && when != AtUpdate {
		return since >= FetchRetry
	}
	if when == BetweenTasks {
		return since >= FetchEvery
	}
	return true
}

// fetchUpstream is git fetch <remote> <branch> in the project's own folder: bounded in time, never waiting for a
// password prompt, and writing nothing but the remote-tracking ref. 0.38.1: build.py fetch_upstream.
func fetchUpstream(ctx context.Context, project string, up *Upstream) proc.Result {
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{"git", "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", up.Remote, up.Branch},
		Dir: project, Env: proc.Env("GIT_TERMINAL_PROMPT=0", "LC_ALL=C"), Timeout: FetchLimit})
	switch {
	case err != nil:
		return proc.Result{Code: 1, Stderr: err.Error()}
	case res.TimedOut:
		return proc.Result{Code: 124, Stderr: fmt.Sprintf("no answer within %d seconds", int(FetchLimit/time.Second))}
	}
	return res
}

// FreshestMain is what "main" is when the ticket's branch is brought up to date now: the project's own folder's HEAD,
// or its upstream's commit as just fetched when local main is behind it. The fetch is recorded in build.json
// (main_fetch), on disk at once, so a step refused after it still remembers it. when is AtStart, AtRevise, BetweenTasks
// or AtUpdate, for the fetch's pace. 0.38.1: build.py freshest_main.
func FreshestMain(b *core.Build, when string) (core.Fresh, error) {
	fresh, record, err := freshest(b, when, b.Record.MainFetch)
	b.Record.MainFetch = record
	return fresh, err
}

// FreshestMainPaced is FreshestMain for a caller that keeps the fetches' pace itself (the Factory, for a ticket that
// waits and has no build yet): pace is used when it has a time, else the build's own, and the record to keep after this
// call is returned. 0.38.1: native_station.py PythonStation.freshest_main.
func FreshestMainPaced(b *core.Build, when string, pace *core.MainFetch) (core.Fresh, *core.MainFetch, error) {
	last := b.Record.MainFetch
	if pace != nil && pace.At != "" {
		last = pace
	}
	fresh, record, err := freshest(b, when, last)
	b.Record.MainFetch = record
	return fresh, record, err
}

func freshest(b *core.Build, when string, last *core.MainFetch) (core.Fresh, *core.MainFetch, error) {
	main := MainName(b)
	local := b.GitOut(b.Project, "rev-parse", "--verify", "-q", "HEAD")
	fresh := core.Fresh{Main: main, Local: local, Commit: local}
	if local == "" || !FetchEnabled(b) {
		return fresh, last, nil
	}
	record := last
	due := FetchDue(last, b.Now(), when)
	var up *Upstream
	if due || okIs(last, true) {
		up = UpstreamOf(b, main)
	}
	if due {
		now := b.Stamp()
		if up == nil {
			// Nothing to fetch: looked again at the same pace, so a step between tasks stays two rev-parse calls.
			record = &core.MainFetch{At: now, Upstream: []byte("null")}
		} else if done := fetchUpstream(b.Ctx, b.Project, up); done.OK() {
			record = &core.MainFetch{At: now, OK: boolp(true), Remote: up.Name}
		} else {
			why := lastLine(done)
			if last == nil || !last.Said || !okIs(last, false) {
				fresh.Said = strp(fmt.Sprintf("MACH could not reach %s to see whether %s has moved (%s), so the build uses your local %s; it tries again in 30 minutes.",
					up.Remote, up.Name, why, main))
			}
			record = &core.MainFetch{At: now, OK: boolp(false), Remote: up.Name, Why: why, Said: true}
		}
		if err := keepFetch(b, record); err != nil {
			return fresh, record, err
		}
	}
	if up == nil || !okIs(record, true) {
		return fresh, record, nil
	}
	tip := b.GitOut(b.Project, "rev-parse", "--verify", "-q", up.Name+"^{commit}")
	if tip == "" || tip == local {
		return fresh, record, nil
	}
	if b.GitOK(b.Project, "merge-base", "--is-ancestor", local, tip) {
		behind, _ := strconv.Atoi(b.GitOut(b.Project, "rev-list", "--count", local+".."+tip))
		fresh.Commit, fresh.Source, fresh.LocalBehind = tip, strp(up.Name), behind
		fresh.Note = strp(fmt.Sprintf("Your local %s is %s behind %s; the ticket was brought up to date with %s.", main, commits(behind), up.Name, up.Name))
	} else if !b.GitOK(b.Project, "merge-base", "--is-ancestor", tip, local) {
		fresh.Note = strp(fmt.Sprintf("Your local %s and %s have diverged, so the build uses your local %s.", main, up.Name, main))
	}
	return fresh, record, nil
}

// keepFetch writes main_fetch into build.json on disk now, when the build has one, leaving the rest of the file as it is.
func keepFetch(b *core.Build, record *core.MainFetch) error {
	if _, err := os.Stat(b.Path); err != nil {
		return nil
	}
	disk, err := core.ReadRecord(b.Path)
	if err != nil {
		return err
	}
	disk.MainFetch = record
	return store.Write(b.Path, disk)
}

// lastLine is the last line of what a failed fetch said, at most 300 characters.
func lastLine(res proc.Result) string {
	why := strings.TrimSpace(res.Stderr)
	if why == "" {
		why = strings.TrimSpace(res.Stdout)
	}
	if why == "" {
		why = "git fetch failed"
	}
	lines := strings.Split(why, "\n")
	return firstRunes(strings.TrimSpace(lines[len(lines)-1]), 300)
}

func okIs(r *core.MainFetch, want bool) bool { return r != nil && r.OK != nil && *r.OK == want }

func boolp(v bool) *bool { return &v }

func strp(s string) *string { return &s }

func val(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// commits is "1 commit", "2 commits".
func commits(n int) string {
	if n == 1 {
		return "1 commit"
	}
	return fmt.Sprintf("%d commits", n)
}

// firstRunes is at most n characters of s.
func firstRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// short is the first n characters of a commit ID.
func short(id string, n int) string {
	if len(id) > n {
		return id[:n]
	}
	return id
}

// lastRunes is at most n characters from the end of s.
func lastRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[len(r)-n:])
	}
	return s
}

func head[T any](items []T, n int) []T {
	if len(items) > n {
		return items[:n]
	}
	return items
}

// lines is Git's output as its non-empty lines.
func lines(out string) []string {
	var list []string
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			list = append(list, line)
		}
	}
	return list
}
