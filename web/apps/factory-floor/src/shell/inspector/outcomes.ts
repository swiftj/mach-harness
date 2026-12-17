/**
 * The stations' own outcome words in plain words, for the inspector and the Line. The raw word is
 * still shown where the record is quoted ("The station said").
 */
import { approverName, eventTypeWords, gateStateWords, outcomeWords, personWords, reasonWords, visitStatusOf, type GateEvaluation, type GateState, type StationVisit } from "../../sim";

/** The stations' own outcome words (mach review, mach verify) in plain words; the raw word stays beside them. */
const STATION_OUTCOME_WORDS: Readonly<Record<string, string>> = {
  AWAITING_HUMAN: "review approved; waiting for a person's approval",
  NOTES_TO_FIX: "review approved; fixing the review's notes, no round used",
  APPROVED: "approved",
  REJECTED: "rejected",
  ESCALATE: "stopped for a person",
  PASS: "passed",
  FAIL_WITH_EVIDENCE: "failed, with evidence",
  INCOMPLETE_EVIDENCE: "evidence incomplete",
  NEEDS_PERSON: "stopped for a person: some checks could not be proven, and nothing failed",
  APPROVE: "approve",
  REJECT: "reject",
  // A person's answer at the approval gate (M9): a wait's outcome and the human-approval visit's.
  "sent-back": "sent back to the build station by a person",
  SENT_BACK: "sent back to the build station by a person",
};

/** An outcome in words, and the station's own word when it is one (shown beside them, in mono); null words when it is already plain. */
export function outcomeWordsOf(outcome: string): { words: string; own: string | null } {
  const words = STATION_OUTCOME_WORDS[outcome];
  if (words) return { words, own: outcome };
  // A wait's outcome is the record that closed it (an event type such as work.claimed): said in its words.
  if (/^[a-z_]+\.[a-z_]+$/.test(outcome)) return { words: `closed when "${eventTypeWords(outcome)}" was recorded`, own: null };
  // Any other word the stations write ("spec-ready", "escalated") reads through the one table.
  return { words: /^[A-Za-z0-9_-]+$/.test(outcome) ? outcomeWords(outcome) : outcome, own: null };
}

/**
 * The same plain words, capitalised, for a place that shows one word as a state ("Failed, with
 * evidence" for FAIL_WITH_EVIDENCE); a word that is not a station's own is left as it is.
 */
export function outcomeStateWords(outcome: string): string {
  const { words } = outcomeWordsOf(outcome);
  return words ? words[0]!.toUpperCase() + words.slice(1) : words;
}

/**
 * A station visit's state as one word, with a station's own outcome word in plain words
 * (visitStatusOf's word, which quotes the record, otherwise).
 */
export function visitStateWords(visit: Pick<StationVisit, "station" | "leftAt" | "outcome" | "outcomeWord" | "unclosed"> & Partial<Pick<StationVisit, "round">>, ticketId?: string | null): string {
  const status = visitStatusOf(visit, ticketId);
  if (status.state !== "ended") return status.word;
  // A person's answer at the approval gate names the person MACH recorded (sim/people.ts), as every other view does.
  const word = visit.outcomeWord ?? visit.outcome ?? "ended";
  if (visit.station === "human-approval" && ticketId && (word === "sent-back" || word === "SENT_BACK" || word === "approved")) {
    const sent = word !== "approved";
    const who = personWords(approverName(ticketId, visit.round ?? null, sent ? "sent-back" : "approved"));
    return sent ? `Sent back to the build station by ${who}` : `Approved by ${who}`;
  }
  return outcomeStateWords(word);
}

/**
 * The reason codes the stations record with `gate.evaluated` (mach, a station at a time: the codes
 * written in the record itself and the `code` of each refusal the station raises), in plain words.
 * Each is read from the station's own message for that code; a code not listed here is shown as
 * recorded, never guessed at.
 */
export const GATE_REASON_WORDS: Readonly<Record<string, string>> = {
  // intent station: groom and plan (mach intent)
  "spec-invalid": "the slice's spec did not pass its check",
  "open-questions": "the spec still has open questions",
  "plan-invalid": "the plan did not pass its check",
  "spec-question": "the plan raised a question about the spec, for a person to answer; for a slice from Product Studio it can also go to the product manager",
  "spec-answer": "a person answered the plan's question about the spec",
  "amend-open": "a person's decision opened an amendment of the spec",
  "spec-amended": "the spec was amended",
  "amendment-invalid": "the amended spec did not pass its check",
  "amend-undo": "an amendment of the spec was undone",
  "amendment-undo-invalid": "the spec as it was before the amendment no longer passes its check, so nothing was undone",
  "spec-changed": "the slice's spec changed",
  replanned: "the ticket was planned again",
  "policy-accepted": "a person accepted the policy concern",
  "adr-changed": "an architecture decision changed",
  "adr-conflict": "the plan cannot follow an architecture decision, and an engineer has not decided yet",
  "adr-exception": "an engineer recorded an exception to an architecture decision",
  "adr-accepted": "an engineer accepted the architecture decision the plan proposes",
  "adr-not-accepted": "the plan proposes an architecture decision no engineer has accepted yet",
  // intent station: its other refusals (mach intent: the code of each refusal); not-recorded is the last resort
  "adr-accept-failed": "the architecture decision could not be marked accepted",
  "adr-baseline-missing": "a required architecture decision has not been accepted yet",
  "adr-exists": "an architecture decision with that name already exists",
  "adr-folder-setting": "the setting for the architecture decisions' folder is not usable",
  "adr-id-invalid": "that is not an architecture decision's ID",
  "adr-missing": "the architecture decision does not exist",
  "adr-not-binding": "the architecture decision is not accepted, so it binds nothing",
  "adr-not-committed": "the accepted architecture decision was not committed",
  "adr-not-proposed": "the plan does not propose that architecture decision, or it is not a readable proposal",
  "adr-unchanged": "the architecture decision the plan stopped at has not changed",
  "already-widened": "the change is already a full slice",
  "app-type-invalid": "the app type is not one MACH knows",
  "applies-to-invalid": "what the architecture decision applies to could not be read",
  "build-station-missing": "the build station is not installed",
  "claim-failed": "the claim could not be recorded",
  "claim-held": "another worker holds the ticket",
  "claim-refused": "the claim was refused",
  "config-unreadable": "the factory's settings could not be read",
  "exception-exists": "an exception to that architecture decision is already recorded",
  "factory-tuning": "a factory-tuning ticket never proposes an architecture decision",
  "from-studio": "the slice came from Product Studio, where this is decided",
  "git-unreadable": "git could not read the repository",
  judged: "the ticket has been through a judging round",
  "lanes-folder-unknown": "a folder among the lanes is not one of the ticket's lanes",
  "no-branch": "the ticket has no branch of its own",
  // Kept for records from before 0.50.3, when a scope decision or a planner's spec question on a ticket groomed here was refused with it.
  "not-from-studio": "the slice did not come from Product Studio",
  "not-small": "the change is not a small change",
  "nothing-to-record": "there was nothing to record",
  "open-failed": "the ticket's workspace could not be opened",
  "person-missing": "the person who decided was not named",
  "person-only": "only a person can decide this, and nobody is here in an unattended run",
  "plan-missing": "there is no plan yet, or the plan or the spec is missing from the ticket's workspace",
  "policy-acceptance-invalid": "the policy acceptance could not be recorded as given",
  "principles-closed": "the product principles are no longer read for this ticket",
  "principles-unreadable": "the product principles could not be read",
  "question-missing": "the question was not given",
  "reason-missing": "no reason was given",
  "ref-refused": "git would not keep the old work under a saved name",
  "reset-failed": "git could not return the branch to its spec",
  "rule-unknown": "that is not a rule for a small change",
  "several-projects": "the project could not be told apart from another",
  "slice-id-invalid": "that is not a slice ID",
  "small-not-allowed": "this ticket is never a small change",
  "small-unjudged": "whether the change is still small could not be judged",
  "spec-missing": "the spec file is missing",
  "spec-not-ready": "the spec is not finalized yet",
  "spec-not-recorded": "no spec is recorded for the ticket yet",
  "spec-outside-cell": "the spec is outside the ticket's workspace",
  "spec-wrong-folder": "the spec is not in the slices folder",
  "ticket-id-invalid": "that is not a ticket ID",
  "ticket-missing": "the local ticket does not exist",
  "ticket-not-filed": "the ticket could not be filed",
  "ticket-unreadable": "the local ticket could not be read",
  "title-missing": "the architecture decision has no usable title",
  "uncommitted-unsaved": "uncommitted work could not be saved",
  "work-on-main": "the ticket's work is already on main",
  "worktree-not-removed": "git would not remove a lane's workspace",
  "not-recorded": "no reason was recorded",
  // audit station: the readiness tier (mach audit)
  gold: "readiness tier Gold",
  silver: "readiness tier Silver",
  bronze: "readiness tier Bronze",
  // build station: what a recorded override let through (the build station's OverriddenGate)
  "test-amended": "a committed test was changed",
  "files-outside-plan": "files outside the plan were changed",
  "test-passed-first-run": "a new test passed before any code was written",
  "red-not-attributed": "the failing run did not name the new test",
  "test-written-early": "the test was written in an earlier task",
  "no-baseline": "the project has no test suite yet",
  "impl-already-done": "the work was already done",
  "not-a-secret": "what looked like a secret is not one",
  // build station: its own records and refusals, the join's landing included (mach build)
  "not-finished": "not every task is finished, or a spec ID has no test",
  "round-limit": "the ticket has used every round it is allowed",
  "commands-set": "the build's commands were set",
  sequential: "the plan is built one task at a time: too few builders were free, or the suite was not passing where the lanes would open",
  "lane-handed-back": "a lane was handed back to the cell; its remaining tasks are built there one at a time",
  "lane-set-aside": "a lane was set aside; its tasks are built again in the cell",
  "lanes-interaction": "the lanes' tests fail only when their work is joined",
  "landing-failed": "the lanes' work could not be landed",
  "branch-moved": "the ticket's branch moved, so nothing was landed",
  "join-started": "the lanes' join started",
  "landed-on-moved-branch": "the lanes landed on the ticket's branch, which moved while they were open",
  "step-recovered": "an interrupted step was recovered: its commit was found and recorded",
  "lane-made-fresh": "a lane was made fresh, because its folder, branch or record belonged to another build",
  // build station: refusals of the lanes and the join (mach build)
  "already-handed-back": "the lane was already handed back",
  "already-joined": "the lanes are already joined",
  "lanes-not-open": "the lanes are not open",
  "lanes-open": "the lanes are open, so this is done in a lane",
  "lane-done": "the lane is done, so nothing is left to hand back",
  "lane-joined": "the lane has been joined",
  "lane-not-open": "the lane is not open yet",
  "lane-held": "every lane left is being built by another builder",
  "lane-taken-over": "the lane was taken over by another builder",
  "taken-over": "a person took the ticket over, so this worker's part stopped",
  "lane-state": "a lane may not write the cell's own record",
  "lane-folder-unknown": "a lane's folder is not its worktree",
  "lane-files-not-saved": "a lane's uncommitted files could not be kept, so the join did not go on",
  "lane-merge-commit": "a lane commit is a merge commit",
  "lane-not-kept": "a lane of another build could not have its work kept, so it was not made fresh yet",
  "lane-not-cleared": "a lane of another build could not be cleared for this build; its work is kept",
  "lane-branch-failed": "a lane's branch is checked out elsewhere and a new branch for it could not be made",
  // The cleanup station's refusals (cleanup.run), each with its own code.
  "cleanup-refused": "cleanup is not allowed yet: each reason is named",
  "archive-failed": "the archive could not be written, so nothing was deleted",
  "archive-incomplete": "the archive did not come out complete, so nothing was deleted",
  "archive-holds-worktree": "the archive held the cell's checked-out tree, so it was not used",
  "archive-holds-lane-worktree": "the archive held a lane's checked-out tree, so it was not used",
  "archive-exists": "an archive of that name appeared while archiving, so it was not overwritten",
  "archive-missing": "the archive was missing or empty after writing, so nothing was deleted",
  "branch-bundle-failed": "the branch's commits could not be bundled into the archive",
  "branch-bundle-unverified": "the bundle of the branch's commits did not verify",
  "kept-refs-bundle-failed": "the work MACH kept under its own refs could not be bundled into the archive",
  "kept-refs-bundle-unverified": "the bundle of the work MACH kept under its own refs did not verify",
  "lanes-bundle-failed": "the lane branches' commits could not be bundled into the archive",
  "lanes-bundle-unverified": "the bundle of the lane branches' commits did not verify",
  "patch-failed": "the cell's uncommitted changes could not be saved as a patch",
  "lane-patch-failed": "a lane's uncommitted changes could not be saved as a patch",
  "cell-folder-symlink": "the cell folder is a link, which cleanup never removes",
  "cell-folder-outside": "the cell folder is not inside the project's worktrees folder",
  "cell-worktree-symlink": "the cell's worktree is a link, not its worktree",
  "cell-json-unreadable": "the cell's record could not be read",
  "cell-folder-not-removed": "the cell folder could not be removed; what cleanup kept stays kept",
  "cell-worktree-not-removed": "the cell's worktree could not be removed; what cleanup kept stays kept",
  "prune-failed": "Git could not drop its records of worktrees that are gone",
  "files-not-kept": "uncommitted files could not be kept in Git, so nothing was removed",
  "landing-missing": "the build station's code for keeping files in Git could not be loaded, so nothing was removed",
  "ticket-open": "the ticket is still open in the line, so nothing kept for it was listed or deleted",
  "forget-what": "forget needs one ticket or a number of days",
  "forget-days": "forget's number of days must be 0 or more",
  "lane-commits-not-kept": "a lane's commits could not be kept in Git, so nothing was removed",
  "no-lanes": "the ticket is not built in lanes",
  "unknown-lane": "the build has no such lane",
  "bad-grant": "the grant given is not a whole number",
  "bad-holder": "the holder given is not a holder token",
  "worktree-failed": "a worktree could not be made",
  "workspace-missing": "the workspace helper is not installed",
  "cherry-pick-failed": "a lane commit did not apply on the landed work",
  "commit-listed-twice": "a lane commit was listed twice",
  "patch-id-mismatch": "a landed copy does not carry exactly its lane commit's change",
  "landing-history": "landing a lane commit did not make exactly one new commit",
  "fast-forward-failed": "git could not move the ticket's branch to the landed work",
  "not-fast-forward": "the ticket's branch is not behind the landed work",
  "join-branch-failed": "git could not make the join's branch",
  "join-branch-foreign": "the join's branch exists and does not start where the lanes did",
  "join-branch-name": "the join's branch has a name the station does not use",
  "join-branch-stuck": "an earlier join's branch could not be removed",
  "join-worktree-failed": "the join's worktree could not be made",
  "join-worktree-foreign": "the join's folder holds another worktree",
  "join-worktree-stuck": "an earlier join's worktree could not be removed",
  "one-lane": "lanes are joined only when two or more were opened and every task names its lane",
  "suite-moved-head": "the test command changed the checked-out commit, so its result is not a run of the landed work",
  "set-aside-failed": "a working copy's uncommitted files could not be set aside",
  "no-plan": "the plan named is not a file",
  "not-a-project": "the folder named is not a project where MACH has run",
  "not-joined": "the build station's test runner was not available for this step",
  "settings-unreadable": "the project's settings could not be read",
  // build station: other refusals (mach build)
  "no-reason": "no reason was given",
  "nothing-to-set": "no command was named to set",
  "command-empty": "the command given is empty",
  "command-unparsable": "the command given cannot be read as a command",
  "already-done-has-changes": "the task has uncommitted changes, so it is not already done",
  "already-done-no-ids": "the plan gives the task no spec IDs, so it cannot be shown to be already done",
  "already-done-not-covered": "no committed test names every spec ID of the task, so it is not shown to be already done",
  "written-early-has-changes": "the task has uncommitted changes, so its test was not written earlier",
  "written-early-no-test": "no test was committed earlier",
  "secret-in-reason": "the reason given looks like it holds a secret",
  "no-baseline-not-allowed": "the project has a test suite, so its tests must pass",
  "not-revising": "tasks are added only in a revision round",
  "no-notes-pass": "the ticket is not fixing a review's notes",
  "note-unknown": "there is no note by that number",
  "reason-too-long": "the reason was longer than one or two sentences",
  "notes-pass-made": "the ticket already had its review's notes fixed once",
  "no-notes": "the round holds no important note to fix",
  "plan-empty": "the plan has no tasks",
  "spec-uncommitted": "the slice's spec is not committed yet",
  "no-history": "the repository has no commits yet",
  "main-merge-failed": "git could not merge main into the ticket's branch",
  "git-commit-failed": "git could not commit",
  "git-stage-failed": "git could not stage the task's files",
  "unknown-commit": "the commit named does not exist",
  "findings-missing": "the findings file was not found",
  "rounds-missing": "part of MACH is missing, so the round limit could not be checked",
  "bad-ticket-id": "the ticket ID is not usable",
  "adr-helper-missing": "the architecture-decision helper is not installed",
  "scan-helper-missing": "the secrets scan helper is not installed",
  "red-before-green": "the new tests already pass before any code is written",
  "red-attribution": "the suite fails, but its output never mentions the new test",
  "red-ids-not-named": "no test names the spec IDs the plan gives the task",
  "suite-broken": "the change broke a suite that was passing",
  "suite-red": "the suite does not pass",
  "suite-time-limit": "the whole suite was stopped by its time limit, which is not a test failure",
  "update-off": "bringing main into the ticket is turned off for this project (build.update_from_main)",
  "not-between-tasks": "main is brought in only between tasks: a task's work is open, the tests are failing, or lanes are open",
  "depends-already": "that slice is already a dependency of this one",
  "depends-invalid": "the dependency named is not another slice",
  "why-missing": "a reason in the person's own words is needed",
  "struggling": "the task has been refused several times",
  "not-the-work": "an agent ended on an error outside the work, such as the network, and was started again",
  "frozen-tests": "the task changes tests that are already committed",
  scope: "the task changed files the plan did not give it",
  "lane-scope": "the task changed files the plan gives another lane",
  "changed-no-files": "the task changed no files",
  "secret-candidate": "what was about to be committed looks like it holds a secret",
  "claude-config": "the task writes Claude Code configuration",
  "adr-files": "the task changes architecture decision records, which only people change",
  "baseline-red": "the tests already failed before any change",
  "baseline-red-after-main": "the tests fail once the latest main is merged in",
  "main-conflict": "bringing the branch up to date with main conflicts",
  // the builder's resolution of a conflict with main (mach build resolve-main)
  "backed-out": "the builder backed its merge of main out, and the branch is as it was",
  "needs-the-spec-changed": "the builder could not resolve the conflict with main without changing what the spec asks",
  "tests-fail": "the tests fail on the resolved merge",
  "no-main-conflict": "no conflict with main is recorded",
  "other-merge": "another merge is under way in the ticket's checkout",
  "already-up-to-date": "the branch already holds that main commit",
  "main-commit-missing": "the main commit the conflict was found with cannot be read",
  "conflict-markers": "conflict markers are still in the files",
  "files-outside-sides": "the merge changes files neither main nor the ticket changed",
  "still-unmerged": "files are still unresolved",
  "not-resolving": "no resolution of the conflict with main is under way",
  "abort-failed": "git could not back the merge out",
  "by-missing": "no person's name was given",
  "no-worktree": "the ticket has no checkout of its own",
  "guidance-unusable": "the person's guidance was not plain text of a usable length",
  "checkout-sync-failed": "Git could not copy the ticket's work between its clone and the project",
  "audit-missing": "there is no audit report",
  "audit-stale": "the audit report is out of date",
  "audit-helper-missing": "the build station could not read the audit report: a helper it needs is not installed beside it",
  "command-env-missing": "the project's commands could not be run: the helper that prepares their environment is not installed beside the station",
  "audit-bronze": "the repository's readiness tier is Bronze",
  "no-test-command": "no test command is known for the build",
  "setup-failed": "the setup command for the ticket's checkout did not finish",
  "install-failed": "a package the plan declares could not be installed",
  "not-declared": "the package is not one the plan declares for this task",
  "no-package-manager": "no package manager could be found for the ticket's checkout",
  "package-manager-unclear": "more than one package manager fits the ticket's checkout",
  "no-dev-dependencies": "this package manager keeps no separate development dependencies",
  "dependencies-helper-missing": "the part of MACH that reads a plan's dependencies is not installed",
  // build station codes from 0.31.6 that had no words yet
  "checkout-not-set-up": "the ticket's checkout is not set up, so its tests cannot run yet",
  "lint-red": "the lint command does not pass",
  "format-red": "the format check would change files this ticket changed",
  "no-format-command": "no format command is set",
  "no-such-file": "the file named is not in the ticket's checkout",
  "not-a-file": "what was named is a folder, not a file",
  "outside-checkout": "the file named is not inside the ticket's checkout",
  "not-a-revision-task": "a task is changed this way only in a revision round",
  "task-started": "the task has already started",
  "text-empty": "the task's new text is empty",
  "unknown-requirement-id": "the text names a requirement the spec does not have",
  "command-missing": "the command is not installed",
  "plan-order": "tasks are done in plan order, and this was not the next one",
  "wrong-step": "the task was completed with the wrong step",
  "task-already-done": "the task is already done",
  "task-open": "the task is still open, so the repair goes in its own step",
  "lanes-not-done": "not every lane is done",
  "lanes-not-ready": "the tasks before the lanes are not done yet",
  "no-free-place": "no place is free for another builder",
  // merge station (mach merge)
  "merge-refused": "merging is not allowed yet: each reason is named",
  "landed-overlap": "what landed on main since approval touches the same ground",
  "main-moved": "main moved on since the ticket was tested",
  "main-moving": "main kept moving while the ticket was being merged",
  "revalidation-conflict": "main moved on since approval, and bringing the branch up to date conflicts",
  "sent-back": "with the latest main merged in the tests fail, so the ticket went back to the build station",
  "approval-void": "the approval no longer stands",
  "exception-expired": "a security exception expired",
  "merge-failed": "git could not merge the branch",
  "remote-unreachable": "the shared repository could not be reached",
  "no-shared-main": "the shared repository has no main branch to test against",
  // 0.32.0: a test failure outside the ticket's files, run once more by itself (log #33)
  "tests-outside-ticket": "tests outside this ticket's files failed twice, so it waits for a person to try the merge again; no round was used",
  "suspected-flaky": "tests outside this ticket's files failed, then passed when run again, so they are suspected flaky",
  "no-stopped-merge": "there is no stopped merge to try again or send back",
  // review station (mach review)
  "no-passing-verification": "there is no passing verification",
  "evidence-missing": "evidence the verification lists is missing",
  "votes-missing": "not every seat has voted",
  "scan-unanswered": "the security scan has items no one answered",
  "still-rejected": "the round would still be rejected",
  "not-awaiting-human": "the ticket is not waiting for a person's approval",
  // verify station (mach verify)
  "cannot-drive": "the app could not be driven here, for a reason outside the build",
  "verify-again": "a person set the verification aside, to verify again from the start",
  "incomplete-evidence": "the evidence is incomplete",
  "not-built": "nothing is recorded as built yet",
  "stale-evidence": "evidence is older than this verification run",
  "builder-evidence": "the builder's own test run is not evidence",
  "mock-as-evidence": "the design mock was given as evidence",
  "mock-changed": "the approved design mock is missing or changed",
  "no-screen-capture": "screenshots are required and no browser can start here, so a person decides",
  // 0.32.0: a check only the live platform can show (log #23)
  "proven-after-release": "a person marked checks that could not be proven here as proven after release",
  "not-unproven": "the ticket is not stopped for checks that could not be proven",
  "check-failed": "a failed check is never let through",
  "not-a-person": "it is a person's decision, and this ran inside a Factory execution",
  // more than one station
  "code-changed": "the code changed after it was built or verified",
  "uncommitted-changes": "the work has uncommitted changes",
  "cell-dirty": "the work has uncommitted changes",
  "wrong-stage": "the ticket is not at the stage this step needs",
  "not-started": "the station's work has not started",
  "already-started": "the station's work had already started",
  "no-cell": "the ticket has no workspace yet",
  "unknown-task": "the plan has no such task",
  // 0.51.0: the way back cleanup keeps for a merged ticket, and opening it again (cleanup reopen)
  "way-back-not-kept": "the way back to the ticket could not be kept, so nothing was removed",
  "ticket-abandoned": "the ticket was abandoned, so its work was not kept",
  "nothing-kept": "nothing of the ticket's work was kept when it was cleaned up",
  "kept-copy-unreadable": "the kept copy of the ticket's folder could not be read",
  "checkout-not-made": "the ticket's checkout could not be made again",
};

/**
 * A code that only repeats the verdict: the intent station records `refused` when a command stops
 * without a code of its own, so "Refused: refused" says nothing. Read as no reason.
 */
const VERDICT_ONLY = new Set(["refused", "refuse", "passed", "pass", "overridden", "override"]);

/** A recorded reason code in words, or null when none was recorded (or the code only repeats the verdict). */
export function gateReasonOf(code: string | null | undefined): { readonly words: string; readonly code: string; readonly known: boolean } | null {
  const c = code?.trim();
  if (!c || VERDICT_ONLY.has(c.toLowerCase())) return null;
  const words = GATE_REASON_WORDS[c] ?? STATION_OUTCOME_WORDS[c];
  // A code this table does not know: the shared table's words, else the code read as words (never raw).
  return words ? { words, code: c, known: true } : { words: reasonWords(c), code: c, known: false };
}

/** What a gate's panel says when a refusal or an override recorded no reason. */
export const NO_REASON_WORDS = "No reason was recorded";

/**
 * A gate's position in words (gateStateWords), with its recorded reason in plain words: "Refused: the
 * plan did not pass its check", "Refused: failed, with evidence", never "Refused: FAIL_WITH_EVIDENCE".
 * A code not in the table is shown as recorded. No reason (or one that only repeats the verdict)
 * leaves the verdict alone ("Refused"), never "Refused: refused".
 */
export function gatePositionWords(gate: Pick<GateState, "state" | "reasonCode"> & { readonly gate?: GateState["gate"] }): string {
  if (gate.state !== "overridden" && gate.state !== "failed") return gateStateWords(gate);
  const reason = gateReasonOf(gate.reasonCode);
  return gateStateWords({ ...gate, reasonCode: reason ? reason.words : null });
}

type Verdict = GateEvaluation["verdict"];
const VERDICT_WORDS: Readonly<Record<Verdict, string>> = { passed: "Passed", refused: "Refused", overridden: "Overridden" };

/** One evaluation of a gate, in words: "Refused for T2: the suite does not pass". */
export function evaluationWords(e: Pick<GateEvaluation, "verdict" | "reasonCode" | "subject">): string {
  const reason = gateReasonOf(e.reasonCode);
  return `${VERDICT_WORDS[e.verdict]}${e.subject ? ` for ${e.subject}` : ""}${reason ? `: ${reason.words}` : e.verdict === "passed" ? "" : `: ${NO_REASON_WORDS.toLowerCase()}`}`;
}

/** What a gate's Decision section says beyond its position (which the panel's header shows). */
export interface GateDecision {
  /** The recorded reason; `none` when a refusal or an override recorded none; null when there is nothing to say. */
  readonly reason: { readonly words: string; readonly code: string; readonly known: boolean } | "none" | null;
  /** The task, check or seat the evaluation names, when it names one. */
  readonly subject: string | null;
  /** The gate's own sentence, only where it adds to the position and the reason. */
  readonly detail: string | null;
  /** Every evaluation of a gate evaluated more than once, oldest first. */
  readonly evaluations: readonly Pick<GateEvaluation, "verdict" | "reasonCode" | "subject" | "at">[];
}

/**
 * The Decision section of a gate. `evaluation` is the latest lifecycle evaluation that set this gate
 * state (from the cell's gate log), or null when the gate was set otherwise (a review's tally, a
 * person, the simulation). A gate set by an evaluation is described by its verdict and reason: its
 * sentence ("Refused: plan-invalid.") only repeats them, so it is left out. "No reason was recorded"
 * is said only of a refusal or an override an evaluation recorded without a reason.
 */
export function gateDecisionOf(gate: Pick<GateState, "state" | "reasonCode" | "detail" | "recorded" | "gate">, evaluation: Pick<GateEvaluation, "verdict" | "reasonCode" | "subject" | "at"> | null): GateDecision {
  const evaluations = gate.recorded?.evaluations ?? [];
  const last = evaluations.length ? evaluations[evaluations.length - 1]! : evaluation;
  // A gate that passed after an earlier refusal (a task refused, then the build went on to green): the
  // refusal is history, never the reason or the subject of a pass.
  const latest = last && gate.state === "passed" && last.verdict !== "passed" ? null : last;
  const fromRecord = latest !== null;
  const stopped = gate.state === "failed" || gate.state === "overridden";
  // The latest evaluation's own code: a gate state keeps an earlier code when a later record has none.
  const coded = gateReasonOf(latest ? latest.reasonCode : stopped ? gate.reasonCode : null);
  // A pass says a reason only when MACH's table knows it ("main moved on since approval"): a code a
  // pass carries that the table does not know ("suite-green") only repeats the pass.
  const found = coded && (stopped || coded.known) ? coded : null;
  const reason = found ?? (fromRecord && stopped ? "none" : null);
  const detail = gate.recorded || (fromRecord && (stopped || found)) ? null : gate.detail.trim() || null;
  return { reason, subject: latest?.subject ?? null, detail, evaluations: evaluations.length > 1 ? evaluations : [] };
}
