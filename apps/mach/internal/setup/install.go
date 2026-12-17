package setup

import (
	"fmt"
	"io/fs"
	"mach/internal/factory/supervise/policy"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/store"
)

// session is one install or uninstall in one project.
type session struct {
	c       *cli.Call
	n       Needs
	project string
	fsys    fs.FS
	dry     bool
	force   bool
	stamp   string // names this run's backup folder
}

func (s *session) path(dest string) string { return filepath.Join(s.project, filepath.FromSlash(dest)) }

func (s *session) release() release { return release{n: s.n, env: s.c.Env, environ: s.c.Environ} }

// backup saves a file before it is replaced or removed, and returns where it went.
func (s *session) backup(dest string) string {
	target := ".factory/mach-backup-" + s.stamp + "/" + dest
	if !s.dry {
		if data, err := os.ReadFile(s.path(dest)); err == nil {
			info, _ := os.Stat(s.path(dest))
			mode := fs.FileMode(0o644)
			if info != nil {
				mode = info.Mode().Perm()
			}
			_ = place(s.path(target), data, mode)
		}
	}
	return target
}

// Change is one line of what an install or uninstall did.
type Change struct {
	Action string `json:"action"` // create, update, replace, remove, keep, skip, edit, untrack
	Path   string `json:"path"`
	Note   string `json:"note,omitzero"`
}

// Install is the answer of `mach install`.
type Install struct {
	Version    string   `json:"version"`
	Project    string   `json:"project"`
	DryRun     bool     `json:"dry_run"`
	Components []string `json:"components"`
	Changes    []Change `json:"changes"`
	Saved      []string `json:"saved"`   // MACH's own files a person had changed: saved in Backup, then replaced or removed
	Backup     string   `json:"backup"`  // the folder they were saved in; "" when none was
	Skipped    []string `json:"skipped"` // files outside MACH's own that a person changed, left as they were
	Notes      []string `json:"notes"`   // Git, tickets, workspaces, settings, recorded errors
	Programs   []string `json:"programs"`
	Untracked  int      `json:"untracked"` // MACH's files taken out of Git's index
	Edited     []string `json:"edited"`    // files a project may commit, changed to take an older MACH out
	SharedKept bool     `json:"settings_shared_kept"`
	PythonGone int      `json:"python_removed"` // files of MACH 0.38's Python taken out by this install
	Next       []string `json:"next"`
	// MergeMethod is merge.method as this install chose or kept it, and why; absent without the scaffold.
	MergeMethod *MergeChoice `json:"merge_method,omitzero"`
	// Review is the project's review strategy as its settings make it (0.54.0): review.fix_notes and the rest; absent
	// without the scaffold. An install or an upgrade never changes it.
	Review *config.ReviewStrategy `json:"review,omitzero"`
}

func (a Install) Words() string {
	var b strings.Builder
	title := "Installed"
	if a.DryRun {
		title = "Would install"
	}
	fmt.Fprintf(&b, "%s MACH %s in %s\n", title, a.Version, a.Project)
	if len(a.Changes) == 0 {
		b.WriteString("  Everything is already up to date.\n")
	}
	for _, ch := range a.Changes {
		line := fmt.Sprintf("  %-8s %s", ch.Action, ch.Path)
		if ch.Note != "" {
			line += " (" + ch.Note + ")"
		}
		b.WriteString(line + "\n")
	}
	for _, n := range a.Notes {
		b.WriteString("  " + n + "\n")
	}
	if len(a.Saved) > 0 {
		versions := "The changed versions are"
		if len(a.Saved) == 1 {
			versions = "The changed version is"
		}
		if a.DryRun {
			fmt.Fprintf(&b, "\nMACH would replace %d of its own files that had been changed in this project, so that all of MACH's files come "+
				"from version %s. They would be saved in %s/\n", len(a.Saved), a.Version, a.Backup)
		} else {
			fmt.Fprintf(&b, "\nMACH replaced %d of its own files that had been changed in this project, so that all of MACH's files come "+
				"from version %s. %s saved in %s/\n", len(a.Saved), a.Version, versions, a.Backup)
		}
	}
	if len(a.Skipped) > 0 {
		fmt.Fprintf(&b, "\n%d file(s) you changed were left as they are. Run mach install --force to replace them; your versions are backed up first.\n", len(a.Skipped))
	}
	if a.PythonGone > 0 {
		fmt.Fprintf(&b, "\nMACH is one program now, %s. The %d files of the earlier MACH's Python that it no longer needs were removed; "+
			"your tickets, specs and settings were left as they are.\n", MachDest, a.PythonGone)
	}
	if a.SharedKept {
		b.WriteString("\nThis project already keeps .factory/config.json in Git, so its settings stay shared: MACH left them, REVIEW.md, AGENTS.md " +
			"and the verify kit visible to Git. MACH's own files are kept out of Git either way.\n")
	}
	if a.Untracked > 0 || len(a.Edited) > 0 {
		b.WriteString("\nMACH is no longer kept in this project's Git: it is installed for you alone, and an update changes nothing a teammate sees.\n")
		if a.Untracked > 0 {
			fmt.Fprintf(&b, "  %d of MACH's files were taken out of Git's index and stay on this computer. Nothing was committed.\n", a.Untracked)
		}
		if len(a.Edited) > 0 {
			fmt.Fprintf(&b, "  Changed in files this project may commit: %s.\n", strings.Join(a.Edited, ", "))
		}
		if !a.DryRun {
			add := ""
			if len(a.Edited) > 0 {
				add = "git add -- " + strings.Join(a.Edited, " ") + " && "
			}
			fmt.Fprintf(&b, "  To finish, commit the removal:  %sgit commit -m \"Remove MACH from the repository\"\n", add)
			b.WriteString("  A teammate who pulls that commit loses MACH's files from their folder, and installs MACH once to have them back.\n")
		}
	}
	if len(a.Programs) > 0 {
		b.WriteString("\n" + strings.Join(a.Programs, "\n") + "\n")
	}
	if len(a.Next) > 0 {
		b.WriteString("\n" + strings.Join(a.Next, "\n") + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

type installFlags struct {
	dryRun, force, noScaffold, noStudio, noFloor bool
	isolation, mergeMethod                       string
	share                                        *bool // --share-settings / --no-share-settings; nil when neither
}

type boolPointer struct {
	to    **bool
	value bool
}

func (b boolPointer) String() string   { return "" }
func (b boolPointer) IsBoolFlag() bool { return true }
func (b boolPointer) Set(string) error { v := b.value; *b.to = &v; return nil }

// target is the folder an install goes into: --project when it was given, the project the folder is already part of
// when MACH is installed there, and otherwise the folder it is run from (a person installing into one folder of a
// larger repository means that folder).
func target(c *cli.Call) string {
	found, ok := cli.FindProject(c.Dir)
	if c.Project != "" && (!ok || c.Project != found) {
		return c.Project
	}
	for dir := c.Dir; ; {
		if isDir(filepath.Join(dir, ".factory")) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return c.Dir
}

func noFiles() error {
	return refusal.New("no-files", "This build of mach carries no files to install.").
		Then("Build it with  sh apps/mach/build.sh  (or  make mach ) in a MACH checkout, which puts the files in first, " +
			"or install a released mach with install.sh.")
}

// install is `mach install`. 0.38.1's installer also had scaffold, the Factory's files without the skills, for
// MACH installed as a plugin; with that form gone it has no use, and the verb is gone with it.
func install(c *cli.Call, n Needs, f *installFlags) (any, error) {
	fsys := n.files()
	if !Carries(fsys) {
		return nil, noFiles()
	}
	if err := requireGit(c, c.Environ); err != nil {
		return nil, err
	}
	project, err := filepath.Abs(target(c))
	if err != nil {
		return nil, err
	}
	if !isDir(project) {
		return nil, refusal.Newf("not-a-folder", "%s is not a folder.", project).Then("Name the project's folder with --project.")
	}
	if n.Checkout != "" && samePath(project, n.Checkout) {
		return nil, refusal.New("mach-repository", "This folder is the MACH repository itself.").
			Then("Run this from the project you want MACH in, or name it with --project.")
	}
	scaffold, skills := !f.noScaffold, true
	s := &session{c: c, n: n, project: project, fsys: fsys, dry: f.dryRun, force: f.force, stamp: c.Now().UTC().Format("20060102T150405Z")}
	var items []item
	var components []string
	if skills {
		got, err := skillItems(fsys)
		if err != nil {
			return nil, fmt.Errorf("reading the files this mach carries: %w", err)
		}
		items, components = append(items, got...), append(components, "skills")
	}
	where, detail := ticketHome(c, project)
	fresh := !isFile(store.In(project).Config())
	had := ""
	if !fresh {
		had = isolationIn(project)
	}
	isolation := ""
	records := map[string]ProgramRecord{}
	var programNotes []string
	var merge *MergeChoice
	var mergeSaid mergeTold
	if scaffold {
		if isolation, err = chooseIsolation(f.isolation, c.Env, (fresh || had == "") && !f.dryRun, c.Stdin, c.Out.Stderr); err != nil {
			return nil, err
		}
		chosen, said, err := chooseMerge(c, mergeAsk{given: f.mergeMethod, env: c.Env, environ: c.Environ, project: project, fresh: fresh,
			dry: f.dryRun, in: c.Stdin, out: c.Out.Stderr})
		if err != nil {
			return nil, err
		}
		merge, mergeSaid = &chosen, said
		got, err := seedItems(fsys, where, isolation, chosen.Value)
		if err != nil {
			return nil, err
		}
		items, components = append(items, got...), append(components, "scaffold")
		self, rec, err := s.selfItem()
		if err != nil {
			return nil, err
		}
		items = append(items, self)
		records[MachDest] = rec
		for _, p := range appPrograms {
			skip := (p.name == studioProgram.name && f.noStudio) || (p.name == floorProgram.name && f.noFloor)
			it, note, rec := s.appItem(p, skip)
			if it != nil {
				items = append(items, *it)
			}
			if note != "" {
				programNotes = append(programNotes, note)
			}
			if rec != nil {
				records[p.dest] = *rec
			}
		}
	}
	answer, err := s.apply(items, components, records, f.share)
	if err != nil {
		return nil, err
	}
	answer.Programs = programNotes
	for _, note := range []string{worktreeSetting(c, project, s.dry), clearOldErrors(project, n.Version, s.dry)} {
		if note != "" {
			answer.Notes = append(answer.Notes, note)
		}
	}
	if !s.dry {
		// A Factory an earlier MACH turned on here is carried over, so nobody first hears of it when a decision is recorded.
		if renewed, err := policy.Renew(c, policy.System(), project); err != nil {
			answer.Notes = append(answer.Notes, "factory  the Factory's allowed tools could not be carried over to this version ("+err.Error()+"). /mach factory start turns it on again.")
		} else if renewed {
			answer.Notes = append(answer.Notes, policy.RenewedConsent)
		}
	}
	if scaffold {
		answer.Notes = append(answer.Notes, ticketNotes(project, where, detail, fresh, s.dry)...)
		if note := isolationNote(project, isolation, fresh, had, s.dry); note != "" {
			answer.Notes = append(answer.Notes, note)
		}
		if mergeSaid.note != "" {
			answer.Notes = append(answer.Notes, mergeSaid.note)
		}
		answer.MergeMethod = merge
		if cfg, _, err := config.Read(project); err == nil {
			strategy := cfg.Strategy()
			answer.Notes = append(answer.Notes, strategy.InstallLine())
			answer.Review = &strategy
		}
		if !fresh {
			if note := defaultSettings(project, fsys, s.dry); note != "" {
				answer.Notes = append(answer.Notes, note)
			}
		}
	}
	if mergeSaid.closing != "" {
		answer.Next = append(answer.Next, mergeSaid.closing)
	}
	if !s.dry {
		if skills {
			answer.Next = append(answer.Next, "Next: restart Claude Code in this project, then run  /mach doctor  to check the setup.")
		} else {
			answer.Next = append(answer.Next, "Next: run  /mach-intent <your feature idea>")
		}
		answer.Next = append(answer.Next, "See what is installed with  "+MachDest+" installed ; remove MACH with  "+MachDest+" uninstall")
	}
	return answer, nil
}

// selfItem is this program, for .factory/bin/mach, and its record.
func (s *session) selfItem() (item, ProgramRecord, error) {
	if s.n.Self == "" {
		return item{}, ProgramRecord{}, fmt.Errorf("mach cannot tell where its own program file is, so it cannot copy itself into the project")
	}
	data, err := os.ReadFile(s.n.Self)
	if err != nil {
		return item{}, ProgramRecord{}, fmt.Errorf("reading this program (%s) to copy it into the project: %w", s.n.Self, err)
	}
	goos, goarch := s.n.system()
	rec := ProgramRecord{Version: s.n.Version, Asset: machProgram.asset(goos, goarch)}
	switch from, checked := s.c.Env("MACH_INSTALL_SOURCE"), s.c.Env("MACH_INSTALL_CHECKED"); {
	case s.n.Checkout != "":
		rec = ProgramRecord{Version: s.n.Version, Source: LocalBuild, Checked: "not checked (built here)"}
	case from != "" && checked != "":
		rec.Source, rec.Checked = from, checked
	default:
		// Already in place and recorded for this version (an install run again): what the record says still holds.
		if m, found, _ := readManifest(s.project); found && samePath(s.n.Self, s.path(MachDest)) {
			if old, ok := m.Programs[MachDest]; ok && old.Version == s.n.Version && m.Files[MachDest] == sha(data) {
				return item{dest: MachDest, data: data, executable: true}, old, nil
			}
		}
		rec.Source, rec.Checked = "mach run directly", "not checked (mach was run directly, not through install.sh or mach upgrade)"
	}
	return item{dest: MachDest, data: data, executable: true}, rec, nil
}

// installSource says where this MACH came from and how it was checked, for the record.
func (s *session) installSource() *SourceRecord {
	if from, checked := s.c.Env("MACH_INSTALL_SOURCE"), s.c.Env("MACH_INSTALL_CHECKED"); from != "" && checked != "" {
		return &SourceRecord{From: from, Checked: checked}
	}
	if s.n.Checkout != "" {
		return &SourceRecord{From: "a MACH checkout's own build", Checked: "not verified (built here)"}
	}
	return &SourceRecord{From: "mach run directly", Checked: "not verified (mach was run directly, not through install.sh)"}
}

var (
	mkInclude     = regexp.MustCompile(`(?m)^-?include[ \t]+\.factory/mach\.mk[ \t]*\n?`)
	mkSeedComment = "# Created by MACH because this project had no Makefile. It is yours to edit."
	makefiles     = []string{"Makefile", "makefile", "GNUmakefile"}
)

// isPython reports whether a path is one of MACH 0.38's Python files.
func isPython(dest string) bool {
	return strings.HasSuffix(dest, ".py") || strings.Contains(dest, "/__pycache__/")
}

// apply writes the items and brings the project's MACH files to exactly this version (0.38.1: apply).
func (s *session) apply(items []item, components []string, records map[string]ProgramRecord, share *bool) (Install, error) {
	ctx := s.c
	m, _, err := readManifest(s.project)
	if err != nil {
		return Install{}, err
	}
	// .factory/bin/mach of MACH 0.38 was its Python installer: counted as Python when this install replaces it.
	oldInstaller := isPythonScript(s.path(MachDest))
	recorded := map[string]string{}
	for k, v := range m.Files {
		recorded[k] = v
	}
	a := Install{Version: s.n.Version, Project: s.project, DryRun: s.dry, Changes: []Change{}, Saved: []string{}, Skipped: []string{},
		Notes: []string{}, Programs: []string{}, Edited: []string{}, Next: []string{}}
	add := func(action, dest, note string) { a.Changes = append(a.Changes, Change{action, dest, note}) }
	saved := func(dest string) string { a.Saved = append(a.Saved, dest); return s.backup(dest) }
	wanted := map[string]bool{}
	for _, it := range items {
		wanted[it.dest] = true
	}
	write := func(it item) error {
		if s.dry {
			return nil
		}
		mode := fs.FileMode(0o644)
		if it.executable {
			mode = 0o755
		}
		// A new file moved into place, never the old one rewritten: macOS remembers a program's code signature by file,
		// and stops a program whose file was overwritten.
		if err := place(s.path(it.dest), it.data, mode); err != nil {
			return fmt.Errorf("writing %s: %w", it.dest, err)
		}
		return nil
	}

	for _, it := range items {
		next := sha(it.data)
		current, there := fileSHA(s.project, it.dest)
		if _, err := os.Lstat(s.path(it.dest)); err != nil {
			add("create", it.dest, "")
			recorded[it.dest] = next
			if err := write(it); err != nil {
				return a, err
			}
			continue
		}
		if it.seed {
			if _, ok := recorded[it.dest]; !ok {
				add("keep", it.dest, "already exists; yours")
			}
			continue
		}
		if there && current == next {
			recorded[it.dest] = next
			continue
		}
		switch {
		case there && recorded[it.dest] == current:
			add("update", it.dest, "")
			if it.dest == MachDest && oldInstaller {
				a.PythonGone++
			}
		case s.force || ownCode(it.dest):
			add("replace", it.dest, "your version saved to "+saved(it.dest))
		default:
			a.Skipped = append(a.Skipped, it.dest)
			add("skip", it.dest, "changed since it was installed, or not installed by MACH")
			continue
		}
		recorded[it.dest] = next
		if err := write(it); err != nil {
			return a, err
		}
	}

	// Files an earlier version installed that this version does not write.
	var scopes []string
	if slices.Contains(components, "skills") {
		scopes = append(scopes, ".claude/")
	}
	if slices.Contains(components, "scaffold") {
		scopes = append(scopes, ".factory/")
	}
	var removed []string
	for _, dest := range sortedKeys(recorded) {
		if wanted[dest] {
			continue
		}
		_, seed := seeds[dest]
		inScope := false
		for _, sc := range scopes {
			inScope = inScope || strings.HasPrefix(dest, sc)
		}
		if !inScope || seed {
			continue
		}
		current, there := fileSHA(s.project, dest)
		switch {
		case there && current != recorded[dest] && ownCode(dest):
			add("remove", dest, "no longer part of MACH; your version saved to "+saved(dest))
			removed = append(removed, dest)
		case there && current != recorded[dest]:
			add("keep", dest, "no longer part of MACH, but you changed it")
		default:
			add("remove", dest, "no longer part of MACH")
			if there {
				removed = append(removed, dest)
			}
		}
		delete(recorded, dest)
	}
	// What else is in MACH's own folders is not part of this version: an older MACH's file no record lists, or Python's
	// compiled copies. It goes, so what is left is exactly this version; a file that is not a cache is saved first.
	var strays []string
	if slices.Contains(components, "skills") {
		strays = append(strays, s.leftovers(wanted)...)
	}
	if slices.Contains(components, "scaffold") {
		strays = append(strays, s.binLeftovers(recorded)...)
	}
	for _, dest := range strays {
		if slices.Contains(removed, dest) {
			continue // a dry run leaves it on disk
		}
		cache := strings.Contains(dest, "/__pycache__/") || strings.HasSuffix(dest, ".pyc") || filepath.Base(dest) == ".DS_Store"
		switch {
		case cache:
		case filepath.Base(dest) == filepath.Base(newDest):
			add("remove", dest, "a download left by an earlier upgrade")
		default:
			add("remove", dest, fmt.Sprintf("not part of MACH %s; saved to %s", s.n.Version, saved(dest)))
		}
		removed = append(removed, dest)
	}
	for _, dest := range removed {
		if isPython(dest) {
			a.PythonGone++
		}
		if !s.dry {
			if err := os.Remove(s.path(dest)); err != nil && !os.IsNotExist(err) {
				return a, fmt.Errorf("removing %s: %w", dest, err)
			}
		}
	}
	s.prune(removed)

	shareSettings := m.Settings == shared
	if share != nil {
		shareSettings = *share
	}
	if slices.Contains(components, "scaffold") {
		if err := s.takeOutOlder(&a, m, recorded); err != nil {
			return a, err
		}
		if !shareSettings && share == nil && settingsTracked(ctx, s.project) {
			shareSettings, a.SharedKept = true, true // the project already commits its MACH settings: they stay shared
		}
		for _, name := range blockOrder {
			p := blockPath(ctx, s.project, name)
			if p == "" {
				continue // not in a Git repository: nothing to keep MACH's files out of (the git note says so)
			}
			old, err := os.ReadFile(p)
			existed := err == nil
			var body string
			if name == excludeKey {
				if body, err = excludeBody(ctx, s.project, s.fsys, recorded, shareSettings); err != nil {
					return a, err
				}
			} else {
				data, err := fs.ReadFile(s.fsys, "templates/claude-block.md")
				if err != nil {
					return a, err
				}
				body = string(data)
			}
			next := withBlock(string(old), name, body)
			if next != string(old) {
				action := "create"
				if existed {
					action = "update"
				}
				add(action, name, "MACH's section between '"+blockStart+"' and '"+blockEnd+"'")
				if !s.dry {
					if err := store.WriteFile(p, []byte(next), 0o644); err != nil {
						return a, fmt.Errorf("writing %s: %w", name, err)
					}
				}
			}
			if _, ok := m.Blocks[name]; !ok {
				m.Blocks[name] = BlockRecord{Created: !existed}
			}
		}
		for _, folder := range DataDirs {
			if !isDir(s.path(folder)) {
				add("create", folder+"/", "")
				if !s.dry {
					if err := os.MkdirAll(s.path(folder), 0o755); err != nil {
						return a, err
					}
				}
			}
		}
	}

	now := store.Stamp(s.c.Now())
	if m.InstalledAt == "" {
		m.InstalledAt = now
	}
	m.Version, m.UpdatedAt, m.Files = s.n.Version, now, recorded
	for _, c := range components {
		if !slices.Contains(m.Components, c) {
			m.Components = append(m.Components, c)
		}
	}
	sort.Strings(m.Components)
	if slices.Contains(components, "scaffold") {
		m.Settings = personal
		if shareSettings {
			m.Settings = shared
		}
	}
	m.Source = s.installSource()
	programs := map[string]ProgramRecord{}
	for dest, rec := range m.Programs {
		if _, ok := recorded[dest]; ok {
			programs[dest] = rec
		}
	}
	for dest, rec := range records {
		if _, ok := recorded[dest]; ok {
			programs[dest] = rec
		}
	}
	m.Programs = programs
	if !s.dry {
		if err := writeManifest(s.project, m); err != nil {
			return a, fmt.Errorf("writing the install record: %w", err)
		}
	}
	a.Components = m.Components
	if len(a.Saved) > 0 {
		a.Backup = ".factory/mach-backup-" + s.stamp
	}

	// An earlier MACH that was committed to the project: its files leave Git's index and stay on disk. Never committed.
	if slices.Contains(components, "scaffold") {
		if tracked := trackedOwn(ctx, s.project); len(tracked) > 0 {
			a.Untracked = len(tracked)
			add("untrack", fmt.Sprintf("%d files", len(tracked)), "MACH's files Git tracked here stay on this computer; the removal is staged, not committed")
			if !s.dry {
				for start := 0; start < len(tracked); start += 200 {
					batch := tracked[start:min(start+200, len(tracked))]
					gitSays(ctx, s.project, append([]string{"rm", "--cached", "--quiet", "--ignore-unmatch", "--"}, batch...)...)
				}
			}
		}
	}
	return a, nil
}

// takeOutOlder removes what an older MACH put in files a project commits: its sections in CLAUDE.md and .gitignore, and
// the Makefile line that included .factory/mach.mk.
func (s *session) takeOutOlder(a *Install, m *Manifest, recorded map[string]string) error {
	for _, name := range legacyOrder {
		old, err := os.ReadFile(s.path(name))
		if err == nil {
			next := stripBlock(string(old), name)
			if next != string(old) {
				gone := m.Blocks[name].Created && strings.TrimSpace(next) == ""
				a.Edited = append(a.Edited, name)
				if gone {
					a.Changes = append(a.Changes, Change{"remove", name, "it held only MACH's section"})
				} else {
					a.Changes = append(a.Changes, Change{"edit", name, "MACH's section taken out: it is kept out of Git now"})
				}
				if !s.dry {
					if gone {
						err = os.Remove(s.path(name))
					} else {
						err = store.WriteFile(s.path(name), []byte(next), 0o644)
					}
					if err != nil {
						return fmt.Errorf("taking MACH's section out of %s: %w", name, err)
					}
				}
			}
		}
		delete(m.Blocks, name)
	}
	for _, name := range makefiles {
		old, err := os.ReadFile(s.path(name))
		if err == nil {
			next := mkInclude.ReplaceAllString(string(old), "")
			if next != string(old) {
				// MACH's own seed, told by what it holds: a clone has no record of it.
				gone := strings.TrimSpace(strings.ReplaceAll(next, mkSeedComment, "")) == ""
				a.Edited = append(a.Edited, name)
				if gone {
					a.Changes = append(a.Changes, Change{"remove", name, "MACH created it, and it held nothing else"})
				} else {
					a.Changes = append(a.Changes, Change{"edit", name, "the line that included " + machMK + " taken out"})
				}
				if !s.dry {
					if gone {
						err = os.Remove(s.path(name))
					} else {
						err = store.WriteFile(s.path(name), []byte(next), 0o644)
					}
					if err != nil {
						return fmt.Errorf("taking MACH's line out of %s: %w", name, err)
					}
				}
			}
		}
		delete(recorded, name) // a Makefile is the project's own from here on
	}
	return nil
}

// leftovers are files in MACH's own folders under .claude that this version does not write, whoever put them there.
func (s *session) leftovers(wanted map[string]bool) []string {
	var found []string
	roots := []string{".claude/skills/mach"}
	for _, pattern := range []string{".claude/skills/mach-*", ".claude/agents/mach-*", ".claude/workflows/mach-*"} {
		matches, _ := filepath.Glob(s.path(pattern))
		for _, p := range matches {
			rel, _ := filepath.Rel(s.project, p)
			roots = append(roots, filepath.ToSlash(rel))
		}
	}
	for _, root := range roots {
		_ = filepath.WalkDir(s.path(root), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(s.project, p)
			if dest := filepath.ToSlash(rel); !wanted[dest] {
				found = append(found, dest)
			}
			return nil
		})
	}
	sort.Strings(found)
	return slices.Compact(found)
}

// binLeftovers are files in .factory/bin an earlier MACH left that no record lists: an upgrade.s download that
// never answered.
func (s *session) binLeftovers(recorded map[string]string) []string {
	entries, err := os.ReadDir(s.path(".factory/bin"))
	if err != nil {
		return nil
	}
	var found []string
	for _, e := range entries {
		dest := ".factory/bin/" + e.Name()
		if _, ok := recorded[dest]; ok || !e.Type().IsRegular() {
			continue
		}
		if dest == newDest {
			found = append(found, dest)
		}
	}
	return found
}

// prune removes the folders that removing files left empty, up to the project's folder.
func (s *session) prune(removed []string) {
	var folders []string
	for _, dest := range removed {
		folders = append(folders, filepath.Dir(s.path(dest)))
	}
	s.pruneFolders(folders)
}

// pruneFolders removes each folder that is empty, and its parents that become empty, up to the project's folder.
func (s *session) pruneFolders(given []string) {
	if s.dry {
		return
	}
	folders := map[string]bool{}
	for _, f := range given {
		folders[f] = true
	}
	list := make([]string, 0, len(folders))
	for f := range folders {
		list = append(list, f)
	}
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	for _, folder := range list {
		for folder != s.project && strings.HasPrefix(folder, s.project+string(filepath.Separator)) {
			entries, err := os.ReadDir(folder)
			if err != nil || len(entries) > 0 {
				break
			}
			if os.Remove(folder) != nil {
				break
			}
			folder = filepath.Dir(folder)
		}
	}
}
