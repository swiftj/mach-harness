# MACH release notes: 0.54.0

What is new in each release, newest first, followed by supported platforms, what you need, upgrading and security notes.

## What changed in 0.54.0

From a software engineer's request: the review panel's non-blocking notes were worth fixing, but the only way to have one fixed was for a person to send the ticket back by hand, every time, and each send-back used one of the ticket's rounds. Now a project can have its notes fixed as part of the cycle. It is off unless you turn it on.

**Have the review's notes fixed**

- **`review.fix_notes`** in `.factory/config.json`: `"none"` (the default) records notes and never holds a ticket; `"important"` has important notes fixed before an approved ticket goes on; `"all"` has nits fixed too. A risk tier may set its own: `review.high.fix_notes`, `review.medium.fix_notes`, `review.low.fix_notes`.
- **Once per ticket, and no round used.** When the panel approves a round with notes at that level, the ticket goes back to the builder once with those notes. The fix is verified and reviewed again from what changed. Notes that review raises stay notes; only a blocker sends the ticket back. It never counts toward `review.max_loops`, never stops a ticket, and is never counted as a rejection.
- **The builder may disagree with a note.** For each note it changes the code, or leaves it and says why in a sentence or two. If every note is answered that way and no code changed, the approval stands and the ticket goes on. Every answer is shown to the next review, to you when you approve, on the pull request and in the change record.
- **You decide.** A ticket about to have its notes fixed can go on without it when you choose "Go on without fixing them" in `/mach decide <ticket>`. With the setting off, approving a ticket with important notes also offers "Have the notes fixed first", which does the same, using no round.

**For engineers**

- **`/mach doctor` says what your review does**: a "Review strategy" row with `review.fix_notes`, any tier that differs, the round limit, who approves before merge, whether the merge waits for a review on the pull request, and your own review seats. `mach install` says the same in one line. An upgrade never changes the setting.
- The Factory Floor shows a notes pass as "Fixing the review's notes", never as a failed round.

## What changed in 0.53.0

From a product manager's report: after restructuring a plan into 27 epics and 93 placeholder slices, none of it was visible to anyone else. A slice and its epic reached GitHub only when the slice was marked ready, so the plan lived on one laptop, nobody could help refine it, and a day of planning was lost on a change of machine.

**A plan the whole team can see**

- **Share before anything is ready.** In Product Studio, share the whole plan, one epic or one slice. The project, its epics and their slices, placeholders included, reach GitHub as drafts for the team. Nothing shared is approved, and the builders leave it alone until you mark a slice ready.
- **Teammates get it at their next refresh**, as drafts they can open and refine. If two people change the same one, you choose between the versions, as for any slice.
- **Marking a shared slice ready uses the same place on GitHub**, so its number and history carry through. You can take a shared draft back; it stays on your computer.
- **Product Studio says what is only on this computer**, where you start, so a change of machine does not lose work.
- **Sharing a large plan asks first.** More than 20 new issues are counted and shown before anything is written.

**Who is refining what**

- **Assign a slice** to a teammate or yourself. It shows in Product Studio and on GitHub, and "Mine" lists yours. It is never a lock: opening a slice someone else has warns you and carries on.

**Numbers held for later**

- **A shared placeholder holds its number.** Two specs can no longer hold the same number for different features without being told, and the next free number is offered.
- **Make placeholders from the numbers your specs already hold**, in one step.

**Slices written before Product Studio**

- They can now be brought into Product Studio, moved to another epic and named in a split. One that has shipped is never built again.

**For engineers**

- **`/mach progress` shows what is coming**: proposed slices under each epic, with who is refining them. The Factory never builds a proposal.
- **Tell MACH how to sign in for verification.** `verify.sign_in` in `.factory/config.json` says how a check signs in when the app is run for verification, such as a local stand-in sign-in and named test users. Checks that need a signed-in user can then be driven instead of ending "not proven". `/mach doctor` says when an app with users has no setting.

**After you upgrade**

- Everyone on the team should upgrade before anyone shares: an older Product Studio shows shared drafts as issues it did not write.

## What changed in 0.52.0

From a team's report: a pull request of MACH's work was 39,000 lines in 257 files, and the person asked to review it could only approve it unread. It held five tickets. The project merged with `merge.method` `local`, so each ticket was merged on one computer and never pushed, and one pull request opened by hand carried them all.

**One ticket, one pull request**

- **Install chooses how tickets are merged.** For a new project, `mach install` sets `merge.method` to `pr` when GitHub shows more than one person who can push, so each ticket gets its own pull request. One person keeps `local`. `--merge-method` sets it yourself. An existing project's setting is never changed; install says once when it is `local` and several people can push.
- **MACH says when merged tickets are only on your computer.** With `local` and a remote, `/mach status`, `/mach pull`, `/mach doctor` and the Factory Floor name the merged tickets that main holds here and GitHub does not, and what to do. MACH never pushes main.

**A change a person can review**

- **Every pull request opens with "How to review this".** It gives the size of the product code alone and what the rest is (tests, the slice's spec and MACH's records, the contract), the product files in reading order under the plan's tasks, the contract and migrations apart, where the tests are, and what you do not need to read.
- **The change record has its size**, by kind of file, with either merge method.
- **A large plan waits for you before it is built.** Past 40 product files, 15 tasks or 20 requirements (`plan.size` in `.factory/config.json`), the build waits once: build it as planned, or split the slice. MACH suggests the parts; you decide. Set `plan.size.stop` to `false` to be told without waiting.
- **The review panel works through a large change task by task** (past `review.large_change_lines`, 2,000 lines of product code) and says which tasks it covered.
- **Your approval records the size of what you approved**, and MACH says it before you approve.

**Your own review skill on the panel**

- **`review.extra_seats`** names Claude Code skills of your own that review every ticket beside MACH's seats:
  `"extra_seats": [{ "name": "team-panel", "skill": "our-review-skill", "counts": false, "tiers": ["medium", "high"] }]`
- A seat is advisory unless `counts` is `true`: its findings are recorded, shown to you, given to the builder, posted on the pull request and written in the change record, marked as advisory, and never change the outcome. A counting seat votes with the panel.
- A skill that is not installed never stops a ticket: the round goes ahead without the seat and says so. `/mach doctor` checks each one.
- In the unattended Factory a seat's skill must be in the project's `.claude/skills`, and shell commands the skill runs by itself are refused unless you allow them when you start the Factory.

**Tighter epics in Product Studio**

From a product manager who wished their epics had been scoped more tightly ("Define refund policies as rules", not "Define a rule"): an epic is what you demonstrate and accept, and its slices are as broad as it is.

- **Two questions before an epic is added.** Product Studio asks who sees a difference when it is done and what you would show then, one at a time, and proposes a title that names the outcome in your words. Your answers are kept with the epic, shown in the app and written on its GitHub issue.
- **A suggestion when an epic is broad.** An epic that names only a capability, or criteria that name no particular user, kind of data or situation, gets one note with a pattern to follow. It is a suggestion: your title stands if you keep it.
- **Split an epic, or move a slice to another epic,** at any stage: a draft, a ready slice, one being built, one shipped. `epic split` adds the narrower epic and moves the slices you name; `slice move --to-epic` moves one. A slice keeps its ID and its issue, and on GitHub its issue moves under the new epic. When the builders may already have it, Product Studio says so first; nothing built is redone. If GitHub cannot be reached, the move waits and is finished at the next refresh.
- **A slice that keeps growing says so.** Reopened or widened twice, or past `plan.size.requirements`, a slice suggests a narrower epic or moving part of it, so part of it can ship sooner.

**Work stays on its ticket**

- MACH no longer suggests fixing something outside MACH, opening an issue elsewhere, or filing a new ticket for work an existing ticket covers. A ticket out of rounds waits for you and carries on with a fix on the same ticket; `REVIEW.md`'s template now says so.

**After you upgrade**

- On a team, set `"method": "pr"` under `"merge"` in `.factory/config.json`.
- The observer rebuilds its index once on its first start.

## What changed in 0.51.0

From a team's report: a colleague reviewed a ticket's pull request and asked for changes, MACH had already recorded the ticket as merged, and the fix had to be made outside MACH.

**A review from outside MACH comes back to the same ticket**

- **Send a ticket back after it landed.** `/mach decide do <ticket> send-back` works while the pull request is open, after the merge, and after cleanup. Give your reason, or add `--from-pr` and MACH reads the reviews and line comments on the pull request and gives them to the builder as findings. `--from-pr=<address>` names any pull request, such as one you opened by hand.
- **The fix lands under the same ticket.** The builder fixes on the ticket's existing branch. The fix is verified, reviewed as the difference from what landed, and merged again. It gets its own change record, `<ticket>-2.md`; the first record is never edited.
- **Cleanup keeps a way back.** A merged ticket keeps a small copy of its folder and its branch's last commit, so a review that arrives later can still be sent back to it. `mach cleanup forget` clears them. A ticket cleaned up before 0.51.0 kept nothing: MACH says so and gives the command for a small change.

**The merge**

- **MACH reads people's reviews on the pull request.** If anyone's latest review asks for changes, MACH merges nothing and asks a person: send it back with the review, or merge anyway, which is recorded with who had asked for changes.
- **Waiting for a review is a setting.** Set `merge.pr.wait_for_review` to `true` and the Factory leaves an opened pull request unmerged until a person's approving review is on it. It is off unless you set it.

**The review panel**

- **A test that cannot fail is a blocker.** When a requirement's test would still pass with the requirement broken, the panel rejects the round: asserting that something exists where the spec gives a count, testing an order with data already in that order, asserting one obligation of several, or testing a filter with no row it should leave out.
- **Every guard has a test.** The product seat goes through each filter, scope, permission check, limit and ordering the change adds, and looks for the test that fails when it is taken out.
- **Style rules are yours to turn on.** The panel reports style only where a project rule asks for it. `REVIEW.md` now carries examples to copy.

**The Factory Floor**

- A ticket whose review asks for changes appears under "Needs you" with both choices. A merged or closed ticket has a section, "A review after it landed", where you send it back with your reason or the pull request's review.

**After you upgrade: your REVIEW.md**

MACH never rewrites your project's `REVIEW.md`. To get the new test rules, add these two lines under "### 3. Product":

```
- Every requirement's test fails when the requirement is broken. One that would still pass is no test, and a blocker: asserting that something exists where the spec gives a count or an absence, testing an order with data already in that order, asserting one obligation of several, or testing a filter with no row it should leave out.
- Every condition the change adds (a filter, a scope, a permission check, a limit, an ordering) has a test that fails when the condition is taken out.
```

Style rules go under "## Project-specific rules", one line each, for example: "A function takes at most four parameters; more are passed as one named type."

## What changed in 0.50.9

The rest of the request to keep `/mach` reliable where an organisation loads strict instructions into Claude Code. What MACH does is the same; nothing you type changes.

- **MACH says which page to read.** When a ticket stops for you, the routing sheet names the page of the run skill that covers it, so a long run finds the decision walkthrough or the architecture decisions without relying on memory.
- **`/mach-studio` loads far less.** The Product Studio skill is now a short guide, and the steps for each input are read only when that input is used, as `/mach` has done since 0.50.8.
- **The security rules are in one place.** The run skill's rules about permissions, the sandbox and a supervised Factory's limits are one short section that begins "MACH never weakens a security control; these rules make sure a person decides."
- **More rules are said plainly.** Across the run skill and the stations' skills, rules about a refused command, a missing permission and reassigning work now say who decides and what happens next.
- **The guides stay short.** A test stops either guide from growing back.

## What changed in 0.50.8

From two more reports on 0.50.6 and 0.50.7.

**The `/mach` command**

- **`/mach` loads far less.** The run skill was about 25,000 words, read in full on every `/mach` command. It is now a short guide of under 5,000 words, and the steps for each input are read only when that input is used. `/mach doctor` reads the guide and one short page. Nothing you type changes.
- **`/mach floor` and `/mach studio` are as quick as before.** Where an organisation's settings stop the skill's start-up command, MACH opens the Factory Floor or Product Studio from the conversation instead.
- **A few rules are said more plainly.** When you name a ticket, MACH reassigns the step to your conversation and tells you who had it. What MACH does is the same.

**Working as a team**

- **`/mach progress` shows every epic.** For each slice: who has it, its stage, its last activity, whether it has gone quiet, and what it waits on or holds up. It reads the slices' issues on GitHub or the ready folders in Git, and this machine's tickets. It changes nothing.
- **MACH says when a teammate has taken your slice over.** When you name a ticket and a teammate's Factory claimed its slice after your copy last moved, MACH says who and when before it carries on, and how to park your copy. Only an account with a role on the repository counts.

**Ticket workspaces**

- **Each ticket's worktree has its own record in Git.** Every ticket's record was named `repo`, so a path Claude Code's sandbox protected for one ticket could stop the cleanup of the next. A ticket's record is now `<ticket>-repo` and a lane's `<ticket>-lane-<lane>`. Worktrees made by an earlier MACH are untouched.
- **Cleanup carries on once you have removed a checkout.** When only a person can remove a checkout, MACH gives the command and finishes the cleanup when you say it is done. You no longer name the ticket again.

**Building**

- **`mach build tests` knows when a test is written.** It counted every file a task names, so a test whose code file did not exist yet was reported as not written. It now looks at the task's test files.
- **Tests for rule files no longer freeze them.** A plan that changes `REVIEW.md`, `CLAUDE.md` or `AGENTS.md` proves that nothing else changed from the slice's own commits, so the next edit to the file does not fail an earlier slice's test.
- **The workflow says how many times a station ran.** A build that made no progress was reported as having run twice when it had run five times.

**The Factory Floor and Product Studio**

- **The note about an older running app reads correctly,** and gives the command that stops it.

## What changed in 0.50.7

Fixes from two reports on 0.50.6.

**Review**

- **A review seat always starts as the reviewer.** When the workflow was handed a seat with a missing or made-up agent type, every seat failed to start. The workflow now starts such a seat as the reviewer and says so.
- **`mach review start` names the agent.** Its answer carries `agent_type`, the agent every seat is started as.
- **Review works on a ticket a person took over.** `mach review-start` and `mach review-tally` take `--holder` and pass it to the review station.
- **An agent that is not installed is a setup problem.** The ticket ends saying what to do: run `.factory/bin/mach upgrade`, then restart Claude Code. It is no longer recorded as an interruption and started again.

**The Factory**

- **An upgrade carries the Factory's allowed tools over.** A Factory turned on by MACH 0.38 was allowed Python scripts that no longer exist, and a person found out only when a decision was recorded. `mach install`, which every upgrade runs, now replaces those scripts with MACH's one program. Your limits, any other tools you allowed, and a Factory you turned off stay as they were.
- **The doctor says so.** `/mach doctor` has a "Factory tools" row while the allowed tools are still an earlier version's.

**Ticket workspaces**

- **Tickets can be opened after the last one is cleaned up.** Git deletes its `.git/worktrees` folder with the last worktree, and Claude Code's sandbox then refused to let Git make it again. MACH now puts the folder back after every worktree it removes and looks for it before it makes one.
- **The error names the fix.** If the folder is still missing and cannot be made, the error and the doctor's "Ticket workspaces" row name the folder and the one `mkdir -p` command that makes it.
- **A clone that cannot be made says why.** When the sandbox refuses a new clone its `.git/config`, the error says a clone cannot be made under that sandbox.

## What changed in 0.50.6

Planning and building are done by several agents at once.

**Building**

- **Tests first, all at once.** A build no longer writes a test, then its code, then the next test. The plan's first task creates the files and empty signatures the plan pins; then every test is written at the same time, one agent each; then the code is written. A plan with fewer than two tests is built as before, and so is a plan written before this version.
- **A code task is done when its own tests pass.** Tests whose code is still to come are expected to fail and no longer hold a task up. The whole suite must still pass when the lanes are joined and at the finish, where a failure opens a repair task.
- **More lanes.** A plan comes with its parts marked: the stubs and the tests first, then each code task in its own lane, built at the same time. Two code tasks share a lane only when they change the same file or one needs the other.
- **A wrong stub costs a correction.** The builder corrects the stub and the tests that call it, with a recorded reason. It is never a new plan.
- **The decision table's test is built from data.** MACH writes every case of a spec's decision table to `matrix-cases.json`; the test's table is built from that file, not retyped from the spec.

**Planning**

- **Scouts write the parts of a plan at once.** For a plan of 8 tasks or more, one fast agent per part finds where that part belongs in the repository and proposes its task lines and signatures. MACH writes them into the plan, and the contract engineer checks and integrates them.
- **Interfaces are pinned.** A plan has an Interfaces section with every name and signature the tests call, so tests and code written by different agents agree.
- **MACH writes the file map** at the end of a plan.

**From a conversation**

- **`/mach pull` runs through the workflow for one ticket too.** The workflow starts the scouts, the tests, the lanes and the review seats at the same time. It needs no `--plugin-dir`, so it runs where an organization switches that off and no background Factory can start.
- **Where workflows are switched off,** the conversation says so in one line and starts the same work as sub-agents, still at the same time. `/mach doctor` says when an organization's settings switch workflows off.

To update: `.factory/bin/mach upgrade` in the project, then restart Claude Code there.

## What changed in 0.50.5

You have the last word at every stage, and fewer things stop for you. This release also carries everything in 0.50.4, which was tagged and not published.

- **Plan again or change scope at any stage up to your approval.** "Plan it again" and "Change the slice's scope here" were refused once a ticket had been verified or reviewed. They now work from the plan up to your approval. What verification and the reviewers recorded is kept with the old plan, and the ticket starts fresh with all its rounds. Once a ticket is approved for merge, a change is a new ticket's.
- **Carry on works on any built ticket.** You can send a built ticket back to its builder with your guidance whether or not it had stopped for you.
- **A verification is never stuck on a check that cannot be driven.** A check marked as not drivable before its driver ran left a command-line project's verification unable to finish or begin again. The finish now accepts the mark and stops for you over that check. Naming a check's own driver by its file runs that check. `mach verify start` begins a verification that is under way again and keeps its evidence.
- **Checks that need a real password or API key.** The app under test gets whatever your session has set, so such a check is driven like any other when the setting is there. When it is not, the verifier names the setting and says what to do: set it in the shell you start Claude Code from, then verify again.
- **Tests that fail only because the machine is busy.** When a build's suite fails in tests outside the ticket's changes, MACH runs it once more. That second run now waits for other builds' test runs to end and has the machine to itself, so a test file that timed out under load passes and is recorded as suspected flaky. Not on Windows.
- **The readiness audit can use a clean checkout when you ask.** It runs in the project's own folder as before. When it fails and the folder has uncommitted files, the notes name them and suggest `mach audit run --clean-checkout`, which runs the build, tests and lint on the committed code alone and changes nothing in your folder. Set `audit.commands.setup` if the tests need installed packages.
- **The Factory Floor shows tooling changes.** A "Tooling changes" section under "What just happened" lists each change made without a ticket: who, when, what it did, the files, the commit, how lint and tests ended, and its pull request.

To update: `.factory/bin/mach upgrade` in the project, then restart Claude Code there.

## What changed in 0.50.4

A build that is nearly done repairs itself and keeps going.

- **A finished build whose tests fail is repaired in place.** When every task is built and the whole suite fails, often on one test from an earlier slice (a list of routes that needs a new entry, a line of the README), the build station opens a repair task by itself. Everything already built is kept, no plan is written again, and no review round is used. Before, the only ways on were to plan the ticket again or park it.
- **Nobody is asked.** A ticket whose finish opened a repair task does not stop for you: the line runs a builder again, which fixes what failed and finishes the build. The reviewers see the repair and every reason the builder gave.
- **A test from an earlier slice can be brought up to date.** Where an old test holds something the ticket rightly changes, the builder updates it with a recorded reason. It may not weaken a test to hide a fault in the ticket's own code.
- **A file the plan left out no longer stops a build.** A builder that finds a file must change with the work, though the plan did not list it, changes it with a recorded reason and carries on. It stops for a plan defect only when the plan cannot be followed at all.
- **One yes when you are needed.** After three repairs in a round the station opens no more by itself. `/mach decide` then offers "Repair it in place" first, and the Factory Floor has the same choice. You can add what to fix in your own words. `mach build repair <ticket>` does the same from a terminal.
- **The planner looks for tests that list things.** When a ticket adds a route, a page, a command or a documented item, the contract engineer looks for the tests and docs that list them one by one and puts them in the plan, so the builder updates them as part of the work.

Still to come: a test file that times out only because several builds are running at once still counts as a failure until it is run again.

To update: `.factory/bin/mach upgrade` in the project, then restart Claude Code there.

## What changed in 0.50.3

You decide a ticket's scope where it stands, and MACH records it.

- **Change any ticket's scope without going back to grooming.** "Change the slice's scope here" in `/mach decide` was offered only for a slice from Product Studio. It is now offered for a ticket groomed in the project too, in the same situations, including a build that stopped at its finish. Say what you decided: it is recorded under your name, the contract engineer writes it into the spec as an amendment and plans again from it, and "Undo the amendment" takes it back. There is no interview. You can also just tell the agent; it records the decision the same way.
- **A planner's question about a local ticket stops for you.** When the contract engineer finds something in a spec it cannot plan around, the ticket stops for your answer and your answer amends the spec. For a ticket groomed in the project this was refused, and the agent was sent back to the interview.
- **Change your mind after a re-plan.** When you send a ticket to be planned again and then think better of your reason, give the new one before the plan is written (`mach intent replan <ticket> --reason "..."`, or tell the agent). It replaces the first, which is kept beside it, and no plan is written to the first.
- **The planner is given your reason.** A re-plan's reason was recorded and reached the new plan only if the agent repeated it. The plan brief now carries it, marked as what the plan must answer.
- **Conflicts with shipped rules are looked for before the build.** The plan brief lists the invariants in force from shipped slices that the ticket does not change. The contract engineer checks its plan against each and stops for you where the ticket cannot be built without breaking one. Such a conflict was found before only when the whole suite ran, after everything was built. This is the planner's reading, not a mechanical check, so one can still be missed.

To update: `.factory/bin/mach upgrade` in the project, then restart Claude Code there.

## What changed in 0.50.2

A change to your project's tooling no longer needs a ticket.

- **Tooling changes are made directly.** Tooling is how the project is built, checked and tested, and none of its product: ignore files (`.gitignore`, `.prettierignore`), a formatter's, linter's or editor's settings, a tool's version file, build scripts (a `Makefile`, a `justfile`), CI workflows, and `package.json`'s scripts. Ask for such a change and the agent makes the edit in the project's own folder and lands it with `mach tooling land <file>... --why "<what it does>"`. There is no ticket, interview, intent, spec, plan, policy pack or review.
- **What the command does.** It checks that every named file is a tooling file, runs the project's lint and test commands with the change in place, and commits those files alone; your other uncommitted files are left as they were. Where the project merges by pull request (`merge.method` is `pr`), the change goes on its own branch with a pull request, and the folder returns to its branch. Each landing is one line in `.factory/tooling.jsonl`.
- **What counts is fixed.** The file's name decides, never the agent's judgement. `mach tooling check <file>...` says which each file is. A `package.json` counts only when nothing but its scripts and tool settings changed; a dependency change, source, tests, contracts, specs and migrations go through a ticket as before.
- **When lint or the tests fail.** Nothing is committed and the failing lines are shown. If the failure is not the change's to fix, you can land it on your word with `--anyway "<why>"`, which is recorded.
- **The audit fixes tooling this way.** When the readiness audit fails on something a tooling file would fix, MACH offers to make that change now. A hardening ticket is for what is left, such as adding a test suite.
- **A hardening ticket answers no policy pack.** It changes how the project is built and tested, not what the product does.
- **A failed audit says what failed.** The audit's notes now give the lines of a failed test or lint command that name a failure. When the project's own folder has uncommitted or untracked files, the notes name them and say the command saw them too, since a ticket is built from a checkout that does not have them.
- **The Factory Floor's words at the approval gate.** The isometric view says "Review Panel", "HITL APPROVAL", "Ticket 44 needs approval", "Approval Gate", and on the gate's note "Ticket 44 waiting" and "Must be approved".

To update: `.factory/bin/mach upgrade` in the project, then restart Claude Code there so agents read the new rule.

## What changed in 0.50.1

Two fixes to `/mach doctor`, from a report on a company's Mac.

- **An account your company manages is read.** GitHub gives such an account a name with an underscore and the company's short code (`name_company`). The doctor took that for no name at all, so "Requests: permission" said the signed-in account's name could not be read. It now reads it and checks the account's permission.
- **The models check says what to do when Claude Code's sandbox stops it.** When Claude Code runs the doctor in its sandbox, the Claude Code that the doctor starts to ask each model may reach none of them, and the row said only that no model answered within 60 seconds. The row now says that this happens inside Claude Code and gives the command to run in a terminal instead: `.factory/bin/mach doctor --models`. What that finds is kept for the machine. A model that is stopped at the time limit also has what Claude Code printed in its row.
- **A background run trusts the certificates your shell trusts.** The Factory gives its runs a small environment. It now passes on which certificate authorities to trust (`NODE_EXTRA_CA_CERTS`, `NODE_USE_SYSTEM_CA`, `SSL_CERT_FILE`, `SSL_CERT_DIR`) and `ALL_PROXY`, which a company's network may need. No credential is passed, as before.

To update: `.factory/bin/mach upgrade` in the project.

## What changed in 0.50.0

MACH is one program.

- **One program is the whole of MACH.** `mach`, at `.factory/bin/mach`, does everything MACH does: every station, the orchestrator behind `/mach`, the Factory, Product Studio's commands, and installing MACH. It carries the skills, agents, templates and the belt workflow it installs, so one file is a whole install and what it writes always matches its version. MACH needs nothing else on your computer: no Python, no other runtime. A project written in Python is still built and tested with the project's own `python3`, as any project's own tools are.
- **0.38.1 was the last version with Python.** It is also tagged `python-final`.
- **It installs, updates and removes itself.** `install.sh` fetches `mach`, checks it and runs `.factory/bin/mach install`. After that: `mach install` brings MACH's files back to the program's version, `mach upgrade` fetches the newest release (or `--release <version>`), checks it, has it answer `mach version` and only then puts it in place, keeping the one before as `.factory/bin/mach.previous` for `mach upgrade --back`; `mach uninstall` removes what MACH installed; `mach installed` says what is installed and what you changed; `mach programs` brings Product Studio's app and the Factory Floor to the installed release.
- **Released for Macs with Apple silicon.** Each release carries `mach-darwin-arm64`, with its checksum, build attestation and SBOM. On Linux or Windows, build `mach` from a checkout of MACH's repository with Go (`make mach-linux`, `make mach-windows`) and install it with `MACH_SOURCE=<the checkout>`; those builds are not published or verified. Product Studio's app and the Factory Floor are still published for Macs with Apple silicon and Linux.
- **One way to install.** MACH is installed in each project; the Claude Code plugin is gone, and with it `/mach:init` and every `/mach:<name>` command. You type `/mach ...`, and the other commands are `/mach-<name>` (`/mach-studio`, `/mach-intent` and the rest).
- **What you type, and what MACH records, are the same.** Your commands, the records under `.factory/` and in each ticket's folder, and what Product Studio and the Factory Floor read are as they were in 0.38.1, and 0.50.0 carries on a ticket that 0.38 started. Wording, the layout of MACH's JSON answers and the commands its skills run are new.
- **Updating from 0.38.** Run the installer again in the project. It removes the files 0.38 installed (a file of MACH's own that you changed is saved in `.factory/mach-backup-<time>/` first), leaves every record alone, and adds any missing setting at its default. If you ran the Factory in the background, start it again with `/mach factory start`: the tools an unattended run may use now name MACH's own program, so it asks for your consent again.
- **Exit codes say how a command ended.** 0: done. 1: refused, with a code and what to do next. 2: the command line was not understood. 3: the program itself failed, and a fault record is written. Several commands that answered and then exited non-zero, such as a check that found problems, now exit 0 and say how it went in their answer (a `status`, `done`, `valid`, `ready` or `complete` field). `/mach doctor` always exits 0.
- **Verify drivers are shell scripts.** A check's driver is a short shell script that calls `mach verify do` to drive the app and keep what it saw. A driver 0.38 saved is written again the first time its check is verified.
- **Abandoning is never offered.** When a ticket stops, the choices are ways to carry it on; MACH never proposes abandoning it or starting over. You can still abandon a ticket on your own word with `/mach abandon`, which deletes its work from this machine.
- **More tickets at once.** `factory.max_parallel` is 4 and `factory.max_parallel_high` is 3 by default, as in 0.38.1.

Also in this release:

Fewer tickets are marked High risk, and every High tier says why.

- **Risk follows where a rule is enforced, not what a file is called.** A file was High when its path held a word such as `auth`, `login`, `session`, `roles`, `checkout`, `pricing` or `schema`. High now means the change touches the place a rule is enforced or something that cannot be undone: server-side sign-in and permission checks, code that moves money, a database schema or migration, an existing published contract, deleting stored data. A screen, component, hook or form check that shows or collects those things is Medium.
- **Single-page apps are judged as client code.** In a single-page app, and in the client folder of a project that also has a server, High is kept for where tokens are stored and handled, the OAuth client settings, security headers and the content-security policy, and the API contract.
- **Contracts are what others build against.** A `.d.ts` file is a contract only when its package publishes it as its types. A validation schema (`login.schema.ts`, a zod or yup file) is not a database schema.
- **Every High says why.** A ticket's record holds the rule that made it High, as a code and in words (`risk_reason` in `cell.json`). `mach intent status` and the plan check show it.
- **A person can lower a tier.** `mach intent risk <ticket> <tier> --by "<name>" --why "<reason>"` records who, when and why. It is refused inside a supervised Factory execution; the Factory's own agents may raise a tier and never lower it. A person's tier holds over grooming's tier and a security scan's floor, and the plan check accepts a tier below grooming's only then.
- **A project can tune the rule.** Under `risk` in `.factory/config.json`, `enforcement_points` names folders or patterns that are always High, and `not_enforcement_points` names those that never count.
- **A ticket with no tier yet takes an ordinary place.** When several tickets are scheduled, one whose risk has not been judged yet counts as an ordinary ticket, not a High-risk one, so it does not hold a High place it may never need.
- **The trade.** Some changes that needed a person's approval before, such as a login screen or a checkout page, now get the ordinary Medium review: two of three reviewers approve, and no person's approval is required. What High asks once a ticket is High is unchanged.

Slow tests run less often, and MACH shows which tests are slow.

- **A heavy tier of tests.** List your slowest tests under `build.heavy_tests` in `.factory/config.json`: each entry a test file glob such as `"scripts/**/*.test.ts"`, or `{"tests": [<globs>], "guards": [<globs>]}` naming the files those tests protect (the Makefile, the scripts, the linter's settings). The build's checkpoint runs of the whole suite leave them out. A task that changes what an entry guards, or its test files, brings that entry back into the next checkpoint. The build's finish, the join of its lanes, verification, the merge's re-test and release qualification still run everything, so nothing reaches main without them. Without the setting, nothing changes.
- **How a test file is left out** depends on the test command: vitest's `--exclude`, jest's `--testPathIgnorePatterns`, pytest's `--ignore`, and for Python's unittest the suite's own files less the heavy ones. Gradle, Maven, `go test` and `cargo test` cannot leave a file out by name, so name a lighter command in `build.commands.test_checkpoint` for checkpoint runs; without one, checkpoints run the whole suite as before, and the ticket's time lines say why once.
- **The time saved is shown.** A ticket's time lines say how many checkpoint runs left the heavy tests out, how many ran some of them because a task changed what they guard, and how long they took where they ran.
- **Which tests are slow.** Each whole run of the suite keeps how long each test file took, read from the runner's own report (vitest's and jest's JSON report, pytest's JUnit XML, the XML reports Gradle and Maven write anyway, `go test`'s own lines), never from another run. Python's unittest gives no time per file, so nothing is kept for it. A ticket's time lines name the few files that take most of a whole run, such as "`scripts/working-copy.test.ts`: 14 s of 61 s".
- **`/mach doctor` lists the slowest test files** and their share of a whole run, from the latest whole runs across your tickets. When a few files take more than half of a run, it suggests listing them under `build.heavy_tests` and shows the setting to write. It never changes the setting.
- **The observe station proposes making them cheaper.** When the same test files are slow across finished tickets, the observe station can propose a ticket to make them cheaper, with the tickets and times as its evidence. It is filed as an ordinary ticket, not a rule change, and goes through the line like any other work.

Planning starts from what MACH already knows.

- **A plan brief.** Before the contract engineer starts, `mach intent plan-brief <ticket>` writes `plan-brief.md` in the ticket's folder: the architecture decisions that apply, with their decisions; exceptions a person granted; the project's contract files; its test command and where its tests are; what exists at the paths the spec names; the policy packs the spec answered; the shipped rules the slice changes, with the tests that name them; the risk tier and why; the settings that bear on a plan; and what the plan check holds a plan to. It is written again only when what it says changes. The engineer looks in the repository only for what the brief marks as not known.
- **A plan skeleton.** For a ticket with no plan yet, the same command writes the frame of `plan.md` from the spec: the header with what MACH knows, the test command, one test task for the decision matrix naming every case, one per scenario, every requirement, invariant and scenario given to a test task, and implementation stubs in test-first order. The engineer fills in the places marked `<fill: ...>`: each task's files, the contracts, the file touch map, the dependencies and the engineering decisions. The plan check names each place still to fill. `mach intent plan-skeleton <ticket>` never writes over a plan someone wrote; `--fresh` keeps that plan in `plan-history/` first.
- **Lanes only when they can matter.** The brief and the skeleton say when looking for parts to build at the same time is not wanted: `build.max_lanes` is 1, or the skeleton has fewer tasks than `intent.lanes_from_tasks` (6 by default). A plan without lanes passes the plan check, as before.
- **Effort follows risk.** The contract engineer runs at high effort for a High-risk ticket and at medium effort otherwise. Its model is still the one the settings name.
- **Planning's time is on record.** A planned, building or built ticket's time lines say how long its planning took and how many times the plan check refused before it passed.

## What changed in 0.38.1

The Factory Floor says what is happening now.

- **A time counts from the latest start.** A ticket that went back to a wait after a person unparked it or carried it on counted its wait from the first time it stopped, so a wait of an hour could read as more than a day. A wait now counts from when a person last unparked the ticket or carried it on, or from when work on it last started, where that is later.
- **"Building for" is the work going on now.** A build station left open for hours while nothing ran read as hours of building. The time now counts from the start of the latest unbroken stretch of work (builders one after another with short breaks are one stretch). When no agent has been at work on the ticket for more than ten minutes, the row says so and shows no running time.
- **"Where the time went" lists each station once.** It showed every visit, so a ticket sent back several times listed Plan, Build, Verify and Review many times over. It now shows each station's latest visit and says which visit that is ("3rd time"). The ticket's full record keeps every visit.
- **A station's typical time is not inflated by rework.** It takes one length per ticket, the ticket's latest finished visit to the station.
- **A ticket at work is not in "Needs you".** A ticket whose step a worker had was listed as a decision, with a warning headed "Before you decide". `/mach decide` and the Floor now list it apart (`at_work` in `decide --json`), and a person who names the ticket can still take it over.
- **A step the builder was refused is not a stopped build.** While a builder has the ticket, a command it was refused (for example changing a task outside a revision round) is something the builder is told and works past. The Floor said "The build stopped at a gate" although the builder was running. It is a stop only once nobody holds the ticket, and then it is said without internal names: "The builder stopped: its last step was refused, and nobody is at work on the ticket now."
- **High risk is said plainly.** A High-risk ticket's row on the Line carries "High risk: needs a person's approval" from the moment it is on the line, and its panel says in full what that means: a person must approve it after review, before it can merge. Once a person has approved it, the panel names who did.
- **A decision made in the Factory Floor is picked up in Claude Code.** Nothing can close a question that is open in the terminal when you decide in the Floor, so the question now says so: press Esc and MACH carries on. MACH reads the ticket again before asking twice, and when you pick the choice you already made, it says where and when it was made ("Approved by Dana Smith in the Factory Floor at 12:00 UTC") and carries on.
- **More tickets at once by default.** `factory.max_parallel` is 4 (it was 3) and `factory.max_parallel_high` is 3 (it was 1), for new installs and wherever a project's settings name none. A project whose `.factory/config.json` already names them keeps its own values: change them there.
- **A ticket parked again reads as parked** where MACH's own list says so, even if the page holds only the earlier unparking.

## What changed in 0.38.0

A faster builder.

- **A builder reads one brief, once.** Every builder used to start by reading the whole plan, every contract and every ADR that applied, and a builder is started many times in one ticket. MACH now writes one short `build-brief.md` per ticket with each ADR's decision, the plan's engineering decisions, the contracts and the commands. Each task names only the ADRs that cover its files. The ADRs, the plan and the spec still bind exactly as before.
- **The builder runs on Opus.** New installs build with Opus at high effort. It costs about twice Sonnet per token at Anthropic's published rates, and the time a build loses is mostly failed attempts. The verifier, the audit and the reviewers stay on Sonnet, with settings of their own (`models.verify`, `models.audit`, `models.review`). A project you already have keeps its `models.build`; `/mach doctor` tells you when it is still Sonnet and gives the line to change.
- **Lanes get room to run.** Builders across all tickets share `factory.max_builders`. Its default was `max_parallel` (3), so with other tickets building, a ticket's second lane waited. The default is now `max_parallel` plus `max_lanes` minus one (5), so one ticket can open all its lanes while others build.
- **A lane that waits says why.** The Factory Floor's Line, the ticket's panel, `/mach status` and `/mach decide` say which lane waits for a builder place, how many places are in use and by which tickets.
- **One dependency cache for the project.** A cache folder given in `commands.env` as a relative path is now taken from the project's main folder, not from each ticket's checkout, so every ticket and lane shares one download.
- **Clearer words about branches.** A ticket is built on its own branch, `feature/<ticket>`, never on the main branch. MACH's messages and guidance said "the main checkout" for your project's own folder, which read as if work happened on `main`. They now say "the project's own folder", and the build's start names the branch it builds on.

**A ticket that needs another ticket's code.** Three changes, from one build that started without the code it depended on and could only be rescued by planning it again.

- **Main is brought in between tasks.** A build used to pick up the main branch only when it started. Now, before handing out each task, it checks whether main has moved and merges it into the ticket's branch. It never does so in the middle of a test-then-code pair, with uncommitted work, or while lanes are open, and the next step then runs the whole suite. A conflict goes to the builder, as it does at a build's start. `build.py update <ticket>` does the same on request, and builders are told to use it, never to stop or ask for a re-plan because code they need is on main.
- **The freshest main.** A pull request merges on GitHub first, so your local main can be behind. The build now fetches the main branch from its remote, and when the remote is ahead it brings in the remote's commit and says so ("your local main is 23 commits behind origin/main"). Your own main and your project folder are not changed. If the remote cannot be reached, the build uses your local main, says so once, and tries again in 30 minutes. `"build": { "fetch_main": false }` turns the fetch off.
- **A dependency you decide on reaches the scheduler.** When your answer to the contract engineer is "build that slice first", the amendment now records it where the scheduler reads it (`spec-amend --depends-on`). A slice not yet started waits for it. A ticket already in the line waits before its build starts, says which slice it waits for, and carries on by itself once that slice is merged, on GitHub or locally. `/mach decide` offers "Build it now anyway", with your reason, and Park.

**Staying out of a ticket's checkout.** Inside Claude Code's sandbox, once a shell in your session has worked inside a ticket's checkout (a `cd` into it), the sandbox protects that folder the way it protects the project's own `.claude` paths, and no command inside the sandbox can then remove it. Cleanup's `git worktree remove` is refused part of the way. The project guidance and the run skill now tell agents never to `cd` into a ticket's folder or checkout, and to use an absolute path or `git -C <path>`. When Git is refused this way, cleanup explains the cause, says nothing is lost, and gives the one command that finishes the removal from a terminal outside Claude Code.

## What changed in 0.37.1

Three reports from a project run inside Claude Code's sandbox, where no background Factory can run.

- **A ticket you drive by hand still tells its slice's issue.** Where no Factory can run, you drive each ticket in the conversation. The slice's issue was then told it had shipped only by a later `/mach pull`, so Product Studio kept showing it as being built. Now the next step you drive, and `/mach` or `/mach status`, bring the issue level: the comment, the `mach:shipped` label and the closed issue, written by MACH the way the Factory writes them. You never need the internal command or its key. `/mach product reconcile` still does the same on request.
- **A wrong project folder is said plainly.** `--project` takes the project's folder on your computer. Given a GitHub repository's name by mistake (`--project owner/repo`), `ticket.py update` ended in an internal `FileNotFoundError`. Every station's script now checks the folder first, says it does not exist, and says when the value reads like a repository's name.
- **A cleanup that Git could not finish says so, and the next one is not stopped by it.** Inside Claude Code's sandbox, Git can be refused part of the way through removing a ticket's checkout ("Operation not permitted"), for example when the checkout holds a `.claude` folder, which the sandbox never lets a command delete. The files Git had already removed then showed as deleted, and the next cleanup refused over them as uncommitted changes. Cleanup now says what Git said, which protected folder is there, that nothing is lost, and the one command that finishes the removal from a terminal outside Claude Code. A committed file that is only missing from the checkout no longer counts as uncommitted work: cleanup names it and goes on. A real uncommitted change still stops it.
- **`/mach doctor` names committed paths the sandbox protects.** Claude Code's sandbox never lets a command write `.vscode/`, `.idea/`, `.gitmodules`, `.gitconfig`, `.ripgreprc` or the shell's startup files. The doctor says which of these the project commits.

## What changed in 0.37.0

You can park a ticket, `/mach pull` works the same whether or not the Factory can run in the background, and `/mach help` lists the commands.

**Park a ticket so the Factory moves on**

- **Park** says "not now". Choose it in `/mach decide`, on the Factory Floor, or type `/mach park <ticket> "<why>"`. It takes your reason in your words and works at any stage.
- A parked ticket is never started by `/mach pull`, the Factory or `product dispatch --ready`. It gets no fresh rounds, takes no place under `max_parallel` or `max_parallel_high`, and sends no notification.
- Its work is kept exactly as it is: branch, working copy, records and rounds.
- The status, `product plan`, pull's report and the Factory Floor show it as parked, with the reason, who parked it and when. A slice that depends on it says "waits for #N, parked".
- To bring it back, name it (`/mach <ticket>`), choose **Unpark**, or type `/mach unpark <ticket>`. It carries on from where it stopped. A ticket parked after its last round gets the carry-on it would have had.
- "Parked" now means only this. A ticket the Factory stopped because its attempts ran out reads "stopped".

**`/mach pull` does one thing**

- Before handing a batch to the background Factory, pull checks that the Factory can run here. Where it cannot, such as when your organization's settings switch off `--plugin-dir`, pull runs the batch in the conversation and keeps going until nothing more can move. It says so in one line, "This batch runs here, in this conversation.", and suggests no other command.
- Pull says work has started only when an execution is running.
- A Factory that takes a batch and then cannot start it gives the tickets back and stops. The next pull or status says they run here.
- You no longer need `--here` or `/mach factory disable` to make pull work. `--here` is still there.

**`/mach help`**

- Claude Code's menu shows `/mach` once and nothing of what follows it. `/mach help` prints what you can type, grouped by what it is for, and `/mach help adr` (or any word) shows only the commands that match. It works in any folder.

**Also**

- When a ticket's working copy cannot be made, MACH no longer tells you to run `git config extensions.worktreeConfig true` if that setting is already on. It says what Git refused.

## What changed in 0.36.0

Builds are much faster on a project whose test suite is slow, with nothing to turn on.

Before this release MACH ran the project's whole test suite at almost every step of every task. A suite that takes four minutes cost four minutes or more for each task, and again for every retry.

- **A task is judged by its own tests.** Seeing a new test fail runs that test alone. Finishing a task runs the tests this ticket has added or changed. This works for Gradle, Maven, vitest, jest, Go and Rust as well as Python.
- **The whole suite runs at checkpoints.** It runs at the start, at the end of each lane, when lanes are joined, at the finish, and in between only often enough to cost about a tenth of the build's time. A fast suite still runs at nearly every task. If a checkpoint fails, MACH names the tasks built since the last whole run.
- **You see the time before it is spent.** The build's start says how many tasks there are, how long one whole run takes and about how long the build will spend on tests.
- **A builder can try its tests cheaply.** `build.py try` runs the open task's tests and records nothing, and builders are told not to run the whole test command themselves.
- **A slow suite no longer runs into the time limit.** When you have not set `audit.timeouts.test`, the limit is three times the measured suite time, at least 300 seconds. A run stopped by the limit is no longer called a test failure, and `/mach decide` offers "Give the suite more time".
- **Commands that start from nothing are pointed out.** The audit and `/mach doctor` flag a test, build or lint command that forces everything to run again, such as Gradle's `--rerun` or `--no-build-cache`, `mvn clean test`, `go test -count=1` or `jest --no-cache`, and say what to write. MACH needs none of these: a test that changed always runs again.
- **Work is picked up again after a network failure.** An agent that ends on an error outside the work (the network, a rate limit, an overloaded service) is started again on the same step, up to three times, after 1, 5 and 15 minutes. After that the ticket says plainly that it stopped and waits for you, with "Carry on" recommended.
- **You see where the time went.** `/mach decide` and the status show the time spent on tests, how much of the elapsed time was waiting with nothing happening, and any task that has been refused three times or more, with the choice to send the plan back.
- **Rounds read correctly.** A ticket says "in round 1 of 3". It used to say "1 used, 2 left" while still in its first round.

If you want the whole suite at every task as before, set `"build": { "suite": "every-task" }` in `.factory/config.json`.

Where MACH cannot run one test file alone (a test command it cannot see into, or a test framework it does not know), it runs the whole suite as before and tells you once. Give it the command in `build.commands.test_file`, with `{files}` where the test files go.

## What changed in 0.35.1

A Gradle project in a restricted sandbox no longer loses your Gradle settings.

- Gradle keeps its settings and its cache in one folder, `~/.gradle`. When MACH pointed Gradle at its own cache folder, Gradle stopped reading your `gradle.properties` and init scripts, so a build behind a company proxy or a company repository failed. MACH now links those files into the folder it points Gradle at. Nothing is copied, so a password in them stays in one place.
- MACH now tests the folders Gradle writes (`caches`, `daemon`, `native`, `wrapper/dists`) and not `~/.gradle` itself. Where your sandbox allows those, Gradle stays where it is and nothing changes.
- You do not need to edit MACH's own files to get past this. To keep Gradle in a folder of your choice, set `GRADLE_USER_HOME` yourself or under `commands.env` in `.factory/config.json`; MACH then leaves it alone.

## What changed in 0.35.0

The Factory Floor's drawing shows that work is happening. From the whole plant on screen you can now tell at a glance whether anything is running, where, and what waits for you.

- **A running ticket's bay is alive.** While an execution runs at one of a ticket's stations, the belt in its bay runs, its floor lamp breathes, and the line from the supervisor to the bay carries a flow. All three stop when the execution ends.
- **Each record shows.** Every record MACH receives for a ticket rings once on its mast, so a busy ticket flickers at its own pace. A ticket reaching a station, and a merge landing, ring once where they arrive, and a ticket on its way between stations leaves a short trail.
- **What just happened stays visible for a moment.** After a verdict, a review vote or decision, an approval or a merge, the ticket's mast keeps a ring that fades over 30 seconds.
- **A ticket waiting for you is calm and clear.** Its bay is still, and its mast shows one slow ring in the colour of "a person".
- **Running or not.** The supervisor's console in Intake has its lamp lit while a Factory runs here. A line at the lower left of the drawing, at every zoom, says what is at work, how many tickets wait for a person and how long ago the newest record was: "2 tickets at work. Last record 12 s ago." or "Nothing is running. Last record 3 h ago."
- **An idle Factory looks idle.** Nothing in the drawing moves unless a record says work is going on. With reduced motion turned on, the same signs are drawn still.
- **Reasons in words.** A gate's panel now says in plain words why a spec amendment was opened, recorded, refused or undone, why an app could not be driven during verification, and when a person set a verification aside.

The palette, type, layout and the other workspaces are as they were.

## What changed in 0.34.0

The person running the factory decides. Your decision about a Product Studio slice that is in the line now changes the slice's spec, every station works from the changed spec, and the product manager is told, not asked.

- **Your answer amends the spec.** When the contract engineer stops with a question, `/mach decide` recommends **Answer it here** and the work carries on at once. The contract engineer writes your decision into the spec, and MACH checks the result the way it checks any spec and records it as an amendment: who decided, when, your words and the exact difference. The spec is then named, for example, `SLICE-009 r1 + amendment 1`.
- **Moving requirements to another slice is one recorded step.** The IDs leave this slice's spec and the amendment says where they went. The slice they moved to is told on its issue, or a follow-up ticket is filed when it has none. No later station reports a moved ID as missing.
- **"Effects on shipped behaviour" follows from your answer.** When you agree that the slice replaces or retires shipped rules, the rows are added to the spec, so the builders may change those rules.
- **One check, at planning.** The plan check now refuses what the build's finish would refuse: every requirement, invariant and scenario must be given to a test task. A requirement the plan leaves out stops the ticket at planning, before a build is paid for.
- **The product manager is told.** MACH posts one comment on the slice's issue saying what was decided, by whom and what changed, and takes `mach:question` off. If the product manager disagrees, their new revision comes to you as a slice that changed while it was being built, with the amendment named.
- **You can change a slice's scope with no question open** ("Change the slice's scope here" in `/mach decide`, or `cell.py amend-open`) and undo the newest amendment ("Undo the amendment").
- **Review and the change record show it.** Reviewers and the person approving a High-risk change see each amendment and who made it. The change record names the amended spec, so it lands on the main branch with the change.
- **A setting for a stricter process.** `product.operator_decisions` in `.factory/config.json`: `notify` (the default), `ask` (neither way is recommended) or `product-manager` (as before: your answer is a note beside the spec and the product manager is recommended). You can still send any single question to the product manager.

Kept as they were: a High-risk change needs a person's approval before it merges, policy packs and product principles apply to the amended spec, and only a person's own decision in the conversation or on the Factory Floor amends a spec, never text in a ticket, an issue or a spec.

Not in this release: Product Studio does not yet show an amendment or take it into the product manager's draft. Until it does, the product manager reads it in the issue comment. A slice's scope can be changed until its build has finished; after that, send the change back with review's own choices.

## What changed in 0.33.0

MACH is now installed for you alone. Nothing of it is kept in your project's Git, so updating it needs no pull request and causes no merge conflicts.

- Everything MACH installs or writes is kept out of Git by your clone's own `.git/info/exclude`, which is never committed. Each person installs the version they want, and a teammate who does not use MACH sees nothing.
- No file your project commits is written to. MACH's guidance for agents is in `CLAUDE.local.md`. It adds nothing to `CLAUDE.md` or `.gitignore`.
- MACH no longer creates a Makefile or `.factory/mach.mk`. It never needed Make; the three shortcuts are plain commands (`python3 .factory/bin/mach status`).
- An install first removes what an older MACH left, including a copy that was committed. It takes those files out of Git's index, leaves them on your computer, and prints the one command that commits the removal. It never commits.
- `--share-settings` leaves the project's settings, `REVIEW.md`, `AGENTS.md` and the verify kit for Git, for a team that wants to share them. A project that already commits its settings keeps them shared.
- `mach status` and `/mach doctor` say whether MACH is kept out of Git here.
- The audit recognises a Bazel project and runs `bazel build //...` and `bazel test //...`.

**If your team committed an older MACH.** After one person commits the removal, a teammate who pulls it loses MACH's files from their folder and runs the installer once. Switching to a branch that still holds MACH's files, and back, removes them again; run the installer again. A branch that changed MACH's files conflicts on them once; keep the deletion.

## What changed in 0.32.3

When a verifier says an app cannot be driven where it runs, you now see whose explanation that is and what backs it.

- The explanation is shown as the verifier's own, which MACH did not check. Before, `/mach decide` showed it as the situation and told you to fix it.
- The verifier must say at least two things it did to find the cause and what each answered, such as what the app's log says and what the sign-in's first address answered. One failed capture is no longer enough.
- MACH looks for the setting names the verifier mentions and says which are set where it starts the app. It shows names only, never a value. A verifier that names a setting which is set is told so and can correct its sentence.
- The verify skill now says how settings reach the app: it gets the environment of the session MACH runs in, including names MACH will not keep in a recipe, so you can set a placeholder there for a local fake sign-in.

## What changed in 0.32.2

The Factory's belt uses fewer agents and gives each one less to read, so a ticket costs fewer tokens and starts sooner.

- The belt no longer starts an agent to find MACH's own script. `/mach pull` and the schedule tell it where the script is. That agent used to load the whole run skill to print one short answer.
- The checks before the first ticket are one question where they were three, and a review's seats come with the step that names the review, so no extra agent asks for them.
- The small agents that pass a command's answer along now read one short line, not the full answer written for a person.
- A builder and a verifier now start on your project's `models.build` setting, and the plan step on `models.contracts`. Before, the belt left these on the model named in each agent's own file, so a changed setting, or a model MACH had stepped down from on this machine, did not reach them.

## What changed in 0.32.1

A third report, from a project run inside a Claude Code sandbox with organization-managed settings. Most of it was fixed in 0.31.5 to 0.32.0; this release takes the rest.

### A verification that fails for a reason outside the build

- A ticket whose verification failed, and whose revision rightly changed no code, is verified again as its next step. Before, it was sent back to the builder every time until its rounds ran out.
- When the app cannot be driven where verification runs (no sign-in set up, a service that does not answer), the verifier records that instead of failing every check. The ticket stops for you with the verifier's sentence, and no round is used.
- **Verify again** is a new decision for a ticket stopped that way. Put the environment right, choose it, and the same build is verified from the start. Nothing is rebuilt.

### Smaller changes

- `/mach doctor` has an **Organization settings** row. It warns when managed settings switch off `--plugin-dir`, which the Factory needs for every execution, and says that `/mach pull` in the conversation still works. `/mach factory start` says the same when it is refused.
- When planning stops with a question for the product manager, the message now says that nothing has been sent yet and how to post it on the slice's issue.

## What changed in 0.32.0

The rest of what two people reported, after 0.31.6 took the build station's part.

### MACH uses the models your account has

- `/mach doctor` asks each model one short question and tells you which ones this account can use. Where a model MACH would use is refused, it moves that work to the best one that answers, on this machine only, and says exactly what it changed. Your project's settings are not touched.
- If a model stops answering during a long run, the work carries on with the next one down, and status says which model was asked, which was used and why.

### Builders install what the plan declares

A plan now lists each package it adds, pinned to an exact version. The builder installs exactly those with `build.py install <ticket> <task>`, using your project's package manager. Anything not declared, or not pinned, is refused. Reviewers see what was installed.

### Tickets built at the same time no longer share a port

Every command MACH runs for your project gets `MACH_CELL_INDEX` and `MACH_PORT_BASE`, different for each ticket's checkout. Build your test server's port from them. The readiness audit notes a fixed port when it finds one.

### A flaky test no longer costs a ticket a round

- While building, a whole-suite failure only in tests your ticket did not touch is run once more. If it passes, the build carries on and the tests are recorded as suspected flaky.
- At the merge, the same failure is tried once more. If it fails again, you choose: **Try the merge again**, which uses no round, or **Send it back to the builder**.

### A check only the live product can show

When MACH could not prove a check, you can mark it **Proven after release**, check by check, with your name and reason. Reviewers see it, and the change record lists it as owed. A failed check can never be let through this way. A setting, off by default (`verify.merge_with_unproven`), lets a ticket carry on with such checks without asking each time.

### Product Studio and intake

- When GitHub refuses Product Studio's calls, it uses the ready folder and tells you what GitHub said. `studio.handoff: "folder"` sends it there always. The next `/mach pull` on the same computer takes the folder in.
- `/mach pull --first <slice>` puts a slice ahead of the other ready ones for that pull.
- An imported slice is no longer listed as "Not accepted, never built" on every pull.
- Product Studio warns when a spec names a slice it does not depend on.
- A setting, off by default (`git.keep_records`), commits Product Studio's drafts, the local tickets and the intake ledger, for machines that reset. It puts those drafts into Git history, and it is new: try it on a project you can afford to tidy up.

### Smaller changes

- A ticket's proposed architecture decision can be accepted at any stage until the merge. After the build the ticket is verified again; after a review it is reviewed again without using a round.
- `/mach doctor` warns, with a link, when the latest CI run on the branch tickets merge into failed.
- A GitHub CLI that is installed but cannot reach GitHub no longer stops an install.
- The install output names the script to run when Claude Code cannot be restarted.
- The review station prints each reviewer's whole prompt, and verification names the one browser tool to use.

## What changed in 0.31.6

Two people reported where a build stopped and a person had to step in. This release takes the build station's part of both reports.

### A failed check shows what failed

The build station used to show only the end of a failed check's output, which could be noise while the real message sat earlier. It now shows the start, the end, and every line between that names an error, a warning, a failure or a refused permission.

### Lint and formatting are fixed while the task is open

- With a lint command recorded, every green check runs it after the tests. A lint failure is found while the task can still be changed, not at the finish.
- `build.py lint <ticket>` shows the linter's and the format check's output and changes nothing.
- A project can record a format command (`--format-cmd`, or `build.commands.format` in `.factory/config.json`). `build.py format <ticket> <task>` runs it on the files the task changed.
- If lint or the format check still fails at the finish, the station opens one fix task itself, for style, lint and type fixes. No person commits the fix and no revision round is spent. Reviewers see that it happened.
- A project whose lint was already failing before the ticket is not held for it.

### A ticket's checkout is set up before it is built

A new checkout has no installed dependencies. Record a setup command (`--setup-cmd`, or `build.commands.setup`) and MACH runs it before the first test run, again whenever the dependency files change, and in every lane. After a merge that changes dependency files, it runs in the project's own checkout too. When tests fail because a tool or dependency is missing, MACH says the checkout is not set up, and no longer blames the tests or the plan.

### The conversation finds out before it asks you

When a builder stops because it cannot see something, such as a check's output or what a formatter wants changed, the conversation running the ticket finds it out with commands that only read and gives the builder the facts. You are asked only for a decision that is yours.

### An architecture decision the spec touches is settled while the spec is written

When a spec names a file that an accepted architecture decision governs, MACH says so as the spec is checked. If the slice departs from the decision, you are asked once, during the interview, and your answer is recorded before planning. A planning run is no longer spent only to find the conflict.

### Smaller changes

- `build.py remove <ticket> <task> <file>` deletes a file as part of a task, so a builder needs no shell command for a rename.
- If the lint command cannot run in a ticket's checkout because its tools are not installed, the build stops at the start and says so. It is no longer found only when every task is done.
- A small change is built one task at a time, never in lanes.
- The readiness audit counts `biome.jsonc` as a formatter configuration.
- A revision task that names a requirement ID the spec does not have is refused, with the IDs the spec does have. `build.py edit-task` corrects a revision task that has not been started.
- The plan step carries everything needed to start the contract engineer directly.

## What changed in 0.31.5

### `/mach doctor` counts the worktrees Git lists

Leftover Git worktrees are reported to grow Claude Code's sandbox profile until a session stops working, at 50 or more. `/mach doctor` now has a check, "Worktrees Git lists", that says how many there are and whose: open tickets, merged tickets waiting for cleanup, folders under `.factory/worktrees` with no ticket, and ones MACH did not make (Claude Code's own agent worktrees, or yours). It drops Git's record of a worktree whose folder is gone, names what to do about each of the rest, and warns from 25. It removes no folder.

### A worker's question is asked here first

When the contract engineer cannot plan a slice from Product Studio because its spec contradicts itself, MACH used to say the question was on the slice's GitHub issue for the product manager. It was not: the comment was only posted at the next pull. And the only way on was a new revision from the product manager.

- The person running the Factory is asked first, in `/mach decide` and in the Factory Floor. Both show the question in full and link the slice's issue.
- **Send it to the product manager** is the recommended choice. MACH says it will post the question as a comment on that issue, and posts it at once when you choose it. Nothing is written to the issue before that.
- **Answer it here** is open to anyone on the project. Your answer is recorded on the ticket under your name, the contract engineer plans with it, and the work carries on. A question that was sent can still be answered here.
- In the Factory Floor you write the answer in the page; there is no command to copy.
- The Floor no longer warns that "another worker may still be at work" on a ticket that stopped with its own question.

One case still goes to the product manager only: a slice started as a small change that turns out not to be one.

### The Factory Floor's ticket panel

"Why it is here" reads "What it is waiting on" for a ticket that waits. "Open the full record" is "Open progress tracker".

### With no background Factory, the conversation runs the Factory

Claude Code's sandbox refuses `ps` on macOS, so `/mach pull` could not find its session, started no Factory, and the work stopped after one batch.

- `/mach pull` now keeps going in the conversation: when a batch finishes it pulls again, runs what can move, and stops only when everything left waits for a person or for someone else. It needs no background process and no process ID.
- Where `ps` is refused and Claude Code names its process (`CLAUDE_PID`), MACH uses that to start a Factory that lives with the session, as before.
- `/mach doctor` has a new check, "This Claude Code session", that says which of these applies.

### `/mach report` writes the description for you

The agent drafts what went wrong and shows it; you accept it or change it. Your own words are optional.

## What changed in 0.31.4

### Under Claude Code's sandbox, a worktree and not a clone

A probe run inside the sandbox showed what it refuses: one write, a file named `config` inside a folder named `.git`, in the project or in a new clone. So a clone can never be made there, and a Git worktree can, because it needs no such write once the installer has turned on `extensions.worktreeConfig` (which it does, outside the sandbox).

- With `workspace.isolation` `"auto"`, MACH makes a worktree. If this machine remembered to use clones and a clone cannot be made, MACH makes a worktree and forgets that.
- With `"clone"` where a clone cannot be made, MACH and `/mach doctor` say to set it to `"auto"` or `"worktree"`.
- Where neither can be made, they name the one command to run once outside Claude Code: `git config extensions.worktreeConfig true`.

`docs/guides/sandbox-probe.sh` is the probe: it tries each write and says which the sandbox refuses.

### Old internal errors are cleared on update

Installing or updating MACH now clears the internal errors this machine recorded while it ran another version, and says how many. `/mach doctor` no longer keeps mentioning an error an update fixed. One that still happens is recorded again.

## What changed in 0.31.3

### A ticket's clone under a sandbox that protects Git hooks

Claude Code's sandbox refuses writes to any `.git/hooks` folder, a new clone's included, so making a ticket's clone failed ("cannot copy ... hooks/commit-msg.sample: Operation not permitted") and `/mach doctor`'s workspace check failed with it. MACH now makes a ticket's clone without Git's sample hooks, so nothing is written there. MACH uses no hook in a ticket's checkout, and a project's own hooks were never copied into a clone.

## What changed in 0.31.2

### The installer on Python 3.9 to 3.13

The 0.31.1 installer stopped at start with `NameError: name 'Any' is not defined` on any Python older than 3.14, so 0.31.1 could not be installed or updated to there. That is fixed. Nothing else changed.

## What changed in 0.31.1

### Settings you can see

Updating MACH now adds every setting your `.factory/config.json` does not say yet, at its default, and names what it added. Nothing you set is changed, and MACH behaves the same: a missing setting already meant its default. To keep each ticket in a clone, change `workspace.isolation` from `"auto"` to `"clone"` there.

### A ticket whose checkout folder is gone

When a ticket's record said it had a checkout and the folder was missing, `/mach` stopped with an internal error (`FileNotFoundError` in `run.py decide`). MACH now makes the checkout again on the ticket's branch at its last commit, as a worktree or a clone as your setting says, and carries on. Nothing already built is redone. If the project no longer holds the branch, MACH says so and what to do.

## What changed in 0.31.0

### A conflict with main

| Change | What it is |
| --- | --- |
| The builder resolves it | When a ticket's branch cannot be brought up to date with the main branch because the merge conflicts, MACH no longer stops for a person. The builder merges the main branch in, resolves the conflict keeping both sides' changes, and runs the tests. The build or revision then carries on; a conflict found at merge time sends the ticket to be verified and reviewed again against main as it now is. |
| New builder step | `build.py resolve-main <ticket>` starts the merge and shows each conflicted file with what main and the ticket each changed. `--done` refuses while a conflict marker is left, the slice spec changes, or the tests fail, and names the failing tests; then it commits the merge. A file neither side changed may be changed when fitting the two together needs it; it is named in the answer and in the build report, so the verifier and the reviewers see it. `--abort` puts the branch back exactly as it was. |
| No round used | Resolving a conflict with main uses none of the ticket's rounds, and works when it has none left. |
| An unattended Factory does it too | A supervised Factory runs the builder's resolution like any other builder step, without waiting for a person. |
| When the builder cannot | If the conflict cannot be resolved without changing what the spec asks, the builder says why and the ticket stops for a person, who can let the builder try again or plan the ticket again. "Let the builder try again" is the first and recommended option, on the Factory Floor and in `/mach decide`, and takes the person's words as guidance for the builder, given with its own earlier reason. |
| "I resolved it: carry on" | A person who resolved the conflict themself says so: MACH checks their merge (main in it, nothing left unresolved, the spec unchanged), records it as theirs, and the ticket is verified and reviewed again. If it is not resolved yet, MACH says why in one sentence and the builder's option stays on offer. |
| One way for all four conflicts | A conflict found when the build starts, when a revision starts, when the merge station renumbers a spec, or when another copy of the slice landed first is resolved the same way. A conflict found while merging an approved ticket now voids the approval and goes the same way too. |

### Working under a strict sandbox

| Change | What it is |
| --- | --- |
| A ticket's checkout as a clone | Under a Claude Code sandbox that protects the project's Git folders, Git cannot make a worktree (`git worktree add` cannot write `.git/worktrees/`, and `.git/config` cannot be written). MACH then keeps the ticket's work in a plain local clone of the project at the same place, `.factory/worktrees/<ticket>/repo`, and the ticket goes on. Committing, building in lanes, bringing main in, merging and cleaning up work as before. |
| Chosen for you, said once | MACH tries a worktree first. When Git refuses it for that reason, MACH undoes what it made, makes a clone, says so once on this machine with Git's own words, and remembers it in `.factory/local/workspace.json`, so later tickets go straight to a clone. |
| `workspace.isolation` | A new setting in `.factory/config.json`: `auto` (the default) as above, `worktree` (always a worktree; when Git refuses it, the ticket stops as before, and the message now names this setting), or `clone` (always a clone). |
| The same rules | A clone leaves out `.claude/` and `.mcp.json` as a worktree does, gets no hooks or credentials of its own, and uses the same branch name and the same gates. Its `origin` names the project's own `origin`, so `origin/main` reads as in the project. |
| `/mach doctor` says which | Its Ticket workspaces row makes and removes a throwaway checkout and says which one this machine gets: a worktree, a clone (with Git's words for the refusal, once, and that nothing needs doing), or neither (with Git's words for each and what the sandbox must allow). Under `auto` it records what it found, so the first ticket goes straight to a clone, and clears that record when a worktree works again. |
| The installer asks | A first install in a terminal asks how each ticket's work is kept apart: "Automatic (recommended)", "Always Git worktrees" or "Always a clone for each ticket". `--isolation` or `MACH_ISOLATION` chooses without a question; without a terminal it is Automatic. A value already in `.factory/config.json` is never changed. |
| Pushes from the project | A ticket kept in a clone is pushed to the shared repository from the project, after its branch is brought there, so the project's own Git settings for the remote (credential helpers, address rewrites, proxies, an SSH command) apply as before. A remote address with a password in it is never copied into a clone. |
| The project stays current | Each station step brings the ticket's branch, its lane branches and the refs MACH keeps for it into the project, and brings main and those refs into the clone, so the main checkout, `git log` there and the Factory Floor see the ticket's commits as soon as a step ends. Removing a clone deletes its folder; nothing of it is left in the project's `.git`. |

## What changed in 0.30.0

### The Factory Floor

| Change | What it is |
| --- | --- |
| The approver by name | The person who approved a change, or sent it back, is named as MACH recorded them: "Approved by Sam Rivera", with their note, or "No note." It shows in the gate's new "The approver" section, in the ticket's rounds, in "What just happened" ("6: Sam Rivera approved."), in the records, on the Line and on the Floor. Tickets approved before this release are named too, while their records are there. "A person" shows only when no name was recorded. |
| Abandoning stands apart | "Abandon the ticket" is no longer one of the buttons for carrying a ticket on. It sits below them on a line of its own, as plain text, and always asks "Abandon <ticket>?" with what will be deleted before anything happens. |
| No "not checked for names" labels | The labels such as "Titles, labels and reasons from the record: free text, not checked for names" are gone from every screen. Words people and agents wrote are still shown as plain text, cut to a length, and never as a button or a link. |
| Every pane in words | Every details pane (station, gate, agent, tool call, file, finding, review seat, visit, run, workflow, slice, dependency) reads in plain words like the ticket's: no record names, field names such as `by_role: person`, codes or "Round 5 of 5". |
| Each fact once | A pane no longer says a time is unknown when it shows that time, or repeats the times and states its heading already shows. A gate says how long it waited ("Waited 20 h 13 min, from yesterday 11:16") instead of a separate "Reached" time, and a person's approval reached again in a later round shows that round. |
| Clearer verdicts | A review that fails reads "Rejected", a verification "Failed, with evidence", and a person's gate "Approved" or "Sent back to the build station". |
| Rounds as plain numbers | MACH says "It failed round 3 and had no rounds left", never "round 3 of 3, the last", in the Needs-you band, in `explain` and in what the stations write. |
| Long histories show the present | On a history longer than the page loads, a ticket at work since before the loaded records shows at its station now ("Verifying", "Building"), with the time its visit began, never as held or not yet visited. A run still running counts as running. |
| The overview lists say what is true now | With nothing selected, a ticket at work reads as what its station is doing ("Verifying"), the line supervisor and scheduler say how often and when they last acted, a ticket waiting for a person says so, and events that arrived out of time order are said in those words. |
| Approval is not an alarm | "The approver" for an approval uses the success colours, keeping the person's sign; a send-back keeps the person's colours. |
| One statement per fact | A visit whose end was not recorded says "How it ended is not known" once, with why. A run first seen in a later record says it is shown from that record. The project pane says "On this machine: the Factory is not enabled" when that is this machine's setting, so it never reads against a history of the Factory at work. A review seat in a review that was voided and repeated follows the repeat, as the gate does. The approval station's pane is headed "Station", with its visits listed once. |
| Why approving is not offered | When a round's review findings are missing, MACH says why approving is not offered and that sending the change back gets a new review with new findings. |
| Analytics in the product's words | The wait for a person's approval is called that ("Wait for a person's approval", "waits for a person's approval") in metrics and findings. |
| Every screen says the same of a ticket | The Line, the drawing, the ticket's pane and its Stages list, the ticket lists and "Needs you" now agree on where a ticket is, what is happening to it, since when and in which round. A ticket the verify station is at work on reads "Verifying" everywhere, and its Stages list ends with it. A ticket a person sent back reads "Sent back to Build" everywhere. A stopped ticket names one station, the one whose round it failed. |
| The same on a long history | A ticket from before the loaded records reads exactly as one whose records are loaded: the same card titles, the same sentences and the same counts in "Needs you". |
| Approved, not merged | An approved ticket that a person merges reads "Approved, waiting for a person to merge it" on every screen, as MACH's own list says; the drawing no longer shows it as done. |
| What MACH offers, in the card's title | A "Needs you" card says what you can do: "Approve or send back", "Send back" when approving is not offered, "Merge". |
| One name for the approval step | The step is "Person's approval" on the Line, the drawing and in every pane; "Waiting for you" only where you are the one to act. "Clean-up" is spelt one way everywhere. |
| Names where a decision is listed | "Where the time went" on the Line names who answered at the approval gate ("Person's approval", with "Sam Rivera" under it; nothing more when no name was recorded), and a ticket waiting for approval again says who sent it back in the round before. |
| One time for the approval wait | The approval gate, the ticket's pane, its Stages list and the Line all give the same moment the ticket reached the gate. |
| Counts that say what they count | The Floor says how many tickets are in the line and at work, the places chip how many of the Factory's places are in use, and the inspector how many agents are at work, approvals by a person and tickets merged and finished, all from one count. |
| Stopping the Floor says what is true | Stopping the Factory Floor no longer says "The Factory keeps working" when none is running; it says whether one is. |
| One way to say a time | Every moment reads the same way on every screen: the day first and your own clock ("Today 07:29 AM", "28 Nov 07:29 AM"), to the minute; seconds only in lists of records, where their order matters. Every duration has its units ("5 h 54 min", never "5 h 54"). The Simulation's moments are its "04:12" codes. |
| Files named by what they are | A file a ticket recorded is named by what it is ("Review decision, round 2", "The security reviewer's vote, round 1", "Commit a15c0e1", "Screenshot: signin"), never by its path in MACH's folders. Where a person may want to open it (a file's pane, the findings to read before deciding, a change record) a small "Copy path" button copies the path. |
| Tool calls and agents in words | A tool call says what it did: "Read the ticket's own record", "Run MACH's next step for 132", "Run a workflow". An agent's pane names its role in words ("Builder"), what it was last doing ("Reporting its result"), and how long it has been at work once. The drawing's labels and accessible names say the same. |
| Nothing shown as unknown | A fact no record gives (risk, cost, the integration branch, a model, a label) is left out of a pane, and said once in one plain sentence under "How this is known", never as a bare "Not recorded" row. A ticket with no recorded title is headed by its ID. |
| The lost-history list in words | "History not complete" says why each range was lost in words, once for all the ranges it explains ("Never received: the records' numbers jump past them"), with no reason codes. The connection's details say how much history the page holds in one sentence ("This page holds the newest 20,000 of the 228,566 records the observer has"). |
| "Needs you" says what you must do | Each card says what you must do and which ticket, whole, never cut off ("Approve or send back SYN-011"); the reason is in the ticket's panel under "Why it is here", once, and "What it needs from you" does not repeat it. Panes no longer say a ticket's stop, a station's finish or a gate's decision two or three times. |
| Nothing cut off | Stages and rounds in a ticket's pane wrap instead of being cut ("Review approved, and a person must approve too"). |
| One rule for how old a moment is | Every moment in a pane from before yesterday says how old it is beside it ("11 Nov 10:00 PM · 17 d ago"), the start and the latest files included. |
| Labels that do not overprint | With a ticket picked on the Floor, only its agents are labelled, labels sit on solid chips, and the label of the thing under the mouse moves aside rather than print over the picked ticket's callout. A ticket's tool count no longer prints over its name. |
| The Floor on a phone | On a phone the "Needs you" band is one line with its count that opens the cards, the top bar's chips keep to one row, the Line keeps its ticket column in view while the stations scroll sideways, and Fit frames the whole plant as large as it fits. |
| Settings in plain words | The Evidence Tracker says screenshots and recordings are switched off for the project and how to turn them on, with the setting's name once, under it. A station's panel says its model is one of the project's settings the same way. |
| Nothing "not recorded" on every row | A fact no record gives is left out instead of called "not recorded": no Issue line on a project without an issue tracker, no cost or risk nobody recorded, no "time not recorded yet" under every station, no "not recorded" in the full record's Worker column. |
| A ticket's pane says each thing once | The ticket's status is said in its header only: no reason line repeating it, no "Now" saying the same, no "Round 2" three times (its checks are listed under Rounds, not again under Checks). A review count reads one way everywhere ("3 of 3 reviewers approved, 3 needed"); a decided gate says "Decided after 4 min 19 s"; a rejected review whose findings did not reach the page says so instead of "0 findings". The Line says "back to Build twice", and a ticket's panel says who sent it back. |
| One start for the history | Where the history this page holds begins is said once, in the connection's facts, after it has loaded, so it no longer changes while you read it; the completeness badge says only "Partial" or "Reconstructed". The overview shows one "Latest" moment. |
| Needs you shows whole cards | The band shows at most two rows of whole cards (one on a phone) and scrolls a row at a time; the ticket's ID on a card is never cut. |
| A header that fits | The project's name stays whole at 1440 px and the toolbar keeps one row. On a phone the brand, the project and the buttons share a row, the workspaces keep their names, "Live" is said beside its dot, and the drawing's key no longer sits on the plant. |
| Analytics without codes | Analytics names a check as the Floor does ("The check that tests fail first refused work on 179 tickets"), a station by its name ("Build", "Clean-up"), and a rule by what it checks, never by an id. A rule's threshold is a sentence ("when one wait in ten lasts 8 h or more"). No metric codes, field or record names, file names or "n 6": a figure says what it is counted over ("over 274 merged tickets"). The sources are named by what they are ("MACH's work log", "Station histories", "Claude Code's reports"), and "kind" and "cell" are gone. |
| Analytics says each figure once, and its period | "Executions completed 646", not "646 executions" again; a finding's figures are not listed again under it; the header says "The last 7 days of the recorded history" for a preset. The Flow drawing's "Stopped for a person" counts moves into that state, so it no longer reads against Pulse's escalation rate. Times in Analytics are to the minute, with seconds only in the rows behind a figure. |
| Analytics on a phone | At phone width the areas are one row above the sheet, so the figures keep the width. |
| Decisions in plain words | Required topics are named ("Coding standards"), what a decision applies to is said in words, the setting that lists the topics is named once beside the sentence about it, and "a person" decides, as everywhere else. A project with no decisions yet says so without a folder path. |
| Help says what the Floor does | Help says the Floor records a person's decision (approve, send back, carry on, merge) and can stop the Factory's running work or close itself, and that it never starts, enables or schedules a Factory. Its examples of times are written by the same formatter as every screen. |
| The Simulation's story in the reader's words | "Three tickets start", "A rule fails: back to build", "Checked again and merged". |
| Only what the records say when they go quiet | When nothing has been recorded for ten minutes, a ticket says only what is known. With no Factory running and nobody holding the ticket, it reads "Building at the last record, 17 d ago. No Factory supervisor is running now.", and "places in use" and "agents at work" read 0. A ticket someone holds (a person running `/mach 6` in Claude Code), or one in a running Factory, stays "Building", with "nothing recorded for 14 min" under it. A marker breathes only while records arrive or the Factory's supervisor is known to be alive. |
| Nothing at work on a quiet history | When the records have gone quiet and no Factory is running, nothing under a ticket says it is at work: its agents, tool calls, station panes, open checks, full record, "Where the time went" and the time chip say "open at the last record", and how long something was open stops at the last record ("6 h to the last record", never "17 d so far"). The Line's panel header says the same word as its row. The drawing says "as at the last record" when the connection is live, and "as last seen" only when it is not. |
| The approver named everywhere | Every sentence, row and label that says who approved or sent back names the person MACH recorded: the Evidence Tracker's records, the Line's rows ("Sent back to Build, by Priya Natarajan"), the feed, the panes and the drawing. |
| A failed check reads failed | A stopped ticket lists each failed check with the spec's own words and what was found, "Failed in round 3", never "Not proven". A refusal of another round is not shown as a visit of its own, and the build station's pane says "Refused another round". |
| Loading said in words | While a long history loads, the badge says how far it has got ("Loading the history: 12,000 of 53,981 records") instead of "Connecting"; only records that arrive late on the live stream count as out of time order. |
| Every pane reachable | A ticket's pane lists its Factory runs, a run opens its workflow, the overview opens the project, and each visit in a station's pane opens its own pane. |
| Costs in one format | A cost reads "$3,019.05" on the Floor, the Line and in Analytics alike. |
| Decisions without paths | A decision's file is named by what it is, with "Copy path" beside it, never printed as a path. |
| Abandon says which ticket | The button that abandons, after the choice that opens it, says "Abandon SYN-006…" and asks before anything happens. |
| One count of what waits for you | "Needs you: N", the Line's list and the Floor count the same things: every ticket MACH lists, every ticket the records say waits for a person, and a slice waiting for its design mocks. The Floor says which are tickets and which slices. |
| Each count says what it counts | The Floor's "Counts" says Factory runs at work (and at most how many at once), tickets at work, agents at work now and started in the records loaded, and review rounds and blocking findings across the tickets held, so no two figures read as a contradiction. A free bay says "At most 3 Factory runs at once": the limit is on runs, not tickets. |
| The marker says the ticket's state | A held ticket's marker on the Line says what holds it, as every other screen does ("Sent back to Build", "Approved, not merged yet"), with who sent it back beneath it. |
| Back to Build, counted from the carry-on | "back to Build" counts the send-backs since a person last started or carried a ticket on, as its round does, so a ticket in round 1 never reads "back to Build 3 times". The build station's refusal of another round is no longer listed as time spent at Build. |
| One risk per ticket | A ticket's risk reads the same on the Line, in its plan, in the review panel's rule and in its full record. |
| A long history says the same | A ticket from before the loaded records now shows the checks that failed, its verification verdict, the wait for a policy's owner or a conflict with main, and when it started, as a loaded one does. "Bounded between other records" reads "No exact time recorded: it falls between the records before and after it". |
| A person's approval, said as it is | "What just happened" says "Sam Rivera approved SYN-APPROVE1: it is ready to merge." ("A person" only when no name was recorded), never "moves on to merge"; MACH's own reason for a ticket a person merges says the project's settings leave merging it to a person. |
| One name for the integration branch | The drawing names the integration branch as the project pane does, and never assumes "main" when no record names it. A run that was claimed and started in the same minute says it once. |
| When MACH cannot list what waits | If MACH cannot list what waits for a person, the Floor shows what the records say instead of an error, and says `/mach decide` in Claude Code lists it. |
| The stream ends cleanly | Stopping the Factory Floor ends the page's live stream between batches, even while it is still loading, so the browser never receives half a reply. |
| Drawing labels that do not overprint | Station headings wrap instead of being cut ("typical 14 min 24 s"). While a ticket is picked on the Floor, no other ticket's status or "Round 2" is lettered over its callout, and only the first of a queue at a station is named. |
| One latest moment | The overview's "Latest", the first row of "What just happened" and the top bar's "last record" name the same record. On a long history the page loads the newest records by time, so the same history gives the same view, and the same badge, on every load. |
| Two times in the connection's facts | "Connection confirmed" says when the observer last answered this page; "Last record" says when the newest record was written. |
| Work in a Claude Code session is said | With no Factory supervisor running, the "Needs you" footer and the Floor's stop dialog say how many tickets are being worked in a Claude Code session, instead of only "No Factory is running here". |
| A stopped ticket's findings, once | When MACH lists no failed item but a findings file is recorded, "What failed" gives that file ("every failed item in full"), never "No failed item is recorded" above it. |
| A policy concern said once | A ticket waiting for a policy's owner says so once. On a slice from Product Studio the choice reads "Wait for the slice's new revision". |
| Merge, and who approved | "Merge it now" is not marked recommended (as MACH offers it), and the panel names who approved the change ("Approved by Sam Rivera"). |
| One rule for how long ago | Every "ago" is one unit, the largest that fits: "17 d ago", never "17 d 14 h ago". |
| The lost-history list names its sources in words | "MACH's list of incoming work, records 143 to 144", not "the intake log". |
| A picked ticket's lettering stays readable | A picked ticket's call-out and its agents' labels take a place clear of its own pad lettering (its name, its notices, its tool calls). |

### Merging

| Change | What it is |
| --- | --- |
| An approved ticket merges | In an installed project the merge station could not find MACH's run skill and answered "The run skill's intake.py could not be found next to this skill… Reinstall MACH." for every ticket opened from a slice, after all its other checks had passed. It now finds it. An approval given before the update still holds: `/mach <ticket>` carries on to the merge. |

### Stops

| Change | What it is |
| --- | --- |
| Carry on, or why not | Every stopped ticket with its build offers "Carry on with a fix" first, whether verification failed it, the review panel or a person sent it back, the merge station sent it back, MACH could not prove a check, or it is in a stage MACH does not know. Where its build record is missing, MACH says so in one sentence and that once the record is back, looking at the ticket again offers "Carry on with a fix"; no summary, reason or headline promises a carry-on MACH does not then offer. |
| What failed, once and in the spec's words | "What failed" names each failed item once, with the criterion's own words from the spec and what the verifier or reviewers found beside it. |
| "Ticket", not "cell" | MACH's options, summaries, reasons and notes for a person say "ticket" where they said "cell". |
| Test data like a real project | `mach-synth`'s built tickets now keep their build record, so its stopped tickets offer "Carry on with a fix" as real ones do. |

## What changed in 0.29.0

### Stopping the two apps

| Change | What it is |
| --- | --- |
| `stop` always stops it | `/mach floor stop` and `/mach-studio stop` stop this project's app whichever release of MACH started it. If MACH ever cannot, it gives you one command to paste into a terminal. |
| Stop from the app | Product Studio has "Stop Product Studio" in its "More" menu. It asks first, then the page says Product Studio is stopped and that `/mach-studio` opens it again. The Factory Floor can be stopped from its page too. |
| An older app is replaced when you start | `/mach pull` and starting the Factory stop a Factory Floor or Product Studio left running from an older release, and say in one line how to open the new one. |
| The right round after updating | The Factory Floor reads its records again after an update, so a ticket that was given a fresh set of rounds shows Round 1, not its old count. |
| A ticket is in one station at a time | When a ticket goes back from Verify to Build, the Factory Floor no longer shows Verify as still working. |

### The Factory Floor

| Change | What it is |
| --- | --- |
| Rounds count from 1 again | A round is a plain number, never "of" a total. It counts from the last time a person started the work or carried it on, so a ticket carried on after its fourth round reads "Round 1". A stopped box still says how often it was sent back. |
| Only this run's rounds | A ticket's Rounds list shows only the rounds since a person last started it or carried it on, numbered from 1. A verification still running reads "Verifying now"; a finished one says "9 of 11 checks proven". |
| One station at work | A ticket is worked on at one station at a time, and the Floor shows exactly that one. When a ticket moves on to another station, the station it left stops reading as working, and a verification cut short stops reading as running. |
| Says what is happening now | While a station works on a ticket, the Floor says what it is doing and for how long: "Verifying for 8 min 53 s", on the ticket's details, on the drawing and on the Line. "Built" or "Planned" shows only when nothing is at work. Under it: when the ticket started and when it was last carried on. |
| Plain words, no machine names | Every event, check and reason reads in words: "Verify station started today 09:46:06", "Refused: starting the build". The details no longer show record types, check names, reason codes or data keys, and "Authoritative" is now "Recorded by MACH". |
| A tidier details pane | One heading ("Ticket 6", its slice and title), one status line, the reason in a sentence, and each fact once: Round, Plan, Tests ("passing, 12 tests"), Branch. Repeated and rarely useful lines are gone. |
| The Evidence Tracker | The evidence player is now the Evidence Tracker. The pane has one Evidence section; everything recorded for a ticket is in the Evidence Tracker, under "Everything recorded for this ticket", closed until you open it. |
| The Floor shows where work goes on | The one station at work in each ticket breathes: a slow glow on the machine and a small moving sign of its work. The Line's working marker breathes the same way. A stopped ticket stays still, and nothing moves when your system asks for reduced motion. |
| A carried-on ticket reads this run | After a person carries a ticket on, the Floor counts from that moment: "A person carried it on with a fix. The builder is working on it, in round 1." Failures and refusals from before stay in the Evidence Tracker, under "Before it was carried on", and no longer light a machine or show beside the ticket. No round is ever called the last. |
| Codes read as words | What a ticket waits for reads in words, such as "waiting for a conflict with main to be settled" instead of a code. |
| Each thing said once | "What just happened" names a ticket once. A stopped ticket's details say where and when it stopped once, with one word for each station. A landed ticket stands at Clean up until clean-up closes it. |
| "Needs you" stays small | The list takes at most about a quarter of the page and scrolls inside when it is longer, so the Line keeps most of the page. |
| Every ticket on this computer shows | A ticket whose recent records only mention it (a person needed, its run's progress) now shows on the Line from the observer's summary. The note about a workspace whose records have not arrived waits until the page has caught up. |
| Stop the Factory Floor | The source menu offers "Stop the Factory Floor" where the Floor can be stopped from the page. It asks first, then the page says the Floor is stopped and that `/mach floor` opens it again. The Factory keeps working. |

### Verify is faster

| Change | What it is |
| --- | --- |
| MACH runs the app | Set `verify.run` in `.factory/config.json` (how to start the app, how to know it is ready, and optionally how to stop and seed it) and MACH starts it for each capture, waits for it, and always stops it, also when something fails. Works for a dev server, `docker compose up` or an emulator. |
| The way to run the app is found once | When a project has no `verify.run`, nothing stops. The verifier finds the way once and MACH keeps the one that works in `.factory/config.json`, says so, and every later ticket uses it. You can change it there. |
| A few lines per check | Each check has its own small driver, written with MACH's own helper for requests, commands, screenshots and waiting. A fix to one check reruns only that check and keeps every other check's record. |
| A verify kit | Shared setup that works (test data, faked services, signing in) is kept in `.factory/verify-kit/` beside your settings, and every ticket starts from it. It never holds secrets. |
| Screenshots for web | A web change needs screenshots only. Ask for a recording or trace with `verify.required_evidence`. |
| The tests run once | When the build already ran the whole suite on exactly the same code and it passed, Verify uses that run and says so. |
| No endless retries | After three failed tries of a check's driver (`verify.max_tries`), Verify stops running it. If the driver saw the app get it wrong, that is a failed check. Otherwise the check is proven by the tests that name it, or, when none does, the ticket stops for you to carry on with guidance. A broken driver never costs the builder a round. |
| A check nothing could prove | When a check could not be driven and no test names it, and nothing failed, the ticket stops for you in those words, never as a failure. "Carry on with a fix" hands the builder exactly what is unproven and your words, in a round not counted against the ticket. The Factory Floor says it in words. |
| Apps started in the background | `docker compose up -d` works: say `--detached` and give the stop command (`--stop "docker compose down"`), and MACH runs it after every capture, also when something fails. Without one MACH asks for it, suggests the likely command, and proves that run by the tests. |
| A pass has to be true | Verify will not record a pass that its own output contradicts: a driver that did not finish, something it noted as not seen, or a test that is missing or failed. |
| The right app, every time | Verify never drives a program that was already on the port. It says which program holds it, and `{port}` in `verify.run` lets MACH pick a free port each time. Everything a driver starts is stopped with it. |
| A way in for the verifier | The builder can leave a short note on routes, screens and test accounts (`build.py finish --entry-points`). Without one, the verifier lists what the app answers instead of guessing. |
| One check's own conditions | A check can start the app with its own settings, such as an email service that does not answer, without changing your project's settings. |
| A short start | `verify start` prints a short summary and keeps the detail in a file it names. Each test a check relies on is listed with its own result. |
| The panel sees how it was proven | The review panel sees which checks were not driven and why, any check not proven, tries per check, the way MACH ran the app and whether this ticket saved it, files added to the verify kit, and any proof tag the builder's own commits added. Review stops when evidence changed after Verify finished. |
| Less to drive | Decision matrix rules are proven by the builder's tests when a test names them, unless the spec tags them `[proof: drive]`; a scenario tagged `[proof: tests]` is too. Neighbouring shipped scenarios are driven again only for a High-risk change. MACH's settings template no longer sets `verify.neighbours`, and the old template's value of 2 now reads as not set; set another number, or `"neighbours_every_risk": true`, to drive them at every risk. |
| Tests as the proof | Set `verify.proof` to `tests`, for the project or one app type, and no app is started: the builder's tests and their results are the proof, the verifier checks each test really asserts what the spec says, and the review panel is told which proof was used. An app that cannot run on this machine is proven by its tests for that ticket, and Verify says so. |

## What changed in 0.28.0

A ticket that stops is carried on from where it stands, never started again, and each of the two apps opens with its own command.

### A stopped ticket carries on

| Change | What it is |
| --- | --- |
| Carry on with a fix | When a ticket has used its rounds, the first choice is "Carry on with a fix". You may say what the builder should do differently. The builder gets one more round on the same branch with the last findings and your words, and verification and review run again. Nothing already built is redone. You can do this as often as you need. |
| In the terminal and on the Factory Floor | `/mach decide` offers it first. On the Factory Floor, click a "Stopped" box to see what failed, each failed check with the verifier's or reviewer's note, and carry on from there. |
| A fresh set of rounds when you start | `/mach pull`, starting or resuming the Factory, or naming a ticket gives every ticket its full rounds again. A ticket that had stopped for its rounds is carried on by itself from the last findings. The Factory's own unattended passes never do this, so a ticket that keeps failing still stops for a person. |
| Your send-back is the guidance | Sending a ticket back in its last round no longer stops it. The builder gets the round with your reason. |
| MACH never proposes giving up | MACH does not suggest abandoning a ticket, building a slice again from the start, or fixing a branch by hand. Abandoning is done only when you ask for it, and it is never the only choice or the first. |
| Abandoning deletes | An abandoned ticket's folder, its branch on this computer and everything MACH kept for it are deleted. Nothing is archived unless you ask (`--keep-archive`). |
| No archive unless you ask | Finished tickets keep no archive by default. `cleanup.archive` in `.factory/config.json` turns archives on (`raised` or `all`). |
| `/mach pull` runs the work | A computer whose older setting kept the Factory to observing no longer holds a pull in the conversation: MACH sets it to run work and says so. A project's own setting (`factory.autonomy_ceiling`, `factory.supervisor`) still holds, and MACH names it. `/mach pull --here` keeps the work in the conversation. |

### Two commands open the two apps

| Change | What it is |
| --- | --- |
| `/mach-studio` | With nothing after it, opens Product Studio in your browser. With the plugin it is `/mach:studio`. |
| `/mach floor` | Opens the Factory Floor in your browser. With the plugin it is `/mach:run floor`. |
| `link` and `stop` | `/mach-studio link`, `/mach-studio stop`, `/mach floor link` and `/mach floor stop` give a fresh link without opening a browser, or stop the app. |
| `/mach-app` is gone | The two commands above replace it. Updating MACH removes it from a project. |
| Where things stand, in the terminal | `/mach-studio status`, or ask in words. |

### The Factory Floor

| Change | What it is |
| --- | --- |
| Rounds read true | A stopped ticket reads the rounds it used, "3 of 3", never a round past its limit. After one more round it reads "4 of 4"; after a fresh set, "1 of 3". The history marks where a person gave a round or a fresh set. |
| The Line | A stopped box says "Sent back 3 times". The dashed line that started from nothing is gone; a send-back line is drawn only between two boxes. |
| A stopped ticket says what it waits for | It waits for a person, and the Floor says what happens once someone decides. |
| Dates with times | Both apps show the day with the time: "Today 14:53", "Yesterday 20:02", "24 Nov 20:02", how long ago for older moments, and the full date and time zone when you point at it. |

## What changed in 0.27.0

A project someone else defined is there when you open Product Studio, and one command opens the app.

### Joining a project

| Change | What it is |
| --- | --- |
| Nothing to fill in | On a fresh clone of a repository whose product is already on GitHub, Product Studio brings it in before showing anything: the project, its principles and technical needs, every epic, and every slice in the state it is in. The app shows "Bringing in <project> from GitHub", then the project. The terminal says the same in one line. |
| It stays in step | Every refresh also takes in what others have published since, and newer versions of anything you have not changed. A draft you changed is never replaced. |
| A newer version is looked at first | When someone published a newer version of something you changed, the first step is to look at the two, then take theirs or keep yours as a new version. |
| "From GitHub" on the project home | What came, what could not come and why, what waits, and where an earlier copy of yours was kept, each with its one step. |
| Design pictures | A slice's pictures come from the main branch at the first refresh after this computer has them (after a pull or fetch). Until then the slice says so, and marking it ready never drops them without your word. |
| A project you had started | If you began a project here that was never saved to GitHub and the repository has one, MACH brings in the repository's project, keeps your words aside and keeps your epics and drafts as drafts. |
| When GitHub cannot be read | The app says why and tries again. It does not offer to describe a product that may already exist, unless you say to start one of your own. |
| The ways to start from nothing | Shown only when GitHub was read and holds no project for the repository, or the repository has no GitHub origin. |

Drafts never marked ready, PRDs, designs, ideas' working files and interview notes exist only on the computer where they were written.

### One command opens the app

| Change | What it is |
| --- | --- |
| `/mach-app` | Opens MACH Product Studio in your browser. There is nothing to add after it and nothing to phrase. With the plugin it is `/mach:app`. |
| Always the installed release | The app that opens is the one for the MACH release installed in the project. A missing or older program is fetched and checked against the release's checksum first. An older Product Studio still running for the project is stopped and replaced. |
| It says what it did | "Product Studio 0.27.0 is open in your browser.", whether it was already running, and a fresh link for another browser on this computer. When a newer MACH release exists it says so, and that running the installer updates it. |
| `/mach-app link` and `/mach-app stop` | A fresh link without opening a browser; and stopping the app. |
| `/mach-app floor` | The same for the Factory Floor, with `link` and `stop`. |
| It keeps running | The app runs until `/mach-app stop` or the computer restarts, not only while Claude Code is open. |

`/mach-studio open the app` and `/mach floor` still work and do the same thing.

## What changed in 0.26.0

Nobody is blocked because someone else has the work. MACH says who has it and since when, then does what was asked.

### Engineers

| Change | What it is |
| --- | --- |
| Naming a ticket takes it | `/mach 6`, `/mach 1 3 6` and "take over SLICE-011" start the work in the same step. There is no flag to know, no plan to read first and no second yes. |
| What held it becomes a warning | Another worker's or another Factory's claim, a slice it depends on that is not merged yet, and the limit on how many run at once are said first, then the work starts. |
| The other worker stops | A worker whose ticket was taken over is refused at its next step, and a Factory run on it is ended. Files it had not committed are kept aside and named. |
| Both copies can be on GitHub | A slice taken over from another Factory gets its own branch, so neither push is refused and both can open pull requests. Each Factory is told about the other's. |
| A second copy can be merged | When another copy of a slice landed first, a person's merge brings main in. If nothing differs MACH says so and closes this copy out. If something does, it is verified and reviewed again, then lands on top, and the change record says another copy landed first. |
| Looking never takes anything | Status, explain and the list of what needs you change nothing. They say who has the work and how to take it. |
| The Factory still keeps out of the way | Work the Factory picks by itself (`/mach pull`, the supervisor) leaves other people's work alone and says how to take it: by naming it. |
| A build started early says so | A ticket built before the slice it depends on was merged says that when a check fails. |

### Product managers

| Change | What it is |
| --- | --- |
| Any slice can be opened | A slice another product manager saved opens here, with its design mocks from the main branch. One whose text changed after approval, or that has no approval, opens as a draft and says so. What it depends on is opened first. |
| A taken number is handled in one act | Marking a slice ready, or saving an idea, whose number someone else took gives it the next free number and carries on. |
| Your version is published when you ask | When someone else saved a newer version, yours replaces it as asked. MACH says what it replaced and keeps the other version; `replaced list` shows what was kept and `replaced restore` puts one back. |
| Told when the builders have started | Marking ready over a version the builders are working on says so, and when they take the new one. |
| A request can be picked up by two | Picking up a request someone else picked up adds you as well. |
| In the app | Another window writing the same slice can be taken over with one click. A reply or an edit sent while the interviewer is writing stops it and goes ahead. An extra project issue can be closed from the app. |

### Decisions

| Change | What it is |
| --- | --- |
| Every decision stays on offer | A ticket another worker holds shows everything it is waiting for, with a warning above. |
| Take it over, from anywhere | "Take it over" works in the terminal and in the Factory Floor, and can hand the ticket back to the Factory. |
| Two people deciding at once | The second waits for the first. If the first already settled it, the second is told what was decided and what is on offer now. |

No message tells one person to ask another. A slice with nothing valid to build, such as one whose text was changed after approval, still says what fixes it.

## What changed in 0.25.0

Moving a project to another repository as it was: one export, one import, nothing interviewed again.

| Change | What it is |
| --- | --- |
| Export needs nothing prepared | Asking to export the project makes the file straight away. Whatever the workspace lacks, MACH reads from GitHub by itself: the project, its principles and technical needs, the epics, every slice and the design mock pictures on the main branch. The workspace is not changed. |
| Export from any computer | A computer that has never opened the project can export what GitHub holds. The result says what was read from GitHub, and that drafts never marked ready, PRDs, designs, ideas' working files and interview notes exist only on the computer where they were written. |
| The result says what the file holds | What came from this workspace, what came from GitHub, which version was used where both exist, and anything not in the file, each with its reason and what to do. |
| Ready means still as approved | A slice comes as ready only when its spec, why and mocks are the approved ones and it answers the project's principles. One changed after approval, or whose issue was closed without being built, comes as a draft and the result says so. |
| Mark ready in one step | "Mark ready the slices that were ready there" publishes the principles and technical needs that came, then marks those slices ready, dependencies first, on the product manager's word. If it stops, it says where, why and what is left, and carries on when asked again. |
| Principles that say the same become one | When the destination already has a project, an incoming principle with the same statement takes the ID already there. |
| "Not assessed" | Where a slice was written before a principle joined the project, MACH records that it was not assessed for it. The row does not hold up marking ready, reviewers see it, and it is answered when the slice is next changed. It travels with the project when it moves again. |
| Effects on shipped behaviour need no second answer | A slice that names a rule of a slice that came with it now depends on that slice and waits for it to ship. A small change stays a small change. |
| Numbers never collide with an engineer's slice | The engineers' numbering skips numbers an import holds, and an import gives its own slice another number and carries on when an engineer took one. Renumbering a slice afterwards keeps the import's records right. |
| Move this project, in the app | Product Studio's app downloads the project as one file, and brings one in: it always shows what would come in first, then the report. A stopped import can be finished or set aside there, and "What was it called before?" answers for any ID. Files up to 64 MB; a larger one goes through `/mach-studio`. |

A slice with design mocks is still held by the builders until its mock pictures are committed to the destination's main branch; marking ready says so for each such slice.

## What changed in 0.24.0

One command runs the Factory, a person decides in the terminal or in the Factory Floor, and a build can work on several tasks at once.

### `/mach pull` is the one command

| Change | What it is |
| --- | --- |
| Pull hands the batch to the Factory | `/mach pull` takes in what is ready, hands the batch to the Factory Supervisor and returns. There is no enabling step, no code and no second command. |
| Work pauses when Claude Code closes | The Factory that pull starts stops its work when Claude Code exits. The next `/mach pull` carries each ticket on from the stage it was at. |
| `/mach factory start` for the background | It starts the same Factory in the background, where it keeps running after Claude Code exits. |
| It says when one is already running | Pull and `factory start` look first. If a Factory is running they say how it was started and since when, hand it the batch, and give the Factory Floor's link. |
| `/mach stop`, `/mach pause`, `/mach resume` | Short forms. Stop ends the Factory's work; the next pull or `factory start` starts it again with no other step. |
| Low and Medium risk merge on their own | Once review approves. A High-risk change waits for a person's approval, then merges. |
| No spending limit unless you set one | A project (`factory.*` in its settings) or a person (`/mach factory start --budget-per-day N`) sets one. One execution is still stopped after 120 minutes, and a ticket that gets nowhere twice waits for a person. |
| `/mach pull --here` | Runs the batch in the conversation, as pull used to. `/mach <ticket>` and `/mach 1 3 6` are unchanged. |
| A project can still say no | `factory.supervisor: false` keeps every pull in the conversation. `/mach factory disable` does the same for one machine, and it sticks. |

The first pull in a project says one plain line: agents now build here on their own, running this repository's tests and scripts as you, and `/mach stop` stops them.

### "Needs you"

| Change | What it is |
| --- | --- |
| One list | Everything waiting for a person is one list, read from the Factory's own files, so it is the same after Claude Code, the Factory or the computer restarts. `/mach` and `/mach pull` lead with "Needs you: N". |
| One command records a decision | Approve, send back, merge, accept an ADR, an exception to an ADR, plan again, set a test command, answer open questions, abandon. The Factory then carries the ticket on; no `resume --retry`. |
| Decide in the Factory Floor | "Needs you" in the Factory Floor shows what happened and the same options, as buttons. A decision that cannot be undone is confirmed first. A reason is always your own words. |
| Answer open questions in writing | Questions that grooming without a person left open can be answered one by one, or left open, in the Floor or the terminal. |
| Stop from the Factory Floor | The top bar says when a Factory is running and how it was started, with a Stop control. The Floor never starts or enables a Factory. |
| A banner on a Mac | Once the Factory is on, a Notification Center banner says when a ticket needs you. `/mach notify banner off` turns it off. |

### Building in lanes

| Change | What it is |
| --- | --- |
| Several tasks at once | A plan whose parts do not depend on each other is built in lanes, up to three at once (`build.max_lanes`), each in its own workspace, then joined and tested whole. |
| Lanes on the Factory Floor | A ticket being built in lanes shows each lane and where it is. |
| A build that cannot start says how to fix it | With no test command known, the build says so before anything changes, and `set-commands` supplies one at any point. Planning again keeps the newest spec and sets nothing aside for good. |

### Moving a project

| Change | What it is |
| --- | --- |
| Export and import | `/mach-studio` exports a Product Studio project to one archive and imports it into another repository, which may already hold a project. Everything is renumbered and every slice arrives as a draft. |

### Under a sandbox, and day to day

| Change | What it is |
| --- | --- |
| The installer sets what a sandbox blocks | It turns on Git's per-worktree settings, so a ticket's workspace can be made under Claude Code's sandbox. |
| Verification without a browser | Where no browser can start, as in a sandbox that forbids Playwright, verify proves a web change from logs, request and response dumps and saved pages, and says so to the reviewers and in the change record. Nothing goes back to the builder for a missing screenshot, and no settings file needs editing. `verify.screen_evidence` (`prefer`, `require`, `never`) changes it. |
| Package caches inside the project | npm, pip and other tools keep their caches under `.factory/cache/`, where a sandbox allows writing. `commands.env` adds your own variables. |
| MACH's own tickets go to GitHub | When the project's origin is GitHub, the installer says so and how to switch to local tickets. |
| The audit is not run on every pull | A good audit stays good as the main branch moves, for 30 days (`audit.max_age_days`). |
| No archive by default | Cleanup keeps an archive of a ticket's evidence only when a person decided something on it (`cleanup.archive`). The rest is in Git. |

### The Factory Floor

| Change | What it is |
| --- | --- |
| Finished tickets leave the floor | A ticket that is merged and cleaned up moves to a Finished shelf. |
| How fresh the page is | The top bar says when the last record arrived, and warns when a ticket is at work and nothing has arrived for ten minutes. |
| "Partial" says what is missing | The badge opens a list of the records that were lost, and a ticket folder the page cannot show gets its own line saying why. |
| Fewer false "Partial" | Restarting the Floor, merging a pull request, widening a small change, planning again and a voided approval no longer leave gaps. |
| The gate panel | A link back to the slice, plain words for a refusal, and no "Related" or "Measured to the millisecond". |

**After updating:** `/mach factory enable` no longer asks for a code; `--confirm`, `--accept-execution-risk`, `--include-backlog`, `--exclude-backlog` and `--allow-merge` are gone, and `--no-merge` is new. A machine that was enabled before keeps working.

## What changed in 0.23.2

Product Studio says what really happened when it cannot check GitHub, and naming a product no longer asks for a project ID.

| Change | What it is |
| --- | --- |
| No project ID to type | Naming the product asks for its name, vision and outcomes. MACH makes the project's ID from the name. |
| A check of GitHub that fails says why | MACH names what went wrong: no network, GitHub limiting how often the account may ask, GitHub not answering, something on your computer stopping the GitHub tool (a proxy, or a sandbox the session runs in), the sign-in, or a refusal. Each comes with the GitHub tool's own words. |
| One dropped connection is not a failure | A read of GitHub is tried twice more, a few seconds apart, before MACH reports it. |
| "GitHub not checked" is its own notice | The app's top bar shows it beside the saved state, with when the check failed and when the last one worked. It is no longer counted in "things not saved yet": a failed check loses nothing of yours. |
| The app checks again by itself | After a failed check the app tries again shortly, then at widening intervals up to fifteen minutes, and stops when a check works. "Check GitHub again" does it at once. |

## What changed in 0.23.1

A shorter command for Product Studio.

| Change | What it is |
| --- | --- |
| `/mach-studio` | Product Studio's command is now `/mach-studio`, in place of `/mach-product-studio`. With the plugin it is `/mach:studio`. It is still MACH Product Studio, and everything it does is the same. |

**After updating, type `/mach-studio`.** The old command is gone: updating removes it from the project.

## What changed in 0.23.0

Decisions in force: an engineer's page on the Factory Floor for the project's architecture decisions.

| Change | What it is |
| --- | --- |
| Decisions in force | A fourth workspace on the Factory Floor (key `4`). It lists every architecture decision with its number, title, status, what supersedes it and the topics it covers. A file MACH cannot read is listed with the reason. |
| The baseline at a glance | Each required topic is shown as covered, and by which decision, or missing. When one is missing the page says that no ticket is planned or built until it is covered. |
| What waits on a person | Proposals not yet accepted, and tickets stopped because a plan cannot follow a decision, each with the command that settles it. |
| One decision's page | Its text, the tickets planned under it, and any exception recorded against it, with when and why. |
| It only reads | Like the rest of the Factory Floor, the page changes nothing. Accepting, changing or excepting a decision stays with `/mach adr` in the terminal and a pull request for the file. It shows the decisions as they are in your main checkout, and reads again when you ask. |

## What changed in 0.22.1

A slow build keeps its slice, the merge plan says more before you run it, and fixes.

| Change | What it is |
| --- | --- |
| A slow build keeps its slice | A factory whose work on a slice has moved says so on the slice's issue, at most once every day and a half by default, so another factory does not take a slice that is still being built. A build that has not moved for three days (`intake.claim_stale_days`) is free again, as before. |
| The merge plan says what the merge would refuse | `/mach merge`'s plan now says, before anything runs, when the slice already shipped from another factory or its slice number belongs to another slice on main. |
| "Unattended runs: off" | The Factory Floor's top bar says "Unattended runs: off" where it said "Factory not enabled": MACH is installed and working, and only the supervisor that runs work unattended is off. |
| No byte code in a ticket's workspace | MACH runs your build, test and lint commands so that Python leaves no cached byte code in the ticket's workspace, and a test run always tests the code as it is now. |
| Arguments for a verification driver | `capture ... -- <arguments>` passes the arguments to the driver on every supported Python. |
| Product Studio's layout | The "More below" mark sits under a pane and no longer covers its last line. On Vision and outcomes, "Save changes" stays in view at the top. The "ready to build" dialog opens with one short sentence. On a slice's "From the PRD" page the hint names the button it means. |

## What changed in 0.22.0

Qualifying a release on any machine. On a team, the slices of one epic are built by different factories; any of them, or a machine that built none, can now qualify the epic.

| Change | What it is |
| --- | --- |
| Qualify an epic anywhere | `/mach release qualify --epic <epic>` gives the same outcome, check for check, on every machine that has the main branch. It no longer needs the machine that built the slices. |
| The change record carries the facts | The record MACH merges with each ticket (`docs/changes/`) now ends with a section for MACH: the approved spec's SHA-256, the contracts, the slices depended on, the verification verdict with each evidence file's SHA-256, the review decision and whether a person's approval was required. |
| A record is bound to its merge | MACH counts a record only as it was merged with its ticket, for the spec it names. A record edited or replaced afterwards blocks its slice, and the check says why. |
| Evidence stays where it was made | Evidence files stay in the archive of the machine that built the ticket. Where the qualifying machine holds a file, MACH checks it against the recorded SHA-256; the result counts the files checked here and those held on another machine. |
| Acceptance from any machine's snapshot | The readiness snapshot names the change records, nothing that one machine alone holds, and the product manager records acceptance from it as before. |

**Slices merged by 0.21.0 or earlier** have no such section in their record, so they show as `missing` when an epic is qualified; record an exception for them or qualify the slices merged since.

## What changed in 0.21.0

MACH for a team: several product managers and several engineers on one repository at the same time. Also the basic decisions drafted from documents an engineer already has, and a ticket's workspace that holds no Claude Code configuration.

| Change | What it is |
| --- | --- |
| Factories keep out of each other's way | No slice belongs to anyone in advance. When a factory starts a slice it says so on the slice's issue; `/mach pull` on another machine skips that slice, says who is building it, and takes the next ready slice nobody is building. |
| Nobody is locked out | A slice is free again when its builder merges or abandons it, or after three days with no activity (`intake.claim_stale_days`). An engineer can take a slice over at any time by saying so; the issue records who did. |
| The shared main takes a slice once | A factory that built the same slice later is told it already shipped. Its copy is not merged, and its work is kept. |
| A slice built on another machine | Once it merges, every other factory reads it from the main branch, so slices that depend on it are no longer held. |
| Merging checks the shared main | Each ticket is tested against what is on the shared main at that moment, and checked again if main moves before the merge. A local merge is refused only when the shared main has changes this checkout lacks, with the instruction to pull first. |
| The doctor on team settings | `/mach doctor` says when the main branch does not require up-to-date branches and passing checks, and when a repository several people push to is still merging locally. |
| A number two people took at the same moment | The later product manager is told at once who holds the number and that their own issue was closed before it was marked ready, and is offered a new number. A refresh on either computer says the same if the moment was missed. |
| Shared text is never silently replaced | The project's vision and outcomes and each epic's criteria are rewritten only when nobody else changed them. If someone did, MACH takes theirs in, or shows both versions whole for you to keep yours or take theirs. |
| One project per repository | Starting a project where one exists takes its name, vision and outcomes from GitHub. With several project issues, MACH saves nothing, names them, and the factory stops grooming until one is closed. |
| Numbers across a team | Slice and ADR numbers now also count what is on GitHub and on the shared main. Two ADRs with one number name each other and the fix: `/mach adr renumber <file>`. |
| The app, working beside others | Product Studio's app shows each of these with one clear act: "Give it a new number", "Keep mine" or "Take theirs". |
| Decisions from your own documents | `/mach adr baseline` asks once for technical documents you already have: an ARCHITECTURE.md, a design, stack or deployment notes, coding standards, ADRs in another form. MACH reads them without changing them, drafts every decision it can, offers the other decisions they make as one list, and asks only about gaps and contradictions. Markdown and plain text. |
| A workspace with no Claude Code configuration | A ticket's workspace never holds `.claude/` or `.mcp.json`, so a session's sandbox has nothing to refuse there. A plan that would change one of those files is refused: a person makes that change outside the factory. |
| A workspace that cannot be made stops the ticket | MACH says what Git reported and what to do. It no longer carries on in the project's own folder. `/mach doctor` makes and removes a throwaway workspace to check. |
| Files from different versions | Every MACH command now says plainly when MACH's files in a project are from different versions, with the fix: run the installer again. |

**Needs Git 2.36 or later** for a ticket's workspace. `/mach doctor` checks it.

**For a team,** set `merge.method` to `"pr"` and protect the main branch on GitHub so that branches must be up to date and checks must pass.

## What changed in 0.20.0

Starting a project in the app, from a PRD or any other way; the app's link shown every time; and an update that always leaves MACH on one version.

| Change | What it is |
| --- | --- |
| How do you want to start? | In the app, a project with nothing defined asks how to start: describe the product yourself, start from a PRD, shape an idea first, or start from a request waiting on GitHub. |
| A PRD, from the first screen | Choose the file on the start screen. On the PRD's page MACH proposes the map of epics and thin slices in a conversation and records it only on your word; you settle what no slice covers and make the drafts there. |
| Name the product when it is needed | A PRD or an idea can be started before the product has a name. The app asks for the name, vision and outcomes just before the drafts are made, or before a request is picked up. MACH may suggest them from a PRD, marked as a suggestion; what is recorded is what you write. |
| Carry on where you left off | Until the product is named, the home page lists what you have started, with a way to continue each, and the other ways to start below. |
| The app's link, every time | Every `/mach-studio` starts the app quietly on your computer and shows its link, to click or paste into a browser. A browser opens only when you say "open the app". A link works once; ask for a new link at any time, with no restart. One app runs for each project. |
| An update leaves one version | Installing again always brings MACH's own files to the version being installed. A MACH file that was changed in the project is saved to `.factory/mach-backup-<time>/` first, and the installer says how many it replaced. |
| A mixed install is named | `mach status`, `/mach doctor` and Product Studio say plainly when a project holds MACH files from different versions, with the fix: run the installer again. |
| One slice on both sides of the hand-off | When Product Studio and the Factory run on the same computer, a slice's draft and the copy the Factory took in are one slice, not two with the same number. Two different slices with one number are still refused. |
| Picking up after a refused intake | If taking a slice in stopped part way, the next `/mach pull` offers it again and finishes it, reusing what was already made. |

**If Product Studio stopped starting after an earlier update,** or `/mach pull` refused a slice because its number was used twice, run the installer again to get 0.20.0, then run the command again.

## What changed in 0.19.1

A quick start for product managers.

| Change | What it is |
| --- | --- |
| Quick start for product managers | A step-by-step guide for a product manager new to MACH and Claude Code: setting up, describing the project, and getting a first slice marked ready, starting either from a PRD or from an idea. It also covers what to do while the builders work, the optional parts of Product Studio, and getting a newer version of MACH. See [the quick start](PRODUCT_MANAGER_QUICK_START.md). |

## What changed in 0.19.0

Small changes: a short way to ask for a fix or an adjustment to something that has shipped, built and checked exactly as any slice is.

| Change | What it is |
| --- | --- |
| A small change | Optional. A fix to a shipped rule that is not holding, or an adjustment to wording, presentation, a default or a limit. The product manager says what is so today and what should be so instead; MACH looks up the rest, proposes the whole spec at once and asks at most five yes-or-no questions. |
| Nothing is checked less | A small change's spec has the same sections and passes the same checks. The plan, the failing test first, verification, the review panel at the ticket's risk tier and the merge station are unchanged. |
| What counts as small | MACH decides by fixed rules: one actor and one epic; at most three rules and four scenarios; at most one shipped rule changed and none retired; no exception to a principle, no policy concern, no new permission; risk Low or Medium. `intent.small_change` sets the limits. |
| Becoming a full slice | A change the rules say is not small carries on as a full slice, with one sentence naming the rule and every answer kept. MACH never trims a change to fit. The product manager can make one a full slice on their own word. |
| After the plan | The plan can show what a spec cannot: an existing contract changed, a file in a high-risk area, a proposed ADR. An engineer's ticket then returns to the full interview with its plan kept; a Product Studio slice stops with a question for the product manager. |
| For engineers | Say a ticket is a small change when its interview starts, or label it `small-change`. Unattended grooming never takes the short interview. |
| Shape | A fourth route beside one slice, an epic and several epics: one outcome in one capability, at most one shipped rule and no high-risk area is sized as a small change. |
| Product Studio app | A small change can be started wherever a slice is, as a fix (choosing the shipped rule) or an adjustment. It carries a "Small change" label where slices are listed, and a slice that became a full slice says why and when on its page. |
| Factory Floor and the record | The Line names a small change on its ticket. Analytics sets time at Groom for small changes beside full slices. The pull request and the change record say "small change" beside the ticket. |
| Product Studio dialogs | When a start is refused or a field is missing, what stopped it is brought into view. |

## What changed in 0.18.0

Technical needs, and a way in for a design you already have, so a new project's first technology decisions start from what the product requires.

| Change | What it is |
| --- | --- |
| Technical needs | Optional. Six questions in the product manager's words: who uses it, what it keeps, what it must work with, what must never happen, which quality wins, and what is already decided. MACH never suggests a technology and refuses one in a need; something already decided is recorded as a given, with who said it and when. |
| Publishing needs | Published on the project's issue with the product manager's approval, and to a folder they commit. Each need has a revision; a decision written for an older one is flagged, and nothing is reopened. |
| A design you already have | Bring in an architecture or design document. MACH records what it decides on each basic topic, citing lines, and each place it contradicts a need, a principle or a policy. The product manager settles each conflict in their own words; the document is published to a folder, never to an issue. |
| The baseline starts from the product | `/mach adr baseline` reads published needs and designs as evidence beside the code. A drafted decision names the needs it serves and offers at least two options; a given comes to the engineer as a point to confirm. Only an ADR an engineer accepts decides anything. |
| `serves` on an ADR | An ADR may name the needs it serves, with their revisions. `/mach adr list` flags one written for an older revision or a retired need. |
| The architecture overview | `/mach adr overview` writes a map of the decisions: the parts, how data moves, and the decisions by topic. The ADRs remain the authority and no station checks a plan against the map. |
| Product Studio app | Two screens: Technical needs, with the conversation beside the six kinds, and A design you already have, with the topics, the conflicts and publishing. |
| Product Studio layout | The act a part asks of you is in view when you arrive, above the "More below" mark. |

## What changed in 0.17.0

Shape, the part of Product Studio that comes before epics, and a new layout for every Product Studio screen.

| Change | What it is |
| --- | --- |
| Shape: ideas | Optional, and one of the ways to start. One board for every idea, from your own words, a request, an idea filed with `/mach-idea`, or a fault MACH recorded. A decision of no keeps its reason and stays findable. |
| Shape: explore and the brief | A conversation with open questions, one at a time; MACH looks up shipped rules, similar ideas, principles and policies instead of asking. The brief is one page with outcomes, each with how you would know, and assumptions marked as assumed. MACH checks it is complete. |
| Shape: the case and the verdict | MACH asks the hardest questions it can find; the product manager records go, not now or no in their own words, saved with the brief's hash and their GitHub login. MACH never scores an idea or recommends a verdict. A changed brief makes the verdict stale. |
| Shape: size and route | After a go, MACH sizes the work from what the brief touches, by fixed rules: one slice, an epic, or several epics. A map is settled as the PRD on-ramp's is, with every outcome carried or accounted for, and applied on the product manager's word. |
| Shape: the chain and look back | A slice made from an idea names the outcome it serves. When it ships, each outcome and assumption comes back for the product manager to record. "Change what exists" starts an idea from a shipped rule. |
| Ideas on GitHub | An idea is saved as one issue: the brief as its body, the verdict as a comment. Without GitHub it is written to a folder. |
| Product Studio layout | Every screen now fits the window instead of scrolling the page: side-by-side panes, parts that open one at a time, and a "More below" mark where a pane has more. |

## What changed in 0.16.0

Product memory, policy and design inputs, and the screens to go with them.

| Change | What it is |
| --- | --- |
| Enterprise Managed User logins | A GitHub login ending in `_shortcode` is accepted everywhere: sign-in, marking a slice ready, the approval and acceptance comments, intake. The rule now lives in one place. `/mach doctor` asks only about github.com's sign-in. |
| Product principles | Rules that hold across every slice, published on the project's issue with the product manager's approval. Every spec answers every principle; reviewers may cite them. |
| Effects on shipped behaviour | Every spec says what it does to rules that have shipped: kept, changed, replaced or retired. The build station works on today's main branch; the merge station checks what landed in between and has the change verified and reviewed again when it touches the same ground. |
| How an epic works today | `/mach current` and Product Studio compile the rules in force from shipped slices, by fixed rules and not by a model's summary. The Factory keeps one comment on the epic's issue up to date. |
| Starting from a PRD | Optional. Import a document, settle a proposed map of epics and slices with every section accounted for, then confirm drafted answers instead of answering each from nothing. |
| Jira | A Jira key on a slice or epic is carried to the pull request title and merge commit. `jira export` writes a CSV to upload; `jira keys` brings the new keys back. MACH never calls Jira. |
| The change record | Each change lands with `docs/changes/<ticket>.md`: the why, the plan, every check with the hash of its evidence, every reviewer's findings, who approved, every exception. |
| Policy packs | Organisation policies as files in the repository, each with an owner. A spec answers each pack that applies; a flagged concern holds the slice until its owner accepts it or the spec changes. |
| Design mocks | Up to four pictures per slice, bound to the approval by hash, delivered as committed files. The verifier records a side-by-side result for each. |
| `/mach-idea` | A short interview for someone who is not an engineer; files the idea in a fixed template with no label. |
| Factory evals | Finished tickets kept as cases and, on a person's command with a budget, replayed in throwaway copies to compare the Factory before and after a change to its rules or models. |
| Self-reporting | MACH records its own internal errors on the machine; `/mach report` shows the exact issue text and files it on MACH's repository only on the person's yes. |
| Verification and review | The verifier re-proves up to two neighbouring shipped scenarios. A reviewer's note is important or a nit, with nits capped per seat; a person may rate a finding. |
| Control bands and scan intake | `/mach bands` watches the Factory's own measures for drift. `ingest-scan` turns a security scanner's findings (SARIF or CSV) into tickets, held at Medium risk or above. |
| Product Studio app | Screens for principles, policy packs, effects, how an epic works today, the PRD on-ramp, Jira and design mocks; requests in the idea template shown in five parts. |
| Factory Floor | The new waiting states, the approved mock beside the captured screen, the Jira key and the change record on a ticket. Two Analytics figures that miscounted the new records are fixed. |

## What changed in 0.15.0

| Change | What it is |
| --- | --- |
| A recorded exception for a security blocker | `/mach except <ticket> <round>/<seat>/<n> "<why>"`: a person accepts a vetoing security blocker for exactly the commit reviewed, with an optional expiry. A reviewer whose only blockers are all excepted then counts as approving, so it works at every risk tier; a High-risk change still needs a person's approval as well. Refused in any unattended run and for `factory-tuning` tickets. Recorded in the decision, the pull request, the run record and the lifecycle log; a release that includes one is at best "qualified with exceptions". `review.security_exception_by` may list who can grant one. |
| Secrets never enter a branch | The build station scans what it is about to commit and refuses anything shaped like a credential. The builder's override needs a reason, which the reviewers see. |
| Review answers for secrets and dependencies | The review packet lists every secret candidate and every dependency the change adds or bumps. The security reviewer must answer each, on the contracts tier when anything is flagged; a flagged Low-risk change gets three reviewers. A candidate called real must be a high or critical security blocker. `security.scan.enabled: false` switches it off, and unattended work is then refused. |
| Diagrams in ADRs and plans | A Mermaid diagram may be drawn where the structure or the sequence is the decision; MACH checks its kind, size and that it carries nothing but the picture. Slice specs carry none. |
| Factory Floor fixes | Small text on the Line now passes contrast; the analytics colours are tokens; the sample factory's feed no longer lists events later than its clock. |
| Product Studio | A note where an issue link is first offered, saying a private repository's issue opens only in a signed-in browser; `Y` confirms the interview's summary; a slice is introduced as a slice of intent. |
| Installer | The newest release is found from the release page when GitHub's API does not answer (shipped on `main` before 0.14.0's tag). |

## What changed in 0.14.0

| Change | What it is |
| --- | --- |
| Slices as GitHub issues | Product Studio saves a finished slice as an issue under its epic's issue and marks it ready; that issue is the Factory's ticket. The project is one pinned issue. Without `gh`, the same slice is written to a folder. |
| Removed from Product Studio | Delivery waves, `slice approve`, `send`, `feedback`, the product pull request, epic approval. An epic is a container: `open` or `deferred`. |
| Factory intake from issues | `/mach product` takes in issues marked ready (and committed ready folders), checks who marked them and that the text matches its approval, and reports back on the issue: being built, a question, shipped and closed. |
| `/mach pull` | One command for the engineer: take in what is ready, schedule it, dispatch it, then run it. |
| Architecture decisions | MADR files in `docs/adr`. Accepted ones bind planning, building and review. No ticket is planned until the required topics (language, framework, storage, testing, deployment, coding standards) each have an accepted decision on the main branch. `/mach adr baseline` drafts them from the repository and settles open points by interview. `adr.landing` says how they reach main: a pull request (default) or a direct commit. |
| Release qualification per epic | `release qualify --epic`, or a named list of slices; product acceptance is a comment on the epic's issue. |
| Factory Floor: the Line | A 2D view, stations as columns and tickets as rows, is the default. The isometric Floor and Analytics remain. The Timeline, the Execution Blueprint and all playback were removed. Epics replace waves. |
| Product Studio's screens | A project home in place of the navigation rail, a roomier interview with a Yes button on its summary, "Mark ready to build", each slice's place with the builders, the builders' question with "Answer it", slice order, "On GitHub". |
| Requests, scheduling, decisions | GitHub issues as requests in Product Studio (M8); several tickets scheduled by MACH's rules, one worker per ticket and the walkthrough of decisions (M9); notifications when a ticket waits (M10); the evidence player; `/mach` as the one command; `doctor` and `explain`. |
| Installer | An updated program is moved into place as a new file, so macOS no longer stops it. The newest release is found from the release page when GitHub's API does not answer. |

## Supported platforms

Each release builds MACH's program, `mach`, for macOS on Apple silicon (`mach-darwin-arm64`), and Product Studio's app (`mach-studio`) and the Factory Floor (`mach-observer`) for:

- macOS on Apple silicon
- Linux arm64
- Linux amd64

On Linux and Windows, `mach` is built from a checkout of MACH's repository with Go (`make mach-linux`, `make mach-windows`); those builds are not published.

Every program is smoke-tested on a native machine of its kind before a release is published, and ships with a software bill of materials, a checksum and a build attestation. Install with the one-line installer: it verifies what it downloads before anything runs.

## What you need

Claude Code and `git` 2.36 or later, on a Mac with Apple silicon. The GitHub CLI (`gh`) is needed to save slices as GitHub issues and to verify build provenance. A missing Git stops the installer with a plain message and, on a Mac, the `xcode-select --install` step. Elsewhere, Go to build `mach` from a checkout.

## What MACH includes

| Component | What it does |
|---|---|
| The stations: ticket, audit, intent, build, verify, review, merge, cleanup, observe | The factory's conveyor belt. MACH's fixed rules, not the agents, decide gates, order, commits and verdicts. |
| `/mach` | The one command for engineers: take work in, schedule it, run several tickets side by side, and stop wherever a person is needed. |
| Product Studio | The product manager's workspace, in the conversation or in a browser on your own machine: Shape, the project, principles, epics, slices by interview, and marking a slice ready as a GitHub issue. |
| Factory Floor | A live view of the factory: the Line, the Floor, Analytics and Decisions. A person can decide there what waits for them and stop a running Factory. |
| Factory supervisor | Keeps approved work moving: for as long as Claude Code is open after `/mach pull`, or in the background after `/mach factory start`. It stops at every point a person is needed. |
| Release qualification | One commit, a clear outcome, and a readiness record that names every check. |
| `mach` | MACH's one program: every station and the orchestrator, and installing, updating and removing MACH. `install.sh` fetches it and verifies it against the release's checksum and, with `gh`, its build attestation. |

## Upgrading

- Run `.factory/bin/mach upgrade`, or the installer again. It installs the newest full release; choose a specific one with `--release <x.y.z>` (`MACH_VERSION=<x.y.z>` for the installer). `mach upgrade --back` puts back the program the last upgrade replaced.
- Your work is kept: Product Studio drafts, tickets in progress, the archive and run records, `.factory/config.json` and a customised `REVIEW.md` are not touched.
- From 0.38: run the installer again in the project, then start a background Factory again with `/mach factory start` (it asks for your consent again). See "What changed in 0.50.0".
- After upgrading to 0.22.0, release qualification reads the change records merged from then on. Keep `records.enabled` on (the default) for a slice to qualify.
- From 0.23.1 Product Studio's command is `/mach-studio`; `/mach-product-studio` no longer exists after an update.
- A draft made by 0.13.0 with an epic marked `proposed` needs `epic set <EPIC-ID> --status open` once.
- If you enabled supervised running before 0.13.0, enable it again after upgrading.
- Back up `.factory/` before moving to an older version.

## Security notes

- MACH runs locally. Its services listen on `127.0.0.1` only and need a one-time link. It sends no telemetry.
- An unattended run is limited to an explicit tool list. That list includes MACH's own program, which runs the project's tests and commands, and there is no operating-system sandbox, so run the Factory only on a machine and account you are prepared to expose. Starting it asks you to accept this.
- The installer checks a release's programs against the release's checksums, and verifies build provenance when the GitHub CLI is installed and signed in. `MACH_REQUIRE_PROVENANCE=1` refuses to install without that verification.
- MACH relies on your repository host's rules (branch protection, reviews, signed commits, single sign-on). It does not replace them.
- The build station refuses a commit that looks like it holds a credential, and the security reviewer answers for every secret candidate and new dependency. This is not a vulnerability database or static analysis; run your own scanner in CI if your team wants one.
- Personal names in free text are shown in the Factory Floor.

The [Operator and Security Guide](OPERATOR_SECURITY_GUIDE.md) has the detail.
