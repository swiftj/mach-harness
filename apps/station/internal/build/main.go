package build

// build.py's main and what it calls before a command runs: the take-over check (claim), the checkout's sync around the
// step (workspace), the project's folder, and the refusal's printing and telemetry.

import (
	"os"
	"regexp"
	"strings"

	"mach/station/internal/claim"
	"mach/station/internal/pyjson"
	"mach/station/internal/workspace"
)

func usageOf(prog string) string { return usageText[prog] }
func helpOf(prog string) string  { return helpText[prog] }

// SplitHolder is split_holder(parser, argv): the arguments to parse, and the --holder given (nil when none).
func SplitHolder(argv []string) ([]string, *string) {
	return claim.StationArgv(holderCommands(buildParser()), argv)
}

// TakenOver is taken_over(project, ticket_id, holder, command): the refusal for a displaced worker, or for a holderless
// call that changes something while a take-over stands; "" (None) otherwise.
func TakenOver(project, ticketID string, holder *string, command string) string {
	return claim.StationStop(project, ticketID, holder, command, Reads)
}

// Guarded is guarded(project, ticket_id, holder, run): after a take-over, say once which commits were made outside MACH's
// stations since (claim.Watch), run the step inside the checkout's sync (workspace.Around), then record the commit it
// ends on as a station's (claim.Record). A step that fails records nothing.
func Guarded(project, ticketID string, run func() (int, error)) (int, error) {
	cellDir := pyjson.Join(project, ".factory", "worktrees", ticketID)
	if said := claim.Watch(cellDir, ticketID); said != "" {
		Warn("warning: " + said)
	}
	code, err := workspace.Around(project, ticketID, run, func(message, code string) error { return Refuse(message, code) }, true)
	if err != nil {
		return code, err
	}
	claim.Record(cellDir)
	return code, nil
}

var slugRe = regexp.MustCompile(`\A[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+\z`)

// ProjectFolder is project_folder(given): the folder named with --project (resolved), or the project found from the
// working folder. A folder that does not exist is said in plain words on stderr and ok is false: Python's SystemExit(2).
func ProjectFolder(given *string) (project string, ok bool) {
	var err error
	if given != nil {
		project, err = pyjson.Resolve(*given)
	} else {
		var cwd string
		if cwd, err = pyjson.Getcwd(); err == nil {
			project, err = FindProject(cwd)
		}
	}
	if err != nil {
		Warn("error: the folder this was run from no longer exists (it may be a ticket's checkout that was removed when the ticket was " +
			"cleaned up). Change to the project's own folder and run it again.")
		return "", false
	}
	if !pyjson.IsDir(project) {
		said := "error: " + project + " is not a folder that exists, so MACH cannot work there"
		if given != nil && slugRe.MatchString(*given) {
			said += ". --project takes the project's folder on this computer, and '" + *given + "' reads like a repository's name: leave --project " +
				"out to use the folder you are in."
		} else {
			said += " (it may be a ticket's checkout that was removed when the ticket was cleaned up). Run this from the project's own " +
				"folder, or pass --project with that folder."
		}
		Warn(said)
		return "", false
	}
	return project, true
}

// lastRefusal is the refusal the last Main printed, for RunStation.
var lastRefusal *BuildError

// Main is build.py's main(argv): argv is what build.py's main receives (the command line after the program's or the
// station's name). It returns the exit code and never exits the process itself; an exception build.py would not catch
// is a panic (an *Exception, or a Go runtime error), which the program's main hands to the fault recorder.
func Main(argv []string) int {
	if name, given, ok := libCall(argv); ok {
		return Lib(name, given)
	}
	lastRefusal = nil
	parser := buildParser()
	argv, holder := claim.StationArgv(holderCommands(parser), argv)
	ns, err := parser.parseArgs(argv)
	if err != nil {
		if exit, ok := err.(*exitRequest); ok {
			return exit.code
		}
		return 2
	}
	for _, name := range []string{"allow_extra", "amend_test", "covered", "no_baseline", "written_early", "unrelated_failure", "already_done", "not_a_secret"} {
		if _, ok := ns[name]; !ok {
			ns[name] = nil
		}
	}
	args := fromNamespace(ns)
	project := ""
	code, err := func() (int, error) {
		found, ok := ProjectFolder(args.Project)
		if !ok {
			return 2, errExit
		}
		project = found
		if stop := TakenOver(project, args.TicketID, holder, args.Command); stop != "" {
			return 0, Refuse(stop, "taken-over")
		}
		return Guarded(project, args.TicketID, func() (int, error) {
			cell, err := NewCell(project, args.TicketID)
			if err != nil {
				return 0, err
			}
			return args.Func(cell, args)
		})
	}()
	if err == errExit {
		return code
	}
	if err != nil {
		refusal, ok := AsBuildError(err)
		if !ok {
			Raise(err) // an exception build.py does not catch
		}
		lastRefusal = refusal
		Warn("refused: " + refusal.Message)
		if project != "" && args.Command != "next" && args.Command != "status" && args.Command != "lanes" {
			Telemetry(pyjson.Join(project, ".factory", "worktrees", args.TicketID), "gate.evaluated", "build", func() any {
				return pyjson.M("gate", "build."+args.Command, "outcome", "refuse", "reason_code", refusal.Code, "overridden_by_reason", false,
					"task", args.TaskValue())
			})
		}
		return 1
	}
	return code
}

// errExit is project_folder's SystemExit(2), carried out of the step.
var errExit = &BuildError{Message: "exit", Code: "system-exit"}

// ScriptPath is where build.py is, for what is still found beside it (faults.py, other skills' files, the plugin's
// version): MACH_BUILD_SCRIPT when set; otherwise skills/build/scripts/build.py or .claude/skills/mach-build/scripts/build.py
// under the project (argv's --project, else the working folder and every folder above it). "" when there is none.
func ScriptPath(argv []string) string {
	if given := os.Getenv("MACH_BUILD_SCRIPT"); given != "" {
		return given
	}
	var starts []string
	for i, item := range argv {
		if item == "--project" && i+1 < len(argv) {
			starts = append(starts, argv[i+1])
			break
		}
		if value, ok := strings.CutPrefix(item, "--project="); ok {
			starts = append(starts, value)
			break
		}
	}
	var folders []string
	if len(starts) > 0 {
		if resolved, err := pyjson.Resolve(starts[0]); err == nil {
			folders = append(folders, resolved)
		}
	} else if cwd, err := pyjson.Getcwd(); err == nil {
		for folder := cwd; ; folder = parentOf(folder) {
			folders = append(folders, folder)
			if folder == "/" {
				break
			}
		}
	}
	for _, folder := range folders {
		for _, layout := range []string{"skills/build/scripts/build.py", ".claude/skills/mach-build/scripts/build.py"} {
			if path := pyjson.Join(folder, layout); pyjson.IsFile(path) {
				return path
			}
		}
	}
	return ""
}
