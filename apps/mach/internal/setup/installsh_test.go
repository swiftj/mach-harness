package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// install.sh is run as a person runs it, with no network: a stand-in curl maps every https:// address to a folder
// (a stand-in GitHub), uname says which machine this is, and gh is a stand-in or absent. The program it downloads is a
// stand-in mach that records what it was asked.
type shell struct {
	t       *testing.T
	project string
	web     string
	bin     string
	temp    string
	log     string
	env     []string
}

const shVersion = "0.50.0"

func newShell(t *testing.T) *shell {
	t.Helper()
	needsShell(t)
	t.Parallel()
	return makeShell(t)
}

func makeShell(t *testing.T) *shell {
	t.Helper()
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl is not installed")
	}
	base := t.TempDir()
	s := &shell{t: t, project: filepath.Join(base, "project"), web: filepath.Join(base, "web"), bin: filepath.Join(base, "bin"),
		temp: filepath.Join(base, "tmp"), log: filepath.Join(base, "log")}
	for _, d := range []string{s.project, s.web, s.bin, s.temp} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"sh", "env", "mktemp", "rm", "mkdir", "awk", "tr", "cat", "git", "shasum", "sha256sum", "head", "grep",
		"sed", "cp", "mv", "chmod", "cmp", "dirname", "ls", "perl"} {
		if found, err := exec.LookPath(tool); err == nil {
			os.Symlink(found, filepath.Join(s.bin, tool))
		}
	}
	s.script("curl", "n=$#\nfor a in \"$@\"; do\n  case \"$a\" in\n    https://*) a=\"file://$FAKE_WEB/${a#https://}\" ;;\n"+
		"    =https) a=\"=https,file\" ;;\n  esac\n  set -- \"$@\" \"$a\"\ndone\nshift \"$n\"\nexec "+curl+" \"$@\"")
	s.machine("Darwin", "arm64")
	s.env = []string{"PATH=" + s.bin, "FAKE_WEB=" + s.web, "TMPDIR=" + s.temp, "HOME=" + base, "MACH_TEST_LOG=" + s.log,
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_SYSTEM=" + os.DevNull}
	s.publish(shVersion, []byte(machScript(shVersion)), "")
	s.write("api.github.com/repos/"+defaultRepo+"/releases/latest", `{"tag_name": "v`+shVersion+`"}`)
	return s
}

func (s *shell) script(name, body string) {
	if err := os.WriteFile(filepath.Join(s.bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		s.t.Fatal(err)
	}
}

func (s *shell) machine(system, machine string) {
	s.script("uname", "case \"$1\" in -s) echo "+system+" ;; -m) echo "+machine+" ;; *) echo "+system+" ;; esac")
}

func (s *shell) write(path, text string) {
	p := filepath.Join(s.web, filepath.FromSlash(path))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

// publish puts a release's program and SHA256SUMS on the stand-in GitHub; sum replaces the program's real checksum.
func (s *shell) publish(version string, program []byte, sum string) {
	if sum == "" {
		sum = sha(program)
	}
	folder := "github.com/" + defaultRepo + "/releases/download/v" + version
	s.write(folder+"/mach-darwin-arm64", string(program))
	s.write(folder+"/SHA256SUMS", sha([]byte("studio"))+"  mach-studio-darwin-arm64\n"+sum+"  mach-darwin-arm64\n")
}

type shRun struct {
	code int
	out  string
}

func (s *shell) run(args []string, env ...string) shRun {
	script, _ := filepath.Abs(filepath.Join(repoRoot, "install.sh"))
	cmd := exec.Command(filepath.Join(s.bin, "sh"), append([]string{script}, args...)...)
	cmd.Dir = s.project
	cmd.Env = append(append([]string{}, s.env...), env...)
	out, err := cmd.CombinedOutput()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		s.t.Fatal(err)
	}
	return shRun{code, string(out)}
}

func (s *shell) logged() string { data, _ := os.ReadFile(s.log); return string(data) }

func (s *shell) refused(r shRun, words string) {
	s.t.Helper()
	if r.code != 2 {
		s.t.Fatalf("ended with %d:\n%s", r.code, r.out)
	}
	contains(s.t, r.out, words)
	contains(s.t, r.out, "Nothing was installed")
	if entries, _ := os.ReadDir(s.project); len(entries) > 0 {
		s.t.Fatal("something was written to the project")
	}
	if entries, _ := os.ReadDir(s.temp); len(entries) > 0 {
		s.t.Fatal("the downloads were left")
	}
	if strings.Contains(s.logged(), "install") {
		s.t.Fatal("the program was run to install")
	}
}

func TestInstallShIsValidShell(t *testing.T) {
	t.Parallel()
	for _, sh := range []string{"sh", "bash"} {
		if _, err := exec.LookPath(sh); err != nil {
			continue
		}
		if out, err := exec.Command(sh, "-n", filepath.Join(repoRoot, "install.sh")).CombinedOutput(); err != nil {
			t.Fatalf("%s -n: %v\n%s", sh, err, out)
		}
	}
	text, err := os.ReadFile(filepath.Join(repoRoot, "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	// The same rule and words as the program.
	contains(t, string(text), "GH_REFUSED_WORDS='"+ghRefusedWords.String()[len("(?i)"):]+"'")
	contains(t, string(text), `GH_REFUSED="`+ghRefused+`"`)
	contains(t, string(text), `NO_GH="`+noGH+`"`)
	lacks(t, string(text), "python3")
}

func TestInstallShInstallsTheNewestReleaseCheckedAndRecordsHow(t *testing.T) {
	s := newShell(t)
	r := s.run(nil)
	if r.code != 0 {
		t.Fatalf("%d\n%s", r.code, r.out)
	}
	contains(t, r.out, "MACH program: github.com/swiftj/mach-harness release v0.50.0 (mach-darwin-arm64), checked against the release's checksum; "+
		"its build provenance was not verified (GitHub CLI not available).")
	data, _ := os.ReadFile(filepath.Join(s.project, ".factory/bin/mach"))
	if string(data) != machScript(shVersion) {
		t.Fatal("the program is not in place")
	}
	contains(t, s.logged(), "install 0.50.0 github.com/swiftj/mach-harness release v0.50.0 (mach-darwin-arm64) | checked against the release's checksum")
	if entries, _ := os.ReadDir(s.temp); len(entries) > 0 {
		t.Fatal("the downloads were left")
	}
	// Once it is there, the other commands run it without a download.
	os.RemoveAll(s.web)
	if r := s.run([]string{"uninstall"}); r.code != 0 || !strings.Contains(s.logged(), "uninstall 0.50.0") {
		t.Fatalf("%d %s\n%s", r.code, r.out, s.logged())
	}
}

func TestInstallShFindsTheNewestReleaseFromThePageWhenTheAPIDoesNotAnswer(t *testing.T) {
	s := newShell(t)
	os.Remove(filepath.Join(s.web, "api.github.com/repos/"+defaultRepo+"/releases/latest"))
	// The page "redirects": the stand-in curl prints the address it was given, which a real redirect would change.
	s.script("curl", "for a in \"$@\"; do case \"$a\" in *releases/latest) [ \"$prev\" = '%{url_effective}' ] && { echo https://github.com/"+defaultRepo+
		"/releases/tag/v0.50.0; exit 0; } ;; esac; prev=$a; done\nn=$#\nfor a in \"$@\"; do\n  case \"$a\" in\n    https://*) a=\"file://$FAKE_WEB/${a#https://}\" ;;\n"+
		"    =https) a=\"=https,file\" ;;\n  esac\n  set -- \"$@\" \"$a\"\ndone\nshift \"$n\"\nexec "+mustLook(t, "curl")+" \"$@\"")
	if r := s.run(nil); r.code != 0 {
		t.Fatalf("%d\n%s", r.code, r.out)
	}
}

func mustLook(t *testing.T, name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skip(name + " is not installed")
	}
	return p
}

func TestInstallShRefusesWhatItCannotCheck(t *testing.T) {
	cases := []struct {
		name  string
		setup func(s *shell)
		env   []string
		words string
	}{
		{"a tampered program", func(s *shell) { s.publish(shVersion, []byte(machScript(shVersion)), strings.Repeat("0", 64)) }, nil,
			"mach-darwin-arm64 does not match the release's published checksum, so it was refused"},
		{"a release with no program", func(s *shell) {
			s.write("github.com/"+defaultRepo+"/releases/download/v0.38.1/SHA256SUMS", "abc  mach-0.38.1-source.tar.gz\n")
		}, []string{"MACH_VERSION=0.38.1"}, "release v0.38.1 does not list mach-darwin-arm64"},
		{"no such release", func(s *shell) {}, []string{"MACH_VERSION=0.99.0"}, "release v0.99.0 was not found"},
		{"not a version", func(s *shell) {}, []string{"MACH_VERSION=latest"}, "'latest' is not a MACH release version"},
		{"a gh that fails", func(s *shell) { s.script("gh", "echo 'no attestations found'\nexit 1") }, nil,
			"its build provenance did not verify (gh attestation verify, swiftj/mach-harness), so it was refused and removed"},
		{"provenance required without gh", func(s *shell) {}, []string{"MACH_REQUIRE_PROVENANCE=1"},
			"its build provenance could not be verified (GitHub CLI not available) and MACH_REQUIRE_PROVENANCE=1 requires it"},
		{"a refused gh when provenance is required", func(s *shell) { s.script("gh", "echo 'HTTP 403: Forbidden'\nexit 1") }, []string{"MACH_REQUIRE_PROVENANCE=yes"},
			"(" + ghRefused + ") and MACH_REQUIRE_PROVENANCE=1 requires it"},
		{"a program that answers as another release", func(s *shell) { s.publish(shVersion, []byte(machScript("0.49.0")), "") }, nil,
			"answered 'mach 0.49.0', not 'mach 0.50.0'"},
		{"a branch", func(s *shell) {}, []string{"MACH_REF=main"}, "MACH_REF is no longer used"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newShell(t)
			c.setup(s)
			s.refused(s.run(nil, c.env...), c.words)
		})
	}
}

func TestInstallShNamesWhatGHVerified(t *testing.T) {
	cases := map[string]struct{ gh, words string }{
		"verified":          {"echo \"$@\" > \"$FAKE_WEB/gh-args\"\nexit 0", "its build provenance was verified with the GitHub CLI (gh attestation verify, swiftj/mach-harness)"},
		"not signed in":     {"exit 4", "its build provenance was not verified (GitHub CLI not available)"},
		"refused by GitHub": {"echo 'error connecting to api.github.com'\nexit 1", "its build provenance was not verified (" + ghRefused + ")"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := newShell(t)
			s.script("gh", c.gh)
			r := s.run(nil)
			if r.code != 0 {
				t.Fatalf("%d\n%s", r.code, r.out)
			}
			contains(t, r.out, c.words)
			contains(t, s.logged(), c.words)
			if name == "verified" {
				args, _ := os.ReadFile(filepath.Join(s.web, "gh-args"))
				contains(t, string(args), "--repo swiftj/mach-harness --signer-workflow swiftj/mach-harness/.github/workflows/release.yml")
			}
		})
	}
}

func TestInstallShElsewhereSaysHowToBuildMACH(t *testing.T) {
	for _, m := range []struct{ system, machine, words string }{
		{"Linux", "x86_64", "make mach-linux"},
		{"Darwin", "x86_64", "make mach-linux"},
		{"MINGW64_NT-10.0", "x86_64", "make mach-windows"},
	} {
		t.Run(m.system+"-"+m.machine, func(t *testing.T) {
			s := newShell(t)
			s.machine(m.system, m.machine)
			r := s.run(nil)
			if r.code != 1 {
				t.Fatalf("%d\n%s", r.code, r.out)
			}
			contains(t, r.out, "No prebuilt MACH program exists for "+m.system+" "+m.machine+": MACH is released for macOS on Apple silicon only.")
			contains(t, r.out, m.words)
			if entries, _ := os.ReadDir(s.project); len(entries) > 0 {
				t.Fatal("written")
			}
		})
	}
}

func TestInstallShInstallsALocalBuildAnywhere(t *testing.T) {
	s := newShell(t)
	s.machine("Linux", "aarch64")
	checkout := t.TempDir()
	os.MkdirAll(filepath.Join(checkout, "apps", "mach", "bin"), 0o755)
	os.WriteFile(filepath.Join(checkout, "apps", "mach", "bin", "mach-linux-arm64"), []byte(machScript("dev")), 0o755)
	r := s.run(nil, "MACH_SOURCE="+checkout)
	if r.code != 0 {
		t.Fatalf("%d\n%s", r.code, r.out)
	}
	contains(t, r.out, "MACH program: a local build (MACH_SOURCE); it was not verified.")
	contains(t, s.logged(), "install dev a local build (MACH_SOURCE) | not verified")
	other := makeShell(t)
	other.refused(other.run(nil, "MACH_SOURCE="+t.TempDir()), "has no built mach in apps/mach/bin")
}

func TestInstallShKeepsAnEarlierProgramAndReplacesThePythonInstaller(t *testing.T) {
	s := newShell(t)
	os.MkdirAll(filepath.Join(s.project, ".factory", "bin"), 0o755)
	old := filepath.Join(s.project, ".factory", "bin", "mach")
	os.WriteFile(old, []byte("#!/usr/bin/env python3\n# MACH 0.38.1's installer\n"), 0o755)
	if r := s.run(nil); r.code != 0 {
		t.Fatalf("%d\n%s", r.code, r.out)
	}
	if _, err := os.Stat(filepath.Join(s.project, ".factory", "bin", "mach.previous")); err == nil {
		t.Fatal("the Python installer was kept as the previous program")
	}
	// A program of MACH's own is kept when another release replaces it.
	s.publish("0.51.0", []byte(machScript("0.51.0")), "")
	if r := s.run(nil, "MACH_VERSION=0.51.0"); r.code != 0 {
		t.Fatalf("%d\n%s", r.code, r.out)
	}
	previous, _ := os.ReadFile(filepath.Join(s.project, ".factory", "bin", "mach.previous"))
	if string(previous) != machScript(shVersion) {
		t.Fatal("the earlier program was not kept")
	}
}
