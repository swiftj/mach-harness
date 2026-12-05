package audit

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mach/internal/config"
)

// 0.38.1's tests/test_command_env_numbers.py FixedPortNoteTest: a fixed port in the project's test or server setup is named
// in a note that says how to build the port from MACH's number; the score does not move.

func TestFixedPortsInTheTestAndServerSetupAreNamedInANote(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	scripts, _ := json.Marshal(map[string]any{"scripts": map[string]string{"dev": "vite --port 5173", "test": "vitest run", "e2e": "PORT=3000 playwright test"}})
	for name, text := range map[string]string{
		"package.json":         string(scripts),
		"playwright.config.ts": "export default {\n  use: { baseURL: 'http://localhost:3000' },\n  // url: 'http://localhost:9999'\n};\n",
		"docker-compose.yml":   "services:\n  db:\n    ports:\n      - \"5432:5432\"\n",
		"vite.config.ts":       "export default { server: { port: Number(process.env.MACH_PORT_BASE ?? 5173) } };\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	found := inspect(context.Background(), dir, config.Default()).fixedPorts()
	slices.SortFunc(found, func(a, b Port) int { return strings.Compare(a.File+a.Where, b.File+b.Where) })
	want := []Port{{"docker-compose.yml", "line 4", 5432}, {"package.json", `script "dev"`, 5173}, {"package.json", `script "e2e"`, 3000},
		{"playwright.config.ts", "line 2", 3000}}
	if !reflect.DeepEqual(found, want) {
		t.Fatalf("found %+v", found)
	}
	note := portNote(found)
	for _, words := range []string{"MACH_CELL_INDEX", "MACH_PORT_BASE", "collide on the port", "This note does not change the score"} {
		if !strings.Contains(note, words) {
			t.Errorf("%q not in the note", words)
		}
	}
	if strings.Contains(note, "—") || strings.Contains(strings.ReplaceAll(note, "MACH_CELL_INDEX", ""), "cell") {
		t.Error(note)
	}
}

func TestTheAuditReportCarriesThePortNoteAndTheScoreIsUnchanged(t *testing.T) {
	t.Parallel()
	p := project(t, map[string]string{"package.json": `{"scripts": {"test": "node --test"}}`, "README.md": "# x\n"})
	before := audit(t, p, "--no-run")
	if before.FixedPorts != nil {
		t.Fatalf("fixed ports %+v", before.FixedPorts)
	}
	p.Write("playwright.config.js", "module.exports = { webServer: { port: 3000 } };\n")
	p.Commit("a fixed port")
	after := audit(t, p, "--no-run")
	if !reflect.DeepEqual(after.FixedPorts, []Port{{File: "playwright.config.js", Where: "line 1", Port: 3000}}) {
		t.Fatalf("fixed ports %+v", after.FixedPorts)
	}
	if !slices.ContainsFunc(after.Notes, func(n string) bool { return strings.Contains(n, "names a fixed port") }) {
		t.Fatalf("notes %v", after.Notes)
	}
	if after.ReadinessScore != before.ReadinessScore {
		t.Fatalf("the score moved: %d, then %d", before.ReadinessScore, after.ReadinessScore)
	}
}
