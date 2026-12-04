# Engineer Guide

For an engineer who installs MACH, takes in approved product work and decides what may run on their machine: Product Studio, intake, the supervisor, the Factory Floor and release qualification. Nothing here claims readiness for regulated or enterprise production use. For the security detail, see `OPERATOR_SECURITY_GUIDE.md`.

In Claude Code you type `/mach ...`. MACH's whole runtime is one program, `.factory/bin/mach` in the project; in the commands below, `RUN` means that program run in the project's folder (`.factory/bin/mach ...`). Every command takes `--json` and `--project <folder>`, and `mach <command> --help` says what it does. Its exit codes: 0 done; 1 refused, with a code and what to do next; 2 the command line was not understood; 3 the program itself failed, and a fault record is written. A command that answers how something went (a `status`, `done`, `valid`, `ready` or `complete` field) exits 0 and says it there. `RUN doctor` always exits 0.

## 1. Installation and repository requirements

You need Claude Code and `git` 2.36 or later. On a Mac with Apple silicon that is all. `gh`, signed in, is needed for GitHub issues and to verify a release's build provenance. MACH is released prebuilt for macOS on Apple silicon only. On Linux or Windows, build `mach` from a checkout of MACH's repository (`make mach-linux` or `make mach-windows`, which need Go) and install it with `MACH_SOURCE=<checkout>`.

Run `install.sh` from the project. It fetches `mach` into `.factory/bin/mach`, checks it, and runs `mach install`. MACH is then installed in that project as the `/mach` skill (`.claude/skills/mach/`), the `mach-<name>` skills (`mach-studio`, `mach-intent`, `mach-build`, `mach-verify`, `mach-review`, `mach-merge`, `mach-cleanup`, `mach-audit`, `mach-observe`, `mach-ticket`, `mach-idea`), the agents in `.claude/agents/mach-*.md` and the belt workflow `.claude/workflows/mach-belt.js`; `mach` carries all of them inside itself, so the one file is the whole install. `--dry-run` shows what would change. The install is yours alone: everything MACH writes is kept out of Git by the clone's `.git/info/exclude`, its guidance is in `CLAUDE.local.md`, and no file the project commits is written to (`--share-settings` leaves the settings, `REVIEW.md`, `AGENTS.md` and the verify kit for Git). Where an older MACH was committed, the install takes it out of Git's index and prints the command that commits the removal.

After that, MACH looks after itself:

- `RUN install` installs again at the same release. Every one of MACH's own files (`.claude/skills/mach*/`, `.claude/agents/mach-*`, `.claude/workflows/mach-*`, `.factory/bin/`) is brought to that release; one you changed is saved to `.factory/mach-backup-<time>/` first and then replaced. A setting missing from `.factory/config.json` is added at its default.
- `RUN upgrade` brings `.factory/bin/mach` to the newest release (`--release <x.y.z>` for another), checked before it replaces the one in place, then installs its files. `RUN upgrade --back` puts back the program the last upgrade replaced (`.factory/bin/mach.previous`).
- `RUN installed` says what MACH has installed here, what you changed, the programs in `.factory/bin` and the open tickets. `/mach doctor` also says when MACH's files do not match the installed version.
- `RUN programs` brings Product Studio's app and the Factory Floor in `.factory/bin` to the installed release.
- `RUN uninstall` removes what MACH installed, and keeps your tickets, specs and records and the files you changed (`--force` removes those too, after backing them up).

A project on MACH 0.38.x upgrades in place by running `install.sh` again. v0.38.1 (tag `python-final`) is the last MACH with Python: the upgrade removes its Python files (one you changed is kept in `.factory/mach-backup-<time>/`), leaves every record alone, and adds any missing setting at its default. The Factory's consent from 0.38.x must be given again: start the Factory again with `/mach factory start`. A verify driver 0.38.x saved is written again the first time its scenario is verified.

**Each ticket's workspace.** MACH builds each ticket in its own Git worktree, `.factory/worktrees/<ticket>/repo`, on the branch `feature/<ticket>`. That worktree never holds `.claude/` or `.mcp.json`, at any depth, because Claude Code's sandbox does not let an agent write them. The branch still carries them, so commits, merges and pull requests are unchanged. If Git cannot make the workspace, the ticket stops with what Git said and what to do; it never runs in the project's own folder instead. `/mach doctor` makes and removes a throwaway workspace to check this. A plan that would change a file under `.claude/` or a `.mcp.json` is refused: make that change yourself, outside the factory. A workspace needs one Git setting in the repository, `extensions.worktreeConfig`. `mach install` turns it on. If you made the repository after installing, and Claude Code runs in a sandbox, turn it on yourself once, in a terminal in the project: `git config extensions.worktreeConfig true`. MACH tells you when it is missing.

A missing or unusable Git stops the install with a message that names `xcode-select --install` on a Mac.

**Which version, and what is checked.** `install.sh` installs a release, not the `main` branch: the newest full release, or a specific one with `MACH_VERSION=<x.y.z>` (a release candidate is `MACH_VERSION=<x.y.z>-rc.N`, since a candidate is a pre-release and the default never picks one). It downloads that release's `mach-darwin-arm64` and `SHA256SUMS` over HTTPS, compares the program's SHA-256 and, if `gh` is installed and signed in, runs `gh attestation verify` on it, all before the program runs. `mach` gives the two apps (`mach-studio`, `mach-observer`) the same two checks when it fetches them, and `mach upgrade` gives them to a new `mach`. Anything that fails is refused, nothing is installed and the downloads are removed; there is no fallback to an unchecked source. If `gh` is missing the install goes ahead and the note says provenance was not verified; `MACH_REQUIRE_PROVENANCE=1` refuses instead. A build from a checkout (`MACH_SOURCE=<checkout>`) is installed only by that explicit choice, and the note says it was not verified. `mach` is published for macOS on Apple silicon; the two apps for macOS on Apple silicon and for Linux on arm64 and amd64. They are ad hoc signed and **not notarised**: a program downloaded through a browser carries macOS's quarantine mark and is blocked on first run until you allow it. A download by `install.sh` or `mach` leaves no such mark, and its checksum and attestation checks are the protection. What is not checked: `install.sh` itself, which is fetched from `main`. You trust the script you ran.

**Checking the machine and the project.** `/mach doctor` (`RUN doctor`) checks this machine and the project and says what to do about each problem. It works before the project has a `.factory` folder, and it always exits 0: a failing row is in the answer, not in the exit code. `--fix` makes MACH's missing folders and nothing else; `--models` asks each model one short question now, to see which this account can use, and `--no-models` asks none; `--quick` leaves out the network, the models, the throwaway checkout and the browser.

### The audit and its tiers

Autonomous work needs a repository that builds, tests and lints cleanly. `/mach-audit` scores five areas out of 100 and writes `.factory/audit-report.json`.

| Tier | Score | Effect |
|---|---|---|
| Gold | 90 to 100 | Full autonomy permitted. |
| Silver | 70 to 89 | Building permitted; a person must approve every change before merge. |
| Bronze | under 70 | Autonomous work blocked. Only `repo-hardening` tickets build. |

A build or test suite that fails, is missing or cannot be run is Bronze whatever the score. A Gold or Silver audit stays good when the main branch moves: each build runs the tests in its own workspace before it starts and refuses if they fail. It runs again when it is older than `audit.max_age_days` (30 days by default), or after a build's tests failed before any change, or when you run `/mach audit`. A Bronze audit runs again as soon as the main branch moves, so merging the hardening work lifts it. When the audit must run again, the routing sheet, `status` and the build's refusal say why; `status` also says when a passing audit ran and at which commit. The secret-scanning check only looks for a scanner's name in configuration. It runs no scanner (2 of 100 points).

On Bronze, MACH offers to file one ticket labelled `repo-hardening` with the failed checks as its acceptance criteria. Like every ticket MACH files itself (the observe station's tuning ticket, your own ticket started from a description), it goes where `tickets.provider` says: in a project on GitHub it is an issue, named by its number (`/mach 12`), and its labels are read from the issue. If GitHub cannot take it (no `gh`, not signed in, no network, no permission), MACH files it in `.factory/tickets/` as `LOCAL-NNN`, says why, and carries on with it there.

### Starting from documents you already have

MACH plans no ticket until the project's basic technical decisions are accepted ADRs on the main branch. You may already have them written down somewhere: an ARCHITECTURE.md, a high-level design, a stack or deployment note, coding standards, or ADRs in another format.

Run `/mach adr baseline`. MACH asks whether you have such documents. Name the files or a folder, inside the repository or anywhere on your machine. MACH reads Markdown and plain text; it does not read PDFs. It never edits, moves or commits your documents. It keeps their path, SHA-256 and line count in `.factory/adr-baseline.json`, which Git ignores.

MACH reads every document and works out, for each required topic, whether the documents decide it, decide part of it or say nothing. It drafts one proposed ADR per topic from the lines that decide it, and lists each document's path, SHA-256 and lines in the ADR. It also lists the other decisions the documents make, such as an ADR written in another format; you take all of them, some or none. Where your documents leave a gap, or two of them disagree, or one disagrees with the code, MACH asks you, one question at a time. Where one disagrees with a technical need the product manager published, MACH asks you which to follow and says the product manager owns the need; it never changes the need.

When nothing is open, MACH asks once whether to accept the drafts, then offers to commit them your project's way. Once they are on the main branch, MACH plans and builds tickets. Change a document later and MACH says so the next time; it uses that document again only after you name it again.

## 2. Product intake, plan and dispatch

**The one command: `/mach pull`** (`RUN pull [--limit n] [--sequential] [--here] [--dry-run]`). It takes in every slice marked ready, picks the next batch with the schedule's rules (dependencies merged first, the product manager's order within an epic, oldest ready first; never more than `factory.max_parallel` (4 by default), at most `factory.max_parallel_high` (3 by default) High-risk, a ticket with no risk tier yet counted as an ordinary one, no two tickets whose plans touch the same file, a ticket another worker holds left to it), and hands it to the Factory Supervisor (section 3), which works on it in the background while Claude Code is open. Tickets from slices already in the line that no worker holds go to it too. It returns at once with what the Factory took, what waits and why, what was not accepted, and "Needs you", which the skill then walks you through. When the batch cannot be handed over (`--here`, the project sets `factory.supervisor: false`, you disabled the Factory here, or a check fails), it says why in one line and the skill runs the batch in the conversation as before. An engineer's own ticket always runs in the conversation. `--dry-run` changes nothing. It is refused inside a supervised execution. The `product` commands below remain for looking and for doing one step.

Slices product managers marked ready in Product Studio are taken in through `RUN product ...`. A slice arrives as a GitHub issue (`mach:slice` and `mach:ready`) in the repository the `origin` remote names, or, without GitHub, as a `product/ready/SLICE-NNN/` folder committed on the integration branch, or as a folder handed to you (`product import <folder>`). Nothing runs unless you say so, or the Factory a pull handed work to on this machine.

- `product status` and `product plan` only read. Status shows each slice marked ready (`new`, `known`, `modified`) and everything `not_accepted` with its reason in plain words. Plan lists every slice as `completed`, `active`, `ready` or `blocked`, with reasons, and the order they go in.
- `product intake` takes each new slice revision in once. `--dry-run` first. A slice from GitHub is its own ticket: the issue number names the ticket, its workspace, the branch and the pull request (`/mach 41`). A folder gets one local ticket. Repeating it takes nothing in twice.
- An issue counts only when the last person who added `mach:ready` has the triage, write, maintain or admin role, wrote an unedited approval comment for that revision and those hashes, the body is intact, the epic's issue is Product Studio's, and the spec passes the intent gates. This guards against accidents and edits, not against someone with write access who sets out to forge an approval.
- A slice waits until what it depends on is merged (its commit on the integration branch); then the product manager's order within the epic; then the oldest marked ready. An approved ticket is still `active`, and dependents stay blocked.
- `product dispatch <SLICE-ID or issue number>...` or `--ready` opens the tickets, commits each spec on its ticket's branch with a header line naming its epic and issue, and stops at `spec-ready`. It starts no agent. Product-sourced work is never reviewed below Medium.
- `product reconcile` is intake plus a recorded plan plus the status writes. It never dispatches.

### What the slice's issue is told

Through `mach ticket slice-status`, from fixed templates with a hidden marker, recorded in the ledger before they are tried and retried on the next pass; they never block the line: `mach:building` when the ticket opens; `mach:question` with the contract engineer's question (redacted, bounded, mentioning nobody) when the spec has a defect only the product manager can settle; `mach:shipped`, and the issue closed, once its merge is on the integration branch; a comment when the ticket is blocked; and a comment when the slice changed while it was being built. `tickets.github.status_comments: false` stops the comments and keeps the labels. The Factory writes nothing to a request's issue.

### When a slice changes

- Waiting work takes the new revision on the same ticket.
- Work in the line is never changed: it is flagged for you. When it finishes, the new revision follows on the same ticket once it ships.
- A ticket stopped for the product manager's answer (`needs: product-answer`) takes the new revision and plans again.
- A slice whose spec you amended (below) is never overwritten by a new revision: it is flagged for you, with the amendment named.
- Shipped work changed comes as a new issue that says `Changes #N, which has shipped.`

**You decide a slice that is in the line.** When the contract engineer stops with a question about a Product Studio slice, `/mach decide <ticket>` recommends **Answer it here**. Your answer changes the slice's spec: the contract engineer writes it in, MACH checks the result like any spec and records it as an amendment (who, when, your words, the difference), and planning carries on. Requirements you move to another slice leave this spec, and that slice is told on its issue. The product manager is told in one comment on the slice's issue and `mach:question` comes off; nothing waits for them. "Change the slice's scope here" does the same with no question open, until the build has finished, and "Undo the amendment" takes the newest one back. Review, the person approving a High-risk change and the change record all show the amendment. `product.operator_decisions` in `.factory/config.json` is `notify` by default; `ask` recommends neither way, and `product-manager` keeps your answer as a note beside the spec and recommends the product manager.
- `RUN product intake --reissue <SLICE-ID>` puts abandoned work back in the queue on the same ticket, only when you say so.

### Working as a team

Several engineers may run `/mach pull`, or their own supervisor, against one repository at the same time. No slice belongs to anyone in advance. A Factory takes a slice nobody is building; another Factory skips it and takes the next. You can take one over by saying so.

- **The claim.** Just before MACH opens a ticket for a slice from an issue, it posts a claim on the issue: "The MACH Factory is taking SLICE-011 revision 2 to build it." It then reads the comments again. Only the Factory whose claim came first, in GitHub's own order, goes on.
- **Each machine is its own Factory.** MACH keeps a random value for this clone in `.factory/local/factory.json`. Your two machines are two Factories, even when both are signed in to GitHub as you.
- **A slice someone else is building** is skipped. `product status`, `product plan` and `/mach pull` say "SLICE-011 is being built by @x since 2026-11-23 14:02 UTC", and pull starts the next slice nobody is building. If two Factories reach for the same slice at the same moment, the one that came second starts nothing and says who has it. When everything ready is being built elsewhere, pull says so.
- **A slice reopened and marked ready again** stays with the Factory building it. That Factory decides about the new revision.
- **When a claim goes quiet.** A claim with no activity from its Factory for 3 days is stale. The plan says "Claimed by @x, no activity for 4 days: free to take", and the next pull may take it. Activity is a MACH comment on the issue from that account, or a commit on the slice's branch on GitHub. Change the number of days with `intake.claim_stale_days` in `.factory/config.json`.
- **Taking a slice over.** Use `RUN product dispatch SLICE-011 --take-over` after checking who has it. MACH builds it here, and the issue says it was taken over. MACH never takes a slice over by itself, and a supervisor never does.
- **Releasing a claim.** When you abandon the work on your machine (`/mach abandon <ticket> "<why>"`, only on your own word), MACH withdraws its claim. A reissue on the same machine claims it again.
- **An open pull request.** When you start a slice and a pull request for it is already open, MACH tells you, so you can look at it first.
- **The main branch takes a slice once.** Before your copy is merged, MACH looks at the main branch, including the shared one as last fetched. If this revision is already there, it stops and says: "SLICE-011 was already shipped from another Factory (merged as 4be1c09a2f3d). This copy was not merged." Put the copy aside with `RUN cleanup run <ticket> --abandon "already shipped from another Factory"`. The branch's commits are kept, in its archive or, where no archive is kept, on the branch itself. To keep the branch itself either way, copy it first with `git branch feature/<ticket>-copy feature/<ticket>`. The merge station checks the same again before it merges, pushes or opens a pull request. If your copy's pull request is already open, MACH leaves it open and tells you to close it on GitHub.
- **Slice numbers for your own tickets.** When you groom a ticket, MACH takes the next slice number after the ones on this computer, on the shared main as last fetched, and, on GitHub, on every slice issue. If GitHub cannot be read, MACH says so. Two engineers who number a ticket in the same minute can still take one number. The merge station then refuses the second: "SLICE-011 is already on main as ..., which is another slice than this ticket's ...". Give that slice a free number on its branch.
- **Architecture decision numbers.** A new ADR takes the next number after the ones on main, in your working tree, in your open tickets, and on the shared repository's branches as last fetched, open pull requests' among them. Fetch before you write one. Two engineers can still take one number in the same hour. Then neither ADR binds, and every plan is refused, until one is renumbered. The refusal names both files and gives the command for the later one: `/mach adr renumber docs/adr/0007-use-sqlite.md`. It renames the file and changes the references to it in the other ADRs and the overview. It lists any file it cannot be sure about for you to check. Commit the change by pull request.
- **Several project issues.** If the repository has more than one open project issue, MACH stops grooming your ticket instead of going on without the product principles. It names the issues. A person closes the one that should not be there, and grooming carries on.
- **A dependency built on another machine** counts as done once its approved spec is on your main branch. The plan shows it as "Another Factory built it".
- **The issue stays truthful.** Only the Factory whose merge landed marks the issue shipped and closes it.
- A claim from an account without at least the triage role does not count. Slices from ready folders are not claimed: with folders, agree who pulls.


### A small change

A small change is a fix to a shipped rule that is not holding, or an adjustment to wording, presentation, a default or a limit. It has a short interview and a shorter spec. No station after grooming does less for it: the plan, the failing test first, verification, the review panel at the ticket's risk tier and the merge station are the same.

- **From Product Studio.** The slice's issue and its approval say it is a small change, and whether it is a fix (with the shipped rule) or an adjustment. Intake checks that the two agree; one edited after approval is not accepted. It is taken in, scheduled and dispatched as any slice.
- **Your own ticket.** Say it is a small change when the interview starts (`/mach new "..."`, then say so), or label the ticket `small-change`. Headless grooming and `AUTO-` tickets never take the short interview.
- **MACH decides what is small**, by fixed rules, when the spec is checked: one actor and one epic; at most three functional requirements, four scenarios and one decision matrix; at most one shipped rule changed or replaced and none retired; no principle answered with an exception; no policy concern; no new permission and no dependency on a slice that has not shipped; risk Low or Medium. A change that is not small is never refused for its size and never trimmed: it becomes a full slice, with one fixed sentence naming the rule, and the interview carries on in full.
- **After the plan.** `check-plan` applies what only a plan can show: an existing contract changed, a file in a high-risk area, a proposed ADR, or a plan that raises the risk to High. Your own ticket goes back to the interview in full, with its plan kept under `plan-history/`. A Product Studio slice stops with a question (`needs: product-answer`), and you decide it in `/mach decide`.
- **Limits.** `intent.small_change` in `.factory/config.json`: `requirements` (3), `scenarios` (4), `questions` (5) and `changed_shipped_rules` (1, which can only be lowered).
- **Where it shows.** The pull request title and the change record say "small change" beside the ticket; one that became a full slice says so, with the rule. The Line names it on the ticket, and Analytics sets time at Groom for small changes beside full slices.

**Re-planning a wrong plan.** `/mach replan <ticket> "<why>"` (`RUN intent replan <ticket> --by "<name>" --reason "<why>"`), only when you say so, returns a `planned` or `building` ticket to `spec-ready` so the line plans it again. Nothing is lost: the old `plan.md`, `build.json` and `build-report.json` go under `plan-history/<n>/`, the branch goes back to the slice's latest spec, and if the branch had moved its old tip is kept as `refs/mach/replan/<ticket>/<n>`, with any uncommitted files in the ticket's workspace saved on top of it. The result lists any commit MACH did not recognise with the `git cherry-pick` that brings it back, and the uncommitted files with the `git checkout` that brings them back. It refuses a ticket that has been through a judging round, task work already on main, and an empty reason. It adds no judging round. `RUN next <ticket>` then says `plan`. A spec corrected after building started needs no re-plan: the intent station sets the old plan and build aside the same way, by itself, and plans again.

Nothing distinguishes a product manager's copy of the project from an engineer's: "only an engineer dispatches" is a convention.

### Planning and risk

**How a plan starts.** The contract engineer starts from a plan brief and a plan skeleton that MACH writes (`RUN intent plan-brief <ticket>`): `plan-brief.md` holds what the engineer would otherwise look up in the project, and the skeleton is `plan.md` laid out from `spec.json` (`RUN intent plan-skeleton <ticket>` writes it alone, and never over a plan someone wrote; `--fresh` keeps the one there in `plan-history/` first). When the skeleton holds at least `intent.lanes_from_tasks` tasks (6 by default), the brief asks the engineer to look for parts to build in lanes (below). The contract engineer runs at high effort for a High-risk ticket and at medium effort otherwise.

**Risk tiers.** A ticket's tier is High, Medium or Low, set at grooming and checked again by the plan. A tier follows where a rule is enforced, not what a file is called. High is kept for the places a rule is enforced or something cannot be undone: server-side sign-in and permission checks, code that moves money, a database schema or migration, an existing published contract, deleting stored data. A screen that shows or collects those things is Medium. In client-only code (a single-page app, or the client folder of a project that also has a server) High is kept for where tokens are stored and handled, the OAuth client settings, security headers and the content-security policy, and the API contract. Name your project's own places in `.factory/config.json`:

```json
{ "risk": { "enforcement_points": ["src/policies/", "*.guard.ts"], "not_enforcement_points": ["src/features/billing/components/"] } }
```

A change to a file under `enforcement_points` is always High; `not_enforcement_points` never makes a change High by itself; patterns are like `.gitignore`'s, and `enforcement_points` wins where both name a file. A ticket with no tier yet takes an ordinary (not High) place in the schedule.

**Lowering a tier.** When you judge a ticket's tier too high, lower it with your reason, which goes on the ticket's record:

```
RUN intent risk <ticket> Medium --by "<your name>" --why "<reason>"
```

### Building in lanes

A plan's independent parts can be built at the same time, each by its own builder. Each part is a **lane**: a chain of tasks that shares no file and no requirement with another lane. Each lane works in its own worktree under the ticket's folder (`.factory/worktrees/<ticket>/lanes/<L>/repo`, on the branch `mach-lane/<ticket>/<L>`), from the same starting commit, under the same gates as any task: test first and seen failing, committed tests frozen, the plan's files only, the whole suite after each code task, the secrets scan before each commit. When every lane is done, MACH joins them: it lands their commits on the ticket's branch, one per task, in the plan's order, runs the whole test suite on the result, and only then moves the branch. The history then looks like a build done one task at a time. Verification and review are unchanged.

**It is on by default, and only for plans written for it.** `build.max_lanes` is 3 unless you set it. But only a plan whose author divided its tasks under `### Before the lanes`, `### Lanes` and `### After the lanes`, or marked a task `after T04`, is built in lanes. The contract engineer is told to plan that way where the slice really has separate parts, and never to split work only to look parallel. A plan written the old way is built one task at a time, exactly as before, whatever the setting. So is a revision round, a `repo-hardening` ticket, and a ticket whose suite is not green when the lanes would open. `RUN intent check-plan <ticket>` shows the lanes a plan gives, and why any two tasks were put in one lane.

**Turning it down or off.** In `.factory/config.json`:

```json
{ "build": { "max_lanes": 1 } }
```

1 builds one task at a time; 2 allows two lanes at once. `factory.max_builders` caps builders on this machine across every ticket. Its default is `factory.max_parallel` plus `build.max_lanes` minus one (6 with the defaults), so one ticket can open all its lanes while other tickets build. A lane that waits for a builder place says why, on the Factory Floor's Line and in `/mach status`. Lanes take only the places other building tickets leave free, so lanes on their own never put more builders on the machine than that; a ticket whose lanes are open always keeps at least one. With no place for a second builder when the lanes would open, the ticket is built one task at a time.

**Measuring your past builds.** Before you rely on it, see what your own plans would have allowed:

```
RUN build lanes-measure
RUN build lanes-show .factory/worktrees/<ticket>/plan.md
```

`lanes-measure` reads each ticket's folder, or its archive once cleaned up where one was kept, and changes nothing; it says how many finished tickets it could not read because their archives were not kept. For each build it prints the tasks, the lanes the plan's shape gives and why tasks were joined, the time the build took and its share of test time, and estimates of the time in lanes with two, three and four at once. The estimates come from recorded numbers and are labelled as such; making worktrees and landing are assumed at 30 seconds each unless you give `--worktree-seconds` and `--landing-seconds`. `lanes-measure` applies the lane rule to every plan, so for a plan written the old way it says what its shape would have allowed, not what MACH does with it.

**What you see.** In `/mach`, when the tasks before the lanes are done: how many builders start and what each is building ("Two builders are now working at the same time: one on who may invite (T03, T04), one on the invitation e-mail (T05, T06)"); after the join, how many tasks landed and whether the whole suite passed. `/mach status` and `/mach explain` carry one line on the ticket's lanes. On the Factory Floor's Line, a ticket built in lanes has a strip under its row from the Build column on: one chip per lane with its current task and how many of its tasks are done, and the moment of the join ("The lanes are being joined", joined, a lane set aside, or the lanes failing together). Its side panel groups the tasks by lane, each with its time.

**When a lane does not work out.** Nothing stops the ticket, and nothing is lost:

- **A lane that cannot finish** (it truly needs a file the plan gives another lane, or its builder stopped twice with nothing more done) is handed back to the ticket, by its builder or by the line. Its finished tasks land at the join; its other tasks are built in the ticket's workspace, one at a time, after it.
- **A lane that proves not independent** (two lanes changed one file, one changed a test file another lane holds, two file names differ only by letter case, or one lane's file is another's folder) is set aside at the join, by MACH, the later one in plan order. So is a lane whose branch holds a commit no task recorded, or one of whose commits does not apply. Its tasks are built again in the ticket's workspace, one at a time, where they see the landed work, and its commits are kept under `refs/mach/lanes-set-aside/<ticket>/<L>/<n>`: `git log <ref>` shows them and `git cherry-pick <commit>` brings one back.
- **You committed in the ticket's workspace while the lanes were open**: your commit stays. The lanes land on top of it; a lane that changed a file your commit changed is set aside as above and its tasks are built on top of your work. Uncommitted edits in the ticket's checkout hold the join until you commit them or set them aside.
- **A builder stopped mid-step**: if its commit was made but not recorded, the next step (or the line opening the lanes again) finds it and records the task as done. A lane folder you deleted is made again at its last recorded commit; a lane folder or branch left by an earlier build of the ticket is set aside, kept, and the lane starts fresh.
- **Lanes that fail together**: the whole suite fails on the joined result (each lane's own suite at its end is recorded, and only when every one was passing is that said). The joined result is kept, and MACH adds one task, `J-T01`, for the builder to make them pass together. Every test is then frozen, so the fix is in the code.
- **A join that cannot land** changes nothing on the ticket's branch and keeps every lane; run the ticket again and the join starts over.

Cleanup keeps every ref MACH made for the ticket (set-aside lanes, a lane's set-aside files, a re-plan's old work): in the ticket's archive when it keeps one, otherwise in Git under `refs/mach/`, and says the commands that show each and bring it back (see "What cleanup keeps" below).

Each of these is recorded with its reason and shown to the reviewers, in `/mach explain` and in the change record.

**The cost.** Each lane's builder reads the plan, the spec, the contracts and the code next to its files again, so with three lanes expect about two extra readings of that, plus small calls to start and join the lanes. Token use rises when lanes run. MACH records cost only for supervised executions, as one total per execution, never per lane. The time a lane takes includes any time its builder sat idle. Lanes run their test suites at the same time, so where a suite already keeps every core busy, or uses a fixed port, a shared database or a fixed temporary path, the gain is small or the runs can clash; set `build.max_lanes` to 1 for such a project.

### What cleanup keeps

Git and your pull requests keep the code. Cleanup keeps a ticket's archive (`.factory/archive/<ticket>.tar.gz`: the ticket's records and the evidence files, screenshots, recordings and logs) only when you want it, set by `cleanup.archive` in `.factory/config.json`:

- `"raised"` (the default): only for a ticket raised to a person: a person approved it, was required to, sent it back, recorded a security or ADR exception, merged it, took it or a lane over, re-planned it or abandoned it, or it was escalated or blocked for a person. The run record lists which (`raised_to_person`).
- `"none"`: never. `"all"`: always, as before.

For one cleanup, `RUN cleanup run <ticket> --keep-archive` or `--no-archive` says otherwise. The change record merged with the ticket names every evidence file with its SHA-256 either way, and `.factory/archive/runs.jsonl` gets its line whatever the setting.

**Getting an abandoned ticket's work back.** With an archive, the result's `restore` line extracts `branch.bundle` and fetches the branch. With none, nothing is lost and nothing is packed: the branch `feature/<ticket>` is kept as it is, the uncommitted files in its workspace are kept as one commit under `refs/mach/cell-files/<ticket>/<n>`, a lane's unjoined commits under `refs/mach/lanes-set-aside/<ticket>/<L>/<n>`, a lane's uncommitted files under `refs/mach/lane-files/<ticket>/<L>/<n>`, and a re-plan's old work stays under `refs/mach/replan/<ticket>/`. The result's `kept_in_git` gives, for each, the exact commands: `show` (for example `git -C <project> log --stat <ref> --not refs/heads/main`), `bring_back` (`git -C <project> branch recovered/<...> <ref>`, or for the branch `git -C <project> worktree add <folder> feature/<ticket>`), `files_back` for one file (`git checkout <ref> -- <path>`) and `delete`.

**Clearing what was kept.** `RUN cleanup forget <ticket>` lists what is kept for a finished ticket: its refs under `refs/mach/`, an abandoned ticket's kept branch (only while it is still where cleanup left it) and its archives. `RUN cleanup forget --older-than <days>` does the same for every ticket finished at least that many days ago. Nothing is deleted until you add `--confirm`. A ticket still open in the line is never touched, and `runs.jsonl` is kept. Archives from before you changed the setting are never deleted by cleanup; the first cleanup after says once that they are there and gives these commands.

### The test command

Every step of a build runs tests, so a build always has a test command. MACH looks for it in this order: `--test-cmd` given to the build's start, `build.commands.test` or `audit.commands.test` in `.factory/config.json`, then the command the audit found. When none is known, the build does not start: the ticket stays planned, nothing is recorded, and the message says how to give one.

The builder may choose the command itself: the one the plan or the project's documents name, or one that fits the project's language and layout. It may also set or change it at any time while the ticket is building, in lanes or not, in a revision round, or after its tasks are finished but before it is verified:

```
RUN build set-commands <ticket> --test-cmd "<command>" --reason "<why>"
```

Nothing done is undone: done tasks stay done, and the build carries on where it was. Each change is recorded with the old and the new command, the reason and when, and the reviewers, `/mach explain` and the change record show it. A missing or wrong test command never means starting the ticket over.

### What a builder reads, and which model builds

At the start of a build MACH writes one short file for the ticket, `build-brief.md`: the decision of each ADR that applies (not the whole file), the plan's engineering decisions, the contracts, and the commands. A builder reads that once. Each task then names only the ADRs that cover the files it touches. The brief is a reading aid; the ADRs, the plan and the spec are still what binds.

The builder runs on Opus at high effort (`models.build` in `.factory/config.json`, `"opus"` in a new install). The verifier, the audit and the review seats have settings of their own, `models.verify`, `models.audit` and `models.review`, each Sonnet unless you change it. A project set up before 0.38.0 keeps the `models.build` its settings name; `/mach doctor` says so when that is still Sonnet, with the one line to change.

The build keeps the ticket's branch up to date with the main branch: at its start, at each revision, and between tasks when main has moved. It reads the freshest main, GitHub's when your local copy is behind, without changing your local main. So a ticket picks up another ticket's merged code without a re-plan. When you decide that one slice must be built after another, the scheduler holds its build until that slice is merged, and tells you which it waits for.

A ticket is built on its own branch, `feature/<ticket>`, in its own folder under `.factory/worktrees/`. Nothing reaches the main branch until the merge station merges the approved ticket. The build's start says the branch and the folder.

### Which tests a build runs, and how long it takes

A task is judged by its own tests, and the whole suite runs at checkpoints. You do not turn this on.

- Seeing a new test fail runs that test file alone. Finishing a task runs the tests this ticket has added or changed.
- The whole suite runs at the build's start, at the end of each lane, when lanes are joined, at the finish, and in between only often enough to cost about a tenth of the build's time. A suite that takes seconds still runs at nearly every task.
- A checkpoint that fails refuses the step and names the tasks built since the last whole run, so the builder knows where to look.
- MACH can run one test file alone for Python, Gradle, Maven, vitest, jest, Go and Rust. For anything else, or when your test command is a wrapper it cannot see into, give it the command in `.factory/config.json`, with `{files}` where the test files go:

  ```json
  "build": { "commands": { "test_file": "./gradlew :service:test --tests {files}" } }
  ```

  Without one, the whole suite runs at every step, and the build's start says so once.
- The build's start says about how long the build will spend on tests. `/mach decide` shows the time spent so far, how much of the elapsed time was waiting, and any task refused three times or more.
- The limit for one whole run is `audit.timeouts.test`. When you have not set it, it is three times the measured suite time and never under 300 seconds. A run stopped by the limit is not a test failure and uses no round; `/mach decide` offers "Give the suite more time".
- The audit and `/mach doctor` point out a command that forces everything to run again, such as Gradle's `--rerun`. MACH needs no such flag.
- `"build": { "suite": "every-task" }` brings back the whole suite at every task.

**Heavy tests.** Where a few test files make the whole suite slow, list them as `build.heavy_tests`. Each entry is a glob of test files, or `{"tests": [globs], "guards": [globs]}` naming the files those tests protect (a plain glob guards only its own test files):

```json
"build": { "heavy_tests": ["tests/e2e/**", {"tests": ["tests/billing-full.test.ts"], "guards": ["src/billing/**"]}] }
```

A checkpoint's whole run then leaves out every entry whose tests and guards no task touched since the last passing checkpoint; the start, the join, the finish and every other station still run everything. MACH leaves the files out on the test runner's own command line. Where it cannot (Gradle, Maven, `go test`, `cargo test`), give a lighter command for checkpoints as `build.commands.test_checkpoint`; with neither, the checkpoint runs the whole suite and the build says why once. Each whole run keeps its slowest test files and the build shows them, and `/mach doctor` suggests which files to list.

### Running Claude Code in a sandbox

Claude Code's sandbox lets a command write in the project and the temporary folder, not in your home folder, so a package manager whose cache is there (npm's `~/.npm`, pip's, Gradle's `~/.gradle` ...) fails on every install. MACH handles this by itself, for the commands its stations run (the audit, the build, verification, the merge and release qualification):

- For each package manager the project uses, MACH tests whether its usual cache can be written from here. When it can, nothing changes. When it cannot, MACH points the tool's own variable (for npm, `npm_config_cache`) at `.factory/cache/<tool>/` in the project, for those commands only. Your settings files are never changed, and a variable you set yourself is never overridden. The folder stays between runs, so only the first install downloads everything; every ticket and every lane of the project share it, and it is never committed.
- Gradle keeps its settings and its cache in one folder, so it is treated with more care. MACH tests the folders Gradle writes (`caches`, `daemon`, `native`, `wrapper/dists`), not `~/.gradle` itself: where your sandbox allows those, Gradle stays where it is. Where it does not, MACH points `GRADLE_USER_HOME` at its own cache and links your `gradle.properties` and init scripts into it, so your proxy and your company's repositories are still used. Nothing is copied. To keep Gradle in a folder of your choice whatever MACH finds, set `GRADLE_USER_HOME` yourself or in `commands.env`.
- The audit report, the build's start, the verification's start and the merge's result say which tool was pointed where, and why. `/mach doctor` lists each tool's cache and what MACH will do about it.
- There is one cache for the project, shared by every ticket and every lane, never one for each ticket's folder. A cache folder you give in `commands.env` as a relative path (such as `GRADLE_USER_HOME: ".gradle-home"`) is taken from the project's main folder for that reason.
- For any other tool, add its variable to `commands.env` in `.factory/config.json`. `{cache}` is MACH's cache folder and `{project}` the project's folder:

  ```json
  "commands": { "env": { "CARGO_HOME": "{cache}/cargo" } }
  ```

  A command's own leading `VAR=value` wins over this setting, and the setting wins over your own environment and over what MACH would choose. The file is shared with the project, so never put a credential in it.

A sandbox that does not let a browser start does not stop verification. For a web, desktop or mobile change, the verify station starts a browser for a moment first. When none can start, it verifies the change from logs and saved pages instead of screenshots, and the verdict, the review and the change record say so. You can run the app yourself to look at a change. To keep screenshots required, set `"verify": {"screen_evidence": "require"}` in `.factory/config.json`: such a change then waits for you at verification. `"never"` skips the browser. `/mach doctor` says which applies here.

Do not `cd` into a ticket's checkout under `.factory/worktrees/`, and ask Claude not to: look at it with an absolute path or `git -C <path>`. Once a shell in the session has worked inside one, the sandbox protects that folder, and cleanup cannot remove it from inside the sandbox. Cleanup then tells you the one command to run from a terminal outside Claude Code.

Never run `npm config set cache` or anything else that changes your own tool settings to get past the sandbox: MACH does not need it. When the network is the problem, the station's failure says so: a package download was refused or the registry could not be reached. The sandbox's network rules are set in Claude Code's own settings, which MACH does not change; allow the registry there, then run the step again.

### Issues filed by a monitoring system

List the monitoring accounts in `.factory/config.json` as `tickets.github.monitor_accounts`, each with its `login` and its numeric `id` (`gh api users/<login> --jq .id`). An account is matched on the id, never on the login alone.

- An issue such an account files **and labels itself** with the request label is a monitoring request. One a person labelled is that person's request and goes to Product Studio. No issue is handled in both places.
- `RUN requests monitor --dry-run` shows what would be taken in; without `--dry-run` it records up to three per pass, oldest first, for headless grooming. It starts no agent.
- The same fault is taken once. A repeat is counted against the first issue and left alone; MACH does not close or comment on it.
- Headless grooming records every answer as decided without a product manager. Money, access, irreversible deletion or conflicting rules stop for a person.
- The supervisor takes monitoring requests only if you started it with `--monitoring-requests` (supervised autonomy only; off by default, and `factory.monitoring_requests: false` in the project's settings forbids it). It runs each in two steps: grooming and planning first, then the build only when the risk tier is below High and within this machine's limit. Such work is never reviewed below Medium, and product work is scheduled first.

## 3. The Factory on this machine

Where the Factory cannot run in the background, for example when your organization's settings switch off Claude Code's `--plugin-dir`, `/mach pull` runs the batch in the conversation and says so in one line. You type nothing else. There is no step to turn the Factory on. The first `/mach pull` that hands it work writes its authorization on this machine, and so does `/mach factory start`. Authorization is one private file, `.factory/local/runner.json`. It is git-ignored, written for this machine's name and this folder, and never travels. A copy from another machine or folder reads as off. A file that Git tracks (committed, or added with `git add -f`) reads as off, as does one not owned by you or writable by others; status says the policy file "came from the repository". The project's tracked `factory` settings can narrow it and never widen it.

```
RUN factory status
RUN factory start            # run in the background, after Claude Code closes; the same as factory enable
RUN factory stop             # or /mach stop
```

**Two lifetimes.** A supervisor started by `/mach pull` (or by a decision you record in the terminal) is tied to this Claude Code session. When Claude Code exits it stops its running executions and exits; nothing is parked and no attempt is counted, and the next `/mach pull` carries each ticket on from where it stopped. `factory start` runs one in the background until `factory stop`, and turns a running session supervisor into a background one. `--persistent` adds a macOS per-user service that keeps it running across restarts. Either command says when a Factory is already running and never starts a second; the run skill then gives the Factory Floor's link, where it can be stopped. Output goes to `.factory/local/supervisor.log`.

**What it does.** Each execution is one `claude -p` run of the `mach-belt` workflow for one ticket. Supervised work runs this repository's tests and commands as you, with the tool list in the Operator Security Guide (the base tools and MACH's own program, `Bash(<project>/.factory/bin/mach *)`) and no operating-system sandbox. Low and Medium risk merge once review approves, as the project's merge settings allow; High risk, and a ticket whose risk is not known, waits in "Needs you" for your approval. `--autonomy observe` only discovers, takes in and plans, and starts no agent.

**Limits.** Set with `factory start` flags or the project's `factory.*` settings; the project's can only lower this machine's.

| Limit | Flag | Default | Range |
|---|---|---|---|
| `max_parallel` | `--max-parallel` | the project's own ceiling (`factory.max_parallel`, 4 unless the project sets it; `factory.max_parallel_high`, 3, of them High risk) | 1 to 8 |
| `max_execution_minutes` | `--max-minutes` | 120 | 5 to 720 |
| `max_runs_per_day` | `--max-runs-per-day` | no limit | 1 to 500 |
| `max_budget_usd_per_run` | `--budget-per-run` | no limit | 1 to 500 |
| `max_budget_usd_per_day` | `--budget-per-day` | no limit | 1 to 5000 |
| `max_attempts` | `--max-attempts` | 2 | 1 to 5 |
| `poll_seconds` | `--poll-seconds` | 300 | 30 to 3600 |

Also `--max-risk` (tickets above it wait for a person), `--no-merge` (every ticket stops before the merge station for a person), `--allow-tool` (an extra tool, such as `Bash(make test)`), `--auto-sync`, `--hooks`, `--persistent` and `--monitoring-requests`. Running `factory start` again changes only what you ask for.

**Controls.** `pause` starts nothing new; running work finishes. `resume` re-checks readiness, then starts or wakes the supervisor (`--retry <ticket>` releases a parked ticket; a decision you record releases it by itself). `stop` ends running executions and the supervisor now, whichever way it was started; the authorization stays, so the next pull or start starts it again. `disable` turns the Factory off here and it stays off: pull then runs batches in the conversation until `factory start` (`--stop` also ends running work). `/mach stop`, `/mach pause` and `/mach resume` are short forms. `RUN factory tick` makes one pass.

**A project that does not want it** sets `factory.supervisor: false` in `.factory/config.json`, or narrows it: `factory.allow_merge: false`, `factory.max_risk`, the `factory.*` limits, `factory.notifications: false`.

**What a supervised execution may touch.** One execution works on the one ticket it was started for. Inside it, `RUN next`, `review-start` and `review-tally` for any other ticket are refused ("started for <ticket> only"), `status` lists only that ticket, and the belt starts no observe pass and no `factory-tuning` ticket. When an observe pass is due the supervisor starts nothing for it: it raises one `human.required` per count of finished tickets ("An observe pass is due: N tickets have finished since the last one") and you run the pass yourself. A person-started `/mach` or belt is unchanged.

**A run that makes no progress is parked at once.** If an execution ends with the same refusal twice (a build stopped on the same task) or the belt reports `stuck` for the ticket, the supervisor records `not_progressing`, parks the ticket for a person and does not spend the remaining attempts ("Retrying would repeat it"). A killed execution (a signal, a negative exit code) is recorded as killed with its exit code and counts as a failed attempt; only a clean exit clears the count. The plan gate also refuses, at `mach intent check-plan`, a plan whose later `[impl]` task names a requirement that all of its tests already preceded, which is the plan that cannot go green. Where a parked ticket's plan is wrong, use `/mach replan` above.

**One runner per project per machine.** An ownership lease with a heartbeat enforces that. Several engineers may each run a Factory on their own machine for one repository. Every supervisor claims through the same rule as `/mach pull`, skips a slice another Factory is building and never takes one over (see "Working as a team" in section 2), so each builds only what it claimed.

## 4. Human gates

**Parking a ticket.** When a ticket should wait, park it: **Park** in `/mach decide` or on the Factory Floor, or `/mach park <ticket> "<why>"`. The Factory then leaves it alone. A pull does not start it or give it fresh rounds, it takes no place under `max_parallel` or `max_parallel_high`, and its branch, working copy, records and rounds stay as they are. It is shown as parked, with your reason, wherever tickets are listed, and a slice that depends on it says "waits for #N, parked". Naming it (`/mach <ticket>`), **Unpark**, or `/mach unpark <ticket>` carries it on from where it stopped. Parking does not interrupt a step that is already running; that step finishes and nothing is started after it.

MACH decides the order. These stay with a person:

- **High-risk approval.** The panel approves first; only then can `/mach approve <ticket>` (`RUN review approve-human <ticket> --by "<name>"`) record a person's approval, on their explicit word and after seeing the findings. A person cannot approve over a rejection. A Silver tier also needs it.
- **The merge.** A supervised run merges Low and Medium risk once review approves, as the project's merge settings allow; High risk waits for a person's approval, and `--no-merge` or `factory.allow_merge: false` stops every run before the merge. A person's merge (`/mach merge <ticket>`, `RUN merge run <ticket> --by-person`) lifts only the merge mode and the per-tier setting. It still needs an approved stage, the commit review approved and any required human approval. A new commit voids the approval.
- **Open questions, escalation after three rounds** (`blocked-requires-sme`), and anything under `needs_person`.

**Merging in a team.** When several engineers merge into one shared main, use `merge.method: "pr"`. MACH fetches `origin/main` and re-tests each ticket against it, so it sees what the others merged. It reads `origin/main` again just before it merges and re-tests if it moved. If origin cannot be reached, MACH merges nothing. The `local` method, the default, suits one person: it merges on your machine only, after checking your main already has everything on `origin/main`, and you push main yourself. `/mach doctor` warns when more than one person can push to the GitHub repository and the method is still `local`. On GitHub, protect the main branch: require a pull request, require status checks to pass, and require branches to be up to date before merging. Then GitHub refuses a merge onto a main that moved in the last instant. `/mach doctor` warns when this is not set and says how to set it.

The supervisor never: approves a high-risk change, answers an interview, merges what the project's merge settings or this machine's `--no-merge` keep for a person, widens its own tools through its own commands, or retries a lost merge or cleanup. Its tool list has no `git push` or `gh`. Section 8 explains why that is not a hard barrier.

### The security review rule

A reviewer finding may carry `class: security` and an `impact` (critical, high, medium or low); the security seat's findings are security-class without saying so, and an `impact` without the class is refused. A blocker of class security with impact high or critical, from any seat, rejects the round at every risk tier whatever the vote count, and `review.security_veto: false` does not switch it off. In rounds 2 and 3 such a blocker may be raised on any file. The way past it is a fix and a new round. A person who has read the finding and accepts it for exactly the commit reviewed can record an exception with their reason: `/mach except <ticket> <round>/<seat>/<n> "<why>"` (`RUN review except <ticket> --finding <round>/<seat>/<n> --by "<name>" --reason "<why>"`, `--expires <YYYY-MM-DD>` to limit it in time); it is never recorded unattended, and the Operator Security Guide says what it does and does not do. The supervisor also refuses unattended work while tracked settings remove the security seat (`security_veto: false`, `reviewers: 1` for Medium or High, or `high.human_approval: false`), checked on every pass.

Still open: a blocker from a non-security seat that is not marked as security is outvoted at Medium as before, and Low tickets have no security seat.

## 5. The Factory Floor

Ask the run skill to "open the Factory Floor". It starts `mach-observer` (from `.factory/bin/` or a checkout's build) and gives you a one-time link to `127.0.0.1`. A second browser takes the link kept in `.factory/local/observer/link`. "Needs you" there is the same list as `/mach decide`, and you can decide there: approve, send back, merge, accept an ADR, answer open questions, abandon. It records each decision with the same command as the terminal (`mach decide do`), and a running Factory carries the ticket on. It can also stop a running Factory. It never starts, enables, pauses or dispatches anything, and takes no lock. Stopping it never affects the line.

Four workspaces: the **Line** (stations as columns and tickets as rows; the default, key 1), the **Floor** (the isometric Factory Atlas, key 2), **Analytics** (key 3) and **Decisions** (key 4): the project's architecture decisions, the required baseline and what is covered or missing, the tickets stopped on a decision and the proposals waiting to be accepted, and each decision's text, the live tickets planned under it and the exceptions recorded against it. Decisions only reads: you accept, change or except a decision with `/mach adr ...` in Claude Code and a pull request for the ADR file. It shows the Factory as it is now; there is no playback. It is labelled **Live Factory** when it reads this machine's state, and **Simulation** (invented work) when there is none.

"Held at an earlier moment" means the playhead sits behind the live edge, so Analytics counts only what was recorded up to that moment. Nothing recorded after it is read. `L` or `End` returns to live.

Known limits: a supervisor hold is prose with no reason code, so the Factory Floor cannot show it as a wait on a person. Repeated lifecycle lines are counted again. Analytics cost leaves out failed executions, and a killed execution has no recorded cost, so real spend can be higher than shown ("a lower bound"). A repeated review round and a voided approval are **not shown on the Factory Floor page** (the observer serves them, the page does not word them). An abandoned ticket's tile still shows its last stage word, though its mast and inspector say Abandoned. Names in free text are served, labelled (see the operator guide).

## 6. Recovering an interrupted run

An agent that ends on an error outside the work (the network could not be reached, a rate limit, an overloaded service) is started again on the same step without asking: up to three times, after 1, 5 and 15 minutes. It uses none of the ticket's attempts or rounds. After the third, the ticket says that it stopped, why and when, and `/mach decide` recommends "Carry on".

Every execution is written as `claimed` before any process exists. A restarted supervisor tells these apart:

| Situation | What happens |
|---|---|
| Claimed, never started | The claim is released. Nothing ran. |
| Still running | Adopted. Not started again. |
| Ended while unwatched | Closed from its result file and the ticket's records. |
| Outcome unknown | See below. |
| The line says stop, or the ticket is parked | Left for a person. |

For an unknown outcome the ticket's stage is compared with the stage at the start. If stations recorded progress, it stands. If nothing moved and the station was **merge or cleanup, the ticket is parked for a person and never retried automatically**. Otherwise it counts as a failed attempt, up to `max_attempts`, and then the ticket is parked. No exactly-once guarantee is made: an interrupted station may repeat work it had not recorded.

The line itself is driven by what stations recorded, so `/mach <ticket>` again resumes where it stopped.

## 7. Release qualification

`RUN release status` lists snapshots. `RUN release qualify --epic <EPIC-ID or issue number> | <SLICE-ID>... [--release <id>] [--commit <sha>]` evaluates an epic, or the slices you name, on the integration branch at one commit and writes `.factory/release/<id>/readiness.json`. It reruns the project's test suite on a clean tree, which runs the repository's own code. `RUN release show <id>` prints the checks.

Qualify on any machine that has the integration branch. MACH reads each slice's ticket, verdicts, contracts and evidence hashes from the change record merged with it (`docs/changes/`), so a Factory that built none of an epic's slices reaches the same outcome as the Factories that built them. Evidence files stay on the machine that built the ticket: where this machine holds one, MACH checks it against the SHA-256 in the record, and the result's `evidence_files` counts those checked here and those held on another machine. Never edit a change record after it merges: MACH then stops counting it and the slice is blocked. A slice merged by MACH 0.21.0 or earlier has no such facts in its record and shows as `missing`.

Four outcomes:

1. **blocked**: a check failed, or a review blocker is open, with no exception.
2. **incomplete**: a required check is missing, not run or not configured, with no exception.
3. **qualified_with_exceptions**: everything else passed, but a person recorded an exception.
4. **qualified**: every check passed.

A missing check is never a pass. No scanner report means `not_run`, which makes the result `incomplete`. An exception is recorded only on a person's explicit word, after they have seen that check: `RUN release except --release <id> --check <check-id> --by <role> --reason "<text>"`. Use a role, never a name. It counts only at the commit it was recorded for; qualify again afterwards. Qualification ships, merges, tags and deploys nothing. Product's acceptance is separate: the product manager records it as a comment on the epic's issue, and the snapshot reports it (`accepted`, `rejected` or `not_recorded`) only from a comment written by the account it names, unedited, with the triage role or above.

Scanners are not run by MACH. Someone runs them and puts their reports under `.factory/release/scans/<name>.json` for the exact commit. A report counts as a scan only if it carries every fact MACH needs to judge it: `tool`, `version`, `commit` (the release commit), `exit_code`, `scanned` (a number greater than zero), `scanned_at` and `findings` (each with `id`, `severity`, `title`; `critical` or `high` fail). One example, a clean gitleaks run:

```json
{"tool": "gitleaks", "version": "8.18.4", "commit": "<40-hex release commit>", "exit_code": 0, "scanned": 214,
 "scanned_at": "2026-11-14T10:00:00Z", "findings": []}
```

A report that lacks a field is `not_run` with "report lacks <field>"; so is one that records an `error`, an exit code other than 0 (clean) or 1 (findings found), or `scanned` of 0. A scanner that found nothing to read (osv-scanner on a project with no dependency manifest exits 128) must be written down as exactly that, not as an empty list of findings, or a false "clean" results.

**The outcome line.** `qualify` prints a one-line outcome that names every check that is missing, not run or not configured, required or optional, with its reason, whatever the outcome, for example `qualified; not assessed: performance (not configured)` or `incomplete; not assessed: security.scan.osv-scanner (not run: report lacks scanned)`. Read it before you read the word qualified. Optional checks (performance with no command) never change the outcome and are never hidden. The record is deterministic: the same inputs give the same bytes.

## 8. Security boundaries in brief

- Local services bind `127.0.0.1` only and need a one-time link.
- An unattended run gets an explicit tool list, a time limit and any spending limit you set, and nothing else.
- That list holds no interpreter: its only shell rules are four read-only Git commands and MACH's own program. But MACH's program runs the project's tests and commands, and the run can write the files they run, so a prompt injection that succeeds can still reach arbitrary code as you. There is no operating-system sandbox. Read the operator guide before you pull on a machine with credentials you care about.
- Build, test and verify commands run the repository's own code with your privileges.
- Credentials: nothing in a key, token or secret-like environment name reaches an unattended run.

See `OPERATOR_SECURITY_GUIDE.md`.
