package core

import "mach/internal/store"

// The shapes of the record's fields that one part of the station writes and others read: the start's baseline run and
// estimate (suite), the setup command's runs (suite, checks), lint at the start (checks, report) and the suspected
// flaky runs (suite). They are defined here so Record can name them; each part keeps an alias under its own name.

// BaselineRun is build.json's baseline_run: the start's whole run, as the start recorded it, without its output and
// its limit. A start that ran nothing records only why (Skipped); a hardening ticket adds a note and what failed. The
// run's fields are pointers so a skipped baseline is written without them, as 0.38.1 writes it.
type BaselineRun struct {
	Command  *string  `json:"command,omitzero"`
	ExitCode *int     `json:"exit_code,omitzero"`
	Passed   *bool    `json:"passed,omitzero"`
	Seconds  *float64 `json:"seconds,omitzero"`

	Skipped        string  `json:"skipped,omitzero"`
	Note           string  `json:"note,omitzero"`
	FailingAtStart *string `json:"failing_at_start,omitzero"` // a hardening ticket's: "" when it started green

	Rest store.Rest `json:"-"` // the run's other fields (its scope, say), kept as the start wrote them
}

// Pass reports whether the baseline ran and passed.
func (b *BaselineRun) Pass() bool { return b != nil && b.Passed != nil && *b.Passed }

// Estimate is build.json's estimate: how long this build should spend on tests, and what the whole suite at every task
// would have cost.
type Estimate struct {
	At                  string     `json:"at"`
	Tasks               int        `json:"tasks"`
	WholeSuiteSeconds   float64    `json:"whole_suite_seconds"`
	ExpectedWholeRuns   int        `json:"expected_whole_runs"`
	ExpectedTestSeconds float64    `json:"expected_test_seconds"`
	OldWaySeconds       float64    `json:"old_way_seconds"`
	Says                string     `json:"says"`
	Rest                store.Rest `json:"-"`
}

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

// FailingTest is one test a failed run names: its file, or for Go its package's folder in the working copy.
type FailingTest struct {
	Name   string     `json:"name"`
	File   string     `json:"file,omitzero"`
	Folder string     `json:"folder,omitzero"` // "." for the module's root
	Rest   store.Rest `json:"-"`
}

// FlakyEntry is one suspected flaky run: build.json's (or lane.json's, or a lane task's) suspected_flaky[].
type FlakyEntry struct {
	Step      string        `json:"step"`
	Task      *string       `json:"task"`
	Loop      int           `json:"loop"`
	At        string        `json:"at"`
	Command   string        `json:"command"`
	RanOn     *string       `json:"ran_on"`
	Tests     []FailingTest `json:"tests"`
	FirstRun  FlakyRun      `json:"first_run"`
	SecondRun FlakyRun      `json:"second_run"`
	Lane      string        `json:"lane,omitzero"`
	Rest      store.Rest    `json:"-"`
}

// FlakyRun is one of the two runs of a suspected flaky entry; only the first keeps its output.
type FlakyRun struct {
	Passed     bool       `json:"passed"`
	ExitCode   int        `json:"exit_code"`
	Seconds    float64    `json:"seconds"`
	OutputTail *string    `json:"output_tail,omitzero"`
	Rest       store.Rest `json:"-"`
}
