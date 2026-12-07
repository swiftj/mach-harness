package audit

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mach/internal/adr"
	"mach/internal/config"
)

// BaselineCommand is the command that drafts the baseline decision records from the repository.
const BaselineCommand = "/mach adr baseline"

// adrNotes are notes about the project's architecture decisions. A note never changes the score or the tier.
func adrNotes(ctx context.Context, project string, cfg *config.Config) []string {
	listing, err := adr.MainListing(ctx, project, cfg.ADR, "")
	if err != nil {
		return []string{"Architecture decisions were not checked: " + err.Error()}
	}
	var notes []string
	if missing := adr.CoverageOf(cfg.ADR, listing).Missing; len(missing) > 0 {
		notes = append(notes, fmt.Sprintf("Required topics with no accepted architecture decision (ADR) on the main branch in %s: %s. "+
			"No ticket is planned until each has one; draft them from the repository with %s. This note does not change the score.",
			listing.Dir, strings.Join(missing, ", "), BaselineCommand))
	}
	if n := len(listing.Problems); n > 0 {
		notes = append(notes, fmt.Sprintf("%d problem(s) in the ADR files, which hold up planning until an engineer fixes them: %s", n,
			strings.Join(listing.Problems[:min(3, n)], "; ")))
	}
	return notes
}

// Fixed ports in the project's test and server setup: two tickets that run them at the same time collide. Read from
// the files that usually hold them; a file that already uses MACH's number is never named.
var (
	portConfigRE  = regexp.MustCompile(`(?:^|/)(?:playwright|vite|vitest|webpack|cypress)\.config\.[cm]?[jt]s$`)
	composeRE     = regexp.MustCompile(`(?:^|/)(?:docker-)?compose(?:\.[\w-]+)?\.ya?ml$`)
	portRE        = regexp.MustCompile(`(?i)(?:localhost|127\.0\.0\.1|0\.0\.0\.0):(\d{2,5})\b|\bport\s*[:=]\s*(\d{2,5})\b|--port[= ](\d{2,5})\b|\bPORT=(\d{2,5})\b|(?:^|\s)-p\s+(\d{2,5})\b`)
	composePortRE = regexp.MustCompile(`^\s*-\s*["']?(?:[\d.]+:)?(\d{2,5}):\d{2,5}`)
	machNumberRE  = regexp.MustCompile(`MACH_PORT_BASE|MACH_CELL_INDEX`)
)

func firstGroup(m []string) int {
	for _, g := range m[1:] {
		if g != "" {
			n, _ := strconv.Atoi(g)
			return n
		}
	}
	return 0
}

func (r *repo) fixedPorts() []Port {
	var found []Port
	for _, name := range r.files {
		base := filepath.Base(name)
		if !portConfigRE.MatchString(name) && !composeRE.MatchString(name) && base != "package.json" {
			continue
		}
		parts := strings.Split(name, "/")
		if slices.ContainsFunc(parts[:len(parts)-1], func(p string) bool { return slices.Contains(skipDirs, p) }) {
			continue
		}
		text := readLimited(filepath.Join(r.project, name), 300_000)
		if text == "" || machNumberRE.MatchString(text) {
			continue
		}
		if base == "package.json" {
			var pkg struct {
				Scripts map[string]any `json:"scripts"`
			}
			_ = json.Unmarshal([]byte(text), &pkg)
			keys := make([]string, 0, len(pkg.Scripts))
			for k := range pkg.Scripts {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, script := range keys {
				if value, ok := pkg.Scripts[script].(string); ok {
					if m := portRE.FindStringSubmatch(value); m != nil {
						found = append(found, Port{File: name, Where: `script "` + script + `"`, Port: firstGroup(m)})
					}
				}
			}
			continue
		}
		pattern := portRE
		if composeRE.MatchString(name) {
			pattern = composePortRE
		}
		for i, line := range strings.Split(text, "\n") {
			trimmed := strings.TrimSpace(line)
			if m := pattern.FindStringSubmatch(line); m != nil && !strings.HasPrefix(trimmed, "//") && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "*") {
				found = append(found, Port{File: name, Where: fmt.Sprintf("line %d", i+1), Port: firstGroup(m)})
			}
		}
	}
	return found[:min(20, len(found))]
}

func portNote(ports []Port) string {
	var places []string
	for _, p := range ports[:min(5, len(ports))] {
		places = append(places, fmt.Sprintf("%s %s (%d)", p.File, p.Where, p.Port))
	}
	more := ""
	if len(ports) > 5 {
		more = fmt.Sprintf("; and %d more", len(ports)-5)
	}
	return "The project's test or server setup names a fixed port: " + strings.Join(places, "; ") + more + ". Tickets are built at the same time, " +
		"each in its own checkout, and two that start this at once collide on the port. MACH gives every command it runs MACH_CELL_INDEX, " +
		"a number no other checkout on this machine has while it exists, and MACH_PORT_BASE (20000 plus ten times that number): build the " +
		"port from it, such as process.env.MACH_PORT_BASE ?? 3000. This note does not change the score."
}

var gitignoreLines = map[string][]string{
	"base":   {".DS_Store", "*.log", ".env", ".env.*", "!.env.example"},
	"python": {"__pycache__/", "*.py[cod]", ".venv/", "venv/", ".pytest_cache/", ".mypy_cache/", ".ruff_cache/", "dist/", "build/", "*.egg-info/", ".coverage", "htmlcov/"},
	"node":   {"node_modules/", "dist/", "build/", "coverage/", ".next/", "*.tsbuildinfo"},
	"go":     {"bin/", "*.test", "*.out"},
	"rust":   {"target/"},
	"java":   {"target/", "build/", ".gradle/", "*.class"},
	"bazel":  {"bazel-*"},
}

// fixGitignore writes a .gitignore for the project's stacks when it has none; "" when nothing was done.
func (r *repo) fixGitignore() (string, error) {
	if r.has(".gitignore") {
		return "", nil
	}
	lines := slices.Clone(gitignoreLines["base"])
	for _, stack := range r.stacks {
		for _, entry := range gitignoreLines[stack] {
			if !slices.Contains(lines, entry) {
				lines = append(lines, entry)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(r.project, ".gitignore"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return "", fmt.Errorf("writing .gitignore: %w", err)
	}
	return "Created .gitignore for: " + or(strings.Join(r.stacks, ", "), "general use") + ".", nil
}

// failureNotes say what a failed test or lint command named as failing, and, when the project's own folder holds
// uncommitted or untracked files, that the command saw those too: the audit runs in that folder as it is, and a ticket
// is built from a checkout of what is committed.
func failureNotes(runs map[string]CommandRun, dirty []string, clean bool) []string {
	var notes, failed []string
	for _, kind := range []string{"test", "lint"} {
		run := runs[kind]
		if run.Status != "fail" {
			continue
		}
		failed = append(failed, kind)
		if len(run.Failing) > 0 {
			notes = append(notes, fmt.Sprintf("The %s command (%s) failed. The lines of its output that name a failure:\n      %s", kind,
				commandText(run), strings.Join(run.Failing, "\n      ")))
		}
	}
	if len(failed) > 0 && len(dirty) > 0 && !clean {
		shown := dirty[:min(5, len(dirty))]
		more := ""
		if len(dirty) > len(shown) {
			more = fmt.Sprintf(" and %d more", len(dirty)-len(shown))
		}
		notes = append(notes, fmt.Sprintf("The audit runs the project's commands in the project's own folder as it is, and that folder has %d "+
			"uncommitted or untracked path(s): %s%s. The %s command saw them too. A ticket is built from a checkout of what is committed, "+
			"which does not have them. If the failure comes from these files, commit them, add them to .gitignore or move them out of the "+
			"folder, then run the audit again. To see first whether what is committed passes without them, run the audit with --clean-checkout: "+
			"it runs the commands in a checkout of the commit alone and changes nothing here.", len(dirty), strings.Join(shown, ", "), more, strings.Join(failed, " and ")))
	}
	return notes
}
