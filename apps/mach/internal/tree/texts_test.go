package tree

import (
	"errors"
	"flag"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/setup"
	"mach/internal/studio"
)

// The texts that drive MACH's agents (skills/**, agents/**, templates/**, workflows/belt.js) are what `mach install`
// writes into a project. These tests hold them to the one program: no Python, no plugin form, and every `mach <area>
// <verb>` they name is a command of the program with flags it declares. `make validate` runs every TestTheTexts test.

// repoRoot is the repository's root, from this package's folder.
const repoRoot = "../../../.."

// textFiles is every file of the texts, as slash paths from the repository's root.
func textFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, top := range []string{"skills", "agents", "templates"} {
		err := filepath.WalkDir(filepath.Join(repoRoot, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				rel, _ := filepath.Rel(repoRoot, path)
				files = append(files, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	files = append(files, "workflows/belt.js")
	if len(files) < 40 {
		t.Fatalf("the texts were not found: %d files", len(files))
	}
	return files
}

func readText(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// machScripts is the name of every Python file MACH 0.38.1 had that a text could still name.
func machScripts(t *testing.T) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	for _, n := range []string{"act.py", "activation.py", "adr.py", "app.py", "app_run.py", "audit.py", "audit_state.py", "baseline.py",
		"browser.py", "build.py", "cell.py", "change_record.py", "claim.py", "cleanup.py", "collab.py", "command_env.py", "commands.py",
		"current.py", "decide.py", "dependencies.py", "design.py", "diagrams.py", "doctor.py", "documents.py", "driver.py", "effects.py",
		"evals.py", "executor.py", "explain.py", "faults.py", "from_github.py", "handoff.py", "idea.py", "intake.py", "issue_rules.py",
		"issues.py", "jira_export.py", "join.py", "keep_records.py", "landing.py", "lanes.py", "lifecycle.py", "mach_verify.py", "merge.py",
		"mocks.py", "models.py", "monitoring.py", "needs.py", "neighbours.py", "notify.py", "observe.py", "one_writer.py", "parking.py",
		"pickup.py", "policies.py", "policy.py", "prd.py", "product.py", "project_archive.py", "project_export.py", "project_ids.py",
		"project_import.py", "provenance.py", "pull.py", "qualify.py", "replaced.py", "requests_in.py", "review.py", "rounds.py", "run.py",
		"scan.py", "scans.py", "schedule.py", "selfreport.py", "service.py", "shape.py", "shape_route.py", "shipped.py", "slow_commands.py",
		"small.py", "small_change.py", "studio.py", "supervisor.py", "ticket.py", "timing.py", "validate_brief.py", "validate_slice.py",
		"verify.py", "workspace.py"} {
		names[n] = true
	}
	return names
}

var (
	pyNameRE     = regexp.MustCompile(`(^|[\s` + "`" + `'"(/])([A-Za-z_][A-Za-z0-9_]*\.py)\b`)
	pluginFormRE = regexp.MustCompile(`(/?)mach:([a-z][a-z0-9-]*)`)
	pluginWordRE = regexp.MustCompile(`(?i)\b(with|as|from) the plugin\b|\bas a plugin\b|\bplugin form\b`)
)

// labels are the GitHub labels and markers MACH writes as mach:<word>: words of the trackers, not the plugin's names.
var labels = map[string]bool{"slice": true, "ready": true, "request": true, "question": true, "building": true, "project": true, "begin": true,
	"end": true, "shipped": true, "idea": true, "alive": true, "state": true}

func TestTheTextsNameNoPythonNorThePlugin(t *testing.T) {
	scripts := machScripts(t)
	plugin := map[string]bool{"run": true, "belt": true}
	skills, _ := filepath.Glob(filepath.Join(repoRoot, "skills", "*", "SKILL.md"))
	agents, _ := filepath.Glob(filepath.Join(repoRoot, "agents", "*.md"))
	for _, p := range skills {
		plugin[filepath.Base(filepath.Dir(p))] = true
	}
	for _, p := range agents {
		plugin[strings.TrimSuffix(filepath.Base(p), ".md")] = true
	}
	for _, name := range textFiles(t) {
		for i, line := range strings.Split(readText(t, name), "\n") {
			at := func(why string) { t.Errorf("%s:%d: %s: %s", name, i+1, why, cut(line)) }
			for rest := line; ; {
				k := strings.Index(rest, "python3")
				if k < 0 {
					break
				}
				// A project's own command (python3 -m unittest) is the project's, not MACH's.
				if !strings.HasPrefix(rest[k+len("python3"):], " -m ") {
					at("python3")
				}
				rest = rest[k+1:]
			}
			for _, m := range pyNameRE.FindAllStringSubmatch(line, -1) {
				before := m[0][:len(m[0])-len(m[2])]
				if scripts[m[2]] && (before != "/" || strings.Contains(line, "scripts/"+m[2])) {
					at("MACH's Python file " + m[2])
				}
			}
			for _, word := range []string{"mach-installer", "CLAUDE_PLUGIN_ROOT", "mach_verify", "import mach_verify"} {
				if strings.Contains(line, word) {
					at(word)
				}
			}
			for _, m := range pluginFormRE.FindAllStringSubmatch(line, -1) {
				if m[1] == "/" || plugin[m[2]] && !labels[m[2]] {
					at("the plugin's name " + m[0])
				}
			}
			if pluginWordRE.MatchString(line) {
				at("MACH as a plugin")
			}
		}
	}
}

func cut(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 160 {
		return s[:160] + "..."
	}
	return s
}

var (
	textBlockRE  = regexp.MustCompile("(?s)```([^\n`]*)\n(.*?)```")
	textSpanRE   = regexp.MustCompile("`([^`\n]+)`")
	textDefineRE = regexp.MustCompile("`([A-Z]+)` below means `([^`]+)`")
	textNameRE   = regexp.MustCompile(`^([A-Z]+)( |$)`)
)

// commandsRoot is the program's command tree, with the commands of the parts not joined to it yet (`mach install` and
// the rest of setup, `mach studio`) added from their packages, so the texts are checked against them now; once
// tree.Root has them, its own are used.
func commandsRoot() *cli.Command {
	root := Root("test")
	extra := setup.Commands(setup.Needs{})
	extra = append(extra, studio.Commands(studio.Needs{})...)
	for _, c := range extra {
		if find(root, c.Name) == nil {
			root.Sub = append(root.Sub, c)
		}
	}
	return root
}

// isPlaceholder is a word of a usage form, not a word the program reads: <ticket>, [<task>], ..., a|b.
func isPlaceholder(word string) bool {
	return word == "" || strings.HasPrefix(word, "<") || strings.HasPrefix(word, "[") || strings.HasPrefix(word, "(") ||
		strings.HasPrefix(word, "{") || strings.HasPrefix(word, "$") || strings.Contains(word, "...") || word == "|" || word == "…"
}

// commandProblem is why argv (the words after `mach`) is not a command of the program, or "". A group named on its own
// is a name of an area, and a group followed by a placeholder (`mach build <command>`) is a usage form: both are fine.
func commandProblem(root *cli.Command, argv []string) string {
	cmd, i := root, 0
	for i < len(argv) {
		next := find(cmd, argv[i])
		if next == nil {
			break
		}
		cmd, i = next, i+1
	}
	rest := argv[i:]
	if cmd == root {
		if len(rest) == 0 || isPlaceholder(rest[0]) {
			return ""
		}
		return "'" + rest[0] + "' is not a command of mach"
	}
	if cmd.Run == nil {
		if len(rest) == 0 || isPlaceholder(rest[0]) || strings.HasPrefix(rest[0], "-") {
			return ""
		}
		return "'" + rest[0] + "' is not a command of mach " + strings.Join(argv[:i], " ")
	}
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.String("project", "", "")
	fs.Bool("json", false, "")
	if cmd.Flags != nil {
		cmd.Flags(fs)
	}
	var words []string
	for _, w := range rest {
		if w == "--" {
			break
		}
		w = strings.Trim(w, "[](){}\"'")
		if strings.HasPrefix(w, "<") {
			w = "1" // a placeholder value, which a number flag reads too
		}
		if strings.HasPrefix(w, "--") && strings.Contains(w, "|") {
			words = append(words, strings.Split(w, "|")...) // --useful|--not-useful
			continue
		}
		if w != "" && w != "|" && w != "..." {
			words = append(words, w)
		}
	}
	for len(words) > 0 {
		if err := fs.Parse(words); err != nil {
			if strings.Contains(err.Error(), "flag needs an argument") {
				return "" // prose that names a flag without its value
			}
			return "mach " + strings.Join(argv[:i], " ") + ": " + err.Error()
		}
		if words = fs.Args(); len(words) > 0 {
			words = words[1:]
		}
	}
	return ""
}

// shellEnd is a word after which a command line is no longer the program's: a pipe, a chain, a redirect, a heredoc.
func shellEnd(word string) bool {
	return word == "&&" || word == "||" || word == ";" || strings.HasPrefix(word, "<<") || strings.HasPrefix(word, ">") ||
		strings.HasPrefix(word, "2>") || strings.HasPrefix(word, "1>")
}

// programAt is whether a word names MACH's program: mach, or a path ending in /bin/mach, quoted or not.
func programAt(word string) bool {
	word = strings.Trim(word, `"'`)
	return word == "mach" || strings.HasSuffix(word, "/bin/mach")
}

// machCommands is every command line of the program a text names: in a code span or a line of a code block, after
// the text's command names (`RUN`, `BUILD`, ...) are expanded by their definitions.
func machCommands(text string, defs map[string]string) [][]string {
	var lines []string
	for _, b := range textBlockRE.FindAllStringSubmatch(text, -1) {
		if strings.TrimSpace(b[1]) == "mermaid" {
			continue
		}
		lines = append(lines, strings.Split(b[2], "\n")...)
	}
	for _, s := range textSpanRE.FindAllStringSubmatch(textBlockRE.ReplaceAllString(text, ""), -1) {
		lines = append(lines, s[1])
	}
	var out [][]string
	for _, line := range lines {
		line = strings.ReplaceAll(strings.TrimSpace(line), `\|`, "|")
		if m := textNameRE.FindStringSubmatch(line); m != nil && defs[m[1]] != "" {
			line = defs[m[1]] + line[len(m[1]):]
		}
		line = strings.ReplaceAll(line, "<project>", "/p")
		words := strings.Fields(line)
		for i, w := range words {
			if !programAt(w) || i > 0 && strings.HasSuffix(words[i-1], "=") {
				continue
			}
			var argv []string
			for _, a := range words[i+1:] {
				if shellEnd(a) {
					break
				}
				argv = append(argv, strings.TrimRight(a, ".,;:"))
			}
			if len(argv) > 0 {
				out = append(out, argv)
			}
		}
	}
	return out
}

// textDefinitions is every command name the texts define, and what it means.
func textDefinitions(t *testing.T, files []string) map[string]string {
	t.Helper()
	defs := map[string]string{}
	for _, name := range files {
		for _, m := range textDefineRE.FindAllStringSubmatch(readText(t, name), -1) {
			if had, ok := defs[m[1]]; ok && had != m[2] {
				t.Errorf("%s defines %s as %q; another text defines it as %q", name, m[1], m[2], had)
			}
			defs[m[1]] = m[2]
		}
	}
	return defs
}

func TestTheTextsNameOnlyCommandsMachHas(t *testing.T) {
	root := commandsRoot()
	files := textFiles(t)
	defs := textDefinitions(t, files)
	for name, def := range defs {
		if !strings.HasPrefix(def, "<project>/.factory/bin/mach") {
			t.Errorf("%s is %q: a command name means MACH's program by its absolute path", name, def)
		}
	}
	checked := 0
	for _, name := range files {
		if !strings.HasSuffix(name, ".md") {
			continue // belt.js builds its command lines in code; its own test runs them against the program
		}
		for _, argv := range machCommands(readText(t, name), defs) {
			checked++
			if why := commandProblem(root, argv); why != "" {
				t.Errorf("%s: mach %s: %s", name, strings.Join(argv, " "), why)
			}
		}
	}
	if checked < 300 {
		t.Errorf("only %d command lines were found in the texts", checked)
	}
}

// The checker itself: what it lets through and what it does not.
func TestTheTextsCommandCheckerTellsCommandsApart(t *testing.T) {
	root := commandsRoot()
	defs := map[string]string{"BUILD": "<project>/.factory/bin/mach build"}
	for text, want := range map[string]bool{
		"`BUILD next <ticket> --holder <H>`":                                        true,
		"`BUILD nxt <ticket>`":                                                      false,
		"`BUILD next <ticket> --holders H`":                                         false,
		"`mach decide do <ticket> carry-on --guidance \"<w>\"`":                     true,
		"`mach build <command>`":                                                    true,
		"`mach verify`":                                                             true,
		"`mach verify do`":                                                          true,
		"`mach verify do fetch /x`":                                                 false,
		"`mach stations`":                                                           false,
		"`.factory/bin/mach installed`":                                             true,
		"`.factory/bin/mach status --project /x --json`":                            true,
		"`mach studio slice ready <SLICE-NNN> --without-mocks`":                     true,
		"`mach review rate <t> --finding <f> --useful|--not-useful`":                true,
		"```sh\nmach verify do http GET /cart --expect-status 201 > /dev/null\n```": true,
		"```sh\nmach verify do http GET /cart --status 201\n```":                    false,
	} {
		bad := false
		for _, argv := range machCommands(text, defs) {
			if commandProblem(root, argv) != "" {
				bad = true
			}
		}
		if bad == want {
			t.Errorf("%q: passes %v", text, !bad)
		}
	}
}

// frontMatter is a skill's or agent's front matter as keys and values (a list as its items joined by newlines), or an
// error that says what is malformed.
func frontMatter(text string) (map[string]string, []string, error) {
	if !strings.HasPrefix(text, "---\n") {
		return nil, nil, errors.New("does not start with a front matter line ---")
	}
	end := strings.Index(text[4:], "\n---\n")
	if end < 0 {
		return nil, nil, errors.New("its front matter has no closing ---")
	}
	fields, order := map[string]string{}, []string{}
	last := ""
	for _, line := range strings.Split(text[4:4+end], "\n") {
		if item, ok := strings.CutPrefix(line, "  - "); ok && last != "" {
			fields[last] += item + "\n"
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || key == "" || strings.ContainsAny(key, " \t") {
			return nil, nil, errors.New("line " + strings.TrimSpace(line) + " is not key: value")
		}
		if _, dup := fields[key]; dup {
			return nil, nil, errors.New(key + " is given twice")
		}
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, `"`) {
			if len(value) < 2 || !strings.HasSuffix(value, `"`) || strings.Contains(value[1:len(value)-1], `"`) && !strings.Contains(value, `\"`) {
				return nil, nil, errors.New(key + "'s quoted value is not closed, or holds an unescaped quote")
			}
		}
		fields[key], last = value, key
		order = append(order, key)
	}
	return fields, order, nil
}

func TestTheTextsFrontMatterIsWellFormedAndNamesItsFolder(t *testing.T) {
	skillKeys := []string{"name", "description", "argument-hint", "allowed-tools", "compatibility", "effort", "model", "disable-model-invocation"}
	agentKeys := []string{"name", "description", "model", "effort", "tools", "color"}
	dirs, err := os.ReadDir(filepath.Join(repoRoot, "skills"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		name := "skills/" + d.Name() + "/SKILL.md"
		if _, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(name))); err != nil {
			t.Errorf("skills/%s has no SKILL.md", d.Name())
			continue
		}
		checkFrontMatter(t, name, d.Name(), skillKeys, seen)
		// Every file of its own a skill names is there (0.38.1 PackagingTest).
		for _, m := range regexp.MustCompile("`((?:references|assets)/[\\w./-]+)`").FindAllStringSubmatch(readText(t, name), -1) {
			if _, err := os.Stat(filepath.Join(repoRoot, "skills", d.Name(), filepath.FromSlash(m[1]))); err != nil {
				t.Errorf("%s names %s, which it does not have", name, m[1])
			}
		}
	}
	agents, _ := filepath.Glob(filepath.Join(repoRoot, "agents", "*.md"))
	if len(agents) == 0 || len(seen) < 10 {
		t.Fatalf("skills %d, agents %d", len(seen), len(agents))
	}
	for _, p := range agents {
		stem := strings.TrimSuffix(filepath.Base(p), ".md")
		checkFrontMatter(t, "agents/"+filepath.Base(p), stem, agentKeys, map[string]string{})
	}
	// The run skill is /mach, every other /mach-<name>: no skill may be named so that two installed names meet.
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if strings.HasPrefix(n, "mach") {
			t.Errorf("skill %s: the install adds mach- itself", n)
		}
	}
}

// The run skill keeps what every input needs and names one file of its references folder for each input's steps: every
// file it names is there, every file there is named, and its table says to read one before acting.
func TestTheTextsRunSkillNamesEveryReferenceItHas(t *testing.T) {
	text := readText(t, "skills/run/SKILL.md")
	named := map[string]bool{}
	for _, m := range regexp.MustCompile("`\\$\\{CLAUDE_SKILL_DIR\\}/references/([\\w.-]+\\.md)`").FindAllStringSubmatch(text, -1) {
		named[m[1]] = true
		if _, err := os.Stat(filepath.Join(repoRoot, "skills", "run", "references", m[1])); err != nil {
			t.Errorf("the run skill names references/%s, which it does not have", m[1])
		}
	}
	have, _ := filepath.Glob(filepath.Join(repoRoot, "skills", "run", "references", "*.md"))
	if len(have) < 10 {
		t.Fatalf("the run skill has %d reference files", len(have))
	}
	for _, p := range have {
		name := filepath.Base(p)
		if !named[name] {
			t.Errorf("skills/run/references/%s is named nowhere in the run skill, so nothing reads it", name)
		}
		// Claude Code fills these in, and the install renames a skill, only in SKILL.md.
		for _, word := range []string{"${CLAUDE_SKILL_DIR}", "$ARGUMENTS", "```!"} {
			if strings.Contains(readText(t, "skills/run/references/"+name), word) {
				t.Errorf("skills/run/references/%s has %s, which is filled in only in SKILL.md", name, word)
			}
		}
	}
	for _, words := range []string{"read its file with the Read tool before you do anything for that input", "\n## Rules\n",
		"\n## Locating MACH's program\n", "A person's request is carried out"} {
		if !strings.Contains(text, words) {
			t.Errorf("the run skill does not say %q", words)
		}
	}
}

// The studio skill is a router like the run skill: each input's steps are in a reference file its table names.
func TestTheTextsStudioSkillNamesEveryReferenceItHas(t *testing.T) {
	text := readText(t, "skills/studio/SKILL.md")
	named := map[string]bool{}
	for _, m := range regexp.MustCompile("`\\$\\{CLAUDE_SKILL_DIR\\}/references/([\\w.-]+\\.md)`").FindAllStringSubmatch(text, -1) {
		named[m[1]] = true
		if _, err := os.Stat(filepath.Join(repoRoot, "skills", "studio", "references", m[1])); err != nil {
			t.Errorf("the studio skill names references/%s, which it does not have", m[1])
		}
	}
	have, _ := filepath.Glob(filepath.Join(repoRoot, "skills", "studio", "references", "*.md"))
	if len(have) < 10 {
		t.Fatalf("the studio skill has %d reference files", len(have))
	}
	for _, p := range have {
		name := filepath.Base(p)
		if !named[name] {
			t.Errorf("skills/studio/references/%s is named nowhere in the studio skill, so nothing reads it", name)
		}
		// Claude Code fills these in, and the install renames a skill, only in SKILL.md.
		for _, word := range []string{"${CLAUDE_SKILL_DIR}", "$ARGUMENTS", "```!"} {
			if strings.Contains(readText(t, "skills/studio/references/"+name), word) {
				t.Errorf("skills/studio/references/%s has %s, which is filled in only in SKILL.md", name, word)
			}
		}
	}
	for _, words := range []string{"read its file with the Read tool before you do anything for that input", "\n## Guardrails\n",
		"\n## Start: where things stand\n", "**Never blocked.**"} {
		if !strings.Contains(text, words) {
			t.Errorf("the studio skill does not say %q", words)
		}
	}
}

func checkFrontMatter(t *testing.T, file, want string, allowed []string, seen map[string]string) {
	t.Helper()
	fields, order, err := frontMatter(readText(t, file))
	if err != nil {
		t.Errorf("%s: %v", file, err)
		return
	}
	for _, k := range order {
		if !slices.Contains(allowed, k) {
			t.Errorf("%s: %s is not a front matter key MACH uses (%s)", file, k, strings.Join(allowed, ", "))
		}
	}
	if fields["name"] != want {
		t.Errorf("%s: name is %q, not its own name %q", file, fields["name"], want)
	}
	if other, ok := seen[fields["name"]]; ok {
		t.Errorf("%s and %s have the same name", file, other)
	}
	seen[fields["name"]] = file
	if len(fields["description"]) < 40 {
		t.Errorf("%s: its description is missing or too short to say when to use it", file)
	}
	if tools, ok := fields["allowed-tools"]; ok {
		for _, rule := range strings.Split(strings.TrimSpace(tools), "\n") {
			if !regexp.MustCompile(`^Bash\(.+ \*\)$`).MatchString(rule) {
				t.Errorf("%s: allowed-tools rule %q", file, rule)
			}
		}
	}
	if m := fields["model"]; m != "" && !slices.Contains([]string{"opus", "sonnet", "haiku", "fable", "inherit"}, m) {
		t.Errorf("%s: model %q", file, m)
	}
}
