package cleanup

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"mach/internal/work"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
)

var (
	ticketIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$`)
	// Files that running a build or test suite leaves behind. They are never part of a change, so the gates ignore
	// them even when the project forgot to git-ignore them.
	byproductRE = regexp.MustCompile(`(^|/)(__pycache__|\.pytest_cache|\.mypy_cache|\.ruff_cache|\.tox|\.nox|htmlcov|\.hypothesis|node_modules|\.gradle|\.next|\.turbo|coverage)(/|$)` +
		`|\.py[co]$|(^|/)\.coverage(\..*)?$|(^|/)\.DS_Store$|\.egg-info(/|$)|\.tsbuildinfo$`)
)

// IsByproduct reports whether a path is something a test run leaves behind, never part of a change.
func IsByproduct(name string) bool { return byproductRE.MatchString(name) }

// merged is cell.json's "merged", as the merge station writes it.
type merged struct {
	Commit        string `json:"commit"`
	At            string `json:"at"`
	Method        string `json:"method"`
	LandedCommit  string `json:"landed_commit"`
	ByPerson      bool   `json:"by_person"`
	AlreadyOnMain string `json:"already_on_main"`
}

// cellView is what cleanup reads of cell.json. It writes cell.json only through the work package.
type cellView struct {
	TicketID       string           `json:"ticket_id"`
	Title          string           `json:"title"`
	Mode           string           `json:"mode"`
	Stage          string           `json:"stage"`
	Isolation      string           `json:"isolation"`
	Branch         string           `json:"branch"`
	SliceID        string           `json:"slice_id"`
	Risk           string           `json:"risk"`
	AppType        string           `json:"app_type"`
	CreatedAt      string           `json:"created_at"`
	PullRequest    string           `json:"pull_request"`
	Merged         *merged          `json:"merged"`
	Product        *productView     `json:"product"`
	ChangeRecord   jsontext.Value   `json:"change_record"`
	ADRExceptions  []jsontext.Value `json:"adr_exceptions"`
	ADRReplans     jsontext.Value   `json:"adr_replans"`
	CleanupRemoval jsontext.Value   `json:"cleanup_removal"`
	LandedBefore   []jsontext.Value `json:"landed_before"` // each earlier landing a person sent back
	// The review's notes passes (0.54.0): this life's, and those of earlier lives of review.
	NotesPass         *work.NotesPass  `json:"notes_pass"`
	NotesPassesBefore []work.NotesPass `json:"notes_passes_before"`
}

type productView struct {
	SliceID      jsontext.Value `json:"slice_id"`
	Revision     jsontext.Value `json:"revision"`
	EpicID       jsontext.Value `json:"epic_id"`
	Digest       jsontext.Value `json:"digest"`
	Source       jsontext.Value `json:"source"`
	SourceCommit jsontext.Value `json:"source_commit"`
	Issue        *struct {
		Repository string         `json:"repository"`
		Number     jsontext.Value `json:"number"`
	} `json:"issue"`
	Jira jsontext.Value `json:"jira"`
}

// cell is one ticket's folder as cleanup sees it.
type cell struct {
	project, id string
	root, repo  string
	info        cellView
	raw         []byte // cell.json as written
}

func (c *cell) isolated() bool { return c.info.Isolation == "worktree" }

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func rel(project, path string) string {
	r, err := filepath.Rel(project, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(r)
}

func checkID(id string) error {
	if !ticketIDRE.MatchString(id) {
		return refusal.Newf("bad-ticket-id", "'%s' is not a usable ticket ID.", id)
	}
	return nil
}

// lockedRoot is the one folder cleanup may delete for a ticket, or a refusal.
func lockedRoot(project, id string) (string, error) {
	if err := checkID(id); err != nil {
		return "", err
	}
	base := filepath.Join(store.In(project).Tickets())
	root := filepath.Join(base, id)
	if isLink(root) {
		return "", refusal.Newf("cell-folder-symlink", "%s is a symbolic link. Cleanup only removes real ticket folders; look at where it points and remove the link yourself.", root)
	}
	realProject, _ := filepath.EvalSymlinks(project)
	realBase, err := filepath.EvalSymlinks(base)
	if err == nil {
		realRoot, err2 := filepath.EvalSymlinks(root)
		if realBase != filepath.Join(realProject, ".factory", "worktrees") || (err2 == nil && filepath.Dir(realRoot) != realBase) {
			return "", refusal.Newf("cell-folder-outside", "%s does not resolve to a folder inside %s. Nothing was touched.", root, base)
		}
	}
	if isLink(filepath.Join(root, "repo")) {
		return "", refusal.Newf("cell-worktree-symlink", "%s is a symbolic link, not the ticket's worktree. Nothing was touched.", filepath.Join(root, "repo"))
	}
	return root, nil
}

func openCell(project, id string) (*cell, error) {
	root, err := lockedRoot(project, id)
	if err != nil {
		return nil, err
	}
	c := &cell{project: project, id: id, root: root, repo: filepath.Join(root, "repo")}
	data, err := os.ReadFile(filepath.Join(root, "cell.json"))
	if err == nil {
		err = store.Unmarshal(data, &c.info)
	}
	if err != nil {
		if isDir(root) {
			return nil, refusal.Newf("cell-json-unreadable", "The folder of %s has no readable cell.json, so nothing about it can be checked. Inspect %s yourself.", id, root)
		}
		return nil, refusal.Newf("no-cell", "MACH has no work on this machine for %s.", id)
	}
	c.raw = data
	return c, nil
}

func statusLines(ctx context.Context, dir string) []string {
	res, err := gitx.At(dir).Run(ctx, "-c", "core.quotepath=off", "status", "--porcelain", "--untracked-files=all")
	if err != nil || !res.OK() {
		return nil
	}
	var lines []string
	for _, line := range strings.Split(res.Stdout, "\n") {
		if strings.TrimSpace(line) != "" && len(line) > 3 {
			lines = append(lines, line)
		}
	}
	return lines
}

// missing are committed files that are simply not in the checkout: Git shows each as deleted, with nothing staged,
// and the branch's last commit still holds it. That is not work a person made: removing the checkout loses nothing.
// It happens when something could not write or removed files there outside any task (0.37.1).
func (c *cell) missing(ctx context.Context) []string {
	if !c.isolated() || !isDir(c.repo) {
		return []string{}
	}
	found := []string{}
	for _, line := range statusLines(ctx, c.repo) {
		name := strings.Trim(line[3:], `"`)
		if line[:2] == " D" && name != "" && gitx.At(c.repo).Has(ctx, "cat-file", "-e", "HEAD:"+name) {
			found = append(found, name)
		}
	}
	return found
}

// dirty are the uncommitted and untracked files in the checkout, leaving out what test runs leave behind and what is
// only missing.
func (c *cell) dirty(ctx context.Context) []string {
	if !c.isolated() || !isDir(c.repo) {
		return []string{}
	}
	gone := c.missing(ctx)
	found := []string{}
	for _, line := range statusLines(ctx, c.repo) {
		name := line[3:]
		bare := strings.Trim(name, `"`)
		if !IsByproduct(bare) && !slices.Contains(gone, bare) {
			found = append(found, name)
		}
	}
	return found
}

// members are every file in the ticket's folder except its checkout and the lanes' checkouts, relative to the folder.
func (c *cell) members() []string {
	var found []string
	entries, _ := os.ReadDir(c.root)
	for _, e := range entries {
		path := filepath.Join(c.root, e.Name())
		switch {
		case e.Name() == "repo":
		case e.Name() == lanesFolder && e.IsDir():
			found = append(found, laneStateFiles(c.root, path)...)
		case e.IsDir():
			_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					found = append(found, rel(c.root, p))
				}
				return nil
			})
		default:
			found = append(found, e.Name())
		}
	}
	slices.Sort(found)
	return found
}

// isLaneTree reports whether a path inside the ticket's folder (its parts) is a lane's checkout, lanes/<L>/repo, or
// inside one.
func isLaneTree(parts []string) bool {
	return len(parts) >= 3 && parts[0] == lanesFolder && parts[2] == "repo"
}

// laneStateFiles are the files under lanes/ outside any lane's checkout: the checkout is never walked.
func laneStateFiles(root, folder string) []string {
	var found []string
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		path := filepath.Join(folder, e.Name())
		r := rel(root, path)
		if isLaneTree(strings.Split(r, "/")) {
			continue
		}
		if e.IsDir() {
			found = append(found, laneStateFiles(root, path)...)
		} else {
			found = append(found, r)
		}
	}
	return found
}

func readJSON(path string, v any) bool { return store.Read(path, v) == nil }

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}
