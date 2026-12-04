// Package report is what the build station's finish puts in build-report.json, the record the verify, review and
// merge stations read: this ticket's own changes (what main brought left out), the styling findings, where the build's
// time went, the whole-suite run the finish may reuse, and the ADRs in force. Report types the file; Read and Write are
// its one way to and from disk, so nothing 0.38.1 or another version wrote is lost (every struct keeps a Rest).
//
// The finish (the build package) writes the report; the merge station moves its head, the resolve-main machinery its
// head and merges. Nothing here prints or reads the clock: the *core.Build gives the time.
package report

import (
	"encoding/json/jsontext"
	"fmt"
	"path/filepath"

	"mach/internal/station/build/core"
	"mach/internal/station/build/suite"
	"mach/internal/store"
)

// File is the report's name in the ticket's folder.
const File = "build-report.json"

// SuiteLog is the finish's whole-suite output kept beside the report, which the verify station may reuse.
const SuiteLog = "build-suite.log"

// Report is build-report.json.
type Report struct {
	TicketID            string           `json:"ticket_id"`
	SliceID             *string          `json:"slice_id"`
	Status              string           `json:"status"` // "BUILT", or "REOPENED" when a command changed after the finish failed
	FinishedAt          string           `json:"finished_at"`
	Branch              *string          `json:"branch"`
	Baseline            string           `json:"baseline"`
	Head                string           `json:"head"`
	ReviewLoop          int              `json:"review_loop"`
	Risk                *string          `json:"risk"`
	HumanReviewRequired bool             `json:"human_review_required"`
	Tests               Tests            `json:"tests"`
	Lint                Check            `json:"lint"`
	Tasks               []TaskLine       `json:"tasks"`
	SeenFailingFirst    int              `json:"tests_seen_failing_first"`
	NewTestsFirstRun    NewTestsFirstRun `json:"new_tests_first_run"`
	PassingOnFirstRun   []string         `json:"tests_passing_on_first_run"`
	WrittenEarly        []string         `json:"tests_written_early"`
	ImplsAlreadyDone    []string         `json:"impls_already_done"`
	Deviations          []core.Deviation `json:"deviations"`
	FilesChanged        []string         `json:"files_changed"`
	Diff                string           `json:"diff"`
	ComparedWith        string           `json:"compared_with"`
	MainMerges          MainMerges       `json:"main_merges"`
	TestFiles           []string         `json:"test_files"`
	StylingFindings     []string         `json:"styling_findings"`
	Timing              Timing           `json:"timing"`
	ADRs                ADRs             `json:"adrs"`
	SecretScan          SecretScan       `json:"secret_scan"`

	// Written only when there is something to say, so a build without one reports as before.
	TestFileCommand *string            `json:"test_file_command,omitzero"` // the checked way to run only some test files
	Format          *Check             `json:"format,omitzero"`            // only with a recorded format command
	LintAtStart     *LintAtStart       `json:"lint_at_start,omitzero"`
	EntryPoints     string             `json:"entry_points,omitzero"` // entry-points.md, in the ticket's folder
	CommandChanges  []jsontext.Value   `json:"command_changes,omitzero"`
	Installs        []Install          `json:"installs,omitzero"`
	SuspectedFlaky  []suite.FlakyEntry `json:"suspected_flaky,omitzero"`
	// Lanes is the lane plan, each lane and the join (report_lanes); its shape is the lanes commands'.
	Lanes jsontext.Value `json:"lanes,omitzero"`

	// Written by set-commands after the finish: each change of command, and when the new one failed, the reopening.
	CommandsChangedAfterFinish []jsontext.Value `json:"commands_changed_after_finish,omitzero"`
	Reopened                   jsontext.Value   `json:"reopened,omitzero"`

	Rest store.Rest `json:"-"`
}

// Tests is the finish's whole-suite run, or the run it reused: a suite run without its output.
type Tests struct {
	Command  string  `json:"command"`
	ExitCode int     `json:"exit_code"`
	Passed   bool    `json:"passed"`
	Seconds  float64 `json:"seconds"`
	Scope    string  `json:"scope,omitzero"`
	// ReusedFrom is the task (or "join") whose run on exactly this code was reused; ReusedRunSeconds how long that run took.
	ReusedFrom       string   `json:"reused_from,omitzero"`
	ReusedRunSeconds *float64 `json:"reused_run_seconds,omitzero"`
	Note             string   `json:"note,omitzero"`
	RanOn            string   `json:"ran_on,omitzero"` // the commit the suite ran on, so verify may reuse it
	Log              string   `json:"log,omitzero"`    // SuiteLog, when the run printed something
	// Everything else a suite run records (limit_seconds, slowest, heavy, why_whole, ...) is kept as it was.
	Rest store.Rest `json:"-"`
}

// TestsOf is a suite run as the report keeps it: everything but its output.
func TestsOf(run *suite.Run) (Tests, error) {
	var t Tests
	data, err := store.Marshal(run)
	if err != nil {
		return t, fmt.Errorf("reading the suite run: %w", err)
	}
	if err := store.Unmarshal(data, &t); err != nil {
		return t, fmt.Errorf("reading the suite run: %w", err)
	}
	delete(t.Rest, "output_tail")
	delete(t.Rest, "output")
	return t, nil
}

// Check is one run of the lint command or of the format check: in the report, in lint's answer, and in the finish.
type Check struct {
	Command  *string  `json:"command"`
	Status   string   `json:"status"` // "pass", "fail", "none configured", "unverified", "failing-at-start"
	ExitCode *int     `json:"exit_code,omitzero"`
	Passed   *bool    `json:"passed,omitzero"` // lint only: the run's own verdict
	Seconds  *float64 `json:"seconds,omitzero"`
	// WouldChange are the ticket's files the format command would change.
	WouldChange []string `json:"would_change,omitzero"`
	Note        string   `json:"note,omitzero"`
	// OutputTail is what a failing run printed; the report leaves it out (Reported).
	OutputTail string     `json:"output_tail,omitzero"`
	Rest       store.Rest `json:"-"`
}

// Reported is the check as the report keeps it: without what the run printed.
func (c Check) Reported() Check {
	c.OutputTail = ""
	return c
}

// LintAtStart is how the lint command did when the build started, before any change: build.json's lint_at_start, and
// the report's.
type LintAtStart struct {
	Command  string     `json:"command"`
	Status   string     `json:"status"` // "pass", "fail", "unverified"
	ExitCode *int       `json:"exit_code,omitzero"`
	Seconds  *float64   `json:"seconds,omitzero"`
	Note     string     `json:"note,omitzero"`
	At       string     `json:"at"`
	Rest     store.Rest `json:"-"`
}

// TaskLine is one task as the report lists it.
type TaskLine struct {
	ID       string  `json:"id"`
	Kind     string  `json:"kind"`
	Status   string  `json:"status"`
	Commit   *string `json:"commit"`
	Note     *string `json:"note"`
	FirstRun *string `json:"first_run"`
	Loop     *int    `json:"loop"`
	// A task built in a lane (report_lanes): its lane, the commit there, the commit its tests ran on.
	Lane       string     `json:"lane,omitzero"`
	LaneCommit *string    `json:"lane_commit,omitzero"`
	RanOn      *string    `json:"ran_on,omitzero"`
	SetAside   *bool      `json:"set_aside,omitzero"`
	HandedBack *bool      `json:"handed_back,omitzero"`
	Rest       store.Rest `json:"-"`
}

// LineOf is a task as the report lists it: its id, kind, status, commit, note, first run and round.
func LineOf(t *core.Task) TaskLine {
	line := TaskLine{ID: t.ID, Kind: t.Kind, Status: t.Status, Commit: t.Commit, Loop: t.TaskLoop}
	if t.Note != "" {
		line.Note = &t.Note
	}
	if t.FirstRun != "" {
		line.FirstRun = &t.FirstRun
	}
	return line
}

// NewTestsFirstRun counts the new tests seen failing on their first run, and those that already passed, by task.
type NewTestsFirstRun struct {
	SeenFailing    int                       `json:"seen_failing"`
	AlreadyPassing map[string]jsontext.Value `json:"already_passing"`
	CheckedTasks   []string                  `json:"tasks_checked_test_by_test"`
	Rest           store.Rest                `json:"-"`
}

// MainMerges is each merge of main into the branch during the build.
type MainMerges struct {
	Enabled bool             `json:"enabled"`
	Merges  []core.MainMerge `json:"merges"`
	Note    string           `json:"note"`
	Rest    store.Rest       `json:"-"`
}

// MainMergesNote is what the report says of the merges of main, before own_changes' own note.
const MainMergesNote = "Each merge brought the latest commit in the project's own folder into the branch at the start of the build or of a " +
	"revision. A merge is not a task: what it brought came from main, so it is not in files_changed or diff and was not scanned for " +
	"secrets as this ticket's added lines."

// SecretScan is whether the secret scan ran, and each place a builder said held no secret, with their reason.
type SecretScan struct {
	Enabled    bool         `json:"enabled"`
	NotASecret []NotASecret `json:"not_a_secret"`
	Rest       store.Rest   `json:"-"`
}

// NotASecret is one not-a-secret override: the task, the builder's reason, and the places (never the values).
type NotASecret struct {
	Task       *string          `json:"task"`
	Reason     string           `json:"reason"`
	Candidates []jsontext.Value `json:"candidates"`
	Rest       store.Rest       `json:"-"`
}

// Install is one run of install for a task: the task's installs[] in build.json, and (with Task) the report's.
type Install struct {
	Task     string     `json:"task,omitzero"` // the report's only
	Packages []Package  `json:"packages"`
	Manager  string     `json:"manager"`
	Folder   string     `json:"folder"`
	Command  string     `json:"command"`
	ExitCode int        `json:"exit_code"`
	Seconds  float64    `json:"seconds"`
	Changed  []string   `json:"changed"`
	At       string     `json:"at"`
	Loop     int        `json:"loop"`
	Lane     string     `json:"lane,omitzero"`
	Rest     store.Rest `json:"-"`
}

// Package is one package installed, at its pinned version.
type Package struct {
	Name    string     `json:"name"`
	Version string     `json:"version"`
	Dev     bool       `json:"dev"`
	Rest    store.Rest `json:"-"`
}

// Read reads build-report.json from a ticket's folder; false when there is none.
func Read(root string) (*Report, bool, error) {
	var r Report
	found, err := store.ReadOr(filepath.Join(root, File), &r)
	if err != nil {
		return nil, false, fmt.Errorf("reading %s: %w", File, err)
	}
	if !found {
		return nil, false, nil
	}
	return &r, true, nil
}

// Write writes build-report.json into a ticket's folder, whole or not at all.
func Write(root string, r *Report) error {
	if err := store.Write(filepath.Join(root, File), r); err != nil {
		return fmt.Errorf("writing %s: %w", File, err)
	}
	return nil
}
