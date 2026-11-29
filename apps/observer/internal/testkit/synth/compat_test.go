package synth_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"testing"

	"mach/observer/internal/testkit"
	"mach/observer/internal/testkit/synth"
)

// treeDigest is one hash over every generated file's path and content, in path order.
func treeDigest(t *testing.T, root string) string {
	t.Helper()
	files := contents(t, root)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		h.Write([]byte(n + "\x00" + files[n] + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// The outputs of the Timeline-era options, recorded before the analytics mode was added. Without
// --analytics the generator must keep producing exactly these bytes, so histories already used by
// the M6.3 performance work and the browser suite stay reproducible. Every digest was re-recorded
// for M11's epics: intake lines of version 3 with epic_id and issue, no wave.discovered, ledger
// slices that name their epic, and cell.json product blocks with epic_id (run records unchanged).
// Re-recorded deliberately for 0.30.0, every entry: the history now says what MACH really writes.
// A failed verification's verify.verdict gate is "refuse" (verify.py), not "pass", and carries
// overridden_by_reason; every verification records each of the spec's five targets, so a passing
// round never has fewer checks than it lists; and the default history adds a gate passed by a
// recorded override (SYN-003's scope gate, with build.json's deviation) and a main-loop tool call
// that came back as an error (SYN-003's first execution). Re-recorded again for 0.30.0: a live cell's
// judged rounds hold findings.md and decision.json, and the top review/decision.json, as review.py's
// tally writes them, so run.py decide offers a person approval of the round waiting for one. And again:
// a live cell that was built keeps build.py's build.json with its loop and its tasks, so run.py decide
// offers a stopped one "Carry on with a fix", as it does for every real stopped cell.
var compatGolden = []struct {
	name   string
	opts   synth.Options
	digest string
	sum    string
}{
	{"twelve cells, seed 7", synth.Options{Cells: 12, Events: 5000, Seed: 7, Hours: 30, AgentsPerExecution: 24},
		"91e58e6abb00e3fad4f6d59f5a0048aa6158a777cea5522156b16b5c48b2e172", "d89ba226bbf7ea4dc1ae45a232d8a4e7cb7a50ee560fd3e1be87c01e7678a2d1"},
	{"twenty cells, seed 3", synth.Options{Cells: 20, Events: 9000, Seed: 3, Hours: 12, AgentsPerExecution: 12},
		"72c875e402a526a5f002d03db1c7d4903c067b169b4a05e10dbaeb5791a0e63e", "123a99a96a6dedbce4b0ff6be9c9a1fe8b98b97da54f842c39fe274793ec43dc"},
	// The default history (mach-synth with no options but --out): the Timeline's 220,000 events.
	{"the default history", synth.Options{Seed: 1},
		"fc5eedead9df8b5ac29c27a9bceee17506eb4038ade5d5ce5b029d1338fa6900", "8072e9a0a00cb42d6993b7b1fd135d5698fd59f155226d6064ff472f976716f6"},
	// The analytics mode's default profile, recorded before --profile realistic was added: tiny,
	// medium and a third shape, as mach-synth --analytics writes them. Re-recorded for M11: a run
	// record's product block names its epic and source and no epic, as cleanup.py writes it.
	{"analytics tiny", synth.Options{Analytics: true, Cells: 2, Epics: 1, Seed: 1},
		"ab7e62ec653bef41cb4360c118e3d7a6f2fda3895d1d7df628e05f4bd55c7af9", "495fdcd38c600ecadef7fa855e7b8a83c8ef1781500643a6fe9c673301ded8a8"},
	{"analytics medium", synth.Options{Analytics: true, Cells: 60, Epics: 8, Seed: 1},
		"7f17d0b5e0a11c63195b6774adde9400605ee49a1e59eac9248ff0caa2b1ea6c", "e3ec77a3ac1e892dfe590c601b77b7f32140338a04077c0247937087249aba24"},
	{"analytics thirty cells, seed 5", synth.Options{Analytics: true, Cells: 30, Epics: 4, Seed: 5},
		"257d5895ea97fb674b4c41bc8bb92dba7880a74253e5bbe07dc488241d852746", "06aee53c0555d1256f4f3deb7ced32c885491920712572a79f690bc2111a48a1"},
}

// TestCompatibleWithoutAnalytics: the same options and seed give byte-identical files and the same
// summary as before the analytics mode existed, and the analytics mode's default profile as before
// the realistic profile existed.
func TestCompatibleWithoutAnalytics(t *testing.T) {
	for _, c := range compatGolden {
		if c.opts.Cells == 0 && (testing.Short() || testkit.Race) {
			continue // the full default history takes seconds; -short and the race detector skip it
		}
		dir := t.TempDir()
		o := c.opts
		o.Out = dir
		sum, err := synth.Generate(o)
		if err != nil {
			t.Fatal(err)
		}
		got := treeDigest(t, dir)
		b, _ := json.Marshal(sum)
		s := sha256.Sum256(b)
		t.Logf("%s: files %s summary %s", c.name, got, hex.EncodeToString(s[:]))
		if got != c.digest {
			t.Errorf("%s: the generated files changed (digest %s, want %s)", c.name, got, c.digest)
		}
		if hs := hex.EncodeToString(s[:]); hs != c.sum {
			t.Errorf("%s: the summary changed (digest %s, want %s)", c.name, hs, c.sum)
		}
	}
}
