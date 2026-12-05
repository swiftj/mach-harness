package doctor

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const gitLimit = 10 * time.Second

// git asks Git something in the project, with the Git on the command's PATH.
func (s *session) git(args ...string) ran {
	program := s.which("git")
	if program == "" {
		return ran{Code: -1, Why: "is not installed"}
	}
	return s.ask(context.Background(), s.project, gitLimit, append([]string{program}, args...)...)
}

func (s *session) hasCommit() bool { return s.git("rev-parse", "--verify", "--quiet", "HEAD").ok() }

func (s *session) checkGit() []Row {
	const id, title = "git", "Git"
	if s.which("git") == "" {
		return []Row{row(id, title, Fail, "Git is not installed or not on PATH.", "Install Git, then run this check again.")}
	}
	v := s.git("--version")
	if !v.ok() {
		return []Row{row(id, title, NotChecked, "git --version did not answer.", "Check that Git works in a terminal.")}
	}
	version := strings.TrimSpace(v.Out)
	inside := s.git("rev-parse", "--is-inside-work-tree")
	if !inside.answered() {
		return []Row{row(id, title, NotChecked, version+"; could not ask Git about the project.", "Check that Git works in this folder.")}
	}
	if !inside.ok() {
		return []Row{row(id, title, Fail, version+"; this project is not a Git repository.",
			"Run 'git init' and make a first commit; MACH builds each ticket in its own checkout.")}
	}
	list := s.git("worktree", "list")
	if !list.answered() {
		return []Row{row(id, title, NotChecked, version+"; 'git worktree list' did not answer.", "Check that Git works in this folder.")}
	}
	if !list.ok() {
		return []Row{row(id, title, Fail, version+"; 'git worktree list' fails in this project.",
			"Update Git to a version with worktree support (2.5 or later).")}
	}
	head := s.git("rev-parse", "--verify", "--quiet", "HEAD")
	if !head.answered() {
		return []Row{row(id, title, NotChecked, version+"; could not find out whether the project has a commit.", "Check that Git works in this folder.")}
	}
	if !head.ok() {
		return []Row{row(id, title, Warn, version+"; the repository has no commit yet, so tickets are built in the project folder itself.",
			"Make a first commit so each ticket gets its own checkout.")}
	}
	return []Row{row(id, title, OK, version+"; Git can list worktrees and the repository has commits. Ticket workspaces says which checkout each ticket gets.", "")}
}

func (s *session) checkRemote() []Row {
	const id, title = "remote", "Git remote"
	if s.which("git") == "" {
		return []Row{row(id, title, NotChecked, "Git is not available to ask.", "Install Git, then run this check again.")}
	}
	got := s.git("remote", "get-url", "origin")
	if !got.answered() {
		return []Row{row(id, title, NotChecked, "'git remote get-url origin' "+got.Why+".", "Check that Git works in this folder.")}
	}
	if got.ok() && strings.TrimSpace(got.Out) != "" {
		return []Row{row(id, title, OK, "The project has a remote named origin.", "")}
	}
	return []Row{row(id, title, Warn, "No remote: pull-request merge and Product Studio's send are unavailable.",
		"Add a remote with 'git remote add origin <url>' if you want pull requests.")}
}

var (
	githubURL    = regexp.MustCompile(`(?i)^(?:https?|ssh|git)://(?:[^/@]*@)?github\.com(?::\d+)?/([^/\s]+)/([^/\s]+?)(?:\.git)?/?$`)
	githubSCP    = regexp.MustCompile(`(?i)^(?:[^/@\s]+@)?github\.com:([^/\s]+)/([^/\s]+?)(?:\.git)?/?$`)
	githubPart   = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	branchName   = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
	githubRunURL = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9._/-]+$`)
)

// repoOf is OWNER/REPO when url is a github.com address, else "". The URL itself, which may hold a credential, is
// never kept or shown.
func repoOf(url string) string {
	url = strings.TrimSpace(url)
	m := githubURL.FindStringSubmatch(url)
	if m == nil {
		m = githubSCP.FindStringSubmatch(url)
	}
	if m == nil || !githubPart.MatchString(m[1]) || !githubPart.MatchString(m[2]) {
		return ""
	}
	return m[1] + "/" + m[2]
}

// githubRepo is OWNER/REPO when origin is on github.com, "" otherwise. Worked out once.
func (s *session) githubRepo() string {
	if !s.ghRepoOK {
		s.ghRepoOK = true
		if got := s.git("config", "--get", "remote.origin.url"); got.ok() {
			s.ghRepo = repoOf(got.Out)
		}
	}
	return s.ghRepo
}

// integrationBranch is the branch tickets land on, as the merge station reads it: merge.into, origin's default
// branch, else main.
func (s *session) integrationBranch() string {
	if into := strings.TrimSpace(s.cfg.Merge.Into); branchName.MatchString(into) {
		return into
	}
	if got := s.git("symbolic-ref", "--short", "refs/remotes/origin/HEAD"); got.ok() {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(got.Out), "origin/"); ok {
			return rest
		}
	}
	return "main"
}

// Claude Code's sandbox never lets a command write these in the working folder, and no allow rule lifts it. A ticket's
// checkout already leaves out .claude and .mcp.json for that reason (workspace). A project that commits one of the
// others still builds, but inside the sandbox Git cannot put that file in a ticket's checkout.
var (
	sandboxFolders = []string{".vscode", ".idea"}
	sandboxFiles   = []string{".gitmodules", ".gitconfig", ".bashrc", ".bash_profile", ".zshrc", ".zprofile", ".profile", ".ripgreprc"}
)

func (s *session) checkSandboxPaths() []Row {
	got := s.git("ls-files", "-z")
	if !got.ok() {
		return nil
	}
	var found []string
	for _, name := range strings.Split(got.Out, "\x00") {
		if name == "" {
			continue
		}
		parts := strings.Split(name, "/")
		label := ""
		for i, part := range parts[:len(parts)-1] {
			if contains(sandboxFolders, part) {
				label = strings.Join(parts[:i+1], "/") + "/"
				break
			}
		}
		if label == "" && contains(sandboxFiles, parts[len(parts)-1]) {
			label = name
		}
		if label != "" && !contains(found, label) {
			found = append(found, label)
		}
	}
	if len(found) == 0 {
		return nil
	}
	shown := strings.Join(found[:min(6, len(found))], ", ")
	if len(found) > 6 {
		shown += fmt.Sprintf(" and %d more", len(found)-6)
	}
	return []Row{row("workspace.sandbox_paths", "Paths the sandbox protects", Warn,
		"This project commits "+shown+". Claude Code's sandbox never lets a command write these, so when a ticket's checkout "+
			"is made or brought up to date inside the sandbox, Git cannot put them there. They then show in that checkout as "+
			"deleted, though the branch still holds them unchanged. Nothing is lost, and cleanup does not stop for them.",
		"Nothing needs doing for MACH. If a ticket's checkout cannot be made at all, what Git said names the file it could not write.")}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
