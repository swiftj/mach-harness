#!/usr/bin/env python3
"""What a person can type after `/mach`, grouped by what it is for: the one list `/mach help` prints.

Claude Code's menu lists `/mach` once and shows nothing of what follows it, so a person cannot see the commands by typing
`/mach ` and a space. This is that list, in plain words, kept beside the script that carries the commands out. A command
added to the run skill is added here in the same change (tests/test_mach_help.py checks each one against the skill).

Standard library only.
"""

from typing import Any, Dict, List, Optional

GROUPS: List[Dict[str, Any]] = [
    {"title": "Tickets", "commands": [
        ("/mach", "Where every open ticket stands, and what waits for you."),
        ("/mach <ticket>", "Carry one ticket on from where it is, stopping where a person is needed."),
        ("/mach <ticket> <ticket>...", "Several tickets: which may run at once, which wait and why, then start them."),
        ("/mach new \"<idea>\"", "Start a new ticket from an idea, with the interview."),
        ("/mach explain <ticket>", "Why a ticket failed, was sent back or is waiting."),
        ("/mach tickets", "List the tickets."),
    ]},
    {"title": "Decisions for you to make", "commands": [
        ("/mach decide [<ticket>]", "Each ticket waiting on a person, with the choices it has and the one MACH recommends."),
        ("/mach answers <ticket>", "Answer a spec's open questions."),
        ("/mach approve <ticket>", "Approve a change the reviewers passed to a person."),
        ("/mach send-back <ticket> \"<why>\"", "Send a change back to the builder with your reason."),
        ("/mach merge <ticket>", "Merge an approved ticket."),
        ("/mach replan <ticket> \"<why>\"", "Set the plan aside and plan again."),
        ("/mach park <ticket> \"<why>\"", "Not now: the ticket is kept exactly as it is and the Factory moves on to other work."),
        ("/mach unpark <ticket>", "Put a parked ticket back where it was. Naming it (/mach <ticket>) does the same."),
    ]},
    {"title": "Product Studio and slices", "commands": [
        ("/mach studio", "Open Product Studio in your browser."),
        ("/mach pull", "Take in every slice marked ready and hand the next batch to the Factory."),
        ("/mach product", "The slices marked ready and the plan for them (intake, plan, dispatch)."),
        ("/mach current [<epic>]", "How each epic works today, from the shipped slices."),
    ]},
    {"title": "The Factory on this machine", "commands": [
        ("/mach factory", "Whether the Factory is running here, and start, pause, resume, stop or disable it."),
        ("/mach stop | pause | resume", "The same as factory stop, pause and resume."),
        ("/mach floor", "Open the Factory Floor in your browser."),
        ("/mach notify", "Be told when a ticket waits for you (status, set, banner, test, off)."),
    ]},
    {"title": "Decisions and policies the project keeps", "commands": [
        ("/mach adr", "List the architecture decisions (ADRs)."),
        ("/mach adr new \"<decision>\"", "Write a new ADR as proposed, with a short interview."),
        ("/mach adr baseline", "Draft the basic decisions every project needs, from what the repository already does."),
        ("/mach adr accept <ADR>...", "Accept proposed ADRs you have read."),
        ("/mach adr overview", "The architecture overview."),
        ("/mach policy list", "List the policy packs."),
        ("/mach policy accept <ticket> <POL-id> \"<words>\"", "A policy's owner accepts a concern a spec raised."),
    ]},
    {"title": "Checking the project and MACH", "commands": [
        ("/mach doctor", "Check this machine and the project, with what to do about each problem."),
        ("/mach audit", "Measure whether the repository is ready for agents."),
        ("/mach --dry-run", "Show what would happen and start nothing."),
        ("/mach report", "Write up an error inside MACH itself as an issue for MACH's repository."),
    ]},
    {"title": "Releases and measures", "commands": [
        ("/mach release", "Whether the integrated work is ready to release, checked at one commit."),
        ("/mach eval", "Past tickets replayed when the Factory's rules or models change."),
        ("/mach bands", "Each Factory measure against its control band."),
        ("/mach requests monitor", "Take in issues filed by a monitoring system."),
    ]},
]

OTHER_SKILLS = [
    ("/mach-idea", "Shape an idea before it is a ticket."),
    ("/mach-studio", "Product Studio, in the conversation."),
    ("/mach-intent", "The interview that writes a ticket's spec."),
    ("/mach-<station>", "One station by itself: audit, build, verify, review, merge or cleanup."),
    ("/mach-observe", "The Factory's own scorecard."),
    ("/mach-ticket", "Tickets and their tracker."),
]

CLOSING = "Ask in plain words at any time, such as \"what is waiting for me?\"; you do not need to remember a command."


def as_text(topic: Optional[str] = None) -> str:
    """The list a person reads. `topic` keeps the groups whose title or commands hold that word."""
    word = (topic or "").strip().lower()
    groups = [group for group in GROUPS
              if not word or word in group["title"].lower() or any(word in command.lower() for command, _ in group["commands"])]
    if not groups:
        groups = GROUPS
    width = max(len(command) for group in groups for command, _ in group["commands"])
    lines = ["What you can type after /mach", ""]
    for group in groups:
        lines.append(group["title"])
        lines += [f"  {command.ljust(width)}  {what}" for command, what in group["commands"]]
        lines.append("")
    if len(groups) == len(GROUPS):
        lines.append("Other MACH commands")
        other = max(len(command) for command, _ in OTHER_SKILLS)
        lines += [f"  {command.ljust(other)}  {what}" for command, what in OTHER_SKILLS]
        lines.append("")
    lines.append(CLOSING)
    return "\n".join(lines)


def as_data() -> Dict[str, Any]:
    return {"groups": [{"title": group["title"], "commands": [{"command": command, "does": what} for command, what in group["commands"]]} for group in GROUPS],
            "other_skills": [{"command": command, "does": what} for command, what in OTHER_SKILLS], "closing": CLOSING}
