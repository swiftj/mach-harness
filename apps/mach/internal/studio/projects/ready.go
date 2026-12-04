package projects

import (
	"strings"

	"mach/internal/cli"
	"mach/internal/studio/projects/archive"
)

// Marking ready, in one step, the slices that were ready in the old repository (M21, "Ready in one step"): on the
// product manager's word, each as `slice ready` marks it, dependencies first, after publishing the principles and
// technical needs that came with the project. It stops at the first refusal and always says what was done, where
// it stopped and what is left; asked again, it carries on.

// ReadyAll is `project imports ready` and `ready` in an import's answer.
type ReadyAll struct {
	PublishedFirst    []string      `json:"published_first"`
	MarkedReady       []ReadyMarked `json:"marked_ready"`
	AlreadyReady      []string      `json:"already_ready"`
	StoppedAt         *Stopped      `json:"stopped_at"`
	Left              []string      `json:"left"`
	NotReadyInSource  []string      `json:"not_ready_in_source"`
	HeldBack          []string      `json:"held_back"`
	Record            string        `json:"record,omitzero"`
	Complete          bool          `json:"complete"`
	FactoryAuthorized bool          `json:"factory_authorized"`
	Note              string        `json:"note"`
}

func (r *ReadyAll) Words() string { return r.Note }

// ReadyMarked is one slice marked ready.
type ReadyMarked struct {
	Slice    string   `json:"slice"`
	SavedTo  *string  `json:"saved_to"`
	Issue    *int     `json:"issue"`
	Folder   *string  `json:"folder"`
	Note     string   `json:"note"`
	Mocks    any      `json:"mocks"`
	Warnings []string `json:"warnings"`
}

// Stopped is where marking ready stopped and why.
type Stopped struct {
	Slice  *string `json:"slice"`
	What   string  `json:"what,omitzero"`
	Reason string  `json:"reason"`
}

// readyRecord is the import whose slices are to be marked ready: the one named, else the last one finished here.
func (s *Studio) readyRecord(which string) (*ImportRecord, error) {
	records := readRecords(s.Project)
	if len(records) == 0 {
		return nil, refuseUnchanged("No project has been brought in here, so there is nothing to mark ready.")
	}
	var chosen *ImportRecord
	if which != "" {
		for _, r := range records {
			if recordMatches(which, r) {
				chosen = r
			}
		}
		if chosen == nil {
			return nil, refuseUnchanged("No project brought in here matches '" + archive.Shown(which) + "'.")
		}
	} else {
		for _, r := range records {
			if r.finished() {
				chosen = r
			}
		}
		if chosen == nil {
			for _, r := range records {
				if r.open() {
					chosen = r
				}
			}
		}
		if chosen == nil {
			return nil, refuseUnchanged("No project brought in here has finished being brought in.")
		}
	}
	if !chosen.finished() {
		return nil, refuseUnchanged("Bringing in " + chosen.fileName() + " has not finished. Finish it first (bring the same file in again), then mark its slices ready.")
	}
	return chosen, nil
}

func failureWords(err error) string {
	words := strings.Join(strings.Fields(err.Error()), " ")
	if words == "" {
		return "it stopped"
	}
	return words
}

// readyAll marks ready every slice of the import that was ready in the old repository, still here and not
// replaced, dependencies first.
func (s *Studio) readyAll(c *cli.Call, needs Needs, which string) (*ReadyAll, error) {
	if s.unattended() {
		return nil, refuseCode(Unattended, "Marking slices ready is a product manager's act; a supervised execution does not do it. "+nothingChanged)
	}
	r, err := s.readyRecord(which)
	if err != nil {
		return nil, err
	}
	if needs.Ready.MarkReady == nil || needs.Hand.SliceView == nil {
		return nil, notJoined("marking a slice ready")
	}
	told := r.WasReady
	if told == nil { // a record from before was_ready was kept: what each slice was, as the archive's facts said
		told = map[string]bool{}
		for id, fact := range r.Facts.Slices {
			if fact.Was != nil && readyWas[*fact.Was] {
				told[id] = true
			}
		}
	}
	works := s.slices()
	chosen := map[string]obj{}
	for id, ready := range told {
		if w, ok := works[id]; ready && ok && str(w, "status") != "superseded" {
			chosen[id] = w
		}
	}
	inChosen := map[string]obj{}
	for id, w := range chosen {
		var deps []any
		for _, d := range strs(w["dependencies"]) {
			if _, ok := chosen[d]; ok {
				deps = append(deps, d)
			}
		}
		inChosen[id] = obj{"dependencies": deps}
	}
	order, _ := topological(inChosen)
	result := &ReadyAll{PublishedFirst: []string{}, MarkedReady: []ReadyMarked{}, AlreadyReady: []string{}, Left: []string{}}
	var parts, held []string
	if len(order) > 0 {
		published, stopped, words := s.publishFirst(c, needs, r)
		result.PublishedFirst = published
		result.StoppedAt = stopped
		if words != "" {
			parts = append(parts, words)
		}
	}
	marked := map[string]bool{}
	for _, id := range order {
		if result.StoppedAt != nil {
			break
		}
		w, _ := readObj(s.draftPath(relSlice(id)))
		view := needs.Hand.SliceView(s.Project, id, toValue(w))
		if str(w, "status") == "approved_for_engineering" && view.Saved && !view.Unfinished {
			result.AlreadyReady = append(result.AlreadyReady, id)
			continue
		}
		done, err := needs.Ready.MarkReady(c, id)
		if err != nil {
			slice := id
			result.StoppedAt = &Stopped{Slice: &slice, Reason: failureWords(err)}
			break
		}
		if !done.Ready {
			reason := done.Note
			if reason == "" {
				reason = id + " was not marked ready."
			}
			slice := id
			result.StoppedAt = &Stopped{Slice: &slice, Reason: reason}
			break
		}
		marked[id] = true
		result.MarkedReady = append(result.MarkedReady, ReadyMarked{Slice: id, SavedTo: done.SavedTo, Issue: done.Issue, Folder: done.Folder, Note: done.Note,
			Mocks: done.Mocks, Warnings: nonNil(done.Warnings)})
		if done.MocksHeld != "" { // the builders hold it until its design mocks are on the main branch: the slice's own words
			held = append(held, strings.Join(strings.Fields(done.MocksHeld), " "))
		}
	}
	for _, id := range order {
		if !marked[id] && !containsString(result.AlreadyReady, id) {
			result.Left = append(result.Left, id)
		}
	}
	var markedIDs []string
	for _, row := range result.MarkedReady {
		markedIDs = append(markedIDs, row.Slice)
	}
	back := map[string]string{}
	for old, now := range r.Map {
		back[now] = old
	}
	line := "Marked " + plural(len(result.MarkedReady), "slice") + " ready"
	if len(markedIDs) > 0 {
		line += " (" + listing(markedIDs) + ")"
	}
	were := "were"
	if len(order) == 1 {
		were = "was"
	}
	line += ", dependencies first, of the " + plural(len(order), "slice") + " from " + r.fileName() + " that " + were + " ready in the old repository."
	parts = append(append(parts, line), held...)
	var shipped []string
	for _, id := range markedIDs {
		if containsString(r.ShippedThere, id) {
			shipped = append(shipped, id)
		}
	}
	parts = append(parts, shippedWords(shipped, back)...)
	if len(result.AlreadyReady) > 0 {
		was := "were"
		if len(result.AlreadyReady) == 1 {
			was = "was"
		}
		parts = append(parts, listing(result.AlreadyReady)+" "+was+" already marked ready here.")
	}
	if stop := result.StoppedAt; stop != nil {
		reason := stop.Reason
		if !strings.HasSuffix(reason, ".") {
			reason += "."
		}
		if stop.Slice != nil {
			parts = append(parts, "Stopped at "+*stop.Slice+": "+reason,
				"Still to mark ready: "+listing(result.Left)+". Once that is settled, ask again and MACH carries on from "+*stop.Slice+".")
		} else { // publishing what came with the project was refused: nothing was marked ready
			parts = []string{"Stopped before marking anything ready: publishing the " + stop.What + " was refused. " + reason,
				"Still to mark ready: " + listing(result.Left) + ". Once that is settled, ask again and MACH publishes them and carries on."}
		}
	}
	for _, id := range byNumber(r.HeldBack) {
		if _, ok := works[id]; ok {
			result.HeldBack = append(result.HeldBack, id)
		}
	}
	if len(result.HeldBack) > 0 {
		was, it, each := "were", "they were", "each"
		if len(result.HeldBack) == 1 {
			was, it, each = "was", "it was", "it"
		}
		parts = append(parts, listing(result.HeldBack)+" "+was+" ready in the old repository but did not come whole, so "+it+" left out: check "+each+
			" and mark "+each+" ready yourself.")
	}
	for _, id := range byNumber(keys(slicesOf(r))) {
		w, ok := works[id]
		if ok && chosen[id] == nil && !containsString(result.HeldBack, id) && str(w, "status") != "superseded" {
			result.NotReadyInSource = append(result.NotReadyInSource, id)
		}
	}
	if len(result.NotReadyInSource) > 0 {
		was, each := "were", "each"
		if len(result.NotReadyInSource) == 1 {
			was, each = "was", "it"
		}
		parts = append(parts, listing(result.NotReadyInSource)+" "+was+" not ready in the old repository: mark "+each+" ready when you have checked it.")
	}
	result.HeldBack = nonNil(result.HeldBack)
	result.NotReadyInSource = nonNil(result.NotReadyInSource)
	result.Record = s.projectRel(r.path)
	result.Complete = result.StoppedAt == nil
	result.Note = strings.Join(parts, " ")
	return result, nil
}

// publishFirst: before marking ready, the principles and technical needs the import brought in are published, as
// they stand in this workspace now, through their own acts; only when they have changes not published, and only
// when a slice is left to mark ready. What was published, where it stopped, and the sentence.
func (s *Studio) publishFirst(c *cli.Call, needs Needs, r *ImportRecord) ([]string, *Stopped, string) {
	published := []string{}
	steps := []struct {
		key, words string
		wanted     func() bool
		act        func() error
	}{
		{"principles", "product principles", func() bool {
			return len(r.Merges.Principles) > 0 && needs.Ready.PrinciplesUnpublished != nil && needs.Ready.PrinciplesUnpublished(c)
		}, func() error {
			if needs.Ready.PublishPrinciples == nil {
				return notJoined("publishing the principles")
			}
			return needs.Ready.PublishPrinciples(c)
		}},
		{"needs", "technical needs", func() bool {
			return len(r.Merges.Needs) > 0 && needs.Ready.NeedsUnpublished != nil && needs.Ready.NeedsUnpublished(c)
		}, func() error {
			if needs.Ready.PublishNeeds == nil {
				return notJoined("publishing the technical needs")
			}
			return needs.Ready.PublishNeeds(c)
		}},
	}
	for _, step := range steps {
		if !step.wanted() {
			continue
		}
		if err := step.act(); err != nil {
			return published, &Stopped{What: step.words, Reason: failureWords(err)}, ""
		}
		published = append(published, step.key)
	}
	if len(published) == 0 {
		return published, nil, ""
	}
	var named []string
	for _, key := range published {
		if key == "principles" {
			named = append(named, "the product principles")
		} else {
			named = append(named, "the technical needs")
		}
	}
	return published, nil, "Published " + listing(named) + " first, as they stand in this workspace, so the builders have what these slices answer."
}
