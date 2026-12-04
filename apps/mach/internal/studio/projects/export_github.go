package projects

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/slice"
	"mach/internal/store"
	"mach/internal/studio/projects/archive"
	"mach/internal/studio/shape"
	"mach/internal/studio/shape/handoff"
)

// The GitHub half of project export: what GitHub holds that this workspace does not, read through the same reader and
// checks as `slice take` (handoff.ReadSliceIssue, the issue rules' take check, the spec validator), into memory.
// Nothing is written to the workspace or the hand-off record. 0.38.1: project_export._FromGitHub.

// NotIncluded is one thing GitHub holds that the archive lacks, and why.
type NotIncluded struct {
	ID     string `json:"id"`
	What   string `json:"what"`
	Issue  *int   `json:"issue"`
	Reason string `json:"reason"`
}

// Chosen is a slice both this workspace and GitHub had: which was used, and why.
type Chosen struct {
	ID    string `json:"id"`
	Used  string `json:"used"`
	Issue *int   `json:"issue"`
	Note  string `json:"note"`
}

// completed is what export takes from GitHub.
type completed struct {
	files       map[string][]byte    // archive members, already stripped
	ids         []string             // what came ("project", "principles", "needs", EPIC, SLICE)
	epics       map[string]obj       // epics read from GitHub
	slices      map[string]obj       // slices read from GitHub (work orders as `slice take` writes them)
	replaced    []string             // slices here whose newer version on GitHub the archive holds
	numbers     map[string]int       // epic or slice ID read from GitHub -> its issue
	sliceFacts  map[string]SliceFact // facts.json rows of slices read from GitHub
	notIncluded []NotIncluded
	chosen      []Chosen
	notes       []string
	logins      map[string]bool // logins GitHub's issues named, for the scan
	mocks       int
}

func newCompleted() *completed {
	return &completed{files: map[string][]byte{}, epics: map[string]obj{}, slices: map[string]obj{}, numbers: map[string]int{},
		sliceFacts: map[string]SliceFact{}, logins: map[string]bool{}}
}

func (d *completed) leave(id, what string, issue *int, reason string) {
	d.notIncluded = append(d.notIncluded, NotIncluded{ID: id, What: what, Issue: issue, Reason: reason})
}

func intPtr(n int) *int { return &n }

// fromGitHub reads, for one export, what GitHub holds.
type fromGitHub struct {
	*completed
	s            *Studio
	c            *cli.Call
	h            *handoff.Handoff
	found        *shape.Found
	ledger       *handoff.Ledger
	project      obj
	projectIssue *int
	sameRepo     bool
}

func (s *Studio) newFromGitHub(c *cli.Call, h *handoff.Handoff, found *shape.Found, ledger *handoff.Ledger, project obj, projectIssue *int) *fromGitHub {
	return &fromGitHub{completed: newCompleted(), s: s, c: c, h: h, found: found, ledger: ledger, project: project, projectIssue: projectIssue,
		sameRepo: ledger.Repo() == found.Repository}
}

// entry is this workspace's record of a slice, when the record is for this repository.
func (g *fromGitHub) entry(sliceID string) *handoff.Entry {
	if e := g.ledger.Slices[sliceID]; e != nil && g.sameRepo {
		return e
	}
	return &handoff.Entry{}
}

// sets are the principles and technical needs from the project's issue, for a workspace that has none of its own.
func (g *fromGitHub) sets(here map[string]bool) map[string]obj {
	records := map[string]obj{}
	if g.projectIssue == nil || (here["principles"] && here["needs"]) {
		return records
	}
	found, logins, err := g.h.PublishedSets(g.c, g.found.Repository, g.found.Snapshot, *g.projectIssue)
	for _, l := range logins {
		g.logins[l] = true
	}
	for _, kind := range []struct{ name, words string }{{"principles", "the product principles"}, {"needs", "the technical needs"}} {
		if here[kind.name] {
			continue
		}
		if err != nil {
			g.leave(kind.name, kind.name, g.projectIssue, sprintf("MACH could not read the approval of %s on the project's issue (#%d): %s So they are not in "+
				"the archive. Export again to try once more.", kind.words, *g.projectIssue, err.Error()))
			continue
		}
		item, ok := found[kind.name]
		if !ok {
			continue
		}
		if !item.Approved {
			g.leave(kind.name, kind.name, g.projectIssue, sprintf("The project's issue (#%d) holds %s, but not with an approval for the version it holds, so "+
				"they are not in the archive. Publishing them again gives them one.", *g.projectIssue, kind.words))
			continue
		}
		if item.ApprovedBy != "" {
			g.logins[item.ApprovedBy] = true
		}
		if kind.name == "principles" {
			var items []rules.Principle
			_ = jsonUnmarshal(item.Items, &items)
			list, _ := decodeAny([]byte(rules.PrinciplesCanonical(items)))
			records["principles"] = obj{"schema_version": 1, "project_id": str(g.project, "project_id"), "principles": list}
		} else {
			var items []rules.Need
			_ = jsonUnmarshal(item.Items, &items)
			list, _ := decodeAny([]byte(rules.NeedsCanonical(items)))
			none := []any{}
			for _, k := range rules.NeedKinds {
				if slices.Contains(item.Extra, k) {
					none = append(none, k)
				}
			}
			records["needs"] = obj{"schema_version": 1, "project_id": str(g.project, "project_id"), "needs": list, "none": none}
		}
	}
	return records
}

// epicFits is "" when the slice's epic issue is the epic the archive holds under that ID; otherwise why not.
func (g *fromGitHub) epicFits(epicIssue handoff.ProductItem, localEpics map[string]obj, githubEpics map[string]handoff.ProductItem) string {
	epicID := epicIssue.ID
	if local, ok := localEpics[epicID]; ok {
		linked := 0
		if l := g.ledger.Epics[epicID]; l != nil && g.sameRepo {
			linked = l.Number
		}
		if linked == epicIssue.Number {
			return ""
		}
		if linked == 0 && rules.IssueTitle(str(local, "title")) == rules.IssueTitle(epicIssue.Title) {
			return ""
		}
		return sprintf("belongs to %s on GitHub (#%d), and %s here is a different epic. ", epicID, epicIssue.Number, epicID) +
			g.s.say("Give your epic a new number (epic renumber "+epicID+"), then export again.", "Give your epic a new number, then export again.")
	}
	if chosen, ok := githubEpics[epicID]; ok && chosen.Number != epicIssue.Number {
		return sprintf("belongs to %s on GitHub (#%d), and another epic on GitHub (#%d) holds %s too. The archive holds #%d as %s. Closing #%d on GitHub "+
			"changes nothing in your work; to bring this slice too, open it here and mark it ready under its own epic, then export again.",
			epicID, epicIssue.Number, chosen.Number, epicID, chosen.Number, epicID, epicIssue.Number)
	}
	return ""
}

var githubProblems = map[string]string{
	"not_ours": "%s: issue #%d is not in the form Product Studio writes, so it is not in the archive.",
	"edited": "%s: the text of #%d was changed on GitHub after it was approved, so it is not in the archive. Open it here (it opens as a draft), read it " +
		"and mark it ready to approve this version; then export again.",
	"no_approval": "%s: #%d has no approval for the version it holds, so it is not in the archive. Open it here (it opens as a draft), read it and mark " +
		"it ready to approve this version; then export again.",
}

func problemWords(problem, sliceID string, number int) string {
	format, ok := githubProblems[problem]
	if !ok {
		format = githubProblems["not_ours"]
	}
	return sprintf(format, sliceID, number)
}

// held is one slice issue read now that passed the take checks.
type held struct {
	marker    *rules.SliceMarkerInfo
	spec, why string
	title     string
	name      string // the spec's file name
	epicIssue handoff.ProductItem
	depends   []string
	readyLike bool
	was       string
	number    int
	closed    bool
}

func kebabOf(title string) string {
	words := regexp.MustCompile(`[a-z0-9]+`).FindAllString(strings.ToLower(title), -1)
	if len(words) > 8 {
		words = words[:8]
	}
	if len(words) == 0 {
		return "slice"
	}
	return strings.Join(words, "-")
}

// vet is the take checks for one slice issue read now: why it cannot be in the archive ("" when it can), and what it
// holds.
func (g *fromGitHub) vet(read *handoff.TakeReading, sliceID, specName string) (string, *held) {
	check, number := read.Check, read.Number
	// Shipped is what the Factory says with mach:shipped; an issue closed without it was closed by a person, not built.
	// Both are checked as `slice take` checks an open one.
	shipped := read.HasLabel("mach:shipped")
	closed := !shipped && (strings.EqualFold(read.State, "closed") || check.Problem == "shipped")
	if check.Problem == "shipped" { // shipped work is not opened as a draft, but it is the project's: the same checks
		labels := slices.DeleteFunc(slices.Clone(read.Labels), func(l string) bool { return l == "mach:shipped" })
		check = rules.SliceTakeCheck(rules.Issue{State: "open", Labels: labels, Body: read.Body}, commentsOf(read))
	}
	if check.Problem != "" {
		return problemWords(check.Problem, sliceID, number), nil
	}
	marker := check.Marker
	if marker == nil || marker.SliceID != sliceID {
		return problemWords("not_ours", sliceID, number), nil
	}
	if check.ApprovedBy != "" {
		g.logins[check.ApprovedBy] = true
	}
	for _, c := range read.Comments {
		if c.Login != "" {
			g.logins[c.Login] = true
		}
	}
	if read.Epic == nil || !epicIDRE.MatchString(read.Epic.ID) {
		return sprintf("%s: the epic #%d belongs to on GitHub (#%d) was not written by Product Studio, so the slice is not in the archive.",
			sliceID, number, marker.Epic), nil
	}
	depends := []string{}
	for _, d := range read.Depends {
		if d.SliceID == "" {
			return sprintf("%s depends on #%d, which is not a slice Product Studio wrote, so it is not in the archive.", sliceID, d.Issue), nil
		}
		depends = append(depends, d.SliceID)
	}
	spec, why := "", ""
	if check.Spec != nil {
		spec = *check.Spec
	}
	if check.Why != nil {
		why = *check.Why
	}
	title := read.Title
	if title == "" {
		title = sliceID
	}
	name := specName
	if name == "" {
		name = sliceID + "-" + kebabOf(title) + ".md"
	}
	specPath := g.s.draftPath("specs/slices/" + name)
	others := specsSharingIDs(g.s.Project, specPath, append(g.ledger.HandedOver(), sliceID))
	findings, model := slice.Analyze(spec, name, slice.Options{Others: others, Ready: true})
	var errs []string
	for _, f := range findings {
		if f.Severity == "error" {
			errs = append(errs, f.Message+" ["+f.Rule+"]")
		}
	}
	if model == nil || model.SliceID != sliceID {
		named := ""
		if model != nil {
			named = model.SliceID
		}
		errs = append(errs, "the spec's title names "+named+", not "+sliceID)
	}
	if len(errs) > 0 || (model != nil && len(model.OpenQuestions) > 0) {
		first := "it has open questions"
		if len(errs) > 0 {
			first = errs[0]
		}
		return sprintf("%s: the spec in #%d does not pass the spec check (%s), so it is not in the archive.", sliceID, number, first), nil
	}
	readyLike := shipped || (!closed && (read.HasLabel("mach:ready") || read.HasLabel("mach:building") || read.HasLabel("mach:question")))
	was := "interviewing"
	switch {
	case shipped:
		was = "shipped"
	case closed:
		was = "interviewing"
	case read.HasLabel("mach:question"):
		was = "question"
	case read.HasLabel("mach:building"):
		was = "being_built"
	case read.HasLabel("mach:ready"):
		was = "ready_to_build"
	}
	return "", &held{marker: marker, spec: spec, why: why, title: title, name: name, epicIssue: *read.Epic, depends: depends, readyLike: readyLike,
		was: was, number: number, closed: closed}
}

func commentsOf(read *handoff.TakeReading) []rules.Comment {
	out := make([]rules.Comment, 0, len(read.Comments))
	for _, c := range read.Comments {
		out = append(out, rules.Comment{Login: c.Login, Body: c.Body})
	}
	return out
}

// unit is the archive members of one slice read from GitHub, its work order as `slice take` writes it, and why its
// design mocks are left out ("" when they are not).
func (g *fromGitHub) unit(sliceID string, hd *held, ref string, here bool) (map[string][]byte, obj, string) {
	status := "interviewing"
	var specSum any
	if hd.readyLike {
		status = "approved_for_engineering"
		specSum = sha([]byte(hd.spec))
	}
	deps := []any{}
	for _, d := range hd.depends {
		deps = append(deps, d)
	}
	work := obj{"schema_version": 1, "slice_id": sliceID, "project_id": str(g.project, "project_id"), "epic_id": hd.epicIssue.ID, "revision": 1,
		"title": hd.title, "status": status, "dependencies": deps, "open_questions": []any{}, "spec_path": "specs/slices/" + hd.name, "spec_sha256": specSum}
	if hd.marker.Jira != nil && *hd.marker.Jira != "" {
		work["tracking"] = obj{"jira": *hd.marker.Jira}
	}
	unit := map[string][]byte{"workspace/specs/slices/" + hd.name: []byte(hd.spec), "workspace/product/intents/" + sliceID + ".md": []byte(hd.why)}
	mocksLeft := ""
	if items := hd.marker.Mocks; len(items) > 0 {
		pictures := map[string][]byte{}
		for _, item := range items {
			name := rules.MockFileName(item)
			data := g.s.picture(g.c, ref, sliceID, name)
			if data == nil || rules.CheckMockFile(item, data) != "" {
				where := "On the computer where it was marked ready, commit product/ready/" + sliceID + "/mocks/ to the main branch; then fetch here and export again."
				if here {
					where = "Commit product/ready/" + sliceID + "/mocks/ to the main branch, fetch it here, then export again."
				}
				mocksLeft = sprintf("%s's design mocks are not in the archive: the picture %s is not on %s in this copy of the repository, or is not the approved "+
					"one. %s is in the archive without them. %s", sliceID, first12(item.SHA256), ref, sliceID, where)
				break
			}
			pictures["workspace/product/mocks/"+sliceID+"/"+name] = data
		}
		if mocksLeft == "" {
			list, _ := decodeAny(canonical(items))
			work["mocks"] = list
			for member, data := range pictures {
				unit[member] = data
			}
		}
	}
	work = clone(work)
	unit["workspace/product/slices/"+sliceID+".json"] = canonical(stripped("slice", work))
	return unit, work, mocksLeft
}

// complete is every slice and epic GitHub holds that the archive does not, in dependency order; and, for a slice here
// that someone else saved a newer version of on GitHub, that version when this workspace's is the approved one (yours
// stays when you changed it). sliceNow gives a local slice's spec and why SHA-256 as they are now.
func (g *fromGitHub) complete(local, localEpics map[string]obj, sliceNow func(string) (string, string), specNames map[string]string, changedHere []string) {
	githubEpics := map[string]handoff.ProductItem{}
	for id, item := range g.found.ChosenEpics() {
		if _, here := localEpics[id]; !here {
			githubEpics[id] = item
		}
	}
	byID := map[string][]handoff.SliceItem{}
	for _, item := range g.found.Snapshot.Slices {
		byID[item.Marker.SliceID] = append(byID[item.Marker.SliceID], item)
	}
	type want struct {
		number   int
		specName string
	}
	wanted := map[string]want{}
	clashed := map[string]bool{} // slices here that are not the slice GitHub holds under the same ID
	for _, sliceID := range keys(byID) {
		items := byID[sliceID]
		var numbers []int
		for _, item := range items {
			numbers = append(numbers, item.Number)
		}
		entry := g.entry(sliceID)
		if _, here := local[sliceID]; !here {
			best, bestWaiting := 0, 0
			for _, item := range items {
				best = max(best, item.Number)
				if item.State == "open" && !item.HasLabel("mach:shipped") {
					bestWaiting = max(bestWaiting, item.Number)
				}
			}
			if bestWaiting != 0 {
				best = bestWaiting
			}
			wanted[sliceID] = want{number: best}
			continue
		}
		own := 0
		if entry.Number != nil && slices.Contains(numbers, *entry.Number) {
			own = *entry.Number
		}
		if own == 0 {
			if (entry.Number != nil && *entry.Number != 0) || entry.TakenAt != nil {
				continue // handed over from here; its issue is not among GitHub's now, so nothing there is newer
			}
			issue := slices.Max(numbers)
			clashed[sliceID] = true
			g.leave(sliceID, "slice", intPtr(issue), sprintf("Two different slices use the number %s: your draft here and #%d on GitHub. The archive holds the "+
				"one from this workspace. Giving your draft a new number in Product Studio ", sliceID, issue)+g.s.say("(slice renumber "+sliceID+") ", "")+
				"lets both come; then export again.")
			continue
		}
		if slices.Contains(changedHere, sliceID) {
			continue // approved here, then changed: the archive holds this workspace's text as a draft
		}
		var item handoff.SliceItem
		for _, it := range items {
			if it.Number == own {
				item = it
			}
		}
		specNow, whyNow := sliceNow(sliceID)
		if item.Marker.SpecSHA256 == specNow && item.Marker.WhySHA256 == whyNow {
			continue
		}
		base := entry.BaseRevision
		if entry.Revision != nil && *entry.Revision != 0 {
			base = *entry.Revision
		}
		newer := item.Marker.Revision > base
		if editableStatus(str(local[sliceID], "status")) {
			if newer {
				g.chosen = append(g.chosen, Chosen{ID: sliceID, Used: "here", Issue: intPtr(own), Note: sprintf("Someone else saved a newer version of %s on "+
					"GitHub (version %d, #%d); you have changed %s here, so the archive holds your draft.", sliceID, item.Marker.Revision, own, sliceID)})
			}
			continue
		}
		if newer {
			wanted[sliceID] = want{number: own, specName: specNames[sliceID]}
		} else {
			g.chosen = append(g.chosen, Chosen{ID: sliceID, Used: "here", Issue: intPtr(own), Note: sprintf("%s's text on GitHub (#%d) is not the version "+
				"approved here, so the archive holds the approved version from this workspace.", sliceID, own)})
		}
	}

	reads := map[string]*held{}
	for _, sliceID := range keys(wanted) {
		w := wanted[sliceID]
		read, err := g.h.ReadSliceIssue(g.c, g.found.Repository, g.found.Snapshot, w.number)
		if err != nil {
			g.keepOrLeave(sliceID, w.number, sprintf("%s (#%d) could not be read from GitHub just now, so it is not in the archive. Export again to try once more.",
				sliceID, w.number), local)
			continue
		}
		reason, hd := g.vet(read, sliceID, w.specName)
		if reason == "" {
			if why := g.epicFits(hd.epicIssue, localEpics, githubEpics); why != "" {
				reason = sliceID + " " + why
			}
		}
		if reason != "" {
			g.keepOrLeave(sliceID, w.number, reason, local)
			continue
		}
		reads[sliceID] = hd
	}

	repos := []string{}
	if g.found.Repository != "" {
		repos = []string{g.found.Repository}
	}
	scanner := g.s.scanner(g.c, repos, keys(g.logins))
	ref := g.s.mainRef(g.c)
	type epicUnit struct {
		unit   map[string][]byte
		record obj
	}
	epicUnits := map[string]epicUnit{}
	badEpics := map[string]string{}
	for _, epicID := range keys(githubEpics) {
		item := githubEpics[epicID]
		record := epicRecordOf(epicID, str(g.project, "project_id"), item)
		unit := map[string][]byte{"workspace/product/epics/" + epicID + ".json": canonical(stripped("epic", record))}
		if member, words := unitFinding(scanner, unit); member != "" {
			badEpics[epicID] = sprintf("%s's record, as GitHub holds it (#%d), %s. The archive must not, so %s and its slices from GitHub are not in it. Change "+
				"it on the computer where it was written and mark one of its slices ready again, then export again.", epicID, item.Number, words, epicID)
			g.leave(epicID, "epic", intPtr(item.Number), badEpics[epicID])
			continue
		}
		epicUnits[epicID] = epicUnit{unit, record}
		g.numbers[epicID] = item.Number
	}

	type sliceUnit struct {
		unit      map[string][]byte
		work      obj
		mocksLeft string
		hd        *held
	}
	units := map[string]sliceUnit{}
	for _, sliceID := range keys(reads) {
		hd := reads[sliceID]
		epicID := hd.epicIssue.ID
		if _, bad := badEpics[epicID]; bad {
			g.keepOrLeave(sliceID, hd.number, sprintf("%s belongs to %s, which is not in the archive (see %s).", sliceID, epicID, epicID), local)
			continue
		}
		_, here := local[sliceID]
		unit, work, mocksLeft := g.unit(sliceID, hd, ref, here)
		if member, words := unitFinding(scanner, unit); member != "" {
			what, _ := described(member)
			g.keepOrLeave(sliceID, hd.number, sprintf("%s, as GitHub holds it (#%d), %s. The archive must not, so %s from GitHub is not in it. Change it on the "+
				"computer where it was written and mark it ready again, then export again.", what, hd.number, words, sliceID), local)
			continue
		}
		units[sliceID] = sliceUnit{unit, work, mocksLeft, hd}
	}

	// Dependency order: a slice comes in once everything it depends on is in the archive; one that depends on a slice
	// that is not stays out, and says which.
	included := map[string]bool{}
	for id := range local {
		if !clashed[id] {
			included[id] = true
		}
	}
	pending := map[string]sliceUnit{}
	for id, u := range units {
		pending[id] = u
	}
	for len(pending) > 0 {
		moved := false
		for _, sliceID := range keys(pending) {
			u, ok := pending[sliceID]
			if !ok {
				continue
			}
			deps := strs(u.work["dependencies"])
			var missing []string
			ready := true
			for _, d := range deps {
				_, waiting := pending[d]
				if !included[d] && !waiting {
					missing = append(missing, d)
				}
				if !included[d] {
					ready = false
				}
			}
			if len(missing) > 0 {
				delete(pending, sliceID)
				g.keepOrLeave(sliceID, u.hd.number, sprintf("%s depends on %s, which is not in the archive, so %s from GitHub is not either.", sliceID, missing[0], sliceID), local)
				moved = true
			} else if ready {
				delete(pending, sliceID)
				g.take(sliceID, u.unit, u.work, u.mocksLeft, u.hd, local)
				included[sliceID] = true
				moved = true
			}
		}
		if !moved {
			for _, sliceID := range keys(pending) {
				g.keepOrLeave(sliceID, pending[sliceID].hd.number, sprintf("%s depends on slices that depend on it in turn, so it is not in the archive.", sliceID), local)
			}
			break
		}
	}
	for _, epicID := range keys(epicUnits) {
		for member, data := range epicUnits[epicID].unit {
			g.files[member] = data
		}
		g.epics[epicID] = epicUnits[epicID].record
		g.ids = append(g.ids, epicID)
	}
}

// keepOrLeave: a slice GitHub holds that cannot come from there is not in the archive, or, when this workspace has
// it, kept from here.
func (g *fromGitHub) keepOrLeave(sliceID string, number int, reason string, local map[string]obj) {
	if _, here := local[sliceID]; here {
		g.chosen = append(g.chosen, Chosen{ID: sliceID, Used: "here", Issue: intPtr(number), Note: sprintf("Someone else saved a newer version of %s on "+
			"GitHub (#%d), but it could not be taken: %s The archive holds the version in this workspace.", sliceID, number, reason)})
		return
	}
	g.leave(sliceID, "slice", intPtr(number), reason)
}

func (g *fromGitHub) take(sliceID string, unit map[string][]byte, work obj, mocksLeft string, hd *held, local map[string]obj) {
	if _, here := local[sliceID]; here {
		g.replaced = append(g.replaced, sliceID)
		g.chosen = append(g.chosen, Chosen{ID: sliceID, Used: "github", Issue: intPtr(hd.number), Note: sprintf("Someone else saved a newer version of %s on "+
			"GitHub (version %d, #%d); the archive holds that version, since yours here was not changed.", sliceID, hd.marker.Revision, hd.number)})
	}
	for member, data := range unit {
		g.files[member] = data
	}
	g.slices[sliceID] = work
	g.numbers[sliceID] = hd.number
	g.ids = append(g.ids, sliceID)
	g.mocks += len(list(work, "mocks"))
	if mocksLeft != "" {
		g.leave(sliceID, "design mocks", intPtr(hd.number), mocksLeft)
	}
	if hd.closed {
		g.notes = append(g.notes, sprintf("%s's issue (#%d) was closed without being built, so it comes as a draft.", sliceID, hd.number))
	}
	revision := hd.marker.Revision
	g.sliceFacts[sliceID] = SliceFact{Was: hd.was, Revision: &revision, Jira: hd.marker.Jira, WasReady: hd.readyLike && mocksLeft == "", FromGitHub: true}
}

// ideas: ideas saved as issues that are not here. An idea's record, lookups and working files are not in its issue.
func (g *fromGitHub) ideas(localIdeas map[string]IdeaFact) {
	for _, idea := range g.found.Ideas {
		if _, here := localIdeas[idea.IdeaID]; !here {
			g.leave(idea.IdeaID, "idea", intPtr(idea.Issue), sprintf("%s (#%d) is on GitHub, but an idea's record, lookups and working files are kept only on "+
				"the computer where it was written (its issue holds the brief alone), so it is not in the archive. Export there to include it.", idea.IdeaID, idea.Issue))
		}
	}
}

// onlyMine: --only-mine; what GitHub holds that this workspace does not, left out as asked.
func (g *fromGitHub) onlyMine(local map[string]obj, localIdeas map[string]IdeaFact) {
	byID := map[string]int{}
	for _, item := range g.found.Snapshot.Slices {
		byID[item.Marker.SliceID] = max(byID[item.Marker.SliceID], item.Number)
	}
	for _, id := range byNumber(keys(byID)) {
		if _, ok := local[id]; !ok {
			g.leave(id, "slice", intPtr(byID[id]), sprintf("%s (#%d) is on GitHub but not in your workspace; it was left out, as you asked.", id, byID[id]))
		}
	}
	g.ideas(localIdeas)
}

// unitFinding is the first thing in a unit read from GitHub that the archive must not hold: (member, words), or "".
func unitFinding(sc *scanner, unit map[string][]byte) (string, string) {
	for _, member := range keys(unit) {
		data := unit[member]
		if archive.KindOf(member) == "mock" {
			if kind, value := sc.inBytes(data); kind != "" {
				return member, foundWords(kind, value, nil)
			}
			continue
		}
		if line, kind, value, found := sc.first(string(data)); found {
			return member, foundWords(kind, value, &line)
		}
	}
	return "", ""
}

// ---- the specs a spec's ID is checked against (copied from internal/work cmd_spec.go specsSharingIDs and
// registries: unexported there, and this package may not change it) ----

var sliceNumberRE = regexp.MustCompile(`^SLICE-[0-9]+`)

func samePath(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}

// registries are every specs/slices folder that shares the slice ID space: the project's own, every ticket's working
// copy, and the Product Studio draft workspace.
func registries(project string) []string {
	folders := []string{filepath.Join(project, "specs", "slices"), filepath.Join(project, ".factory", "studio", "draft", "specs", "slices")}
	entries, _ := os.ReadDir(store.In(project).Tickets())
	var tickets []string
	for _, e := range entries {
		if e.IsDir() {
			tickets = append(tickets, filepath.Join(store.In(project).Tickets(), e.Name(), "repo", "specs", "slices"))
		}
	}
	sort.Strings(tickets)
	var found []string
	for _, f := range append(folders, tickets...) {
		if isDir(f) {
			found = append(found, f)
		}
	}
	return found
}

func readSpecText(path string) string {
	data, _ := os.ReadFile(path)
	return strings.TrimPrefix(string(data), "\uFEFF")
}

// specsSharingIDs is the other specs a spec's ID is checked against. A slice Product Studio handed over is one slice
// on both sides of the hand-off: a file on the other side with an ID in sameSlice is that same slice, not a duplicate.
func specsSharingIDs(project, spec string, sameSlice []string) map[string]string {
	draft := filepath.Join(project, ".factory", "studio", "draft", "specs", "slices")
	inDraft := samePath(filepath.Dir(spec), draft)
	others := map[string]string{}
	for _, folder := range registries(project) {
		if samePath(folder, filepath.Dir(spec)) {
			continue
		}
		across := samePath(folder, draft) != inDraft
		names, _ := filepath.Glob(filepath.Join(folder, "SLICE-*.md"))
		sort.Strings(names)
		for _, path := range names {
			name := filepath.Base(path)
			if name == filepath.Base(spec) {
				continue
			}
			if _, seen := others[name]; seen {
				continue
			}
			if across {
				if m := sliceNumberRE.FindString(name); m != "" && slices.Contains(sameSlice, m) {
					continue
				}
			}
			others[name] = readSpecText(path)
		}
	}
	names, _ := filepath.Glob(filepath.Join(filepath.Dir(spec), "SLICE-*.md"))
	for _, path := range names {
		if name := filepath.Base(path); name != filepath.Base(spec) {
			if _, seen := others[name]; !seen {
				others[name] = readSpecText(path)
			}
		}
	}
	return others
}
