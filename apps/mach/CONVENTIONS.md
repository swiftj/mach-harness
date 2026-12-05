# How `mach` is written

For anyone changing `mach`, a person or an agent. Read it whole before writing; it is short. What the program is, its
packages and how it is checked are in `docs/mach-next/M50_ONE_PROGRAM.md`; what each command does and takes is in
`mach <command> --help`.

## What is held, and what is free

Held, because something outside the program reads it:

- what a person types and what each command does;
- the records under `.factory/` and in each ticket's folder: file names, field names, values, time format. `mach` reads
  every record MACH 0.38.1 wrote and carries a ticket in flight on; where a record's shape must change, its
  `record_version` goes up and the old shape is still read;
- the event streams and answers the Factory Floor (`apps/observer`, `web/apps/factory-floor`) and Product Studio
  (`apps/studio`, `web/apps/product-studio`) read. Grep those for a field before you rename or drop it;
- what an answer means to an agent: may the step start, what was refused and under which code, what to do next.

Free: wording, JSON key order, help text, the command lines between skill files and the program, how one part calls
another, error handling, what runs at the same time. Write ordinary Go.

## The packages you build on

All in `apps/mach/internal`. Read each one's package comment; they are the rules.

| Package | What it is for |
|---|---|
| `cli` | Every command is a `*cli.Command` whose `Run(c *cli.Call) (any, error)` returns an answer and never prints or exits. Flags come from the standard `flag` package and may be mixed with arguments in any order. `--json` and `--project` exist on every command. |
| `answer` | Prints the answer. A type with `Words() string` is shown to a person as words and to a program (`--json`) as JSON. Exit codes: 0 done, 1 refused, 2 usage, 3 fault. A command that reports how something stands exits 0 and says the outcome in a field of its answer (`status`, `done`, `valid`, `ready`, `complete`). |
| `refusal` | `return nil, refusal.New("no-plan", "This ticket has no plan yet.").Then("Run /mach 14 to plan it.")`. The code is what tests and records go by. Keep the codes the apps and skills know. |
| `fault` | The program's own failures: `fault.Guard` turns an error that is the program's fault, or a panic, into exit 3 and a fault record in the project. |
| `store` | Records: `Read`, `ReadOr`, `Write` (whole or not at all), `Update` (under a lock), `Append` and `Events` for logs, `Stamp` and `Time` for times, `Layout` for every path. Every record struct has `Rest store.Rest \`json:"-"\`` so fields it does not know survive. |
| `gitx` | Git, always through `gitx.At(dir)`. `Bytes` for a file whose bytes matter (a picture); `Raw` and `Out` give text. |
| `proc` | Every other program MACH starts: `proc.Run` with a time limit and the whole process group killed. `proc.Split` reads a project's command line without a shell. |
| `config` | Settings and every default. Add a setting there, never a fallback at the place it is read. A setting a new project should see goes in `templates/config.json` too; a test holds the two to the same values. |
| `testkit` | A scratch project with real Git, `p.Mach("build", "start", "14")` in-process, stand-in programs on PATH, and `testkit.Fixture` for a project as MACH 0.38.1 left it. |
| `tree` | The one command tree. A package exports `Commands() []*cli.Command` and is added to `tree`. Its tests also hold the skill files, agents, templates and belt workflow to the commands and flags the program has. |

Standard library only. No new module dependency.

## Rules

1. **Typed records.** A record is a struct with `json` tags naming its fields, and a `Rest`. Not `map[string]any`.
   JSON here is `encoding/json/v2`: field names match exactly (case matters), a nil slice is written as `[]`, a nil map
   as `{}`. Where a record writes `null` for "not set", use a pointer. Where a field holds different shapes in
   different records, use `jsontext.Value` and say why in a comment.
2. **One writer per record.** The package that owns a record is the only one that writes it; others call its functions.
   Change a record with `store.Update`, so two processes cannot lose each other's change.
3. **Errors are values.** Return `error`. A gate that says no returns a `*refusal.Refusal`. Wrap other errors with what
   was being done (`fmt.Errorf("reading the plan of %s: %w", id, err)`). No `panic` for anything that can happen.
4. **Pass `context.Context`** (a `*cli.Call` is one) to anything that runs a program or can take long.
5. **No package-level state** that a test would have to reset, and no reading of `os.Getenv`, `time.Now`, `os.Stdout`
   or the current folder below a command's `Run`: take them from the `*cli.Call` (`c.Env`, `c.Now`, `c.Dir`).
6. **Calls, not processes.** One part of MACH uses another by importing its package. `mach` never starts `mach`,
   except where a separate process is the point (the background Factory, a detached run).
7. **Platform code** goes in `_unix.go` / `_windows.go` files with build tags, as `store` and `proc` do. Everything
   else builds on darwin, linux and windows (`make mach-linux`, `make mach-windows`).
8. **Words for people** follow the owner's rules: plain and factual; "ticket" (never "cell" or "slice instance");
   "the project's own folder" (never "main checkout"); no em dashes; never "engine" or "light path"; never send one
   person to ask another; every problem says what to do next. Another person holding the work is a warning, never a
   refusal. Abandoning is never offered as a choice.
9. **Comments** say why, and what a reader cannot see from the code. Where a behaviour is held to what MACH 0.38.1 did,
   naming where it came from helps someone check it (`// 0.38.1: build.py judge_step`); 0.38.1's source is at the tag
   `v0.38.1`.

## Tests

- A test says what must happen ("after a ticket is parked, pull does not start it"): what happened, which refusal
  code, what the record holds afterwards. Not the bytes printed.
- Use `testkit`. Real Git, real files, a fixed clock (`p.Now`). No sleeping; no network; no real `claude` or `gh`.
- Table-driven where cases repeat. `t.Parallel()` where the test has its own project.
- Reading 0.38.1's records: `testkit/fixtures` holds `.factory` trees 0.38.1 wrote at each point in a ticket's life. A
  package that owns a record has a test that reads the fixture, writes it back, and finds nothing lost; a station's
  tests carry a fixture's ticket on.
- The fixtures' sample project is written in Python, so a test that runs its tests starts with
  `testkit.NeedsPython(t)`: it skips, with a line saying why, on a machine without `python3`. `MACH_TEST_NO_PYTHON=1`
  skips those tests where Python is installed. A test that only needs a command that passes, fails or waits uses `sh`.
- The whole flows (`internal/joined`) run tickets through every station in-process; they are also what the
  profile-guided build's profile is recorded from (`build.sh` says how).
- Run `gofmt -l .`, `go vet ./...` and the tests of the packages you changed before you finish. The whole suite is
  `go test -timeout 40m ./...` in `apps/mach`, and `make test` for the three modules.

## When you finish

Report: the packages you changed and their exported API in a few lines each; anything 0.38.1 does that you left out,
and why; anything that looked like a bug (say what you did: kept or fixed); what another area will need from you that
you did not write.
