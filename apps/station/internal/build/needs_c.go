package build

import "mach/station/internal/pyjson"

// What part C (lint and format checks, install, revise, carry-on, status, set-commands) needs from the other parts.
//
// The first group are functions of other parts that are missing here: whoever joins the parts sets each variable to the
// real function (or replaces the calls). The second group are core functions that are still stubs, or (runTests) that
// reach stubs: each variable starts as the core function, so the real one takes over when its stub is replaced, and the
// tests of this part can stand in for them meanwhile.

// needChangedFiles is build.py changed_files(cell): the checkout's uncommitted files (git status), byproducts left out,
// sorted.
var needChangedFiles func(cell *Cell) []string

// needOwnChanges is build.py own_changes(cell): {"base", "paths" (nil, or a list of names), "note"}.
var needOwnChanges func(cell *Cell) *pyjson.Map

// needSetupCommand is build.py setup_command(cell): the recorded setup command, "" for None.
var needSetupCommand func(cell *Cell) string

// needSetupTimeout is build.py setup_timeout(cell), in seconds.
var needSetupTimeout func(cell *Cell) int

// needSetupHint is build.py setup_hint(ticket_id).
var needSetupHint func(ticketID string) string

// needDependencyFiles is build.py dependency_files(work).
var needDependencyFiles func(work string) []string

// needDependencyFingerprint is build.py dependency_fingerprint(work).
var needDependencyFingerprint func(work string) string

// needCheckoutIdentity is build.py checkout_identity(work): the inode of work/.git as int64, or nil (None).
var needCheckoutIdentity func(work string) any

// needEnvironmentFault is build.py environment_fault(result): the line that shows a tool or dependency is missing, ""
// for None.
var needEnvironmentFault func(result *pyjson.Map) string

// needCalibrateTestFile is build.py calibrate_test_file(cell).
var needCalibrateTestFile func(cell *Cell) (*pyjson.Map, error)

// needRememberPythonCheck is build.py remember_python_check(cell, check).
var needRememberPythonCheck func(cell *Cell, check *pyjson.Map)

// needLimitWords is build.py limit_words(cell, result, again, what="the whole suite") (callers pass what).
var needLimitWords func(cell *Cell, result *pyjson.Map, again, what string) string

// needRoute is build.py route(cell, task_id, holder=None, step="next"): the lane's cell (a Lane) or cell itself.
var needRoute func(cell *Cell, taskID string, holder *string, step string) (*Cell, error)

// needOpenLane is build.py open_lane(cell, name, holder=None, step="next"): the Lane.
var needOpenLane func(cell *Cell, name string, holder *string, step string) (*Cell, error)

// needLaneStatus is build.py lane_status(cell, entry).
var needLaneStatus func(cell *Cell, entry *pyjson.Map) string

// needBringUpToDate is build.py bring_up_to_date(cell, when, loop, findings=None, fetch_as=None): the merge record, or nil
// when the branch was already up to date. findings and fetchAs are "" for None.
var needBringUpToDate func(cell *Cell, when string, loop int64, findings, fetchAs string) (*pyjson.Map, error)

// needMergeNote is build.py merge_note(record): "" for None.
var needMergeNote func(record *pyjson.Map) string

// needMainWords is build.py main_words(cell, synced) (synced nil is None): {"main_note": ...} or an empty map.
var needMainWords func(cell *Cell, synced *pyjson.Map) *pyjson.Map

// Core functions reached through a variable (see above).
var (
	laneRecord  = LaneRecord  // lane_record(cell)
	lanesLock   = LanesLock   // with lanes_lock(cell): body()
	saveShared  = SaveShared  // save_shared(cell)
	ensureSetup = EnsureSetup // ensure_setup(cell, save, force, at_start)
	runTests    = RunTests    // run_tests(cell): reaches EnsureSetup, SuiteLimit and RecordWholeRun
)
