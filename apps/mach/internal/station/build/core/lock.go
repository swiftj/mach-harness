package core

import (
	"os"
	"path/filepath"
	"slices"

	"mach/internal/station/build/plan"
	"mach/internal/store"
	"mach/internal/workspace"
)

// The lanes' lock: every write of build.json while lanes exist and every write of a lane's lane.json happens under it,
// each after reading the file again. The builders' lock is one for the whole project, across tickets: counting the
// places other tickets use and recording this ticket's grant are one step under it.
//
// A lock is taken once per command however deeply it is asked for again inside itself (a file lock taken twice by one
// process would wait on itself).

// LanesLockPath is the lanes' lock file of a ticket's folder.
func LanesLockPath(root string) string { return filepath.Join(root, "lanes", ".lock") }

// WithLanesLock runs f under the lanes' lock. reload reads build.json again when the lock is first taken, so f works on
// what is on disk now.
func (b *Build) WithLanesLock(reload bool, f func() error) error {
	outermost, err := b.lock(LanesLockPath(b.Root()))
	if err != nil {
		return err
	}
	defer b.unlock(LanesLockPath(b.Root()))
	if outermost && reload {
		ticket := b
		if b.Parent != nil {
			ticket = b.Parent
		}
		rec, err := ReadRecord(ticket.Path)
		if err != nil {
			return err
		}
		ticket.Record = rec
		if b.Kind == CheckoutBuild {
			b.Record = rec
		}
	}
	return f()
}

// WithBuildersLock runs f under the project's builders' lock.
func (b *Build) WithBuildersLock(f func() error) error {
	path := store.In(b.Project).Ticket(".builders.lock")
	if _, err := b.lock(path); err != nil {
		return err
	}
	defer b.unlock(path)
	return f()
}

func (b *Build) lock(path string) (outermost bool, err error) {
	s := b.shared
	s.mu.Lock()
	if h := s.held[path]; h != nil {
		h.depth++
		s.mu.Unlock()
		return false, nil
	}
	s.mu.Unlock()
	unlock, err := store.Lock(path)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	s.held[path] = &heldLock{depth: 1, unlock: unlock}
	s.mu.Unlock()
	return true, nil
}

func (b *Build) unlock(path string) {
	s := b.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.held[path]
	if h == nil {
		return
	}
	if h.depth--; h.depth == 0 {
		h.unlock()
		delete(s.held, path)
	}
}

// MergeLane is what a lane command writes, merged with what is on disk now: another command may have written the file
// since this one read it (lanes-open handing the lane to another holder, or a second step of the lane). The handing
// out is disk's; a task done on either side stays done; deviations and test files are the union; nothing another
// command recorded is dropped. A lane made fresh since (another made_at) keeps disk's record whole.
func MergeLane(mine, disk *Record) *Record {
	if disk == nil || disk.MadeAt == "" && disk.Status == "" && len(disk.Tasks) == 0 {
		return mine
	}
	if disk.MadeAt != mine.MadeAt {
		return disk
	}
	merged := *mine
	merged.Holder, merged.HandedAt, merged.EarlierHolders = disk.Holder, disk.HandedAt, disk.EarlierHolders
	merged.Branch, merged.WorktreeSecs, merged.Restarted = disk.Branch, disk.WorktreeSecs, disk.Restarted
	merged.Remade, merged.OpenedAt, merged.Build, merged.MadeAt = disk.Remade, disk.OpenedAt, disk.Build, disk.MadeAt
	merged.Tasks = make([]Task, len(mine.Tasks))
	for i, t := range mine.Tasks {
		merged.Tasks[i] = t
		if other := disk.Task(t.ID); other != nil && other.Done() && !t.Done() {
			merged.Tasks[i] = *other
		}
	}
	seen := map[string]bool{}
	merged.Deviations = append([]Deviation(nil), mine.Deviations...)
	for _, d := range mine.Deviations {
		seen[string(Raw(d))] = true
	}
	for _, d := range disk.Deviations {
		if !seen[string(Raw(d))] {
			merged.Deviations = append(merged.Deviations, d)
		}
	}
	files := append(append([]string{}, mine.TestFiles...), disk.TestFiles...)
	slices.Sort(files)
	merged.TestFiles = slices.Compact(files)
	// Where the setup command last ran in the lane's working copy: this command's own run wins.
	var mineRuns, diskRuns map[string]any
	_, _ = mine.Extra("setup_runs", &mineRuns)
	if found, _ := disk.Extra("setup_runs", &diskRuns); found && diskRuns != nil {
		for k, v := range mineRuns {
			diskRuns[k] = v
		}
		merged.Rest = cloneRest(mine.Rest)
		_ = merged.SetExtra("setup_runs", diskRuns)
	}
	if disk.LastStepAt > merged.LastStepAt {
		merged.LastStepAt = disk.LastStepAt
	}
	if disk.StartedAt != "" && (merged.StartedAt == "" || disk.StartedAt < merged.StartedAt) {
		merged.StartedAt = disk.StartedAt
	}
	return &merged
}

func cloneRest(r store.Rest) store.Rest {
	out := store.Rest{}
	for k, v := range r {
		out[k] = v
	}
	return out
}

// TickPlan marks a task done in the plan file at path; a ticket with no plan.md is left as it is.
func TickPlan(path, taskID string) error {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return store.WriteFile(path, []byte(plan.Tick(string(data), taskID)), 0o644)
}

func workspaceGitHome(project, repo string) string { return workspace.GitHome(project, repo) }
