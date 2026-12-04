# Build brief: LOCAL-001 (Invite a teammate by email)

MACH's build station wrote this from the ticket's own files, as a reading aid. It is not the authority: plan.md, spec.json, the contracts and the ADR copies in adrs/ are, and every gate holds as before. Every ADR below binds exactly as its file says. Read it once at the start; read a full ADR, a contract or a plan section only when the task in hand needs it.

## Architecture decisions in force

None: the plan was made under no ADR that applies to it.

## The plan's engineering decisions

- None.

## Contracts

None: the plan lists no contract.

## Commands

- Tests: `@@PYTHON@@ -m unittest discover -s tests` (the station runs it; never run it yourself).
- One task's tests alone: `build.py try LOCAL-001 <task>` (in a lane, add `--lane <L>`); it records nothing.
- Lint: none recorded.
- Each task: `build.py next LOCAL-001` names it, its files and its spec text; complete it with the step it names.

## Rules a builder most often needs

- Test first: a [test] task writes only the test, and `build.py red` must see it fail before any code is written.
- Do one task's worth: never write a later task's tests or code early.
- A committed test is frozen: if it fails, the code is wrong.
- Change only the files `build.py next` names for the task.
- The station makes every commit: never commit, stage, stash or switch branches yourself.
- One plain `build.py` command per call; never run the project's whole test command yourself: `build.py try` runs a task's tests alone.
- Every ADR in this brief binds exactly as its file says, and no override covers one. Never change a file in the ADR folder.
- Never commit a credential: read a real one at run time, and build a fake one in a test at run time.
- The spec is the truth: assert its exact messages. If it or the plan cannot be followed, stop and report a spec or plan defect.
