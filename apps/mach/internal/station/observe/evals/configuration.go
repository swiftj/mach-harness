package evals

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"mach/internal/gitx"
	"mach/internal/store"
)

// RuleFiles are the project's rule files: part of the configuration under test.
var RuleFiles = []string{"CLAUDE.md", "CLAUDE.local.md", "REVIEW.md", "AGENTS.md"}

var (
	tierRE  = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	modelRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:\[\]-]{0,63}$`)
)

// Configuration is what a run evaluated: the rule files, MACH's own files and the model tiers, each by digest, and one
// digest over them, which status and compare speak of.
type Configuration struct {
	Schema  int                `json:"schema"`
	Install string             `json:"install"` // "project": MACH's files are in the project's .claude
	Source  ConfigSource       `json:"source"`
	Rules   map[string]*string `json:"rules"`
	Line    Line               `json:"line"`
	Models  *map[string]string `json:"models"` // nil when the settings have no models
	Digest  string             `json:"digest"`
	Rest    store.Rest         `json:"-"`
}

// ConfigSource is where the configuration came from: the project's own folder, or a ticket's branch head.
type ConfigSource struct {
	Kind         string     `json:"kind"` // checkout or ticket
	Ticket       *string    `json:"ticket"`
	Commit       *string    `json:"commit"`
	FromCheckout []string   `json:"from_checkout"`
	Rest         store.Rest `json:"-"`
}

// machFiles is which of the given paths are MACH's own files in the project: .claude/skills/mach and mach-*,
// .claude/agents/mach-*.md and .claude/workflows/mach-*.js.
func machFiles(names []string) []string {
	var keep []string
	for _, name := range names {
		parts := strings.Split(name, "/")
		if len(parts) < 3 || parts[0] != ".claude" || strings.HasSuffix(name, ".pyc") || contains(parts, "__pycache__") {
			continue
		}
		switch {
		case parts[1] == "skills" && len(parts) >= 4 && (parts[2] == "mach" || strings.HasPrefix(parts[2], "mach-")):
		case parts[1] == "agents" && len(parts) == 3 && strings.HasPrefix(parts[2], "mach-") && strings.HasSuffix(parts[2], ".md"):
		case parts[1] == "workflows" && len(parts) == 3 && strings.HasPrefix(parts[2], "mach-") && strings.HasSuffix(parts[2], ".js"):
		default:
			continue
		}
		keep = append(keep, name)
	}
	sort.Strings(keep)
	return keep
}

func workingTreeFiles(root string) []string {
	var found []string
	_ = filepath.WalkDir(filepath.Join(root, ".claude"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if rel, err := filepath.Rel(root, p); err == nil {
				found = append(found, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	return machFiles(found)
}

// materialize writes the configuration under test into a folder: the rule files, .factory/config.json, the install
// manifest and MACH's files under .claude. From the project's own folder, or with a ticket from its branch head (a file
// that branch does not track comes from the project's own folder, and is listed).
func (e *Evals) materialize(ctx context.Context, ticket, into string) (ConfigSource, error) {
	src := ConfigSource{Kind: "checkout", FromCheckout: []string{}}
	if h := gitx.At(e.Project).Head(ctx); h != "" {
		src.Commit = &h
	}
	repo, head := "", ""
	tracked := map[string]bool{}
	if ticket != "" {
		if !idRE.MatchString(ticket) {
			return src, failed("'%s' is not a ticket ID.", ticket)
		}
		dir := store.In(e.Project).Ticket(ticket)
		repo = filepath.Join(dir, "repo")
		if fi, err := os.Lstat(dir); err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return src, failed("%s has no isolated ticket folder with a working copy, so its change cannot be evaluated.", ticket)
		}
		if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
			return src, failed("%s has no isolated ticket folder with a working copy, so its change cannot be evaluated.", ticket)
		}
		head = gitx.At(repo).Head(ctx)
		if !shaRE.MatchString(head) {
			return src, failed("The branch of %s has no commit.", ticket)
		}
		src = ConfigSource{Kind: "ticket", Ticket: &ticket, Commit: &head, FromCheckout: []string{}}
		names, _ := gitx.At(repo).Lines(ctx, "ls-tree", "-r", "--name-only", head)
		for _, n := range names {
			tracked[n] = true
		}
	}
	from := map[string]bool{}
	copyFile := func(name string) error {
		target := filepath.Join(into, filepath.FromSlash(name))
		if repo != "" && tracked[name] {
			text, err := gitx.At(repo).Raw(ctx, "show", head+":"+name)
			if err != nil {
				return failed("%s could not be read from the branch of %s.", name, ticket)
			}
			return store.WriteFile(target, []byte(text), 0o644)
		}
		p := filepath.Join(e.Project, filepath.FromSlash(name))
		fi, err := os.Lstat(p)
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if repo != "" && (contains(RuleFiles, name) || name == ".factory/config.json") {
			from[name] = true
		}
		return store.WriteFile(target, data, 0o644)
	}
	for _, name := range append(append([]string(nil), RuleFiles...), ".factory/config.json", ".factory/.mach-manifest.json") {
		if err := copyFile(name); err != nil {
			return src, err
		}
	}
	var names []string
	if len(tracked) > 0 {
		names = machFiles(sortedKeys(tracked))
	}
	if len(names) == 0 {
		names = workingTreeFiles(e.Project)
		if repo != "" {
			from[".claude (MACH's files are not tracked on the branch)"] = true
		}
	}
	for _, name := range names {
		if err := copyFile(name); err != nil {
			return src, err
		}
	}
	src.FromCheckout = sortedKeys(from)
	return src, nil
}

// Configure is the digests of the configuration under test: from the project's own folder, or a ticket's branch.
func (e *Evals) Configure(ctx context.Context, ticket string) (*Configuration, error) {
	if e.Needs.Line == nil {
		return nil, notJoined("the Factory's provenance (the digest of MACH's own files)")
	}
	dir, err := os.MkdirTemp(e.TempDir, clonePrefix+"conf-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	src, err := e.materialize(ctx, ticket, dir)
	if err != nil {
		return nil, err
	}
	return e.describe(ctx, dir, src)
}

func (e *Evals) describe(ctx context.Context, dir string, src ConfigSource) (*Configuration, error) {
	c := &Configuration{Schema: 1, Install: "project", Source: src, Rules: map[string]*string{}}
	for _, name := range RuleFiles {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			c.Rules[name] = ptr(sha(data))
		} else {
			c.Rules[name] = nil
		}
	}
	line, err := e.Needs.Line(ctx, dir)
	if err != nil {
		return nil, failed("MACH's files could not be measured for the configuration's digest: %v", err)
	}
	if line.Files == nil {
		line.Files = map[string]string{}
	}
	c.Line = line
	c.Models = models(store.In(dir).Config())
	digest, err := canonical(map[string]any{"rules": c.Rules, "line": line.Digest, "models": c.Models})
	if err != nil {
		return nil, err
	}
	c.Digest = sha(digest)
	return c, nil
}

// models is the settings' model tiers as configured: a name that is not a plain identifier is kept by its digest.
// nil when the settings or their models are not there. 0.38.1: provenance.config's models.
func models(path string) *map[string]string {
	var raw struct {
		Models jsontext.Value `json:"models"`
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &raw) != nil || raw.Models.Kind() != '{' {
		return nil
	}
	var given map[string]jsontext.Value
	_ = json.Unmarshal(raw.Models, &given)
	out := map[string]string{}
	tiers := sortedKeys(func() map[string]bool {
		m := map[string]bool{}
		for k := range given {
			m[k] = true
		}
		return m
	}())
	for i, tier := range tiers {
		var name string
		if i >= 16 || !tierRE.MatchString(tier) || given[tier].Kind() != '"' || json.Unmarshal(given[tier], &name) != nil {
			continue
		}
		if !modelRE.MatchString(name) {
			name = "sha256:" + sha([]byte(name))
		}
		out[tier] = name
	}
	return &out
}

// canonical is a value's JSON with sorted keys and no spaces, every character outside ASCII escaped.
func canonical(v any) ([]byte, error) {
	data, err := json.Marshal(v, json.Deterministic(true), jsontext.EscapeForJS(false))
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	for _, r := range string(data) {
		if r < 0x80 {
			b.WriteRune(r)
			continue
		}
		for _, u := range utf16(r) {
			b.WriteString(`\u` + hex4(u))
		}
	}
	return []byte(b.String()), nil
}

func utf16(r rune) []uint16 {
	if r < 0x10000 {
		return []uint16{uint16(r)}
	}
	r -= 0x10000
	return []uint16{uint16(0xD800 + (r >> 10)), uint16(0xDC00 + (r & 0x3FF))}
}

func hex4(u uint16) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[u>>12], digits[u>>8&15], digits[u>>4&15], digits[u&15]})
}

// Changes is which parts of the configuration differ between two runs, by digest.
type Changes struct {
	Rules          []string `json:"rules"`
	Skills         []string `json:"skills"`
	Agents         []string `json:"agents"`
	Workflows      []string `json:"workflows"`
	PluginManifest bool     `json:"plugin_manifest"`
	Models         []string `json:"models"`
	Any            bool     `json:"any"`
}

// ChangesOf compares two configurations; nil when there is nothing before.
func ChangesOf(before, after *Configuration) *Changes {
	if before == nil || after == nil {
		return nil
	}
	c := &Changes{Rules: []string{}, Skills: []string{}, Agents: []string{}, Workflows: []string{}, Models: []string{}}
	for _, name := range RuleFiles {
		if val(before.Rules[name]) != val(after.Rules[name]) || (before.Rules[name] == nil) != (after.Rules[name] == nil) {
			c.Rules = append(c.Rules, name)
		}
	}
	sort.Strings(c.Rules)
	parts := map[string]bool{}
	for k, v := range before.Line.Files {
		if after.Line.Files[k] != v {
			parts[k] = true
		}
	}
	for k, v := range after.Line.Files {
		if before.Line.Files[k] != v {
			parts[k] = true
		}
	}
	for _, p := range sortedKeys(parts) {
		switch {
		case strings.HasPrefix(p, "skill:"):
			c.Skills = append(c.Skills, strings.TrimPrefix(p, "skill:"))
		case strings.HasPrefix(p, "agent:"):
			c.Agents = append(c.Agents, strings.TrimPrefix(p, "agent:"))
		case strings.HasPrefix(p, "workflow:"):
			c.Workflows = append(c.Workflows, strings.TrimPrefix(p, "workflow:"))
		case p == "plugin:manifest": // a configuration recorded before 0.50.0, when MACH ran as a plugin
			c.PluginManifest = true
		}
	}
	var bm, am map[string]string
	if before.Models != nil {
		bm = *before.Models
	}
	if after.Models != nil {
		am = *after.Models
	}
	tiers := map[string]bool{}
	for k, v := range bm {
		if w, ok := am[k]; !ok || w != v {
			tiers[k] = true
		}
	}
	for k, v := range am {
		if w, ok := bm[k]; !ok || w != v {
			tiers[k] = true
		}
	}
	c.Models = sortedKeys(tiers)
	if (before.Models == nil) != (after.Models == nil) && len(c.Models) == 0 {
		c.Models = []string{"(model tiers recorded on one side only)"}
	}
	c.Any = before.Digest != after.Digest
	return c
}

func val(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// evalSettings is the clone's settings: the configuration's own, with the eval's fixed safety settings on top. Model
// tiers, review and build settings are untouched; only where tickets live, merging, the supervisor, notifications and
// publishing change.
func evalSettings(data []byte) ([]byte, error) {
	var s map[string]any
	if json.Unmarshal(data, &s) != nil || s == nil {
		s = map[string]any{}
	}
	section := func(name string) map[string]any {
		m, _ := s[name].(map[string]any)
		if m == nil {
			m = map[string]any{}
		}
		s[name] = m
		return m
	}
	tickets := section("tickets")
	delete(tickets, "commands")
	delete(tickets, "github")
	tickets["provider"] = "local"
	merge := section("merge")
	merge["mode"] = "manual"
	merge["auto"] = map[string]any{"low": false, "medium": false, "high": false}
	factory := section("factory")
	factory["supervisor"], factory["notifications"], factory["monitoring_requests"] = false, false, false
	delete(section("records"), "publish_command")
	return json.Marshal(s, jsontext.WithIndent("  "), json.Deterministic(true))
}
