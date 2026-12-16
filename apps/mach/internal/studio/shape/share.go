package shape

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
	"mach/internal/work"
)

// Sharing a plan before anything is ready (0.53.0): the project, its open epics and the slices not yet marked ready
// reach GitHub, where the team sees and refines them, and where a teammate's refresh takes them in. Every act here is
// the product manager's, on their word. Nothing here marks anything ready or starts engineering work.

// ConfirmAbove is how many issues a share may make without --confirm: more, and the answer is the preview with
// needs_confirm.
const ConfirmAbove = 20

// shareScope is what one share covers: the whole plan, one epic, or one slice.
type shareScope struct {
	kind string // "plan", "epic" or "slice"
	id   string
}

// proposalsFor are the epics and slices a share covers, read from the workspace.
func (s *Studio) proposalsFor(scope shareScope) (*product.Project, []handoff.Epic, []handoff.Proposal, error) {
	project, err := s.project()
	if err != nil {
		return nil, nil, nil, err
	}
	m, err := s.Memory()
	if err != nil {
		return nil, nil, nil, err
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, nil, nil, err
	}
	l := h.Load()
	all := m.Epics()
	byID := map[string]*product.Epic{}
	for _, e := range all {
		byID[e.EpicID] = e
	}
	var epicIDs []string
	switch scope.kind {
	case "plan":
		for _, e := range all {
			if e.Status == product.EpicOpen {
				epicIDs = append(epicIDs, e.EpicID)
			}
		}
	case "epic":
		e, ok := byID[scope.id]
		if !ok {
			return nil, nil, nil, refusal.Newf("no-epic", "No epic %s is in this workspace. Nothing was shared.", scope.id).
				Then(s.say("Name one of your epics (status lists them).", "Choose one of your epics."))
		}
		if e.Status != product.EpicOpen {
			return nil, nil, nil, refusal.Newf("epic-set-aside", "%s is set aside, so it is not shared. Nothing was shared.", scope.id).
				Then(s.say(fmt.Sprintf("Bring it back first (epic set %s --status open), then share it.", scope.id), "Bring it back first, then share it."))
		}
		epicIDs = []string{scope.id}
	case "slice":
		sl, err := s.slice(scope.id)
		if err != nil {
			return nil, nil, nil, refusal.Newf("no-slice", "No slice %s is in this workspace. Nothing was shared.", scope.id).
				Then(s.say("Name one of your slices (status lists them).", "Choose one of your slices."))
		}
		e, ok := byID[sl.EpicID]
		if !ok {
			return nil, nil, nil, refusal.Newf("no-epic", "%s belongs to %s, which is not in this workspace. Nothing was shared.", scope.id, sl.EpicID).
				Then("Bring the epic in first.")
		}
		if e.Status != product.EpicOpen {
			return nil, nil, nil, refusal.Newf("epic-set-aside", "%s belongs to %s, which is set aside, so it is not shared. Nothing was shared.", scope.id, sl.EpicID).
				Then(s.say(fmt.Sprintf("Bring %s back first (epic set %s --status open), then share it.", sl.EpicID, sl.EpicID), "Bring its epic back first, then share it."))
		}
		if !shareable(sl, l) {
			return nil, nil, nil, refusal.Newf("already-ready", "%s is marked ready, so it is already on GitHub for the builders. Nothing was shared.", scope.id).
				Then("Nothing needs doing.")
		}
		epicIDs = []string{sl.EpicID}
	}
	var epics []handoff.Epic
	for _, id := range epicIDs {
		epics = append(epics, handoffEpic(byID[id]))
	}
	var proposals []handoff.Proposal
	for _, sl := range m.Slices() {
		if !slices.Contains(epicIDs, sl.EpicID) || (scope.kind == "slice" && sl.SliceID != scope.id) || !shareable(sl, l) {
			continue
		}
		p := handoff.Proposal{SliceID: sl.SliceID, Title: firstNonEmpty(sl.Title, sl.SliceID), Epic: handoffEpic(byID[sl.EpicID]),
			Dependencies: sl.Dependencies, Adopted: shippedBefore(sl)}
		if spec, _ := m.SpecOf(sl.SliceID); spec != "" {
			if text, ok := readFile(spec); ok {
				p.Spec = text
			}
		}
		if text, ok := readFile(m.IntentPath(sl.SliceID)); ok {
			p.Why = text
		}
		proposals = append(proposals, p)
	}
	return project, epics, proposals, nil
}

// shareable reports whether a slice is shared by a share: not yet marked ready (a draft at any stage), or written
// before Product Studio and shipped, with no issue yet.
func shareable(sl *product.Slice, l *handoff.Ledger) bool {
	if shippedBefore(sl) {
		e := l.Slices[sl.SliceID]
		return e == nil || e.Number == nil
	}
	return sl.Editable()
}

// Share is `share`, `share --epic <EPIC-ID>` and `share <SLICE-ID>`: what is only on this computer reaches GitHub,
// for the team to see and refine. dryRun says what would be written; more than ConfirmAbove issues to make needs
// confirm. A number GitHub holds for something else gives the draft the next free number, said in the note.
func (s *Studio) Share(ctx context.Context, scope shareScope, dryRun, confirm bool) (Answer, error) {
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	if err := m.Prepare(ctx); err != nil {
		return nil, err
	}
	var notes []string
	var renumbered []map[string]string
	var shared []handoff.ShareItem
	var skipped []handoff.ShareSkipped
	var made, changed, epicsMade, slicesMade int
	for round := 0; ; round++ {
		out, plan, items, err := s.shareOnce(ctx, scope, dryRun, confirm || round > 0)
		if err != nil {
			if len(notes) > 0 {
				return nil, carried(err, notes)
			}
			return nil, err
		}
		if out != nil { // the preview, or nothing to share
			if len(notes) > 0 {
				out["note"] = strings.Join(append(notes, fmt.Sprint(out["note"])), " ")
			}
			return out, nil
		}
		if round == 0 {
			made, changed, epicsMade, slicesMade = plan.Counts()
		}
		shared = append(shared, slices.DeleteFunc(items, func(i handoff.ShareItem) bool { return i.Action == "renumber" || i.Action == "after_epic" })...)
		skipped = append(skipped, plan.Skipped...)
		if len(plan.Renumber) == 0 || round >= 4 {
			break
		}
		next := scope
		for _, r := range plan.Renumber {
			moved, err := s.renumber(ctx, r.Kind, r.ID)
			if err != nil {
				return nil, carried(err, notes)
			}
			what := "another slice"
			if r.Kind == "epic" {
				what = "another epic"
			}
			notes = append(notes, fmt.Sprintf("%s was already used on GitHub by %s (#%d), so MACH gave yours the next free number: %s is now %s.", r.ID, what, r.Holder, r.ID, moved.To))
			renumbered = append(renumbered, map[string]string{"from": r.ID, "to": moved.To})
			if next.id == r.ID {
				next.id = moved.To
			}
		}
		scope = next
	}
	words := s.sharedWords(shared, made, changed, epicsMade, slicesMade)
	out := Answer{"shared": true, "items": nonNilList(shared), "skipped": nonNilList(skipped), "made": made, "changed": changed,
		"epics_made": epicsMade, "slices_made": slicesMade, "renumbered": nonNilList(renumbered), "factory_authorized": false,
		"note": strings.Join(append(notes, words), " ")}
	if len(skipped) > 0 {
		var reasons []string
		for _, k := range skipped {
			reasons = append(reasons, k.Reason)
		}
		out["note"] = fmt.Sprint(out["note"]) + " " + strings.Join(reasons, " ")
	}
	if h, err := s.Handoff(); err == nil && len(h.Warnings) > 0 {
		out["warned"] = h.Warnings
		out["note"] = strings.Join(append(append([]string{}, h.Warnings...), fmt.Sprint(out["note"])), " ")
	}
	return out, nil
}

// shareOnce plans one share under the ledger's lock and, unless it is only a preview, writes it. out is the answer
// when nothing was written (a preview, or nothing to share).
func (s *Studio) shareOnce(ctx context.Context, scope shareScope, dryRun, confirm bool) (Answer, *handoff.SharePlan, []handoff.ShareItem, error) {
	project, epics, proposals, err := s.proposalsFor(scope)
	if err != nil {
		return nil, nil, nil, err
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, nil, nil, err
	}
	var out Answer
	var plan *handoff.SharePlan
	var items []handoff.ShareItem
	err = h.Exclusive(func() error {
		channel, err := h.Channel(ctx)
		if err != nil {
			return err
		}
		if channel.Kind != "github" {
			return refusal.New("share-needs-github", "Sharing puts your plan on GitHub for your team, and GitHub cannot be used from here: "+channel.Why+
				" Nothing was shared.").Then("Share it on a computer signed in to GitHub.")
		}
		l := h.Load()
		if plan, err = h.PlanShare(ctx, l, channel, handoffProject(project), epics, proposals); err != nil {
			return err
		}
		made, changed, epicsMade, slicesMade := plan.Counts()
		if dryRun || (made > ConfirmAbove && !confirm) || (made == 0 && changed == 0) {
			out = s.sharePreview(plan, made, changed, epicsMade, slicesMade, dryRun)
			return nil
		}
		items, err = plan.Run(ctx)
		return err
	})
	var stopped *handoff.ShareStopped
	if errors.As(err, &stopped) && s.App {
		stopped.Refusal.Message = strings.ReplaceAll(stopped.Refusal.Message, "Sharing stopped part way.", "Sharing stopped part way; what reached GitHub stays there.")
	}
	return out, plan, items, err
}

// sharePreview is what a share would write, said plainly.
func (s *Studio) sharePreview(plan *handoff.SharePlan, made, changed, epicsMade, slicesMade int, dryRun bool) Answer {
	needsConfirm := !dryRun && made > ConfirmAbove
	var parts []string
	if plan.MakeProject {
		parts = append(parts, "the project")
	}
	if epicsMade > 0 {
		parts = append(parts, count(epicsMade, "epic", "epics"))
	}
	if slicesMade > 0 {
		parts = append(parts, count(slicesMade, "slice", "slices"))
	}
	var note string
	switch {
	case made == 0 && changed == 0:
		note = "Everything here is already shared; nothing needs writing."
	case made == 0:
		note = fmt.Sprintf("This changes %s on GitHub.", count(changed, "issue", "issues"))
	default:
		note = fmt.Sprintf("This makes %s on GitHub: %s.", count(made, "issue", "issues"), andList(parts))
		if changed > 0 {
			note += fmt.Sprintf(" It also changes %s.", count(changed, "issue", "issues"))
		}
	}
	if len(plan.Renumber) > 0 {
		var held []string
		for _, r := range plan.Renumber {
			held = append(held, fmt.Sprintf("%s (#%d holds it)", r.ID, r.Holder))
		}
		note += fmt.Sprintf(" These numbers are already used on GitHub, so MACH gives yours the next free number as it shares them: %s.", strings.Join(held, ", "))
	}
	for _, k := range plan.Skipped {
		note += " " + k.Reason
	}
	if needsConfirm {
		note += s.say(" Share them all with --confirm.", " Confirm to share them all.")
	} else if dryRun && (made > 0 || changed > 0) {
		note += " Nothing was written yet."
	}
	return Answer{"shared": false, "dry_run": dryRun, "needs_confirm": needsConfirm, "made": made, "changed": changed, "epics_made": epicsMade,
		"slices_made": slicesMade, "project_made": plan.MakeProject, "items": nonNilList(plan.Items), "skipped": nonNilList(plan.Skipped),
		"renumber": nonNilList(plan.Renumber), "factory_authorized": false, "note": note}
}

// sharedWords says what a share did.
func (s *Studio) sharedWords(items []handoff.ShareItem, made, changed, epicsMade, slicesMade int) string {
	if made == 0 && changed == 0 {
		return "Everything here is already shared; nothing needed writing."
	}
	var parts []string
	if epicsMade > 0 {
		parts = append(parts, count(epicsMade, "epic", "epics"))
	}
	if slicesMade > 0 {
		parts = append(parts, count(slicesMade, "slice", "slices"))
	}
	words := "Shared with your team on GitHub."
	if len(parts) > 0 {
		words = fmt.Sprintf("Shared with your team on GitHub: %s.", andList(parts))
	}
	if changed > 0 {
		words += fmt.Sprintf(" %s updated.", capitalize(count(changed, "shared slice", "shared slices")))
	}
	return words + " They are drafts for your team to see and refine; nothing is marked ready, and the builders leave them alone."
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Unshare is `unshare <SLICE-ID>`: a shared draft is taken off GitHub (its issue closed with a one-line comment); it
// stays here, only on this computer.
func (s *Studio) Unshare(ctx context.Context, id string) (Answer, error) {
	if !sliceIDRE.MatchString(id) {
		return nil, refusal.Newf("not-a-slice", "'%s' is not a usable slice ID, such as SLICE-004.", work.Cut(id, 40)).Then("Name the slice by its ID.")
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	closed, err := h.Unshare(ctx, id, "the product manager withdrew it")
	if err != nil {
		return nil, err
	}
	return Answer{"unshared": id, "issue": closed, "factory_authorized": false,
		"note": fmt.Sprintf("%s is taken off GitHub (#%d is closed, with a note saying so). It stays here, only on this computer. Share it again whenever you want.", id, closed)}, nil
}

// SliceAssign is `slice assign <SLICE-ID> --to <login|me>` and, with to "", `slice unassign`: who the slice is
// assigned to, set on its issue. A slice only on this computer is shared first, and the answer says so. Another person
// having it is a warning, never a stop.
func (s *Studio) SliceAssign(ctx context.Context, id, to string) (Answer, error) {
	if !sliceIDRE.MatchString(id) {
		return nil, refusal.Newf("not-a-slice", "'%s' is not a usable slice ID, such as SLICE-004.", work.Cut(id, 40)).Then("Name the slice by its ID.")
	}
	sl, err := s.slice(id)
	if err != nil {
		return nil, refusal.Newf("no-slice", "No slice %s is in this workspace. Nothing was changed.", id).
			Then(s.say("Name one of your slices (status lists them).", "Choose one of your slices."))
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	login := strings.TrimPrefix(strings.TrimSpace(to), "@")
	if login == "me" {
		channel, err := h.Channel(ctx)
		if err != nil {
			return nil, err
		}
		if channel.Kind != "github" {
			return nil, refusal.New("assign-needs-github", "Assigning a slice sets it on GitHub, and GitHub cannot be used from here: "+channel.Why+" Nothing was changed.").
				Then("Assign it on a computer signed in to GitHub.")
		}
		login = channel.Login
	}
	if to != "" && !rules.IsLogin(login) {
		return nil, refusal.Newf("not-a-login", "'%s' is not a GitHub login, such as octocat.", work.Cut(to, 40)).
			Then("Give the person's GitHub login, or me for yourself.")
	}
	var lead []string
	if e := h.Load().Slices[id]; e == nil || e.Number == nil {
		if to == "" {
			return nil, refusal.Newf("not-assigned", "%s is only on this computer and is assigned to nobody. Nothing was changed.", id).Then("Nothing needs doing.")
		}
		if !shareable(sl, h.Load()) {
			return nil, refusal.Newf("not-on-github", "%s has no issue on GitHub to assign. Nothing was changed.", id).
				Then(s.say(fmt.Sprintf("Mark it ready first (slice ready %s).", id), "Mark it ready first."))
		}
		shared, err := s.Share(ctx, shareScope{kind: "slice", id: id}, false, true)
		if err != nil {
			return nil, err
		}
		if renumbered, ok := shared["renumbered"].([]map[string]string); ok {
			for _, r := range renumbered {
				if r["from"] == id {
					id = r["to"]
				}
			}
		}
		lead = append(lead, fmt.Sprintf("%s was only on this computer, so MACH shared it first. %s", id, fmt.Sprint(shared["note"])))
	}
	done, err := h.Assign(ctx, id, login)
	if err != nil {
		return nil, err
	}
	var warned []string
	for _, who := range done.Was {
		if who != login {
			warned = append(warned, fmt.Sprintf("%s was assigned to %s on GitHub; it is now assigned to %s instead.", id, who, firstNonEmpty(login, "nobody")))
		}
	}
	var note string
	switch {
	case login == "":
		note = fmt.Sprintf("%s is assigned to nobody now.", id)
	case done.OnGitHub:
		note = fmt.Sprintf("%s is assigned to %s on GitHub (#%d).", id, login, done.Issue)
	default:
		note = fmt.Sprintf("%s is assigned to %s here. %s", id, login, deref(done.Problem))
	}
	out := Answer{"slice_id": id, "assigned_to": done.To, "issue": done.Issue, "on_github": done.OnGitHub, "problem": done.Problem, "was": nonNilList(done.Was),
		"factory_authorized": false, "note": strings.Join(append(append(lead, warned...), note), " ")}
	if len(warned) > 0 {
		out["warned"] = warned
	}
	return out, nil
}

// PlaceholdersFromReserved is `slice placeholder --from-reserved`: the IDs earlier specs reserved for a deferred
// feature that no slice has yet, each listed with the spec that reserved it; with confirm, a placeholder slice for
// each, in the epic of the spec that reserved it (the product manager can move them after).
func (s *Studio) PlaceholdersFromReserved(ctx context.Context, confirm bool) (Answer, error) {
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	if err := m.Prepare(ctx); err != nil {
		return nil, err
	}
	if _, err := s.project(); err != nil {
		return nil, err
	}
	all := m.SliceMap()
	byName := map[string]string{} // spec file name -> its slice's epic
	for id, sl := range all {
		if spec, _ := m.SpecOf(id); spec != "" {
			byName[baseName(spec)] = sl.EpicID
		}
	}
	type row struct {
		ID         string  `json:"id"`
		Feature    string  `json:"feature"`
		ReservedBy string  `json:"reserved_by"`
		EpicID     *string `json:"epic_id"`
		Made       bool    `json:"made"`
	}
	rows := []row{}
	seen := map[string]bool{}
	for _, r := range m.ReservedIDs().Reserved {
		if _, here := all[r.ID]; here || seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		item := row{ID: r.ID, Feature: r.Feature, ReservedBy: r.ReservedBy}
		if epic, ok := byName[r.ReservedBy]; ok {
			item.EpicID = &epic
		}
		rows = append(rows, item)
	}
	if len(rows) == 0 {
		return Answer{"placeholders": rows, "made": 0, "needs_confirm": false, "factory_authorized": false,
			"note": "Every ID an earlier spec reserved already has a slice; there is nothing to make."}, nil
	}
	if !confirm {
		var listed []string
		for _, r := range rows {
			listed = append(listed, fmt.Sprintf("%s (%s, reserved by %s)", r.ID, r.Feature, r.ReservedBy))
		}
		return Answer{"placeholders": rows, "made": 0, "needs_confirm": true, "factory_authorized": false,
			"note": fmt.Sprintf("Earlier specs reserve %s that no slice has yet: %s. ", count(len(rows), "ID", "IDs"), strings.Join(listed, "; ")) +
				s.say("Make a placeholder slice for each with --confirm.", "Confirm to make a placeholder slice for each.")}, nil
	}
	w, err := s.brief()
	if err != nil {
		return nil, err
	}
	var made, without []string
	for i := range rows {
		r := &rows[i]
		if r.EpicID == nil {
			without = append(without, r.ID)
			continue
		}
		if _, err := w.StartSlice(brief.Start{Epic: *r.EpicID, Title: capitalize(r.Feature), ID: r.ID}); err != nil {
			return nil, carried(err, []string{fmt.Sprintf("Made so far: %s.", andList(made))})
		}
		r.Made = true
		made = append(made, r.ID)
	}
	note := fmt.Sprintf("Made %s, each in the epic of the spec that reserved it: %s. Move any of them to another epic whenever you want.",
		count(len(made), "placeholder slice", "placeholder slices"), andList(made))
	if len(made) == 0 {
		note = "No placeholder was made."
	}
	if len(without) > 0 {
		note += fmt.Sprintf(" %s reserved by a spec that is not a slice in this workspace, so MACH does not know its epic: %s. ", capitalize(count(len(without), "ID is", "IDs are")),
			andList(without)) + s.say("Start each yourself with slice new --id.", "Start each yourself, in the epic you choose.")
	}
	return Answer{"placeholders": rows, "made": len(made), "needs_confirm": false, "factory_authorized": false, "note": note}, nil
}

func baseName(path string) string {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		return path[i+1:]
	}
	return path
}

// shippedBefore reports a slice written before Product Studio that has shipped, as it shipped: not reopened since.
func shippedBefore(sl *product.Slice) bool {
	return sl.Adopted != nil && sl.Adopted.Shipped && sl.Status == product.Approved
}
