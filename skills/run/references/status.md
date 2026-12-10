# MACH Run: Status

Part of the run skill, read when its table of steps names this file. `RUN`, the Rules, how to say things to the person, and every section named in bold that is not in this file are in the run skill itself and in the files its table names.

### Status

For `status`, or no input at all, run `RUN status` and, unless `MACH_EXECUTION_ID` is set, `RUN decide --json`. When the status has `runs_here`, say its `in_words` once, as it is, and suggest no command: the tickets it names are carried on here like any other. When the second lists any tickets, lead with "Needs you: N" and offer to walk them (**Walking the person through decisions**). Show the status as a table: each ticket, its stage, the next action, and what stopped tickets are waiting for. A row with a `claim` has a worker on it now: say which step and since when, and that naming it (`/mach <ticket>`) takes it over. Say if an observe pass is due (`observe_due`) and list any tuning tickets ready to run (`factory_tuning_ready`). Group the tickets that can move now apart from those waiting on a person, and list the ones a person parked (`parked`, each row's `parked_words`: who, when and why) apart from both: they are not waiting on anyone. If more than one can move now, offer to run them together (**Several tickets at once**). Do not start anything.
