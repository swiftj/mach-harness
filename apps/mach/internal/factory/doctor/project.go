package doctor

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mach/internal/commandenv"
	"mach/internal/config"
	"mach/internal/num"
	"mach/internal/proc"
	"mach/internal/station/audit"
	"mach/internal/store"
)

// checkTestCommand: the project's own test command, which the build station, verification, the merge and release
// qualification all run. It is found as the build station finds it; the program it starts must be here. It is not run:
// that is the audit's and the stations' work.
func (s *session) checkTestCommand() []Row {
	const id, title = "commands.test", "The project's test command"
	if !s.factory {
		return nil
	}
	command, source := s.cfg.Build.Commands["test"], "build.commands.test in "+configName
	if strings.TrimSpace(command) == "" {
		command, source = s.cfg.Audit.Commands["test"], "audit.commands.test in "+configName
	}
	if strings.TrimSpace(command) == "" {
		command, source = audit.ProjectCommands(s.cfg, audit.ReadReport(s.project))["test"], "the last readiness audit"
	}
	if strings.TrimSpace(command) == "" {
		return []Row{row(id, title, Warn, "MACH has found no test command for this project, so no station can show that a change works.",
			"Run the audit station (/mach audit), which finds it, or set build.commands.test in "+configName+".")}
	}
	words, err := proc.Split(command)
	for err == nil && len(words) > 0 && isAssignment(words[0]) {
		words = words[1:]
	}
	if err != nil || len(words) == 0 {
		return []Row{row(id, title, Warn, fmt.Sprintf("`%s` (from %s) cannot be read as a command line.", command, source),
			"Correct it in "+configName+"; a command that needs a shell names one (sh -c '...').")}
	}
	program := words[0]
	if strings.Contains(program, "/") {
		path := program
		if !filepath.IsAbs(path) {
			path = filepath.Join(s.project, filepath.FromSlash(program))
		}
		if !executable(path) {
			return []Row{row(id, title, Warn, fmt.Sprintf("`%s` (from %s) runs %s, which is not a program in this project.", command, source, program),
				"Correct the command in "+configName+", or make "+program+" runnable (chmod +x).")}
		}
	} else if s.which(program) == "" {
		return []Row{row(id, title, Warn, fmt.Sprintf("`%s` (from %s) runs %s, which is not on PATH here, so the stations cannot run the tests.",
			command, source, program),
			"Install "+program+", or change the command in "+configName+".")}
	}
	return []Row{row(id, title, OK, fmt.Sprintf("`%s` (from %s); %s can be run here.", command, source, program), "")}
}

var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

func isAssignment(word string) bool { return assignment.MatchString(word) }

const cacheWhy = "as when Claude Code runs in a sandbox"

var credentialName = regexp.MustCompile(`(?i)KEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL|AUTH|COOKIE`)

// checkCaches: for each package manager the project uses, whether its usual cache can be written from here, and where
// MACH points it for the commands its stations run when it cannot; then the extra variables of commands.env.
func (s *session) checkCaches() []Row {
	if !s.factory {
		return nil
	}
	env := commandenv.New(s.project, s.environ, s.now)
	var rows []Row
	for _, r := range env.Plan("", nil) {
		id, title := "caches."+r.Key, r.Tool+" cache"
		usual := s.shown(r.Usual)
		switch {
		case r.Action == commandenv.ActionYours:
			what := r.Variable
			if what == "" {
				what = "its location"
			}
			rows = append(rows, row(id, title, OK, fmt.Sprintf("You set %s yourself; MACH leaves it as it is.", what), ""))
		case r.Action == commandenv.ActionSetting:
			rows = append(rows, row(id, title, OK, fmt.Sprintf("%s in %s sets it for MACH's commands.", commandenv.SettingName, configName), ""))
		case r.Writable == nil:
			rows = append(rows, row(id, title, OK, usual+" is there already and is used as it is.", ""))
		case *r.Writable:
			rows = append(rows, row(id, title, OK, usual+" can be written from here; MACH sets nothing for it.", ""))
		case r.Action == commandenv.ActionMoved:
			note := ""
			if r.Note != "" {
				note = " " + r.Note
			}
			rows = append(rows, row(id, title, OK, fmt.Sprintf("%s cannot be written from here, %s. For the commands its stations run, MACH sets "+
				"%s to %s; your own settings are not changed.%s", usual, cacheWhy, r.Variable, s.shown(r.To), note), ""))
		default:
			fix := r.Suggest
			if fix == "" {
				fix = "Set its cache to a folder that can be written in " + commandenv.SettingName + " in " + configName + "."
			}
			rows = append(rows, row(id, title, Warn, fmt.Sprintf("%s cannot be written from here, %s, and MACH does not move it.", usual, cacheWhy), fix))
		}
	}
	setting := commandenv.ReadSetting(s.project)
	title := "Extra variables (" + commandenv.SettingName + ")"
	if len(setting.Given) > 0 {
		var shown []string
		given := append([]commandenv.Pair(nil), setting.Given...)
		sort.Slice(given, func(i, j int) bool { return given[i].Name < given[j].Name })
		for _, p := range given {
			value := p.Value
			if credentialName.MatchString(p.Name) {
				value = "(not shown)"
			}
			shown = append(shown, p.Name+"="+value)
		}
		detail := "Given to every command MACH's stations run. A command's own leading VAR=value wins over them, and they win over " +
			"your own environment and over what MACH would choose: " + strings.Join(shown, ", ") + "."
		if notes := commandenv.SettingNotes(setting.Given); len(notes) > 0 {
			detail += " " + strings.Join(notes, " ")
		}
		rows = append(rows, row("caches.setting", title, OK, detail, ""))
	}
	if len(setting.Problems) > 0 {
		rows = append(rows, row("caches.setting.problems", title, Warn, strings.Join(setting.Problems, " "),
			"Correct "+commandenv.SettingName+" in "+configName+": a map of variable names to text values."))
	}
	return rows
}

// shown is a path as a person reads it: inside the project relative to it, inside the home folder with ~.
func (s *session) shown(path string) string {
	if path == "" {
		return "its usual cache"
	}
	if rel, err := filepath.Rel(s.project, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	if home := s.env("HOME"); home != "" {
		if rel, err := filepath.Rel(home, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "~/" + filepath.ToSlash(rel)
		}
	}
	return path
}

var kindLabels = map[string]string{"build": "build command", "test": "test command", "lint": "lint command"}

// checkSlowCommands: one row for each of the project's build, test and lint commands that defeats its own tool's caches
// (the audit station's findings, read one level into the make target or package script it runs; nothing is run).
// Advice only: a warning with the fix.
func (s *session) checkSlowCommands() []Row {
	if !s.factory {
		return nil
	}
	commands := audit.ProjectCommands(s.cfg, audit.ReadReport(s.project))
	found := audit.ForProject(s.project, commands)
	var rows []Row
	for _, kind := range audit.Kinds {
		var mine []audit.Slow
		for _, f := range found {
			if f.Kind == kind {
				mine = append(mine, f)
			}
		}
		if len(mine) == 0 {
			continue
		}
		command := mine[0].Command
		var lines []string
		for _, f := range mine {
			if f.Instead != "" && f.Where == "" && !contains(lines, f.Instead) {
				lines = append(lines, f.Instead)
			}
		}
		sort.Strings(lines)
		var fix string
		if len(lines) > 0 {
			section := ""
			if s.cfg.Build.Commands[kind] == command {
				section = "build"
			} else if s.cfg.Audit.Commands[kind] == command {
				section = "audit"
			}
			fix = fmt.Sprintf("Write `%s` as the %s", lines[0], kindLabels[kind])
			if section != "" {
				fix += fmt.Sprintf(" (%s.commands.%s in %s).", section, kind, configName)
			} else {
				fix += "."
			}
		} else {
			type place struct{ where, instead string }
			var places []place
			for _, f := range mine {
				if f.Where != "" {
					p := place{f.Where, f.Instead}
					dup := false
					for _, q := range places {
						dup = dup || q == p
					}
					if !dup {
						places = append(places, p)
					}
				}
			}
			sort.Slice(places, func(i, j int) bool {
				if places[i].where != places[j].where {
					return places[i].where < places[j].where
				}
				return places[i].instead < places[j].instead
			})
			var parts []string
			for _, p := range places {
				if p.instead != "" {
					parts = append(parts, fmt.Sprintf("In %s, write `%s`.", p.where, p.instead))
				} else {
					parts = append(parts, fmt.Sprintf("Take the step out of %s.", p.where))
				}
			}
			fix = strings.Join(parts, " ")
			if fix == "" {
				fix = "Take the flag out of the command."
			}
		}
		var says []string
		for _, f := range mine {
			says = append(says, f.Says)
		}
		label := kindLabels[kind]
		rows = append(rows, row("commands.caches."+kind, strings.ToUpper(label[:1])+label[1:]+" and caches", Warn,
			strings.Join(says, " ")+" Nothing is refused because of this.",
			fix+" MACH runs again any test whose code changed; it needs none of these flags."))
	}
	return rows
}

// How long each test file takes, from the whole runs the build station recorded: build.json's whole_suite.slowest, the
// finish's tests.slowest in build-report.json, and the slow_tests of finished tickets in .factory/archive/runs.jsonl.
const (
	slowRecentRuns = 5
	slowShown      = 5
	slowSuggest    = 3
)

type slowFile struct {
	File    string     `json:"file"`
	Seconds float64    `json:"seconds"`
	Rest    store.Rest `json:"-"`
}

type slowRun struct {
	At      string     `json:"at,omitzero"`
	Seconds float64    `json:"seconds"`
	Files   []slowFile `json:"files"`
	Rest    store.Rest `json:"-"`
}

type recordedRun struct {
	ticket  string
	at      string
	seconds float64
	files   []slowFile
}

// recordedSlowRuns is the most recent recorded whole run of each ticket that has one, newest first, at most
// slowRecentRuns.
func (s *session) recordedSlowRuns() []recordedRun {
	runs := map[string]recordedRun{}
	keep := func(ticket, at string, found *slowRun) {
		if found == nil || found.Seconds <= 0 || found.Files == nil {
			return
		}
		if earlier, ok := runs[ticket]; ok && at <= earlier.at {
			return
		}
		var files []slowFile
		for _, f := range found.Files {
			if f.File != "" {
				files = append(files, f)
			}
		}
		runs[ticket] = recordedRun{ticket: ticket, at: at, seconds: found.Seconds, files: files}
	}
	type archived struct {
		TicketID  string     `json:"ticket_id"`
		ClosedAt  string     `json:"closed_at"`
		SlowTests *slowRun   `json:"slow_tests"`
		Rest      store.Rest `json:"-"`
	}
	events, _, _ := store.Events[archived](s.layout().Archive("runs.jsonl"))
	for _, e := range events {
		if e.TicketID != "" {
			keep(e.TicketID, e.ClosedAt, e.SlowTests)
		}
	}
	entries, _ := os.ReadDir(s.layout().Tickets())
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var build struct {
			WholeSuite struct {
				Slowest *slowRun   `json:"slowest"`
				Rest    store.Rest `json:"-"`
			} `json:"whole_suite"`
			Rest store.Rest `json:"-"`
		}
		if store.Read(s.layout().Ticket(e.Name(), "build.json"), &build) == nil && build.WholeSuite.Slowest != nil {
			keep(e.Name(), build.WholeSuite.Slowest.At, build.WholeSuite.Slowest)
		}
		var report struct {
			FinishedAt string `json:"finished_at"`
			Tests      struct {
				Slowest *slowRun   `json:"slowest"`
				Rest    store.Rest `json:"-"`
			} `json:"tests"`
			Rest store.Rest `json:"-"`
		}
		if store.Read(s.layout().Ticket(e.Name(), "build-report.json"), &report) == nil {
			keep(e.Name(), report.FinishedAt, report.Tests.Slowest)
		}
	}
	var out []recordedRun
	for _, r := range runs {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].at != out[j].at {
			return out[i].at > out[j].at
		}
		return out[i].ticket < out[j].ticket
	})
	if len(out) > slowRecentRuns {
		out = out[:slowRecentRuns]
	}
	return out
}

func secondsWords(seconds float64) string {
	if seconds < 10 {
		return strconv.FormatFloat(num.Round(seconds, 1), 'f', -1, 64) + " s"
	}
	return strconv.Itoa(num.Whole(seconds)) + " s"
}

// checkSlowTests: the slowest test files and their share of a whole run, from the most recent whole runs the build
// station recorded across the project's tickets; no row when none was recorded. When a few files take more than half
// of a whole run, a warning suggests listing them under build.heavy_tests, with the exact setting. It never changes
// the setting.
func (s *session) checkSlowTests() []Row {
	runs := s.recordedSlowRuns()
	if len(runs) == 0 {
		return nil
	}
	type avg struct {
		name               string
		took, total, share float64
		times              int
	}
	sums := map[string]*avg{}
	for _, r := range runs {
		for _, f := range r.files {
			a := sums[f.File]
			if a == nil {
				a = &avg{name: f.File}
				sums[f.File] = a
			}
			a.took += f.Seconds
			a.total += r.seconds
			a.share += f.Seconds / r.seconds
			a.times++
		}
	}
	var ranked []avg
	for _, a := range sums {
		n := float64(a.times)
		ranked = append(ranked, avg{name: a.name, took: a.took / n, total: a.total / n, share: a.share / n, times: a.times})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].share != ranked[j].share {
			return ranked[i].share > ranked[j].share
		}
		return ranked[i].name < ranked[j].name
	})
	count := len(runs)
	var shown []string
	for _, a := range ranked[:min(slowShown, len(ranked))] {
		times := ""
		if count > 1 {
			times = fmt.Sprintf(", in %d of %d runs", a.times, count)
		}
		shown = append(shown, fmt.Sprintf("`%s`: %s of %s (%d%%%s)", a.name, secondsWords(a.took), secondsWords(a.total), num.Whole(100*a.share), times))
	}
	detail := fmt.Sprintf("From the last whole run of %d %s, the slowest test files and their share of a whole run: %s.",
		count, plural(count, "ticket", "tickets"), strings.Join(shown, "; "))
	var globs []string
	for _, h := range s.cfg.Build.HeavyTests {
		if h.Glob != "" {
			globs = append(globs, h.Glob)
		}
		globs = append(globs, h.Tests...)
	}
	var chosen []string
	share := 0.0
	for _, a := range ranked {
		if len(chosen) == slowSuggest {
			break
		}
		listedAlready := false
		for _, g := range globs {
			listedAlready = listedAlready || fnmatch(strings.TrimSpace(g), a.name)
		}
		if listedAlready {
			continue
		}
		chosen = append(chosen, a.name)
		share += a.share
		if share > 0.5 {
			break
		}
	}
	if share <= 0.5 || len(chosen) == 0 {
		return []Row{row("tests.slow", "Slow test files", OK, detail, "")}
	}
	heavy := append([]config.HeavyTest(nil), s.cfg.Build.HeavyTests...)
	for _, c := range chosen {
		heavy = append(heavy, config.HeavyGlob(c))
	}
	type section struct {
		HeavyTests []config.HeavyTest `json:"heavy_tests"`
	}
	setting, _ := json.Marshal(struct {
		Build section `json:"build"`
	}{section{heavy}})
	them, takes := "them", "take"
	if len(chosen) == 1 {
		them, takes = "it", "takes"
	}
	return []Row{row("tests.slow", "Slow test files", Warn,
		detail+fmt.Sprintf(" %d %s %s more than half of a whole run.", len(chosen), plural(len(chosen), "file", "files"), takes),
		fmt.Sprintf("To run %s less often, list %s under build.heavy_tests in %s: %s (merged into the build settings you have). "+
			"Checkpoint runs then leave %s out unless a task changes what they guard; the finish, verification, the merge and "+
			"release qualification still run everything. MACH never changes this setting itself.", them, them, configName, setting, them))}
}

// fnmatch is shell-style matching as 0.38.1's fnmatchcase does it: * and ? match any character, "/" included.
func fnmatch(pattern, name string) bool {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; c {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		case '[':
			end := strings.IndexByte(pattern[i+1:], ']')
			if end < 0 {
				b.WriteString(`\[`)
				continue
			}
			class := pattern[i+1 : i+1+end]
			if strings.HasPrefix(class, "!") {
				class = "^" + class[1:]
			}
			b.WriteString("[" + strings.ReplaceAll(class, `\`, `\\`) + "]")
			i += end + 1
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	return err == nil && re.MatchString(name)
}

// appTypes are the app types this project builds, where they can be told: the setting, then the open tickets' plans.
func (s *session) appTypes() []string {
	var found []string
	if s.cfg.AppType != nil && *s.cfg.AppType != "" {
		found = append(found, *s.cfg.AppType)
	}
	entries, _ := os.ReadDir(s.layout().Tickets())
	for _, e := range entries {
		var cell struct {
			AppType *string    `json:"app_type"`
			Rest    store.Rest `json:"-"`
		}
		if e.IsDir() && store.Read(s.layout().Ticket(e.Name(), "cell.json"), &cell) == nil && cell.AppType != nil && !contains(found, *cell.AppType) {
			found = append(found, *cell.AppType)
		}
	}
	sort.Strings(found)
	return found
}

// screenTimeout is how long the doctor lets a browser take to start (0.38.1: browser.check(..., timeout=15)).
const screenTimeout = 15 * time.Second

// checkScreen: for a project that builds web apps, whether a headless browser can be started here, by the verify
// station's own check. A note, never a failure. Nothing when the app type cannot be told; never for a desktop or
// mobile app, whose check takes a real picture of this screen or a device.
func (s *session) checkScreen(ctx context.Context) []Row {
	const id, title, kind = "screen", "Screenshots in verification", "web"
	if !contains(s.appTypes(), kind) {
		return nil
	}
	if _, ok := s.cfg.Verify.RequiredEvidence[kind]; ok {
		return []Row{row(id, title, OK, fmt.Sprintf("verify.required_evidence in %s names the evidence for %s changes; MACH does not try a browser.", configName, kind), "")}
	}
	if s.cfg.Verify.ScreenEvidence == "never" {
		return []Row{row(id, title, OK, fmt.Sprintf("verify.screen_evidence is 'never' in %s: %s changes are verified without screenshots.", configName, kind), "")}
	}
	if s.opts.Quick {
		return []Row{row(id, title, NotChecked, "Not checked in a quick look: it starts a browser for a moment.", "Run /mach doctor to check it.")}
	}
	if s.needs.Browser == nil {
		return []Row{row(id, title, NotChecked, "It could not be checked: the verify station's browser check is not joined to this program.", "")}
	}
	can, words, err := s.needs.Browser(ctx, s.project, kind, s.environ, screenTimeout)
	if err != nil {
		return []Row{row(id, title, NotChecked, fmt.Sprintf("It could not be checked (%v).", err), "Run this check again.")}
	}
	if can {
		return []Row{row(id, title, OK, "A headless browser starts here, so web changes are verified with screenshots.", "")}
	}
	if s.cfg.Verify.ScreenEvidence == "require" {
		return []Row{row(id, title, OK, fmt.Sprintf("A browser cannot be started here (%s), and verify.screen_evidence is 'require' in %s, so %s "+
			"changes wait for a person at verification. Set it to 'prefer' to verify them from logs and saved pages here.", words, configName, kind), "")}
	}
	said := words
	if said != "" {
		said = " (" + strings.ToUpper(said[:1]) + said[1:] + ".)"
	}
	return []Row{row(id, title, OK, fmt.Sprintf("A browser cannot be started here; %s changes are verified without screenshots.%s", kind, said), "")}
}

// usersAppTypes are the app types whose checks may need a signed-in user: people or callers sign in to them.
var usersAppTypes = []string{"web", "api", "rest", "grpc", "desktop", "mobile"}

// checkSignIn (0.53.0): for a project whose app has users, whether it has told MACH how a check signs in when the app
// is run for verification (verify.sign_in). Unset is a note, never a warning: many apps' checks need no sign-in. A
// setting that cannot be used as written (a secret in it, say) is a warning, with what to do. Nothing when the app type
// cannot be told or has no users.
func (s *session) checkSignIn() []Row {
	const id, title = "verify.sign_in", "Signing in for verification"
	var users []string
	for _, kind := range s.appTypes() {
		if contains(usersAppTypes, kind) {
			users = append(users, kind)
		}
	}
	signIn := s.cfg.Verify.SignIn
	if len(users) == 0 && signIn == nil {
		return nil
	}
	if signIn == nil {
		return []Row{row(id, title, OK, fmt.Sprintf("verify.sign_in is not set in %s. If a check of this %s app needs a signed-in user, "+
			"add it so the verifier knows how to sign in, for example: %s. Names of settings only, never their values.",
			configName, strings.Join(users, " and "), strings.Join(strings.Fields(config.SignInExample), " ")), "")}
	}
	if problems := signIn.Problems(); len(problems) > 0 {
		return []Row{row(id, title, Warn, "verify.sign_in in "+configName+" cannot be used as written, so the verifier is not given it: "+
			strings.Join(problems, " "), "Fix verify.sign_in in "+configName+" as said, then run /mach doctor again.")}
	}
	if signIn.Kind == "none" {
		return []Row{row(id, title, OK, "verify.sign_in says this app has no sign-in.", "")}
	}
	return []Row{row(id, title, OK, fmt.Sprintf("verify.sign_in is set (%s): the verifier is told how a check signs in, with %d test %s.",
		signIn.Kind, len(signIn.Users), plural(len(signIn.Users), "identity", "identities")), "")}
}
