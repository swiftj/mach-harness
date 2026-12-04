package projects

import (
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
)

// A small stand-in for the areas this package reaches through Needs: it reads and writes the same files 0.38.1 does
// (.factory/studio/draft/..., issues.json's order, session.json), checks only what the tests here rely on, and
// rewrites IDs by the token rule. It is not the product memory's model, the hand-off ledger or the rewriter: those
// are other packages' and are joined in the command tree.

type standIn struct {
	t        testing.TB
	project  string
	read     GitHubRead
	complete func(Completion) Completed
	numbers  GitHubNumbers
	projects GitHubProjects
	marked   []string
	orderErr error
	refuse   map[string]string // slice ID -> the refusal marking it ready answers
}

func newStandIn(t testing.TB, project string) *standIn {
	return &standIn{t: t, project: project, refuse: map[string]string{}}
}

var tokenRE = regexp.MustCompile(`(SLICE|EPIC|IDEA|PP|TN|PRD|DES)-[0-9]+`)

func rewriteText(text string, mapping map[string]string) (string, []IDNote) {
	var notes []IDNote
	var out strings.Builder
	last := 0
	for _, span := range tokenRE.FindAllStringIndex(text, -1) {
		if span[0] > 0 {
			b := text[span[0]-1]
			if isAlnum(b) || b == '-' {
				continue
			}
		}
		if span[1] < len(text) && isAlnum(text[span[1]]) {
			continue
		}
		token := text[span[0]:span[1]]
		out.WriteString(text[last:span[0]])
		if now, ok := mapping[token]; ok {
			out.WriteString(now)
		} else {
			out.WriteString(token)
			line := strings.Count(text[:span[0]], "\n") + 1
			notes = append(notes, IDNote{Line: &line, ID: token, Why: "not_in_archive"})
		}
		last = span[1]
	}
	out.WriteString(text[last:])
	return out.String(), notes
}

func rewriteValue(v any, mapping map[string]string) any {
	switch x := v.(type) {
	case string:
		if now, ok := mapping[x]; ok {
			return now
		}
		now, _ := rewriteText(x, mapping)
		return now
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = rewriteValue(item, mapping)
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k, item := range x {
			out[k] = rewriteValue(item, mapping)
		}
		return out
	}
	return v
}

func (s *standIn) needs() Needs {
	return Needs{
		Structural: s.structural,
		CheckRecord: func(kind string, record jsontext.Value, projectID string) []string {
			o, err := decode(record)
			if err != nil {
				return []string{"x: not an object"}
			}
			switch kind {
			case "project":
				if !projectIDRE.MatchString(str(o, "project_id")) {
					return []string{"product/project.json: project_id is not a project ID"}
				}
			case "epic":
				if !epicIDRE.MatchString(str(o, "epic_id")) || str(o, "title") == "" {
					return []string{"epic: not an epic"}
				}
			case "slice":
				if !sliceIDRE.MatchString(str(o, "slice_id")) || str(o, "status") == "" {
					return []string{"slice: status is missing"}
				}
			case "principles", "needs":
				if str(o, "project_id") != projectID {
					return []string{kind + ": project_id is another project's"}
				}
			}
			return nil
		},
		SaveSet: func(c *cli.Call, kind string, record jsontext.Value, what string) error {
			o, _ := decode(record)
			return writeWhole(filepath.Join(s.project, ".factory/studio/draft/product", kind+".json"), canonical(o))
		},
		KeepReplaced: func(c *cli.Call, name string, files map[string]string, about map[string]string) (string, error) {
			for file, text := range files {
				if err := writeWhole(filepath.Join(s.project, ".factory/studio/replaced", name, file), []byte(text)); err != nil {
					return "", err
				}
			}
			return ".factory/studio/replaced/" + name, nil
		},
		IDs: IDNeeds{
			Numbering: func(incoming map[string][]string, firstFree map[string]*int) map[string]string {
				out := map[string]string{}
				for kind, ids := range incoming {
					ids = byNumber(ids)
					for i, id := range ids {
						if firstFree[kind] == nil {
							out[id] = id
						} else {
							out[id] = formatID(kind, *firstFree[kind]+i)
						}
					}
				}
				return out
			},
			RewriteText: rewriteText,
			RewriteRecord: func(kind string, record jsontext.Value, mapping map[string]string, projectID *string) (jsontext.Value, []IDNote, error) {
				o, err := decode(record)
				if err != nil {
					return nil, nil, err
				}
				out := rewriteValue(o, mapping).(map[string]any)
				if projectID != nil {
					if _, has := out["project_id"]; has {
						out["project_id"] = *projectID
					}
				}
				return toValue(out), nil, nil
			},
		},
		CheckIdea: func(record jsontext.Value) []string { return nil },
		Document: func(kind string, raw []byte, suffix string) (int, jsontext.Value, string) {
			return len(lines(string(raw))), jsontext.Value("[]"), ""
		},
		CheckMap: func(kind string, epics, slices jsontext.Value, lineCount int) []string { return nil },
		Hand: HandNeeds{
			Ledger: s.ledger,
			SliceView: func(project, sliceID string, work jsontext.Value) SliceView {
				o, _ := decode(work)
				status := str(o, "status")
				progress := map[string]string{"approved_for_engineering": "ready_to_build"}[status]
				if progress == "" {
					progress = status
				}
				var revision *int // the revision handed over, as the ledger holds it
				ledger, _ := readObj(filepath.Join(project, ".factory/studio/issues.json"))
				if n, ok := whole(child(child(ledger, "slices"), sliceID)["revision"]); ok {
					revision = &n
				}
				return SliceView{Progress: progress, Revision: revision, Saved: status == "approved_for_engineering"}
			},
			EffectiveOrder: func(project, epicID string, local map[string]jsontext.Value) []string {
				ledger, _ := readObj(filepath.Join(project, ".factory/studio/issues.json"))
				return strs(child(child(ledger, "order"), epicID)["slices"])
			},
			PlaceOrder: func(project string, orders map[string][]string, before map[string][]string) (int, int, error) {
				if s.orderErr != nil {
					return 0, 0, s.orderErr
				}
				path := filepath.Join(project, ".factory/studio/issues.json")
				ledger, ok := readObj(path)
				if !ok {
					ledger = obj{"schema_version": 1, "slices": obj{}, "epics": obj{}}
				}
				order := child(ledger, "order")
				if order == nil {
					order = obj{}
					ledger["order"] = order
				}
				there, placed := 0, 0
				for epic, slices := range orders {
					if have := strs(child(order, epic)["slices"]); len(have) > 0 {
						there++
						continue
					}
					items := []any{}
					for _, id := range slices {
						items = append(items, id)
					}
					order[epic] = obj{"slices": items}
					placed++
				}
				return there, placed, writeWhole(path, canonical(ledger))
			},
			HandedOver: func(project string) []string { return nil },
			Numbers:    func(c *cli.Call) GitHubNumbers { return s.numbers },
			SharedSliceIDs: func(c *cli.Call) ([]int, []string, bool) {
				return nil, nil, false
			},
			Project: func(c *cli.Call) GitHubProjects { return s.projects },
			Shipped: func(c *cli.Call) ([]string, []string, bool) { return []string{}, []string{}, true },
			Read:    func(c *cli.Call) GitHubRead { return s.read },
			Complete: func(c *cli.Call, in Completion) (Completed, error) {
				if s.complete != nil {
					return s.complete(in), nil
				}
				return Completed{Files: map[string][]byte{}, Epics: map[string]obj{}, Slices: map[string]obj{}, Numbers: map[string]int{},
					SliceFacts: map[string]SliceFact{}}, nil
			},
		},
		Ready: ReadyNeeds{
			PrinciplesUnpublished: func(c *cli.Call) bool { return false },
			NeedsUnpublished:      func(c *cli.Call) bool { return false },
			PublishPrinciples:     func(c *cli.Call) error { return nil },
			PublishNeeds:          func(c *cli.Call) error { return nil },
			MarkReady: func(c *cli.Call, sliceID string) (MarkedReady, error) {
				if why, ok := s.refuse[sliceID]; ok {
					return MarkedReady{}, refuse(why)
				}
				path := filepath.Join(s.project, ".factory/studio/draft/product/slices", sliceID+".json")
				o, _ := readObj(path)
				o["status"] = "approved_for_engineering"
				s.marked = append(s.marked, sliceID)
				folder := "product/ready/" + sliceID
				return MarkedReady{Ready: true, Folder: &folder, Note: sliceID + " is ready."}, writeWhole(path, canonical(o))
			},
		},
	}
}

// structural is a small part of product.validate_workspace: every slice's epic and dependencies are known, and a
// slice names a spec that is there.
func (s *standIn) structural(draft string) []string {
	var errs []string
	epics := map[string]bool{}
	for _, path := range listFiles(filepath.Join(draft, "product/epics"), func(n string) bool { return strings.HasSuffix(n, ".json") }) {
		epics[strings.TrimSuffix(filepath.Base(path), ".json")] = true
	}
	slices := map[string]obj{}
	for _, path := range listFiles(filepath.Join(draft, "product/slices"), func(n string) bool { return strings.HasSuffix(n, ".json") }) {
		o, _ := readObj(path)
		slices[strings.TrimSuffix(filepath.Base(path), ".json")] = o
	}
	if (len(epics) > 0 || len(slices) > 0) && !isFile(filepath.Join(draft, "product/project.json")) {
		errs = append(errs, "product/project.json: the project is missing")
	}
	for _, id := range keys(slices) {
		o := slices[id]
		if !epics[str(o, "epic_id")] {
			errs = append(errs, "product/slices/"+id+".json: epic_id is unknown")
		}
		for _, d := range strs(o["dependencies"]) {
			if slices[d] == nil {
				errs = append(errs, "product/slices/"+id+".json: unknown dependency '"+d+"'")
			}
		}
		if path := str(o, "spec_path"); path != "" && !isFile(filepath.Join(draft, path)) {
			errs = append(errs, "product/slices/"+id+".json: spec_path names no spec")
		}
	}
	sort.Strings(errs)
	return errs
}

func (s *standIn) ledger(project string) (Ledger, error) {
	l := Ledger{Slices: map[string]LedgerSlice{}, Epics: map[string]int{}, SeenSlices: map[string]int{}}
	o, ok := readObj(filepath.Join(project, ".factory/studio/issues.json"))
	if !ok {
		return l, nil
	}
	l.Repository = str(o, "repository")
	for id, entry := range child(o, "slices") {
		e, _ := entry.(map[string]any)
		n, _ := whole(e["number"])
		l.Slices[id] = LedgerSlice{Number: n, SpecSHA256: str(e, "spec_sha256"), WhySHA256: str(e, "why_sha256"), MocksSHA256: str(e, "mocks_sha256")}
	}
	return l, nil
}

// ---- building a project's draft workspace for the tests, in 0.38.1's files ----

type draft struct {
	p *testkit.Project
}

func (d draft) write(rel, text string) { d.p.Write(".factory/studio/draft/"+rel, text) }

func (d draft) record(rel string, o obj) { d.write(rel, string(canonical(o))) }

func (d draft) project(id, name string) {
	d.record("product/project.json", obj{"schema_version": 1, "project_id": id, "name": name, "revision": 1, "status": "draft",
		"vision": "Members borrow what they need.", "outcomes": []any{"Members can borrow books"}})
}

func (d draft) epic(projectID, id, title string) {
	d.record("product/epics/"+id+".json", obj{"schema_version": 1, "epic_id": id, "project_id": projectID, "revision": 1, "title": title,
		"status": "open", "acceptance_criteria": []any{"It works"}})
}

func (d draft) slice(projectID, id, epic, title, status string, depends ...string) {
	deps := []any{}
	for _, dep := range depends {
		deps = append(deps, dep)
	}
	d.record("product/slices/"+id+".json", obj{"schema_version": 1, "slice_id": id, "project_id": projectID, "epic_id": epic, "revision": 1,
		"title": title, "status": status, "dependencies": deps, "open_questions": []any{}, "spec_path": "specs/slices/" + id + "-invite-teammate.md",
		"spec_sha256": nil})
	d.write("specs/slices/"+id+"-invite-teammate.md", "# "+id+": "+title+"\n\n## Summary\n\nA member invites a teammate.\n")
	d.write("product/intents/"+id+".md", "# Intent: "+title+"\n\n- **Slice:** "+id+"\n")
}

func noLeftovers(t *testing.T, dir string) {
	t.Helper()
	if entries, _ := os.ReadDir(dir); len(entries) > 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("%s holds %v", dir, names)
	}
}
