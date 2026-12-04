package issues

import (
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
)

// Secrets in these tests are assembled at run time, so no credential-shaped string is committed.
var (
	testToken  = "gh" + "p_" + "Zq8Lr2Vx7Tn4Kb1Wm6Yc3Hd9Pf5Gs0Ja2Ue8Rk"
	testAWSKey = "AK" + "IA" + "Q7RZ4M2KD8XW3PLT"
)

var (
	standInGitHub = regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{30,}`)
	standInAWS    = regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`)
)

// standInSecrets stands for the build station's secret scan: two of its shapes.
func standInSecrets(path, line string) []Secret {
	var found []Secret
	for _, m := range standInAWS.FindAllString(line, -1) {
		found = append(found, Secret{Kind: "aws-access-key-id", Value: m})
	}
	for _, m := range standInGitHub.FindAllString(line, -1) {
		found = append(found, Secret{Kind: "github-token", Value: m})
	}
	return found
}

func testStation() *Station {
	s := New()
	s.Needs.SecretsInLine = standInSecrets
	s.Needs.IsContract = standInContract.MatchString
	return s
}

// standInContract stands for the audit station's rule (audit.IsContract), which this package cannot import; joined's
// tests hold the two to the same answers.
var standInContract = regexp.MustCompile(`(?i)(\.proto$|(^|/)(openapi|swagger)[^/]*\.(ya?ml|json)$|\.schema\.json$|\.graphql$|\.avsc$|\.thrift$|\.d\.ts$)`)

// setup is a scratch project whose tickets go to provider, with the station's commands.
func setup(t *testing.T, provider string) (*testkit.Project, *Station) {
	t.Helper()
	p := testkit.New(t)
	s := testStation()
	p.Root = &cli.Command{Name: "mach", Sub: s.Commands()}
	p.Env["ISSUE_PROVIDER"] = ""
	p.Env["TELEMETRY_PROVIDER"] = ""
	p.Env["MACH_EXECUTION_ID"] = ""
	configure(p, map[string]any{"tickets": map[string]any{"provider": provider}})
	return p, s
}

func configure(p *testkit.Project, config map[string]any) { p.Record(".factory/config.json", config) }

// rebuild gives the project the station's commands again, after a test changed the station.
func rebuild(p *testkit.Project, s *Station) { p.Root = &cli.Command{Name: "mach", Sub: s.Commands()} }

// ok runs a ticket command that must succeed and reads its answer.
func ok(t *testing.T, p *testkit.Project, args ...string) map[string]any {
	t.Helper()
	var out map[string]any
	p.Mach(append([]string{"ticket"}, args...)...).OK().Into(&out)
	return out
}

func okList(t *testing.T, p *testkit.Project, args ...string) []any {
	t.Helper()
	var out []any
	p.Mach(append([]string{"ticket"}, args...)...).OK().Into(&out)
	return out
}

// refused runs a ticket command that must be refused, and returns the refusal's words.
func refused(t *testing.T, p *testkit.Project, args ...string) string {
	t.Helper()
	ran := p.Mach(append([]string{"ticket"}, args...)...)
	if ran.Code != 1 {
		t.Fatalf("wanted a refusal of %v; it ended with %d\n%s%s", args, ran.Code, ran.Stdout, ran.Stderr)
	}
	return ran.Stdout
}

// payload writes a file beside the project and returns its path.
func payload(t *testing.T, p *testkit.Project, name string, content any) string {
	t.Helper()
	path := filepath.Join(filepath.Dir(p.Dir), name)
	text, isText := content.(string)
	if !isText {
		data, err := json.Marshal(content)
		if err != nil {
			t.Fatal(err)
		}
		text = string(data)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// onlyStandIns leaves only the stand-in programs and Git on PATH: a real gh on this computer is never run.
func onlyStandIns(t *testing.T, p *testkit.Project) {
	t.Helper()
	tools := t.TempDir()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(git, filepath.Join(tools, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(filepath.Dir(p.Dir), "bin")+string(os.PathListSeparator)+tools)
}

func readJSON(t *testing.T, p *testkit.Project, name string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(p.Read(name)), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func str(v any) string { s, _ := v.(string); return s }

func strs(v any) []string {
	var out []string
	for _, item := range v.([]any) {
		out = append(out, item.(string))
	}
	return out
}

func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }

func num(v any) int { f, _ := v.(float64); return int(f) }

func eq[T comparable](t *testing.T, got, want T, what string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func eqStrs(t *testing.T, got, want []string, what string) {
	t.Helper()
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") || len(got) != len(want) {
		t.Errorf("%s: got %q, want %q", what, got, want)
	}
}
