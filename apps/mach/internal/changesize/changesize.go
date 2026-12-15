// Package changesize measures a change: how many files and lines it adds and deletes, and how much of that is the
// code the project ships, its tests, its contracts and migrations, what MACH itself writes, generated files, build and
// tooling settings and docs. A person asked to review a pull request of 39,000 lines could only rubber-stamp it,
// though three quarters of it was tests, MACH's own records and an API contract; the size by group, and the product
// files in the order of the plan's tasks, tell a reviewer what to read.
//
// Measure reads one `git diff --numstat` and nothing else: no network, the same answer for the same commits. Files are
// grouped by their path and name alone (Classify), reusing MACH's existing rules where it has one: the build station's
// test files (suite.LooksLikeTest), the risk rules' contracts and database schemas, the security scan's lock files and
// manifests, and the tooling path's tooling files. Each group lists at most MaxListed files and says how many it left
// out.
package changesize

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mach/internal/gitx"
	"mach/internal/risk"
	"mach/internal/scan"
	"mach/internal/station/build/plan"
	"mach/internal/station/build/suite"
	"mach/internal/tooling"
)

// The groups, in the order they are shown.
const (
	Product    = "product"    // code the project ships
	Tests      = "tests"      // tests, their fixtures and test data
	Contracts  = "contracts"  // API definitions and schemas others build against
	Migrations = "migrations" // database migrations and schemas
	Records    = "records"    // what MACH itself writes: the slice's spec, the change record, ADRs
	Generated  = "generated"  // lock files, snapshots, generated code, build output, vendored trees
	Config     = "config"     // build and tooling files
	Docs       = "docs"       // documentation
	Other      = "other"      // anything else
)

// Groups is every group, in the order they are shown.
var Groups = []string{Product, Tests, Contracts, Migrations, Records, Generated, Config, Docs, Other}

// MaxListed is how many files a group lists; the rest are counted in NotListed.
const MaxListed = 200

// File is one file of the change. A binary file has no lines.
type File struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	Binary  bool   `json:"binary,omitzero"`
}

// Count is a group's size, or the whole change's: files, lines added and deleted, and lines (added plus deleted).
type Count struct {
	Files   int `json:"files"`
	Added   int `json:"added"`
	Deleted int `json:"deleted"`
	Lines   int `json:"lines"`
}

func (c *Count) add(f File) {
	c.Files++
	c.Added += f.Added
	c.Deleted += f.Deleted
	c.Lines += f.Added + f.Deleted
}

// Totals is the change's size and each group's, with no file lists: what records and answers carry.
type Totals struct {
	Files      int   `json:"files"`
	Added      int   `json:"added"`
	Deleted    int   `json:"deleted"`
	Lines      int   `json:"lines"`
	Product    Count `json:"product"`
	Tests      Count `json:"tests"`
	Contracts  Count `json:"contracts"`
	Migrations Count `json:"migrations"`
	Records    Count `json:"records"`
	Generated  Count `json:"generated"`
	Config     Count `json:"config"`
	Docs       Count `json:"docs"`
	Other      Count `json:"other"`
}

// Of is one group's count by its name; zero for a name that is not a group.
func (t Totals) Of(group string) Count {
	if p := t.ref(group); p != nil {
		return *p
	}
	return Count{}
}

func (t *Totals) ref(group string) *Count {
	switch group {
	case Product:
		return &t.Product
	case Tests:
		return &t.Tests
	case Contracts:
		return &t.Contracts
	case Migrations:
		return &t.Migrations
	case Records:
		return &t.Records
	case Generated:
		return &t.Generated
	case Config:
		return &t.Config
	case Docs:
		return &t.Docs
	case Other:
		return &t.Other
	}
	return nil
}

// Group is one group's files, the first MaxListed of them by path, and how many more there are.
type Group struct {
	Name      string `json:"name"`
	Count     Count  `json:"count"`
	Files     []File `json:"files"`
	NotListed int    `json:"not_listed"`
}

// Size is a measured change: from Base to Head, its totals and each group's files.
type Size struct {
	Base   string  `json:"base"`
	Head   string  `json:"head"`
	Totals Totals  `json:"totals"`
	Groups []Group `json:"groups"` // every group, in Groups' order
}

// Group is one group by its name; an empty one for a name that is not a group.
func (s *Size) Group(name string) Group {
	if s != nil {
		for _, g := range s.Groups {
			if g.Name == name {
				return g
			}
		}
	}
	return Group{Name: name, Files: []File{}}
}

// Rules are what a project says about where MACH's own files are. Everything else is decided by the path.
type Rules struct {
	Specs      []string // the slice's spec; its folder holds MACH's specs
	RecordsDir string   // records.dir, the change records
	ADRDir     string   // adr.dir
}

// Measure is the change from base to head in the checkout at dir, from one `git diff --numstat`. Renames count once,
// at their new path.
func Measure(ctx context.Context, dir, base, head string, r Rules) (*Size, error) {
	out, err := gitx.At(dir).Bytes(ctx, "-c", "core.quotePath=false", "diff", "--numstat", "-z", "-M", "--no-color", "--no-ext-diff", base, head, "--")
	if err != nil {
		return nil, fmt.Errorf("measuring the change from %s to %s: %w", short(base), short(head), err)
	}
	return FromNumstat(out, base, head, r), nil
}

// FromNumstat is the size `git diff --numstat -z` reported.
func FromNumstat(out []byte, base, head string, r Rules) *Size {
	s := &Size{Base: base, Head: head}
	lists := map[string]*Group{}
	for _, name := range Groups {
		g := &Group{Name: name, Files: []File{}}
		lists[name] = g
	}
	for _, f := range parse(out) {
		name := Classify(f.Path, r)
		s.Totals.ref(name).add(f)
		s.Totals.Files++
		s.Totals.Added += f.Added
		s.Totals.Deleted += f.Deleted
		s.Totals.Lines += f.Added + f.Deleted
		lists[name].Files = append(lists[name].Files, f)
	}
	for _, name := range Groups {
		g := lists[name]
		slices.SortFunc(g.Files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
		if len(g.Files) > MaxListed {
			g.NotListed = len(g.Files) - MaxListed
			g.Files = g.Files[:MaxListed]
		}
		g.Count = s.Totals.Of(name)
		s.Groups = append(s.Groups, *g)
	}
	return s
}

// parse reads `--numstat -z`: "added\tdeleted\tpath\0", or for a rename "added\tdeleted\t\0old\0new\0"; "-" for a
// binary file's counts.
func parse(out []byte) []File {
	tokens := bytes.Split(out, []byte{0})
	var files []File
	for i := 0; i < len(tokens); i++ {
		parts := strings.SplitN(string(tokens[i]), "\t", 3)
		if len(parts) != 3 {
			continue
		}
		name := parts[2]
		if name == "" { // a rename: the old path, then the new one
			if i+2 >= len(tokens) {
				break
			}
			name = string(tokens[i+2])
			i += 2
		}
		f := File{Path: strings.TrimPrefix(name, "./")}
		if parts[0] == "-" || parts[1] == "-" {
			f.Binary = true
		} else {
			f.Added, _ = strconv.Atoi(parts[0])
			f.Deleted, _ = strconv.Atoi(parts[1])
		}
		if f.Path != "" {
			files = append(files, f)
		}
	}
	return files
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// ---- classifying a file ----

var (
	generatedRE = regexp.MustCompile(`(^|/)(__snapshots__|__generated__|generated|generated-sources|generated-src|node_modules|bower_components|vendor|` +
		`third_party|__pycache__|\.next|\.nuxt|\.svelte-kit|coverage)/|^(dist|build|target|out|obj)/|(^|/)(target|dist)/` +
		`|\.snap$|\.min\.(js|css)$|\.(js|css)\.map$|\.pb\.go$|_pb2(_grpc)?\.pyi?$|\.pb\.(h|cc)$|\.g\.dart$|\.freezed\.dart$|\.Designer\.cs$` +
		`|(^|/)zz_generated[^/]*\.go$|\.generated\.[^/]+$|_generated\.[^/]+$|\.py[co]$`)
	// Where tests live, besides a test file's own name (suite.LooksLikeTest): a test source set or project, a test
	// folder, fixtures and test data.
	testPlaceRE = regexp.MustCompile(`(^|/)src/(tests?|testFixtures|it|[a-z][A-Za-z]*(Test|Tests|IT))/|(^|/)(tests?|__tests__|__mocks__|e2e|testdata|test_data|` +
		`fixtures|__fixtures__|cypress|playwright|spec|integration[-_]?tests?)/|(^|/)[^/]+\.(Tests?|UnitTests|IntegrationTests|Specs)/|(^|/)conftest\.py$`)
	// An API definition by where it is kept: a YAML, JSON or IDL file in a folder for contracts.
	contractPlaceRE = regexp.MustCompile(`(?i)(^|/)(openapi|swagger|asyncapi|contracts?|api-?specs?|schemas?|proto|idl)/[^/]+\.(ya?ml|json|proto|graphqls?|avsc|thrift|raml)$` +
		`|(?i)(^|/)asyncapi[^/]*\.(ya?ml|json)$|\.raml$|\.graphqls$`)
	configNames = []string{"settings.gradle", "settings.gradle.kts", "gradle.properties", "gradlew", "gradlew.bat", "mvnw", "mvnw.cmd", "tsconfig.json",
		"jsconfig.json", ".babelrc", "Dockerfile", "docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml", "Directory.Build.props",
		"Directory.Packages.props", "global.json", "Rakefile", "Procfile", "tox.ini", "noxfile.py", "pytest.ini", "CODEOWNERS", "nx.json", "turbo.json",
		"lerna.json", "pnpm-workspace.yaml", ".npmrc", ".yarnrc.yml"}
	configRE = regexp.MustCompile(`(^|/)(gradle|\.mvn|\.github|\.gitlab|\.devcontainer)/|(^|/)tsconfig[^/]*\.json$|(^|/)(babel|webpack|vite|vitest|jest|rollup|` +
		`playwright|cypress|karma|next|nuxt|svelte|tailwind|postcss|esbuild|tsup)\.config\.[^/]+$|(^|/)Dockerfile[^/]*$|\.sln$|\.(cs|fs|vb)proj$`)
	docNames = regexp.MustCompile(`(?i)^(readme|changelog|changes|contributing|license|licence|notice|authors|security|code_of_conduct)(\.[a-z]+)?$`)
	docExt   = map[string]bool{".md": true, ".mdx": true, ".rst": true, ".adoc": true, ".asciidoc": true}
	docRE    = regexp.MustCompile(`(^|/)docs?/`)
	codeExt  = map[string]bool{}
	// Folders that hold what a project ships besides its code: resources, templates, assets.
	productRE = regexp.MustCompile(`(^|/)src/main/|^(src|app|lib|pkg|cmd|internal|server|client|web|frontend|backend|packages|apps|modules|resources|public|assets|static|templates)/`)
)

func init() {
	for _, ext := range strings.Fields(".java .kt .kts .scala .groovy .clj .go .py .pyi .rb .rs .cs .fs .vb .php .js .jsx .ts .tsx .mjs .cjs .mts .cts " +
		".vue .svelte .astro .swift .m .mm .h .hpp .c .cc .cpp .cxx .ex .exs .erl .hrl .dart .lua .r .jl .sh .bash .zsh .ps1 .pl .elm .hs .ml " +
		".html .htm .css .scss .sass .less .erb .haml .slim .jinja .j2 .hbs .ejs .pug .twig .liquid .sql .tf .hcl") {
		codeExt[ext] = true
	}
}

// Classify is the group a file belongs to, by its path (relative to the repository's root) and name alone. The first
// rule that names it wins: MACH's own records, generated files, contracts by their form, tests, migrations, contracts
// by where they are kept, build and tooling settings, docs, product code, and anything else.
func Classify(p string, r Rules) string {
	p = risk.Clean(p)
	lower := strings.ToLower(p)
	base := path.Base(p)
	switch {
	case isRecord(p, r):
		return Records
	case scan.IsLockFile(p) || generatedRE.MatchString(p):
		return Generated
	case risk.Contract(p, nil):
		return Contracts
	case suite.LooksLikeTest(p) || testPlaceRE.MatchString(p):
		return Tests
	case risk.DatabaseSchema(p, nil):
		return Migrations
	case contractPlaceRE.MatchString(p):
		return Contracts
	case tooling.KindOf(p) != "" || scan.IsManifest(p) || slices.Contains(configNames, base) || configRE.MatchString(p):
		return Config
	case docExt[path.Ext(lower)] || docNames.MatchString(base) || docRE.MatchString(lower):
		return Docs
	case codeExt[path.Ext(lower)] || productRE.MatchString(p):
		return Product
	}
	return Other
}

func isRecord(p string, r Rules) bool {
	if strings.HasPrefix(p, ".factory/") {
		return true
	}
	for _, spec := range r.Specs {
		spec = risk.Clean(spec)
		if spec == "" {
			continue
		}
		if p == spec {
			return true
		}
		if dir := path.Dir(spec); dir != "." && within(p, dir) {
			return true
		}
	}
	for _, dir := range []string{r.RecordsDir, r.ADRDir} {
		if dir = strings.Trim(risk.Clean(dir), "/"); dir != "" && within(p, dir) {
			return true
		}
	}
	return false
}

func within(p, dir string) bool { return strings.HasPrefix(p, dir+"/") }

// ---- the product files in the order of the plan ----

// Task is one task of the plan: its ID, its title as the plan writes it, and the files it touches (its own line's
// and the file touch map's).
type Task struct {
	ID    string
	Title string
	Files []string
}

// dashes are the long dashes a plan may write, as a person reads them here.
var dashes = strings.NewReplacer(" — ", ", ", " – ", ", ", "—", ", ", "–", "-")

// PlanTasks is a plan's tasks in its order, read by the build station's own parser. A title's long dashes become
// commas.
func PlanTasks(text string) []Task {
	tasks, _ := plan.Parse(text)
	out := make([]Task, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, Task{ID: t.ID, Title: dashes.Replace(t.Text), Files: t.Files})
	}
	return out
}

// TaskFiles is one task's product files, in the order to read them. Task is "" for the files the plan does not name.
type TaskFiles struct {
	Task  string `json:"task"`
	Title string `json:"title"`
	Files []File `json:"files"`
}

// NotInPlan is the title of the product files no task names.
const NotInPlan = "Not in the plan"

// ByTask is the product files grouped by the plan's tasks, in task order: each file under the first task that names
// it, then the files no task names. A task with no product file is left out. Only the listed product files are placed
// (Group(Product).NotListed says how many more there are).
func (s *Size) ByTask(tasks []Task) []TaskFiles {
	files := s.Group(Product).Files
	placed := map[string]bool{}
	out := []TaskFiles{}
	for _, t := range tasks {
		named := map[string]bool{}
		for _, f := range t.Files {
			named[risk.Clean(f)] = true
		}
		entry := TaskFiles{Task: t.ID, Title: t.Title, Files: []File{}}
		for _, f := range files {
			if named[f.Path] && !placed[f.Path] {
				placed[f.Path] = true
				entry.Files = append(entry.Files, f)
			}
		}
		if len(entry.Files) > 0 {
			out = append(out, entry)
		}
	}
	rest := TaskFiles{Title: NotInPlan, Files: []File{}}
	for _, f := range files {
		if !placed[f.Path] {
			rest.Files = append(rest.Files, f)
		}
	}
	if len(rest.Files) > 0 {
		out = append(out, rest)
	}
	return out
}

// ---- words ----

// Thousands is n with a comma between each group of three digits: 39,000.
func Thousands(n int) string {
	s := strconv.Itoa(n)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return sign + b.String()
}

// Files is "1 file" or "31 files".
func Files(n int) string {
	if n == 1 {
		return "1 file"
	}
	return Thousands(n) + " files"
}

// Lines is "1 line" or "1,480 lines".
func Lines(n int) string {
	if n == 1 {
		return "1 line"
	}
	return Thousands(n) + " lines"
}

// What each group is, in words, as the rest of the change is told after the product code.
var groupWords = map[string]string{
	Tests:      "tests",
	Contracts:  "API contracts and schemas",
	Migrations: "database migrations",
	Records:    "this slice's spec and MACH's records",
	Generated:  "generated files",
	Config:     "build and tooling files",
	Docs:       "docs",
	Other:      "other files",
}

// GroupWords is a group in words: "tests", "database migrations".
func GroupWords(group string) string {
	if group == Product {
		return "product code"
	}
	return groupWords[group]
}

// Sentence is the size that matters in one or two sentences: "1,480 lines of product code in 31 files. The other
// 5,100 lines are tests (3,900), this slice's spec and MACH's records (900) and API contracts and schemas (300)."
func (t Totals) Sentence() string {
	p := t.Product
	head := fmt.Sprintf("%s of product code in %s.", Lines(p.Lines), Files(p.Files))
	if p.Files == 0 {
		head = "No product code."
	}
	rest := t.Lines - p.Lines
	var parts []string
	for _, g := range Groups[1:] {
		if c := t.Of(g); c.Lines > 0 {
			parts = append(parts, fmt.Sprintf("%s (%s)", groupWords[g], Thousands(c.Lines)))
		}
	}
	if rest == 0 || len(parts) == 0 {
		if t.Files > p.Files {
			return head + fmt.Sprintf(" The other %s have no lines to read.", Files(t.Files-p.Files))
		}
		return head
	}
	other := "The other"
	if p.Files == 0 {
		other = "The change's"
	}
	verb := "are"
	if rest == 1 {
		verb = "is"
	}
	return fmt.Sprintf("%s %s %s %s %s.", head, other, Lines(rest), verb, list(parts))
}

func list(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// Place is a folder a group's files are in, with how many files and lines it holds.
type Place struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
	Lines int    `json:"lines"`
}

// Places are the folders a group's listed files are in, the largest first, at most n: a test's place is its test
// folder or source set (`src/integrationTest/`, `web/src/__tests__/`), any other file's its own folder.
func Places(g Group, n int) []Place {
	byPath := map[string]*Place{}
	var order []string
	for _, f := range g.Files {
		where := path.Dir(f.Path) + "/"
		if where == "./" {
			where = "/"
		}
		if loc := testPlaceRE.FindStringIndex(f.Path); g.Name == Tests && loc != nil && loc[1] < len(f.Path) {
			where = f.Path[:loc[1]]
		}
		p, ok := byPath[where]
		if !ok {
			p = &Place{Path: where}
			byPath[where] = p
			order = append(order, where)
		}
		p.Files++
		p.Lines += f.Added + f.Deleted
	}
	out := make([]Place, 0, len(order))
	for _, k := range order {
		out = append(out, *byPath[k])
	}
	slices.SortStableFunc(out, func(a, b Place) int {
		if a.Lines != b.Lines {
			return b.Lines - a.Lines
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out[:min(n, len(out))]
}
