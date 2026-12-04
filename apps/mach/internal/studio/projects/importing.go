package projects

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"mach/internal/issues/rules"
	"mach/internal/studio/projects/archive"
)

// Bringing a project in (M21 section 4): the archive is checked by the archive package, then its content here, in
// memory: every record in the form Product Studio writes, against what its readers need, and the whole tree
// consistent. A refusal at any step changes nothing.

const (
	id3   = `[0-9]{3,}`
	id2   = `[0-9]{2,}`
	kebab = `[a-z0-9]+(?:-[a-z0-9]+)*`
)

// members is every member name an archive holds, with the parts this package reads. Each is one of the archive's
// own patterns, which the reader has matched already; anything here that does not match is refused, never guessed.
var members = []struct {
	part string
	re   *regexp.Regexp
}{
	{"project", regexp.MustCompile(`^workspace/product/project\.json$`)},
	{"epic", regexp.MustCompile(`^workspace/product/epics/(EPIC-` + id3 + `)\.json$`)},
	{"slice", regexp.MustCompile(`^workspace/product/slices/(SLICE-` + id3 + `)\.json$`)},
	{"intent", regexp.MustCompile(`^workspace/product/intents/(SLICE-` + id3 + `)\.md$`)},
	{"spec", regexp.MustCompile(`^workspace/specs/slices/(SLICE-` + id3 + `)-(` + kebab + `)\.md$`)},
	{"principles", regexp.MustCompile(`^workspace/product/principles\.json$`)},
	{"needs", regexp.MustCompile(`^workspace/product/needs\.json$`)},
	{"mock", regexp.MustCompile(`^workspace/product/mocks/(SLICE-` + id3 + `)/([0-9a-f]{64})\.(png|jpg)$`)},
	{"idea", regexp.MustCompile(`^workspace/product/ideas/(IDEA-` + id3 + `)\.json$`)},
	{"lookups", regexp.MustCompile(`^workspace/product/ideas/(IDEA-` + id3 + `)\.lookups\.json$`)},
	{"idea_map", regexp.MustCompile(`^workspace/product/ideas/(IDEA-` + id3 + `)\.map\.json$`)},
	{"brief", regexp.MustCompile(`^workspace/product/briefs/(IDEA-` + id3 + `)\.md$`)},
	{"case", regexp.MustCompile(`^workspace/product/briefs/(IDEA-` + id3 + `)\.case\.md$`)},
	{"prd_meta", regexp.MustCompile(`^workspace/product/prds/(PRD-` + id2 + `)/prd\.json$`)},
	{"prd_map", regexp.MustCompile(`^workspace/product/prds/(PRD-` + id2 + `)/map\.json$`)},
	{"prd_doc", regexp.MustCompile(`^workspace/product/prds/(PRD-` + id2 + `)/(document\.(?:md|txt))$`)},
	{"prd_answers", regexp.MustCompile(`^workspace/product/prds/(PRD-` + id2 + `)/answers/([A-Za-z][A-Za-z0-9-]{0,31})\.json$`)},
	{"design_meta", regexp.MustCompile(`^workspace/product/designs/(DES-` + id2 + `)/import\.json$`)},
	{"design_map", regexp.MustCompile(`^workspace/product/designs/(DES-` + id2 + `)/map\.json$`)},
	{"design_doc", regexp.MustCompile(`^workspace/product/designs/(DES-` + id2 + `)/(design\.(?:md|txt))$`)},
}

var (
	faultRE       = regexp.MustCompile(`^AUTO-[0-9]{8}T[0-9]{6}Z(?:-[0-9]{1,4})?$`)
	shippedRuleRE = regexp.MustCompile(`^SLICE-[0-9]{3,}/(?:(?:INV|FR)-[0-9]{2,}|R[0-9]+)$`)
	ideaRE        = regexp.MustCompile(`^IDEA-[0-9]{3,}$`)
	principleRE   = regexp.MustCompile(`^PP-[0-9]{2,}$`)
	policyRE      = regexp.MustCompile(`^POL-[a-z][a-z0-9]*(?:-[a-z][a-z0-9]*)*(?:-[0-9]{2,})?$`)
	outcomeRE     = regexp.MustCompile(`^O-[1-9][0-9]{0,3}$`)
	againstRE     = regexp.MustCompile(`^(?:PP-[0-9]{2,}|TN-[0-9]{2,}|POL-[a-z0-9]+(?:-[a-z0-9]+)*-[0-9]{2,})$`)
	commitRE      = regexp.MustCompile(`^[0-9a-f]{4,64}$`)
	sectionKeyRE  = regexp.MustCompile(`^[1-9][0-9]{0,5}$`)
)

// progress is what a slice was in the old repository (handoff.PROGRESS).
var progress = map[string]bool{"draft": true, "interviewing": true, "ready_for_approval": true, "approved": true, "ready_to_build": true,
	"being_built": true, "question": true, "shipped": true, "superseded": true}

const noteChars = 2000

// incoming is the archive's content, checked and parsed, in memory.
type incoming struct {
	label          string
	path           string
	sha256         string
	manifest       *archive.Manifest
	project        obj
	epics          map[string]obj
	slices         map[string]obj
	specs          map[string][2]string // slice ID -> (kebab, text)
	intents        map[string]string
	principles     obj
	needs          obj
	mocks          map[string]map[string]mockFile // slice ID -> sha -> picture
	ideas          map[string]obj
	lookups        map[string]obj
	ideaMaps       map[string]obj
	briefs         map[string]string
	cases          map[string]string
	documents      map[string]*document // PRD-NN / DES-NN
	facts          incomingFacts
	ideaSources    map[string]map[string]any // what each moved idea's source was (identifiers, never a repository)
	lookupsRemoved map[string]int
	strippedJira   map[string]string
}

type mockFile struct {
	ext  string
	data []byte
}

type document struct {
	meta    obj
	name    string
	raw     []byte
	mapping obj
	answers map[string]obj
}

type incomingFacts struct {
	lastRead    *string
	order       map[string][]string
	slices      map[string]incomingSlice
	epics       map[string]string // epic -> Jira key
	ideas       map[string]map[string]any
	notAssessed []NotAssessedFact
}

type incomingSlice struct {
	was      string
	revision *int
	jira     string
	request  *int
	note     *string
	wasReady *bool
}

func (in *incoming) projectID() string { return str(in.project, "project_id") }

func (in *incoming) name() string {
	if name := str(in.project, "name"); name != "" {
		return name
	}
	return in.projectID()
}

// readArchive is the archive, every check of the format and of its content, or a refusal.
func (s *Studio) readArchive(needs Needs, path string) (*incoming, error) {
	manifest, files, digest, err := archive.Default().Read(path)
	if err != nil {
		return nil, fromArchive(err)
	}
	label := archive.Shown(filepath.Base(path))
	if label == "" {
		label = "The file"
	}
	in := &incoming{label: label, path: path, sha256: digest, manifest: manifest, epics: map[string]obj{}, slices: map[string]obj{},
		specs: map[string][2]string{}, intents: map[string]string{}, mocks: map[string]map[string]mockFile{}, ideas: map[string]obj{},
		lookups: map[string]obj{}, ideaMaps: map[string]obj{}, briefs: map[string]string{}, cases: map[string]string{},
		documents: map[string]*document{}, ideaSources: map[string]map[string]any{}, lookupsRemoved: map[string]int{}, strippedJira: map[string]string{}}
	if resolved, err := filepath.Abs(path); err == nil {
		in.path = resolved
	}
	c := &content{s: s, needs: needs, in: in}
	if err := c.read(files); err != nil {
		return nil, err
	}
	return in, nil
}

type content struct {
	s     *Studio
	needs Needs
	in    *incoming
}

type part struct {
	groups []string
	data   []byte
}

func (c *content) bad(what, where, problem string) error {
	if what == "a slice" {
		return refuseUnchanged(c.in.label + " holds a slice that is not in the form Product Studio writes (" + where + ": " + problem + ").")
	}
	return refuseUnchanged(c.in.label + " holds " + what + " that is not in the form Product Studio writes (" + where + ": " + problem + ").")
}

func (c *content) json(data []byte, what, where string) (obj, error) {
	if !validText(data) {
		return nil, c.bad(what, where, "it is not JSON")
	}
	var v any
	if err := jsonUnmarshal(data, &v); err != nil {
		return nil, c.bad(what, where, "it is not JSON")
	}
	o, ok := v.(map[string]any)
	if !ok {
		return nil, c.bad(what, where, "it is not a JSON object")
	}
	if problem := jsonBounds(o); problem != "" {
		return nil, c.bad(what, where, problem)
	}
	return o, nil
}

func (c *content) text(data []byte, what, where string) (string, error) {
	if !validText(data) {
		return "", c.bad(what, where, "it cannot be read as text")
	}
	if strings.ContainsRune(string(data), 0) {
		return "", c.bad(what, where, "it holds binary data")
	}
	return string(data), nil
}

func (c *content) shape(kind string, record obj, what, where, projectID string) error {
	if c.needs.CheckRecord == nil {
		return notJoined("the product memory's record shapes")
	}
	if problems := c.needs.CheckRecord(kind, toValue(record), projectID); len(problems) > 0 {
		p := problems[0]
		if _, after, ok := strings.Cut(p, ": "); ok {
			p = after
		}
		return c.bad(what, where, p)
	}
	return nil
}

func (c *content) read(files map[string][]byte) error {
	in := c.in
	parsed := map[string][]part{}
	for _, member := range keys(files) {
		if member == archive.FactsName {
			continue
		}
		matched := false
		for _, m := range members {
			if g := m.re.FindStringSubmatch(member); g != nil {
				parsed[m.part] = append(parsed[m.part], part{g[1:], files[member]})
				matched = true
				break
			}
		}
		if !matched {
			return refuseUnchanged(in.label + " is not in a form MACH can read safely: it holds a folder or file MACH does not know (" + archive.Shown(member) + ").")
		}
	}
	if len(parsed["project"]) == 0 {
		return c.bad("a project", "product/project.json", "the archive holds no project")
	}
	if (len(parsed["idea_map"]) > 0 || len(parsed["prd_map"]) > 0) && c.needs.CheckMap == nil {
		return notJoined("the PRD on-ramp's check of a map")
	}
	project, err := c.json(parsed["project"][0].data, "the project", "product/project.json")
	if err != nil {
		return err
	}
	if err := c.shape("project", project, "the project", "product/project.json", ""); err != nil {
		return err
	}
	if str(project, "project_id") != in.manifest.ProjectID {
		return c.bad("the project", "product/project.json", "its project_id is not the one the archive's list names")
	}
	in.project = project
	pid := in.projectID()

	epicIDs := map[string]bool{}
	for _, p := range parsed["epic"] {
		epicIDs[p.groups[0]] = true
	}
	for _, p := range parsed["epic"] {
		id := p.groups[0]
		record, err := c.json(p.data, "an epic", id)
		if err != nil {
			return err
		}
		if err := c.shape("epic", record, "an epic", id, pid); err != nil {
			return err
		}
		if str(record, "epic_id") != id {
			return c.bad("an epic", id, "its epic_id differs from its file name")
		}
		if str(record, "project_id") != pid {
			return c.bad("an epic", id, "it belongs to another project")
		}
		if t := child(record, "tracking"); t != nil && jiraRE.MatchString(str(t, "jira")) {
			in.strippedJira[id] = str(t, "jira")
		}
		in.epics[id] = record
	}
	for _, p := range parsed["slice"] {
		id := p.groups[0]
		record, err := c.json(p.data, "a slice", id)
		if err != nil {
			return err
		}
		if err := c.shape("slice", record, "a slice", id, pid); err != nil {
			return err
		}
		if str(record, "slice_id") != id {
			return c.bad("a slice", id, "its slice_id differs from its file name")
		}
		if str(record, "project_id") != pid {
			return c.bad("a slice", id, "it belongs to another project")
		}
		if !epicIDs[str(record, "epic_id")] {
			return c.bad("a slice", id, "its epic "+str(record, "epic_id")+" is not in the archive")
		}
		if t := child(record, "tracking"); t != nil && jiraRE.MatchString(str(t, "jira")) {
			in.strippedJira[id] = str(t, "jira")
		}
		in.slices[id] = record
	}
	for _, p := range parsed["spec"] {
		id, name := p.groups[0], p.groups[1]
		if in.slices[id] == nil {
			return c.bad("a slice", id, "its spec is in the archive but its work order is not")
		}
		if _, ok := in.specs[id]; ok {
			return c.bad("a slice", id, "it has more than one spec")
		}
		text, err := c.text(p.data, "a slice", id)
		if err != nil {
			return err
		}
		if heading := specHeading(text); heading != id {
			if heading == "" {
				heading = "no slice"
			}
			return c.bad("a slice", id, "its spec's title names "+heading+", not "+id)
		}
		in.specs[id] = [2]string{name, text}
	}
	for _, id := range keys(in.slices) {
		record := in.slices[id]
		if path, ok := record["spec_path"]; ok && path != nil {
			spec, has := in.specs[id]
			if !has || path != relSpec(id, spec[0]) {
				return c.bad("a slice", id, "its spec_path does not name the spec the archive holds")
			}
		}
	}
	for _, p := range parsed["intent"] {
		id := p.groups[0]
		if in.slices[id] == nil {
			return c.bad("a slice", id, "its why is in the archive but its work order is not")
		}
		text, err := c.text(p.data, "a slice", id)
		if err != nil {
			return err
		}
		in.intents[id] = text
	}
	for _, p := range parsed["mock"] {
		id, digest, ext := p.groups[0], p.groups[1], p.groups[2]
		record := in.slices[id]
		if record == nil {
			return c.bad("a slice", id, "its design mock is in the archive but its work order is not")
		}
		var item *rules.Mock
		for _, m := range mocksOf(record) {
			if m.SHA256 == digest {
				item = &m
				break
			}
		}
		if item == nil {
			return c.bad("a slice", id, "design mock "+digest[:12]+" is not one its work order lists")
		}
		if rules.MockFormats[item.Format] != "."+ext {
			return c.bad("a slice", id, "design mock "+digest[:12]+" is not the kind of picture its work order lists")
		}
		if problem := rules.CheckMockFile(*item, p.data); problem != "" {
			return c.bad("a slice", id, "design mock "+digest[:12]+" is not a picture Product Studio can check: "+problem)
		}
		if in.mocks[id] == nil {
			in.mocks[id] = map[string]mockFile{}
		}
		in.mocks[id][digest] = mockFile{"." + ext, p.data}
	}
	for _, id := range keys(in.slices) {
		for _, m := range mocksOf(in.slices[id]) {
			if _, ok := in.mocks[id][m.SHA256]; !ok {
				return c.bad("a slice", id, "design mock "+first12(m.SHA256)+" is listed but not in the archive")
			}
		}
	}
	for _, set := range []struct{ part, what string }{{"principles", "the principles"}, {"needs", "the technical needs"}} {
		if len(parsed[set.part]) == 0 {
			continue
		}
		where := "product/" + set.part + ".json"
		record, err := c.json(parsed[set.part][0].data, set.what, where)
		if err != nil {
			return err
		}
		if err := c.shape(set.part, record, set.what, where, pid); err != nil {
			return err
		}
		if set.part == "principles" {
			in.principles = record
		} else {
			in.needs = record
		}
	}
	if err := c.readIdeas(parsed); err != nil {
		return err
	}
	for _, kind := range []string{"PRD", "DES"} {
		if err := c.readDocuments(parsed, kind); err != nil {
			return err
		}
	}
	facts, err := c.readFacts(files[archive.FactsName])
	if err != nil {
		return err
	}
	in.facts = facts
	return c.consistent()
}

// moved is the idea as it arrives: a source from an issue or a fault is "moved", what it was kept for the record
// (identifiers only); its issue, who decided and who looked back are not carried. Export does the same; doing it
// again here keeps an archive made otherwise from bringing a repository or an account in.
func (c *content) moved(id string, record obj) obj {
	record = clone(record)
	if source := child(record, "source"); source != nil {
		switch kind := str(source, "kind"); kind {
		case "idea", "request", "fault":
			kept := map[string]any{"kind": kind}
			if n, ok := whole(source["number"]); kind == "fault" && faultRE.MatchString(str(source, "ticket")) {
				kept["ticket"] = str(source, "ticket")
			} else if ok && n >= 1 {
				kept["number"] = n
			}
			c.in.ideaSources[id] = kept
			record["source"] = obj{"kind": "moved"}
		}
	}
	if _, ok := record["issue"]; ok {
		record["issue"] = nil
	}
	if v := child(record, "verdict"); v != nil {
		v["by"] = nil
	}
	if lookback := child(record, "lookback"); lookback != nil {
		for _, group := range []string{"outcomes", "assumptions"} {
			for _, entry := range child(lookback, group) {
				if e, ok := entry.(map[string]any); ok {
					e["by"] = nil
					delete(e, "comment")
				}
			}
		}
	}
	return record
}

func (c *content) readIdeas(parsed map[string][]part) error {
	in := c.in
	if len(parsed["idea"]) > 0 && c.needs.CheckIdea == nil {
		return notJoined("Shape's check of an idea's record")
	}
	for _, p := range parsed["idea"] {
		id := p.groups[0]
		record, err := c.json(p.data, "an idea", id)
		if err != nil {
			return err
		}
		record = c.moved(id, record)
		if problems := c.needs.CheckIdea(toValue(record)); len(problems) > 0 {
			return c.bad("an idea", id, problems[0])
		}
		if str(record, "idea_id") != id {
			return c.bad("an idea", id, "its idea_id differs from its file name")
		}
		in.ideas[id] = record
	}
	for _, kind := range []string{"lookups", "idea_map"} {
		for _, p := range parsed[kind] {
			id := p.groups[0]
			if in.ideas[id] == nil {
				which := "map"
				if kind == "lookups" {
					which = "lookups"
				}
				return c.bad("an idea", id, "its "+which+" are in the archive but its record is not")
			}
			record, err := c.json(p.data, "an idea", id)
			if err != nil {
				return err
			}
			if kind == "lookups" {
				if problem := lookupsProblem(record, id); problem != "" {
					return c.bad("an idea", id, "its lookups are not in the form Shape writes: "+problem)
				}
				record = clone(record)
				delete(record, "shipped_commit")
				if similar, ok := record["similar"].([]any); ok {
					kept := []any{}
					for _, item := range similar {
						if _, isRequest := item.(map[string]any)["request"]; !isRequest {
							kept = append(kept, item)
						}
					}
					if len(kept) != len(similar) {
						in.lookupsRemoved[id] = len(similar) - len(kept)
					}
					record["similar"] = kept
				}
				in.lookups[id] = record
			} else {
				if problem := c.mapProblem(record, "idea_id", id, nil); problem != "" {
					return c.bad("an idea", id, problem)
				}
				in.ideaMaps[id] = record
			}
		}
	}
	for _, kind := range []string{"brief", "case"} {
		for _, p := range parsed[kind] {
			id := p.groups[0]
			if in.ideas[id] == nil {
				return c.bad("an idea", id, "its "+kind+" is in the archive but its record is not")
			}
			text, err := c.text(p.data, "an idea", id)
			if err != nil {
				return err
			}
			if kind == "brief" {
				in.briefs[id] = text
			} else {
				in.cases[id] = text
			}
		}
	}
	return nil
}

var documentMetaKeys = map[string]bool{"schema_version": true, "name": true, "format": true, "file": true, "bytes": true, "sha256": true,
	"line_count": true, "sections": true, "imported_at": true}

var documentFormats = map[string]string{".md": "markdown", ".markdown": "markdown", ".txt": "text", ".text": "text"}

func (c *content) readDocuments(parsed map[string][]part, kind string) error {
	in := c.in
	partName, what, key, base := "prd", "a PRD", "prd_id", "document"
	if kind == "DES" {
		partName, what, key, base = "design", "a design", "design_id", "design"
	}
	metas := map[string][]byte{}
	for _, p := range parsed[partName+"_meta"] {
		metas[p.groups[0]] = p.data
	}
	docs := map[string][][2]any{}
	for _, p := range parsed[partName+"_doc"] {
		docs[p.groups[0]] = append(docs[p.groups[0]], [2]any{p.groups[1], p.data})
	}
	maps := map[string][]byte{}
	for _, p := range parsed[partName+"_map"] {
		maps[p.groups[0]] = p.data
	}
	answers := map[string]map[string][]byte{}
	if kind == "PRD" {
		for _, p := range parsed["prd_answers"] {
			if answers[p.groups[0]] == nil {
				answers[p.groups[0]] = map[string][]byte{}
			}
			answers[p.groups[0]][p.groups[1]] = p.data
		}
	}
	every := map[string]bool{}
	for _, m := range []map[string][]byte{metas, maps} {
		for id := range m {
			every[id] = true
		}
	}
	for id := range docs {
		every[id] = true
	}
	for id := range answers {
		every[id] = true
	}
	ids := keys(every)
	if len(ids) > 0 && c.needs.Document == nil {
		return notJoined("the PRD on-ramp's check of a document")
	}
	for _, id := range ids {
		raw, ok := metas[id]
		if !ok {
			return c.bad(what, id, "its record is not in the archive")
		}
		meta, err := c.json(raw, what, id)
		if err != nil {
			return err
		}
		if str(meta, key) != id {
			return c.bad(what, id, "its "+key+" differs from its folder")
		}
		file := str(meta, "file")
		lineCount, lineOK := whole(meta["line_count"])
		_, sectionsOK := meta["sections"].([]any)
		extra := false
		for k := range meta {
			if !documentMetaKeys[k] && k != key {
				extra = true
			}
		}
		_, nameIsText := meta["name"].(string)
		if (file != base+".md" && file != base+".txt") || !archive.HexRE.MatchString(str(meta, "sha256")) || !lineOK || !sectionsOK || extra ||
			!nameIsText || str(meta, "format") != documentFormats[filepath.Ext(file)] {
			return c.bad(what, id, "its record is not in the form Product Studio writes")
		}
		held := docs[id]
		if len(held) != 1 || held[0][0].(string) != file {
			return c.bad(what, id, "its document is not the one its record names")
		}
		doc := held[0][1].([]byte)
		if sha(doc) != str(meta, "sha256") {
			return c.bad(what, id, "its document no longer matches what was imported")
		}
		count, sections, problem := c.needs.Document(kind, doc, filepath.Ext(file))
		if problem != "" {
			return c.bad(what, id, strings.TrimRight(problem, "."))
		}
		size, hasSize := whole(meta["bytes"])
		if lineCount != count || (meta["bytes"] != nil && (!hasSize || size != len(doc))) {
			return c.bad(what, id, "its record does not describe its document")
		}
		// Its sections are made from the document again, as when it was imported, so what status and show read is
		// never a section an archive made up.
		meta = clone(meta)
		if sectionList, err := decodeAny(sections); err == nil {
			meta["sections"] = sectionList
		}
		entry := &document{meta: meta, name: file, raw: doc, answers: map[string]obj{}}
		if data, ok := maps[id]; ok {
			record, err := c.json(data, what, id)
			if err != nil {
				return err
			}
			var problem string
			if kind == "PRD" {
				problem = c.mapProblem(record, "prd_id", id, &lineCount)
			} else {
				record = clone(record)
				delete(record, "published") // the ready folder stays behind
				problem = designMapProblem(record, id, lineCount)
			}
			if problem != "" {
				return c.bad(what, id, problem)
			}
			entry.mapping = record
		}
		for _, answerKey := range keys(answers[id]) {
			record, err := c.json(answers[id][answerKey], what, id)
			if err != nil {
				return err
			}
			if problem := answersProblem(record, id, answerKey, lineCount); problem != "" {
				return c.bad(what, id, "its answers for "+answerKey+" are not in the form Product Studio writes: "+problem)
			}
			entry.answers[answerKey] = record
		}
		in.documents[id] = entry
	}
	return nil
}

func decodeAny(data []byte) (any, error) {
	var v any
	err := jsonUnmarshal(data, &v)
	return v, err
}

// readFacts is what the source knew that is not a workspace file, each part checked; IDs the archive does not hold
// are dropped.
func (c *content) readFacts(data []byte) (incomingFacts, error) {
	in := c.in
	facts := incomingFacts{order: map[string][]string{}, slices: map[string]incomingSlice{}, epics: map[string]string{}, ideas: map[string]map[string]any{}}
	if data == nil {
		return facts, nil
	}
	where := archive.FactsName
	raw, err := c.json(data, "the archive's facts", where)
	if err != nil {
		return facts, err
	}
	bad := func(problem string) error { return c.bad("the archive's facts", where, problem) }
	mapping := func(key string) (map[string]any, error) {
		v, ok := raw[key]
		if !ok || v == nil {
			return map[string]any{}, nil
		}
		m, ok := v.(map[string]any)
		if !ok {
			return nil, bad(key + " is not an object")
		}
		return m, nil
	}
	if at, ok := raw["last_read_github_at"]; ok && at != nil {
		text, isText := at.(string)
		if !isText || !timestampRE.MatchString(text) {
			return facts, bad("last_read_github_at is not a date-time")
		}
		facts.lastRead = &text
	}
	order, err := mapping("order")
	if err != nil {
		return facts, err
	}
	for _, epicID := range keys(order) {
		items, ok := order[epicID].([]any)
		if !ok {
			return facts, bad("the order of " + epicID + " is not a list of slices")
		}
		var listed []string
		for _, item := range items {
			id, isText := item.(string)
			if !isText {
				return facts, bad("the order of " + epicID + " is not a list of slices")
			}
			if w := in.slices[id]; w != nil && str(w, "epic_id") == epicID && !containsString(listed, id) {
				listed = append(listed, id)
			}
		}
		if in.epics[epicID] != nil {
			if listed == nil {
				listed = []string{}
			}
			facts.order[epicID] = listed
		}
	}
	slicesFacts, err := mapping("slices")
	if err != nil {
		return facts, err
	}
	for _, id := range keys(slicesFacts) {
		entry, ok := slicesFacts[id].(map[string]any)
		if !ok {
			return facts, bad(id + " is not an object")
		}
		var row incomingSlice
		if was, ok := entry["was"]; ok && was != nil {
			text, isText := was.(string)
			if !isText || !progress[text] {
				return facts, bad("what " + id + " was is not a state MACH knows")
			}
			row.was = text
		}
		if revision, ok := entry["revision"]; ok && revision != nil {
			n, isWhole := whole(revision)
			if !isWhole || n < 0 {
				return facts, bad(id + "'s revision is not a number")
			}
			row.revision = &n
		}
		if jira, ok := entry["jira"]; ok && jira != nil {
			text, isText := jira.(string)
			if !isText || !jiraRE.MatchString(text) {
				return facts, bad(id + "'s Jira key is not a Jira key")
			}
			row.jira = text
		}
		if request, ok := entry["request"]; ok && request != nil {
			n, isWhole := whole(request)
			if !isWhole || n < 1 {
				return facts, bad(id + "'s request is not an issue number")
			}
			row.request = &n
		}
		if note, ok := entry["note"]; ok && note != nil {
			text, isText := note.(string)
			if !isText || len([]rune(text)) > noteChars {
				return facts, bad(id + "'s resume note is not a short text")
			}
			row.note = &text
		}
		if ready, ok := entry["was_ready"].(bool); ok {
			row.wasReady = &ready
		}
		if in.slices[id] != nil {
			facts.slices[id] = row
		}
	}
	epicsFacts, err := mapping("epics")
	if err != nil {
		return facts, err
	}
	for _, id := range keys(epicsFacts) {
		entry, ok := epicsFacts[id].(map[string]any)
		jira, isText := entry["jira"].(string)
		if !ok || (entry["jira"] != nil && (!isText || !jiraRE.MatchString(jira))) {
			return facts, bad(id + " is not in the form MACH writes")
		}
		if in.epics[id] != nil && jira != "" {
			facts.epics[id] = jira
		}
	}
	ideaFacts, err := mapping("ideas")
	if err != nil {
		return facts, err
	}
	for _, id := range keys(ideaFacts) {
		entry, ok := ideaFacts[id].(map[string]any)
		if !ok {
			return facts, bad(id + " is not in the form MACH writes")
		}
		was, present := entry["was_source"]
		if !present || was == nil {
			continue // typed here, or a change to a shipped rule: nothing elsewhere to remember
		}
		source, ok := was.(map[string]any)
		kind := str(source, "kind")
		if !ok || (kind != "idea" && kind != "request" && kind != "fault") {
			return facts, bad("what " + id + "'s source was is not in the form MACH writes")
		}
		kept := map[string]any{"kind": kind}
		if kind == "fault" {
			if !faultRE.MatchString(str(source, "ticket")) {
				return facts, bad("what " + id + "'s source was is not in the form MACH writes")
			}
			kept["ticket"] = str(source, "ticket")
		} else {
			n, isWhole := whole(source["number"])
			if !isWhole || n < 1 {
				return facts, bad("what " + id + "'s source was is not in the form MACH writes")
			}
			kept["number"] = n
		}
		if in.ideas[id] != nil {
			if _, has := in.ideaSources[id]; !has {
				in.ideaSources[id] = kept
			}
			facts.ideas[id] = kept
		}
	}
	removed, err := mapping("lookups_removed")
	if err != nil {
		return facts, err
	}
	for _, id := range keys(removed) {
		n, isWhole := whole(removed[id])
		if !isWhole || n < 0 {
			return facts, bad(id + "'s count of lookups left behind is not a number")
		}
		if in.ideas[id] != nil {
			in.lookupsRemoved[id] += n
		}
	}
	// A project that was itself brought into the old repository: each Not assessed row its specs carry, with the
	// import that wrote it there. The exporter's word; checked here and kept only for slices and principles the
	// archive holds.
	carried, present := raw["not_assessed"]
	if present && carried != nil {
		rows, ok := carried.([]any)
		if !ok {
			return facts, bad("not_assessed is not a list")
		}
		known := map[string]bool{}
		for _, item := range list(in.principles, "principles") {
			if p, ok := item.(map[string]any); ok {
				known[str(p, "id")] = true
			}
		}
		for _, item := range rows {
			e, ok := item.(map[string]any)
			project := str(e, "project")
			if !ok || !sliceIDRE.MatchString(str(e, "slice")) || !principleRE.MatchString(str(e, "principle")) ||
				(str(e, "how") != "principle_came" && str(e, "how") != "slice_came") || strings.TrimSpace(project) == "" ||
				len([]rune(project)) > 200 || strings.Contains(project, "\n") || !dayRE.MatchString(str(e, "day")) {
				return facts, bad("an entry of not_assessed is not in the form MACH writes")
			}
			if in.slices[str(e, "slice")] != nil && known[str(e, "principle")] {
				facts.notAssessed = append(facts.notAssessed, NotAssessedFact{Slice: str(e, "slice"), Principle: str(e, "principle"),
					How: str(e, "how"), Project: project, Day: str(e, "day")})
			}
		}
	}
	return facts, nil
}

// consistent: the workspace the archive describes, written to a temporary folder outside the project from the
// records as parsed (paths built here from IDs), checked with the product memory's structural check, and removed.
func (c *content) consistent() error {
	in := c.in
	if c.needs.Structural == nil {
		return notJoined("the product memory's structural check")
	}
	folder, err := os.MkdirTemp("", "mach-import-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(folder)
	files := map[string][]byte{projectRel: canonical(in.project)}
	for id, r := range in.epics {
		files[relEpic(id)] = canonical(r)
	}
	for id, r := range in.slices {
		files[relSlice(id)] = canonical(r)
	}
	for id, spec := range in.specs {
		files[relSpec(id, spec[0])] = []byte(spec[1])
	}
	if in.principles != nil {
		files[principlesRel] = canonical(in.principles)
	}
	if in.needs != nil {
		files[needsRel] = canonical(in.needs)
	}
	for rel, data := range files {
		if err := writeWhole(filepath.Join(folder, filepath.FromSlash(rel)), data); err != nil {
			return err
		}
	}
	errs := c.needs.Structural(folder)
	if len(errs) == 0 {
		return nil
	}
	location, problem, _ := strings.Cut(errs[0], ": ")
	id := location
	if strings.HasPrefix(location, "product/slices/") {
		id = strings.TrimSuffix(filepath.Base(location), ".json")
	}
	if problem == "" {
		problem = errs[0]
	}
	if strings.HasPrefix(location, "product/slices") {
		return c.bad("a slice", id, problem)
	}
	return c.bad("a project", id, problem)
}

// specHeading is the slice ID the spec's first top-level heading names (`# SLICE-NNN: Title`), outside code; ""
// when there is none.
func specHeading(text string) string {
	fence := false
	for _, line := range lines(strings.TrimPrefix(text, "\uFEFF")) {
		if fenceRE.MatchString(line) {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		if m := regexp.MustCompile(`^#\s+(.+?)\s*$`).FindStringSubmatch(line); m != nil {
			if t := regexp.MustCompile(`^(SLICE-[0-9]{3,}): \S`).FindStringSubmatch(m[1]); t != nil {
				return t[1]
			}
			return ""
		}
	}
	return ""
}

// ---- every record against what its readers need ----

const (
	maxDepth  = 24     // no record Studio writes nests deeper than about eight
	maxValues = 200000 // values in one record
	textChars = 4000   // a note, reason or summary
	trying    = "trying"
)

// jsonBounds is "" when a JSON value is no deeper and no larger than any record Studio writes; else the problem.
// Iterative, so a value nested hundreds deep is refused with a sentence.
func jsonBounds(value any) string {
	type item struct {
		v     any
		depth int
	}
	stack := []item{{value, 1}}
	count := 0
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		count++
		if top.depth > maxDepth {
			return "it is nested more deeply than any record Product Studio writes"
		}
		if count > maxValues {
			return "it holds far more values than any record Product Studio writes"
		}
		switch v := top.v.(type) {
		case map[string]any:
			for _, inner := range v {
				stack = append(stack, item{inner, top.depth + 1})
			}
		case []any:
			for _, inner := range v {
				stack = append(stack, item{inner, top.depth + 1})
			}
		}
	}
	return ""
}

func textOrNone(v any) bool {
	if v == nil {
		return true
	}
	text, ok := v.(string)
	return ok && len([]rune(text)) <= textChars
}

func atLeast(v any, low int) bool {
	n, ok := whole(v)
	return ok && n >= low
}

// ranges are line ranges as Studio stores them: [[first, last], ...], each forward from line 1 and, when the count
// is known, inside it.
func ranges(v any, lineCount *int, least int) bool {
	items, ok := v.([]any)
	if !ok || len(items) < least || len(items) > 200 {
		return false
	}
	for _, item := range items {
		pair, ok := item.([]any)
		if !ok || len(pair) != 2 {
			return false
		}
		a, okA := whole(pair[0])
		b, okB := whole(pair[1])
		if !okA || !okB || a < 1 || a > b || (lineCount != nil && b > *lineCount) {
			return false
		}
	}
	return true
}

var lookupTopKeys = map[string]bool{"shipped_rules": true, "similar": true, "principles": true, "policies": true,
	"schema_version": true, "idea_id": true, "recorded_at": true, "shipped_commit": true}

var lookupLimits = map[string]int{"shipped_rules": 100, "similar": 30, "principles": 60, "policies": 60}

var lookupItemKeys = map[string]map[string]bool{
	"shipped_rules": {"rule": true, "in_force": true, "epic_id": true, "note": true},
	"similar":       {"idea": true, "request": true, "note": true},
	"principles":    {"id": true, "status": true, "note": true},
	"policies":      {"id": true, "owner": true, "note": true},
}

// lookupsProblem: lookups as Shape saves them; "" when they are.
func lookupsProblem(record obj, id string) string {
	for _, k := range keys(record) {
		if !lookupTopKeys[k] {
			return "it holds " + cut(k, 40) + ", which Shape never writes"
		}
	}
	if v, ok := record["schema_version"]; ok && !atLeast(v, 1) {
		return "its schema_version is not a number"
	}
	if _, ok := record["idea_id"]; ok && str(record, "idea_id") != id {
		return "its idea_id differs from its file"
	}
	if v, ok := record["recorded_at"]; ok && v != nil && !timestampRE.MatchString(str(record, "recorded_at")) {
		return "recorded_at is not a date-time"
	}
	if v, ok := record["shipped_commit"]; ok && v != nil && !commitRE.MatchString(str(record, "shipped_commit")) {
		return "shipped_commit is not a commit"
	}
	for _, group := range []string{"shipped_rules", "similar", "principles", "policies"} {
		limit := lookupLimits[group]
		raw, present := record[group]
		if !present {
			continue
		}
		items, ok := raw.([]any)
		if !ok || len(items) > limit {
			return sprintf("%s is not a list of at most %d entries", group, limit)
		}
		for _, entry := range items {
			item, ok := entry.(map[string]any)
			if !ok {
				return sprintf("%s is not a list of at most %d entries", group, limit)
			}
			for _, k := range keys(item) {
				if !lookupItemKeys[group][k] {
					return "an entry of " + group + " holds " + cut(k, 40) + ", which Shape never writes"
				}
			}
			if !textOrNone(item["note"]) {
				return "an entry of " + group + " has a note that is not a short text"
			}
			good := false
			switch group {
			case "shipped_rules":
				inForce, hasForce := item["in_force"]
				_, isBool := inForce.(bool)
				good = shippedRuleRE.MatchString(str(item, "rule")) && (!hasForce || isBool) && (item["epic_id"] == nil || epicIDRE.MatchString(str(item, "epic_id")))
			case "similar":
				_, hasIdea := item["idea"]
				_, hasRequest := item["request"]
				good = hasIdea != hasRequest && ((hasIdea && ideaRE.MatchString(str(item, "idea"))) || (hasRequest && atLeast(item["request"], 1)))
			case "principles":
				good = principleRE.MatchString(str(item, "id")) && textOrNone(item["status"])
			default:
				good = policyRE.MatchString(str(item, "id")) && textOrNone(item["owner"])
			}
			if !good {
				return "an entry of " + group + " is not one Shape writes"
			}
		}
	}
	return ""
}

func cut(text string, n int) string {
	if r := []rune(text); len(r) > n {
		return string(r[:n])
	}
	return text
}

var mapKeys = map[string]map[string]bool{
	"prd_id":  {"schema_version": true, "prd_id": true, "prd_sha256": true, "revision": true, "epics": true, "slices": true, "settled": true, "applied": true, "mapped_at": true},
	"idea_id": {"schema_version": true, "idea_id": true, "brief_sha256": true, "route": true, "revision": true, "epics": true, "slices": true, "settled": true, "applied": true, "mapped_at": true},
}

var settleAs = map[string]bool{"slice": true, "out-of-scope": true, "later": true}

// mapProblem: an idea's map (key idea_id) or a PRD's (prd_id), checked with the PRD on-ramp's own rules (Needs.
// CheckMap) as when the map was recorded, so status, map-status, chain and resume can read every field they read.
func (c *content) mapProblem(record obj, key, id string, lineCount *int) string {
	if str(record, key) != id {
		return "its map's " + key + " differs from its file"
	}
	for _, k := range keys(record) {
		if !mapKeys[key][k] {
			return "its map holds " + cut(k, 40) + ", which Product Studio never writes"
		}
	}
	if !atLeast(record["revision"], 1) {
		return "its map's revision is not a number"
	}
	slices, ok := record["slices"].([]any)
	epics, epicsOK := record["epics"].([]any)
	if _, has := record["epics"]; !has {
		epics, epicsOK = []any{}, true
	}
	if !ok || !epicsOK {
		return "its map is not in the form Product Studio writes"
	}
	var raw []any
	sliceKeys := map[string]bool{}
	for _, entry := range slices {
		item, ok := entry.(map[string]any)
		if !ok || !ranges(item["cites"], lineCount, 1) {
			return "a slice of its map does not cite the lines it rests on"
		}
		copy := clone(item)
		var cites []any
		for _, r := range item["cites"].([]any) {
			pair := r.([]any)
			a, _ := whole(pair[0])
			b, _ := whole(pair[1])
			cites = append(cites, sprintf("%d-%d", a, b))
		}
		copy["cites"] = cites
		raw = append(raw, copy)
		sliceKeys[str(item, "key")] = true
	}
	if c.needs.CheckMap == nil {
		return "" // checked by the reader's shape alone; reported as not joined by the caller that needs it
	}
	count := 1_000_000
	if lineCount != nil {
		count = *lineCount
	}
	kind := "PRD"
	if key == "idea_id" {
		kind = "IDEA"
	}
	if raw == nil {
		raw = []any{}
	}
	if problems := c.needs.CheckMap(kind, toValue(epics), toValue(raw), count); len(problems) > 0 {
		return "its map is not in the form Product Studio writes: " + strings.TrimRight(problems[0], ".")
	}
	keyRule := outcomeRE
	if key == "prd_id" {
		keyRule = sectionKeyRE
	}
	if settled, ok := record["settled"]; ok && settled != nil {
		entries, ok := settled.(map[string]any)
		if !ok {
			return "its map is not in the form Product Studio writes: its settlements are not an object"
		}
		for _, name := range keys(entries) {
			entry, ok := entries[name].(map[string]any)
			short := cut(name, 20)
			if !keyRule.MatchString(name) {
				return "its map is not in the form Product Studio writes: it settles '" + short + "', which is not one of its document's parts"
			}
			if !ok {
				return "its map is not in the form Product Studio writes: the settlement of " + short + " holds fields Product Studio never writes"
			}
			for k := range entry {
				if k != "at" && k != "as" && k != "slice" && k != "reason" {
					return "its map is not in the form Product Studio writes: the settlement of " + short + " holds fields Product Studio never writes"
				}
			}
			if !settleAs[str(entry, "as")] {
				return "its map is not in the form Product Studio writes: the settlement of " + short + " is not a slice, out of scope or later"
			}
			if str(entry, "as") == "slice" && !sliceKeys[str(entry, "slice")] {
				return "its map is not in the form Product Studio writes: the settlement of " + short + " names a slice its map does not have"
			}
			if !textOrNone(entry["reason"]) || !textOrNone(entry["at"]) {
				return "its map is not in the form Product Studio writes: the settlement of " + short + " is not in the form Product Studio writes"
			}
		}
	}
	if applied, ok := record["applied"]; ok && applied != nil {
		groups, ok := applied.(map[string]any)
		if !ok {
			return "what its map made is not in the form Product Studio writes"
		}
		for g, made := range groups {
			if g != "epics" && g != "slices" {
				return "what its map made is not in the form Product Studio writes"
			}
			entries, ok := made.(map[string]any)
			if made != nil && !ok {
				return "what its map made is not in the form Product Studio writes"
			}
			for _, v := range entries {
				text, isText := v.(string)
				if _, isID := splitID(text); !isText || (text != trying && !isID) {
					return "what its map made is not in the form Product Studio writes"
				}
			}
		}
	}
	return ""
}

var designMapKeys = map[string]bool{"schema_version": true, "design_id": true, "design_sha256": true, "required_topics": true, "revision": true,
	"topics": true, "other": true, "conflicts": true, "mapped_at": true}

var conflictKeys = map[string]bool{"n": true, "lines": true, "against": true, "note": true, "settled": true, "reason": true, "by": true, "at": true}

var settleWords = map[string]bool{"stands": true, "design-is-wrong": true, "ask-engineer": true}

// designMapProblem: a design's map as design.cmd_map and cmd_settle write it.
func designMapProblem(record obj, id string, lineCount int) string {
	if str(record, "design_id") != id {
		return "its map's design_id differs from its folder"
	}
	for _, k := range keys(record) {
		if !designMapKeys[k] {
			return "its map holds " + cut(k, 40) + ", which Product Studio never writes"
		}
	}
	topics, topicsOK := record["topics"].(map[string]any)
	other, otherOK := record["other"].([]any)
	conflicts, conflictsOK := record["conflicts"].([]any)
	if !atLeast(record["revision"], 1) || !topicsOK || !otherOK || !conflictsOK {
		return "its map is not in the form Product Studio writes"
	}
	if required, ok := record["required_topics"]; ok {
		if len(strs(required)) != len(list(record, "required_topics")) || (required != nil && list(record, "required_topics") == nil) {
			return "its map's required topics are not a list of topics"
		}
	}
	count := &lineCount
	for _, topic := range keys(topics) {
		entry, _ := topics[topic].(map[string]any)
		state := str(entry, "state")
		fields := map[string][]string{"silent": {"state"}, "decided": {"state", "lines", "summary"}, "partly": {"state", "lines", "summary", "missing"}}[state]
		if fields == nil {
			return "its map's topic " + cut(topic, 30) + " has no state Product Studio knows"
		}
		same := len(entry) == len(fields)
		for _, f := range fields {
			if _, ok := entry[f]; !ok {
				same = false
			}
		}
		_, summaryIsText := entry["summary"].(string)
		_, missingIsText := entry["missing"].(string)
		if !same || (state != "silent" && (!ranges(entry["lines"], count, 1) || !summaryIsText || !textOrNone(entry["summary"]))) ||
			(state == "partly" && (!missingIsText || !textOrNone(entry["missing"]))) {
			return "its map's topic " + cut(topic, 30) + " is not in the form Product Studio writes"
		}
	}
	for _, e := range other {
		entry, ok := e.(map[string]any)
		_, summaryIsText := entry["summary"].(string)
		_, appliesOK := entry["applies_to"].([]any)
		if !ok || len(entry) != 3 || !ranges(entry["lines"], count, 1) || !summaryIsText || !textOrNone(entry["summary"]) || !appliesOK ||
			len(strs(entry["applies_to"])) != len(list(entry, "applies_to")) {
			return "a decision under 'other' in its map is not in the form Product Studio writes"
		}
	}
	for _, e := range conflicts {
		entry, ok := e.(map[string]any)
		good := ok
		if good {
			for k := range entry {
				if !conflictKeys[k] {
					good = false
				}
			}
			for _, k := range []string{"n", "lines", "against", "note"} {
				if _, has := entry[k]; !has {
					good = false
				}
			}
		}
		_, noteIsText := entry["note"].(string)
		if !good || !atLeast(entry["n"], 1) || !ranges(entry["lines"], count, 1) || !againstRE.MatchString(str(entry, "against")) ||
			!noteIsText || !textOrNone(entry["note"]) || (entry["settled"] != nil && !settleWords[str(entry, "settled")]) ||
			!textOrNone(entry["reason"]) || !textOrNone(entry["by"]) || !textOrNone(entry["at"]) {
			return "a conflict in its map is not in the form Product Studio writes"
		}
	}
	return ""
}

var answersKeys = map[string]bool{"schema_version": true, "slice_id": true, "prd_id": true, "prd_sha256": true, "map_slice": true, "revision": true,
	"answers": true, "drafted_at": true, "confirmations": true}

var answerKeys = map[string]bool{"n": true, "kind": true, "question": true, "answer": true, "cites": true, "state": true}

const maxAnswers = 200

// answersProblem: a PRD's drafted answers for one map slice as prd.cmd_draft and cmd_confirm write them.
func answersProblem(record obj, id, key string, lineCount int) string {
	if str(record, "prd_id") != id || str(record, "map_slice") != key || !sliceIDRE.MatchString(str(record, "slice_id")) {
		return "they do not name this PRD, map slice and a slice"
	}
	for _, k := range keys(record) {
		if !answersKeys[k] {
			return "they hold " + cut(k, 40) + ", which Product Studio never writes"
		}
	}
	answers, ok := record["answers"].([]any)
	if !ok || len(answers) > maxAnswers {
		return "the answers are not a list"
	}
	count := &lineCount
	for _, a := range answers {
		item, ok := a.(map[string]any)
		good := ok
		for k := range item {
			if !answerKeys[k] {
				good = false
			}
		}
		_, questionIsText := item["question"].(string)
		kind := str(item, "kind")
		state := str(item, "state")
		cites, hasCites := item["cites"]
		if !hasCites {
			cites = []any{}
		}
		if !good || !atLeast(item["n"], 1) || (kind != "drafted" && kind != "not_settled" && kind != "contradiction") || !questionIsText ||
			!textOrNone(item["question"]) || !textOrNone(item["answer"]) || !ranges(cites, count, 0) ||
			(state != "pending" && state != "accepted" && state != "discuss") {
			return "an answer is not in the form Product Studio writes"
		}
	}
	if confirmations, has := record["confirmations"]; has {
		items, ok := confirmations.([]any)
		if !ok {
			return "the confirmations are not in the form Product Studio writes"
		}
		for _, entry := range items {
			c, ok := entry.(map[string]any)
			if !ok {
				return "the confirmations are not in the form Product Studio writes"
			}
			for k, v := range c {
				if k != "at" && k != "accepted" && k != "discuss" {
					return "the confirmations are not in the form Product Studio writes"
				}
				if k != "at" {
					numbers, ok := v.([]any)
					if !ok {
						return "the confirmations are not in the form Product Studio writes"
					}
					for _, n := range numbers {
						if !atLeast(n, 1) {
							return "the confirmations are not in the form Product Studio writes"
						}
					}
				}
			}
		}
	}
	return ""
}

// ---- relative paths in the draft, built from IDs only ----

const (
	projectRel    = "product/project.json"
	principlesRel = "product/principles.json"
	needsRel      = "product/needs.json"
)

func relEpic(id string) string        { return "product/epics/" + id + ".json" }
func relSlice(id string) string       { return "product/slices/" + id + ".json" }
func relIntent(id string) string      { return "product/intents/" + id + ".md" }
func relSpec(id, kebab string) string { return "specs/slices/" + id + "-" + kebab + ".md" }
func relMock(id, digest, ext string) string {
	return "product/mocks/" + id + "/" + digest + ext
}

func relIdea(id, part string) string {
	switch part {
	case "lookups":
		return "product/ideas/" + id + ".lookups.json"
	case "idea_map":
		return "product/ideas/" + id + ".map.json"
	case "brief":
		return "product/briefs/" + id + ".md"
	case "case":
		return "product/briefs/" + id + ".case.md"
	}
	return "product/ideas/" + id + ".json"
}

func relDocument(kind, id, name string) string {
	folder := "designs"
	if kind == "PRD" {
		folder = "prds"
	}
	return "product/" + folder + "/" + id + "/" + name
}

var _ = sort.Strings
