package build

// build.py's "dependencies the plan adds": install, and what the finish reports beside it (the installs, the entry points
// note, the ADRs).
//
// dependencies_module() is not ported: it refuses only when the intent station's dependencies.py could not be imported,
// and the Go program has the dependencies package built in, so that refusal cannot happen.

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"unicode/utf8"

	"mach/station/internal/adr"
	"mach/station/internal/dependencies"
	"mach/station/internal/pyjson"
)

// InstalledFiles is installed_files(task): the files `install` changed for this task, from its record (a set).
func InstalledFiles(task *pyjson.Map) map[string]bool {
	out := map[string]bool{}
	for _, raw := range pyjson.List(task.Get("installs")) {
		item := pyjson.Dict(raw)
		if item == nil {
			continue
		}
		for _, name := range pyjson.List(item.Get("changed")) {
			out[pyjson.PyStr(name)] = true
		}
	}
	return out
}

// FileDigests is file_digests(work): each dependency file of the checkout with the sha256 of what it holds now (None when
// it cannot be read), in dependency_files' order.
func FileDigests(work string) *pyjson.Map {
	found := pyjson.NewMap()
	for _, name := range needDependencyFiles(work) {
		data, err := os.ReadFile(pyjson.Join(work, name))
		if err != nil {
			found.Set(name, nil)
			continue
		}
		sum := sha256.Sum256(data)
		found.Set(name, hex.EncodeToString(sum[:]))
	}
	return found
}

// upperFirst is s[0].upper() + s[1:] for the first code point.
func upperFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return strings.ToUpper(string(r)) + s[size:]
}

// ChooseManager is choose_manager(cell, folder, named): the package manager for one folder of the checkout, the one
// named ("" is None) or else the only one the folder shows.
func ChooseManager(cell *Cell, folder, named string) (string, error) {
	place := pyjson.Join(cell.Work(), folder)
	if named != "" {
		return named, nil
	}
	found := dependencies.Detect(place)
	where := folder + " in the ticket's checkout"
	if folder == "." || folder == "" {
		where = "the top of the ticket's checkout"
	}
	if len(found) == 0 {
		return "", Refuse("No package manager MACH can run is in use at "+where+": it has no lockfile or manifest of "+strings.Join(dependencies.Order, ", ")+". Nothing "+
			"was installed. If the manifest is in a folder below, the plan says so with `in <folder>`, and if the project uses "+
			"another manager, add the package by hand in this task's files and the step commits it with them (a file the task "+
			"was not given needs --allow-extra \"<why>\").", "no-package-manager")
	}
	if len(found) > 1 {
		return "", Refuse(upperFirst(where)+" holds the manifests of more than one package manager ("+strings.Join(found, ", ")+"), so MACH cannot tell which one this "+
			"package belongs to. Nothing was installed. Run this again naming one: build.py install "+cell.TicketID+" <task> --manager "+
			found[0]+".", "package-manager-unclear")
	}
	return found[0], nil
}

// installGroup is one key of cmd_install's groups: (folder, manager, dev).
type installGroup struct {
	folder, manager string
	dev             bool
}

func specList(items []dependencies.Entry) string {
	words := make([]string, len(items))
	for i, item := range items {
		words[i] = SpecWords(item)
	}
	return strings.Join(words, ", ")
}

// CmdInstall is cmd_install: install, in the open task, exactly the packages the plan declares for it, each at its
// pinned version.
func CmdInstall(cell *Cell, args *Args) (int, error) {
	cell, task, err := openTaskOf(cell, args, "install", "install a package for", "nothing is installed for it",
		func(first string) string { return "build.py install " + cell.TicketID + " " + first + "." })
	if err != nil {
		return 0, err
	}
	id := pyjson.PyStr(Key(task, "id"))
	plan := pyjson.Join(cell.Root, "plan.md")
	declared := []dependencies.Entry{}
	if pyjson.IsFile(plan) {
		text, err := pyjson.ReadText(plan)
		if err != nil {
			Raise(err)
		}
		declared = dependencies.Declared(text, id)
	}
	if len(args.Package) > 0 {
		names := map[string]bool{}
		for _, item := range declared {
			names[item.Name] = true
		}
		var unknown []string
		wanted := map[string]bool{}
		for _, name := range args.Package {
			split := SplitName(name)
			wanted[split] = true
			if !names[split] {
				unknown = append(unknown, name)
			}
		}
		if len(unknown) > 0 {
			those := ""
			if len(declared) > 0 {
				those = "; for " + id + " that is " + specList(declared)
			}
			return 0, Refuse("The plan does not declare "+strings.Join(unknown, ", ")+" for "+id+", so nothing was installed. MACH installs only what "+
				"the plan declares, pinned to an exact version"+those+". "+NotDeclaredNext(cell, task), "not-declared")
		}
		var kept []dependencies.Entry
		for _, item := range declared {
			if wanted[item.Name] {
				kept = append(kept, item)
			}
		}
		declared = kept
	}
	if len(declared) == 0 {
		return 0, Refuse("The plan declares no package for "+id+", so nothing was installed. MACH installs only what the plan's "+
			"'## Dependencies' section gives a task, pinned to an exact version. "+NotDeclaredNext(cell, task), "not-declared")
	}
	var order []installGroup
	groups := map[installGroup][]dependencies.Entry{}
	for _, item := range declared {
		named := item.Manager
		if named == "" {
			named = Str(args.Manager)
		}
		manager, err := ChooseManager(cell, item.Folder, named)
		if err != nil {
			return 0, err
		}
		key := installGroup{item.Folder, manager, item.Dev}
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], item)
	}
	for _, key := range order {
		if key.dev && dependencies.Managers[key.manager].Dev == nil {
			return 0, Refuse(key.manager+" has no development dependencies, so "+specList(groups[key])+" cannot be added as one. "+
				"Nothing was installed. It is added as an ordinary dependency when the plan's line leaves out (dev); until then this "+
				"task can add it by hand in its own files.", "no-dev-dependencies")
		}
	}
	done := []*pyjson.Map{}
	for _, key := range order {
		items := groups[key]
		before := FileDigests(cell.Work())
		words := dependencies.Command(key.manager, items, key.dev)
		quoted := make([]string, len(words))
		for i, word := range words {
			quoted[i] = pyjson.ShlexQuote(word)
		}
		command := strings.Join(quoted, " ")
		ran, err := RunCommand(cell, command, needSetupTimeout(cell), pyjson.Join(cell.Work(), key.folder))
		if err != nil {
			return 0, err
		}
		after := FileDigests(cell.Work())
		changed := []string{}
		for _, name := range setOf(before.Keys(), after.Keys()).sorted() {
			if !pyjson.Equal(before.Get(name), after.Get(name)) {
				changed = append(changed, name)
			}
		}
		packages := make([]any, len(items))
		for i, item := range items {
			packages[i] = pyjson.M("name", item.Name, "version", item.Version, "dev", item.Dev)
		}
		record := pyjson.M("packages", packages, "manager", key.manager, "folder", key.folder, "command", command, "exit_code", Key(ran, "exit_code"),
			"seconds", Key(ran, "seconds"), "changed", changed, "at", NowISO(), "loop", cell.State.GetOr("loop", int64(0)))
		if cell.Lane != nil {
			record.Set("lane", *cell.Lane)
		}
		if !pyjson.Truthy(Key(ran, "passed")) {
			if err := KeepInstalls(cell, task, done); err != nil {
				return 0, err
			}
			where := ""
			if key.folder != "." && key.folder != "" {
				where = " (" + key.folder + ")"
			}
			what := "It changed no file. "
			if len(changed) > 0 {
				what = "What it changed is left as it is, uncommitted. "
			}
			return 0, Refuse(key.manager+" could not install "+specList(items)+" in the ticket's checkout"+where+": it ended with exit code "+
				pyjson.PyStr(Key(ran, "exit_code"))+". "+what+
				"If it failed for a passing reason (a network error, say), run this again. If the version does not exist, the "+
				"plan's pin is wrong: report it as a plan defect, naming the package and the version.\n"+pyjson.PyStr(Key(ran, "output_tail")),
				"install-failed")
		}
		done = append(done, record)
	}
	if err := KeepInstalls(cell, task, done); err != nil {
		return 0, err
	}
	var notes []string
	installed := []string{}
	commands := []string{}
	changed := stringSet{}
	for _, item := range done {
		manager := item.Get("manager").(string)
		var specs []string
		for _, raw := range pyjson.List(item.Get("packages")) {
			p := pyjson.Dict(raw)
			spec := pyjson.PyStr(p.Get("name")) + "@" + pyjson.PyStr(p.Get("version"))
			specs = append(specs, spec)
			if p.Get("dev") == true {
				spec += " (dev)"
			}
			installed = append(installed, spec)
		}
		if !dependencies.Managers[manager].Records {
			notes = append(notes, manager+" records nothing in the project's files: add "+strings.Join(specs, ", ")+" to the "+
				"requirements file in this task's files, so the step commits it.")
		}
		commands = append(commands, item.Get("command").(string))
		for _, name := range pyjson.List(item.Get("changed")) {
			changed[pyjson.PyStr(name)] = true
		}
	}
	answer := pyjson.M("status", "INSTALLED", "task", Key(task, "id"), "installed", installed, "commands", commands, "changed", changed.sorted(),
		"committed", "Nothing. build.py "+stepFor(task)+" "+cell.TicketID+" "+id+" commits the manifest and lockfile "+
			"with the task, without a reason, and the reviewers see what was installed.")
	if len(notes) > 0 {
		answer.Set("note", strings.Join(notes, " "))
	}
	Answer(answer, false)
	return 0, nil
}

// SplitName is split_name(given): a package as the builder names it, with any version written after it left off.
func SplitName(given string) string {
	_, size := utf8.DecodeRuneInString(given)
	if strings.Contains(given[size:], "@") || strings.Contains(given, "==") {
		name, _ := dependencies.SplitSpec(given)
		return name
	}
	return given
}

// SpecWords is spec_words(item): name@version.
func SpecWords(item dependencies.Entry) string { return item.Name + "@" + item.Version }

// NotDeclaredNext is not_declared_next(cell, task): what can be done when the plan does not declare a package the task
// needs.
func NotDeclaredNext(cell *Cell, task *pyjson.Map) string {
	if pyjson.Truthy(cell.State.GetOr("loop", int64(0))) {
		return "In a revision round, add the package by hand in this task's files and the step commits it with them (a manifest the task " +
			"was not given needs --allow-extra \"<why>\"), so the reviewers see it."
	}
	return "If this task needs another package, report it as a plan defect, naming the package and its exact version; or add it by hand " +
		"in this task's files, which the step commits with them (a manifest the task was not given needs --allow-extra \"<why>\")."
}

// KeepInstalls is keep_installs(cell, task, done): what was installed recorded on the task, counted as the checkout's
// setup for the dependency files it leaves, and saved.
func KeepInstalls(cell *Cell, task *pyjson.Map, done []*pyjson.Map) error {
	if len(done) == 0 {
		return nil
	}
	installs, ok := task.SetDefault("installs", []any{}).([]any)
	if !ok {
		Raise(&ValueError{Msg: "AttributeError: installs is not a list"})
	}
	for _, item := range done {
		installs = append(installs, item)
	}
	task.Set("installs", installs)
	if command := needSetupCommand(cell); command != "" {
		runs := pyjson.Dict(cell.State.Get("setup_runs"))
		if runs == nil {
			runs = pyjson.NewMap()
		}
		var seconds float64
		allWhole := true
		var whole int64
		for _, item := range done {
			switch x := item.Get("seconds").(type) {
			case int64:
				whole += x
				seconds += float64(x)
			case float64:
				allWhole = false
				seconds += x
			}
		}
		var total any = seconds
		if allWhole {
			total = whole
		}
		work := cell.Work()
		runs.Set(work, pyjson.M("command", command, "fingerprint", needDependencyFingerprint(work), "files", needDependencyFiles(work),
			"checkout", needCheckoutIdentity(work), "at", NowISO(), "seconds", total, "by", "build.py install for "+pyjson.PyStr(Key(task, "id"))))
		cell.State.Set("setup_runs", runs)
	}
	if err := cell.Save(); err != nil {
		return err
	}
	packages := 0
	for _, item := range done {
		packages += len(pyjson.List(item.Get("packages")))
	}
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		data := pyjson.M("gate", "build.install", "outcome", "pass", "reason_code", nil, "overridden_by_reason", false, "task", Key(task, "id"),
			"packages", packages)
		if cell.Lane != nil {
			data.Set("lane", *cell.Lane)
		}
		return data
	})
	return nil
}

// InstallsReport is installs_report(cell): every install of this build, for the reviewers.
func InstallsReport(cell *Cell) []any {
	out := []any{}
	for _, raw := range pyjson.List(cell.State.Get("tasks")) {
		task := pyjson.Dict(raw)
		for _, rawItem := range pyjson.List(task.Get("installs")) {
			item := pyjson.Dict(rawItem)
			if item == nil {
				continue
			}
			entry := pyjson.M("task", task.Get("id"))
			for _, k := range item.Keys() {
				entry.Set(k, item.Get(k))
			}
			out = append(out, entry)
		}
	}
	return out
}

// EntryPoints is ENTRY_POINTS: in the cell folder, the verifier's way in, without reading the code.
const EntryPoints = "entry-points.md"

// KeepEntryPoints is keep_entry_points(cell, source): the builder's entry points note copied into the cell (source nil is
// None). Returns EntryPoints when the cell has one, else "" (None).
func KeepEntryPoints(cell *Cell, source *string) string {
	target := pyjson.Join(cell.Root, EntryPoints)
	if source != nil {
		given := pyjson.Path(*source)
		path := given
		if !strings.HasPrefix(given, "/") {
			cwd, err := pyjson.Getcwd()
			if err != nil {
				Raise(err)
			}
			path = pyjson.Join(cwd, given)
		}
		if !pyjson.IsFile(path) && pyjson.IsFile(pyjson.Join(cell.Work(), given)) {
			path = pyjson.Join(cell.Work(), given)
		}
		text := ""
		if data, err := os.ReadFile(path); err == nil {
			text = pyjson.Strip(pyjson.UniversalNewlines(pyjson.DecodeReplace(data)))
		}
		if text != "" {
			if err := WriteText(target, pyjson.Slice(text, 0, 20000)+"\n"); err != nil {
				Raise(err)
			}
		}
	}
	if pyjson.IsFile(target) {
		return EntryPoints
	}
	return ""
}

// AdrsReport is adrs_report(cell): for verification and review, the ADRs in force for this build, every exception a
// person recorded, this ticket's own proposals, and the acceptances on its branch. The error is the TypeError
// adr.exceptions raises for a record that is not a list.
func AdrsReport(cell *Cell) (*pyjson.Map, error) {
	record := adr.PlannedRecord(cell.Info)
	applied := pyList(record.Get("applied"))
	inForce := []any{}
	for _, raw := range pyList(record.Get("planned_under")) {
		item := pyjson.Dict(raw)
		if item != nil && (containsValue(applied, item.Get("id")) || pyjson.Equal(item.Get("origin"), "ticket")) {
			inForce = append(inForce, pick(item, "id", "title", "digest", "origin"))
		}
	}
	excepted, err := adr.Exceptions(cell.Info)
	if err != nil {
		return nil, err
	}
	exceptions := []any{}
	for _, item := range excepted {
		exceptions = append(exceptions, pick(item, "adr", "by", "reason", "at"))
	}
	proposed := []any{}
	for _, raw := range pyList(record.Get("proposed")) {
		if item := pyjson.Dict(raw); item != nil {
			proposed = append(proposed, pick(item, "id", "file", "title"))
		}
	}
	accepted := []any{}
	for _, raw := range pyList(cell.Info.Get("adr_acceptances")) {
		if item := pyjson.Dict(raw); item != nil {
			accepted = append(accepted, pick(item, "id", "by", "at"))
		}
	}
	return pyjson.M("in_force", inForce, "exceptions", exceptions, "proposed", proposed, "accepted_on_branch", accepted), nil
}
