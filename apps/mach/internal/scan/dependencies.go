package scan

import (
	"regexp"
	"sort"
	"strings"
)

// Dependency is one dependency a manifest change adds, or whose version it changes.
type Dependency struct {
	Manifest   string  `json:"manifest"`
	Ecosystem  string  `json:"ecosystem"`
	Name       string  `json:"name"`
	Version    *string `json:"version"`
	Change     string  `json:"change"` // "added" or "changed"
	OldVersion *string `json:"old_version"`
	// Dev is true for a development-only dependency, false for a runtime one, and null where the manifest does not say
	// (or the diff did not show its section): such a dependency is treated as a runtime one.
	Dev   *bool  `json:"dev"`
	Scope string `json:"scope"`
}

// Dependencies is the dependency scan's answer.
type Dependencies struct {
	Version      int          `json:"version"`
	Dependencies []Dependency `json:"dependencies"`
	Truncated    bool         `json:"truncated"`
	Total        int          `json:"total"`
	Manifests    []string     `json:"manifests"`
	LockfileOnly []string     `json:"lockfile_only"` // lock files changed without a manifest in their folder
}

// Flagged is the added or changed dependencies not known to be development-only.
func (d Dependencies) Flagged() []Dependency {
	out := []Dependency{}
	for _, dep := range d.Dependencies {
		if dep.Dev == nil || !*dep.Dev {
			out = append(out, dep)
		}
	}
	return out
}

type manifest struct {
	re        *regexp.Regexp
	ecosystem string
	parse     func(lines []string, path string) deps
}

var manifests = []manifest{
	{regexp.MustCompile(`(?:^|/)package\.json$`), "npm", ignorePath(parsePackageJSON)},
	{regexp.MustCompile(`(?:^|/)composer\.json$`), "composer", ignorePath(parseComposerJSON)},
	{regexp.MustCompile(`(?:^|/)(?:[^/]*requirements[^/]*|constraints[^/]*)\.(?:txt|in)$`), "pypi", parseRequirements},
	{regexp.MustCompile(`(?:^|/)pyproject\.toml$`), "pypi", ignorePath(parsePyproject)},
	{regexp.MustCompile(`(?:^|/)Pipfile$`), "pypi", ignorePath(parsePipfile)},
	{regexp.MustCompile(`(?:^|/)setup\.cfg$`), "pypi", ignorePath(parseSetupCfg)},
	{regexp.MustCompile(`(?:^|/)setup\.py$`), "pypi", ignorePath(parseSetupPy)},
	{regexp.MustCompile(`(?:^|/)go\.mod$`), "go", ignorePath(parseGoMod)},
	{regexp.MustCompile(`(?:^|/)Cargo\.toml$`), "cargo", ignorePath(parseCargo)},
	{regexp.MustCompile(`(?:^|/)Gemfile$`), "rubygems", ignorePath(parseGemfile)},
	{regexp.MustCompile(`(?:^|/)pom\.xml$`), "maven", ignorePath(parsePom)},
	{regexp.MustCompile(`(?:^|/)build\.gradle(?:\.kts)?$`), "maven", ignorePath(parseGradle)},
	{regexp.MustCompile(`\.csproj$`), "nuget", ignorePath(parseCsproj)},
}

func ignorePath(f func([]string) deps) func([]string, string) deps {
	return func(lines []string, _ string) deps { return f(lines) }
}

func manifestOf(path string) *manifest {
	for i := range manifests {
		if manifests[i].re.MatchString(path) {
			return &manifests[i]
		}
	}
	return nil
}

// IsManifest reports whether a file is a dependency manifest this scan reads.
func IsManifest(path string) bool { return manifestOf(path) != nil }

// IsLockFile reports whether a file is a package manager's lock file.
func IsLockFile(path string) bool { return lockFile.MatchString(path) }

type dep struct {
	name    string
	version *string
	dev     *bool
	scope   string
}

// deps is one side of one manifest: each dependency by its key (its name in lower case, or its normalised Python
// name), the first mention winning.
type deps struct {
	byKey map[string]*dep
}

func newDeps() deps { return deps{map[string]*dep{}} }

func (d deps) add(name string, version *string, dev *bool, scope, key string) {
	if key == "" {
		key = strings.ToLower(name)
	}
	if _, ok := d.byKey[key]; !ok {
		d.byKey[key] = &dep{name, version, dev, scope}
	}
}

func str(s string) *string { return &s }
func flag(b bool) *bool    { return &b }

// devOrUnknown is true for a group whose name says development, unknown otherwise.
func devOrUnknown(group string) *bool {
	if devGroups[strings.ToLower(group)] {
		return flag(true)
	}
	return nil
}

var devGroups = map[string]bool{"dev": true, "development": true, "test": true, "tests": true, "testing": true, "lint": true, "linting": true,
	"docs": true, "doc": true, "typing": true, "types": true, "check": true, "qa": true}

var (
	requirementRe = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9._-]*)\s*(\[[^\]]*\])?\s*((?:===?|>=|<=|~=|!=|>|<)\s*[^;#\s,]+(?:\s*,\s*(?:===?|>=|<=|~=|!=|>|<)\s*[^;#\s,]+)*)?\s*(?:;.*)?$`)
	spaces        = regexp.MustCompile(`\s+`)
	pep503Re      = regexp.MustCompile(`[-_.]+`)
	quotedItem    = regexp.MustCompile(`"([^"]+)"|'([^']+)'`)
	quotedAny     = regexp.MustCompile(`"[^"]*"|'[^']*'`)
)

func pep503(name string) string { return strings.ToLower(pep503Re.ReplaceAllString(name, "-")) }

// requirement reads one Python requirement ("Django>=4.2,<5"): its name and version, or ok false for a line that is
// not one (a comment, an option, a URL, a path).
func requirement(text string) (name string, version *string, ok bool) {
	text = strings.TrimSpace(text)
	if text == "" || strings.Contains(text, "://") {
		return "", nil, false
	}
	for _, p := range []string{"#", "-", "git+", "http:", "https:", "file:", ".", "/"} {
		if strings.HasPrefix(text, p) {
			return "", nil, false
		}
	}
	text, _, _ = strings.Cut(text, " #")
	m := requirementRe.FindStringSubmatch(text)
	if m == nil {
		return "", nil, false
	}
	if m[3] != "" {
		version = str(spaces.ReplaceAllString(m[3], ""))
	}
	return m[1], version, true
}

func (d deps) addRequirement(text string, dev *bool, scope string) {
	if name, version, ok := requirement(text); ok {
		d.add(name, version, dev, scope, pep503(name))
	}
}

var (
	jsonHead  = regexp.MustCompile(`^\s*"([^"]+)"\s*:\s*\{\s*(\}\s*,?)?\s*$`)
	jsonClose = regexp.MustCompile(`^\s*\}`)
	jsonEntry = regexp.MustCompile(`^\s*"([^"]+)"\s*:\s*"([^"]*)"`)
)

func parseJSONSections(lines []string, sections map[string]bool, skip *regexp.Regexp) deps {
	found := newDeps()
	section := ""
	for _, line := range lines {
		if m := jsonHead.FindStringSubmatch(line); m != nil {
			section = ""
			if _, ok := sections[m[1]]; ok && m[2] == "" {
				section = m[1]
			}
			continue
		}
		if section != "" && jsonClose.MatchString(line) {
			section = ""
			continue
		}
		if m := jsonEntry.FindStringSubmatch(line); section != "" && m != nil && (skip == nil || !skip.MatchString(m[1])) {
			found.add(m[1], str(m[2]), flag(sections[section]), section, "")
		}
	}
	return found
}

func parsePackageJSON(lines []string) deps {
	return parseJSONSections(lines, map[string]bool{"dependencies": false, "devDependencies": true, "peerDependencies": false, "optionalDependencies": false}, nil)
}

var composerSkip = regexp.MustCompile(`^(?:php|ext-.*|lib-.*|composer-.*)$`)

func parseComposerJSON(lines []string) deps {
	return parseJSONSections(lines, map[string]bool{"require": false, "require-dev": true}, composerSkip)
}

var devFile = regexp.MustCompile(`(?i)(?:^|[-_./])(?:dev|test|tests|lint|docs?)(?:[-_.]|$)`)

func parseRequirements(lines []string, path string) deps {
	found := newDeps()
	dev := flag(devFile.MatchString(path[strings.LastIndex(path, "/")+1:]))
	for _, line := range lines {
		found.addRequirement(line, dev, "requirements")
	}
	return found
}

var (
	tomlQuoted  = regexp.MustCompile(`^["']([^"']*)["']`)
	tomlInline  = regexp.MustCompile(`\bversion\s*=\s*["']([^"']*)["']`)
	tableHead   = regexp.MustCompile(`^\s*\[+\s*([^\]]+?)\s*\]+\s*$`)
	oneTable    = regexp.MustCompile(`^\s*\[\s*([^\]]+?)\s*\]\s*$`)
	arrayKey    = regexp.MustCompile(`^\s*([A-Za-z0-9_."-]+)\s*=\s*\[(.*)$`)
	poetryGroup = regexp.MustCompile(`^tool\.poetry\.group\.([^.]+)\.dependencies$`)
	poetryEntry = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9._-]*)\s*=\s*(.+)$`)
)

func tomlVersion(rest string) *string {
	rest = strings.TrimSpace(rest)
	if m := tomlQuoted.FindStringSubmatch(rest); m != nil {
		return str(m[1])
	}
	if m := tomlInline.FindStringSubmatch(rest); m != nil {
		return str(m[1])
	}
	return nil
}

// closesArray reports whether a line, its quoted strings left out, holds the "]" that ends an array.
func closesArray(line string) bool {
	return strings.Contains(quotedAny.ReplaceAllString(line, ""), "]")
}

func (d deps) addQuoted(line string, dev *bool, scope string) {
	for _, m := range quotedItem.FindAllStringSubmatch(line, -1) {
		d.addRequirement(m[1]+m[2], dev, scope)
	}
}

func parsePyproject(lines []string) deps {
	found := newDeps()
	table := ""
	inArray := false
	var arrayDev *bool
	arrayScope := ""
	for _, line := range lines {
		stripped := strings.TrimRight(line, " \t\r\n\f\v")
		if before, _, cut := strings.Cut(line, "#"); cut && !strings.Contains(before, `"`) {
			stripped = strings.TrimRight(before, " \t\r\n\f\v")
		}
		if m := tableHead.FindStringSubmatch(stripped); m != nil && !inArray {
			table = strings.TrimSpace(m[1])
			continue
		}
		if !inArray {
			if m := arrayKey.FindStringSubmatch(stripped); m != nil {
				name := strings.Trim(m[1], `"`)
				var dev *bool
				switch {
				case table == "project" && name == "dependencies":
					dev = flag(false)
				case table == "project.optional-dependencies", table == "dependency-groups":
					dev = devOrUnknown(name)
				case table == "build-system" && name == "requires":
					dev = flag(true)
				default:
					continue
				}
				inArray, arrayDev, arrayScope = true, dev, table+"."+name
				stripped = m[2]
			} else {
				group := poetryGroup.FindStringSubmatch(table)
				if table == "tool.poetry.dependencies" || table == "tool.poetry.dev-dependencies" || group != nil {
					if e := poetryEntry.FindStringSubmatch(stripped); e != nil && strings.ToLower(e[1]) != "python" {
						dev := strings.HasSuffix(table, "dev-dependencies") || group != nil && devGroups[strings.ToLower(group[1])]
						found.add(e[1], tomlVersion(e[2]), flag(dev), table, pep503(e[1]))
					}
				}
				continue
			}
		}
		found.addQuoted(stripped, arrayDev, arrayScope)
		if closesArray(stripped) {
			inArray = false
		}
	}
	return found
}

var pipEntry = regexp.MustCompile(`^\s*"?([A-Za-z0-9][A-Za-z0-9._-]*)"?\s*=\s*(.+)$`)

func parsePipfile(lines []string) deps {
	found := newDeps()
	table := ""
	for _, line := range lines {
		if m := oneTable.FindStringSubmatch(line); m != nil {
			table = m[1]
			continue
		}
		if m := pipEntry.FindStringSubmatch(line); m != nil && (table == "packages" || table == "dev-packages") {
			found.add(m[1], tomlVersion(m[2]), flag(table == "dev-packages"), table, pep503(m[1]))
		}
	}
	return found
}

var (
	cfgKey      = regexp.MustCompile(`^([A-Za-z0-9_.-]+)\s*=\s*(.*)$`)
	cfgContinue = regexp.MustCompile(`^\s+\S`)
)

func parseSetupCfg(lines []string) deps {
	found := newDeps()
	section, key := "", ""
	for _, line := range lines {
		if m := oneTable.FindStringSubmatch(line); m != nil {
			section, key = m[1], ""
			continue
		}
		var rest string
		if m := cfgKey.FindStringSubmatch(line); m != nil {
			key, rest = m[1], m[2]
		} else if key != "" && cfgContinue.MatchString(line) {
			rest = line
		} else {
			if strings.TrimSpace(line) == "" || !startsWithSpace(line) {
				key = ""
			}
			continue
		}
		var dev *bool
		scope := key
		switch {
		case section == "options" && (key == "install_requires" || key == "setup_requires" || key == "tests_require"):
			dev = flag(key != "install_requires")
		case section == "options.extras_require":
			dev, scope = devOrUnknown(key), "extras."+key
		default:
			continue
		}
		found.addRequirement(rest, dev, scope)
	}
	return found
}

func startsWithSpace(s string) bool {
	return s != "" && strings.ContainsRune(" \t\r\n\f\v", rune(s[0]))
}

var setupPyStart = regexp.MustCompile(`\b(install_requires|tests_require|setup_requires)\s*=\s*\[(.*)$`)

func parseSetupPy(lines []string) deps {
	found := newDeps()
	active := false
	var dev *bool
	scope := ""
	for _, line := range lines {
		if m := setupPyStart.FindStringSubmatch(line); m != nil {
			active, dev, scope = true, flag(m[1] != "install_requires"), m[1]
			line = m[2]
		}
		if !active {
			continue
		}
		found.addQuoted(line, dev, scope)
		if closesArray(line) {
			active = false
		}
	}
	return found
}

var (
	goRequireOpen = regexp.MustCompile(`^require\s*\($`)
	goEntry       = regexp.MustCompile(`^(?:require\s+)?(\S+)\s+(v\S+)(\s*//\s*indirect)?`)
)

func parseGoMod(lines []string) deps {
	found := newDeps()
	block := false
	for _, line := range lines {
		text := strings.TrimSpace(line)
		if goRequireOpen.MatchString(text) {
			block = true
			continue
		}
		if block && text == ")" {
			block = false
			continue
		}
		if !block && !strings.HasPrefix(text, "require ") {
			continue
		}
		if m := goEntry.FindStringSubmatch(text); m != nil {
			scope := "require"
			if m[3] != "" {
				scope = "indirect"
			}
			found.add(m[1], str(m[2]), flag(false), scope, "")
		}
	}
	return found
}

var (
	cargoWhole   = regexp.MustCompile(`^(?:target\..+\.)?(dependencies|dev-dependencies|build-dependencies)\.([A-Za-z0-9_-]+)$`)
	cargoVersion = regexp.MustCompile(`^\s*version\s*=\s*["']([^"']*)["']`)
	cargoKind    = regexp.MustCompile(`^(?:target\..+\.|workspace\.)?(dependencies|dev-dependencies|build-dependencies)$`)
	cargoEntry   = regexp.MustCompile(`^\s*([A-Za-z0-9_-]+)\s*=\s*(.+)$`)
)

func parseCargo(lines []string) deps {
	found := newDeps()
	table, named := "", ""
	for _, line := range lines {
		if m := oneTable.FindStringSubmatch(line); m != nil {
			table, named = m[1], ""
			if w := cargoWhole.FindStringSubmatch(table); w != nil {
				named = w[2]
				found.add(named, nil, flag(w[1] != "dependencies"), w[1], "")
			}
			continue
		}
		if named != "" {
			if v := cargoVersion.FindStringSubmatch(line); v != nil {
				found.byKey[strings.ToLower(named)].version = str(v[1])
			}
			continue
		}
		kind := cargoKind.FindStringSubmatch(table)
		if e := cargoEntry.FindStringSubmatch(line); kind != nil && e != nil {
			found.add(e[1], tomlVersion(e[2]), flag(kind[1] != "dependencies"), kind[1], "")
		}
	}
	return found
}

var (
	gemGroup     = regexp.MustCompile(`^group\s+(.+?)\s+do$`)
	gemGroupDev  = regexp.MustCompile(`:(?:development|test)\b|["'](?:development|test)["']`)
	gemBlock     = regexp.MustCompile(`^(?:\w+\b.*\bdo(?:\s*\|.*\|)?|if\b.*|unless\b.*)$`)
	gemLine      = regexp.MustCompile(`^gem\s+["']([^"']+)["']\s*((?:,\s*["'][^"']*["']\s*)*)(.*)$`)
	gemVersions  = regexp.MustCompile(`["']([^"']*)["']`)
	gemInlineDev = regexp.MustCompile(`group:\s*\[?\s*:(?:development|test)`)
)

func parseGemfile(lines []string) deps {
	found := newDeps()
	var groups []bool
	inDev := func() bool { return len(groups) > 0 && groups[len(groups)-1] }
	for _, line := range lines {
		text, _, _ := strings.Cut(line, "#")
		text = strings.TrimSpace(text)
		if m := gemGroup.FindStringSubmatch(text); m != nil {
			groups = append(groups, gemGroupDev.MatchString(m[1]))
			continue
		}
		if gemBlock.MatchString(text) && !strings.HasPrefix(text, "gem ") {
			groups = append(groups, inDev())
			continue
		}
		if text == "end" && len(groups) > 0 {
			groups = groups[:len(groups)-1]
			continue
		}
		if m := gemLine.FindStringSubmatch(text); m != nil {
			var versions []string
			for _, v := range gemVersions.FindAllStringSubmatch(m[2], -1) {
				versions = append(versions, v[1])
			}
			var version *string
			if len(versions) > 0 {
				version = str(strings.Join(versions, ", "))
			}
			dev := inDev() || gemInlineDev.MatchString(m[3])
			scope := "default"
			if dev {
				scope = "group"
			}
			found.add(m[1], version, flag(dev), scope, "")
		}
	}
	return found
}

var pomTags = func() map[string]*regexp.Regexp {
	tags := map[string]*regexp.Regexp{}
	for _, tag := range []string{"groupId", "artifactId", "version", "scope"} {
		tags[tag] = regexp.MustCompile(`<` + tag + `>\s*([^<]*?)\s*</` + tag + `>`)
	}
	return tags
}()

func parsePom(lines []string) deps {
	found := newDeps()
	var block map[string]string
	for _, line := range lines {
		if strings.Contains(line, "<dependency>") {
			block = map[string]string{}
		}
		if block != nil {
			for tag, re := range pomTags {
				if m := re.FindStringSubmatch(line); m != nil {
					block[tag] = m[1]
				}
			}
		}
		if block != nil && strings.Contains(line, "</dependency>") {
			if block["groupId"] != "" && block["artifactId"] != "" {
				var version *string
				if v, ok := block["version"]; ok {
					version = str(v)
				}
				scope := block["scope"]
				if scope == "" {
					scope = "compile"
				}
				found.add(block["groupId"]+":"+block["artifactId"], version, flag(block["scope"] == "test"), scope, "")
			}
			block = nil
		}
	}
	return found
}

var (
	gradle        = regexp.MustCompile(`^\s*([A-Za-z]+)\s*\(?\s*["']([^"':\s]+):([^"':\s]+)(?::([^"'@\s]+))?(?:@[^"']*)?["']`)
	gradleMap     = regexp.MustCompile(`^\s*([A-Za-z]+)\s*\(?\s*group\s*[:=]\s*["']([^"']+)["']\s*,\s*name\s*[:=]\s*["']([^"']+)["'](?:\s*,\s*version\s*[:=]\s*["']([^"']+)["'])?`)
	gradleConfigs = regexp.MustCompile(`^(?:implementation|api|compileOnly|runtimeOnly|compile|runtime|kapt|ksp|annotationProcessor|classpath|` +
		`testImplementation|testCompileOnly|testRuntimeOnly|testCompile|androidTestImplementation|debugImplementation|releaseImplementation|` +
		`testFixturesImplementation|integrationTestImplementation|developmentOnly)$`)
)

func parseGradle(lines []string) deps {
	found := newDeps()
	for _, line := range lines {
		m := gradleMap.FindStringSubmatchIndex(line)
		if m == nil {
			m = gradle.FindStringSubmatchIndex(line)
		}
		if m == nil {
			continue
		}
		group := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return line[m[2*i]:m[2*i+1]]
		}
		config := group(1)
		if !gradleConfigs.MatchString(config) {
			continue
		}
		lower := strings.ToLower(config)
		dev := false
		for _, p := range []string{"test", "androidtest", "integrationtest", "debug", "developmentonly"} {
			dev = dev || strings.HasPrefix(lower, p)
		}
		var version *string
		if m[8] >= 0 {
			version = str(group(4))
		}
		found.add(group(2)+":"+group(3), version, flag(dev), config, "")
	}
	return found
}

var (
	csRef          = regexp.MustCompile(`<PackageReference\b([^>]*?)(/?)>`)
	csInclude      = regexp.MustCompile(`\bInclude\s*=\s*"([^"]+)"`)
	csVersionAttr  = regexp.MustCompile(`\bVersion\s*=\s*"([^"]+)"`)
	csPrivateAttr  = regexp.MustCompile(`(?i)\bPrivateAssets\s*=\s*"all"`)
	csVersion      = regexp.MustCompile(`<Version>\s*([^<]*?)\s*</Version>`)
	csPrivateAsset = regexp.MustCompile(`(?i)<PrivateAssets>\s*all\s*</PrivateAssets>`)
)

func parseCsproj(lines []string) deps {
	found := newDeps()
	open := ""
	for _, line := range lines {
		if ref := csRef.FindStringSubmatch(line); ref != nil {
			if inc := csInclude.FindStringSubmatch(ref[1]); inc != nil {
				var version *string
				if v := csVersionAttr.FindStringSubmatch(ref[1]); v != nil {
					version = str(v[1])
				}
				found.add(inc[1], version, flag(csPrivateAttr.MatchString(ref[1])), "PackageReference", "")
				open = ""
				if ref[2] == "" {
					open = inc[1]
				}
			}
			continue
		}
		if open != "" {
			d := found.byKey[strings.ToLower(open)]
			if v := csVersion.FindStringSubmatch(line); v != nil {
				d.version = str(v[1])
			}
			if csPrivateAsset.MatchString(line) {
				d.dev = flag(true)
			}
			if strings.Contains(line, "</PackageReference>") {
				open = ""
			}
		}
	}
	return found
}

// FindDependencies is every dependency a manifest change adds or changes the version of. Each side of each manifest
// (context and removed lines; context and added lines) is read as a manifest, and the two are compared. A diff with
// full context (git diff -U<large> -- <manifests>) reads exactly; with less, a dependency's section may not show, and
// then nothing is guessed about it.
func FindDependencies(diff string) Dependencies {
	found := []Dependency{}
	seen := map[string]bool{}
	manifestList := []string{}
	var locks []string
	for _, f := range ParseDiff(diff) {
		if IsLockFile(f.Path) && !f.Binary {
			locks = append(locks, f.Path)
			continue
		}
		m := manifestOf(f.Path)
		if m == nil || f.Binary {
			continue
		}
		if !seen[f.Path] {
			seen[f.Path] = true
			manifestList = append(manifestList, f.Path)
		}
		var before, after []string
		for _, l := range f.Lines {
			if l.Sign != '+' {
				before = append(before, l.Text)
			}
			if l.Sign != '-' {
				after = append(after, l.Text)
			}
		}
		old, new := newDeps(), newDeps()
		if f.OldPath != "" {
			old = m.parse(before, f.Path)
		}
		if !f.Deleted {
			new = m.parse(after, f.Path)
		}
		keys := make([]string, 0, len(new.byKey))
		for k := range new.byKey {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			d := new.byKey[key]
			change := "added"
			var previous *string
			if was, ok := old.byKey[key]; ok {
				if deref(was.version) == deref(d.version) {
					continue
				}
				change, previous = "changed", was.version
			}
			found = append(found, Dependency{Manifest: f.Path, Ecosystem: m.ecosystem, Name: d.name, Version: d.version, Change: change,
				OldVersion: previous, Dev: d.dev, Scope: d.scope})
		}
	}
	folders := map[string]bool{}
	for _, p := range manifestList {
		folders[folderOf(p)] = true
	}
	lockfileOnly := []string{}
	for _, p := range locks {
		if !folders[folderOf(p)] {
			lockfileOnly = append(lockfileOnly, p)
		}
	}
	sort.Strings(lockfileOnly)
	sort.Strings(manifestList)
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if a.Manifest != b.Manifest {
			return a.Manifest < b.Manifest
		}
		if x, y := strings.ToLower(a.Name), strings.ToLower(b.Name); x != y {
			return x < y
		}
		return a.Scope < b.Scope
	})
	return Dependencies{Version: Version, Dependencies: head(found, MaxDependencies), Truncated: len(found) > MaxDependencies, Total: len(found),
		Manifests: manifestList, LockfileOnly: lockfileOnly}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func folderOf(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[:i]
	}
	return ""
}
