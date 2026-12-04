package build

// build.py's "the setup command": setup runs, the environment faults of a baseline, and the baseline run.
//
// A ticket's checkout starts with nothing installed. The project may record a setup command (build.commands.setup, or
// --setup-cmd) that installs what its tests need. It runs in a checkout before its first test run there, and again whenever
// the checkout's dependency manifests or lockfiles differ from when it last ran there.

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/station/internal/pyjson"
)

var (
	SetupManifests = []string{"package.json", "pyproject.toml", "setup.py", "setup.cfg", "Pipfile", "go.mod", "Cargo.toml", "Gemfile", "pom.xml",
		"build.gradle", "build.gradle.kts", "composer.json", "mix.exs", "pubspec.yaml", "Package.swift", "pnpm-workspace.yaml"}
	SetupLockfiles = []string{"package-lock.json", "yarn.lock", "pnpm-lock.yaml", "bun.lockb", "poetry.lock", "Pipfile.lock", "uv.lock", "go.sum", "Cargo.lock",
		"Gemfile.lock", "composer.lock", "mix.lock", "pubspec.lock"}
	// RequirementsRe is REQUIREMENTS_RE (.match); VendoredRe is VENDORED_RE (.search).
	RequirementsRe = regexp.MustCompile(`\Arequirements(?:[-_.][` + pyjson.WordClass + `.-]*)?\.(?:txt|in)\n?\z`)
	VendoredRe     = regexp.MustCompile(`(?:\A|/)(?:node_modules|vendor|\.venv|venv)/`)
)

const DefaultSetupTimeout = 1800

func inList(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

// IsDependencyFile is is_dependency_file(name): a dependency manifest or lockfile, at any depth, never one inside
// installed code.
func IsDependencyFile(name string) bool {
	base := name[strings.LastIndex(name, "/")+1:]
	return (inList(SetupManifests, base) || inList(SetupLockfiles, base) || RequirementsRe.MatchString(base)) && !VendoredRe.MatchString(name)
}

// DependencyFiles is dependency_files(work): the checkout's dependency files, tracked or new but not ignored, or those at
// its top when it is not a Git checkout.
func DependencyFiles(work string) []string {
	listed := Git(work, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	var names []string
	if listed.ReturnCode == 0 {
		for _, name := range strings.Split(listed.Stdout, "\x00") {
			if name != "" {
				names = append(names, name)
			}
		}
	} else if pyjson.IsDir(work) {
		if dir, err := os.Open(work); err == nil {
			entries, _ := dir.Readdirnames(-1)
			dir.Close()
			for _, name := range entries {
				if pyjson.IsFile(pyjson.Join(work, name)) {
					names = append(names, name)
				}
			}
		}
	}
	out := []string{}
	for _, name := range names {
		if IsDependencyFile(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// DependencyFingerprint is dependency_fingerprint(work): one digest of the dependency files' names and contents.
func DependencyFingerprint(work string) string {
	digest := sha256.New()
	for _, name := range DependencyFiles(work) {
		content, err := os.ReadFile(pyjson.Join(work, name))
		if err != nil {
			content = []byte("(missing)")
		}
		sum := sha256.Sum256(content)
		digest.Write([]byte(name + "\x00" + hex.EncodeToString(sum[:]) + "\n"))
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// CheckoutIdentity is checkout_identity(work): the inode of the checkout's .git entry, or nil (None).
func CheckoutIdentity(work string) any {
	if ino, ok := statIno(pyjson.Join(work, ".git")); ok {
		return ino
	}
	return nil
}

// SetupCommand is setup_command(cell): the setup command recorded for this build ("" for None); a lane reads it from
// build.json.
func SetupCommand(cell *Cell) string {
	state := cell.State
	if IsLane(cell) && cell.Parent != nil {
		state = cell.Parent.State
	}
	if command, ok := state.Get("setup_cmd").(string); ok && pyjson.Strip(command) != "" {
		return command
	}
	return ""
}

// SetupTimeout is setup_timeout(cell): build.timeouts.setup (or audit.timeouts.setup), in seconds.
func SetupTimeout(cell *Cell) int {
	for _, section := range []string{"build", "audit"} {
		timeouts := pyjson.Dict(cell.Section(section).Get("timeouts"))
		var value any
		if timeouts != nil {
			value = timeouts.Get("setup")
		}
		if f, ok := pyjson.Number(value); ok && f > 0 {
			return int(pyIntOf(value))
		}
	}
	return DefaultSetupTimeout
}

// SetupHint is setup_hint(ticket_id).
func SetupHint(ticketID string) string {
	return `build.py set-commands ` + ticketID + ` --setup-cmd "<command>" --reason "<why>"`
}

// SetupFailedWords is setup_failed_words(cell, command, why, tail, at_start).
func SetupFailedWords(cell *Cell, command, why, tail string, atStart bool) string {
	again := "run the same step again, which runs the setup command first"
	change := "change it: " + SetupHint(cell.TicketID)
	if atStart {
		again = "run the start again (build.py start " + cell.TicketID + "), which runs the setup command first"
		change = `start with another one: build.py start ` + cell.TicketID + ` --setup-cmd "<command>", or set build.commands.setup in .factory/config.json`
	}
	return pyjson.RStrip("The setup command (" + command + ") did not finish in the ticket's checkout at " + cell.Work() + ": " + why +
		". The tests were not run, so this says nothing about the tests or the plan. Nothing else was recorded. If it failed for a passing reason " +
		"(a network error, say), " + again + ". If the command is wrong, " + change + ".\n" + tail)
}

// EnsureSetup is ensure_setup(cell, save=True, force=False, at_start=False): run the recorded setup command in this
// checkout when it has not run there yet with these dependency files (or force). What ran, or nil when nothing needed to.
// A failure refuses with setup-failed.
func EnsureSetup(cell *Cell, save, force, atStart bool) (*pyjson.Map, error) {
	command := SetupCommand(cell)
	if command == "" {
		return nil, nil
	}
	work := cell.Work()
	freshCheckout := isCheckout(cell) // the join's worktree: made new for each join
	runs := pyjson.Dict(cell.State.Get("setup_runs"))
	if runs == nil {
		runs = pyjson.NewMap()
	}
	last := pyjson.Dict(runs.Get(work))
	if last == nil {
		last = pyjson.NewMap()
	}
	if !force && !freshCheckout && pyjson.Equal(last.Get("command"), command) && pyjson.Equal(last.Get("checkout"), CheckoutIdentity(work)) &&
		pyjson.Equal(last.Get("fingerprint"), DependencyFingerprint(work)) {
		return nil, nil
	}
	ran, err := RunCommand(cell, command, SetupTimeout(cell), "")
	if err != nil {
		if b, ok := AsBuildError(err); ok {
			return nil, Refuse(SetupFailedWords(cell, command, strings.TrimRight(b.Message, "."), "", atStart), "setup-failed")
		}
		return nil, err
	}
	if !pyjson.Truthy(ran.Get("passed")) {
		why := "it ended with exit code " + pyjson.PyStr(ran.Get("exit_code"))
		if pyjson.Equal(ran.Get("exit_code"), int64(124)) {
			why = "it was still running after " + strconv.Itoa(SetupTimeout(cell)) + " seconds (build.timeouts.setup in .factory/config.json sets how long it may take)"
		}
		return nil, Refuse(SetupFailedWords(cell, command, why, lastChars(pyjson.PyStr(ran.Get("output_tail")), 1500), atStart), "setup-failed")
	}
	record := pyjson.M("command", command, "fingerprint", DependencyFingerprint(work), "files", anyStrings(DependencyFiles(work)),
		"checkout", CheckoutIdentity(work), "at", NowISO(), "seconds", ran.Get("seconds"))
	if freshCheckout {
		return record, nil
	}
	runs.Set(work, record)
	cell.State.Set("setup_runs", runs)
	if IsLane(cell) || save {
		if err := cell.Save(); err != nil {
			return nil, err
		}
	}
	return record, nil
}

// environmentFaultRe is ENVIRONMENT_FAULT_RE. Its two `\b...\b` alternatives (a Unicode word boundary, which Go's \b is
// not) are written with the character on each side: not a word character, or the text's start or end. Each is a group
// (1 and 2) whose span is the span Python's match has; FindEnvironmentFault reads it.
var environmentFaultRe = regexp.MustCompile(`(?m)command not found` +
	`|^(?:[` + pyjson.WordClass + `./-]*sh|env|make(?:\[` + D + `+\])?)(?::| ` + D + `+:| line ` + D + `+:)(?:[^\n]*?:)? (?:No such file or directory|not found)` + S + `*$` +
	`|(?:\A|[^` + pyjson.WordClass + `])(Error 127)(?:[^` + pyjson.WordClass + `]|\z)` +
	`|Cannot find module ['"]` +
	`|(?:\A|[^` + pyjson.WordClass + `])(ERR_MODULE_NOT_FOUND)(?:[^` + pyjson.WordClass + `]|\z)` +
	`|^(?:E` + S + `+)?ModuleNotFoundError: No module named `)

// environmentFaultSearch is ENVIRONMENT_FAULT_RE.search(text): the start and end of the match, or ok false.
func environmentFaultSearch(text string) (int, int, bool) {
	m := environmentFaultRe.FindStringSubmatchIndex(text)
	if m == nil {
		return 0, 0, false
	}
	for _, g := range []int{1, 2} {
		if m[2*g] >= 0 {
			return m[2*g], m[2*g+1], true
		}
	}
	return m[0], m[1], true
}

// EnvironmentFault is environment_fault(result): the line that shows a failed test run could not find a tool or
// dependency, or "" (None) for an ordinary failure.
func EnvironmentFault(result *pyjson.Map) string {
	if pyjson.Truthy(result.Get("passed")) {
		return ""
	}
	value := result.Get("output")
	if !pyjson.Truthy(value) {
		value = result.Get("output_tail")
	}
	if !pyjson.Truthy(value) {
		value = ""
	}
	text := pyjson.PyStr(value)
	if start, end, ok := environmentFaultSearch(text); ok {
		from := strings.LastIndex(text[:start], "\n") + 1
		to := len(text)
		if i := strings.Index(text[end:], "\n"); i != -1 {
			to = end + i
		}
		return pyjson.Slice(strings.Join(pyjson.Split(text[from:to]), " "), 0, 300)
	}
	if pyjson.Equal(result.Get("exit_code"), int64(127)) {
		return "the test command ended with exit code 127, which the shell gives for a command it cannot find"
	}
	return ""
}

// NotSetUpWords is not_set_up_words(cell, evidence, tail): the start's refusal when the baseline could not run for want of
// a tool or dependency in the ticket's checkout.
func NotSetUpWords(cell *Cell, evidence, tail string) string {
	command := SetupCommand(cell)
	had := "No setup command is recorded. Give the build one that installs what the project needs (make setup or pnpm install, say), and the " +
		`start runs it in the checkout before the tests: build.py start ` + cell.TicketID + ` --setup-cmd "<command>", or set build.commands.setup ` +
		"in .factory/config.json."
	if command != "" {
		had = "The setup command (" + command + ") ran first and finished, so it does not install everything the tests need. Change it: start again " +
			`with build.py start ` + cell.TicketID + ` --setup-cmd "<command>", or set build.commands.setup in .factory/config.json.`
	}
	return pyjson.RStrip("The tests could not run in the ticket's checkout at " + cell.Work() + ": " + evidence + ". A tool or dependency the tests need is not installed " +
		"there, so the checkout is not set up. That is not a failing test or a wrong plan. Nothing was recorded for this build, and the " +
		"readiness audit was not marked due. " + had + " If the test command itself is wrong (" + pyjson.PyStr(cell.State.Get("test_cmd")) + "), start again with " +
		"--test-cmd \"<command>\".\n" + tail)
}

// BaselineRun is baseline_run(cell): the start's baseline run, with a checkout that is not set up named as such (code
// checkout-not-set-up), not as failing tests.
func BaselineRun(cell *Cell) (*pyjson.Map, error) {
	result, err := RunSuiteToPass(cell, "start", nil, nil)
	if err != nil {
		b, ok := AsBuildError(err)
		if !ok || b.Code != "command-missing" {
			return nil, err
		}
		return nil, Refuse(NotSetUpWords(cell, strings.TrimRight(b.Message, "."), ""), "checkout-not-set-up")
	}
	if pyjson.Equal(key(result, "exit_code"), int64(124)) {
		return nil, Refuse("The baseline could not finish, so building cannot start. Nothing was recorded for this build. "+
			LimitWords(cell, result, "start again (build.py start "+cell.TicketID+")", "the whole suite"), LimitCode)
	}
	if evidence := EnvironmentFault(result); evidence != "" {
		return nil, Refuse(NotSetUpWords(cell, evidence, lastChars(pyjson.PyStr(key(result, "output_tail")), 800)), "checkout-not-set-up")
	}
	return result, nil
}
