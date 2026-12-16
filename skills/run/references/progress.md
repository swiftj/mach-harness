# MACH Run: Progress across epics

Part of the run skill, read when its table of steps names this file. `RUN`, the Rules, how to say things to the person, and every section named in bold that is not in this file are in the run skill itself and in the files its table names.

### Progress across epics

When the input is `progress`, or the person asks where the epics stand, who has a slice, or what is stuck, run `RUN progress --json`. It reads the slices' issues on GitHub or the ready folders in Git, whichever the project uses (`store`), and this machine's tickets. It changes nothing and starts nothing.

Say it epic by epic, in the order given. For each epic, one line with its ID, title and the counts; then one line per slice that is `in_progress`, `waiting_for_person` or `blocked`: the slice, `who` has it ("this machine" is the person's own; `@login` is the account whose claim is on the slice's issue), its `stage`, its `last_activity` as a date and time, and `waits_on` or `holds_up` when they are not empty. Say `stale` plainly, with `quiet_days` ("no activity for 5 days"). Give `ready`, `not_started` and `shipped` slices as counts, and list them only if the person asks.

Then, when they are not empty: `holding_up`, each entry's `words` as written (a slice that holds others up and is stale, blocked or stopped for a person's decision); `tickets` (this machine's tickets that belong to no slice); and every line of `notes`, word for word.

- A slice with `also_held_by` is one this machine has a ticket for while another account's claim holds its issue: say so, and that `/mach <ticket>` says more.
- `stale` is information. A stale slice is free for the Factory's own choice to take; an engineer who names a slice takes it over at any time (`product dispatch <slice> --by-person`). Never tell the person to contact the other engineer.
- A slice whose state is `proposed` is one product shared before it is ready, for the team to see and refine: say it after the epic's other slices, with "refined by" and each login in `refined_by` when there are any, and the epic's one line of how many are proposed. A proposal is never waiting, stuck or stale, and the Factory never builds it; it is built once product marks it ready in Product Studio. Never offer to start one.
- Where `store` is `git`, say once that work on another machine shows only after it is merged.
- The answer names slices, tickets, accounts, stages and times. Never add a spec, a diff or evidence to it.

| Say | Not |
|---|---|
| "SLICE-012 is with @erin-eng, building, last activity 4 December, no activity for 5 days. SLICE-014 waits on it." | "SLICE-012 is stale; ask Erin what is happening." |
