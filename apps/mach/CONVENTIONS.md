# How `mach` is written

For anyone writing a part of `mach`, a person or an agent. Read it whole before writing; it is short. The plan it
serves is `docs/mach-next/M50_ONE_PROGRAM.md`.

## What you are doing

MACH 0.38.1 is Python (`skills/*/scripts/*.py`, tests in `tests/`). You are writing the same product as one Go program.
You are not translating files. Read the Python and its tests to learn what MACH does and why; then write Go that does
it, shaped as Go.

Held to 0.38.1, because something outside the program reads it:

- what a person types and what each command does;
- the records under `.factory/` and in each ticket's folder: file names, field names, values, time format. `mach` reads
  every record 0.38.1 wrote and carries a ticket in flight on;
- the event streams and answers the Factory Floor (`apps/observer`, `web/apps/factory-floor`) and Product Studio
  (`apps/studio`, `web/apps/product-studio`) read. Grep those for a field before you rename or drop it;
- what an answer means to an agent: may the step start, what was refused and under which code, what to do next.

Free, and expected to change: wording, JSON key order, help text, command lines between skill files and the program,
how one part calls another, error handling, what runs at the same time. Python's habits go with Python: no imitation
of `argparse`, of `json.dumps` spacing, of Python's rounding or string methods. Do not use `internal/pyjson` in new
code; it is deleted when the build station is moved off it.

## The packages you build on

All in `apps/mach/internal`. Read each one's package comment; they are the rules.

| Package | What it is for |
|---|---|
| `cli` | Every command is a `*cli.Command` whose `Run(c *cli.Call) (any, error)` returns an answer and never prints or exits. Flags come from the standard `flag` package and may be mixed with arguments in any order. `--json` and `--project` exist on every command. |
| `answer` | Prints the answer. A type with `Words() string` is shown to a person as words and to a program (`--json`) as JSON. Exit codes: 0 done, 1 refused, 2 usage, 3 fault. |
| `refusal` | `return nil, refusal.New("no-plan", "This ticket has no plan yet.").Then("Run /mach 14 to plan it.")`. The code is what tests and records go by. Keep 0.38.1's codes. |
| `store` | Records: `Read`, `ReadOr`, `Write` (whole or not at all), `Update` (under a lock), `Append` and `Events` for logs, `Stamp` and `Time` for times, `Layout` for every path. Every record struct has `Rest store.Rest \`json:"-"\`` so fields it does not know survive. |
| `gitx` | Git, always through `gitx.At(dir)`. |
| `proc` | Every other program MACH starts: `proc.Run` with a time limit and the whole process group killed. `proc.Split` reads a project's command line without a shell. |
| `config` | Settings and every default. Add a setting there, never a fallback at the place it is read. |
| `testkit` | A scratch project with real Git, `p.Mach("build", "start", "14")` in-process, stand-in programs on PATH. |
| `tree` | The one command tree. Your package exports `Commands() []*cli.Command`; the lead adds it to `tree`. Do not edit `tree` yourself. |

Standard library only. No new module dependency.

## Rules

1. **Typed records.** A record is a struct with `json` tags naming 0.38.1's fields, and a `Rest`. Not
   `map[string]any`. JSON here is `encoding/json/v2`: field names match exactly (case matters), a nil slice is written
   as `[]`, a nil map as `{}`. Where 0.38.1 writes `null` for "not set", use a pointer. Where a field holds different
   shapes in different records, use `jsontext.Value` and say why in a comment.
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
   else builds on darwin, linux and windows.
8. **Words for people** follow the owner's rules: plain and factual; "ticket" (never "cell" or "slice instance");
   "the project's own folder" (never "main checkout"); no em dashes; never send one person to ask another; every
   problem says what to do next. Another person holding the work is a warning, never a refusal.
9. **Comments** say why, and what a reader cannot see from the code. Name the Python function a piece of behaviour
   came from only where that helps someone check it (`// 0.38.1: build.py judge_step`).

## Tests

- Written from the Python tests of your area (`tests/test_*.py`): each Python test class becomes Go tests that assert
  the same behaviour: what happened, which refusal code, what the record holds afterwards. Not the bytes printed.
- Use `testkit`. Real Git, real files, a fixed clock (`p.Now`). No sleeping; no network; no real `claude` or `gh`.
- Table-driven where cases repeat. `t.Parallel()` where the test has its own project.
- **The ledger.** Add to `apps/mach/ported.txt` one line per Python test class of your area:
  `tests/test_x.py::ClassName -> internal/pkg TestName[, TestOther]` or
  `tests/test_x.py::ClassName -> dropped: <why>` (it tested argparse text, Python's JSON, the Python/Go switch, ...).
  Every class must be on a line.
- Reading 0.38.1's records: `testkit/fixtures` (when present) holds `.factory` trees 0.38.1 wrote. A package that owns
  a record has a test that reads the fixture, writes it back, and finds nothing lost.
- Run `go vet ./...` and `gofmt -l .` and your packages' tests before you finish. Do not run the Python suite.

## When you finish

Report: the packages and their exported API in a few lines each; which Python files are now fully replaced; anything
0.38.1 does that you left out, and why; anything in the Python that looked like a bug (say what you did: kept or
fixed); what another area will need from you that you did not write.
