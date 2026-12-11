# MACH Run: Several tickets at once

Part of the run skill, read when its table of steps names this file. `RUN`, the Rules, how to say things to the person, and every section named in bold that is not in this file are in the run skill itself and in the files its table names.

### Several tickets at once

When the input names more than one ticket (`<a> <b> <c>`, full IDs or bare numbers), with any of `--limit <n>`, `--sequential`, `--dry-run` and `--until <station>`, MACH decides which may run together; you show its answer and start the belt workflow with it.

1. Run `RUN schedule <a> <b> <c> --named`, adding `--limit <n>`, `--sequential` and `--dry-run` as the input has them. `--named` says the person named these tickets: work another worker has starts with a warning, and the belt's first step for each reassigns it to this run. It reads only: it starts and writes nothing.
2. Show the schedule in plain words, before anything starts:
   - **How many at once**: `ceiling.in_force`, and where it comes from: the settings (`ceiling.settings`), the `--limit` given, `--sequential`, or a person's raise for this run (`ceiling.raised_by_person`). If `ceiling.clamped_from` is set, say that the limit asked for was higher and was lowered, giving `ceiling.note`. High-risk tickets in the line run at most `ceiling.high` at a time.
   - **Starting now**: each ticket under `start`. One with `until` set to `build` has no plan yet: it goes as far as the build station and is then scheduled again with its plan known.
   - **Waiting**: each ticket under `held`, with its `why` word for word and the tickets it waits for (`after`).
   - **Likely order**: `batches`, said to be advisory (it assumes each batch finishes), and any ticket under `never_starts`.
   - The tickets by their full IDs, so the person can see each number meant the ticket they intended (`resolved_from`), and any ticket under `skipped_as_running`.
3. With `--dry-run`, stop here.
4. Otherwise start the belt workflow named in `workflow` with exactly the `workflow_args` MACH printed, adding `"until": "<station>"` only if the input has `--until <station>`. The workflow asks the same script again each time a ticket finishes, so the order stays MACH's.
5. When it returns, report each ticket's outcome in a short table, then `held` with each reason and `problems`. If anything waits on a person or is stuck, do not end with a long report and a question: go straight into **Walking the person through decisions** for those tickets.

Rules:

- **MACH sets the ceiling.** You may pass a lower `--limit` than the engineer asked for, and must say why (for example, two of the tickets change the same part of the code and the engineer wants them reviewed one after the other). You never pass a higher one: MACH lowers it to the settings and says so.
- **Only a person raises it.** Add `--by-person` (with `--limit <n>`, at most 8) only when the engineer said, in this conversation, to raise the limit for this run. Never on your own initiative, never because work is waiting, and never inside a supervised Factory execution (`MACH_EXECUTION_ID` is set), where MACH refuses it.
- **The tickets the person named all run.** A ticket another worker has is not held: the schedule starts it with `warnings` (say them first), and its first step reassigns the work to this run. A dependency outside this run is a warning too. What the schedule holds (`held`) is only ordering within the run: the ceiling, a dependency in the same run, High-risk work, files in common. It starts as soon as one before it finishes. If the engineer wants one to go first, run it alone with **One ticket**.
- A bare number that matches more than one ticket is refused with the candidates: show them and ask which one.
