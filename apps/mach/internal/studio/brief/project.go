package brief

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"mach/internal/work"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/tracker"
)

// Refusal codes of the brief side.
const (
	CodeProjectDefined = "edit-project"       // project init on a project already defined (0.38.1's hint edit_project)
	CodeEmpty          = "studio-empty-value" // an empty outcome, criterion or dependency
	CodeNoOutcome      = "no-outcome"
	CodeProjectID      = "project-id-invalid"
	CodeGitHubUnread   = "start-anyway" // project init while GitHub cannot be read, without --anyway (hint start_anyway)
	CodeJiraKey        = "jira-key-invalid"
)

// skillFile is a file of an installed MACH skill, where mach install puts it: .claude/skills/mach-<name> in the
// project. "" when it is not installed. 0.38.1: studio.py sibling, which found the skill beside its own.
func skillFile(c *cli.Call, name string, parts ...string) string {
	dir := filepath.Join(c.Project, ".claude", "skills", "mach-"+name)
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return filepath.Join(append([]string{dir}, parts...)...)
	}
	return ""
}

func cmdWhere(e *env) (any, error) {
	intent := func(parts ...string) string { return skillFile(e.c, "intent", parts...) }
	return Answer{
		"project":          e.m.Project,
		"workspace":        e.m.Draft,
		"specs_dir":        e.m.SpecsDir(),
		"interview_method": intent("references", "interview-method.md"),
		"slice_template":   intent("assets", "slice-template.md"),
		"spec_rules": []string{intent("references", "spec-structure.md"), intent("references", "ears-syntax.md"),
			intent("references", "acceptance-matrices.md")},
		"intent_template":   skillFile(e.c, "studio", "assets", "intent-template.md"),
		"is_git_repository": e.m.IsGitRepository(e.c),
	}, nil
}

func cmdValidate(e *env) (any, error) {
	if err := e.m.Prepare(e.c); err != nil {
		return nil, err
	}
	report := product.Validate(e.m.Draft)
	if e.o.Policy {
		p := product.ReadLocalPolicy(e.m.Project)
		report.LocalPolicy = &p
	}
	// The report is what was asked for, valid or not: an invalid memory is answered with valid false and every problem,
	// not refused. (0.38.1 printed the same report and ended with exit code 1.)
	return report, nil
}

func cleanList(values []string, what string) ([]string, error) {
	out := []string{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			return nil, refusal.Newf(CodeEmpty, "An empty %s was given.", what).Then("Give each one in words.")
		}
		out = append(out, v)
	}
	return out, nil
}

func (e *env) prepare() error { return e.m.Prepare(e.c) }

// ---- project ----

func cmdProjectInit(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	o := e.o
	if e.m.HasProject() {
		return nil, refusal.New(CodeProjectDefined, "This project is already defined.").
			Then(e.say("Change it with mach studio project set.", "Change it instead."))
	}
	if !o.Name.set || !o.Vision.set {
		return nil, cli.Usagef("project init takes --name, --vision and --outcome")
	}
	id := o.ID.v
	if !o.ID.set {
		id = product.ProjectIDFrom(o.Name.v) // MACH makes the ID from the name: a person is never asked for one
	}
	if !product.ProjectRE.MatchString(id) {
		return nil, refusal.Newf(CodeProjectID, "'%s' is not a usable project ID.", id).
			Then("Use lowercase letters, digits and hyphens, starting with a letter, such as campaign-platform.")
	}
	outcomes, err := cleanList(o.Outcomes, "outcome")
	if err != nil {
		return nil, err
	}
	if len(outcomes) == 0 {
		return nil, refusal.New(CodeNoOutcome, "A project needs at least one outcome.").Then(e.say("Give --outcome, once for each.", "Add an outcome."))
	}
	data := &product.Project{SchemaVersion: product.SchemaVersion, ProjectID: id, Name: strings.TrimSpace(o.Name.v), Revision: 1,
		Status: product.ProjectDraft, Vision: strings.TrimSpace(o.Vision.v), Outcomes: outcomes}
	// M20: one project per repository. The project already on GitHub is taken, never a second one started beside it.
	read := &ProjectRead{}
	if tracker.RemoteOnGitHub(e.c, e.m.Project) != "" {
		if e.n.ProjectOnGitHub == nil {
			return nil, notJoined("reading this repository's project on GitHub")
		}
		read, err = e.n.ProjectOnGitHub(e.c, e.app)
		if err != nil {
			return nil, err
		}
		read.Connected = true
	}
	if len(read.Taken) > 0 {
		return e.takenFromGitHub(read) // the whole project was brought in from GitHub; the words given were not used
	}
	if !read.Checked && read.Connected && !read.NoGH && !o.Anyway {
		return nil, refusal.Newf(CodeGitHubUnread, "MACH could not read GitHub, so it cannot tell whether this repository already has a project. %s "+
			"Nothing was changed. If it has one, MACH brings it in once GitHub can be read, with nothing to type.", read.Problem).
			Then(e.say("To start a product of your own here anyway, say so (mach studio project init ... --anyway).", "You can also start a product of your own here anyway."))
	}
	if !read.Checked && read.Connected {
		now := e.now()
		if err := e.m.UpdateSession(func(s *product.Session) error { s.StartedWithoutGitHub = &now; return nil }); err != nil {
			return nil, err
		}
	}
	var warned []string
	answer := Answer{}
	var chosen *handoff.ProductItem
	var chosenText *handoff.Text
	if read.Checked && len(read.Projects) > 0 {
		var readable []handoff.ProductItem
		for _, p := range read.Projects {
			if product.ProjectRE.MatchString(p.ID) && handoff.ParseProjectText(p.Title, p.Body) != nil {
				readable = append(readable, p)
			}
		}
		pick := read.Projects[0]
		how := "the oldest"
		if len(readable) > 0 {
			pick, how = readable[0], "the oldest one MACH can read"
		}
		chosen, chosenText = &pick, handoff.ParseProjectText(pick.Title, pick.Body)
		if len(read.Projects) > 1 {
			var numbers, extra []int
			for _, p := range read.Projects {
				numbers = append(numbers, p.Number)
				if p.Number != pick.Number {
					extra = append(extra, p.Number)
				}
			}
			warned = append(warned, severalProjects(numbers, pick.Number, how)) // never a stop: the oldest is taken and said
			answer["extra_issues"] = extra
		}
	}
	adopted := 0
	if chosen != nil && product.ProjectRE.MatchString(chosen.ID) {
		data.ProjectID = chosen.ID
		if chosenText == nil {
			warned = append(warned, fmt.Sprintf("This repository already has a project issue on GitHub (#%d), but its text is not in the form MACH writes, "+
				"so MACH could not take its name, vision and outcomes. Your project is defined here with your own words. When you mark "+
				"a slice ready, MACH writes them to #%d; what it holds now stays in its edit history on GitHub.", chosen.Number, chosen.Number))
		} else {
			data.Name, data.Vision, data.Outcomes = chosenText.Name, chosenText.Vision, append([]string{}, chosenText.Outcomes...)
		}
		adopted = chosen.Number
	} else if chosen != nil {
		var all []int
		for _, p := range read.Projects {
			all = append(all, p.Number)
		}
		answer["extra_issues"] = all
		warned = append(warned, fmt.Sprintf("This repository already has a project issue on GitHub (#%d), but it names a project MACH cannot read, so your "+
			"project is defined here with your own words. ", chosen.Number)+
			e.say(fmt.Sprintf("MACH can close #%d for you (mach studio project close-issue %d); the first slice you mark ready then makes your project's issue.", chosen.Number, chosen.Number),
				fmt.Sprintf("MACH can close #%d for you; the first slice you mark ready then makes your project's issue.", chosen.Number)))
	}
	if err := e.m.Commit("Defining the project", func(tx *product.Tx) error { tx.PutProject(data); return nil }); err != nil {
		return nil, err
	}
	answer["project"], answer["path"] = data, e.m.ProjectPath()
	if adopted != 0 {
		h, err := e.handoff()
		if err != nil {
			return nil, err
		}
		if err := h.LinkProject(read.Repository, *chosen, chosenText == nil); err != nil {
			return nil, err
		}
		answer["taken_from_github"] = adopted
		if url, err := rules.IssueURL(read.Repository, adopted); err == nil {
			answer["url"] = url
		}
		if len(warned) > 0 {
			answer["warned"] = warned
		}
		note := append([]string{}, warned...)
		if chosenText != nil {
			note = append(note, fmt.Sprintf("This repository already has a project on GitHub (#%d), so MACH took its name, vision and outcomes from there. "+
				"Your own words were not used. A repository holds one project.", adopted))
		}
		answer["note"] = strings.Join(note, " ")
		return answer, nil
	}
	if len(warned) > 0 {
		answer["warned"], answer["note"] = warned, strings.Join(warned, " ")
		return answer, nil
	}
	if !read.Checked && read.Connected && read.Problem != "" {
		answer["github_not_checked"] = read.Problem
		answer["note"] = fmt.Sprintf("MACH could not check GitHub for a project already there. %s It checks again when you mark a slice ready.", read.Problem)
	}
	return answer, nil
}

// takenFromGitHub is project init's answer when the project GitHub holds was brought in whole instead: joining's answer
// with the project now here, the issue it came from, and a note that says first what joining said.
func (e *env) takenFromGitHub(read *ProjectRead) (any, error) {
	var joined map[string]jsontext.Value
	if err := json.Unmarshal(read.Taken, &joined); err != nil {
		return nil, fmt.Errorf("reading what joining took: %w", err)
	}
	out := Answer{}
	for k, v := range joined {
		out[k] = v
	}
	project, err := e.m.ReadProject()
	if err != nil {
		return nil, err
	}
	out["project"], out["path"], out["taken_from_github"] = project, e.m.ProjectPath(), read.TakenIssue
	out["url"] = nil
	if url, err := rules.IssueURL(read.Repository, read.TakenIssue); err == nil {
		out["url"] = url
	}
	var warned, inWords []string
	_ = json.Unmarshal(joined["warned"], &warned)
	_ = json.Unmarshal(joined["in_words"], &inWords)
	note := append(warned, fmt.Sprintf("This repository already has a project on GitHub (#%d), so MACH brought it in from there. "+
		"The words you gave were not used: a repository holds one project.", read.TakenIssue))
	out["note"] = strings.Join(append(note, inWords...), " ")
	return out, nil
}

// severalProjects is the warning when the repository has more than one project issue (handoff.several_projects).
func severalProjects(numbers []int, chosen int, how string) string {
	var named []string
	for _, n := range numbers {
		named = append(named, fmt.Sprintf("#%d", n))
	}
	list := named[0]
	if len(named) > 1 {
		list = strings.Join(named[:len(named)-1], ", ") + " and " + named[len(named)-1]
	}
	return fmt.Sprintf("This repository has more than one project issue on GitHub (%s). MACH took #%d, %s; the others stay until someone closes them.",
		list, chosen, how)
}

func cmdProjectSet(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	o := e.o
	var data *product.Project
	err := e.m.Commit("Changing the project", func(tx *product.Tx) error {
		p, err := e.m.ReadProject()
		if err != nil {
			return err
		}
		if o.Name.set {
			p.Name = strings.TrimSpace(o.Name.v)
		}
		if o.Vision.set {
			p.Vision = strings.TrimSpace(o.Vision.v)
		}
		if len(o.Outcomes) > 0 {
			if p.Outcomes, err = cleanList(o.Outcomes, "outcome"); err != nil {
				return err
			}
		}
		if o.Status.set {
			if !slices.Contains(product.ProjectStatuses, o.Status.v) {
				// A value outside --status's choices is a command line not understood, as 0.38.1's argparse choices made it.
				return cli.Usagef("--status is draft, active or archived, not '%s'", o.Status.v)
			}
			p.Status = o.Status.v
		}
		data = p
		tx.PutProject(p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return Answer{"project": data}, nil
}

// ---- epics ----

// AddEpic is the steps of `epic add`, shared with `prd apply` and Shape's `idea apply` (which records the idea it
// serves): the next free epic ID, open, with its criteria.
func AddEpic(c *cli.Call, m *product.Memory, title string, criteria []string, serves *product.Serves) (*product.Epic, error) {
	return AddEpicWith(c, m, EpicWords{Title: title, Criteria: criteria}, serves)
}

// EpicWords are an epic's own words as the product manager gave them: its title and criteria, and (0.52.0) who sees
// a difference when it is done and what they would demonstrate then. For and Demo are "" when not given.
type EpicWords struct {
	Title    string
	Criteria []string
	For      string
	Demo     string
}

// AddEpicWith is AddEpic with every word the product manager gave (epic add, epic split).
func AddEpicWith(c *cli.Call, m *product.Memory, words EpicWords, serves *product.Serves) (*product.Epic, error) {
	if err := m.Prepare(c); err != nil {
		return nil, err
	}
	clean, err := cleanList(words.Criteria, "acceptance criterion")
	if err != nil {
		return nil, err
	}
	var data *product.Epic
	err = m.Commit("Adding the epic", func(tx *product.Tx) error {
		id, err := m.ProjectID()
		if err != nil {
			return err
		}
		data = &product.Epic{SchemaVersion: product.SchemaVersion, EpicID: m.NextEpicID(), ProjectID: id, Revision: 1,
			Title: strings.TrimSpace(words.Title), Status: product.EpicOpen, AcceptanceCriteria: clean, Serves: serves,
			For: oneLineWords(words.For), Demo: oneLineWords(words.Demo)}
		return tx.PutEpic(data)
	})
	return data, err
}

// oneLineWords is a person's answer kept as one line: the epic's issue writes it on one line, so it is stored that way.
func oneLineWords(text string) string { return strings.Join(strings.Fields(text), " ") }

func cmdEpicAdd(e *env) (any, error) {
	if !e.o.Title.set {
		return nil, cli.Usagef("epic add takes --title and --criterion, and may take --for and --demo")
	}
	data, err := AddEpicWith(e.c, e.m, EpicWords{Title: e.o.Title.v, Criteria: e.o.Criteria, For: e.o.For.v, Demo: e.o.Demo.v}, nil)
	if err != nil {
		return nil, err
	}
	return Answer{"epic": data, "scope_notes": EpicScopeNotes(data, e.app)}, nil
}

// unshareEpic takes every shared draft of an epic set aside off GitHub: the slices taken off, and the sentences that
// say so. It never refuses: a draft GitHub could not be reached for is said, with what to do.
func (e *env) unshareEpic(epicID string) ([]string, string) {
	h, err := e.handoff()
	if err != nil {
		return nil, ""
	}
	l := h.Load()
	var done, failed []string
	for _, s := range e.m.Slices() {
		entry := l.Slices[s.SliceID]
		if s.EpicID != epicID || entry == nil || entry.Shared == nil || entry.Number == nil || entry.Shared.Stage != "proposed" {
			continue
		}
		if _, err := h.Unshare(e.c, s.SliceID, "its epic was set aside"); err != nil {
			failed = append(failed, s.SliceID)
			continue
		}
		done = append(done, s.SliceID)
	}
	var words []string
	if len(done) > 0 {
		words = append(words, fmt.Sprintf("Its shared drafts are taken off GitHub: %s. They stay here, only on this computer.", strings.Join(done, ", ")))
	}
	if len(failed) > 0 {
		words = append(words, fmt.Sprintf("These are still shared on GitHub, because GitHub could not be reached: %s. ", strings.Join(failed, ", "))+
			e.say("Take each off with unshare once GitHub can be reached.", "Take each off once GitHub can be reached."))
	}
	return done, strings.Join(words, " ")
}

func cmdEpicSet(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	o := e.o
	var data *product.Epic
	err := e.m.Commit("Changing the epic", func(tx *product.Tx) error {
		ep, err := e.m.ReadEpic(e.c.Arg(0))
		if err != nil {
			return err
		}
		if o.Title.set {
			ep.Title = strings.TrimSpace(o.Title.v)
		}
		if len(o.Criteria) > 0 {
			if ep.AcceptanceCriteria, err = cleanList(o.Criteria, "acceptance criterion"); err != nil {
				return err
			}
		}
		if o.For.set { // an empty answer clears it
			ep.For = oneLineWords(o.For.v)
		}
		if o.Demo.set {
			ep.Demo = oneLineWords(o.Demo.v)
		}
		if o.Status.set {
			if !slices.Contains(product.EpicStatuses, o.Status.v) {
				return cli.Usagef("--status is open or deferred (deferred sets it aside; open brings it back), not '%s'", o.Status.v)
			}
			ep.Status = o.Status.v
		}
		data = ep
		return tx.PutEpic(ep)
	})
	if err != nil {
		return nil, err
	}
	out := Answer{"epic": data, "scope_notes": EpicScopeNotes(data, e.app)}
	if o.Status.set && data.Status == product.EpicDeferred {
		// 0.53.0: setting an epic aside takes its shared drafts off GitHub; they stay here, only on this computer.
		if unshared, note := e.unshareEpic(data.EpicID); len(unshared) > 0 || note != "" {
			out["unshared"], out["note"] = nonNilStrings(unshared), note
		}
	}
	return out, nil
}

// jiraKey is the key to store ("" to remove it), checked against Jira's form with the issue rules' one rule.
func (e *env) jiraKey() (string, error) {
	switch {
	case e.o.NoJira && e.o.Jira.set:
		return "", cli.Usagef("give --jira or --no-jira, not both")
	case e.o.NoJira:
		return "", nil
	case !e.o.Jira.set:
		return "", cli.Usagef("give --jira KEY-123 or --no-jira")
	}
	key := strings.TrimSpace(e.o.Jira.v)
	if !rules.IsJiraKey(key) {
		return "", refusal.Newf(CodeJiraKey, "'%s' is not a Jira issue key.", work.Cut(key, 60)).
			Then("Write it as Jira does: the project key in capitals, a hyphen and the number, such as ABC-123.")
	}
	return key, nil
}

func tracking(key string) *product.Tracking {
	if key == "" {
		return nil
	}
	return &product.Tracking{Jira: key}
}

func cmdEpicLink(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	key, err := e.jiraKey()
	if err != nil {
		return nil, err
	}
	data, ready, err := LinkEpic(e.m, e.c.Arg(0), key)
	if err != nil {
		return nil, err
	}
	note := "No Jira key"
	if key != "" {
		note = "Linked to " + key
	}
	note += ". Slices of this epic without a key of their own carry it when they are marked ready."
	if len(ready) > 0 {
		note += fmt.Sprintf(" Already marked ready with the old key: %s; reopen and mark each ready again to carry the new one.", strings.Join(ready, ", "))
	}
	return Answer{"epic": data, "already_ready": ready, "factory_authorized": false, "note": note}, nil
}

// EffectiveJira is the key a slice is handed over with: its own, else its epic's.
func EffectiveJira(s *product.Slice, epic *product.Epic) (*string, error) {
	for _, t := range []struct {
		id  string
		key *product.Tracking
	}{{s.SliceID, s.Tracking}, {epicID(epic), epicTracking(epic)}} {
		if t.key != nil {
			if !rules.IsJiraKey(t.key.Jira) {
				return nil, refusal.Newf(CodeJiraKey, "The Jira key stored for %s is not in Jira's form.", t.id).Then("Link it to Jira again.")
			}
			key := t.key.Jira
			return &key, nil
		}
	}
	return nil, nil
}

func epicID(e *product.Epic) string {
	if e == nil {
		return ""
	}
	return e.EpicID
}

func epicTracking(e *product.Epic) *product.Tracking {
	if e == nil {
		return nil
	}
	return e.Tracking
}

// raw is a value as JSON, for answers that carry another area's JSON.
func raw(v jsontext.Value) any {
	if len(v) == 0 {
		return nil
	}
	return v
}
