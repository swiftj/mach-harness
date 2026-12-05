package setup

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/store"
)

// Status is the answer of `mach installed`: what is installed in the project, what a person changed, and the open
// tickets (0.38.1: the installer's status). The Factory's own `mach status` is each ticket's next step.
type Status struct {
	Project     string          `json:"project"`
	Version     string          `json:"version"` // the release the install record names
	Program     string          `json:"program"` // this mach's own version
	Components  []string        `json:"components"`
	Git         string          `json:"git"`
	Skills      []string        `json:"skills"`
	Files       int             `json:"files"`     // every file the install record lists
	OwnFiles    int             `json:"own_files"` // of those, MACH's own (the doctor's count); the rest are the project's settings and rules
	Changed     []string        `json:"changed"`
	Missing     []string        `json:"missing"`
	NotRecorded []string        `json:"not_recorded"` // files in MACH's own folders the record does not list
	Mixed       bool            `json:"mixed"`        // MACH's own files do not all match the record
	Programs    []ProgramStatus `json:"programs"`
	Tickets     []TicketLine    `json:"tickets"`
}

// ProgramStatus is one program in .factory/bin.
type ProgramStatus struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	State string `json:"state"`
}

// TicketLine is one ticket with a folder under .factory/worktrees.
type TicketLine struct {
	ID    string `json:"ticket_id"`
	Slice string `json:"slice_id"`
	Stage string `json:"stage"`
	Title string `json:"title"`
}

func (a Status) Words() string {
	var b strings.Builder
	fmt.Fprintf(&b, "MACH %s in %s\n", a.Version, a.Project)
	if a.Program != "" && a.Program != a.Version && a.Program != "dev" {
		fmt.Fprintf(&b, "  This program is MACH %s: run  %s install  to bring the project's files to it.\n", a.Program, MachDest)
	}
	comps := strings.Join(a.Components, ", ")
	if comps == "" {
		comps = "none"
	}
	fmt.Fprintf(&b, "  Components: %s\n", comps)
	fmt.Fprintf(&b, "  Git:        %s\n", a.Git)
	skills := "none"
	if len(a.Skills) > 0 {
		var shown []string
		for _, s := range a.Skills {
			shown = append(shown, "/"+s)
		}
		skills = strings.Join(shown, ", ")
	}
	fmt.Fprintf(&b, "  Skills:     %s\n", skills)
	fmt.Fprintf(&b, "  Files:      %d installed (%d of MACH's own, %d of the project's settings and rules), %d changed by you, %d missing\n",
		a.Files, a.OwnFiles, a.Files-a.OwnFiles, len(a.Changed), len(a.Missing))
	for _, d := range a.Changed {
		fmt.Fprintf(&b, "    changed  %s\n", d)
	}
	for _, d := range a.Missing {
		fmt.Fprintf(&b, "    missing  %s\n", d)
	}
	for _, d := range a.NotRecorded {
		fmt.Fprintf(&b, "    not in the record  %s\n", d)
	}
	if a.Mixed {
		fmt.Fprintf(&b, "  MACH's files here do not all match the record for MACH %s, so they may come from different versions and MACH may "+
			"not run. To fix it, run  %s install : it brings every MACH file to one version and saves any changed ones in "+
			".factory/mach-backup-<time>/ first.\n", a.Version, MachDest)
	}
	for _, p := range a.Programs {
		fmt.Fprintf(&b, "  %-15s %s (%s)\n", p.Name+":", p.State, p.Path)
	}
	fmt.Fprintf(&b, "  Tickets:    %d\n", len(a.Tickets))
	for _, t := range a.Tickets {
		slice := t.Slice
		if slice == "" {
			slice = "-"
		}
		fmt.Fprintf(&b, "    %s", strings.TrimRight(fmt.Sprintf("%s  %s  %s  %s", t.ID, slice, t.Stage, t.Title), " ")+"\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func installed(c *cli.Call, n Needs) (any, error) {
	project := c.Project
	m, found, err := readManifest(project)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, refusal.Newf("not-installed", "MACH is not installed in %s.", project).
			Then("Install it with install.sh.")
	}
	a := Status{Project: project, Version: m.Version, Program: n.Version, Components: m.Components, Skills: []string{},
		Changed: []string{}, Missing: []string{}, NotRecorded: []string{}, Programs: []ProgramStatus{}, Tickets: []TicketLine{}}
	if a.Components == nil {
		a.Components = []string{}
	}
	skills := map[string]bool{}
	for _, dest := range sortedKeys(m.Files) {
		a.Files++
		if ownCode(dest) {
			a.OwnFiles++
		}
		current, there := fileSHA(project, dest)
		switch {
		case !there:
			a.Missing = append(a.Missing, dest)
		case current != m.Files[dest]:
			a.Changed = append(a.Changed, dest)
		}
		if parts := strings.Split(dest, "/"); len(parts) > 3 && parts[0] == ".claude" && parts[1] == "skills" {
			skills[parts[2]] = true
		}
	}
	a.Skills = sortedKeys(skills)
	s := &session{c: c, n: n, project: project}
	wanted := map[string]bool{}
	recordedSkills := map[string]bool{}
	for dest := range m.Files {
		wanted[dest] = true
		if parts := strings.Split(dest, "/"); len(parts) > 3 && parts[1] == "skills" {
			recordedSkills[strings.Join(parts[:3], "/")] = true
		}
	}
	for _, dest := range s.leftovers(wanted) {
		parts := strings.Split(dest, "/")
		if parts[1] == "skills" && !recordedSkills[strings.Join(parts[:3], "/")] {
			continue // a skill folder the record does not know is not MACH's
		}
		if strings.Contains(dest, "/__pycache__/") || strings.HasSuffix(dest, ".pyc") || filepath.Base(dest) == ".DS_Store" {
			continue
		}
		a.NotRecorded = append(a.NotRecorded, dest)
	}
	for _, d := range append(append([]string{}, a.Changed...), a.Missing...) {
		if ownCode(d) {
			a.Mixed = true
		}
	}
	a.Mixed = a.Mixed || len(a.NotRecorded) > 0

	tracked := trackedOwn(c, project)
	where := blockPath(c, project, excludeKey)
	start, _ := markers(excludeKey)
	text, _ := os.ReadFile(where)
	switch {
	case len(tracked) > 0:
		a.Git = fmt.Sprintf("%d of MACH's files are tracked by Git on this branch. Run  %s install : it takes them out of Git's index, "+
			"keeps them on this computer and leaves the removal for you to commit.", len(tracked), MachDest)
	case where == "":
		a.Git = "this folder is not in a Git repository."
	case strings.Contains(string(text), start):
		a.Git = "MACH's files are kept out of Git on this computer (.git/info/exclude), settings included."
		if m.Settings == shared {
			a.Git = "MACH's files are kept out of Git on this computer (.git/info/exclude); the project's settings are left for Git, to be shared."
		}
	default:
		a.Git = fmt.Sprintf("nothing keeps MACH's files out of Git here. Run  %s install  again.", MachDest)
	}

	a.Programs = append(a.Programs, ProgramStatus{Name: "mach", Path: MachDest, State: s.machState(m)})
	for _, p := range appPrograms {
		state := "not installed"
		_, listed := m.Files[p.dest]
		there := isFile(s.path(p.dest))
		current, _ := fileSHA(project, p.dest)
		switch {
		case !listed && there:
			state = "present, not installed by MACH"
		case listed && !there:
			state = "missing"
		case listed && current == m.Files[p.dest]:
			state = "installed"
		case listed:
			state = "installed, changed since"
		}
		if rec, ok := m.Programs[p.dest]; ok && there {
			state += ", MACH " + rec.Version
		}
		a.Programs = append(a.Programs, ProgramStatus{Name: p.name, Path: p.dest, State: state})
	}

	cells, _ := filepath.Glob(filepath.Join(store.In(project).Tickets(), "*", "cell.json"))
	sort.Strings(cells)
	for _, p := range cells {
		var t TicketLine
		data, err := os.ReadFile(p)
		if err != nil || json.Unmarshal(data, &t) != nil {
			continue
		}
		a.Tickets = append(a.Tickets, t)
	}
	return a, nil
}

// machState is what `installed` says about .factory/bin/mach.
func (s *session) machState(m *Manifest) string {
	path := s.path(MachDest)
	_, listed := m.Files[MachDest]
	switch {
	case !isFile(path):
		if listed {
			return "missing: run install.sh in this project again"
		}
		return "not installed: run install.sh in this project"
	case isPythonScript(path):
		return "the installer of MACH 0.38 is still there, not MACH's program: run install.sh in this project again"
	}
	version := ""
	if s.n.Self != "" && samePath(s.n.Self, path) {
		version = s.n.Version
	} else {
		version = askVersion(s.c, path, s.c.Environ)
	}
	if version == "" {
		return "present, but it does not answer as MACH's program: run install.sh in this project again"
	}
	state := "MACH " + version
	if version == "dev" {
		state = "a local build of MACH"
	}
	if !listed {
		state += ", not installed by MACH"
	} else if current, _ := fileSHA(s.project, MachDest); current != m.Files[MachDest] {
		state += ", changed since"
	}
	if isFile(s.path(PreviousDest)) {
		state += "; the one before is kept (" + MachDest + " upgrade --back)"
	}
	return state
}

// askVersion asks a mach program its version (`version --json`); "" when it does not answer as one.
func askVersion(ctx context.Context, path string, environ []string) string {
	if isPythonScript(path) {
		return "" // MACH 0.38's installer is never run to find out
	}
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{path, "version", "--json"}, Env: environ, Timeout: 10 * time.Second})
	if err != nil || !res.OK() {
		return ""
	}
	var answer struct {
		Version string `json:"version"`
	}
	if json.Unmarshal([]byte(res.Stdout), &answer) == nil && answer.Version != "" {
		return answer.Version
	}
	if words := strings.Fields(strings.SplitN(res.Stdout, "\n", 2)[0]); len(words) == 2 && words[0] == "mach" {
		return words[1]
	}
	return ""
}
