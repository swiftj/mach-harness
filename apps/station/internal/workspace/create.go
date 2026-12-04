package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mach/station/internal/pyjson"
)

// Clock is datetime.now; tests set it.
var Clock = time.Now

func keepOut(project, repo string) {
	done, err := run([]string{"git", "-C", project, "rev-parse", "--git-path", "info/exclude"}, "", 30*time.Second)
	if err != nil || done.OSError != "" {
		return
	}
	out := pyStrip(done.Stdout)
	if done.ReturnCode != 0 || out == "" {
		return
	}
	source := pyJoin(project, out)
	if !isFile(source) {
		return
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return
	}
	target := filepath.Join(repo, ".git", "info", "exclude")
	if os.MkdirAll(filepath.Dir(target), 0o777) != nil {
		return
	}
	_ = os.WriteFile(target, data, 0o666)
}

// Create makes the cell's worktree at repo on branch (made from start, or from HEAD, when it does not exist yet; detached at
// start or HEAD when branch is ""), the sparse way. On any failure everything it made is removed and a *WorkspaceError says
// what Git said and what to do. start "" is Python's None.
func Create(project, repo, branch, start string) error {
	if err := checkCanMake(project, repo); err != nil {
		return err
	}
	if refused := TurnOnSetting(project); refused != "" {
		return &WorkspaceError{Message: fmt.Sprintf("A ticket's workspace needs one Git setting in this repository (%s), and it could not be turned on from "+
			"here: Git said: %s. This happens when Claude Code runs in a sandbox, which protects the repository's Git "+
			"settings. Nothing was made. To keep worktrees (workspace.isolation 'worktree'), run this once in the project, in a "+
			"terminal outside Claude Code: %s (running MACH's installer again does the same), then run this again.", Setting, refused, TurnOn),
			Step: "setting", Said: refused}
	}
	madeBranch := false
	if strings.HasPrefix(start, "-") {
		return &WorkspaceError{Message: fmt.Sprintf("'%s' is not a commit to make the workspace from. Nothing was made.", start)}
	}
	var add []string
	if branch == "" {
		at := start
		if at == "" {
			at = "HEAD"
		}
		add = []string{"worktree", "add", "--no-checkout", "--detach", repo, at}
	} else if Git([]string{"show-ref", "--verify", "-q", "refs/heads/" + branch}, project).ReturnCode == 0 {
		add = []string{"worktree", "add", "--no-checkout", repo, branch}
	} else {
		add = []string{"worktree", "add", "--no-checkout", "-b", branch, repo}
		if start != "" {
			add = append(add, start)
		}
		madeBranch = true
	}
	steps := []struct {
		argv        []string
		cwd         string
		label, step string
	}{
		{add, project, "git worktree add", "add"},
		{append([]string{"sparse-checkout", "set", "--no-cone"}, Patterns...), repo, "git sparse-checkout set", "sparse"},
		{[]string{"reset", "-q", "--hard", "HEAD"}, repo, "git reset --hard", "reset"},
	}
	for _, s := range steps {
		done := Git(s.argv, s.cwd)
		if done.ReturnCode != 0 {
			left := Undo(project, repo, branch, madeBranch)
			tail := " Nothing was left behind."
			if len(left) > 0 {
				tail = " These could not be removed and need a person: " + strings.Join(left, "; ") + "."
			}
			return &WorkspaceError{Message: fmt.Sprintf("Git could not make the ticket's workspace: %s said: %s.%s "+
				"Fix what Git reports (run /mach doctor: it makes a throwaway workspace the same way), then run this again.", s.label, said(done), tail),
				Step: s.step, Said: said(done)}
		}
	}
	return nil
}

func checkCanMake(project, repo string) error {
	if problem := VersionProblem(GitVersion(project)); problem != "" {
		return &WorkspaceError{Message: problem + " Nothing was made. Install a newer Git, then run this again; /mach doctor checks it.", Step: "version"}
	}
	if exists(repo) {
		return &WorkspaceError{Message: repo + " already exists, so Git cannot make the workspace there. Nothing was changed. " +
			"Move that folder aside (or finish its ticket with cleanup), then run this again.", Step: "exists"}
	}
	return nil
}

// ---- A ticket's checkout: a worktree or a clone (workspace.isolation) ----

// IsolationSetting is workspace.isolation from .factory/config.json: auto (the default, and for a value MACH does not know),
// worktree or clone.
func IsolationSetting(project string) string {
	config, _ := loadJSON(filepath.Join(project, ".factory", "config.json"))
	section := pyjson.Dict(pyjson.Dict(config).Get("workspace"))
	if value, ok := section.Get("isolation").(string); ok {
		for _, choice := range Choices {
			if value == choice {
				return value
			}
		}
	}
	return "auto"
}

func rememberedPath(project string) string {
	return filepath.Join(append([]string{project}, Remembered...)...)
}

// RememberedClone is remembered(project): what this machine remembers about making a ticket's checkout here, or nil.
func RememberedClone(project string) *pyjson.Map {
	data, ok := loadJSON(rememberedPath(project))
	if !ok {
		return nil
	}
	m := pyjson.Dict(data)
	if m != nil && m.Get("checkout") == "clone" {
		return m
	}
	return nil
}

// Remember remembers for this machine that Git cannot make a worktree here. A failure to write it is ignored.
func Remember(project, gitSaid string) {
	path := rememberedPath(project)
	record := pyjson.M("checkout", "clone",
		"why", "Git could not make a worktree in this repository: a sandbox protecting the repository's Git folders.",
		"git_said", gitSaid, "at", Clock().UTC().Format("2006-01-02T15:04:05Z"))
	if isSymlink(filepath.Dir(filepath.Dir(path))) || isSymlink(filepath.Dir(path)) {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0o777) != nil {
		return
	}
	temporary := path + ".tmp"
	if os.WriteFile(temporary, []byte(pyjson.DumpsWith(record, pyjson.Options{Indent: 2, EnsureASCII: true})+"\n"), 0o666) != nil {
		return
	}
	_ = os.Rename(temporary, path)
}

// Forget clears what this machine remembers, so `auto` tries a worktree first again.
func Forget(project string) {
	_ = os.Remove(rememberedPath(project))
}

// RefusedBySandbox is whether a failure to make a worktree is Git being refused its own admin folders or settings.
func RefusedBySandbox(exc *WorkspaceError) bool {
	if exc.Step != "setting" && exc.Step != "add" {
		return false
	}
	words := strings.ToLower(exc.Said)
	for _, word := range RefusedWords {
		if strings.Contains(words, word) {
			return true
		}
	}
	for _, word := range RealWords {
		if strings.Contains(words, word) {
			return false
		}
	}
	return true
}

// Notice is the sentence a person reads, once per machine, when MACH keeps tickets in clones because Git refused a worktree.
func Notice(gitSaid string) string {
	return fmt.Sprintf("Git could not make a worktree here (%s), which is what a sandbox protecting the repository's Git folders produces, "+
		"so MACH keeps each ticket's work in its own clone under .factory/worktrees instead. Nothing else changes. "+
		"To choose yourself, set %s in .factory/config.json.", gitSaid, Isolation)
}

func made(checkout string, notice any) *pyjson.Map {
	return pyjson.M("checkout", checkout, "notice", notice)
}

func asWorkspaceError(err error) *WorkspaceError {
	exc, _ := err.(*WorkspaceError)
	return exc
}

// CreateCheckout makes a ticket's checkout at repo, the way workspace.isolation says. Returns {"checkout": "worktree" | "clone",
// "notice": the sentence for a person when `auto` fell back to a clone just now, else nil}.
func CreateCheckout(project, repo, branch, start string) (*pyjson.Map, error) {
	choice := IsolationSetting(project)
	if choice == "clone" {
		if err := CreateClone(project, repo, branch, start); err != nil {
			exc := asWorkspaceError(err)
			return nil, &WorkspaceError{Message: exc.Message + " " + WorktreeHint, Step: exc.Step, Said: exc.Said}
		}
		return made("clone", nil), nil
	}
	if choice == "auto" && RememberedClone(project) != nil {
		cloneErr := CreateClone(project, repo, branch, start)
		if cloneErr == nil {
			return made("clone", nil), nil
		}
		if err := Create(project, repo, branch, start); err != nil {
			exc := asWorkspaceError(err)
			return nil, &WorkspaceError{Message: fmt.Sprintf("%s A worktree could not be made either: %s", cloneErr.Error(), exc.Message), Step: exc.Step, Said: exc.Said}
		}
		Forget(project)
		return made("worktree", nil), nil
	}
	var gitSaid string
	if err := Create(project, repo, branch, start); err == nil {
		return made("worktree", nil), nil
	} else {
		exc := asWorkspaceError(err)
		if !RefusedBySandbox(exc) {
			return nil, exc
		}
		if choice == "worktree" {
			return nil, &WorkspaceError{Message: exc.Message + " " + CloneHint, Step: exc.Step, Said: exc.Said}
		}
		gitSaid = exc.Said
		if gitSaid == "" {
			gitSaid = "it gave no reason"
		}
	}
	if err := CreateClone(project, repo, branch, start); err != nil {
		exc := asWorkspaceError(err)
		return nil, &WorkspaceError{Message: fmt.Sprintf("Git could not make a worktree here (%s), and a clone could not be made either: %s %s",
			gitSaid, exc.Message, SettingHint(project, "")), Step: exc.Step, Said: exc.Said}
	}
	Remember(project, gitSaid)
	return made("clone", Notice(gitSaid)), nil
}

var secretInURL = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://[^/@]*:[^/@]*@`)

// projectOrigin is the project's origin addresses for the clone's own `origin` ("" for None). One with a password is never copied.
func projectOrigin(project string) (string, string) {
	url := pyStrip(Git([]string{"config", "--get", "remote.origin.url"}, project).Stdout)
	push := pyStrip(Git([]string{"config", "--get", "remote.origin.pushurl"}, project).Stdout)
	if url != "" && secretInURL.MatchString(url) {
		url = ""
	}
	if url == "" || (push != "" && secretInURL.MatchString(push)) {
		push = ""
	}
	return url, push
}

// CreateClone makes the ticket's checkout at repo as a plain local clone of the project, the sparse way, on branch (detached
// when branch is ""). On any failure the folder is removed and a *WorkspaceError says what Git said.
func CreateClone(project, repo, branch, start string) error {
	if err := checkCanMake(project, repo); err != nil {
		return err
	}
	if strings.HasPrefix(start, "-") {
		return &WorkspaceError{Message: fmt.Sprintf("'%s' is not a commit to make the workspace from. Nothing was made.", start)}
	}
	var at string
	var isNew bool
	if branch != "" && Git([]string{"show-ref", "--verify", "-q", "refs/heads/" + branch}, project).ReturnCode == 0 {
		at, isNew = pyStrip(Git([]string{"rev-parse", "--verify", "-q", "refs/heads/" + branch + "^{commit}"}, project).Stdout), false
	} else {
		from := start
		if from == "" {
			from = "HEAD"
		}
		at, isNew = pyStrip(Git([]string{"rev-parse", "--verify", "-q", from + "^{commit}"}, project).Stdout), true
	}
	if at == "" {
		from := start
		if from == "" {
			from = "HEAD"
		}
		return &WorkspaceError{Message: fmt.Sprintf("'%s' is not a commit in the project, so the workspace cannot be made from it. Nothing was made.", from)}
	}
	url, push := projectOrigin(project)
	_ = os.MkdirAll(filepath.Dir(repo), 0o777)
	type step struct {
		argv  []string
		cwd   string
		label string
	}
	steps := []step{{[]string{"clone", "--quiet", "--no-checkout", "--template=", "--origin", ProjectRemote, "--", resolve(project), repo}, project, "git clone"}}
	if url != "" {
		steps = append(steps, step{[]string{"remote", "add", "origin", url}, repo, "git remote add origin"})
		if push != "" {
			steps = append(steps, step{[]string{"config", "remote.origin.pushurl", push}, repo, "git config remote.origin.pushurl"})
		}
	}
	for _, key := range []string{"user.name", "user.email", "commit.gpgsign"} {
		if value := pyStrip(Git([]string{"config", "--local", "--get", key}, project).Stdout); value != "" {
			steps = append(steps, step{[]string{"config", key, value}, repo, "git config " + key})
		}
	}
	steps = append(steps, step{append([]string{"sparse-checkout", "set", "--no-cone"}, Patterns...), repo, "git sparse-checkout set"})
	if branch == "" {
		steps = append(steps, step{[]string{"checkout", "-q", "--detach", at}, repo, "git checkout"})
	} else {
		flag := "-b"
		if !isNew {
			flag = "-B"
		}
		steps = append(steps, step{[]string{"checkout", "-q", flag, branch, at}, repo, "git checkout"})
	}
	for _, s := range steps {
		done := Git(s.argv, s.cwd)
		if done.ReturnCode != 0 {
			rmtree(repo)
			tail := " Nothing was left behind."
			if exists(repo) {
				tail = fmt.Sprintf(" The folder %s could not be removed and needs a person.", repo)
			}
			return &WorkspaceError{Message: fmt.Sprintf("Git could not make the ticket's clone: %s said: %s.%s "+
				"Fix what Git reports, then run this again.", s.label, said(done), tail), Step: "clone", Said: said(done)}
		}
	}
	keepOut(project, repo)
	err := SyncIn(project, repo, "", nil)
	if err == nil && branch != "" {
		err = SyncOut(project, repo, branch)
	}
	if err != nil {
		exc := asWorkspaceError(err)
		rmtree(repo)
		if isNew && branch != "" && pyStrip(Git([]string{"rev-parse", "--verify", "-q", "refs/heads/" + branch}, project).Stdout) == at {
			Git([]string{"branch", "-D", branch}, project)
		}
		return &WorkspaceError{Message: exc.Message + " The clone was removed again; nothing was left behind.", Step: "clone", Said: exc.Said}
	}
	return nil
}
