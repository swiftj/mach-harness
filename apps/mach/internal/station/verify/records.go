package verify

import (
	"encoding/json/jsontext"

	"mach/internal/store"
	"mach/internal/work"
)

// The station's records, with 0.38.1's file names, field names and values. The Factory Floor's artifact catalog
// (apps/observer/internal/artifact/catalog.go) reads results.json's head, review_loop, records (kind, result, evidence
// file and sha256), mocks and mock_records; review, merge and the Factory read summary.json.

// Verdicts finish gives.
const (
	Pass               = "PASS"
	FailWithEvidence   = "FAIL_WITH_EVIDENCE"
	NeedsPerson        = work.NotProven // "NEEDS_PERSON"
	IncompleteEvidence = "INCOMPLETE_EVIDENCE"
	SetAside           = "SET_ASIDE" // cell.json "verification" once a person set the verdict aside
)

// File names in a ticket's folder and its evidence folder.
const (
	ResultsFile   = "results.json"
	SummaryFile   = "summary.json"
	FindingsFile  = "findings.md"
	StartFile     = "verify-start.json"   // in the ticket's folder: everything start found
	RecordsFile   = "verify-records.json" // in the ticket's folder, never evidence: an input to record --from
	EntryPoints   = "entry-points.md"     // in the ticket's folder: the builder's way in for the verifier
	suiteLog      = "test-suite.log"
	contractLog   = "contract-check.log"
	testsRunLog   = "tests-run.log"
	appLog        = "app-run.log"
	checksDir     = "checks"
	driverFile    = "driver.sh"
	runLog        = "run.log"
	checkRunFile  = "run.json"
	testsLog      = "tests.log"
	mocksDir      = "mocks"
	observedFile  = "observed.txt"
	exitCodesFile = "exit-codes.json"
)

// autoFiles are written by the station itself and can never stand as a verifier's evidence.
var autoFiles = []string{suiteLog, contractLog, ResultsFile, SummaryFile, FindingsFile, testsRunLog, appLog}

// Results is evidence/results.json: one verification run as it goes.
type Results struct {
	TicketID       string              `json:"ticket_id"`
	SliceID        *string             `json:"slice_id"`
	AppType        string              `json:"app_type"`
	Head           string              `json:"head"`
	ToolsAvailable []string            `json:"tools_available"`
	ReviewLoop     int                 `json:"review_loop"`
	StartedAt      string              `json:"started_at"`
	StartedEpoch   float64             `json:"started_epoch"` // seconds, by the file system's clock: evidence older than it is stale
	Suite          Suite               `json:"suite"`
	Contracts      Contracts           `json:"contracts"`
	Records        map[string]Record   `json:"records"`
	Proof          Proof               `json:"proof"`
	Tries          map[string][]Try    `json:"tries"`
	Unproven       map[string]Unproven `json:"unproven"`
	MaxTries       int                 `json:"max_tries"`

	RunRecipe     *Recipe               `json:"run_recipe,omitzero"`
	Neighbours    *NeighbourChoice      `json:"neighbours,omitzero"`
	BrowserCheck  *ScreenCheck          `json:"browser_check,omitzero"`
	TestsProof    *TestsProof           `json:"tests_proof,omitzero"`
	EvidenceMode  *Mode                 `json:"evidence_mode,omitzero"`
	Mocks         map[string]Mock       `json:"mocks,omitzero"`
	MockRecords   map[string]MockRecord `json:"mock_records,omitzero"`
	CapturedFiles map[string][]string   `json:"captured_files,omitzero"`
	NotDriven     map[string]NotDriven  `json:"not_driven,omitzero"`
	RunTries      []RunTry              `json:"run_tries,omitzero"`
	BuildFindings []string              `json:"build_findings,omitzero"`
	KitAdded      []KitAdded            `json:"kit_added,omitzero"`
	RecipeSaved   *RecipeSaved          `json:"run_recipe_saved,omitzero"`
	CannotDrive   *CannotDrive          `json:"cannot_drive,omitzero"`
	Rest          store.Rest            `json:"-"`
}

// Suite is the project's test suite's run at start, or the build's run of it reused.
type Suite struct {
	Command   string     `json:"command"`
	ExitCode  int        `json:"exit_code"`
	Passed    bool       `json:"passed"`
	Seconds   float64    `json:"seconds"`
	Log       string     `json:"log"`
	HasOutput *bool      `json:"has_output,omitzero"` // nil, as 0.38.1 read it, means it has output
	Hint      string     `json:"hint,omitzero"`
	Reused    *Reused    `json:"reused,omitzero"`
	Note      string     `json:"note,omitzero"`
	Rest      store.Rest `json:"-"`
}

func (s Suite) hasOutput() bool { return s.HasOutput == nil || *s.HasOutput }

// Reused is the build's finish run the suite was taken from.
type Reused struct {
	From    string     `json:"from"`
	RanOn   string     `json:"ran_on"`
	At      string     `json:"at"`
	Seconds *float64   `json:"seconds"`
	Rest    store.Rest `json:"-"`
}

// Contracts is the check of the contract files the plan listed.
type Contracts struct {
	Valid bool       `json:"valid"`
	Files []string   `json:"files"`
	Log   string     `json:"log"`
	Rest  store.Rest `json:"-"`
}

// Record is one check's recorded result.
type Record struct {
	Kind     string         `json:"kind"`
	Result   string         `json:"result"` // "pass" or "fail"
	Note     string         `json:"note"`
	Evidence []EvidenceFile `json:"evidence"`
	At       string         `json:"at"`
	By       string         `json:"by,omitzero"` // "MACH" when the station recorded it itself
	Rest     store.Rest     `json:"-"`
}

// EvidenceFile is one file a record stands on, relative to the evidence folder, with its hash when recorded.
type EvidenceFile struct {
	File   string     `json:"file"`
	SHA256 string     `json:"sha256"`
	Bytes  int64      `json:"bytes"`
	Rest   store.Rest `json:"-"`
}

// Proof is how the ticket's checks are proven: "drive" or "tests", and why.
type Proof struct {
	Proof  string     `json:"proof"`
	Source string     `json:"source"` // "default", "verify.proof", "verify.proof for <app type>", "cannot-run-here", "fallback"
	Why    string     `json:"why"`
	Said   string     `json:"said,omitzero"`
	At     string     `json:"at,omitzero"`
	Rest   store.Rest `json:"-"`
}

// Try is one capture of a check's driver.
type Try struct {
	At       string     `json:"at"`
	ExitCode int        `json:"exit_code"`
	Seconds  float64    `json:"seconds"`
	Note     string     `json:"note,omitzero"`
	Rest     store.Rest `json:"-"`
}

// Unproven is a check MACH could not prove: its driver reached no verdict and no test names it, or the app could not
// be driven here (Environment).
type Unproven struct {
	Tries       int        `json:"tries"`
	FailedTries int        `json:"failed_tries"`
	ExitCode    *int       `json:"exit_code"`
	At          string     `json:"at"`
	LastOutput  *string    `json:"last_output"`
	Note        *string    `json:"note"`
	Reason      string     `json:"reason"`
	Environment bool       `json:"environment,omitzero"`
	Rest        store.Rest `json:"-"`
}

// NotDriven is a check whose driver failed at the cap and that is proven by its tests instead.
type NotDriven struct {
	Reason     string     `json:"reason"`
	At         string     `json:"at"`
	LastOutput string     `json:"last_output"`
	Rest       store.Rest `json:"-"`
}

// RunTry is one start of the app with the recipe in force that did not get ready.
type RunTry struct {
	At      string     `json:"at"`
	Start   string     `json:"start"`
	Problem string     `json:"problem"`
	Seconds float64    `json:"seconds"`
	Rest    store.Rest `json:"-"`
}

// TestsProof is what start found for the checks proven by tests.
type TestsProof struct {
	Run    TestsRun              `json:"run"`
	Checks map[string]TestsCheck `json:"checks"`
	Rest   store.Rest            `json:"-"`
}

// TestsRun is the one run of the tests that name the checks.
type TestsRun struct {
	Command  string     `json:"command"`
	ExitCode int        `json:"exit_code"`
	Passed   bool       `json:"passed"`
	Seconds  float64    `json:"seconds"`
	Log      string     `json:"log"`
	Scope    string     `json:"scope"`
	Rest     store.Rest `json:"-"`
}

// TestsCheck is one check proven by tests: the files that name it, each naming test with its result, and whether
// they passed (nil when no test names it).
type TestsCheck struct {
	Files  []string    `json:"files"`
	Tests  []NamedTest `json:"tests"`
	Passed *bool       `json:"passed"`
	Why    string      `json:"why"`
	Rest   store.Rest  `json:"-"`
}

// NamedTest is a test function that names a check, and its result in the run.
type NamedTest struct {
	File   string `json:"file"`
	Test   string `json:"test"`
	Result string `json:"result"` // "ok", "FAIL", "ERROR", "skipped" or "no result in the run"
}

// Mode is how a web, desktop or mobile slice is evidenced: "screen" or "headless", and why.
type Mode struct {
	Mode     string     `json:"mode"`
	Reason   string     `json:"reason"` // setting, never, no-capture, require, capture, default
	Why      string     `json:"why"`
	ToolSaid string     `json:"tool_said,omitzero"`
	Said     string     `json:"said,omitzero"`
	Rest     store.Rest `json:"-"`
}

// ScreenCheck is what really starting a browser (or the app type's screen capture) for a moment showed.
type ScreenCheck struct {
	CanCapture bool       `json:"can_capture"`
	Tried      []Tried    `json:"tried"`
	Reason     string     `json:"reason"`
	Why        string     `json:"why"`
	Words      string     `json:"words"`
	At         string     `json:"at"`
	Rest       store.Rest `json:"-"`
}

// Tried is one tool the screen check tried.
type Tried struct {
	Tool    string `json:"tool"`
	Outcome string `json:"outcome"`
	Why     string `json:"why"`
}

// Mock is one design mock this run compares, copied into evidence/mocks/.
type Mock struct {
	SHA256  string         `json:"sha256"`
	File    string         `json:"file"` // relative to the evidence folder: mocks/<sha256>.<png|jpg>
	For     *string        `json:"for"`
	Binding bool           `json:"binding"`
	Note    jsontext.Value `json:"note,omitzero"` // as intake wrote it in the manifest
	Rest    store.Rest     `json:"-"`
}

// MockRecord is one mock's side-by-side result.
type MockRecord struct {
	Result      string     `json:"result"` // "matches", "differs", "cannot compare"
	Note        string     `json:"note"`
	Differences []string   `json:"differences"`
	Capture     []string   `json:"capture"`
	At          string     `json:"at"`
	Rest        store.Rest `json:"-"`
}

// KitAdded is a file this run added to, or renamed in, the project's verify kit.
type KitAdded struct {
	Name        string     `json:"name"`
	From        string     `json:"from,omitzero"`
	Replaced    *bool      `json:"replaced,omitzero"`
	RenamedFrom string     `json:"renamed_from,omitzero"`
	At          string     `json:"at"`
	SHA256      string     `json:"sha256"`
	Rest        store.Rest `json:"-"`
}

// RecipeSaved is a recipe this run saved as verify.run, and the one it replaced.
type RecipeSaved struct {
	Recipe   jsontext.Value `json:"recipe"`
	At       string         `json:"at"`
	Said     string         `json:"said"`
	Replaced jsontext.Value `json:"replaced,omitzero"` // the earlier verify.run, as the project had written it
	Rest     store.Rest     `json:"-"`
}

// CannotDrive is the verifier's word that the app cannot be driven here, with what it tried and what MACH saw.
type CannotDrive struct {
	Why    string   `json:"why"`
	At     string   `json:"at"`
	Checks []string `json:"checks"`
	Tried  []string `json:"tried"`
	Seen   Seen     `json:"seen"`
	// SignIn is MACH's own sentence, never the verifier's (0.53.0): the project had not said how to sign in for
	// verification (verify.sign_in) when signing in is what the verifier's words, or every check left open, name.
	SignIn string     `json:"sign_in,omitzero"`
	Rest   store.Rest `json:"-"`
}

// Seen is which setting names the verifier's words mention are set where MACH starts the app: names, never values.
type Seen struct {
	Set    []string   `json:"set"`
	NotSet []string   `json:"not_set"`
	AppLog *string    `json:"app_log"`
	Rest   store.Rest `json:"-"`
}

// NeighbourChoice is the shipped scenarios chosen at start to be proven again (M15), and why.
type NeighbourChoice struct {
	Chosen      []Neighbour `json:"chosen"`
	Skipped     []Skipped   `json:"skipped"`
	Commit      *string     `json:"commit"`
	Branch      *string     `json:"branch"`
	EpicID      *string     `json:"epic_id"`
	Limit       int         `json:"limit"`
	Note        *string     `json:"note"`
	SettingNote string      `json:"setting_note,omitzero"`
	Rest        store.Rest  `json:"-"`
}

// Neighbour is one chosen scenario of another shipped slice.
type Neighbour struct {
	SliceID  string     `json:"slice_id"`
	EpicID   *string    `json:"epic_id"`
	Scenario string     `json:"scenario"`
	Title    string     `json:"title"`
	Covers   []string   `json:"covers"`
	Steps    []Step     `json:"steps"`
	Why      string     `json:"why"`
	ID       string     `json:"id"` // NEIGHBOUR-N
	Rest     store.Rest `json:"-"`
}

// Skipped is a shipped slice or scenario left out, and why.
type Skipped struct {
	SliceID  string `json:"slice_id"`
	Scenario string `json:"scenario,omitzero"`
	Why      string `json:"why"`
}

// Step is one Given, When or Then line of a scenario.
type Step struct {
	Keyword string     `json:"keyword"`
	Text    string     `json:"text"`
	Rest    store.Rest `json:"-"`
}

// Summary is evidence/summary.json: the verdict and what it stands on.
type Summary struct {
	TicketID           string                  `json:"ticket_id"`
	SliceID            *string                 `json:"slice_id"`
	AppType            string                  `json:"app_type"`
	Status             string                  `json:"status"`
	ContractValid      bool                    `json:"contract_valid"`
	HoldoutTestsPassed bool                    `json:"holdout_tests_passed"`
	Head               string                  `json:"head"`
	ReviewLoop         int                     `json:"review_loop"`
	Suite              Suite                   `json:"suite"`
	Checks             map[string]SummaryCheck `json:"checks"`
	Unproven           []string                `json:"unproven"`
	Proof              SummaryProof            `json:"proof"`
	UnprovenChecks     map[string]Unproven     `json:"unproven_checks"`
	Deferred           map[string]Deferred     `json:"deferred,omitzero"`
	OwedAfterRelease   []string                `json:"owed_after_release,omitzero"`
	Tries              map[string]TryCount     `json:"tries"`
	AppStartTries      []RunTry                `json:"app_start_tries,omitzero"`
	NotDrivenAtTheCap  map[string]NotDriven    `json:"not_driven_at_the_cap,omitzero"`
	BuildFindings      []string                `json:"build_findings,omitzero"`
	TestsProof         *TestsProof             `json:"tests_proof,omitzero"`
	SuiteReused        *Reused                 `json:"suite_reused,omitzero"`
	RunRecipe          RecipeInForce           `json:"run_recipe"`
	RecipeSaved        *RecipeSaved            `json:"run_recipe_saved,omitzero"`
	KitAdded           []KitAdded              `json:"kit_added,omitzero"`
	EntryPoints        string                  `json:"entry_points,omitzero"`
	EvidenceFiles      []HashedFile            `json:"evidence_files"`
	EvidenceKinds      map[string][]string     `json:"evidence_kinds"`
	ToolsAvailable     []string                `json:"tools_available"`
	Failures           []string                `json:"failures"`
	Timestamp          string                  `json:"timestamp"`
	Mocks              map[string]SummaryMock  `json:"mocks,omitzero"`
	MockFindings       []string                `json:"mock_findings,omitzero"`
	NeighbourSummary   *NeighbourSummary       `json:"neighbours,omitzero"`
	NeighbourFailures  []string                `json:"neighbour_failures,omitzero"`
	EvidenceMode       *Mode                   `json:"evidence_mode,omitzero"`
	BrowserCheck       *ScreenCheck            `json:"browser_check,omitzero"`
	CannotDrive        *CannotDrive            `json:"cannot_drive,omitzero"`
	SetAside           *SetAsideBy             `json:"set_aside,omitzero"`
	Rest               store.Rest              `json:"-"`
}

// SummaryCheck is one recorded check as the summary lists it.
type SummaryCheck struct {
	Kind     string     `json:"kind"`
	Result   string     `json:"result"`
	Note     string     `json:"note"`
	Evidence []string   `json:"evidence"`
	Proof    string     `json:"proof,omitzero"`
	Rest     store.Rest `json:"-"`
}

// SummaryProof is how the ticket was proven, check by check.
type SummaryProof struct {
	Proof            string            `json:"proof"`
	Source           string            `json:"source"`
	Why              string            `json:"why"`
	Said             string            `json:"said,omitzero"`
	At               string            `json:"at,omitzero"`
	ByTests          []string          `json:"by_tests"`
	Driven           []string          `json:"driven"`
	NotDriven        map[string]string `json:"not_driven"`
	Fallback         *Fallback         `json:"fallback,omitzero"`
	TagsAddedByBuild []string          `json:"tags_added_by_build,omitzero"`
	Rest             store.Rest        `json:"-"`
}

// Fallback is why this run was proven by tests after the app would not start.
type Fallback struct {
	Why  string `json:"why"`
	Said string `json:"said"`
	At   string `json:"at"`
}

// TryCount is how many captures a check had, and how many failed.
type TryCount struct {
	Tries  int `json:"tries"`
	Failed int `json:"failed"`
}

// Deferred is a check that could not be proven and is owed after release: by a person's decision or the setting.
type Deferred struct {
	Route   string     `json:"route"` // "person" or "setting"
	By      string     `json:"by,omitzero"`
	Reason  string     `json:"reason"`
	At      *string    `json:"at,omitzero"`
	Via     *string    `json:"via,omitzero"`
	Setting string     `json:"setting,omitzero"`
	Rest    store.Rest `json:"-"`
}

// HashedFile is an evidence file and its hash at finish.
type HashedFile struct {
	File   string     `json:"file"`
	SHA256 string     `json:"sha256"`
	Rest   store.Rest `json:"-"`
}

// RecipeInForce is the verify.run in force, and whether this verification saved or changed it.
type RecipeInForce struct {
	Recipe  jsontext.Value `json:"recipe"` // as the project wrote it; null when there is none
	Saved   bool           `json:"saved_by_this_ticket"`
	Changed bool           `json:"changed_by_this_ticket"`
	Said    string         `json:"said"`
	Rest    store.Rest     `json:"-"`
}

// SummaryMock is one design mock with its side-by-side result.
type SummaryMock struct {
	SHA256      string         `json:"sha256"`
	File        string         `json:"file"`
	For         *string        `json:"for"`
	Binding     bool           `json:"binding"`
	Note        jsontext.Value `json:"note,omitzero"`
	Result      string         `json:"result"`
	Differences []string       `json:"differences"`
	Capture     []string       `json:"capture"`
	Rest        store.Rest     `json:"-"`
}

// NeighbourSummary is which shipped scenarios were proven again and how each came out.
type NeighbourSummary struct {
	Commit  *string          `json:"commit"`
	Branch  *string          `json:"branch"`
	EpicID  *string          `json:"epic_id"`
	Limit   int              `json:"limit"`
	Checks  []NeighbourCheck `json:"checks"`
	Skipped []Skipped        `json:"skipped"`
	Rest    store.Rest       `json:"-"`
}

// NeighbourCheck is one neighbour and its result.
type NeighbourCheck struct {
	ID       string  `json:"id"`
	SliceID  string  `json:"slice_id"`
	EpicID   *string `json:"epic_id"`
	Scenario string  `json:"scenario"`
	Title    string  `json:"title"`
	Why      string  `json:"why"`
	Result   *string `json:"result"`
}

// SetAsideBy is a person's decision to set the verdict aside and verify the same build again.
type SetAsideBy struct {
	By   string     `json:"by"`
	At   string     `json:"at"`
	Via  string     `json:"via"`
	Was  string     `json:"was"`
	Rest store.Rest `json:"-"`
}

// AfterReleaseMark is one check a person marked proven after release, in cell.json's "proven_after_release" (typed in
// the work package with the other stations' fields of cell.json, written only by this station).
type AfterReleaseMark = work.AfterReleaseMark

// ReadResults is a ticket's evidence/results.json; found is false when no verification has started.
func ReadResults(t *work.Ticket) (r *Results, found bool, err error) {
	r = &Results{}
	found, err = store.ReadOr(t.Path("evidence", ResultsFile), r)
	return r, found, err
}

// ReadSummary is a ticket's evidence/summary.json; found is false when no verification has finished.
func ReadSummary(t *work.Ticket) (s *Summary, found bool, err error) {
	s = &Summary{}
	found, err = store.ReadOr(t.Path("evidence", SummaryFile), s)
	return s, found, err
}
