package studio

import (
	"archive/zip"
	"bytes"
	"encoding/json/v2"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"mach/internal/store"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/projects"
	"mach/internal/studio/projects/archive"
	"mach/internal/studio/shape"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/replaced"
	"mach/internal/studio/shape/requests"
	"mach/internal/studio/shape/tracker"
	"mach/internal/studio/studiotest"
)

// A record kind of the product memory: the files it is (a pattern on the path inside the memory, or inside an export
// archive), the Go type that owns it, and how the owner reads and writes it. A kind with no Go type has no roundTrip
// and says why.
type recordKind struct {
	name      string
	pattern   *regexp.Regexp
	owner     string
	roundTrip func(t *testing.T, data []byte) []byte
	noType    string
}

// typed is the round trip of a record its owner reads with store.Read and writes with store.Write.
func typed[T any](check ...func(*T) []string) func(*testing.T, []byte) []byte {
	return func(t *testing.T, data []byte) []byte {
		t.Helper()
		v := new(T)
		if err := store.Unmarshal(data, v); err != nil {
			t.Errorf("reading: %v", err)
			return nil
		}
		for _, c := range check {
			if problems := c(v); len(problems) > 0 {
				t.Errorf("not in the form its owner writes: %v", problems)
			}
		}
		out, err := store.Marshal(v)
		if err != nil {
			t.Errorf("writing: %v", err)
		}
		return out
	}
}

// inHome is the round trip of a record whose owner reads and writes it in a studio home folder of its own (it cleans
// what it reads, so what it drops counts as lost).
func inHome(name string, read func(t *testing.T, project string) func() error) func(*testing.T, []byte) []byte {
	return func(t *testing.T, data []byte) []byte {
		t.Helper()
		project := t.TempDir()
		path := filepath.Join(project, ".factory", "studio", name)
		if err := store.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		save := read(t, project)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := save(); err != nil {
			t.Errorf("writing: %v", err)
		}
		out, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("not written: %v", err)
		}
		return out
	}
}

func kinds() []recordKind {
	id := func(prefix string) string { return prefix + `-[0-9]+` }
	tail := func(p string) *regexp.Regexp { return regexp.MustCompile(`(^|/)` + p + `$`) }
	return []recordKind{
		// The product records, wherever they are: the draft workspace, an import's staged files, a kept version, an
		// export archive's workspace/.
		{name: "project", pattern: tail(`product/project\.json`), owner: "product.Project", roundTrip: typed[product.Project]()},
		{name: "epic", pattern: tail(`product/epics/` + id("EPIC") + `\.json`), owner: "product.Epic", roundTrip: typed[product.Epic]()},
		{name: "slice", pattern: regexp.MustCompile(`(^|/)(product/slices/|replaced/[^/]+/)` + id("SLICE") + `\.json$`), owner: "product.Slice",
			roundTrip: typed[product.Slice]()},
		{name: "principles", pattern: tail(`product/principles\.json`), owner: "product.Principles", roundTrip: typed[product.Principles]()},
		{name: "needs", pattern: tail(`product/needs\.json`), owner: "product.Needs", roundTrip: typed[product.Needs]()},
		{name: "session", pattern: tail(`\.factory/studio/session\.json`), owner: "product.Session", roundTrip: typed[product.Session]()},
		{name: "hand-off ledger", pattern: tail(`\.factory/studio/issues\.json`), owner: "handoff.Ledger (LoadLedger, Save)",
			roundTrip: inHome("issues.json", func(t *testing.T, project string) func() error {
				home := filepath.Join(project, ".factory", "studio")
				l := handoff.LoadLedger(home)
				return func() error { return l.Save(home) }
			})},
		{name: "idea", pattern: tail(`product/ideas/` + id("IDEA") + `\.json`), owner: "shape.Idea",
			roundTrip: typed[shape.Idea](func(i *shape.Idea) []string { return i.Problems() })},
		{name: "idea lookups", pattern: tail(`product/ideas/` + id("IDEA") + `\.lookups\.json`), owner: "shape.Lookups", roundTrip: typed[shape.Lookups]()},
		{name: "idea map", pattern: tail(`product/ideas/` + id("IDEA") + `\.map\.json`),
			noType: "Shape's idea map/settle/apply (0.38.1 shape_route.py) are not written in Go yet; nothing reads or writes the map"},
		{name: "idea ledger", pattern: tail(`\.factory/studio/ideas\.json`), owner: "shape.IdeaLedger", roundTrip: typed[shape.IdeaLedger]()},
		{name: "request cache", pattern: tail(`\.factory/studio/requests\.json`), owner: "requests.Cache (Requests.Load, Save)",
			roundTrip: inHome("requests.json", func(t *testing.T, project string) func() error {
				r, err := requests.New(project, tracker.NewFake("acme/team-space", "ada-pm"), nil)
				if err != nil {
					t.Fatal(err)
				}
				c := r.Load()
				return func() error { return r.Save(c) }
			})},
		{name: "shipped checks", pattern: tail(`\.factory/studio/shipped\.json`),
			noType: "brief/check.go recordShipped and shippedChecked declare its shape inside the functions; no type outside them"},
		{name: "PRD", pattern: tail(`product/prds/` + id("PRD") + `/prd\.json`), owner: "brief.Document", roundTrip: typed[brief.Document]()},
		{name: "PRD map", pattern: tail(`product/prds/` + id("PRD") + `/map\.json`), owner: "brief.PRDMap", roundTrip: typed[brief.PRDMap]()},
		{name: "PRD answers", pattern: tail(`product/prds/` + id("PRD") + `/answers/[^/]+\.json`), owner: "brief.PRDAnswers", roundTrip: typed[brief.PRDAnswers]()},
		{name: "design", pattern: tail(`product/designs/` + id("DES") + `/import\.json`), owner: "brief.Document", roundTrip: typed[brief.Document]()},
		{name: "design map", pattern: tail(`product/designs/` + id("DES") + `/map\.json`), owner: "brief.DesignMap", roundTrip: typed[brief.DesignMap]()},
		{name: "published design", pattern: tail(`product/ready/DESIGN/` + id("DES") + `/design\.json`),
			noType: "brief/design.go publishedRecord builds it from types declared inside the function; written only, never read"},
		{name: "idea in the ready folder", pattern: tail(`product/ready/IDEAS/` + id("IDEA") + `/idea\.json`), owner: "shape.IdeaFolder",
			roundTrip: typed[shape.IdeaFolder]()},
		{name: "slice in the ready folder", pattern: tail(`product/ready/` + id("SLICE") + `/slice\.json`), owner: "handoff.FolderSlice",
			roundTrip: typed[handoff.FolderSlice]()},
		{name: "published set in the ready folder", pattern: tail(`product/ready/(PRINCIPLES/principles|NEEDS/needs)\.json`),
			noType: "handoff/sets.go setFile writes it from a map; no type reads it"},
		{name: "kept published set", pattern: tail(`replaced/(principles|needs)-[^/]+/(principles|needs)\.json`),
			noType: "handoff/sets.go setFile writes it from a map (with issue and published_by); replaced reads it only as text"},
		{name: "kept version", pattern: tail(`\.factory/studio/replaced/[^/]+/kept\.json`), owner: "replaced.Record", roundTrip: typed[replaced.Record]()},
		{name: "import record", pattern: tail(`\.factory/studio/imports/[0-9a-f]{16}(\.set-aside-[0-9]{8}T[0-9]{6}Z)?\.json`), owner: "projects.ImportRecord",
			roundTrip: typed[projects.ImportRecord]()},
		{name: "import plan", pattern: tail(`\.factory/studio/imports/[0-9a-f]{16}\.plan\.json`), owner: "projects.PlanRecord", roundTrip: typed[projects.PlanRecord]()},
		{name: "import's placed log", pattern: tail(`\.factory/studio/imports/[0-9a-f]{16}\.placed`),
			noType: "JSON lines read by a struct declared inside projects/records.go placedSoFar"},
		// An export archive's own records.
		{name: "archive manifest", pattern: regexp.MustCompile(`^mach-project\.json$`), owner: "archive.Manifest", roundTrip: typed[archive.Manifest]()},
		{name: "archive facts", pattern: regexp.MustCompile(`^facts\.json$`), owner: "projects.Facts", roundTrip: typed[projects.Facts]()},
		// The test data's own: the stand-in GitHub.
		{name: "stand-in GitHub", pattern: regexp.MustCompile(`^github\.json$`), owner: "tracker.StandIn (test data, not a record)",
			roundTrip: func(t *testing.T, data []byte) []byte {
				t.Helper()
				if _, err := tracker.LoadStandIn(data); err != nil {
					t.Error(err)
				}
				return nil
			}},
	}
}

// Files that are not JSON records: texts and pictures, kept as they are.
var notRecords = regexp.MustCompile(`\.(md|png|jpg|csv|txt)$|^README\.md$`)

// TestProductMemoriesRoundTrip reads every record of every product memory 0.38.1 wrote with the Go type that owns it,
// writes it back with its owner's writer, and finds nothing lost: the JSON values are the same (key order and spacing
// aside). Records inside an export archive are read the same way.
func TestProductMemoriesRoundTrip(t *testing.T) {
	names := studiotest.Names()
	if len(names) == 0 {
		t.Fatal("no product memories found in " + studiotest.Root())
	}
	all := kinds()
	seen := map[string]int{}
	for _, name := range names {
		root := studiotest.Dir(name)
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.HasSuffix(rel, ".zip") {
				for member, body := range zipMembers(t, path) {
					check(t, all, seen, name+"/"+rel+"!"+member, member, body)
				}
				return nil
			}
			check(t, all, seen, name+"/"+rel, rel, data)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range all {
		switch {
		case seen[k.name] == 0:
			t.Errorf("no memory holds a %s record; the memories should hold every kind", k.name)
		case k.roundTrip == nil:
			t.Logf("%s (%d files): no Go type: %s", k.name, seen[k.name], k.noType)
		default:
			t.Logf("%s (%d files): %s", k.name, seen[k.name], k.owner)
		}
	}
}

func check(t *testing.T, all []recordKind, seen map[string]int, label, rel string, data []byte) {
	t.Helper()
	if notRecords.MatchString(rel) {
		return
	}
	var matched []recordKind
	for _, k := range all {
		if k.pattern.MatchString(rel) {
			matched = append(matched, k)
		}
	}
	if len(matched) != 1 {
		t.Errorf("%s: %d record kinds match it; every file of a memory is one kind", label, len(matched))
		return
	}
	k := matched[0]
	seen[k.name]++
	if k.roundTrip == nil {
		return
	}
	t.Run(label, func(t *testing.T) {
		out := k.roundTrip(t, data)
		if out == nil || t.Failed() {
			return
		}
		var lost []string
		for _, c := range differences(t, data, out) {
			if why := tolerated(k, c); why != "" {
				t.Logf("%s: %s (%s)", label, c, why)
				continue
			}
			lost = append(lost, c.String())
		}
		if len(lost) > 0 {
			t.Errorf("%s (%s) changed on a read and a write:\n  %s", label, k.owner, strings.Join(lost, "\n  "))
		}
	})
}

// tolerated says why a change on the round trip is not a loss, or "" when it is one. Each reason is a finding of the
// round trip, reported; none changes what a reader of the record finds.
func tolerated(k recordKind, c change) string {
	switch {
	case c.what == "lost" && c.before == nil:
		// 0.38.1 wrote the key as null; the owner's pointer field is omitempty, so a nil is written as no key. Every
		// reader treats a missing key and null alike.
		return "null written as no key"
	case c.what == "added" && empty(c.after):
		// 0.38.1 left the key out of this record (a seen slice read before its comments were, or one a test of 0.38.1
		// wrote by hand); the owner writes its zero value.
		return "zero value written where 0.38.1 had no key"
	case k.name == "request cache" && strings.HasSuffix(c.path, ".decision.reason") && c.before == nil && c.after == "":
		// rules.RequestDecision.Reason is a string (internal/issues/rules, not Product Studio's to change): a null reason
		// is written as "". The cache's readers take both as no reason.
		return `null reason written as "" by rules.RequestDecision`
	}
	return ""
}

// empty reports whether a JSON value is null, false, 0, "", or an object holding only such values.
func empty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case bool:
		return !v
	case float64:
		return v == 0
	case string:
		return v == ""
	case map[string]any:
		for _, x := range v {
			if !empty(x) {
				return false
			}
		}
		return true
	}
	return false
}

func zipMembers(t *testing.T, path string) map[string][]byte {
	t.Helper()
	// The owner's reader first: the archive is one 0.38.1 wrote, so it passes every check.
	if _, _, _, err := archive.Default().Read(path); err != nil {
		t.Errorf("%s: the archive reader refuses it: %v", path, err)
	}
	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	out := map[string][]byte{}
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = data
	}
	return out
}

// A change is one place two JSON texts differ: a key lost or added, or a value changed.
type change struct {
	path, what    string
	before, after any
}

func (c change) String() string {
	switch c.what {
	case "lost":
		return fmt.Sprintf("%s lost (was %s)", c.path, short(c.before))
	case "added":
		return fmt.Sprintf("%s added (%s)", c.path, short(c.after))
	}
	return fmt.Sprintf("%s was %s, written %s", c.path, short(c.before), short(c.after))
}

// differences lists where two JSON texts hold different values, by path.
func differences(t *testing.T, before, after []byte) []change {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(before, &a); err != nil {
		t.Fatalf("the memory's file is not JSON: %v", err)
	}
	if err := json.Unmarshal(bytes.TrimSpace(after), &b); err != nil {
		t.Fatalf("what was written is not JSON: %v", err)
	}
	var out []change
	diff("$", a, b, &out)
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

func diff(path string, a, b any, out *[]change) {
	if reflect.DeepEqual(a, b) {
		return
	}
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		keys := map[string]bool{}
		for k := range am {
			keys[k] = true
		}
		for k := range bm {
			keys[k] = true
		}
		for _, k := range slices.Sorted(maps.Keys(keys)) {
			av, ain := am[k]
			bv, bin := bm[k]
			switch {
			case ain && !bin:
				*out = append(*out, change{path: path + "." + k, what: "lost", before: av})
			case !ain && bin:
				*out = append(*out, change{path: path + "." + k, what: "added", after: bv})
			default:
				diff(path+"."+k, av, bv, out)
			}
		}
		return
	}
	al, aok := a.([]any)
	bl, bok := b.([]any)
	if aok && bok && len(al) == len(bl) {
		for i := range al {
			diff(fmt.Sprintf("%s[%d]", path, i), al[i], bl[i], out)
		}
		return
	}
	*out = append(*out, change{path: path, what: "changed", before: a, after: b})
}

func short(v any) string {
	data, _ := json.Marshal(v)
	if len(data) > 80 {
		return string(data[:77]) + "..."
	}
	return string(data)
}
