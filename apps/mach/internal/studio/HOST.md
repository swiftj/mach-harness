# Product Studio's host on `mach studio`

Product Studio's Go host (`apps/studio`) and its web app (`web/apps/product-studio`, with the answer types in
`web/packages/ui/src/api`) reach Product Studio through one function: `apps/studio/internal/engine/engine.go` `run`, which
starts

    python3 -I -B <skills>/studio/scripts/studio.py --project P --app <argv>

with `cmd.Dir = P`, and maps the result in `mapResult`. This file is what the step that switches the host to
`mach studio` needs: every call, the line it becomes, the fields read from each answer, how success and refusal are told
apart before and after, and what `mach` does not give yet.

It describes the joined tree (`studio.Commands` with every part's needs supplied, `join*.go`) after f008657f. Where a
later commit changes a verb, the table still says what the host needs. `internal/studio/answers_keys_test.go` holds the
answers of the verbs the host and the app call to the keys in `web/fixtures`, on real 0.38.1 memories.

`web/fixtures` is what `mach studio` answers in the scripted scenarios (`node web/fixtures/generate.mjs`), checked against
what MACH 0.38.1 answered in the same scenarios; what still differs, and why, is section 11.
`node web/fixtures/compare.mjs` regenerates them into a scratch folder and fails when an answer changed: run it after a
change to `mach studio`, and regenerate the fixtures when the change is meant.

## 1. The new command line

Every operation's argument vector (`Args.Argv()` in `apps/studio/internal/engine/ops*.go`) keeps its words. Only the
program and the common flags change:

    0.38.1: python3 -I -B studio.py --project P --app <argv>
    now:    mach studio <argv> --app --json --project P

Where the common flags go matters in `mach`:

- **After the verb words.** `cli.find` (`apps/mach/internal/cli/cli.go`) walks the tree only while each word names a
  command, so `mach studio --app slice ready X` stops at `--app` and prints the help of `studio` with exit 2. Put the common
  flags after the whole argv, as above, or anywhere after the last verb word.
- **Before any `--`.** `idea add` ends its argv with `-- <title>`. Everything after `--` is positional (`cli.parse`), and
  `cli.Run` looks for `--json` only before `--`. So for `idea add` the line is
  `mach studio idea add [--from-...=N] --app --json --project P -- <title>`. A common suffix appended after the title
  would make `--app`, `--json`, `--project` and `P` part of the title.
- `--json` is required. Without it, an answer that has a `Words()` method (most of `projects`, many of `shape`) is printed
  as one sentence, not JSON (`answer.Out.Say`).
- `--project P` is made absolute with `filepath.Abs` (no symbolic links resolved). The host already passes a symlink-free
  absolute root, and `server/downloads.go` takes `filepath.Rel` against the same root, so keep passing exactly that.
- `cmd.Dir = P` can stay; with `--project` given it is not used to find the project.
- `-I -B` and the interpreter go away: the host runs one program. `engine.Config.Python` and `Config.Script`,
  `engine/locate.go` (`LocateScript`, the `--engine <path to studio.py>` flag of `cmd/mach-studio/main.go`) and the
  interview's script paths become the path of `mach`.

`studio.Commands` builds one tree with no verb twice (`TestTheWholeTreeBuilds`). It is in the program's tree
(`internal/tree`), with the needs from outside Product Studio supplied by `internal/joined` (`joined.Studio`: `Shipped`,
`EpicCurrent`, `RiskFor`, `SharedSliceIDs`); section 9 says what each gives.

## 2. Telling success from refusal

| Exit | 0.38.1 (`studio.py`) | `mach studio ... --json` | What the host must do now |
| --- | --- | --- | --- |
| 0 | The answer, one JSON object, on stdout. | The answer, one JSON object (indented), on stdout. Notes for a person may be on stderr. | Same as 0.38.1: `OK(stdout)` when stdout is a JSON object. Ignore stderr. |
| 1 | A refusal: `refused: <message>` on stderr, and with `--app`, when the refusal has a hint, a line `refused-hint: {"kind": K, "target": T}` before it. Four operations (`JSONOnFailure`) instead put a report on stdout. | A refusal: `{"refused": {"code": C, "message": M}}` on stdout (`answer.Out.Refuse`). Under `--app`, `studio.withApp` puts the next step at the end of the message, in the app's words, as 0.38.1's message had it, and `next` is left out. Nothing on stderr. | Read stdout. If it holds the key `refused`, the envelope is `Fail(refused, refused.message)` with the hint built from `refused.code` (section 4). Never pass this object on as data: with `JSONOnFailure` as it is today, `mapResult` would hand `{"refused": ...}` to the app as a successful answer. |
| 2 | argparse did not accept the arguments: usage on stderr, last line `studio.py: error: <reason>`. | The command line was not understood: stderr is `mach: <reason>`, a blank line, then the command's help. Some Go verbs also answer their own argument checks this way (for example `idea stage X other`, `project import --plan --ready`, `idea lookups` without `--from`, `request pick` without `--epic`). | `Fail(invalid, ...)` with the reason taken from the FIRST stderr line after `mach: `, not the last line (`usageError` reads the last). |
| 3 | not used (an uncaught Python error exited 1 with a traceback and no `refused: `, which the host reported as "failed unexpectedly"). | A fault: `{"fault": {"message": M}}` on stdout, and a fault record is written. | `Fail(internal, ...)`. Do not show M as a refusal. |

The four `JSONOnFailure` operations. `validate` and `slice check` do not refuse when the report finds problems: they
answer exit 0, and the answer's own `valid` or `ready` is false.

| Operation | 0.38.1 | `mach` now | Host now |
| --- | --- | --- | --- |
| `validate` | Exit 1, the whole `Validate` report on stdout, `valid: false`. | Exit 0, the whole report: `valid: false` with every problem in `errors` (`brief/project.go` `cmdValidate`). The report is what was asked for, so it is answered, not refused. | Drop `JSONOnFailure`. Read exit 0 and the report's own `valid`. |
| `slice.check` | Exit 1, the whole `SliceCheck` on stdout, when there are errors or intent problems (or open questions with `--ready`). | Exit 0, the whole `SliceCheck`, recorded first: `ready: false` with every error, intent problem and open question (`brief/slices.go` `cmdSliceCheck`). | Drop `JSONOnFailure`. Read exit 0 and the answer's own `ready`. The draft routes (`server/drafts.go` `putDraft`) pass it on as `check` as before. |
| `project.import` with `--ready` | Exit 1 when marking ready stopped part way, the whole answer on stdout with `ready.complete: false` (`studio.py` `cmd_project_import`: `return 0 if ready["complete"] else 1`). Every other refusal: exit 1, `refused:` on stderr, nothing on stdout. | Exit 0 with the whole answer and `ready.complete: false` (`projects/commands.go` `importCommand`; an error from marking ready after the import is caught into `ready.stopped_at`). `complete` is always present. | Drop `JSONOnFailure`. To the app nothing changes: it already received this answer as a success. |
| `project.imports.ready` | Exit 1 when it stopped part way, the answer on stdout with `complete: false` at the top (`cmd_project_imports`). | Exit 0 with the answer and `complete: false` (`projects/ready.go` `readyAll`). Refusals only before any work: `unattended`, no import or no match (`studio-refused`). | Drop `JSONOnFailure`. |

After the switch no operation needs `JSONOnFailure`: each of the four reads exit 0 and the answer's own field (`valid`,
`ready`, `ready.complete`, `complete`).

## 3. Arguments: Go's flag package against argparse

`cli.parse` reads flags and positionals in any order through Go's `flag` package, with everything after `--` positional.
Against what the host passes:

- Every flag the host passes is spelled in full with two dashes, in `--name=value` form, or bare for a boolean. argparse
  accepted abbreviations (`--dep`) and Go does not; the host never abbreviates.
- `project join --batch N` is the one flag given in the space form. Go reads `--batch N` the same for an int flag.
- A value that starts with `-` is safe in `--name=value` form in both. A positional that starts with `-` before `--`
  would be read by Go as a flag (and refused as an unknown flag, exit 2); argparse also refused most. The host's
  positionals are IDs, numbers, a mock hash, staged files (absolute paths, so they start with `/`), and the archive name of
  `project.import.abandon` and the `which` of `project.imports.ready`, both of which the host refuses when they start
  with `-`. `idea add` sends its title after `--`, so a title starting with `-` works (checked).
- Repeated flags (`--outcome`, `--criterion`, `--depends-on`) are `cli.List` in Go: every value is kept, as argparse's
  `append` did. `--depends-on=none` clears the list in both (`brief/slices.go:180`).
- A boolean is never given a value by the host (`--anyway`, `--ready`, `--plan`, `--abandon`, `--only-mine`,
  `--without-mocks`, `--first`, `--last`, `--also`, `--small`, `--binding`, `--dry-run`, `--no-jira`).
- Go's `flag` also accepts `-name` with one dash; argparse did not. The host never sends one.
- `epic current <X> --json`: 0.38.1's verb had its own `--json`. In `mach` it is the global flag; giving it twice is
  accepted. The line is `mach studio epic current <X> --app --json --project P`.
- `--app` is declared on every studio verb (`studio.withApp` adds it where a part does not).
- Every flag the host passes is declared, `request pick --small --change=... [--rule=...]` included
  (`TestARequestIsPickedUpAsASmallChange`).

## 4. Refusal hints

In 0.38.1, with `--app`, a refusal could carry `{"kind": K, "target": T}`; the host passes it to the app as
`error.hint` (`engine.refusalHint`), and the app routes on it (`web/apps/product-studio/src/api/nextActions.ts`
`routeForHint`, `features/spec/SliceActs.tsx` for `ready_without_mocks`, `shared/team.ts` for `renumber_*`). In `mach`
the kind is the refusal's code with `_` written `-`, and there is no target field. The host builds the hint:
`kind = code with - written _`, for the codes in this list only; `target` as the last column says.

Every place 0.38.1 gave a hint (`hint(` in `studio.py`, the `{"kind": ...}` given to `HandoffError`, `NumberTaken` and
`lost_error` in `handoff.py`, `join.py` `before_ready`):

| Kind (code now) | 0.38.1 source | Raised by (host operations) | 0.38.1 target | Is it the act's own subject? | Code in Go now | How the host gets the target now |
| --- | --- | --- | --- | --- | --- | --- |
| `define_project` (`define-project`) | `studio.py:290` `Studio.load("project")` | Any act that needs the project before there is one: `project.set`, `epic.add`, `slice.new`, `slice.ready`, `slice.take`, `request.pick`, `principle.add`, `principle.publish`, `need.add`, `need.none`, `need.publish`, and others that load it | `null` | no target | `define-project` (`product/memory.go:24` `CodeNoProject`, `shape/memory.go:21`). | `null`. |
| `edit_project` (`edit-project`) | `studio.py:1082` `cmd_project_init` | `project.init` on a defined project | `null` | no target | `edit-project` (`brief/project.go:22`) | `null`. |
| `start_anyway` (`start-anyway`) | `studio.py:1112` `cmd_project_init` | `project.init` without `anyway` while GitHub cannot be read | `null` | no target | `start-anyway` (`brief/project.go:26`) | `null`. |
| `reopen_slice` (`reopen-slice`) | `studio.py:1502` `require_editable`, only when the slice is approved | `slice.set`, `slice.resume`, `slice.pause`, `slice.check`, `slice.link`, `slice.widen`, `slice.mock.add`, `slice.mock.remove`, `policy.accept`, `request.link`, `prd.draft`, `prd.confirm` | the slice | yes | `reopen-slice` for an approved slice (`product/memory.go:31`, `Memory.EditableSlice`); a superseded slice refuses `slice-not-editable` with no hint, as in 0.38.1. `request.link` checks through `brief.SetOrigin`. | The request's `slice_id`. |
| `reopen_slice` (`reopen-slice`) | `studio.py:1890` `mark_ready_once` (spec changed after approval); `handoff.py:384` `prepare` (already shipped exactly as it is) | `slice.ready` | the slice | yes, unless the slice was renumbered earlier in the same act (see below) | `reopen-slice` (`shape/handcmds.go:191`, `shape/handoff/ready.go:143`) | The request's `slice_id`. |
| `mark_ready` (`mark-ready`) | `studio.py:1920` `mark_ready_once` (ready folder); `handoff.py:412` `prepare` (GitHub) | `slice.ready` | **the dependency** that is not ready, not the slice asked about | **no** | `mark-ready` (`shape/handcmds.go:255`, `shape/handoff/ready.go:187`) | Lost. The message names it: "`<SLICE>` depends on `<DEP>`[, ...], which is (are) not ready yet." The first ID after "depends on" is 0.38.1's target. 0.38.1's "Mark `<DEP>` ready first." ends the message under `--app`, as it did in 0.38.1. With the subject as target the app would open the slice itself (`routeFor` `mark_ready`), not the dependency. |
| `renumber_slice` (`renumber-slice`) | `handoff.py:371` `prepare` (number taken), `handoff.py:860` `lose_slice` (made at the same moment) | `slice.ready`, reaching the app only when `mark_ready` gave up after 3 renumbers, or renumbering itself stopped (`studio.py` `carried`) | the slice under its number at that moment | not always: after a renumber in the same act it is the new ID (`SLICE-007` asked, `SLICE-009` named) | `renumber-slice` (`shape/handoff/ready.go:125`, `589`) | The request's `slice_id` only when nothing was renumbered first. Otherwise lost: the message says what MACH did ("... `<OLD>` is now `<NEW>`.") and names the slice. |
| `renumber_epic` (`renumber-epic`) | `handoff.py:485` `find_epic`, `handoff.py:566` `run` (epic made at the same moment) | `slice.ready`, as for `renumber_slice` | **the slice's epic** | **no** | `renumber-epic` (`shape/handoff/project.go:110`, `shape/handoff/ready.go:390`) | Lost. The message names the epic ("`<EPIC>` is already used on GitHub by another epic (#N)." or the same-moment sentence). The host can also read the slice's `epic_id` (`slice show`), but the epic may have been renumbered in the act. |
| `finish_ready` (`finish-ready`) | `handoff.py:517` `run` (saving stopped part way), `handoff.py:856` `lose_slice` (closing stopped part way) | `slice.ready` | the slice under its number at that moment | yes, unless renumbered earlier in the act | `finish-ready` (`shape/handoff/ready.go:312`, `582`) | The request's `slice_id`, with the renumber caveat. |
| `ready_without_mocks` (`ready-without-mocks`) | `join.py:605` `before_ready` | `slice.ready` without `without_mocks` | the slice | yes | `ready-without-mocks` (`projects/forshape.go` `BeforeReady`, joined as `shape.Needs.BeforeReady`). | The request's `slice_id`. |
| `reconcile` (`reconcile`) | `studio.py:2806` `reconcile_text` | `reconcile` with `target` (`project` or `EPIC-NNN`) and `take: theirs`, when GitHub's text is not in the form MACH writes | the target | yes | `reconcile` (`shape/handcmds.go:767`) | The request's `target`. |
| `share_stopped` (`share-stopped`) | none (0.53.0) | `share` | `null` | no target | `share-stopped` | `null`: sharing again, as asked before, finishes it. |
| `several_projects` | `handoff.py:2023` `several_hint`, carrying `issues: [{issue, url}]` | none | `null` | | | Nothing to carry: `several_hint` is never called in 0.38.1. Several project issues are a warning in answers (`warned`, `extra_issues`), never a refusal. The app's `shared/AppHint.tsx` branch for it cannot be reached from a refusal. |

The renumber caveat: `slice ready` gives the draft (or its epic) the next free number when someone else holds it and
carries on, up to 3 times, in one act (`studio.py` `mark_ready`). A refusal after that (`carried`) keeps the hint of the
error that stopped it, whose target is the slice's ID at that moment. With the subject as target, a hint after a
renumber names the old ID. The message always names the current one.

Hints the host makes itself are not affected: `choose_file_again` (`engine/ops_move.go` `notKept`), `interrupt_turn`
(`server/server.go` `writerBusy`), and the interview's `open_interview` and `take_over`.

No refusal without a hint in 0.38.1 uses one of these codes in Go. `reconcile` is raised only at `handcmds.go:767`.

## 5. The operations

92 operations (`register(Operation{...})` in `apps/studio/internal/engine/ops*.go`). In every row:

- **argv** is the same in 0.38.1 and now. 0.38.1's line was `python3 -I -B studio.py --project P --app <argv>`; the new one is
  `mach studio <argv> --app --json --project P` (for `idea add`, before the `--`; section 1).
- **Answer** is the operation's `result` in `web/packages/ui/src/api/types.ts` `interface Operations`; the type is in
  the file named (all in `web/packages/ui/src/api/`). The host passes the answer to the app whole; section 10 lists
  the fields of each type.
- **Host reads** is what Go code in `apps/studio` unmarshals from the answer.
- **Result**: "std" means exit 0 answer, exit 1 refusal, exit 2 usage, read as in section 2. Hints are named by kind
  (section 4). Every operation's verb is in the joined tree with its 0.38.1 flags.

### Workspace and project

| Operation | argv | Answer (file) | Host reads | Result |
| --- | --- | --- | --- | --- |
| `where` | `where` | `Where` (types.ts) | `interview_method`, `slice_template`, `spec_rules[]`, `intent_template`, absolute paths (`interview/claude.go` `ReadDirsFromWhere`, called at start-up from `cmd/mach-studio/main.go:142`) | std |
| `status` | `status` | `Status` (types.ts) | `project.project_id`, `project.name`, `project` may be null (`server/server.go` `session`; `server/interview.go` `needsConversationStart`) | std |
| `validate` | `validate` | `Validate` (types.ts) | none | `JSONOnFailure` today; section 2 |
| `refresh` | `refresh` | `Refresh` (types.ts) | none | std |
| `project.init` | `project init [--id=ID] --name=N --vision=V --outcome=O ... [--anyway]` | `ProjectInit` (types.ts) | none | std; `edit_project`, `start_anyway` |
| `project.set` | `project set [--name=N] [--vision=V] [--outcome=O ...] [--status=S]` | `{project: Project}` (types.ts) | none | std; `define_project` |
| `project.close-issue` | `project close-issue N` | `ProjectIssueClosed` (types.ts) | none | std |
| `project.join` | `project join [--batch N]` | `ProjectJoin` (types.ts) | none | std |
| `project.export` | `project export [--only-mine]` | `ProjectExport` (move.ts) | `file`: absolute, under `P/.factory/studio/export/`, named `mach-project-<id>-<YYYYMMDDTHHMMSSZ>[-N].zip` (`engine.ExportedFile`, `server/downloads.go` `recordProject`). Go writes exactly there (`projects/export.go:1375`, `1443`). The host adds `downloads`, `download_problem`. | std |
| `project.import` | `project import <kept file> [--plan \| --ready]` | `ProjectImportResult` (move.ts) | `imported` or `already` (bool) after a plain import (`ops_move.go` `importDone`); the host adds `kept: {sha256, name, bytes}` (`withKept`) | `JSONOnFailure` today; section 2 |
| `project.import.abandon` | `project import --abandon [<archive>]` | `ProjectImportSetAside` (move.ts) | `archive.sha256` (`ops_move.go` `setAsideKey`) | std |
| `project.imports` | `project imports [<ID>]` | `ProjectImportsList` or `ProjectImportsLookup` (move.ts) | none | std |
| `project.imports.ready` | `project imports ready [<which>]` | `ProjectImportsReady` (move.ts) | none | `JSONOnFailure` today; section 2 |

### Epics and slices

| Operation | argv | Answer (file) | Host reads | Result |
| --- | --- | --- | --- | --- |
| `epic.add` | `epic add --title=T --criterion=C ... [--for=F] [--demo=D]` | `{epic: Epic, scope_notes}` (types.ts) | none | std; `define_project` |
| `epic.set` | `epic set EPIC-NNN [--title=T] [--criterion=C ...] [--for=F] [--demo=D] [--status=S]` | `{epic: Epic, scope_notes}` (types.ts) | none | std |
| `epic.split` | `epic split EPIC-NNN --title=T --slice=S ... [--criterion=C ...] [--for=F] [--demo=D]` | `{epic, from_epic, moved, orders, github, warned, scope_notes, note}` | none | std |
| `epic.renumber` | `epic renumber EPIC-NNN` | `Renumber` (types.ts) | none | std |
| `epic.current` | today `epic current <EPIC-NNN\|N> --json`; now `epic current <EPIC-NNN\|N>` (global `--json`) | `EpicCurrent` (types.ts) | none | std; refuses `no-integration-branch` when this computer has no integration branch (section 9) |
| `epic.link` | `epic link EPIC-NNN --jira=KEY` or `epic link EPIC-NNN --no-jira` | `EpicLink` (types.ts) | none | std |
| `slice.new` | `slice new --epic=E --title=T [--depends-on=S ...] [--id=S] [--small --change=fix\|adjustment [--rule=R]]` | `SliceNew` (types.ts) | none | std; `define_project` |
| `slice.set` | `slice set S [--title=T] [--epic=E] [--depends-on=S ... \| --depends-on=none]` | `{slice: WorkOrder}` (types.ts) | none | std; `reopen_slice` |
| `slice.resume` | `slice resume [S]` | `SliceResume` (types.ts) | none | std; `reopen_slice` |
| `slice.pause` | `slice pause S --note=N` | `SlicePause` (types.ts) | none | std; `reopen_slice` |
| `slice.check` | `slice check S [--ready]` | `SliceCheck` (types.ts) | the whole answer, passed on as `check` by `server/drafts.go` `putDraft` (always without `--ready`) | `JSONOnFailure` today; section 2; `reopen_slice` |
| `slice.show` | `slice show S` | `SliceShow` (types.ts) | `slice.epic_id`, `editable`, `edit_refusal`, `paths.spec`, `paths.spec_name_pattern`, `paths.intent`, `spec.markdown`, `why.markdown`, `github.question` (`server/drafts.go` `showView`) | std |
| `slice.widen` | `slice widen S --why=W` | `SliceWiden` (small.ts) | none | std; `reopen_slice` |
| `slice.link` | `slice link S --jira=KEY` or `slice link S --no-jira` | `SliceLink` (types.ts) | none | std; `reopen_slice` |
| `slice.ready` | `slice ready S [--without-mocks]` | `SliceReadyAnswer` (types.ts) | none | std; `reopen_slice`, `mark_ready`, `renumber_slice`, `renumber_epic`, `finish_ready`, `ready_without_mocks`, `define_project` |
| `slice.reopen` | `slice reopen S` | `SliceReopen` (types.ts) | none | std |
| `slice.move` | `slice move S --before=S2 \| --after=S2 \| --first \| --last`, or `--to-epic=E [--before=S2 \| --after=S2 \| --last]` | `SliceMove` (types.ts) | none | std |
| `slice.take` | `slice take <N \| S>` | `SliceTake` (types.ts) | none | std; `define_project` |
| `slice.renumber` | `slice renumber S` | `Renumber` (types.ts) | none | std |
| `slice.mock.add` | `slice mock add S <staged picture> [--for=AC-NN] [--binding] [--note=N]` | `MockAdd` (types.ts) | none | std; `reopen_slice` |
| `slice.mock.remove` | `slice mock remove S <sha256 start>` | `MockRemove` (types.ts) | none | std; `reopen_slice` |
| `slice.mock.list` | `slice mock list S` | `MockList` (types.ts) | none | std |
| `reconcile` | `reconcile <S \| project \| EPIC-NNN> --take=mine\|theirs` | `Reconcile` (slice) or `ReconcileText` (project, epic) (types.ts) | none | std; `reconcile` |

### Requests and Jira

| Operation | argv | Answer (file) | Host reads | Result |
| --- | --- | --- | --- | --- |
| `request.list` | `request list` | `{requests: RequestsBlock, note, factory_authorized?}` (types.ts) | none | std |
| `request.show` | `request show N` | `{request: RequestShown, note, factory_authorized?}` (types.ts) | none | std |
| `request.pick` | `request pick N --epic=E --title=T [--also] [--small --change=fix\|adjustment [--rule=R]]` | `RequestPickResult` (types.ts) | none | std |
| `request.link` | `request link N S` | `{linked, request, note}` (types.ts) | none | std; `reopen_slice` |
| `request.met` | `request met N` | `{met, request, approved_slices, closed, note}` (types.ts) | none | std |
| `jira.export` | `jira export [--epic=E] [--state=ready\|all] [--flavour=cloud\|data-center]` | `JiraExport` (types.ts) | `file`, `readme`: absolute, `P/.factory/studio/jira/<set>/{mach-jira.csv, README.txt}` (`server/downloads.go` `exportView`, `readExported`). Go writes there (`shape/jira.go:495-511`). The host adds `downloads`. | std |
| `jira.keys` | `jira keys <staged csv> [--dry-run]` | `JiraKeys` (types.ts) | none | std |

### Principles, policies, PRDs

| Operation | argv | Answer (file) | Host reads | Result |
| --- | --- | --- | --- | --- |
| `principle.list` | `principle list` | `PrincipleList` (types.ts) | none | std |
| `principle.add` | `principle add --title=T --statement=S --reason=R` | `PrincipleChanged` (types.ts) | none | std; `define_project` |
| `principle.set` | `principle set PP-NN [--title=T] [--statement=S] [--reason=R]` | `PrincipleChanged` (types.ts) | none | std |
| `principle.retire` | `principle retire PP-NN` | `PrincipleChanged` (types.ts) | none | std |
| `principle.publish` | `principle publish` | `PrinciplesPublishResult` (types.ts) | none | std; `define_project` |
| `reconcile.principles` | `reconcile principles --take=mine\|theirs` | `ReconcilePrinciples` (types.ts) | none | std |
| `policy.list` | `policy list` | `PolicyList` (types.ts) | none | std |
| `policy.accept` | `policy accept S POL-x-NN --by=B --reason=R` | `PolicyAccept` (types.ts) | none | std; `reopen_slice` |
| `prd.import` | `prd import <staged document>` | `PrdImport` (types.ts) | none | std |
| `prd.list` | `prd list` | `{prds: PrdSummary[], factory_authorized}` (types.ts) | none | std |
| `prd.show` | `prd show PRD-NN [--lines=A-B]` | `PrdShow` (types.ts) | none | std |
| `prd.map` | `prd map PRD-NN --from=<staged map.json>` | `PrdStatus & {recorded, settlements_dropped}` (types.ts) | none | std |
| `prd.settle` | `prd settle PRD-NN --section=N --as=slice:KEY\|out-of-scope\|later [--reason=R]` | `PrdStatus & {settled}` (types.ts) | none | std |
| `prd.status` | `prd status PRD-NN` | `PrdStatus` (types.ts) | `prd.document_matches` (a bool, required), `prd.applied[]` (`server/interview.go` `prdConversationStart`) | std |
| `prd.apply` | `prd apply PRD-NN` | `PrdApply` (types.ts) | none | std |
| `prd.draft` | `prd draft S --from=<staged answers.json>` | `PrdAnswersResult & {recorded, cleared_earlier_confirmations}` (types.ts) | none | std; `reopen_slice` |
| `prd.confirm` | `prd confirm S [--accept=all\|1,3] [--discuss=2,4]` | `PrdAnswersResult & {confirmed}` (types.ts) | none | std; `reopen_slice` |

### Technical needs and designs

| Operation | argv | Answer (file) | Host reads | Result |
| --- | --- | --- | --- | --- |
| `need.list` | `need list` | `NeedList` (needs.ts) | nothing; success only, before the needs conversation (`server/interview.go` `needsConversationStart`) | std |
| `need.add` | `need add --kind=K --statement=S --why=W [--said-by=B --said-on=YYYY-MM-DD]` | `NeedChanged` (needs.ts) | none | std; `define_project` |
| `need.set` | `need set TN-NN [--statement=S] [--why=W] [--said-by=B] [--said-on=D]` | `NeedChanged` (needs.ts) | none | std |
| `need.retire` | `need retire TN-NN` | `NeedChanged` (needs.ts) | none | std |
| `need.none` | `need none --kind=K` | `NeedNothingToSay` (needs.ts) | none | std; `define_project` |
| `need.publish` | `need publish` | `NeedsPublishResult` (needs.ts) | none | std; `define_project` |
| `reconcile.needs` | `reconcile needs --take=mine\|theirs` | `ReconcileNeeds` (needs.ts) | none | std. `reconcile` is one leaf verb in Go (`shape/commands.go:347`), so `needs` is its positional, as `principles` is. |
| `design.list` | `design list` | `{designs: DesignSummary[], factory_authorized}` (needs.ts, types.ts) | none | std |
| `design.import` | `design import <staged document>` | `DesignImport` (needs.ts) | none | std |
| `design.show` | `design show DES-NN [--lines=A-B]` | `DesignShow` (needs.ts) | none | std |
| `design.settle` | `design settle DES-NN --conflict=N --as=stands\|design-is-wrong\|ask-engineer --reason=R [--by=B]` | `DesignSettled` (needs.ts) | none | std |
| `design.publish` | `design publish DES-NN` | `DesignPublished` (needs.ts) | none | std |

### Shape: ideas

| Operation | argv | Answer (file) | Host reads | Result |
| --- | --- | --- | --- | --- |
| `idea.add` | `idea add [--from-request=N \| --from-issue=N \| --from-fault=AUTO-...] -- <title>` | `IdeaAdded` (shape.ts) | none | std |
| `idea.list` | `idea list` | `IdeaBoard & {factory_authorized}` (shape.ts) | none | std |
| `idea.faults` | `idea faults` | `IdeaFaults` (shape.ts) | none | std |
| `idea.show` | `idea show IDEA-NNN` | `IdeaShow` (shape.ts) | `idea.stage`, a non-empty string (`server/interview.go` `ideaConversationStart`) | std |
| `idea.stage` | `idea stage IDEA-NNN exploring` | `IdeaStageResult` (shape.ts) | none | std |
| `idea.lookups` | `idea lookups IDEA-NNN --from=<staged lookups.json>` | `IdeaLookupsResult` (shape.ts) | none | std |
| `idea.renumber` | `idea renumber IDEA-NNN` | `IdeaRenumbered` (shape.ts) | none | std |
| `idea.publish` | `idea publish IDEA-NNN` | `IdeaPublished` (shape.ts) | none | std |
| `idea.size` | `idea size IDEA-NNN` | `IdeaSized` (shape.ts) | none | std |
| `idea.map` | `idea map IDEA-NNN --from=<staged map.json>` | `ShapeMapRecorded` (shape.ts) | none | std |
| `idea.settle` | `idea settle IDEA-NNN --outcome=O-N --as=slice:KEY\|out-of-scope\|later [--reason=R]` | `ShapeSettled` (shape.ts) | none | std |
| `idea.map-status` | `idea map-status IDEA-NNN` | `ShapeMapStatus` (shape.ts) | none | std |
| `idea.apply` | `idea apply IDEA-NNN [--change=fix\|adjustment]` | `ShapeApplied` (shape.ts) | none | std |
| `idea.change` | `idea change SLICE-NNN/RULE [--title=T]` | `IdeaChanged` (shape.ts) | none | std |
| `idea.chain` | `idea chain IDEA-NNN` | `IdeaChain` (shape.ts) | none | std |
| `brief.check` | `brief check IDEA-NNN` | `BriefCheck` (shape.ts) | none | std |
| `brief.show` | `brief show IDEA-NNN` | `BriefShow` (shape.ts) | none | std |
| `case.show` | `case show IDEA-NNN` | `CaseShow` (shape.ts) | none | std |
| `case.check` | `case check IDEA-NNN` | `CaseCheck` (shape.ts) | none | std |
| `verdict.record` | `verdict record IDEA-NNN --decision=go\|not-now\|no --reason=R` | `VerdictRecorded` (shape.ts) | none | std |
| `lookback.record` | `lookback record IDEA-NNN --outcome=O-N \| --assumption=A-N --result=R --note=N` | `LookbackRecorded` (shape.ts) | none | std |

## 6. Calls the host makes for itself

These use operations of section 5 through `Tx.Call` or `Engine.Do`, and change with them:

| Where | Operation | Reads |
| --- | --- | --- |
| `cmd/mach-studio/main.go:142`, start-up | `where` | the four skill file paths, to give the interviewer read access to their folders |
| `server/server.go` `session` | `status` | `project.project_id`, `project.name`; a failure is shown as the session's `problem` |
| `server/interview.go` `ideaConversationStart` | `idea.show` | `idea.stage` (refuses itself when `shaped`) |
| `server/interview.go` `needsConversationStart` | `status`, then `need.list` | `project.project_id`; `need.list` success only |
| `server/interview.go` `prdConversationStart` | `prd.status` | `prd.document_matches`, `prd.applied` |
| `server/drafts.go` `show` (draft routes) | `slice.show` | the `showView` fields |
| `server/drafts.go` `putDraft` | `slice.check` | the whole answer, as `check` |
| `server/server.go` op route, `Download` operations | `jira.export`, `project.export` | `file`, `readme`; `file` |

## 7. Commands the Claude conversations run

The interview bridge (`apps/studio/internal/interview/command.go`) does not call Product Studio itself. It gives
Claude allow and deny rules for `Bash(<python> <studio.py> <op>)` in every spelling (`Paths.prefixes`), and Claude runs
them. Each prefix becomes `mach studio ` (with the path of `mach` in each spelling the model may type). The verbs:

- Slice interview: `where`, `status`, `validate`, `refresh`, `slice resume S`, `slice check S [...]`,
  `slice pause S ...`, `slice set S ...`, and for a small change `slice widen S --by-rule R` (declared in Go,
  `brief/slices.go:54`).
- Shape conversation: the four above, `idea list`, `request list`, `principle list`, `policy list`, `epic current ...`,
  `idea show|brief show|brief check|case show|case check IDEA`, `idea lookups IDEA --from <file>`.
- Needs conversation: the four, `need list`, `design list`, `principle list`, `policy list`, `need add|set|none ...`,
  `design show ...`, `design map DES --from <file>` (declared in Go, `brief/design.go:107`).
- PRD conversation: the four, `prd list`, `principle list`, `policy list`, `prd status PRD`, `prd show PRD [--lines ...]`,
  `prd map PRD --from <file>`.

What changes for these: 0.38.1 always printed JSON (`studio.py` `emit`); `mach` without `--json` prints only an answer's
words where it has them (for example only the note of `idea show`, `idea lookups`, `brief check`). The skill's command
lines must add `--json` (or the verbs must print JSON for the model), and the exact allow rules (`slice resume %s`,
`idea show %s`, ...) must allow that spelling. `--project` is not needed: the conversation runs in the project's folder
and `cli.FindProject` finds it. `ContinueCommandFor` (`interview/capability.go`) decides the install from the script's
path, and needs another way once there is no `studio.py`.

## 8. Verbs: what the host calls that `mach` lacks

- Nothing. Every verb the host calls has the same words under `mach studio`, with the flags the host passes; each verb
  is declared once (`slice link`, `epic link`, `principle publish` and `need publish` are the brief side's,
  `request link` and `idea publish` shaping's).
- No verb new in `mach` is called by the host. The host does not call `acceptance record`, `replaced list|restore`,
  `design map` (only the needs conversation does) or `validate --policy`.

## 9. Fields mach does not give yet

The 38 gaps this section listed before the parts were joined were checked again on the joined tree. Most were closed
by the join itself; the rest were fixed in the Go answers, each with a test in `answers_fields_test.go`, and the keys
of every verb the host and the app read are compared with 0.38.1's in `answers_keys_test.go`. What is still missing:

**Needs from outside Product Studio, joined**

`studio.Commands(joined.Studio(tickets))` supplies the four functions owned by other parts of MACH. Nothing in the
program refuses `not-joined` for them any more; a test that builds the group with a need left nil still sees the
fields described as missing.

1. `Needs.EpicCurrent` (0.38.1: `run/scripts/current.py` `integration` and `report`, through `studio.py`
   `cmd_epic_current`): `joined.EpicCurrent`, intake's current report for the one epic at the integration branch (as
   `mach current --epic` compiles it). The answer has 0.38.1's keys: `epic_id`, `branch`, `commit`, `note`, `epic`,
   `notes`, `factory_authorized`. Without an integration branch it refuses `no-integration-branch` (with `--app`:
   "Nothing has been merged on this computer yet, ...").
2. `Needs.Shipped` (0.38.1: `intent/scripts/shipped.py` `read`): intake's `current.ForIntent`, the shipped rules at the
   integration branch's local head. `status` `slices[].shipped_moved`, `refresh` `shipped_moved`, `slice.resume`
   `shipped_rules`, the effects rows of `slice.check` and `slice.show`, `brief.check`, `idea.show` lookups and
   `idea.size` are made as 0.38.1 made them (`TestRefreshSaysWhichShippedRulesMoved`, `TestLookupsAreFilledForTheApp`).
3. `Needs.RiskFor` (0.38.1: the ticket station's `scans.risk_for`): the ticket station's `RiskFor`, which applies
   `internal/risk`; `idea.size` `high_risk` is determined.
4. `Needs.SharedSliceIDs` (0.38.1: `cell.shared_slice_ids`, `cell.shared_main_ref`): `work.SharedSliceIDs` through the
   ticket station, and `work.SharedMainRef` for whether origin's main was read; `project.import` sees slice numbers
   taken on origin's main branch and by tickets.

**Refusal hints the host builds from the code**

5. `slice.ready`: the `mark_ready`, `renumber_epic` and (after a renumber in the same act) `renumber_slice` and
   `finish_ready` hints had a target other than the slice asked about. A refusal carries no target, so those are lost
   (section 4 says how the host can read each from the message).

**Answers to Claude's conversations**

6. Without `--json`, an answer with words prints only its words (section 7). The conversations' command lines need
   `--json`, as the host's do.

**Not a gap**

- `status` `principles` for a project without principles: 0.38.1 gave it there only because `studio.py` `describe`
  reused the name `current` for a slice whose approval was withdrawn, which made the condition true. Go gives
  `principles` when the project has principles or has published them, as `describe` meant to.

Not Go gaps (the app's type and 0.38.1 already differ; listed so nobody "fixes" Go for them): `slice.pause`
`resume_with` is `null` with `--app` (TS says `string`); `project.import` `numbers_moved[].planned` and
`ready.stopped_at.slice` / `project.imports.ready` `stopped_at.slice` can be `null` (TS says `string`); `slice.ready`
also gives `renumbered`, `warned`, `replaced`, `building` and `request_updates`, which the type does not declare.

## 10. The answer types' fields

Every field the app's type declares (`?` optional; `|null` nullable), by type. Nested types are expanded once.

- `Where` (types.ts): project, workspace, specs_dir, interview_method, slice_template, spec_rules[], intent_template,
  is_git_repository.
- `Status` (types.ts): project|null {project_id, name, status, revision, vision, outcomes[], issue, url,
  changed_elsewhere? (SharedTextChanged: target, kind, issue, url, readable, theirs, note)}; same_id_twice?[] {kind, id,
  kept, others[], yours, note, urls?}; project_on_github?|null {issue, url, name, readable, read_at};
  approvals_withdrawn[] {artifact, kind, reason, at}; epics[] {epic_id, title, status, revision, acceptance_criteria[],
  issue, url, counts {total, by_progress, ready_or_further, ready_or_further_means}, tracking? {jira},
  changed_elsewhere?, same_moment? {issue, holder, by, at, issue_url?, holder_url?}}; slices[] {slice_id, title,
  epic_id, status, revision, open_questions (number), spec, has_intent, resume_note, dependencies[], editable,
  principles? {answered_under_older, older, unanswered, retired, note}, shipped_moved? {checked_at, now, problems[] {line,
  code, message}, note}, policies_changed?, tracking?, kind?, small? {change, shipped_rule, light_path, widened}, github
  (SliceGithub: saved, unfinished, issue, url, approved_by?, approved_by_you?, state_label, revision, changed_on_github,
  newer_elsewhere, number_taken, same_moment?, not_approved? {why, since, issue, revision, approved_by?, mocks?},
  question, question_note, shipped_issues[], times {marked_ready, building, question, shipped}, progress)}; github
  {repository, form, last_read, connected?}; ideas_on_github? {items[] {idea_id, issue, url, title, state?, brief,
  fenced?}, lacks}; from_github? {not_taken[], waiting[], kept_changed[], undecided?[]}; joined_note? {at, issue, url,
  text}; data_fields?[]; data_note?; current_slice; last_refreshed; github_updates_note?;
  github_updates_not_made_note?; structurally_valid; structural_errors[]; factory_authorized; suggested_next[]; saved
  {everything_saved, note, not_saved[] {kind, target, text}, github_check?}; order[] (OrderRow: epic_id, issue,
  slices[] {slice_id, title, in_workspace, issue, state_label}, on_github, github_order, github_read_at,
  matches_github, unfinished, taken_from_github, could_not_read, note); next_actions[] {kind, target, title, reason,
  related?[]}; principles? {active[], retired[], unpublished_changes, published (PrinciplesPublished: saved,
  unfinished, revision, sha256, approved_by, published_at, issue, url, github {revision, approved, approved_by,
  read_at}|null, newer_elsewhere, changed_on_github), slices_answered_under_older[], next}; prds?[] (PrdSummary);
  ideas? {ideas[], by_stage, counts, unreadable?, note}; needs? {active, retired, nothing_to_say, unanswered,
  unpublished_changes, published, adrs_behind[], next}; designs?[] (DesignSummary).
- `Validate` (types.ts): counts {epics, slices}, errors[], factory_authorized, project_id, valid, validation_scope.
- `Refresh` (types.ts): refreshed, problem, factory_authorized, shipped_moved?, principles_taken? {revision,
  approved_by?}, needs_taken? {revision, note}, ideas? {refreshed, repository?, issues?, problem?, changed_on_github[]},
  joined? (ProjectJoin), github {repository, refreshed, problem, refreshed_at, form, project_issue, project_url, epics,
  epic_urls, order[] (OrderRow), principles?, needs?, same_id_twice?, changed_elsewhere?[] (SharedTextChanged),
  text_taken?[], slices[] {slice_id, in_workspace, title|null, on_github[] {issue, state, state_label, revision,
  title|null, matches_approval, approved_by, question}, and every SliceGithub field}}.
- `ProjectInit` (types.ts): project {schema_version?, project_id, name, status, revision, vision, outcomes[]}, path,
  taken_from_github?, url?, github_not_checked?, note?, warned?[], extra_issues?[].
- `Project`, `Epic` (types.ts): Epic {schema_version, epic_id, project_id, revision, title, status,
  acceptance_criteria[], tracking?, serves?}.
- `ProjectJoin` (types.ts): joined, github {connected, checked, problem|null, repository?}, project|null {project_id,
  name|null, issue|null, url|null}, project_on_github?|null {issue, readable, url}, taken {project, principles, needs,
  epics[] {epic_id, issue, title}, slices[] {slice_id, issue|null, title?, state, approved_by?, epic_id?, not_approved?,
  warned?, was_version?, kept_yours?}, ideas[] {idea_id, issue, url, title, state?, brief, fenced?, lacks}}, updated?,
  already_here? {project, epics, slices}, not_taken?[] {id, what, issue, reason}, renumbered?[] {what, from?, to?,
  words?}, mocks_brought?, warned?, extra_issues?, remaining (number|null), only_on_their_computer?, project_words?,
  in_words?, note, factory_authorized.
- `ProjectIssueClosed` (types.ts): closed, kept (number|null), repository, url, note, factory_authorized.
- `Renumber` (types.ts): renumbered {from, to}, changed[], needs_approval_again[], structurally_valid,
  structural_errors[].
- `EpicCurrent` (types.ts): epic_id, branch, commit, note, notes[], factory_authorized, epic|null {epic_id, title,
  issue, slices[] {slice_id, title, issue, path, effects, notes}, in_force[], not_yet_reconciled[],
  no_longer_in_force[], not_applied[] {slice_id, problems[]}, conflicts[]}.
- `EpicLink` (types.ts): epic (Epic), already_ready[], factory_authorized, note. `SliceLink`: slice, jira,
  factory_authorized, note.
- `WorkOrder` (types.ts): schema_version, slice_id, project_id, epic_id, revision, title, status, dependencies[],
  open_questions[], spec_path, spec_sha256, tracking?, mocks?[], source?, origin?, serves?, kind?, small? {change,
  shipped_rule}, widened? {at, reason, rule}.
- `SliceNew` (types.ts): work_order, specs_dir, spec, spec_name_pattern, intent_path, slice (WorkOrder), ids {next[],
  reserved_without_spec[]}.
- `SliceWiden` (small.ts): widened, slice, small_change (kind, change, shipped_rule, light_path, widened, verdict?,
  widened_now?, note?, limits {requirements, scenarios, questions, changed_shipped_rules}, settings_notes?, method,
  questions_sentence?, rules?), factory_authorized, note.
- `SliceResume` (types.ts): the slice paths (work_order, specs_dir, spec, spec_name_pattern, intent), slice,
  resume_note, open_questions[], check (SliceCheck|null), ids, builders_question?, principles?, policies?,
  shipped_rules?, prd?, request?, idea?, small_change? (as in SliceWiden).
- `SlicePause` (types.ts): slice_id, saved, resume_with.
- `SliceCheck` (types.ts): slice_id, spec, errors[], warnings[], diagnostics?[] {severity, rule, line, section,
  message}, open_questions[], intent_problems[], prd_problems?[], serves_problems?[], shipped? {commit, branch, rules,
  notes[]}, counts? {invariants, functional_requirements, matrix_rules, scenarios}, title?, risk?, ready, status?,
  small_change?.
- `SliceShow` (types.ts): slice, editable, edit_refusal, paths {work_order, specs_dir, spec, spec_name_pattern,
  intent}, spec|null {path, name, markdown, model, findings[] {severity, rule, line, section?, message}}, why {exists,
  markdown, title, header, sections[] {heading, text, fields}}, check (SliceCheck), resume_note, github (SliceGithub),
  prd?, idea?, factory_authorized.
- `SliceReadyAnswer` (types.ts): ready, slice, revision, risk, counts, warnings[], factory_authorized, note,
  small_change?, shared_text?[]; on GitHub saved_to, issue, url, follows, epic_issue, project_issue, approved_by, mocks?;
  in the folder saved_to, folder, files[], why_folder, ways_on[]; widened instead: ready false, widened, slice,
  small_change, risk, counts, warnings, note.
- `SliceReopen` (types.ts): reopened, slice, github {where, issue?, building?, question?, shipped?}, note,
  factory_authorized.
- `SliceMove` (types.ts): moved, epic_id, position, order (OrderRow), github, note, factory_authorized.
- `SliceTake` (types.ts): taken, already_in_workspace, slice, issue, url, note, factory_authorized.
- `Reconcile` (types.ts): reconciled, took, github_version, approvals_withdrawn[], note. `ReconcileText`: reconciled,
  took, issue, note, factory_authorized.
- `MockAdd` (types.ts): slice, mock (DesignMock: sha256, format, width, height, bytes, for, binding, note),
  factory_authorized, note. `MockRemove`: slice, removed, factory_authorized, note. `MockList`: slice_id, mocks[]
  (DesignMock with file, problem), limit, factory_authorized.
- `RequestsBlock` (types.ts): repository, refreshed, refreshed_at?, problem, truncated, truncated_note?,
  updates_waiting?, updates_waiting_note?, could_not_update?[], could_not_update_note?, items[] {number, url,
  title|null, truncated, state, not_accepted_reason, labelled_by, picked_up_by, picked_up_here, slices,
  changed_since_pickup, pending_writes, text_is_data?, idea_template?}.
- `RequestShown` (types.ts): the item's fields without title, fenced?, sha256?, text_shown, text_note?, idea? {parts[]
  {part, heading, fenced, sha256}, open_questions, note}.
- `RequestPickResult` (types.ts): slice, picked, request? {number, repository, url, kept_here, fenced?, sha256?,
  changed_since_pickup, note, questions_to_ask_first?}, github_updates? {made?, waiting?, note}, used_cached_request?,
  note, factory_authorized?.
- `JiraExport` (types.ts): folder, file, readme, flavour, state, epic, counts {epics, stories}, exported[], left_out[]
  {id, reason, jira?}, cut[], factory_authorized, note. `JiraKeys`: dry_run, rows_read, linked[], already_linked[],
  needs_reopening[], unmatched[], refused[], epics_with_ready_slices, factory_authorized, note.
- `PrincipleList` (types.ts): principles[] {id, title, statement, reason, status, revision}, note, factory_authorized,
  active[], retired[], unpublished_changes, published (PrinciplesPublished), slices_answered_under_older[], next|null.
- `PrincipleChanged` (types.ts): principle, warnings?[], published, factory_authorized, note.
- `PrinciplesPublishResult` (types.ts): published, saved_to, revision, sha256, active, factory_authorized, note; GitHub
  form issue, url, approved_by; folder form folder, why_folder, files[], ways_on[].
- `ReconcilePrinciples` (types.ts): reconciled, took, github_version, note, factory_authorized.
- `PolicyList` (types.ts): reads_only, dir, commit|null, packs[] {id, pack, file, title|null, owner|null,
  owner_handle|null, status, applies_to[], digest, short, binding, problems[], statements[] {id, text}}, problems[],
  slices_answered_under_older {changes[], note}, factory_authorized, note.
- `PolicyAccept` (types.ts): accepted, slice_id, by, open_left[], owner_check, owner_check_note, factory_authorized,
  note.
- `PrdSummary` (types.ts): prd_id, name, format, sha256, line_count, sections, document_matches, mapped,
  slices_mapped?, not_covered?, applied?.
- `PrdImport` (types.ts): imported, already_imported?, prd (PrdSummary), sections?[], factory_authorized, note.
  `PrdShow`: prd, sections[], fenced, sha256, lines, truncated, note, factory_authorized.
- `PrdStatus` (types.ts): prd, factory_authorized, note, sections?[] {n, title, lines}, coverage?[] {n, title, lines,
  cited_by[], state, settled? {as, slice?, at, reason?}}, not_covered?, can_apply?, map|null {revision, epics[] {key,
  title, criteria[]}, slices[] {key, title, scope, epic, depends_on[], cites, lines, slice_id|null, status?, answers?
  {pending[], accepted[], discuss[]}|null}, applied}. `PrdApply` adds applied, made {epics[], slices[]}, kept {epics[],
  slices[]}, missing[], numbers_from_github? {checked, problem|null}.
- `PrdAnswersResult` (types.ts): slice_id, answers[] {n, kind, kind_words, question, answer|null, cites, state},
  pending[], accepted[], discuss[], factory_authorized, note.
- `NeedList` (needs.ts): needs[] {need_id, kind, statement, why, status, revision, said_by?, said_on?}, kinds[] {kind,
  question, needs[], nothing_to_say}, note, factory_authorized, active[], retired[], nothing_to_say[], unanswered[],
  unpublished_changes, published (PrinciplesPublished), adrs_behind[] {adr|null, file, need_id, served_revision,
  revision_now}, next|null.
- `NeedChanged` (needs.ts): need, warnings?[], published, factory_authorized, note. `NeedNothingToSay`: kind,
  nothing_to_say, changed, published, factory_authorized, note.
- `NeedsPublishResult` (needs.ts): published, saved_to, revision, sha256, folder, files[], active, unanswered[],
  ways_on[], factory_authorized, note; GitHub form issue, url, approved_by; folder form why_folder?.
- `ReconcileNeeds` (needs.ts): reconciled, took, github_version, note, factory_authorized.
- `DesignSummary` (needs.ts): design_id, name, format, sha256, line_count, sections, document_matches, mapped, topics?,
  other?, conflicts?, unsettled?, published?, unpublished_changes?.
- `DesignImport` (needs.ts): imported, already_imported?, design, sections?[] {n, title, level, start, end,
  heading_only}, factory_authorized, note.
- `DesignShow` (needs.ts): design, sections[], fenced, sha256, lines, truncated, note, topics_to_map[] {topic, means},
  factory_authorized, map|null {revision, topics {state, lines?, summary?, missing?}, other[] {lines, summary,
  applies_to[]}, conflicts[] {n, lines, against, note, settled?, reason?, by?, at?, settled_means?}, unsettled[],
  published {sha256, at, revision}|null, unpublished_changes}.
- `DesignSettled` (needs.ts): settled {n, against, settled, reason, by, at}, settled_means, unsettled[], design,
  factory_authorized, note. `DesignPublished`: published, changed, folder, files[], design, ways_on[],
  factory_authorized, note.
- `IdeaRow` (shape.ts, in `IdeaAdded`, `IdeaBoard`, `IdeaShow`): idea_id, title, stage, stage_words, source {kind,
  number?, ticket?, rule?}, created, revision, has_brief, brief_checked, brief_passes, has_case, verdict
  (IdeaVerdict|null: decision, by, at, revision, holds, stale, reason?, brief_sha256?, stale_note?), route|null,
  made|null, github {saved, unfinished, issue, url, state, up_to_date, changed_on_github, changed_after_verdict,
  verdict_on_github, number_taken, other_issues, last_read}, next {kind, sentence}.
- `IdeaAdded` (shape.ts): idea, note, factory_authorized. `IdeaBoard`: ideas[], by_stage, counts, unreadable?.
  `IdeaFaults`: faults[] {ticket, summary|null, occurrences|null, last_seen|null, idea_id|null}, note,
  factory_authorized.
- `IdeaShow` (shape.ts): idea, source {kind, words, number?, url?, ticket?, rule?, fenced?, sha256?, text_shown?,
  parts?[]}, lookups|null {recorded_at, shipped_commit, counts, ids, fenced, sha256, items?}, brief {exists, passes,
  errors, warnings, revision, path, changed_since_check}, case {exists, path, passes?, answered?, not_answered?, open?},
  verdict|null, route|null, made|null, lookback|null, acts {verdict, go, size, look_back} each {allowed, why}, note,
  verdict_note, factory_authorized.
- `IdeaStageResult` (shape.ts): idea_id, stage, changed, note, factory_authorized. `IdeaLookupsResult`: idea_id,
  lookups, note, factory_authorized. `IdeaRenumbered`: renumbered {from, to}, factory_authorized.
- `IdeaPublished` (shape.ts): published, saved_to, revision, state_label, note, factory_authorized, renumbered? {from,
  to}; GitHub issue, url, verdict_posted, by; folder folder, why_folder.
- `IdeaSized` (shape.ts): idea_id, route, route_words, why, counted {outcomes, capabilities, shipped_rules,
  shipped_rules_looked_up, high_risk_areas|null, high_risk_not_determined, principle_concerns, policy_concerns},
  touches {outcomes, capabilities, shipped_rules}, high_risk {basis, areas[] {area, rules, files, file_count},
  not_determined, count|null, not_determined_note?}, concerns {principles, policies}, rule, note, factory_authorized.
- `ShapeMapStatus` (shape.ts): idea_id, stage, route|null {route, why, at, revision, brief_sha256, details?, counted?,
  words, holds, stale, stale_note?}, map|null {revision, route, epics[] {key, title, criteria}, slices[] {key, title,
  scope, epic, depends_on, outcomes, cites, slice_id|null, status|null}, applied, mapped_at}, coverage?[] {outcome,
  carried_by, state, settled? {as, slice?, reason?, at}}, not_covered?, blockers?, can_apply, note,
  factory_authorized. `ShapeMapRecorded` adds recorded, settlements_dropped. `ShapeSettled` adds settled {as, slice?,
  reason?, at, outcome}. `ShapeApplied` adds applied, made {epics, slices}, kept {epics, slices}, missing,
  small_change? {change, shipped_rule|null}, numbers_from_github? {checked, problem|null}.
- `IdeaChanged` (shape.ts): idea_id, rule, stage, lookups, brief (string), note, next, factory_authorized.
  `IdeaChain`: the full type in shape.ts (it reads the brief's `sha256`, `assumptions[].state` and `route|null`).
- `BriefCheck` (shape.ts): idea_id, revision, new_revision, stage, passes, errors, warnings, findings[] {severity, rule,
  line, message}, counts {outcomes, assumptions, open_questions, shipped_rules, capabilities}, verdict|null, note,
  factory_authorized.
- `BriefShow` (shape.ts): idea_id, revision, changed_since_check, sha256, text, model {title|null, problem|null,
  who_has_it|null, outcomes[] {id, text, how_we_would_know|null, line}, not_doing|null, assumptions[] {id, text, state,
  confirmed_by|null, confirmed_on|null, line}, open_questions, risks|null, touches {capabilities[] {name, epic_id},
  shipped_rules}, sections}, passes, findings, verdict, factory_authorized.
- `CaseCheck` (shape.ts): idea_id, passes, errors, warnings, findings, verdict_note, factory_authorized, model {title,
  customer, customer_sentences, questions[] {id, question, state, answer, line}, answered, not_answered, open}.
  `CaseShow` adds text.
- `VerdictRecorded` (shape.ts): idea_id, verdict (IdeaVerdict), replaced|null {decision, by, at, revision, reason,
  brief_sha256}, stage, recorded_without_github, why_no_login?, note, factory_authorized.
- `LookbackRecorded` (shape.ts): idea_id, item, result, by|null, shipped_slices, comment {posted, issue?, why?, by?},
  waiting, note, factory_authorized.
- `ProjectExport` (move.ts): exported, file, bytes, sha256, counts, left_out[], warnings[], stays_behind[], note,
  factory_authorized, from_here? {count, ids}, from_github? {count, ids}, github? {checked, problem, read_at},
  not_included?[] {id, what, issue, reason}, chosen?[] {id, used, issue, note}, in_words?; the host adds downloads,
  download_problem.
- `ProjectImportResult` (move.ts), one of: the plan (shared fields, plan, resuming?, writes, note; the host adds kept);
  done (shared fields, imported, resumed, placed, already_there, kept_yours[] {file, id, how, words},
  structural_errors, numbers_moved[] {id, planned, now}, record, note, ready? (ProjectImportsReady)); already (already,
  imported, plan, archive {file, sha256}, mode, into_project, from_project, map, finished_at, note). The shared fields:
  archive {file, sha256, exported_at?, mach_version?}, mode, into_project, from_project, from_project_name?, map,
  renumbered, why_numbered, numbers_note, notes, counts, slices[] {from, to, title, epic, was, was_words, status_here,
  revision_there?}, superseded, check_by_hand, not_in_archive, links_dropped, needs_none_left_behind, shipped_rules,
  same_principles, after, left_behind {jira?, epic_jira?, requests?, accepted_concerns?}, factory_authorized,
  ready_in_source? {slices, count, held_back, words}, principles_not_assessed?[] {slice, principle, file, how},
  principles_aligned?, dependencies_added?, renumbered_on_resume?.
- `ProjectImportSetAside` (move.ts): set_aside, archive {file, sha256}, from_project|null, brought_in[] {id, was|null,
  files}, numbers_released, record, note, factory_authorized.
- `ProjectImportsList` (move.ts): imports[] {file, archive_sha256, mode, from_project, from_project_name,
  into_project, started_at, finished_at, set_aside_at, counts}, reads_only, note. `ProjectImportsLookup`: identifier,
  found[] {from, to, from_project, from_project_name, finished, words}, reads_only, note.
- `ProjectImportsReady` (move.ts): marked_ready[] {slice, saved_to?, issue?, folder?, warnings?}, already_ready,
  stopped_at {slice, reason}|null, left, not_ready_in_source, record?, complete, note.

## 11. Where the answers still differ from 0.38.1

`web/fixtures` were regenerated from `mach` and compared with MACH 0.38.1 (`skills/studio/scripts` at tag `v0.38.1`) run
on the same scenarios. Apart from times, digests, commit hashes and temporary folders, these differences remain, each
meant:

- **Exit codes.** `validate`, `slice check`, `project import --ready` and `project imports ready` answer exit 0 with their
  own `valid`, `ready` or `complete` (section 2).
- **A refusal's next step in the app.** With `--app`, the next step ends the message, as in 0.38.1. Where 0.38.1 gave no
  next step and `mach` has one, the app now reads it too ("IDEA-001 has no brief yet. Write it first."), and an idea's
  `acts.*.why` says the same as the refusal would. A few sentences are worded differently (wording is free).
- **`project set --status` and `epic set --status`** outside their choices are a usage error (exit 2), as argparse's
  choices made them in 0.38.1.
- **Risk.** `idea size` and the route's `high_risk.areas` say where a rule is enforced (the owner's rule for risk), so
  the areas' words and order differ.
- **The skills' files.** `where` and a small change's `method` name the installed skill's files under
  `.claude/skills/mach-*`, or "" where the skill is not installed (the scenarios install none).
- **The version.** An archive's `mach_version` is the project's install record; a development build without one
  writes null, so `project import`'s `archive.mach_version` is null in the scenarios, and an export's bytes differ.
- **Data fences.** The shipped rules' fence has no em dash.
- **Wording.** `principle list`'s note; the secret-text refusal of a look-back.
- **`status` `principles`** for a project without principles (section 9, "Not a gap").
- **`slice ready`'s `shared_text`** names the project text taken from GitHub even when marking ready renumbered the epic
  and tried again; 0.38.1 lost that note with the first try.
- **`slice show`'s `spec.model`** lists every section, `invariants` included, as the shared spec reader gives it.

## 12. Sharing a plan before anything is ready (0.53.0)

New verbs. Each is std (section 2) and takes `--app`. All are the product manager's acts, on their word, except
`status --mine` and `share --dry-run`, which change nothing. The host registers them as the operations `share.preview`
(`{slice_id?, epic_id?}`, always `--dry-run`), `share` (`{slice_id?, epic_id?, confirm?}`), `unshare` (`{slice_id}`),
`slice.assign` (`{slice_id, to}`), `slice.unassign` (`{slice_id}`), `slice.placeholder` (`{confirm?}`, always
`--from-reserved`), `slice.adopt` (`{slice_id, epic}`) and `status` with `{mine: true}`. The first five reach GitHub;
`slice.placeholder` and `slice.adopt` stay on this computer. The interviewer runs none of them. A `share-stopped` refusal carries the hint `{kind: "share_stopped",
target: null}` (section 4): sharing again finishes it.

| Verb | argv | Answer |
| --- | --- | --- |
| share | `share [S \| --epic=E] [--dry-run] [--confirm]` | Written: `{shared: true, items[], skipped[], made, changed, epics_made, slices_made, renumbered[] {from, to}, warned?[], note, factory_authorized}`. Not written (a preview, more than 20 issues to make without `--confirm`, or nothing to share): `{shared: false, dry_run, needs_confirm, made, changed, epics_made, slices_made, project_made, items[], skipped[], renumber[] {kind, id, holder}, note, factory_authorized}`. `items[]` {slice_id, epic_id, action (make, change, unchanged, renumber, after_epic), issue\|null, url\|null, stage (proposed or adopted), done}; `skipped[]` {slice_id, reason}. The note says the count plainly ("This makes 118 issues on GitHub: 25 epics and 93 slices."). Refuses `share-needs-github` (GitHub cannot be used here), `share-stopped` (part way: the message names what reached GitHub and what is still only on this computer; sharing again finishes it), `no-epic`, `no-slice`, `epic-set-aside`, `already-ready`. |
| unshare | `unshare S` | `{unshared, issue, note, factory_authorized}`. Refuses `not-shared`, `not-a-proposal`, `github-unreachable`. |
| slice.assign | `slice assign S --to=LOGIN` (`--to=me`: the account signed in) | `{slice_id, assigned_to\|null, issue, on_github, problem\|null, was[], warned?[], note, factory_authorized}`. A slice only on this computer is shared first, said first in the note; `slice_id` is its number after sharing (a number GitHub holds for something else moves it to the next free one). A login GitHub will not take answers `on_github: false` with `problem` saying what to do; it is kept here as intended. Refuses `not-a-login`, `no-slice`, `not-on-github` (marked ready elsewhere and never saved to GitHub), `assign-needs-github` (`--to=me` with no GitHub). |
| slice.unassign | `slice unassign S` | as `slice.assign`, with `assigned_to: null`. Refuses `not-assigned` for a slice only on this computer. |
| slice.placeholder | `slice placeholder --from-reserved [--confirm]` | `{placeholders[] {id, feature, reserved_by, epic_id\|null, made}, made, needs_confirm, note, factory_authorized}`. Without `--confirm` it lists only. |
| slice.adopt | `slice adopt S --epic=E` | `{adopted, epic_id, slice (WorkOrder), from (integration_branch or project_folder), path, commit\|null, shipped, note, factory_authorized}`. Refuses `already-here`, `on-github`, `no-spec`, `no-epic`. |
| status --mine | `status --mine` | `Status`, its `slices[]` only those assigned to the account, and `mine {login\|null, note}`. |

`slice move S --to-epic=E` and `epic split E --slice=S ...` bring in a slice written before Product Studio by themselves
(where they refused `not-here` before): `slice move` answers `from_epic: null`, `from_order: null` and `adopted {from,
path, shipped}`; `epic split` answers `adopted[]` beside `moved[]`.

`epic set E --status=deferred` takes the epic's shared drafts off GitHub and answers `unshared[]` and a `note`.

### New fields

- `Status`: `not_shared {epics[], slices[], note|null}` (what is only on this computer; `note` is the one sentence, for
  example "25 epics and 93 slices are only on this computer. Share them so the team can see and refine them."). Each
  `slices[]` row: `shared` (SharedView or null) and `assigned_to` (login or null), also inside `github`. Each `epics[]`
  row: `shared` (bool: it has an issue) and `assigned` (login to how many of its slices are assigned to them).
  `next_actions[].kind` gains `share_plan` (related: the epic and slice IDs only on this computer), offered when the
  repository is on GitHub. `slices[].github.progress` is `shipped` for a slice brought in from before Product Studio.
- `SliceGithub` (every slice view, in `status` and `refresh`'s `github.slices[]`): `shared` {issue|null, url|null, at,
  by_you, stage, digest, revision, unshared_changes, withdrawn|null {at, issue, by_you, changed_here}}, null when the
  slice is not on GitHub before it is ready; `assigned_to` (login or null: the assignment made here, else GitHub's
  first assignee); `assignment` {to, at, on_github, problem|null, waiting?} or null. For a shared draft
  `newer_elsewhere` means changed on GitHub since this workspace last wrote or took it.
- `ProjectJoin`: `withdrawn?[] {slice_id, issue, words}` (shared drafts their author took off GitHub; the copy here
  stays); `taken.slices[].state` gains `shared`.
- `WorkOrder` (product/slices/SLICE-NNN.json): `adopted?` {at, commit|null, from, path, shipped}.

### On GitHub

A shared slice's issue is labelled `mach:slice` and `mach:proposed`, never `mach:ready`, and has no approval comment.
Its marker ends with ` stage=proposed`; then a fixed line saying it is shared before it is ready, then `## Why` and
`## Draft specification (not approved by product)`, or, with nothing drafted, a fixed placeholder line. Marking it
ready rewrites the same issue as a ready slice (no stage), takes `mach:proposed` off and puts `mach:ready` and the
approval on. A slice brought in from before Product Studio that has shipped is shared as a closed issue labelled
`mach:shipped`, its marker ending ` stage=adopted`.

### Records

`.factory/studio/issues.json`: each slice entry may hold `shared` {issue, at, by|null, stage, revision, digest,
title, spec_sha256, why_sha256, withdrawn?} and `assigned` {to, at, on_github, problem|null, waiting?}; `seen.login` is
the account this workspace last wrote as; each `seen.slices[]` row may hold `stage`, `sig` and `assignees[]`.
