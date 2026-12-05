# Records written by MACH 0.38.1

Each folder here is a project as MACH 0.38.1 left it at one point in a ticket's life. The records were written by
the real 0.38.1 scripts (tag `v0.38.1`), driven by the helpers the 0.38.1 tests use, with their stand-ins for `gh`,
`claude` and the project's test command. `testkit.Fixture(t, name)` makes one into a scratch project;
`testkit.Fixtures()` lists them.

## What a fixture holds

- Every file under the project that Git does not hold as committed: the `.factory` folder, ignored by these
  projects, and anything untracked or changed in a working copy. A working copy's committed source files are left out.
- Tracked files that records name, even when unchanged: `specs/`, `docs/` (decision records under `docs/adr`, change
  records under `docs/changes`), `product/` and anything tracked under `.factory`, in the project's own folder and in
  each working copy (`.factory/worktrees/<ticket>/repo/...`).
- `git.json`: every object in the repository (blobs as text, trees as base64, commits as text), every ref, the branch
  the project's own folder had out, its `user.name` and `user.email`, and each working copy (path, branch, commit and
  its sparse-checkout patterns). `Fixture` writes the objects back as they were, so every commit ID a record names is
  real, under the same ID; nothing in a record is stale. `about` says what the fixture is. Where the project had a
  GitHub remote, `remotes_not_recreated` names it; `Fixture` adds no remote, so nothing can reach the network, and
  the remote-tracking ref (`refs/remotes/origin/main`) is kept as a plain ref.

Absolute paths were replaced with placeholders, which `Fixture` substitutes:

| Placeholder | Was | Becomes |
|---|---|---|
| `@@PROJECT@@` | the project's own folder | the scratch project's folder |
| `@@SCRATCH@@` | the folder the project sat in (findings files and stand-ins a test wrote beside it) | the scratch project's parent folder |
| `@@MACH@@` | the 0.38.1 checkout the scripts ran from | `<parent>/mach-0.38.1`, which does not exist |
| `@@PYTHON@@` | the Python that ran the project's test commands | `python3` |
| `@@PYTHONHOME@@` | that Python's own folder, in tracebacks quoted in test output | left as it is |

The computer's name (`runner.json`'s `machine`) is `fixture-machine.local`. Test output that 0.38.1 cut short in the
middle of a temporary path still holds the start of it (`/private/var/folders/`) in `build.json`.

Times, commit IDs, the Factory's IDs and digests change each time the fixtures are written again.

Because `Fixture` puts this machine's paths where the placeholders were, a log that held one (the evidence logs
`consumer-run.log`, `test-suite.log`, ...) no longer has the bytes 0.38.1 hashed: the SHA-256 digests that
`evidence/summary.json` and `evidence/results.json` record for the evidence files do not match them. A test that needs
those digests to hold (review's start and merge refuse evidence that changed after verification) calls
`p.Redigest("LOCAL-001")` after `Fixture`, which records them again from the files as they are.

## The fixtures

The first eight are one ticket, `LOCAL-001` (slice SLICE-001, "Invite a teammate by email", Medium risk, five tasks),
in a small Python project whose main branch has one commit with an accepted baseline decision record
(`docs/adr/0000-test-project-baseline.md`). The ticket's working copy is `.factory/worktrees/LOCAL-001/repo`, a sparse
worktree on `feature/LOCAL-001`.

**groomed.** `cell.py open`, the spec committed on the ticket's branch, `intent.md` written, and `cell.py finalize`:
the spec is approved and fingerprinted (`spec.json`, `spec.md`), stage `spec-ready`. No plan.

**planned.** As groomed, then `plan.md` written and accepted by `cell.py check-plan`: stage `planned`, the decision
records the plan stands under copied to `adrs/`.

**building.** As planned, with a Gold readiness audit (`.factory/audit-report.json`), then `build.py start` and tasks
T01 (red) and T02 (green) done, each a commit on the ticket's branch. T03 to T05 open; stage `building`.

**built.** As building, then T03 to T05 done and `build.py finish`: stage `built`, `build-report.json` written.

**verified.** As built, then `verify.py start`, every target recorded as passing with `evidence/consumer-run.log`, and
`verify.py finish`: stage `verified`, `evidence/summary.json` PASS.

**review-round-1.** As verified, then `review.py start` (round 1: `packet.json`, `diff.patch`) and the three votes
submitted, architecture and product each with one blocker finding. Not yet tallied, so the stage is still `verified`.

**revising.** As review-round-1, then `review.py tally` (REJECTED: two of three seats rejected), `build.py revise` with
round 1's findings, and one revision task added (R1-T01, docs) and not yet done. Stage `building`, loop 1. (The
verify station moves the earlier evidence to `evidence/previous-1/` when it starts again; see approved.)

**approved.** As revising, then R1-T01 done, finished, verified again, and review round 2 approved by all three seats:
stage `approved`, review APPROVED, waiting to merge.

**merged.** As approved, then `merge.py run --by-person`: the change record `docs/changes/LOCAL-001.md` committed on
the ticket's branch, the branch merged into main, stage `merged`. Not cleaned up: the ticket's folder and working copy
are still there.

**awaiting-human.** The same ticket made High risk (cell.json `risk`) after grooming, then built, verified and approved
by all three seats in review round 1. A person's approval is required, so the stage is `awaiting-human`.

**stopped.** The same ticket with `review.max_loops` set to 2 in `.factory/config.json`. Review round 1 rejected
(architecture and product), revised and verified again; round 2 rejected the same way. No rounds are left, so the
tally escalated (ESCALATE) and the stage is `blocked`, waiting for a person.

**parked.** The same ticket building, T01 and T02 done, then parked by a person: `cell.py park --by "Dana Smith"
--why "..."`. cell.json holds `parked` (by, at, why, via, stage); the stage stays `building`; lifecycle.jsonl holds
`ticket.parked`.

**lanes-open.** The ticket with a plan in two lanes (T01 and T02; T03 and T04) and T05 after them, in a project that
also commits `.claude/settings.json` and `.mcp.json`. `build.py start`, `lanes-open` (holder `aaaa...`), lane L1 built
through (T01, T02), lane L2 part way (T03 done, T04 open). Each lane is its own sparse worktree under
`.factory/worktrees/LOCAL-001/lanes/<lane>/repo` on `mach-lane/LOCAL-001/<lane>`, with its own `lane.json`.

**small-change.** An engineer's own small change: `cell.py open LOCAL-001 --small`, Low risk, a one-message spec
("Clearer expired invitation message"), finalized and planned with two tasks. Still small after the plan: cell.json
`kind` is `small`, stage `planned`.

**factory-enabled.** An engineer's clone of a shared repository (`acme/team-space`, Product Studio's stand-in GitHub
remote), with `factory.max_parallel` 3 and the audit gate off. Three slices (SLICE-001 to 003) were marked ready as
GitHub issues 2, 3 and 4 in the stand-in `gh`, and one `/mach pull` took them in (`.factory/intake/ledger.json`,
`events.jsonl`, `received/`), made a ticket for each (`.factory/worktrees/2`, `3`, `4`, stage `spec-ready`) and handed
them to the Factory (supervised, enabled by pull). The authorization pull wrote, `.factory/local/runner.json`, is
bound to the machine and folder it was written on, so it is not kept here: a test that needs one writes it, or runs
`mach factory start`. The supervisor's start was only recorded; none ran.

**waiting-on-dependency.** The same kind of clone, the audit gate on. SLICE-001 (issue 2) and SLICE-002 (issue 3,
depending on issue 2) marked ready, then one `/mach pull`: both are in the intake ledger, SLICE-001 has a ticket
(`.factory/worktrees/2`) and runs here, and SLICE-002 waits for SLICE-001 to be built and merged
(`dependency.blocked` in `events.jsonl`). It has no ticket folder yet: 0.38.1 does not open one for a slice that waits.

## How they were written

Once, by MACH 0.38.1 itself: the tag `v0.38.1` was taken out of this repository with `git archive` into a temporary
folder, and that copy's station scripts were run there on Homebrew's Python, through the same helpers and stand-ins
the 0.38.1 tests use. After each point in the ticket's life, the project's MACH files were copied into the fixture's
folder with the placeholders above, and its Git objects and refs into `git.json`.

They are not written again. They hold what 0.38.1 wrote, which does not change; a test that needs another point in a
ticket's life starts from the nearest fixture and carries the ticket on with `mach`.
