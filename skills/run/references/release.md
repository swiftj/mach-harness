# MACH Run: Release qualification

Part of the run skill, read when its table of steps names this file. `RUN`, the Rules, how to say things to the person, and every section named in bold that is not in this file are in the run skill itself and in the files its table names.

### Release qualification

When the input starts with `release`, an engineer wants to know whether the integrated work of an epic, or of slices they name, is ready, at one exact commit of the integration branch. MACH measures it and decides; you report.

| Input | Run | Then |
|-------|-----|------|
| `release` or `release status` | `RUN release status` | List the snapshots so far (release, commit, scope, outcome, product acceptance) and the epics this Factory knows with their slices. Changes nothing. |
| `release qualify --epic <EPIC-ID or issue number>` or `release qualify <SLICE-ID>...` | `RUN release qualify --epic <E> \| <SLICE-ID>... [--release <id>] [--commit <sha>]` | It reruns the project's test suite at that commit on a clean tree, which runs this repository's own code: say so before running it. Report `outcome`, then every `unresolved_blockers` and `incomplete` item with its `detail` from `RUN release show <id>`, word for word. |
| `release show <id>` | `RUN release show <id>` | Show the checks as a table (id, status, detail, any exception), the scenarios and their evidence, and `product_acceptance`. |
| `release except ...` | `RUN release except --release <id> --check <check-id> --by <role> --reason "<their words>"` | **Only on a person's explicit instruction in this conversation**, after they have seen that check's detail, like recording a human approval in review. `--by` is their role, never their name. Then run `qualify` again for the same release: an exception counts only at the commit it was recorded for. |

- **The outcome is MACH's.** `qualified`, `qualified_with_exceptions`, `blocked` or `incomplete`. A check that did not run is not a pass; never describe an `incomplete` release as ready, and never record an exception to get a release through.
- **Product acceptance is product's.** `product_acceptance` is read from the acceptance comments on the epic's issue (a release of named slices has none). A qualified release is not an accepted one; say so if asked. Product records its decision in Product Studio.
- **It reads what was committed.** Each slice's ticket, verdicts, evidence hashes and contracts come from the change record on the integration branch, so the outcome is the same on a machine that built none of the slices. `evidence_files` in the result says how many evidence files this machine's archive held and checked, how many are held on another machine, and how many belong to tickets built here whose archive cleanup did not keep (`built_here_not_kept`, `cleanup.archive`); the last two stand on their recorded SHA-256. Say each number, and never say a file not kept here is on another machine. A change record that was edited after it landed blocks its slice; report that check's `detail` as it is, and never suggest editing a record.
- **It ships nothing.** Qualifying never merges, tags, pushes or deploys, and starts no station. What to do with a qualified release is a person's decision.
