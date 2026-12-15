package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// githubWorld is a healthy project whose origin is on github.com, with a gh that logs what it is asked.
func githubWorld(t *testing.T, cfg map[string]any) (*world, string) {
	w := newWorld(t)
	w.healthy(cfg)
	w.p.Git("remote", "set-url", "origin", "https://"+secret+"@github.com/acme/widgets.git")
	return w, filepath.Join(t.TempDir(), "gh.log")
}

const allLabels = `[{"name":"mach:request"},{"name":"mach:slice"},{"name":"mach:ready"},{"name":"mach:building"},{"name":"mach:question"},{"name":"mach:shipped"}]`

func fakeGH(w *world, log, labels, permission, extra string) {
	w.fake("gh", fmt.Sprintf(`echo "$@" >> "%s"
%s
case "$1 $2" in
  "auth status") exit 0;;
  "label list") echo '%s'; exit 0;;
  "api user") echo octo; exit 0;;
esac
case "$2" in repos/*) echo %s; exit 0;; esac
exit 1`, log, extra, labels, permission))
}

func calls(log string) string { data, _ := os.ReadFile(log); return string(data) }

func TestRequests(t *testing.T) {
	t.Run("not shown without a github.com origin", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.healthy(nil)
		log := filepath.Join(t.TempDir(), "gh.log")
		fakeGH(w, log, allLabels, "write", "")
		_, rows, _ := w.doctor()
		for id := range rows {
			if strings.HasPrefix(id, "requests") || strings.HasPrefix(id, "merge.") || id == "ci" {
				t.Errorf("%s shown for another host", id)
			}
		}
		if calls(log) != "" {
			t.Errorf("gh was asked: %s", calls(log))
		}
	})
	t.Run("all good, and the sign-in asked once", func(t *testing.T) {
		t.Parallel()
		w, log := githubWorld(t, map[string]any{"tickets": map[string]any{"provider": "github"}})
		fakeGH(w, log, allLabels, "write", "")
		_, rows, ran := w.doctor()
		for _, id := range []string{"requests.signin", "requests.labels", "requests.permission", "tracker"} {
			if rows[id].Status != OK {
				t.Errorf("%s: %+v", id, rows[id])
			}
		}
		if n := strings.Count(calls(log), "auth status"); n != 1 {
			t.Errorf("auth status asked %d times", n)
		}
		if strings.Contains(ran.Stdout, secret) || !strings.Contains(rows["requests.signin"].Detail, "acme/widgets") {
			t.Error("the origin's credential was shown, or the repository was not named")
		}
	})
	t.Run("an account an enterprise manages has an underscore in its name", func(t *testing.T) {
		t.Parallel()
		w, log := githubWorld(t, map[string]any{"tickets": map[string]any{"provider": "github"}})
		fakeGH(w, log, allLabels, "admin", `case "$1 $2" in "api user") echo CVL288_cof; exit 0;; esac`)
		_, rows, _ := w.doctor()
		if rows["requests.permission"].Status != OK || !strings.Contains(calls(log), "collaborators/CVL288_cof/permission") {
			t.Errorf("requests.permission: %+v\n%s", rows["requests.permission"], calls(log))
		}
	})
	t.Run("missing labels warn with one create line each and create none", func(t *testing.T) {
		t.Parallel()
		w, log := githubWorld(t, nil)
		fakeGH(w, log, `[{"name":"mach:slice"}]`, "write", "")
		_, rows, _ := w.doctor("--fix")
		c := rows["requests.labels"]
		if c.Status != Warn || strings.Count(c.Fix, "gh label create") != 5 || !strings.Contains(c.Fix, "gh label create mach:request --repo acme/widgets") {
			t.Errorf("%+v", c)
		}
		if strings.Contains(calls(log), "label create") {
			t.Error("a label was created")
		}
	})
	t.Run("read permission warns", func(t *testing.T) {
		t.Parallel()
		w, log := githubWorld(t, nil)
		fakeGH(w, log, allLabels, "read", "")
		if _, rows, _ := w.doctor(); rows["requests.permission"].Status != Warn {
			t.Errorf("%+v", rows["requests.permission"])
		}
	})
	t.Run("a monitoring account needs a numeric id", func(t *testing.T) {
		t.Parallel()
		w, log := githubWorld(t, map[string]any{"tickets": map[string]any{"provider": "local", "github": map[string]any{
			"monitor_accounts": []any{map[string]any{"login": "sentry-bot", "kind": "sentry"}}}}})
		fakeGH(w, log, allLabels, "write", "")
		_, rows, _ := w.doctor()
		if c := rows["requests.monitors"]; c.Status != Fail || !strings.Contains(c.Fix, `"id": 12345`) {
			t.Errorf("%+v", c)
		}
		w.config(map[string]any{"adr": map[string]any{"required_topics": []string{}}, "tickets": map[string]any{"github": map[string]any{
			"monitor_accounts": []any{map[string]any{"login": "sentry-bot", "id": 42}}}}})
		if _, rows, _ = w.doctor(); rows["requests.monitors"].Status != OK {
			t.Errorf("%+v", rows["requests.monitors"])
		}
	})
	t.Run("signed out: nothing more is asked", func(t *testing.T) {
		t.Parallel()
		w, log := githubWorld(t, nil)
		w.fake("gh", `echo "$@" >> "`+log+`"; exit 1`)
		_, rows, _ := w.doctor()
		if rows["requests.signin"].Status != Warn || rows["requests.labels"].Status != NotChecked || rows["requests.labels"].Fix == "" {
			t.Errorf("%+v %+v", rows["requests.signin"], rows["requests.labels"])
		}
		if strings.Contains(calls(log), "label list") {
			t.Error("labels were asked for without a sign-in")
		}
	})
}

func TestTheMergeMethodForATeam(t *testing.T) {
	cases := []struct {
		writers, status, says string
	}{
		{"1", OK, "only one person can push"},
		{"3", Warn, "3 people can push to acme/widgets"},
		{"oops", NotChecked, "could not be read"},
	}
	for _, c := range cases {
		t.Run(c.writers, func(t *testing.T) {
			t.Parallel()
			w, log := githubWorld(t, nil)
			fakeGH(w, log, allLabels, "write", `case "$2" in repos/*/collaborators?per_page=100) echo `+c.writers+`; exit 0;; esac`)
			_, rows, _ := w.doctor()
			got := rows["merge.method"]
			if got.Status != c.status || !strings.Contains(got.Detail, c.says) {
				t.Errorf("%+v", got)
			}
			if got.Status == Warn && !strings.Contains(got.Fix, `merge.method to "pr"`) {
				t.Errorf("%+v", got)
			}
		})
	}
	t.Run("pr has no method row", func(t *testing.T) {
		t.Parallel()
		w, log := githubWorld(t, map[string]any{"merge": map[string]any{"method": "pr"}})
		fakeGH(w, log, allLabels, "write", "")
		if _, rows, _ := w.doctor(); rows["merge.method"].ID != "" {
			t.Errorf("%+v", rows["merge.method"])
		}
	})
}

func TestMergeProtection(t *testing.T) {
	cases := []struct {
		name, extra, status, says string
	}{
		{"up to date and checks", `case "$2" in */protection/required_status_checks) echo '{"strict": true, "contexts": ["ci"]}'; exit 0;; esac`, OK, "requires main to be up to date"},
		{"a ruleset", `case "$2" in */rules/branches/*) echo '[{"type":"required_status_checks","parameters":{"strict_required_status_checks_policy":true,"required_status_checks":[{"context":"ci"}]}}]'; exit 0;; esac`, OK, "(a ruleset)"},
		{"not up to date", `case "$2" in */protection/required_status_checks) echo '{"strict": false, "contexts": ["ci"]}'; exit 0;; esac`, Warn, "does not require branches to be up to date"},
		{"not protected", `case "$2" in */protection/required_status_checks) echo '{"message":"Branch not protected"}'; exit 1;; esac`, Warn, "is not protected"},
		{"cannot be read", `case "$2" in */protection/required_status_checks) echo '{"message":"Not Found"}'; exit 1;; esac`, NotChecked, "needs admin access"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w, log := githubWorld(t, nil)
			fakeGH(w, log, allLabels, "write", c.extra)
			_, rows, _ := w.doctor()
			got := rows["merge.protection"]
			if got.Status != c.status || !strings.Contains(got.Detail, c.says) || (got.Status != OK && !strings.Contains(got.Fix, "protect main")) {
				t.Errorf("%+v", got)
			}
		})
	}
	t.Run("merge.into names the branch", func(t *testing.T) {
		t.Parallel()
		w, log := githubWorld(t, map[string]any{"merge": map[string]any{"into": "develop"}})
		fakeGH(w, log, allLabels, "write", "")
		_, rows, _ := w.doctor()
		if got := rows["merge.protection"]; got.Title != "Merge protection on develop" || !strings.Contains(calls(log), "branches/develop") {
			t.Errorf("%+v", got)
		}
	})
}

func TestTheLatestCI(t *testing.T) {
	t.Parallel()
	w, log := githubWorld(t, nil)
	runs := `[{"workflowName":"tests","status":"completed","conclusion":"failure","url":"https://github.com/acme/widgets/actions/runs/1","createdAt":"2026-12-03T10:00:00Z"},` +
		`{"workflowName":"tests","status":"completed","conclusion":"success","url":"https://github.com/acme/widgets/actions/runs/0","createdAt":"2026-12-02T10:00:00Z"},` +
		`{"workflowName":"lint","status":"completed","conclusion":"success","url":"x","createdAt":"2026-12-03T10:00:00Z"}]`
	fakeGH(w, log, allLabels, "write", `case "$1" in run) echo '`+runs+`'; exit 0;; esac`)
	_, rows, _ := w.doctor()
	got := rows["ci"]
	if got.Status != Warn || !strings.Contains(got.Detail, "tests (failure, 2026-12-03): https://github.com/acme/widgets/actions/runs/1") ||
		strings.Contains(got.Detail, "lint") || got.Fix == "" {
		t.Errorf("%+v", got)
	}
}

func TestTheGitHubAddressForms(t *testing.T) {
	t.Parallel()
	for url, want := range map[string]string{
		"https://github.com/acme/widgets.git":         "acme/widgets",
		"https://token@github.com/acme/widgets":       "acme/widgets",
		"git@github.com:acme/widgets.git":             "acme/widgets",
		"ssh://git@github.com:22/acme/widgets.git":    "acme/widgets",
		"https://gitlab.com/acme/widgets.git":         "",
		"https://github.com/acme/widgets/extra/thing": "",
		"https://github.com/acme/wid gets":            "",
	} {
		if got := repoOf(url); got != want {
			t.Errorf("%s: %q, want %q", url, got, want)
		}
	}
}

func TestTheScreenCheck(t *testing.T) {
	t.Parallel()
	asked := 0
	browser := func(can bool, words string) func(context.Context, string, string, []string, time.Duration) (bool, string, error) {
		return func(context.Context, string, string, []string, time.Duration) (bool, string, error) {
			asked++
			return can, words, nil
		}
	}
	t.Run("a browser that cannot start is a note", func(t *testing.T) {
		w := newWorld(t)
		w.healthy(map[string]any{"app_type": "web"})
		w.needs.Browser = browser(false, "no browser was found")
		s := w.session(Options{})
		rows := s.checkScreen(context.Background())
		if len(rows) != 1 || rows[0].Status != OK || !strings.Contains(rows[0].Detail, "(No browser was found.)") {
			t.Errorf("%+v", rows)
		}
		w.config(map[string]any{"app_type": "web", "verify": map[string]any{"screen_evidence": "require"}})
		s = w.session(Options{})
		if rows = s.checkScreen(context.Background()); !strings.Contains(rows[0].Detail, "wait for a person at verification") {
			t.Errorf("%+v", rows)
		}
	})
	t.Run("skipped when it cannot matter", func(t *testing.T) {
		w := newWorld(t)
		w.healthy(nil)
		w.needs.Browser = browser(true, "")
		before := asked
		if rows := w.session(Options{}).checkScreen(context.Background()); rows != nil {
			t.Errorf("a project with no app type: %+v", rows)
		}
		w.config(map[string]any{"app_type": "web", "verify": map[string]any{"screen_evidence": "never"}})
		if rows := w.session(Options{}).checkScreen(context.Background()); rows[0].Status != OK || !strings.Contains(rows[0].Detail, "'never'") {
			t.Errorf("%+v", rows)
		}
		w.config(map[string]any{"app_type": "desktop"})
		if rows := w.session(Options{}).checkScreen(context.Background()); rows != nil {
			t.Errorf("a desktop app: %+v", rows)
		}
		if asked != before {
			t.Error("a browser was started where it could not matter")
		}
	})
}

func TestManagedSettings(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	s := w.session(Options{})
	s.needs.Sideload = func(func(string) string) (string, []string) {
		return "/etc/claude-code/managed-settings.json", []string{"/etc/claude-code/managed-settings.json"}
	}
	got := s.checkManagedSettings()[0]
	if got.ID != "managed_settings" || got.Status != Warn || !strings.Contains(got.Detail, "--plugin-dir") ||
		!strings.Contains(got.Detail, "still do the work from this conversation, through the belt workflow") || !strings.Contains(got.Fix, "managed settings") {
		t.Errorf("%+v", got)
	}
	s.needs.Sideload = func(func(string) string) (string, []string) {
		return "", []string{"/etc/claude-code/managed-settings.json"}
	}
	if got = s.checkManagedSettings()[0]; got.Status != OK {
		t.Errorf("%+v", got)
	}
	s.needs.Sideload = func(func(string) string) (string, []string) { return "", nil }
	if got = s.checkManagedSettings()[0]; got.Status != OK || !strings.Contains(got.Detail, "No managed settings file") {
		t.Errorf("%+v", got)
	}
}

func TestTheSessionCheck(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	s := w.session(Options{})
	if got := s.checkSession(context.Background())[0]; got.Status != NotChecked {
		t.Errorf("outside Claude Code: %+v", got)
	}
	w.p.Env["CLAUDECODE"] = "1"
	s.needs.Session = func(context.Context, func(string) string) SessionFound { return SessionFound{By: "environment"} }
	if got := s.checkSession(context.Background())[0]; got.Status != OK || !strings.Contains(got.Detail, "CLAUDE_PID") || !strings.Contains(got.Detail, "could not be read") {
		t.Errorf("%+v", got)
	}
	s.needs.Session = func(context.Context, func(string) string) SessionFound { return SessionFound{} }
	if got := s.checkSession(context.Background())[0]; got.Status != Warn || !strings.Contains(got.Detail, "this conversation runs the Factory") || !strings.Contains(got.Fix, "/mach factory start") {
		t.Errorf("%+v", got)
	}
}

func TestExecutionsThatCannotStart(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	s := w.session(Options{})
	if rows := s.checkExecutionsStart(); rows != nil {
		t.Errorf("nothing recorded: %+v", rows)
	}
	s.needs.CannotStart = func(string, func(string) string, time.Time) *CannotStart {
		return &CannotStart{Code: "not-signed-in", Why: "Claude Code is not signed in on this machine.", At: "2026-12-03T09:15:02+00:00"}
	}
	got := s.checkExecutionsStart()[0]
	if got.Status != Warn || !strings.Contains(got.Detail, "(2026-12-03 09:15): Claude Code is not signed in") || !strings.Contains(got.Fix, "/mach factory start") {
		t.Errorf("%+v", got)
	}
}

func TestBackground(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	in := Input{Project: w.p.Dir, Env: func(n string) string { return w.p.Env[n] }, Environ: w.p.Environ(), Now: w.p.Now}
	ctx := context.Background()
	if got, err := Background(ctx, in, w.needs); err != nil || !got.CanRun {
		t.Fatalf("%+v %v", got, err)
	}
	n := w.needs
	n.Sideload = func(func(string) string) (string, []string) { return "/Library/managed-settings.json", nil }
	if got, _ := Background(ctx, in, n); got.CanRun || got.Code != PluginDirRefused || !strings.Contains(got.Why, "--plugin-dir") {
		t.Errorf("%+v", got)
	}
	n = w.needs
	n.CannotStart = func(string, func(string) string, time.Time) *CannotStart {
		return &CannotStart{Code: "not-signed-in", Why: "Not signed in.", SeenIn: "check"}
	}
	if got, _ := Background(ctx, in, n); got.CanRun || got.Code != "not-signed-in" || got.SeenIn != "check" {
		t.Errorf("%+v", got)
	}
	w.program(machPath, "exit 1")
	if got, _ := Background(ctx, in, w.needs); got.CanRun || got.Code != NoMach || !strings.Contains(got.Why, "install.sh") {
		t.Errorf("%+v", got)
	}
	os.Remove(filepath.Join(w.bin, "claude"))
	if got, _ := Background(ctx, in, w.needs); got.Code != NoClaude {
		t.Errorf("%+v", got)
	}
	n = w.needs
	n.CannotStart = nil
	if _, err := Background(ctx, in, n); err == nil || !strings.Contains(err.Error(), "not joined") {
		t.Errorf("an unsupplied need: %v", err)
	}
}

func TestTheModelsRow(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	var gotMode string
	var gotAuto bool
	found := ModelsFound{}
	w.needs.Models = func(_ context.Context, ask ModelsAsk) (ModelsFound, error) {
		gotMode, gotAuto = ask.Mode, ask.Automatic
		return found, nil
	}
	check := func(opts Options) Row { return w.session(opts).checkModels(context.Background())[0] }

	found = ModelsFound{NotChecked: "skipped"}
	if got := check(Options{Models: "skip"}); got.Status != NotChecked || gotMode != "skip" || !strings.Contains(got.Fix, "--models") {
		t.Errorf("%+v %s", got, gotMode)
	}
	w.p.Env["MACH_MODEL_CHECK"] = "off"
	if check(Options{Models: "ask"}); gotMode != "skip" {
		t.Errorf("MACH_MODEL_CHECK=off asked: %s", gotMode)
	}
	w.p.Env["MACH_MODEL_CHECK"] = ""
	if check(Options{}); gotMode != "" || !gotAuto {
		t.Errorf("an installed project asks by itself: %q %v", gotMode, gotAuto)
	}
	if check(Options{Quick: true}); gotMode != "skip" {
		t.Error("a quick look asked a model")
	}
	found = ModelsFound{At: "2026-12-04T09:00:00Z", Answered: []string{"opus", "sonnet", "haiku"}, Changes: []string{"planning now runs on opus instead of fable, because this account cannot use it"},
		Until: "2026-12-11T09:00:00Z"}
	if got := check(Options{Models: "ask"}); got.Status != OK || !strings.Contains(got.Detail, "Checked 2026-12-04: opus, sonnet, haiku answered. On this machine planning now runs on opus") ||
		!strings.Contains(got.Detail, ".factory/config.json is unchanged") {
		t.Errorf("%+v", got)
	}
	found.Stays = []string{"build stays on opus, because no other model was found that this account can use"}
	if got := check(Options{}); got.Status != Warn || got.Fix == "" {
		t.Errorf("%+v", got)
	}
	// No model answered in time: inside Claude Code the row sends the person to a terminal, where the sandbox is not around it.
	found = ModelsFound{NotChecked: "it did not answer within 60 seconds"}
	w.p.Env["CLAUDECODE"] = ""
	if got := check(Options{Models: "ask"}); got.Status != NotChecked || strings.Contains(got.Fix, "terminal") {
		t.Errorf("outside Claude Code: %+v", got)
	}
	w.p.Env["CLAUDECODE"] = "1"
	if got := check(Options{Models: "ask"}); got.Status != NotChecked || !strings.Contains(got.Fix, ".factory/bin/mach doctor --models in a terminal") {
		t.Errorf("inside Claude Code: %+v", got)
	}
	w.p.Env["CLAUDECODE"] = ""
	w.needs.Models = func(context.Context, ModelsAsk) (ModelsFound, error) {
		return ModelsFound{}, errors.New("broken")
	}
	if got := check(Options{}); got.Status != NotChecked {
		t.Errorf("%+v", got)
	}
}

func TestTheSlowestTestFilesFromTheRecords(t *testing.T) {
	slow := map[string]any{"seconds": 61, "files": []any{
		map[string]any{"file": "scripts/working-copy.test.ts", "seconds": 14}, map[string]any{"file": "scripts/lint.test.ts", "seconds": 12},
		map[string]any{"file": "scripts/format.test.ts", "seconds": 8}, map[string]any{"file": "src/a.test.ts", "seconds": 1}}}
	records := func(w *world) {
		with := func(extra map[string]any) map[string]any {
			out := map[string]any{}
			for k, v := range slow {
				out[k] = v
			}
			for k, v := range extra {
				out[k] = v
			}
			return out
		}
		w.p.Record(".factory/worktrees/LOCAL-002/build.json", map[string]any{"whole_suite": map[string]any{"slowest": with(map[string]any{"at": "2026-12-02T10:00:00+00:00"})}})
		w.p.Record(".factory/worktrees/LOCAL-003/build-report.json", map[string]any{"finished_at": "2026-12-03T10:00:00+00:00", "tests": map[string]any{"slowest": slow}})
		line, _ := json.Marshal(map[string]any{"ticket_id": "LOCAL-001", "closed_at": "2026-12-01T10:00:00+00:00", "slow_tests": slow})
		w.p.Write(".factory/archive/runs.jsonl", string(line)+"\n")
	}
	t.Run("the share and the exact setting, never written", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.healthy(map[string]any{"build": map[string]any{"suite": "checkpoints"}})
		records(w)
		before := w.p.Read(".factory/config.json")
		_, rows, _ := w.doctor("--fix", "--quick")
		got := rows["tests.slow"]
		if got.Status != Warn || !strings.Contains(got.Detail, "From the last whole run of 3 tickets") ||
			!strings.Contains(got.Detail, "`scripts/working-copy.test.ts`: 14 s of 61 s (23%, in 3 of 3 runs)") ||
			!strings.Contains(got.Fix, `"heavy_tests":["scripts/working-copy.test.ts","scripts/lint.test.ts","scripts/format.test.ts"]`) ||
			!strings.Contains(got.Fix, "MACH never changes this setting itself.") || strings.Contains(got.Detail+got.Fix, "—") {
			t.Errorf("%+v", got)
		}
		if w.p.Read(".factory/config.json") != before {
			t.Error("the setting was written")
		}
	})
	t.Run("files already listed are not suggested again", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.healthy(map[string]any{"build": map[string]any{"heavy_tests": []any{"scripts/*.test.ts"}}})
		records(w)
		_, rows, _ := w.doctor("--quick")
		if got := rows["tests.slow"]; got.Status != OK || !strings.Contains(got.Detail, "`scripts/working-copy.test.ts`: 14 s of 61 s") {
			t.Errorf("%+v", got)
		}
	})
	t.Run("no row without a recorded run", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.healthy(nil)
		if _, rows, _ := w.doctor("--quick"); rows["tests.slow"].ID != "" {
			t.Errorf("%+v", rows["tests.slow"])
		}
	})
}

func TestARowForEachCommandThatDefeatsItsCaches(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(map[string]any{"build": map[string]any{"commands": map[string]any{"test": "pytest --cache-clear tests", "build": "make build"}}})
	w.fake("pytest", "exit 0")
	_, rows, _ := w.doctor("--quick")
	got := rows["commands.caches.test"]
	if got.Status != Warn || !strings.Contains(got.Detail, "Nothing is refused because of this.") ||
		!strings.Contains(got.Fix, "(build.commands.test in .factory/config.json)") || !strings.Contains(got.Fix, "needs none of these flags") {
		t.Errorf("%+v", got)
	}
	if _, ok := rows["commands.caches.build"]; ok {
		t.Error("a row for a command with nothing to say")
	}
}

func TestWorktreesGitLists(t *testing.T) {
	ticket := func(w *world, name, stage string) string {
		folder := w.p.Path(".factory/worktrees", name)
		w.p.Git("worktree", "add", "-q", "-b", "mach/"+name, filepath.Join(folder, "repo"))
		if stage != "" {
			w.p.Record(filepath.Join(".factory/worktrees", name, "cell.json"), map[string]any{"ticket_id": name, "stage": stage, "isolation": "worktree"})
		}
		return folder
	}
	setup := func(t *testing.T) *world {
		w := newWorld(t)
		w.p.Write(".gitignore", ".factory/\n.claude/\n")
		w.p.Commit("ignore")
		return w
	}
	found := func(w *world) Row { return w.session(Options{}).checkWorktreeCount()[0] }
	t.Run("none and open tickets are fine", func(t *testing.T) {
		t.Parallel()
		w := setup(t)
		if got := found(w); got.Status != OK || got.Detail != "Git lists no worktree besides the project." {
			t.Errorf("%+v", got)
		}
		ticket(w, "LOCAL-001", "building")
		if got := found(w); got.Status != OK || got.Fix != "" ||
			!strings.Contains(got.Detail, "Git lists 1 worktree besides the project: 1 open ticket (1 worktree, lanes included).") {
			t.Errorf("%+v", got)
		}
	})
	t.Run("a merged ticket, a leftover and someone else's are each named", func(t *testing.T) {
		t.Parallel()
		w := setup(t)
		ticket(w, "LOCAL-001", "merged")
		left := ticket(w, "LOCAL-002", "")
		other := w.p.Path(".claude/worktrees/agent-1")
		w.p.Git("worktree", "add", "-q", "-b", "agent-1", other)
		got := found(w)
		for _, says := range []string{"1 merged ticket waiting for cleanup (LOCAL-001)", "1 under .factory/worktrees with no ticket", "1 that MACH did not make"} {
			if !strings.Contains(got.Detail, says) {
				t.Errorf("%q not in %s", says, got.Detail)
			}
		}
		if got.Status != Warn || !strings.Contains(got.Fix, "/mach LOCAL-001 carries on to cleanup.") ||
			!strings.Contains(got.Fix, "git worktree remove --force "+filepath.Join(left, "repo")) {
			t.Errorf("%+v", got)
		}
		if !isDir(other) || !isDir(filepath.Join(left, "repo")) {
			t.Error("something was removed")
		}
	})
	t.Run("a record whose folder is gone is dropped", func(t *testing.T) {
		t.Parallel()
		w := setup(t)
		os.RemoveAll(ticket(w, "LOCAL-003", "building"))
		if got := found(w); got.Status != OK || !strings.Contains(got.Detail, "MACH dropped 1 record whose folder was gone.") {
			t.Errorf("%+v", got)
		}
		if n := len(strings.Split(strings.TrimSpace(w.p.Git("worktree", "list")), "\n")); n != 1 {
			t.Errorf("%d worktrees listed", n)
		}
	})
	t.Run("many warn before the sandbox fails", func(t *testing.T) {
		t.Parallel()
		w := setup(t)
		base := t.TempDir()
		for i := range worktreesWarn {
			w.p.Git("worktree", "add", "-q", "--detach", filepath.Join(base, fmt.Sprintf("w%d", i)))
		}
		if got := found(w); got.Status != Warn || !strings.Contains(got.Detail, "That is many") || !strings.Contains(got.Fix, "git worktree remove <folder>") {
			t.Errorf("%+v", got)
		}
	})
}

// Ticket workspaces, with a sandbox that protects the project's Git folders imitated by making them read-only.
func TestTicketWorkspaces(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only folder refuses nothing here")
	}
	setup := func(t *testing.T, isolation string) (*world, func(string)) {
		w := newWorld(t)
		w.p.Write(".gitignore", ".factory/\n")
		w.p.Write(".claude/settings.json", "{}\n")
		w.p.Commit("init")
		os.MkdirAll(w.p.Path(".factory/worktrees"), 0o755)
		if isolation != "" {
			w.config(map[string]any{"workspace": map[string]any{"isolation": isolation}})
		}
		var locked []string
		t.Cleanup(func() {
			for _, p := range locked {
				os.Chmod(p, 0o755)
			}
		})
		return w, func(rel string) {
			path := w.p.Path(rel)
			os.MkdirAll(path, 0o755)
			os.Chmod(path, 0o555)
			locked = append(locked, path)
		}
	}
	state := func(w *world) string {
		entries, _ := os.ReadDir(w.p.Path(".factory/worktrees"))
		admin, _ := os.ReadDir(w.p.Path(".git/worktrees"))
		return w.p.Git("for-each-ref") + w.p.Git("worktree", "list", "--porcelain") + fmt.Sprint(len(entries), len(admin))
	}
	checked := func(t *testing.T, w *world) Row {
		before := state(w)
		got := w.session(Options{}).checkWorkspace()[0]
		if after := state(w); after != before {
			t.Errorf("the probe left something behind:\n%s\n%s", before, after)
		}
		return got
	}
	remembered := func(w *world) bool { return w.p.Exists(".factory/local/workspace.json") }
	t.Run("a worktree works", func(t *testing.T) {
		t.Parallel()
		w, _ := setup(t, "")
		got := checked(t, w)
		if got.Status != OK || !strings.HasSuffix(got.Detail, " makes each ticket's workspace as a Git worktree, without the .claude folder and .mcp.json.") || remembered(w) {
			t.Errorf("%+v", got)
		}
	})
	t.Run("a refused worktree and a clone that works is ok and recorded once, and cleared when worktrees work again", func(t *testing.T) {
		t.Parallel()
		w, lock := setup(t, "")
		lock(".git/worktrees")
		got := checked(t, w)
		if got.Status != OK || got.Fix != "" || !strings.HasPrefix(got.Detail, "Git could not make a worktree here (") ||
			!strings.Contains(got.Detail, "Nothing needs doing.") || !remembered(w) {
			t.Errorf("%+v", got)
		}
		record := w.p.Read(".factory/local/workspace.json")
		again := checked(t, w)
		if again.Detail != "Git cannot make a worktree here, so MACH keeps each ticket's work in its own clone under .factory/worktrees, "+
			"without the .claude folder and .mcp.json. Nothing needs doing." || w.p.Read(".factory/local/workspace.json") != record {
			t.Errorf("%+v", again)
		}
		os.Chmod(w.p.Path(".git/worktrees"), 0o755)
		got = checked(t, w)
		if got.Status != OK || !strings.HasSuffix(got.Detail, "it can now, so new tickets get a worktree again.") || remembered(w) {
			t.Errorf("%+v", got)
		}
	})
	t.Run("both refused fail with Git's words and never suggest the setting that is on", func(t *testing.T) {
		t.Parallel()
		w, lock := setup(t, "")
		lock(".git/worktrees")
		lock(".factory/worktrees")
		got := checked(t, w)
		if got.Status != Fail || !strings.HasPrefix(got.Detail, "Git could neither make a worktree here (") || !strings.Contains(got.Detail, ") nor a clone for a ticket (") {
			t.Errorf("%+v", got)
		}
		if strings.Contains(got.Fix, "git config extensions.worktreeConfig true") || !strings.Contains(got.Fix, "is already on in this repository") {
			t.Errorf("the fix suggests what is already done: %s", got.Fix)
		}
		if remembered(w) {
			t.Error("recorded")
		}
	})
	t.Run("worktree forced and refused names the setting and what works", func(t *testing.T) {
		t.Parallel()
		w, lock := setup(t, "worktree")
		lock(".git/worktrees")
		got := checked(t, w)
		if got.Status != Fail || !strings.Contains(got.Detail, `and workspace.isolation is "worktree", so no ticket can be opened. A clone for each ticket works here.`) ||
			!strings.HasPrefix(got.Fix, `Set workspace.isolation to "auto" or "clone" in .factory/config.json`) || remembered(w) {
			t.Errorf("%+v", got)
		}
	})
	t.Run("clone forced makes and removes a clone", func(t *testing.T) {
		t.Parallel()
		w, _ := setup(t, "clone")
		got := checked(t, w)
		if got.Status != OK || !strings.Contains(got.Detail, `its own clone under .factory/worktrees, without the .claude folder and .mcp.json, as workspace.isolation "clone" says.`) || remembered(w) {
			t.Errorf("%+v", got)
		}
	})
}

// Where an organization switches Claude Code's workflows off, the doctor says so and that the work still runs in
// parallel from the conversation; where it does not, the row is not shown at all.
func TestWorkflowsSwitchedOffIsSaidOnlyThen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	w.needs.Workflows = func(func(string) string) string { return "" }
	if rows := w.session(Options{}).checkWorkflows(); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
	w.needs.Workflows = func(func(string) string) string {
		return "/Library/Application Support/ClaudeCode/managed-settings.json"
	}
	rows := w.session(Options{}).checkWorkflows()
	if len(rows) != 1 || rows[0].Status != Warn || !strings.Contains(rows[0].Detail, "at the same time") || !strings.Contains(rows[0].Fix, "Nothing to fix") {
		t.Fatalf("%+v", rows)
	}
}

func TestMergedTicketsOnlyOnThisComputer(t *testing.T) {
	t.Run("warns with the tickets and what to do", func(t *testing.T) {
		t.Parallel()
		w, log := githubWorld(t, nil)
		fakeGH(w, log, allLabels, "write", "")
		w.p.Git("update-ref", "refs/remotes/origin/main", "HEAD")
		for _, id := range []string{"13", "16"} {
			w.p.Git("checkout", "--quiet", "-b", "t-"+id)
			w.p.Write("work-"+id+".txt", id+"\n")
			w.p.Commit("Work on " + id)
			w.p.Git("checkout", "--quiet", "main")
			w.p.Git("merge", "--quiet", "--no-ff", "-m", "Merge "+id+": A change", "t-"+id)
		}
		_, rows, _ := w.doctor()
		got := rows["merge.unpushed"]
		if got.Status != Warn || got.Detail != "2 merged tickets (13, 16) are on main on this computer and not on GitHub." ||
			!strings.Contains(got.Fix, "Push main, or open a pull request for it") {
			t.Errorf("%+v", got)
		}
	})
	t.Run("ok when origin has them", func(t *testing.T) {
		t.Parallel()
		w, log := githubWorld(t, nil)
		fakeGH(w, log, allLabels, "write", "")
		w.p.Git("update-ref", "refs/remotes/origin/main", "HEAD")
		if _, rows, _ := w.doctor(); rows["merge.unpushed"].Status != OK {
			t.Errorf("%+v", rows["merge.unpushed"])
		}
	})
	t.Run("no row with merge.method pr", func(t *testing.T) {
		t.Parallel()
		w, log := githubWorld(t, map[string]any{"merge": map[string]any{"method": "pr"}})
		fakeGH(w, log, allLabels, "write", "")
		w.p.Git("update-ref", "refs/remotes/origin/main", "HEAD")
		if _, rows, _ := w.doctor(); rows["merge.unpushed"].ID != "" {
			t.Errorf("%+v", rows["merge.unpushed"])
		}
	})
}
