package setup

import (
	"bytes"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
)

// item is one file an install writes.
type item struct {
	dest       string // slash path in the project
	data       []byte
	seed       bool // created when absent and then the project's own; otherwise MACH's, brought to this version
	executable bool
}

// projectName is a skill's name in a project: the run skill is the Factory's one command, /mach; every other is
// /mach-<station>.
func projectName(skill string) string {
	if skill == "run" {
		return "mach"
	}
	return "mach-" + skill
}

var (
	nameLine = regexp.MustCompile(`(?m)^name:\s*(\S+)\s*$`)
	// A skill that names a file of another skill names it beside its own folder: skills/run/ in the repository,
	// .claude/skills/mach/ in a project.
	siblingRef = regexp.MustCompile(`\$\{CLAUDE_SKILL_DIR\}/\.\./([a-z]+)/`)
	pluginRun  = regexp.MustCompile(`/mach:run\b`)
)

// renamed gives a skill, agent or workflow of the repository its installed name in its front matter.
func renamed(text, name string) string {
	if !strings.HasPrefix(text, "---\n") {
		return text
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return text
	}
	end += 4
	head := text[:end]
	done := false
	head = nameLine.ReplaceAllStringFunc(head, func(found string) string {
		if done {
			return found
		}
		done = true
		return "name: " + name
	})
	return head + text[end:]
}

// skillItems are the skills, agents and workflows, with their project names (0.38.1: skill_items).
func skillItems(fsys fs.FS) ([]item, error) {
	var items []item
	skills, err := fs.ReadDir(fsys, "skills")
	if err != nil {
		return nil, err
	}
	for _, s := range skills {
		if !s.IsDir() || notInstalled[s.Name()] {
			continue
		}
		root := path.Join("skills", s.Name())
		err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || skipped(d.Name()) {
				return err
			}
			rel := strings.TrimPrefix(p, root+"/")
			if strings.HasPrefix(rel, "scripts/") {
				return nil // never installed: MACH's program does what the scripts did
			}
			data, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			if rel == "SKILL.md" {
				text := renamed(string(data), projectName(s.Name()))
				text = siblingRef.ReplaceAllStringFunc(text, func(found string) string {
					return "${CLAUDE_SKILL_DIR}/../" + projectName(siblingRef.FindStringSubmatch(found)[1]) + "/"
				})
				data = []byte(text)
			}
			items = append(items, item{dest: ".claude/skills/" + projectName(s.Name()) + "/" + rel, data: data})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	agents, _ := fs.Glob(fsys, "agents/*.md")
	for _, p := range agents {
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, err
		}
		stem := strings.TrimSuffix(path.Base(p), ".md")
		items = append(items, item{dest: ".claude/agents/mach-" + path.Base(p), data: []byte(renamed(string(data), "mach-"+stem))})
	}
	workflows, _ := fs.Glob(fsys, "workflows/*.js")
	for _, p := range workflows {
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, err
		}
		// The repository's texts still name the skills as the dropped plugin form did (/mach:<station>, /mach:run): in a
		// project they are /mach-<station>, and the run skill is /mach. The workflow is mach-<name>.
		stem := strings.TrimSuffix(path.Base(p), ".js")
		text := pluginRun.ReplaceAllString(string(data), "/mach")
		text = strings.ReplaceAll(text, "/mach:", "/mach-")
		text = strings.Replace(text, "  name: '"+stem+"',", "  name: 'mach-"+stem+"',", 1)
		items = append(items, item{dest: ".claude/workflows/mach-" + path.Base(p), data: []byte(text)})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].dest < items[j].dest })
	return items, nil
}

// seedItems are the project's settings, review rules and agent roles, written only where absent. provider, isolation and
// merge go into a configuration this install creates (tickets.provider, workspace.isolation and merge.method).
func seedItems(fsys fs.FS, provider, isolation, merge string) ([]item, error) {
	var items []item
	for _, dest := range sortedKeys(seeds) {
		data, err := fs.ReadFile(fsys, seeds[dest])
		if err != nil {
			return nil, fmt.Errorf("this build of mach carries no %s: %w", seeds[dest], err)
		}
		if dest == configDest {
			if data, err = configSeed(data, provider, isolation, merge); err != nil {
				return nil, err
			}
		}
		items = append(items, item{dest: dest, data: data, seed: true})
	}
	return items, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// configSeed is the configuration template with tickets.provider, workspace.isolation and merge.method set, laid out as
// the template is: the template's own value is replaced where it stands, and set as a new member only where the
// template has none.
func configSeed(data []byte, provider, isolation, merge string) ([]byte, error) {
	var err error
	if provider != "" && provider != "local" {
		if data, err = setTemplateValue(data, "tickets", "provider", "local", provider); err != nil {
			return nil, err
		}
	}
	if isolation != "" && isolation != isolationDefault {
		if data, err = setTemplateValue(data, "workspace", "isolation", isolationDefault, isolation); err != nil {
			return nil, err
		}
	}
	if merge != "" && merge != mergeDefault {
		if data, err = setTemplateValue(data, "merge", "method", mergeDefault, merge); err != nil {
			return nil, err
		}
	}
	return data, nil
}

func setTemplateValue(data []byte, section, key, was, value string) ([]byte, error) {
	// The key may follow other members of its section ("merge": {"mode": ..., "method": ...}), never a nested object.
	pattern := regexp.MustCompile(`("` + section + `":\s*\{[^{}]*?"` + key + `":\s*)"` + regexp.QuoteMeta(was) + `"`)
	if loc := pattern.FindSubmatchIndex(data); loc != nil {
		var b bytes.Buffer
		b.Write(data[:loc[3]])
		b.WriteString(`"` + value + `"`)
		b.Write(data[loc[1]:])
		return b.Bytes(), nil
	}
	return setJSON(data, []string{section, key}, value)
}
