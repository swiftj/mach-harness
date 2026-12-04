package build

// The hidden `lib` command: what the Python scripts that still run in Python take from build.py as a module, reached as
// `mach build --project <root> lib <name>`. One JSON object on stdin, one JSON value on stdout, exit 0. A refusal in any
// name but `run` is exit 1 with {"refusal": {"code", "message"}}; an unknown name or unreadable input is exit 2 with one
// line on stderr. Go code inside the program calls the functions behind the names directly.

import (
	"bytes"
	"io"
	"os"

	"mach/station/internal/lifecycle"
	"mach/station/internal/pyjson"
	"mach/station/internal/workspace"
)

// Stdin is what lib reads its input from.
var Stdin io.Reader = os.Stdin

// libCall is whether argv is a lib call: ["--project", root, "lib", name] (or --project=root, or no --project at all).
func libCall(argv []string) (name string, given *string, ok bool) {
	rest := argv
	if len(rest) >= 2 && rest[0] == "--project" {
		value := pyjson.Path(rest[1])
		given, rest = &value, rest[2:]
	} else if len(rest) >= 1 && len(rest[0]) > len("--project=") && rest[0][:len("--project=")] == "--project=" {
		value := pyjson.Path(rest[0][len("--project="):])
		given, rest = &value, rest[1:]
	}
	if len(rest) == 2 && rest[0] == "lib" {
		return rest[1], given, true
	}
	return "", nil, false
}

// Lib runs one lib name and returns the exit code.
func Lib(name string, given *string) int {
	known := map[string]bool{"parse-plan": true, "lanes-at-work": true, "freshest-main": true, "room": true, "run": true}
	if !known[name] {
		Warn("error: lib has no function " + pyjson.PyRepr(name) + " (parse-plan, lanes-at-work, freshest-main, room, run).")
		return 2
	}
	data, err := io.ReadAll(Stdin)
	var input *pyjson.Map
	if err == nil {
		value, loadErr := pyjson.Loads(data)
		input, err = pyjson.Dict(value), loadErr
	}
	if err != nil || input == nil {
		Warn("error: lib " + name + " reads one JSON object on stdin.")
		return 2
	}
	project := ""
	if name != "parse-plan" {
		found, ok := ProjectFolder(given)
		if !ok {
			return 2
		}
		project = found
	}
	var answer any
	switch name {
	case "parse-plan":
		text, _ := input.Get("text").(string)
		answer, _ = ParsePlanAny(text)
	case "lanes-at-work":
		root, _ := input.Get("cellroot").(string)
		var minutes float64 // timedelta(minutes=limit) takes an int, a float or a bool
		switch limit := input.Get("limit").(type) {
		case int64:
			minutes = float64(limit)
		case float64:
			minutes = limit
		case bool:
			if limit {
				minutes = 1
			}
		}
		found := lanesAtWorkWithin(pyjson.Path(root), minutesSpan(minutes))
		list := make([]any, len(found))
		for i, item := range found {
			list[i] = item
		}
		answer = list
	case "freshest-main":
		ticket, _ := input.Get("ticket").(string)
		when, _ := input.Get("when").(string)
		answer, err = withCell(project, ticket, func(cell *Cell) (any, error) { return freshestMainPaced(cell, when, input.Get("main_fetch")) })
	case "room":
		ticket, _ := input.Get("ticket").(string)
		answer, err = withCell(project, ticket, func(cell *Cell) (any, error) { return Room(cell), nil })
	case "run":
		var argv []string
		for _, item := range pyjson.List(input.Get("argv")) {
			argv = append(argv, pyjson.PyStr(item))
		}
		code, stdout, stderr, refusal := RunStation(project, argv)
		var said any
		if refusal != nil {
			said = pyjson.M("code", refusal.Code, "message", refusal.Message)
		}
		answer = pyjson.M("code", code, "stdout", stdout, "stderr", stderr, "refusal", said)
	}
	if err != nil {
		refusal, ok := AsBuildError(err)
		if !ok {
			Raise(err)
		}
		Print(pyjson.Dumps(pyjson.M("refusal", pyjson.M("code", refusal.Code, "message", refusal.Message))))
		return 1
	}
	Print(pyjson.Dumps(answer))
	return 0
}

func withCell(project, ticket string, run func(cell *Cell) (any, error)) (any, error) {
	cell, err := NewCell(project, ticket)
	if err != nil {
		return nil, err
	}
	return run(cell)
}

// freshestMainPaced is native_station.py's PythonStation.freshest_main for lib freshest-main: the caller's pace of the
// fetches (its "main_fetch", sent only when it has a time) is put in build.json's state first, and the record the station
// keeps afterwards is given back under "main_fetch" beside freshest_main's own keys (null when it keeps none).
func freshestMainPaced(cell *Cell, when string, mainFetch any) (any, error) {
	if cell.State == nil {
		cell.State = pyjson.NewMap()
	}
	if given := pyjson.Dict(mainFetch); given != nil && pyjson.Truthy(given.Get("at")) {
		cell.State.Set("main_fetch", given.Copy())
	}
	fresh, err := FreshestMain(cell, when)
	if err != nil {
		return nil, err
	}
	answer := pyjson.NewMap()
	if fresh != nil {
		answer = fresh.Copy()
	}
	var record any
	if kept := pyjson.Dict(cell.State.Get("main_fetch")); kept != nil {
		record = kept
	}
	answer.Set("main_fetch", record)
	return answer, nil
}

// Room is what run.py's lanes-start asks before it opens lanes: {"claim_limit", "used", "others", "max_builders",
// "max_lanes"}, from claim_limit, others_using, max_builders and max_lanes.
func Room(cell *Cell) *pyjson.Map {
	minutes := ClaimLimit(cell.Config)
	used, others := OthersUsing(cell, minutes)
	list := make([]any, len(others))
	for i, item := range others {
		list[i] = item
	}
	return pyjson.M("claim_limit", minutes, "used", used, "others", list, "max_builders", MaxBuilders(cell.Config), "max_lanes", MaxLanes(cell.Config))
}

// RunStation runs one station command in this process exactly as from the command line (`--project <project>` and
// argv), telemetry included, and gives back its exit code, what it printed on stdout and stderr, and its refusal (nil
// when it was not refused).
func RunStation(project string, argv []string) (code int, stdout, stderr string, refusal *BuildError) {
	var out, errs bytes.Buffer
	savedOut, savedErr, savedWork, savedLife := Stdout, Stderr, workspace.Stderr, lifecycle.Stderr
	Stdout, Stderr, workspace.Stderr, lifecycle.Stderr = &out, &errs, &errs, &errs
	defer func() { Stdout, Stderr, workspace.Stderr, lifecycle.Stderr = savedOut, savedErr, savedWork, savedLife }()
	code = Main(append([]string{"--project", project}, argv...))
	return code, out.String(), errs.String(), lastRefusal
}
