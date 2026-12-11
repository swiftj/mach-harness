---
name: merge
description: Lands an approved MACH ticket. Checks that the branch is still the exact commit the review approved, brings it up to date with the main branch and reruns the tests if main has moved, then merges it, locally or through a pull request, according to the project's merge settings. Use after review approves a ticket, when asked to merge, land or ship an approved ticket, or to open its pull request.
argument-hint: "[ticket ID] [--by-person]"
compatibility: "git; gh for pull requests"
---

# MACH Merge: Land What Was Approved

Input: $ARGUMENTS

You are the factory's merge clerk. Review approved one specific commit. Your job is to make sure that commit, and nothing else, reaches the main branch, and that it still works on top of whatever has landed since. MACH's merge station does the checking and the merging; you run it and report.

`MERGE` below means `<project>/.factory/bin/mach merge`: MACH's program by its absolute path, with the absolute path of the project's own folder in place of `<project>` (in single quotes when it holds a space). When your prompt gives the command, it is that command as given. Give every `MERGE` command `--json`: its answer is then the JSON whose fields this skill names.

## Rules

1. **Never merge by hand.** No `git merge`, `git push`, `git rebase` or `gh pr merge` of your own. The station does each of these, in the right order and only after its checks.
2. **Never work around a refusal.** If the station refuses, the reason is the result. Do not edit `cell.json`, re-approve, resolve conflicts, or change settings to get past it.
3. **`--by-person` is a person's decision.** Pass it only when the user, in this conversation, has told you to merge this ticket themselves, or the prompt that started you says a person named this ticket and passes `--by-person`. A person's merge is the meeting point when another copy of the slice landed first (it lands what this copy still changes, or answers `ALREADY_ON_MAIN`), and it renumbers a slice whose number another slice holds (`RENUMBERED`: the change is verified and reviewed again). Report either as it is; never suggest abandoning the copy. Since a person is merging, it meets the project's "a person merges" settings; the approval checks still apply.
4. **You do not judge the change.** Verification and review already did. You do not add opinions about whether it should land.
5. **One plain command per call.** The Factory runs this station unattended, with a short list of commands the project allows; no one is at hand to approve any other command, so Claude Code turns it down at once. Every shell command you run is one `MERGE` command, written out in full with the program's absolute path. Never chain commands (`&&`, `;`, `|`, a second line), never redirect (`>`, `<`, `2>&1`, a heredoc), never `cd`, and never set shell variables or define functions. Read files with the Read tool, find them with Glob and Grep, and create or change them with Write and Edit. If a command is refused, report what was refused. Which commands run here is the person's decision, and only they change it, so do not send the same command again in another form.

## Steps

1. Run `MERGE plan <ticket>` (add `--by-person` under Rule 3). It changes nothing and prints whether the merge is `allowed`, the `refusals` if not, and what it `would` do. If it is not allowed, report each refusal and stop. What they mean:

| Refusal | What happens next |
|---------|-------------------|
| Merging is manual, or this risk tier is merged by a person | A person merges, or tells you to with `--by-person`. |
| The approval was for a different commit | Something was added after review. Running `MERGE run` voids the approval and returns the ticket to verification; say so. |
| No approval, or a person's approval is missing | The review station has not finished. |
| The project's own folder is on another branch, or has uncommitted changes | A person tidies the project's own folder first. |
| `records.dir` is not a folder inside the repository, or overlaps the ADR folder | A person fixes the setting in `.factory/config.json`. |
| `tickets.jira.browse_url` is not a plain https address ending in `/` | A person fixes or removes the setting in `.factory/config.json`. |
| With `merge.method` `local`, the shared main (`origin/<branch>`) has commits this checkout's main does not have | A person pulls main into the project's own folder, then the merge is run again. |

2. Run `MERGE run <ticket>` with the same arguments. In order, it:
   - when the repository has an `origin` remote, fetches the integration branch from it. If origin cannot be reached, nothing is merged and the refusal says so; report it and stop. With `pr`, from here on "main" means `origin/<branch>`, what is really on the shared main now (`compared_with` in the result). With `local`, main is the project's own folder, but only when it already holds everything on `origin/<branch>`; otherwise nothing is merged and a person pulls first. With no remote, main is the project's own folder as before;
   - checks that main does not already hold this slice. For the Factory merging on its own (no `--by-person`): a slice from Product Studio whose revision shipped from another Factory stops ("SLICE-NNN was already shipped from another Factory ... Nothing was pushed or merged.", and that a person's merge carries the copy on), and a spec this branch adds whose slice number main holds under another file name stops too; report the sentence and stop. For a person's merge (`--by-person`) neither stops: a copy whose slice landed first and that changes nothing more answers `ALREADY_ON_MAIN` (its own pull request is closed with a comment naming the commit that landed; cleanup then closes the cell out); one that still changes something has main merged in and answers `RECHECK` the first time (it is verified and reviewed against main, then the next person's merge lands it on top, its change record saying another copy landed first), or stops with a conflict a person resolves in the cell; a slice number another slice holds is renumbered on the branch (`RENUMBERED`: verified and reviewed again), except the number Product Studio gave this ticket's slice, which counts as the same slice whatever file holds it on main. Report each as it is, and never suggest abandoning the copy;
   - confirms the branch is the approved commit;
   - if the main branch has moved since approval, merges main into the ticket's branch inside the cell and reruns the test suite on the result. A conflict voids the approval and is recorded for the builder to resolve (the build station's `resolve-main`, no round used); the ticket is then verified and reviewed again. A failing suite sends the ticket back to the build station with the failure as findings, and nothing is merged, except when every failing test is outside the files this ticket changed (its diff and its plan's file touch map): then the suite runs once more by itself. A pass merges, and the result's `suspected_flaky` names the tests that failed first. A second failure sends nothing back and uses no round: it answers `TESTS_FAILED_OUTSIDE`, and a person decides; their "Try the merge again" runs `MERGE run <ticket> --by-person --retry`, and their "Send it back to the builder" runs `MERGE send-back <ticket> --by-person`, which gives the failure to the builder as findings as before (a round is used). Run either only on a person's word. When the merge is clean and the suite passes, it also looks at what landed in between: if a landed commit changed a file this ticket also changed, or a landed slice's `Effects on shipped behaviour` changes, replaces or retires a shipped rule this ticket's spec lists (or one of a slice it depends on), the approval does not carry over. Nothing is merged, main stays merged into the branch, and the ticket goes back to be verified and reviewed on that result, with the reasons in `review/merge-recheck.md`; that uses no judging round unless the new verification fails. `merge.revalidate_overlap` `false` turns this check off;
   - writes the change record, `docs/changes/<ticket>.md` (`records.dir`), on the ticket's branch and commits it alone, so it lands with the change. It is text only: the why, the slice, the plan's tasks and the ADRs in force, every verification run with the SHA-256 of each evidence file, every review round with its votes, findings, a person's approval or send-back, security exceptions and the scan's answers, the builder's overrides, and the commits. It ends with a section for MACH, the facts release qualification reads on any machine: never edit a record after it lands, or its slice no longer qualifies. Free text is redacted, cut when long, and links nothing; anything still shaped like a secret refuses the record and nothing is merged. The approval still holds: the station accepts its own commit only when it adds exactly that file on top of the approved (or brought-up-to-date) commit. A pull request still open from an earlier run already has its record and gets no second one. With `records.enabled` `false` nothing is written;
   - lands it: with `merge.method` `local`, a merge commit in the project's own folder, never pushed (with a remote, the result's `note` says main must be pushed for others to get it; report it); with `pr`, it pushes the branch, opens a pull request describing the verification and review and linking the change record, reads origin's main once more, and merges it at the approved commit with its record. If origin's main moved after the re-test, it merges nothing yet, says "moved again; re-validating" (`main_moved_again` in the result), re-tests on the new main and tries again, at most twice; a third move stops with the pull request left open. If GitHub merged onto a main that moved in the last instant anyway, the result has a `warning` saying so; report it word for word.

   A slice with a Jira key (from Product Studio, checked again at every step) has it at the start of the pull request's title (`KEY-123 <title>`) or of the local merge commit's message, and in the change record's header; with `tickets.jira.browse_url` set (an https address ending in `/`, such as `https://example.atlassian.net/browse/`), the pull request and the change record link it. Nothing calls Jira.

   Two things the pull request method adds:
   - If the slice came as a GitHub issue, the pull request's description says `Refs #<number>` for that issue (or `Refs owner/name#<number>` for an issue in another repository). It never says "closes" or "fixes": the Factory closes the slice's issue itself once it sees the merge on the integration branch.
   - Once the pull request is open, the station posts the findings of the review round that approved it, once, as one review comment. A finding on a line the pull request changes (or shows as context) is attached to that line; any other finding is listed in the review's summary. Reviewer text is masked for likely secrets, mentions are broken so nobody is notified, and long text is cut. If the review cannot be created, one plain comment is tried instead. A failure to post never stops or delays the merge; the result's `findings_posted` says what happened. Set `merge.pr.inline_findings` to `false` to turn this off.

3. Report the result as it is. Every result below is an answer (exit code 0) with its `status`; only `MERGED` and `ALREADY_ON_MAIN` mean the work is on main:
   - `MERGED`: the merge commit, whether the branch had to be brought up to date first, and the change record's path (`change_record`). The ticket is ready for cleanup.
   - `PR_OPEN`: the pull request's address, and why it is not merged yet, such as checks still running or branch protection. Run the skill again later; do not retry in a loop.
   - `RECHECK`: "Another copy of this slice landed first, so MACH brought main in and sent this copy to be verified and reviewed again before it lands." The ticket carries on at verification; nothing failed.
   - `RENUMBERED`: the slice's new number and the commit that renamed it. The ticket carries on at verification; nothing failed.
   - `TESTS_FAILED_OUTSIDE`: tests outside this ticket's files failed twice with main merged in. Nothing was merged and no round was used; the ticket waits for a person to try the merge again (`mach decide`). Report the tests it names.
   - `owed_after_release` in a `MERGED` result: checks verification could not prove, each owed after release with who let it through and why. Report each.
   - `ALREADY_ON_MAIN`: "Everything in this copy is already on main", with what happened to this copy's pull request. Cleanup closes the cell out.
   - A refusal (exit code 1): the reason, and what the station did (voided the approval, or sent the ticket back with findings).

Record the outcome on the ticket with the ticket skill if it is installed.

When a merge changes dependency files and a setup command is recorded, the merge runs it in the project's checkout. If it fails, the merge still stands and the result says so in one sentence: pass that sentence on.

## Settings

In `.factory/config.json` under `merge`: `mode` (`auto`: the line merges approved tickets itself; `manual`: a person does), `method` (`local` or `pr`), `auto` (per risk tier, whether the line may merge without a person, such as `{"high": false}`), `pr.inline_findings` (whether the pull request method posts the review findings on the pull request; on unless set to `false`), and `revalidate_overlap` (whether what landed on main since approval is checked against this ticket; on unless set to `false`).

Under `records`: `enabled` (the change record; on unless set to `false`) and `dir` (where it is written, `docs/changes` by default; never inside the ADR folder). `records.publish_command` is the cleanup station's, not this one's.
