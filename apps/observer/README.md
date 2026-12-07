# mach-observer

The local observer behind the MACH Factory Floor. It
follows the Factory's own files, keeps a redacted index under `.factory/local/observer/`, projects
it into the Factory's state, and serves a versioned API (GET everywhere, POST on two routes only), a
server-sent event stream and the embedded Factory Floor on `127.0.0.1`. Since M23 it also runs
MACH's own program, `mach`, through `internal/act` and nothing
else, for what a person does in the Floor:
the "Needs you" list, a decision on one ticket in it, and the Factory's stop
(`docs/mach-next/M23_ONE_PULL.md` section 4.1). Design: `docs/mach-next/M6_1_OBSERVER_DESIGN.md`; events:
`docs/mach-next/M6_1_EVENT_CONTRACT.md`; Timeline, Evidence and Analytics data:
`docs/mach-next/M6_1_SHARED_CONTRACTS.md`.

    make test        # go vet + go test -race (about 1.5 min; `go test ./...` without -race about 20 s)
    make host        # bin/mach-observer with a placeholder page
    make build       # bin/mach-observer with the Factory Floor embedded (build.sh)
    make smoke       # start it on a throwaway project and check it (smoke.sh)
    bin/mach-observer --project <path>   # prints a one-time link; `mach floor` starts it so
        [--mach <path>]                  # MACH's program, when not <project>/.factory/bin/mach
        [--port <n>] [--memory-events <n>] [--version]

`mach floor` (and `mach app floor`) starts it as `mach-observer --project <root> --mach <its own path>`.

Standard library only. It writes nothing outside its own folder, takes no MACH lock and connects to
nothing. The only process it starts is MACH's program, `mach`, with one of four fixed argument vectors
([Decisions and the stop](#decisions-and-the-stop)); it never enables, starts or dispatches work:
see [What it never does](#what-it-never-does).

## Layout

| Package | Side | Does |
|---|---|---|
| `internal/tail`, `normalize`, `redact`, `event`, `store`, `ingest`, `factory`, `lock` | ingest | read MACH's files, normalise to version 3, keep the index |
| `internal/feed` | serving | the narrow `Log` interface the serving side reads, the v3 decoder, cursors, filters |
| `internal/project` | serving | the projection (state at a cursor), checkpoints, snapshots, spans, views |
| `internal/metrics` | serving | the analytics catalog and mergeable aggregates |
| `internal/artifact` | serving | the evidence catalog and the guarded content reader |
| `internal/server`, `security`, `webui` | serving | HTTP, sessions, CSRF, headers, the embedded app |
| `internal/act` | serving | the one package that starts a process: MACH's program `mach`, four fixed vectors |
| `cmd/mach-observer/adapt.go` | both | the one file where the serving side meets the store, ingest loop and factory reader |

## Restarts: the same page keeps working

An open Factory Floor page survives a restart of the observer (`kill`, a crash, a new session)
without any write endpoint:

- **Same origin.** The observer remembers the port it bound in `.factory/local/observer/port` and
  binds it again when it is free. When it is not, it takes a new one and says so on stdout (`The
  last port, N, is in use ...`); a page left open must then be opened again from a new link.
  `--port` overrides both.
- **Same session.** A browser's cookie stays valid for 12 hours from the moment its link was used
  (`SessionLifetime`), across restarts. The observer keeps only a keyed hash of each session token
  (HMAC-SHA256), never the token, in `sessions.json`, with its expiry; at most 16, expired ones
  removed. The key is derived from a random per-project secret (`session-secret`) and the project's
  absolute folder, so the records of another project, or of this folder copied elsewhere, match
  nothing. All three files are mode `0600` in the `0700` folder; if the secret or the sessions file
  could be read or changed by another user (or is a link), both are discarded and made again,
  every browser needs a new link, and stderr says so. The cookie itself is unchanged: host-only,
  `HttpOnly`, `SameSite=Strict`.
- **Same history.** The index keeps its generation and positions across a restart, so a stream
  reconnecting with `Last-Event-ID` resumes at the next position, with nothing repeated or missed;
  what was written while the observer was down is read on start as backfill.

A project with no `.factory/` keeps nothing: sessions and the port last one run.

## Opening it in more than one browser

The printed link works once and becomes a session cookie for that browser (every tab shares it).
Each time a link is used the observer mints the next one at once and writes it to
`.factory/local/observer/link` (mode `0600`, in a `0700` folder; removed when the observer stops).
The skill that started the observer prints that file for a second browser. There is never more than
one unused link; up to 16 browser sessions are held (the oldest is dropped beyond that). No write
endpoint, control socket or process is involved, and reading the file needs the same access as
reading the printed link. A project with no `.factory/` has no such file: restart for a new link.

## API (`/api/v1`)

Every route is GET only (anything else: 405 with `Allow: GET`) except the two write routes, which
are POST only (405 with `Allow: POST`; [below](#decisions-and-the-stop)). Every route needs the session cookie (401),
`Host` `127.0.0.1:<port>` or `localhost:<port>` (403), no foreign `Origin` or `Sec-Fetch-Site`
(403), and a plain path (no `..`, `//`, `%2f`, `%2e`, `%5c`, `%00`: 400). Every reply is
`{"ok":true,"data":…}` or `{"ok":false,"error":{"kind","message",…}}` with `Cache-Control: no-store`
and the page policy: the M5 CSP plus `media-src 'self'`, so the Evidence Tracker can play a recording this origin
serves (`security.ContentSecurityPolicy`, held exactly by `TestPagePolicyIsExact`). The event schema is chosen with `?schema=3` or `X-MACH-Event-Schema: 3`; absent
means 3; any other value is 400 `invalid` with `supported: [3]`. Cursors are `<generation>.<pos>`.

| Route | Purpose | Limits and notes |
|---|---|---|
| `session` | versions (event schema 3, revision 2, the 54 kinds), generation, `display_policy {people: "role", named[{route, path, from, max, why}] (where a name is served: the approver), free_text {checked_for_names: false, note, artifact_field, artifact_header, event_fields[{kind, path, max}], projection_fields[{route, path, from}], render}}`, `csrf_token` (this browser session's token for `X-MACH-CSRF`), capabilities (`decisions` and `stop`: true when MACH's program `mach` was found; `host_stop`: true when `POST host/stop` stops this observer; `execution: false`, snapshot, artifacts, analytics, `evidence_media`, `stream_observations {policy: "structural", state, proven_versions, versions[{version, state, executions, records_refused}], ok, claude_code_version, reason}`), every limit below, session count, where the next link is kept | `state`: `proven`, `compatible-unproven`, `incompatible` or `unknown`, the worst over every stream ([Stream records](#stream-records-by-shape)) |
| `health` | `ok`/`degraded`, observer time, index head and floor, projection (position, lag, partial, `history` completeness by gap class), ingest (ticks, errors, `catching_up`, `late` and `backfill` counts, `runtime` (the streams' runtime summary), `delivery {settle_max_ms, adaptive, hold_ms_p50, hold_ms_p95, last_hold_ms, samples, released_by_bound}`), freshness (below), streams, sessions | degraded while the last tick erred, ingest has not ticked for 5 s, or the projection errs |
| `factory/status` | the Factory's files and how fresh they are, and `running` (below); the exact shape is [below](#factorystatus) | files read at most once a second; `running` from `mach factory status --json` at most every 10 s |
| `needs` | "Needs you": MACH's own list, `mach decide --json` (reads only), with every text scrubbed as a document; `{tickets, order, nothing_waiting, data_fields, data_note, by, read_at}` | read again when a new record is indexed, else after 20 s; 503 `unavailable` without `mach` |
| `events` | v3 events after a cursor, in delivery order (`pos`) | `after`, `limit` 1–1000 (200), filters `ticket`, `execution`, `station`, `type` (prefix), `entity` (ref), `authority`; at most 10,000 events examined per request (`scanned`, then page on from `next`); 409 `cursor_reset`, 410 `cursor_expired`, 400 |
| `history` | a window of history in ORDER (the `order` key), for replay and the Timeline (contract 14): late events appear where they belong; `{events, from_order, to_order, next_from_order, more, complete, capped, head, floor, watermark_ms, catching_up, limits}`. Example: `/api/v1/history?ticket=T-1&from_ms=1794454140000&limit=500` | `from_order`/`to_order` (an order key or its first 15 digits; `[from, to)`) or `from_ms`/`to_ms`; `entities` (up to 32 refs, comma-separated), `ticket`, `execution`, `type` (prefix); `limit` 1–5000 (1000); page on with `from_order=next_from_order` (a page never splits events sharing an order key). Reads the memory window through its order index and, for what has left it, the index's segments on disk through a per-minute chunk index; a page reads at most 10,000 lines from disk and may stop short of `limit` with `capped: true` (and `more: true`): page on. `complete: false` when retention may have dropped part of the window |
| `series` | event counts per time bucket, by kind and authority, placed by `order_ms`, for drawing a long timeline without fetching every event: `{from_ms, to_ms, bucket_ms, buckets[{from_ms, count, kinds, authorities}], total, kinds, authorities, complete, source, head, floor, watermark_ms}`; empty buckets left out | `from_ms`, `to_ms` (default: everything counted), `bucket_ms` (a whole number of seconds; default the smallest clock step, 1 s to 1 day, that keeps the range within 500 buckets; at most 2,000 buckets, 400 beyond), `ticket`, `execution`. Whole-minute buckets with no filter come from counts kept per minute for everything indexed (`source: "minutes"`, rebuilt from the segments on a restart); whole-minute buckets with one filter (a `ticket` or an `execution`) come from per-ticket and per-execution minutes kept for the whole index (`source: "minutes"`); finer buckets or both filters are counted from the memory window (`source: "memory-window"`, `complete: false` when it no longer holds the whole range). Example: `/api/v1/series?ticket=T-1&bucket_ms=60000` |
| `stream` | live SSE: `hello`, one message per event (`id:` = cursor), `heartbeat {head, scanned, watermark_ms}`, `gap`, `reset` | `Last-Event-ID` or `after`, else head; same filters; batches of 256; 16 streams (503 + `Retry-After`); 10 s write deadline, then dropped; heartbeat 15 s; `retry: 2000` |
| `snapshot` | the projected state at a cursor (`at`, default the projection's position) and that cursor; stream from it with `Last-Event-ID` for no gap and no repeat; `state.history` says how complete history is (below) | at the head: built from the live projection and kept until it moves (230,853 events: 0.6 s the first time, then the kept bytes); `reconstructed: true` for an earlier cursor (rebuilt from the nearest checkpoint); 410 when it can no longer be rebuilt; 409 ahead or another generation |
| `project` | slice counts by scheduler state, active cells, running executions, open human gates, integration commit, recorded Factory mode, history gaps | |
| `slices`, `slices/{slice}` | the slice's epic, epic name (free text) and issue number where recorded, scheduler state (`completed`, `active`, `ready`, `blocked`, `superseded`), dependencies, recorded reasons, `waiting {kind: dependency \| capacity \| person \| unknown, basis, reasons, since}`, state history, earlier revisions | `epic`, `state`, `limit`, `offset`; capacity only from `capacity.wait_changed` or the scheduler's fixed sentence; never from silence |
| `cells`, `cells/{ticket}` | cells; `app_type` and `risk` (`null` while unknown, never `""`; the same in `plan`), `plan {app_type, risk, contracts, tasks, recorded_by}` (the plan station's exit); detail adds visits (with gates, tasks, checks, measured duration), rounds, gates, build tasks, verification checks and targets, review rounds with panel, verdicts and decision, findings (prose), human approvals (role only, each with `decision`: `APPROVED`, or `SENT_BACK` when the person sent the change back to the build station; a record without one reads `APPROVED`), merge, cleanup, human gates (`closed_by: "sent-back"` when the person sent the change back, which closes the gate and its W3 wait as an approval does; the gate-wait span's outcome is the same word), wait; for a build in lanes (M22), `lanes`, read from the cell's `build.json`, `lanes/<L>/lane.json` and `build-report.json` on each request: each lane's tasks, progress and waiting, the join, lanes set aside, a failure at the join, each lane commit followed to its landed copy, the report's timing, and the lanes gates (event contract 10.8); identifiers, codes, commits, times and numbers only; a file that cannot be read is named with why; a cell not in lanes has no `lanes` key ; for a ticket a person approved or sent back, `approvers [{round, repeat, decision: approved | sent-back, by, note, at, source: cell | archive | change-record}]`, read on each request from the cell's `review/round-N[.k]/decision.json` (`human_approval`, `human_send_back`), else its archive, else the change record's facts block on the main checkout's working tree (an approval only, no note): `by` is the name MACH recorded (the one name the observer serves, by the owner's decision of 2026-11-29; `display_policy.named`), one line of at most 80 characters, `note` is the person's note or reason, scrubbed as a document and cut to 600 characters; a ticket no person decided has no `approvers` key; a ticket used again for a new run (a reissued slice keeps its ticket): the reply describes the run at work (its first record is `created_at`; `archived`, `abandoned`, `stage`, the plan facts, visits, gates, tasks, checks, reviews, findings and approvals are that run's) and `earlier_runs` lists the runs before it, oldest first, `{cell_instance (null when not recorded), started_at, ended_at, stage, outcome (null when no record says), merged, abandoned, archived, visits, run_records}`; a run record is the run's it closed by when it was written; the metrics keyed by ticket count every run's records | `stage`, `archived`, `limit`, `offset`; gates capped at 1,000 per cell (`gates_dropped`) |
| `cells/{ticket}/visits/{visit}` | one visit and its events (visit as `build%232`) | up to 1,000 events still held |
| `cells/{ticket}/evidence` | the cell's catalogued artifacts and its recorded checks, each evidence file linked to its catalog id and integrity | A check names `evidence/<file>` whichever run recorded it; it is linked to the file of its own run: the current `evidence/<file>` or the `evidence/previous-N/<file>` holding the hash it recorded (ties: the run whose `results.json` lists the check in its round, then the latest). With no such file, its own run's file (else the current one) is reported as `mismatch`, or `missing` |
| `runs`, `runs/{execution}` | executions: state (`claimed`, `running`, `ended`, `finished`, `failed`, `interrupted`, `timed-out`, `could-not-start`, `unknown`), true process times (`time_basis: process`) or the supervisor's (`bounded`), cost with its source (stream usage, else MACH's record; null with a reason), tokens and cost per model, `cost_may_be_under_reported` with reasons (from the stream's own `execution.usage.cost_complete` when there is one; the process ending interrupted, timed out or unknown also counts), refused tools, recovery; detail adds workflows, usage, session | `state=active\|finished\|unknown`, `ticket`, `limit` (200, max 1000), `offset` |
| `runs/{execution}/agents` | workflow agents and Agent-tool sub-agents: label, phase, model, state, queue wait, run time, token total, tool-call count, last tool, refusals | never a cost, never per-call records |
| `runs/{execution}/tools` | main-loop and Agent-tool sub-agent tool calls, with spans; refusals | workflow agents' calls are a count only |
| `spans` | the Execution Timeline's spans (shared contracts 2): slice-wait, slice-eligible, capacity-wait, cell, round, visit, task (start inferred: `previous-completion`), seat, gate-wait, person-wait, claim, execution, workflow, agent-queue, agent, tool; each with start/end `{event_id, at, precision, not_before, not_after, basis: recorded \| inferred, rule, reason}`, `duration {ms, min_ms, max_ms, basis: measured \| bounded \| inferred \| open \| unknown}`, outcome, lane, authority, `attrs`. A visit that recorded no exit is closed at its execution's end (`end.basis: "inferred"`, `rule: "execution-ended"`, `reason: "interrupted"`; never a human-approval visit, a gate-wait or a person-wait) or at the next entry of the same station (`rule: "unclosed-visit"`, `reason: "superseded"`), with no outcome, `duration {ms: null, max_ms, basis: "inferred"}` and authority `reconstructed`; an exit recorded later wins and the span keeps `attrs.interrupted_at` (ms) and `attrs.interrupted_reason`. A visit whose only exit was written by cleanup (`closed_by: "cleanup"`) is closed the same way, at the earlier bound when there is one, else at the cleanup (`rule: "closed-by-cleanup"`, `reason: "unknown"`). An execution whose outcome is unknown (an `outcome-unknown` recovery) and that recorded no end is closed at the recovery as a bound (`end {at: null, precision: "bounded", not_after, basis: "inferred", rule: "execution-outcome-unknown", reason: "unknown"}`, no outcome, `reconstructed`), and so are its visits and its children still open. Reply: `{items, total, truncated, total_uncapped, sort, basis_vocabulary, live_ms, cursor, projection}` (`projection`: `current` or `rebuilding`). Example: `/api/v1/spans?ticket=T-1&kinds=visit,execution&from_ms=1794454140000&to_ms=1794458520000` | `ticket`, `execution`, `epic`, `entity`, `span`, `kinds`, `from_ms`/`to_ms` (spans overlapping the window), `sort=start`, `limit`, `offset`; at most 5,000 spans (`truncated`) |
| `concurrency` | per bucket and span kind, the most and the time-weighted mean number of spans active, and `inferred_max`, the most active at once whose end no record states (`end.basis: "inferred"`; never more than `max`) (`{from_ms, to_ms, bucket_ms, buckets[{from_ms, active: {<kind>: {max, mean, inferred_max}}}], limits[{name, value, from_ms, to_ms, event_id, applies_to}], complete, live_ms, cursor, projection, rules}`; `complete` is false while the projection is rebuilding); a span is active over `[start's earliest bound, end's latest bound)`, an open one until `live_ms`, a visit closed by inference only until its bound. `applies_to` is the span kinds a limit bounds (`max_parallel`: `["execution", "cell"]`; every other limit `null`), so a client draws only the relevant reference lines. Example: `/api/v1/concurrency?kinds=execution,cell&bucket_ms=60000` | `from_ms`, `to_ms` (default: every span), `bucket_ms` (bucket rules of `series`), `kinds` |
| `marks` | instants worth jumping to: `failure`, `retry` (a revise visit), `attempt` (a cell's execution after its first, the cell's executions taken in start order; the recorded attempt number can repeat), `gate`, `review`, `human`, `recovery`, `interruption` (an execution interrupted, timed out or of unknown outcome; and, `reconstructed`, a visit closed without an exit record, at its bound, or closed only by cleanup), `gap`, `merge`; `{items[{id, kind, at_ms, at, until_ms, until, event_id, entity, label, verdict, authority}], total, truncated, order, offset, more, next_offset, kinds, cursor, live_ms, projection}`; the order is stable (time, then id), `total` counts every match, `truncated` is true whenever this reply does not hold all of them, and `offset=next_offset` pages to the end (`more: false`). Example: `/api/v1/marks?after_ms=1794454140000&kinds=failure,interruption&limit=1` | `from_ms`/`to_ms` (ascending), or `after_ms` (ascending) or `before_ms` (descending), nearest first; `kinds`; `limit` 1–1000 (200); `offset` |
| `artifacts`, `artifacts/{id}` | the evidence catalog, metadata only: id, ref, path, kind, nature (`evidence`, `record`, `prose`), media type (sniffed), bytes, sha256, recorded sha256, integrity, `verified_evidence`, targets, round (and `round_basis`), commit, `visit_id` and `visit {visit_id, basis, rule}`, provenance, `content_access` | `ticket`, `kind`, `nature`, `limit`, `offset`; refreshed at most every 2 s. `visit.basis`: `recorded` when a verification check names the file with its hash (`rule: check-hash`); `reconstructed` when joined by its verification folder (`folder`), by round and file time (`round-and-time`) or by round only (`round`) |
| `artifacts/{id}/content` | the bytes, by catalog id only | see below |
| `analytics/metrics` | every metric of the shared catalog (M6.5 section 3.1): the common analytics envelope (`cursor`, `projection`, `generated_ms`, `window`, `filters`, `history`) and per metric value (unrounded) and `value_rounded` (to three places, as the observe station rounds), numerator and denominator, `sample_count`, `population`, `status` (available, partial, deferred, not-recorded, unavailable) with its reason, `basis_counts` (measured, bounded, inferred, open, unknown, not_recorded: durations are averaged over measured only), `bounds`, `coverage {eligible, counted, excluded[{reason, count}]}` (refused source records included), `target_check` decided on the unrounded value, `groups` (`keys` per dimension; a missing value is the group `unknown`), `buckets` (each `suspect` when it holds a `history.gap` conflict), `distribution` (p10–p90 from the log histogram, with the bucket bounds). Reads merge per-day cells; no event is rescanned | `ids`; `group_by` (up to two of `day`, `week`, `risk`, `app_type`, `station`, `round`, `seat`, `model`, `phase`, `epic`, `stage`, `gate`, `reason_code`, `kind`, `tool`, `rule`, `target_kind`, `stop_reason`, `writer`, `ticket`, `token_kind`, `outcome`); `bucket` (`day`, `week`); `distribution=1`; `from_ms`/`to_ms` (widened to whole UTC days); `last_runs` (the observe station's population, scorecard metrics only); `at` (a cursor); filters `risk`, `app_type`, `model`, `station`, `epic`, `outcome` (a metric that cannot honour one is `unavailable`); any other parameter is a 400. 2,000 groups per metric, 20,000 cells per metric (beyond: an `overflow` cell, totals stay exact) |
| `analytics/runs` | `run.recorded` rows (the observe station's input) | `limit`, `offset` |
| `tooling` | the changes to the project's tooling (ignore files, lint and format settings, build scripts, CI) that `mach tooling land` landed without a ticket, read from `.factory/tooling.jsonl` on request, newest first, at most 50, from at most the file's last 1 MiB: `{items[{at, files, files_hidden, why, by, commit, branch, lint, test, anyway, pull_request, next}], more, unreadable, limit, basis, render}`. `lint` and `test` are `pass`, `fail`, `missing`, `unavailable` or `timeout`; a value that is not what it says it is is `null` (a path not a plain relative path is counted in `files_hidden`; `pull_request` only as a plain https address). `by` is the name MACH recorded (`display_policy.named`); `why`, `anyway` and `next` are free text, scrubbed and bounded (`display_policy.free_text`). A missing file is no changes; a torn or malformed line is skipped and counted in `unreadable` | none |

### History completeness (`snapshot` `state.history`, `project` `history`, `health` `projection.history`)

`{completeness: "complete" | "partial", lost: {<class>: n}, not_interpreted: {"unknown-type": n}, classes, gaps (by
reason), partial (the projection's own reason, when history before a position is no longer held), not_v3}`. Each
`history.gap` has a precise `reason`, a `class` and `history_lost` (contract 6.5): `not-received` (bytes missing:
`missing-seq`, `truncated`, `rewritten`), `unparsable-line`, `unknown-type` (received and well formed, not interpreted:
`unknown-type`, `unexpected-shape`), `state-mismatch`, `evicted`, `source-unreadable`, `conflict`. Only the classes that
lose history make it partial; `unknown-type` and `conflict` never do. `lost_ranges` lists the latest 20 ranges that lost history,
oldest first: `{source_key (a partition key: `c:<ticket>:<generation>` a ticket's lifecycle log, `i:...` the intake log,
`r:...` the run records, `s:...` an execution's stream), from_seq, to_seq, count, reason, class, at_ms (where it sits in
history), noticed_ms (when the observer noticed it), event_id}`: identifiers, codes, numbers and times only.

### Freshness (`health.freshness` and `factory/status.freshness`)

`{observer_time, head, floor, ingest: {last_tick_at, last_tick_age_ms, stale, stale_after_ms,
watermark_ms, catching_up}, projection: {cursor, lag_events, partial}, sources: [...]}`. One entry
per tailed source (intake log, each cell's lifecycle log, each execution stream, `runs.jsonl`):
`{key, path, state (live | idle | stale | ended | gone | blocked | unreadable | unknown), offset,
size, lag_bytes (size − offset), last_read_at, last_read_age_ms, lines, refused, duplicates,
oversized, resets}`; a cell's source adds `cell {ticket_id, folder, lifecycle_log, cell_json, first_seen_ms}`: whether
the ticket's folder under `.factory/worktrees/` is there and holds its lifecycle log and `cell.json` (a folder with
`cell.json` and no lifecycle log is a ticket whose stations wrote no record: the lifecycle helper could not be loaded,
or none has recorded yet), and when the observer first saw the folder. `size` is the file's size at its last read; `size`, `lag_bytes` and
`last_read_at` are null for a source that is missing or refused, or not read yet. A busy tick
(more than 20,000 events waiting) leaves some sources for the next one, so a source's
`last_read_at` can be older than the last tick; so can a cold source's (polled every 2 s, [Latency](#latency)).

### Late and backfill

`late: true` means an event was read live and delivered after the observer had already delivered
an event that sorts after it in history order. Events are held only as long as needed (the
**adaptive settle**, contract 6.5): an event is committed as soon as every tailed source that has a
file has been read through past its time (less 10 ms); the 1.5 s window bounds the hold when a source
is behind (a backlog over a tick's 5,000-event budget) or cannot be read. A cold source ([Latency](#latency)) holds
nothing back, so its first line after a quiet spell can be committed after a hot source's later event and be marked late.
History that was on disk before the observer
started (or before an index rebuild), and anything derived from it, is **backfill**: delivered in
read order while `catching_up` is true, never late, with `provenance: {basis: [], rule:
"backfill", files: []}` (or its own provenance if it is reconstructed). A file that appears while
the observer runs is live from its first line, also when it was absent at the first poll (D16).
`health.ingest.late` and `.backfill` count both.

### Latency

Append to SSE receipt, measured by appending lifecycle lines and reading `/stream` (the M6.2 acceptance measured
append to paint at median 1,673 ms, p95 2,333 ms, nearly all of it the fixed 1.5 s window):

| Load (default poll rates: 150 ms while anything changes, doubling to 500 ms) | Median | p95 | Before (fixed 1.5 s) |
|---|---|---|---|
| busy: 4 cells, a line every 0.3–1.1 s each, 40 s (two runs) | 123–132 ms | 301–357 ms | 1,666 / 1,749 ms |
| a quiet Factory waking up: one line every 3 s (14 lines per run) | 136–297 ms | 484–511 ms | 2,090 / 2,503 ms |

**Polling tiers (R3 of the M6.2 re-check).** A source is **hot** while it is new, while its execution is running (and
so is that execution's cell), and for 2 minutes after this observer last saw it change (a live line, a rewrite, a new
`cell.json`; when the catch-up ends, a file written in the last 2 minutes counts); a hot source is polled every tick
(150 ms while anything changes, doubling to 500 ms). Every other source is **cold**: polled once every 2 s, spread over
the ticks, one `lstat` of its log (a cold cell's `cell.json` every fourth cold poll), and it does not hold back the
adaptive settle. The folders that hold sources (`worktrees/`, `local/executions/`, `archive/`) are listed again only
when their own time changes (and at least every 10 s); an idle tick allocates nothing per source. Cost and price, on
the same machine:

| Measure | Before | Now |
|---|---|---|
| busy: 4 cells, a line every 0.3–1.1 s each, 40 s | 127 ms / 297 ms (median / p95) | 128 ms / 302 ms |
| one line every 3 s on one cell | 271 ms / 444 ms | 319 ms / 498 ms |
| a hot cell (a line every 0.7 s) while 12 quiet cells wake | 193 ms / 433 ms | 227 ms / 477 ms |
| **the first line on a cell quiet for 2 minutes or more** | 290 ms / 510 ms, never late | **905 ms / 1,960 ms; 9 of 12 marked `late`** |
| idle CPU, 1,263 cells and 230,853 events, no client (steady, 60 s, `ps` CPU time) | 25–36 % of a core | **0.95–1.27 %** |

So a cell that wakes after a quiet spell can have its first line arrive up to 2 s after it was written and be marked
`late: true` (an event of a hot source sorting after it was committed first); every following line is hot. A 1 s cold
interval gave 1.48 % idle and 778 / 1,225 ms for that first line. `heartbeat.at_ms` and `watermark_ms` on the stream,
and `health.ingest.delivery`, show the live edge and the holds.

### Memory and the index

Reading a 230,853-event history (100 MB of sources, 1,261 cells) from a clean copy, measured with `/usr/bin/time -l`
(maximum resident set size) and catch-up as the first `health` with `catching_up: false`, lag 0 and the head unchanged
for 2 s: **catch-up 16.5–18.7 s, peak RSS 260–281 MiB** (before this round, on the same machine: 29.6–36.4 s and
300–331 MiB; the M6.2 re-check measured 35.2 s and 257 MiB), index on disk 233 MiB. The catch-up had slowed because the
live heap sat at the soft memory limit, so the collector ran hundreds of times a second (and, after catch-up, three times
per idle tick: R3). Now the store keeps the served envelope of only the newest 16,384 events of its 50,000-event memory
window; the older ones keep their index fields and where their line is in a segment, and are read back (one positioned
read, then expanded) when asked for, byte for byte what was served when they were new. That took 98 MB of a 176 MB live
heap down to about 30 MB. Also bounded by: a tick reads at most 5,000 events (and the next follows at once while a
backlog remains); projection checkpoints share every cell, slice and execution that did not change (32 kept); the
saved projection is written at most every 15 s; the segments hold each event in a compact form (the envelope without
nulls, empties and zeros; `data` exact), expanded when read; the Go runtime has a soft memory limit
(`GOMEMLIMIT` overrides it and turns the adaptation below off).

The soft limit adapts to the history (M6.5). A fixed limit is a cliff: when the live heap nears it the collector runs
continuously (at the former 208 MB a 250,000-event project with the analytics caches held 190–226 MB live and idled at
a quarter of a core, 6 ms of CPU per appended event, restart 12.5 s). The limit starts at 320 MB; after the first full
catch-up, and then at most once a minute, it becomes 1.6 × the live heap after the last collection, never below
320 MB and never above 2 GB, and it is changed only when that differs by more than 10 %. Each change is logged in one
line (`memory limit 320 MB -> 480 MB (live heap 300 MB)`). Before the catch-up it is only checked once a second
whether the catch-up is done; after it, one timer a minute: nothing proportional to the history runs while idle.

### Timeline routes: costs measured so far

Spans, concurrency and marks are derived from the projection (format 3), never under its lock: a request takes a
snapshot of the projection under the lock (the checkpoint encoding of what changed since the last one: 3.6 ms on a
250,000-event history), and the copy is decoded (entities that did not change are reused: 19 ms), its spans built (4 ms)
and its marks built on first use, all without the lock; replies are encoded without it too. One build runs at a time and
concurrent requests share it; while events keep arriving a timeline is served for up to a second (its `cursor` says the
position it was built at). Measured with `MACH_OBSERVER_LOAD=250000 go test ./cmd/mach-observer -run TestTimelineUnderLoad
-v` (4,000 events appended per second): with one client polling every 500 ms, `/spans` and `/marks` p95 10 ms (13 ms
when they were built under the lock) and the projection kept up (3,914 events per second, 3,923 with no client); four
clients asking back to back were answered 4,246 times a second (1,276 before), `/spans` p95 2 ms (7 ms), the projection
then applying 3,438 events per second (3,724 before).

A long log at start (a first run over an existing index, or a saved projection discarded because its format changed) is
replayed in the background, 1,000 events at a time with the lock released between batches: `/health` says
`projection.state: "rebuilding"`, the Timeline routes answer from the projection as far as it has got (`projection:
"rebuilding"`, `complete: false`), and the state becomes `current` when it reaches the log's head. The oldest `/history` page (read from the segments on disk, through the per-minute chunk
index) took 30 ms; the order index and the per-ticket and per-execution minutes added 2.1 MiB to the index. A visit closed
by inference adds nothing to the state: its bound is read from the execution's recorded end or the next entry of the
same station when the spans are built.

### `factory/status`

Exact shape (values from a supervised project whose supervisor's lease has expired):

```json
{"ok": true, "data": {
  "factory_present": true,
  "summary": {"enabled": true, "paused": false, "mode": "supervised", "autonomy": "supervised", "policy_usable": true,
              "note": "a reading of the machine-local policy; MACH decides whether execution is authorized"},
  "supervisor": {"lease_present": true, "heartbeat_fresh": false, "heartbeat_age_seconds": 44256.14, "lease_expired": true},
  "recorded_mode": {"state": "unknown", "scheduler_state": "", "autonomy": "", "since": null, "last_decision": null, "limits": null,
                    "allow_merge": null, "persistent": null, "paused_reason": "", "dispatched": [], "started": [], "held": []},
  "read_at": "2026-11-12T22:17:26.140372Z",
  "report": {
    "project": {"folder": "p"},
    "factory_present": true,
    "policy": {"present": true, "usable": true, "enabled": true, "paused": false, "autonomy": "supervised", "allow_merge": false,
               "persistent": false, "enabled_at": "2026-11-12T09:00:00Z", "effective": "supervised",
               "note": "A summary read from the file. Whether execution is authorized is decided by MACH's run skill, not by the observer."},
    "lease": {"present": true, "runner_id": "R-1", "started_at": "2026-11-12T09:00:00Z", "heartbeat_at": "2026-11-12T09:59:50Z",
              "expires_at": "2026-11-12T10:01:00Z", "heartbeat_age_seconds": 44256.14, "expired": true, "same_host": false, "live": false},
    "counts": {"cells": 0, "cells_with_lifecycle": 0, "executions": 0, "archives": 0, "runs_log": false, "ledger": false, "events_log_bytes": 293},
    "read_at": "2026-11-12T22:17:26Z"},
  "freshness": {
    "observer_time": "2026-11-12T22:17:26.140372Z", "head": "75d7cc649aa0a9d4.1", "floor": "75d7cc649aa0a9d4.0",
    "ingest": {"last_tick_at": "2026-11-12T22:17:25.951Z", "last_tick_age_ms": 189, "stale": false, "stale_after_ms": 5000,
               "watermark_ms": 1794521844451, "catching_up": false},
    "projection": {"cursor": "75d7cc649aa0a9d4.1", "lag_events": 0, "partial": ""},
    "sources": [
      {"key": "ledger", "path": ".factory/intake/events.jsonl", "state": "live", "offset": 293, "size": 293, "lag_bytes": 0,
       "last_read_at": "2026-11-12T22:17:25.951Z", "last_read_age_ms": 189, "lines": 1, "refused": 0, "duplicates": 0, "oversized": 0, "resets": 0},
      {"key": "runs", "path": ".factory/archive/runs.jsonl", "state": "idle", "offset": 0, "size": null, "lag_bytes": null,
       "last_read_at": null, "last_read_age_ms": null, "lines": 0, "refused": 0, "duplicates": 0, "oversized": 0, "resets": 0}]}}}
```

The lease is under `report.lease` (and its age also as `supervisor.heartbeat_age_seconds`); there
is no top-level `lease`. `report.policy` omits `reason` when the policy is usable and never carries
`enabled_by`, the machine, tools or paths; `report.lease` never carries the host or PID. A project
with no `.factory/` answers `factory_present: false` and the same keys.

`running` (M23), from `mach factory status --json`, or `null` when `mach` was not found or has not answered:
`{"known": true, "running": true, "lifetime": "session" | "background" | null, "since": "<time>" | null, "executions": 2 | null, "mode": "supervised" | null, "read_at": "<time>"}`.
Every field is read defensively (`internal/act/status.go`): one missing or not of a known value is `null`. The supervisor's pid is never passed on.

## Decisions and the stop

| Route | Runs | Reply |
|---|---|---|
| `GET needs` | `<mach> decide --json --project=<root>` | as `needs` [above](#api-apiv1) |
| `POST needs/{ticket}/{option}` | `<mach> decide do <ticket> <option> [--by=…] [--reason=…] [--adr=…]… [--test-cmd=…] [--answers-file=…] [--guidance=…] [--check=…]… --via=floor --json --project=<root>` | `{ticket_id, option, done, in_conversation, now, command, why, note, supervisor, why_not, unparked, warnings, already_decided, decided_at, took_over}`; the person's name is never sent back (mach's sentences say "your" in its place) |
| `POST factory/stop` | `<mach> factory stop --json --project=<root>` | `{stopped, supervisor_stopped, note}` (counts and mach's sentence only) |
| `POST host/stop` | nothing: the observer itself stops, as on SIGTERM, once the reply is sent | `202 {stopping: true}`; `503 unavailable` when this observer cannot stop itself from the page |

A write needs everything a read does, plus `Origin: http://<the Host>` and `X-MACH-CSRF` with this
session's token (403), `Content-Type: application/json` (415) and a body of at most 256 KB (413). A
decision's body is `{"by", "reason", "adrs", "test_cmd", "answers": [{"n", "answer"} | {"n", "leave_open": true}]}`,
every field optional, unknown fields refused (400). The ticket must be a ticket ID, the option one
of `approve`, `send-back`, `merge`, `accept`, `exception`, `replan`, `set-test-command`, `retry`,
`run`, `revise`, `answers`, `take-over`, `carry-on`, `resolve-main`, `answer`, `ask`, `retry-merge`,
`after-release`, `send-to-builder`, `verify-again`, `park`, `unpark`, or another the last `needs` list
offered for that ticket with `do: true` (`wait`). Abandon is never offered to a person, so the Floor
never sends it. Names at most 120 characters on one line, reasons and answers at most
4,000, no control characters (400). Whether the option is on offer now, and which inputs it needs,
`mach` decides.

How each run of `mach` is read (`internal/act` mapResult): exit 0 is done, its answer a JSON object;
exit 1 is refused, `{"refused": {"code", "message", "next"}}` on stdout, which comes back as
`409 refused` with mach's message and what to do next, as written; exit 2 is a command line mach did
not understand (`mach: <message>` on stderr), `400 invalid`; exit 3 is a fault of mach itself,
`{"fault": {"message"}}`, `502 unavailable` saying `/mach report` offers it. `decide do` may exit 0
with `done: false` and record nothing: `busy` (another decision on the project holds its lock: the
reply is `409 conflict` and the page sends the same decision again), `already_decided` (someone's
decision came first; `now` says what), `in_conversation` (the option needs Claude Code; `command`
says what to run), or a person's own resolution that did not pass its check (`now` says why). These
are answers, not refusals. A second decision or stop while one runs here is `409 conflict`. Answers
go to `mach` in a private file in this folder (`answers-<random>.json`, mode 0600), removed once it
has run.

`internal/act` finds `mach` as `--mach` names it, else at `<project>/.factory/bin/mach`, else beside
this program, else (in MACH's repository) `apps/mach/bin/mach` above it; never an interpreter, never
on `PATH`. Each run: its own process group, killed whole on its
time limit (90 s for reads, 3 min for a decision, 20 min for `approve`, `merge`, `retry-merge` and
`set-test-command`, which can run the project's tests, 2 min for the stop), stdout
capped at 4 MB and stderr at 64 KB, no stdin, the project as its folder, and the environment
without `GIT_*` and `MACH_EXECUTION_ID`. A decision that has started runs to its end even if the
browser goes away.

### Artifact content

- **Roots:** a cell's `evidence/` (and `evidence/previous-N/`): `results.json`, `summary.json`,
  `findings.md`, and the evidence files `results.json` names (never one whose name is itself credential-shaped,
  such as `sk-ant-....txt`, or holds an e-mail address: it is not catalogued, so it appears in no reply and is
  scrubbed inside a served `results.json`); `review/round-N/findings.md` and
  `decision.json`; the same members of `.factory/archive/<ticket>.tar.gz` once the cell folder is
  gone. Never `repo/`, `.factory/local/`, an execution stream, `packet.json`, `diff.patch`,
  `test-suite.log` or `contract-check.log`.
- **No archive kept:** cleanup keeps a ticket's archive only as `cleanup.archive` says (by default, only
  for a ticket a person decided something on). Once the cell folder is gone and the ticket's latest run
  record names no archive (`"archive": null`), or names one that is not in `.factory/archive/`,
  `cells/{ticket}/evidence` answers 200 with no artifacts and `not_kept`: `{reason, setting, chosen_by,
  published, raised_to_person, archive, outcome}`. `reason` is the run record's `archive_kept.reason`
  (MACH's own sentence; one that holds a control character or a path outside the project is not served),
  else "The evidence files were not kept after cleanup (cleanup.archive)."; for an archive named but
  gone it says so and `archive` names it. `setting` is `none`, `raised` or `all`, `chosen_by` is
  `setting` or `flag`, each null when the record does not say; `raised_to_person` keeps only the codes'
  form (lower-case words and hyphens). `not_kept` is null wherever the files are there, and for a
  ticket with no run record. The lanes of such a build (`cells/{ticket}`, `lanes`) are served with
  `state: "not-kept"`, `source: "none"`, the same `not_kept`, and `build_json.why` holding the reason.
- **By id:** the client sends a catalog id (`a` + 24 hex, specific to this project, path and
  content); no route takes a path. Unknown ids are 404.
- **Guards:** every path is resolved under an `os.Root` at the project folder; no component may be a
  link; the file must be regular with one link (no hard links); opened `O_NOFOLLOW|O_NONBLOCK`; the
  path is re-checked after the open and must still name the opened file; the bytes served are the
  bytes hashed, and must equal the catalog's sha256 (409 `changed` otherwise). An archive that holds one
  member name twice is listed with `content_access: "none"` and says so (409 `duplicate`); a file over 64 MiB is
  listed, not hashed, and says it is too large (413 `too-large`).
- **Types, by sniffing:** text (served by default as `text/plain; charset=utf-8`, cut to 256 KiB with
  `X-MACH-Truncated`; extensions `.txt`, `.md`, `.json`, `.log`, `.out`, `.cast`, `.csv`, `.yaml`, `.yml`, `.diff`,
  `.patch`, `.http` (an API ticket's request/response dump) and none), PNG, JPEG, GIF, WebP, WebM, MP4.
- **MACH's JSON records are redacted by kind** (`redact.ScrubRecord`): `decision.json`, votes, `results.json`,
  `summary.json`, `build-report.json`, `cell.json`, run records. Every person-bearing field (`by`, `recorded_by`,
  `approved_by`, `enabled_by`, `author`, `committer`, names and e-mails, a vote's `reviewer` unless it is a seat, and
  every person field of a `human_approval` or `approval` object) becomes `"a person"`, unless it holds a role MACH
  wrote (R2): a role word, or a phrase whose first word after "a", "an" or "the" is a role (`agent`, `line`,
  `supervisor`, `engineer`, `reviewer`, `person`, ...) with no capitalised word after it and no known name in it, such
  as the review station's `"recorded_by": "an agent, on the person's instruction in conversation"`, which is kept so an agent's
  act is not credited to a person. Role phrases are never learned as names. Known keys are scrubbed as
  text; an unknown key keeps its value only if the scrubber would leave it untouched (else `"[withheld]"`); key order
  is kept; `X-MACH-Redacted` counts all of it. A record that is not JSON, and any other file, is scrubbed as text.
- **Text is scrubbed** by the one text scrubber the event path uses (`redact.ScrubDocument`, the same
  patterns as every event field), which also keeps the relative names of the catalog's artifacts (D25:
  `review/round-3/findings.md` is no longer taken for an opaque token): credential-shaped text, long opaque or long hex runs, e-mail
  addresses, absolute and home paths (the project root becomes relative), control and
  bidirectional characters; `X-MACH-Redacted: <n>` counts the replacements. In a served JSON record
  the hex values under the keys the catalog knows to hold hashes (`sha256`, `head`, `since_commit`,
  `commit`) are kept; any other long hex run is scrubbed, because a hex key looks exactly like a
  digest. The adversarial redaction test (`TestRedactionCoverage`) reads its corpus back through
  this path with zero leaks. The extension's class must match the contents (415 otherwise); HTML, SVG and
  binaries are refused. Caps: text 16 MiB read, images 16 MiB, video 64 MiB (413).
- **Free text is labelled, not withheld (R1, the product owner's decision).** A served text that holds prose the
  observer cannot check for names that no record gives says so. On the catalog entry (`artifacts`, `artifacts/{id}`,
  `cells/{ticket}/evidence`): `"free_text": true` and `"free_text_note": "free text, not checked for names"` (else
  `false` and `null`; always `false` for media and for content that is not served). On the content reply: the header
  `X-MACH-Free-Text: unchecked-for-names` (absent otherwise), next to `X-MACH-Redacted`. Free text: any text that is not
  a MACH record of a known kind (`findings.md`, transcripts, logs, unknown JSON), and a record any of whose values is
  a string of more than one word outside its person fields and `command` (a verifier's `note`, a finding's `title` and
  `detail`, an approval note). A record of identifiers, numbers, times, hashes and paths only is not labelled.
- **Files named for credentials are metadata only:** a catalogued file whose name says it holds credentials
  (`credentials.txt`, `secrets.json`, `id_rsa`, a name with `token`, `secret`, `passw`, `apikey`, `private_key`,
  `.env...`) is listed with `content_access: "none"` and its content is refused (403 `credential-name`), whatever the
  scrubber would make of it. An ordinary file whose name merely contains such a word (`AC-03-token-refresh.txt`) is
  refused too; open it on disk.
- **Images and video only when the project opts in:** `.factory/config.json`
  `{"floor": {"evidence_media": true}}` (tracked; read only; off by default, 403 `media-disabled`).
- **Headers:** `Content-Security-Policy: default-src 'none'; img-src 'self'; media-src 'self';
  sandbox`, `X-Content-Type-Options: nosniff`, `Cross-Origin-Resource-Policy: same-origin`,
  `Content-Disposition: inline` (`?download=1` for `attachment`), `X-MACH-Evidence-Match: match`,
  range requests for media. At most 4 content reads at once (503).

## People

People are shown by role. A record's person fields are served as a role, and a name the observer knows is replaced
wherever it appears; a name it does not know, written only in free text, is served as written (below). Besides the
per-field rules above, the observer keeps a per-project deny-list of the names and e-mail addresses MACH's own files give for people: approvals in review
decisions, the intake log's `by` and `approval.actor`, `runner.json`'s `enabled_by`, the person fields of a cell's
records, and the project's git identities (`[user]` in `.git/config`, the name and e-mail of each entry of
`.git/logs/HEAD` and of each worktree's reflog, read as files; git is never run). Role words MACH writes (`engineer`,
`supervisor`, seat names, and role phrases such as "an agent, on the person's instruction in conversation") are never
taken for names. Every name is replaced by `"a person"`, case-insensitively and as a whole word, in every event string
before it is stored, in every served document, and, as the last filter, in every API reply body. One value is let through that last filter, and only after it has run over the rest of the reply: the name MACH recorded for the person who approved or sent back a change, at `cells/{ticket}` `approvers[].by` (the owner's decision of 2026-11-29; `display_policy.named`; `TestPeopleNeverReachTheBrowser` fails on that name anywhere else). Words the replies
are made of (an e-mail's local part `data`, a git name `Stage`: JSON keys, the event allowlist's keys and the codes
the observer writes) are never learned as names, and the last filter never rewrites a JSON key, so a learned name
cannot change a reply's shape (M6.6; `server.TestLearnedNameNeverRewritesKeys`).

What is guaranteed and what is not (a known limit, decided by the product owner: label, do not withhold):

- **Guaranteed:** a name or e-mail address that MACH's records or the project's git identities give is never served,
  in any event, document or reply, once the observer has read that record (the deny-list only grows; it is read before
  a cell's new lines are normalised). E-mail addresses are scrubbed wherever they appear, known or not.
- **Not guaranteed:** a name that appears **only in free text** and in no record or identity is not recognised and is
  served as written. Free text is not only artifact content: a review finding's title, a workflow agent's label and
  phase, a workflow's phase titles, a refused intake's problems, a blocked dependency's reasons, a human-required or
  pause reason, a scheduler's hold, an authorization or supersede note, and a run's `waiting_for` are prose too, in
  events, the stream, history, the snapshot and the projection routes (`cells`, `visits`, `runs`, analytics groups by
  `phase`). Every such artifact is labelled (`free_text`, `X-MACH-Free-Text`, [Artifact content](#artifact-content));
  every such event field is listed in `session.display_policy.free_text.event_fields`
  (`redact.FreeTextFields`, held to the allowlist and to the normalisers' prose call sites, `redact.Scrub` ones
  included, by `redact.TestFreeTextFieldsExistInTheAllowlist` and `TestEveryProseCallSiteIsDeclared`), and every
  place a reply serves a copy of one (a cell's findings and waiting reasons, a slice's title and reasons, the project
  and factory holds and pause reason, a run's refused tools, agents' labels and phases, spans' labels and reasons,
  analytics `phase` groups, the snapshot) in `display_policy.free_text.projection_fields` (`redact.ProjectionFields`;
  `server.TestSessionDeclaresProjectionFreeText` fills every declared field with a marker and fails on prose at a path
  not listed). Once a record names that
  person, later replies scrub it, but what was already served is not recalled, and the stored index may hold it until
  a rebuild.
- **Also not covered:** a known name written another way (hyphenated or joined in a file name,
  `zelda-quinnfarrow-login.txt`; initials; a nickname; a misspelling; a name split across two lines of a document); a
  person's handle or user name in prose (`@zq`) unless a record gives it; a person described without a name (a role,
  a team, a time zone); anything shown in a screenshot or recording (media is never examined; it is off by default);
  names in the project's own source, which the observer never serves. Redaction of secrets is pattern-based: a secret
  that does not look like one (a short password in prose, "password hunter2") is not recognised in served text. The
  observer makes no claim that free text is free of personal names or sensitive prose; it labels it.

## Stream records by shape

The execution-stream parser is not pinned to a Claude Code version (M6.2 D1). Each record is accepted or refused on
its own shape (the type of every field the parser reads); a refused record yields a `history.gap` with
`reason: unexpected-shape` and nothing else. Each stream's runtime is `proven` (2.1.322 and 2.1.323, the fixtures'
versions), `compatible-unproven`, `incompatible` (records refused: counted) or `unknown`, on each stream event
(`origin.runtime_state`), each stream source's `runtime` in freshness, `health.ingest.runtime` and
`session.capabilities.stream_observations`. Details: `docs/mach-next/M6_1_STREAM_COMPATIBILITY.md` section 8.

## What it never does

Each line is held by the tests named after it (`cmd/mach-observer` unless another package is given).

| Never | Proved by |
|---|---|
| Writes outside `.factory/local/observer/` with no decision made, or anything at all in a project that had no `.factory/` when it started | `TestIndexFolderLinkIsRefused` and `store.TestOpenRefusesALinkedFolder` (an index folder that is a link is refused before anything is written, and the store's files are opened without following links), `TestNothingChangesOverAFactoryTreeWithNoDecision` (every path's type, mode, size, mtime and contents hashed before and after a full run, every endpoint, "Needs you" and the running Factory read through the project's `mach`, a stream and a restart), `TestNoFactoryMeansNoWrites`, `TestNoGitRepositoryAndAFactoryThatAppearsLater`, `TestKilledMidReadLeavesTheFactoryAlone`, and `TestSourceBoundary` (file-system writes only in `internal/store`, `internal/lock`, `internal/project/persist.go`, `internal/act/answers.go` (the answers file, in this folder) and `main.go`; the files that open MACH's read read-only). A decision is recorded by MACH's stations, under their own locks, never by the observer |
| Runs anything but MACH's program `mach`, or any command of it but four | `TestSourceBoundary`: `os/exec` only in `internal/act`; no `plugin`, `unsafe`, `os.StartProcess`, `os.FindProcess`, `syscall.Exec`/`ForkExec`; `syscall.Kill` with a signal only in `internal/act/exec_unix.go` (its own process group, on a time limit), elsewhere only `kill(pid, 0)`; `internal/act` names no script or interpreter, its argument vectors are built from `decide`, `do`, `--json`, `factory`, `status`, `stop`, `--via=floor` and `--name=value` only; no file names `factory enable`, `factory start` or `--persistent`, and `internal/act` no word such as `dispatch`, `pull`, `enable`, `start`, `resume` or `pause`. `act.TestFixedVectors` (each vector exactly, values as `--name=value`, in the project, without `GIT_*` or `MACH_EXECUTION_ID`), `act.TestResultsMapped` (each exit of mach read as it is meant), `act.TestNotDoneIsAnAnswer`, `act.TestLocate`, `act.TestTimeoutKillsTheGroup`, `act.TestOneDecisionAtATime`, `act.TestDecisionChecks` |
| Connects out | `TestSourceBoundary`: no `net.Dial*`, `net.Dialer`, resolver lookups, `tls.Dial`, `http.Client`, `http.Get`/`Post`/`Head`, `http.NewRequest`, default client or transport; `security.TestListenRefusesEverythingButLoopback` (it listens on `127.0.0.1` only, refusing every other address including the machine's real interfaces) |
| Takes or holds a lock on a MACH file, or holds one open between polls | `TestNoLockOnMACHFiles` (while it runs, every MACH file, `.factory/intake/lock` included, can be locked exclusively by someone else; its own lock file, the control, cannot), `TestNothingHeldOpenBetweenPolls` (its open files sampled every 20 ms: no MACH file stays open), `TestSourceBoundary` (`syscall.Flock` only in `internal/lock`) |
| Has a route that changes anything but a person's decision and the stop | `server.TestEveryOtherMethodIsRefused` (POST on every other route, and every other method anywhere: 405; the write routes answer POST only), `server.TestWritesNeedTheSessionOriginAndCSRF` (no cookie, a forged one, no or another Origin, another site or host, no, a guessed or another session's CSRF token, a token in the query, a form or text body, a body too large: refused, and `mach` never runs), `server.TestDecisionBodyAndReply` (the body checked before `mach`; the name never sent back) |
| Offers a Factory capability that starts work | `server.TestSessionCapabilities` (`decisions` and `stop` only, true only with `mach`; `execution: false`; no `read_only`; no capability that dispatches, enables, starts, pauses or resumes); `runner.json` and `supervisor.json` are read and summarised, never written (`TestNothingChangesOverAFactoryTreeWithNoDecision`) |
| Forwards a secret of a recognised shape, a path outside the project, a tool's input or output, or a person's name that a record or git identity gives (a name only in free text is labelled, not withheld: [People](#people)) | `ingest.TestRedactionCoverage` (an adversarial corpus planted in every source and in served evidence: zero leaks in stored events, the index on disk and served content), `TestPeopleNeverReachTheBrowser` (14 names and e-mails planted in a decision's approval, findings, results, a vote, a build report, the intake log, `runner.json`, `.git/config`, a reflog and a run record: zero in events, history, snapshot, cells, runs, series, the artifact catalog and every served content, the stream, and the index on disk), `redact.TestScrubRecordByKind`, `ingest.Fuzz*` (any line: no panic, schema-valid output, no planted secret, the next line still read) |

## Times and the access log

- **Implausible times are no times** (M6.6): a source time before 2000, or more than a day after the poll that read
  its line, is a wrong clock or a hand-edited line. A stream or intake record keeps no own time (it is placed as a
  record without one, and `time.occurred_at` is listed in `unknown`); a lifecycle line, whose time every visit duration
  depends on, becomes an `unparsable-line` gap. Nothing is ordered by such a value (`normalize.TestImplausibleTimestampsHaveNoOwnTime`).
- **The access log** (stderr) writes one line per request: method, the escaped path Go-quoted and cut to 200 bytes,
  status and time. Never the query (the start token travels there) and never a header; a path cannot forge a line or
  send terminal control characters (`server.TestAccessLogQuotesThePath`).

## Tests

    go vet ./...
    go test ./...          # about 20 s
    go test -race ./...    # about 1.5 min; time limits scale by testkit.RaceFactor under -race
    go test ./internal/ingest -run '^$' -fuzz FuzzLifecycleLine -fuzztime 20s   # also FuzzIntakeLine, FuzzStreamRecord

`TestLargeVolume` ingests about 260,000 events normally and a tenth of that under `-short` or
`-race`.
