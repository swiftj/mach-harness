package shape

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/replaced"
	"mach/internal/studio/shape/requests"
)

// The slice's way to engineering and back: marked ready, reopened, taken from GitHub, put in order; and the acts that
// publish to GitHub (principles, acceptance, closing a second project issue), reconcile with it, and refresh from it.
//
// 0.38.1: studio.py's cmd_slice_ready (mark_ready), cmd_slice_reopen, cmd_slice_move, cmd_slice_take (take_slice),
// cmd_slice_link, cmd_epic_link, cmd_acceptance_record, publish_principles, cmd_reconcile, refreshed and
// cmd_project_close_issue.

func (s *Studio) project() (handoff.Project, error) {
	if s.Needs.Project == nil {
		return handoff.Project{}, notJoined("the product memory (product.py)")
	}
	p, ok, err := s.Needs.Project(s.Project)
	if err != nil {
		return p, err
	}
	if !ok {
		return p, refusal.New("no-project", s.say("No project yet.", "No project yet. Define the project first.")).
			Then(s.say("Define it: project init.", "Define the project first."))
	}
	return p, nil
}

func (s *Studio) epic(id string) (Epic, error) {
	if s.Needs.Epics == nil {
		return Epic{}, notJoined("the product memory (product.py)")
	}
	all, err := s.Needs.Epics(s.Project)
	if err != nil {
		return Epic{}, err
	}
	e, ok := all[id]
	if !ok {
		return Epic{}, refusal.Newf("no-epic", "No epic %s.", id).Then("Name one of the workspace's epics.")
	}
	return e, nil
}

func (s *Studio) slice(id string) (Slice, error) {
	_, all, err := s.local()
	if err != nil {
		return Slice{}, err
	}
	if s.Needs.Slices == nil {
		return Slice{}, notJoined("the product memory (product.py)")
	}
	sl, ok := all[id]
	if !ok {
		return Slice{}, refusal.Newf("no-slice", "No slice %s.", id).Then("Name one of the workspace's slices.")
	}
	return sl, nil
}

func readFile(path string) (string, bool) {
	if path == "" {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(data), true
}

func (s *Studio) sliceJSON(id string) jsontext.Value {
	if s.Needs.SliceJSON == nil {
		return nil
	}
	v, _ := s.Needs.SliceJSON(s.Project, id)
	return v
}

// ---- slice ready ----

// SliceReady approves a slice and hands it to the builders: its GitHub issue under its epic, or the ready folder.
// Never blocked by someone else's number: when GitHub holds the slice's number (or its epic's) for someone else's
// issue, the product manager's draft gets the next free number and marking it ready carries on, in the one act.
func (s *Studio) SliceReady(ctx context.Context, id string, withoutMocks bool) (Answer, error) {
	first := ""
	if s.Needs.BeforeReady != nil {
		var err error
		if first, err = s.Needs.BeforeReady(ctx, s.Project, id, withoutMocks); err != nil {
			return nil, err
		}
	}
	result, err := s.MarkReady(ctx, id)
	if err != nil {
		return nil, err
	}
	if first != "" {
		warned, _ := result["warned"].([]string)
		result["warned"] = append([]string{first}, warned...)
		result["note"] = first + " " + fmt.Sprint(result["note"])
	}
	return result, nil
}

// MarkReady is slice ready's act; project imports ready marks several in turn through it.
func (s *Studio) MarkReady(ctx context.Context, id string) (Answer, error) {
	var done []string
	var renumbered []map[string]string
	current := id
	for {
		result, err := s.markReadyOnce(ctx, current)
		var taken *handoff.NumberTaken
		if errors.As(err, &taken) {
			if len(renumbered) >= 3 {
				return nil, carried(err, done)
			}
			next, sentence, moved, rerr := s.renumberTaken(ctx, current, taken)
			if rerr != nil {
				return nil, carried(rerr, append(done, taken.Message))
			}
			done, renumbered, current = append(done, sentence), append(renumbered, moved), next
			continue
		}
		if err != nil {
			if len(done) == 0 {
				return nil, err
			}
			return nil, carried(err, done)
		}
		if len(done) > 0 {
			result["renumbered"] = renumbered
			result["note"] = strings.Join(append(done, fmt.Sprint(result["note"])), " ")
		}
		return result, nil
	}
}

// carried is a stop after MACH already did part of the act: what was done, then what stopped and the one thing to do.
func carried(err error, done []string) error {
	r, ok := refusal.As(err)
	if !ok {
		return err
	}
	if len(done) == 0 {
		return r
	}
	return refusal.New(r.Code, strings.Join(append(append([]string{}, done...), r.Message), " ")).Then(r.Next)
}

func (s *Studio) renumberTaken(ctx context.Context, id string, taken *handoff.NumberTaken) (string, string, map[string]string, error) {
	if s.Needs.Renumber == nil {
		return "", "", nil, notJoined("renumbering drafts (studio.py renumber)")
	}
	sl, err := s.slice(id)
	if err != nil {
		return "", "", nil, err
	}
	if taken.Kind == "epic" {
		if taken.Lost && s.Needs.UndoApproval != nil {
			_ = s.Needs.UndoApproval(ctx, s.Project, id, fmt.Sprintf("Someone else saved a different epic as %s at the same moment, so the epic was given a new number.", sl.EpicID))
		}
		to, err := s.Needs.Renumber(ctx, s.Project, "epic", sl.EpicID)
		if err != nil {
			return "", "", nil, err
		}
		if h, err := s.Handoff(); err == nil {
			_ = h.ForgetEpicLost(sl.EpicID)
		}
		lead := fmt.Sprintf("%s was already used on GitHub by another epic (#%d), so ", sl.EpicID, taken.Holder)
		if taken.Lost {
			lead = taken.Message + " "
		}
		return id, fmt.Sprintf("%sMACH gave your epic the next free number: %s is now %s.", lead, sl.EpicID, to), map[string]string{"from": sl.EpicID, "to": to}, nil
	}
	if taken.Lost && s.Needs.UndoApproval != nil {
		_ = s.Needs.UndoApproval(ctx, s.Project, id, "Someone else marked a slice ready with the same number at the same moment, so it was given a new number.")
	}
	to, err := s.Needs.Renumber(ctx, s.Project, "slice", id)
	if err != nil {
		return "", "", nil, err
	}
	if h, err := s.Handoff(); err == nil {
		_ = h.RenameInOrder(id, to)
	}
	sentence := fmt.Sprintf("%s was already used on GitHub by another slice (#%d), so MACH gave your draft the next free number: %s is now %s.", id, taken.Holder, id, to)
	if taken.Lost {
		sentence = fmt.Sprintf("%s MACH gave your draft the next free number: %s is now %s.", taken.Message, id, to)
	}
	return to, sentence, map[string]string{"from": id, "to": to}, nil
}

func (s *Studio) markReadyOnce(ctx context.Context, id string) (Answer, error) {
	if s.Needs.ApprovalProblems == nil || s.Needs.CheckSlice == nil || s.Needs.Approve == nil || s.Needs.SpecPath == nil || s.Needs.IntentPath == nil {
		return nil, notJoined("the product memory and the spec check (studio.py check_slice)")
	}
	sl, err := s.slice(id)
	if err != nil {
		return nil, err
	}
	var check *SliceCheck
	switch {
	case sl.Editable:
		var problems []string
		check, problems, err = s.Needs.ApprovalProblems(ctx, s.Project, id)
		if err != nil {
			return nil, err
		}
		if len(problems) > 0 {
			// The app titles the refusal itself, so its wording is the reasons alone.
			return nil, refusal.New("not-ready", s.say(id+" cannot be marked ready yet:\n  "+strings.Join(problems, "\n  "), strings.Join(problems, "\n"))).
				Then(s.say(fmt.Sprintf("Answer what is left in the interview (slice resume %s).", id), "Answer what is left in the interview."))
		}
		if check.WidenedNow {
			// This check has just taken a small change off the light path; the interview carries on in full first.
			return Answer{"ready": false, "widened": true, "slice": s.sliceJSON(id), "small_change": check.SmallChange, "risk": check.Risk,
				"counts": check.Counts, "warnings": nonNil(check.Warnings), "factory_authorized": false,
				"note": check.WidenedReason + " It was not marked ready: it is a full slice now, and the interview carries on in full, with every " +
					"answer kept. Mark it ready again once the interview is done."}, nil
		}
	case sl.Status == handoff.Approved:
		spec, _ := s.Needs.SpecPath(s.Project, id)
		if text, ok := readFile(spec); !ok || sha(text) != sl.SpecSHA256 {
			return nil, refusal.Newf("reopen-slice", "%s's spec changed after you approved it.", id).
				Then(s.say(fmt.Sprintf("Reopen it to change it (slice reopen %s).", id), "Reopen it to change it."))
		}
		if check, err = s.Needs.CheckSlice(ctx, s.Project, id, true); err != nil {
			return nil, err
		}
	default:
		return nil, refusal.Newf("not-markable", "%s is %s; it cannot be marked ready.", id, s.state(sl.Status)).Then("Reopen it or carry on its interview.")
	}
	specPath, _ := s.Needs.SpecPath(s.Project, id)
	spec, ok1 := readFile(specPath)
	why, ok2 := readFile(s.Needs.IntentPath(s.Project, id))
	if !ok1 || !ok2 {
		return nil, refusal.Newf("unreadable", "%s's spec or why could not be read as text.", id).Then("Save them as text (UTF-8).")
	}
	epic, err := s.epic(sl.EpicID)
	if err != nil {
		return nil, err
	}
	project, err := s.project()
	if err != nil {
		return nil, err
	}
	jira := sl.Jira
	if jira == "" {
		jira = epic.Jira
	}
	var mocks []rules.Mock
	var files map[string][]byte
	if s.Needs.MocksForReady != nil {
		if mocks, files, err = s.Needs.MocksForReady(ctx, s.Project, id); err != nil {
			return nil, err
		}
	}
	var small *rules.Small
	if s.Needs.SmallRecord != nil {
		if small, err = s.Needs.SmallRecord(s.Project, id); err != nil {
			return nil, err
		}
	}
	in := handoff.Ready{SliceID: id, Title: sl.Title, Epic: handoff.Epic{EpicID: epic.EpicID, Title: epic.Title, AcceptanceCriteria: epic.AcceptanceCriteria},
		Project: project, Dependencies: sl.Dependencies, Why: why, Spec: spec, Jira: jira, Mocks: mocks, MockFiles: files, Small: small}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	var out Answer
	var saved *handoff.Saved
	var channel handoff.Channel
	err = h.Exclusive(func() error {
		l := h.Load()
		var err error
		if channel, err = h.Channel(ctx); err != nil {
			return err
		}
		if channel.Kind == "folder" {
			if e := l.Slices[id]; e != nil && e.Number != nil {
				return refusal.Newf("saved-on-github", "%s is already saved on GitHub as #%d, and GitHub cannot be used from here: %s Nothing was saved.", id, *e.Number, channel.Why).
					Then("Mark it ready again on a computer signed in to GitHub.")
			}
			var waiting []string
			for _, dep := range in.Dependencies {
				if e := l.Slices[dep]; !h.FolderPublished(l, dep) && (e == nil || deref(e.Saved) != "github") {
					waiting = append(waiting, dep)
				}
			}
			if len(waiting) > 0 {
				verb := "are"
				if len(waiting) == 1 {
					verb = "is"
				}
				return refusal.Newf("mark-ready", "%s depends on %s, which %s not ready yet.", id, strings.Join(waiting, ", "), verb).Then("Mark " + waiting[0] + " ready first.")
			}
			depends := make([]int, len(in.Dependencies))
			for i := range depends {
				depends[i] = 999999999
			}
			if body, err := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: id, Revision: 999999, Epic: 999999999, Depends: depends, Why: why, Spec: spec,
				Jira: jira, Mocks: mocks, Small: small}); err == nil && rules.Runes(body) > rules.IssueBodyLimit {
				return refusal.New("too-large", handoff.TooLarge(id, rules.Runes(body), rules.IssueBodyLimit)).Then("Split it into smaller slices.")
			}
			if sl.Status != handoff.Approved {
				if err := s.Needs.Approve(ctx, s.Project, id); err != nil {
					return err
				}
			}
			folder, revision, err := h.WriteFolder(l, in)
			if err != nil {
				return err
			}
			listed := []string{filepath.Join(folder, "spec.md"), filepath.Join(folder, "why.md"), filepath.Join(folder, "slice.json")}
			names := make([]string, 0, len(files))
			for name := range files {
				names = append(names, filepath.Join(folder, "mocks", name))
			}
			slices.Sort(names)
			rel, _ := filepath.Rel(s.Draft, folder)
			out = Answer{"ready": true, "saved_to": "folder", "slice": s.sliceJSON(id), "folder": folder, "files": append(listed, names...),
				"revision": revision, "why_folder": channel.Why, "risk": check.Risk, "counts": check.Counts, "warnings": nonNil(check.Warnings),
				"ways_on": []string{
					s.say(fmt.Sprintf("Commit the folder %s to the repository; the builders take it from the main branch.", rel),
						"Add this folder to the project's repository; the builders take it from there."),
					s.say(fmt.Sprintf("Or hand the folder to the engineer, who runs /mach product import %s. On this computer, /mach pull takes it in by itself.", folder),
						"Or hand the folder to the engineer, who brings it in with MACH. On this computer, the builders' next pull takes it in by itself.")},
				"factory_authorized": false, "note": "Approved and written to the folder. Nothing was sent to GitHub and no work has started."}
			if check.SmallChange != nil {
				out["small_change"] = check.SmallChange
			}
			return nil
		}
		plan, err := h.Prepare(ctx, l, channel, in)
		if err != nil {
			return err
		}
		if sl.Status != handoff.Approved {
			if err := s.Needs.Approve(ctx, s.Project, id); err != nil {
				return err
			}
		}
		saved, err = plan.Run(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	if out != nil {
		return out, nil
	}
	var delivery jsontext.Value
	deliveryNote := ""
	if s.Needs.MocksDeliver != nil && len(mocks) > 0 {
		delivery, deliveryNote, _ = s.Needs.MocksDeliver(ctx, s.Project, id, mocks, files)
	}
	var request any
	if sl.Origin != nil {
		if reqs, err := s.Requests(); err == nil {
			w, _ := reqs.QueueReady(ctx, *sl.Origin, id, saved.Issue)
			request = w
		}
	}
	after := "The builders take it from there; nothing has started yet."
	if h.Building != nil {
		after = fmt.Sprintf("The builders' work on version %d goes on until it leaves the line; then they take version %d.", h.Building.Revision, h.Building.ReplacedByRevision)
	}
	terminal := fmt.Sprintf("Saved to GitHub as #%d and marked ready. %s", saved.Issue, after)
	app := fmt.Sprintf("Saved to GitHub as #%d and marked ready. ", saved.Issue)
	if deliveryNote != "" {
		terminal += " " + deliveryNote
		app += deliveryNote
	} else {
		app += after
	}
	warned := h.Warned()
	note := s.say(terminal, app)
	if len(warned.Warned) > 0 {
		note = strings.Join(append(append([]string{}, warned.Warned...), note), " ")
	}
	out = Answer{"ready": true, "saved_to": "github", "slice": s.sliceJSON(id), "issue": saved.Issue, "url": saved.URL, "revision": saved.Revision,
		"follows": saved.Follows, "epic_issue": saved.EpicIssue, "project_issue": saved.ProjectIssue, "approved_by": channel.Login,
		"risk": check.Risk, "counts": check.Counts, "warnings": nonNil(check.Warnings), "request_updates": request, "factory_authorized": false, "note": note}
	if check.SmallChange != nil {
		out["small_change"] = check.SmallChange
	}
	if delivery != nil {
		out["mocks"] = delivery
	}
	if shared := s.sharedText(h); shared != nil {
		out["shared_text"] = shared
	}
	if len(warned.Warned) > 0 {
		out["warned"] = warned.Warned
	}
	if len(warned.Replaced) > 0 {
		out["replaced"] = warned.Replaced
	}
	if warned.Building != nil {
		out["building"] = warned.Building
	}
	return out, nil
}

var stateWords = map[string]string{"draft": "a draft", "interviewing": "being defined", "ready_for_approval": "ready for approval",
	"approved_for_engineering": "approved", "superseded": "replaced", "open": "open", "deferred": "set aside", "active": "active", "archived": "archived"}

func (s *Studio) state(status string) string {
	if !s.App {
		return status
	}
	if w, ok := stateWords[status]; ok {
		return w
	}
	return "in an unknown state"
}

// sharedText is what happened to the project's and epics' own text in this command, in plain words.
func (s *Studio) sharedText(h *handoff.Handoff) []map[string]any {
	seen := map[string]bool{}
	var out []map[string]any
	for _, n := range h.TextNotes {
		key := n.Target + strconv.FormatBool(n.Taken)
		if seen[key] {
			continue
		}
		seen[key] = true
		what := n.Target
		if n.Kind == "project" {
			what = "the project"
		}
		words := s.say(fmt.Sprintf("Someone else changed %s on GitHub since you last saw it, so your copy was not written there. Choose yours or theirs "+
			"(reconcile %s --take mine|theirs).", what, n.Target),
			fmt.Sprintf("Someone else changed %s on GitHub since you last saw it, so your copy was not written there. Choose yours or theirs.", what))
		if n.Taken {
			words = fmt.Sprintf("%s on GitHub (#%d) holds text someone else wrote. MACH took it into your workspace instead of writing yours over it.", capitalize(what), n.Issue)
		}
		out = append(out, map[string]any{"kind": n.Kind, "target": n.Target, "issue": n.Issue, "taken": n.Taken, "changed": n.Changed, "note": words})
	}
	return out
}

// ---- slice reopen ----

// SliceReopen takes an approved slice back to change it: off GitHub first (nothing local changes if that fails).
func (s *Studio) SliceReopen(ctx context.Context, id string) (Answer, error) {
	if s.Needs.Reopen == nil {
		return nil, notJoined("the product memory (studio.py cmd_slice_reopen)")
	}
	sl, err := s.slice(id)
	if err != nil {
		return nil, err
	}
	if sl.Status != handoff.Approved {
		return nil, refusal.Newf("not-approved", "%s is %s; only an approved slice can be reopened.", id, s.state(sl.Status)).Then("Change it in the interview instead.")
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	taken, err := h.Withdraw(ctx, id, sl.Light)
	if err != nil {
		return nil, err
	}
	if err := s.Needs.Reopen(ctx, s.Project, id, "You reopened it to change it."); err != nil {
		return nil, err
	}
	var unassessed []string
	if s.Needs.RowsOnReopen != nil {
		unassessed, _ = s.Needs.RowsOnReopen(ctx, s.Project, id)
	}
	note := "You can change it now. Mark it ready again when it is done."
	if len(unassessed) > 0 {
		note += fmt.Sprintf(" %s came with a project brought in after it was marked ready; its spec now says so ('Not assessed'). Answer them in the interview.",
			strings.Join(unassessed, ", "))
	}
	switch deref(taken.Where) {
	case "github":
		note = fmt.Sprintf("It is no longer marked ready on GitHub (#%d). ", taken.Issue) + note
		switch {
		case taken.Question:
			note += " Answer the builders' question in the interview; when you mark it ready again, the builders take the new version and plan again."
		case taken.Shipped:
			note += fmt.Sprintf(" It has already shipped, so marking it ready again makes a new issue that links to #%d.", taken.Issue)
		case taken.Building:
			note += " The builders have already started on it; when you mark it ready again they will be told it changed."
		}
	case "folder":
		note = "Its ready folder was removed. " + note
	}
	out := Answer{"reopened": true, "slice": s.sliceJSON(id), "github": taken, "note": note, "factory_authorized": false}
	if len(unassessed) > 0 {
		out["principles_not_assessed"] = unassessed
	}
	return out, nil
}

// ---- slice move ----

// SliceMove sets a slice's place among its epic's slices: saved here first; where the epic's slices are on GitHub,
// their order there is then put in place, step by step, recorded before it is tried.
func (s *Studio) SliceMove(ctx context.Context, id, before, after string, first, last bool) (Answer, error) {
	reference := before
	if reference == "" {
		reference = after
	}
	for _, named := range []string{id, reference} {
		if named != "" && !sliceIDRE.MatchString(named) {
			return nil, refusal.Newf("not-a-slice", "'%s' is not a usable slice ID, such as SLICE-004.", cut(named, 40)).Then("Name the slice by its ID.")
		}
	}
	local, _, err := s.local()
	if err != nil {
		return nil, err
	}
	epics := map[string]Epic{}
	if s.Needs.Epics != nil {
		if epics, err = s.Needs.Epics(s.Project); err != nil {
			return nil, err
		}
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	var order []string
	var epicID string
	toGitHub := false
	var l *handoff.Ledger
	err = h.Exclusive(func() error {
		l = h.Load()
		epicID = sliceEpic(l, local, id)
		if epicID == "" {
			return refusal.Newf("no-slice", "No slice %s is in this workspace or was on GitHub at the last refresh. Nothing was changed.", id).Then("Refresh, then try again.")
		}
		epic, ok := epics[epicID]
		if !ok {
			return refusal.Newf("epic-not-here", "%s belongs to %s, which is not in this workspace, so its order cannot be set here. Nothing was changed.", id, epicID).
				Then("Bring the epic in first.")
		}
		if reference != "" {
			other := sliceEpic(l, local, reference)
			switch {
			case reference == id:
				return refusal.Newf("same-slice", "%s cannot be placed before or after itself. Nothing was changed.", id).Then("Name another slice.")
			case other == "":
				return refusal.Newf("no-slice", "No slice %s is in this workspace or was on GitHub at the last refresh. Nothing was changed.", reference).Then("Refresh, then try again.")
			case other != epicID:
				return refusal.Newf("other-epic", "%s is in %s and %s is in %s. Slices are put in order only within their own epic, so nothing was changed.", id, epicID, reference, other).
					Then("Name a slice of the same epic.")
			}
		}
		order = slices.DeleteFunc(l.EffectiveOrder(local, epicID), func(x string) bool { return x == id })
		if reference != "" && !slices.Contains(order, reference) {
			return refusal.Newf("not-listed", "%s is not listed among the slices of %s. Nothing was changed.", reference, epicID).Then("Refresh, then try again.")
		}
		at := len(order)
		switch {
		case first:
			at = 0
		case last:
		default:
			at = slices.Index(order, reference)
			if after != "" {
				at++
			}
		}
		order = slices.Insert(order, at, id)
		record := l.OrderOf(epicID)
		onGitHub := 0
		for _, x := range order {
			if l.IssueOf(x) != 0 {
				onGitHub++
			}
		}
		toGitHub = onGitHub > 1 || (record.Move != nil && record.Move.State == "trying")
		if !toGitHub {
			record.Slices = order
			return h.Save(l)
		}
		channel, err := h.Channel(ctx) // refuses, changing nothing, when GitHub cannot be reached
		if err != nil {
			return err
		}
		if channel.Kind != "github" {
			return refusal.Newf("github-unreachable", "Nothing was changed. Slices of %s are saved on GitHub, and GitHub cannot be used from here: %s", epicID, channel.Why).
				Then("Move it on a computer signed in to GitHub.")
		}
		l.ForRepository(channel.Repository)
		record = l.OrderOf(epicID)
		record.Slices, record.Move = order, &handoff.Move{State: "trying", Slices: order, At: s.utcNow()}
		if err := h.Save(l); err != nil {
			return err
		}
		if f := h.Arrange(ctx, l, channel.Repository, handoff.Epic{EpicID: epicID, Title: epic.Title, AcceptanceCriteria: epic.AcceptanceCriteria}, order, id); f != nil {
			_ = h.Save(l)
			return refusal.Newf("unfinished", "The new order of %s is saved here, but putting it in place on GitHub stopped part way. %s", epicID, f.Error()).
				Then("Move it again to finish; nothing is moved twice.")
		}
		record.Move = &handoff.Move{State: "done", Slices: order, At: s.utcNow()}
		return h.Save(l)
	})
	if err != nil {
		return nil, err
	}
	rows := l.OrderRows(local, []string{epicID})
	where, note := "not_needed", fmt.Sprintf("The order of %s is saved here. Each slice takes its place on GitHub when it is marked ready.", epicID)
	if toGitHub {
		where, note = "in_place", fmt.Sprintf("The order of %s is saved, and GitHub shows it the same way. The builders take its ready slices in this order.", epicID)
	}
	return Answer{"moved": id, "epic_id": epicID, "position": slices.Index(order, id) + 1, "order": rows[0], "github": where, "factory_authorized": false, "note": note}, nil
}

// sliceEpic is the epic a slice belongs to: its draft's here, else the epic GitHub lists it under (as last read).
func sliceEpic(l *handoff.Ledger, local handoff.Local, id string) string {
	if sl, ok := local[id]; ok {
		return sl.EpicID
	}
	numbers := map[int]bool{}
	for _, row := range l.Seen.Slices[id] {
		numbers[row.EpicIssue] = true
	}
	known := map[string]int{}
	for _, e := range l.Seen.Epics {
		known[e.EpicID] = e.Number
	}
	for eid, link := range l.Epics {
		known[eid] = link.Number
	}
	for _, eid := range sortedKeys(known) {
		if numbers[known[eid]] {
			return eid
		}
	}
	return ""
}

// ---- Jira keys: identifiers only; nothing calls Jira ----

func jiraKey(value string, drop bool) (string, error) {
	if drop {
		return "", nil
	}
	key := strings.TrimSpace(value)
	if !rules.IsJiraKey(key) {
		return "", refusal.Newf("not-a-jira-key", "'%s' is not a Jira issue key.", cut(key, 60)).
			Then("Write it as Jira does: the project key in capitals, a hyphen and the number, such as ABC-123.")
	}
	return key, nil
}

// SliceLink records (or removes) the Jira issue a slice belongs to. A ready slice is reopened first, like any change.
func (s *Studio) SliceLink(ctx context.Context, id, key string, drop bool) (Answer, error) {
	if s.Needs.SetJira == nil {
		return nil, notJoined("the product memory (studio.py link_slice)")
	}
	key, err := jiraKey(key, drop)
	if err != nil {
		return nil, err
	}
	if _, err := s.Needs.SetJira(ctx, s.Project, "slice", id, key); err != nil {
		return nil, err
	}
	sl, err := s.slice(id)
	if err != nil {
		return nil, err
	}
	effective := sl.Jira
	if effective == "" {
		if e, err := s.epic(sl.EpicID); err == nil {
			effective = e.Jira
		}
	}
	lead := "No Jira key of its own"
	if key != "" {
		lead = "Linked to " + key
	}
	return Answer{"slice": s.sliceJSON(id), "jira": nilIfEmpty(effective), "factory_authorized": false,
		"note": lead + ". It is handed over with the key when you mark it ready."}, nil
}

// EpicLink records (or removes) the Jira issue an epic belongs to.
func (s *Studio) EpicLink(ctx context.Context, id, key string, drop bool) (Answer, error) {
	if s.Needs.SetJira == nil {
		return nil, notJoined("the product memory (studio.py link_epic)")
	}
	key, err := jiraKey(key, drop)
	if err != nil {
		return nil, err
	}
	ready, err := s.Needs.SetJira(ctx, s.Project, "epic", id, key)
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
	epic, _ := s.epic(id)
	return Answer{"epic": epic, "already_ready": nonNil(ready), "factory_authorized": false, "note": note}, nil
}

// ---- acceptance ----

// AcceptanceRecord records product's decision on one release of an epic: a comment from a fixed template on the
// epic's issue, bound to the release ID and its commit. Accepting needs a qualified readiness snapshot for exactly
// that release, epic and commit. Starts nothing.
func (s *Studio) AcceptanceRecord(ctx context.Context, epicID, release, commit, decisionWord, readiness string) (Answer, error) {
	switch {
	case !epicIDRE.MatchString(epicID):
		return nil, refusal.Newf("not-an-epic", "'%s' is not an epic ID, such as EPIC-001.", cut(epicID, 40)).Then("Name the epic by its ID.")
	case !rules.CommitRE.MatchString(commit):
		return nil, refusal.New("not-a-commit", s.say("--commit must be the full commit ID the release was qualified at.", "Give the full commit ID the release was checked at.")).
			Then("Give the full commit ID.")
	case !rules.ReleaseIDRE.MatchString(release):
		return nil, refusal.Newf("not-a-release", "'%s' is not a release ID.", cut(release, 80)).Then("Give the release ID engineering qualified.")
	}
	if _, err := s.epic(epicID); err != nil {
		return nil, err
	}
	if readiness == "" {
		return nil, refusal.New("no-readiness", s.say("Give the release's readiness snapshot (--readiness): a decision is recorded against the snapshot engineering shared.",
			"Add the release's readiness snapshot that engineering shared: a decision is recorded against it.")).Then("Give the readiness snapshot.")
	}
	raw, err := os.ReadFile(readiness)
	var snap struct {
		Release *struct {
			ReleaseID string `json:"release_id"`
			Commit    string `json:"commit"`
		} `json:"release"`
		Scope *struct {
			Epic *struct {
				EpicID string `json:"epic_id"`
			} `json:"epic"`
		} `json:"scope"`
		Outcome string `json:"outcome"`
	}
	if err != nil || json.Unmarshal(raw, &snap) != nil {
		return nil, refusal.Newf("unreadable", "Cannot read the readiness snapshot at %s.", readiness).Then("Give the snapshot engineering shared.")
	}
	if snap.Release == nil || snap.Release.ReleaseID != release || snap.Release.Commit != commit {
		return nil, refusal.Newf("wrong-release", "That readiness snapshot is not for release %s at %s.", release, commit[:12]).Then("Give the snapshot for this release.")
	}
	if snap.Scope == nil || snap.Scope.Epic == nil || snap.Scope.Epic.EpicID != epicID {
		return nil, refusal.Newf("wrong-epic", "Release %s was not qualified for %s.", release, epicID).Then("Give the snapshot for this epic.")
	}
	if decisionWord == "accepted" && snap.Outcome != "qualified" && snap.Outcome != "qualified_with_exceptions" {
		return nil, refusal.Newf("not-qualified", "An epic can be accepted only for a release that is qualified or qualified with exceptions; this one is %s.", snap.Outcome).
			Then("Rejecting it is always possible.")
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	var recorded *handoff.Acceptance
	err = h.Exclusive(func() error {
		var err error
		recorded, err = h.RecordAcceptance(ctx, epicID, release, commit, decisionWord, sha(string(raw)))
		return err
	})
	if err != nil {
		return nil, err
	}
	return Answer{"recorded": true, "epic_id": epicID, "release_id": release, "commit": commit, "decision": decisionWord, "readiness_outcome": snap.Outcome,
		"issue": recorded.Issue, "url": recorded.URL, "by": recorded.By, "already_recorded": recorded.AlreadyRecorded, "factory_authorized": false,
		"note": "Product's decision only, on the epic's issue. It releases and deploys nothing."}, nil
}

// ---- principles published ----

// PrinciplePublish saves the principles where the builders read them: the project's GitHub issue, or the ready
// folder. On the product manager's word.
func (s *Studio) PrinciplePublish(ctx context.Context) (Answer, error) {
	if s.Needs.Principles == nil {
		return nil, notJoined("the product memory (studio.py principles)")
	}
	project, err := s.project()
	if err != nil {
		return nil, err
	}
	items, err := s.Needs.Principles(s.Project)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, refusal.New("no-principles", "There are no principles to publish.").Then(s.say("Add one first (principle add).", "Add one first."))
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	data, _ := json.Marshal(items)
	saved, err := h.PublishSet(ctx, handoff.Principles, project, data, nil)
	if err != nil {
		return nil, err
	}
	active := 0
	for _, p := range items {
		if p.Status == "active" {
			active++
		}
	}
	out := Answer{"published": true, "saved_to": saved.SavedTo, "revision": saved.Revision, "sha256": saved.SHA256, "active": active, "factory_authorized": false}
	if saved.SavedTo == "folder" {
		rel, _ := filepath.Rel(s.Draft, saved.Folder)
		out["folder"], out["why_folder"], out["files"] = saved.Folder, saved.WhyFolder, []string{filepath.Join(saved.Folder, "principles.json")}
		out["ways_on"] = []string{s.say(fmt.Sprintf("Commit the folder %s to the repository; the builders read it from the main branch.", rel),
			"Add this folder to the project's repository; the builders read it from there."), "Slices marked ready from now on answer these principles."}
		out["note"] = "Published to the folder. Nothing was sent to GitHub and no work has started."
		return out, nil
	}
	out["issue"], out["url"], out["approved_by"] = saved.Issue, saved.URL, saved.ApprovedBy
	note := fmt.Sprintf("Published on the project's issue (#%d) as version %d. Slices marked ready from now on answer these principles.", saved.Issue, saved.Revision)
	if len(saved.Warned.Warned) > 0 {
		out["warned"], out["replaced"] = saved.Warned.Warned, saved.Warned.Replaced
		note = strings.Join(append(append([]string{}, saved.Warned.Warned...), note), " ")
	}
	out["note"] = note
	return out, nil
}

// ---- reconcile ----

// Reconcile keeps mine or takes theirs for something someone else changed on GitHub: a slice, the project's or an
// epic's text, or the principles. (The technical needs are the brief side's: Needs.)
func (s *Studio) Reconcile(ctx context.Context, artifact, take string) (Answer, error) {
	if take != "mine" && take != "theirs" {
		return nil, refusal.New("usage", "--take is mine or theirs.").Then("Say which.")
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	switch {
	case artifact == "principles":
		return s.reconcilePrinciples(h, take)
	case artifact == "project" || epicIDRE.MatchString(artifact):
		return s.reconcileText(h, artifact, take)
	case sliceIDRE.MatchString(artifact):
		l := h.Load()
		e := l.Slices[artifact]
		if !l.SliceView(artifact, nil).NewerElsewhere && (e == nil || e.Undecided == nil) {
			break
		}
		return s.reconcileSlice(ctx, h, artifact, take)
	}
	return nil, refusal.Newf("nothing-to-choose", "%s has no newer version on GitHub to choose from.", cut(artifact, 40)).Then("Refresh first if someone has just saved one.")
}

func (s *Studio) reconcilePrinciples(h *handoff.Handoff, take string) (Answer, error) {
	l := h.Load()
	view := handoff.Principles.View(l)
	items, revision, sha, _, by, ok := handoff.Principles.SeenItems(l)
	if !view.NewerElsewhere || !ok {
		return nil, refusal.New("nothing-to-choose", "There is no newer version of the principles on GitHub to choose from.").Then("Refresh first if someone has just published one.")
	}
	note := "Your principles stay as they are. Publishing them replaces the version on GitHub."
	if take == "theirs" {
		if s.Needs.SavePrinciples == nil {
			return nil, notJoined("the product memory (studio.py save_principles)")
		}
		var theirs []rules.Principle
		if err := json.Unmarshal(items, &theirs); err != nil {
			return nil, err
		}
		if err := s.Needs.SavePrinciples(s.Project, theirs, "Taking the principles from GitHub"); err != nil {
			return nil, err
		}
		if err := h.TakeSet(handoff.Principles, revision, sha, items, nil, by); err != nil {
			return nil, err
		}
		note = "Your principles now are the version from GitHub."
	} else if err := h.KeepMine(handoff.Principles, revision); err != nil {
		return nil, err
	}
	return Answer{"reconciled": "principles", "took": take, "github_version": revision, "note": note, "factory_authorized": false}, nil
}

func (s *Studio) reconcileText(h *handoff.Handoff, target, take string) (Answer, error) {
	what := target
	if target == "project" {
		what = "the project"
	}
	var row *handoff.TextChanged
	for _, r := range h.Load().TextChangedView() {
		if r.Target == target {
			row = &r
			break
		}
	}
	if row == nil {
		return nil, refusal.Newf("nothing-to-choose", "%s has no change on GitHub to choose from.", capitalize(what)).Then("Refresh first if someone has just changed it.")
	}
	kind, epicID := "epic", target
	if target == "project" {
		kind, epicID = "project", ""
	}
	note := ""
	if take == "theirs" {
		if !row.Readable {
			where := ""
			if row.URL != nil {
				where = " (" + *row.URL + ")"
			}
			return nil, refusal.Newf("reconcile", "%s on GitHub (#%d)%s is not in the form MACH writes, so MACH cannot copy it into your workspace. Nothing was changed.",
				capitalize(what), row.Issue, where).
				Then(s.say(fmt.Sprintf("Read it there and change your copy to match, then keep yours (reconcile %s --take mine): MACH writes it to GitHub the next time you mark a slice ready.", target),
					"Read it there and change your copy to match, then keep yours: MACH writes it to GitHub the next time you mark a slice ready."))
		}
		if s.Needs.AdoptText == nil {
			return nil, notJoined("the product memory (studio.py adopt_text)")
		}
		if err := s.Needs.AdoptText(s.Project, kind, epicID, *row.Theirs); err != nil {
			return nil, err
		}
		if err := h.TextTaken(kind, epicID, *row.Theirs); err != nil {
			return nil, err
		}
		note = fmt.Sprintf("Your copy of %s now is the version from GitHub.", what)
	} else {
		if err := h.TextKept(target); err != nil {
			return nil, err
		}
		next := "one of its slices ready."
		if target == "project" {
			next = "a slice ready."
		}
		note = fmt.Sprintf("Your copy of %s stays as it is. MACH writes it to GitHub the next time you mark %s", what, next)
	}
	return Answer{"reconciled": target, "took": take, "issue": row.Issue, "note": note, "factory_authorized": false}, nil
}

func (s *Studio) reconcileSlice(ctx context.Context, h *handoff.Handoff, id, take string) (Answer, error) {
	l := h.Load()
	e := l.Slices[id]
	if e == nil || e.Number == nil || l.Repo() == "" {
		return nil, refusal.Newf("nothing-to-choose", "%s has no version on GitHub to choose from.", id).Then("Refresh first.")
	}
	current, f := h.GitHub.View(ctx, l.Repo(), *e.Number)
	var marker *rules.SliceBody
	if f == nil {
		marker = rules.ParseSliceBody(current.Body)
	}
	if marker == nil {
		return nil, refusal.Newf("github-unreachable", "%s's issue could not be read, so nothing was changed. %s", id, errText(f)).Then("Try again when GitHub can be reached.")
	}
	if marker.Revision <= e.BaseRevision && e.Undecided == nil {
		return nil, refusal.Newf("nothing-to-choose", "Your draft of %s already has GitHub's latest version; there is nothing to choose.", id).Then("Carry on with it.")
	}
	if take == "mine" {
		err := h.Exclusive(func() error {
			l := h.Load()
			e := l.Slices[id]
			body := current.Body
			handoff.RecordVersion(e, handoff.AgreedBase(marker.Revision, nil, nil, nil, handoff.GitHubSig(marker, handoff.BodyDigest(&body))),
				func(e *handoff.Entry) { e.BaseRevision = marker.Revision })
			e.NotApproved = nil // kept as theirs: it is the person's own draft now
			return h.Save(l)
		})
		if err != nil {
			return nil, err
		}
		return Answer{"reconciled": id, "took": take, "github_version": marker.Revision, "approvals_withdrawn": []string{}, "factory_authorized": false,
			"note": s.say(fmt.Sprintf("Your copy of %s stays as it is. To make it the next version on GitHub, mark it ready (slice ready %s).", id, id),
				fmt.Sprintf("Your copy of %s stays as it is. To make it the next version on GitHub, mark it ready.", id))}, nil
	}
	if s.Needs.SetAside == nil {
		return nil, notJoined("joining (join.py set_aside)")
	}
	kept, err := s.Needs.SetAside(ctx, s.Project, id)
	if err != nil {
		return nil, err
	}
	taken, err := s.TakeSlice(ctx, strconv.Itoa(*e.Number), nil, "", nil, true, false)
	if err != nil {
		if s.Needs.Restore != nil && kept != "" {
			_ = s.Needs.Restore(ctx, s.Project, kept)
		}
		return nil, err
	}
	approved, _ := taken["approved_here"].(bool)
	note := ""
	if !approved {
		note = fmt.Sprintf("#%d's text was changed on GitHub after it was approved, or has no approval; it is taken as it is, as a draft. ", *e.Number)
	}
	note += fmt.Sprintf("%s now holds the version GitHub holds (version %d).", id, marker.Revision)
	out := Answer{"reconciled": id, "took": take, "github_version": marker.Revision, "approvals_withdrawn": []string{}, "approved_here": approved, "factory_authorized": false}
	if kept != "" {
		note += " Your own copy is kept at " + kept + "."
		out["kept_yours"] = kept
	}
	out["note"] = note
	return out, nil
}

func errText(f error) string {
	if f == nil {
		return "GitHub did not answer as expected."
	}
	return f.Error()
}

// ---- project close-issue ----

// ProjectCloseIssue closes one of this repository's project issues on GitHub, on the product manager's word.
func (s *Studio) ProjectCloseIssue(ctx context.Context, number string) (Answer, error) {
	n, err := strconv.Atoi(number)
	if err != nil || strconv.Itoa(n) != number || !rules.IsIssueNumber(int64(n)) {
		return nil, refusal.Newf("not-an-issue", "'%s' is not an issue number, such as 9.", cut(number, 20)).Then("Give the issue's number.")
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	closed, err := h.CloseProjectIssue(ctx, n)
	if err != nil {
		return nil, err
	}
	note := fmt.Sprintf("#%d is closed, and its text stays in its history on GitHub. ", n)
	if closed.Kept != nil {
		note += fmt.Sprintf("This repository's project is #%d.", *closed.Kept)
	} else {
		note += "MACH makes the project's issue again when you next mark a slice ready."
	}
	return Answer{"closed": closed.Closed, "kept": closed.Kept, "repository": closed.Repository, "url": closed.URL, "factory_authorized": false, "note": note}, nil
}

// ---- requests ----

func requestNumber(value string) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || strconv.Itoa(n) != value || !rules.IsIssueNumber(int64(n)) {
		return 0, refusal.Newf("not-a-request", "'%s' is not a request number, such as 42.", cut(value, 20)).Then("Give the request's number.")
	}
	return n, nil
}

// RequestNote is said with every request answer.
const RequestNote = "Requests come from GitHub issues. Picking one up only starts a draft slice; nothing is approved, sent or started."

func (s *Studio) origins() requests.Origins {
	out := requests.Origins{}
	_, all, err := s.local()
	if err != nil {
		return out
	}
	for id, sl := range all {
		if sl.Origin != nil {
			out[id] = *sl.Origin
		}
	}
	return out
}

func (s *Studio) RequestList() (Answer, error) {
	reqs, err := s.Requests()
	if err != nil {
		return nil, err
	}
	return Answer{"requests": reqs.Block(s.origins()), "note": RequestNote, "factory_authorized": false}, nil
}

func (s *Studio) RequestShow(number string) (Answer, error) {
	n, err := requestNumber(number)
	if err != nil {
		return nil, err
	}
	reqs, err := s.Requests()
	if err != nil {
		return nil, err
	}
	if !reqs.Known(n) {
		return nil, refusal.Newf("unknown-request", "No request #%d is known here.", n).Then("Refresh to see the open requests.")
	}
	// The text only fenced, and none at all for a request that does not count.
	return Answer{"request": reqs.Show(n, s.origins()), "note": RequestNote, "factory_authorized": false}, nil
}

// RequestPick starts a slice from a request: the local act completes before any GitHub write. Someone else having
// picked it up is a warning, never a refusal.
func (s *Studio) RequestPick(ctx context.Context, number, epicID, title, id string, small jsontext.Value) (Answer, error) {
	if s.Needs.StartSlice == nil {
		return nil, notJoined("the product memory (studio.py start_slice)")
	}
	n, err := requestNumber(number)
	if err != nil {
		return nil, err
	}
	reqs, err := s.Requests()
	if err != nil {
		return nil, err
	}
	rec, offline, err := reqs.CheckPick(ctx, n)
	if err != nil {
		return nil, err
	}
	also := requests.AlsoNote(rec)
	origin := requests.Origin{Kind: "github_issue", Repository: reqs.Repository(), Number: n}
	slice, sliceID, err := s.Needs.StartSlice(ctx, s.Project, NewSlice{EpicID: epicID, Title: title, ID: id, Origin: &origin, Small: small})
	if err != nil {
		return nil, err
	}
	writes, err := reqs.RecordPick(ctx, n, rec, sliceID)
	if err != nil {
		return nil, err
	}
	updates := map[string]any{"made": writes.Made, "waiting": writes.Waiting, "note": nil}
	switch {
	case writes.GaveUp > 0:
		updates["could_not_be_made"] = writes.GaveUp
		updates["note"] = "Some updates to GitHub could not be made and will not be tried again. Your slice is saved."
	case writes.Waiting > 0:
		updates["note"] = "Some updates to GitHub could not be made yet; they will be sent on the next refresh. Your slice is saved."
	}
	note := "A draft slice was started from the request. The interview still asks you every question; nothing is approved or sent."
	out := Answer{"slice": slice, "picked": true, "request": reqs.FencedFor(sliceID, origin), "github_updates": updates,
		"used_cached_request": nilIfEmpty(offline), "factory_authorized": false, "note": note}
	if also != "" {
		out["warned"], out["note"] = []string{also}, also+" "+note
	}
	return out, nil
}

// RequestLink records that a draft slice also serves a request. Only the draft changes; nothing is written to GitHub.
func (s *Studio) RequestLink(ctx context.Context, number, sliceID string) (Answer, error) {
	if s.Needs.SetOrigin == nil {
		return nil, notJoined("the product memory (studio.py cmd_request_link)")
	}
	n, err := requestNumber(number)
	if err != nil {
		return nil, err
	}
	reqs, err := s.Requests()
	if err != nil {
		return nil, err
	}
	_, repository, err := reqs.Accepted(n)
	if err != nil {
		return nil, err
	}
	sl, err := s.slice(sliceID)
	if err != nil {
		return nil, err
	}
	origin := requests.Origin{Kind: "github_issue", Repository: repository, Number: n}
	if sl.Origin != nil && (sl.Origin.Number != n || sl.Origin.Repository != repository) {
		return nil, refusal.Newf("other-request", "%s already came from another request (#%d). A slice records one request.", sliceID, sl.Origin.Number).
			Then("Start a new slice for this request.")
	}
	if err := s.Needs.SetOrigin(ctx, s.Project, sliceID, origin); err != nil {
		return nil, err
	}
	if err := reqs.RecordLink(n, sliceID); err != nil {
		return nil, err
	}
	return Answer{"linked": true, "slice": s.sliceJSON(sliceID), "request": n, "note": "Only the draft work order changed. Nothing was written to GitHub.",
		"factory_authorized": false}, nil
}

// RequestMet closes the request's issue as completed, once at least one slice made from it is approved.
func (s *Studio) RequestMet(ctx context.Context, number string) (Answer, error) {
	n, err := requestNumber(number)
	if err != nil {
		return nil, err
	}
	reqs, err := s.Requests()
	if err != nil {
		return nil, err
	}
	repository := reqs.Repository()
	_, all, err := s.local()
	if err != nil {
		return nil, err
	}
	var approved []string
	for id, sl := range all {
		if sl.Status == handoff.Approved && sl.Origin != nil && sl.Origin.NumberIn(repository) == n {
			approved = append(approved, id)
		}
	}
	slices.Sort(approved)
	if repository == "" || len(approved) == 0 {
		return nil, refusal.Newf("not-met", "Request #%d has no approved slice yet. A request is marked as met only once at least one slice made from it is approved.", n).
			Then("Mark a slice made from it ready first.")
	}
	writes, err := reqs.QueueClose(ctx, n)
	if err != nil {
		return nil, err
	}
	note := "The issue was closed on GitHub as completed."
	if writes.Made == 0 {
		note = "The issue could not be closed yet; it will be closed on the next refresh."
	}
	return Answer{"met": true, "request": n, "approved_slices": approved, "closed": writes.Made > 0, "note": note, "factory_authorized": false}, nil
}

// ---- replaced ----

func (s *Studio) ReplacedList() Answer {
	rows := replaced.List(s.Home, s.Project)
	for i := range rows {
		rows[i].Words = replaced.Words(rows[i])
	}
	note := "Nothing has been replaced, so nothing is kept."
	if len(rows) > 0 {
		word := "versions"
		if len(rows) == 1 {
			word = "version"
		}
		note = fmt.Sprintf("%d kept %s. %s", len(rows), word, s.say("Put one back with: replaced restore <name>.", "Putting one back keeps what is there now first."))
	}
	return Answer{"kept": rows, "factory_authorized": false, "note": note}
}

// ReplacedRestore puts a kept version back in one act, on the product manager's word; what is there now is kept first.
func (s *Studio) ReplacedRestore(ctx context.Context, name string) (Answer, error) {
	row, ok := replaced.Find(s.Home, s.Project, name)
	if !ok {
		return nil, refusal.Newf("not-kept", "No kept version is called '%s'.", cut(name, 80)).Then(s.say("See them with: replaced list.", "The list shows every kept version."))
	}
	folder := filepath.Join(s.Project, filepath.FromSlash(row.Where))
	files := replaced.ReadFiles(folder, row.Files)
	var mine, note string
	keep := func(name string, files map[string]string, meta replaced.Meta) error {
		if len(files) == 0 {
			return nil
		}
		where, err := replaced.Keep(s.Home, s.now(), name, files, meta)
		if err == nil {
			rel, _ := filepath.Rel(s.Project, where)
			mine = filepath.ToSlash(rel) + "/"
		}
		return err
	}
	switch row.What {
	case "slice":
		id := row.SliceID
		sl, err := s.slice(id)
		if err != nil {
			return nil, refusal.Newf("not-here", "%s is not in your workspace now, so its kept text has nowhere to go. Nothing was changed.", id).
				Then(s.say(fmt.Sprintf("Open it here first (slice take %s), then put this version back.", id), "Open it here first, then put this version back."))
		}
		if _, ok := files["spec.md"]; !ok || files["why.md"] == "" && !hasKey(files, "why.md") {
			return nil, refusal.Newf("not-restorable", "This kept version of %s holds only the issue as GitHub had it, not a why and a specification MACH can put back. Nothing was changed.", id).
				Then("Read it at " + row.Where + "issue.md.")
		}
		if s.Needs.SpecPath == nil || s.Needs.IntentPath == nil || s.Needs.CheckSlice == nil {
			return nil, notJoined("the product memory (studio.py check_slice)")
		}
		spec, _ := s.Needs.SpecPath(s.Project, id)
		intent := s.Needs.IntentPath(s.Project, id)
		now := map[string]string{}
		if t, ok := readFile(spec); ok {
			now["spec.md"] = t
		}
		if t, ok := readFile(intent); ok {
			now["why.md"] = t
		}
		if err := keep(id+"-yours", now, replaced.Meta{What: "slice", SliceID: id, From: "yours"}); err != nil {
			return nil, err
		}
		if spec == "" {
			spec = filepath.Join(s.Draft, "specs", "slices", id+"-"+kebab(sl.Title)+".md")
		}
		if err := writeText(spec, files["spec.md"]); err != nil {
			return nil, err
		}
		if err := writeText(intent, files["why.md"]); err != nil {
			return nil, err
		}
		if sl.Status == handoff.Approved && s.Needs.UndoApproval != nil {
			_ = s.Needs.UndoApproval(ctx, s.Project, id, "You put a kept version back, which replaces the text you approved.")
		}
		if _, err := s.Needs.CheckSlice(ctx, s.Project, id, true); err != nil {
			return nil, err
		}
		note = fmt.Sprintf("%s's draft now holds the kept version from %s. It is a draft, not approved: read it, then mark it ready to approve it.", id, row.Where)
	case "principles":
		if s.Needs.Principles == nil || s.Needs.SavePrinciples == nil {
			return nil, notJoined("the product memory (studio.py save_principles)")
		}
		var kept struct {
			Principles []rules.Principle `json:"principles"`
		}
		if json.Unmarshal([]byte(files["principles.json"]), &kept) != nil || kept.Principles == nil {
			return nil, refusal.Newf("unreadable", "The kept principles at %s cannot be read. Nothing was changed.", row.Where).Then("Read them there.")
		}
		current, err := s.Needs.Principles(s.Project)
		if err != nil {
			return nil, err
		}
		data, _ := json.Marshal(map[string]any{"principles": current})
		if err := keep("principles-yours", map[string]string{"principles.json": string(data) + "\n"}, replaced.Meta{What: "principles", From: "yours"}); err != nil {
			return nil, err
		}
		if err := s.Needs.SavePrinciples(s.Project, kept.Principles, "Putting kept principles back"); err != nil {
			return nil, err
		}
		note = fmt.Sprintf("Your principles now are the kept version from %s. They are not published: publish them to give them to the builders.", row.Where)
	case "files":
		now := map[string]string{}
		for name, rel := range row.To {
			path := filepath.Join(s.Draft, filepath.FromSlash(rel))
			if t, ok := readFile(path); ok && t != files[name] {
				now[name] = t
			}
		}
		to := map[string]string{}
		for name := range now {
			to[name] = row.To[name]
		}
		if err := keep("workspace-yours", now, replaced.Meta{What: "files", About: "files your workspace held", To: to}); err != nil {
			return nil, err
		}
		var places []string
		for _, name := range sortedKeys(row.To) {
			if text, ok := files[name]; ok {
				if err := writeText(filepath.Join(s.Draft, filepath.FromSlash(row.To[name])), text); err != nil {
					return nil, err
				}
			}
			places = append(places, row.To[name])
		}
		note = fmt.Sprintf("The kept files from %s are back in your workspace: %s.", row.Where, strings.Join(places, ", "))
	case "needs":
		return nil, notJoined("the technical needs (needs.py)")
	default:
		return nil, refusal.Newf("not-restorable", "The version kept at %s is text MACH cannot put back by itself (the project's issue as GitHub had it). Nothing was changed.", row.Where).
			Then("Read it there, and change your project to match if you want it.")
	}
	out := Answer{"restored": row.Name, "what": row.What, "factory_authorized": false}
	if mine != "" {
		out["kept_yours"] = mine
		note += " What you had is kept at " + mine + "."
	}
	out["note"] = note
	return out, nil
}

func hasKey(m map[string]string, k string) bool { _, ok := m[k]; return ok }

func writeText(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

var kebabRE = func() func(string) []string {
	return func(s string) []string {
		var words []string
		var cur strings.Builder
		for _, r := range strings.ToLower(s) {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				cur.WriteRune(r)
			} else if cur.Len() > 0 {
				words = append(words, cur.String())
				cur.Reset()
			}
		}
		if cur.Len() > 0 {
			words = append(words, cur.String())
		}
		return words
	}
}()

// kebab is a spec file's name from a title: its first eight words of letters and digits.
func kebab(title string) string {
	words := first(kebabRE(title), 8)
	if len(words) == 0 {
		return "slice"
	}
	return strings.Join(words, "-")
}
