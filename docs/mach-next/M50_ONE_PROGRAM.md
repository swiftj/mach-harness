# MACH 0.50.0: one program

What MACH 0.50.0 is, how the program is shaped, and how it is checked. The owner decided it on 2026-12-04.

## 1. What 0.50.0 is

Three components, and no Python anywhere in the repository or in an installed project:

1. **The MACH runtime, `mach`** (`apps/mach`): one Go program that does everything MACH does, every station, the
   orchestrator behind `/mach`, the Factory, Product Studio's commands, and installing, upgrading and uninstalling
   MACH. It is at `.factory/bin/mach` in a project.
2. **Product Studio**: its Go host (`apps/studio`) and its web app (`web/apps/product-studio`).
3. **The Factory Floor**: its Go host, the observer (`apps/observer`), and its web app (`web/apps/factory-floor`).

The two hosts call `.factory/bin/mach ... --json` to do MACH's work; `--mach` names the program when it is not found.

`mach` is released on GitHub for macOS on Apple silicon only (`mach-darwin-arm64`: `CGO_ENABLED=1`,
`GOARM64=v8.5,lse,crypto`, profile-guided, symbols stripped). Linux and Windows are built from a checkout with
`make mach-linux` and `make mach-windows`; nothing is released for them. The two apps are published for macOS on
Apple silicon and Linux.

Web code, shell scripts, agent definitions and skill files are text the program carries. MACH 0.38.1 (also tagged
`python-final`) is the last version with Python.

## 2. What is held to 0.38.1, and what is not

Held, because something outside the program reads it:

- What a person types (`/mach pull`, `/mach 14`, `/mach doctor` and the rest) and what each one does.
- The records under `.factory/` and in each ticket's folder. 0.50.0 reads everything 0.38.1 wrote and carries on a
  ticket in flight. Field names stay; where a record's shape must change, its `record_version` goes up and the old
  shape is still read.
- The event streams and answers the Factory Floor and Product Studio read.
- What each answer means to an agent: may the step start, what was refused and why, what to do next.

Not held: the command lines between skill files and the program, exact wording, JSON key order and spacing, help and
usage text, number formatting, how one part of MACH calls another (a function call, where 0.38.1 started a process),
error handling, timing, and what runs at the same time. It is not byte-for-byte the same as 0.38.1.

## 3. The shape of the program

Module `mach` in `apps/mach`, standard library only. `cmd/mach` is `main`: the command table (`internal/tree`) run
through `fault.Guard`. `apps/mach/CONVENTIONS.md` is how it is written.

```
apps/mach/
  cmd/mach/            main, and default.pgo, the profile the released build is optimised with
  build.sh             the released build (and how to record the profile again)
  internal/
    cli/               one command and flag parser; --json and --project on every command; finding the project
    answer/            what a command says back: words for a person, JSON for a program; exit codes
    refusal/           a refusal: what was refused, its code, what to do next
    fault/             the program's own failures: exit 3 and a fault record, for /mach report
    store/             .factory records: atomic writes, locks, event logs, reading 0.38.1's shapes
    gitx/              Git, always the git program
    proc/              running other programs: environment, process groups, time limits
    config/            .factory/config.json, with every default in one place
    commandenv/        the environment a project's own commands run with (caches, commands.env)
    workspace/         a ticket's checkout: a worktree, or a clone where a sandbox forbids worktrees
    work/              a ticket's own record: stages, rounds, claims, parking, dependencies, decisions
    risk/              a ticket's risk tier, from where a rule is enforced
    adr/ policies/     architecture decisions and policy packs
    slice/             checking a slice specification against MACH's template and grammar
    scan/              the secrets and dependency scan over a diff
    docread/           reading a document a person names
    issues/            the ticket trackers (local, GitHub, Jira and others), and issue rules
    station/           audit, build, verify, review, merge, cleanup, observe, idea
    factory/           intake and pull, the schedule, the supervisor and executor, consent, decide and act,
                       pickup, models, the belt's commands, doctor and release qualification
    studio/            Product Studio's commands: briefs and shaping, the product memory, handing off to GitHub,
                       moving a project
    setup/             install, uninstall, upgrade, installed, programs; the files the program carries
    tree/              the one command tree; its tests hold the skill and agent texts to it
    joined/            where the areas meet: each station's needs, and the whole flows
    testkit/           a scratch project with Git, stand-ins for claude and gh, and 0.38.1 record fixtures
```

Packages are drawn by what they hold. The configuration defaults, the record reader and writer and the Git helpers
exist once.

### Commands

`mach <area> <verb> [arguments]`. The project is found by walking up from the current folder; `--project` names it.
Every command takes `--json`. `mach --help` lists the areas; `mach <area> --help` says more.

- Setup: `mach install`, `mach upgrade`, `mach uninstall`, `mach installed`, `mach programs`, `mach version`.
- The Factory: `mach pull`, `mach next`, `mach status`, `mach decide`, `mach factory start|stop|status|...`,
  `mach doctor`, `mach park`.
- Stations: `mach intent ...`, `mach build ...`, `mach verify ...`, `mach review ...`, `mach merge ...`,
  `mach cleanup ...`, `mach audit`, `mach observe ...`.
- Product Studio: `mach studio ...`.

Exit codes: 0 done, 1 refused (the answer says what to do next), 2 the command line was not understood, 3 the
program itself failed (a fault record is written). A command that reports how something stands exits 0 and says the
outcome in its answer (`status`, `done`, `valid`, `ready` or `complete`). `mach doctor` always exits 0.

### Installing itself

`install.sh` is a shell script: it downloads `mach-darwin-arm64`, checks it against `SHA256SUMS` and, with `gh`, its
build provenance, has it answer `mach version`, puts it at `.factory/bin/mach` and runs `mach install`. The program
carries the skill files, agent definitions, templates and the belt workflow inside itself (`go:embed`, filled from the
repository before each build), so one file is a whole install and the files it writes always match its version. The
two apps are separate downloads through `mach programs`.

`mach upgrade` downloads the new program beside the old one, checks it the same way, has it answer `mach version`, and
only then replaces the old one, keeping it as `.factory/bin/mach.previous` (`mach upgrade --back`). A project on
0.38.x upgrades by running `install.sh` again: the first `mach install` there removes the Python files 0.38.x
installed (a file a person changed is kept in a backup folder), leaves every record alone, and adds missing settings
at their defaults. A Factory consent 0.38.x recorded must be given again, since the tool list it covered named Python.

### Projects written in Python

A project whose own tests are Python is built and tested with its own `python3`, as any language's tools are. The build
station reads its test files (`station/build/pysource`, a reader of Python's grammar written in Go) to tell which tests
a task added or changed.

## 4. How it is checked

- **Per package:** each package's tests use `testkit`'s scratch project, real Git and a fixed clock, and assert what
  happens (which refusal code, what a record holds), not the bytes printed.
- **Taking over a 0.38.1 project:** `testkit/fixtures` holds `.factory` trees MACH 0.38.1 wrote at each point in a
  ticket's life. Each package that owns a record reads them and writes them back losing nothing; the stations carry
  their tickets on. `setup` installs over a 0.38.1 install and checks what is removed, kept and backed up.
  The fixtures' sample project is written in Python: the tests that run its tests (`testkit.NeedsPython`) need
  `python3` and skip without it. Nothing else in the suite, and nothing in MACH, needs Python.
- **Whole flows** (`internal/joined`): a ticket from intake to merged, a parked ticket, a High-risk approval, lanes, a
  conflict with main, a background Factory, against the stand-in `claude` and `gh`.
- **The texts:** `internal/tree`'s tests hold every skill file, agent, template and the belt workflow to the commands
  and flags the program has (`make validate`).
- **The apps:** the observer's and Product Studio's own Go tests, and the web tests (`pnpm ... test` in `web/`).
- **Repository tooling:** `make test` runs `go test` in the three modules; `go test` runs packages in parallel and
  reruns only what changed. The release workflow builds and tests `mach` on a macOS runner with Apple silicon,
  installs it into a scratch project and removes it, and compiles the Linux and Windows builds.
- **The profile:** `cmd/mach/default.pgo` is recorded from the whole-flow tests; `build.sh` says how.

## 5. Open points

- **Other platforms.** Linux, Windows and Intel Macs have no released program. The release workflow compiles `mach`
  for Linux and Windows on every run, so those builds keep working, and publishes neither.
- **Signing.** The released program is not signed with a Developer ID or notarised. A managed Mac may refuse it. The
  owner decided on 2026-12-05 that 0.50.0 ships unsigned, to be looked at again later.
- **A bad release** is answered by `mach upgrade --back`, or by installing the release before it.
