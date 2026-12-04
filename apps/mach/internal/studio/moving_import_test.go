package studio

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mach/internal/studio/projects"
	"mach/internal/studio/projects/archive"
	"mach/internal/studio/shape/tracker"
	"mach/internal/studio/studiotest"
	"mach/internal/testkit"
)

// Bringing in archives `mach` exported from real 0.38.1 product memories: every reader of Product Studio reads what
// came, a record a reader could not read is refused before anything is placed, and links to what did not come are
// kept (a new project) or taken out (joining), each listed. (tests/test_project_import.py ReadersTest, LinksTest)

// exportedMemory is the archive `project export` makes of the named 0.38.1 memory, on that memory's own GitHub.
func exportedMemory(t *testing.T, name string) (string, map[string][]byte) {
	t.Helper()
	src := studioWith(t, studiotest.GitHub(t, name))
	studiotest.Memory(src, name)
	out, members := exported(t, src)
	return out.File, members
}

func membersOf(t *testing.T, file string) map[string][]byte {
	t.Helper()
	_, members, _, err := archive.Default().Read(file)
	if err != nil {
		t.Fatal(err)
	}
	return members
}

// rewritten is a copy of the archive at file with its members changed by change, written as export writes an
// archive (a manifest that matches), so only the records themselves are in question.
func rewritten(t *testing.T, file string, change func(members map[string][]byte)) string {
	t.Helper()
	manifest, members, _, err := archive.Default().Read(file)
	if err != nil {
		t.Fatal(err)
	}
	delete(members, archive.ManifestName)
	change(members)
	target := filepath.Join(t.TempDir(), filepath.Base(file))
	meta := archive.Meta{MachVersion: manifest.MachVersion, ExportedAt: manifest.ExportedAt, ProjectID: manifest.ProjectID, Counts: manifest.Counts}
	if _, err := archive.Default().Write(target, members, meta); err != nil {
		t.Fatal(err)
	}
	return target
}

// editRecord changes one JSON member of an archive.
func editRecord(t *testing.T, members map[string][]byte, name string, update func(obj)) {
	t.Helper()
	var o obj
	if err := json.Unmarshal(members[name], &o); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	update(o)
	data, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	members[name] = data
}

var memberID = regexp.MustCompile(`^workspace/(?:product/(?:slices|ideas|prds|designs)/|specs/slices/)((?:SLICE|IDEA)-[0-9]{3,}|PRD-[0-9]{2,}|DES-[0-9]{2,})`)

// idsIn are the slices, ideas, PRDs and designs an archive holds, by kind.
func idsIn(members map[string][]byte) map[string][]string {
	found := map[string][]string{}
	for name := range members {
		if m := memberID.FindStringSubmatch(name); m != nil {
			kind, _, _ := strings.Cut(m[1], "-")
			if !slices.Contains(found[kind], m[1]) {
				found[kind] = append(found[kind], m[1])
			}
		}
	}
	for _, ids := range found {
		slices.Sort(ids)
	}
	return found
}

// readEverything runs every reader of Product Studio on what came (each ID as it is here: moved), as 0.38.1's
// ReadersTest did: each answers (exit 0), except `slice check`, which may refuse but never fails.
func readEverything(t *testing.T, p *testkit.Project, members map[string][]byte, moved map[string]string) {
	t.Helper()
	here := func(id string) string {
		if to, ok := moved[id]; ok {
			return to
		}
		return id
	}
	reads := [][]string{{"status"}, {"validate"}, {"idea", "list"}, {"prd", "list"}, {"design", "list"}, {"need", "list"}, {"principle", "list"}}
	ids := idsIn(members)
	for _, id := range ids["IDEA"] {
		reads = append(reads, []string{"idea", "show", here(id)}, []string{"idea", "chain", here(id)})
		if _, mapped := members["workspace/product/ideas/"+id+".map.json"]; mapped {
			reads = append(reads, []string{"idea", "map-status", here(id)})
		}
	}
	for _, id := range ids["PRD"] {
		reads = append(reads, []string{"prd", "show", here(id)}, []string{"prd", "status", here(id)})
	}
	for _, id := range ids["DES"] {
		reads = append(reads, []string{"design", "show", here(id)})
	}
	for _, id := range ids["SLICE"] {
		reads = append(reads, []string{"slice", "show", here(id)})
	}
	for _, argv := range reads {
		if r := p.Mach(append([]string{"studio"}, argv...)...); r.Code != 0 {
			t.Errorf("studio %s: exit %d: %s", strings.Join(argv, " "), r.Code, r.Stdout)
		}
	}
	for _, id := range ids["SLICE"] {
		if r := p.Mach("studio", "slice", "check", here(id)); r.Code != 0 && r.Code != 1 {
			t.Errorf("slice check %s: exit %d: %s", here(id), r.Code, r.Stdout)
		}
	}
}

func movedIDs(in *projects.Imported) map[string]string {
	moved := map[string]string{}
	for _, pairs := range in.Map {
		for _, pair := range pairs {
			moved[pair[0]] = pair[1]
		}
	}
	return moved
}

// ownProject is a project of its own, defined here: one epic and two draft slices.
func ownProject(t *testing.T, p *testkit.Project) {
	t.Helper()
	ok(t, p, "project", "init", "--name", "Workbench", "--vision", "Benches.", "--outcome", "People find a bench.")
	ok(t, p, "epic", "add", "--title", "Rooms", "--criterion", "A room has benches.")
	ok(t, p, "slice", "new", "--epic", "EPIC-001", "--title", "Add a room")
	ok(t, p, "slice", "new", "--epic", "EPIC-001", "--title", "Move a bench")
}

// Real 0.38.1 memories (a PRD and an idea, Shape's board, technical needs, principles, design mocks), exported here
// and brought into another repository, as a new project and joining one there: every reader reads what came, and the
// record names the archive's bytes. (ReadersTest)
//
// Two memories 0.38.1 itself would not move are left out, and are refused here as 0.38.1 refuses them (checked with
// 0.38.1 on the same memories): `design`, whose design no longer matches its import, is not exported; `small`, whose
// SLICE-003 changes SLICE-001/FR-02 of a slice that is not in the archive, is not brought in.
func TestEveryReaderReadsWhatAnImportBroughtIn(t *testing.T) {
	t.Parallel()
	t.Run("what 0.38.1 would not move", func(t *testing.T) {
		t.Parallel()
		src := studioWith(t, studiotest.GitHub(t, "design"))
		studiotest.Memory(src, "design")
		if message, _ := src.Mach("studio", "project", "export").Refused(projects.Refused); !strings.Contains(message, "The copy of DES-01 in the workspace no longer matches what was imported") {
			t.Fatalf("design: %q", message)
		}
		small, _ := exportedMemory(t, "small")
		p := studioWith(t, tracker.NewFake("", "pm"))
		if message, _ := p.Mach("studio", "project", "import", small).Refused(projects.Refused); !strings.Contains(message, "SLICE-003 is a small change to SLICE-001/FR-02, and SLICE-001 did not come with the project") {
			t.Fatalf("small: %q", message)
		}
	})
	for _, name := range []string{"start", "prd", "ideas", "needs", "principles", "mocks"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file, members := exportedMemory(t, name)
			sum := archive.SHA256(mustRead(t, file))

			fresh := studioWith(t, tracker.NewFake("", "pm"))
			var in projects.Imported
			fresh.Mach("studio", "project", "import", file).OK().Into(&in)
			if !in.Imported || in.Mode != "new" || in.Archive.SHA256 != sum || !fresh.Exists(".factory/studio/imports/"+sum[:16]+".json") {
				t.Fatalf("imported: %+v", in)
			}
			readEverything(t, fresh, members, nil)

			joining := studioWith(t, tracker.NewFake("", "pm"))
			ownProject(t, joining)
			var joined projects.Imported
			joining.Mach("studio", "project", "import", file).OK().Into(&joined)
			if joined.Mode != "join" {
				t.Fatalf("joined: %+v", joined)
			}
			readEverything(t, joining, members, movedIDs(&joined))
			if r := joining.Mach("studio", "validate"); !strings.Contains(r.Stdout, `"valid": true`) {
				t.Fatalf("not valid after joining: %s", r.Stdout)
			}
		})
	}
}

// A record a reader of Product Studio could not read is refused, with a sentence naming it, before anything is
// placed. (ReadersTest)
func TestARecordNoReaderCouldReadIsRefusedBeforeAnythingIsPlaced(t *testing.T) {
	t.Parallel()
	start, _ := exportedMemory(t, "start")
	ideas, _ := exportedMemory(t, "ideas")
	needs, _ := exportedMemory(t, "needs")
	principles, _ := exportedMemory(t, "principles")
	deep := strings.Repeat(`{"a":`, 900) + "1" + strings.Repeat("}", 900)
	for _, c := range []struct {
		name, file, member string
		update             func(obj)
		raw                []byte
		words              string
	}{
		{"an idea", start, "workspace/product/ideas/IDEA-001.json", func(r obj) { r["made"] = obj{"epics": "EPIC-002", "slices": []any{}} },
			nil, "holds an idea that is not in the form Product Studio writes (IDEA-001: "},
		{"a PRD map", start, "workspace/product/prds/PRD-01/map.json", func(r obj) { delete(r["slices"].([]any)[0].(obj), "cites") },
			nil, "(PRD-01: a slice of its map does not cite the lines it rests on)"},
		{"a need", needs, "workspace/product/needs.json", func(r obj) { delete(r["needs"].([]any)[0].(obj), "statement") },
			nil, "holds the technical needs that is not in the form"},
		{"a principle", principles, "workspace/product/principles.json", func(r obj) { r["principles"].([]any)[0].(obj)["id"] = "PP-1" },
			nil, "holds the principles that is not in the form"},
		{"a slice", start, "workspace/product/slices/SLICE-005.json", func(r obj) { r["serves"] = obj{"idea": "IDEA-001"} },
			nil, "holds a slice that is not in the form"},
		{"an epic", start, "workspace/product/epics/EPIC-001.json", func(r obj) { r["acceptance_criteria"] = "SLICE-005 works" },
			nil, "holds an epic that is not in the form"},
		{"a deeply nested value", ideas, "workspace/product/ideas/IDEA-002.lookups.json", nil,
			[]byte(`{"principles": [{"id": "PP-01", "note": ` + deep + `}]}`), "it is nested more deeply than any record Product Studio writes"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			odd := rewritten(t, c.file, func(members map[string][]byte) {
				if _, has := members[c.member]; !has {
					t.Fatalf("the archive has no %s", c.member)
				}
				if c.raw != nil {
					members[c.member] = c.raw
					return
				}
				editRecord(t, members, c.member, c.update)
			})
			p := studioWith(t, tracker.NewFake("", "pm"))
			message, _ := p.Mach("studio", "project", "import", odd).Refused(projects.Refused)
			if !strings.Contains(message, c.words) || !strings.HasSuffix(message, "Nothing was changed.") {
				t.Fatalf("refused with %q", message)
			}
			if p.Exists(".factory/studio/draft/product") {
				t.Fatal("something was placed")
			}
		})
	}
}

// Links to IDs that are not in the archive (an export made with --only-mine, an item deleted where it was made): a
// new project keeps them as written and lists each; joining takes them out of the records and lists each; a link a
// record cannot do without refuses; IDs inside emphasis and joined words are rewritten, and one with more letters
// after it is left for a person to check. (LinksTest)
func TestLinksToWhatDidNotComeWithTheProject(t *testing.T) {
	t.Parallel()
	file, members := exportedMemory(t, "start")
	ids := idsIn(members)
	first := ids["SLICE"][0]
	var spec string
	for name := range members {
		if strings.HasPrefix(name, "workspace/specs/slices/") {
			spec = name
		}
	}
	dangling := rewritten(t, file, func(m map[string][]byte) {
		editRecord(t, m, "workspace/product/slices/"+first+".json", func(r obj) { r["serves"] = obj{"idea": "IDEA-009", "outcomes": []any{"O-1"}} })
		editRecord(t, m, "workspace/product/epics/EPIC-001.json", func(r obj) { r["serves"] = obj{"idea": "IDEA-009", "outcomes": []any{"O-1"}} })
		editRecord(t, m, "workspace/product/prds/PRD-01/map.json", func(r obj) {
			r["applied"].(obj)["slices"].(obj)["M9"] = "SLICE-099"
		})
		if spec != "" {
			m[spec] = append(m[spec], []byte("\nSee SLICE-099 for the rest.\n")...)
		}
	})

	t.Run("a new project keeps them and lists them", func(t *testing.T) {
		t.Parallel()
		p := studioWith(t, tracker.NewFake("", "pm"))
		var in projects.Imported
		p.Mach("studio", "project", "import", dangling).OK().Into(&in)
		if in.Renumbered || len(in.LinksDropped) != 0 {
			t.Fatalf("imported: renumbered %v, dropped %+v", in.Renumbered, in.LinksDropped)
		}
		if at(workOrderObj(t, p, first), "serves", "idea") != "IDEA-009" {
			t.Fatal("the link was not kept as written")
		}
		listed := map[string]bool{}
		for _, row := range in.NotInArchive {
			listed[row.Field+" "+row.ID] = true
		}
		for _, want := range []string{"serves.idea IDEA-009", "applied.slices.M9 SLICE-099"} {
			if !listed[want] {
				t.Errorf("%q not listed: %+v", want, in.NotInArchive)
			}
		}
		if spec != "" {
			i := slices.IndexFunc(in.NotInArchive, func(n projects.Note) bool { return n.ID == "SLICE-099" && n.Field == "" })
			if i < 0 || in.NotInArchive[i].Here != "SLICE-099 is not used in this repository" {
				t.Errorf("the spec's SLICE-099: %+v", in.NotInArchive)
			}
		}
		ok(t, p, "validate")
	})

	t.Run("joining takes them out and lists each", func(t *testing.T) {
		t.Parallel()
		p := studioWith(t, tracker.NewFake("", "pm"))
		ownProject(t, p)
		var in projects.Imported
		p.Mach("studio", "project", "import", dangling).OK().Into(&in)
		moved := movedIDs(&in)
		if _, serves := workOrderObj(t, p, moved[first])["serves"]; serves {
			t.Fatal("the slice still serves an idea that did not come")
		}
		dropped := map[string]bool{}
		for _, row := range in.LinksDropped {
			dropped[row.Field+" "+row.ID+" "+row.How] = true
		}
		for _, want := range []string{"serves IDEA-009 cleared", "applied.slices SLICE-099 dropped"} {
			if !dropped[want] {
				t.Errorf("%q not dropped: %+v", want, in.LinksDropped)
			}
		}
		if !slices.ContainsFunc(in.After, func(line string) bool {
			return strings.Contains(line, "links to things that did not come with the project")
		}) {
			t.Errorf("after: %q", in.After)
		}
		if r := p.Mach("studio", "validate"); !strings.Contains(r.Stdout, `"valid": true`) {
			t.Fatalf("not valid: %s", r.Stdout)
		}
	})

	t.Run("a link a record cannot do without refuses", func(t *testing.T) {
		t.Parallel()
		odd := rewritten(t, file, func(m map[string][]byte) {
			editRecord(t, m, "workspace/product/slices/"+first+".json", func(r obj) {
				r["kind"] = "small"
				r["small"] = obj{"change": "fix", "shipped_rule": "SLICE-099/FR-02"}
			})
		})
		for _, own := range []bool{false, true} {
			p := studioWith(t, tracker.NewFake("", "pm"))
			if own {
				ownProject(t, p)
			}
			message, _ := p.Mach("studio", "project", "import", odd).Refused(projects.Refused)
			if !strings.Contains(message, first+" is a small change to SLICE-099/FR-02, and SLICE-099 did not come with the project") {
				t.Fatalf("refused with %q", message)
			}
		}
	})

	t.Run("emphasis and joined words around an ID", func(t *testing.T) {
		t.Parallel()
		withWords := rewritten(t, file, func(m map[string][]byte) {
			// The memory's slices have no why yet: this one is written as the interview writes one.
			m["workspace/product/intents/"+first+".md"] = []byte(why(first, "Invite a teammate") +
				"\nThis waits for _" + first + "_ and __EPIC-001__, see " + first + "_notes and " + first + "a.\n")
		})
		p := studioWith(t, tracker.NewFake("", "pm"))
		ownProject(t, p)
		var in projects.Imported
		p.Mach("studio", "project", "import", withWords).OK().Into(&in)
		moved := movedIDs(&in)
		lines := strings.Split(strings.TrimSpace(p.Read(".factory/studio/draft/product/intents/"+moved[first]+".md")), "\n")
		want := "This waits for _" + moved[first] + "_ and __" + moved["EPIC-001"] + "__, see " + moved[first] + "_notes and " + first + "a."
		if lines[len(lines)-1] != want {
			t.Fatalf("last line %q, want %q", lines[len(lines)-1], want)
		}
		if !slices.ContainsFunc(in.CheckByHand, func(n projects.Note) bool {
			return n.ID == first && strings.HasPrefix(n.Why, first+" with more letters or digits after it; left as written")
		}) {
			t.Fatalf("check by hand: %+v", in.CheckByHand)
		}
	})
}

func workOrderObj(t *testing.T, p *testkit.Project, id string) obj {
	t.Helper()
	var o obj
	if err := json.Unmarshal([]byte(p.Read(".factory/studio/draft/product/slices/"+id+".json")), &o); err != nil {
		t.Fatal(err)
	}
	return o
}

func mustRead(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
