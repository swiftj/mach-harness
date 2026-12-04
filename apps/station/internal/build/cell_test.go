package build

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/station/internal/pyjson"
)

func adrText(title string, applies []string, decision string) string {
	lines := []string{"---", "status: accepted", "date: 2026-12-01", "applies-to:"}
	for _, item := range applies {
		lines = append(lines, "  - "+item)
	}
	lines = append(lines, "---", "", "# "+title, "", "## Context and Problem Statement", "", "Why.", "", "## Decision Outcome", "", decision, "",
		"### Consequences", "", "None.", "")
	return strings.Join(lines, "\n")
}

// cellFixture writes one ticket's folder: cell.json with ADRs in force, exceptions and contracts, the ADR copies, plan.md,
// spec.json and build.json, and returns the project's folder.
func cellFixture(t *testing.T, variant int) string {
	t.Helper()
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(project, ".factory", "worktrees", "T-1")
	files := map[string]string{
		".factory/config.json": `{"adr": {"dir": "docs/adr"}, "build": {"commands": {"test": "make test"}}, "security": {"scan": {"enabled": false}}}`,
		"adrs/ADR-0001.md":     adrText("Services live in app/", []string{"path:app/**"}, strings.Repeat("A line of the decision, with `code` and ``` fences.\n", 30)),
		"adrs/ADR-0002.md":     adrText("Docs in Markdown", []string{"path:docs/**", "topic:invite"}, "Write docs in Markdown.\n\nSettled with the engineer:\n- one point\n- two é points"),
		"adrs/ADR-0003.md":     "no decision section here\n",
		"plan.md": "# Plan\n\n## Contracts\n\n- `contracts/invite.json`: new.  The invitation  (FR-01)\n- `other.json` — none\n\n## Tasks\n\n" +
			"- [ ] T01 [test] t — `tests/test_a.py` (FR-01)\n- [ ] T02 [impl] i — `app/a.py`, `docs/x.md` (FR-01)\n- [ ] T03 [docs] d\n\n" +
			"## Engineering decisions\n\n- Keep invitations in memory. <!-- note -->\n" + strings.Repeat("- more\n", 25),
		"spec.json":  `{"title": "  Invite   a teammate é  ", "functional_requirements": [{"text": "invite someone"}]}`,
		"build.json": `{"loop": 0, "test_cmd": "python3 -m unittest", "lint_cmd": "ruff check", "tasks": [{"id": "T01", "status": "done"}], "n": 1.0, "big": 12345678901, "s": "é\u2028"}`,
	}
	info := pyjson.M("ticket_id", "T-1", "slice_id", "SLICE-1", "app_type", "web", "contracts", []any{"contracts/invite.json", "other.json", 7},
		"adrs", pyjson.M("planned_under", []any{
			pyjson.M("id", "ADR-0001", "title", "Services live in app/", "file", "docs/adr/0001.md", "copy", "adrs/ADR-0001.md", "digest", "d1"),
			pyjson.M("id", "ADR-0002", "title", "", "file", "docs/adr/0002.md", "copy", "adrs/ADR-0002.md", "digest", "d2"),
			pyjson.M("id", "ADR-0003", "title", "Odd one", "file", "docs/adr/0003.md", "copy", "adrs/ADR-0003.md", "origin", "ticket"),
			pyjson.M("id", "ADR-0004", "title", "Not applied", "file", "docs/adr/0004.md", "copy", "adrs/ADR-0004.md"),
			pyjson.M("id", "ADR-0005", "title", "No copy", "file", "docs/adr/0005.md"),
			"not a dict"},
			"applied", []any{"ADR-0001", "ADR-0002", "ADR-0005"}, "proposed", []any{pyjson.M("id", "ADR-0009", "file", "x.md", "title", "Mine", "extra", 1)}),
		"adr_exceptions", []any{pyjson.M("adr", "ADR-0002", "by", "Dana\nSmith", "reason", "Because  the\ttests need it.", "at", "2026-12-01"),
			pyjson.M("adr", "ADR-0042", "by", "Lee", "reason", "Elsewhere."), "skip"},
		"isolation", "worktree", "unicode", "é😀", "number", 1.5)
	if variant == 1 {
		info.Pop("adrs")
		info.Set("contracts", []any{})
		files["plan.md"] = "# Plan\n"
		files["build.json"] = `{"tasks": []}`
	}
	files["cell.json"] = pyjson.Pretty(info)
	for name, text := range files {
		path := filepath.Join(root, name)
		if strings.HasPrefix(name, ".factory/") {
			path = filepath.Join(project, name)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return project
}

type cellResult struct {
	Brief      string
	IDs        []string
	Record     json.RawMessage
	BriefFile  string
	Again      json.RawMessage
	InForce    json.RawMessage
	ForTasks   json.RawMessage
	CellJSON   string
	BuildJSON  string
	Work       string
	Section    json.RawMessage
	Find       []any
	TaskErr    string
	NextTask   json.RawMessage
	Deviations json.RawMessage
}

func TestCellAndBriefArePythons(t *testing.T) {
	fixed := time.Date(2026, 12, 4, 10, 30, 0, 0, time.UTC)
	saved := Now
	Now = func() time.Time { return fixed }
	defer func() { Now = saved }()
	for variant := 0; variant < 2; variant++ {
		pyProject, goProject := cellFixture(t, variant), cellFixture(t, variant)
		var want cellResult
		python(t, `
import pathlib
build.now = lambda: "2026-12-04T10:30:00+00:00"
cell = build.Cell(pathlib.Path(data), "T-1")
text, ids = build.render_brief(cell)
record = build.ensure_brief(cell)
again = build.ensure_brief(cell)
plan = (cell.root / "plan.md").read_text()
tasks, _ = build.parse_plan(plan)
try:
    cell.task("T09")
    task_err = ""
except build.BuildError as exc:
    task_err = exc.code + ": " + str(exc)
cell.deviation("T01", "test-amended", "why")
cell.deviation(None, "no-baseline", "é")
cell.save()
cell.save_info()
print(json.dumps({"Brief": text, "IDs": ids, "Record": record, "BriefFile": (cell.root / build.BRIEF).read_text(), "Again": again,
    "InForce": build.adrs_in_force(cell), "ForTasks": [build.adrs_for_task(cell, task) for task in tasks],
    "CellJSON": (cell.root / "cell.json").read_text(), "BuildJSON": (cell.root / "build.json").read_text(), "Work": str(cell.work),
    "Section": [cell.section("build"), cell.section("adr"), cell.section("nothing")], "Find": [build.find_command(cell, k, None) for k in ("test", "lint")] + [build.find_command(cell, "test", "given")],
    "TaskErr": task_err, "NextTask": cell.next_task(), "Deviations": cell.state["deviations"]}, ensure_ascii=False))`, pyProject, &want)

		cell, err := NewCell(goProject, "T-1")
		if err != nil {
			t.Fatal(err)
		}
		text, ids, err := RenderBrief(cell)
		if err != nil {
			t.Fatal(err)
		}
		fix := func(s string) string { return strings.ReplaceAll(s, pyProject, goProject) }
		if text != fix(want.Brief) || strings.Join(ids, ",") != strings.Join(want.IDs, ",") {
			t.Errorf("variant %d brief:\n%s\nwant\n%s\n%v %v", variant, text, want.Brief, ids, want.IDs)
		}
		if variant == 0 && (!strings.Contains(text, "### ADR-0001") || !strings.Contains(text, "Exception to ADR-0002") || !strings.Contains(text, "Exception to ADR-0042") ||
			!strings.Contains(text, "two é points") || !strings.Contains(text, "[cut here;")) {
			t.Errorf("the fixture does not reach every part of the brief:\n%s", text)
		}
		record := EnsureBrief(cell, nil)
		again := EnsureBrief(cell, nil)
		briefFile, _ := os.ReadFile(filepath.Join(cell.Root, Brief))
		plan, _ := os.ReadFile(filepath.Join(cell.Root, "plan.md"))
		tasks, _ := ParsePlan(string(plan))
		var forTasks []any
		for _, task := range tasks {
			list := []any{}
			for _, item := range AdrsForTask(cell, task) {
				list = append(list, item)
			}
			forTasks = append(forTasks, list)
		}
		if forTasks == nil {
			forTasks = []any{}
		}
		inForce, err := AdrsInForce(cell)
		if err != nil {
			t.Fatal(err)
		}
		_, taskErr := cell.Task("T09")
		taskErrText := ""
		if b, ok := AsBuildError(taskErr); ok {
			taskErrText = b.Code + ": " + b.Message
		}
		cell.Deviation("T01", "test-amended", "why")
		cell.Deviation(nil, "no-baseline", "é")
		if err := cell.Save(); err != nil {
			t.Fatal(err)
		}
		if err := cell.SaveInfo(); err != nil {
			t.Fatal(err)
		}
		cellJSON, _ := os.ReadFile(filepath.Join(cell.Root, "cell.json"))
		buildJSON, _ := os.ReadFile(filepath.Join(cell.Root, "build.json"))
		var next any = cell.NextTask()
		if cell.NextTask() == nil {
			next = nil
		}
		checks := []struct {
			name string
			got  string
			want string
		}{
			{"record", pyjson.Dumps(record), raw(want.Record)},
			{"brief file", string(briefFile), fix(want.BriefFile)},
			{"again", pyjson.Dumps(again), raw(want.Again)},
			{"in force", pyjson.Dumps(inForce), fix(raw(want.InForce))},
			{"for tasks", pyjson.Dumps(forTasks), raw(want.ForTasks)},
			{"cell.json", string(cellJSON), want.CellJSON},
			{"build.json", string(buildJSON), want.BuildJSON},
			{"work", cell.Work(), fix(want.Work)},
			{"sections", pyjson.Dumps([]any{cell.Section("build"), cell.Section("adr"), cell.Section("nothing")}), raw(want.Section)},
			{"find", pyjson.Dumps([]any{FindCommand(cell, "test", ""), orNone(FindCommand(cell, "lint", "")), FindCommand(cell, "test", "given")}), mustDumps(want.Find)},
			{"task error", taskErrText, want.TaskErr},
			{"next task", pyjson.Dumps(next), raw(want.NextTask)},
			{"deviations", pyjson.Dumps(cell.State.Get("deviations")), raw(want.Deviations)},
		}
		for _, c := range checks {
			if c.got != c.want {
				t.Errorf("variant %d %s:\n got %s\nwant %s", variant, c.name, c.got, c.want)
			}
		}
	}
}

func orNone(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func raw(data json.RawMessage) string {
	v, err := pyjson.Loads(data)
	if err != nil {
		return "unreadable: " + string(data)
	}
	return pyjson.Dumps(v)
}

func mustDumps(v any) string {
	data, _ := json.Marshal(v)
	return raw(data)
}

func TestCellRefusalsAndProjectFolderArePythons(t *testing.T) {
	project := cellFixture(t, 0)
	gone := filepath.Join(project, "no", "such")
	cases := []string{project, gone, "acme/widgets", filepath.Join(project, ".factory", "worktrees", "T-1")}
	tickets := []string{"T-1", "../x", "a\n", "", "missing", "a.b", "a..b", "-x"}
	var want struct {
		Folders []struct {
			Code         *int
			Project, Err string
		}
		Tickets []string
		Found   string
	}
	python(t, `
import pathlib, os
folders = []
for given in data["cases"]:
    e = io.StringIO()
    with contextlib.redirect_stderr(e):
        try:
            folders.append({"Code": None, "Project": str(build.project_folder(pathlib.Path(given))), "Err": e.getvalue()})
        except SystemExit as exc:
            folders.append({"Code": exc.code, "Project": "", "Err": e.getvalue()})
tickets = []
for ticket in data["tickets"]:
    try:
        build.Cell(pathlib.Path(data["cases"][0]), ticket)
        tickets.append("ok")
    except build.BuildError as exc:
        tickets.append(exc.code + ": " + str(exc))
print(json.dumps({"Folders": folders, "Tickets": tickets, "Found": str(build.find_project(pathlib.Path(data["cases"][3]) / "repo" / "deep"))}))`,
		map[string]any{"cases": cases, "tickets": tickets}, &want)
	for i, given := range cases {
		var found string
		var ok bool
		_, stderr := capture(func() { found, ok = ProjectFolder(&given) })
		w := want.Folders[i]
		if ok != (w.Code == nil) || found != w.Project || stderr != w.Err {
			t.Errorf("%q: %q %v %q, want %q %v %q", given, found, ok, stderr, w.Project, w.Code, w.Err)
		}
	}
	for i, ticket := range tickets {
		_, err := NewCell(project, ticket)
		got := "ok"
		if b, ok := AsBuildError(err); ok {
			got = b.Code + ": " + b.Message
		}
		if got != want.Tickets[i] {
			t.Errorf("ticket %q: %q, want %q", ticket, got, want.Tickets[i])
		}
	}
	if found, err := FindProject(filepath.Join(cases[3], "repo", "deep")); err != nil || found != want.Found {
		t.Errorf("find_project: %q %v, want %q", found, err, want.Found)
	}
}
