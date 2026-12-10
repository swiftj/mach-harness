# MACH Run: Control bands

Part of the run skill, read when its table of steps names this file. `RUN`, the Rules, how to say things to the person, and every section named in bold that is not in this file are in the run skill itself and in the files its table names.

### Control bands (M15)

`/mach bands` runs `RUN bands`: each Factory measure (the observe station's scorecard) against its control band, with the tickets behind every figure. MACH decides everything; you report. `RUN status` carries `control_bands`: when it is not null, say that line once, word for word, above the table. A tier-3 breach makes `observe_due` true (`because: control-band`), and an observe pass then runs exactly as when enough tickets have finished. Bands never start an agent, file a ticket or change a rule or a threshold. `/mach bands dismiss <measure> "<why>"` runs `RUN bands dismiss <measure> --reason "<their words>" --by <their role>`, only on a person's explicit word, never offered unprompted and never unattended; the breach is raised again only after the measure returns inside its band and leaves it again. Security findings from a scanner are taken in by the ticket station (`ingest-scan`); each becomes a ticket an engineer runs with `/mach <ticket>`.
