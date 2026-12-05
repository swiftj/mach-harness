package studio

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/studio/studiotest"
	"mach/internal/testkit"
)

// The answers Product Studio's host and app read, held to the keys MACH 0.38.1 printed: for each verb the host calls,
// the Go answer on a real 0.38.1 memory is compared with the answer 0.38.1 printed (web/fixtures) in the same scenario,
// and every key 0.38.1 had that the Go answer lacks fails the test.

// fixture is one answer 0.38.1 printed with --app (web/fixtures/<name>.json).
func fixture(t *testing.T, name string) (code int, data any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "web", "fixtures", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		ExitCode int `json:"exit_code"`
		Data     any `json:"data"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return f.ExitCode, f.Data
}

// onMemory is a project holding the named 0.38.1 memory and its GitHub, with the whole `mach studio` tree. The skills
// whose files Product Studio names are this repository's, where mach install puts them (.claude/skills/mach-<name>).
func onMemory(t *testing.T, name string) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	gh := studiotest.GitHub(t, name)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: gh})}
	for _, skill := range []string{"intent", "studio"} {
		if err := os.MkdirAll(p.Path(".claude", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(repositoryRoot(t), "skills", skill), p.Path(".claude", "skills", "mach-"+skill)); err != nil {
			t.Fatal(err)
		}
	}
	studiotest.Memory(p, name)
	return p
}

// repositoryRoot is this repository's root, which holds skills/.
func repositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// lacking lists, by path, every key of want (0.38.1's answer) that got (Go's) does not have, recursing into objects and
// into the objects of lists (every element's keys, against every element Go gave). A place where 0.38.1 printed an
// object or a list and Go printed null, or the other way round, is listed too: the app reads one shape there.
func lacking(path string, want, got any) []string {
	var out []string
	switch w := want.(type) {
	case map[string]any:
		g, isMap := got.(map[string]any)
		if !isMap {
			if got == nil {
				return []string{path + ": null, 0.38.1 gave an object"}
			}
			return []string{fmt.Sprintf("%s: %T, 0.38.1 gave an object", path, got)}
		}
		keys := make([]string, 0, len(w))
		for k := range w {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			gv, has := g[k]
			if !has {
				out = append(out, path+"."+k)
				continue
			}
			out = append(out, lacking(path+"."+k, w[k], gv)...)
		}
	case []any:
		g, isList := got.([]any)
		if !isList {
			if got == nil {
				return []string{path + ": null, 0.38.1 gave a list"}
			}
			return []string{fmt.Sprintf("%s: %T, 0.38.1 gave a list", path, got)}
		}
		if len(g) == 0 {
			return nil
		}
		wantAll, wantObjects := union(w)
		if !wantObjects {
			return nil
		}
		gotAll, _ := union(g)
		out = append(out, lacking(path+"[]", wantAll, gotAll)...)
	case nil:
		switch got.(type) {
		case map[string]any:
			return []string{path + ": an object, 0.38.1 gave null"}
		case []any:
			return []string{path + ": a list, 0.38.1 gave null"}
		}
	}
	return out
}

// union is every key the objects of a list have, the values of one key merged the same way, so that each element's
// keys are looked for in every element of the other side.
func union(list []any) (map[string]any, bool) {
	all, objects := map[string]any{}, false
	for _, e := range list {
		if m, isMap := e.(map[string]any); isMap {
			objects = true
			mergeKeys(all, m)
		}
	}
	return all, objects
}

func mergeKeys(into, from map[string]any) {
	for k, v := range from {
		have, seen := into[k]
		switch {
		case !seen || have == nil:
			into[k] = v
		default:
			hm, haveMap := have.(map[string]any)
			vm, vMap := v.(map[string]any)
			if haveMap && vMap {
				both := map[string]any{}
				mergeKeys(both, hm)
				mergeKeys(both, vm)
				into[k] = both
			}
			hl, haveList := have.([]any)
			vl, vList := v.([]any)
			if haveList && vList {
				into[k] = append(slices.Clone(hl), vl...)
			}
		}
	}
}

// TestTheAnswersHaveTheKeysOf0381: for the verbs the host and the app call, each in a 0.38.1 memory made by the
// scenario that printed the fixture, every key 0.38.1 printed is in the Go answer.
func TestTheAnswersHaveTheKeysOf0381(t *testing.T) {
	t.Parallel()
	cases := []struct {
		memory  string
		args    []string
		fixture string
		// differ is what this scenario's Go answer may lack against the fixture because the memory is not the moment
		// the fixture was printed at (paths as lacking writes them), with why.
		differ map[string]string
	}{
		{memory: "full", args: []string{"where"}, fixture: "where"},
		{memory: "full", args: []string{"status"}, fixture: "status.offline", differ: map[string]string{
			// by_progress is keyed by the progress states the epic's slices are in, which moved on after the fixture.
			".epics[].counts.by_progress.ready_for_approval": "a state no slice of the memory is in",
			// 0.38.1 gave principles here only because describe reused the name `current` for a withdrawn slice
			// (studio.py describe), so any withdrawn approval made it truthy; this project has no principles.
			".principles": "0.38.1's variable reuse, not a field for this project",
		}},
		{memory: "full", args: []string{"validate"}, fixture: "validate"},
		{memory: "full", args: []string{"slice", "show", "SLICE-001"}, fixture: "slice.show.on-github"},
		{memory: "full", args: []string{"slice", "resume", "SLICE-007"}, fixture: "slice.resume.ready"},
		{memory: "full", args: []string{"slice", "check", "SLICE-007"}, fixture: "slice.check.open-questions"},
		{memory: "full", args: []string{"refresh"}, fixture: "refresh.rich"},
		{memory: "folder", args: []string{"status"}, fixture: "status.folder"},
		{memory: "small", args: []string{"slice", "resume", "SLICE-004"}, fixture: "slice.resume.small-widened"},
		{memory: "small", args: []string{"slice", "check", "SLICE-004"}, fixture: "slice.check.small-widened", differ: map[string]string{
			".small_change.widened_now": "only when this check widened it; the memory's was widened before",
		}},
		{memory: "small", args: []string{"slice", "show", "SLICE-002"}, fixture: "slice.show.small-ready"},
		{memory: "small", args: []string{"status"}, fixture: "status.small-ready"},
		{memory: "shipped", args: []string{"slice", "resume", "SLICE-004"}, fixture: "slice.resume.shipped-rules"},
		{memory: "shipped", args: []string{"slice", "check", "SLICE-004"}, fixture: "slice.check.effects"},
		{memory: "shipped", args: []string{"status"}, fixture: "status.shipped-moved", differ: map[string]string{
			".slices[].shipped_moved": "needs the shipped rules (Needs.Shipped, the Factory's side), not given to this tree",
		}},
		{memory: "principles", args: []string{"principle", "list"}, fixture: "principle.list.newer-elsewhere"},
		{memory: "principles-folder", args: []string{"principle", "list"}, fixture: "principle.list.folder"},
		{memory: "needs", args: []string{"need", "list"}, fixture: "need.list.newer-elsewhere"},
		{memory: "needs", args: []string{"status"}, fixture: "status.needs-newer-elsewhere"},
		{memory: "ideas", args: []string{"idea", "list"}, fixture: "idea.list.board"},
		{memory: "ideas", args: []string{"status"}, fixture: "status.ideas", differ: map[string]string{
			".principles.published.github": "printed before the scenario's refresh read GitHub; the memory has read it",
		}},
		{memory: "ideas", args: []string{"idea", "show", "IDEA-002"}, fixture: "idea.show.exploring", differ: map[string]string{
			".source.fenced": "the memory's request cache no longer holds the request's text",
			".source.parts":  "the memory's request cache no longer holds the request's text",
			".source.sha256": "the memory's request cache no longer holds the request's text",
		}},
		{memory: "ideas", args: []string{"idea", "show", "IDEA-001"}, fixture: "idea.show.request", differ: map[string]string{
			".source.fenced": "the memory's request cache no longer holds the request's text",
			".source.sha256": "the memory's request cache no longer holds the request's text",
		}},
		{memory: "ideas", args: []string{"idea", "show", "IDEA-003"}, fixture: "idea.show.brief-written"},
		{memory: "ideas", args: []string{"idea", "show", "IDEA-004"}, fixture: "idea.show.fault", differ: map[string]string{
			".source.fenced": "the fault's ticket is in .factory/inbox, outside the memory",
			".source.sha256": "the fault's ticket is in .factory/inbox, outside the memory",
		}},
		{memory: "ideas", args: []string{"idea", "show", "IDEA-005"}, fixture: "idea.show.not-now"},
		{memory: "ideas", args: []string{"idea", "show", "IDEA-006"}, fixture: "idea.show.go"},
		{memory: "ideas", args: []string{"idea", "show", "IDEA-008"}, fixture: "idea.show.shaped-one-slice"},
		{memory: "ideas", args: []string{"refresh"}, fixture: "refresh.ideas-none-saved"},
		{memory: "ideas", args: []string{"brief", "show", "IDEA-002"}, fixture: "brief.show.finding"},
		{memory: "ideas", args: []string{"brief", "check", "IDEA-002"}, fixture: "brief.check.finding"},
		{memory: "ideas", args: []string{"brief", "show", "IDEA-003"}, fixture: "brief.show.passes"},
		{memory: "ideas", args: []string{"brief", "check", "IDEA-003"}, fixture: "brief.check.passes"},
		{memory: "ideas", args: []string{"case", "show", "IDEA-003"}, fixture: "case.show"},
		{memory: "ideas", args: []string{"case", "check", "IDEA-003"}, fixture: "case.check"},
		{memory: "ideas", args: []string{"brief", "show", "IDEA-007"}, fixture: "brief.show.change-starter"},
		{memory: "principles", args: []string{"policy", "list"}, fixture: "policy.list"},
		{memory: "principles", args: []string{"status"}, fixture: "status.principles", differ: map[string]string{
			".project_on_github": "printed before the scenario's refresh read GitHub; the memory has read it",
		}},
		{memory: "request", args: []string{"request", "list"}, fixture: "request.list.idea"},
		{memory: "principles-folder", args: []string{"principle", "publish"}, fixture: "principle.publish.folder"},
		{memory: "principles", args: []string{"principle", "publish"}, fixture: "principle.publish"},
		{memory: "design", args: []string{"need", "publish"}, fixture: "need.publish"},
		{memory: "lookback", args: []string{"lookback", "record", "IDEA-001", "--assumption", "A-2", "--result", "confirmed", "--note", "Members renewed the same day."}, fixture: "lookback.record.assumption"},
		{memory: "small", args: []string{"slice", "widen", "SLICE-003", "--why", "It also changes the reminder email."}, fixture: "slice.widen"},
		{memory: "request", args: []string{"slice", "resume", "SLICE-001"}, fixture: "slice.resume.idea-request"},
		{memory: "request", args: []string{"refresh"}, fixture: "refresh.idea-request", differ: map[string]string{
			".joined.project":           "the scenario's GitHub held no project to bring in; the memory's project is on GitHub",
			".joined.project_on_github": "the scenario's GitHub held no project to bring in; the memory's project is on GitHub",
		}},
	}
	for _, c := range cases {
		t.Run(c.fixture, func(t *testing.T) {
			t.Parallel()
			_, want := fixture(t, c.fixture)
			p := onMemory(t, c.memory)
			ran := p.Mach(append([]string{"studio"}, append(c.args, "--app")...)...)
			if ran.Code != 0 {
				t.Fatalf("studio %s ended %d: %s%s", strings.Join(c.args, " "), ran.Code, ran.Stdout, ran.Stderr)
			}
			var got any
			ran.Into(&got)
			for _, miss := range lacking("", want, got) {
				path, _, _ := strings.Cut(miss, ":")
				if why, ok := c.differ[path]; ok && why != "" {
					continue
				}
				t.Errorf("studio %s: %s", strings.Join(c.args, " "), miss)
			}
		})
	}
}
