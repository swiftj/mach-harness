package belt

import (
	"fmt"
	"strings"
)

// What a person can type after /mach, grouped by what it is for: the one list `/mach help` prints. Claude Code's menu
// lists /mach once and shows nothing of what follows it, so this is that list, in plain words. A command added to the run
// skill is added here in the same change. 0.38.1: skills/run/scripts/commands.py.

// Command is one thing a person can type, and what it does.
type Command struct {
	Command string `json:"command"`
	Does    string `json:"does"`
}

// Group is commands for one purpose.
type Group struct {
	Title    string    `json:"title"`
	Commands []Command `json:"commands"`
}

// Groups is the whole list, in the order it is shown.
var Groups = []Group{
	{"Tickets", []Command{
		{"/mach", "Where every open ticket stands, and what waits for you."},
		{"/mach <ticket>", "Carry one ticket on from where it is, stopping where a person is needed."},
		{"/mach <ticket> <ticket>...", "Several tickets: which may run at once, which wait and why, then start them."},
		{"/mach new \"<idea>\"", "Start a new ticket from an idea, with the interview."},
		{"/mach explain <ticket>", "Why a ticket failed, was sent back or is waiting."},
		{"/mach tickets", "List the tickets."},
	}},
	{"Decisions for you to make", []Command{
		{"/mach decide [<ticket>]", "Each ticket waiting on a person, with the choices it has and the one MACH recommends."},
		{"/mach answers <ticket>", "Answer a spec's open questions."},
		{"/mach approve <ticket>", "Approve a change the reviewers passed to a person."},
		{"/mach send-back <ticket> \"<why>\"", "Send a change back to the builder with your reason."},
		{"/mach merge <ticket>", "Merge an approved ticket."},
		{"/mach replan <ticket> \"<why>\"", "Set the plan aside and plan again."},
		{"/mach park <ticket> \"<why>\"", "Not now: the ticket is kept exactly as it is and the Factory moves on to other work."},
		{"/mach unpark <ticket>", "Put a parked ticket back where it was. Naming it (/mach <ticket>) does the same."},
	}},
	{"Product Studio and slices", []Command{
		{"/mach studio", "Open Product Studio in your browser."},
		{"/mach pull", "Take in every slice marked ready and hand the next batch to the Factory."},
		{"/mach progress", "Every epic's slices, here and on other machines: who has each, its stage, what is stale."},
		{"/mach product", "The slices marked ready and the plan for them (intake, plan, dispatch)."},
		{"/mach current [<epic>]", "How each epic works today, from the shipped slices."},
	}},
	{"The Factory on this machine", []Command{
		{"/mach factory", "Whether the Factory is running here, and start, pause, resume, stop or disable it."},
		{"/mach stop | pause | resume", "The same as factory stop, pause and resume."},
		{"/mach floor", "Open the Factory Floor in your browser."},
		{"/mach notify", "Be told when a ticket waits for you (status, set, banner, test, off)."},
	}},
	{"Decisions and policies the project keeps", []Command{
		{"/mach adr", "List the architecture decisions (ADRs)."},
		{"/mach adr new \"<decision>\"", "Write a new ADR as proposed, with a short interview."},
		{"/mach adr baseline", "Draft the basic decisions every project needs, from what the repository already does."},
		{"/mach adr accept <ADR>...", "Accept proposed ADRs you have read."},
		{"/mach adr overview", "The architecture overview."},
		{"/mach policy list", "List the policy packs."},
		{"/mach policy accept <ticket> <POL-id> \"<words>\"", "A policy's owner accepts a concern a spec raised."},
	}},
	{"Checking the project and MACH", []Command{
		{"/mach doctor", "Check this machine and the project, with what to do about each problem."},
		{"/mach audit", "Measure whether the repository is ready for agents."},
		{"/mach --dry-run", "Show what would happen and start nothing."},
		{"/mach report", "Write up an error inside MACH itself as an issue for MACH's repository."},
	}},
	{"Releases and measures", []Command{
		{"/mach release", "Whether the integrated work is ready to release, checked at one commit."},
		{"/mach eval", "Past tickets replayed when the Factory's rules or models change."},
		{"/mach bands", "Each Factory measure against its control band."},
		{"/mach requests monitor", "Take in issues filed by a monitoring system."},
	}},
}

// OtherSkills are the stations' own skills.
var OtherSkills = []Command{
	{"/mach-idea", "Shape an idea before it is a ticket."},
	{"/mach-studio", "Product Studio, in the conversation."},
	{"/mach-intent", "The interview that writes a ticket's spec."},
	{"/mach-<station>", "One station by itself: audit, build, verify, review, merge or cleanup."},
	{"/mach-observe", "The Factory's own scorecard."},
	{"/mach-ticket", "Tickets and their tracker."},
}

// Closing is the list's last line.
const Closing = "Ask in plain words at any time, such as \"what is waiting for me?\"; you do not need to remember a command."

// HelpList is the list, as data and as words. Topic keeps the groups whose title or commands hold that word; a word
// nothing holds shows the whole list.
type HelpList struct {
	Groups      []Group   `json:"groups"`
	OtherSkills []Command `json:"other_skills"`
	Closing     string    `json:"closing"`
	topic       string
}

// NewHelp is the list, with the word its words narrow to ("" for all).
func NewHelp(topic string) *HelpList {
	return &HelpList{Groups: Groups, OtherSkills: OtherSkills, Closing: Closing, topic: topic}
}

// Words is the list a person reads.
func (h *HelpList) Words() string {
	word := strings.ToLower(strings.TrimSpace(h.topic))
	var groups []Group
	for _, g := range h.Groups {
		keep := word == "" || strings.Contains(strings.ToLower(g.Title), word)
		for _, c := range g.Commands {
			keep = keep || strings.Contains(strings.ToLower(c.Command), word)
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
		for _, c := range g.Commands {
			width = max(width, len(c.Command))
		}
	}
	lines := []string{"What you can type after /mach", ""}
	for _, g := range groups {
		lines = append(lines, g.Title)
		for _, c := range g.Commands {
			lines = append(lines, fmt.Sprintf("  %-*s  %s", width, c.Command, c.Does))
		}
		lines = append(lines, "")
	}
	if len(groups) == len(h.Groups) {
		lines = append(lines, "Other MACH commands")
		other := 0
		for _, c := range h.OtherSkills {
			other = max(other, len(c.Command))
		}
		for _, c := range h.OtherSkills {
			lines = append(lines, fmt.Sprintf("  %-*s  %s", other, c.Command, c.Does))
		}
		lines = append(lines, "")
	}
	return strings.Join(append(lines, h.Closing), "\n")
}
