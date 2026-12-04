package commandenv

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// A tool is one package manager's cache MACH may point elsewhere: the variable that moves it, the names that show the person
// set it already, the files that show the project uses the tool, and where the tool keeps it when nobody says otherwise.
type tool struct {
	key, label string
	variable   string // "" for a tool MACH never moves by itself (it has no narrow variable)
	usual      func(e *Env) string
	files      []string // file names, or "*.ext"
	// packageWords: the tool is used when a package.json lists a dependency containing one of these.
	packageWords []string
	setBy        []string // the variables that show the person (or the setting, or the command) chose already
	// onlyIfAbsent: a folder that already holds what the tool downloads (browsers) is used as it is, written to or not.
	onlyIfAbsent bool
	value        func(folder string) string // the variable's value for the folder MACH chose
	suggest      string                     // for a tool MACH never moves: what a person could put in the setting
	note         string
	notFiles     []string // a file that shows the project uses another tool of the same name (Yarn 1 or a later Yarn)
	already      func(e *Env) bool
	// writes are the folders inside the usual one the tool writes. Where the usual folder exists these are what is tested,
	// not the folder itself: a sandbox may allow them and refuse a file beside them, and the tool then works where it is.
	writes []string
	// keep are the person's own settings files in the usual folder (Gradle keeps settings and cache in one). When MACH points
	// the variable elsewhere it links these into the new folder, so the tool still reads them; nothing is copied.
	keep     []string
	keptNote string
}

func (t *tool) names() []string {
	if len(t.setBy) > 0 {
		return t.setBy
	}
	if t.variable != "" {
		return []string{t.variable}
	}
	return nil
}

func (t *tool) valueFor(folder string) string {
	if t.value != nil {
		return t.value(folder)
	}
	return folder
}

var (
	darwin  = runtime.GOOS == "darwin"
	windows = runtime.GOOS == "windows"
)

// home is the person's home folder: HOME as the person's environment gives it.
func (e *Env) home() string {
	if h := e.get("HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// UserCache is the per-user cache folder most tools use: ~/Library/Caches on macOS, %LOCALAPPDATA% on Windows,
// $XDG_CACHE_HOME or ~/.cache elsewhere.
func (e *Env) UserCache() string {
	if darwin {
		return filepath.Join(e.home(), "Library", "Caches")
	}
	if windows && e.get("LOCALAPPDATA") != "" {
		return e.get("LOCALAPPDATA")
	}
	return e.xdgCache()
}

// xdgCache is $XDG_CACHE_HOME or ~/.cache on every system (uv's rule).
func (e *Env) xdgCache() string {
	if v := e.get("XDG_CACHE_HOME"); v != "" {
		return v
	}
	return filepath.Join(e.home(), ".cache")
}

// iniValue is `key = value` from an .npmrc-style file; "" when it says nothing.
func iniValue(path, key string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	re := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(key) + `\s*=\s*(.+?)\s*$`)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if m := re.FindStringSubmatch(line); m != nil {
			return strings.Trim(m[1], `"'`)
		}
	}
	return ""
}

var homeVar = regexp.MustCompile(`\$\{HOME\}|\$HOME\b`)

func (e *Env) expand(value string) string {
	value = homeVar.ReplaceAllLiteralString(value, e.home())
	if value == "~" || strings.HasPrefix(value, "~/") {
		return filepath.Join(e.home(), strings.TrimPrefix(strings.TrimPrefix(value, "~"), "/"))
	}
	return value
}

func (e *Env) npmCache() string {
	user := filepath.Join(e.home(), ".npmrc")
	if v := e.get("NPM_CONFIG_USERCONFIG"); v != "" {
		user = v
	}
	for _, rc := range []string{filepath.Join(e.Project, ".npmrc"), user} {
		if given := iniValue(rc, "cache"); given != "" {
			return e.expand(given)
		}
	}
	if windows && e.get("LOCALAPPDATA") != "" {
		return filepath.Join(e.get("LOCALAPPDATA"), "npm-cache")
	}
	return filepath.Join(e.home(), ".npm")
}

// goSetting is a Go setting the person made with `go env -w`, from Go's own settings file.
func (e *Env) goSetting(name string) string {
	goenv := e.get("GOENV")
	if goenv == "off" {
		return ""
	}
	path := goenv
	if path == "" {
		if darwin {
			path = filepath.Join(e.home(), "Library", "Application Support", "go", "env")
		} else {
			config := e.get("XDG_CONFIG_HOME")
			if config == "" {
				config = filepath.Join(e.home(), ".config")
			}
			path = filepath.Join(config, "go", "env")
		}
	}
	return iniValue(path, name)
}

func (e *Env) goModCache() string {
	if given := e.goSetting("GOMODCACHE"); given != "" {
		return given
	}
	gopath := e.get("GOPATH")
	if gopath == "" {
		gopath = e.goSetting("GOPATH")
	}
	if gopath != "" {
		return filepath.Join(filepath.SplitList(gopath)[0], "pkg", "mod")
	}
	return filepath.Join(e.home(), "go", "pkg", "mod")
}

func (e *Env) goBuildCache() string {
	if given := e.goSetting("GOCACHE"); given != "" {
		return given
	}
	return filepath.Join(e.UserCache(), "go-build")
}

var localRepository = regexp.MustCompile(`<localRepository>\s*([^<]+?)\s*</localRepository>`)

func (e *Env) mavenRepository() string {
	if data, err := os.ReadFile(filepath.Join(e.home(), ".m2", "settings.xml")); err == nil {
		if m := localRepository.FindStringSubmatch(string(data)); m != nil {
			return e.expand(strings.ReplaceAll(m[1], "${user.home}", e.home()))
		}
	}
	return filepath.Join(e.home(), ".m2", "repository")
}

func (e *Env) composerCache() string {
	switch {
	case e.get("COMPOSER_HOME") != "":
		return filepath.Join(e.get("COMPOSER_HOME"), "cache")
	case darwin:
		return filepath.Join(e.home(), "Library", "Caches", "composer")
	case windows && e.get("LOCALAPPDATA") != "":
		return filepath.Join(e.get("LOCALAPPDATA"), "Composer")
	}
	return filepath.Join(e.xdgCache(), "composer")
}

func (e *Env) nugetHTTPCache() string {
	base := filepath.Join(e.home(), ".local", "share", "NuGet")
	if isDir(filepath.Join(base, "v3-cache")) && !isDir(filepath.Join(base, "http-cache")) {
		return filepath.Join(base, "v3-cache")
	}
	return filepath.Join(base, "http-cache")
}

func (e *Env) pnpmStore() string {
	switch {
	case e.get("PNPM_HOME") != "":
		return filepath.Join(e.get("PNPM_HOME"), "store")
	case e.get("XDG_DATA_HOME") != "":
		return filepath.Join(e.get("XDG_DATA_HOME"), "pnpm", "store")
	case darwin:
		return filepath.Join(e.home(), "Library", "pnpm", "store")
	}
	return filepath.Join(e.home(), ".local", "share", "pnpm", "store")
}

func (e *Env) cargoRegistry() string {
	if v := e.get("CARGO_HOME"); v != "" {
		return filepath.Join(v, "registry")
	}
	return filepath.Join(e.home(), ".cargo", "registry")
}

func (e *Env) bundlerCache() string {
	if v := e.get("BUNDLE_USER_HOME"); v != "" {
		return filepath.Join(v, "cache")
	}
	return filepath.Join(e.home(), ".bundle", "cache")
}

func inUserCache(name string) func(e *Env) string {
	return func(e *Env) string { return filepath.Join(e.UserCache(), name) }
}

var dotnet = []string{"*.csproj", "*.fsproj", "*.vbproj", "*.sln", "packages.config", "nuget.config", "NuGet.Config", "global.json"}

// tools are every cache MACH knows, in the order they are reported.
var tools = []*tool{
	{key: "npm", label: "npm", variable: "npm_config_cache", usual: (*Env).npmCache, files: []string{"package.json"},
		setBy: []string{"npm_config_cache", "NPM_CONFIG_CACHE"}},
	{key: "yarn", label: "Yarn 1", variable: "YARN_CACHE_FOLDER", files: []string{"yarn.lock"}, notFiles: []string{".yarnrc.yml"},
		usual: func(e *Env) string {
			if darwin {
				return filepath.Join(e.UserCache(), "Yarn")
			}
			return filepath.Join(e.UserCache(), "yarn")
		}},
	{key: "yarn-berry", label: "Yarn (2 and later)", variable: "YARN_GLOBAL_FOLDER", files: []string{".yarnrc.yml"},
		usual: func(e *Env) string { return filepath.Join(e.home(), ".yarn", "berry") }},
	{key: "pnpm", label: "pnpm", usual: (*Env).pnpmStore, files: []string{"pnpm-lock.yaml", "pnpm-workspace.yaml"},
		suggest: "pnpm's store folder is a pnpm setting (storeDir); the variable that sets it depends on pnpm's version, so MACH does " +
			"not set it. Set storeDir in the project's pnpm-workspace.yaml, or give the variable your pnpm reads in commands.env."},
	{key: "pip", label: "pip", variable: "PIP_CACHE_DIR", usual: inUserCache("pip"),
		files: []string{"requirements.txt", "requirements-dev.txt", "setup.py", "setup.cfg", "pyproject.toml", "Pipfile"},
		setBy: []string{"PIP_CACHE_DIR", "PIP_NO_CACHE_DIR"}},
	{key: "uv", label: "uv", variable: "UV_CACHE_DIR", files: []string{"uv.lock"}, setBy: []string{"UV_CACHE_DIR", "UV_NO_CACHE"},
		usual: func(e *Env) string { return filepath.Join(e.xdgCache(), "uv") }},
	{key: "poetry", label: "Poetry", variable: "POETRY_CACHE_DIR", usual: inUserCache("pypoetry"), files: []string{"poetry.lock"}},
	{key: "gradle", label: "Gradle", variable: "GRADLE_USER_HOME", usual: func(e *Env) string { return filepath.Join(e.home(), ".gradle") },
		files:    []string{"build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts", "gradlew"},
		note:     "Gradle then reads no gradle.properties or init scripts from ~/.gradle for MACH's commands.",
		writes:   []string{"caches", "daemon", "native", "wrapper/dists"},
		keep:     []string{"gradle.properties", "init.gradle", "init.gradle.kts", "init.d"},
		keptNote: "Your {names} in ~/.gradle {verb} still read, through {links} MACH put in that folder; nothing was copied."},
	{key: "maven", label: "Maven", variable: "MAVEN_ARGS", usual: (*Env).mavenRepository, files: []string{"pom.xml", "mvnw"},
		setBy:   []string{"MAVEN_ARGS"},
		already: func(e *Env) bool { return strings.Contains(e.get("MAVEN_OPTS"), "maven.repo.local") },
		value:   func(folder string) string { return "-Dmaven.repo.local=" + folder },
		note:    "Maven 3.9 and later read MAVEN_ARGS; ~/.m2/settings.xml is still read."},
	{key: "cargo", label: "Cargo", usual: (*Env).cargoRegistry, files: []string{"Cargo.toml", "Cargo.lock"},
		suggest: "Cargo keeps its downloads in CARGO_HOME, with its settings, credentials and installed programs, and has no narrower " +
			"variable, so MACH does not move it. To move all of it for MACH's commands: \"CARGO_HOME\": \"{cache}/cargo\"."},
	{key: "go-mod", label: "Go modules", variable: "GOMODCACHE", usual: (*Env).goModCache, files: []string{"go.mod"}},
	{key: "go-build", label: "Go's build cache", variable: "GOCACHE", usual: (*Env).goBuildCache, files: []string{"go.mod"}},
	{key: "bundler", label: "Bundler", variable: "BUNDLE_USER_CACHE", usual: (*Env).bundlerCache, files: []string{"Gemfile", "Gemfile.lock"}},
	{key: "composer", label: "Composer", variable: "COMPOSER_CACHE_DIR", usual: (*Env).composerCache, files: []string{"composer.json", "composer.lock"}},
	{key: "nuget", label: "NuGet packages", variable: "NUGET_PACKAGES", files: dotnet,
		usual: func(e *Env) string { return filepath.Join(e.home(), ".nuget", "packages") }},
	{key: "nuget-http", label: "NuGet's download cache", variable: "NUGET_HTTP_CACHE_PATH", usual: (*Env).nugetHTTPCache, files: dotnet},
	{key: "playwright", label: "Playwright's browsers", variable: "PLAYWRIGHT_BROWSERS_PATH", usual: inUserCache("ms-playwright"),
		packageWords: []string{"playwright"}, onlyIfAbsent: true},
	{key: "cypress", label: "Cypress's app", variable: "CYPRESS_CACHE_FOLDER", usual: inUserCache("Cypress"),
		packageWords: []string{"cypress"}, onlyIfAbsent: true},
}

func toolByKey(key string) *tool {
	for _, t := range tools {
		if t.key == key {
			return t
		}
	}
	return nil
}

// cacheFolderVariables name a folder a tool keeps its downloads in. A value that is not an absolute path is read by the
// tool against the folder the command runs in, which for a ticket is its own checkout: every ticket and every lane would
// then download the project's dependencies again into its own folder, and lose them when the ticket is cleaned up.
var cacheFolderVariables = map[string]bool{"GRADLE_USER_HOME": true, "npm_config_cache": true, "NPM_CONFIG_CACHE": true,
	"YARN_CACHE_FOLDER": true, "YARN_GLOBAL_FOLDER": true, "PNPM_HOME": true, "PIP_CACHE_DIR": true, "UV_CACHE_DIR": true,
	"POETRY_CACHE_DIR": true, "CARGO_HOME": true, "GOMODCACHE": true, "GOCACHE": true, "BUNDLE_USER_CACHE": true,
	"BUNDLE_USER_HOME": true, "COMPOSER_CACHE_DIR": true, "COMPOSER_HOME": true, "NUGET_PACKAGES": true,
	"NUGET_HTTP_CACHE_PATH": true, "PLAYWRIGHT_BROWSERS_PATH": true, "CYPRESS_CACHE_FOLDER": true, "M2_HOME": true,
	"MAVEN_USER_HOME": true}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}
