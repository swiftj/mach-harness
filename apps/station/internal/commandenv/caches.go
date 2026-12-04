package commandenv

import (
	"os"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// Env is an environment as Python's dict of str to str: os.environ, or the `base` a caller gives.
type Env map[string]string

// List is the environment as exec.Cmd.Env takes it: "NAME=value", sorted by name.
func (e Env) List() []string {
	out := make([]string, 0, len(e))
	for k, v := range e {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// get is env.get(name) or "".
func (e Env) get(name string) string { return e[name] }

// osEnviron is dict(os.environ) as the Python station sees it, coerced locale included (coerceLocale).
func osEnviron() Env {
	env := Env{}
	for _, item := range os.Environ() {
		if i := strings.Index(item, "="); i >= 0 {
			if _, ok := env[item[:i]]; !ok {
				env[item[:i]] = item[i+1:]
			}
		}
	}
	coerceLocale(env)
	return env
}

// coerceLocale is what Python does to its own environment at start-up (PEP 538), which every command it runs then
// receives: where LC_ALL is empty and the locale LC_CTYPE (or else LANG) names is C, POSIX, none, or one the C library
// does not have, it sets LC_CTYPE=C.UTF-8, unless PYTHONCOERCECLOCALE is 0.
func coerceLocale(env Env) {
	if isWindows || env["LC_ALL"] != "" || env["PYTHONCOERCECLOCALE"] == "0" {
		return
	}
	ctype := env["LC_CTYPE"]
	if ctype == "" {
		ctype = env["LANG"]
	}
	if ctype == "" || ctype == "C" || ctype == "POSIX" || !localeKnown(ctype) {
		env["LC_CTYPE"] = "C.UTF-8"
	}
}

// localeKnown is whether setlocale(LC_CTYPE, name) succeeds: on macOS, whether the system has the locale's folder;
// elsewhere it is taken to succeed.
func localeKnown(name string) bool {
	if !isDarwin {
		return true
	}
	if strings.Contains(name, "/") || name == "." || name == ".." {
		return false
	}
	return isDir("/usr/share/locale/" + name)
}

func copyEnv(base Env) Env {
	if base == nil {
		return osEnviron()
	}
	env := make(Env, len(base))
	for k, v := range base {
		env[k] = v
	}
	return env
}

var (
	isDarwin  = runtime.GOOS == "darwin"
	isWindows = runtime.GOOS == "windows"
)

// ---------------------------------------------------------------- where tools keep their caches

func home(env Env) string {
	if v := env.get("HOME"); v != "" {
		return ppath(v)
	}
	return ppath(expandHome())
}

// UserCache is the per-user cache folder most tools use: ~/Library/Caches on macOS, $XDG_CACHE_HOME or ~/.cache elsewhere.
func UserCache(env Env) string {
	if isDarwin {
		return pjoin(home(env), "Library", "Caches")
	}
	if isWindows && env.get("LOCALAPPDATA") != "" {
		return ppath(env["LOCALAPPDATA"])
	}
	return xdgCache(env)
}

// xdgCache is $XDG_CACHE_HOME or ~/.cache on every system (uv's rule).
func xdgCache(env Env) string {
	if env.get("XDG_CACHE_HOME") != "" {
		return ppath(env["XDG_CACHE_HOME"])
	}
	return pjoin(home(env), ".cache")
}

var (
	iniRes   = map[string]*regexp.Regexp{}
	iniResMu sync.Mutex
)

// IniValue is `key = value` from an .npmrc-style file, with false where there is none.
func IniValue(path, key string) (string, bool) {
	text, ok := readText(path, true)
	if !ok {
		return "", false
	}
	iniResMu.Lock()
	re, found := iniRes[key]
	if !found {
		re = regexp.MustCompile(`^[` + pySpaceClass + `]*` + regexp.QuoteMeta(key) + `[` + pySpaceClass + `]*=[` + pySpaceClass + `]*(.+?)[` + pySpaceClass + `]*$`)
		iniRes[key] = re
	}
	iniResMu.Unlock()
	for _, line := range splitlines(text) {
		m := re.FindStringSubmatch(line)
		trimmed := lstrip(line)
		if m != nil && !strings.HasPrefix(trimmed, ";") && !strings.HasPrefix(trimmed, "#") {
			return strings.Trim(m[1], `"'`), true
		}
	}
	return "", false
}

// expand fills ${HOME} and $HOME (a whole word) and a leading ~ with the home folder.
func expand(value string, env Env) string {
	h := home(env)
	var out strings.Builder
	for i := 0; i < len(value); {
		if strings.HasPrefix(value[i:], "${HOME}") {
			out.WriteString(h)
			i += len("${HOME}")
			continue
		}
		if strings.HasPrefix(value[i:], "$HOME") {
			after := value[i+len("$HOME"):]
			r := []rune(firstRunes(after, 1))
			if len(r) == 0 || !isWord(r[0]) { // \b after the word HOME
				out.WriteString(h)
				i += len("$HOME")
				continue
			}
		}
		out.WriteByte(value[i])
		i++
	}
	value = out.String()
	if value == "~" || strings.HasPrefix(value, "~/") {
		rest := ""
		if len(value) > 2 {
			rest = value[2:]
		}
		return pjoin(h, rest)
	}
	return ppath(value)
}

func npmCache(env Env, project string) string {
	user := pjoin(home(env), ".npmrc")
	if env.get("NPM_CONFIG_USERCONFIG") != "" {
		user = ppath(env["NPM_CONFIG_USERCONFIG"])
	}
	for _, rc := range []string{pjoin(project, ".npmrc"), user} {
		if given, ok := IniValue(rc, "cache"); ok && given != "" {
			return expand(given, env)
		}
	}
	if isWindows && env.get("LOCALAPPDATA") != "" {
		return pjoin(env["LOCALAPPDATA"], "npm-cache")
	}
	return pjoin(home(env), ".npm")
}

// goSetting is a Go setting the person made with `go env -w`, from Go's own settings file.
func goSetting(env Env, name string) string {
	if env.get("GOENV") == "off" {
		return ""
	}
	var path string
	switch {
	case env.get("GOENV") != "":
		path = ppath(env["GOENV"])
	case isDarwin:
		path = pjoin(home(env), "Library", "Application Support", "go", "env")
	default:
		base := pjoin(home(env), ".config")
		if env.get("XDG_CONFIG_HOME") != "" {
			base = ppath(env["XDG_CONFIG_HOME"])
		}
		path = pjoin(base, "go", "env")
	}
	value, _ := IniValue(path, name)
	return value
}

func goModcache(env Env, project string) string {
	if given := goSetting(env, "GOMODCACHE"); given != "" {
		return ppath(given)
	}
	gopath := env.get("GOPATH")
	if gopath == "" {
		gopath = goSetting(env, "GOPATH")
	}
	if gopath != "" {
		sep := ":"
		if isWindows {
			sep = ";"
		}
		return pjoin(strings.Split(gopath, sep)[0], "pkg", "mod")
	}
	return pjoin(home(env), "go", "pkg", "mod")
}

func goBuildcache(env Env, project string) string {
	if given := goSetting(env, "GOCACHE"); given != "" {
		return ppath(given)
	}
	return pjoin(UserCache(env), "go-build")
}

var localRepositoryRe = regexp.MustCompile(`<localRepository>[` + pySpaceClass + `]*([^<]+?)[` + pySpaceClass + `]*</localRepository>`)

func mavenRepository(env Env, project string) string {
	if text, ok := readText(pjoin(home(env), ".m2", "settings.xml"), true); ok {
		if m := localRepositoryRe.FindStringSubmatch(text); m != nil {
			return expand(strings.ReplaceAll(m[1], "${user.home}", home(env)), env)
		}
	}
	return pjoin(home(env), ".m2", "repository")
}

func composerCache(env Env, project string) string {
	if env.get("COMPOSER_HOME") != "" {
		return pjoin(env["COMPOSER_HOME"], "cache")
	}
	if isDarwin {
		return pjoin(home(env), "Library", "Caches", "composer")
	}
	if isWindows && env.get("LOCALAPPDATA") != "" {
		return pjoin(env["LOCALAPPDATA"], "Composer")
	}
	return pjoin(xdgCache(env), "composer")
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func isSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func nugetHTTPCache(env Env, project string) string {
	base := pjoin(home(env), ".local", "share", "NuGet")
	if isDir(pjoin(base, "v3-cache")) && !isDir(pjoin(base, "http-cache")) {
		return pjoin(base, "v3-cache")
	}
	return pjoin(base, "http-cache")
}

func browsers(name string) func(Env, string) string {
	return func(env Env, project string) string { return pjoin(UserCache(env), name) }
}

// ---------------------------------------------------------------- the tools

// Tool is one cache MACH may point elsewhere: the variable that moves it, the names that show the person set it
// already, the files that show the project uses the tool, and where the tool keeps it when nobody says otherwise.
type Tool struct {
	Key, Label   string
	Variable     string // "" where Python has None
	Usual        func(env Env, project string) string
	Files        []string
	PackageWords []string
	SetBy        []string
	OnlyIfAbsent bool
	Value        func(folder string) string
	Suggest      string
	Note         string
	NotFiles     []string
	Already      func(env Env) bool
	Writes       []string
	Keep         []string
	KeptNote     string
}

func newTool(t Tool) *Tool {
	if len(t.SetBy) == 0 && t.Variable != "" {
		t.SetBy = []string{t.Variable}
	}
	if t.Value == nil {
		t.Value = func(folder string) string { return folder }
	}
	if t.Already == nil {
		t.Already = func(Env) bool { return false }
	}
	return &t
}

var node = []string{"package.json"}
var nugetFiles = []string{"*.csproj", "*.fsproj", "*.vbproj", "*.sln", "packages.config", "nuget.config", "NuGet.Config", "global.json"}

// Tools is TOOLS, in its order.
var Tools = []*Tool{
	newTool(Tool{Key: "npm", Label: "npm", Variable: "npm_config_cache", Usual: npmCache, Files: node, SetBy: []string{"npm_config_cache", "NPM_CONFIG_CACHE"}}),
	newTool(Tool{Key: "yarn", Label: "Yarn 1", Variable: "YARN_CACHE_FOLDER", Usual: func(env Env, project string) string {
		if isDarwin {
			return pjoin(UserCache(env), "Yarn")
		}
		return pjoin(UserCache(env), "yarn")
	}, Files: []string{"yarn.lock"}, NotFiles: []string{".yarnrc.yml"}}),
	newTool(Tool{Key: "yarn-berry", Label: "Yarn (2 and later)", Variable: "YARN_GLOBAL_FOLDER",
		Usual: func(env Env, project string) string { return pjoin(home(env), ".yarn", "berry") }, Files: []string{".yarnrc.yml"}}),
	newTool(Tool{Key: "pnpm", Label: "pnpm", Usual: func(env Env, project string) string {
		switch {
		case env.get("PNPM_HOME") != "":
			return pjoin(env["PNPM_HOME"], "store")
		case env.get("XDG_DATA_HOME") != "":
			return pjoin(env["XDG_DATA_HOME"], "pnpm", "store")
		case isDarwin:
			return pjoin(home(env), "Library", "pnpm", "store")
		}
		return pjoin(home(env), ".local", "share", "pnpm", "store")
	}, Files: []string{"pnpm-lock.yaml", "pnpm-workspace.yaml"},
		Suggest: "pnpm's store folder is a pnpm setting (storeDir); the variable that sets it depends on pnpm's version, so MACH does " +
			"not set it. Set storeDir in the project's pnpm-workspace.yaml, or give the variable your pnpm reads in commands.env."}),
	newTool(Tool{Key: "pip", Label: "pip", Variable: "PIP_CACHE_DIR", Usual: func(env Env, project string) string { return pjoin(UserCache(env), "pip") },
		Files: []string{"requirements.txt", "requirements-dev.txt", "setup.py", "setup.cfg", "pyproject.toml", "Pipfile"},
		SetBy: []string{"PIP_CACHE_DIR", "PIP_NO_CACHE_DIR"}}),
	newTool(Tool{Key: "uv", Label: "uv", Variable: "UV_CACHE_DIR", Usual: func(env Env, project string) string { return pjoin(xdgCache(env), "uv") },
		Files: []string{"uv.lock"}, SetBy: []string{"UV_CACHE_DIR", "UV_NO_CACHE"}}),
	newTool(Tool{Key: "poetry", Label: "Poetry", Variable: "POETRY_CACHE_DIR", Usual: func(env Env, project string) string { return pjoin(UserCache(env), "pypoetry") },
		Files: []string{"poetry.lock"}}),
	newTool(Tool{Key: "gradle", Label: "Gradle", Variable: "GRADLE_USER_HOME", Usual: func(env Env, project string) string { return pjoin(home(env), ".gradle") },
		Files:  []string{"build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts", "gradlew"},
		Note:   "Gradle then reads no gradle.properties or init scripts from ~/.gradle for MACH's commands.",
		Writes: []string{"caches", "daemon", "native", "wrapper/dists"}, Keep: []string{"gradle.properties", "init.gradle", "init.gradle.kts", "init.d"},
		KeptNote: "Your {names} in ~/.gradle {verb} still read, through {links} MACH put in that folder; nothing was copied."}),
	newTool(Tool{Key: "maven", Label: "Maven", Variable: "MAVEN_ARGS", Usual: mavenRepository, Files: []string{"pom.xml", "mvnw"}, SetBy: []string{"MAVEN_ARGS"},
		Already: func(env Env) bool { return strings.Contains(env.get("MAVEN_OPTS"), "maven.repo.local") },
		Value:   func(folder string) string { return "-Dmaven.repo.local=" + folder },
		Note:    "Maven 3.9 and later read MAVEN_ARGS; ~/.m2/settings.xml is still read."}),
	newTool(Tool{Key: "cargo", Label: "Cargo", Usual: func(env Env, project string) string {
		if env.get("CARGO_HOME") != "" {
			return pjoin(env["CARGO_HOME"], "registry")
		}
		return pjoin(home(env), ".cargo", "registry")
	}, Files: []string{"Cargo.toml", "Cargo.lock"},
		Suggest: "Cargo keeps its downloads in CARGO_HOME, with its settings, credentials and installed programs, and has no narrower " +
			"variable, so MACH does not move it. To move all of it for MACH's commands: \"CARGO_HOME\": \"{cache}/cargo\"."}),
	newTool(Tool{Key: "go-mod", Label: "Go modules", Variable: "GOMODCACHE", Usual: goModcache, Files: []string{"go.mod"}}),
	newTool(Tool{Key: "go-build", Label: "Go's build cache", Variable: "GOCACHE", Usual: goBuildcache, Files: []string{"go.mod"}}),
	newTool(Tool{Key: "bundler", Label: "Bundler", Variable: "BUNDLE_USER_CACHE", Usual: func(env Env, project string) string {
		if env.get("BUNDLE_USER_HOME") != "" {
			return pjoin(env["BUNDLE_USER_HOME"], "cache")
		}
		return pjoin(home(env), ".bundle", "cache")
	}, Files: []string{"Gemfile", "Gemfile.lock"}}),
	newTool(Tool{Key: "composer", Label: "Composer", Variable: "COMPOSER_CACHE_DIR", Usual: composerCache, Files: []string{"composer.json", "composer.lock"}}),
	newTool(Tool{Key: "nuget", Label: "NuGet packages", Variable: "NUGET_PACKAGES",
		Usual: func(env Env, project string) string { return pjoin(home(env), ".nuget", "packages") }, Files: nugetFiles}),
	newTool(Tool{Key: "nuget-http", Label: "NuGet's download cache", Variable: "NUGET_HTTP_CACHE_PATH", Usual: nugetHTTPCache, Files: nugetFiles}),
	newTool(Tool{Key: "playwright", Label: "Playwright's browsers", Variable: "PLAYWRIGHT_BROWSERS_PATH", Usual: browsers("ms-playwright"),
		PackageWords: []string{"playwright"}, OnlyIfAbsent: true}),
	newTool(Tool{Key: "cypress", Label: "Cypress's app", Variable: "CYPRESS_CACHE_FOLDER", Usual: browsers("Cypress"),
		PackageWords: []string{"cypress"}, OnlyIfAbsent: true}),
}
