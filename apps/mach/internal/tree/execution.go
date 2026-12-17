package tree

import (
	"path/filepath"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/work"
)

// Inside a supervised Factory execution (MACH_EXECUTION_ID set) an execution moves its own ticket through the stations
// and does nothing else. Every command of the tree is on one of two lists here, and a test walks the tree to hold that:
// a new command is refused by that test until it is put on one.
//
//   - executionMay: the stations' work on a ticket, and what only reads.
//   - personOnly: a person's decision or act, the Factory's own controls, setting MACH up on the machine, and work for
//     the project as a whole (taking in slices, observe passes, Product Studio). Each is refused inside an execution
//     under the code person-only, here, before it runs; or, where the station already refuses it inside an execution
//     under a code the apps and skills know, by the station (refusedBy names that code). Where 0.38.1 refused a command
//     inside an execution, it is refused here too; where 0.38.1 said nothing, the rule above decides.
//
// Some commands an execution may run refuse one option of theirs inside it, in the station: `cleanup run --abandon`,
// `merge run --by-person`, `observe bands dismiss`, `adr overview` with content, `next`/`lanes-start` `--by-person`.
//
// And inside an execution every command is refused for any project but the execution's own (MACH_EXECUTION_PROJECT,
// which the executor's wrapper sets), whether named with --project or found from the current folder.

// executionMay is every command an execution may run.
var executionMay = []string{
	"version", "help", "where", "preflight", "next", "status", "schedule", "current", "explain", "doctor", "installed",
	"review-start", "review-tally", "lanes-start", "lanes-join", "lanes-hand-back", "interrupted", "model-used",
	"intent adr-conflict", "intent adr-draft", "intent adrs", "intent check-plan", "intent claim", "intent finalize", "intent next-id",
	"intent open", "intent plan-brief", "intent plan-merge", "intent plan-scouts", "intent plan-skeleton", "intent policies", "intent principles", "intent shipped",
	"intent spec-amend", "intent spec-question", "intent status", "intent ticket-note", "intent validate", "intent widen",
	"ticket view", "ticket fetch", "ticket save", "ticket list", "ticket update", "ticket comment", "ticket request-check",
	"ticket slice-list", "ticket slice-ids", "ticket slice-check", "ticket epic-check", "ticket principles-check",
	"slice check",
	"build add-task", "build answer-note", "build done", "build tests", "build edit-task", "build finish", "build format", "build green", "build hand-back", "build install",
	"build join", "build lanes", "build lanes-measure", "build lanes-open", "build lanes-show", "build lint", "build next", "build red",
	"build remove", "build resolve-main", "build revise", "build set-commands", "build start", "build status", "build try", "build update",
	"verify start", "verify capture", "verify record", "verify save-run", "verify kit", "verify cannot-drive", "verify finish",
	"verify status", "verify browser-check", "verify compare", "verify do http", "verify do screenshot", "verify do run",
	"verify do expect", "verify do save", "verify do note", "verify do wait-for", "verify do port-open", "verify do discover", "verify do path",
	"review start", "review submit", "review tally", "review status",
	"merge plan", "merge run", "merge status", "merge reviews",
	"cleanup plan", "cleanup run", "cleanup orphans", "cleanup status",
	"audit run", "audit gate",
	"observe status", "observe due", "observe bands", "bands",
	"observe eval status", "observe eval compare", "observe eval show", "eval status", "eval compare", "eval show",
	"idea check",
	"adr list", "adr overview", "policy list",
	"product status", "product plan", "product events", "progress",
	"factory status", "factory wake",
	"release status", "release show",
	"app for-skill",
}

// refused is how a person-only command is refused inside an execution: what it is, in words, or (refusedBy) the code
// the station refuses it under itself.
type refused struct {
	what      string
	refusedBy string
}

func here(what string) refused      { return refused{what: what} }
func byStation(code string) refused { return refused{refusedBy: code} }

// personOnly is every command an execution may not run. A key ending in " *" is every command under that group, now
// and later.
var personOnly = map[string]refused{
	// a person's decision or word
	"tooling *":            here("Changing the project's tooling"), // work for the project as a whole, in the project's own folder
	"build repair":         here("Opening a repair task on a person's word"),
	"intent replan":        here("Planning a ticket again"),
	"intent ticket-new":    here("Filing a new ticket"),
	"review approve-human": here("A person's approval of a ticket"),
	"review send-back":     here("A person sending a ticket back to the builder"),
	"review skip-notes":    here("A person letting a ticket go on without fixing the review's notes"),
	"review fix-notes":     here("A person having the review's notes fixed first"),
	"cleanup reopen":       here("Opening a finished ticket again"),
	"cleanup forget":       here("Deleting what cleanup kept for finished tickets"),
	"idea file":            here("Filing an idea"),
	"release qualify":      here("Qualifying a release"),
	"release except":       here("A person's exception to a release check"),
	"intent adr-accept":    byStation("person-only"), "intent adr-exception": byStation("person-only"),
	"intent amend-open": byStation("person-only"), "intent amend-undo": byStation("person-only"),
	"intent spec-answer": byStation("person-only"), "intent spec-question-ask": byStation("person-only"),
	"intent dependency-waive": byStation("person-only"), "intent size-accept": byStation("person-only"),
	"intent park": byStation("person-only"), "intent unpark": byStation("person-only"),
	"intent risk": byStation("person-only"), "intent policy-accept": byStation("person-only"),
	"adr new": byStation("person-only"), "adr settle": byStation("person-only"), "adr accept": byStation("person-only"),
	"adr renumber": byStation("person-only"), "adr baseline": byStation("unattended"),
	"build carry-on": byStation("unattended"), "verify again": byStation("not-a-person"), "verify after-release": byStation("not-a-person"),
	"review except": byStation("unattended"), "review rate": byStation("unattended"), "merge send-back": byStation("not-a-person"),
	"ticket scan-dismiss": byStation("not-a-person"),
	"decide":              byStation("unattended"), "park": byStation("unattended"), "unpark": byStation("unattended"), "report": byStation("unattended"),
	"notify": byStation("unattended"), "notify status": byStation("unattended"), "notify set": byStation("unattended"),
	"notify banner": byStation("unattended"), "notify test": byStation("unattended"), "notify off": byStation("unattended"),
	"observe eval collect": byStation("person-only"), "observe eval add": byStation("person-only"), "observe eval run": byStation("person-only"),
	"eval collect": byStation("person-only"), "eval add": byStation("person-only"), "eval run": byStation("person-only"),
	"studio policy accept": byStation("unattended"),
	// the Factory's own controls
	"factory start": byStation("person-only"), "factory enable": byStation("person-only"), "factory resume": byStation("person-only"),
	"factory serve": byStation("person-only"), "resume": byStation("person-only"),
	"factory pause":   here("Pausing the Factory"),
	"pause":           here("Pausing the Factory"),
	"factory disable": here("Turning the Factory off"),
	"factory stop":    here("Stopping the Factory"),
	"stop":            here("Stopping the Factory"),
	"factory tick":    here("A supervisor's pass"),
	"factory exec":    here("Starting an execution"),
	"app":             here("Opening Product Studio or the Factory Floor"),
	"floor":           here("Opening the Factory Floor"),
	// work for the project as a whole
	"pull":                    here("Taking in ready work and handing it to the Factory"),
	"product intake":          here("Taking in ready slices"),
	"product import":          here("Taking in a ready folder"),
	"product reconcile":       here("Taking in and planning ready slices"),
	"product dispatch":        here("Opening tickets for ready slices"),
	"requests monitor":        here("Taking in monitoring requests"),
	"ticket create":           here("Filing a new ticket"),
	"ticket ingest-telemetry": here("Filing tickets from telemetry"),
	"ticket ingest-scan":      here("Filing tickets from a security scan"),
	"ticket slice-status":     here("Writing a slice's status on its issue"),
	"ticket slice-claim":      here("Claiming a slice's issue"),
	"ticket slice-alive":      here("A sign of life on a slice's issue"),
	"ticket epic-view":        here("Writing how an epic works today on its issue"),
	"observe collect":         here("An observe pass"),
	"observe report":          here("An observe pass"),
	"observe file-ticket":     here("Filing an observe pass's tuning ticket"),
	"studio *":                here("Product Studio"),
	// setting MACH up on this machine
	"install":   here("Installing MACH"),
	"uninstall": here("Removing MACH"),
	"upgrade":   here("Upgrading MACH"),
	"programs":  here("Replacing MACH's programs"),
}

// personOnlyFor is how the command at path is refused inside an execution, and whether it is person-only at all.
func personOnlyFor(path string) (refused, bool) {
	if r, ok := personOnly[path]; ok {
		return r, true
	}
	for key, r := range personOnly {
		if group, ok := strings.CutSuffix(key, " *"); ok && strings.HasPrefix(path, group+" ") {
			return r, true
		}
	}
	return refused{}, false
}

// guard puts the execution's checks in front of every command of the tree that runs.
func guard(c *cli.Command, path []string) {
	if c.Run != nil {
		run, at := c.Run, strings.Join(path, " ")
		c.Run = func(call *cli.Call) (any, error) {
			if call.Env != nil && call.Env(work.ExecutionEnv) != "" {
				if err := ownProject(call); err != nil {
					return nil, err
				}
				if r, ok := personOnlyFor(at); ok && r.refusedBy == "" {
					return nil, refusal.New("person-only", r.what+" is a person's, and this runs inside a supervised Factory execution, which moves "+
						"its own ticket through the stations and does nothing else.").Then("A person runs it in Claude Code (mach " + at + ").")
				}
			}
			return run(call)
		}
	}
	for _, s := range c.Sub {
		guard(s, append(append([]string{}, path...), s.Name))
	}
}

// ownProject refuses, inside an execution, a project that is not the execution's own.
func ownProject(call *cli.Call) error {
	own := call.Env(work.ExecutionProjectEnv)
	if own == "" || call.Project == "" || sameFolder(own, call.Project) {
		return nil
	}
	return refusal.Newf("person-only", "This supervised Factory execution works in %s only, and %s is another project.", own, call.Project).
		Then("A person works in that project from its own folder in Claude Code.")
}

func sameFolder(a, b string) bool {
	clean := func(p string) string {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			p = real
		}
		return filepath.Clean(p)
	}
	return clean(a) == clean(b)
}
