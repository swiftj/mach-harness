<!-- mach:begin -->
## MACH software factory

This project is built with MACH (Multi-Agent Construction Harness). Work moves through stations, one ticket at a time: ticket → intent → build → verify → review → merge → cleanup → observe. The stations are skills named `mach-<station>` (`/mach:<station>` when MACH is installed as a plugin).

Rules for every agent working here:

1. **Every ticket is built on its own branch, never on `main`.** Each ticket has a cell at `.factory/worktrees/<ticket_id>/`. Its `repo/` folder is a git worktree on the branch `feature/<ticket_id>`; all code, contracts and the slice spec are written there. Never write in the project's own folder (the checkout of `main`): nothing reaches `main` until the merge station merges an approved ticket's branch. Never `cd` into a ticket's cell or its checkout: name it with an absolute path, or `git -C <path>`. Inside Claude Code's sandbox, a folder a shell has worked in is protected the way the project's own `.claude` paths are, and then no command inside the sandbox can remove it, so the ticket's cleanup cannot finish there.
2. **Follow the artifact chain.** `intent.md` (why) → `spec.md` and `spec.json` (what) → contracts → `plan.md` (how), all in the cell folder. `spec.json` is the source of truth for behavior; if code and spec disagree, the code is wrong or the spec needs a new grooming pass. Never edit the spec to match the code. The one way a spec in the line changes is a person's decision, recorded by MACH as an amendment of the spec.
3. **Tests first.** No implementation is written until a failing test for it exists. Every test traces to a requirement ID (`FR-NN`, `INV-NN`), a decision matrix rule (`RN`) or a scenario (`AC-NN`) in the spec.
4. **No self-certified completion.** Work is done when the verify station has produced evidence in the cell's `evidence/` folder, not when its author says so.
5. **Fresh-context review, three rounds at most.** Reviewers never share context with the builder. After a third failed round of verification or review the ticket is labelled `blocked-requires-sme` and a person decides.
6. **Contracts are boundaries.** Contract files (`proto/`, OpenAPI, schemas) change only additively. Adding a new contract is ordinary work; changing one that already exists makes the ticket High risk. See `REVIEW.md`.
7. **Architecture decisions bind.** Accepted ADRs in `docs/adr/` (MADR files) decide the stack, libraries, structure and standards; plans name the ones they rely on, builders follow them with no override, reviewers check against them. Only people change, accept or supersede an ADR, by pull request. No ticket is planned until each required topic (`adr.required_topics`) has an accepted ADR; `/mach adr baseline` drafts them from the repository.

Where things are: tickets in `.factory/tickets/`, slice specs in `specs/slices/`, factory settings in `.factory/config.json`, review rules in `REVIEW.md`, agent roles in `AGENTS.md`. Run `python3 .factory/bin/mach status` to see the open cells, and `/mach status` (`/mach:run status` with the plugin) for each ticket's next step.
<!-- mach:end -->
