package executor

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/store"
)

// PluginError is MACH that could not be prepared as a plugin for an unattended run; nothing is started.
type PluginError struct{ Message string }

func (e *PluginError) Error() string { return e.Message }

func pluginErr(format string, args ...any) error { return &PluginError{fmt.Sprintf(format, args...)} }

// PluginFolder is the generated plugin's folder under .factory/local.
const PluginFolder = "claude-plugin"

const pluginStamp = ".mach-factory-plugin.json"

// notForTheFactory are people's skills (a product manager's, anyone's idea); an unattended run has no use for them.
var notForTheFactory = map[string]bool{"studio": true, "idea": true}

// Boundary is where the run loads MACH from, and the workflow's name there.
type Boundary struct {
	Kind      string   `json:"kind"` // "project": generated from the project's .claude folder
	PluginDir string   `json:"plugin_dir"`
	Workflow  string   `json:"workflow"`
	AddDirs   []string `json:"add_dirs"`
	Denied    []string `json:"denied"`
}

// Plugin prepares MACH as the run's only plugin. Restricted mode ignores the project's .claude folder, so MACH, as
// installed there, is written as a plugin at a stable path in the project's git-ignored local state
// (.factory/local/claude-plugin) and loaded with --plugin-dir. The names are the plugin's: mach:belt, mach:builder.
func Plugin(project string, now time.Time) (Boundary, error) {
	dir, err := ProjectPlugin(project, now)
	if err != nil {
		return Boundary{}, err
	}
	return Boundary{Kind: "project", PluginDir: dir, Workflow: Workflow, AddDirs: []string{}, Denied: Protected(project, dir)}, nil
}

var frontName = regexp.MustCompile(`(?m)^name:\s*(\S+)\s*$`)

// unprefixed undoes the installer's renaming: front matter "name: mach-build" back to "name: build".
func unprefixed(text, name string) string {
	if !strings.HasPrefix(text, "---\n") {
		return text
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return text
	}
	end += 4
	installed := "mach-" + name
	if name == "run" {
		installed = "mach" // the run skill is plain mach in a project
	}
	head, done := text[:end], false
	head = frontName.ReplaceAllStringFunc(head, func(line string) string {
		if done || frontName.FindStringSubmatch(line)[1] != installed {
			return line
		}
		done = true
		return "name: " + name
	})
	return head + text[end:]
}

var (
	skillDirMach    = regexp.MustCompile(`(\$\{CLAUDE_SKILL_DIR\}/\.\./)mach-([a-z0-9-]+)/`)
	skillDirRun     = regexp.MustCompile(`(\$\{CLAUDE_SKILL_DIR\}/\.\./)mach/`)
	machRunCommand  = regexp.MustCompile(`/mach:run\b`)
	versionPatternR = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,40}$`)
)

func isWordish(b byte, extra string) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || strings.IndexByte(extra, b) >= 0
}

// pluginCommands turns a project's skill commands into the plugin's, only where a person would type one: never a path
// such as .claude/skills/mach-build/. /mach-<station> becomes /mach:<station>, and plain /mach becomes /mach:run.
func pluginCommands(text string, stations map[string]bool) string {
	var b strings.Builder
	for i := 0; i < len(text); {
		if !strings.HasPrefix(text[i:], "/mach") || i > 0 && isWordish(text[i-1], "./-") {
			b.WriteByte(text[i])
			i++
			continue
		}
		rest := text[i+5:]
		if strings.HasPrefix(rest, "-") {
			j := 1
			for j < len(rest) && isWordish(rest[j], "-") {
				j++
			}
			// the longest station name that ends at a word boundary
			name := ""
			for k := j; k > 1; k-- {
				if stations[rest[1:k]] && (k == len(rest) || !isWordish(rest[k], "")) {
					name = rest[1:k]
					break
				}
			}
			if name != "" {
				b.WriteString("/mach:" + name)
				i += 5 + 1 + len(name)
				continue
			}
		} else if rest == "" || !isWordish(rest[0], ":/.-") {
			b.WriteString("/mach:run")
			i += 5
			continue
		}
		b.WriteString("/mach")
		i += 5
	}
	return b.String()
}

// ProjectFiles is the plugin's files, built from the project's .claude folder by undoing the installer's renames.
func ProjectFiles(project string) (map[string][]byte, error) {
	source := filepath.Join(project, ".claude")
	files := map[string][]byte{}
	stations := map[string]bool{}
	skills := filepath.Join(source, "skills")
	entries, _ := os.ReadDir(skills)
	var names []string
	for _, e := range entries {
		if e.Name() == "mach" || strings.HasPrefix(e.Name(), "mach-") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, dirName := range names {
		station := strings.TrimPrefix(dirName, "mach-")
		if dirName == "mach" {
			station = "run"
		}
		dir := filepath.Join(skills, dirName)
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() || notForTheFactory[station] {
			continue
		}
		stations[station] = true
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			if d.Type()&fs.ModeSymlink != 0 || !d.Type().IsRegular() {
				return nil
			}
			rel, _ := filepath.Rel(dir, path)
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if rel == "SKILL.md" {
				text := unprefixed(string(data), station)
				text = skillDirMach.ReplaceAllString(text, "${1}${2}/")
				text = skillDirRun.ReplaceAllString(text, "${1}run/")
				data = []byte(text)
			}
			files["skills/"+station+"/"+rel] = data
			return nil
		})
		if err != nil {
			return nil, pluginErr("MACH's %s skill could not be read: %v", station, err)
		}
	}
	if !stations["run"] {
		return nil, pluginErr("MACH's run skill is not installed in this project's .claude/skills.")
	}
	if err := seatSkills(project, skills, files, stations); err != nil {
		return nil, err
	}
	agents, _ := filepath.Glob(filepath.Join(source, "agents", "mach-*.md"))
	sort.Strings(agents)
	for _, path := range agents {
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "mach-"), ".md")
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, pluginErr("the agent %s could not be read: %v", name, err)
		}
		files["agents/"+name+".md"] = []byte(unprefixed(string(data), name))
	}
	belt := filepath.Join(source, "workflows", "mach-belt.js")
	if info, err := os.Lstat(belt); err != nil || !info.Mode().IsRegular() {
		return nil, pluginErr("The MACH belt workflow is not installed in this project's .claude/workflows.")
	}
	workflows, _ := filepath.Glob(filepath.Join(source, "workflows", "mach-*.js"))
	sort.Strings(workflows)
	for _, path := range workflows {
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "mach-"), ".js")
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, pluginErr("the workflow %s could not be read: %v", name, err)
		}
		installed := string(data)
		text := pluginCommands(installed, stations)
		text = strings.Replace(text, "  name: 'mach-"+name+"',", "  name: '"+name+"',", 1)
		back := machRunCommand.ReplaceAllString(text, "/mach")
		back = strings.ReplaceAll(back, "/mach:", "/mach-")
		back = strings.Replace(back, "  name: '"+name+"',", "  name: 'mach-"+name+"',", 1)
		if back != installed {
			return nil, pluginErr("The installed workflow %s could not be mapped back to MACH's plugin names.", filepath.Base(path))
		}
		files["workflows/"+name+".js"] = []byte(text)
	}
	version := "0.0.0"
	var manifest struct {
		Version string `json:"version"`
	}
	if store.Read(filepath.Join(store.In(project).Factory(), ".mach-manifest.json"), &manifest) == nil && versionPatternR.MatchString(manifest.Version) {
		version = manifest.Version
	}
	plugin, _ := store.Marshal(struct {
		Name        string `json:"name"`
		Version     string `json:"version"`
		Description string `json:"description"`
	}{"mach", version, "MACH as installed in this project, loaded by the Factory for unattended runs. Generated; do not edit."})
	files[".claude-plugin/plugin.json"] = plugin
	return files, nil
}

// seatSkills adds the skills the project's own review seats name (review.extra_seats, 0.52.0) that are installed in
// its .claude/skills, so a seat's reviewer can load one in an unattended run, as mach:<skill>. Copied as written: a
// skill is the project's own guidance on how to review, and changes no tool the run allows. A seat whose skill is
// elsewhere (the person's own folder, a plugin) is not seated in a supervised run; the review station says so.
func seatSkills(project, skills string, files map[string][]byte, stations map[string]bool) error {
	cfg, err := config.Load(project)
	if err != nil {
		return nil // the settings file is said elsewhere; MACH's own skills are still the plugin
	}
	seats, _ := cfg.Review.Seats()
	for _, seat := range seats {
		if seat.PluginSkill() || stations[seat.Skill] || notForTheFactory[seat.Skill] {
			continue
		}
		dir := filepath.Join(skills, seat.Skill)
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() || !isFile(filepath.Join(dir, "SKILL.md")) {
			continue
		}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			if d.Type()&fs.ModeSymlink != 0 || !d.Type().IsRegular() {
				return nil
			}
			rel, _ := filepath.Rel(dir, path)
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files["skills/"+seat.Skill+"/"+filepath.ToSlash(rel)] = data
			return nil
		})
		if err != nil {
			return pluginErr("the skill %s, which the project's review seat %s names, could not be read: %v", seat.Skill, seat.Name, err)
		}
	}
	return nil
}

func isFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&fs.ModeSymlink != 0
}

// ProjectPlugin writes the generated plugin, or leaves it alone when it already matches what is installed. The path
// never changes; it is rebuilt only when the installed files change, beside the old one and then swapped in, so a run
// that is reading it sees a whole plugin.
func ProjectPlugin(project string, now time.Time) (string, error) {
	l := store.In(project)
	for _, path := range []string{l.Factory(), l.Local()} {
		if isLink(path) {
			return "", pluginErr("%s is a symbolic link; the Factory's plugin is not written through one.", path)
		}
	}
	target := l.Local(PluginFolder)
	if isLink(target) {
		return "", pluginErr("%s is a symbolic link; the Factory's plugin is not written through one.", target)
	}
	files, err := ProjectFiles(project)
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	digest := sha256.New()
	for _, name := range names {
		sum := sha256.Sum256(files[name])
		digest.Write(append(append([]byte(name), 0), sum[:]...))
	}
	want := hex.EncodeToString(digest.Sum(nil))
	var stamp struct {
		Digest string `json:"digest"`
	}
	if info, err := os.Stat(target); err == nil && info.IsDir() && store.Read(filepath.Join(target, pluginStamp), &stamp) == nil && stamp.Digest == want {
		return target, nil
	}
	if err := os.MkdirAll(l.Local(), 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(l.Local(), 0o700)
	pid := strconv.Itoa(os.Getpid())
	fresh := l.Local(PluginFolder + ".next-" + pid)
	_ = os.RemoveAll(fresh)
	for _, name := range names {
		if err := store.WriteFile(filepath.Join(fresh, filepath.FromSlash(name)), files[name], 0o644); err != nil {
			return "", err
		}
	}
	if err := store.Write(filepath.Join(fresh, pluginStamp), map[string]string{"digest": want, "generated_at": stampZ(now), "from": ".claude"}); err != nil {
		return "", err
	}
	old := l.Local(PluginFolder + ".old-" + pid)
	if _, err := os.Lstat(target); err == nil {
		if err := os.Rename(target, old); err != nil {
			return "", err
		}
	}
	if err := os.Rename(fresh, target); err != nil {
		return "", err
	}
	_ = os.RemoveAll(old)
	return target, nil
}

// stampZ is a time as the Factory's machine-local records hold it ("2026-12-04T09:15:02Z", as 0.38.1 wrote them).
func stampZ(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }
