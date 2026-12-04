package slice

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
)

func project(t *testing.T) *testkit.Project {
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands()}
	return p
}

// From tests/test_validate_slice.py RegistryTest and CommandLineTest.
func TestCheckCommand(t *testing.T) {
	t.Parallel()
	p := project(t)
	good := fixture(t)
	p.Write("cell/specs/slices/"+fixtureName, good)
	p.Write("main/specs/slices/SLICE-001-something-else.md", good)
	mine := p.Path("cell", "specs", "slices", fixtureName)

	var check Check
	p.Mach("slice", "check", mine).OK().Into(&check)
	if check.Status != "passed" || check.Errors != 0 || check.Model != nil {
		t.Errorf("%+v", check)
	}
	message, next := p.Mach("slice", "check", "--registry", p.Path("main", "specs", "slices"), mine).Refused("slice-invalid")
	if !strings.Contains(message, "[duplicate-slice-id]") || next == "" {
		t.Errorf("%s / %s", message, next)
	}

	// The same file in the registry is not a duplicate.
	p.Write("other/"+fixtureName, good)
	p.Mach("slice", "check", "--registry", p.Path("other"), mine).OK()

	// --export answers with the spec as read, only when it is valid; a relative path is read from the folder the
	// command runs in.
	p.Mach("slice", "check", "--ready", "--export", filepath.Join("cell", "specs", "slices", fixtureName)).OK().Into(&check)
	if check.Status != "ready" || check.Model == nil || check.Model.SliceID != "SLICE-001" {
		t.Errorf("%+v", check)
	}
	p.Mach("slice", "check", "/nonexistent/SLICE-001-x.md").Refused("spec-unreadable")
	if ran := p.Mach("slice", "check"); ran.Code != 2 {
		t.Errorf("no spec: %d", ran.Code)
	}
}

// From tests/test_mach_shipped_effects.py, test_mach_product_principles.py and test_mach_policy_packs.py: the
// command takes the shipped rules, the principles and the packs as files.
func TestCheckCommandInputs(t *testing.T) {
	t.Parallel()
	p := project(t)
	spec := fixture(t)
	without := strings.Replace(spec, "## Effects on shipped behaviour\n\nNone.\n\n", "", 1)
	p.Write(fixtureName, without)
	p.Write("current.json", `{"schema": "mach.current-behaviour", "rules": [{"rule": "SLICE-000/FR-01", "in_force": true, "superseded_by": []}]}`)
	p.Write("rules.json", `["SLICE-000/FR-01"]`)
	p.Write("bad.json", `{"rules": [3]}`)
	p.Mach("slice", "check", fixtureName).OK()
	if message, _ := p.Mach("slice", "check", fixtureName, "--shipped", "current.json").Refused("slice-invalid"); !strings.Contains(message, "[effects-missing]") {
		t.Error(message)
	}
	p.Write(fixtureName, withEffects(spec, "| SLICE-000/FR-01 | kept | AC-01 | x |"))
	p.Mach("slice", "check", fixtureName, "--shipped", p.Path("rules.json")).OK()
	var check Check
	p.Mach("slice", "check", fixtureName, "--shipped", p.Path("current.json"), "--export").OK().Into(&check)
	if check.Model.Effects == nil || (*check.Model.Effects)[0].ShippedRule != "SLICE-000/FR-01" {
		t.Errorf("%+v", check.Model)
	}
	p.Mach("slice", "check", fixtureName, "--shipped", p.Path("bad.json")).Refused("shipped-unreadable")
	p.Mach("slice", "check", fixtureName, "--shipped", p.Path("missing.json")).Refused("shipped-unreadable")

	p.Write(fixtureName, withRows(spec, applies()))
	p.Write("principles.json", `{"principles": [{"id": "PP-01", "statement": "`+statement+`", "status": "active", "revision": 2}]}`)
	if message, _ := p.Mach("slice", "check", fixtureName, "--principles", p.Path("principles.json")).Refused("slice-invalid"); !strings.Contains(message, "[principle-revision]") {
		t.Error(message)
	}
	p.Write("principles.json", `{"principles": [{"id": "PP-01", "statement": "`+statement+`", "status": "active", "revision": 1}]}`)
	p.Mach("slice", "check", fixtureName, "--principles", p.Path("principles.json"), "--export").OK().Into(&check)
	if check.Model.Principles == nil || (*check.Model.Principles)[0].ID != "PP-01" {
		t.Errorf("%+v", check.Model)
	}
	p.Write("principles.json", "[1]")
	p.Mach("slice", "check", fixtureName, "--principles", p.Path("principles.json")).Refused("principles-unreadable")

	given, digest := packsFor(t, packText())
	p.Record("packs.json", given)
	p.Write(fixtureName, spec)
	if message, _ := p.Mach("slice", "check", fixtureName, "--policies", p.Path("packs.json")).Refused("slice-invalid"); !strings.Contains(message, "[policy-unanswered]") {
		t.Error(message)
	}
	p.Write(fixtureName, withPolicies(spec, "- **POL-privacy** (sha256 "+digest+"): Followed."))
	p.Mach("slice", "check", fixtureName, "--policies", p.Path("packs.json"), "--export").OK().Into(&check)
	if check.Model.Policies == nil || (*check.Model.Policies)[0].Answer != "followed" {
		t.Errorf("%+v", check.Model)
	}
	p.Write("packs.json", "[]")
	p.Mach("slice", "check", fixtureName, "--policies", p.Path("packs.json")).Refused("policies-unreadable")
}

func TestSiblingSpecs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, text := range map[string]string{"a/SLICE-001-x.md": "mine", "a/SLICE-002-y.md": "\xef\xbb\xbfsecond", "b/SLICE-002-y.md": "later",
		"b/SLICE-003-z.md": "third", "b/notes.md": "no"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := SiblingSpecs(filepath.Join(dir, "a", "SLICE-001-x.md"), []string{filepath.Join(dir, "b")})
	if len(got) != 2 || got["SLICE-002-y.md"] != "second" || got["SLICE-003-z.md"] != "third" {
		t.Errorf("%v", got)
	}
}
