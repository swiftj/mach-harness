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
// archive), the Go type that owns it, and how the owner reads and writes it. A log of JSON lines (lines) is read and
// written back a line at a time.
type recordKind struct {
	name      string
	pattern   *regexp.Regexp
	owner     string
	roundTrip func(t *testing.T, data []byte) []byte
	lines     bool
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
		{name: "idea map", pattern: tail(`product/ideas/` + id("IDEA") + `\.map\.json`), owner: "shape.IdeaMap", roundTrip: typed[shape.IdeaMap]()},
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
		{name: "shipped checks", pattern: tail(`\.factory/studio/shipped\.json`), owner: "brief.ShippedChecks", roundTrip: typed[brief.ShippedChecks]()},
		{name: "PRD", pattern: tail(`product/prds/` + id("PRD") + `/prd\.json`), owner: "brief.Document", roundTrip: typed[brief.Document]()},
		{name: "PRD map", pattern: tail(`product/prds/` + id("PRD") + `/map\.json`), owner: "brief.PRDMap", roundTrip: typed[brief.PRDMap]()},
		{name: "PRD answers", pattern: tail(`product/prds/` + id("PRD") + `/answers/[^/]+\.json`), owner: "brief.PRDAnswers", roundTrip: typed[brief.PRDAnswers]()},
		{name: "design", pattern: tail(`product/designs/` + id("DES") + `/import\.json`), owner: "brief.Document", roundTrip: typed[brief.Document]()},
		{name: "design map", pattern: tail(`product/designs/` + id("DES") + `/map\.json`), owner: "brief.DesignMap", roundTrip: typed[brief.DesignMap]()},
		{name: "published design", pattern: tail(`product/ready/DESIGN/` + id("DES") + `/design\.json`), owner: "brief.ReadyDesign",
			roundTrip: typed[brief.ReadyDesign]()},
		{name: "idea in the ready folder", pattern: tail(`product/ready/IDEAS/` + id("IDEA") + `/idea\.json`), owner: "shape.IdeaFolder",
			roundTrip: typed[shape.IdeaFolder]()},
		{name: "slice in the ready folder", pattern: tail(`product/ready/` + id("SLICE") + `/slice\.json`), owner: "handoff.FolderSlice",
			roundTrip: typed[handoff.FolderSlice]()},
		{name: "published set in the ready folder", pattern: tail(`product/ready/(PRINCIPLES/principles|NEEDS/needs)\.json`), owner: "handoff.SetFile",
			roundTrip: typed[handoff.SetFile]()},
		{name: "kept published set", pattern: tail(`replaced/(principles|needs)-[^/]+/(principles|needs)\.json`), owner: "handoff.SetFile",
			roundTrip: typed[handoff.SetFile]()},
		{name: "kept version", pattern: tail(`\.factory/studio/replaced/[^/]+/kept\.json`), owner: "replaced.Record", roundTrip: typed[replaced.Record]()},
		{name: "import record", pattern: tail(`\.factory/studio/imports/[0-9a-f]{16}(\.set-aside-[0-9]{8}T[0-9]{6}Z)?\.json`), owner: "projects.ImportRecord",
			roundTrip: typed[projects.ImportRecord]()},
		{name: "import plan", pattern: tail(`\.factory/studio/imports/[0-9a-f]{16}\.plan\.json`), owner: "projects.PlanRecord", roundTrip: typed[projects.PlanRecord]()},
		{name: "import's placed log", pattern: tail(`\.factory/studio/imports/[0-9a-f]{16}\.placed`), owner: "projects.PlacedLine", lines: true,
			roundTrip: typed[projects.PlacedLine]()},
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
	t.Parallel()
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
			t.Errorf("%s (%d files): no Go type reads and writes it", k.name, seen[k.name])
		default:
			t.Logf("%s (%d files): %s", k.name, seen[k.name], k.owner)
		}
	}
	for _, n := range notLosses {
		if !n.met {
			t.Errorf("the named difference %q was not found: take it off the list", n.why)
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
		records := [][]byte{data}
		if k.lines {
			records = nil
			for line := range bytes.Lines(data) {
				if len(bytes.TrimSpace(line)) > 0 {
					records = append(records, line)
				}
			}
		}
		var lost []string
		for i, record := range records {
			out := k.roundTrip(t, record)
			if out == nil || t.Failed() {
				return
			}
			for _, c := range differences(t, record, out) {
				if k.lines {
					c.path = fmt.Sprintf("line %d: %s", i+1, c.path)
				}
				if why := notALoss(label, c); why != "" {
					t.Logf("%s: %s (%s)", label, c, why)
					continue
				}
				lost = append(lost, c.String())
			}
		}
		if len(lost) > 0 {
			t.Errorf("%s (%s) changed on a read and a write:\n  %s", label, k.owner, strings.Join(lost, "\n  "))
		}
	})
}

// A difference a read and a write may make that is not a loss, and why. Each must be met by some file, so the list
// cannot outlive the memories.
type notLoss struct {
	file, path string // a prefix of the file's label (<memory>/<path>) and of the change's path
	why        string
	met        bool
}

var notLosses = []*notLoss{
	{
		// tests/test_mach_shape_route.py ship() wrote this seen row by hand (see the memories' README) with four of a seen
		// row's keys; the engine never writes a row without the others. The owner writes their zero values: nothing the
		// row held is lost or changed.
		file: "lookback/.factory/studio/issues.json", path: "$.seen.slices.SLICE-005[0].",
		why: "zero values added to a seen row a 0.38.1 test wrote by hand",
	},
}

// notALoss is why a change on the round trip is not a loss, or "" when it is one: a key added with an empty value
// where notLosses names it.
func notALoss(label string, c change) string {
	for _, n := range notLosses {
		if strings.HasPrefix(label, n.file) && strings.HasPrefix(c.path, n.path) && c.what == "added" && empty(c.after) {
			n.met = true
			return n.why
		}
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
