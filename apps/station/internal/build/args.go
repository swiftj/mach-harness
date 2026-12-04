package build

// build_parser: the 23 sub-commands of build.py with every argument, type, default, choice and dest, and Args, the
// namespace they parse to.

import (
	"sort"

	"mach/station/internal/pyjson"
)

// Handler is a command's function, `cmd_*(cell, args)` in build.py.
type Handler func(cell *Cell, args *Args) (int, error)

// Args is argparse's Namespace for build.py: one field per dest of any sub-command. A dest the command does not have
// reads as None, which is: nil for a *string, *int64 or a list, false for a bool, "" for Via. Optional strings are
// *string so that "" (given) and None (not given) stay apart; Given and Str read them as `if args.x:` and
// `args.x or ""` do.
type Args struct {
	Project *string // --project (type=Path): str(Path(value))
	Command string  // the sub-command's name
	Func    Handler

	TicketID string
	Task     *string // a positional in red, green, done, edit-task, format, remove, install; optional in try

	TestCmd, LintCmd, FormatCmd, SetupCmd *string
	NoBaseline                            *string

	AllowExtra, AmendTest, NotASecret       *string
	Covered, UnrelatedFailure, WrittenEarly *string
	AlreadyDone                             *string

	Holder *string
	Lane   *string

	Kind string   // add-task --kind (required, one of Kinds)
	Text *string  // add-task, edit-task --text (required there)
	File []string // add-task, edit-task --file (append, default []); remove's files (nargs="+")

	Findings *string
	By       *string
	Via      string // "terminal" (the default) or "floor" in carry-on, resolve-main and set-commands; "" elsewhere
	Guidance *string

	EntryPoints *string // finish --entry-points (type=Path)

	Done, Abort, Again, PersonResolved bool
	Cannot                             *string

	Reason      *string
	Package     []string // install's packages (nargs="*"; [] when none)
	Manager     *string
	Grant       *int64
	TakeOver    bool
	CarryOnFrom []string // lanes-open --carry-on-from (append; nil is None)

	ns map[string]any
}

// Given is `if value:` for an optional string: given and not empty.
func Given(p *string) bool { return p != nil && *p != "" }

// Str is `value or ""` for an optional string.
func Str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// TaskValue is getattr(args, "task", None) as a JSON value: the task's ID, or nil.
func (a *Args) TaskValue() any {
	if a.Task == nil {
		return nil
	}
	return *a.Task
}

// Has is hasattr(args, dest): whether the command's parser defines that dest (or main gave it None).
func (a *Args) Has(dest string) bool {
	_, ok := a.ns[dest]
	return ok
}

func optString(v any) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

func fromNamespace(ns map[string]any) *Args {
	a := &Args{ns: ns}
	a.Project = optString(ns["project"])
	a.Command, _ = ns["command"].(string)
	a.Func, _ = ns["func"].(Handler)
	a.TicketID, _ = ns["ticket_id"].(string)
	a.Task = optString(ns["task"])
	a.TestCmd, a.LintCmd, a.FormatCmd, a.SetupCmd = optString(ns["test_cmd"]), optString(ns["lint_cmd"]), optString(ns["format_cmd"]), optString(ns["setup_cmd"])
	a.NoBaseline = optString(ns["no_baseline"])
	a.AllowExtra, a.AmendTest, a.NotASecret = optString(ns["allow_extra"]), optString(ns["amend_test"]), optString(ns["not_a_secret"])
	a.Covered, a.UnrelatedFailure, a.WrittenEarly = optString(ns["covered"]), optString(ns["unrelated_failure"]), optString(ns["written_early"])
	a.AlreadyDone = optString(ns["already_done"])
	a.Holder, a.Lane = optString(ns["holder"]), optString(ns["lane"])
	a.Kind, _ = ns["kind"].(string)
	a.Text = optString(ns["text"])
	a.File, _ = ns["file"].([]string)
	a.Findings, a.By, a.Guidance = optString(ns["findings"]), optString(ns["by"]), optString(ns["guidance"])
	a.Via, _ = ns["via"].(string)
	a.EntryPoints = optString(ns["entry_points"])
	a.Done, _ = ns["done"].(bool)
	a.Abort, _ = ns["abort"].(bool)
	a.Again, _ = ns["again"].(bool)
	a.PersonResolved, _ = ns["person_resolved"].(bool)
	a.Cannot = optString(ns["cannot"])
	a.Reason, a.Manager = optString(ns["reason"]), optString(ns["manager"])
	a.Package, _ = ns["package"].([]string)
	if n, ok := ns["grant"].(int64); ok {
		a.Grant = &n
	}
	a.TakeOver, _ = ns["take_over"].(bool)
	a.CarryOnFrom, _ = ns["carry_on_from"].([]string)
	return a
}

// Prog is the program name argparse prints: Python's is sys.argv[0]'s base name, build.py when run as a script.
const Prog = "build.py"

// subCommands is the order build_parser adds the sub-commands in (the choices argparse lists).
var subCommands = []string{"start", "red", "green", "done", "try", "add-task", "edit-task", "revise", "carry-on", "next", "finish", "status",
	"lanes", "join", "update", "resolve-main", "set-commands", "lint", "format", "remove", "install", "hand-back", "lanes-open"}

func opt(dest string, flags ...string) *action { return &action{flags: flags, dest: dest} }
func pos(dest string) *action                  { return &action{dest: dest} }

var viaChoices = func() []string {
	keys := make([]string, 0, len(SetByVia))
	for k := range SetByVia {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}()

// buildParser is build_parser().
func buildParser() *argParser {
	parser := newParser(Prog)
	project := opt("project", "--project")
	project.typ = "path"
	parser.add(project)
	commands := parser.add(&action{dest: "command", kind: "parsers", nargs: nargsParser, required: true})
	parser.subs = map[string]*argParser{}
	parser.subOrder = subCommands
	sub := func(name string, handler Handler) *argParser {
		p := newParser(Prog + " " + name)
		p.defaults["func"] = handler
		parser.subs[name] = p
		return p
	}
	_ = commands

	p := sub("start", CmdStart)
	p.add(pos("ticket_id"))
	p.add(opt("test_cmd", "--test-cmd"))
	p.add(opt("lint_cmd", "--lint-cmd"))
	p.add(opt("format_cmd", "--format-cmd"))
	p.add(&action{flags: []string{"--no-baseline"}, dest: "no_baseline", metavar: "WHY"})
	p.add(opt("setup_cmd", "--setup-cmd"))

	for _, step := range []struct {
		name    string
		handler Handler
	}{{"red", CmdRed}, {"green", CmdGreen}, {"done", CmdDone}} {
		p = sub(step.name, step.handler)
		p.add(pos("ticket_id"))
		p.add(pos("task"))
		p.add(&action{flags: []string{"--allow-extra"}, dest: "allow_extra", metavar: "WHY"})
		p.add(&action{flags: []string{"--amend-test"}, dest: "amend_test", metavar: "WHY"})
		p.add(&action{flags: []string{"--not-a-secret"}, dest: "not_a_secret", metavar: "WHY"})
		if step.name == "red" {
			p.add(&action{flags: []string{"--covered"}, dest: "covered", metavar: "WHY"})
			p.add(&action{flags: []string{"--unrelated-failure"}, dest: "unrelated_failure", metavar: "WHY"})
			p.add(&action{flags: []string{"--written-early"}, dest: "written_early", metavar: "WHY"})
		}
		if step.name == "green" {
			p.add(&action{flags: []string{"--already-done"}, dest: "already_done", metavar: "WHY"})
		}
		p.add(&action{flags: []string{"--holder"}, dest: "holder", metavar: "H"})
	}

	p = sub("try", CmdTry)
	p.add(pos("ticket_id"))
	p.add(&action{dest: "task", nargs: nargsOptional})
	p.add(&action{flags: []string{"--lane"}, dest: "lane", metavar: "L"})
	p.add(&action{flags: []string{"--holder"}, dest: "holder", metavar: "H"})

	p = sub("add-task", CmdAddTask)
	p.add(pos("ticket_id"))
	p.add(&action{flags: []string{"--kind"}, dest: "kind", choices: Kinds, required: true})
	p.add(&action{flags: []string{"--text"}, dest: "text", required: true})
	p.add(&action{flags: []string{"--file"}, dest: "file", kind: "append", def: []string{}})

	p = sub("edit-task", CmdEditTask)
	p.add(pos("ticket_id"))
	p.add(pos("task"))
	p.add(&action{flags: []string{"--text"}, dest: "text", required: true})
	p.add(&action{flags: []string{"--file"}, dest: "file", kind: "append", def: []string{}})

	p = sub("revise", CmdRevise)
	p.add(pos("ticket_id"))
	p.add(opt("findings", "--findings"))

	p = sub("carry-on", CmdCarryOn)
	p.add(pos("ticket_id"))
	p.add(&action{flags: []string{"--by"}, dest: "by", required: true})
	p.add(&action{flags: []string{"--via"}, dest: "via", choices: viaChoices, def: "terminal"})
	p.add(opt("guidance", "--guidance"))

	for _, step := range []struct {
		name    string
		handler Handler
	}{{"next", CmdNext}, {"finish", CmdFinish}, {"status", CmdStatus}, {"lanes", CmdLanes}, {"join", CmdJoin}} {
		p = sub(step.name, step.handler)
		p.add(pos("ticket_id"))
		if step.name == "next" {
			p.add(&action{flags: []string{"--lane"}, dest: "lane", metavar: "L"})
			p.add(&action{flags: []string{"--holder"}, dest: "holder", metavar: "H"})
		}
		if step.name == "finish" {
			p.add(&action{flags: []string{"--entry-points"}, dest: "entry_points", metavar: "FILE", typ: "path"})
		}
	}

	p = sub("update", CmdUpdate)
	p.add(pos("ticket_id"))

	p = sub("resolve-main", CmdResolveMain)
	p.add(pos("ticket_id"))
	p.add(&action{flags: []string{"--done"}, dest: "done", kind: "store_true", group: 1})
	p.add(&action{flags: []string{"--abort"}, dest: "abort", kind: "store_true", group: 1})
	p.add(&action{flags: []string{"--cannot"}, dest: "cannot", metavar: "WHY", group: 1})
	p.add(&action{flags: []string{"--again"}, dest: "again", kind: "store_true", group: 1})
	p.add(&action{flags: []string{"--person-resolved"}, dest: "person_resolved", kind: "store_true", group: 1})
	p.add(opt("by", "--by"))
	p.add(&action{flags: []string{"--via"}, dest: "via", choices: viaChoices, def: "terminal"})
	p.add(opt("guidance", "--guidance"))

	p = sub("set-commands", CmdSetCommandsWithSetup)
	p.add(pos("ticket_id"))
	p.add(opt("test_cmd", "--test-cmd"))
	p.add(opt("lint_cmd", "--lint-cmd"))
	p.add(opt("format_cmd", "--format-cmd"))
	p.add(&action{flags: []string{"--reason"}, dest: "reason", required: true, metavar: "WHY"})
	p.add(opt("by", "--by"))
	p.add(&action{flags: []string{"--via"}, dest: "via", choices: viaChoices, def: "terminal"})
	p.add(opt("setup_cmd", "--setup-cmd"))

	p = sub("lint", CmdLint)
	p.add(pos("ticket_id"))
	p.add(&action{flags: []string{"--lane"}, dest: "lane", metavar: "L"})
	p.add(&action{flags: []string{"--holder"}, dest: "holder", metavar: "H"})

	p = sub("format", CmdFormat)
	p.add(pos("ticket_id"))
	p.add(pos("task"))
	p.add(&action{flags: []string{"--holder"}, dest: "holder", metavar: "H"})

	p = sub("remove", CmdRemove)
	p.add(pos("ticket_id"))
	p.add(pos("task"))
	p.add(&action{dest: "file", nargs: nargsSome})
	p.add(&action{flags: []string{"--holder"}, dest: "holder", metavar: "H"})

	p = sub("install", CmdInstall)
	p.add(pos("ticket_id"))
	p.add(pos("task"))
	p.add(&action{dest: "package", nargs: nargsAny})
	p.add(&action{flags: []string{"--manager"}, dest: "manager", choices: []string{"pnpm", "yarn", "bun", "npm", "uv", "poetry", "pip", "go", "cargo"}})
	p.add(&action{flags: []string{"--holder"}, dest: "holder", metavar: "H"})

	p = sub("hand-back", CmdHandBack)
	p.add(pos("ticket_id"))
	p.add(&action{flags: []string{"--lane"}, dest: "lane", required: true, metavar: "L"})
	p.add(&action{flags: []string{"--reason"}, dest: "reason", required: true, metavar: "WHY"})
	p.add(&action{flags: []string{"--holder"}, dest: "holder", metavar: "H"})

	p = sub("lanes-open", CmdLanesOpen)
	p.add(pos("ticket_id"))
	p.add(&action{flags: []string{"--holder"}, dest: "holder", required: true})
	p.add(&action{flags: []string{"--grant"}, dest: "grant", typ: "int"})
	p.add(&action{flags: []string{"--take-over"}, dest: "take_over", kind: "store_true"})
	p.add(&action{flags: []string{"--carry-on-from"}, dest: "carry_on_from", kind: "append", metavar: "H"})
	return parser
}

// holderCommands is the parser as claim.station_argv reads it: each sub-command, and whether its parser takes --holder.
func holderCommands(parser *argParser) map[string]bool {
	out := map[string]bool{}
	for name, sub := range parser.subs {
		_, takes := sub.optMap["--holder"]
		out[name] = takes
	}
	return out
}

// ParseArgs is build_parser().parse_args(argv): the namespace, or (after argparse's own message on stderr, or the help on
// stdout) the exit code, 2 or 0, with ok false.
func ParseArgs(argv []string) (args *Args, code int, ok bool) {
	ns, err := buildParser().parseArgs(argv)
	if err != nil {
		if exit, isExit := err.(*exitRequest); isExit {
			return nil, exit.code, false
		}
		return nil, 2, false
	}
	return fromNamespace(ns), 0, true
}

// namespaceJSON is the namespace as vars(args) with func by its Python name, for the tests that compare with Python.
func namespaceJSON(a *Args) *pyjson.Map {
	out := pyjson.NewMap()
	for k, v := range a.ns {
		if k == "func" {
			continue
		}
		out.Set(k, v)
	}
	return pyjson.Dict(pyjson.DeepCopy(sortedMap(out)))
}

func sortedMap(m *pyjson.Map) *pyjson.Map {
	keys := m.Keys()
	sort.Strings(keys)
	out := pyjson.NewMap()
	for _, k := range keys {
		out.Set(k, m.Get(k))
	}
	return out
}
