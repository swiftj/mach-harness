# AGENTS.md: who does what in the MACH factory

Each station runs as its own agent with its own context, model tier and permissions. Model names are Claude Code aliases, set in `.factory/config.json` under `models`; change them there, not here.

| Station | Skill | Role | Model tier | May write |
|---------|-------|------|------------|-----------|
| Ticket | `mach-ticket` | Fetches and normalizes tickets and telemetry; updates ticket state | `utility` | `.factory/inbox/`, `.factory/tickets/` |
| Audit | `mach-audit` | Scores whether the repository is ready for autonomous work | `build` | `.factory/audit-report.json` |
| Intent | `mach-intent` | Interviews the product owner; writes `intent.md` and the slice spec | `planning` | the cell folder; `specs/slices/` in the cell's checkout |
| Intent, stage 2 | `mach-contract-engineer` agent | Derives contracts and `plan.md` from the spec, under the accepted architecture decisions | `contracts` | contract files and a proposed ADR in the cell's checkout; `plan.md` |
| Build | `mach-build`, `mach-builder` agent | Test-first implementation, following `plan.md` | `build` | the cell's checkout only |
| Verify | `mach-verify`, `mach-verifier` agent | Runs the built slice and captures evidence, in a fresh context | `build` | the cell's `evidence/` only |
| Review | `mach-review`, `mach-reviewer` agent per seat | Independent reviewers submit findings against `REVIEW.md`; a script tallies | `contracts` for High risk, `build` otherwise | the cell's `review/` only |
| Merge | `mach-merge` | Lands the exact approved commit, locally or by pull request, after re-testing against main | `utility` | the main branch, by merge only |
| Cleanup | `mach-cleanup` | Archives a finished cell, removes its worktree and branch, writes the run record | `utility` | `.factory/archive/`; removes cells |
| Observe | `mach-observe` | Measures finished tickets, finds recurring defects, and proposes rule changes for a person to approve | `planning` | `.factory/observations/` only; proposals become `factory-tuning` tickets |

## Rules that apply to every agent

- An agent writes only where its row says. Each ticket is built on its own branch (`feature/<ticket_id>`), in its own folder. Nothing writes to the project's own folder, where `main` is checked out, except the merge station, and it only merges an approved ticket's branch.
- An agent never grades its own work: builders do not verify, verifiers do not review.
- An agent that finds the spec wrong or contradictory stops and reports a spec defect; it does not patch the spec or guess.
- Accepted architecture decisions in `docs/adr/` bind every agent. No agent accepts, changes or supersedes an ADR: the contract engineer may propose a new one on the ticket's branch, and only a person accepts it. A plan that cannot follow an accepted ADR stops for an engineer. No ticket is planned until each required topic (`adr.required_topics`: language, framework, storage, testing, deployment and coding standards unless the project lists others) has an accepted ADR on the main branch; `/mach adr baseline` drafts them from the repository for a person to accept.
- Every agent is given the ticket's goal ancestry from `intent.md`, so a small task is always done in view of what it serves.
- Agents load tool descriptions and reference files only when they need them, to keep their context small.

## Signing in for verification

The verify station drives the built app to prove a slice's checks. When a check needs a signed-in user, the project says how a check signs in in `verify.sign_in` in `.factory/config.json`: its `kind` (`none`, `stand-in` for a local stand-in sign-in used only when the app runs for verification, or `test-accounts`), `how` (one or two sentences: the route or command that signs a test user in), `env` (the names of the settings it needs, never their values) and `users` (test identities, each with a name and a role). MACH gives this to the verifier and signs in to nothing itself; a password or key stays in the environment of the session MACH runs in. Without it, checks that need a signed-in user cannot be driven and stop for a person, who is told what to add.

`.factory/bin/mach installed` shows which skills are installed in this project.
