# Who calls the Factory, and what each caller must call and read now

Step 5 of `docs/mach-next/M50_ONE_PROGRAM.md` rewrites every caller of the Factory's Python (`skills/run/scripts/*.py`,
`run.py` the hub) to call the one program instead. This is the table it works from: one section per caller, one row
per command line, with the `mach` line checked against the command's `Name`, `Args` and `Flags` in the Go code, and
every field the caller reads checked against the Go answer's `json` tags (or map keys where the answer is a map).

No earlier join kept such a table (no `CALLERS` file, no "old call" table in `docs/` or `apps/mach`, and none in the
commit messages of the five Factory parts), so this is the first.

## How to read the rows

- `RUN` is today's `python3 "${CLAUDE_SKILL_DIR}/scripts/run.py"`. `mach` is the project's own program, called by
  its absolute path: `"<project>/.factory/bin/mach"`.
- **The command words come first.** `mach --project X decide` is not understood (exit 2, the tree's help): the tree is
  walked from the first argument. Write `mach decide --json --project X`. Flags and arguments after the command words
  mix in any order (`flag` package, `--name value` or `--name=value`). `--json` and `--project` exist on every command.
- **`--json` wherever a field is read.** 0.38.1 printed JSON for most commands whatever the flags; `mach` prints words
  to a person for any answer that has words, and JSON only with `--json`. A row with fields to read has `--json`; a row
  marked "words" shows what `mach` prints as it is.
- **A flag that took several values takes one now.** 0.38.1 had `nargs="+"` on `--running`, `--from`, `--decline`,
  `--adr`, `--check` and `--cases`. In Go each is repeatable: `--running A --running B`. `--running A B` makes `B` a
  ticket to schedule.
- Fields column: the fields the caller reads, all present in the Go answer unless marked. **MISSING**: the Go answer
  does not have it. **RENAMED**: present under another name. **REFUSED**: the case is now a refusal, so the field is
  read from `refused` (see "Done, refused, usage and fault").

## 1. skills/run/SKILL.md

| # | Line | Today | New | Fields read | Notes |
|---|---|---|---|---|---|
| 1 | 6-7 | `allowed-tools: Bash(python3 "${CLAUDE_SKILL_DIR}/scripts/app.py" *)` | `Bash(<project>/.factory/bin/mach app *)` and `... mach floor *` | | Frontmatter grant for the first line below. |
| 2 | 14 | `python3 .../app.py for-skill run <<stdin` | `mach app for-skill run <<stdin` | words: the lines between `MACH-ANSWER-BEGIN` and `MACH-ANSWER-END` | `NoProject`; never fails, prints nothing for anything but an app's own words. No `--json`. |
| 3 | 76 | `python3 .../app.py` (open Product Studio) | `mach app` (or `mach app studio`) | words (`in_words`) | 0.38.1 exit 1 when the app did not run; now exit 0 with `problem` set and `running` absent. |
| 4 | 80 | `RUN where` | `mach where --json` | whole answer: `project`, `mach`, `holder`, `is_mach_project` | **RENAMED**: `run_script` and `python` are gone; `mach` is the program's path. `NoProject`. |
| 5 | 82, 86, 89, 102 | `RUN next <ticket>` | `mach next <ticket> --json` | `digest.{where, needs_person, time_and_cost, adrs, rules_changed, faults}`, `action`, `reason`, `stage`, `stop`, `needs`, `prompt`, `agent_type`, `model`, `model_asked`, `model_why`, `model_tier`, `interactive`, `warnings`, `ticket_id`, `resolved_from` | Stop facts read per `needs`: `other_claim`, `taken_over.at`, `parked`, `waits_for`, `files`, `missing_topics`, `adrs`, `findings`. All present. |
| 6 | 102 | `RUN next <ticket> --headless` | `mach next <ticket> --headless --json` | as row 5 | |
| 7 | 103 | `RUN next <ticket> --holder new` / `--holder <H>` | `mach next <ticket> --holder new --json` | as row 5, and `holder` | A bad holder is now usage (exit 2), was refused (1). |
| 8 | 104-105 | `RUN next <ticket> --by-person` | `mach next <ticket> --by-person --json` | as row 5, `warnings` first | Refused `person-only` inside a supervised execution (was `refused:` on stderr). |
| 9 | 114 | (the plan step of `RUN next`) | (same call) | `engineer.{agent_type, brief, plan_template, cell_script}` | **RENAMED**: `engineer.cell_script` is now `engineer.command` (`mach intent ...`: there is no `cell.py`). |
| 10 | 190 | `RUN next <number>` (resolve a bare number) | `mach next <number> --json` | `ticket_id`, `resolved_from` | Several matches: refused `ticket-ambiguous`; none: `ticket-unknown`. |
| 11 | 458 | `RUN next <ticket> --headless` (notify on a stop) | `mach next <ticket> --headless --json` | | Sends the wait message itself, as before. |
| 12 | 94 | `RUN model-used --asked <m> --used <m> --why "<w>" --ticket <t> [--tier <t>]` | `mach model-used --asked <m> --used <m> --why "<w>" --ticket <t> [--tier <t>] --json` | `said` | Also `recorded`, `remembered_until`. |
| 13 | 95 | `RUN interrupted <ticket> --step <a> --why <code>` | `mach interrupted <ticket> --step <a> --why <code> --json` | `retry`, `stopped`, `said` | Missing `--step`/`--why`: usage (2), was refused (1). |
| 14 | 95 | `RUN interrupted <ticket> --wait` | `mach interrupted <ticket> --wait --json` | `ready` | Waits at most 110 s per call, as before. |
| 15 | 119 | `RUN review-start <ticket>` | `mach review-start <ticket> --json` | `seats[].{role, agent_type, model, prompt, model_asked, model_why}` | |
| 16 | 119 | `RUN review-tally <ticket>` | `mach review-tally <ticket> --json` | `outcome` (the review station's `Tallied`) | 0.38.1 exited 0 whenever review.py printed anything; now the review station's own exit code comes through. |
| 17 | 128 | `RUN lanes-start <ticket> --holder <H>` | `mach lanes-start <ticket> --holder <H> --json` | `status`, `then`, `reason`, `next`, `needs`, `waiting`, `warnings`, `lanes[].{lane, tasks, agent_type, model, prompt, done, model_asked, model_why}` | REFUSED/WAIT stay statuses in the answer, exit 0, as before. |
| 18 | 130 | `RUN lanes-join <ticket> --holder <H>` | `mach lanes-join <ticket> --holder <H> --json` | `status`, `then`, `reason`, `next`, `files_set_aside[].{ref, bring_back}`, `set_aside[].kept_as`, `fix_task` | |
| 19 | 132 | `RUN lanes-hand-back <ticket> --lane <L> --reason "<why>" --holder <H>` | `mach lanes-hand-back <ticket> --lane <L> --reason "<why>" --holder <H> --json` | `status`, `then`, `reason`, `next` | |
| 20 | 121, 167 | `RUN status` | `mach status --json` | `digest.{where, needs_person, time_and_cost, lanes_waiting, adr_baseline, models, faults}`, `runs_here.in_words`, `tickets[].{ticket_id, stage, action, needs, reason, claim, parked, parked_words, time, lanes_waiting, adrs, rules_changed}`, `observe_due`, `factory_tuning_ready`, `control_bands`, `parked` | |
| 21 | 151, 192, 310 | `RUN decide --json <ticket>` | `mach decide <ticket> --json` | `situation.stopped`, `situation.summary`, `options[].{key, do}`, `already_decided` | Refused `unattended` inside a supervised execution. |
| 22 | 167, 304 | `RUN decide --json [<ticket>...] [--holder <H>]` | `mach decide [<ticket>...] --json [--holder <H>]` | `nothing_waiting`, `not_waiting[].answer`, `parked`, `at_work`, `waiting_for_dependency`, `order`, `tickets[].{warnings, situation, data_fields, show_first, options, recommendation.{why, basis}, questions}`; `situation.{summary, stage, risk, round.text, causes, stopped.{station, round, failed[].{id, text, note}, findings_file}, unproven, cannot_drive, cannot_drive_tried, cannot_drive_seen, time.lines, suite_time.proposed_seconds, question, note, issue.url, amendments[].{label, words, summary, moved, told, difference}, parking.words, parked.reason, conflict.builder_said}`; `options[].{key, label, does, recommended, do, confirm, takes_over, needs_reason, needs, takes, route}` | |
| 23 | 333 | `RUN decide` | `mach decide` | words | |
| 24 | 315 | `RUN decide do <ticket> <key> [--reason] [--test-cmd] [--adr <A>...] [--by] [--to-factory]` | `mach decide do <ticket> <key> --json [--reason "<w>"] [--test-cmd "<c>"] [--adr <A> --adr <B>] [--by "<n>"] [--to-factory]` | `now`, `note`, `busy`, `already_decided`, `same`, `on_offer`, `in_conversation` | `--adr` once per ADR. `busy` is still an answer (exit 0). |
| 25 | 91, 202, 316 | `RUN decide do <ticket> carry-on [--guidance "<w>"]` | `mach decide do <ticket> carry-on --json [--guidance "<w>"]` | `now` | |
| 26 | 203 | `RUN decide do <ticket> resolve-main [--guidance "<w>"]` | `mach decide do <ticket> resolve-main --json [--guidance "<w>"]` | `now` | |
| 27 | 317 | `RUN decide do <ticket> after-release --check <ID> --reason "<w>"` | `mach decide do <ticket> after-release --check <ID> [--check <ID>] --reason "<w>" --json` | `now` | |
| 28 | 318 | `RUN decide do <ticket> verify-again` | `mach decide do <ticket> verify-again --json` | `now` | |
| 29 | 320 | `RUN decide do <ticket> resume` (or `retry`) | `mach decide do <ticket> resume --json` (or `retry`) | `now` | |
| 30 | 321 | `RUN decide do <ticket> suite-time` | `mach decide do <ticket> suite-time --json` | `now` | |
| 31 | 322 | `RUN decide do <ticket> retry-merge` | `mach decide do <ticket> retry-merge --json` | `now` | |
| 32 | 323 | `RUN decide do <ticket> answers --answers-file <file>` | `mach decide do <ticket> answers --answers-file <file> --json` | `now` | |
| 33 | 324 | `RUN decide do <ticket> answer --reason "<w>"` | `mach decide do <ticket> answer --reason "<w>" --json` | `now` | |
| 34 | 324 | `RUN decide do <ticket> ask` | `mach decide do <ticket> ask --json` | `now`, `sent` | |
| 35 | 325 | `RUN decide do <ticket> amend --reason "<w>"` | `mach decide do <ticket> amend --reason "<w>" --json` | `now` | |
| 36 | 325 | `RUN decide do <ticket> amend-undo [--reason "<w>"]` | `mach decide do <ticket> amend-undo --json [--reason "<w>"]` | `now` | |
| 37 | 327 | `RUN decide do <ticket> park --reason "<w>"` | `mach decide do <ticket> park --reason "<w>" --json` | `now` | |
| 38 | 328 | `RUN decide do <ticket> unpark` | `mach decide do <ticket> unpark --json` | `now` | |
| 39 | 173, 199 | `RUN explain <ticket> --json` | `mach explain <ticket> --json` | `digest`, `headline`, `headline_code`, `causes[].{id, file, line, seat, rule, title, impact, detail}`, `outvoted_blockers`, `rounds_used`, `max_rounds`, `next`, `adrs.changed_since_plan` | Unknown ticket: **REFUSED** `unknown-ticket` (0.38.1: exit 1 with the whole report, `headline_code` `unknown`). |
| 40 | 296 | `RUN explain` (named) | `mach explain <ticket> --json` | as row 39 | |
| 41 | 174 | `RUN current [--epic <E>] [--all] [--at <C>]` | `mach current [--epic <E>] [--all] [--at <C>]` | words | Needs a MACH project now (0.38.1 ran without `.factory`). |
| 42 | 174 | `RUN current --epic <E> --json` | `mach current --epic <E> --json` | `epics`, `rules` | |
| 43 | 175 | `RUN doctor [--fix \| --models \| --no-models]` | `mach doctor --json [--fix \| --models \| --no-models]` | `checks[].{id, title, status, detail, fix}`, `summary.fail`, `notes` | Exit 0 with failing rows (0.38.1: 1). Also `--quick`. `NoProject`. |
| 44 | 182 | `RUN report` / `RUN report <fault-id>` | `mach report [<fault-id>] --json` | `can_file`, `why`, `title`, `body`, `by_hand`, `kind`, `duplicate.url`, `new_issue_instead`, `repository`, `confirm_with` | Refused `unattended` in a supervised execution. |
| 45 | 182, 186 | `RUN report --drafted "<desc>"` | `mach report --drafted "<desc>" --json` | as row 44 | `--drafted` is a switch now; the description is the positional words (works as typed). |
| 46 | 182 | `RUN report "<their words>"` | `mach report "<their words>" --json` | as row 44 | |
| 47 | 185 | `RUN report --confirm <code>` | `mach report --confirm <code> --json` | `url` | |
| 48 | 186 | `RUN report --print` | `mach report --print` | words | |
| 49 | 204 | `RUN park <ticket> "<why>"` | `mach park <ticket> "<why>" --json` | `now` | `--by`, `--via` as before. |
| 50 | 205 | `RUN unpark <ticket>` | `mach unpark <ticket> --json` | `now` | |
| 51 | 211 | `RUN policy list` | `mach policy list --json` | `every_pack[]`, `note` | |
| 52 | 215 | `RUN help [<word>]` | `mach help [<word>]` | words | `NoProject`. |
| 53 | 229 | `RUN adr list` | `mach adr list --json` | `adrs[]`, `uncommitted`, `problems`, `serves_flags[].say` | |
| 54 | 231, 270 | `RUN adr accept <ADR>... --by "<n>"` | `mach adr accept <ADR>... --by "<n>" --json` | | |
| 55 | 232 | `RUN adr renumber <file>` | `mach adr renumber <file> --json` | `check_by_hand` | |
| 56 | 233 | `RUN adr new --title --context --decision --option... --consequence... --applies-to...` | `mach adr new ... --json` (each repeatable flag once per item) | `file`, `adr_status` | |
| 57 | 256 | `RUN adr new --baseline <topic> ... [--open-point]... [--serves]...` | `mach adr new --baseline <topic> ... --json` | `open_points`, `next` | |
| 58 | 280 | `RUN adr new --document-decision <n> ...` | `mach adr new --document-decision <n> ... --json` | | |
| 59 | 234, 286, 287 | `RUN adr overview` (reads) | `mach adr overview --json` | `adrs`, `file`, `overview.{behind, changes}`, `setting_problem`, `needs`, `designs`, `needs_problem`, `designs_problems` | **MISSING**: the read-only answer has no `needs`, `designs`, `needs_problem`, `designs_problems` (belt/adr.go adrOverview; 0.38.1 overview_view gave them). |
| 60 | 288 | `RUN adr overview --context --parts --data-flow [--note]` | `mach adr overview --context "<t>" --parts "<m>" --data-flow "<m>" [--note "<t>"] --json` | `file`, `next` | |
| 61 | 264, 267 | `RUN adr settle <ADR> --point <n> --answer "<a>" [--decision "<d>"] [--not-decided]` | `mach adr settle <ADR> --point <n> --answer "<a>" ... --json` | `open_points` | |
| 62 | 255, 269 | `RUN adr baseline` | `mach adr baseline --json` | `covered`, `waiting`, `to_draft[].{description, evidence, no_evidence, from_product, from_documents}`, `needs`, `needs_problem`, `designs`, `designs_problems`, `documents.{ask_for_documents, named, decisions, changed}`, `open_points_from_documents`, `open_points_left`, `ready_to_accept`, `landing`, `tickets_waiting`, `baseline_covered`, `next` | |
| 63 | 277 | `RUN adr baseline --from <path>...` | `mach adr baseline --from <p> [--from <p>] --json` | `done.named`, `not_read`, `same_text` | One `--from` per path. |
| 64 | 277 | `RUN adr baseline --no-documents` | `mach adr baseline --no-documents --json` | | |
| 65 | 278 | `RUN adr baseline --show DOC-NN [--lines a-b]` | `mach adr baseline --show DOC-NN [--lines a-b] --json` | `truncated`, `truncated_note` | |
| 66 | 279 | `RUN adr baseline --map <file>` | `mach adr baseline --map <file> --json` | `map_with` | |
| 67 | 280 | `RUN adr baseline --decline <n>...` | `mach adr baseline --decline <n> [--decline <n>] --json` | | One `--decline` per number. |
| 68 | 282 | `--forget DOC-NN` | `mach adr baseline --forget DOC-NN --json` | | |
| 69 | 408 | `RUN bands` | `mach bands --json` | | Observe station's command. |
| 70 | 408 | `RUN bands dismiss <measure> --reason "<w>" --by <role>` | `mach bands dismiss <measure> --reason "<w>" --by <role> --json` | | |
| 71 | 395 | `RUN eval status [--ticket <T>]` | `mach eval status [--ticket <T>] --json` | `changed_since_last_run` | |
| 72 | 396 | `RUN eval collect` | `mach eval collect --json` | `collected`, `not_collected` | |
| 73 | 397 | `RUN eval add --from-ticket <T> --reason "<w>" [--must-pass]` | `mach eval add --from-ticket <T> --reason "<w>" [--must-pass] --json` | | |
| 74 | 398 | `RUN eval run --plan --budget <USD> [--cases ...]` | `mach eval run --plan --budget <USD> [--cases <C> --cases <C>] --json` | `will_run`, `ceiling_usd`, `time_ceiling_minutes`, `boundary`, `confinement`, `execution_risk` | One `--cases` per case. |
| 75 | 398 | `RUN eval run --confirm <code> --accept-execution-risk` | `mach eval run --confirm <code> --accept-execution-risk --json` | | |
| 76 | 399 | `RUN eval compare <a> <b>` | `mach eval compare <a> <b> --json` | `changed_outcome`, `no_longer_passing`, `must_pass_not_passing` | |
| 77 | 400 | `RUN eval show <id>` | `mach eval show <id> --json` | | |
| 78 | 353 | `RUN product status` | `mach product status --json` | `slices[].status`, `not_accepted[].{reason, waiting}`, `withdrawn`, `plan_summary` | |
| 79 | 353, 356 | `RUN product plan` | `mach product plan --json` | `slices[]`, `order`, `dispatchable`, `waiting_for_a_place`, `needs_person` | |
| 80 | 501 | `RUN product plan --first <slice>` | `mach product plan --first <s> --json` | `put_first` | |
| 81 | 354 | `RUN product intake --dry-run` | `mach product intake --dry-run --json` | as row 82 | |
| 82 | 354 | `RUN product intake [--fetch]` | `mach product intake [--fetch] --json` | `created`, `updated`, `applied`, `withdrawn`, `needs_person`, `not_accepted`, `refused` | Exit 0 when everything was refused (0.38.1: 1). |
| 83 | 361 | `RUN product intake --reissue <SLICE>` | `mach product intake --reissue <S> --json` | as row 82 | |
| 84 | 355 | `RUN product import <folder>` | `mach product import <folder> --json` | as row 82 | |
| 85 | 357, 358, 371 | `RUN product dispatch <slices> --by-person` | `mach product dispatch <slices> --by-person --json` | `warnings`, `dispatched[].notes`, `refused[].why`, `prepared`, `tickets`, `workflow`, `run_one` | |
| 86 | 357 | `RUN product dispatch --ready` | `mach product dispatch --ready --json` | as row 85 | |
| 87 | 501 | `RUN product dispatch --ready --first <slice>` | `mach product dispatch --ready --first <s> --json` | as row 85, `put_first` | |
| 88 | 359 | `RUN product events` | `mach product events --json` | `events` | |
| 89 | 360 | `RUN product reconcile` | `mach product reconcile --json` | `intake`, `plan` | |
| 90 | 379 | `RUN release status` | `mach release status --json` | `releases`, `epics` | |
| 91 | 380 | `RUN release qualify --epic <E> \| <SLICE>... [--release <id>] [--commit <sha>]` | `mach release qualify (--epic <E> \| <SLICE>...) [--release <id>] [--commit <sha>] --json` | `outcome`, `unresolved_blockers`, `incomplete`, `evidence_files.built_here_not_kept` | |
| 92 | 380, 381 | `RUN release show <id>` | `mach release show <id> --json` | `checks[].{id, status, detail}`, `product_acceptance` | |
| 93 | 382 | `RUN release except --release --check --by --reason` | `mach release except --release <id> --check <c> --by <role> --reason "<w>" --json` | | |
| 94 | 432 | `RUN factory status` | `mach factory status --json` | `in_words`, `supervisor.{lifetime, since, running}`, `executions`, `waiting_for_a_person`, `no_longer_waiting[].in_words`, `why_not`, `cannot_start.{why, given_back}`, `problems`, `restricted_by_project`, `models`, `native_in_python` | **MISSING**: `native_in_python` (dropped with the Python; the SKILL sentence goes). |
| 95 | 433 | `RUN factory start [flags]` | `mach factory start --json [--autonomy ...] [--max-parallel n] ... [--allow-tool "<t>"]` | `in_words`, `already_running`, `updated`, `summary.{merges, spending, runs_repository_code, monitoring_requests}`, `ready`, `why` | Not ready: **REFUSED** `not-ready`, `why` is in `refused.message`; `failed`, `checks` are not given (0.38.1: exit 1 with the answer). |
| 96 | 434 | `RUN factory stop` / `stop` | `mach factory stop --json` (or `mach stop --json`) | `note` | `--execution <id>` for one. |
| 97 | 435 | `RUN factory pause` / `pause` | `mach factory pause --json` | `note`, `still_running` | |
| 98 | 436 | `RUN factory resume [--retry <t>] [--retry-all]` | `mach factory resume --json [--retry <t>] [--retry-all]` | `why`, `supervisor`, `why_not`, `still_waiting_for_a_person` | |
| 99 | 437 | `RUN factory disable [--stop]` | `mach factory disable --json [--stop]` | `note` | |
| 100 | 439 | `RUN factory tick` | `mach factory tick --json` | | |
| 101 | 447 | `RUN requests monitor [--dry-run]` | `mach requests monitor --json [--dry-run]` | `taken_in`, `duplicates`, `not_accepted`, `person_requests`, `next_to_groom` | A `problem` is now **REFUSED** `monitoring-not-read` (was exit 1 with `problem` in the answer). |
| 102 | 468 | `RUN notify status` | `mach notify status --json` | `webhook.{on, why_off, host, last_sent, failing, given_up}`, `banner.{on, why_off, last_ran}`, `label` | |
| 103 | 469 | `RUN notify set --from-file <p> [--label]` | `mach notify set --from-file <p> --json [--label "<w>"]` | `host`, `label` | |
| 104 | 469 | `RUN notify set --from-env <NAME> [--label]` | `mach notify set --from-env <NAME> --json [--label "<w>"]` | `host`, `label` | |
| 105 | 470 | `RUN notify banner on [--label]` | `mach notify banner on --json [--label "<w>"]` | | |
| 106 | 471 | `RUN notify banner off` | `mach notify banner off --json` | `webhook_still_on` | |
| 107 | 472 | `RUN notify test` | `mach notify test --json` | `webhook.{sent, error}`, `banner.{ran, error}` | |
| 108 | 473 | `RUN notify off` | `mach notify off --json` | `still_on` | A wrong notify word is refused `notify-usage` (exit 1); 0.38.1 exited 2. |
| 109 | 479 | `RUN schedule <a> <b> <c> --named [--limit n] [--sequential] [--dry-run] [--by-person]` | `mach schedule <a> <b> <c> --named --json [...]` | `ceiling.{in_force, settings, high, raised_by_person, clamped_from, note}`, `start[].until`, `held[].{why, after}`, `batches`, `never_starts`, `resolved_from`, `skipped_as_running`, `workflow`, `workflow_args`, `warnings` | `workflow_args` now holds `project`, `mach`, `holder` (see belt row B2). |
| 110 | 501, 515 | `RUN pull --json [--limit n] [--sequential] [--here] [--dry-run] [--first <s>]` | `mach pull --json [same]` | `in_words`, `factory.{handed_over, tickets, execution_running, executing, already_running, observe_lifted, why_not, cannot_start, came_back}`, `first_time`, `fresh_rounds`, `parked[].{by, at, why}`, `not_accepted[].{reason, waiting}`, `put_first`, `run`, `run_one`, `workflow`, `workflow_args`, `needs_you`, `nothing_to_run` | `factory` is a map; its keys are set in intake/pull.go. |
| 111 | 551, 553 | `FLOOR` = `python3 .../app.py floor` | `mach floor` | words | Not running: exit 0 now (was 1). |
| 112 | 554 | `FLOOR link` | `mach floor link` | words | |
| 113 | 555 | `FLOOR stop` | `mach floor stop` | words | Not stopped: **REFUSED** `app-not-stopped`, words on standard error. |

## 2. workflows/belt.js

The belt cannot run commands; a relay agent (`clerk`, line 345) runs the one line it is given and copies the JSON.

| # | Line | Today | New | Fields read | Notes |
|---|---|---|---|---|---|
| B1 | 327-338 | an agent runs `/mach:run where`, or finds `.claude/skills/mach/scripts/run.py` | `mach where --json` (from the skill) | `run_script`, `python`, `holder`, `project` | **RENAMED**: `run_script`/`python` are `mach`. The check `/run\.py$/` (lines 138, 336) must test the program instead. |
| B2 | 22, 135-142 | `cleanPlace(args)`: `workflow_args` from `schedule`/`pull` | (same) | `run_script`, `project`, `python`, `holder` | **RENAMED** as B1: `workflow_args` holds `project`, `mach`, `holder` (belt/asked.go Place). |
| B3 | 339 | `RUN = python3 "<run.py>" --project "<project>"` then the command | `"<mach>" <command> ... --project "<project>" --json` | | Command words first (see "How to read the rows"). |
| B4 | 491 | `next <t> --headless --belt [--seat] [--by-person] [--holder H]` | `mach next <t> --headless --belt [--seat] [--by-person] [--holder H] --project P --json` | `action`, `stop`, `reason`, `stage`, `needs`, `agent_type`, `model`, `prompt`, `warnings`, `seats[].{role, model, agent_type, prompt}`, `seat_refused`, `holder` | All in `BeltAnswer`. Out of scope: **REFUSED** `out-of-scope` (0.38.1: exit 1 with a stop step), so the relay sees no `action`. |
| B5 | 562, 648, 653 | `preflight` | `mach preflight --json` | `is_mach_project`, `project`, `audit_state`, `observe_due`, `factory_tuning_ready` | `NoProject`. |
| B6 | 579-581, 598 | `schedule <pending...> [--running <r...>] [--sequential \| --limit n [--by-person]] [--named] [--holder H]` | `mach schedule <pending...> [--running <r> --running <r>] ... --json` | `refused`, `ceiling.in_force`, `start[].{ticket_id, given, until}`, `held[].{ticket_id, given, why, after}` | **Bug at line 581**: `--running a b` puts `b` among the tickets to schedule; one `--running` per ticket. `refused` is an object now (`refused.message`), not a string. |
| B7 | 363 | `interrupted <t> --step <a> --why no-answer --by belt` | `mach interrupted <t> --step <a> --why no-answer --by belt --json` | `retry`, `stopped`, `said`, `wait_seconds` | |
| B8 | 368 | `interrupted <t> --wait` | `mach interrupted <t> --wait --json` | `ready`, `seconds_left` | |
| B9 | 381 | `review-start <t>` | `mach review-start <t> --json` | `refused`, `seats[].{role, model, agent_type, prompt}` | `refused` is an object now: read `refused.message`. |
| B10 | 396 | `review-tally <t>` | `mach review-tally <t> --json` | `outcome`, `detail` | `detail` is only the relay's own error text. |
| B11 | 416 | `lanes-start <t> [--holder new\|<own>]` | `mach lanes-start <t> --holder <H> --json` | `status`, `then`, `reason`, `needs`, `next`, `holder`, `lanes[].{lane, tasks, workdir, agent_type, model, prompt, done}` | **Prompt check at 187-195**: the Go lane prompt says `run mach build next <t> --lane <L> ...` (station/build/lanework/open.go lanePrompt), not `build.py next ...`, and there is no "native" second sentence: `cleanLanes` refuses every Go lane until `expected` is changed. |
| B12 | 426 | `lanes-hand-back <t> --lane <L> --reason "<fixed words>" [--holder H]` | `mach lanes-hand-back <t> --lane <L> --reason "..." [--holder H] --json` | `status`, `then`, `reason`, `needs`, `next` | |
| B13 | 460 | `lanes-join <t> [--holder H]` | `mach lanes-join <t> [--holder H] --json` | `status`, `then`, `reason`, `needs`, `next` | |
| B14 | 350 | clerk: "If the command prints no JSON or fails, set action/outcome/refused to ERROR" | | | A refusal now prints JSON (`{"refused": {...}}`, exit 1), a fault prints `{"fault": {...}}` (exit 3). The relay's instruction and the schemas should say: a `refused` object is the refusal, `fault` is a failure. |

## 3. The Factory Floor's host, apps/observer

`internal/act` runs four fixed vectors (act.go 1-7) and maps the exit code (act.go 293-313).

| # | File:line | Today | New | Fields read | Notes |
|---|---|---|---|---|---|
| O1 | act.go:4, 141 | `python3 -I -B <run.py> --project=<root> decide --json` | `<mach> decide --json --project=<root>` | `tickets[].{ticket_id, options[].{key, do, takes}, show_first, situation.stopped.findings_file}`, `parked`, `order`, `data_fields`, `data_note` (server/needs.go) | |
| O2 | act.go:5; args.go:257-281 | `... decide do <t> <o> [--by= --reason= --adr= --test-cmd= --answers-file= --guidance= --check=] --via=floor --json` | `<mach> decide do <t> <o> [same] --via=floor --json --project=<root>` | `ticket_id`, `option`, `done`, `now`, `in_conversation`, `command`, `why`, `note`, `supervisor`, `why_not`, `unparked`, `warnings`, `already_decided`, `decided.at`, `took_over.taken`, `by`, `busy` (status.go ParseDecided) | All present. `supervisor` may also be `converted`, `already-running` or `service`; the Floor's `supervisorStates` (status.go:149) knows only `started`, `woken`, `none` and shows the others as not known (unchanged from 0.38.1). |
| O3 | act.go:6, 146 | `... factory status` (no `--json`) | `<mach> factory status --json --project=<root>` | `supervisor.{running, lifetime, since, pid}`, `executions`, `factory` (status.go ParseStatus) | **`--json` must be added**: without it `mach` prints words and the Floor gets "not JSON". |
| O4 | act.go:7, 156 | `... factory stop` (no `--json`) | `<mach> factory stop --json --project=<root>` | `stopped`, `supervisor_stopped`, `note` (ParseStop) | **`--json` must be added**, as O3. |
| O5 | act.go:232 Argv | `-I -B <run.py> --project=<root> <argv>` | `<argv> --project=<root>` | | `--project` after the command words. |
| O6 | act.go:293-313 mapResult | exit 1 + `refused: <sentence>` on stderr; exit 2 + argparse's ` error: ` on stderr | exit 1 + `{"refused": {"code", "message", "next"}}` on stdout; exit 2 + `mach: <message>` and help on stderr; exit 3 + `{"fault": {"message"}}` on stdout | | Today every Go refusal maps to "MACH stopped unexpectedly (exit code 1)". |
| O7 | locate.go:12-73; main.go:101-102, 280-300; act.go:96-106 | find `run.py` (plugin, project install), `--mach-run`, `--python`, `python3 -I -B` | find `<project>/.factory/bin/mach` (or the `mach` beside this program); no interpreter | | `New` refuses any script not named `run.py` today. |

## 4. Product Studio's host, apps/studio, and the other skills

| # | File:line | Today | New | Fields read | Notes |
|---|---|---|---|---|---|
| S1 | apps/studio | (none) | | | The Studio host runs only Studio's own engine (`epic current` is Studio's command, ops_product.go:173); it calls none of the Factory's scripts. README.md:66 names `skills/run/scripts/app.py`: now `mach app` (factory/doctor/apps). |
| S2 | skills/studio/SKILL.md:7-8 | `allowed-tools: Bash(python3 "${CLAUDE_SKILL_DIR}/../run/scripts/app.py" *)` | `Bash(<project>/.factory/bin/mach app *)` | | |
| S3 | skills/studio/SKILL.md:15 | `python3 .../app.py for-skill studio <<stdin` | `mach app for-skill studio <<stdin` | words between the two MACH-ANSWER lines | |
| S4 | skills/studio/SKILL.md:81 | `APP` (open) | `mach app studio` | words | Not running: exit 0 now (was 1). |
| S5 | skills/studio/SKILL.md:80, 82 | `APP link` | `mach app studio link` | words | |
| S6 | skills/studio/SKILL.md:83 | `APP stop` | `mach app studio stop` | words | Not stopped: refused `app-not-stopped`. |
| S7 | skills/intent/SKILL.md:170 | `` `run.py next` `` (named in text) | `` `mach next` `` | | Text only. |
| S8 | skills/intent/references/headless.md:33 | `` `run.py decide do <ticket-id> answers` `` | `` `mach decide do <ticket-id> answers` `` | | Text only. |
| S9 | skills/intent/references/spec-structure.md:73 | `` `run.py current --json` `` | `` `mach current --json` `` | `rules` | |
| S10 | skills/merge/SKILL.md:57 | `` `run.py decide` `` | `` `mach decide` `` | | The same paragraph says merge's `TESTS_FAILED_OUTSIDE`, `RECHECK`, `RENUMBERED` exit 3; the Go merge station answers them with exit 0 and `status` (station/merge/land.go:22-23): 3 is a fault now. |
| S11 | skills/verify/SKILL.md:155 | `` `run.py decide do <ticket> carry-on` ``, `` `... after-release` `` | `` `mach decide do <ticket> carry-on` `` etc. | | Text only. |
| S12 | agents/, templates/ | (none) | | | No agent file names a Factory script. templates/claude-block.md:15 names `/mach status` only. |

Python files that load the Factory's scripts by path (skills/studio/scripts/studio.py:1312 `current.py`,
skills/intent/scripts/shipped.py:50 `current.py`, skills/merge/scripts/merge.py:377 `intake.py`, and the comments in
skills/intent/scripts/*.py) are replaced by Go stations already and need no step-5 change; they go with the Python.

## Done, refused, usage and fault

Every command of `mach` ends one of four ways (internal/answer, internal/cli `Run`):

| Exit | Meaning | Standard output with `--json` | Without `--json` |
|---|---|---|---|
| 0 | done | the answer | the answer's words (an answer with no words: JSON) |
| 1 | refused | `{"refused": {"code": "<kebab-case>", "message": "<for a person>", "next": "<what to do next>"}}` (`next` left out when empty; internal/refusal `Refusal`) | nothing; standard error has `Refused: <message>` and then `<next>` on its own line |
| 2 | usage: the command line was not understood | nothing; standard error has `mach: <message>`, a blank line and the command's help | the same |
| 3 | fault: the program failed (a panic, or an error that is neither a refusal nor a usage error) | `{"fault": {"message": "<error>"}}` | standard error: `mach failed: <error>` |

A fault is recorded in `.factory/local/faults/<id>.json` (internal/fault; by `fault.Guard` and `cli.IO.OnFault`, one
file per fingerprint, scrubbed), and `/mach report` offers it.

How a caller tells them apart: read the exit code first. With `--json`, a refusal and an answer are both one JSON
object on standard output, so a reader that only parses standard output tells them apart by the top-level key
`refused` (and `fault`). The refusal's `code` is the stable part (0.38.1's codes are kept); `message` and `next` are
words for a person, to be said as they are.

What changed from 0.38.1 for every refusal: run.py printed `refused: <sentence>` on standard error and nothing on
standard output, with exit 1 (`RunError`, run.py main). A Python error that was not caught gave a traceback and exit 1;
the same in `mach` is a fault, exit 3. argparse errors were exit 2 in both.

## Exit codes that changed, and the field the caller reads now

Every command that printed an answer and exited 1 (or 2) in 0.38.1, and what it does now. A command not listed
exited 0 with its answer, or 1 with `refused:` on standard error, in both versions (the refusal's shape changed as
above).

| Command | 0.38.1 | Now | Read now |
|---|---|---|---|
| `doctor` | exit 1 with the report when any row failed (doctor.py main) | exit 0 with the report | `summary.fail` (> 0: something fails), `checks[].status` |
| `product intake` | exit 1 with the report when it `refused` and nothing was `created` or `unchanged` (run.py cmd_product) | exit 0 with the report | `refused` (non-empty) with `created` and `unchanged` empty |
| `app` / `floor` (open, link) | exit 1 with the answer when the app did not run (app.py main) | exit 0 with the answer | `running` (absent when it did not run), `problem` |
| `app ... stop`, `floor stop` | exit 1 with the answer and `problem` | exit 1, refused `app-not-stopped` | `refused.message`, `refused.next` |
| `app` with words it does not know | exit 2 with the answer and `problem` (JSON) | exit 2, usage on standard error, no JSON | the exit code |
| `factory start` / `factory enable` not ready | exit 1 with `{ready: false, why, failed, checks, ...}` (run.py cmd_factory) | exit 1, refused `not-ready`: message "The Factory was not turned on: <why>" | `refused.message` for `why`; `failed` and `checks` are not given |
| `requests monitor` with a problem | exit 1 with the answer and `problem` (run.py cmd_requests) | exit 1, refused `monitoring-not-read` with the problem as message | `refused.message` |
| `next` out of scope (a supervised execution, another ticket) | exit 1 with a stop step (`action: stop`, `needs: person`, `reason`) | exit 1, refused `out-of-scope` | `refused.message` (was `reason`); there is no `action` |
| `interrupted` out of scope | exit 1 with the same stop step | exit 1, refused `out-of-scope` | `refused.message` |
| `explain` of a ticket the project does not know | exit 1 with the report (`headline_code: unknown`) | exit 1, refused `unknown-ticket`, the report's detail as message | `refused.message` |
| `notify` with words it does not know | exit 2, usage sentence on standard error | exit 1, refused `notify-usage` | `refused.message` |
| `next --holder <bad>`, `lanes-start/-join/-hand-back --holder <bad>`, `interrupted` without `--step`/`--why` | exit 1, `refused:` | exit 2, usage | the exit code |
| `review-tally` | exit 0 whenever review.py printed anything | the review station's own exit code | the exit code, then `outcome` |
| `decide do` | `station.exit_code` in the answer (act.py) | not given: the station runs in this process | nothing reads it today (checked: SKILL, observer) |

Commands that kept a status in the answer and exit 0 in both versions, so a caller keeps reading the same field:
`lanes-start`, `lanes-join`, `lanes-hand-back` (`status` REFUSED or WAIT, `then`), `factory resume` (`resumed`,
`why`), `decide do` (`busy`, `already_decided`), `release qualify` (`outcome` blocked or incomplete), `pull` and
`product dispatch` (`refused` per slice), `report` (`can_file`), `next` stops (`stop`, `needs`).

## Fields a caller reads that the Go answer does not have

| Caller | Field | Go answer | What to do |
|---|---|---|---|
| skills/run/SKILL.md:287 | `adr overview` (read): `needs`, `designs`, `needs_problem`, `designs_problems` | belt/adr.go adrOverview read-only map has `reads_only`, `file`, `setting`, `setting_problem`, `adrs`, `overview`, `diagram_kinds`, `write_with`, `next`, `note` | add them (0.38.1 run.py overview_view `public`) |
| skills/run/SKILL.md:114 | `engineer.cell_script` | belt/step.go `Engineer.Command` (`command`) | the SKILL names `command` |
| skills/run/SKILL.md:80; workflows/belt.js:138, 141, 331, 336, 339 | `where`/`workflow_args`: `run_script`, `python` | belt/status.go `Where`, belt/asked.go `Place`: `mach` | belt.js and the SKILL use `mach` |
| skills/run/SKILL.md:432 | `factory status`: `native_in_python` | not in supervise `Status` | dropped with the Python: the SKILL sentence goes |
| skills/run/SKILL.md:433 | `factory start` not ready: `ready`, `why` (and `failed`, `checks`) | refused `not-ready` | read `refused.message`; the failed checks are not given any more |
| skills/run/SKILL.md:447 | `requests monitor`: `problem` | refused `monitoring-not-read` | read `refused.message` |
| workflows/belt.js:95, 382 | `refused` as a string (schedule, review-start) | `refused` is an object | read `refused.message` |
| workflows/belt.js:187-195 | lane `prompt` equal to `build.py next ...` (or with the native sentence) | lanework lanePrompt: `run mach build next ...`, no second sentence | change `expected` |
| apps/observer/internal/act/act.go:302-305 | exit 1 with `refused: ` on stderr | `{"refused": {...}}` on stdout | read the object |
