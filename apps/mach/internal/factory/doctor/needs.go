package doctor

import (
	"context"

	"mach/internal/config"
	"mach/internal/factory/doctor/apps"
	"mach/internal/factory/doctor/qualify"
	"mach/internal/refusal"
)

// Needs is what the doctor takes from areas written beside it. A need nobody supplied leaves its row "not_checked"
// (the doctor never stops for one), except where Background needs it: there it refuses under not-joined.
type Needs struct {
	// Version is this mach's own version ("dev" for a local build), and Self the path of the program running now
	// (os.Executable, taken when the tree is built). The "mach" row compares .factory/bin/mach with them.
	Version string
	Self    string

	// Sideload is the organization's managed settings, read from the files Claude Code reads: the file that switches
	// off --plugin-dir (disableSideloadFlags), "" when none does, and every managed settings file that could be read.
	// 0.38.1: doctor.sideload_switched_off; the managed settings are the supervisor area's (factory/supervise) from
	// 0.50.0, so the doctor, pull and the supervisor read them one way.
	Sideload func(env func(string) string) (switchedOff string, read []string)

	// CannotStart is the record that no Factory execution can start on this machine, nil when there is none.
	// 0.38.1: executor.cannot_start_here (which also records the managed settings' refusal and clears a record only
	// they made); the record, .factory/local/executions-cannot-start.json, is the executor's (factory/supervise).
	CannotStart func(project string, env func(string) string) *CannotStart

	// Session is how this Claude Code session's process is found, for a Factory tied to it. 0.38.1:
	// service.session_lookup (the supervisor area's).
	Session func(env func(string) string) SessionFound

	// Models asks each model one short question (mode "ask"), or none ("skip"), or only when this machine has no
	// recent check and automatic is true (""), records on this machine (.factory/local/models.json) what it learnt,
	// and says what it found. 0.38.1: doctor.check_models over models.py (probe_all, remember, forget, step_down,
	// record_change); models.json is the area's that owns models.py.
	Models func(ctx context.Context, project string, cfg *config.Config, mode string, automatic bool) (ModelsFound, error)

	// Browser is the verify station's check of whether a headless browser starts here, with a time limit. 0.38.1:
	// verify/browser.py check (the verify station's screenCheck is not exported yet).
	Browser func(ctx context.Context, project, appType string) (canCapture bool, words string, err error)

	// Qualify and Apps are the sub-packages' own needs.
	Qualify qualify.Needs
	Apps    apps.Needs
}

// CannotStart is why no Factory execution can start here, as the executor recorded it.
type CannotStart struct {
	Code   string `json:"code"`
	Why    string `json:"why"`
	SeenIn string `json:"seen_in"` // "execution", "check" or "managed-settings"
	At     string `json:"at"`
}

// SessionFound is how this Claude Code session's process was found: By is "ps", "environment" (CLAUDE_PID) or ""
// when it was not; PSRead says whether the process list could be read.
type SessionFound struct {
	By     string
	PSRead bool
}

// ModelsFound is what the models check found, in the models' owner's words where they name a change.
type ModelsFound struct {
	// NotChecked says why no model was asked and nothing is on record: "skipped", "not yet", "no claude", or what
	// the answers said when none told either way. "" when there is a check on record.
	NotChecked string
	At         string   // when the check on record was made
	Answered   []string // the models that answered, best first
	Unknown    []string // the models whose answer said neither way
	UnknownWhy string
	Changes    []string // "build now runs on sonnet instead of opus, because ..."
	Stays      []string // "build stays on opus, because no other model was found that this account can use"
	Until      string   // when MACH tries the set models again
	Untold     []string // tiers whose model could not be told
}

// notJoined is the refusal of a need nobody supplied.
func notJoined(what string) error {
	return refusal.Newf("not-joined", "%s is not joined to this program yet.", what).
		Then("Use a mach built with every area joined (make mach), or run this check from a full install.")
}
