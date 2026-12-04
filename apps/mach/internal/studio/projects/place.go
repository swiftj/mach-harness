package projects

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/studio/projects/archive"
	"mach/internal/work"
)

// The write (M21 sections 4.5 to 4.7): recorded first, then every file staged under .factory/studio/imports/<id>/
// files/, then placed in a fixed order, each step looking before it writes, so a second run with the same archive
// finishes from the recorded map and never numbers again.

type prepared struct {
	in       *incoming
	finished *ImportRecord // already brought in
	record   *ImportRecord // resuming
	mapping  map[string]string
	mode     string
	into     string
	b        *built
	first    *built
	renumNow []RenumberedOnResume
	remove   []string
	j        joined
	how      map[string]map[string]any
	why      []string
	notes    []string
	numbers  *GitHubNumbers
}

func (s *Studio) checkDestination(needs Needs, in *incoming) error {
	if s.unattended() {
		return refuseCode(Unattended, "Bringing in a project is a product manager's act; a supervised execution does not do it. "+nothingChanged)
	}
	if isLink(s.importsFolder()) {
		return refuseUnchanged(s.importsFolder() + " is a symbolic link. Product Studio only works in a real folder inside the project.")
	}
	if other := unfinishedRecord(s.Project); other != nil && other.ArchiveSHA256 != in.sha256 {
		name := other.Archive.File
		if name == "" {
			name = "another archive"
		}
		return refuseUnchanged("Bringing in " + name + " stopped part way. Finish it first: run the import again with that file, or set it aside.")
	}
	if needs.Structural == nil {
		return notJoined("the product memory's structural check")
	}
	if errs := s.destinationErrors(needs); len(errs) > 0 {
		return refuseUnchanged("Your own workspace has problems that must be fixed first: " + strings.Join(first(errs, 5), "; ") + ".")
	}
	return nil
}

// destinationErrors is the destination's own structural problems. A workspace with no project yet is not a
// problem here: it is the new-project case.
func (s *Studio) destinationErrors(needs Needs) []string {
	errs := needs.Structural(s.Draft)
	if s.hasProject() || isLink(s.draftPath(projectRel)) {
		return errs
	}
	var out []string
	for _, e := range errs {
		if !strings.HasPrefix(e, projectRel+":") {
			out = append(out, e)
		}
	}
	return out
}

func (s *Studio) chooseMode(c *cli.Call, needs Needs, in *incoming) (string, string, []string, error) {
	if s.hasProject() {
		project, _ := s.projectRecord()
		into := str(project, "project_id")
		if into == in.projectID() {
			return "", "", nil, refuseUnchanged("The archive is of the project '" + in.projectID() + "', which is already here. " +
				"Importing it would make a second copy of every epic and slice.")
		}
		return "join", into, nil, nil
	}
	if needs.Hand.Project == nil {
		return "", "", nil, notJoined("reading the project issues GitHub holds")
	}
	seen := needs.Hand.Project(c)
	var notes []string
	if seen.Reachable {
		if len(seen.Projects) > 1 {
			var named []string
			for _, n := range seen.Projects {
				named = append(named, sprintf("#%d", n))
			}
			return "", "", nil, refuseUnchanged("This repository has several project issues on GitHub (" + strings.Join(named, ", ") + "). One repository holds one project. " +
				"Close the one that should not be there, then try again.")
		}
		if len(seen.Projects) == 1 {
			n := seen.Projects[0]
			return "", "", nil, refuseUnchanged(s.say(
				sprintf("This repository already has a project on GitHub (#%d), and your workspace does not have it yet. Define the project first, which takes it "+
					"from GitHub (project init), then bring the archive in; its epics join that project.", n),
				sprintf("This repository already has a project on GitHub (#%d), and your workspace does not have it yet. Define the project first, which takes it "+
					"from GitHub, then bring the archive in; its epics join that project.", n)))
		}
	} else if seen.Problem != "" {
		notes = append(notes, "MACH could not read GitHub to see whether this repository already has a project there ("+strings.TrimRight(seen.Problem, ".")+
			"); marking a slice ready checks again.")
	}
	return "new", in.projectID(), notes, nil
}

func joinedOf(r *ImportRecord) joined {
	j := joined{matched: map[string]Matched{}, here: r.HerePrinciples, day: first10(r.Day)}
	for k, v := range r.PrinciplesMatched {
		if v.Here != "" {
			j.matched[k] = v
		}
	}
	if j.day == "" {
		j.day = first10(r.StartedAt)
	}
	return j
}

func (s *Studio) recordPath(digest string) string {
	return filepath.Join(s.importsFolder(), digest[:16]+".json")
}

// prepare is every check, then the mode, numbers and rewrite: the shared start of plan and run. Changes nothing but
// Studio's cache of GitHub.
func (s *Studio) prepare(c *cli.Call, needs Needs, path string) (*prepared, error) {
	in, err := s.readArchive(needs, path)
	if err != nil {
		return nil, err
	}
	if err := s.checkDestination(needs, in); err != nil {
		return nil, err
	}
	var existing *ImportRecord
	for _, r := range readRecords(s.Project) {
		if r.path == s.recordPath(in.sha256) {
			existing = r
		}
	}
	if existing != nil && existing.finished() {
		return &prepared{in: in, finished: existing}, nil
	}
	if existing != nil {
		if existing.unreadable || len(existing.Map) == 0 || existing.Targets == nil {
			return nil, refuse("Bringing in stopped part way, and its record (" + filepath.Base(existing.path) + ") is not one this MACH can read. " +
				"Run it again with the MACH that started it.")
		}
		mapping := map[string]string{}
		for k, v := range existing.Map {
			mapping[k] = v
		}
		j := joinedOf(existing)
		firstBuilt, err := s.build(needs, in, mapping, existing.Mode, existing.IntoProject, j)
		if err != nil {
			return nil, err
		}
		// Numbers given out before the stop may since have been taken where the engineers number their own slices: one
		// this import has placed nothing of takes the next free number; its own files under the old number are removed.
		mapping, renumbered, remove, err := s.settleClashes(c, needs, mapping, firstBuilt, s.placedSoFar(existing))
		if err != nil {
			return nil, err
		}
		b := firstBuilt
		if len(renumbered) > 0 {
			if b, err = s.build(needs, in, mapping, existing.Mode, existing.IntoProject, j); err != nil {
				return nil, err
			}
		}
		return &prepared{in: in, record: existing, mapping: mapping, mode: existing.Mode, into: existing.IntoProject, b: b, first: firstBuilt,
			renumNow: renumbered, remove: remove, j: j, why: existing.WhyNumbered}, nil
	}
	mode, into, notes, err := s.chooseMode(c, needs, in)
	if err != nil {
		return nil, err
	}
	ids := incomingIDs(in)
	if err := linksThatCannotGo(in, ids); err != nil { // before GitHub is read, so this refusal changes nothing either
		return nil, err
	}
	used, how, numbers, err := s.counted(c, needs)
	if err != nil {
		return nil, err
	}
	var here []HerePrinciple
	matched := map[string]Matched{}
	if mode == "join" {
		here = s.activeHere()
		matched = matchedPrinciples(in, here)
	}
	j := joined{matched: matched, here: here, day: s.stamp()[:10]}
	fixed := map[string]string{}
	for old, m := range matched {
		fixed[old] = m.Here
	}
	mapping, why, err := numbering(needs, mode, ids, used, fixed)
	if err != nil {
		return nil, err
	}
	mapping, renumbered, _, err := s.settleClashes(c, needs, mapping, nil, nil)
	if err != nil {
		return nil, err
	}
	b, err := s.build(needs, in, mapping, mode, into, j)
	if err != nil {
		return nil, err
	}
	return &prepared{in: in, mapping: mapping, mode: mode, into: into, b: b, first: b, renumNow: renumbered, j: j, how: how, why: why, notes: notes, numbers: &numbers}, nil
}

// settleClashes: the slice numbers of the map against every slice ID in use outside the draft. A clashing slice
// takes the next free number (listed), and the files this import already placed under the old number that nobody
// has changed since are to be removed; a file a person changed is kept whole under .factory/studio/replaced/ first.
// A slice of this project already handed over is the same slice in the engineers' hands, never a clash.
func (s *Studio) settleClashes(c *cli.Call, needs Needs, mapping map[string]string, firstBuilt *built, earlier map[string]string) (map[string]string, []RenumberedOnResume, []string, error) {
	other := s.elsewhere()
	handed := map[string]bool{}
	if needs.Hand.HandedOver != nil {
		for _, id := range needs.Hand.HandedOver(s.Project) {
			handed[id] = true
		}
	}
	type clash struct{ old, now string }
	var clashes []clash
	for _, old := range keys(mapping) {
		now := mapping[old]
		if _, taken := other[now]; prefix(now) == "SLICE" && taken && !handed[now] {
			clashes = append(clashes, clash{old, now})
		}
	}
	if len(clashes) == 0 {
		return mapping, nil, nil, nil
	}
	var remove []string
	keptAside := map[string]string{}
	for _, cl := range clashes {
		if firstBuilt == nil {
			continue
		}
		for _, rel := range keys(firstBuilt.owners) {
			target := s.draftPath(rel)
			if firstBuilt.owners[rel] != cl.now || !isFile(target) {
				continue
			}
			here, _ := fileSHA(target)
			placed, wasPlaced := earlier[rel]
			if wasPlaced && here != placed {
				// Never blocked: a person changed this file, and the number is now another slice's. Their file is kept
				// whole, aside, before it is removed; the import's file comes in under the new number.
				if needs.KeepReplaced == nil {
					return nil, nil, nil, notJoined("keeping a replaced version")
				}
				data, _ := os.ReadFile(target)
				name := filepath.Base(rel)
				where, err := needs.KeepReplaced(c, "import-"+cl.now, map[string]string{name: string(data)},
					map[string]string{"what": "files", "about": "the file you changed under " + cl.now + " while a project was brought in"})
				if err != nil {
					return nil, nil, nil, err
				}
				keptAside[cl.now] = strings.TrimRight(where, "/") + "/"
				remove = append(remove, rel)
			} else if want := sha(firstBuilt.files[rel]); (wasPlaced && here == placed) || (!wasPlaced && here == want) {
				remove = append(remove, rel)
			}
		}
	}
	used, reserved := work.SliceIDs(s.Project)
	taken := map[int]bool{}
	for _, v := range mapping {
		if prefix(v) == "SLICE" {
			taken[number(v)] = true
		}
	}
	for n := range used {
		taken[n] = true
	}
	for n := range reserved {
		taken[n] = true
	}
	for id := range other {
		taken[number(id)] = true
	}
	for _, n := range ReservedNumbers(s.Project, "SLICE") {
		taken[n] = true
	}
	free := highest(taken) + 1
	out := map[string]string{}
	for k, v := range mapping {
		out[k] = v
	}
	var moved []RenumberedOnResume
	for _, cl := range clashes {
		out[cl.old] = formatID("SLICE", free)
		where := s.whereWords(other[cl.now][0])
		words := cl.old + " of the project was to be " + cl.now + " here, but " + where + " now uses " + cl.now + ", so it is " + out[cl.old] + "."
		if kept, ok := keptAside[cl.now]; ok {
			words += " What you had changed in it under " + cl.now + " is kept at " + kept + "; it comes in again as " + out[cl.old] + ", as the archive holds it."
		}
		moved = append(moved, RenumberedOnResume{ID: cl.old, WasToBe: cl.now, Now: out[cl.old], TakenBy: where, Words: words})
		free++
	}
	return out, moved, remove, nil
}

// Plan is `project import <archive> --plan`.
type Plan struct {
	Plan     bool `json:"plan"`
	Resuming bool `json:"resuming"`
	*Shared
	Writes string `json:"writes"`
	Note   string `json:"note"`
}

func (p *Plan) Words() string { return p.Note }

// Already is a file brought in before: answered, not refused.
type Already struct {
	Plan              bool                   `json:"plan"`
	Already           bool                   `json:"already"`
	Imported          bool                   `json:"imported"`
	Archive           ArchiveSaid            `json:"archive"`
	Mode              *string                `json:"mode"`
	IntoProject       *string                `json:"into_project"`
	FromProject       *string                `json:"from_project"`
	Map               map[string][][2]string `json:"map"`
	FinishedAt        *string                `json:"finished_at"`
	Writes            string                 `json:"writes"`
	FactoryAuthorized bool                   `json:"factory_authorized"`
	Note              string                 `json:"note"`
	Ready             *ReadyAll              `json:"ready,omitzero"`
}

func (a *Already) Words() string { return a.Note }

func already(in *incoming, r *ImportRecord, plan bool) *Already {
	day := ""
	if r.FinishedAt != nil {
		day = first10(*r.FinishedAt)
	}
	return &Already{Plan: plan, Already: true, Archive: ArchiveSaid{File: in.label, SHA256: in.sha256}, Mode: optional(r.Mode),
		IntoProject: optional(r.IntoProject), FromProject: optional(r.FromProject), Map: byKind(r.Map), FinishedAt: r.FinishedAt, Writes: "nothing",
		Note: "Already brought in on " + day + ". Nothing was changed."}
}

func activeItems(principles []obj) []principleItem {
	var out []principleItem
	for _, p := range principles {
		if str(p, "status") == "active" {
			revision, _ := whole(p["revision"])
			out = append(out, principleItem{ID: str(p, "id"), Revision: revision, Statement: str(p, "statement"), Status: "active"})
		}
	}
	return out
}

func valuesSet(mapping map[string]string) map[string]bool {
	out := map[string]bool{}
	for _, v := range mapping {
		out[v] = true
	}
	return out
}

func (s *Studio) shippedNow(c *cli.Call, needs Needs) ([]string, []string, bool) {
	if needs.Hand.Shipped == nil {
		return nil, nil, false
	}
	return needs.Hand.Shipped(c)
}

// plan is the same computation as run, then it stops. It writes nothing to the project; the map is kept beside the
// import records so the import that follows can say if the numbers moved in between.
func (s *Studio) plan(c *cli.Call, needs Needs, path string) (any, error) {
	p, err := s.prepare(c, needs, path)
	if err != nil {
		return nil, err
	}
	if p.finished != nil {
		return already(p.in, p.finished, true), nil
	}
	day := p.j.day
	if day == "" {
		day = s.stamp()[:10]
	}
	rowsHere := s.rowsForSlicesHere(activeItems(p.b.principles), valuesSet(p.mapping), p.in.name(), day, false, nil, true)
	_, inForce, ok := s.shippedNow(c, needs)
	shared := s.summary(summaryIn{in: p.in, mapping: p.mapping, mode: p.mode, into: p.into, b: p.b, how: p.how, why: p.why, notes: p.notes,
		numbers: p.numbers, j: p.j, rowsHere: rowsHere, renumNow: p.renumNow, inForce: inForce, inForceOK: ok})
	if p.record == nil {
		if err := s.keepPlan(p.in.sha256, p.mapping); err != nil {
			return nil, err
		}
	}
	return &Plan{Plan: true, Resuming: p.record != nil, Shared: shared, Writes: "nothing", Note: noteWords(p.in, shared, false, s.App, false)}, nil
}

// Imported is `project import <archive>` once it is in.
type Imported struct {
	Imported bool `json:"imported"`
	Resumed  bool `json:"resumed"`
	*Shared
	Placed           map[string]int `json:"placed"`
	AlreadyThere     int            `json:"already_there"`
	KeptYours        []KeptRow      `json:"kept_yours"`
	StructuralErrors []string       `json:"structural_errors"`
	NumbersMoved     []NumberMoved  `json:"numbers_moved"`
	Record           string         `json:"record"`
	Note             string         `json:"note"`
	Ready            *ReadyAll      `json:"ready,omitzero"`
	FinishedAt       *string        `json:"finished_at,omitzero"`
}

func (i *Imported) Words() string { return i.Note }

// KeptRow is a file the person changed or removed after it was brought in, kept as they left it.
type KeptRow struct {
	File  string `json:"file"`
	ID    string `json:"id"`
	How   string `json:"how"`
	Words string `json:"words"`
}

// NumberMoved is an ID whose number moved since the plan.
type NumberMoved struct {
	ID      string  `json:"id"`
	Planned *string `json:"planned"`
	Now     string  `json:"now"`
}

func stoppedWords(s *Studio, id, rel string, ours bool) string {
	kind := prefix(id)
	noun, ok := nouns[kind]
	if !ok {
		noun = "file"
	}
	if ours {
		return "Bringing in stopped: " + rel + " is in the workspace but is not the file this import brings in for " + id + ", which came with the project. " +
			"Move that file out of the workspace, then run the import again with the same file."
	}
	fix := "Move it out of the workspace, then run the import again with the same file."
	if command, renumberable := map[string]string{"SLICE": "slice renumber", "EPIC": "epic renumber", "IDEA": "idea renumber"}[kind]; renumberable {
		fix = s.say("Give that "+noun+" a new number ("+command+" "+id+"), then run the import again with the same file.",
			"Give that "+noun+" a new number, then run the import again with the same file.")
	}
	return "Bringing in stopped: " + id + " is now used by another " + noun + " here (" + rel + "), made after the numbers were given out. " + fix
}

func stoppedOS(err error) string {
	words := reason(err)
	if words != "" {
		words = strings.ToLower(words[:1]) + words[1:]
	}
	return "Bringing in stopped part way: " + words + ". Run it again with the same file; nothing already brought in is repeated."
}

// withinDraft: no folder between the draft and the target is a link.
func (s *Studio) withinDraft(target string) bool {
	rel, err := filepath.Rel(s.Draft, filepath.Dir(target))
	if err != nil || strings.HasPrefix(rel, "..") {
		return false
	}
	current := s.Draft
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == "." || part == "" {
			continue
		}
		current = filepath.Join(current, part)
		if isLink(current) {
			return false
		}
	}
	return true
}

func oursOf(b *built, earlier map[string]string) map[string]bool {
	out := map[string]bool{}
	for rel := range earlier {
		if owner, ok := b.owners[rel]; ok {
			out[owner] = true
		}
	}
	return out
}

// foreignFile is the first file here that holds one of the new IDs, is not exactly what this import writes and was
// not placed by this import: (ID, file, whether this import has already placed part of that ID).
func (s *Studio) foreignFile(b *built, targets, earlier map[string]string) (string, string, bool, bool) {
	ours := oursOf(b, earlier)
	for _, rel := range keys(targets) {
		target := s.draftPath(rel)
		owner := b.owners[rel]
		if !s.withinDraft(target) || isLink(target) {
			return owner, rel, ours[owner], true
		}
		if _, placed := earlier[rel]; placed {
			continue
		}
		if exists(target) {
			if !isFile(target) {
				return owner, rel, ours[owner], true
			}
			if sum, _ := fileSHA(target); sum != targets[rel] {
				return owner, rel, ours[owner], true
			}
		}
	}
	for _, rel := range keys(targets) {
		if !strings.HasPrefix(rel, "specs/slices/") {
			continue
		}
		owner := b.owners[rel]
		if ours[owner] {
			continue // the person renamed or replaced the spec this import brought in
		}
		for _, other := range listFiles(s.draftPath("specs/slices"), func(name string) bool {
			m := specNameRE.FindStringSubmatch(name)
			return m != nil && m[1] == owner
		}) {
			if _, ok := targets[s.rel(other)]; !ok {
				return owner, s.rel(other), false, true
			}
		}
	}
	folders := map[string]string{}
	for rel, owner := range b.owners {
		if (strings.HasPrefix(rel, "product/mocks/") || strings.HasPrefix(rel, "product/prds/") || strings.HasPrefix(rel, "product/designs/")) && !ours[owner] {
			parts := strings.Split(rel, "/")
			folders[strings.Join(parts[:3], "/")] = owner
		}
	}
	for _, folder := range keys(folders) {
		path := s.draftPath(folder)
		if isLink(path) {
			return folders[folder], folder, false, true
		}
		if !isDir(path) {
			continue
		}
		var found string
		_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
			if err == nil && found == "" && d.Type().IsRegular() {
				if _, ok := targets[s.rel(p)]; !ok {
					found = s.rel(p)
				}
			}
			return nil
		})
		if found != "" {
			return folders[folder], found, false, true
		}
	}
	return "", "", false, false
}

// placeOne places one file: "placed"; "there" when it is already there with exactly these bytes; "yours" when an
// earlier run placed it and the person has changed it since; "gone" when an earlier run placed it and it has since
// been moved or removed here. Stops when something else holds its place.
func (s *Studio) placeOne(digest, staging, rel, want, owner string, earlier map[string]string, ours map[string]bool) (string, error) {
	target := s.draftPath(rel)
	if !s.withinDraft(target) || isLink(target) {
		return "", refuse(stoppedWords(s, owner, rel, ours[owner]))
	}
	_, placedBefore := earlier[rel]
	if exists(target) {
		if sum, ok := fileSHA(target); ok && isFile(target) && sum == want {
			return "there", nil
		}
		if placedBefore && isFile(target) {
			return "yours", nil
		}
		return "", refuse(stoppedWords(s, owner, rel, ours[owner]))
	}
	if placedBefore {
		return "gone", nil
	}
	source := filepath.Join(staging, filepath.FromSlash(rel))
	if sum, ok := fileSHA(source); isLink(source) || !ok || sum != want {
		return "", refuse("Bringing in stopped part way: a staged file is missing or changed. Run it again with the same file; nothing already brought in is repeated.")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(source, target); err != nil {
		return "", err
	}
	return "placed", s.notePlaced(digest, rel, want)
}

func whatFile(rel string) string {
	what, _ := described("workspace/" + rel)
	if strings.HasPrefix(what, "The ") {
		return lowerFirst(what)
	}
	return what
}

func keptRow(rel, owner, how string) KeptRow {
	what := whatFile(rel)
	words := "You changed " + what + " after it was brought in; your version was kept."
	if how != "yours" {
		words = upperFirst(what) + " was brought in, then moved or removed here; MACH did not bring it in again."
	}
	return KeptRow{File: rel, ID: owner, How: how, Words: words}
}

func itemSHA(item obj) string { return sha(compactSorted(item)) }

// mergeSets: the principles and needs, added by ID to what is here and written whole (Needs.SaveSet). An item
// already here with the same content is skipped; one this import added earlier and the person has changed or
// removed since is theirs; any other with that ID stops. Returns how many were already there.
func (s *Studio) mergeSets(c *cli.Call, needs Needs, in *incoming, b *built, mode, into string, placed map[string]int, earlier map[string]string, yours *[]KeptRow) (int, error) {
	there := 0
	for _, set := range []struct {
		kind, rel, key, list string
		items                []obj
	}{{"PP", principlesRel, "id", "principles", b.principles}, {"TN", needsRel, "need_id", "needs", b.needs}} {
		whole := set.rel + "#file" // a new project's needs.json written for its "nothing to say" answers alone
		carriesNone := set.kind == "TN" && mode == "new" && in.needs != nil && len(b.needsNone) > 0
		if len(set.items) == 0 && !carriesNone {
			continue
		}
		current, _ := readObj(s.draftPath(set.rel))
		mine := map[string]obj{}
		for _, item := range list(current, set.list) {
			if p, ok := item.(map[string]any); ok {
				mine[str(p, set.key)] = p
			}
		}
		var added []obj
		for _, item := range set.items {
			id := str(item, set.key)
			have, ok := mine[id]
			mark := set.rel + "#" + id
			_, placedBefore := earlier[mark]
			switch {
			case !ok && placedBefore:
				*yours = append(*yours, KeptRow{File: set.rel, ID: id, How: "gone", Words: id + " was brought in, then retired or removed here; MACH did not bring it in again."})
			case !ok:
				mine[id] = item
				added = append(added, item)
			case string(canonical(have)) == string(canonical(item)):
				there++
			case placedBefore:
				*yours = append(*yours, KeptRow{File: set.rel, ID: id, How: "yours", Words: "You changed " + id + " after it was brought in; your version was kept."})
			default:
				return there, refuse(stoppedWords(s, id, set.rel, false))
			}
		}
		_, wholeBefore := earlier[whole]
		writeWholeSet := carriesNone && current == nil && !wholeBefore
		if len(added) == 0 && !writeWholeSet {
			continue
		}
		ids := keys(mine)
		sort.SliceStable(ids, func(i, j int) bool { return number(ids[i]) < number(ids[j]) })
		var merged []any
		for _, id := range ids {
			merged = append(merged, mine[id])
		}
		var data obj
		if set.kind == "PP" {
			data = obj{"schema_version": 1, "project_id": into, "principles": canonicalPrinciples(merged)}
		} else {
			none := strs(current["none"])
			if current["none"] == nil || (mode == "new" && current == nil) {
				none = strs(b.needsNone)
			}
			var ordered []any
			for _, kind := range rules.NeedKinds {
				if containsString(none, kind) {
					ordered = append(ordered, kind)
				}
			}
			if ordered == nil {
				ordered = []any{}
			}
			data = obj{"schema_version": 1, "project_id": into, "needs": canonicalNeeds(merged), "none": ordered}
		}
		if needs.SaveSet == nil {
			return there, notJoined("writing the project's principles and technical needs")
		}
		kind, what := "needs", "Bringing in the project's technical needs"
		if set.kind == "PP" {
			kind, what = "principles", "Bringing in the project's principles"
		}
		if err := needs.SaveSet(c, kind, toValue(data), what); err != nil {
			return there, err
		}
		for _, item := range added {
			if err := s.notePlaced(in.sha256, set.rel+"#"+str(item, set.key), itemSHA(item)); err != nil {
				return there, err
			}
		}
		if writeWholeSet {
			sum, _ := fileSHA(s.draftPath(set.rel))
			if err := s.notePlaced(in.sha256, whole, sum); err != nil {
				return there, err
			}
		}
		counted := "needs"
		if set.kind == "PP" {
			counted = "principles"
		}
		placed[counted] += len(added)
	}
	return there, nil
}

// canonicalPrinciples and canonicalNeeds are the sets in the issue rules' canonical form.
func canonicalPrinciples(items []any) any {
	var typed []rules.Principle
	if jsonUnmarshal(canonical(items), &typed) != nil {
		return items
	}
	v, err := decodeAny([]byte(rules.PrinciplesCanonical(typed)))
	if err != nil {
		return items
	}
	return v
}

func canonicalNeeds(items []any) any {
	var typed []rules.Need
	if jsonUnmarshal(canonical(items), &typed) != nil {
		return items
	}
	v, err := decodeAny([]byte(rules.NeedsCanonical(typed)))
	if err != nil {
		return items
	}
	return v
}

// run is `project import <archive>`: every check, the numbers, the rewrite; then the record, the staging and the
// placing.
func (s *Studio) run(c *cli.Call, needs Needs, path string, readyStep bool) (any, error) {
	p, err := s.prepare(c, needs, path)
	if err != nil {
		return nil, err
	}
	in := p.in
	if p.finished != nil {
		return already(in, p.finished, false), nil
	}
	mapping, b := p.mapping, p.b
	recordPath := s.recordPath(in.sha256)
	staging := filepath.Join(s.importsFolder(), in.sha256[:16], "files")
	targets := map[string]string{}
	for rel, data := range b.files {
		targets[rel] = sha(data)
	}
	before := map[string]bool{}
	for _, e := range s.destinationErrors(needs) {
		before[e] = true
	}
	resuming := p.record != nil
	var record *ImportRecord
	if resuming {
		record = p.record
		firstTargets := map[string]string{}
		for rel, data := range p.first.files {
			firstTargets[rel] = sha(data)
		}
		if !equalMaps(record.Targets, firstTargets) {
			return nil, refuse("Bringing in stopped part way: this MACH rewrites the archive's files differently from the one that started the import. " +
				"Run it again with the MACH that started it.")
		}
		if len(p.renumNow) > 0 { // numbers taken meanwhile by the engineers: the map and every file it changes, recorded first
			fresh := s.newRecord(in, mapping, p.mode, p.into, b, targets, p.why, p.j)
			record.Map, record.Targets, record.Facts, record.Order, record.Notes = fresh.Map, fresh.Targets, fresh.Facts, fresh.Order, fresh.Notes
			record.WasReady, record.HeldBack, record.ShippedThere, record.NotAssessed = fresh.WasReady, fresh.HeldBack, fresh.ShippedThere, fresh.NotAssessed
			record.RenumberedOnResume = append(record.RenumberedOnResume, p.renumNow...)
			if err := s.writeRecord(recordPath, record); err != nil {
				return nil, err
			}
		}
	} else {
		if owner, rel, ours, found := s.foreignFile(b, targets, map[string]string{}); found {
			return nil, refuseUnchanged(stoppedWords(s, owner, rel, ours))
		}
		s.ensureIgnored(c)
		record = s.newRecord(in, mapping, p.mode, p.into, b, targets, p.why, p.j)
		if err := s.writeRecord(recordPath, record); err != nil { // 1. recorded before anything is placed
			return nil, err
		}
	}
	var moved []NumberMoved
	if !resuming {
		if planned := s.plannedMap(in.sha256); planned != nil {
			for _, old := range keys(mapping) {
				if planned[old] != mapping[old] {
					moved = append(moved, NumberMoved{ID: old, Planned: optional(planned[old]), Now: mapping[old]})
				}
			}
		}
	}
	// What an earlier run placed. A file placed then and changed since is the person's edit: kept, never a reason to stop.
	earlier := s.placedSoFar(record)
	if resuming && len(p.renumNow) > 0 {
		removed := s.removeOurs(p.remove)
		for _, rel := range removed {
			delete(earlier, rel)
		}
		if earlier, err = s.replaceUnchanged(in.sha256, staging, b, targets, earlier); err != nil {
			return nil, refuse(stoppedOS(err))
		}
	}
	// 2. Staging: every file, already rewritten, rebuilt from the archive when it is missing (the rewrite is
	// deterministic).
	for _, rel := range keys(b.files) {
		target := filepath.Join(staging, filepath.FromSlash(rel))
		if sum, ok := fileSHA(target); ok && !isLink(target) && sum == targets[rel] {
			continue
		}
		if _, placed := earlier[rel]; placed || isFile(s.draftPath(rel)) {
			continue // already placed by an earlier run; placing checks its bytes
		}
		if err := writeWhole(target, b.files[rel]); err != nil {
			return nil, refuse(stoppedOS(err))
		}
	}
	// 3. Placing, in order, each step looking before it writes.
	placed := map[string]int{}
	var yours []KeptRow
	there := 0
	if owner, rel, ours, found := s.foreignFile(b, targets, earlier); found {
		return nil, refuse(stoppedWords(s, owner, rel, ours))
	}
	ours := oursOf(b, earlier)
	mergedSets := false
	for _, st := range b.steps {
		if st.name == "epics" {
			n, err := s.mergeSets(c, needs, in, b, p.mode, p.into, placed, earlier, &yours)
			if err != nil {
				return nil, wrapOS(err)
			}
			there += n
			mergedSets = true
		}
		for _, rel := range st.rels {
			done, err := s.placeOne(in.sha256, staging, rel, targets[rel], b.owners[rel], earlier, ours)
			if err != nil {
				return nil, wrapOS(err)
			}
			switch done {
			case "placed":
				placed[st.name]++
			case "there":
				there++
			default:
				yours = append(yours, keptRow(rel, b.owners[rel], done))
			}
		}
	}
	if !mergedSets {
		n, err := s.mergeSets(c, needs, in, b, p.mode, p.into, placed, earlier, &yours)
		if err != nil {
			return nil, wrapOS(err)
		}
		there += n
	}
	if len(b.order) > 0 {
		if needs.Hand.PlaceOrder == nil {
			return nil, notJoined("the hand-off ledger's order of each epic")
		}
		n, written, err := needs.Hand.PlaceOrder(s.Project, b.order, p.first.order)
		if err != nil {
			return nil, refuse(stoppedOS(err))
		}
		there += n
		if written > 0 {
			placed["order"] += written
		}
	}
	n, err := s.placeNotes(b, placed, p.first.notes)
	if err != nil {
		return nil, refuse(stoppedOS(err))
	}
	there += n
	// 3b. This project's own slices still being written, against each principle that came: a Not assessed row where
	// they do not answer it. Last, after the principles are in; a second run finds the rows there and adds none.
	day := p.j.day
	if day == "" {
		day = s.stamp()[:10]
	}
	incomingActive := activeItems(b.principles)
	rowsHere := s.rowsForSlicesHere(incomingActive, valuesSet(mapping), in.name(), day, true, nil, true)

	// 4. Finished: the check once more, the record kept (with everything it placed), staging and the log removed.
	var introduced []string
	for _, e := range needs.Structural(s.Draft) {
		if !before[e] {
			introduced = append(introduced, e)
		}
	}
	finishedAt := s.stamp()
	record.FinishedAt = &finishedAt
	record.StructuralErrors = nonNil(introduced)
	record.Placed = s.placedSoFar(record)
	record.KeptYours = []string{}
	for _, row := range yours {
		record.KeptYours = append(record.KeptYours, row.File)
	}
	record.NotAssessed = nil
	for _, row := range append(append([]RowWritten{}, b.notAssessed...), rowsHere...) {
		record.NotAssessed = append(record.NotAssessed, row.record(false))
	}
	// This project's slices already marked ready that do not answer a principle that came: not assessed too, the row
	// written only when the slice is reopened; listed so status, reopening and a later export know them.
	works := s.slices()
	for _, row := range s.rowsForSlicesHere(incomingActive, valuesSet(mapping), in.name(), day, false, nil, false) {
		status := str(works[row.Slice], "status")
		if !editableStatus(status) && status != "superseded" {
			record.NotAssessed = append(record.NotAssessed, row.record(true))
		}
	}
	if record.NotAssessed == nil {
		record.NotAssessed = []NotAssessedRow{}
	}
	record.DependenciesAdded = []DependencyAdded{}
	for _, row := range b.dependenciesAdded {
		record.DependenciesAdded = append(record.DependenciesAdded, DependencyAdded{Slice: row.Slice, On: row.On, Rule: row.Rule, Added: row.Added})
	}
	if err := s.writeRecord(recordPath, record); err != nil {
		return nil, err
	}
	s.tidy(in.sha256)

	_, inForce, ok := s.shippedNow(c, needs)
	shared := s.summary(summaryIn{in: in, mapping: mapping, mode: p.mode, into: p.into, b: b, how: p.how, why: p.why, notes: p.notes, numbers: p.numbers,
		j: p.j, rowsHere: rowsHere, renumNow: p.renumNow, inForce: inForce, inForceOK: ok})
	note := noteWords(in, shared, true, s.App, readyStep)
	if len(yours) > 0 {
		var said []string
		for _, row := range first(yours, 5) {
			said = append(said, row.Words)
		}
		note += " " + strings.Join(said, " ")
		if len(yours) > 5 {
			note += " And " + plural(len(yours)-5, "more file") + ": listed under kept_yours."
		}
	}
	if len(moved) > 0 {
		var said []string
		for _, row := range moved {
			planned := ""
			if row.Planned != nil {
				planned = *row.Planned
			}
			said = append(said, row.ID+" was to be "+planned+" and is "+row.Now)
		}
		note += " The numbers moved since the plan: " + strings.Join(said, "; ") + "."
	}
	if len(introduced) > 0 {
		note += " The workspace has " + plural(len(introduced), "problem") + " it did not have before; the files stay as they are: " + strings.Join(first(introduced, 3), "; ") + "."
	}
	return &Imported{Imported: true, Resumed: resuming, Shared: shared, Placed: placed, AlreadyThere: there, KeptYours: orEmpty(yours),
		StructuralErrors: nonNil(introduced), NumbersMoved: orEmpty(moved), Record: s.projectRel(recordPath), Note: note}, nil
}

func wrapOS(err error) error {
	var pathErr *os.PathError
	var linkErr *os.LinkError
	if errors.As(err, &pathErr) || errors.As(err, &linkErr) {
		return refuse(stoppedOS(err))
	}
	return err
}

func equalMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func (s *Studio) writeRecord(path string, r *ImportRecord) error {
	data, err := canonicalRecord(r)
	if err != nil {
		return err
	}
	return writeWhole(path, data)
}

func (s *Studio) newRecord(in *incoming, mapping map[string]string, mode, into string, b *built, targets map[string]string, why []string, j joined) *ImportRecord {
	day := j.day
	if day == "" {
		day = s.stamp()[:10]
	}
	r := &ImportRecord{SchemaVersion: RecordVersion, ArchiveSHA256: in.sha256, Mode: mode, FromProject: in.projectID(), FromProjectName: in.name(),
		IntoProject: into, StartedAt: s.stamp(), Day: day, Map: mapping, WhyNumbered: nonNil(why), Targets: targets,
		PrinciplesMatched: j.matched, HerePrinciples: orEmpty(j.here), Order: b.order, Notes: b.notes,
		Archive: RecordArchive{File: in.label, Path: in.path, ExportedAt: optional(in.manifest.ExportedAt), MachVersion: in.manifest.MachVersion}}
	r.WasReady = map[string]bool{}
	for _, id := range readyInSource(in) {
		r.WasReady[mapping[id]] = true
	}
	r.HeldBack = []string{}
	for _, id := range heldBackInSource(in) {
		r.HeldBack = append(r.HeldBack, mapping[id])
	}
	r.ShippedThere = shippedThere(in, mapping)
	r.NotAssessed = []NotAssessedRow{}
	for _, row := range b.notAssessed {
		r.NotAssessed = append(r.NotAssessed, row.record(false))
	}
	r.Merges = Merges{Principles: []string{}, Needs: []string{}}
	for _, p := range b.principles {
		r.Merges.Principles = append(r.Merges.Principles, str(p, "id"))
	}
	for _, p := range b.needs {
		r.Merges.Needs = append(r.Merges.Needs, str(p, "need_id"))
	}
	f := RecordFacts{LastReadGitHubAt: in.facts.lastRead, Slices: map[string]RecordSlice{}, Jira: map[string]string{}, EpicJira: map[string]string{},
		Requests: map[string]int{}, IdeaSources: map[string]map[string]any{}, LookupsRemoved: map[string]int{}}
	for id, fact := range in.facts.slices {
		row := RecordSlice{Revision: fact.revision}
		if fact.was != "" {
			was := fact.was
			row.Was = &was
		}
		f.Slices[mapping[id]] = row
		if fact.jira != "" {
			f.Jira[mapping[id]] = fact.jira
		}
		if fact.request != nil {
			f.Requests[mapping[id]] = *fact.request
		}
	}
	for id, key := range in.facts.epics {
		f.EpicJira[mapping[id]] = key
	}
	for id, source := range in.ideaSources {
		f.IdeaSources[mapping[id]] = source
	}
	for id, n := range in.lookupsRemoved {
		if n > 0 {
			f.LookupsRemoved[mapping[id]] = n
		}
	}
	for _, idea := range in.ideas {
		if child(idea, "verdict") != nil {
			from := "the old repository"
			f.VerdictsFrom = &from
		}
	}
	if mode == "join" {
		f.Project = &IncomingProject{Name: str(in.project, "name"), Vision: str(in.project, "vision"), Outcomes: nonNil(strs(in.project["outcomes"]))}
	}
	r.Facts = f
	if r.Order == nil {
		r.Order = map[string][]string{}
	}
	if r.Notes == nil {
		r.Notes = map[string]string{}
	}
	if r.PrinciplesMatched == nil {
		r.PrinciplesMatched = map[string]Matched{}
	}
	return r
}

// tidy removes staging, the log of what was placed and the plan's map, once the record holds what it needs.
func (s *Studio) tidy(digest string) {
	os.RemoveAll(filepath.Join(s.importsFolder(), digest[:16]))
	for _, path := range []string{s.planPath(digest), s.placedLogPath(digest)} {
		if isFile(path) {
			os.Remove(path)
		}
	}
}

// removeOurs removes the files this import placed under a number it gave up (its own, unchanged), and a folder of
// design mocks left empty.
func (s *Studio) removeOurs(rels []string) []string {
	var gone []string
	for _, rel := range rels {
		target := s.draftPath(rel)
		if isFile(target) && s.withinDraft(target) && os.Remove(target) == nil {
			gone = append(gone, rel)
			if strings.HasPrefix(rel, "product/mocks/") {
				if entries, err := os.ReadDir(filepath.Dir(target)); err == nil && len(entries) == 0 {
					os.Remove(filepath.Dir(target))
				}
			}
		}
	}
	return gone
}

// replaceUnchanged: after a slice was given another number on resuming, a file an earlier run placed that names it,
// and that nobody has changed since, is this import's own and is put right. One the person changed is theirs.
func (s *Studio) replaceUnchanged(digest, staging string, b *built, targets, earlier map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range earlier {
		out[k] = v
	}
	for _, rel := range keys(targets) {
		old, ok := out[rel]
		target := s.draftPath(rel)
		if !ok || old == targets[rel] || !isFile(target) {
			continue
		}
		if sum, _ := fileSHA(target); sum != old {
			continue
		}
		source := filepath.Join(staging, filepath.FromSlash(rel))
		if err := writeWhole(source, b.files[rel]); err != nil {
			return nil, err
		}
		if err := os.Rename(source, target); err != nil {
			return nil, err
		}
		if err := s.notePlaced(digest, rel, targets[rel]); err != nil {
			return nil, err
		}
		out[rel] = targets[rel]
	}
	return out, nil
}

// placeNotes puts the resume notes into the session (session.json notes), only where the new slice has none. A
// note this import placed under a number a resume gave up is taken off that number.
func (s *Studio) placeNotes(b *built, placed map[string]int, before map[string]string) (int, error) {
	if len(b.notes) == 0 {
		return 0, nil
	}
	path := filepath.Join(s.Home, "session.json")
	session, ok := readObj(path)
	if !ok {
		session = obj{}
	}
	for key, value := range map[string]any{"schema_version": 1.0, "baseline": obj{}, "notes": obj{}, "resolutions": obj{}, "current_slice": nil} {
		if _, has := session[key]; !has {
			session[key] = value
		}
	}
	notes := child(session, "notes")
	if notes == nil {
		notes = obj{}
		session["notes"] = notes
	}
	there := 0
	changed := false
	for old, note := range before {
		if _, kept := b.notes[old]; !kept {
			if entry, ok := notes[old].(map[string]any); ok && str(entry, "note") == note {
				delete(notes, old)
				changed = true
			}
		}
	}
	for _, id := range keys(b.notes) {
		if _, has := notes[id]; has {
			there++
			continue
		}
		notes[id] = obj{"note": b.notes[id], "saved_at": s.stamp()}
		placed["notes"]++
		changed = true
	}
	if changed {
		// session.json is Studio's session record; an import adds resume notes to it and nothing else, written whole.
		if err := writeWhole(path, canonical(session)); err != nil {
			return there, err
		}
	}
	return there, nil
}

// ensureIgnored keeps the workspace out of `git status` (Studio.ensure_ignored), so what is placed never dirties
// the project's own folder.
func (s *Studio) ensureIgnored(c *cli.Call) {
	_ = ensureIgnored(c, s.Project)
}

// SetAside is `project import --abandon`.
type SetAside struct {
	SetAside          bool             `json:"set_aside"`
	Archive           ArchiveSaid      `json:"archive"`
	FromProject       *string          `json:"from_project"`
	BroughtIn         []BroughtIn      `json:"brought_in"`
	NumbersReleased   map[string][]int `json:"numbers_released"`
	Record            string           `json:"record"`
	FactoryAuthorized bool             `json:"factory_authorized"`
	Note              string           `json:"note"`
}

func (a *SetAside) Words() string { return a.Note }

// BroughtIn is an ID an import set aside had brought in, what it was, its files.
type BroughtIn struct {
	ID    string   `json:"id"`
	Was   *string  `json:"was"`
	Files []string `json:"files"`
}

func recordMatches(which string, r *ImportRecord) bool {
	stem := strings.TrimSuffix(filepath.Base(r.path), ".json")
	if which == stem || which == r.ArchiveSHA256 || (r.Archive.File != "" && which == r.Archive.File) {
		return true
	}
	return r.Archive.File != "" && (filepath.Base(which) == r.Archive.File || (r.Archive.Path != "" && which == r.Archive.Path))
}

// ownerOf is the ID a draft file belongs to, from its path.
func ownerOf(rel string) string {
	if rel == projectRel {
		return "the project"
	}
	if m := ownerIDRE.FindString(rel); m != "" {
		return m
	}
	return rel
}

// setAside is `project import --abandon [<which>]`, on the product manager's word: the import that stopped part way
// is set aside. Its record is kept (renamed, with everything it placed), so its numbers are no longer held and
// `project imports` still answers. Every file already placed stays exactly where it is.
func (s *Studio) setAside(which string) (*SetAside, error) {
	if s.unattended() {
		return nil, refuseCode(Unattended, "Setting aside a project being brought in is a product manager's act; a supervised execution does not do it. "+nothingChanged)
	}
	var waiting []*ImportRecord
	for _, r := range readRecords(s.Project) {
		if r.open() {
			waiting = append(waiting, r)
		}
	}
	if len(waiting) == 0 {
		return nil, refuseUnchanged("No project is part way through being brought in here, so there is nothing to set aside.")
	}
	chosen := waiting
	if which != "" {
		chosen = nil
		for _, r := range waiting {
			if recordMatches(which, r) {
				chosen = append(chosen, r)
			}
		}
	}
	if len(chosen) == 0 {
		var names []string
		for _, r := range waiting {
			name := r.Archive.File
			if name == "" {
				name = strings.TrimSuffix(filepath.Base(r.path), ".json")
			}
			names = append(names, name)
		}
		return nil, refuseUnchanged("No project being brought in here matches '" + archive.Shown(which) + "'. The one waiting is " + listing(names) + ".")
	}
	if len(chosen) > 1 {
		var names []string
		for _, r := range chosen {
			name := r.Archive.File
			if name == "" {
				name = "an archive"
			}
			names = append(names, name+" (record "+strings.TrimSuffix(filepath.Base(r.path), ".json")+")")
		}
		return nil, refuseUnchanged("More than one project is part way through being brought in here: " + listing(names) + ". Say which one to set aside.")
	}
	r := chosen[0]
	placed := s.placedSoFar(r)
	back := map[string]string{}
	for old, now := range r.Map {
		back[now] = old
	}
	owners := map[string]map[string]bool{}
	for _, key := range keys(placed) {
		rel, item, isItem := strings.Cut(key, "#")
		id := ownerOf(rel)
		if isItem {
			id = item
			if item == "file" {
				id = "the technical needs"
			}
		}
		if isItem || isFile(s.draftPath(rel)) {
			if owners[id] == nil {
				owners[id] = map[string]bool{}
			}
			owners[id][rel] = true
		}
	}
	ids := keys(owners)
	sort.SliceStable(ids, func(i, j int) bool {
		ki, kj := "~", "~"
		if k, ok := splitID(ids[i]); ok {
			ki = k
		}
		if k, ok := splitID(ids[j]); ok {
			kj = k
		}
		if ki != kj {
			return ki < kj
		}
		return ids[i] < ids[j]
	})
	brought := []BroughtIn{}
	for _, id := range ids {
		row := BroughtIn{ID: id, Files: keys(owners[id])}
		if was, ok := back[id]; ok {
			row.Was = &was
		}
		brought = append(brought, row)
	}
	now := s.stamp()
	r.SetAsideAt = &now
	r.Placed = placed
	target := filepath.Join(s.importsFolder(), r.ArchiveSHA256[:16]+".set-aside-"+strings.NewReplacer("-", "", ":", "").Replace(now)+".json")
	if err := s.writeRecord(target, r); err != nil {
		return nil, err
	}
	os.Remove(r.path)
	s.tidy(r.ArchiveSHA256)
	name := r.fileName()
	kept := "Nothing from it had been brought in yet."
	if len(ids) > 0 {
		them := "them"
		if len(ids) == 1 {
			them = "it"
		}
		more := ""
		if len(ids) > 8 {
			more = " and others"
		}
		kept = "What it had already brought in stays where it is: " + listing(first(ids, 8)) + more + " (listed under brought_in). Keep " + them +
			", or remove " + them + " if you do not want " + them + "."
	}
	released := map[string][]int{}
	for _, kind := range kindOrder {
		var numbers []int
		for _, v := range r.Map {
			if prefix(v) == kind {
				numbers = append(numbers, number(v))
			}
		}
		if numbers != nil {
			sort.Ints(numbers)
			released[kind] = numbers
		}
	}
	return &SetAside{SetAside: true, Archive: ArchiveSaid{File: name, SHA256: r.ArchiveSHA256}, FromProject: optional(r.FromProject), BroughtIn: brought,
		NumbersReleased: released, Record: s.projectRel(target),
		Note: "MACH stopped bringing in the project from " + name + " and set it aside. " + kept + " The numbers it was holding are free again, and nothing else was changed."}, nil
}

// RenamedHere: `slice renumber` / `epic renumber` (or `idea renumber`) here. Every finished or set-aside import
// record that names old as one of its IDs here now names new, and keeps the renaming, so the rows stay vouched for,
// marking ready in one step still finds the slice, and `project imports` answers through the chain. An import still
// unfinished is left as it is. Returns the records changed, relative to the project (project_import.renamed_here).
func RenamedHere(project, old, now, at string) ([]string, error) {
	var changed []string
	for _, r := range readRecords(project) {
		named := false
		for _, v := range r.Map {
			named = named || v == old
		}
		for _, row := range r.NotAssessed {
			named = named || row.Slice == old || row.Principle == old
		}
		if r.open() || !named || r.unreadable {
			continue
		}
		swap := func(v string) string {
			if v == old {
				return now
			}
			return v
		}
		for k, v := range r.Map {
			r.Map[k] = swap(v)
		}
		was := r.WasReady
		r.WasReady = map[string]bool{}
		for k, v := range was {
			r.WasReady[swap(k)] = v
		}
		notes := r.Notes
		r.Notes = map[string]string{}
		for k, v := range notes {
			r.Notes[swap(k)] = v
		}
		order := r.Order
		r.Order = map[string][]string{}
		for k, v := range order {
			var items []string
			for _, i := range v {
				items = append(items, swap(i))
			}
			r.Order[swap(k)] = nonNil(items)
		}
		for i := range r.HeldBack {
			r.HeldBack[i] = swap(r.HeldBack[i])
		}
		for i := range r.ShippedThere {
			r.ShippedThere[i] = swap(r.ShippedThere[i])
		}
		for i := range r.NotAssessed {
			r.NotAssessed[i].Slice = swap(r.NotAssessed[i].Slice)
			r.NotAssessed[i].Principle = swap(r.NotAssessed[i].Principle)
		}
		for i := range r.DependenciesAdded {
			d := &r.DependenciesAdded[i]
			d.Slice, d.On = swap(d.Slice), swap(d.On)
			if head, tail, ok := strings.Cut(d.Rule, "/"); ok && head == old {
				d.Rule = now + "/" + tail
			}
		}
		f := &r.Facts
		f.Slices = renameKeys(f.Slices, swap)
		f.Jira = renameKeys(f.Jira, swap)
		f.EpicJira = renameKeys(f.EpicJira, swap)
		f.Requests = renameKeys(f.Requests, swap)
		f.IdeaSources = renameKeys(f.IdeaSources, swap)
		f.LookupsRemoved = renameKeys(f.LookupsRemoved, swap)
		r.RenumberedHere = append(r.RenumberedHere, RenumberedHere{From: old, To: now, At: at})
		data, err := canonicalRecord(r)
		if err != nil {
			return changed, err
		}
		if err := writeWhole(r.path, data); err != nil {
			return changed, err
		}
		rel, _ := filepath.Rel(project, r.path)
		changed = append(changed, filepath.ToSlash(rel))
	}
	return changed, nil
}

func renameKeys[V any](m map[string]V, swap func(string) string) map[string]V {
	if m == nil {
		return nil
	}
	out := map[string]V{}
	for k, v := range m {
		out[swap(k)] = v
	}
	return out
}
