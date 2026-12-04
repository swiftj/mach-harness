package observe

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/issues"
	"mach/internal/refusal"
	"mach/internal/store"
)

func filedPath(project string) string { return filepath.Join(folder(project), "filed.json") }

// Ticketed is what file-ticket did.
type Ticketed struct {
	Status    string      `json:"status"` // FILED, ALREADY_FILED or NOTHING_TO_FILE
	Report    string      `json:"report"`
	TicketID  string      `json:"ticket_id,omitzero"`
	Label     *string     `json:"label,omitzero"`
	Changes   int         `json:"changes,omitzero"`
	Targets   []string    `json:"targets,omitzero"`
	Note      string      `json:"note,omitzero"`
	Next      string      `json:"next,omitzero"`
	SlowTests *SlowTicket `json:"slow_tests,omitzero"`
}

// SlowTicket is the ticket filed for a report's slow-tests proposals.
type SlowTicket struct {
	TicketID string   `json:"ticket_id"`
	Files    []string `json:"files"`
	Note     string   `json:"note,omitzero"`
	Next     string   `json:"next"`
}

func (t *Ticketed) Words() string {
	switch t.Status {
	case "NOTHING_TO_FILE":
		return "The report proposes no changes; nothing was filed."
	case "ALREADY_FILED":
		return "This report's ticket is " + t.TicketID + "; it was filed before."
	}
	s := "Filed " + t.TicketID + "."
	if t.SlowTests != nil {
		s += " The slow tests are " + t.SlowTests.TicketID + "."
	}
	return s + "\n" + t.Next
}

// Creator files one ticket: title, body and labels. It is the tracker's Create.
type Creator func(title, body string, labels []string) (issues.Created, error)

// FileTicket files one factory-tuning ticket carrying every rule proposal of a filed report, and one more, without the
// label, for its slow-tests proposals. A report is never filed twice (filed.json). report "" is the latest.
func FileTicket(project, report string, create Creator) (*Ticketed, error) {
	dir := folder(project)
	if report == "" {
		paths, _ := filepath.Glob(filepath.Join(dir, "observation-*.md"))
		sort.SliceStable(paths, func(i, j int) bool { return modTime(paths[i]) < modTime(paths[j]) })
		if len(paths) > 0 {
			report = paths[len(paths)-1]
		}
	}
	data, err := os.ReadFile(report)
	if report == "" || err != nil {
		return nil, refusal.New("no-report", "There is no filed observation report.").
			Then("Run mach observe collect and mach observe report first.")
	}
	name := filepath.Base(report)
	var every []Proposal
	for _, s := range split(sections(strings.Split(string(data), "\n"))["proposed changes"], 3) {
		every = append(every, Proposal{s.title, TargetPath(fields(s.body)["target"]), strings.TrimSpace(strings.Join(s.body, "\n"))})
	}
	var rules, slow []Proposal
	for _, p := range every {
		switch {
		case IsSlowProposal(p.Title) && safePath(p.Target):
			slow = append(slow, p)
		case !IsSlowProposal(p.Title) && AllowedTarget(p.Target):
			rules = append(rules, p)
		}
	}
	filed := map[string]string{}
	if _, err := store.ReadOr(filedPath(project), &filed); err != nil {
		return nil, err
	}
	shown := relative(project, report)
	var out *Ticketed
	switch {
	case len(rules) == 0 && len(slow) == 0:
		return &Ticketed{Status: "NOTHING_TO_FILE", Report: report, Note: "The report proposes no changes."}, nil
	case len(rules) == 0:
	case filed[name] != "":
		out = &Ticketed{Status: "ALREADY_FILED", Report: report, TicketID: filed[name]}
	default:
		made, err := create(fmt.Sprintf("Tune the factory's rules (%s)", strings.TrimSuffix(name, ".md")), tuningBody(shown, rules), []string{TuningLabel})
		if err != nil {
			return nil, fmt.Errorf("filing the tuning ticket: %w", err)
		}
		filed[name] = made.TicketID
		if err := store.Write(filedPath(project), filed); err != nil {
			return nil, err
		}
		label := TuningLabel
		targets := map[string]bool{}
		for _, p := range rules {
			targets[p.Target] = true
		}
		out = &Ticketed{Status: "FILED", Report: report, TicketID: made.TicketID, Label: &label, Changes: len(rules), Targets: keys(targets),
			Note: made.Note,
			Next: "The ticket goes through the line like any other: groom it headless, build, verify, and review. A ticket labelled '" +
				TuningLabel + "' is decided by a unanimous review panel, with no person's approval, as long as it changes only the Factory's rule files."}
	}
	if len(slow) == 0 {
		return out, nil
	}
	if id := filed[name+slowTicketKey]; id != "" {
		if out == nil {
			return &Ticketed{Status: "ALREADY_FILED", Report: report, TicketID: id}, nil
		}
		return out, nil
	}
	made, err := create(fmt.Sprintf("Make slow tests cheaper (%s)", strings.TrimSuffix(name, ".md")), slowBody(shown, slow), nil)
	if err != nil {
		return nil, fmt.Errorf("filing the slow-tests ticket: %w", err)
	}
	filed[name+slowTicketKey] = made.TicketID
	if err := store.Write(filedPath(project), filed); err != nil {
		return nil, err
	}
	files := map[string]bool{}
	for _, p := range slow {
		files[p.Target] = true
	}
	st := &SlowTicket{TicketID: made.TicketID, Files: keys(files), Note: made.Note,
		Next: "This ticket changes the project's tests, so it goes through the line like any other work, with a person's approval as usual."}
	if out == nil {
		out = &Ticketed{Status: "FILED", Report: report, TicketID: made.TicketID, Changes: len(slow)}
	}
	out.SlowTests = st
	return out, nil
}

func tuningBody(report string, rules []Proposal) string {
	lines := []string{
		"Reported by: the MACH observe station, from " + report + ".",
		"",
		"Apply the rule changes below to the factory's own rule files. Each was proposed because the same problem recurred across " +
			"finished tickets; the evidence is under each change. This is a change to documents: the outcome is checked by reading " +
			"the files, with no user interface and no outside services.",
		"",
		"Rules for this ticket:",
		"- Change only the files named as targets below.",
		"- Add or sharpen rules only. Do not remove a rule, weaken a gate, lower a threshold, raise a limit, or edit any script or setting.",
		"- Do not switch off, narrow or change the security scan (the secrets gate, the scan in the review packet, or how the security seat answers it).",
		"- Use the exact text given under each change.",
		"",
		"## Changes",
		"",
	}
	for _, p := range rules {
		lines = append(lines, "### "+p.Title+"\n\n"+p.Body+"\n")
	}
	lines = append(lines, "## Acceptance criteria", "")
	for _, p := range rules {
		lines = append(lines, fmt.Sprintf("- [ ] `%s` contains the rule from \"%s\", worded exactly as given.", p.Target, p.Title))
	}
	lines = append(lines, "- [ ] No rule that was already in those files is removed or weakened.",
		"- [ ] No file other than the targets is changed, apart from this ticket's own spec and tests.")
	return strings.Join(lines, "\n")
}

func slowBody(report string, slow []Proposal) string {
	lines := []string{
		"Reported by: the MACH observe station, from " + report + ".",
		"",
		"Make the test files below cheaper to run. Each took a large share of a whole run of the test suite in several finished " +
			"tickets; the evidence is under each. Keep everything each test checks: share an expensive setup between tests, run a " +
			"slow command once rather than in every test, or narrow what a test scans to what it needs.",
		"",
		"Rules for this ticket:",
		"- Change only the test files named below and the helpers only they use.",
		"- Do not delete a test, skip it, or weaken what it checks.",
		"",
		"## Changes",
		"",
	}
	for _, p := range slow {
		lines = append(lines, "### "+p.Title+"\n\n"+p.Body+"\n")
	}
	lines = append(lines, "## Acceptance criteria", "")
	for _, p := range slow {
		lines = append(lines, fmt.Sprintf("- [ ] `%s` checks everything it checked before, and takes less of a whole run than the evidence shows.", p.Target))
	}
	lines = append(lines, "- [ ] The whole test suite passes.")
	return strings.Join(lines, "\n")
}

func relative(project, path string) string {
	if r, err := filepath.Rel(project, path); err == nil && !strings.HasPrefix(r, "..") {
		return filepath.ToSlash(r)
	}
	return path
}

func modTime(path string) int64 {
	if fi, err := os.Stat(path); err == nil {
		return fi.ModTime().UnixNano()
	}
	return 0
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
