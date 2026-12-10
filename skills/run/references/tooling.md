# MACH Run: A tooling change

Part of the run skill, read when its table of steps names this file. `RUN`, the Rules, how to say things to the person, and every section named in bold that is not in this file are in the run skill itself and in the files its table names.

### A tooling change

A change to the project's tooling is never a ticket. Tooling is how the project is built, checked and tested, and none of its product: ignore files (`.gitignore`, `.prettierignore`), a formatter's, linter's or editor's settings, a tool's version file, build scripts (a `Makefile`, a `justfile`), CI workflows, and `package.json`'s scripts and tool settings. `RUN tooling check <file>...` says whether each file counts (`tooling`, and for each of `files` its `kind`, or `why` it does not).

When the person asks for such a change, or a formatter, linter, build or CI step fails for want of one:

1. Make the edit in the project's own folder. Change only what was asked.
2. Run `RUN tooling land <file>... --why "<what the change does, one sentence>"`. It refuses a file that is not tooling (`not-tooling`: land the rest without it, and that file's change goes through a ticket), runs the project's lint and test commands with the change in place, and commits the named files alone. Where the project merges by pull request it puts the change on its own branch, opens the pull request and returns this folder to its branch; say `next` as it is.
3. If it refuses with `tooling-checks-failed`, show what failed. Correct the change when the failure is the change's. When it is not (the tests already failed before it), ask the person; on their word run it again with `--anyway "<their reason>"`.

Do not file a ticket, open an interview, write an intent, a spec or a plan, read policy packs or start a review for it. Say what was changed and the commit in one or two lines.
