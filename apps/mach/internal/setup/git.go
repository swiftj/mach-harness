package setup

import (
	"context"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"

	"mach/internal/gitx"
	"mach/internal/proc"
)

const (
	blockStart = "mach:begin"
	blockEnd   = "mach:end"
	excludeKey = ".git/info/exclude" // the name MACH uses for it; where it is comes from Git (blockPath)
	claudeKey  = "CLAUDE.local.md"
)

// blocks are the files MACH keeps a section in: comment prefix and suffix. legacy are where the sections were before
// 0.33.0, in files a project commits; an install takes them out.
var (
	blockMarks  = map[string][2]string{claudeKey: {"<!-- ", " -->"}, excludeKey: {"# ", ""}}
	legacyMarks = map[string][2]string{"CLAUDE.md": {"<!-- ", " -->"}, ".gitignore": {"# ", ""}}
	blockOrder  = []string{claudeKey, excludeKey}
	legacyOrder = []string{"CLAUDE.md", ".gitignore"}
)

func markers(name string) (start, end string) {
	m, ok := blockMarks[name]
	if !ok {
		m = legacyMarks[name]
	}
	return m[0] + blockStart + m[1], m[0] + blockEnd + m[1]
}

// stripBlock takes MACH's section out of a file's text.
func stripBlock(text, name string) string {
	start, end := markers(name)
	pattern := regexp.MustCompile(`(?s)\n*` + regexp.QuoteMeta(start) + `.*?` + regexp.QuoteMeta(end) + `\n?`)
	stripped := pattern.ReplaceAllString(text, "\n")
	if strings.HasPrefix(text, start) || strings.TrimSpace(stripped) == "" {
		return strings.TrimLeft(stripped, "\n")
	}
	return stripped
}

// withBlock is a file's text with MACH's section, holding body, at its end.
func withBlock(text, name, body string) string {
	start, end := markers(name)
	block := start + "\n" + strings.TrimSpace(body) + "\n" + end + "\n"
	base := strings.TrimRight(stripBlock(text, name), "\n")
	if base == "" {
		return block
	}
	return base + "\n\n" + block
}

// gitSays is what a Git command printed in the project, and whether it succeeded.
func gitSays(ctx context.Context, project string, args ...string) (string, bool) {
	res, err := gitx.At(project).Run(ctx, args...)
	if err != nil || !res.OK() {
		return "", false
	}
	return res.Stdout, true
}

// blockPath is the file a block lives in. The exclude file is wherever Git keeps it for this clone (a worktree and a
// submodule keep it elsewhere); "" when the project is not in a Git repository.
func blockPath(ctx context.Context, project, name string) string {
	if name != excludeKey {
		return filepath.Join(project, name)
	}
	said, ok := gitSays(ctx, project, "rev-parse", "--git-path", "info/exclude")
	said = strings.TrimSpace(said)
	if !ok || said == "" {
		return ""
	}
	if filepath.IsAbs(said) {
		return said
	}
	return filepath.Join(project, filepath.FromSlash(said))
}

// ownPatterns are MACH's own files, as patterns from the project's folder.
var ownPatterns = []string{".claude/skills/mach/", ".claude/skills/mach-*/", ".claude/agents/mach-*", ".claude/workflows/mach-*", "CLAUDE.local.md"}

// excludeBody is what MACH asks this clone's Git to leave alone. Personal: everything MACH installs or writes. Shared:
// the same without the project's settings, review rules and verify kit, which a team commits. Patterns start at the
// project's own folder, which need not be the repository's top.
func excludeBody(ctx context.Context, project string, fsys fs.FS, recorded map[string]string, share bool) (string, error) {
	prefix, _ := gitSays(ctx, project, "rev-parse", "--show-prefix")
	at := "/" + strings.TrimSpace(prefix)
	var lines []string
	if share {
		data, err := fs.ReadFile(fsys, "templates/gitignore-block")
		if err != nil {
			return "", err
		}
		lines = append(lines, "# MACH: its own files and working records stay on this computer. The project's settings (.factory/config.json),",
			"# REVIEW.md, AGENTS.md and the verify kit are left for Git, to be shared (mach install --share-settings).")
		for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
			if strings.HasPrefix(line, "#") || strings.TrimSpace(line) == "" {
				lines = append(lines, line)
			} else {
				lines = append(lines, at+line)
			}
		}
		lines = append(lines, at+".factory/bin/", at+ManifestPath)
		for _, p := range ownPatterns {
			lines = append(lines, at+p)
		}
	} else {
		lines = append(lines, "# MACH: everything it installs or writes here stays on this computer, out of Git.",
			"# After a fresh clone, or git clean with -x, run .factory/bin/mach install again. To share the project's settings",
			"# with a team instead: mach install --share-settings.",
			at+".factory/")
		for _, p := range ownPatterns {
			lines = append(lines, at+p)
		}
		for _, name := range []string{"REVIEW.md", "AGENTS.md"} {
			if _, ok := recorded[name]; ok {
				lines = append(lines, at+name)
			}
		}
	}
	return strings.Join(lines, "\n"), nil
}

// trackedOwn are MACH's own files Git tracks in this checkout: an earlier MACH was committed to the project.
func trackedOwn(ctx context.Context, project string) []string {
	said, _ := gitSays(ctx, project, "ls-files", "-z", "--", ".claude", ".factory")
	var out []string
	for _, dest := range strings.Split(said, "\x00") {
		if dest != "" && (ownCode(dest) || dest == ManifestPath) {
			out = append(out, dest)
		}
	}
	return out
}

func settingsTracked(ctx context.Context, project string) bool {
	said, _ := gitSays(ctx, project, "ls-files", "--", configDest)
	return strings.TrimSpace(said) != ""
}

// topOf is the top folder of the Git repository the project is in; "" outside one.
func topOf(ctx context.Context, project string) string {
	said, ok := gitSays(ctx, project, "rev-parse", "--show-toplevel")
	if !ok {
		return ""
	}
	return strings.TrimSpace(said)
}

func samePath(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// requireGit refuses when Git does not run. On a Mac without Apple's command line tools /usr/bin/git exists but does not
// run, so it is run, not just found.
func requireGit(ctx context.Context, environ []string) error {
	git := lookPath("git", environ)
	if git == "" {
		return refuseGit()
	}
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{git, "--version"}, Env: environ, Timeout: gitx.Timeout})
	if err != nil || !res.OK() {
		return refuseGit()
	}
	return nil
}

// worktreeSetting turns on Git's per-worktree settings (extensions.worktreeConfig) in the repository the project is
// the top of. Every ticket's workspace is a worktree with settings of its own; Git turns this on itself the first time,
// but not under Claude Code's sandbox, which protects the repository's Git settings. A problem here never fails the
// install: it is said, with the command to run.
func worktreeSetting(ctx context.Context, project string, dry bool) string {
	const setting = "extensions.worktreeConfig"
	command := "git config " + setting + " true"
	top := topOf(ctx, project)
	if top == "" || !samePath(top, project) {
		return "git      not set: " + project + " is not the top folder of a Git repository. Once it is one, run mach install again " +
			"(or: " + command + "), so a ticket's workspace can be made when Claude Code runs in a sandbox."
	}
	if said, _ := gitSays(ctx, project, "config", "--type=bool", "--get", setting); strings.TrimSpace(said) == "true" {
		return ""
	}
	if said, _ := gitSays(ctx, project, "config", "--type=bool", "--get", "core.bare"); strings.TrimSpace(said) == "true" {
		return ""
	}
	if said, _ := gitSays(ctx, project, "config", "--get", "core.worktree"); strings.TrimSpace(said) != "" {
		return ""
	}
	if dry {
		return "git      would set " + setting + " = true (a ticket's workspace needs it)"
	}
	res, err := gitx.At(project).Run(ctx, "config", setting, "true")
	if err == nil && res.OK() {
		return "git      set " + setting + " = true (a ticket's workspace needs it; Claude Code's sandbox cannot set it later)"
	}
	why := "Git did not run"
	if err == nil {
		why = strings.Join(strings.Fields(res.Output()), " ")
		if len(why) > 200 {
			why = why[:200]
		}
	}
	return "git      could not set " + setting + " (" + why + "). Run in the project: " + command
}
