package checks

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/station/build/plan"
	"mach/internal/station/build/report"
	"mach/internal/station/build/suite"
	"mach/internal/store"
	"mach/internal/work"
)

// Installs are what install recorded on a task (its installs[]), oldest first.
func Installs(t *core.Task) []report.Install {
	var out []report.Install
	core.Decode(t.Installs, &out)
	return out
}

// InstalledFiles are the files install changed for this task, from its record: its step commits them without a reason.
// 0.38.1: build.py installed_files.
func InstalledFiles(t *core.Task) map[string]bool {
	found := map[string]bool{}
	for _, item := range Installs(t) {
		for _, name := range item.Changed {
			found[name] = true
		}
	}
	return found
}

// FileDigests are the working copy's dependency files, each with a digest of what it holds now ("" when it cannot be
// read). 0.38.1: build.py file_digests.
func FileDigests(b *core.Build, workDir string) map[string]string {
	found := map[string]string{}
	for _, name := range suite.DependencyFiles(b, workDir) {
		data, err := os.ReadFile(filepath.Join(workDir, name))
		if err != nil {
			found[name] = ""
			continue
		}
		sum := sha256.Sum256(data)
		found[name] = hex.EncodeToString(sum[:])
	}
	return found
}

func managerNames() []string {
	var names []string
	for _, m := range work.Managers {
		names = append(names, m.Name)
	}
	return names
}

// ChooseManager is the package manager for one folder of the working copy: the one the plan or --manager names, else
// the only one the folder's lockfile (or manifest) shows. Refused, saying what can be done, when there is none
// (no-package-manager) or more than one (package-manager-unclear). 0.38.1: build.py choose_manager.
func ChooseManager(b *core.Build, folder, named string) (string, error) {
	if named != "" {
		return named, nil
	}
	found := work.DetectManagers(filepath.Join(b.Work(), folder))
	where := folder + " in the ticket's working copy"
	if folder == "." || folder == "" {
		where = "the top of the ticket's working copy"
	}
	if len(found) == 0 {
		return "", refusal.Newf("no-package-manager", "No package manager MACH can run is in use at %s: it has no lockfile or manifest of %s. Nothing "+
			"was installed.", where, strings.Join(managerNames(), ", ")).Then("If the manifest is in a folder below, the plan says so with `in <folder>`, " +
			"and if the project uses another manager, add the package by hand in this task's files and the step commits it with them (a file the " +
			`task was not given needs --allow-extra "<why>").`)
	}
	if len(found) > 1 {
		return "", refusal.Newf("package-manager-unclear", "%s holds the manifests of more than one package manager (%s), so MACH cannot tell "+
			"which one this package belongs to. Nothing was installed.", strings.ToUpper(where[:1])+where[1:], strings.Join(found, ", ")).
			Then(fmt.Sprintf("Run this again naming one: %s install %s <task> --manager %s.", core.Cmd, b.ID, found[0]))
	}
	return found[0], nil
}

// SplitName is a package as the builder names it on the command line: its name, with any version written after it
// left off (a scoped npm name keeps its leading @). 0.38.1: build.py split_name.
func SplitName(given string) string {
	if !(len(given) > 1 && strings.Contains(given[1:], "@")) && !strings.Contains(given, "==") {
		return given
	}
	spec := strings.TrimSpace(given)
	if name, _, ok := strings.Cut(spec, "=="); ok {
		return strings.TrimSpace(name)
	}
	if at := strings.LastIndex(spec, "@"); at > 0 {
		return strings.TrimSpace(spec[:at])
	}
	return spec
}

// SpecWords is a package at its version, as the answers name it. 0.38.1: build.py spec_words.
func SpecWords(name, version string) string { return name + "@" + version }

func specList(items []work.Dependency) string {
	words := make([]string, len(items))
	for i, d := range items {
		words[i] = SpecWords(d.Name, d.Version)
	}
	return strings.Join(words, ", ")
}

// NotDeclaredNext is what can be done when the plan does not declare a package the task needs. 0.38.1: build.py
// not_declared_next.
func NotDeclaredNext(b *core.Build) string {
	if b.Record.Loop > 0 {
		return "In a revision round, add the package by hand in this task's files and the step commits it with them (a manifest the task " +
			`was not given needs --allow-extra "<why>"), so the reviewers see it.`
	}
	return "If this task needs another package, report it as a plan defect, naming the package and its exact version; or add it by hand " +
		`in this task's files, which the step commits with them (a manifest the task was not given needs --allow-extra "<why>").`
}

// InstallAnswer is the install command's answer.
type InstallAnswer struct {
	Status    string   `json:"status"` // "INSTALLED"
	Task      string   `json:"task"`
	Installed []string `json:"installed"`
	Commands  []string `json:"commands"`
	Changed   []string `json:"changed"`
	Committed string   `json:"committed"`
	Note      string   `json:"note,omitzero"`
}

// Words says the answer to a person.
func (a *InstallAnswer) Words() string {
	out := fmt.Sprintf("%s: installed %s.\nChanged: %s.\n%s", a.Task, strings.Join(a.Installed, ", "), listOr(a.Changed, "no file"), a.Committed)
	if a.Note != "" {
		out += "\n" + a.Note
	}
	return out
}

// Install installs, in the open task, exactly the packages the plan declares for it, each at its pinned version, with
// the manager the plan or --manager names or the folder's lockfile shows. packages narrows it to some of them (each
// must be declared). What is installed is recorded on the task and counts as the working copy's setup; nothing is
// committed. 0.38.1: build.py cmd_install.
func Install(b *core.Build, taskID string, packages []string, manager string) (*InstallAnswer, error) {
	task, err := openTask(b, taskID, "install", "install a package for", "")
	if err != nil {
		return nil, err
	}
	var declared []work.Dependency
	if data, err := os.ReadFile(b.File("plan.md")); err == nil {
		declared = work.Declared(string(data), task.ID)
	}
	if len(packages) > 0 {
		var unknown []string
		names := map[string]bool{}
		for _, given := range packages {
			name := SplitName(given)
			names[name] = true
			if !slices.ContainsFunc(declared, func(d work.Dependency) bool { return d.Name == name }) {
				unknown = append(unknown, given)
			}
		}
		if len(unknown) > 0 {
			those := ""
			if len(declared) > 0 {
				those = fmt.Sprintf("; for %s that is %s", task.ID, specList(declared))
			}
			return nil, refusal.Newf("not-declared", "The plan does not declare %s for %s, so nothing was installed. MACH installs only what the plan "+
				"declares, pinned to an exact version%s.", strings.Join(unknown, ", "), task.ID, those).Then(NotDeclaredNext(b))
		}
		declared = slices.DeleteFunc(declared, func(d work.Dependency) bool { return !names[d.Name] })
	}
	if len(declared) == 0 {
		return nil, refusal.Newf("not-declared", "The plan declares no package for %s, so nothing was installed. MACH installs only what the plan's "+
			"'## Dependencies' section gives a task, pinned to an exact version.", task.ID).Then(NotDeclaredNext(b))
	}
	type group struct {
		folder, manager string
		dev             bool
		items           []work.Dependency
	}
	var groups []*group
	for _, d := range declared {
		named := d.Manager
		if named == "" {
			named = manager
		}
		m, err := ChooseManager(b, d.Folder, named)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(groups, func(g *group) bool { return g.folder == d.Folder && g.manager == m && g.dev == d.Dev })
		if i < 0 {
			groups = append(groups, &group{folder: d.Folder, manager: m, dev: d.Dev})
			i = len(groups) - 1
		}
		groups[i].items = append(groups[i].items, d)
	}
	for _, g := range groups {
		if m, _ := work.ManagerNamed(g.manager); g.dev && !m.HasDev {
			return nil, refusal.Newf("no-dev-dependencies", "%s has no development dependencies, so %s cannot be added as one. Nothing was installed.",
				g.manager, specList(g.items)).Then("It is added as an ordinary dependency when the plan's line leaves out (dev); until then this task can add it by hand in its own files.")
		}
	}
	s := suite.New(b, suite.Hooks{})
	var done []report.Install
	workDir := b.Work()
	for _, g := range groups {
		before := FileDigests(b, workDir)
		words := work.InstallCommand(g.manager, g.items, g.dev)
		quoted := make([]string, len(words))
		for i, w := range words {
			quoted[i] = shellQuote(w)
		}
		command := strings.Join(quoted, " ")
		ran, err := b.RunCommand(command, time.Duration(s.SetupTimeout())*time.Second, filepath.Join(workDir, g.folder))
		if err != nil {
			return nil, err
		}
		after := FileDigests(b, workDir)
		changed := []string{}
		for _, name := range union(keys(before), keys(after)) {
			was, inBefore := before[name]
			now, inAfter := after[name]
			if inBefore != inAfter || was != now {
				changed = append(changed, name)
			}
		}
		record := report.Install{Manager: g.manager, Folder: g.folder, Command: command, ExitCode: ran.ExitCode, Seconds: ran.Seconds,
			Changed: changed, At: b.Stamp(), Loop: b.Record.Loop}
		if b.Kind == core.LaneBuild {
			record.Lane = b.LaneName
		}
		for _, d := range g.items {
			record.Packages = append(record.Packages, report.Package{Name: d.Name, Version: d.Version, Dev: d.Dev})
		}
		if !ran.Passed {
			if err := KeepInstalls(b, task, done); err != nil {
				return nil, err
			}
			in := ""
			if g.folder != "." && g.folder != "" {
				in = " (" + g.folder + ")"
			}
			left := "It changed no file. "
			if len(changed) > 0 {
				left = "What it changed is left as it is, uncommitted. "
			}
			return nil, refusal.Newf("install-failed", "%s could not install %s in the ticket's working copy%s: it ended with exit code %d. %s"+
				"If it failed for a passing reason (a network error, say), run this again. If the version does not exist, the plan's pin is wrong: "+
				"report it as a plan defect, naming the package and the version.\n%s", g.manager, specList(g.items), in, ran.ExitCode, left, ran.OutputTail)
		}
		done = append(done, record)
	}
	if err := KeepInstalls(b, task, done); err != nil {
		return nil, err
	}
	answer := &InstallAnswer{Status: "INSTALLED", Task: task.ID, Installed: []string{}, Commands: []string{},
		Committed: fmt.Sprintf("Nothing. %s %s %s %s commits the manifest and lockfile with the task, without a reason, and the reviewers see what was installed.",
			core.Cmd, plan.StepFor[task.Kind], b.ID, task.ID)}
	var changed, notes []string
	for _, item := range done {
		var specs []string
		for _, p := range item.Packages {
			word := SpecWords(p.Name, p.Version)
			specs = append(specs, word)
			if p.Dev {
				word += " (dev)"
			}
			answer.Installed = append(answer.Installed, word)
		}
		answer.Commands = append(answer.Commands, item.Command)
		changed = append(changed, item.Changed...)
		if m, _ := work.ManagerNamed(item.Manager); !m.Records {
			notes = append(notes, fmt.Sprintf("%s records nothing in the project's files: add %s to the requirements file in this task's files, "+
				"so the step commits it.", item.Manager, strings.Join(specs, ", ")))
		}
	}
	answer.Changed = union(changed, nil)
	answer.Note = strings.Join(notes, " ")
	return answer, nil
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// KeepInstalls records what was installed on the task, counts it as the working copy's setup for the dependency files
// it leaves (when a setup command is recorded), saves the build and records the gate. Nothing done is nothing kept.
// 0.38.1: build.py keep_installs.
func KeepInstalls(b *core.Build, task *core.Task, done []report.Install) error {
	if len(done) == 0 {
		return nil
	}
	all := append(Installs(task), done...)
	task.Installs = core.Raw(all)
	s := suite.New(b, suite.Hooks{})
	if command := s.SetupCommand(); command != "" {
		workDir := b.Work()
		runs := suite.SetupRuns(b.Record)
		secs := 0.0
		for _, item := range done {
			secs += item.Seconds
		}
		files := suite.DependencyFiles(b, workDir)
		if files == nil {
			files = []string{}
		}
		run := suite.SetupRun{Command: command, Fingerprint: suite.DependencyFingerprint(b, workDir), Files: files,
			Checkout: suite.CheckoutIdentity(workDir), At: b.Stamp(), Seconds: core.Round1(secs),
			Rest: store.Rest{"by": core.Raw(fmt.Sprintf("%s install for %s", core.Cmd, task.ID))}}
		runs[workDir] = run
		if err := b.Record.SetExtra("setup_runs", runs); err != nil {
			return err
		}
	}
	if err := b.Save(); err != nil {
		return err
	}
	count := 0
	for _, item := range done {
		count += len(item.Packages)
	}
	more := map[string]any{"task": task.ID, "packages": count}
	if b.Kind == core.LaneBuild {
		more["lane"] = b.LaneName
	}
	b.Gate("build.install", "pass", "", false, more)
	return nil
}

// InstallsReport is every install of this build, for the reviewers: the task, the packages at their versions, the
// command and the files it changed. 0.38.1: build.py installs_report.
func InstallsReport(rec *core.Record) []report.Install {
	var out []report.Install
	for i := range rec.Tasks {
		for _, item := range Installs(&rec.Tasks[i]) {
			item.Task = rec.Tasks[i].ID
			out = append(out, item)
		}
	}
	return out
}

// EntryPoints is the builder's entry points note in the ticket's folder: the verifier's way in, without reading the code.
const EntryPoints = "entry-points.md"

// KeepEntryPoints copies the builder's entry points note (routes, commands, screens, how to sign in, test accounts) into
// the ticket's folder for the verify station: source is the path given at the finish, read against dir (where the
// command was run) or, when not there, against the working copy; "" gives none. A note given again replaces the last
// one; none given keeps any earlier one. It never refuses the finish. Returns EntryPoints when the ticket has one, else
// "". 0.38.1: build.py keep_entry_points.
func KeepEntryPoints(b *core.Build, source, dir string) string {
	target := b.File(EntryPoints)
	if source != "" {
		path := source
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, source)
			if !isFile(path) && isFile(filepath.Join(b.Work(), source)) {
				path = filepath.Join(b.Work(), source)
			}
		}
		if data, err := os.ReadFile(path); err == nil {
			if text := strings.TrimSpace(strings.ToValidUTF8(string(data), "�")); text != "" {
				_ = os.WriteFile(target, []byte(cutRunes(text, 20000)+"\n"), 0o644)
			}
		}
	}
	if isFile(target) {
		return EntryPoints
	}
	return ""
}
