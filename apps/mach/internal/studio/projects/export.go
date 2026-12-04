package projects

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/slice"
	"mach/internal/studio/projects/archive"
)

// `project export`: the whole Product Studio project in one archive that names no repository (M21 sections 1, 2.1,
// 2.4, 3, 7.1 and "Moving a project as it was"). It reads the draft workspace and Studio's records beside it, and
// completes the picture from GitHub through Hand.Complete; it strips every field that names a repository, an
// account or an issue, keeps what the source knew that is not a workspace file in facts.json, and reads every text
// it is about to write for the repository, a login, a folder on this computer or a secret, refusing on any. It
// writes one file, the archive. Nothing else changes.

// FactsVersion is facts.json's schema_version.
const FactsVersion = 1

const (
	exportNote   = "The project is in one file. It names no repository and no account. Nothing was sent anywhere."
	onlyThere    = "Drafts never marked ready, PRDs, designs, ideas' working files and interview notes exist only on the computer where they were written."
	fromGitHubTo = onlyThere + " Export there to include them."
)

var staysBehind = []string{"approvals", "GitHub issues and their numbers", "Jira keys (listed in the archive for the report)", "requests", "ready folders"}

// Facts is facts.json: what the source knew that is not a workspace file, identifiers and words only. Fields are in
// the order 0.38.1 writes them (sorted).
type Facts struct {
	Epics            map[string]EpicFact  `json:"epics"`
	Ideas            map[string]IdeaFact  `json:"ideas"`
	LastReadGitHubAt *string              `json:"last_read_github_at"`
	LookupsRemoved   map[string]int       `json:"lookups_removed"`
	NotAssessed      []NotAssessedFact    `json:"not_assessed,omitzero"`
	Order            map[string][]string  `json:"order"`
	SchemaVersion    int                  `json:"schema_version"`
	Slices           map[string]SliceFact `json:"slices"`
}

// EpicFact is an epic's Jira key, left behind.
type EpicFact struct {
	Jira *string `json:"jira"`
}

// IdeaFact is what an idea's source was, when it named an issue or ticket elsewhere.
type IdeaFact struct {
	WasSource map[string]any `json:"was_source"`
}

// SliceFact is what the source knew of a slice.
type SliceFact struct {
	FromGitHub bool    `json:"from_github,omitzero"`
	Jira       *string `json:"jira"`
	Note       *string `json:"note"`
	Request    *int    `json:"request"`
	Revision   *int    `json:"revision"`
	Was        string  `json:"was"`
	WasReady   bool    `json:"was_ready"`
}

// NotAssessedFact is a Not assessed row that travels, with the import that wrote it.
type NotAssessedFact struct {
	Day       string `json:"day"`
	How       string `json:"how"`
	Principle string `json:"principle"`
	Project   string `json:"project"`
	Slice     string `json:"slice"`
}

// Exported is what `project export` answers.
type Exported struct {
	Exported          bool           `json:"exported"`
	File              string         `json:"file"`
	Bytes             int            `json:"bytes"`
	SHA256            string         `json:"sha256"`
	Counts            map[string]int `json:"counts"`
	FromHere          IDCount        `json:"from_here"`
	FromGitHub        IDCount        `json:"from_github"`
	GitHub            ExportGitHub   `json:"github"`
	NotIncluded       []NotIncluded  `json:"not_included"`
	Chosen            []Chosen       `json:"chosen"`
	LeftOut           []string       `json:"left_out"`
	Warnings          []string       `json:"warnings"`
	StaysBehind       []string       `json:"stays_behind"`
	FactoryAuthorized bool           `json:"factory_authorized"`
	Note              string         `json:"note"`
	InWords           []string       `json:"in_words"`
}

func (e *Exported) Words() string {
	return strings.Join(append([]string{e.Note, "The file: " + e.File}, e.InWords...), "\n")
}

// IDCount is how many came from one place, and which.
type IDCount struct {
	Count int      `json:"count"`
	IDs   []string `json:"ids"`
}

// ExportGitHub is whether GitHub was read for this export.
type ExportGitHub struct {
	Checked bool    `json:"checked"`
	Problem *string `json:"problem"`
	ReadAt  *string `json:"read_at"`
}

var strip = map[string]func(obj) obj{
	"epic":       func(r obj) obj { return without(r, "tracking") },
	"slice":      func(r obj) obj { return without(r, "origin", "tracking") },
	"idea":       stripIdea,
	"lookups":    stripLookups,
	"design_map": func(r obj) obj { return without(r, "published") },
}

func stripped(kind string, r obj) obj {
	if f, ok := strip[kind]; ok {
		return f(r)
	}
	return clone(r)
}

func without(r obj, keys ...string) obj {
	out := clone(r)
	for _, k := range keys {
		delete(out, k)
	}
	return out
}

// stripIdea: the idea without its issue, with no login on its verdict or look-backs, no look-back comment, and a
// source that named an issue or ticket elsewhere as {"kind": "moved"} (what it was is kept in facts.json).
func stripIdea(r obj) obj {
	out := without(r, "issue")
	if v := child(out, "verdict"); v != nil {
		v["by"] = nil
	}
	if lookback := child(out, "lookback"); lookback != nil {
		for _, entries := range lookback {
			group, _ := entries.(map[string]any)
			for _, entry := range group {
				if e, ok := entry.(map[string]any); ok {
					delete(e, "comment")
					if _, has := e["by"]; has {
						e["by"] = nil
					}
				}
			}
		}
	}
	if source := child(out, "source"); source != nil {
		switch str(source, "kind") {
		case "idea", "request", "fault":
			out["source"] = obj{"kind": "moved"}
		}
	}
	return out
}

// stripLookups: without the similar entries that name a request (an issue number in a repository the archive does
// not name) and without shipped_commit (a commit anyone can search for on GitHub to find the repository).
func stripLookups(r obj) obj {
	out := without(r, "shipped_commit")
	if similar, ok := out["similar"].([]any); ok {
		kept := []any{}
		for _, item := range similar {
			if m, ok := item.(map[string]any); ok {
				if _, isRequest := m["request"]; isRequest {
					continue
				}
			}
			kept = append(kept, item)
		}
		out["similar"] = kept
	}
	return out
}

type collected struct {
	files    map[string][]byte
	facts    Facts
	warnings []string
	counts   map[string]int
	fromHere []string
	fromHub  []string
	notIn    []NotIncluded
	leftOut  []string
	chosen   []Chosen
	read     GitHubRead
}

func exportRefusal(sentence string) error { return refuseUnchanged(sentence) }

func (s *Studio) readMember(path, member string) ([]byte, error) {
	limit := archive.Default().LimitOf(member)
	if limit == 0 {
		limit = archive.Default().JSON
	}
	f, err := os.Open(path)
	if err != nil {
		what, _ := described(member)
		return nil, exportRefusal(what + " cannot be read (" + reason(err) + "), so the project was not exported.")
	}
	defer f.Close()
	data := make([]byte, 0, 4096)
	buf := make([]byte, 32*1024)
	for int64(len(data)) <= limit {
		n, err := f.Read(buf)
		data = append(data, buf[:n]...)
		if err != nil {
			break
		}
	}
	return data, nil
}

func reason(err error) string {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err.Error()
	}
	return err.Error()
}

func textOf(data []byte, member string) error {
	if !validText(data) {
		what, _ := described(member)
		return exportRefusal(what + " cannot be read as text, so the project was not exported.")
	}
	return nil
}

func recordOf(data []byte, member string) (obj, error) {
	if err := textOf(data, member); err != nil {
		return nil, err
	}
	o, err := decode(data)
	if err != nil {
		what, _ := described(member)
		return nil, exportRefusal(what + " is not in the form Product Studio writes, so the project was not exported: it is not a JSON object.")
	}
	return o, nil
}

// noLinks: a symbolic link anywhere under the draft refuses; nothing is read through one.
func (s *Studio) noLinks() error {
	var found string
	_ = filepath.WalkDir(s.Draft, func(path string, d os.DirEntry, err error) error {
		if err != nil || found != "" {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			found = s.rel(path)
			return filepath.SkipAll
		}
		return nil
	})
	if found != "" {
		return exportRefusal(found + " in the workspace is a symbolic link, so the project was not exported. Product Studio only works with real files.")
	}
	return nil
}

func (s *Studio) collect(c *cli.Call, needs Needs, onlyMine bool) (*collected, error) {
	here := s.hasProject() || isLink(s.draftPath("product/project.json"))
	if !here && onlyMine {
		return nil, exportRefusal("There is no project in this workspace yet, so there is nothing of yours to export. " +
			s.say("Export without --only-mine to take the project from GitHub.", "Export everything to take the project from GitHub."))
	}
	if err := s.noLinks(); err != nil {
		return nil, err
	}
	if needs.Structural == nil {
		return nil, notJoined("the product memory's structural check")
	}
	if here {
		if errs := needs.Structural(s.Draft); len(errs) > 0 {
			return nil, exportRefusal("The project's files are not consistent, so they were not exported: " + strings.Join(first(errs, 5), "; ") +
				s.say(". Run status to see what needs fixing.", ". The project home shows what needs fixing."))
		}
	}
	if needs.Hand.Read == nil || needs.Hand.Ledger == nil {
		return nil, notJoined("reading the project as GitHub holds it")
	}
	read := needs.Hand.Read(c)
	ledger, err := needs.Hand.Ledger(s.Project)
	if err != nil {
		return nil, fmt.Errorf("reading the hand-off ledger: %w", err)
	}
	out := &collected{files: map[string][]byte{}, read: read}
	addJSON := func(member, kind string, record obj) obj {
		r := stripped(kind, record)
		out.files[member] = canonical(r)
		return r
	}
	addText := func(member, path string) error {
		data, err := s.readMember(path, member)
		if err != nil {
			return err
		}
		if err := textOf(data, member); err != nil {
			return err
		}
		out.files[member] = data
		return nil
	}

	var project obj
	var projectIssue *int
	takenProblem := ""
	if here {
		data, err := s.readMember(s.draftPath("product/project.json"), "workspace/product/project.json")
		if err != nil {
			return nil, err
		}
		if project, err = recordOf(data, "workspace/product/project.json"); err != nil {
			return nil, err
		}
		out.fromHere = append(out.fromHere, "project")
		if read.Checked {
			projectIssue, takenProblem = projectIssueOf(read, ledger, str(project, "project_id"))
		}
	} else {
		var issue int
		if project, issue, err = s.noProjectHere(read); err != nil {
			return nil, err
		}
		projectIssue = &issue
	}
	addJSON("workspace/product/project.json", "project", project)

	epics := map[string]obj{}
	for _, id := range keys(s.epics()) {
		member := "workspace/product/epics/" + id + ".json"
		data, err := s.readMember(s.draftPath("product/epics/"+id+".json"), member)
		if err != nil {
			return nil, err
		}
		if epics[id], err = recordOf(data, member); err != nil {
			return nil, err
		}
		addJSON(member, "epic", epics[id])
	}
	local := map[string]obj{}
	for _, id := range keys(s.slices()) {
		member := "workspace/product/slices/" + id + ".json"
		data, err := s.readMember(s.draftPath("product/slices/"+id+".json"), member)
		if err != nil {
			return nil, err
		}
		if local[id], err = recordOf(data, member); err != nil {
			return nil, err
		}
		addJSON(member, "slice", local[id])
	}

	mockCount := 0
	specNames := map[string]string{}
	for _, id := range keys(local) {
		spec, err := s.specOf(id)
		if err != nil {
			return nil, exportRefusal(err.Error())
		}
		if spec != "" {
			specNames[id] = filepath.Base(spec)
			if err := addText("workspace/specs/slices/"+filepath.Base(spec), spec); err != nil {
				return nil, err
			}
		}
		if isFile(s.intentPath(id)) {
			if err := addText("workspace/product/intents/"+id+".md", s.intentPath(id)); err != nil {
				return nil, err
			}
		}
		for _, m := range mocksOf(local[id]) {
			name := rules.MockFileName(m)
			member := "workspace/product/mocks/" + id + "/" + name
			path := s.draftPath("product/mocks/" + id + "/" + name)
			var picture []byte
			if isFile(path) {
				if picture, err = s.readMember(path, member); err != nil {
					return nil, err
				}
			}
			if picture == nil || rules.CheckMockFile(m, picture) != "" {
				return nil, exportRefusal(id + "'s design mock " + first12(m.SHA256) + " is not a picture Product Studio can check, so the project was not exported.")
			}
			out.files[member] = picture
			mockCount++
		}
	}

	counts := map[string]int{"epics": len(epics), "slices": len(local), "principles": 0, "needs": 0, "ideas": 0, "prds": 0, "designs": 0, "mocks": mockCount}
	setsHere := map[string]bool{}
	for _, kind := range []string{"principles", "needs"} {
		path := s.draftPath("product/" + kind + ".json")
		setsHere[kind] = isFile(path)
		if !setsHere[kind] {
			continue
		}
		member := "workspace/product/" + kind + ".json"
		data, err := s.readMember(path, member)
		if err != nil {
			return nil, err
		}
		record, err := recordOf(data, member)
		if err != nil {
			return nil, err
		}
		counts[kind] = len(list(addJSON(member, kind, record), kind))
		out.fromHere = append(out.fromHere, kind)
	}

	// Ideas, with their lookups, maps, briefs and cases.
	ideaFacts := map[string]IdeaFact{}
	lookupsRemoved := map[string]int{}
	ideaIDs := s.ideaIDs()
	if len(ideaIDs) > 0 && needs.CheckIdea == nil {
		return nil, notJoined("Shape's check of an idea's record")
	}
	for _, id := range ideaIDs {
		member := "workspace/product/ideas/" + id + ".json"
		data, err := s.readMember(s.draftPath("product/ideas/"+id+".json"), member)
		if err != nil {
			return nil, err
		}
		record, err := recordOf(data, member)
		if err != nil {
			return nil, err
		}
		problems := needs.CheckIdea(toValue(record))
		if len(problems) == 0 && str(record, "idea_id") != id {
			problems = []string{"its ID does not match its file"}
		}
		if len(problems) > 0 {
			return nil, exportRefusal(id + "'s record is not in the form Product Studio writes, so the project was not exported: " + strings.Join(first(problems, 3), "; ") + ".")
		}
		addJSON(member, "idea", record)
		var was map[string]any
		if source := child(record, "source"); source != nil {
			switch str(source, "kind") {
			case "idea", "request":
				was = map[string]any{"kind": str(source, "kind"), "number": source["number"]}
			case "fault":
				was = map[string]any{"kind": "fault", "ticket": source["ticket"]}
			}
		}
		ideaFacts[id] = IdeaFact{WasSource: was}
		if path := s.draftPath("product/ideas/" + id + ".lookups.json"); isFile(path) {
			member := "workspace/product/ideas/" + id + ".lookups.json"
			data, err := s.readMember(path, member)
			if err != nil {
				return nil, err
			}
			lookups, err := recordOf(data, member)
			if err != nil {
				return nil, err
			}
			kept := addJSON(member, "lookups", lookups)
			if _, ok := lookups["similar"].([]any); ok {
				if removed := len(list(lookups, "similar")) - len(list(kept, "similar")); removed > 0 {
					lookupsRemoved[id] = removed
				}
			}
		}
		if path := s.draftPath("product/ideas/" + id + ".map.json"); isFile(path) {
			member := "workspace/product/ideas/" + id + ".map.json"
			data, err := s.readMember(path, member)
			if err != nil {
				return nil, err
			}
			record, err := recordOf(data, member)
			if err != nil {
				return nil, err
			}
			addJSON(member, "idea_map", record)
		}
		for _, part := range [][2]string{{"product/briefs/" + id + ".md", "workspace/product/briefs/" + id + ".md"},
			{"product/briefs/" + id + ".case.md", "workspace/product/briefs/" + id + ".case.md"}} {
			if isFile(s.draftPath(part[0])) {
				if err := addText(part[1], s.draftPath(part[0])); err != nil {
					return nil, err
				}
			}
		}
	}
	counts["ideas"] = len(ideaFacts)

	// PRDs and designs: the record, the document exactly as imported (its SHA-256 checked), the map, a PRD's answers.
	var documentsHere []string
	for _, d := range []struct{ top, prefix, meta, key, base, metaKind, mapKind, counted string }{
		{"prds", "PRD", "prd.json", "prd_id", "document", "prd_meta", "prd_map", "prds"},
		{"designs", "DES", "import.json", "design_id", "design", "design_meta", "design_map", "designs"},
	} {
		for _, id := range s.documentIDs(d.top, d.prefix) {
			base := "workspace/product/" + d.top + "/" + id
			folder := s.draftPath("product/" + d.top + "/" + id)
			member := base + "/" + d.meta
			data, err := s.readMember(filepath.Join(folder, d.meta), member)
			if err != nil {
				return nil, err
			}
			meta, err := recordOf(data, member)
			if err != nil {
				return nil, err
			}
			problem := ""
			file := str(meta, "file")
			switch {
			case str(meta, d.key) != id:
				problem = "its ID does not match its folder"
			case file != d.base+".md" && file != d.base+".txt":
				problem = "it names no document"
			case !archive.HexRE.MatchString(str(meta, "sha256")):
				problem = "it holds no SHA-256"
			}
			if problem != "" {
				return nil, exportRefusal(id + "'s record is not in the form Product Studio writes, so the project was not exported: " + problem + ".")
			}
			raw, err := os.ReadFile(filepath.Join(folder, file))
			if err != nil || isLink(filepath.Join(folder, file)) || sha(raw) != str(meta, "sha256") {
				return nil, exportRefusal("The copy of " + id + " in the workspace no longer matches what was imported, so the project was not exported. Import the document again.")
			}
			addJSON(member, d.metaKind, meta)
			documentMember := base + "/" + file
			if err := textOf(raw, documentMember); err != nil {
				return nil, err
			}
			out.files[documentMember] = raw
			if path := filepath.Join(folder, "map.json"); isFile(path) {
				data, err := s.readMember(path, base+"/map.json")
				if err != nil {
					return nil, err
				}
				record, err := recordOf(data, base+"/map.json")
				if err != nil {
					return nil, err
				}
				addJSON(base+"/map.json", d.mapKind, record)
			}
			if d.prefix == "PRD" {
				for _, path := range listFiles(filepath.Join(folder, "answers"), func(name string) bool { return strings.HasSuffix(name, ".json") }) {
					member := base + "/answers/" + filepath.Base(path)
					if archive.KindOf(member) == "" {
						continue
					}
					data, err := s.readMember(path, member)
					if err != nil {
						return nil, err
					}
					record, err := recordOf(data, member)
					if err != nil {
						return nil, err
					}
					addJSON(member, "prd_answers", record)
				}
			}
			counts[d.counted]++
			documentsHere = append(documentsHere, id)
		}
	}

	sliceNow := func(id string) (string, string) {
		spec, _ := s.specOf(id)
		var specSum, whySum string
		if spec != "" {
			if data, err := os.ReadFile(spec); err == nil {
				specSum = rules.SHA256Hex(string(data))
			}
		}
		if data, err := os.ReadFile(s.intentPath(id)); err == nil {
			whySum = rules.SHA256Hex(string(data))
		}
		return specSum, whySum
	}

	// An approved slice is ready only while its spec, why and design mocks are exactly what was approved. One changed
	// here since comes as a draft.
	var changedHere []string
	for _, id := range keys(local) {
		if str(local[id], "status") != "approved_for_engineering" {
			continue
		}
		entry := ledger.Slices[id]
		specSum, whySum := sliceNow(id)
		mocks := mocksOf(local[id])
		mocksSum := ""
		if len(mocks) > 0 {
			mocksSum = rules.MocksSHA256(mocks)
		}
		if entry.SpecSHA256 == "" || entry.WhySHA256 == "" || specSum != entry.SpecSHA256 || whySum != entry.WhySHA256 || mocksSum != entry.MocksSHA256 {
			changedHere = append(changedHere, id)
			draft := clone(local[id])
			draft["status"] = "interviewing"
			draft["spec_sha256"] = nil
			out.files["workspace/product/slices/"+id+".json"] = canonical(stripped("slice", draft))
		}
	}

	// What GitHub holds that this workspace does not (read now; recorded nowhere).
	var done *Completed
	if read.Checked && takenProblem == "" {
		if onlyMine {
			done = s.onlyMineCompletion(read, local, ideaFacts)
		} else {
			if needs.Hand.Complete == nil {
				return nil, notJoined("reading what GitHub holds of the project for the archive")
			}
			got, err := needs.Hand.Complete(c, Completion{Project: project, ProjectIssue: projectIssue, HaveSets: setsHere, Local: local,
				LocalEpics: epics, SpecNames: specNames, ChangedHere: changedHere, LocalIdeas: keys(ideaFacts)})
			if err != nil {
				return nil, err
			}
			done = &got
		}
		if !here {
			done.IDs = append([]string{"project"}, done.IDs...)
		}
		for _, id := range done.Replaced { // the newer version from GitHub stands in for the approved one here
			for member := range out.files {
				if member == "workspace/product/slices/"+id+".json" || member == "workspace/product/intents/"+id+".md" ||
					strings.HasPrefix(member, "workspace/product/mocks/"+id+"/") || (specNames[id] != "" && member == "workspace/specs/slices/"+specNames[id]) {
					if strings.HasPrefix(member, "workspace/product/mocks/") {
						mockCount--
					}
					delete(out.files, member)
				}
			}
			delete(local, id)
		}
		for member, data := range done.Files {
			out.files[member] = data
		}
		for _, kind := range []string{"principles", "needs"} {
			if containsString(done.IDs, kind) {
				if o, err := decode(done.Files["workspace/product/"+kind+".json"]); err == nil {
					counts[kind] = len(list(o, kind))
				}
			}
		}
		counts["epics"] += len(done.Epics)
		counts["slices"] = len(local) + len(done.Slices)
		counts["mocks"] = mockCount + done.Mocks
	}
	if takenProblem != "" {
		out.warnings = append(out.warnings, takenProblem)
	}

	// Not read now: what the last refresh knew that this workspace lacks, said as what the archive may be missing.
	var maybeMissing []string
	if !read.Checked {
		for id := range ledger.SeenSlices {
			if _, ok := local[id]; !ok && sliceIDRE.MatchString(id) {
				maybeMissing = append(maybeMissing, id)
			}
		}
		maybeMissing = byNumber(maybeMissing)
	}

	out.fromHere = ordered(append(append(append(append(out.fromHere, keys(epics)...), keys(local)...), keys(ideaFacts)...), documentsHere...))
	if done != nil {
		out.fromHub = ordered(done.IDs)
		out.notIn = append(out.notIn, done.NotIncluded...)
		out.chosen = done.Chosen
	}
	out.notIn = append(unreadRows(read), out.notIn...)
	if !read.Checked && read.Connected {
		for _, id := range maybeMissing {
			issue := ledger.SeenSlices[id]
			named := id
			if issue > 0 {
				named = sprintf("%s (#%d)", id, issue)
			}
			var at *int
			if issue > 0 {
				at = &issue
			}
			out.notIn = append(out.notIn, NotIncluded{ID: id, What: "slice", Issue: at,
				Reason: named + " was on GitHub at the last refresh (" + clock(ledger.SeenRefreshed) + ") and is not in your workspace; GitHub could not be read now, so it is not in the archive."})
		}
	}
	left := map[string]bool{}
	var named []string
	for _, row := range out.notIn {
		if row.What == "slice" {
			left[row.ID] = true
			if row.Issue != nil {
				named = append(named, sprintf("%s (#%d)", row.ID, *row.Issue))
			} else {
				named = append(named, row.ID)
			}
		}
	}
	out.leftOut = byNumber(keys(left))
	if onlyMine && len(out.leftOut) > 0 {
		out.warnings = append(out.warnings, sprintf("Left out, as you asked: %s of this project on GitHub but not in your workspace (%s).",
			plural(len(named), "slice"), strings.Join(named, ", ")))
	}

	notes := map[string]string{}
	if needs.Join.SessionRead != nil {
		notes = s.resumeNotes()
	} else {
		notes = s.resumeNotes()
	}
	sliceFacts := map[string]SliceFact{}
	for _, id := range keys(local) {
		data := local[id]
		view := SliceView{Progress: str(data, "status")}
		if needs.Hand.SliceView != nil {
			view = needs.Hand.SliceView(s.Project, id, toValue(data))
		}
		fact := SliceFact{Was: view.Progress, Revision: view.Revision, WasReady: str(data, "status") == "approved_for_engineering" && !containsString(changedHere, id)}
		if t := child(data, "tracking"); t != nil && str(t, "jira") != "" {
			jira := str(t, "jira")
			fact.Jira = &jira
		}
		if o := child(data, "origin"); o != nil {
			if n, ok := whole(o["number"]); ok {
				fact.Request = &n
			}
		}
		if note, ok := notes[id]; ok {
			fact.Note = &note
		}
		if containsString(changedHere, id) {
			fact.Was = "interviewing"
			out.warnings = append(out.warnings, id+" was changed here after it was approved, so it comes as a draft, not as ready.")
		}
		if entry := ledger.Slices[id]; editableStatus(str(data, "status")) && entry.SpecSHA256 != "" {
			specSum, whySum := sliceNow(id)
			if specSum != entry.SpecSHA256 || whySum != entry.WhySHA256 {
				out.warnings = append(out.warnings, id+" changed since it was marked ready; the archive holds your draft.")
			}
		}
		if view.NewerElsewhere && (done == nil || onlyMine) {
			out.warnings = append(out.warnings, "Someone else saved a newer version of "+id+" on GitHub; the archive holds the version in this workspace.")
		}
		sliceFacts[id] = fact
	}
	allEpics := map[string]obj{}
	for id, e := range epics {
		allEpics[id] = e
	}
	allSlices := map[string]obj{}
	for id, w := range local {
		allSlices[id] = w
	}
	epicJira := map[string]string{}
	if done != nil {
		for id, e := range done.Epics {
			allEpics[id] = e
		}
		for id, w := range done.Slices {
			allSlices[id] = w
		}
		for id, f := range done.SliceFacts {
			sliceFacts[id] = f
		}
		out.warnings = append(out.warnings, done.Notes...)
		// GitHub carries one key per slice, the slice's own or else its epic's. A key two or more slices of one epic
		// carry, or the key this workspace's epic has, is the epic's: reported against the epic.
		byEpic := map[[2]string][]string{}
		for _, id := range keys(done.SliceFacts) {
			if f := done.SliceFacts[id]; f.Jira != nil {
				key := [2]string{str(done.Slices[id], "epic_id"), *f.Jira}
				byEpic[key] = append(byEpic[key], id)
			}
		}
		for key, members := range byEpic {
			hereKey := ""
			if t := child(epics[key[0]], "tracking"); t != nil {
				hereKey = str(t, "jira")
			}
			if len(members) > 1 || hereKey == key[1] {
				for _, id := range members {
					f := sliceFacts[id]
					f.Jira = nil
					sliceFacts[id] = f
				}
				if _, ok := done.Epics[key[0]]; ok {
					epicJira[key[0]] = key[1]
				}
			}
		}
	}
	order := map[string][]string{}
	localValues := map[string]jsontext.Value{}
	for id, w := range local {
		localValues[id] = toValue(w)
	}
	for _, epicID := range keys(allEpics) {
		var listed []string
		if needs.Hand.EffectiveOrder != nil {
			for _, id := range needs.Hand.EffectiveOrder(s.Project, epicID, localValues) {
				if _, ok := allSlices[id]; ok && !containsString(listed, id) {
					listed = append(listed, id)
				}
			}
		}
		var rest []string
		for id, w := range allSlices {
			if str(w, "epic_id") == epicID && !containsString(listed, id) {
				rest = append(rest, id)
			}
		}
		order[epicID] = append(listed, byNumber(rest)...)
		if order[epicID] == nil {
			order[epicID] = []string{}
		}
	}
	facts := Facts{SchemaVersion: FactsVersion, Order: order, Slices: sliceFacts, Epics: map[string]EpicFact{}, Ideas: ideaFacts, LookupsRemoved: lookupsRemoved}
	if ledger.SeenRefreshed != "" {
		facts.LastReadGitHubAt = optional(ledger.SeenRefreshed)
	} else {
		facts.LastReadGitHubAt = optional(read.ReadAt)
	}
	for _, id := range keys(allEpics) {
		var jira *string
		if t := child(allEpics[id], "tracking"); t != nil && str(t, "jira") != "" {
			v := str(t, "jira")
			jira = &v
		} else if v, ok := epicJira[id]; ok {
			jira = &v
		}
		facts.Epics[id] = EpicFact{Jira: jira}
	}
	travelling, unvouched := s.notAssessedThatTravel(out.files, local)
	facts.NotAssessed = travelling
	noRecords := len(readRecords(s.Project)) == 0
	for _, pair := range unvouched {
		fromGitHub := done != nil && done.Slices[pair[0]] != nil
		if noRecords || fromGitHub {
			out.warnings = append(out.warnings, pair[0]+"'s spec says "+pair[1]+" is 'Not assessed'. This computer has no record of the project that was brought "+
				"in, so it cannot vouch for the row. Export on the computer where that project was brought in to carry it; otherwise it has to be answered in the new place.")
		} else {
			out.warnings = append(out.warnings, pair[0]+"'s spec says "+pair[1]+" is 'Not assessed', but no project brought in here wrote that row, so it does not "+
				"travel as one: in the new place it has to be answered.")
		}
	}
	carried := map[[2]string]bool{}
	for _, row := range travelling {
		carried[[2]string{row.Slice, row.Principle}] = true
	}
	unvouchedSet := map[[2]string]bool{}
	for _, pair := range unvouched {
		unvouchedSet[pair] = true
	}
	out.warnings = append(out.warnings, principlesHeldBack(out.files, facts.Slices, carried, unvouchedSet)...)
	out.facts = facts
	out.files[archive.FactsName] = canonical(facts)

	if len(out.fromHub) > 0 { // what came from GitHub must fit what is here: the structural check the workspace passes
		if errs, err := s.combinedErrors(needs, out.files); err != nil {
			return nil, err
		} else if len(errs) > 0 {
			numbers := map[string]int{}
			if done != nil {
				numbers = done.Numbers
			}
			return nil, exportRefusal(s.misfit(errs[0], numbers))
		}
	}

	// Nothing in any text may name the repository, an account, a folder here, or a secret. Resume notes are read on
	// their own first, so the sentence names the slice rather than the archive's facts.
	var moreRepos, moreLogins []string
	if read.Repository != "" {
		moreRepos = []string{read.Repository}
	}
	if done != nil {
		moreLogins = done.Logins
	}
	sc := s.scanner(c, moreRepos, moreLogins)
	for _, id := range keys(sliceFacts) {
		if note := sliceFacts[id].Note; note != nil {
			if line, kind, value, found := sc.first(*note); found {
				sentence := strings.Replace(foundSentence(archive.FactsName, line, kind, value), "The archive's facts", id+"'s resume note", 1)
				return nil, exportRefusal(strings.Replace(sentence, "Take it out of the workspace", "Save the note again without it", 1))
			}
		}
	}
	fromGitHubMembers := map[string]bool{}
	if done != nil {
		for member := range done.Files {
			fromGitHubMembers[member] = true
		}
		if !here {
			fromGitHubMembers["workspace/product/project.json"] = true
		}
	}
	for _, member := range keys(out.files) {
		data, ok := out.files[member]
		if !ok {
			continue
		}
		if archive.KindOf(member) == "mock" {
			if kind, value := sc.inBytes(data); kind != "" {
				return nil, exportRefusal(pictureSentence(member, kind, value))
			}
			continue
		}
		line, kind, value, found := sc.first(string(data))
		if !found {
			continue
		}
		sentence := foundSentence(member, line, kind, value)
		if fromGitHubMembers[member] && member != "workspace/product/project.json" {
			// The principles or needs from the project's issue: left out and named, as a slice read from GitHub is.
			key := "needs"
			if strings.HasSuffix(member, "principles.json") {
				key = "principles"
			}
			what, _ := described(member)
			delete(out.files, member)
			counts[key] = 0
			out.fromHub = removeString(out.fromHub, key)
			zero := 0
			out.notIn = append(out.notIn, NotIncluded{ID: key, What: key, Issue: projectIssue,
				Reason: sprintf("%s on GitHub (the project's issue, #%d) %s, so they are not in the archive. Change that line in Product Studio on any computer that has the project, "+
					"this one included, and publish them again; then export again.", what, deref(projectIssue), pluralWords(foundWords(kind, value, &zero)))})
			continue
		}
		if fromGitHubMembers[member] {
			zero := 0
			sentence = sprintf("The project's record on GitHub (the project's issue, #%d) %s, and the archive must not, so nothing was exported. "+
				"Change it in Product Studio on any computer that has the project, this one included, and save it to GitHub again by marking a slice ready; "+
				"then export again.", deref(projectIssue), foundWords(kind, value, &zero))
		}
		return nil, exportRefusal(sentence)
	}
	out.counts = counts
	return out, nil
}

func deref(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

func first12(text string) string {
	if len(text) > 12 {
		return text[:12]
	}
	return text
}

func containsString(items []string, item string) bool {
	for _, i := range items {
		if i == item {
			return true
		}
	}
	return false
}

func removeString(items []string, item string) []string {
	var out []string
	for _, i := range items {
		if i != item {
			out = append(out, i)
		}
	}
	return out
}

func mocksOf(work obj) []rules.Mock {
	var out []rules.Mock
	for _, item := range list(work, "mocks") {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		var mock rules.Mock
		if json.Unmarshal(canonical(m), &mock) == nil {
			out = append(out, mock)
		}
	}
	return out
}

func (s *Studio) ideaIDs() []string {
	var out []string
	re := regexp.MustCompile(`^IDEA-[0-9]{3,}\.json$`)
	for _, path := range listFiles(s.draftPath("product/ideas"), re.MatchString) {
		out = append(out, strings.TrimSuffix(filepath.Base(path), ".json"))
	}
	return byNumber(out)
}

func (s *Studio) documentIDs(top, kind string) []string {
	re := regexp.MustCompile(`^` + kind + `-[0-9]{2,}$`)
	entries, err := os.ReadDir(s.draftPath("product/" + top))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && re.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return byNumber(out)
}

// resumeNotes is each slice's resume note in the session (session.json notes[ID].note), read only.
func (s *Studio) resumeNotes() map[string]string {
	out := map[string]string{}
	session, ok := readObj(filepath.Join(s.Home, "session.json"))
	if !ok {
		return out
	}
	for id, entry := range child(session, "notes") {
		if e, ok := entry.(map[string]any); ok {
			if note, ok := e["note"].(string); ok {
				out[id] = note
			}
		}
	}
	return out
}

var kindRank = map[string]int{"project": 0, "principles": 1, "needs": 2, "EPIC": 3, "SLICE": 4, "IDEA": 5, "PRD": 6, "DES": 7}

// ordered is the project, its sets, then epics, slices, ideas, PRDs and designs, each by number, each once.
func ordered(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	rank := func(id string) (int, int) {
		kind, n, ok := strings.Cut(id, "-")
		if !ok {
			return kindRank[id], 0
		}
		return kindRank[kind], number(id + "-" + n)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, ni := rank(out[i])
		rj, nj := rank(out[j])
		if ri != rj {
			return ri < rj
		}
		return ni < nj
	})
	return out
}

// noProjectHere: no project in this workspace. The project as its issue on GitHub holds it, read as `project init`
// reads it, or a refusal that says why there is none to take and what to do.
func (s *Studio) noProjectHere(read GitHubRead) (obj, int, error) {
	define := s.say("Define the project first (project init).", "Define the project first.")
	if !read.Checked {
		if read.Connected {
			return nil, 0, exportRefusal("There is no project here yet, and MACH could not read GitHub to take it from there. " + read.Problem +
				" Try again when GitHub can be reached, or export on the computer where the project was made.")
		}
		return nil, 0, exportRefusal("There is no project here yet, and this project is not on GitHub, so there is nothing to export. " + define)
	}
	open := openProjects(read)
	if len(open) == 0 {
		return nil, 0, exportRefusal("There is no project here yet, and GitHub holds none for this repository, so there is nothing to export. " + define)
	}
	for _, item := range open {
		if readable(item) {
			return projectRecordOf(item), item.Number, nil
		}
	}
	return nil, 0, exportRefusal(sprintf("There is no project here yet, and the project on GitHub (#%d) is not in the form MACH writes, so MACH "+
		"cannot read a name, vision and outcomes from it, and nothing was exported. %s Then export again.", open[0].Number, define))
}

// onlyMineCompletion: --only-mine; what GitHub holds that this workspace does not, left out as asked.
func (s *Studio) onlyMineCompletion(read GitHubRead, local map[string]obj, localIdeas map[string]IdeaFact) *Completed {
	done := &Completed{Files: map[string][]byte{}, Epics: map[string]obj{}, Slices: map[string]obj{}, Numbers: map[string]int{}, SliceFacts: map[string]SliceFact{}}
	byID := map[string]int{}
	for _, item := range read.Slices {
		if item.Number > byID[item.SliceID] {
			byID[item.SliceID] = item.Number
		}
	}
	for _, id := range byNumber(keys(byID)) {
		if _, ok := local[id]; !ok {
			n := byID[id]
			done.NotIncluded = append(done.NotIncluded, NotIncluded{ID: id, What: "slice", Issue: &n,
				Reason: sprintf("%s (#%d) is on GitHub but not in your workspace; it was left out, as you asked.", id, n)})
		}
	}
	for _, idea := range read.Ideas {
		if _, ok := localIdeas[idea.IdeaID]; !ok {
			n := idea.Issue
			done.NotIncluded = append(done.NotIncluded, NotIncluded{ID: idea.IdeaID, What: "idea", Issue: &n,
				Reason: sprintf("%s (#%d) is on GitHub, but an idea's record, lookups and working files are kept only on the computer where it was written "+
					"(its issue holds the brief alone), so it is not in the archive. Export there to include it.", idea.IdeaID, n)})
		}
	}
	return done
}

var listedWhat = map[string][3]string{"mach:project": {"project", "project issues", "the project"}, "mach:epic": {"epics", "epic issues", "epics"},
	"mach:slice": {"slices", "slice issues", "slices"}, "mach:idea": {"ideas", "idea issues", "ideas"}}

// unreadRows is a row for each kind of issue GitHub held more of than MACH could read.
func unreadRows(read GitHubRead) []NotIncluded {
	var rows []NotIncluded
	for _, label := range read.Incomplete {
		what, ok := listedWhat[label]
		if !ok {
			what = [3]string{label, "issues labelled " + label, "them"}
		}
		rows = append(rows, NotIncluded{ID: what[0], What: "listing",
			Reason: "GitHub holds more " + what[1] + " for this repository than MACH could read (64,000), so the archive may lack some " + what[2] +
				". Close the issues that are long finished, then export again."})
	}
	return rows
}

// clock is a recorded UTC time as a person reads it, such as 2026-11-24 13:06 UTC.
func clock(moment string) string {
	if regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`).MatchString(moment) {
		return moment[:10] + " " + moment[11:16] + " UTC"
	}
	return "an unrecorded time"
}

var specMemberRE = regexp.MustCompile(`^workspace/specs/slices/(SLICE-[0-9]+)-.*\.md$`)

// notAssessedThatTravel: the Not assessed rows that travel (facts.json not_assessed), and the rows no import here
// vouches for, as (slice, principle). (a) every Not assessed row in a spec the archive holds, with the import record
// that wrote it; (b) for a slice of this workspace already marked ready, each principle that came with a project
// brought in after it and that its spec does not answer.
func (s *Studio) notAssessedThatTravel(files map[string][]byte, local map[string]obj) ([]NotAssessedFact, [][2]string) {
	rows := map[[2]string]NotAssessedFact{}
	var unvouched [][2]string
	answered := map[string]map[string]bool{}
	for _, member := range keys(files) {
		m := specMemberRE.FindStringSubmatch(member)
		if m == nil {
			continue
		}
		sliceID := m[1]
		answered[sliceID] = map[string]bool{}
		for _, line := range lines(string(files[member])) {
			line = strings.TrimSpace(line)
			if p := principleRowRE.FindStringSubmatch(line); p != nil {
				answered[sliceID][p[1]] = true
			}
			row := notAssessedRowRE.FindStringSubmatch(line)
			if row == nil {
				continue
			}
			answered[sliceID][row[1]] = true
			how, project, day, ok := slice.NotAssessedReason(row[1], row[4])
			if !ok || len(NotAssessedProblems(s.Project, sliceID, []RowToCheck{{row[1], how, project, day}})) > 0 {
				unvouched = append(unvouched, [2]string{sliceID, row[1]})
				continue
			}
			rows[[2]string{sliceID, row[1]}] = NotAssessedFact{Slice: sliceID, Principle: row[1], How: how, Project: project, Day: day}
		}
	}
	for _, entry := range VouchedRows(s.Project) {
		w, ok := local[entry.Slice]
		if entry.Virtual && ok && str(w, "status") == "approved_for_engineering" && !answered[entry.Slice][entry.Principle] {
			key := [2]string{entry.Slice, entry.Principle}
			if _, ok := rows[key]; !ok {
				rows[key] = NotAssessedFact{Slice: entry.Slice, Principle: entry.Principle, How: entry.How, Project: entry.Project, Day: entry.Day}
			}
		}
	}
	var out []NotAssessedFact
	for _, key := range sortedPairs(rows) {
		out = append(out, rows[key])
	}
	return out, unvouched
}

func sortedPairs[V any](m map[[2]string]V) [][2]string {
	var out [][2]string
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if number(out[i][0]) != number(out[j][0]) {
			return number(out[i][0]) < number(out[j][0])
		}
		return out[i][1] < out[j][1]
	})
	return out
}

var leadingPrinciple = regexp.MustCompile(`^(PP-[0-9]{2,})`)

// principlesHeldBack: a slice that was ready but whose spec does not answer every principle the archive holds, as
// slice ready will check it in the new place, comes as a draft (was_ready false), and the export says why.
func principlesHeldBack(files map[string][]byte, facts map[string]SliceFact, carried, unvouched map[[2]string]bool) []string {
	raw, ok := files["workspace/product/principles.json"]
	if !ok {
		return nil
	}
	principles, err := slice.ReadPrinciples(raw)
	if err != nil {
		return nil
	}
	active := false
	for _, p := range principles {
		active = active || p.Status == "active"
	}
	if !active {
		return nil
	}
	specs := map[string][2]string{}
	for member, data := range files {
		if m := specMemberRE.FindStringSubmatch(member); m != nil {
			specs[m[1]] = [2]string{member, string(data)}
		}
	}
	var warnings []string
	for _, id := range keys(facts) {
		fact := facts[id]
		spec, ok := specs[id]
		if !fact.WasReady || !ok {
			continue
		}
		findings, _ := slice.Analyze(spec[1], filepath.Base(spec[0]), slice.Options{Principles: principles})
		missing, stale := map[string]bool{}, map[string]bool{}
		for _, f := range findings {
			m := leadingPrinciple.FindStringSubmatch(f.Message)
			if f.Severity != "error" || m == nil {
				continue
			}
			switch f.Rule {
			case "principle-unanswered":
				if !carried[[2]string{id, m[1]}] {
					missing[m[1]] = true
				}
			case "principle-quote", "principle-revision", "principle-not-assessed", "principle-unknown":
				stale[m[1]] = true
			}
		}
		for pair := range unvouched {
			if pair[0] == id {
				missing[pair[1]] = true
			}
		}
		if len(missing) == 0 && len(stale) == 0 {
			continue
		}
		fact.WasReady = false
		facts[id] = fact
		if len(missing) > 0 {
			named := strings.Join(keys(missing), ", ")
			warnings = append(warnings, id+" was ready there, but it does not answer "+named+", which joined the project later; this computer has no "+
				"record of that. It comes as a draft: export on the computer where the project was brought in, or answer "+named+" in the new place.")
		} else {
			named := strings.Join(keys(stale), ", ")
			warnings = append(warnings, id+" was ready there, but its answer to "+named+" is not for the principle as it stands now. It comes as a "+
				"draft: answer "+named+" again in the new place.")
		}
	}
	return warnings
}

// combinedErrors is the structural check of the workspace the archive holds, written to a temporary folder that is
// removed again.
func (s *Studio) combinedErrors(needs Needs, files map[string][]byte) ([]string, error) {
	folder, err := os.MkdirTemp("", "mach-export-")
	if err != nil {
		return nil, fmt.Errorf("making a folder to check the archive's workspace: %w", err)
	}
	defer os.RemoveAll(folder)
	for member, data := range files {
		if rel, ok := strings.CutPrefix(member, "workspace/"); ok {
			if err := writeWhole(filepath.Join(folder, filepath.FromSlash(rel)), data); err != nil {
				return nil, err
			}
		}
	}
	return needs.Structural(folder), nil
}

var (
	unknownDependencyRE = regexp.MustCompile(`^unknown dependency '(.+)'$`)
	sliceOrEpicRE       = regexp.MustCompile(`(SLICE|EPIC)-[0-9]+`)
)

// misfit is the refusal when what GitHub holds and what is here do not fit together: the first thing that does
// not, in plain words, where it came from, and what resolves it.
func (s *Studio) misfit(problem string, numbers map[string]int) string {
	location, message, _ := strings.Cut(problem, ": ")
	ident := sliceOrEpicRE.FindString(location)
	var plainWords string
	switch m := unknownDependencyRE.FindStringSubmatch(message); {
	case ident != "" && m != nil:
		plainWords = ident + " depends on " + m[1] + ", which is neither in this workspace nor on GitHub"
	case ident != "" && message == "epic_id is unknown":
		plainWords = ident + " belongs to an epic that is neither in this workspace nor on GitHub"
	case ident != "":
		what, _ := described("workspace/" + location)
		plainWords = what + " does not fit with the rest (" + message + ")"
	default:
		plainWords = location + " does not fit with the rest (" + message + ")"
	}
	var where string
	if n, ok := numbers[ident]; ok && ident != "" {
		where = sprintf("%s came from GitHub (#%d): the product manager who marked it ready can put it right in Product Studio and mark it ready again", ident, n)
	} else {
		who := ident
		if who == "" {
			who = "It"
		}
		where = who + " is in this workspace: put it right here in Product Studio"
	}
	return "What GitHub holds and what is in this workspace do not fit together, so nothing was exported: " + plainWords + ". " + where +
		", then export again, or " + s.say("export only what is here (project export --only-mine).", "export only what is in this workspace.")
}

func (s *Studio) inWords(counts map[string]int, out *collected) []string {
	var said []string
	holds := sprintf("The archive holds the project, %s and %s", plural(counts["epics"], "epic"), plural(counts["slices"], "slice"))
	if len(out.fromHub) > 0 {
		var named []string
		for _, id := range out.fromHub {
			switch id {
			case "project":
				named = append(named, "the project")
			case "principles":
				named = append(named, "the product principles")
			case "needs":
				named = append(named, "the technical needs")
			default:
				named = append(named, id)
			}
		}
		line := holds + ". Read from GitHub: " + strings.Join(named, ", ") + "."
		if len(out.fromHere) > 0 {
			line += " Everything else is from this workspace."
		}
		said = append(said, line)
	} else {
		said = append(said, holds+", all from this workspace.")
	}
	for _, row := range out.chosen {
		said = append(said, row.Note)
	}
	for _, row := range out.notIn {
		said = append(said, row.Reason)
	}
	if !out.read.Checked && out.read.Connected {
		said = append(said, "MACH could not read GitHub just now, so it did not check what GitHub holds: "+out.read.Problem+" The archive holds what "+
			"is in this workspace; slices, epics or ideas saved on GitHub from another computer may be missing. Export again when GitHub can be reached to include them.")
	}
	if len(out.fromHub) > 0 {
		said = append(said, fromGitHubTo)
	}
	return said
}

func (s *Studio) outFolder(out string) (string, error) {
	if out == "" {
		folder := filepath.Join(s.Home, "export")
		if isLink(folder) {
			return "", exportRefusal(folder + " is a symbolic link. Choose a real folder.")
		}
		return folder, nil
	}
	folder := out
	if strings.HasPrefix(folder, "~/") && s.Env != nil && s.Env("HOME") != "" {
		folder = filepath.Join(s.Env("HOME"), folder[2:])
	}
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(s.call.Dir, folder)
	}
	folder = filepath.Clean(folder)
	if isLink(folder) {
		return "", exportRefusal(folder + " is a symbolic link. Choose a real folder.")
	}
	if !isDir(folder) {
		return "", exportRefusal(folder + " is not a folder on this computer.")
	}
	return folder, nil
}

// reserve is the archive's name, held: mach-project-<id>-<time>.zip, or with -2, -3 ... after the time when an
// archive of that name is already there (two exports in the same second never replace each other).
func reserve(folder, stem string) (string, error) {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", exportRefusal("The archive could not be written to " + folder + ": " + reason(err) + ".")
	}
	for n := 1; n < 1000; n++ {
		name := stem + ".zip"
		if n > 1 {
			name = sprintf("%s-%d.zip", stem, n)
		}
		target := filepath.Join(folder, name)
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", exportRefusal("The archive could not be written to " + folder + ": " + reason(err) + ".")
		}
		f.Close()
		return target, nil
	}
	return "", exportRefusal(folder + " already holds a thousand archives of this project made in the same second. Choose another folder.")
}

// export is `project export`: the archive written to out (or .factory/studio/export/), and what was done.
func (s *Studio) export(c *cli.Call, needs Needs, out string, onlyMine bool) (*Exported, error) {
	if s.unattended() {
		return nil, refuseCode(Unattended, "Exporting a project is a product manager's act; a supervised execution does not do it. "+nothingChanged)
	}
	folder, err := s.outFolder(out)
	if err != nil {
		return nil, err
	}
	if UnfinishedImport(s.Project) != nil {
		return nil, exportRefusal(s.say("Bringing in another project stopped part way here. Finish it first (run the import again with the same file), or set it aside, then export.",
			"Bringing in another project stopped part way here. Finish it first (bring the same file in again), or set it aside, then export."))
	}
	got, err := s.collect(c, needs, onlyMine)
	if err != nil {
		return nil, err
	}
	project, _ := decode(got.files["workspace/product/project.json"])
	exportedAt := s.stamp()
	stem := "mach-project-" + str(project, "project_id") + "-" + strings.NewReplacer("-", "", ":", "").Replace(exportedAt)
	target, err := reserve(folder, stem)
	if err != nil {
		return nil, err
	}
	meta := archive.Meta{MachVersion: machVersion(s.Project), ExportedAt: exportedAt, ProjectID: str(project, "project_id"), Counts: got.counts}
	if _, err := archive.Default().Write(target, got.files, meta); err != nil {
		if info, statErr := os.Lstat(target); statErr == nil && info.Mode().IsRegular() && info.Size() == 0 {
			os.Remove(target) // the name held for this archive, never written: let it go again
		}
		var bad *archive.Error
		if errors.As(err, &bad) {
			return nil, exportRefusal(bad.Sentence)
		}
		return nil, exportRefusal("The archive could not be written to " + folder + ": " + reason(err) + ".")
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return nil, fmt.Errorf("reading the archive back: %w", err)
	}
	said := s.inWords(got.counts, got)
	note := exportNote
	if len(got.fromHub) > 0 {
		note += " " + fromGitHubTo
	}
	if !got.read.Checked && got.read.Connected {
		note += " MACH could not read GitHub just now, so slices, epics or ideas saved there from another computer may be missing."
	}
	var problem *string
	if got.read.Connected && got.read.Problem != "" {
		problem = &got.read.Problem
	}
	result := &Exported{Exported: true, File: target, Bytes: len(data), SHA256: sha(data), Counts: got.counts,
		FromHere: IDCount{len(got.fromHere), nonNil(got.fromHere)}, FromGitHub: IDCount{len(got.fromHub), nonNil(got.fromHub)},
		GitHub:      ExportGitHub{Checked: got.read.Checked, Problem: problem, ReadAt: optional(got.read.ReadAt)},
		NotIncluded: nonNilRows(got.notIn), Chosen: nonNilChosen(got.chosen), LeftOut: nonNil(got.leftOut), Warnings: nonNil(got.warnings),
		StaysBehind: staysBehind, Note: note, InWords: append(said, got.warnings...)}
	return result, nil
}

func nonNil(items []string) []string {
	if items == nil {
		return []string{}
	}
	return items
}

func nonNilRows(items []NotIncluded) []NotIncluded {
	if items == nil {
		return []NotIncluded{}
	}
	return items
}

func nonNilChosen(items []Chosen) []Chosen {
	if items == nil {
		return []Chosen{}
	}
	return items
}
