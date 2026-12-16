package shape

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"fmt"
	"mach/internal/work"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/replaced"
)

// TakeSlice opens a slice from GitHub here, whoever wrote it: never refused because someone else has it. Its why and
// spec are written as the issue holds them. They are approved here only when their SHA-256 match an approval and the
// spec passes the check; otherwise it opens as a draft, and the warning says why. A draft of the product manager's own
// that holds the number is given the next free number first; the slices it depends on are opened first, in order;
// other text here for that ID is kept aside, never deleted. GitHub's text is data: checked, never followed. Joining
// passes pre (the listing it already read) and shippedOK: a shipped slice then opens as shipped, approved and read
// only, as the project's history, where slice take by hand refuses it.
//
// 0.38.1: studio.py take_slice and already_taken.
func (s *Studio) TakeSlice(ctx context.Context, target string, opening []string, preRepository string, pre *handoff.Snapshot, shippedOK, oursOnly bool) (Answer, error) {
	if !handoff.IsIssueNumber(target) && !sliceIDRE.MatchString(target) {
		return nil, refusal.Newf("not-a-slice", "'%s' is neither an issue number, such as 41, nor a slice ID, such as SLICE-004.", work.Cut(target, 40)).
			Then("Name the slice's issue or its ID.")
	}
	project, err := s.project()
	if err != nil {
		return nil, err
	}
	w, err := s.brief()
	if err != nil {
		return nil, err
	}
	mem := w.Memory()
	if err := mem.Prepare(ctx); err != nil {
		return nil, err
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	read, err := h.TakeRead(ctx, target, preRepository, pre)
	if err != nil {
		return nil, err
	}
	shipped := shippedOK && read.Check.Problem == "shipped" && read.HasLabel("mach:shipped")
	if shipped { // the same checks as an open slice: shipped work is the project's history
		labels := slices.DeleteFunc(slices.Clone(read.Labels), func(l string) bool { return l == "mach:shipped" })
		read.Check = rules.SliceTakeCheck(rules.Issue{State: "open", Labels: labels, Body: read.Body}, commentsOf(read))
	}
	check, number := read.Check, read.Number
	sliceID := target
	if check.Marker != nil {
		sliceID = check.Marker.SliceID
	}
	newWord := s.say(" (slice new)", "")
	switch check.Problem {
	case "not_ours":
		return nil, refusal.Newf("not-a-studio-slice", "Issue #%d was not written by Product Studio, so MACH cannot read a slice from it. Nothing was changed.", number).
			Then(fmt.Sprintf("To work on what it asks for, start a slice of your own%s and use the issue as its starting point.", newWord))
	case "shipped":
		return nil, refusal.Newf("shipped", "%s has already shipped as #%d. Shipped work is not changed in place, so nothing was changed.", sliceID, number).
			Then(fmt.Sprintf("To change what it does, start a new slice for the change%s: when it is marked ready, it opens a new issue.", newWord))
	}
	var warned []string
	approved := check.Problem == ""
	proposal := check.Problem == "proposed" // 0.53.0: shared before it is ready; it opens as a draft, never as approved
	if oursOnly && !approved && !proposal && !writtenByStudio(read, sliceID) {
		return nil, refusal.Newf("not-a-studio-slice", "#%d holds the marker of %s, but no approval Product Studio wrote for %s, so it is not a slice MACH brings in. It was left out.",
			number, sliceID, sliceID) // joining only (oursOnly): its words are the row's reason, which says what was done
	}
	var spec, why *string
	approver := nilIfEmpty(check.ApprovedBy)
	if approved {
		spec, why = check.Spec, check.Why
	} else {
		spec, why, approver = heldText(read)
	}
	if spec == nil || why == nil {
		return nil, refusal.Newf("no-slice-in-issue", "MACH cannot find a why and a specification in #%d, so there is no slice in it to open. Nothing was changed.", number).
			Then(fmt.Sprintf("To work on what it asks for, start a slice of your own%s and use the issue as its starting point.", newWord))
	}
	if proposal {
		if who := s.assignedElsewhere(ctx, read.Assignees); who != "" {
			warned = append(warned, fmt.Sprintf("#%d is assigned to %s on GitHub. You can refine it too; what you share next replaces what is there, "+
				"and their version stays in the issue's history.", number, who))
		}
	} else if !approved {
		lead := fmt.Sprintf("#%d has no approval for the version it holds.", number)
		if check.Problem == "edited" {
			lead = fmt.Sprintf("#%d's text was changed on GitHub after it was approved.", number)
			if approver != nil {
				lead = fmt.Sprintf("#%d's text was changed on GitHub after @%s approved it.", number, *approver)
			}
		}
		warned = append(warned, lead+" It is open here as a draft, not as approved: read it; marking it ready approves this text as yours.")
	}
	local, all, err := s.local()
	if err != nil {
		return nil, err
	}
	if _, here := local[sliceID]; here {
		if e := h.Load().Slices[sliceID]; e != nil && e.Number != nil && *e.Number == number {
			return s.alreadyTaken(ctx, h, read, sliceID, all[sliceID])
		}
	}
	if read.Epic == nil || !epicIDRE.MatchString(read.Epic.ID) {
		epicNo := 0
		if check.Marker != nil {
			epicNo = check.Marker.Epic
		}
		return nil, refusal.Newf("epic-not-ours", "The epic #%d belongs to on GitHub (#%d) was not written by Product Studio, so MACH cannot read the epic it belongs to. Nothing was changed.",
			number, epicNo).Then(fmt.Sprintf("To work on it, start a slice of your own%s under one of your epics and use the issue as its starting point.", newWord))
	}
	epicID := read.Epic.ID
	if _, err := h.FindProject(h.Load(), read.Snapshot, handoffProject(project)); err != nil { // stops only for a repository that holds a different project
		return nil, err
	}
	warned = append(warned, h.Warnings...)
	// The slices it depends on, opened here first, in order.
	dependencies, openedFirst := []string{}, []string{}
	for _, dep := range read.Depends {
		if dep.SliceID == "" {
			warned = append(warned, fmt.Sprintf("%s depends on #%d, which is not a slice Product Studio wrote, so MACH opened it without that dependency.", sliceID, dep.Issue))
			continue
		}
		depID := dep.SliceID
		if _, here := local[depID]; !here {
			if slices.Contains(opening, depID) || depID == sliceID {
				warned = append(warned, fmt.Sprintf("%s and %s depend on each other on GitHub, so MACH opened %s without that dependency.", sliceID, depID, sliceID))
				continue
			}
			first, err := s.TakeSlice(ctx, strconv.Itoa(dep.Issue), append(slices.Clone(opening), sliceID), preRepository, pre, shippedOK, oursOnly)
			if err != nil {
				warned = append(warned, fmt.Sprintf("%s depends on %s (#%d), which MACH could not open here, so %s opened without it: %s", sliceID, depID, dep.Issue, sliceID, err))
				continue
			}
			if opened, ok := first["slice_id"].(string); ok {
				depID = opened
			}
			if more, ok := first["opened_first"].([]string); ok {
				openedFirst = append(openedFirst, more...)
			}
			openedFirst = append(openedFirst, depID)
			local, all, _ = s.local()
		}
		dependencies = append(dependencies, depID)
	}
	if len(openedFirst) > 0 {
		them := "them"
		if len(openedFirst) == 1 {
			them = "it"
		}
		warned = append(warned, fmt.Sprintf("%s depends on %s, so MACH opened %s here first.", sliceID, strings.Join(openedFirst, ", "), them))
	}
	// A draft of the product manager's own holding the number, or an epic of theirs holding the epic's number: the next
	// free number when it was never saved under it; otherwise GitHub's slice opens as a new draft under the next free
	// number, linked to nothing.
	copyAs := ""
	if _, here := local[sliceID]; here {
		e := h.Load().Slices[sliceID]
		if (e == nil || e.Number == nil) && (e == nil || deref(e.Saved) != "folder") {
			moved, err := s.renumber(ctx, "slice", sliceID)
			if err != nil {
				return nil, err
			}
			warned = append(warned, fmt.Sprintf("Your draft %s is now %s, so #%d could open as %s.", sliceID, moved.To, number, sliceID))
		} else {
			if copyAs, err = s.nextSliceID(ctx); err != nil {
				return nil, err
			}
			warned = append(warned, fmt.Sprintf("%s here is your own slice, already saved under that number, so #%d opened as a new draft, %s, with its text. "+
				"It is not linked to #%d: marking it ready saves it as a new issue.", sliceID, number, copyAs, number))
		}
	}
	epics, err := s.epicMap()
	if err != nil {
		return nil, err
	}
	epicHere := epicID
	linked := h.Load().EpicNumber(epicID)
	if link := h.Load().Epics[epicID]; link == nil {
		linked = 0
	}
	if localEpic, ok := epics[epicID]; ok && linked != read.Epic.Number &&
		(linked != 0 || rules.IssueTitle(localEpic.Title) != rules.IssueTitle(read.Epic.Title)) {
		if linked == 0 {
			moved, err := s.renumber(ctx, "epic", epicID)
			if err != nil {
				return nil, err
			}
			warned = append(warned, fmt.Sprintf("Your epic %s is now %s, so #%d could open under %s.", epicID, moved.To, number, epicID))
			epics, _ = s.epicMap()
		} else {
			epicHere = mem.NextEpicID()
			if copyAs == "" {
				if copyAs, err = s.nextSliceID(ctx); err != nil {
					return nil, err
				}
			}
			warned = append(warned, fmt.Sprintf("%s here is your own epic, already saved as #%d, and #%d belongs to a different %s on GitHub (#%d). So it opened as a "+
				"new draft, %s, under a new epic, %s, with their text. It is not linked to #%d.", epicID, linked, number, epicID, read.Epic.Number, copyAs, epicHere, number))
		}
	}
	specText, whyText := *spec, *why
	if copyAs != "" {
		specText, whyText = ReplaceID(specText, sliceID, copyAs), ReplaceID(whyText, sliceID, copyAs)
		if epicHere != epicID {
			whyText = ReplaceID(whyText, epicID, epicHere)
		}
	}
	hereID := sliceID
	if copyAs != "" {
		hereID = copyAs
	}
	title := read.Title
	if title == "" {
		title = sliceID
	}
	asApproved := false
	var specRel string
	err = h.Exclusive(func() error {
		l := h.Load()
		existing, err := mem.SpecOf(hereID)
		if err != nil {
			return err
		}
		intent := mem.IntentPath(hereID)
		var aside []string
		files := map[string]string{}
		to := map[string]string{}
		for _, pair := range [][2]string{{existing, specText}, {intent, whyText}} {
			if pair[0] == "" {
				continue
			}
			if data, err := os.ReadFile(pair[0]); err == nil && string(data) != pair[1] {
				aside = append(aside, pair[0])
				files[filepath.Base(pair[0])] = string(data)
				rel, _ := filepath.Rel(s.Draft, pair[0])
				to[filepath.Base(pair[0])] = filepath.ToSlash(rel)
			}
		}
		if len(aside) > 0 {
			// Other text here for that ID that is not a draft: kept aside whole, never deleted, and GitHub's opens.
			where, err := h.KeepReplaced(hereID+"-workspace", files, replaced.Meta{What: "files", About: "other text your workspace held for " + hereID, To: to})
			if err != nil {
				return err
			}
			var rels []string
			for _, p := range aside {
				_ = os.Remove(p)
				rels = append(rels, to[filepath.Base(p)])
			}
			existing, _ = mem.SpecOf(hereID)
			warned = append(warned, fmt.Sprintf("Your workspace held other text for %s (%s). MACH kept it at %s and opened #%d's.", hereID, strings.Join(rels, ", "), where, number))
		}
		if existing == "" {
			existing = filepath.Join(s.Draft, "specs", "slices", hereID+"-"+kebab(title)+".md")
		}
		specRel, _ = filepath.Rel(s.Draft, existing)
		specRel = filepath.ToSlash(specRel)
		reason := ""
		if !approved {
			reason = check.Problem
		}
		// The issue is a slice this product handed over: the Factory's copy of it on this computer is the same slice.
		if problem := w.TakenSpecProblem(specText, existing, hereID, l.HandedOver()); problem != "" && approved {
			approved, reason = false, "check"
			warned = append(warned, fmt.Sprintf("The spec in #%d does not pass the spec check here (%s), so it is open as a draft, not as approved: "+
				"answer what is left in the interview, then mark it ready.", number, problem))
		}
		var mocks []rules.Mock
		withMocks := false
		if check.Marker != nil && len(check.Marker.Mocks) > 0 {
			mocks = check.Marker.Mocks
			ok, words, err := w.MocksForTake(sliceID, number, mocks, hereID)
			if err != nil {
				return err
			}
			withMocks = ok
			if !ok {
				if approved {
					approved, reason = false, "mocks"
				}
				warned = append(warned, words)
			}
		}
		readyLike := shipped || read.HasLabel("mach:ready") || read.HasLabel("mach:building") || read.HasLabel("mach:question")
		if copyAs == "" {
			// Recorded before the draft is written; a version opened without its approval is recorded as not approved, and why.
			saved := "withdrawn"
			if readyLike {
				saved = "github"
			}
			if proposal {
				saved = "" // never marked ready: nothing was taken back
			}
			written := &handoff.Written{Spec: rules.SHA256Hex(specText), Why: rules.SHA256Hex(whyText)}
			if withMocks {
				written.Mocks = ptr(rules.MocksSHA256(mocks))
			}
			if err := h.RecordTaken(l, read, sliceID, saved, epicID, reason, approver, written); err != nil {
				return err
			}
		}
		var newEpic *product.Epic
		if _, ok := epics[epicHere]; !ok {
			epicTitle := rules.IssueTitle(read.Epic.Title)
			if epicTitle == "" {
				epicTitle = epicHere
			}
			forWho, demo := rules.EpicAnswers(read.Epic.Body)
			newEpic = &product.Epic{EpicID: epicHere, Title: epicTitle, AcceptanceCriteria: nonNil(rules.EpicCriteria(read.Epic.Body)), For: forWho, Demo: demo}
		}
		asApproved = readyLike && approved && copyAs == ""
		jira := ""
		if check.Marker != nil {
			jira = deref(check.Marker.Jira)
		}
		opened := brief.Opened{SliceID: hereID, EpicID: epicHere, NewEpic: newEpic, Title: title, Spec: specText, Why: whyText, SpecPath: existing,
			Dependencies: dependencies, Approved: asApproved, Jira: jira}
		if withMocks {
			for _, m := range mocks {
				opened.Mocks = append(opened.Mocks, product.Mock{SHA256: m.SHA256, Format: m.Format, Width: m.Width, Height: m.Height, Bytes: m.Bytes,
					For: m.For, Binding: m.Binding, Note: m.Note})
			}
		}
		return brief.OpenSlice(s.call, mem, opened)
	})
	if err != nil {
		return nil, err
	}
	if !asApproved && !(proposal && specText == "" && whyText == "") {
		// The check decides ready_for_approval or interviewing, as slice check records it.
		if _, err := w.RecordCheck(hereID); err != nil {
			return nil, err
		}
	}
	revision := 0
	if check.Marker != nil {
		revision = check.Marker.Revision
	}
	var note string
	switch {
	case asApproved && shipped:
		note = fmt.Sprintf("%s is now in your workspace exactly as #%d holds it (version %d, approved by %s). It has shipped. To change what it does, reopen it; "+
			"marking it ready again makes a new issue that links to the shipped one.", sliceID, number, revision, check.ApprovedBy)
	case asApproved:
		note = fmt.Sprintf("%s is now in your workspace exactly as #%d holds it (version %d, approved by %s). To change it, reopen it; marking it ready again "+
			"saves a new version of the same issue.", sliceID, number, revision, check.ApprovedBy)
	case copyAs != "":
		note = fmt.Sprintf("%s is a new draft with the text of #%d. Change it as you need, and mark it ready when it is done.", copyAs, number)
	case proposal:
		note = fmt.Sprintf("%s is now in your workspace exactly as #%d holds it: a draft shared before it is ready. Refine it here; sharing it again "+
			"updates #%d, and marking it ready approves it for the builders.", sliceID, number, number)
	default:
		tail := "It is not marked ready on GitHub, so you can change it now and mark it ready when it is done."
		if read.HasLabel("mach:ready") || read.HasLabel("mach:building") || read.HasLabel("mach:question") {
			tail = "It is not approved here, so you can change it now and mark it ready when it is done."
		}
		note = fmt.Sprintf("%s is now in your workspace exactly as #%d holds it (version %d). %s", sliceID, number, revision, tail)
	}
	var stateLabel *string
	for _, name := range []string{"mach:question", "mach:shipped", "mach:building", "mach:ready", "mach:proposed"} {
		if read.HasLabel(name) {
			stateLabel = ptr(name)
			break
		}
	}
	whyRel, _ := filepath.Rel(s.Draft, mem.IntentPath(hereID))
	_, here := epics[epicHere]
	out := Answer{"taken": true, "already_in_workspace": false, "slice": s.sliceJSON(hereID), "slice_id": hereID, "issue": number,
		"url": handoff.IssueURL(read.Repository, number), "revision": revision, "approved_by": check.ApprovedBy, "approved_here": asApproved,
		"linked": copyAs == "", "state_label": stateLabel, "epic": map[string]any{"epic_id": epicHere, "issue": read.Epic.Number, "created_here": !here},
		"dependencies": dependencies, "opened_first": openedFirst, "spec": specRel, "why": filepath.ToSlash(whyRel), "editable": !asApproved,
		"factory_authorized": false, "note": strings.Join(append(append([]string{}, warned...), note), " ")}
	if len(warned) > 0 {
		out["warned"] = warned
	}
	if len(h.Replaced) > 0 {
		out["replaced"] = h.Replaced
	}
	return out, nil
}

func (s *Studio) nextSliceID(ctx context.Context) (string, error) {
	m, err := s.Memory()
	if err != nil {
		return "", err
	}
	return m.NextSliceID(), nil
}

func commentsOf(r *handoff.TakeReading) []rules.Comment {
	out := make([]rules.Comment, 0, len(r.Comments))
	for _, c := range r.Comments {
		out = append(out, rules.Comment{Login: c.Login, Body: c.Body, CreatedAt: c.CreatedAt})
	}
	return out
}

// writtenByStudio reports some approval of this slice, any version, posted by the very account it names: what only
// Product Studio writes on a slice it marked ready. A marker copied into another issue has none.
func writtenByStudio(r *handoff.TakeReading, sliceID string) bool {
	for _, c := range r.Comments {
		for _, a := range rules.Approvals(c.Body) {
			if a.SliceID == sliceID && a.By == c.Login {
				return true
			}
		}
	}
	return false
}

// heldText is the why and spec an issue holds now, approved or not, and who last approved this slice there.
func heldText(r *handoff.TakeReading) (spec, why, who *string) {
	body := strings.ReplaceAll(r.Body, "\r\n", "\n")
	sliceID := ""
	if r.Check.Marker != nil {
		sliceID = r.Check.Marker.SliceID
	}
	var bodies []string
	for _, c := range r.Comments {
		bodies = append(bodies, c.Body)
	}
	for _, a := range rules.Approvals(bodies...) {
		if a.SliceID == sliceID {
			who = ptr(a.By)
		}
	}
	if parsed := rules.ParseSliceBody(body); parsed != nil && parsed.Intact {
		return parsed.Spec, parsed.Why, who
	}
	start := strings.Index(body, rules.WhyHeading)
	if start < 0 {
		return nil, nil, who
	}
	rest := body[start+len(rules.WhyHeading):]
	heading := rules.SpecHeading
	if r.Check.Marker != nil && r.Check.Marker.Stage == rules.StageProposed {
		heading = rules.ProposalSpecHeading // 0.53.0: a shared draft changed by hand on GitHub
	}
	at := strings.Index(rest, heading)
	if at < 0 {
		return nil, nil, who
	}
	w, sp := rest[:at], rest[at+len(heading):]
	if !strings.HasSuffix(sp, "\n") {
		sp += "\n"
	}
	return &sp, &w, who
}

// alreadyTaken is slice take of a slice already opened here from that issue. Its design mocks, when it opened
// without them, are brought now.
func (s *Studio) alreadyTaken(ctx context.Context, h *handoff.Handoff, read *handoff.TakeReading, id string, work *product.Slice) (Answer, error) {
	number := read.Number
	url := handoff.IssueURL(read.Repository, number)
	var mocks []rules.Mock
	if read.Check.Marker != nil {
		mocks = read.Check.Marker.Mocks
	}
	base := Answer{"taken": false, "already_in_workspace": true, "slice": s.sliceJSON(id), "issue": number, "url": url, "factory_authorized": false,
		"note": fmt.Sprintf("%s is already in your workspace from #%d. Nothing was changed.", id, number)}
	if len(mocks) == 0 || len(work.Mocks) > 0 {
		return base, nil
	}
	w, err := s.brief()
	if err != nil {
		return nil, err
	}
	brought, words, err := w.MocksForTake(id, number, mocks, "")
	if err != nil {
		return nil, err
	}
	if !brought {
		base["warned"], base["note"] = []string{words}, fmt.Sprintf("%s is already in your workspace from #%d. %s", id, number, words)
		return base, nil
	}
	mem := w.Memory()
	// Opened without its pictures only, and everything here still the approved text: approved here as it was approved
	// there, now that the pictures match too.
	marker := read.Check.Marker
	approve := false
	if entry := h.Load().Slices[id]; read.Check.Problem == "" && entry != nil && entry.NotApproved != nil && entry.NotApproved.Why == "mocks" {
		spec, _ := mem.SpecOf(id)
		specText, _ := readText(spec)
		why, _ := readText(mem.IntentPath(id))
		if spec != "" && specText != nil && why != nil && rules.SHA256Hex(*specText) == marker.SpecSHA256 && rules.SHA256Hex(*why) == marker.WhySHA256 {
			if check, err := w.CheckSlice(id, true); err == nil && len(check.Errors) == 0 {
				approve = true
			}
		}
	}
	err = mem.Commit("Bringing the design mocks of "+id, func(tx *product.Tx) error {
		sl, err := mem.ReadSlice(id)
		if err != nil {
			return err
		}
		sl.Mocks = make([]product.Mock, len(mocks))
		for i, m := range mocks {
			sl.Mocks[i] = product.Mock{SHA256: m.SHA256, Format: m.Format, Width: m.Width, Height: m.Height, Bytes: m.Bytes, For: m.For, Binding: m.Binding, Note: m.Note}
		}
		if approve {
			spec, err := mem.SpecOf(id)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(spec)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			sl.Status, sl.SpecSHA256, sl.OpenQuestions = product.Approved, ptr(hex.EncodeToString(sum[:])), []string{}
		}
		return tx.PutSlice(sl)
	})
	if err != nil {
		return nil, err
	}
	err = h.Exclusive(func() error {
		// The pictures are not the person's text: the base takes them, and "without its pictures" no longer holds.
		l := h.Load()
		e := l.Slices[id]
		if e == nil {
			return nil
		}
		if approve {
			listed := rules.ParseSliceBody(read.Body)
			if listed == nil {
				listed = &rules.SliceBody{SliceMarkerInfo: *marker, Intact: true}
			}
			e.NotApproved = nil
			handoff.RecordVersion(e, handoff.AgreedBase(marker.Revision, &marker.SpecSHA256, &marker.WhySHA256, nilIfEmpty(marker.MocksSHA256),
				handoff.GitHubSig(listed, handoff.BodyDigest(&read.Body))), func(e *handoff.Entry) {
				e.SpecSHA256, e.WhySHA256, e.ApprovedBy, e.MocksSHA256 = ptr(marker.SpecSHA256), ptr(marker.WhySHA256), nilIfEmpty(read.Check.ApprovedBy),
					nilIfEmpty(marker.MocksSHA256)
			})
			return h.Save(l)
		}
		if e.NotApproved != nil && e.NotApproved.Why == "mocks" {
			e.NotApproved = nil
		}
		if e.Base != nil {
			b := *e.Base
			b.Mocks = ptr(rules.MocksSHA256(mocks))
			handoff.RecordVersion(e, &b, nil)
		}
		return h.Save(l)
	})
	if err != nil {
		return nil, err
	}
	base["slice"], base["mocks_brought"] = s.sliceJSON(id), true
	if approve {
		base["approved_here"] = true
		base["note"] = fmt.Sprintf("%s's design pictures arrived; it is approved as @%s approved it.", id, read.Check.ApprovedBy)
		return base, nil
	}
	base["note"] = fmt.Sprintf("%s is already in your workspace from #%d. MACH brought its design mocks now; mark it ready to approve it with them.", id, number)
	return base, nil
}

// ---- refresh ----

// Refresh reads the project as GitHub holds it once, takes it into this workspace where it lacks it (joining), then
// what changed on GitHub for what is here, the principles someone else published, the requests and the idea issues.
// It never refuses for GitHub: problems are reported in its blocks.
func (s *Studio) Refresh(ctx context.Context) (Answer, error) {
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	moves := s.FinishEpicMoves(ctx) // 0.52.0: moves waiting for GitHub first, so the read below already holds them
	h.FinishAssignments(ctx)        // 0.53.0: assignments that waited for GitHub
	out, err := s.RefreshFound(ctx, ReadGitHub(ctx, h, s.utcNow()))
	if err == nil && moves != nil {
		out["epic_moves"] = moves
	}
	return out, err
}

// RefreshFound is Refresh from what one read of GitHub found (studio.refreshed(found)): `project join` reads GitHub
// once for the join and the refresh after it.
func (s *Studio) RefreshFound(ctx context.Context, found *Found) (Answer, error) {
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	var joined jsontext.Value
	if s.Needs.Join != nil {
		if joined, err = s.Needs.Join(s.call, found, s.App); err != nil {
			return nil, err
		}
	}
	reqs, err := s.Requests()
	if err != nil {
		return nil, err
	}
	requestsBlock := reqs.Refresh(ctx, s.origins())
	local, _, err := s.local()
	if err != nil {
		return nil, err
	}
	var project *handoff.Project
	if p, err := s.project(); err == nil {
		hp := handoffProject(p)
		project = &hp
	}
	epics := map[string]handoff.Epic{}
	if all, err := s.epicMap(); err == nil {
		for id, e := range all {
			epics[id] = handoffEpic(&e)
		}
	}
	github := h.Refresh(ctx, local, project, epics, found.HandoffFound())
	lost := false
	for id, e := range h.Load().Slices {
		if e.Lost != nil && e.Lost.Closed {
			lost = true
		}
		if e.Lost != nil && e.Lost.Closed && e.Number == nil {
			if _, here := local[id]; here {
				_ = s.undoApproval(id, "Someone else marked a slice ready with the same number at the same moment, so it needs a new number and your approval again.")
			}
		}
	}
	if lost { // a slice that lost its number: its row said again, its approval withdrawn above
		if now, _, err := s.local(); err == nil {
			github.Slices = h.Load().SliceRows(now)
		}
	}
	out := Answer{"refreshed": github.Refreshed, "problem": github.Problem, "joined": joined, "requests": requestsBlock, "github": github, "factory_authorized": false}
	// Nothing here is unpublished, so nothing is lost: the newer principles another product manager published are taken.
	l := h.Load()
	if view := handoff.Principles.View(l); view.NewerElsewhere && project != nil {
		items, revision, digest, _, by, ok := handoff.Principles.SeenItems(l)
		mine, _ := s.principles()
		if ok && !principlesUnpublished(l, mine) {
			var theirs []rules.Principle
			if err := jsonUnmarshal(items, &theirs); err == nil && s.savePrinciples(theirs, "Taking the principles from GitHub") == nil &&
				h.TakeSet(handoff.Principles, revision, digest, items, nil, by) == nil {
				github.Principles = handoff.Principles.View(h.Load())
				out["github"] = github
				out["principles_taken"] = map[string]any{"revision": revision,
					"note": fmt.Sprintf("Another product manager published version %d of the principles; it was taken, since you had no unpublished changes.", revision)}
			}
		}
	}
	if mem, err := s.Memory(); err == nil { // M17 A: nothing for a project without needs
		if taken, err := brief.TakeNeeds(mem, h); err != nil {
			return nil, err
		} else if taken != nil {
			if github.Needs != nil {
				view := handoff.Needs.View(h.Load())
				github.Needs = &view
				out["github"] = github
			}
			out["needs_taken"] = taken
		}
	}
	if github.Refreshed {
		if mem, err := s.Memory(); err == nil {
			at := s.utcNow()
			_ = mem.UpdateSession(func(ss *product.Session) error { ss.RefreshedAt = &at; return nil })
		}
	}
	if b, err := s.brief(); err == nil {
		if moved := b.ShippedMoved(); len(moved) > 0 {
			out["shipped_moved"] = moved
		}
	}
	if ideas := s.RefreshIdeas(ctx); ideas != nil {
		out["ideas"] = ideas
	}
	if len(joined) > 0 && s.Needs.AfterJoin != nil {
		if out["joined"], err = s.Needs.AfterJoin(s.call, joined, out, s.App); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func jsonUnmarshal(data []byte, v any) error { return store.Unmarshal(data, v) }

// principlesUnpublished reports whether the draft principles differ from what was last published or taken.
func principlesUnpublished(l *handoff.Ledger, items []rules.Principle) bool {
	if len(items) == 0 {
		return false
	}
	record := l.Principles
	if record == nil {
		return true
	}
	return record.Run.Ptr() != nil || deref(record.SHA256) != rules.PrinciplesSHA256(items)
}

// assignedElsewhere names who an issue is assigned to on GitHub when that is not the account signed in here; "" when
// nobody else is. A warning only: another person having the work never stops anything.
func (s *Studio) assignedElsewhere(ctx context.Context, assignees []string) string {
	if len(assignees) == 0 {
		return ""
	}
	me, _ := s.GitHub.SignedIn(ctx)
	var others []string
	for _, a := range assignees {
		if a != me {
			others = append(others, a)
		}
	}
	return andList(others)
}
