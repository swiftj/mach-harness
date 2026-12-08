package doctor

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mach/internal/store"
)

// ManifestPath is the install record, relative to the project: which version of MACH is installed and the SHA-256 of
// every file the install wrote. The setup area writes it (0.38.1: bin/mach); the doctor only reads it.
const ManifestPath = ".factory/.mach-manifest.json"

// Manifest is the install record as 0.38.1's installer writes it; the doctor reads version, files and programs.
type Manifest struct {
	Version  string                   `json:"version"`
	Files    map[string]string        `json:"files"`
	Programs map[string]ProgramRecord `json:"programs,omitzero"`
	Rest     store.Rest               `json:"-"`
}

// ProgramRecord is one prebuilt program's entry in the install record.
type ProgramRecord struct {
	Version string     `json:"version"`
	Source  string     `json:"source"`
	Rest    store.Rest `json:"-"`
}

// machPath is where MACH's one program is in a project.
const machPath = ".factory/bin/mach"

// localBuild is the install record's source for a copy built in a MACH checkout (0.38.1: bin/mach).
const localBuild = "this MACH checkout's own build"

const programLimit = 10 * time.Second

// ProgramVersion asks a mach program which version it is (`mach version --json`, with a time limit): its version, or
// what went wrong as the end of a sentence that starts with its path.
func ProgramVersion(ctx context.Context, path string, environ []string) (version, problem string) {
	s := &session{environ: environ}
	got := s.ask(ctx, "", programLimit, path, "version", "--json")
	if !got.answered() {
		return "", got.Why
	}
	if got.Code != 0 {
		return "", fmt.Sprintf("exited with status %d when asked `version`", got.Code)
	}
	var answer struct {
		Version string `json:"version"`
	}
	if json.Unmarshal([]byte(got.Out), &answer) == nil && answer.Version != "" {
		return answer.Version, ""
	}
	// A mach that does not answer in JSON says "mach <version>" on its first line.
	if words := strings.Fields(firstLine(got.Out, 200)); len(words) == 2 && words[0] == "mach" {
		return words[1], ""
	}
	return "", "did not answer `version` with its version"
}

// machVersion is the version of .factory/bin/mach: this program's own when that is the one running now.
func (s *session) machVersion(ctx context.Context, path string) (string, string) {
	if s.needs.Self != "" && s.needs.Version != "" && resolved(s.needs.Self) == resolved(path) {
		return s.needs.Version, ""
	}
	return ProgramVersion(ctx, path, s.environ)
}

// checkMach is the one program, .factory/bin/mach: there, runs, and the version of the skill files the install record
// names. A program and skill files of two versions disagree about commands, so one of them must be brought to the
// other.
func (s *session) checkMach() []Row {
	const id, title = "mach", "MACH's program"
	if !s.factory {
		return []Row{row(id, title, NotChecked, "MACH is not installed here, so there is no .factory/bin/mach to check.",
			"Install MACH in this project with install.sh, then run this check again.")}
	}
	path := filepath.Join(s.project, filepath.FromSlash(machPath))
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		running := ""
		if s.needs.Version != "" {
			running = fmt.Sprintf(" This check is run by MACH %s from elsewhere.", s.needs.Version)
		}
		return []Row{row(id, title, Fail, machPath+" is not there, so the skills, the Factory and MACH's apps cannot run MACH in this project."+running,
			"Run install.sh in this project again: it puts the program at "+machPath+" and writes the skill files of the same version.")}
	}
	version, problem := s.machVersion(context.Background(), path)
	if problem != "" {
		return []Row{row(id, title, Fail, machPath+" "+problem+".",
			"Run install.sh in this project again: it fetches a fresh copy, checks it against its published checksum and puts it in place.")}
	}
	files := ""
	if s.manifest != nil {
		files = s.manifest.Version
	}
	local := version == "dev"
	if s.manifest != nil {
		if rec, ok := s.manifest.Programs[machPath]; ok && rec.Source == localBuild {
			local = true
		}
	}
	shown := "MACH " + version
	if version == "dev" {
		shown = "a local build of MACH"
	}
	switch {
	case files == "":
		return []Row{row(id, title, Warn, fmt.Sprintf("%s runs and is %s, but the install record names no version, so whether the skill "+
			"files are of the same version cannot be told.", machPath, shown),
			"Run "+machPath+" install in this project: it writes the skill files of its own version and records it.")}
	case version == files:
		return []Row{row(id, title, OK, fmt.Sprintf("%s runs and is MACH %s, the version of the skill files installed here.", machPath, version), "")}
	case local:
		return []Row{row(id, title, OK, fmt.Sprintf("%s runs and is %s; the skill files installed here are MACH %s. A local build is "+
			"not compared with a release.", machPath, shown, files), "")}
	}
	detail := fmt.Sprintf("%s is MACH %s, but the skill files installed here are MACH %s, so a skill may call a "+
		"command the program does not have.", machPath, version, files)
	if newer(version, files) {
		return []Row{row(id, title, Warn, detail, "Run "+machPath+" install in this project: it writes the skill files of MACH "+version+
			" and records it. Nothing you made is changed.")}
	}
	return []Row{row(id, title, Warn, detail, "Run "+machPath+" upgrade in this project (or install.sh again): it brings the program to "+
		"MACH "+files+" or later and writes the skill files to match.")}
}

// newer reports whether version a is later than b; versions that are not three numbers compare as not newer.
func newer(a, b string) bool {
	pa, oka := versionParts(a)
	pb, okb := versionParts(b)
	if !oka || !okb {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func versionParts(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// checkShell: Claude Code runs MACH's commands, the belt's steps and Git's hooks through bash.
func (s *session) checkShell() []Row {
	const id, title = "shell", "Shell"
	bash := s.which("bash")
	if bash == "" {
		return []Row{row(id, title, Fail, "bash is not on PATH. Claude Code runs MACH's commands through it, and so do the belt's steps.",
			"Install bash (it comes with macOS and Linux; on Windows, Git for Windows brings it), then run this check again.")}
	}
	got := s.ask(context.Background(), s.project, programLimit, bash, "--version")
	if !got.answered() {
		return []Row{row(id, title, NotChecked, "bash "+got.Why+".", "Check that bash works in a terminal.")}
	}
	if !got.ok() {
		return []Row{row(id, title, Warn, "bash is on PATH but 'bash --version' failed.", "Check that bash works in a terminal.")}
	}
	return []Row{row(id, title, OK, firstLine(got.Out, 80)+".", "")}
}

func (s *session) checkClaude() []Row {
	const id, title = "claude", "Claude Code"
	claude := s.which("claude")
	if claude == "" {
		return []Row{row(id, title, Warn, "The 'claude' program is not on PATH, so no Factory execution can start here; work in the conversation is not affected.",
			"Install Claude Code's command-line program for the Factory to run work in the background; the desktop app with MACH works without it.")}
	}
	got := s.ask(context.Background(), s.project, programLimit, claude, "--version")
	if !got.answered() {
		return []Row{row(id, title, NotChecked, "'claude --version' "+got.Why+".", "Check that 'claude --version' works in a terminal.")}
	}
	if !got.ok() {
		return []Row{row(id, title, Warn, "'claude --version' failed.", "Reinstall or update Claude Code.")}
	}
	return []Row{row(id, title, OK, strings.TrimRight("Claude Code "+firstLine(got.Out, 80), " ")+".", "")}
}

// checkSession: whether /mach pull can tie a Factory to this Claude Code session. Only inside Claude Code.
func (s *session) checkSession(ctx context.Context) []Row {
	const id, title = "session", "This Claude Code session"
	if s.env("CLAUDECODE") == "" {
		return []Row{row(id, title, NotChecked, "It is checked when the doctor runs inside Claude Code.", "")}
	}
	if s.needs.Session == nil {
		return []Row{row(id, title, NotChecked, "It could not be checked: finding the session is not joined to this program.", "")}
	}
	found := s.needs.Session(ctx, s.env)
	ps := "the process list (ps) could not be read here, as under Claude Code's sandbox"
	if found.PSRead {
		ps = "the process list (ps) could be read"
	}
	switch found.By {
	case "ps":
		return []Row{row(id, title, OK, "Found in the process list (ps): /mach pull can start a Factory that lives with this session.", "")}
	case "environment":
		return []Row{row(id, title, OK, "Found from CLAUDE_PID, which Claude Code sets; "+ps+". /mach pull can start a Factory that lives with this session.", "")}
	}
	return []Row{row(id, title, Warn, "MACH cannot find this session's process: "+ps+", and Claude Code named no process (CLAUDE_PID). "+
		"So /mach pull starts no background Factory tied to this session; this conversation runs the Factory itself, batch after "+
		"batch, and stops when the conversation does.",
		"Nothing to fix for work in the conversation. For a Factory that carries on without the conversation, run /mach factory start.")}
}

// sideloadKey is the managed setting that switches off Claude Code's --plugin-dir, which every Factory execution uses to
// load MACH.
const sideloadKey = "disableSideloadFlags"

const factoryNeedsPluginDir = "The Factory starts every execution with Claude Code's --plugin-dir, so it can run none here, in the " +
	"background or tied to this session. /mach pull and /mach <ticket> still do the work from this conversation, through the belt workflow, " +
	"which needs no --plugin-dir."

func (s *session) checkManagedSettings() []Row {
	const id, title = "managed_settings", "Organization settings"
	if s.needs.Sideload == nil {
		return []Row{row(id, title, NotChecked, "It could not be checked: reading the managed settings is not joined to this program.", "")}
	}
	path, read := s.needs.Sideload(s.env)
	if path != "" {
		return []Row{row(id, title, Warn, fmt.Sprintf("Your organization's managed settings switch off --plugin-dir (%s in %s). %s",
			sideloadKey, path, factoryNeedsPluginDir),
			"Nothing to fix for work in the conversation. A Factory that runs without the conversation needs --plugin-dir allowed for "+
				"this project in the organization's managed settings ("+sideloadKey+").")}
	}
	if len(read) > 0 {
		return []Row{row(id, title, OK, "The managed settings on this computer do not switch off --plugin-dir, which the Factory uses to "+
			"load MACH into each execution.", "")}
	}
	return []Row{row(id, title, OK, "No managed settings file is on this computer. An organization can also send its settings from its "+
		"account, which the doctor cannot read; /mach factory start says so if --plugin-dir is switched off.", "")}
}

// checkWorkflows: a pull from a conversation runs through the belt workflow, which builds a ticket's parts at the same
// time. Where an organization switches workflows off, the conversation does the same with sub-agents; said only then.
func (s *session) checkWorkflows() []Row {
	if s.needs.Workflows == nil {
		return nil
	}
	where := s.needs.Workflows(s.env)
	if where == "" {
		return nil
	}
	return []Row{row("workflows", "Workflows", Warn, fmt.Sprintf("Claude Code's workflows are switched off here (%s). /mach pull and /mach <ticket> "+
		"then run from the conversation with sub-agents, still building a ticket's parts at the same time, and say so in one line.", where),
		"Nothing to fix for the work to go on. To run through the workflow, workflows need allowing (disableWorkflows in the organization's managed settings).")}
}

// checkFactoryTools is said only when the Factory's allowed tools are an earlier MACH's.
func (s *session) checkFactoryTools(ctx context.Context) []Row {
	if s.needs.ConsentOutdated == nil || !s.needs.ConsentOutdated(ctx, s.project) {
		return nil
	}
	return []Row{row("factory_tools", "Factory tools", Fail, "The Factory was turned on here by an earlier MACH, and the tools it was allowed then "+
		"name Python scripts this version no longer has, so nothing can run in the background until they are carried over.",
		"Run: .factory/bin/mach install  (it replaces those scripts with MACH's one program and keeps everything else you allowed), "+
			"or /mach factory start to choose again.")}
}

// checkExecutionsStart is said only when the Factory recorded that no execution can start here.
func (s *session) checkExecutionsStart() []Row {
	if !s.factory || s.needs.CannotStart == nil {
		return nil
	}
	found := s.needs.CannotStart(s.project, s.env, s.now())
	if found == nil || found.Why == "" {
		return nil
	}
	when := found.At
	if len(when) > 16 {
		when = when[:16]
	}
	when = strings.Replace(when, "T", " ", 1)
	return []Row{row("factory_executions", "Factory executions", Warn,
		fmt.Sprintf("The Factory's last execution here could not start (%s): %s So /mach pull runs its batches in this conversation, step by step.",
			when, found.Why),
		"Nothing to fix for work in the conversation. Once the reason is gone, /mach factory start checks with Claude Code again "+
			"and clears this when an execution can start.")}
}

// hosts are MACH's two apps' programs, which `mach programs` fetches beside mach.
var hosts = []struct{ dest, what string }{
	{".factory/bin/mach-studio", "Product Studio's visual app"},
	{".factory/bin/mach-observer", "the Factory Floor"},
}

func (s *session) checkHosts() []Row {
	if !s.factory {
		return nil
	}
	var rows []Row
	for _, h := range hosts {
		name := filepath.Base(h.dest)
		path := filepath.Join(s.project, filepath.FromSlash(h.dest))
		id := "hosts." + name
		switch {
		case isFile(path) && executable(path):
			rows = append(rows, row(id, name, OK, fmt.Sprintf("%s is present and can run (%s).", h.dest, h.what), ""))
		case isFile(path):
			rows = append(rows, row(id, name, Warn, h.dest+" is present but cannot be run.",
				"Run "+machPath+" programs in this project to fetch a fresh copy."))
		default:
			rows = append(rows, row(id, name, Warn, fmt.Sprintf("%s is not installed, so %s cannot open in a browser; the terminal still works.", h.dest, h.what),
				"Run "+machPath+" programs in this project to fetch it (published for macOS on Apple silicon)."))
		}
	}
	return rows
}
