# MACH Product Studio: Product acceptance of a release

Part of the Product Studio skill, read when its table of steps names this file. `STUDIO`, **Never blocked**, the Guardrails and every section named in bold that is not in this file are in the Product Studio skill itself and in the files its table names.

## Product acceptance of a release

When engineering has qualified a release of an epic, they give the PM the release ID, its commit and the readiness snapshot file. On the PM's explicit word: `STUDIO acceptance record <EPIC-ID> --release <id> --commit <sha> --readiness <file> --decision accepted|rejected`. It posts one comment from a fixed template on the epic's issue, signed with the PM's GitHub account. Accepting is refused unless the snapshot is for that release, epic and commit and is qualified (or qualified with exceptions); rejecting is always possible. Running it again posts nothing more. It releases and deploys nothing.
