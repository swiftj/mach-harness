package doctor

import (
	"fmt"
	"strings"
)

// What a person can type after /mach, grouped by what it is for: the one list `/mach help` prints. Claude Code's menu
// lists /mach once and shows nothing of what follows it, so this is that list, in plain words. A command added to the
// run skill is added here in the same change. 0.38.1: run/scripts/commands.py.

// HelpCommand is one line of the list.
type HelpCommand struct {
	Command string `json:"command"`
	Does    string `json:"does"`
}

// HelpGroup is commands for one purpose.
type HelpGroup struct {
	Title    string        `json:"title"`
	Commands []HelpCommand `json:"commands"`
}

func c(command, does string) HelpCommand { return HelpCommand{command, does} }

// HelpGroups are the groups, in the order they are shown.
var HelpGroups = []HelpGroup{
	{"Tickets", []HelpCommand{
		c("/mach", "Where every open ticket stands, and what waits for you."),
		c("/mach <ticket>", "Carry one ticket on from where it is, stopping where a person is needed."),
		c("/mach <ticket> <ticket>...", "Several tickets: which may run at once, which wait and why, then start them."),
		c(`/mach new "<idea>"`, "Start a new ticket from an idea, with the interview."),
		c("/mach explain <ticket>", "Why a ticket failed, was sent back or is waiting."),
		c("/mach tickets", "List the tickets."),
	}},
	{"Decisions for you to make", []HelpCommand{
		c("/mach decide [<ticket>]", "Each ticket waiting on a person, with the choices it has and the one MACH recommends."),
		c("/mach answers <ticket>", "Answer a spec's open questions."),
		c("/mach approve <ticket>", "Approve a change the reviewers passed to a person."),
		c(`/mach send-back <ticket> "<why>"`, "Send a change back to the builder with your reason."),
		c("/mach merge <ticket>", "Merge an approved ticket."),
		c(`/mach replan <ticket> "<why>"`, "Set the plan aside and plan again."),
		c(`/mach park <ticket> "<why>"`, "Not now: the ticket is kept exactly as it is and the Factory moves on to other work."),
		c("/mach unpark <ticket>", "Put a parked ticket back where it was. Naming it (/mach <ticket>) does the same."),
	}},
	{"Product Studio and slices", []HelpCommand{
		c("/mach studio", "Open Product Studio in your browser."),
		c("/mach pull", "Take in every slice marked ready and hand the next batch to the Factory."),
		c("/mach product", "The slices marked ready and the plan for them (intake, plan, dispatch)."),
		c("/mach current [<epic>]", "How each epic works today, from the shipped slices."),
	}},
	{"The Factory on this machine", []HelpCommand{
		c("/mach factory", "Whether the Factory is running here, and start, pause, resume, stop or disable it."),
		c("/mach stop | pause | resume", "The same as factory stop, pause and resume."),
		c("/mach floor", "Open the Factory Floor in your browser."),
		c("/mach notify", "Be told when a ticket waits for you (status, set, banner, test, off)."),
	}},
	{"Decisions and policies the project keeps", []HelpCommand{
		c("/mach adr", "List the architecture decisions (ADRs)."),
		c(`/mach adr new "<decision>"`, "Write a new ADR as proposed, with a short interview."),
		c("/mach adr baseline", "Draft the basic decisions every project needs, from what the repository already does."),
		c("/mach adr accept <ADR>...", "Accept proposed ADRs you have read."),
		c("/mach adr overview", "The architecture overview."),
		c("/mach policy list", "List the policy packs."),
		c(`/mach policy accept <ticket> <POL-id> "<words>"`, "A policy's owner accepts a concern a spec raised."),
	}},
	{"Checking the project and MACH", []HelpCommand{
		c("/mach doctor", "Check this machine and the project, with what to do about each problem."),
		c("/mach audit", "Measure whether the repository is ready for agents."),
		c("/mach --dry-run", "Show what would happen and start nothing."),
		c("/mach report", "Write up an error inside MACH itself as an issue for MACH's repository."),
	}},
	{"Releases and measures", []HelpCommand{
		c("/mach release", "Whether the integrated work is ready to release, checked at one commit."),
		c("/mach eval", "Past tickets replayed when the Factory's rules or models change."),
		c("/mach bands", "Each Factory measure against its control band."),
		c("/mach requests monitor", "Take in issues filed by a monitoring system."),
	}},
}

// OtherSkills are MACH's other commands, shown after the groups when the whole list is shown.
var OtherSkills = []HelpCommand{
	c("/mach-idea", "Shape an idea before it is a ticket."),
	c("/mach-studio", "Product Studio, in the conversation."),
	c("/mach-intent", "The interview that writes a ticket's spec."),
	c("/mach-<station>", "One station by itself: audit, build, verify, review, merge or cleanup."),
	c("/mach-observe", "The Factory's own scorecard."),
	c("/mach-ticket", "Tickets and their tracker."),
}

// HelpClosing ends the list.
const HelpClosing = `Ask in plain words at any time, such as "what is waiting for me?"; you do not need to remember a command.`

// Help is the answer of `mach help`: as JSON the whole list, as words the groups a topic keeps.
type Help struct {
	Groups      []HelpGroup   `json:"groups"`
	OtherSkills []HelpCommand `json:"other_skills"`
	Closing     string        `json:"closing"`
	topic       string
}

// NewHelp is the list, with the topic the words keep ("" for all).
func NewHelp(topic string) Help {
	return Help{Groups: HelpGroups, OtherSkills: OtherSkills, Closing: HelpClosing, topic: topic}
}

// Words is the list a person reads. The topic keeps the groups whose title or commands hold that word; a word that
// keeps none shows them all.
func (h Help) Words() string {
	word := strings.ToLower(strings.TrimSpace(h.topic))
	var groups []HelpGroup
	for _, g := range h.Groups {
		keep := word == "" || strings.Contains(strings.ToLower(g.Title), word)
		for _, cmd := range g.Commands {
			keep = keep || strings.Contains(strings.ToLower(cmd.Command), word)
		}
		if keep {
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		groups = h.Groups
	}
	width := 0
	for _, g := range groups {
		for _, cmd := range g.Commands {
			width = max(width, len(cmd.Command))
		}
	}
	var b strings.Builder
	b.WriteString("What you can type after /mach\n\n")
	for _, g := range groups {
		b.WriteString(g.Title + "\n")
		for _, cmd := range g.Commands {
			fmt.Fprintf(&b, "  %-*s  %s\n", width, cmd.Command, cmd.Does)
		}
		b.WriteString("\n")
	}
	if len(groups) == len(h.Groups) {
		b.WriteString("Other MACH commands\n")
		other := 0
		for _, cmd := range h.OtherSkills {
			other = max(other, len(cmd.Command))
		}
		for _, cmd := range h.OtherSkills {
			fmt.Fprintf(&b, "  %-*s  %s\n", other, cmd.Command, cmd.Does)
		}
		b.WriteString("\n")
	}
	b.WriteString(h.Closing)
	return b.String()
}
