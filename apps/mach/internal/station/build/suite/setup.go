package suite

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/store"
)

// The setup command. A ticket's working copy starts with nothing installed. The project may record a setup command
// (build.commands.setup, or --setup-cmd) that installs what its tests need. It runs in a working copy before its first
// test run there, and again whenever the working copy's dependency manifests or lockfiles differ from when it last ran
// there: their fingerprint is kept in the record (build.json's setup_runs for the ticket's working copy, lane.json's for
// a lane's). The join's working copy is new each time, so it is set up each time.

var setupManifests = []string{"package.json", "pyproject.toml", "setup.py", "setup.cfg", "Pipfile", "go.mod", "Cargo.toml", "Gemfile",
	"pom.xml", "build.gradle", "build.gradle.kts", "composer.json", "mix.exs", "pubspec.yaml", "Package.swift", "pnpm-workspace.yaml"}

var setupLockfiles = []string{"package-lock.json", "yarn.lock", "pnpm-lock.yaml", "bun.lockb", "poetry.lock", "Pipfile.lock", "uv.lock",
	"go.sum", "Cargo.lock", "Gemfile.lock", "composer.lock", "mix.lock", "pubspec.lock"}

var (
	requirementsRE = regexp.MustCompile(`^requirements(?:[-_.][\w.-]*)?\.(?:txt|in)$`)
	vendoredRE     = regexp.MustCompile(`(?:^|/)(?:node_modules|vendor|\.venv|venv)/`)
)

// DefaultSetupTimeout is how long the setup command may take, in seconds, unless build.timeouts.setup says otherwise.
const DefaultSetupTimeout = 1800

// SetupRun is one run of the setup command in a working copy: build.json's (or lane.json's) setup_runs[<working copy>].
type SetupRun struct {
	Command     string     `json:"command"`
	Fingerprint string     `json:"fingerprint"`
	Files       []string   `json:"files"`
	Checkout    *uint64    `json:"checkout"` // the identity of the working copy's .git entry; null where it cannot be read
	At          string     `json:"at"`
	Seconds     float64    `json:"seconds"`
	Rest        store.Rest `json:"-"`
}

// IsDependencyFile reports whether a file is a dependency manifest or lockfile, at any depth (a workspace's packages
// each have one), never one inside installed code.
func IsDependencyFile(name string) bool {
	base := path.Base(name)
	return (slices.Contains(setupManifests, base) || slices.Contains(setupLockfiles, base) || requirementsRE.MatchString(base)) &&
		!vendoredRE.MatchString(name)
}

// DependencyFiles are a working copy's dependency files, tracked or new but not ignored (a task may add one), or those
// at its top when it is not a Git working copy.
func DependencyFiles(b *core.Build, work string) []string {
	listed := b.Git(work, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	var names []string
	if listed.OK() {
		names = strings.Split(listed.Stdout, "\x00")
	} else if entries, err := os.ReadDir(work); err == nil {
		for _, e := range entries {
			if e.Type().IsRegular() {
				names = append(names, e.Name())
			}
		}
	}
	var out []string
	for _, n := range names {
		if n != "" && IsDependencyFile(n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// DependencyFingerprint is one digest of the dependency files' names and contents as they are in the working copy now.
func DependencyFingerprint(b *core.Build, work string) string {
	digest := sha256.New()
	for _, name := range DependencyFiles(b, work) {
		content, err := os.ReadFile(filepath.Join(work, name))
		if err != nil {
			content = []byte("(missing)")
		}
		sum := sha256.Sum256(content)
		digest.Write([]byte(name + "\x00" + hex.EncodeToString(sum[:]) + "\n"))
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// CheckoutIdentity is which working copy this is at its path: a worktree made again at the same path (a lane made
// fresh) has a new .git entry, and is set up again though its files are the same. Nil where it cannot be read.
func CheckoutIdentity(work string) *uint64 { return fileIdentity(filepath.Join(work, ".git")) }

// SetupCommand is the setup command recorded for this build; a lane reads it from build.json, where set-commands
// writes it. "" for none.
func (s *Suite) SetupCommand() string {
	owner := s.B.Record
	if p := s.parentRecord(); p != nil {
		owner = p
	}
	if c := str(owner.SetupCmd); strings.TrimSpace(c) != "" {
		return c
	}
	return ""
}

// SetupTimeout is build.timeouts.setup (or audit.timeouts.setup), in seconds; installs are slow, so the default is
// generous.
func (s *Suite) SetupTimeout() int {
	if n := core.SetupLimitSet(s.B.Config); n > 0 {
		return n
	}
	return DefaultSetupTimeout
}

// SetupHint is the command that gives a build its setup command, or changes it.
func SetupHint(ticket string) string {
	return fmt.Sprintf(`%s set-commands %s --setup-cmd "<command>" --reason "<why>"`, core.Cmd, ticket)
}

// setupFailed is the refusal when the setup command fails: it was the setup, not the tests or the plan, and both ways
// forward.
func (s *Suite) setupFailed(command, why, tail string, atStart bool) error {
	b := s.B
	again := "run the same step again, which runs the setup command first"
	change := "change it: " + SetupHint(b.ID)
	if atStart {
		again = fmt.Sprintf("run the start again (%s start %s), which runs the setup command first", core.Cmd, b.ID)
		change = fmt.Sprintf(`start with another one: %s start %s --setup-cmd "<command>", or set build.commands.setup in .factory/config.json`, core.Cmd, b.ID)
	}
	msg := fmt.Sprintf("The setup command (%s) did not finish in the ticket's working copy at %s: %s. The tests were not run, so this says "+
		"nothing about the tests or the plan. Nothing else was recorded.", command, b.Work(), why)
	if tail = strings.TrimRight(tail, " \n"); tail != "" {
		msg += "\n" + tail
	}
	return refusal.New("setup-failed", msg).Then(fmt.Sprintf("If it failed for a passing reason (a network error, say), %s. If the command is wrong, %s.", again, change))
}

// SetupOptions say how EnsureSetup runs.
type SetupOptions struct {
	NoSave  bool // the ticket's build: leave the record unsaved (the caller saves it); a lane always saves
	Force   bool // run it even when it has run here with these dependency files
	AtStart bool // the start's words when it fails
}

// SetupRuns is the record's setup_runs, by working copy.
func SetupRuns(rec *core.Record) map[string]SetupRun {
	runs := map[string]SetupRun{}
	_, _ = rec.Extra("setup_runs", &runs)
	if runs == nil {
		runs = map[string]SetupRun{}
	}
	return runs
}

// EnsureSetup runs the recorded setup command in this working copy when it has not run there yet with these dependency
// files (or Force). It returns what ran, or nil when nothing needed to. A failure refuses under setup-failed.
// 0.38.1: build.py ensure_setup.
func (s *Suite) EnsureSetup(o SetupOptions) (*SetupRun, error) {
	b := s.B
	command := s.SetupCommand()
	if command == "" {
		return nil, nil
	}
	work := b.Work()
	fresh := b.Kind == core.CheckoutBuild // the join's working copy: made new for each join
	runs := SetupRuns(b.Record)
	if last, ok := runs[work]; ok && !o.Force && !fresh && last.Command == command && sameIdentity(last.Checkout, CheckoutIdentity(work)) &&
		last.Fingerprint == DependencyFingerprint(b, work) {
		return nil, nil
	}
	ran, err := b.RunCommand(command, seconds(s.SetupTimeout()), "")
	if err != nil {
		if r, ok := refusal.As(err); ok {
			return nil, s.setupFailed(command, strings.TrimRight(r.Message, "."), "", o.AtStart)
		}
		return nil, err
	}
	if !ran.Passed {
		why := fmt.Sprintf("it ended with exit code %d", ran.ExitCode)
		if ran.TimedOut() {
			why = fmt.Sprintf("it was still running after %d seconds (build.timeouts.setup in .factory/config.json sets how long it may take)", s.SetupTimeout())
		}
		return nil, s.setupFailed(command, why, lastRunes(ran.OutputTail, 1500), o.AtStart)
	}
	record := SetupRun{Command: command, Fingerprint: DependencyFingerprint(b, work), Files: DependencyFiles(b, work),
		Checkout: CheckoutIdentity(work), At: b.Stamp(), Seconds: ran.Seconds}
	if record.Files == nil {
		record.Files = []string{}
	}
	if fresh {
		return &record, nil
	}
	runs[work] = record
	if err := b.Record.SetExtra("setup_runs", runs); err != nil {
		return nil, err
	}
	if b.Kind == core.LaneBuild || !o.NoSave {
		if err := b.Save(); err != nil {
			return nil, err
		}
	}
	return &record, nil
}

func sameIdentity(a, b *uint64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// What a test run prints when the working copy lacks a tool or a dependency, not when a test fails: a runner or an
// import that cannot be found at all, said by the shell, make, Node or Python. Read only on the start's baseline, where
// nothing has changed yet, so a module that cannot be found is the working copy's, never a test written ahead of its
// code.
var environmentFaultRE = regexp.MustCompile(`(?m)command not found` +
	`|^(?:[\w./-]*sh|env|make(?:\[\d+\])?)(?::| \d+:| line \d+:)(?:[^\n]*?:)? (?:No such file or directory|not found)[ \t\r]*$` +
	`|\bError 127\b` +
	`|Cannot find module ['"]` +
	`|\bERR_MODULE_NOT_FOUND\b` +
	`|^(?:E\s+)?ModuleNotFoundError: No module named `)

// EnvironmentFault is the line that shows a failed test run could not find a tool or dependency, or "" for an ordinary
// failure. 0.38.1: build.py environment_fault.
func EnvironmentFault(run *Run) string {
	if run.Passed {
		return ""
	}
	text := run.Output
	if text == "" {
		text = run.OutputTail
	}
	if loc := environmentFaultRE.FindStringIndex(text); loc != nil {
		from := strings.LastIndex(text[:loc[0]], "\n") + 1
		to := len(text)
		if i := strings.Index(text[loc[1]:], "\n"); i >= 0 {
			to = loc[1] + i
		}
		line := []rune(strings.Join(strings.Fields(text[from:to]), " "))
		return string(line[:min(len(line), 300)])
	}
	if run.ExitCode == 127 {
		return "the test command ended with exit code 127, which the shell gives for a command it cannot find"
	}
	return ""
}

// notSetUp is the start's refusal when the baseline could not run for want of a tool or dependency in the ticket's
// working copy.
func (s *Suite) notSetUp(evidence, tail string) error {
	b := s.B
	had := fmt.Sprintf("No setup command is recorded. Give the build one that installs what the project needs (make setup or pnpm install, say), "+
		`and the start runs it in the working copy before the tests: %s start %s --setup-cmd "<command>", or set build.commands.setup `+
		"in .factory/config.json.", core.Cmd, b.ID)
	if command := s.SetupCommand(); command != "" {
		had = fmt.Sprintf("The setup command (%s) ran first and finished, so it does not install everything the tests need. Change it: start "+
			`again with %s start %s --setup-cmd "<command>", or set build.commands.setup in .factory/config.json.`, command, core.Cmd, b.ID)
	}
	msg := fmt.Sprintf("The tests could not run in the ticket's working copy at %s: %s. A tool or dependency the tests need is not installed "+
		"there, so the working copy is not set up. That is not a failing test or a wrong plan. Nothing was recorded for this build, and the "+
		"readiness audit was not marked due.", b.Work(), evidence)
	if tail = strings.TrimRight(tail, " \n"); tail != "" {
		msg += "\n" + tail
	}
	return refusal.New("checkout-not-set-up", msg).
		Then(fmt.Sprintf(`%s If the test command itself is wrong (%s), start again with --test-cmd "<command>".`, had, str(b.Record.TestCmd)))
}

// BaselineRun is the start's baseline run, with a working copy that is not set up named as such (checkout-not-set-up),
// not as failing tests, and a run the limit stopped refused under suite-time-limit. 0.38.1: build.py baseline_run.
func (s *Suite) BaselineRun() (*Run, error) {
	run, err := s.RunSuiteToPass("start", nil, nil)
	if err != nil {
		if r, ok := refusal.As(err); ok && r.Code == "command-missing" {
			return nil, s.notSetUp(strings.TrimRight(r.Message, "."), "")
		}
		return nil, err
	}
	if run.TimedOut() {
		return nil, refusal.New(LimitCode, "The baseline could not finish, so building cannot start. Nothing was recorded for this build. "+
			s.LimitWords(run, fmt.Sprintf("start again (%s start %s)", core.Cmd, s.B.ID), ""))
	}
	if evidence := EnvironmentFault(run); evidence != "" {
		return nil, s.notSetUp(evidence, lastRunes(run.OutputTail, 800))
	}
	return run, nil
}
