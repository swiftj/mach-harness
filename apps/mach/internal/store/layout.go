package store

import "path/filepath"

// Layout is where a project's MACH files are. Nothing else in the program joins these paths by hand.
type Layout struct{ Project string }

func In(project string) Layout { return Layout{Project: project} }

func (l Layout) Factory() string { return filepath.Join(l.Project, ".factory") }

// Config is the project's settings, .factory/config.json.
func (l Layout) Config() string { return filepath.Join(l.Factory(), "config.json") }

// Bin holds mach itself and the two apps' hosts.
func (l Layout) Bin() string { return filepath.Join(l.Factory(), "bin") }

// Local holds what belongs to this machine alone and is never shared.
func (l Layout) Local(name ...string) string {
	return filepath.Join(append([]string{l.Factory(), "local"}, name...)...)
}

// Tickets is the folder that holds one folder per ticket.
func (l Layout) Tickets() string { return filepath.Join(l.Factory(), "worktrees") }

// Ticket is a ticket's own folder: its records (cell.json, build.json, ...) and, beneath it, its working copy.
func (l Layout) Ticket(id string, name ...string) string {
	return filepath.Join(append([]string{l.Tickets(), id}, name...)...)
}
