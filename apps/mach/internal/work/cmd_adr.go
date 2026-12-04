package work

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/policies"
	"mach/internal/refusal"
	"mach/internal/store"
)

// A ticket's architecture decision records: what binds it, what it proposes, a person's exception and acceptance. The
// records themselves are read by the adr package (Needs.ADR); what the ticket decided about them is in cell.json.

var (
	acceptBeforeBuild = []Stage{Planned, Building}               // the build finishes on top of the acceptance
	acceptAfterBuild  = []Stage{Built, Verified}                 // verified again on top of it
	acceptAfterReview = []Stage{AwaitingHuman, Approved, PROpen} // the approval no longer holds
)

type planDecisions struct {
	record *adr.Planned
	copies map[string]string
}

func bounded(s string, n int) string { return cut(words(s), n) }

// adrTicket is what the adr package needs to know of this ticket.
func (t *Ticket) adrTicket(c *Cell) adr.Ticket {
	at := adr.Ticket{Folder: t.Dir, Isolation: c.Isolation, Stage: string(c.Stage), AppType: Val(c.AppType), Acceptances: c.ADRAcceptances}
	if c.ADRs != nil {
		at.Planned = *c.ADRs
	}
	return at
}

func (s *station) adrView(c cliContext, t *Ticket, cell *Cell) (adr.View, error) {
	if s.n.ADR.View == nil {
		return adr.View{}, NotJoinedIn("the decision records' reader")
	}
	return s.n.ADR.View(c, t.Project, t.adrTicket(cell))
}

// statusWords is a record's status as a problem says it: "superseded by ADR-0009", "unreadable" for none.
func statusWords(r *adr.Record) string {
	switch {
	case r.SupersededByText() != "":
		return "superseded by " + r.SupersededByText()
	case r.StatusText() == "":
		return "unreadable"
	}
	return r.StatusText()
}

// planADRs is check-plan's decision record rules. A plan names under 'ADRs' every record it relied on and every one
// this ticket proposes; a named record must be accepted or the ticket's own proposal; a plan whose files fall under an
// accepted record's paths must name it unless a person excepted it; the plan's tasks never change a record.
func (s *station) planADRs(c cliContext, t *Ticket, cell *Cell, header map[string]string, text, appType string, files []string, problems *[]string) (*planDecisions, error) {
	view, err := s.adrView(c, t, cell)
	if err != nil {
		return nil, err
	}
	byID := adr.ByID(view.ADRs)
	var named []string
	if raw := header["ADRs"]; raw != "" && !strings.HasPrefix(strings.ToLower(raw), "none") {
		var wrong []string
		for _, item := range strings.Split(raw, ",") {
			item = strings.TrimSpace(strings.Trim(strings.TrimSpace(item), "`"))
			if item == "" {
				continue
			}
			if adrIDRE.MatchString(item) {
				if !contains(named, item) {
					named = append(named, item)
				}
			} else {
				wrong = append(wrong, item)
			}
		}
		if len(wrong) > 0 {
			*problems = append(*problems, "'ADRs' lists ADR IDs such as ADR-0007, separated by commas, or says 'None.'; it cannot read: "+strings.Join(wrong[:min(5, len(wrong))], ", "))
		}
	}
	for _, p := range view.Problems.Main {
		*problems = append(*problems, "an ADR on the main branch cannot be read, and an engineer fixes it by pull request: "+p)
	}
	for _, p := range view.Problems.Ticket {
		*problems = append(*problems, "ADR: "+p)
	}
	for _, id := range named {
		r := byID[id]
		if r == nil {
			*problems = append(*problems, fmt.Sprintf("'ADRs' names %s, which does not exist in %s", id, view.Dir))
		} else if r.Origin == "main" && !r.Binding {
			*problems = append(*problems, fmt.Sprintf("'ADRs' names %s, which is %s, not accepted: a plan relies only on accepted ADRs, and only an engineer accepts one, by pull request", id, statusWords(r)))
		}
	}
	for _, r := range view.Own {
		if r.IDText() != "" && !contains(named, r.IDText()) {
			*problems = append(*problems, fmt.Sprintf("this ticket proposes %s (%s), but 'ADRs' does not list it: the plan lists every ADR it proposes", r.IDText(), r.File))
		}
		if left := leftover(r.Text); len(left) > 0 {
			*problems = append(*problems, r.File+": "+strings.Join(left[:min(3, len(left))], "; "))
		}
		*problems = append(*problems, adr.DiagramProblems(r.Text, r.File)...)
	}
	var touching []string
	for _, f := range files {
		if adr.InFolder(f, view.Dir) {
			touching = append(touching, f)
		}
	}
	if len(touching) > 0 {
		*problems = append(*problems, fmt.Sprintf("the plan's tasks change ADR files (%s): an ADR is never built. A ticket proposes one while it is planned "+
			"(mach intent adr-draft); only people change an existing ADR", strings.Join(touching[:min(3, len(touching))], ", ")))
	}
	var packs []string
	if cfg, err := t.Config(); err == nil {
		folder, _ := policies.FolderOf(cfg.Policies)
		for _, f := range files {
			if adr.InFolder(f, folder) {
				packs = append(packs, f)
			}
		}
	}
	if len(packs) > 0 {
		*problems = append(*problems, fmt.Sprintf("the plan's tasks change policy pack files (%s): a pack is changed only by people, by pull request", strings.Join(packs[:min(3, len(packs))], ", ")))
	}
	var excepted []string
	for _, e := range cell.ADRExceptions {
		excepted = append(excepted, e.ADR)
	}
	var binding []*adr.Record
	for _, r := range view.ADRs {
		if !r.Binding {
			continue
		}
		binding = append(binding, r)
		if contains(named, r.IDText()) || contains(excepted, r.IDText()) {
			continue
		}
		if matched := adr.PathMatches(r, files); len(matched) > 0 {
			more := ""
			if len(matched) > 3 {
				more = " and more"
			}
			*problems = append(*problems, fmt.Sprintf("%s%s fall under %s (%s) by its path globs, but 'ADRs' does not name it. Name it and follow it, or, if the plan "+
				"cannot follow it, report that (mach intent adr-conflict)", strings.Join(matched[:min(3, len(matched))], ", "), more, r.IDText(), bounded(r.TitleText(), 80)))
		}
	}
	if contains(Labels(t.Project, t.ID), tuningLabel) && (len(view.Own) > 0 || len(touching) > 0) {
		*problems = append(*problems, "a factory-tuning ticket never proposes, changes or supersedes an ADR: architecture decisions are people's")
	}
	if cell.ADRConflict != nil {
		*problems = append(*problems, fmt.Sprintf("the plan cannot follow %s, as recorded; an engineer decides first (an exception, or a superseded ADR and a new plan)", cell.ADRConflict.ADR))
	}
	applied := []string{}
	for _, chosen := range adr.Select(binding, adr.Selection{Files: files, AppType: appType, Topics: adr.TicketTopics(t.Dir), Named: named}) {
		applied = append(applied, chosen.IDText())
	}
	record := &adr.Planned{PlannedAt: t.Env.stamp(), Dir: view.Dir, MainCommit: view.MainCommit, Named: orEmpty(named), Applied: applied,
		PlannedUnder: []adr.PlannedADR{}, Proposed: []adr.PlannedADR{}, Files: files[:min(500, len(files))]}
	if record.Files == nil {
		record.Files = []string{}
	}
	copies := map[string]string{}
	for _, r := range binding {
		id := r.IDText()
		record.PlannedUnder = append(record.PlannedUnder, adr.PlannedADR{ID: id, Digest: r.Digest, Title: bounded(r.TitleText(), 200), File: r.File, Origin: r.Origin, Copy: "adrs/" + id + ".md"})
		copies[id+".md"] = r.Text
	}
	for _, r := range view.Own {
		if id := r.IDText(); r.StatusText() == "proposed" {
			record.Proposed = append(record.Proposed, adr.PlannedADR{ID: id, Digest: r.Digest, Title: bounded(r.TitleText(), 200), File: r.File, Copy: "adrs/" + id + ".md"})
			copies[id+".md"] = r.Text
		}
	}
	return &planDecisions{record: record, copies: copies}, nil
}

// keepADRCopies keeps the text each record had when the plan was made: the builder and the reviewers read these
// copies, so a change on the main branch afterwards never changes what this ticket is held to.
func keepADRCopies(t *Ticket, copies map[string]string) error {
	folder := t.Path("adrs")
	if info, err := os.Lstat(folder); err == nil && info.IsDir() {
		old, _ := filepath.Glob(filepath.Join(folder, "ADR-*.md"))
		for _, f := range old {
			os.Remove(f)
		}
	}
	for name, text := range copies {
		if err := store.WriteFile(filepath.Join(folder, name), []byte(text), 0o644); err != nil {
			return err
		}
	}
	return os.MkdirAll(folder, 0o755)
}

func (s *station) bindingRecord(c cliContext, t *Ticket, cell *Cell, id string) (*adr.Record, error) {
	if !adrIDRE.MatchString(id) {
		return nil, refusal.Newf("adr-id-invalid", "'%s' is not an ADR ID such as ADR-0007.", id)
	}
	view, err := s.adrView(c, t, cell)
	if err != nil {
		return nil, err
	}
	for _, r := range view.ADRs {
		if r.IDText() != id {
			continue
		}
		if !r.Binding {
			why := ""
			if len(r.Problems) > 0 {
				why = " (" + strings.Join(r.Problems[:min(2, len(r.Problems))], "; ") + ")"
			}
			return nil, refusal.Newf("adr-not-binding", "%s is %s, not accepted, so it binds nothing%s.", id, statusWords(r), why)
		}
		return r, nil
	}
	return nil, refusal.Newf("adr-missing", "%s does not exist in %s.", id, view.Dir)
}

func (s *station) adrs() verb {
	return verb{name: "adrs", args: "<ticket>", ticket: true,
		summary: "the architecture decisions for this ticket: an index, the accepted ones that apply, proposals",
		flags: flagSet("app-type", "the app type the plan will state, when the ticket has none yet", "topic*", "a topic word the slice concerns (repeatable)",
			"path*", "a file the plan will touch, relative to the repository root (repeatable)"),
		run: func(c *cli.Call) (any, error) {
			f := fl(c)
			t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			cell, err := t.Cell()
			if err != nil {
				return nil, err
			}
			view, err := s.adrView(c, t, cell)
			if err != nil {
				return nil, err
			}
			cfg, err := t.Config()
			if err != nil {
				return nil, err
			}
			appType := f.str("app-type")
			if appType == "" {
				appType = Val(cell.AppType)
			}
			if appType == "" {
				appType = Val(cfg.AppType)
			}
			if appType != "" && !contains(adr.AppTypes, appType) {
				return nil, refusal.New("app-type-invalid", "--app-type must be one of: "+strings.Join(adr.AppTypes, ", "))
			}
			files := f.list("path")
			if text, err := readText(t.Path("plan.md")); err == nil {
				more, err := s.planFiles(c, t.Project, text)
				if err != nil {
					return nil, err
				}
				files = append(files, more...)
			}
			topics := unique(append(adr.TicketTopics(t.Dir), adr.Words(strings.Join(f.list("topic"), " "))...))
			sort.Strings(topics)
			chosen := adr.Select(view.ADRs, adr.Selection{Files: files, AppType: appType, Topics: topics, BindingOnly: true})
			sort.SliceStable(chosen, func(i, j int) bool {
				ai, aj := contains(chosen[i].Because, "all"), contains(chosen[j].Because, "all")
				if ai != aj {
					return ai
				}
				return chosen[i].IDText() < chosen[j].IDText()
			})
			index, own := view.ADRs, view.Own
			if index == nil {
				index = []*adr.Record{}
			}
			if own == nil {
				own = []*adr.Record{}
			}
			apply := adr.Shown(chosen, adr.ShownLimit)
			paths := unique(files)
			sort.Strings(paths)
			return answer(map[string]any{"ticket_id": t.ID, "dir": view.Dir, "main_commit": view.MainCommit, "data_note": adr.DataNote, "index": index,
				"apply": apply, "selected_by": map[string]any{"app_type": Str(appType), "paths": orEmpty(paths[:min(200, len(paths))]),
					"topics_from": "the spec, the plan's engineering decisions and --topic"},
				"proposed_by_this_ticket": own, "exceptions": orEmptyExceptions(cell.ADRExceptions), "conflict": cell.ADRConflict, "problems": view.Problems,
				"rules": []string{"Follow every accepted ADR in 'apply'; name each ADR the plan relies on under 'ADRs' in plan.md.",
					"An accepted ADR in 'index' whose path globs match a file the plan touches must be named too: check-plan refuses a plan that leaves it out.",
					"A needed choice no ADR covers (a new library, protocol or similar): propose an ADR with mach intent adr-draft and list it under 'ADRs'.",
					"The required topics (adr.required_topics: language, framework, storage, testing, deployment, coding standards unless the project says otherwise) " +
						"already have accepted ADRs, or planning would not have started. Follow them; a slice that needs something else for one of them is a conflict " +
						"(mach intent adr-conflict), never a proposal.",
					"A plan that cannot follow an accepted ADR: stop and record it with mach intent adr-conflict; never plan around it."}}), nil
		}}
}

func orEmptyExceptions(l []adr.Exception) []adr.Exception {
	if l == nil {
		return []adr.Exception{}
	}
	return l
}

func (s *station) adrDraft() verb {
	return verb{name: "adr-draft", args: "<ticket>", ticket: true, changes: true,
		summary: "write a new decision record as proposed on this ticket's branch, with a free number",
		flags:   flagSet("title", "the decision in a few words", "applies-to*", "path:<glob>, app:<type>, topic:<word> or all (repeatable; default all)"),
		run: func(c *cli.Call) (any, error) {
			f := fl(c)
			if err := required(c, "title"); err != nil {
				return nil, err
			}
			t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			cell, err := t.Cell()
			if err != nil {
				return nil, err
			}
			switch {
			case cell.Stage != SpecReady:
				return nil, stageRefusal(t.ID, cell.Stage, "An ADR is proposed while the plan is written, when the ticket is spec-ready")
			case cell.Isolation != "worktree":
				return nil, refusal.New("no-branch", "This ticket has no branch of its own (the project has no git history yet), so it cannot propose an ADR.").
					Then("An engineer writes it with /mach adr new.")
			case contains(Labels(t.Project, t.ID), tuningLabel):
				return nil, refusal.New("factory-tuning", "A factory-tuning ticket never proposes an ADR: architecture decisions are people's.")
			}
			title := words(f.str("title"))
			if len([]rune(title)) < 8 {
				return nil, refusal.New("title-missing", "--title must state the decision in a few words, such as 'Use PostgreSQL for the billing service'.")
			}
			var applies []string
			if given := f.list("applies-to"); len(given) > 0 {
				var problems []string
				if applies, problems = adr.CheckApplies(adr.Field{List: given, IsList: true}); len(problems) > 0 {
					return nil, refusal.New("applies-to-invalid", strings.Join(problems, "; "))
				}
			}
			cfg, err := t.Config()
			if err != nil {
				return nil, err
			}
			folder, setting := adr.FolderOf(cfg.ADR)
			if setting != "" {
				return nil, refusal.New("adr-folder-setting", setting)
			}
			if s.n.ADR.NextNumber == nil {
				return nil, NotJoinedIn("the decision records' reader")
			}
			number, err := s.n.ADR.NextNumber(c, t.Project)
			if err != nil {
				return nil, err
			}
			id := fmt.Sprintf("ADR-%04d", number)
			name := fmt.Sprintf("%s/%04d-%s.md", folder, number, adr.Slug(title))
			text := adr.Render(adr.Draft{Title: title, AppliesTo: applies, Date: t.Env.now()})
			path := filepath.Join(t.Work(cell), name)
			if exists(path) {
				return nil, refusal.Newf("adr-exists", "%s already exists.", name)
			}
			if err := store.WriteFile(path, []byte(text), 0o644); err != nil {
				return nil, err
			}
			return answer(map[string]any{"status": "DRAFTED", "id": id, "file": name, "path": path,
				"next": "Fill in its sections with your file tools, removing every template comment. Keep 'status: proposed': only a person accepts an ADR. " +
					"List it under 'ADRs' in plan.md; check-plan checks it and commits it with the contracts."}), nil
		}}
}

func (s *station) adrConflict() verb {
	return verb{name: "adr-conflict", args: "<ticket>", ticket: true, changes: true, station: "plan", gate: "plan.adr",
		summary: "record that the plan cannot follow an accepted decision; the ticket stops for an engineer",
		flags:   flagSet("adr", "the record's ID, such as ADR-0007", "reason", "which part of it the slice cannot follow, and why"),
		run: func(c *cli.Call) (any, error) {
			if err := required(c, "adr", "reason"); err != nil {
				return nil, err
			}
			f := fl(c)
			t, err := FindIn(c.Project, c.Arg(0), EnvOf(c))
			if err != nil {
				return nil, err
			}
			cell, err := t.Cell()
			if err != nil {
				return nil, err
			}
			if cell.Stage != SpecReady {
				return nil, stageRefusal(t.ID, cell.Stage, "A conflict with an ADR is recorded while the plan is written, when the ticket is spec-ready")
			}
			record, err := s.bindingRecord(c, t, cell, f.str("adr"))
			if err != nil {
				return nil, err
			}
			reason := words(f.str("reason"))
			if len([]rune(reason)) < 20 {
				return nil, refusal.New("reason-missing", "--reason must say which part of the ADR the slice cannot follow, and why, in a sentence or two.")
			}
			if _, err := t.Update(func(fresh *Cell) error {
				fresh.ADRConflict = &ADRConflict{ADR: record.IDText(), Digest: record.Digest, Title: bounded(record.TitleText(), 200), File: record.File, Reason: cut(reason, 2000), At: t.Env.stamp()}
				return nil
			}); err != nil {
				return nil, err
			}
			code := "adr-conflict"
			t.Log().Gate("plan", "plan.adr", "refuse", &code, false, map[string]any{"item": record.IDText()})
			return answer(map[string]any{"status": "STOPPED", "ticket_id": t.ID, "adr": record.IDText(),
				"next": fmt.Sprintf("Stop: do not write the plan around %s. An engineer decides: record an exception for this ticket, or supersede the ADR by pull "+
					"request and have the ticket planned again.", record.IDText())}), nil
		}}
}

func (s *station) adrException() verb {
	return verb{name: "adr-exception", args: "<ticket>", ticket: true, changes: true, station: "plan", gate: "plan.adr",
		summary: "a person's exception to one accepted decision for this ticket",
		flags:   viaFlags("adr", "the record's ID, such as ADR-0007", "by", "the name of the person who decided", "reason", "why this ticket may depart from it, in their words"),
		run: func(c *cli.Call) (any, error) {
			if err := required(c, "adr", "by", "reason"); err != nil {
				return nil, err
			}
			f := fl(c)
			env := EnvOf(c)
			if env.Supervised() {
				return nil, refusal.New("person-only", s.unattendedADR())
			}
			t, err := FindIn(c.Project, c.Arg(0), env)
			if err != nil {
				return nil, err
			}
			where, err := via(f.str("via"))
			if err != nil {
				return nil, err
			}
			cell, err := t.Cell()
			if err != nil {
				return nil, err
			}
			if cell.Stage != SpecReady {
				return nil, refusal.Newf("wrong-stage", "An exception to an ADR is recorded before the ticket is planned, when the ticket is spec-ready; %s is '%s'.", t.ID, cell.Stage).
					Then("To plan a planned ticket again first, use replan.")
			}
			name := words(f.str("by"))
			if len([]rune(name)) < 2 {
				return nil, refusal.New("person-missing", "--by must name the person who decided.")
			}
			reason := words(f.str("reason"))
			if len([]rune(reason)) < 10 {
				return nil, refusal.New("reason-missing", "--reason must say, in the person's own words, why this ticket may depart from the ADR.")
			}
			record, err := s.bindingRecord(c, t, cell, f.str("adr"))
			if err != nil {
				return nil, err
			}
			cleared := false
			id := record.IDText()
			_, err = t.Update(func(fresh *Cell) error {
				for _, e := range fresh.ADRExceptions {
					if e.ADR == id {
						return refusal.Newf("exception-exists", "An exception to %s is already recorded for %s.", id, t.ID)
					}
				}
				fresh.ADRExceptions = append(fresh.ADRExceptions, adr.Exception{ADR: id, Digest: record.Digest, Title: bounded(record.TitleText(), 200), By: name,
					Reason: cut(reason, 2000), At: t.Env.stamp(), RecordedBy: recordedVia[where]})
				if fresh.ADRConflict != nil && fresh.ADRConflict.ADR == id {
					fresh.ADRConflict, cleared = nil, true
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			code := "adr-exception"
			t.Log().Gate("plan", "plan.adr", "override", &code, true, map[string]any{"item": id})
			return answer(map[string]any{"status": "RECORDED", "ticket_id": t.ID, "adr": id, "by": name, "conflict_cleared": cleared,
				"next": "The contract engineer plans the ticket with this exception; the builder and the reviewers are shown it."}), nil
		}}
}

func (s *station) unattendedADR() string { return adr.Unattended }

func acceptStageRefusal(id string, stage Stage, proposed []string) error {
	if stage.In(acceptBeforeBuild...) || stage.In(acceptAfterBuild...) || stage.In(acceptAfterReview...) {
		return nil
	}
	named := strings.Join(proposed, ", ")
	if named == "" {
		named = "its proposed ADR"
	}
	switch stage {
	case Merged:
		ids := strings.Join(proposed, " ")
		if ids == "" {
			ids = "ADR-NNNN"
		}
		return refusal.Newf("wrong-stage", "%s is merged, so %s is on the main branch as proposed.", id, named).
			Then(fmt.Sprintf("Accept it there: mach adr accept %s --by \"<name>\" sets it to accepted in the project's own folder, and it binds once that is committed on the main branch.", ids))
	case Blocked:
		return refusal.Newf("wrong-stage", "%s has stopped for a person's decision.", id).
			Then(fmt.Sprintf("Record that decision first (mach decide %s); then %s can be accepted on its branch.", id, named))
	}
	return refusal.Newf("wrong-stage", "A ticket's proposed ADR is accepted once its plan is checked; %s is '%s'.", id, stage).
		Then(fmt.Sprintf("Check the plan first (mach intent check-plan %s), then accept it.", id))
}

func (s *station) adrAccept() verb {
	return verb{name: "adr-accept", args: "<ticket>", ticket: true, changes: true, station: "plan", gate: "plan.adr",
		summary: "a person accepts a decision record this ticket proposes, on its branch",
		flags:   viaFlags("adr*", "the proposed record's ID (repeatable)", "by", "the name of the person who accepted it", "note", "a note"),
		run:     s.runADRAccept}
}

func (s *station) runADRAccept(c *cli.Call) (any, error) {
	if err := required(c, "adr", "by"); err != nil {
		return nil, err
	}
	f := fl(c)
	env := EnvOf(c)
	if env.Supervised() {
		return nil, refusal.New("person-only", s.unattendedADR())
	}
	t, err := FindIn(c.Project, c.Arg(0), env)
	if err != nil {
		return nil, err
	}
	where, err := via(f.str("via"))
	if err != nil {
		return nil, err
	}
	cell, err := t.Cell()
	if err != nil {
		return nil, err
	}
	stage := cell.Stage
	proposed := map[string]adr.PlannedADR{}
	var proposedIDs []string
	if cell.ADRs != nil {
		for _, p := range cell.ADRs.Proposed {
			proposed[p.ID] = p
			proposedIDs = append(proposedIDs, p.ID)
		}
	}
	if err := acceptStageRefusal(t.ID, stage, proposedIDs); err != nil {
		return nil, err
	}
	name := words(f.str("by"))
	if len([]rune(name)) < 2 {
		return nil, refusal.New("person-missing", "--by must name the person who accepted it.")
	}
	view, err := s.adrView(c, t, cell)
	if err != nil {
		return nil, err
	}
	own := adr.ByID(view.Own)
	var targets []*adr.Record
	for _, id := range unique(f.list("adr")) {
		r, isOwn := own[id]
		planned, isPlanned := proposed[id]
		if !isOwn || !isPlanned {
			also := ""
			if len(proposedIDs) > 0 {
				sort.Strings(proposedIDs)
				also = "; it proposes " + strings.Join(proposedIDs, ", ")
			}
			return nil, refusal.Newf("adr-not-proposed", "%s is not an ADR this ticket's plan proposes%s.", id, also)
		}
		if r.StatusText() != "proposed" || len(r.Problems) > 0 {
			return nil, refusal.Newf("adr-not-proposed", "%s is %s; only a readable proposed ADR is accepted.", id, r.StatusText())
		}
		if r.Digest != planned.Digest {
			return nil, refusal.Newf("adr-changed", "%s changed after the plan was checked; check the plan again before it is accepted.", id)
		}
		targets = append(targets, r)
	}
	work := t.Work(cell)
	cfg, err := t.Config()
	if err != nil {
		return nil, err
	}
	later := stage.In(acceptAfterBuild...) || stage.In(acceptAfterReview...)
	if later && (cell.Isolation != "worktree" || !cfg.Git.AutoCommit) {
		return nil, refusal.Newf("adr-not-committed", "%s is '%s', and after the build an acceptance is recorded only as a commit on the ticket's own branch, which this "+
			"ticket does not get (it has no branch of its own, or git.auto_commit is false).", t.ID, stage).Then("Once it is merged, accept the ADR on the main branch: mach adr accept.")
	}
	if stage.In(acceptAfterReview...) && s.n.VoidApproval == nil {
		return nil, refusal.Newf("merge-station-missing", "%s is '%s', and a reviewed ticket that gets a new commit is sent back by the merge station's rules, but the merge "+
			"station is not joined. Nothing was accepted.", t.ID, stage).Then("Once it is merged, accept the ADR on the main branch: mach adr accept.")
	}
	repo := gitx.At(work)
	before := ""
	if later {
		before = repo.Head(c)
	}
	var accepted []string
	for _, r := range targets {
		id := r.IDText()
		text, err := adr.SetStatus(r.Text, "accepted")
		if err != nil {
			return nil, refusal.Newf("adr-accept-failed", "%s: %v", id, err)
		}
		digest := adr.Digest(text)
		if err := os.WriteFile(filepath.Join(work, r.File), []byte(text), 0o644); err != nil {
			return nil, err
		}
		said := t.commitPaths(c, cell, []string{r.File}, fmt.Sprintf("adr(%s): accepted by %s [%s]", id, name, t.ID), false)
		if said == "" || strings.HasPrefix(said, "warning") {
			why := " (git.auto_commit is false); commit it on the branch yourself"
			if said != "" {
				why = ": " + said
			}
			return nil, refusal.Newf("adr-not-committed", "%s was set to accepted but not committed on the ticket's branch%s.", id, why)
		}
		item := adr.Acceptance{ID: id, Digest: digest, By: name, Note: Str(strings.TrimSpace(f.str("note"))), At: t.Env.stamp(), RecordedBy: recordedVia[where],
			Stage: string(stage), Commit: Str(repo.Head(c))}
		if err := store.WriteFile(t.Path("adrs", id+".md"), []byte(text), 0o644); err != nil {
			return nil, err
		}
		if _, err := t.Update(func(fresh *Cell) error {
			fresh.ADRAcceptances = append(fresh.ADRAcceptances, item)
			if fresh.ADRs == nil {
				fresh.ADRs = &adr.Planned{}
			}
			fresh.ADRs.PlannedUnder = append(fresh.ADRs.PlannedUnder, adr.PlannedADR{ID: id, Digest: digest, Title: bounded(r.TitleText(), 200), File: r.File, Origin: "ticket",
				Copy: "adrs/" + id + ".md"})
			return nil
		}); err != nil {
			return nil, err
		}
		accepted = append(accepted, id)
		code := "adr-accepted"
		t.Log().Gate("plan", "plan.adr", "pass", &code, false, map[string]any{"item": id})
	}
	cell, err = t.Cell()
	if err != nil {
		return nil, err
	}
	waiting := cell.PendingAcceptance() // 0.38.1 cell.py: every proposal not accepted, whatever the risk
	lands := "The accepted ADR lands on the main branch with this ticket's change."
	out := map[string]any{"status": "ACCEPTED", "ticket_id": t.ID, "accepted": accepted, "by": name, "stage": stage, "waiting": waiting}
	if !later {
		next := lands
		if stage == Planned && len(waiting) == 0 {
			next += " The build may start."
		}
		out["next"] = next
		return answer(out), nil
	}
	after := repo.Head(c)
	if stage.In(acceptAfterReview...) {
		if err := s.n.VoidApproval(c, t.Project, t.ID, fmt.Sprintf("A person accepted %s on the branch after the review (commit %s).", strings.Join(accepted, ", "), cut(after, 12)), accepted); err != nil {
			return nil, err
		}
		out["after_build"] = map[string]any{"sent_back": "verify and review", "branch_before": before, "acceptance_commit": after}
		out["next"] = lands + " The review approved the branch as it was before this commit, so that approval no longer holds: the ticket is verified again and " +
			"then reviewed again in a repeat round, which uses none of its three rounds. The earlier round's record is kept, marked void."
	} else {
		// The acceptance is a commit on top of what was built: the build record moves to it, and the ticket is verified again.
		moved := false
		var report struct {
			Head string     `json:"head"`
			Rest store.Rest `json:"-"`
		}
		if store.Read(t.Path("build-report.json"), &report) == nil && report.Head == before {
			report.Head = after
			if err := store.Write(t.Path("build-report.json"), &report); err != nil {
				return nil, err
			}
			moved = true
		}
		if _, err := t.Update(func(fresh *Cell) error {
			fresh.Stage = Built
			return fresh.SetExtra("verification", nullValue{})
		}); err != nil {
			return nil, err
		}
		out["after_build"] = map[string]any{"sent_back": "verify", "branch_before": before, "acceptance_commit": after, "build_record_moved": moved}
		out["next"] = fmt.Sprintf("%s The acceptance is a commit on top of what was built (%s), so the ticket is verified again on top of it before it is reviewed. "+
			"Nothing else in the build changed.", lands, cut(before, 12))
	}
	if fresh, err := t.Cell(); err == nil {
		out["stage"] = fresh.Stage
	}
	return answer(out), nil
}

// nullValue is JSON null, for a field 0.38.1 sets to null rather than removes.
type nullValue struct{}

func (nullValue) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

// PendingAcceptance is the decision records this ticket's plan proposes that a person has not accepted yet
// (adr.PendingAcceptance). The build of a High-risk ticket waits for them (BuildWaitsFor).
func (c *Cell) PendingAcceptance() []string {
	if c.ADRs == nil {
		return []string{}
	}
	return adr.PendingAcceptance(*c.ADRs, c.ADRAcceptances)
}

// BuildWaitsFor is what the build of this ticket waits for: the decision records it proposes that no person has
// accepted, when it is High risk; nothing otherwise (0.38.1 build.py start).
func (c *Cell) BuildWaitsFor() []string {
	if Val(c.Risk) != "High" {
		return []string{}
	}
	return c.PendingAcceptance()
}
