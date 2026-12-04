package risk

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"mach/internal/config"
	"mach/internal/gitx"
)

// Project judges the files of one project on disk: its facts are read once, when it is made.
type Project struct {
	Facts    Facts
	Settings Settings
}

// For is the risk rule for a project: its facts read from its own folder, its settings from cfg (nil: the defaults).
// appType is the ticket's app type, or "" for the project's (cfg.AppType). A contract counts as existing when it is at
// the project's HEAD, or on disk when the project has no commit yet.
func For(ctx context.Context, project, appType string, cfg *config.Config) *Project {
	if cfg == nil {
		cfg = config.Default()
	}
	if appType == "" && cfg.AppType != nil {
		appType = *cfg.AppType
	}
	facts := ReadFacts(project, appType)
	repo := gitx.At(project)
	head := ""
	facts.Exists = func(p string) bool {
		if head == "" {
			head = repo.Head(ctx)
			if head == "" {
				head = "-"
			}
		}
		if head == "-" {
			info, err := os.Stat(filepath.Join(project, filepath.FromSlash(p)))
			return err == nil && info.Mode().IsRegular()
		}
		return repo.Has(ctx, "cat-file", "-e", "HEAD:"+p)
	}
	return &Project{Facts: facts, Settings: SettingsOf(cfg)}
}

// SettingsOf is the risk section of a project's settings.
func SettingsOf(cfg *config.Config) Settings {
	return Settings{Always: cfg.Risk.EnforcementPoints, Never: cfg.Risk.NotEnforcementPoints}
}

// File is the judgement of a change to one file of the project.
func (p *Project) File(name string) Judgement { return Judge(name, p.Facts, p.Settings) }

// folders a walk of the project never enters: dependencies, build output, MACH's own records.
var skipDirs = map[string]bool{"node_modules": true, ".git": true, ".factory": true, "vendor": true, "dist": true, "build": true,
	".next": true, "target": true, ".venv": true, "venv": true, "__pycache__": true, "coverage": true, ".turbo": true, ".claude": true}

// walkDepth is how deep ReadFacts looks for package.json files and server folders: deep enough for apps/web and
// packages/ui of a monorepo, shallow enough to stay quick in a large one.
const walkDepth = 4

// Files at a project's root that mean it has a server of its own.
var serverFiles = []string{"go.mod", "Gemfile", "manage.py", "pyproject.toml", "requirements.txt", "setup.py", "pom.xml",
	"build.gradle", "build.gradle.kts", "Cargo.toml", "composer.json", "mix.exs"}

// Folders that mean a project has a server of its own, from its root.
var serverFolders = []string{"server", "api", "backend", "apps/api", "apps/server", "apps/backend", "packages/api", "packages/server",
	"services", "functions", "netlify/functions", "supabase/functions", "pages/api", "src/pages/api", "app/api", "src/app/api", "cmd"}

// Packages that make a JavaScript project a server, or a framework with server code of its own.
var serverPackages = []string{"express", "fastify", "koa", "@hapi/hapi", "@nestjs/core", "next", "@remix-run/node", "@remix-run/server-runtime",
	"hono", "@sveltejs/kit", "nuxt", "@trpc/server", "apollo-server", "@apollo/server", "graphql-yoga"}

// ReadFacts reads what Judge needs to know of a project from its own folder: whether it has a server of its own, and
// the declaration files its packages publish. Nothing it cannot read is an error: it is simply not known.
func ReadFacts(project, appType string) Facts {
	f := Facts{AppType: strings.ToLower(strings.TrimSpace(appType)), PublishedTypes: map[string]bool{}}
	for _, name := range serverFiles {
		if isFile(filepath.Join(project, name)) {
			f.HasServer = true
		}
	}
	for _, dir := range serverFolders {
		if isDir(filepath.Join(project, filepath.FromSlash(dir))) {
			f.HasServer = true
		}
	}
	root := filepath.Clean(project)
	_ = filepath.WalkDir(root, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, full)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && (skipDirs[d.Name()] || strings.Count(rel, "/")+1 > walkDepth) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "package.json" {
			return nil
		}
		dir := path.Dir(rel)
		pkg := readPackage(full)
		for _, t := range pkg.types {
			f.PublishedTypes[Clean(path.Join(dir, t))] = true
		}
		f.HasServer = f.HasServer || pkg.server
		return nil
	})
	return f
}

type packageFacts struct {
	types  []string
	server bool
}

// readPackage is what a package.json says: the declaration files it publishes (types, typings, and every .d.ts in
// exports), and whether it depends on a server framework.
func readPackage(file string) packageFacts {
	data, err := os.ReadFile(file)
	if err != nil {
		return packageFacts{}
	}
	var pkg struct {
		Types           string            `json:"types"`
		Typings         string            `json:"typings"`
		Exports         jsontext.Value    `json:"exports"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return packageFacts{}
	}
	var out packageFacts
	for _, t := range []string{pkg.Types, pkg.Typings} {
		if t != "" {
			out.types = append(out.types, t)
		}
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			if declaration(x) {
				out.types = append(out.types, x)
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	if len(pkg.Exports) > 0 {
		var exports any
		if json.Unmarshal(pkg.Exports, &exports) == nil {
			walk(exports)
		}
	}
	for _, name := range serverPackages {
		if _, ok := pkg.Dependencies[name]; ok {
			out.server = true
		}
	}
	return out
}

func declaration(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".d.ts") || strings.HasSuffix(lower, ".d.mts") || strings.HasSuffix(lower, ".d.cts")
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}
