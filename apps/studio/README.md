# mach-studio: the local host for the visual Product Studio

A small Go program that serves the Product Studio web app on the loopback interface. It passes the
app's requests to the Product Studio engine, MACH's program run as `mach studio`, and runs
the guided interview through the person's own Claude Code. The engine decides every product rule;
the host checks the shape and safety of a request, runs one allowlisted engine operation, and
returns what the engine said. The working contract is `docs/mach-next/M5_CONTRACT.md` (section 8
records what was built); this file is the reference for the API as built.

Standard library only. Go 1.27.

```
cmd/mach-studio/     flags, start-up, opening the browser, shutdown
internal/engine/     the operation allowlist: typed arguments -> fixed argument vector -> envelope
internal/security/   start token and session, Host/Origin/CSRF checks, headers, safe local paths
internal/server/     the HTTP routes
internal/interview/  the Claude Code interview bridge: process, permissions, lock, events
internal/webui/      the built web app, embedded (dist/)
internal/testkit/    temporary projects, MACH's program built from apps/mach, and stand-ins for claude and a lock holder
```

## Build and run

```
cd apps/studio
make build        # builds the web app, embeds it, writes bin/mach-studio, restores the placeholder
make host         # the binary alone, with the placeholder page (no Node needed)
make test         # go vet and go test
bin/mach-studio                 # the project is the nearest folder above the current one with .git (or MACH's folder)
bin/mach-studio --project ~/work/team-space --no-open
bin/mach-studio --project ~/work/team-space --mach ~/src/mach-harness/apps/mach/mach --no-open
```

`mach app studio` (what `/mach-studio` runs) starts it as `mach-studio --project <project> --mach <mach> --no-open`.

`make build` runs `build.sh`, which:

1. installs the web workspace's locked dependencies (`pnpm install --frozen-lockfile`; set
   `SKIP_INSTALL=1` to skip when `node_modules` is current),
2. builds the app (`pnpm --filter @mach/product-studio build` → `web/apps/product-studio/dist`),
3. refuses a build that cannot run under the host's Content-Security-Policy (a font or script
   inlined as a `data:` URI, an inline `<script>` or a `style="..."` in `index.html`),
4. copies that `dist/` over `internal/webui/dist/` and runs `go build -trimpath -o bin/mach-studio`,
5. puts the committed placeholder `internal/webui/dist/index.html` back, so the working tree is
   unchanged. `OUT=<path>` writes the binary elsewhere.

| Flag | Meaning |
|------|---------|
| `--project <dir>` | The project. Default: the current folder, resolved the way the engine resolves it. |
| `--no-open` | Print the address; do not open a browser. |
| `--port <n>` | Loopback port. Default `0`: a free one. |
| `--budget-per-turn <usd>` | Spending cap for each interview turn (`--max-budget-usd`). Default `2`. |
| `--turn-timeout <d>` | Time limit for each interview turn. Default `10m`. |
| `--model <name>` | The interviewer's model. Default: the person's Claude Code default. |
| `--mach <path>` | MACH's program. Default: the project's own, `.factory/bin/mach`. |
| `--claude <path>` | The `claude` command. Default: `claude` on `PATH`. For tests. |

Start-up prints `Open: http://127.0.0.1:<port>/?t=<token>` and opens it (not with `--no-open`,
which is how the studio skill starts it). The link works once. In a project that has a
`.factory/` folder the host also keeps the next unused link in `.factory/local/studio/link` (mode
0600, in a folder private to the user with its own `.gitignore`; a symbolic link in place of either
folder is refused), writes it at start, replaces it each time a link is used, and removes it on exit.
Every link leads into the same single session: a later link lets one more browser in, it never makes
a second session. A spent link opened in a browser without the session says to ask Claude for a new one.

Beside the link the host keeps `.factory/local/studio/host.json` (mode 0600): `{program, version, pid, port,
project}`, the MACH release it was built for, its process and its port. It is written once the host
listens and removed on exit. `/mach-studio` (`mach app studio`) reads it to reuse a host of the
release installed in the project, or to stop an older one (after checking that process's command line).

One host per project: the host holds an exclusive lock on `.factory/local/studio/lock` while it runs,
and a second start for the same project stops at once with `another Product Studio is already
running for this project` (exit status 1), before it clears or serves anything. The lock ends with
the process, so after a crash the next start takes it and replaces the stale link file. A project
with no `.factory/` keeps no file and holds no lock.

Ctrl+C stops every running interview turn (its process group), ends each interview with
`ended {reason: host_shutdown}`, then stops the server.

## How MACH's program is found and run

Resolved once, at start-up, to an absolute path that is then fixed for the life of the process:
`--mach`, if given (as `mach app studio` passes the program it runs as), else the project's own
`<project>/.factory/bin/mach`. It is not resolved through symbolic links. Without it the host does not
start, and says to install MACH in the project or to pass `--mach`.

Every operation runs as `<mach> studio <fixed arguments> --app --json --project <root>`, in the
project folder. The common flags follow the operation's words and come before any `--` (an idea's
title follows it). It has a time limit (60 s; 180 s for operations that may reach the shared
repository or GitHub), bounded output (8 MiB stdout, 64 KiB stderr), and its own process group so a
time limit stops the Git processes it started too. How each exit is read:

| Exit | mach prints | The envelope |
|------|-------------|--------------|
| 0 | the answer, one JSON object, on stdout | `ok` with it as `data`. A report that finds problems is an answer: `validate` says `valid: false`, `slice check` `ready: false`, `project import --ready` and `project imports ready` that stopped part way `complete: false` |
| 1 | `{"refused": {"code", "message"}}` on stdout | `refused` with the message, and a hint built from the code (below) |
| 2 | `mach: <reason>` and the command's help on stderr | `invalid`, with the reason |
| 3 | `{"fault": {"message"}}` on stdout; mach records the fault | `internal`; the message is not shown |

## The API

Every response is `{ok: true, data}` or `{ok: false, error: {kind, message, hint?}}`. `hint` comes
only with some `refused` errors: `{kind, target}`, the app action that would resolve it. The host builds
it from the refusal's code, for the codes the app routes on only: `kind` is the code with `-` written
`_` (`reopen_slice`, `mark_ready`, `define_project`, `edit_project`, `start_anyway`,
`ready_without_mocks`, `renumber_slice`, `renumber_epic`, `finish_ready`, `reconcile`). `target` is the
act's own subject (the slice, or what a reconcile is about), null for the project-wide three, and
otherwise what the message names: the dependency that is not ready (`mark_ready`), the epic
(`renumber_epic`), the slice's new ID after a renumber in the same act (`renumber_slice`,
`finish_ready`). The host runs mach with `--app`, so refusals
and reports carry no terminal commands or Git words; decisions and artifacts are the terminal's. Clients read the
envelope; the HTTP status only follows it (refused 422, invalid 400 or 404/413/415, unauthorized
401 without a session and 403 for Host/Origin/CSRF, conflict 409, unavailable 503, internal 500).

Under `/api/` every response is the envelope, with no redirect: a path that is not clean (`..`,
`//`, an encoded `/`, a trailing `/`) is `invalid` (400); a route's wrong method is `invalid` (405,
with `Allow`); an unknown route is `invalid` (404). A method no route takes also closes the
connection after the answer, so an unframed body can never be read as the next request.

Every request: `Host` exactly `127.0.0.1:<port>` or `localhost:<port>`. Every `/api` request: the
session cookie (`mach_studio_session`, from the start link). Every request that is not GET or HEAD
also needs `Origin: http://<Host>`, `X-MACH-CSRF: <csrf_token>` and `Content-Type:
application/json`. A GET never needs Origin or the CSRF token.

| Route | Body | `data` |
|-------|------|--------|
| `GET /?t=<token>` | | sets the cookie, redirects to `/` (303); a used or wrong token is 401 |
| `GET /api/session` | | `{project: {folder, path, name, project_id}, csrf_token, capabilities: {interview, interview_reason, continue_command, explore_command, needs_command, host_stop}, versions: {host, api, engine_install}, engine_problem}`; `engine_install` is `explicit` (`--mach`) or `project` (`.factory/bin/mach`) |
| `POST /api/ops/<operation>` (`?interrupt=true`) | that operation's arguments (contract 8.1) | the engine's JSON. An operation that changes what a conversation is writing right now is a `conflict` whose message is a warning and whose hint is `{kind: "interrupt_turn", target: <subject>}`; the same request with `?interrupt=true` stops that reply, waits for it, and goes ahead |
| `GET /api/drafts/spec/<SLICE>` | | `{slice_id, kind, exists, markdown, path, spec_name_pattern, editable, edit_refusal}` |
| `PUT /api/drafts/spec/<SLICE>` | `{markdown, name?, interrupt?}` | `{slice_id, kind, path, check}`. While an interview turn is running for the slice: `conflict`, message "The interviewer is writing SLICE-001's draft right now. Saving stops its reply first, and your edit replaces what it wrote.", hint `{kind: "interrupt_turn", target: "SLICE-001"}`; with `interrupt: true` the turn is stopped, waited for, and the edit written |
| `GET /api/drafts/intent/<SLICE>` | | `{slice_id, kind, exists, markdown, path, editable, edit_refusal}` |
| `PUT /api/drafts/intent/<SLICE>` | `{markdown, interrupt?}` | `{slice_id, kind, path, check}`; as the spec while a turn is running |
| `GET /api/slices/<SLICE>/mocks/<sha256>` | | the draft's own design mock with that SHA-256, inline (`image/png` or `image/jpeg` from its bytes, `nosniff`, `no-store`); `400` for a malformed ID or hash, `404` for anything not exactly that file |
| `POST /api/interview` | `{slice_id, idea?}`, or (M16) `{idea_id}` for the Shape conversation on one idea, or (M17) `{needs: true}` for the needs conversation; any of them with `take_over: true` | `{interview_id, slice_id, resumed}`; `refused` for an approved or unknown slice. Held by this host: `conflict`, message "SLICE-001's interview is already open here." and `hint: {kind: "open_interview", target: <interview_id>}`, so the app joins that interview; with `take_over: true` that interview ends (reason `taken_over`) and is resumed here from what it saved. Held by another live process on this computer: `conflict`, message "Another window on this computer is writing SLICE-001 right now (process N, since HH:MM). Continuing here means two writers: the draft keeps whichever saves last, and the other's last turn stays in the history.", `hint: {kind: "take_over", target: null}`; with `take_over: true` the interview starts here without the lock, names this host in the lock file, and takes the lock once the other process lets it go. Held by a process that is gone: the lock is taken, no warning |
| `GET /api/interview?slice_id=<SLICE>` (or `?idea_id=<IDEA>`, or `?needs=true`) | | `{interview: null}` or `{interview: {interview_id, slice_id, live, state, turn_running, locked_elsewhere, take_over_warning?, last_message: {message_id, text, kind, question}, turns, session_cost_usd}}`; `interview_id` is null and `state` is `saved` when only a saved session exists; `take_over_warning` is the warning above while `locked_elsewhere` |
| `GET /api/interview/history?slice_id=<SLICE>` (or `?idea_id=<IDEA>`, or `?needs=true`) | | `{slice_id, events: [{at, interview_id, event, data}], truncated}`: every saved event for the slice, across interviews and restarts, oldest first |
| `GET /api/interview/<id>/events` | | server-sent events, below |
| `POST /api/interview/<id>/reply` | `{text, interrupt?}` (up to 8000 characters) | `{sent: true}`; `conflict` after the interview ended. While a turn is running: `conflict`, message "The interviewer is still writing its reply. Sending yours stops it first.", hint `{kind: "interrupt_turn", target: null}`; with `interrupt: true` the turn is stopped, waited for, and the reply sent |
| `POST /api/interview/<id>/interrupt` | `{}` | `{interrupted: true}` once the turn has stopped; `conflict` when no turn is running |
| `POST /api/interview/<id>/stop` | `{}` | `{stopped: true}`; the draft, the saved note and the Claude session remain |
| `POST /api/host/stop` | `{}` | `202 {stopping: true}`, then Product Studio stops as on SIGTERM: every interview is ended first. `unavailable` when this host cannot stop itself from the page |

`continue_command` is `/mach-studio continue` (the studio skill as MACH installs it in a project); the
app adds the slice ID. `explore_command` (M16) is `/mach-studio explore`; the app adds the idea's ID.
`needs_command` (M17) is `/mach-studio needs`.

Requests from GitHub issues (M8, `docs/mach-next/M8_DESIGN.md` D8) are five more operations, each
one engine command; `number` is a JSON whole number from 1 to 999,999,999 (a string, a fraction, zero
or a negative number is `invalid`), and no other field is accepted:

| Operation | Arguments | Engine command | Kind |
|-----------|-----------|----------------|------|
| `request.list` | `{}` | `request list` | read-only, never calls GitHub |
| `request.show` | `{number}` | `request show <n>` | read-only |
| `request.pick` | `{number, epic, title, also?}` | `request pick <n> --epic=E --title=T [--also]` | may fetch |
| `request.link` | `{number, slice_id}` | `request link <n> <SLICE>` | changes the draft only |
| `request.met` | `{number}` | `request met <n>` | may fetch (closes the issue) |

`refresh` returns the `requests` block as well. The interviewer's allowed operations are unchanged.

Slices are saved as GitHub issues (M11, `docs/mach-next/M11_STUDIO_ISSUES.md`); there are no
delivery waves. These operations may reach GitHub:

| Operation | Arguments | Engine command | Kind |
|-----------|-----------|----------------|------|
| `slice.ready` | `{slice_id}` | `slice ready <SLICE>` | the approval: saves the slice as an issue under its epic, or to the ready folder |
| `slice.reopen` | `{slice_id}` | `slice reopen <SLICE>` | takes the slice back from GitHub first |
| `reconcile` | `{slice_id, take}` | `reconcile <SLICE> --take=mine\|theirs` | for a slice someone else saved a newer version of |
| `slice.move` | `{slice_id}` and exactly one of `before`, `after` (slice IDs), `first`, `last` (`true`) | `slice move <SLICE> --before=<SLICE>\|--after=<SLICE>\|--first\|--last` | the product manager's order within the epic; GitHub's order is put in place where the epic's slices are there |
| `slice.move` with `to_epic` (0.52.0) | `{slice_id, to_epic}` and at most one of `before`, `after`, `last` | `slice move <SLICE> --to-epic=<EPIC> [--before=<SLICE>\|--after=<SLICE>\|--last]` | moves the slice to another epic in any state; its issues move under that epic's issue, or wait for the next refresh |
| `epic.split` (0.52.0) | `{epic_id, title, slice: [...]}`, optional `criterion`, `for`, `demo` | `epic split <EPIC> --title=T --slice=S ... [--criterion=C ...] [--for=F] [--demo=D]` | adds the new epic and moves the named slices to it in one act |
| `slice.take` | exactly one of `{issue}` (a whole number) or `{slice_id}` | `slice take <n\|SLICE>` | opens a slice another product manager saved on GitHub as a draft here |
| `share.preview` (0.53.0) | `{}`, or one of `{slice_id}`, `{epic_id}` | `share [<SLICE>\|--epic=<EPIC>] --dry-run` | says how many issues sharing would make; writes nothing |
| `share` (0.53.0) | as `share.preview`, with `confirm?` | `share [<SLICE>\|--epic=<EPIC>] [--confirm]` | shares what is not ready as drafts the builders leave alone; more than 20 new issues needs `confirm` |
| `unshare` (0.53.0) | `{slice_id}` | `unshare <SLICE>` | takes a shared draft off GitHub; it stays on this computer |
| `slice.assign` (0.53.0) | `{slice_id, to}` (a GitHub login, or `me`) | `slice assign <SLICE> --to=<LOGIN>` | who is refining the slice; never a lock. A slice only on this computer is shared first |
| `slice.unassign` (0.53.0) | `{slice_id}` | `slice unassign <SLICE>` | assigns the slice to nobody |

On this computer (0.53.0): `slice.placeholder` (`{confirm?}`, `slice placeholder --from-reserved [--confirm]`) lists the
IDs earlier specs reserved that have no slice and, with `confirm`, makes a placeholder slice for each; `slice.adopt`
(`{slice_id, epic}`, `slice adopt <SLICE> --epic=<EPIC>`) brings in a slice written before Product Studio. `status`
takes `{mine: true}` (`status --mine`): only the slices assigned to the account signed in. A `share-stopped` refusal
carries the hint `share_stopped`: sharing again finishes it.

### What M13 and M14 added (M15)

`docs/mach-next/M15_STUDIO_FOUNDATION.md` is the full reference: each operation's arguments, the
engine command, and the limits. In short:

| Operations | Engine commands |
|------------|-----------------|
| `principle.list`, `principle.add`, `principle.set`, `principle.retire`, `principle.publish`, `reconcile.principles` | `principle list\|add\|set\|retire\|publish`, `reconcile principles --take=` |
| `policy.list`, `policy.accept` | `policy list`, `policy accept <SLICE> <POL-x-NN> --by= --reason=` |
| `epic.current` | `epic current <EPIC\|n> --json` (reads only) |
| `epic.link`, `slice.link` | `epic link\|slice link <ID> --jira=KEY-1\|--no-jira` |
| `jira.export`, `jira.keys` | `jira export [--epic=] [--state=] [--flavour=]` (never `--out`), `jira keys <staged csv> [--dry-run]` |
| `prd.import`, `prd.list`, `prd.show`, `prd.map`, `prd.settle`, `prd.status`, `prd.apply`, `prd.draft`, `prd.confirm` | `prd ...`; a document, a map or drafted answers are staged files |
| `slice.mock.add`, `slice.mock.remove`, `slice.mock.list` | `slice mock add <SLICE> <staged picture> [--for=] [--binding] [--note=]`, `remove`, `list` |

**Files from the person** travel inside the operation's JSON body as `{"name", "content_base64"}`,
so they pass every check a request passes (session, Host, Origin, CSRF, `application/json`); the
host never parses a multipart body. The host checks only the name's extension and the size (a PRD
512 KiB, a picture 5 MiB, a Jira CSV 8 MiB; a map or drafted answers 1 MiB of JSON), never the
content. Each file is written, created exclusively and without following links, to a fresh random
folder under `.factory/studio/uploads/` for the one engine call, under the project lock, and that
folder is removed afterwards whatever the engine answered; anything left by a host that stopped is
removed at the next start. The engine is given only that path; no path ever comes from the request.

**Downloads**: `jira.export`'s answer gains `downloads: [{name, url, bytes}]`, added by the host.
`GET /api/downloads/<token>/<name>` serves exactly the files that export wrote (`mach-jira.csv`,
`README.txt`), as their bytes when the export finished, as an attachment; the token is random, and
a new export replaces the set. A failure is the envelope, as on every route.

### Shape (M16)

`docs/mach-next/M16_SHAPE_APP_FOUNDATION.md` is the full reference. Twenty-one operations, each one
engine command: `idea.add`, `idea.list`, `idea.faults` (read only: the open fault tickets on this
computer an idea may start from), `idea.show`, `idea.stage`, `idea.lookups`, `idea.renumber`,
`idea.publish`, `idea.size`, `idea.map`, `idea.settle`, `idea.map-status`, `idea.apply`,
`idea.change`, `idea.chain`, `brief.check`, `brief.show`, `case.show`, `case.check`,
`verdict.record`, `lookback.record`. An idea's title is the engine's one positional value and
always follows `--`. Lookups and a map travel as JSON in the body (at most 256 KiB, the engine's
own limit) and are staged like any other file. While the Shape conversation's turn is running for an
idea, every Shape operation that changes that idea is first a warning (`conflict`, hint
`interrupt_turn`); with `?interrupt=true` the reply is stopped and the operation runs.

### Technical needs (M17)

`docs/mach-next/M17_APP_FOUNDATION.md` is the full reference. Twelve operations, each one engine
command (`internal/engine/ops_needs.go`): `need.list`, `need.add`, `need.set`, `need.retire`,
`need.none`, `need.publish` (may reach GitHub), `reconcile.needs` (may reach GitHub),
`design.list`, `design.import` (one Markdown or plain-text file as an upload in the body, the PRD
on-ramp's limits), `design.show`, `design.settle`, `design.publish`. `design map` is not an
operation: the needs conversation records a design's map. While the needs conversation's turn is
running, every operation that changes the needs or a design is first a warning, as for Shape.

### A small change (M18)

`docs/mach-next/M18_APP.md` is the full reference (`internal/engine/ops_small.go`). `slice.new` and
`request.pick` take an optional `small: {change: "fix"|"adjustment", rule?}`, which becomes
`--small --change=<change> [--rule=<SLICE-NNN/FR-NN>]`: a fix names exactly one shipped rule (the
engine's pattern), an adjustment names none. `slice.widen` `{slice_id, why}` is `slice widen <SLICE>
--why=<the product manager's words>` (at most 300 characters), on this computer only. The slice
interview for a slice started as a small change may also run `slice widen <its ID> --by-rule <rule>`
for exactly the thirteen rules the short interview names; `--why` is denied to it.

### Moving the whole project (M21 F)

`internal/engine/ops_move.go`, the only place the host reads these commands' answers.

| Operation | Arguments | Engine command | Kind |
|-----------|-----------|----------------|------|
| `project.close-issue` | `{number}` (a whole number) | `project close-issue <n>` | network; on the product manager's word, closes one of the repository's project issues when it has more than one |
| `project.export` | `{only_mine?}` | `project export [--only-mine]` (never `--out`) | network, 15 min; download |
| `project.import` | exactly one of `file: {name, content_base64}` (a `.zip`, at most 64 MiB) or `kept: <sha256>`; `plan?`, `ready?` (never both) | `project import <kept file> [--plan] [--ready]` | network, 15 min; with `ready`, a stop in marking ready is a report (exit 1, JSON); body at most base64 of 64 MiB plus 64 KiB |
| `project.import.abandon` | `{archive?}` (one line, not starting with `-`) | `project import --abandon [<archive>]` | this computer |
| `project.imports` | `{identifier?}` (`SLICE-007`, `EPIC-002`, `PP-03`, `TN-01`, `IDEA-004`, `PRD-01`, `DES-01`) | `project imports [<ID>]` | reads only |
| `project.imports.ready` | `{which?}` (one line, not starting with `-`) | `project imports ready [<which>]` | network, 15 min; a stop part way is a report (exit 1, JSON) |

**The project file brought in** is kept, unlike other uploads, so "look first" and "bring it in" use
the same bytes: `.factory/studio/incoming/<sha256>/<plain name>`, written exclusively and without
following links, never cleared at start. Every answer of a plan (and of an import that did not finish)
gains `kept: {sha256, name, bytes}`; the next request names the file by `kept`. The host re-hashes it
before each use; a file that is gone or changed is `invalid` with the hint `{kind: "choose_file_again"}`.
A plan forgets every other kept file; a refused plan of a newly sent file forgets that file; the file
is forgotten once the answer says `imported` or `already`, and when `project.import.abandon` sets aside
the import whose `archive.sha256` it is. A body over the limit is refused (413) with a sentence that
names `/mach-studio` for a larger file. A per-operation `Timeout` longer than the configured limit
replaces it.

**The project download**: `project.export`'s answer gains `downloads: [{name, url, bytes}]` for the
one file `mach-project-<id>-<YYYYMMDDTHHMMSSZ>[-<2..999>].zip` (the suffix when two exports land in one second) in `.factory/studio/export/`. The host keeps its
path, size and SHA-256 and reads it again for each download, serving it (`application/zip`) only while
it is still those bytes; a later project export replaces it, a Jira export does not. A file over
64 MiB is not offered: the answer has `downloads: []` and `download_problem`, a sentence saying where
the file is.

`acceptance record` stays a terminal command; it is not on the allowlist, and neither is any name of
the removed `slice approve`, waves, `send` or `feedback`. No operation's argument vector can start
with one (`internal/engine/ops_test.go`).

### Interview events

Each event is `id: <seq>`, `event: <name>`, `data: <JSON>`. `seq` rises through an interview. On
connect the host replays the current turn's events so far and the last final message (`message`
and `question`), after `Last-Event-ID` when the browser sends it, so a reload never loses the
question on screen. A `: ping` comment comes every 15 s. The stream closes after the final
`state: ended`. A subscriber that falls more than 512 events behind is dropped and reconnects.

| Event | Data |
|-------|------|
| `state` | `{state}`: `starting` (with `slice_id` or, for an idea, `idea_id`, and `resumed`), `thinking`, `working`, `waiting_for_reply`, `ended` |
| `text` | `{message_id, delta}`; may belong to a message that is never final |
| `message` | `{message_id, text, kind}` (`question`, `confirmation`, `other`), once per turn |
| `question` | `{message_id, number, title, body, recommendation, preface}`, with `message` when it parses as exactly one question |
| `activity` | `{kind, text}` after a tool ran: `lookup`, `check`, `save`, `write`, `refused`, `other` |
| `draft_changed` | `{slice_id, what}`: `spec`, `why`, `work_order`; for an idea `{idea_id, what}`: `brief`, `case`, `lookups`, `idea`; for the needs conversation `{needs: true, what}`: `needs`, `design`; found by hashing the draft workspace |
| `turn` | `{outcome, seconds, cost_usd, session_cost_usd, refused}` closes every turn |
| `reply` | `{text}`: the product manager's reply, first in the turn it starts |
| `ended` | `{reason}`: `stopped`, `host_shutdown` |
| `error` | `{kind, message}`: `no_result`, `timed_out`, `error_max_budget_usd`, `error_during_execution` |

History: every event except `text` and the `thinking`/`working` states is appended to
`.factory/studio/interviews/<SLICE>.events.jsonl` (never Claude Code's own stream). Past 1 MiB the
oldest half is dropped and `truncated` becomes true.

Resuming: `POST /api/interview` for a slice with a saved session replays the saved last message
and waits for the reply, without running a turn; the reply resumes the same Claude session.

## The interview process

One Claude Code session per slice, one `claude -p` process per reply (`--resume` after the first).
Its first message opens the studio skill the project has installed, `.claude/skills/mach-studio`:
`/mach-studio continue <SLICE>`. Without that skill the interview is unavailable, and the app says to
install MACH in the project. The exact vector (`internal/interview/command.go`, asserted by a test):

```
claude -p --output-format stream-json --verbose --include-partial-messages
  --restricted
  --add-dir <studio skill> --add-dir <intent skill>        (only when outside the project)
  --strict-mcp-config --permission-mode default --permission-prompts none
  --tools Read,Glob,Grep,Edit,Write,Bash
  --allowedTools <generated> --disallowedTools <generated>
  --max-budget-usd <per turn> --append-system-prompt <host note> [--model <m>]
  (--session-id <uuid> | --resume <uuid>) -- <message>
```

- Allowed: `Read`, `Glob`, `Grep`; `where`, `status`, `validate`, `refresh`, and on the interview's
  own slice `slice resume|check|pause|set`, each as `<mach> studio <operation>` and, where it is exact,
  also with `--json` after it (the skill gives every command `--json`), for every path of MACH's
  program the model may type (the project's `.factory/bin/mach` as the skill spells it, the program
  the host runs, and their real paths), bare, in single quotes and in double quotes;
  `Edit(//…)` for that slice's spec and why only. Denied again: `slice ready`,
  reconcile, renumber, reopen, `slice move`, `slice take`, project, slice new and epic add/set/split, since
  0.53.0 `share`, `unshare`, `slice assign`, `slice unassign`, `slice placeholder` and `slice adopt`, and
  names the app never offers (`slice approve`, `wave`, `send`, `feedback`, `acceptance`), and since
  M15 `principle`, `policy`, `epic link`, `slice link`, `epic current`, `jira`, `prd` and `slice mock`.
- Since M16 the slice interview also denies every Shape command (`idea`, `brief`, `case`,
  `verdict`, `lookback`).
- **The Shape conversation (M16)** is the same process for one idea, with its own rules and note
  (`ideaPermissionArgs`, `IdeaHostNote`). Allowed: `Read`, `Glob`, `Grep`; `where`, `status`,
  `validate`, `refresh`, `idea list`, `request list`, `principle list`, `policy list`,
  `epic current …`; on its own idea `idea show`, `brief show|check`, `case show|check`; and
  `idea lookups <IDEA> --from <its one input file>` in each spelling; `Edit(//…)` for exactly that
  idea's brief, its case, and `.factory/studio/interviews/inputs/<IDEA>.lookups.json` (outside the
  draft workspace, so it can never stand in for the engine's own lookups). Denied again: every
  slice command, the stage, verdict, size, map, settle, map-status, apply, change, chain, publish,
  renumber, add and look back, every act of principles, policies, Jira, the PRD on-ramp and
  requests, and the names the app never offers. Its first message is
  `/mach-studio explore <IDEA>.` and a fixed sentence; nothing the person typed is added.
  A shaped idea is refused before Claude Code starts. Its session, lock and history are
  `<IDEA>.json`, `<IDEA>.lock` and `<IDEA>.events.jsonl` beside the slices'.
- Since M17 the slice interview and the Shape conversation also deny every `need` and `design`
  command.
- **The needs conversation (M17)** is the same process for the product as a whole, with its own
  rules and note (`needsPermissionArgs`, `NeedsHostNote`). Allowed: `Read`, `Glob`, `Grep`;
  `where`, `status`, `validate`, `refresh`, `need list`, `design list`, `principle list`,
  `policy list`; `need add …`, `need set …`, `need none …`, `design show …`; and, for each design in
  the workspace when the turn starts, `design map <DES> --from <its one input file>` in each
  spelling; `Edit(//…)` for exactly `.factory/studio/interviews/inputs/needs.design-map.json`.
  `product/needs.json` is written only by the engine. Denied again: `need retire|publish`,
  `reconcile`, `design import|settle|publish`, every slice, Shape, project and epic command, the
  acts of principles, policies, Jira, the PRD on-ramp and requests, and the names the app never
  offers. Its first message is `/mach-studio needs.` and a fixed sentence. It is refused
  before Claude Code starts when the project does not exist. Its session, lock and history are
  `needs.json`, `needs.lock` and `needs.events.jsonl`.
- The environment is `HOME USER LOGNAME PATH LANG LC_ALL TMPDIR SHELL TERM` and
  `GIT_TERMINAL_PROMPT=0`; nothing else of the host's, so no API key or token passes.
- The working folder is the project's real path. Stderr and the raw stream are never logged or sent.
- Local state: `.factory/studio/interviews/<SLICE>.json` (session ID, turns, cost, last message) and
  `<SLICE>.lock` (flock for the whole interview).
- `--add-dir`: with `--restricted` the file tools reach only the working folders. An install keeps the
  interview method, templates and spec rules (`mach studio where`) inside the project, so normally
  none is added; a skill folder `where` names outside the project is added, read-only in effect (no
  rule allows editing or running anything there). Without them the interviewer could not read the
  interview method and lost the question format.
- Capability: `claude` on `PATH`, `--version` at least 2.1.322, `--help` listing `--restricted`
  and `--permission-prompts`, and `claude auth status --json` reporting `loggedIn` (only that
  field is read). None of these spends anything; the answer is cached for five minutes.

## The web app

`internal/webui/dist/` is embedded with `//go:embed`. The committed `index.html` there is a
placeholder; `make build` swaps the real build in for the duration of `go build` only. The build
must reference only its own files (no CDN, no external font), and must work under the host's
Content-Security-Policy: `script-src 'self'`, `style-src 'self'` and `font-src 'self'`, so no
inline `<script>` or `<style>` blocks, no `style="..."` attributes in the HTML (styles set from
JavaScript through the DOM are fine), and no font or script inlined as a `data:` URI. Any path
without a file extension that is not a file in `dist/` is served `index.html` (client-side
routing); a missing file with an extension is a 404. Files under `assets/` are cached as
immutable, so they must be content-hashed (Vite does this by default).

## Tests

```
cd apps/studio && go vet ./... && go test ./...
sh apps/studio/smoke.sh <mach-studio> [<mach>]       # a built host: the link, the page, the session, status from mach
```

The Go tests run MACH's real program, built once per test run from `apps/mach`
(`internal/testkit`), in temporary Git projects with the intent and studio skills installed as
`mach install` puts them (they need `go` and `git`; they skip without them), a stand-in `claude`
(`internal/testkit/fakeclaude`, a Go program) that plays recorded stream-json turns, and a holder of
an interview's lock from another process (`internal/testkit/holdlock`). The end-to-end suites in
`web/e2e` check that the host and `mach studio` in the terminal leave identical files for the same
operations.
