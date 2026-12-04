package claim

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/station/internal/pyjson"
)

// The comparisons run the real claim.py on the same input.

func scripts(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../../../skills/intent/scripts")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func py(t *testing.T, code string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	prelude := "import sys, json\nsys.dont_write_bytecode = True\nsys.path.insert(0, " + quote(scripts(t)) + ")\nsys.stdout.reconfigure(encoding='utf-8')\n"
	cmd := exec.Command("python3", append([]string{"-I", "-c", prelude + code}, args...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	return string(out)
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

var fixed = time.Date(2026, 12, 4, 10, 30, 15, 123456000, time.UTC)

const freeze = "import claim\nfrom datetime import datetime, timezone\nclaim.now = lambda: datetime(2026, 12, 4, 10, 30, 15, 123456, tzinfo=timezone.utc)\n"

func TestFromISOFormatIsPythons(t *testing.T) {
	inputs := []string{
		"2026-12-04T10:30:15+00:00", "2026-12-04T10:30:15Z", "2026-12-04", "20261204", "2026-12-04 10:30", "2026-12-04T10",
		"2026-12-04T10:30:15.1", "2026-12-04T10:30:15.1234567", "2026-12-04T10:30:15,5", "2026-12-04T24:00", "2026-12-31T24:00:00",
		"2026-12-04T24:00:01", "2026-02-29", "2024-02-29", "2026-W49", "2026-W49-5", "2026W495", "2026W49", "2026-W53", "2020-W53-7",
		"2026-12-04T10:30:15+05:30", "2026-12-04T10:30:15-0800", "2026-12-04T10:30:15+05", "2026-12-04T10:30:15+5", "2026-12-04T10:30:15+053",
		"2026-12-04T10:30:15+24:00", "2026-12-04T10:30:15+23:59:59.999999", "2026-12-04T10:30:15+00:00:00.000001", "2026-12-04T10:30:15ZZ",
		"2026-12-04T103015", "2026-12-04T10:3015", "2026-12-04T10.5", "2026-12-04X10:30", "2026-12-04é10:30", "2026-12-04T10:30:15.",
		"2026-12-04T10:30:15+00:00Z", "0000-01-01", "0001-01-01T00:00:00+01:00", "9999-12-31T23:59:59.999999-01:00", "2026-13-01", "2026-1204",
		"202612-04", "2026-12-4", "abcdefg", "2026-12", "2026-W5", "2026-W01-0", "2026-W01-8", "", "2026-12-04T", "2026-12-04T1",
		"2026-12-04T10:30:15-", "2026-12-04T10:30:60", "2026-12-04T10:60", "2026-12-04 10:30:15.000+00:00", "+002026-12-04", "２０２６-12-04",
		"2026-12-04T10:30:15+00:00\n", "2026-12-04\n", "2026-12-04T10:30:15.123Z", "2026-12-04T10:30:15+01:30:30",
		"20261204T", "2026W49T", "2026-W49T", "2026-W49-5T", "2026-12-04TT", "2026-12-04T1Z", "2026-12-04T10Z", "2026W49-5", "2026-W495",
		"2026-12-04T10:30:15.123456789+01:00:00.5", "2026-12-04T10+01:00:00,5", "2026-12-04T1030+0100", "2026-12-04T10:30+01",
	}
	in, _ := json.Marshal(inputs)
	want := strings.Split(py(t, `from datetime import datetime, timezone
for s in json.loads(sys.argv[1]):
    try:
        m = datetime.fromisoformat(s)
        m = m if m.tzinfo else m.replace(tzinfo=timezone.utc)
    except ValueError:
        print("ERR")
        continue
    try:
        print(m.astimezone(timezone.utc).isoformat())
    except OverflowError:
        print("OVERFLOW")
`, string(in)), "\n")
	for i, s := range inputs {
		got := "ERR"
		if m, ok := FromISOFormat(s); ok {
			got = m.UTC().Format("2006-01-02T15:04:05.999999") + "+00:00"
			if m.Nanosecond() == 0 {
				got = m.UTC().Format("2006-01-02T15:04:05") + "+00:00"
			} else {
				got = m.UTC().Format("2006-01-02T15:04:05.000000") + "+00:00"
			}
		}
		if want[i] != got && !(m0(want[i]) && got != "ERR") {
			t.Errorf("%q: got %s, want %s", s, got, want[i])
		}
	}
}

// m0 marks a time Python reads but cannot move to UTC (past year 1 or 9999): any parse counts.
func m0(s string) bool { return s == "OVERFLOW" }

func TestStationArgvIsPythons(t *testing.T) {
	cases := [][]string{
		{"start", "T-1", "--holder", "abc"}, {"lanes-open", "T-1", "--holder", "abcdef12"}, {"--holder=x", "lanes-open"},
		{"--holder"}, {"start", "--holder=", "--holder", "b"}, {"T-1", "status"}, {}, {"lanes-open", "--holder=a=b", "start"},
	}
	in, _ := json.Marshal(cases)
	want := py(t, `import argparse, claim
p = argparse.ArgumentParser()
sub = p.add_subparsers(dest="command")
sub.add_parser("start"); sub.add_parser("status")
l = sub.add_parser("lanes-open"); l.add_argument("--holder")
for argv in json.loads(sys.argv[1]):
    print(json.dumps(claim.station_argv(p, argv)))
`, string(in))
	var got strings.Builder
	for _, argv := range cases {
		out, holder := StationArgv(map[string]bool{"start": false, "status": false, "lanes-open": true}, argv)
		var h any
		if holder != nil {
			h = *holder
		}
		got.WriteString(pyjson.Dumps([]any{out, h}) + "\n")
	}
	if got.String() != want {
		t.Errorf("\n got %s\nwant %s", got.String(), want)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	holderA = "0123456789abcdef0123456789abcdef"
	holderB = "fedcba9876543210fedcba9876543210"
)

func TestStationStopIsPythons(t *testing.T) {
	type setup struct {
		cell, claim, displaced, takeover, config string
	}
	setups := []setup{
		{`{"stage": "building"}`, `{"step": "build", "stage": "building", "holder": "` + holderB + `", "at": "2026-12-04T10:00:00+00:00", "renewed_at": "2026-12-04T10:20:00Z"}`,
			`{"holders": {"` + holderA + `": {"at": "2026-12-04T09:59:00+00:00", "step": "build", "by": "person"}, "nothex": {}, "` + holderB + `": {"at": [1, "x"]}}}`,
			`{"taker": null, "known": null, "at": "2026-12-04T09:59:00+00:00", "warned": []}`, ``},
		{`{"stage": "building"}`, `{"step": "build", "stage": "building", "holder": "` + holderB + `", "at": "2026-12-03T10:00:00+00:00"}`,
			`{"holders": {"` + holderA + `": {"at": "2026-12-01T09:59:00"}}}`, `{"at": "2026-12-04T09:00:00+00:00"}`, `{"factory": {"claim_minutes": 2000}}`},
		{`{"stage": "building"}`, `{"step": "build", "stage": "building", "holder": "` + holderB + `", "at": "2026-12-04T10:00:00+00:00"}`,
			`{"holders": {"` + holderA + `": {"at": null}}}`, `{"at": "2026-12-04T08:00:00+00:00"}`, `{"factory": {"claim_minutes": 60}}`},
		{`{"stage": "built"}`, `{"step": "build", "stage": "building", "holder": "` + holderB + `", "at": "2026-12-04T10:00:00+00:00"}`,
			`{"holders": {"` + holderA + `": {"at": "x"}}}`, `{"at": "2026-12-04T10:00:00+00:00"}`, ``},
		{`{"stage": "building"}`, `{"step": "build", "stage": "building", "holder": "` + holderB + `", "at": "2026-12-04T10:32:00+00:00"}`,
			`{"holders": {"` + holderA + `": {"at": ""}}}`, `{"at": "2026-12-04T10:00:00+00:00"}`, ``},
	}
	type call struct {
		ticket  any
		holder  *string
		command string
	}
	str := func(s string) *string { return &s }
	calls := []call{
		{"T-1", nil, "start"}, {"T-1", nil, "status"}, {"T-1", nil, ""}, {"T-1", str(holderA), "start"}, {"T-1", str(holderB), "start"},
		{"T-1", str(holderA + "\n"), "start"}, {"T-1", str(""), "start"}, {"T-1", str("bad"), "start"}, {nil, str(holderA), "start"}, {"T-2", nil, "start"},
	}
	Now = func() time.Time { return fixed }
	defer func() { Now = func() time.Time { return time.Now().UTC() } }()
	for i, s := range setups {
		project := t.TempDir()
		cell := filepath.Join(project, ".factory", "worktrees", "T-1")
		write(t, filepath.Join(cell, "cell.json"), s.cell)
		write(t, filepath.Join(cell, File), s.claim)
		write(t, filepath.Join(cell, Displaced), s.displaced)
		write(t, filepath.Join(cell, Takeover), s.takeover)
		if s.config != "" {
			write(t, filepath.Join(project, ".factory", "config.json"), s.config)
		}
		var pycalls []any
		var got strings.Builder
		for _, c := range calls {
			var h, cmd any
			if c.holder != nil {
				h = *c.holder
			}
			if c.command != "" {
				cmd = c.command
			}
			pycalls = append(pycalls, []any{c.ticket, h, cmd})
			out := StationStop(project, c.ticket, c.holder, c.command, []string{"status", "next"})
			var o any
			if out != "" {
				o = out
			}
			got.WriteString(pyjson.Dumps(o) + "\n")
		}
		in := pyjson.Dumps(pycalls)
		want := py(t, freeze+`from pathlib import Path
for ticket, holder, command in json.loads(sys.argv[2]):
    print(json.dumps(claim.station_stop(Path(sys.argv[1]), ticket, holder, command, ("status", "next"))))
`, project, in)
		if got.String() != want {
			t.Errorf("setup %d:\n got %s\nwant %s", i, got.String(), want)
		}
		if i == 0 && (!strings.Contains(want, "names no holder") || !strings.Contains(want, "This worker's part stops here")) {
			t.Errorf("setup 0 should refuse both ways: %s", want)
		}
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		"GIT_AUTHOR_DATE=2026-12-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-12-01T00:00:00Z")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func copyTree(t *testing.T, from string) string {
	t.Helper()
	to := filepath.Join(t.TempDir(), "p")
	if out, err := exec.Command("cp", "-R", from, to).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v %s", err, out)
	}
	return to
}

func TestWatchAndRecordArePythons(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not here")
	}
	for _, variant := range []string{"plain", "warned", "many", "none-new", "no-known", "no-takeover"} {
		base := filepath.Join(t.TempDir(), "p")
		cell := filepath.Join(base, ".factory", "worktrees", "T-1")
		repo := filepath.Join(cell, "repo")
		write(t, filepath.Join(repo, "a.txt"), "a\n")
		gitIn(t, repo, "init", "-q", "-b", "main")
		gitIn(t, repo, "add", "-A")
		gitIn(t, repo, "commit", "-q", "-m", "one")
		known := gitIn(t, repo, "rev-parse", "HEAD")
		count := 2
		if variant == "many" {
			count = 12
		}
		var shas []string
		for i := 0; i < count; i++ {
			write(t, filepath.Join(repo, "a.txt"), strings.Repeat("x", i+1))
			gitIn(t, repo, "commit", "-q", "-am", "more")
			shas = append(shas, gitIn(t, repo, "rev-parse", "HEAD"))
		}
		takeover := pyjson.M("taker", nil, "known", known, "at", "2026-12-04T09:00:00+00:00", "warned", []any{})
		switch variant {
		case "warned":
			takeover.Set("warned", []any{shas[0], "zzz"})
		case "none-new":
			takeover.Set("warned", []any{shas[0], shas[1]})
		case "no-known":
			takeover.Pop("known")
		}
		if variant != "no-takeover" {
			write(t, filepath.Join(cell, Takeover), pyjson.Pretty(takeover)+"\n")
		}
		write(t, filepath.Join(cell, "build.json"), `{"loop": 2, "deviations": [{"x": "é"}], "n": 1.5}`)
		write(t, filepath.Join(cell, "build-report.json"), `{"review_loop": 1}`)
		goSide, pySide := copyTree(t, base), copyTree(t, base)
		goCell := filepath.Join(goSide, ".factory", "worktrees", "T-1")
		pyCell := filepath.Join(pySide, ".factory", "worktrees", "T-1")

		Now = func() time.Time { return fixed }
		said := Watch(goCell, "T-1")
		write(t, filepath.Join(goCell, "repo", "b.txt"), "b")
		gitIn(t, filepath.Join(goCell, "repo"), "add", "-A")
		gitIn(t, filepath.Join(goCell, "repo"), "commit", "-q", "-m", "station")
		Record(goCell)
		Now = func() time.Time { return time.Now().UTC() }

		write(t, filepath.Join(pyCell, "repo", "b.txt"), "b")
		want := py(t, freeze+`import subprocess, os
cell = sys.argv[1]
print(json.dumps(claim.watch(cell, "T-1")))
env = dict(os.environ, GIT_AUTHOR_NAME="t", GIT_AUTHOR_EMAIL="t@t", GIT_COMMITTER_NAME="t", GIT_COMMITTER_EMAIL="t@t",
           GIT_AUTHOR_DATE="2026-12-01T00:00:00Z", GIT_COMMITTER_DATE="2026-12-01T00:00:00Z")
subprocess.run(["git", "add", "-A"], cwd=cell + "/repo", env=env, check=True)
subprocess.run(["git", "commit", "-q", "-m", "station"], cwd=cell + "/repo", env=env, check=True)
claim.record(cell)
`, pyCell)
		var s any
		if said != "" {
			s = said
		}
		if got := pyjson.Dumps(s) + "\n"; got != want {
			t.Errorf("%s: said\n got %s\nwant %s", variant, got, want)
		}
		for _, name := range []string{Takeover, "build.json", "build-report.json"} {
			g, gerr := os.ReadFile(filepath.Join(goCell, name))
			w, werr := os.ReadFile(filepath.Join(pyCell, name))
			if string(g) != string(w) || (gerr == nil) != (werr == nil) {
				t.Errorf("%s: %s differs:\n got %s\nwant %s", variant, name, g, w)
			}
			if gerr == nil {
				gi, _ := os.Stat(filepath.Join(goCell, name))
				wi, _ := os.Stat(filepath.Join(pyCell, name))
				if gi.Mode() != wi.Mode() {
					t.Errorf("%s: %s mode %v, want %v", variant, name, gi.Mode(), wi.Mode())
				}
			}
		}
	}
}

func TestClockIsPythons(t *testing.T) {
	values := []any{"2026-12-04T01:02:03+00:00", "2026-12-04T23:59:00-01:00", "2026-12-03T10:00:00Z", "x", "", nil, int64(0), int64(5), []any{}, pyjson.M("a", 1)}
	want := py(t, freeze+`for v in json.loads(sys.argv[1]):
    print(claim.clock(v))
`, pyjson.Dumps(values))
	Now = func() time.Time { return fixed }
	defer func() { Now = func() time.Time { return time.Now().UTC() } }()
	var got strings.Builder
	for _, v := range values {
		got.WriteString(clock(v) + "\n")
	}
	if got.String() != want {
		t.Errorf("\n got %s\nwant %s", got.String(), want)
	}
}
