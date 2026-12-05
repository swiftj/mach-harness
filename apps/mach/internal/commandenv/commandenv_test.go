package commandenv

import (
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mach/internal/store"
	"mach/internal/testkit"
)

// world is a person's home and a project, with nothing of the machine's own environment in them.
type world struct {
	t       *testing.T
	home    string
	project string
	person  map[string]string
}

func newWorld(t *testing.T) *world {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, home: filepath.Join(top, "home"), project: filepath.Join(top, "project")}
	for _, d := range []string{w.home, w.project} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w.person = map[string]string{"HOME": w.home, "PATH": "/usr/bin:/bin", "TMPDIR": filepath.Join(top, "tmp"),
		"XDG_CACHE_HOME": filepath.Join(w.home, ".cache"), "XDG_CONFIG_HOME": filepath.Join(w.home, ".config"),
		"XDG_DATA_HOME": filepath.Join(w.home, ".local", "share")}
	return w
}

func (w *world) write(dir string, files map[string]string) {
	w.t.Helper()
	for name, text := range files {
		if err := store.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w *world) settings(env string) {
	w.write(w.project, map[string]string{".factory/config.json": `{"commands": {"env": ` + env + `}}`})
}

// sandbox makes folder readable and not writable, as the sandbox refuses it.
func (w *world) sandbox(folder string) {
	w.t.Helper()
	if os.Geteuid() == 0 {
		w.t.Skip("as root, a read-only folder refuses nothing")
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		w.t.Fatal(err)
	}
	_ = os.Chmod(folder, 0o555)
	w.t.Cleanup(func() { _ = os.Chmod(folder, 0o755) })
}

// run is one station run's environment maker.
func (w *world) run() *Env {
	var list []string
	for k, v := range w.person {
		list = append(list, k+"="+v)
	}
	return New(w.project, list, func() time.Time { return time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC) })
}

func asMap(environ []string) map[string]string {
	m := map[string]string{}
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

func (w *world) environment(e *Env, command, work string) (map[string]string, []string) {
	argv := strings.Fields(command)
	environ, rest := e.For(work, argv)
	return asMap(environ), rest
}

// plain is the person's environment with only MACH's own values added.
func (w *world) plain(e *Env, work string) map[string]string {
	if work == "" {
		work = w.project
	}
	n := e.CheckoutNumber(work)
	m := maps.Clone(w.person)
	m["PYTHONDONTWRITEBYTECODE"], m[IndexVariable], m[PortVariable] = "1", strconv.Itoa(n), strconv.Itoa(PortBase(n))
	return m
}

func sameEnv(t *testing.T, got, want map[string]string) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Errorf("environment\n got %v\nwant %v", got, want)
	}
}

func (w *world) cache(key string) string { return filepath.Join(w.project, ".factory", "cache", key) }

// tests/test_command_env.py::WritableCacheTest

func TestWithAWritableCacheTheEnvironmentIsThePersonsPlusMACHsOwn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"package.json": "{}", "go.mod": "module x\n", "requirements.txt": "", "build.gradle": "",
		"pom.xml": "<project/>", "Gemfile": "", "composer.json": "{}", "app.csproj": "<Project/>", "poetry.lock": "", "uv.lock": "", "yarn.lock": ""})
	e := w.run()
	env, argv := w.environment(e, "npm test", "")
	sameEnv(t, env, w.plain(e, ""))
	if strings.Join(argv, " ") != "npm test" || len(e.Moved()) != 0 || len(e.Notices()) != 0 {
		t.Errorf("argv %v moved %v", argv, e.Moved())
	}
	if _, err := os.Stat(filepath.Join(w.project, ".factory")); err == nil {
		t.Error("no cache folder is made when nothing is moved")
	}
}

func TestTheProbeLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"package.json": "{}"})
	_ = os.Mkdir(filepath.Join(w.home, ".npm"), 0o755)
	w.environment(w.run(), "npm test", "")
	if entries, _ := os.ReadDir(filepath.Join(w.home, ".npm")); len(entries) != 0 {
		t.Error(entries)
	}
	w.write(w.project, map[string]string{"go.mod": "module x\n"})
	w.environment(w.run(), "go test", "")
	if exists(filepath.Join(w.home, "go")) || exists(filepath.Join(w.run().UserCache(), "go-build")) {
		t.Error("a folder made to test it is removed again")
	}
}

// tests/test_command_env.py::UnwritableCacheTest

func TestNpmIsPointedIntoTheProject(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"package.json": "{}"})
	w.sandbox(filepath.Join(w.home, ".npm"))
	e := w.run()
	env, _ := w.environment(e, "npm test", "")
	if env["npm_config_cache"] != w.cache("npm") || !isDir(w.cache("npm")) {
		t.Fatal(env["npm_config_cache"])
	}
	ignore, _ := os.ReadFile(filepath.Join(w.project, ".factory", "cache", ".gitignore"))
	if lines := strings.Split(strings.TrimSpace(string(ignore)), "\n"); lines[len(lines)-1] != "*" {
		t.Error(string(ignore))
	}
	delete(env, "npm_config_cache")
	sameEnv(t, env, w.plain(e, ""))
	notices := e.Notices()
	if len(notices) != 1 {
		t.Fatal(notices)
	}
	for _, words := range []string{"npm: its usual cache at", "cannot be written from here, as when Claude Code runs in a sandbox",
		"npm_config_cache at .factory/cache/npm"} {
		if !strings.Contains(notices[0], words) {
			t.Errorf("%q not in %q", words, notices[0])
		}
	}
}

func TestACacheFolderThatDoesNotExistInAHomeThatCannotBeWritten(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"package.json": "{}"})
	w.sandbox(w.home)
	if env, _ := w.environment(w.run(), "npm test", ""); env["npm_config_cache"] != w.cache("npm") {
		t.Error(env["npm_config_cache"])
	}
}

func TestAnNpmrcCacheIsTheOneTested(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"package.json": "{}", ".npmrc": "cache=~/elsewhere\n"})
	w.sandbox(filepath.Join(w.home, ".npm"))
	_ = os.Mkdir(filepath.Join(w.home, "elsewhere"), 0o755)
	if env, _ := w.environment(w.run(), "npm test", ""); env["npm_config_cache"] != "" {
		t.Error("the cache the person chose can be written, so nothing is set")
	}
}

func TestOnlyToolsTheProjectUses(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"go.mod": "module x\n"})
	w.sandbox(w.home)
	env, _ := w.environment(w.run(), "go test ./...", "")
	if _, ok := env["npm_config_cache"]; ok {
		t.Error("npm")
	}
	if _, ok := env["PIP_CACHE_DIR"]; ok {
		t.Error("pip")
	}
	if env["GOMODCACHE"] != w.cache("go-mod") || env["GOCACHE"] != w.cache("go-build") {
		t.Error(env["GOMODCACHE"], env["GOCACHE"])
	}
}

func TestAToolFoundOneLevelDown(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"web/package.json": "{}"})
	w.sandbox(w.home)
	if env, _ := w.environment(w.run(), "npm test", ""); env["npm_config_cache"] == "" {
		t.Error("not found")
	}
}

func TestTheCommonTools(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"requirements.txt": "", "uv.lock": "", "poetry.lock": "", "build.gradle": "", "pom.xml": "<project/>",
		"Gemfile": "", "composer.json": "{}", "app.csproj": "<Project/>", "yarn.lock": "",
		"package.json": `{"devDependencies": {"@playwright/test": "1", "cypress": "1"}}`})
	w.sandbox(w.home)
	env, _ := w.environment(w.run(), "npm test", "")
	for variable, key := range map[string]string{"PIP_CACHE_DIR": "pip", "UV_CACHE_DIR": "uv", "POETRY_CACHE_DIR": "poetry",
		"GRADLE_USER_HOME": "gradle", "BUNDLE_USER_CACHE": "bundler", "COMPOSER_CACHE_DIR": "composer", "NUGET_PACKAGES": "nuget",
		"NUGET_HTTP_CACHE_PATH": "nuget-http", "YARN_CACHE_FOLDER": "yarn", "npm_config_cache": "npm",
		"PLAYWRIGHT_BROWSERS_PATH": "playwright", "CYPRESS_CACHE_FOLDER": "cypress"} {
		if env[variable] != w.cache(key) {
			t.Errorf("%s = %q", variable, env[variable])
		}
	}
	if env["MAVEN_ARGS"] != "-Dmaven.repo.local="+w.cache("maven") {
		t.Error(env["MAVEN_ARGS"])
	}
	if _, ok := env["YARN_GLOBAL_FOLDER"]; ok {
		t.Error("Yarn 1's project is not a later Yarn's")
	}
}

func TestCargoAndPnpmAreNeverMoved(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"Cargo.toml": "", "pnpm-lock.yaml": ""})
	w.sandbox(w.home)
	e := w.run()
	env, _ := w.environment(e, "cargo test", "")
	sameEnv(t, env, w.plain(e, ""))
	rows := e.Plan("", nil)
	if len(rows) != 2 || rows[0].Action != ActionCannot || rows[1].Action != ActionCannot || !strings.Contains(rows[1].Suggest, `"CARGO_HOME": "{cache}/cargo"`) {
		t.Errorf("%+v", rows)
	}
}

func TestALaterYarnMovesItsGlobalFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"yarn.lock": "", ".yarnrc.yml": "nodeLinker: node-modules\n"})
	w.sandbox(w.home)
	env, _ := w.environment(w.run(), "yarn test", "")
	if env["YARN_GLOBAL_FOLDER"] != w.cache("yarn-berry") {
		t.Error(env["YARN_GLOBAL_FOLDER"])
	}
	if _, ok := env["YARN_CACHE_FOLDER"]; ok {
		t.Error("not the project cache")
	}
}

func TestBrowsersAlreadyThereAreLeftAlone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"package.json": `{"devDependencies": {"@playwright/test": "1"}}`})
	w.sandbox(filepath.Join(w.run().UserCache(), "ms-playwright"))
	if env, _ := w.environment(w.run(), "npm test", ""); env["PLAYWRIGHT_BROWSERS_PATH"] != "" {
		t.Error(env["PLAYWRIGHT_BROWSERS_PATH"])
	}
}

func TestCheckedOncePerStationRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"package.json": "{}"})
	e := w.run()
	if env, _ := w.environment(e, "npm test", ""); env["npm_config_cache"] != "" {
		t.Fatal("writable at first")
	}
	w.sandbox(w.home)
	if env, _ := w.environment(e, "npm test", ""); env["npm_config_cache"] != "" {
		t.Error("the first answer holds for the rest of the run")
	}
	if env, _ := w.environment(w.run(), "npm test", ""); env["npm_config_cache"] == "" {
		t.Error("the next run tests again")
	}
}

// tests/test_command_env.py::PrecedenceTest

func TestThePersonsOwnVariableIsNeverOverridden(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"package.json": "{}"})
	w.sandbox(w.home)
	w.person["npm_config_cache"] = "/the/person/s/own"
	e := w.run()
	if env, _ := w.environment(e, "npm test", ""); env["npm_config_cache"] != "/the/person/s/own" || len(e.Notices()) != 0 {
		t.Error(env["npm_config_cache"], e.Notices())
	}
	delete(w.person, "npm_config_cache")
	w.person["NPM_CONFIG_CACHE"] = "/upper"
	if env, _ := w.environment(w.run(), "npm test", ""); env["npm_config_cache"] != "" {
		t.Error("the upper-case name is the person's choice too")
	}
}

func TestTheSettingWithItsPlaceholders(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.settings(`{"CARGO_HOME": "{cache}/cargo", "WHERE": "{project}/x", "PLAIN": "$HOME/y"}`)
	env, _ := w.environment(w.run(), "cargo test", "")
	if env["CARGO_HOME"] != w.project+"/.factory/cache/cargo" || env["WHERE"] != w.project+"/x" || env["PLAIN"] != "$HOME/y" {
		t.Error(env["CARGO_HOME"], env["WHERE"], env["PLAIN"])
	}
	if !exists(filepath.Join(w.project, ".factory", "cache", ".gitignore")) {
		t.Error("{cache} makes the folder, with its .gitignore")
	}
}

func TestTheOrder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"package.json": "{}"})
	w.sandbox(w.home)
	w.person["SHARED"], w.person["ONLY_PERSON"] = "person", "person"
	w.settings(`{"SHARED": "setting", "npm_config_cache": "{cache}/chosen", "BOTH": "setting"}`)
	e := w.run()
	env, argv := w.environment(e, "BOTH=command npm test", "")
	if strings.Join(argv, " ") != "npm test" {
		t.Error(argv)
	}
	if env["BOTH"] != "command" || env["SHARED"] != "setting" || env["ONLY_PERSON"] != "person" ||
		env["npm_config_cache"] != w.project+"/.factory/cache/chosen" {
		t.Error(env)
	}
	if len(e.Notices()) != 0 {
		t.Error("MACH moved nothing, so it says nothing")
	}
}

func TestALeadingVariableWinsAndMovesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"package.json": "{}"})
	w.sandbox(w.home)
	e := w.run()
	env, _ := w.environment(e, "npm_config_cache=/mine PYTHONDONTWRITEBYTECODE= npm test", "")
	if env["npm_config_cache"] != "/mine" || env["PYTHONDONTWRITEBYTECODE"] != "" || len(e.Notices()) != 0 {
		t.Error(env, e.Notices())
	}
}

func TestTheSettingMayReplacePythonDontWriteBytecode(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.settings(`{"PYTHONDONTWRITEBYTECODE": ""}`)
	if env, _ := w.environment(w.run(), "npm test", ""); env["PYTHONDONTWRITEBYTECODE"] != "" {
		t.Error(env["PYTHONDONTWRITEBYTECODE"])
	}
}

func TestNamesAndValuesThatAreLeftOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.settings(`{"1BAD": "x", "has space": "x", "NUMBER": 3, "GOOD": "yes"}`)
	e := w.run()
	env, _ := w.environment(e, "npm test", "")
	if env["GOOD"] != "yes" {
		t.Error(env["GOOD"])
	}
	for _, name := range []string{"1BAD", "has space", "NUMBER"} {
		if _, ok := env[name]; ok {
			t.Error(name)
		}
	}
	if p := e.Setting().Problems; len(p) != 3 {
		t.Error(p)
	}
	w.settings(`["not", "a", "map"]`)
	e = w.run()
	env, _ = w.environment(e, "npm test", "")
	sameEnv(t, env, w.plain(e, ""))
	if p := e.Setting().Problems; len(p) != 1 {
		t.Error(p)
	}
}

func TestNamesThatChangeMoreAreAllowedWithANote(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.settings(`{"PATH": "/usr/bin:/bin", "HOME": "{cache}/home", "GIT_DIR": "x", "API_TOKEN": "x"}`)
	e := w.run()
	if env, _ := w.environment(e, "npm test", ""); env["PATH"] != "/usr/bin:/bin" {
		t.Error(env["PATH"])
	}
	notes := strings.Join(SettingNotes(e.Setting().Given), " ")
	for _, words := range []string{"replaces the whole search path", "under that folder instead of yours",
		"never to the Git commands MACH runs itself", "never put a secret in it"} {
		if !strings.Contains(notes, words) {
			t.Errorf("%q not in the notes", words)
		}
	}
}

// tests/test_command_env.py::SharedAndNeverCommittedTest

func TestTheCellAndALaneShareTheProjectsCacheAndGitNeverShowsIt(t *testing.T) {
	p := testkit.New(t)
	w := &world{t: t, project: p.Dir, home: filepath.Join(filepath.Dir(p.Dir), "home")}
	w.person = map[string]string{"HOME": w.home, "XDG_CACHE_HOME": filepath.Join(w.home, ".cache")}
	// As an install made before .factory/cache/ was in the installer's block: only the cache's own .gitignore keeps it out.
	p.Write("package.json", "{}")
	p.Write(".gitignore", "node_modules/\n.factory/worktrees/\n")
	p.Commit("start")
	cell := store.In(p.Dir).Ticket("T-1", "repo")
	lane := store.In(p.Dir).Ticket("T-1", "lanes", "A", "repo")
	p.Git("worktree", "add", "-q", "-b", "t-1", cell)
	p.Git("worktree", "add", "-q", "-b", "lane-a", lane)
	w.sandbox(w.home)
	e := w.run()
	for _, work := range []string{cell, lane, p.Dir} {
		if env, _ := w.environment(e, "npm ci", work); env["npm_config_cache"] != w.cache("npm") {
			t.Errorf("%s: %s", work, env["npm_config_cache"])
		}
	}
	if exists(filepath.Join(cell, ".factory", "cache")) {
		t.Error("no copy in the ticket's checkout")
	}
	w.write(w.cache("npm"), map[string]string{"_cacache/blob": "x"})
	if s := p.Git("status", "--porcelain", "--untracked-files=all"); s != "" {
		t.Errorf("the cache shows in Git: %s", s)
	}
	if s := p.GitIn(cell, "status", "--porcelain", "--untracked-files=all"); s != "" {
		t.Errorf("the ticket's checkout shows changes: %s", s)
	}
}

// tests/test_command_env.py::NetworkHintTest

func TestNetworkHint(t *testing.T) {
	t.Parallel()
	lines := map[string]string{
		"npm":           "npm ERR! request to https://registry.npmjs.org/left-pad failed, reason: getaddrinfo ENOTFOUND registry.npmjs.org",
		"npm (sandbox)": "npm error network connect EPERM 104.16.1.35:443",
		"npm (proxy)":   "npm ERR! network tunneling socket could not be established, statusCode=403",
		"pnpm":          " ERR_PNPM_META_FETCH_FAIL  GET https://registry.npmjs.org/left-pad: request to https://registry.npmjs.org/left-pad failed",
		"yarn":          "info There appears to be trouble with your network connection. Retrying...",
		"pip":           "WARNING: Retrying ... after connection broken by 'NewConnectionError('<x>: Failed to establish a new connection: [Errno 8] nodename nor servname provided, or not known')'",
		"pip (proxy)":   "ProxyError('Cannot connect to proxy.', OSError('Tunnel connection failed: 403 Forbidden'))",
		"uv":            "error: Request failed after 3 retries\n  Caused by: error sending request for url (https://pypi.org/simple/requests/)",
		"poetry":        "HTTPSConnectionPool(host='pypi.org', port=443): Max retries exceeded with url: /pypi/requests/json",
		"gradle":        "> Could not GET 'https://repo.maven.apache.org/maven2/junit/junit/4.13/junit-4.13.pom'.",
		"gradle (dns)":  "Caused by: java.net.UnknownHostException: repo.maven.apache.org",
		"maven":         "[ERROR] Failed to execute goal: Could not transfer artifact junit:junit:pom:4.13 from/to central",
		"cargo":         "warning: spurious network error (2 tries remaining): [6] Couldn't resolve host name",
		"go":            "go: github.com/x/y@v1.0.0: Get \"https://proxy.golang.org/...\": dial tcp: lookup proxy.golang.org: no such host",
		"bundler":       "Could not fetch specs from https://rubygems.org/ due to underlying error",
		"composer":      "curl error 6 while downloading https://repo.packagist.org/packages.json: Could not resolve host: repo.packagist.org",
		"nuget":         "error NU1301: Unable to load the service index for source https://api.nuget.org/v3/index.json.",
		"playwright":    "Error: getaddrinfo EAI_AGAIN playwright.azureedge.net",
		"cypress":       "The Cypress App could not be downloaded.",
		"the system":    "curl: (6) Could not resolve host: example.org",
	}
	for tool, line := range lines {
		hint := NetworkHint("some output\n" + line + "\nmore")
		for _, words := range []string{"a package download was refused or the network could not be reached", "The cache was not the cause",
			"Claude Code's own settings, which MACH does not and will not change", "run this step again"} {
			if !strings.Contains(hint, words) {
				t.Errorf("%s: %q not in %q", tool, words, hint)
			}
		}
	}
	for _, text := range []string{"FAILED tests/test_x.py::test_y - AssertionError", "Error: connect ECONNREFUSED 127.0.0.1:5432",
		"ERROR: No matching distribution found for nothing-such", "make: *** [test] Error 1", ""} {
		if hint := NetworkHint(text); hint != "" {
			t.Errorf("%q: %s", text, hint)
		}
	}
}

// tests/test_command_env.py::GradleHomeTest

func (w *world) gradleHome(folders ...string) string {
	home := filepath.Join(w.home, ".gradle")
	for _, f := range folders {
		_ = os.MkdirAll(filepath.Join(home, f), 0o755)
	}
	w.write(home, map[string]string{"gradle.properties": "systemProp.https.proxyHost=proxy.example\n", "init.d/company.gradle": "// the company's repositories\n"})
	return home
}

var gradleWrites = []string{"caches", "daemon", "native", "wrapper/dists"}

func TestGradleStaysWhereItIsWhenTheFoldersItWritesCanBeWritten(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"build.gradle": ""})
	home := w.gradleHome(gradleWrites...)
	w.sandbox(filepath.Join(home, "wrapper")) // refused beside what Gradle writes
	w.sandbox(home)
	e := w.run()
	if env, _ := w.environment(e, "gradle test", ""); env["GRADLE_USER_HOME"] != "" || len(e.Notices()) != 0 {
		t.Error(env["GRADLE_USER_HOME"], e.Notices())
	}
	entries, _ := os.ReadDir(home)
	if len(entries) != 6 {
		t.Errorf("nothing was left in ~/.gradle: %v", entries)
	}
}

func TestARefusedGradleFolderMovesItAndThePersonsSettingsAreStillRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"build.gradle": ""})
	home := w.gradleHome(gradleWrites...)
	w.sandbox(filepath.Join(home, "caches"))
	w.sandbox(home)
	e := w.run()
	env, _ := w.environment(e, "gradle test", "")
	moved := w.cache("gradle")
	if env["GRADLE_USER_HOME"] != moved {
		t.Fatal(env["GRADLE_USER_HOME"])
	}
	if data, _ := os.ReadFile(filepath.Join(moved, "gradle.properties")); string(data) != "systemProp.https.proxyHost=proxy.example\n" ||
		!isLink(filepath.Join(moved, "gradle.properties")) {
		t.Error("linked, never copied")
	}
	if entries, _ := os.ReadDir(filepath.Join(moved, "init.d")); len(entries) != 1 || entries[0].Name() != "company.gradle" {
		t.Error(entries)
	}
	said := e.Notices()[0]
	if !strings.Contains(said, "Your gradle.properties and init.d in ~/.gradle are still read, through links MACH put in that folder") ||
		strings.Contains(said, "reads no gradle.properties") {
		t.Error(said)
	}
	// A settings file the person removed is no longer linked.
	_ = os.Chmod(home, 0o755)
	_ = os.RemoveAll(filepath.Join(home, "init.d"))
	e = w.run()
	w.environment(e, "gradle test", "")
	if isLink(filepath.Join(moved, "init.d")) {
		t.Error("the stale link stays")
	}
	if said := e.Notices()[0]; !strings.Contains(said, "Your gradle.properties in ~/.gradle is still read, through a link MACH put in that folder") {
		t.Error(said)
	}
}

func TestWithNoSettingsOfThePersonsTheGradleNoticeIsAsBefore(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"build.gradle": ""})
	w.sandbox(w.home)
	e := w.run()
	if env, _ := w.environment(e, "gradle test", ""); env["GRADLE_USER_HOME"] != w.cache("gradle") {
		t.Error(env["GRADLE_USER_HOME"])
	}
	if !strings.Contains(e.Notices()[0], "reads no gradle.properties or init scripts") {
		t.Error(e.Notices())
	}
}

// tests/test_command_env.py::OneCacheForTheProjectTest

func TestARelativeCacheFolderIsTakenFromTheProjectsOwnFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"build.gradle": ""})
	w.settings(`{"GRADLE_USER_HOME": ".factory/cache/gradle", "APP_MODE": "relative/words", "PIP_CACHE_DIR": "/abs/pip", "UV_CACHE_DIR": "{cache}/uv"}`)
	work := filepath.Join(w.project, ".factory", "worktrees", "5", "repo")
	_ = os.MkdirAll(work, 0o755)
	e := w.run()
	env, _ := w.environment(e, "gradle test", work)
	if env["GRADLE_USER_HOME"] != w.cache("gradle") || env["APP_MODE"] != "relative/words" || env["PIP_CACHE_DIR"] != "/abs/pip" ||
		env["UV_CACHE_DIR"] != w.cache("uv") {
		t.Error(env)
	}
	notes := strings.Join(SettingNotes(e.Setting().Given), "\n")
	if !strings.Contains(notes, "GRADLE_USER_HOME is a relative path") || !strings.Contains(notes, "one cache for the project") ||
		strings.Contains(notes, "PIP_CACHE_DIR is a relative") || strings.Contains(notes, "UV_CACHE_DIR is a relative") {
		t.Error(notes)
	}
}

func TestATicketAndALaneGetTheSameFolderWhenMACHMovesTheCache(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.project, map[string]string{"build.gradle": ""})
	w.sandbox(w.home)
	ticket := filepath.Join(w.project, ".factory", "worktrees", "5", "repo")
	lane := filepath.Join(w.project, ".factory", "worktrees", "5", "lanes", "L2", "repo")
	for _, d := range []string{ticket, lane} {
		_ = os.MkdirAll(d, 0o755)
	}
	for _, work := range []string{w.project, ticket, lane} {
		if env, _ := w.environment(w.run(), "gradle test", work); env["GRADLE_USER_HOME"] != w.cache("gradle") {
			t.Error(work, env["GRADLE_USER_HOME"])
		}
	}
}

// tests/test_command_env_numbers.py::NumberTest

func (w *world) folder(name string) string {
	path := filepath.Join(filepath.Dir(w.project), name)
	_ = os.MkdirAll(path, 0o755)
	return path
}

func TestCheckoutsThatExistTogetherNeverShareANumber(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	project, cell, lane := w.project, w.folder("project/.factory/worktrees/T-1/repo"), w.folder("project/.factory/worktrees/T-1/lanes/a/repo")
	e := w.run()
	if got := []int{e.CheckoutNumber(project), e.CheckoutNumber(cell), e.CheckoutNumber(lane)}; got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Error(got)
	}
	e = w.run() // another station run reads them from the file
	if got := []int{e.CheckoutNumber(lane), e.CheckoutNumber(project), e.CheckoutNumber(cell)}; got[0] != 3 || got[1] != 1 || got[2] != 2 {
		t.Error(got)
	}
	var file numbers
	if err := store.Read(filepath.Join(e.NumberPlaces[0], NumbersFile), &file); err != nil || len(file.Checkouts) != 3 {
		t.Errorf("%v %+v", err, file)
	}
}

func TestACheckoutThatIsGoneGivesItsNumberBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, second := w.folder("one"), w.folder("two")
	e := w.run()
	if e.CheckoutNumber(first) != 1 || e.CheckoutNumber(second) != 2 {
		t.Fatal("1 and 2")
	}
	_ = os.Remove(first)
	e = w.run()
	if e.CheckoutNumber(w.folder("three")) != 1 || e.CheckoutNumber(second) != 2 {
		t.Error("the number of a checkout that is gone is given again")
	}
}

func TestEveryCommandGetsTheNumberAndAPortBaseAndTheSettingMaySetThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	cell := w.folder("project/cell")
	e := w.run()
	if env, _ := w.environment(e, "true", ""); env[IndexVariable] != "1" || env[PortVariable] != "20010" {
		t.Error(env[IndexVariable], env[PortVariable])
	}
	if env, _ := w.environment(e, "true", cell); env[IndexVariable] != "2" || env[PortVariable] != "20020" {
		t.Error(env[IndexVariable], env[PortVariable])
	}
	w.settings(`{"MACH_PORT_BASE": "4000"}`)
	if env, _ := w.environment(w.run(), "true", cell); env[IndexVariable] != "2" || env[PortVariable] != "4000" {
		t.Error(env[IndexVariable], env[PortVariable])
	}
}

func TestWithNoPlaceToKeepThemTheNumberIsMadeFromThePath(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	here := w.folder("here")
	file := filepath.Join(filepath.Dir(w.project), "file")
	_ = os.WriteFile(file, []byte("a file, not a folder"), 0o644)
	e := w.run()
	e.NumberPlaces = []string{filepath.Join(file, "below")}
	number := e.CheckoutNumber(here)
	e = w.run()
	e.NumberPlaces = []string{filepath.Join(file, "below")}
	if e.CheckoutNumber(here) != number {
		t.Error("always the same for the same checkout")
	}
	if number < 1 || number > LargestNumber || PortBase(LargestNumber)+PortsEach >= 65536 {
		t.Error(number)
	}
}

func TestAnUnwritableFirstPlaceFallsBackToTheSecond(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	locked := w.folder("locked")
	w.sandbox(locked)
	second := filepath.Join(filepath.Dir(w.project), "second")
	e := w.run()
	e.NumberPlaces = []string{filepath.Join(locked, "mach"), second}
	if e.CheckoutNumber(w.folder("a")) != 1 || !exists(filepath.Join(second, NumbersFile)) {
		t.Error("the second place keeps the numbers")
	}
}
