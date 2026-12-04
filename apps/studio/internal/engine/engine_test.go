package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mach/studio/internal/engine"
	"mach/studio/internal/testkit"
)

func do(t *testing.T, e *engine.Engine, op, body string) engine.Envelope {
	t.Helper()
	return e.Do(context.Background(), op, []byte(body))
}

func mustOK(t *testing.T, e *engine.Engine, op, body string) map[string]any {
	t.Helper()
	env := do(t, e, op, body)
	if !env.OK {
		t.Fatalf("%s %s: %+v", op, body, env.Error)
	}
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("%s: data is not an object: %v", op, err)
	}
	return data
}

func mustFail(t *testing.T, e *engine.Engine, op, body, kind, says string) {
	t.Helper()
	env := do(t, e, op, body)
	if env.OK || env.Error.Kind != kind || !strings.Contains(env.Error.Message, says) {
		t.Fatalf("%s %s: want %s mentioning %q, got %+v %s", op, body, kind, says, env.Error, env.Data)
	}
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return data
}

// Every operation, run through the allowlist against the real engine in a real project.
func TestEveryOperationAgainstTheRealEngine(t *testing.T) {
	project := testkit.NewProject(t)
	e := testkit.NewEngine(t, project)

	if where := mustOK(t, e, "where", ``); where["workspace"] != testkit.Draft(project) {
		t.Fatalf("where: %v", where["workspace"])
	}
	mustOK(t, e, "status", ``)
	mustOK(t, e, "validate", `{}`)
	if refreshed := mustOK(t, e, "refresh", `{}`); refreshed["refreshed"] != false {
		t.Fatalf("refresh without a shared repository: %v", refreshed)
	}
	// No GitHub repository: no requests, and nothing to show or close.
	if listed := mustOK(t, e, "request.list", `{}`); listed["requests"].(map[string]any)["repository"] != nil {
		t.Fatalf("request.list without a shared repository: %v", listed)
	}
	mustFail(t, e, "request.show", `{"number":42}`, engine.KindRefused, "No request #42")
	mustFail(t, e, "request.met", `{"number":42}`, engine.KindRefused, "no approved slice")
	mustOK(t, e, "project.init", `{"id":"team-space","name":"Team Space","vision":"Teams work together.","outcome":["Teams can work together"]}`)
	mustOK(t, e, "project.set", `{"name":"Team Rooms"}`)
	if name := readJSON(t, testkit.Draft(project, "product", "project.json"))["name"]; name != "Team Rooms" {
		t.Fatalf("project.set did not reach the engine: %v", name)
	}
	epic := mustOK(t, e, "epic.add", `{"title":"Team membership","criterion":["Only invited people can join"]}`)["epic"].(map[string]any)
	if epic["epic_id"] != "EPIC-001" {
		t.Fatalf("epic.add: %v", epic)
	}
	mustOK(t, e, "epic.set", `{"epic_id":"EPIC-001","title":"Membership"}`)
	if title := readJSON(t, testkit.Draft(project, "product", "epics", "EPIC-001.json"))["title"]; title != "Membership" {
		t.Fatalf("epic.set: %v", title)
	}
	mustOK(t, e, "slice.new", `{"epic":"EPIC-001","title":"Invite a teammate"}`)
	mustOK(t, e, "slice.set", `{"slice_id":"SLICE-001","depends_on":[]}`)
	mustOK(t, e, "slice.resume", `{"slice_id":"SLICE-001"}`)
	mustOK(t, e, "slice.resume", `{}`)
	mustOK(t, e, "slice.pause", `{"slice_id":"SLICE-001","note":"Next: do invitations expire?"}`)

	// No spec yet: exit 1 with a JSON report is still a successful check.
	check := mustOK(t, e, "slice.check", `{"slice_id":"SLICE-001"}`)
	if check["ready"] != false || len(check["errors"].([]any)) == 0 {
		t.Fatalf("slice.check without a spec: %v", check)
	}
	if err := os.WriteFile(testkit.Draft(project, "specs", "slices", testkit.SpecName), testkit.Fixture(t), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(testkit.Draft(project, "product", "intents", "SLICE-001.md"), []byte(testkit.IntentText), 0o644); err != nil {
		t.Fatal(err)
	}
	if check := mustOK(t, e, "slice.check", `{"slice_id":"SLICE-001","ready":true}`); check["ready"] != true || check["status"] != "ready_for_approval" {
		t.Fatalf("slice.check of a ready slice: %v", check)
	}
	if shown := mustOK(t, e, "slice.show", `{"slice_id":"SLICE-001"}`); shown["editable"] != true {
		t.Fatalf("slice.show: %v", shown)
	}
	// A slice under a new epic needs no step for the epic. A refusal that remains: an open question,
	// worded as the reasons alone, because the app titles the refusal itself.
	spec := testkit.Draft(project, "specs", "slices", testkit.SpecName)
	asked := strings.Replace(string(testkit.Fixture(t)), "## Open questions\n\n- None.", "## Open questions\n\n- Do invitations expire? Follow up: ask Legal.", 1)
	if err := os.WriteFile(spec, []byte(asked), 0o644); err != nil {
		t.Fatal(err)
	}
	if env := do(t, e, "slice.ready", `{"slice_id":"SLICE-001"}`); env.OK || env.Error.Kind != engine.KindRefused ||
		env.Error.Message != "open question: Do invitations expire?" || len(env.Error.Hint) != 0 {
		t.Fatalf("the app's refusal is the reasons alone, with no heading: %+v", env.Error)
	}
	if err := os.WriteFile(spec, testkit.Fixture(t), 0o644); err != nil {
		t.Fatal(err)
	}
	// No GitHub repository: the slice is approved and written to the ready folder, with the two ways on.
	ready := mustOK(t, e, "slice.ready", `{"slice_id":"SLICE-001"}`)
	if ready["saved_to"] != "folder" || len(ready["ways_on"].([]any)) != 2 || strings.Contains(fmt.Sprint(ready["ways_on"]), "/mach") {
		t.Fatalf("slice.ready without GitHub: %v", ready)
	}
	if _, err := os.Stat(testkit.Draft(project, "product", "ready", "SLICE-001", "slice.json")); err != nil {
		t.Fatalf("the ready folder: %v", err)
	}
	if shown := mustOK(t, e, "slice.show", `{"slice_id":"SLICE-001"}`); shown["editable"] != false {
		t.Fatalf("a slice marked ready is not editable: %v", shown["editable"])
	}
	// Refused with the hint that leads the app to reopen it (mach's words name the slice's state).
	if env := do(t, e, "slice.check", `{"slice_id":"SLICE-001"}`); env.OK || env.Error.Kind != engine.KindRefused ||
		string(env.Error.Hint) != `{"kind":"reopen_slice","target":"SLICE-001"}` {
		t.Fatalf("slice.check of a slice marked ready: %+v", env.Error)
	}

	// The fixture spec reserves SLICE-002 to SLICE-004 for deferred features, so the engine picks the next.
	second := mustOK(t, e, "slice.new", `{"epic":"EPIC-001","title":"Remove a teammate"}`)["slice"].(map[string]any)["slice_id"].(string)
	mustFail(t, e, "reconcile", `{"slice_id":"SLICE-001","take":"mine"}`, engine.KindRefused, "")
	// M20: the project's and an epic's text reach the engine's reconcile; with nothing changed elsewhere it refuses.
	mustFail(t, e, "reconcile", `{"target":"project","take":"theirs"}`, engine.KindRefused, "has no change on GitHub to choose from")
	mustFail(t, e, "reconcile", `{"target":"EPIC-001","take":"mine"}`, engine.KindRefused, "has no change on GitHub to choose from")
	if reopened := mustOK(t, e, "slice.reopen", `{"slice_id":"SLICE-001"}`); reopened["github"].(map[string]any)["where"] != "folder" {
		t.Fatalf("slice.reopen: %v", reopened)
	}
	if _, err := os.Stat(testkit.Draft(project, "product", "ready", "SLICE-001")); !os.IsNotExist(err) {
		t.Fatalf("reopening removes the ready folder: %v", err)
	}
	if renumbered := mustOK(t, e, "slice.renumber", `{"identifier":"`+second+`"}`)["renumbered"].(map[string]any); renumbered["from"] != second {
		t.Fatalf("slice.renumber: %v", renumbered)
	}
	if moved := mustOK(t, e, "slice.move", `{"slice_id":"SLICE-001","last":true}`); moved["position"] != float64(2) {
		t.Fatalf("slice.move: %v", moved)
	}
	mustFail(t, e, "slice.take", `{"issue":41}`, engine.KindRefused, "")
	mustOK(t, e, "epic.add", `{"title":"Billing","criterion":["Invoices are correct"]}`)
	mustOK(t, e, "epic.renumber", `{"identifier":"EPIC-002"}`)
	// Outside --status's choices: the command line is not accepted, as 0.38.1's argparse did not accept it.
	mustFail(t, e, "project.set", `{"status":"bogus"}`, engine.KindInvalid, "--status is draft, active or archived")
	mustFail(t, e, "slice.show", `{"slice_id":"SLICE-099"}`, engine.KindRefused, "No slice SLICE-099")
	mustFail(t, e, "no.such.op", `{}`, engine.KindInvalid, "no operation")
}

// fakeEngine is a stand-in for MACH's program: a shell script whose body answers every call.
func fakeEngine(t *testing.T, body string, adjust ...func(*engine.Config)) *engine.Engine {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "mach")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := engine.Config{Mach: program, Project: dir}
	for _, f := range adjust {
		f(&cfg)
	}
	e, err := engine.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestEnvelopeMapping(t *testing.T) {
	cases := []struct {
		name, script, op string
		ok               bool
		kind, says, hint string
	}{
		{"exit 0 with JSON", `echo '{"a": 1}'`, "status", true, "", "", ""},
		{"exit 0 without JSON", `echo hello`, "status", false, engine.KindInternal, "not JSON", ""},
		{"refusal", `printf '{"refused": {"code": "open-question", "message": "open question: Do invitations expire?\\ndependency SLICE-009 does not exist"}}\n'; exit 1`,
			"slice.ready", false, engine.KindRefused, "open question: Do invitations expire?\ndependency SLICE-009 does not exist", ""},
		{"refusal with a hint for its subject", `echo '{"refused": {"code": "reopen-slice", "message": "SLICE-001 is approved."}}'; exit 1`,
			"slice.ready", false, engine.KindRefused, "SLICE-001 is approved.", `{"kind":"reopen_slice","target":"SLICE-001"}`},
		{"refusal about a dependency", `echo '{"refused": {"code": "mark-ready", "message": "SLICE-001 depends on SLICE-002, which is not ready yet."}}'; exit 1`,
			"slice.ready", false, engine.KindRefused, "SLICE-001 depends on SLICE-002", `{"kind":"mark_ready","target":"SLICE-002"}`},
		{"refusal about the project", `echo '{"refused": {"code": "define-project", "message": "No project yet."}}'; exit 1`,
			"slice.ready", false, engine.KindRefused, "No project yet.", `{"kind":"define_project","target":null}`},
		{"refusal after a renumber", `echo '{"refused": {"code": "finish-ready", "message": "SLICE-001 is now SLICE-009. Saving it stopped part way."}}'; exit 1`,
			"slice.ready", false, engine.KindRefused, "Saving it stopped", `{"kind":"finish_ready","target":"SLICE-009"}`},
		{"refusal about the epic", `echo '{"refused": {"code": "renumber-epic", "message": "EPIC-001 is already used on GitHub by another epic (#4)."}}'; exit 1`,
			"slice.ready", false, engine.KindRefused, "already used", `{"kind":"renumber_epic","target":"EPIC-001"}`},
		{"refusal the app does not route on", `echo '{"refused": {"code": "no-slice", "message": "No slice SLICE-001."}}'; exit 1`,
			"slice.ready", false, engine.KindRefused, "No slice SLICE-001.", ""},
		{"check with problems is an answer", `echo '{"ready": false, "errors": ["x"]}'`, "slice.check", true, "", "", ""},
		{"validate with problems is an answer", `echo '{"valid": false}'`, "validate", true, "", "", ""},
		{"JSON that is not a refusal, with exit 1", `echo '{"a": 1}'; exit 1`, "slice.reopen", false, engine.KindInternal, "exit code 1", ""},
		{"usage error", `printf 'mach: --status: not one of draft, active\n\nmach studio project set\n' >&2; exit 2`,
			"project.set", false, engine.KindInvalid, "--status: not one of draft, active", ""},
		{"fault", `echo '{"fault": {"message": "SECRET-CONTENT from a file"}}'; exit 3`, "status", false, engine.KindInternal, "failed unexpectedly", ""},
		{"other exit", `exit 4`, "status", false, engine.KindInternal, "exit code 4", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := fakeEngine(t, c.script).Do(context.Background(), c.op, []byte(bodyFor(c.op)))
			if env.OK != c.ok {
				t.Fatalf("ok=%v, want %v: %+v", env.OK, c.ok, env.Error)
			}
			if c.ok {
				return
			}
			if env.Error.Kind != c.kind || !strings.Contains(env.Error.Message, c.says) {
				t.Fatalf("got %+v, want %s mentioning %q", env.Error, c.kind, c.says)
			}
			if strings.Contains(env.Error.Message, "SECRET") {
				t.Fatalf("an internal error leaked engine output: %q", env.Error.Message)
			}
			if string(env.Error.Hint) != c.hint {
				t.Fatalf("hint %s, want %s", env.Error.Hint, c.hint)
			}
		})
	}
}

func bodyFor(op string) string {
	switch op {
	case "slice.ready", "slice.check", "slice.reopen":
		return `{"slice_id":"SLICE-001"}`
	}
	return `{}`
}

func TestTheEngineIsRunWithAFixedVector(t *testing.T) {
	// The stand-in answers with its own argument vector, one word per line, as a JSON array.
	e := fakeEngine(t, `printf '{"argv": ['; sep=''; for word in "$@"; do printf '%s"%s"' "$sep" "$word"; sep=','; done; printf ']}\n'`)
	env := e.Do(context.Background(), "slice.new", []byte(`{"epic":"EPIC-001","title":"$(touch pwned); --id=SLICE-009"}`))
	if !env.OK {
		t.Fatal(env.Error)
	}
	var got struct {
		Argv []string `json:"argv"`
	}
	json.Unmarshal(env.Data, &got)
	want := []string{"studio", "slice", "new", "--epic=EPIC-001", "--title=$(touch pwned); --id=SLICE-009", "--app", "--json", "--project", e.Project()}
	if fmt.Sprint(got.Argv) != fmt.Sprint(want) {
		t.Fatalf("argv %q", got.Argv)
	}
	if _, err := os.Stat(filepath.Join(e.Project(), "pwned")); err == nil {
		t.Fatal("a shell ran")
	}
	// An idea's title follows "--": the common flags come before it, so nothing after it is read as a flag.
	env = e.Do(context.Background(), "idea.add", []byte(`{"title":"--json is not a flag here"}`))
	if !env.OK {
		t.Fatal(env.Error)
	}
	json.Unmarshal(env.Data, &got)
	want = []string{"studio", "idea", "add", "--app", "--json", "--project", e.Project(), "--", "--json is not a flag here"}
	if fmt.Sprint(got.Argv) != fmt.Sprint(want) {
		t.Fatalf("idea add argv %q", got.Argv)
	}
}

func TestTimeLimitAndOutputBound(t *testing.T) {
	slow := fakeEngine(t, `exec sleep 20`, func(c *engine.Config) { c.Timeout = 300 * time.Millisecond })
	started := time.Now()
	env := slow.Do(context.Background(), "status", nil)
	if env.OK || env.Error.Kind != engine.KindInternal || !strings.Contains(env.Error.Message, "did not finish") {
		t.Fatalf("timeout: %+v", env.Error)
	}
	if time.Since(started) > 5*time.Second {
		t.Fatalf("the time limit did not stop the engine (%s)", time.Since(started))
	}
	big := fakeEngine(t, `printf '{'; head -c 100000 /dev/zero | tr '\0' x`, func(c *engine.Config) { c.MaxStdout = 1024 })
	if env := big.Do(context.Background(), "status", nil); env.OK || !strings.Contains(env.Error.Message, "larger than") {
		t.Fatalf("output bound: %+v", env.Error)
	}
	noisy := fakeEngine(t, `head -c 100000 /dev/zero | tr '\0' e >&2; exit 1`, func(c *engine.Config) { c.MaxStderr = 1024 })
	if env := noisy.Do(context.Background(), "status", nil); env.OK || !strings.Contains(env.Error.Message, "larger than") {
		t.Fatalf("stderr bound: %+v", env.Error)
	}
}

// Two writes to the same slice at once: serialised, so both succeed and the artifact is whole.
func TestConcurrentMutationsAreSerialised(t *testing.T) {
	project := testkit.NewProject(t)
	e := testkit.NewEngine(t, project)
	mustOK(t, e, "project.init", `{"id":"team-space","name":"Team","vision":"V","outcome":["O"]}`)
	mustOK(t, e, "epic.add", `{"title":"Team membership","criterion":["c"]}`)
	mustOK(t, e, "slice.new", `{"epic":"EPIC-001","title":"Start"}`)

	var wg sync.WaitGroup
	results := make([]engine.Envelope, 2)
	for i, title := range []string{"First title", "Second title"} {
		wg.Add(1)
		go func(i int, title string) {
			defer wg.Done()
			results[i] = e.Do(context.Background(), "slice.set", []byte(`{"slice_id":"SLICE-001","title":"`+title+`"}`))
		}(i, title)
	}
	wg.Wait()
	for i, env := range results {
		if !env.OK || !json.Valid(env.Data) {
			t.Fatalf("request %d: %+v", i, env.Error)
		}
	}
	work := readJSON(t, testkit.Draft(project, "product", "slices", "SLICE-001.json"))
	if work["revision"] != float64(3) {
		t.Fatalf("both changes should be applied in turn (revision 3), got %v", work["revision"])
	}
	if work["title"] != "First title" && work["title"] != "Second title" {
		t.Fatalf("title %v", work["title"])
	}
}

func TestASecondRequestWaitsThenReportsAConflict(t *testing.T) {
	e := fakeEngine(t, `echo '{}'`, func(c *engine.Config) { c.LockWait = 100 * time.Millisecond })
	release := make(chan struct{})
	held := make(chan struct{})
	go e.Transaction(context.Background(), func(*engine.Tx) engine.Envelope {
		close(held)
		<-release
		return engine.OKValue(nil)
	})
	<-held
	env := e.Do(context.Background(), "status", nil)
	close(release)
	if env.OK || env.Error.Kind != engine.KindConflict {
		t.Fatalf("want conflict, got %+v", env)
	}
	if env := e.Do(context.Background(), "status", nil); !env.OK {
		t.Fatalf("after the first finished: %+v", env.Error)
	}
}

func TestLocateMach(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	write := func(rel string, mode os.FileMode) string {
		path := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte("#!/bin/sh\n"), mode)
		return path
	}
	project := filepath.Join(dir, "project")
	installed := write("project/.factory/bin/mach", 0o755)
	if got, err := engine.LocateMach("", project); err != nil || got.Mach != installed || got.Install != "project" {
		t.Fatalf("the project's own mach: %+v %v", got, err)
	}
	other := write("elsewhere/mach", 0o755)
	if got, err := engine.LocateMach(other, project); err != nil || got.Mach != other || got.Install != "explicit" {
		t.Fatalf("--mach: %+v %v", got, err)
	}
	if _, err := engine.LocateMach(filepath.Join(dir, "missing"), project); err == nil {
		t.Fatal("a missing --mach must be an error")
	}
	if _, err := engine.LocateMach(write("text/mach", 0o644), project); err == nil {
		t.Fatal("a file that cannot be run must be an error")
	}
	if _, err := engine.LocateMach("", filepath.Join(dir, "nowhere")); err == nil || !strings.Contains(err.Error(), "--mach") {
		t.Fatalf("nothing found: %v", err)
	}
}

func TestFindProject(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	deep := filepath.Join(dir, "repo", "a", "b")
	os.MkdirAll(deep, 0o755)
	os.Mkdir(filepath.Join(dir, "repo", ".git"), 0o755)
	if got, _ := engine.FindProject(deep); got != filepath.Join(dir, "repo") {
		t.Fatalf("nearest .git: %s", got)
	}
	os.MkdirAll(filepath.Join(dir, "repo", "a", ".factory"), 0o755)
	if got, _ := engine.FindProject(deep); got != filepath.Join(dir, "repo", "a") {
		t.Fatalf("the tool folder wins over .git: %s", got)
	}
	cell := filepath.Join(dir, "repo", ".factory", "worktrees", "LOCAL-001", "repo", "src")
	os.MkdirAll(cell, 0o755)
	if got, _ := engine.FindProject(cell); got != filepath.Join(dir, "repo") {
		t.Fatalf("inside a cell: %s", got)
	}
}
