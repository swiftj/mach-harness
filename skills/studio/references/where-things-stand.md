# MACH Product Studio: Where things stand

Part of the Product Studio skill, read when its table of steps names this file. `STUDIO`, **Never blocked**, the Guardrails and every section named in bold that is not in this file are in the Product Studio skill itself and in the files its table names.

## Where things stand

`STUDIO status` also reports, for the PM in plain words:

- **Per slice** (`slices[].github`): `progress`, one word for where it is (`draft`, `interviewing`, `ready_for_approval`, `approved`, `ready_to_build`, `being_built`, `question`, `shipped`), and `times`: when this version was marked ready (its approval comment), taken by the builders, asked about and shipped (the Factory's status comments), as GitHub dated them at the last refresh. A moment that is not known is `null`; never guess one.
- **Per epic** (`epics[].counts`): how many slices are at each place, and `ready_or_further` with what it means (`ready_or_further_means`: marked ready to build, being built, or shipped). Say it as "2 of 4 slices ready or further".
- **`saved`**: `everything_saved`, a `note` ("Everything is saved." or how many things are not), and each thing in `not_saved` with its words: a save to GitHub that stopped part way, a slice changed since it was marked ready (the builders still have the approved version), updates to requests not yet made, bringing in a project that stopped part way (`import_unfinished`; see **Moving the project to another repository**). Read them to the PM as written.
- **`saved.github_check`**: `null` while the last check of GitHub worked. When it failed: `failed_at`, `last_worked_at`, `problem` and `text`. A failed check is not something unsaved: nothing of the PM's is lost, and it is never in `not_saved` or the count. Say it as the `text` says it, in one line, and offer to refresh, which checks GitHub again.
