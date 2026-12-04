package setup

import (
	"os"
	"strings"
	"testing"
)

// These tests put a stand-in gh on PATH, so they do not run beside others.

func provenanceWorld(t *testing.T) (*world, *github) {
	w := serialWorld(t, "0.50.0")
	g := w.github()
	g.publish(t, "0.50.0", map[string][]byte{"mach-studio-darwin-arm64": []byte("studio"), "mach-observer-darwin-arm64": []byte("floor")})
	w.p.Env["MACH_STUDIO"], w.p.Env["MACH_FLOOR"] = "", "skip"
	return w, g
}

func TestTheAppsComeFromTheProjectsGitHubReleaseAndTheirProvenanceIsNamed(t *testing.T) {
	cases := []struct {
		name, gh, words string
		installed       bool
	}{
		{"verified", `echo "$@" > "$GH_ARGS"; exit 0`, "checked against the release's checksum and its build provenance was verified with the GitHub CLI (gh attestation verify, swiftj/mach-harness)", true},
		{"not signed in", "exit 4", "its build provenance was not verified (GitHub CLI not available)", true},
		{"refused by GitHub", "echo 'HTTP 403: Resource not accessible by integration'; exit 1", "its build provenance was not verified (" + ghRefused + ")", true},
		{"failed", "echo 'no attestations found'; exit 1", "its build provenance did not verify (gh attestation verify, swiftj/mach-harness), so it was refused and removed", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, g := provenanceWorld(t)
			args := t.TempDir() + "/args"
			w.p.Env["GH_ARGS"] = args
			w.p.Program("gh", c.gh)
			a := w.install()
			contains(t, joined(a.Programs), c.words)
			if w.p.Exists(StudioDest) != c.installed {
				t.Fatalf("installed: %v", w.p.Exists(StudioDest))
			}
			if !w.p.Exists(".claude/skills/mach/SKILL.md") {
				t.Fatal("the rest was not installed")
			}
			contains(t, strings.Join(g.seen, "\n"), "GET https://github.com/swiftj/mach-harness/releases/download/v0.50.0/mach-studio-darwin-arm64")
			if c.name == "verified" {
				said, _ := os.ReadFile(args)
				contains(t, string(said), "attestation verify")
				contains(t, string(said), "--repo swiftj/mach-harness --signer-workflow swiftj/mach-harness/.github/workflows/release.yml")
				if w.manifest().Programs[StudioDest].Source != "github.com/swiftj/mach-harness release v0.50.0" {
					t.Fatal(w.manifest().Programs[StudioDest])
				}
			}
		})
	}
}

func TestProvenanceThatIsRequiredRefusesWhatCannotBeVerified(t *testing.T) {
	for _, gh := range []string{"exit 4", "echo 'dial tcp: lookup api.github.com: no such host'; exit 1"} {
		w, _ := provenanceWorld(t)
		w.p.Program("gh", gh)
		w.p.Env[requireEnv] = "1"
		a := w.install()
		contains(t, joined(a.Programs), "and MACH_REQUIRE_PROVENANCE=1 requires it, so it was refused")
		if w.p.Exists(StudioDest) {
			t.Fatal("installed")
		}
	}
}

func TestTheRepositoryComesFromMACHREPO(t *testing.T) {
	w := serialWorld(t, "0.50.0")
	g := w.github()
	w.p.Program("gh", "exit 4")
	w.p.Env["MACH_REPO"] = "someone/fork"
	w.p.Env["MACH_STUDIO"] = ""
	w.install()
	contains(t, strings.Join(g.seen, "\n"), "https://github.com/someone/fork/releases/download/v0.50.0/SHA256SUMS")
}

func TestAFailedProvenanceCheckOnUpdateKeepsTheInstalledCopy(t *testing.T) {
	w, _ := provenanceWorld(t)
	w.p.Program("gh", "exit 4")
	w.install()
	w.p.Write(StudioDest, string(appScript("mach-studio", "0.49.0")))
	os.Chmod(w.p.Path(StudioDest), 0o755)
	w.p.Program("gh", "echo 'no attestations found'; exit 1")
	var a Programs
	w.mach("programs").OK().Into(&a)
	if a.Programs[0].Updated || !strings.Contains(a.Programs[0].Problem, "did not verify") {
		t.Fatalf("%+v", a)
	}
	if w.p.Read(StudioDest) != string(appScript("mach-studio", "0.49.0")) {
		t.Fatal("replaced")
	}
}
