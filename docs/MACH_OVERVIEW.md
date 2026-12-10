# MACH in one page

MACH (Multi-Agent Construction Harness) is a software factory that runs in Claude Code. A product manager describes what is wanted. The factory turns each piece into a checked specification, builds it test-first in its own workspace, proves it works with captured evidence, has it reviewed by a panel of independent agents, and merges it.

## What it does

Work moves along a line of stations. Each station is run by its own agent with a fresh context, and each hands the next one artifacts that MACH has checked, not a claim that the work is done.

| Station | What happens |
|---|---|
| Groom | An interview, one question at a time, becomes a slice specification with requirements, a complete decision table and scenarios. Contracts and a test-first plan follow. |
| Build | Tests are written first, then the code, on the ticket's own branch in its own Git worktree. Nothing touches `main` until the merge. |
| Verify | The change is driven as a user would drive it, and the evidence is captured. |
| Review | Independent reviewers judge the change against the project's `REVIEW.md`, and MACH tallies their findings. |
| Merge and clean up | The approved branch lands, the workspace is removed, and a record of the change is kept. |

One command, `/mach`, carries a ticket as far as it can go and stops only where a person is needed: a product question, an approval for a high-risk change, a decision about scope. Several tickets can run at once, and the Factory can keep working in the background.

Two local pages show the work. **Product Studio** is where a product manager shapes ideas into epics and slices and marks them ready. The **Factory Floor** shows every ticket at its station, why it is waiting, and where the time went. `/mach progress` reports where every epic stands across a team.

## Who it is for

- **Product managers** who want to describe a product and get working, proven software back, without using Git, reading code or answering technical questions.
- **Engineers** who run the line: they install MACH, take approved work in, approve high-risk changes, and no longer write the spec, the tests or the code by hand.
- **Teams** already working in Claude Code who want agents to do whole pieces of work, with a record of how each one was specified, built, checked and approved.

## Why it is worth using

- **Rules decide, not the agents.** A station cannot pass work on by saying it is finished. MACH's program checks the specification, the tests, the evidence and the review tally before the ticket moves.
- **Proof comes with the code.** Every merged change has its specification, its tests written before the code, captured evidence that it works, and its reviewers' findings.
- **A person has the last word where it matters.** High-risk changes, security exceptions and scope are a person's decision, and MACH records each one. Everything else runs without waiting.
- **Work is isolated.** Each ticket has its own worktree and branch, so parallel tickets do not collide and a failed ticket leaves `main` untouched.
- **It fits the project it is put in.** MACH is one program installed for you alone. It writes to no file your project commits, so a teammate who does not use it sees nothing.
- **It improves with use.** The factory measures its finished tickets and proposes changes to its own rules, which go through the same line.

## Getting started

You need Claude Code and `git` 2.36 or later, on a Mac with Apple silicon. From your project's root:

```bash
curl -fsSL https://raw.githubusercontent.com/swiftj/mach-harness/main/install.sh | sh
```

Restart Claude Code, then type `/mach doctor` to check the setup. The [README](../README.md) has the full guide, and [`BLUEPRINT.md`](BLUEPRINT.md) describes every station in detail.
