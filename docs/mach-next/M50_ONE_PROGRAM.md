# MACH 0.50.0: one program, no Python

The plan for the owner's decision of 2026-12-04. It replaces the earlier 0.50.0 plan (Python kept as the
reference, one station at a time made native).

## 1. What 0.50.0 is

Three components, and no Python anywhere in the repository or in an installed project:

1. **Product Studio**: its Go host (`apps/studio`) and its web app.
2. **The Factory Floor**: its Go host, the observer (`apps/observer`), and its web app.
3. **The MACH runtime, `mach`** (`apps/mach`): one Go program that does everything the 89 Python scripts
   and the installer do today. It installs and uninstalls itself.

Released on GitHub for macOS on Apple silicon only (`CGO_ENABLED=1`, `GOARM64=v8.5,lse,crypto`, `-pgo`,
stripped symbols). Linux and Windows can be built from a checkout with `make mach-linux` and
`make mach-windows`; nothing is released for them.

Web code, bash scripts, agent definitions and skill files stay. Skill files change only where they name a
command.

## 2. What stays the same and what does not

Held to 0.38.1, because something outside the program reads it:

- What a person types (`/mach pull`, `/mach 14`, `/mach doctor` and the rest) and what each one does.
- The records under `.factory/` and in each ticket's folder. 0.50.0 reads everything 0.38.1 wrote and
  carries on a ticket in flight. Field names stay; where a record's shape must change, its
  `record_version` goes up and the old shape is still read.
- The event streams and answers the Factory Floor and Product Studio read.
- What each answer means to an agent: may the step start, what was refused and why, what to do next.

Free to change, and changed toward ordinary Go:

- The command lines between skill files and the program.
- Exact wording, JSON key order and spacing, help and usage text, number formatting.
- How one part of MACH calls another. Today each call starts a new Python process; in `mach` it is a
  function call.
- Error handling, timing, and what runs at the same time.

Not byte-for-byte parity. A test says what must happen ("after a ticket is parked, pull does not start
it"), never what the bytes are.

## 3. The shape of the program

Module `mach` in `apps/mach` (renamed from `apps/station`), standard library only.

```
apps/mach/
  cmd/mach/            main: the command table and nothing else
  internal/
    cli/               one command and flag parser; --json; exit codes; finding the project
    answer/            what a command says back: words for a person, JSON for a program
    refusal/           a refusal: what was refused, why, what to do next; fault records
    store/             .factory records: atomic writes, locks, event logs, reading 0.38.1's shapes
    gitx/              Git and working copies
    proc/              running a project's commands: environment, process groups, time limits
    config/            config.json, with every default in one place
    work/              a ticket's own record: stages, rounds, claims, parking, dependencies,
                       working copy, policies, decision records, scans, slices
    issues/            the issue tracker: GitHub, Jira, issue rules
    station/
      build/ verify/ review/ merge/ cleanup/ audit/ observe/ idea/
    factory/           intake, pull, schedule, supervisor, executor, consent, decide, act, explain,
                       notify, timing, doctor, qualify, the apps' service
    studio/            briefs, shaping, handoff, project export and import, joining, collaboration
    setup/             install, uninstall, upgrade, status, programs; the files it installs
    testkit/           a scratch project with Git, a stand-in `claude` and `gh`, 0.38.1 record fixtures
```

Packages are drawn by what they hold, not by which Python file the code came from. Three things that are
copied between scripts today exist once: the configuration defaults, the record reader and writer, and
the Git helpers.

### Commands

`mach <area> <verb> [arguments]`. The project is found by walking up from the current folder;
`--project` overrides it. Every command takes `--json`.

- Setup: `mach install`, `mach uninstall`, `mach upgrade`, `mach status`, `mach programs`, `mach version`.
- The Factory: `mach pull`, `mach decide`, `mach factory start|stop|status`, `mach doctor`, `mach park`.
- Stations: `mach build start 14`, `mach verify …`, `mach review …`, `mach merge …`, and so on.
- Product Studio's scripts: `mach studio …`.

Exit codes: 0 done, 1 refused (the answer says what to do next), 2 the command was not understood,
3 the program itself failed (a fault record is written).

### Installing itself

`install.sh` stays a shell script: it downloads `mach-darwin-arm64`, checks it against `SHA256SUMS`, puts
it at `.factory/bin/mach` and runs `mach install`. The program carries the skill files, agent
definitions, templates and the belt workflow inside itself (`go:embed`), so one file is a whole install
and the files it writes always match its version. The two apps remain separate downloads through
`mach programs`.

`mach upgrade` downloads the new program beside the old one, has the new one answer `mach version`, and
only then replaces the old one. A project on 0.38.x upgrades by running `install.sh` again; the first
`mach install` there removes the Python files 0.38.x installed and leaves every record alone.

### The two apps

The observer and Product Studio's host call `.factory/bin/mach … --json` where they call
`python3 run.py` today. Their `--python` and `--mach-run` flags go; `--mach` names the program when it
is not found.

### Projects written in Python

Unchanged from 0.38.1, as the owner decided: for a project whose own tests are Python, the build station
still reads its test files (with the reader already written in Go) to tell which tests a task added, and
runs the project's test command like any other.

## 4. How it is checked

The 72,000 lines of Python tests are the only full statement of what MACH does, so they are the source
for the Go tests and are deleted last.

- **Per package:** the Go tests for an area are written from that area's Python test classes. They use
  `testkit`'s scratch project and assert what happens, not the bytes.
- **A ledger:** `apps/mach/ported.txt` has one line per Python test class: the Go test that replaces
  it, or `dropped:` and why (a test of argparse text, of Python's JSON, of the hybrid switch). A Go test
  fails while any class is unaccounted for. The ledger is deleted with the Python.
- **Taking over a 0.38.1 project:** `testkit` holds `.factory` trees written by 0.38.1 at each stage of a
  ticket. Tests start `mach` on each and carry the ticket on.
- **Whole flows:** a ticket from intake to merged, a parked ticket, a High-risk approval from the Floor,
  a background Factory, all against the stand-in `claude` and `gh`. The web end-to-end tests use the
  same stand-ins, rebuilt in Go.
- **Repository tooling:** `make test` becomes `go test ./...` in the three modules plus the web tests;
  `tests/in_parallel.py` and `tests/affected.py` go, since `go test` runs packages in parallel and
  remembers what has not changed. `make validate` becomes a Go test. The web fixture generators are
  rewritten on `internal/studio`.
- **The profile:** `default.pgo` is recorded again from the whole-flow tests once the program is complete.

## 5. Order of work

The build station is already in Go. Its logic is kept; the parts that existed only to imitate Python go
(`pyjson`, the argparse usage text, the `lib` bridge, the not-judged list).

| Step | What | Python replaced | How |
|---|---|---|---|
| 0 | Foundations: rename to `apps/mach`; `cli`, `answer`, `refusal`, `store`, `gitx`, `proc`, `config`, `testkit`, `tree`; the conventions every later step follows (`apps/mach/CONVENTIONS.md`). Done. | (shared code) | the lead, alone |
| 1 | `work` (a ticket's record), the packages beside it (decision records, policies, scans, slices, working copies, command environment, faults), `issues`, and the 0.38.1 record fixtures | intent 12,900 lines, ticket 4,800 | 4 agents, at once |
| 2 | Stations: verify, review, merge, cleanup, audit, observe, idea; and the build station moved off its Python-shaped code onto `work` and the core | 14,600 | 7 agents, at once |
| 3 | `factory` in four parts: intake and pull; supervisor, executor and consent; decide, act and explain; doctor, qualify and the apps' service | run 23,100 | 4 agents, at once |
| 4 | `studio` in three parts: briefs and shaping; handoff and issues; projects and joining | studio 20,600 | 3 agents, at once with step 3 |
| 5 | `setup` with the embedded files; `install.sh`; the release workflow; skill, agent and belt texts; the observer and Studio hosts; web stand-ins and fixtures; the Makefile | installer 1,650 and 14 other files | 3 agents |
| 6 | Delete all Python and the ledger; blueprint, README, installing guide, release notes; the profile; one whole check; one independent look | tests 72,000 | the lead |

Steps 2, 3 and 4 need only steps 0 and 1. Each agent is Opus at medium effort, works in its own working
copy cut from `feature/native-go`, owns its packages and their tests, and runs only those. The lead joins
each step and runs everything once.

Until step 6 the branch still runs on Python, so it stays usable throughout. No new bridge between
Python and Go is written. The hybrid build station (`mach build`, `mach stations`, `internal/pyjson`) keeps
working as it is until step 2 moves the build station; from then on `mach stations` lists nothing and
Python runs every station on the branch.

## 6. Risks

- **Size.** The build station was 9,000 lines of Python and became 43,500 lines of Go with its tests. The
  rest is about 76,000 lines of Python.
- **No way back to Python.** A bad release is answered by installing the one before it. `mach upgrade`
  keeps the previous program as `.factory/bin/mach.previous` so that is one command.
- **Other platforms.** Linux, Windows and Intel Macs have no released program. The release workflow
  compiles `mach` for Linux and Windows on every push, so those builds keep working, and publishes
  neither.
- **Signing.** The released program is not signed with a Developer ID or notarised. A managed Mac may
  refuse it. Open with the owner.
- **Lost behaviour.** Anything the Python tests do not cover can be lost without a test noticing. The
  ledger and the 0.38.1 fixtures are the guard; the independent look in step 6 reads for it.
