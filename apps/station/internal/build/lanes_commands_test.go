package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testHolder = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testOther  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	testTicket = "LOCAL-001"
)

// TestLaneCommandsAreBuildPys runs lanes, lanes-open, hand-back and join with build.py and with Main on identical tickets
// prepared by build.py, from each stage of a build in two lanes, and compares everything (see lanes_harness_test.go).
func TestLaneCommandsAreBuildPys(t *testing.T) {
	h := newHarness(t)
	// planned: the sample project, the lane plan, start.
	h.prep(`p.sample_project()
p.ready_lanes()
p.ok("start", TICKET)`)
	h.snapshot("planned")
	// open: both lanes handed to HOLDER.
	h.prep(`p.open_lanes()`)
	h.snapshot("open")
	// one lane done (L1), and L2 with its first task done.
	h.prep(`p.build_lane("L1", L1)
p.build_lane("L2", L2[:1])`)
	h.snapshot("l1-done")
	h.prep(`p.build_lane("L2", L2[1:])`)
	h.snapshot("all-done")

	t.Run("lanes", func(t *testing.T) {
		h.t = t
		for _, stage := range []string{"planned", "open", "l1-done", "all-done"} {
			h.parity(stage, []string{"lanes", testTicket})
		}
	})
	t.Run("lanes-open", func(t *testing.T) {
		h.t = t
		expect(t, h.parity("planned", []string{"lanes-open", testTicket, "--holder", testHolder}), 0, `"status": "OPEN"`)
		expect(t, h.parity("planned", []string{"lanes-open", testTicket, "--holder", testHolder, "--grant", "1"}), 0, `"status": "SEQUENTIAL"`)
		h.parity("planned", []string{"lanes-open", testTicket, "--holder", "short"})
		h.parity("planned", []string{"lanes-open", testTicket, "--holder", testHolder, "--grant", "-1"})
		h.parity("open", []string{"lanes-open", testTicket, "--holder", testHolder})
		expect(t, h.parity("open", []string{"lanes-open", testTicket, "--holder", testOther}), 1, "")
		expect(t, h.parity("open", []string{"lanes-open", testTicket, "--holder", testOther, "--take-over"}), 0, `"status": "OPEN"`)
		h.parity("open", []string{"lanes-open", testTicket, "--holder", testOther, "--carry-on-from", testHolder})
		h.parity("l1-done", []string{"lanes-open", testTicket, "--holder", testOther, "--take-over"})
		expect(t, h.parity("all-done", []string{"lanes-open", testTicket, "--holder", testHolder}), 0, `"status": "NONE_LEFT"`)
	})
	t.Run("lanes-open remakes a missing worktree", func(t *testing.T) {
		h.t = t
		h.restore("l1-done")
		if err := os.RemoveAll(filepath.Join(h.project, ".factory/worktrees", testTicket, "lanes/L2/repo")); err != nil {
			t.Fatal(err)
		}
		h.snapshot("l2-gone")
		expect(t, h.parity("l2-gone", []string{"lanes-open", testTicket, "--holder", testHolder}), 0, `"lane": "L2"`)
	})
	t.Run("lanes-open makes a lane of another build fresh", func(t *testing.T) {
		h.t = t
		h.restore("open")
		path := filepath.Join(h.project, ".factory/worktrees", testTicket, "lanes/L1/lane.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// lanes-open as the first time again, with L1's record made by another build
		state := filepath.Join(h.project, ".factory/worktrees", testTicket, "build.json")
		build, _ := os.ReadFile(state)
		build = []byte(strings.Replace(string(build), `"state": "open"`, `"state": "planned"`, 1))
		if err := os.WriteFile(state, build, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Replace(string(data), `"build": "`, `"build": "2020-01-01T00:00:00+00:00`, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(h.project, ".factory/worktrees", testTicket, "lanes/L1/repo/stray.txt"), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		h.snapshot("stale")
		expect(t, h.parity("stale", []string{"lanes-open", testTicket, "--holder", testHolder}), 0, `"made_fresh": [`)
	})
	t.Run("hand-back", func(t *testing.T) {
		h.t = t
		expect(t, h.parity("l1-done", []string{"hand-back", testTicket, "--lane", "L2", "--reason", "  it needs   app/invite.py  "}), 0, `"status": "HANDED_BACK"`)
		h.parity("open", []string{"hand-back", testTicket, "--lane", "L2", "--reason", "x", "--holder", testHolder})
		h.parity("open", []string{"hand-back", testTicket, "--lane", "L2", "--reason", "x", "--holder", testOther})
		h.parity("l1-done", []string{"hand-back", testTicket, "--lane", "L1", "--reason", "x"})
		h.parity("open", []string{"hand-back", testTicket, "--lane", "L9", "--reason", "x"})
		h.parity("open", []string{"hand-back", testTicket, "--lane", "L1", "--reason", "   "})
		h.parity("planned", []string{"hand-back", testTicket, "--lane", "L1", "--reason", "x"})
	})
	t.Run("join", func(t *testing.T) {
		h.t = t
		masked := []string{"seconds", "landing_seconds"}
		h.parity("planned", []string{"join", testTicket})
		h.parity("l1-done", []string{"join", testTicket})
		expect(t, h.parity("all-done", []string{"join", testTicket}, masked...), 0, `"status": "JOINED"`)
		h.restore("all-done")
		h.prep(`p.ok("join", TICKET)`)
		h.snapshot("joined")
		h.parity("joined", []string{"join", testTicket})
		h.parity("joined", []string{"lanes", testTicket})
		h.parity("joined", []string{"lanes-open", testTicket, "--holder", testHolder})
		h.parity("joined", []string{"hand-back", testTicket, "--lane", "L1", "--reason", "x"})
	})
	t.Run("join with a lane handed back", func(t *testing.T) {
		h.t = t
		h.restore("l1-done")
		h.prep(`p.ok("hand-back", TICKET, "--lane", "L2", "--reason", "needs a file")`)
		h.snapshot("handed")
		expect(t, h.parity("handed", []string{"join", testTicket}, "seconds", "landing_seconds"), 0, `"handed_back": [`)
	})
	t.Run("join with stray files and a dirty cell", func(t *testing.T) {
		h.t = t
		h.restore("all-done")
		root := filepath.Join(h.project, ".factory/worktrees", testTicket)
		if err := os.WriteFile(filepath.Join(root, "lanes/L2/repo/notes.txt"), []byte("left\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		h.snapshot("stray")
		expect(t, h.parity("stray", []string{"join", testTicket}, "seconds", "landing_seconds"), 0, `"ref": "refs/mach/lane-files/LOCAL-001/L2/1"`)
		h.restore("all-done")
		if err := os.WriteFile(filepath.Join(root, "repo/README.md"), []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		h.snapshot("dirty")
		expect(t, h.parity("dirty", []string{"join", testTicket}), 1, "")
	})
	t.Run("join of lanes that changed one file", func(t *testing.T) {
		h.t = t
		h.restore("open")
		h.prep(`util = {"app/util.py": "def tidy(x):\n    return x\n"}
p.build_lane("L1", L1[:1])
p.put(p.lane_work("L1"), {"app/invite.py": IMPL, **util})
p.ok("green", TICKET, "T02", "--allow-extra", "a helper both lanes need")
p.build_lane("L2", L2[:1])
p.put(p.lane_work("L2"), {"app/release.py": RELEASE, "app/util.py": "def tidy(x):\n    return x.strip()\n"})
p.ok("green", TICKET, "T04", "--allow-extra", "a helper")`)
		h.snapshot("shared")
		expect(t, h.parity("shared", []string{"join", testTicket}, "seconds", "landing_seconds"), 0, `"kept_as": "refs/mach/lanes-set-aside/LOCAL-001/L2/1"`)
	})
}

// expect checks that a parity run did what the case is for (the parity itself is checked inside it).
func expect(t *testing.T, r ran, wantCode int, want string) {
	t.Helper()
	if r.code != wantCode || !strings.Contains(r.stdout, want) {
		t.Errorf("exit %d (want %d), stdout without %q:\n%s", r.code, wantCode, want, r.stdout)
	}
}
