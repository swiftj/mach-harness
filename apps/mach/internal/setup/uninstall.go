package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/store"
)

// Uninstall is the answer of `mach uninstall`.
type Uninstall struct {
	Project   string   `json:"project"`
	DryRun    bool     `json:"dry_run"`
	Installed bool     `json:"installed"` // false: there was no install record, and nothing was done
	Changes   []Change `json:"changes"`
	Kept      []string `json:"kept"` // files a person changed, left in place
	Data      []string `json:"data"` // the project's own data folders, left in place
}

func (a Uninstall) Words() string {
	if !a.Installed {
		return fmt.Sprintf("MACH is not installed in %s (no %s).", a.Project, ManifestPath)
	}
	var b strings.Builder
	title := "Removed"
	if a.DryRun {
		title = "Would remove"
	}
	fmt.Fprintf(&b, "%s MACH from %s\n", title, a.Project)
	if len(a.Changes) == 0 {
		b.WriteString("  Nothing to remove.\n")
	}
	for _, ch := range a.Changes {
		line := fmt.Sprintf("  %-8s %s", ch.Action, ch.Path)
		if ch.Note != "" {
			line += " (" + ch.Note + ")"
		}
		b.WriteString(line + "\n")
	}
	if len(a.Kept) > 0 {
		fmt.Fprintf(&b, "\n%d changed file(s) were kept. Run mach uninstall --force to remove them; they are backed up first.\n", len(a.Kept))
	}
	if len(a.Data) > 0 {
		var shown []string
		for _, d := range a.Data {
			shown = append(shown, d+"/")
		}
		b.WriteString("\nLeft in place because it is your project's data: " + strings.Join(shown, ", ") + "\n")
		for _, d := range a.Data {
			if d == ".factory/worktrees" {
				b.WriteString("Open tickets have Git worktrees there. List them with 'git worktree list'; remove one with 'git worktree remove <path>'.\n")
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// uninstall removes everything MACH installed that has not been changed since; with force, changed files too, backed up
// first. Records are never touched (0.38.1: cmd_uninstall).
func uninstall(c *cli.Call, n Needs, dry, force bool) (any, error) {
	project := c.Project
	if project == "" {
		project = c.Dir
	}
	s := &session{c: c, n: n, project: project, dry: dry, force: force, stamp: c.Now().UTC().Format("20060102T150405Z")}
	m, found, err := readManifest(project)
	if err != nil {
		return nil, err
	}
	a := Uninstall{Project: project, DryRun: dry, Installed: found, Changes: []Change{}, Kept: []string{}, Data: []string{}}
	if !found {
		return a, nil
	}
	remaining := map[string]string{}
	var parents, scripts []string
	dests := sortedKeys(m.Files)
	// The program that is running is removed last.
	sort.SliceStable(dests, func(i, j int) bool { return dests[i] != MachDest && dests[j] == MachDest })
	remove := func(dest, note string) {
		a.Changes = append(a.Changes, Change{"remove", dest, note})
		parents = append(parents, filepath.Dir(s.path(dest)))
		if strings.HasSuffix(dest, ".py") {
			scripts = append(scripts, dest)
		}
		if !dry {
			_ = os.Remove(s.path(dest))
		}
	}
	for _, dest := range dests {
		current, there := fileSHA(project, dest)
		if !there {
			continue
		}
		if current != m.Files[dest] {
			if !force {
				a.Kept = append(a.Kept, dest)
				remaining[dest] = m.Files[dest]
				a.Changes = append(a.Changes, Change{"keep", dest, "you changed it"})
				continue
			}
			remove(dest, "your version saved to "+s.backup(dest))
			continue
		}
		remove(dest, "")
	}
	// What else MACH keeps beside its program goes with it: the program before the last upgrade, an upgrade's download,
	// and 0.38's switches and installer.
	if entries, err := os.ReadDir(s.path(".factory/bin")); err == nil {
		for _, e := range entries {
			dest := ".factory/bin/" + e.Name()
			if _, listed := m.Files[dest]; listed || !e.Type().IsRegular() {
				continue
			}
			if dest == PreviousDest || dest == newDest || dest == installerDest || switchFile.MatchString(e.Name()) ||
				(dest == MachDest && !isPythonScript(s.path(dest))) {
				remove(dest, "")
			}
		}
	}
	a.Changes = append(a.Changes, s.removeCaches(scripts)...)

	for _, name := range sortedKeys(m.Blocks) {
		if _, ok := blockMarks[name]; !ok {
			if _, ok := legacyMarks[name]; !ok {
				continue
			}
		}
		p := blockPath(c, project, name)
		if p == "" {
			continue
		}
		old, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		next := stripBlock(string(old), name)
		if next == string(old) {
			continue
		}
		if m.Blocks[name].Created && strings.TrimSpace(next) == "" {
			a.Changes = append(a.Changes, Change{"remove", name, ""})
			if !dry {
				_ = os.Remove(p)
			}
		} else {
			a.Changes = append(a.Changes, Change{"edit", name, "MACH's section removed"})
			if !dry {
				if err := store.WriteFile(p, []byte(next), 0o644); err != nil {
					return nil, fmt.Errorf("taking MACH's section out of %s: %w", name, err)
				}
			}
		}
	}
	for _, folder := range DataDirs {
		if entries, err := os.ReadDir(s.path(folder)); err == nil && len(entries) > 0 {
			a.Data = append(a.Data, folder)
		}
	}
	if !dry {
		if len(remaining) > 0 {
			m.Files = remaining
			if err := writeManifest(project, m); err != nil {
				return nil, fmt.Errorf("writing the install record: %w", err)
			}
		} else if err := os.Remove(s.path(ManifestPath)); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	folders := parents
	for _, f := range DataDirs {
		folders = append(folders, s.path(f))
	}
	s.pruneFolders(append(folders, s.path(".factory")))
	return a, nil
}

// removeCaches removes Python's compiled copies of the scripts an uninstall removed (__pycache__/<name>.*.pyc), which
// running them under MACH 0.38 left beside them. Nothing else in a __pycache__ folder is touched.
func (s *session) removeCaches(scripts []string) []Change {
	stems := map[string]map[string]bool{}
	for _, dest := range scripts {
		cache := filepath.Join(filepath.Dir(s.path(dest)), "__pycache__")
		if stems[cache] == nil {
			stems[cache] = map[string]bool{}
		}
		stems[cache][strings.TrimSuffix(filepath.Base(dest), ".py")] = true
	}
	var out []Change
	for _, cache := range sortedKeys(stems) {
		entries, err := os.ReadDir(cache)
		if err != nil {
			continue
		}
		var compiled []string
		for _, e := range entries {
			stem, _, _ := strings.Cut(e.Name(), ".")
			if strings.HasSuffix(e.Name(), ".pyc") && stems[cache][stem] {
				compiled = append(compiled, filepath.Join(cache, e.Name()))
			}
		}
		if len(compiled) == 0 {
			continue
		}
		rel, _ := filepath.Rel(s.project, cache)
		what := "compiled copies"
		if len(compiled) == 1 {
			what = "compiled copy"
		}
		out = append(out, Change{"remove", filepath.ToSlash(rel) + "/", fmt.Sprintf("%d %s of the scripts above", len(compiled), what)})
		if !s.dry {
			for _, p := range compiled {
				_ = os.Remove(p)
			}
			_ = os.Remove(cache) // only when empty
		}
	}
	return out
}

func refuseNotInstalled(project string) error {
	return refusal.Newf("not-installed", "MACH is not installed in %s, so it keeps no programs there.", project).
		Then("Install MACH in this project with install.sh (or /mach:init with the plugin), then run this again.")
}
