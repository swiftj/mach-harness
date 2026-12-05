package projects

import (
	"encoding/json/v2"
	"mach/internal/work"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/cli"
)

// What the person reads about an import, in the plan and in the result (M21 sections 4.4 and 4.7).

var wasWords = map[string]string{"draft": "a draft", "interviewing": "being defined", "ready_for_approval": "ready for approval", "approved": "approved",
	"ready_to_build": "ready to build", "being_built": "being built", "question": "being built, with a question from the builders",
	"shipped": "shipped", "superseded": "replaced"}

var wasCounted = []string{"shipped", "being_built", "question", "ready_to_build", "approved", "ready_for_approval", "interviewing"}

// readyWas is what a slice was when it had been marked ready.
var readyWas = map[string]bool{"approved": true, "ready_to_build": true, "being_built": true, "question": true, "shipped": true}

// Shared is what the plan and the result share (project_import.summary).
type Shared struct {
	Archive              ArchiveSaid            `json:"archive"`
	Mode                 string                 `json:"mode"`
	IntoProject          string                 `json:"into_project"`
	FromProject          string                 `json:"from_project"`
	FromProjectName      string                 `json:"from_project_name"`
	Map                  map[string][][2]string `json:"map"`
	Renumbered           bool                   `json:"renumbered"`
	WhyNumbered          []string               `json:"why_numbered"`
	NumbersCounted       any                    `json:"numbers_counted"` // null when resuming, nothing being counted again (a nil map would be {})
	NumbersNote          *string                `json:"numbers_note"`
	Notes                []string               `json:"notes"`
	Counts               map[string]int         `json:"counts"`
	Slices               []SliceSaid            `json:"slices"`
	Superseded           []string               `json:"superseded"`
	CheckByHand          []Note                 `json:"check_by_hand"`
	NotInArchive         []Note                 `json:"not_in_archive"`
	LinksDropped         []LinkDropped          `json:"links_dropped"`
	NeedsNoneLeftBehind  []string               `json:"needs_none_left_behind"`
	ShippedRules         []ShippedRuleRow       `json:"shipped_rules"`
	SamePrinciples       []SamePrinciple        `json:"same_principles"`
	NotAssessed          []RowWritten           `json:"principles_not_assessed"`
	Aligned              []Aligned              `json:"principles_aligned"`
	DependenciesAdded    []DependencyRow        `json:"dependencies_added"`
	RenumberedOnResume   []RenumberedOnResume   `json:"renumbered_on_resume"`
	NotAssessedUnvouched []Unvouched            `json:"principles_not_assessed_unvouched"`
	ReadyInSource        ReadyInSource          `json:"ready_in_source"`
	After                []string               `json:"after"`
	LeftBehind           LeftBehind             `json:"left_behind"`
	FactoryAuthorized    bool                   `json:"factory_authorized"`
}

// ArchiveSaid is the archive brought in.
type ArchiveSaid struct {
	File        string        `json:"file"`
	SHA256      string        `json:"sha256"`
	ExportedAt  Shown[string] `json:"exported_at,omitzero"`  // in an import's summary only, null included
	MachVersion Shown[string] `json:"mach_version,omitzero"` // in an import's summary only: null when the archive does not say
}

// SliceSaid is one slice of the archive and where it was in the old repository.
type SliceSaid struct {
	From          string  `json:"from"`
	To            string  `json:"to"`
	Title         string  `json:"title"`
	Epic          string  `json:"epic"`
	Was           *string `json:"was"`
	WasWords      string  `json:"was_words"`
	StatusHere    string  `json:"status_here"`
	RevisionThere *int    `json:"revision_there"`
}

// SamePrinciple is an incoming principle that says the same as one here.
type SamePrinciple struct {
	Incoming string `json:"incoming"`
	Here     string `json:"here"`
	How      string `json:"how"`
	Words    string `json:"words"`
}

// ReadyInSource is the slices ready in the old repository.
type ReadyInSource struct {
	Slices       []string `json:"slices"`
	Count        int      `json:"count"`
	HeldBack     []string `json:"held_back"`
	ShippedThere []string `json:"shipped_there"`
	Words        string   `json:"words"`
}

// LeftBehind is what stays in the old repository.
type LeftBehind struct {
	Jira             map[string]string         `json:"jira"`
	EpicJira         map[string]string         `json:"epic_jira"`
	Requests         map[string]int            `json:"requests"`
	AcceptedConcerns []Concern                 `json:"accepted_concerns"`
	IdeaSources      map[string]map[string]any `json:"idea_sources"`
	LookupsRemoved   map[string]int            `json:"lookups_removed"`
	Project          *IncomingProject          `json:"project"`
	Approvals        string                    `json:"approvals"`
	GitHubIssues     string                    `json:"github_issues"`
}

// readyInSource is the archive's slices (old IDs) that were ready in the old repository: as the exporter says it
// per slice (was_ready), else from what facts.json records each slice was. A replaced slice is never counted.
func readyInSource(in *incoming) []string {
	var out []string
	for _, id := range keys(in.slices) {
		if str(in.slices[id], "status") == "superseded" {
			continue
		}
		fact := in.facts.slices[id]
		ready := readyWas[fact.was]
		if fact.wasReady != nil {
			ready = *fact.wasReady
		}
		if ready {
			out = append(out, id)
		}
	}
	return byNumber(out)
}

// heldBackInSource: ready there, but the archive says its text is not the approved version (was_ready false).
func heldBackInSource(in *incoming) []string {
	var out []string
	for _, id := range keys(in.slices) {
		fact := in.facts.slices[id]
		if str(in.slices[id], "status") != "superseded" && readyWas[fact.was] && fact.wasReady != nil && !*fact.wasReady {
			out = append(out, id)
		}
	}
	return byNumber(out)
}

func shippedThere(in *incoming, mapping map[string]string) []string {
	out := []string{}
	for _, id := range byNumber(keys(in.slices)) {
		if in.facts.slices[id].was == "shipped" && str(in.slices[id], "status") != "superseded" {
			out = append(out, mapping[id])
		}
	}
	return out
}

func shippedWords(slices []string, back map[string]string) []string {
	var out []string
	for _, now := range slices {
		was := ""
		if old, ok := back[now]; ok && old != now {
			was = " (was " + old + ")"
		}
		out = append(out, now+was+" had shipped there. It will be built again here.")
	}
	return out
}

// hereWords is what an ID names in this repository, in a person's words. When numbers are given out again here, an
// ID the archive did not hold names, or will name, a different item from the one the text meant, and the words say
// so.
func (s *Studio) hereWords(id string, renumbered bool) string {
	found := s.hereTitle(id)
	if !renumbered {
		return found
	}
	if strings.HasSuffix(found, "is not used in this repository") {
		return id + " is not used in this repository yet; whatever is given that number here will be a different item from the one the text meant"
	}
	return found + ", a different item from the one the text meant"
}

func (s *Studio) hereTitle(id string) string {
	title := ""
	switch kind := prefix(id); kind {
	case "SLICE", "EPIC":
		folder := "slices"
		if kind == "EPIC" {
			folder = "epics"
		}
		if o, ok := readObj(s.draftPath("product/" + folder + "/" + id + ".json")); ok {
			title = str(o, "title")
		}
	case "IDEA":
		if o, ok := readObj(s.draftPath("product/ideas/" + id + ".json")); ok {
			title = str(o, "title")
		}
	case "PP", "TN":
		rel, listKey, key := principlesRel, "principles", "id"
		if kind == "TN" {
			rel, listKey, key = needsRel, "needs", "need_id"
		}
		if o, ok := readObj(s.draftPath(rel)); ok {
			for _, item := range list(o, listKey) {
				if p, ok := item.(map[string]any); ok && str(p, key) == id {
					title = str(p, "title")
					if title == "" {
						title = str(p, "statement")
					}
				}
			}
		}
	default:
		folder, meta := "designs", "import.json"
		if kind == "PRD" {
			folder, meta = "prds", "prd.json"
		}
		if o, ok := readObj(s.draftPath("product/" + folder + "/" + id + "/" + meta)); ok {
			title = str(o, "name")
		}
	}
	if title != "" {
		return id + " in this repository is \"" + work.Cut(title, 120) + "\""
	}
	return id + " is not used in this repository"
}

type summaryIn struct {
	in        *incoming
	mapping   map[string]string
	mode      string
	into      string
	b         *built
	how       map[string]map[string]any
	why       []string
	notes     []string
	numbers   *GitHubNumbers
	j         joined
	rowsHere  []RowWritten
	renumNow  []RenumberedOnResume
	inForce   []string
	inForceOK bool
}

// summary is the fields the plan and the result share. Every sentence that names something by its new number here
// and says what it was in the old repository names both: "SLICE-013 (was SLICE-001)".
func (s *Studio) summary(x summaryIn) *Shared {
	in, mapping, b := x.in, x.mapping, x.b
	back := map[string]string{}
	for old, now := range mapping {
		back[now] = old
	}
	both := func(now string) string {
		if old, ok := back[now]; ok && old != now {
			return now + " (was " + old + ")"
		}
		return now
	}
	ruleBoth := func(rule string) string {
		head, tail, _ := strings.Cut(rule, "/")
		if old, ok := back[head]; ok && old != head {
			return rule + " (was " + old + "/" + tail + ")"
		}
		return rule
	}
	var slices []SliceSaid
	for _, id := range byNumber(keys(in.slices)) {
		fact := in.facts.slices[id]
		status := "draft"
		if str(in.slices[id], "status") == "superseded" {
			status = "superseded"
		}
		row := SliceSaid{From: id, To: mapping[id], Title: str(in.slices[id], "title"), Epic: mapping[str(in.slices[id], "epic_id")],
			WasWords: "not recorded in the archive", StatusHere: status, RevisionThere: fact.revision}
		if fact.was != "" {
			was := fact.was
			row.Was = &was
			row.WasWords = wasWords[was] + " in the old repository"
		}
		slices = append(slices, row)
	}
	renumbered := map[string]bool{}
	for old, now := range mapping {
		if x.mode == "join" || old != now {
			renumbered[prefix(old)] = true
		}
	}
	if x.mode == "join" {
		for _, kind := range kinds {
			renumbered[kind] = true
		}
	}
	for i := range b.notInArchive {
		b.notInArchive[i].Here = s.hereWords(b.notInArchive[i].ID, renumbered[prefix(b.notInArchive[i].ID)])
	}
	jira := map[string]string{}
	epicJira := map[string]string{}
	for id, key := range in.strippedJira {
		if prefix(id) == "SLICE" {
			jira[mapping[id]] = key
		} else {
			epicJira[mapping[id]] = key
		}
	}
	requests := map[string]int{}
	for id, fact := range in.facts.slices {
		if fact.jira != "" {
			jira[mapping[id]] = fact.jira
		}
		if fact.request != nil {
			requests[mapping[id]] = *fact.request
		}
	}
	for id, key := range in.facts.epics {
		epicJira[mapping[id]] = key
	}
	inForce := map[string]bool{}
	for _, rule := range x.inForce {
		inForce[rule] = true
	}
	came := map[string]bool{}
	for id, w := range in.slices {
		if str(w, "status") != "superseded" {
			came[mapping[id]] = true
		}
	}
	for i := range b.shippedRules {
		row := &b.shippedRules[i]
		if x.inForceOK {
			v := inForce[row.Rule]
			row.InForceHere = &v
		}
		head, _, _ := strings.Cut(row.Rule, "/")
		row.CameWith = came[head]
	}
	var same []SamePrinciple
	matchedOld := keys(x.j.matched)
	sort.SliceStable(matchedOld, func(i, k int) bool { return number(matchedOld[i]) < number(matchedOld[k]) })
	for _, old := range matchedOld {
		item := x.j.matched[old]
		words := old + " of the project says the same as " + item.Here + " here (" + item.How + "), so the two are one principle here and it was not added again"
		if old == item.Here {
			words += "."
		} else {
			words += ": the rows that answered " + old + " now answer " + item.Here + "."
		}
		same = append(same, SamePrinciple{Incoming: old, Here: item.Here, How: item.How, Words: words})
	}
	var principlesIn, needsIn []string
	for _, p := range b.principles {
		principlesIn = append(principlesIn, str(p, "id"))
	}
	for _, p := range b.needs {
		needsIn = append(needsIn, str(p, "need_id"))
	}
	added := map[[2]string]DependencyRow{}
	for _, row := range b.dependenciesAdded {
		added[[2]string{row.Slice, row.On}] = row
	}
	var after []string
	if len(principlesIn) > 0 {
		var named []string
		for _, id := range principlesIn {
			named = append(named, both(id))
		}
		after = append(after, sprintf("Publish the principles before any slice can be marked ready: %d came with the project (%s).", len(principlesIn), listing(named)))
	}
	if len(needsIn) > 0 {
		after = append(after, sprintf("Publish the technical needs: %d came with the project.", len(needsIn)))
	}
	for _, row := range same {
		after = append(after, row.Words)
	}
	notAssessed := append(append([]RowWritten{}, b.notAssessed...), x.rowsHere...)
	if len(notAssessed) > 0 {
		var cameRows, hereRows, carried []RowWritten
		for _, row := range notAssessed {
			switch {
			case row.Carried:
				carried = append(carried, row)
			case row.How == "slice_came":
				cameRows = append(cameRows, row)
			case row.How == "principle_came" && !came[row.Slice]:
				hereRows = append(hereRows, row)
			}
		}
		slicesOf := func(rows []RowWritten, named func(string) string) []string {
			set := map[string]bool{}
			for _, r := range rows {
				set[named(r.Slice)] = true
			}
			return keys(set)
		}
		principlesOf := func(rows []RowWritten, named func(string) string) []string {
			set := map[string]bool{}
			for _, r := range rows {
				set[named(r.Principle)] = true
			}
			return keys(set)
		}
		self := func(id string) string { return id }
		if len(cameRows) > 0 {
			names := slicesOf(cameRows, both)
			after = append(after, plural(len(slicesOf(cameRows, self)), "slice")+" that came ("+listing(names)+") did not answer this project's "+
				listing(principlesOf(cameRows, self))+", which the old project did not have: each such row says 'Not assessed', which does not hold up "+
				"marking ready. Answer them in the interview when you next change those slices (listed under principles_not_assessed).")
		}
		if len(hereRows) > 0 {
			after = append(after, plural(len(slicesOf(hereRows, self)), "slice")+" of this project still being written ("+listing(slicesOf(hereRows, self))+
				") did not answer "+listing(principlesOf(hereRows, both))+", which came with the project: each such row says 'Not assessed', which does "+
				"not hold up marking ready. Answer them in the interview when you next change those slices (listed under principles_not_assessed).")
		}
		if len(carried) > 0 {
			after = append(after, plural(len(slicesOf(carried, self)), "slice")+" that came ("+listing(slicesOf(carried, both))+") already had 'Not assessed' "+
				"rows in the old repository, written there when a project was brought in, and the file vouches for each: they come as they were and do not "+
				"hold up marking ready. Answer them in the interview when you next change those slices (listed under principles_not_assessed).")
		}
	}
	if len(b.aligned) > 0 {
		after = append(after, plural(len(b.aligned), "row")+" answering a principle that says the same as one here now quote it as it is here (listed under principles_aligned).")
	}
	effectsOf := func(cameWith bool) []string {
		set := map[string]bool{}
		for _, row := range b.shippedRules {
			if row.Where == "effects" && row.CameWith == cameWith {
				set[row.Of] = true
			}
		}
		return byNumber(keys(set))
	}
	for _, now := range effectsOf(true) {
		named := map[string]bool{}
		for _, row := range b.shippedRules {
			if row.Of == now && row.Where == "effects" && row.CameWith {
				named[row.Rule] = true
			}
		}
		targets := map[string]bool{}
		for rule := range named {
			head, _, _ := strings.Cut(rule, "/")
			targets[head] = true
		}
		var ok, stuck []string
		for _, t := range byNumber(keys(targets)) {
			if row, has := added[[2]string{now, t}]; has && !row.Added {
				stuck = append(stuck, t)
			} else {
				ok = append(ok, t)
			}
		}
		if len(ok) > 0 {
			var rules []string
			for _, rule := range keys(named) {
				head, _, _ := strings.Cut(rule, "/")
				if containsString(ok, head) {
					rules = append(rules, ruleBoth(rule))
				}
			}
			has, ships := "has", "it ships"
			if len(ok) > 1 {
				has, ships = "have", "they ship"
			}
			after = append(after, both(now)+" names "+listing(rules)+" under 'Effects on shipped behaviour'. "+listing(ok)+" came with the project and "+has+
				" not shipped here, so "+ships+" first: "+now+" depends on "+listing(ok)+", and those rows are checked again when "+now+" is built. "+
				"Nothing needs answering again.")
		}
		for _, t := range stuck {
			after = append(after, added[[2]string{now, t}].Words)
		}
	}
	if gone := effectsOf(false); len(gone) > 0 {
		var named []string
		for _, id := range gone {
			named = append(named, both(id))
		}
		after = append(after, plural(len(gone), "slice names", "slices name")+" rules under 'Effects on shipped behaviour' of slices that did not come "+
			"with the project ("+listing(named)+"); each needs those rows answered again here.")
	}
	for _, row := range b.shippedRules {
		if row.Where != "small" {
			continue
		}
		target, _, _ := strings.Cut(row.Rule, "/")
		depends := ""
		if a, ok := added[[2]string{row.Of, target}]; ok && a.Added {
			depends = " It now depends on " + target + "."
		}
		after = append(after, both(row.Of)+" is a small change to "+ruleBoth(row.Rule)+". "+target+" came with the project and has not shipped here yet, so "+
			row.Of+" stays a small change that waits for "+target+" to ship."+depends)
	}
	others := map[string]bool{}
	for _, row := range b.shippedRules {
		if row.Where == "brief" || row.Where == "lookups" || row.Where == "idea_source" {
			others[row.Of] = true
		}
	}
	if len(others) > 0 {
		var named []string
		for _, id := range byNumber(keys(others)) {
			named = append(named, both(id))
		}
		verb := "name"
		if len(named) == 1 {
			verb = "names"
		}
		after = append(after, listing(named)+" "+verb+" rules that had shipped in the old repository; look them up again here.")
	}
	if len(b.verdictsStale) > 0 {
		var named []string
		for _, id := range b.verdictsStale {
			named = append(named, both(id))
		}
		after = append(after, "The verdict on "+listing(named)+" no longer holds, because renumbering changed the brief's text. Record a verdict on the brief as it is now.")
	}
	if len(b.policyRows) > 0 {
		var named []string
		for _, id := range b.policyRows {
			named = append(named, both(id))
		}
		after = append(after, listing(named)+" answered the old organisation's policy packs; they show as answered under other packs until answered again here.")
	}
	if len(jira) > 0 || len(epicJira) > 0 {
		slicesOfEpic := map[string][]string{}
		epicOf := map[string]string{}
		for id, w := range in.slices {
			e := mapping[str(w, "epic_id")]
			slicesOfEpic[e] = append(slicesOfEpic[e], mapping[id])
			epicOf[mapping[id]] = e
		}
		var named []string
		shared := map[string]bool{}
		jiraValues := map[string]bool{}
		for _, id := range keys(jira) {
			key := jira[id]
			jiraValues[key] = true
			epic := epicOf[id]
			_, epicHasKey := epicJira[epic]
			if epic != "" && (epicJira[epic] == key || (!epicHasKey && len(slicesOfEpic[epic]) == 1)) {
				named = append(named, both(id)+" or its epic had "+key)
				shared[epic] = true
			} else {
				named = append(named, both(id)+" had "+key)
			}
		}
		for _, id := range keys(epicJira) {
			if !(shared[id] && jiraValues[epicJira[id]]) {
				named = append(named, both(id)+" had "+epicJira[id])
			}
		}
		sort.Strings(named)
		more := ""
		if len(named) > 6 {
			more = " and others"
		}
		after = append(after, "Jira keys were left behind; link each again if this organisation uses the same Jira ("+listing(first(named, 6))+more+").")
	}
	if len(b.linksDropped) > 0 {
		set := map[string]bool{}
		for _, row := range b.linksDropped {
			set[row.ID] = true
		}
		named := byKindAndNumber(keys(set))
		more := ""
		if len(named) > 6 {
			more = " and others"
		}
		verb := "were"
		if len(b.linksDropped) == 1 {
			verb = "was"
		}
		after = append(after, plural(len(b.linksDropped), "link")+" to things that did not come with the project ("+listing(first(named, 6))+more+") "+verb+
			" taken out, because here those numbers are, or will be, other items (listed under links_dropped).")
	}
	movedText := map[string]bool{}
	for _, row := range b.notInArchive {
		if renumbered[prefix(row.ID)] {
			movedText[row.ID] = true
		}
	}
	if len(movedText) > 0 {
		named := byKindAndNumber(keys(movedText))
		more := ""
		if len(named) > 6 {
			more = " and others"
		}
		after = append(after, "The text names "+listing(first(named, 6))+more+", which did not come with the project. Text cannot be changed without changing "+
			"what was written, so each is left as written and now names whatever has that number here, a different item (listed under not_in_archive).")
	}
	if len(b.noneLeftBehind) > 0 {
		after = append(after, "The project's 'nothing to say' answers on technical needs ("+listing(b.noneLeftBehind)+") were not brought in: they answered "+
			"for the other project, and this project's own answers stay as they are.")
	}
	for _, row := range x.renumNow {
		after = append(after, row.Words)
	}
	var superseded []string
	for _, row := range slices {
		if row.StatusHere == "superseded" {
			superseded = append(superseded, row.To)
		}
	}
	var numbersNote *string
	if x.numbers != nil && !x.numbers.Checked && x.numbers.Problem != "" && len(mapping) > 0 {
		// 0.38.1: prd.numbers_note, said only when something was numbered without GitHub's numbers read first.
		note := "MACH could not read GitHub before numbering them (" + strings.TrimRight(x.numbers.Problem, ".") + "), so a number may already be " +
			"in use there; marking a slice ready checks again."
		numbersNote = &note
	}
	var ready, heldBack []string
	for _, id := range readyInSource(in) {
		ready = append(ready, mapping[id])
	}
	for _, id := range heldBackInSource(in) {
		heldBack = append(heldBack, mapping[id])
	}
	if len(heldBack) > 0 {
		var named []string
		for _, id := range heldBack {
			named = append(named, both(id))
		}
		was, its, it, each := "was", "its", "it", "it"
		if len(heldBack) > 1 {
			was, its, it, each = "were", "their", "they", "each"
		}
		_ = it
		after = append(after, listing(named)+" "+was+" ready in the old repository, but the file does not hold "+its+" approved version whole (for example "+
			"design mocks that were not on the main branch there, so they did not come). Check "+each+", add any mock again, and mark it ready yourself; "+
			"marking ready in one step leaves it out.")
	}
	there := shippedThere(in, mapping)
	after = append(after, shippedWords(there, back)...)
	if len(b.notAssessedUnvouched) > 0 {
		set := map[string]bool{}
		for _, row := range b.notAssessedUnvouched {
			set[row.Slice] = true
		}
		after = append(after, listing(keys(set))+" carried 'Not assessed' rows the file does not say which import wrote; they are not trusted here, so those "+
			"principles are unanswered: answer them in the interview (listed under principles_not_assessed_unvouched).")
	}
	ownDrafts := map[string]bool{}
	for _, row := range x.rowsHere {
		ownDrafts[row.Slice] = true
	}
	readyWords := "No slice was ready in the old repository."
	if len(ready) > 0 {
		var named []string
		for _, id := range first(ready, 6) {
			named = append(named, both(id))
		}
		more := ""
		if len(ready) > 6 {
			more = " and others"
		}
		them := "them"
		if len(ready) == 1 {
			them = "it"
		}
		readyWords = plural(len(ready), "slice was", "slices were") + " ready in the old repository (" + listing(named) + more + "). On your word, MACH can mark " +
			them + " ready here in one step, dependencies first, each checked as marking ready checks it; it stops at the first that is not ready yet. That step " +
			"first publishes the product principles and technical needs that came with the project, as they then stand here."
		if len(ownDrafts) > 0 {
			drafts := "drafts"
			if len(ownDrafts) == 1 {
				drafts = "draft"
			}
			readyWords += sprintf(" The principles that came are new to this project: bringing it in writes 'Not assessed' rows for them into %d of this "+
				"project's own %s (%s), and publishing them makes those rows part of what the builders read.", len(ownDrafts), drafts, listing(keys(ownDrafts)))
		}
	}
	prds, designs, mocks := 0, 0, 0
	for id := range in.documents {
		if prefix(id) == "PRD" {
			prds++
		} else {
			designs++
		}
	}
	for _, m := range in.mocks {
		mocks += len(m)
	}
	ideaSources := map[string]map[string]any{}
	for id, source := range in.ideaSources {
		ideaSources[mapping[id]] = source
	}
	lookupsRemoved := map[string]int{}
	for id, n := range in.lookupsRemoved {
		if n > 0 {
			lookupsRemoved[mapping[id]] = n
		}
	}
	var project *IncomingProject
	if x.mode == "join" {
		project = &IncomingProject{Name: str(in.project, "name"), Vision: str(in.project, "vision"), Outcomes: nonNil(strs(in.project["outcomes"]))}
	}
	renumberedAny := false
	for old, now := range mapping {
		renumberedAny = renumberedAny || old != now
	}
	var how any // null when nothing was counted (resuming); a nil map would be written as {}
	if x.how != nil {
		how = x.how
	}
	return &Shared{
		Archive: ArchiveSaid{File: in.label, SHA256: in.sha256, ExportedAt: Show(optional(in.manifest.ExportedAt)), MachVersion: Show(in.manifest.MachVersion)},
		Mode:    x.mode, IntoProject: x.into, FromProject: in.projectID(), FromProjectName: in.name(),
		Map: byKind(mapping), Renumbered: renumberedAny, WhyNumbered: nonNil(x.why), NumbersCounted: how, NumbersNote: numbersNote, Notes: nonNil(x.notes),
		Counts: map[string]int{"epics": len(in.epics), "slices": len(in.slices), "principles": len(principlesIn), "needs": len(needsIn), "ideas": len(in.ideas),
			"prds": prds, "designs": designs, "mocks": mocks, "files": len(b.files)},
		Slices: orEmpty(slices), Superseded: nonNil(superseded), CheckByHand: orEmpty(b.checkByHand), NotInArchive: orEmpty(b.notInArchive),
		LinksDropped: orEmpty(b.linksDropped), NeedsNoneLeftBehind: nonNil(b.noneLeftBehind), ShippedRules: orEmpty(b.shippedRules),
		SamePrinciples: orEmpty(same), NotAssessed: orEmpty(notAssessed), Aligned: orEmpty(b.aligned), DependenciesAdded: orEmpty(b.dependenciesAdded),
		RenumberedOnResume: orEmpty(x.renumNow), NotAssessedUnvouched: orEmpty(b.notAssessedUnvouched),
		ReadyInSource: ReadyInSource{Slices: nonNil(ready), Count: len(ready), HeldBack: nonNil(heldBack), ShippedThere: there, Words: readyWords},
		After:         nonNil(after),
		LeftBehind: LeftBehind{Jira: jira, EpicJira: epicJira, Requests: requests, AcceptedConcerns: orEmpty(b.acceptedConcerns), IdeaSources: ideaSources,
			LookupsRemoved: lookupsRemoved, Project: project, Approvals: "never carried", GitHubIssues: "stay in the old repository"},
	}
}

func orEmpty[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

// noteWords is the import's sentence.
func noteWords(in *incoming, shared *Shared, placed, app, readyStep bool) string {
	verb := "Would bring in"
	if placed {
		verb = "Brought in"
	}
	text := verb + " " + plural(len(shared.Slices), "slice") + " in " + plural(len(in.epics), "epic") + " from the project '" + in.name() + "'."
	var replaced []SliceSaid
	counts := map[string]int{}
	for _, row := range shared.Slices {
		if row.StatusHere == "superseded" {
			replaced = append(replaced, row)
			continue
		}
		if row.Was != nil && containsString(wasCounted, *row.Was) {
			counts[*row.Was]++
		}
	}
	var parts []string
	for _, w := range wasCounted {
		if n := counts[w]; n > 0 {
			verb := "were"
			if n == 1 {
				verb = "was"
			}
			parts = append(parts, sprintf("%d %s %s", n, verb, wasWords[w]))
		}
	}
	lead := " Every slice is a draft here"
	if len(replaced) > 0 {
		stays := "stay"
		if len(replaced) == 1 {
			stays = "stays"
		}
		lead = " Every slice is a draft here, except " + plural(len(replaced), "slice") + " replaced in the old repository, which " + stays + " replaced"
	}
	if len(parts) > 0 {
		text += lead + ": in the old repository " + listing(parts) + "."
	} else {
		text += lead + "."
	}
	if readyStep {
		return text
	}
	text += " Nothing was sent to GitHub."
	ready := shared.ReadyInSource.Count
	switch {
	case ready > 0:
		how := " (project imports ready)"
		if app {
			how = ""
		}
		verb := "were"
		if ready == 1 {
			verb = "was"
		}
		text += sprintf(" %d of them %s ready in the old repository and can be marked ready here in one step%s, on your word, which first publishes the "+
			"principles and technical needs that came with them.", ready, verb, how)
	case shared.Counts["principles"] > 0:
		text += " Publish the principles, then mark each slice ready when you have checked it."
	default:
		text += " Mark each slice ready when you have checked it."
	}
	return text
}

// ---- the plan's map, kept so the import that follows can say if the numbers moved ----

func (s *Studio) planPath(digest string) string {
	return filepath.Join(s.importsFolder(), digest[:16]+".plan.json")
}

func (s *Studio) keepPlan(digest string, mapping map[string]string) error {
	return writeWhole(s.planPath(digest), canonical(PlanRecord{SchemaVersion: RecordVersion, ArchiveSHA256: digest, PlannedAt: s.stamp(), Map: mapping}))
}

func (s *Studio) plannedMap(digest string) map[string]string {
	path := s.planPath(digest)
	if !isFile(path) {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var plan PlanRecord
	if json.Unmarshal(data, &plan) != nil || plan.ArchiveSHA256 != digest || plan.Map == nil {
		return nil
	}
	return plan.Map
}

var _ = cli.Usagef
