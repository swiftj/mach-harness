package issues

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/testkit"
)

// tests/test_product_log_fixes.py::KeepRecordsTest

func keepRecordsProject(t *testing.T) *testkit.Project {
	p := testkit.New(t)
	p.Write(".gitignore", ".factory/\n")
	p.Write("app.py", "print(1)\n")
	p.Commit("start")
	for name, text := range map[string]string{".factory/tickets/LOCAL-001.md": "# A ticket\n", ".factory/studio/draft/product/slices/SLICE-001.json": "{}\n",
		".factory/studio/issues.json": "{}\n", ".factory/intake/ledger.json": "{}\n", ".factory/intake/received/a.md": "why\n",
		".factory/intake/lock": "{}", ".factory/intake/events.jsonl": "{}\n", ".factory/studio/session.json": "{}",
		".factory/studio/issues.json.lock": "", ".factory/cache/x": "x", ".factory/local/factory.json": "{}"} {
		p.Write(name, text)
	}
	return p
}

func committed(p *testkit.Project) []string {
	return strings.Fields(p.Git("ls-tree", "-r", "--name-only", "HEAD"))
}

func keepSetting(p *testkit.Project, on bool) {
	p.Record(".factory/config.json", map[string]any{"git": map[string]any{"keep_records": on}})
}

func TestKeepRecordsOffByDefault(t *testing.T) {
	t.Parallel()
	p := keepRecordsProject(t)
	eq(t, KeepRecords(context.Background(), p.Dir), "", "no setting")
	keepSetting(p, false)
	eq(t, KeepRecords(context.Background(), p.Dir), "", "off")
	eqStrs(t, committed(p), []string{".gitignore", "README.md", "app.py"}, "nothing committed")
}

func TestKeepRecordsCommitsExactlyTheRecordsAndNothingAPersonStaged(t *testing.T) {
	t.Parallel()
	p := keepRecordsProject(t)
	keepSetting(p, true)
	p.Write("app.py", "print(2)\n")
	p.Git("add", "app.py") // a person's own staged change stays theirs
	eq(t, KeepRecords(context.Background(), p.Dir), "", "committed")
	eqStrs(t, committed(p), []string{".factory/intake/ledger.json", ".factory/intake/received/a.md", ".factory/studio/draft/product/slices/SLICE-001.json",
		".factory/studio/issues.json", ".factory/tickets/LOCAL-001.md", ".gitignore", "README.md", "app.py"}, "records")
	eq(t, p.Git("show", "HEAD:app.py"), "print(1)", "the person's change is not committed")
	eq(t, p.Git("diff", "--cached", "--name-only"), "app.py", "and stays staged")
	eq(t, p.Git("log", "-1", "--format=%s"), KeepRecordsMessage, "message")
	count := p.Git("rev-list", "--count", "HEAD")
	eq(t, KeepRecords(context.Background(), p.Dir), "", "nothing changed")
	eq(t, p.Git("rev-list", "--count", "HEAD"), count, "no second commit")
	if err := os.Remove(p.Path(".factory/tickets/LOCAL-001.md")); err != nil {
		t.Fatal(err)
	}
	eq(t, KeepRecords(context.Background(), p.Dir), "", "a removal")
	if slices.Contains(committed(p), ".factory/tickets/LOCAL-001.md") {
		t.Error("a record removed is committed as removed")
	}
}

func TestKeepRecordsNotOnABranch(t *testing.T) {
	t.Parallel()
	p := keepRecordsProject(t)
	keepSetting(p, true)
	p.Git("checkout", "-q", "--detach")
	if note := KeepRecords(context.Background(), p.Dir); !strings.Contains(note, "not on a branch") {
		t.Error(note)
	}
	eqStrs(t, committed(p), []string{".gitignore", "README.md", "app.py"}, "nothing committed")
}

func TestATicketCommandCommitsTheLocalTicket(t *testing.T) {
	t.Parallel()
	p := keepRecordsProject(t)
	s := testStation()
	p.Root = &cli.Command{Name: "mach", Sub: s.Commands()}
	p.Record(".factory/config.json", map[string]any{"git": map[string]any{"keep_records": true}, "tickets": map[string]any{"provider": "local"}})
	p.Mach("ticket", "create", "--title", "Kept in Git").OK()
	if !slices.ContainsFunc(committed(p), func(n string) bool {
		return strings.HasPrefix(n, ".factory/tickets/") && n != ".factory/tickets/LOCAL-001.md"
	}) {
		t.Errorf("committed: %v", committed(p))
	}
}

// A project 0.38.1's Factory left: its intake ledger and what it received are committed as they are.
func TestKeepRecordsOnA0381Project(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "factory-enabled")
	ledger := p.Read(".factory/intake/ledger.json")
	var cfg map[string]any
	if err := store.Read(p.Path(".factory/config.json"), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["git"] = map[string]any{"keep_records": true}
	p.Record(".factory/config.json", cfg)
	if note := KeepRecords(context.Background(), p.Dir); note != "" {
		t.Fatal(note)
	}
	eq(t, p.Git("show", "HEAD:.factory/intake/ledger.json")+"\n", ledger, "the ledger, byte for byte")
	// The tracker reads 0.38.1's settings as they are.
	s := testStation()
	tr, err := s.Open(context.Background(), p.Dir, func(string) string { return "" }, p.Now, "")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Provider == "" {
		t.Error("a provider")
	}
}

// What a record holds that this version does not know survives a write: the inbox record a duplicate fault updates.
func TestAnInboxRecordKeepsWhatItDoesNotKnow(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	path := payload(t, p, "sentry.json", sentry)
	made := ok(t, p, "ingest-telemetry", "sentry", path, "--no-sync")
	name := ".factory/inbox/" + str(made["ticket_id"]) + ".json"
	record := readJSON(t, p, name)
	record["written_by_a_later_version"] = map[string]any{"kept": true}
	p.Record(name, record)
	eq(t, str(ok(t, p, "ingest-telemetry", "sentry", path)["status"]), "DUPLICATE", "duplicate")
	after := readJSON(t, p, name)
	eq(t, num(after["occurrences_ingested"]), 2, "counted")
	if obj(after["written_by_a_later_version"])["kept"] != true {
		t.Error("an unknown field was lost")
	}
	eq(t, num(obj(obj(after["telemetry"])["details"])["users_affected"]), 12, "details kept as given")
}

// A long comment is read from standard input with "-".
func TestACommentFromStandardInput(t *testing.T) {
	t.Parallel()
	p, s := setup(t, "local")
	ok(t, p, "create", "--title", "One")
	var stdout, stderr bytes.Buffer
	code := cli.Run(context.Background(), &cli.Command{Name: "mach", Sub: s.Commands()}, []string{"ticket", "comment", "LOCAL-001", "--body", "-", "--json"},
		cli.IO{Stdout: &stdout, Stderr: &stderr, Stdin: strings.NewReader("From stdin."), Env: func(string) string { return "" }, Now: p.Now, Dir: p.Dir})
	eq(t, code, 0, stderr.String())
	if !strings.Contains(p.Read(".factory/tickets/LOCAL-001.md"), "From stdin.") {
		t.Error("the comment is in the activity log")
	}
}
