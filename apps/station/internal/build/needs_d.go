package build

import "mach/station/internal/pyjson"

// What part D (lanes, lanes-open, hand-back, the join) calls in other parts of build.py that are not ported in the core.
// Whoever joins the parts sets each variable to the real function (for example `needChangedFiles = ChangedFiles` in an
// init), or replaces the calls. The tests of part D set them to bridges that run the Python function itself.

// needRecoverInterrupted is build.py recover_interrupted(cell, step="next") -> Optional[Dict]: a step killed after its
// commit and before its state was written, recorded as done at that commit; the task recovered, or nil. A Lane's state is
// changed in place (the caller holds the lanes' lock).
var needRecoverInterrupted func(cell *Cell, step string) (*pyjson.Map, error)

// needChangedFiles is build.py changed_files(cell) -> List[str]: the checkout's changed and untracked files (git status
// --porcelain --untracked-files=all), byproducts left out, sorted.
var needChangedFiles func(cell *Cell) []string

// needSpecExcerpt is build.py spec_excerpt(cell, ids) -> Dict: the spec's items a task names.
var needSpecExcerpt func(cell *Cell, ids []string) *pyjson.Map

// needWholeSuiteRecord is build.py whole_suite_record(cell) -> Dict: this checkout's whole_suite record in its state, made
// (and stored) empty when there is none yet.
var needWholeSuiteRecord func(cell *Cell) *pyjson.Map

// needRunSuiteToPass is build.py run_suite_to_pass(cell, step, task=None) -> Dict: the whole suite, for a step that needs it
// to pass (task nil is None). A refusal is a *BuildError.
var needRunSuiteToPass func(cell *Cell, step string, task *pyjson.Map) (*pyjson.Map, error)

// needLimitWords is build.py limit_words(cell, result, again, what="the whole suite") -> str.
var needLimitWords func(cell *Cell, result *pyjson.Map, again, what string) string

// needSecondsBetween is build.py seconds_between(earlier, later) -> Optional[float]: nil (None) or a float64.
var needSecondsBetween func(earlier, later any) any

// needFoldLaneHeavy is build.py fold_lane_heavy(whole, own) -> None: at the join, a lane's heavy tier (own, its
// whole_suite record) added to build.json's whole_suite record (whole), in place.
var needFoldLaneHeavy func(whole, own *pyjson.Map)
