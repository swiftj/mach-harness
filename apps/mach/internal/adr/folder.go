package adr

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"mach/internal/config"
	"mach/internal/gitx"
)

// Landings are the ways a person's accepted ADRs reach the main branch (adr.landing).
var Landings = map[string]string{
	"pull-request": "This project is set up for a team: accepted decisions go on a branch and through a pull request, so someone else can read them.",
	"main":         "This project is set up for one engineer: accepted decisions are committed straight to the main branch, on the engineer's word.",
}

// Landing is how accepted ADRs reach the main branch here. MACH itself needs no review: a decision binds once it is
// committed on the main branch.
type Landing struct {
	How          string  `json:"how"`
	Setting      string  `json:"setting"`
	InWords      string  `json:"in_words"`
	Problem      *string `json:"problem"`
	NeededByMACH string  `json:"needed_by_mach"`
}

// LandingOf reads adr.landing: "pull-request" (a team, the default) or "main" (one engineer).
func LandingOf(c config.ADR) Landing {
	l := Landing{How: "pull-request", Setting: "adr.landing", NeededByMACH: "Only the commit on the main branch. MACH asks for no review of its own."}
	if _, ok := Landings[c.Landing]; ok {
		l.How = c.Landing
	} else if c.Landing != "" {
		l.Problem = ptr(fmt.Sprintf("adr.landing in .factory/config.json (%q) is neither 'pull-request' nor 'main', so 'pull-request' is used", cut(c.Landing, 40)))
	}
	l.InWords = Landings[l.How]
	return l
}

// folderSetting checks a folder setting: a path inside the repository, outside .factory.
func folderSetting(value string) (string, bool) {
	text := strings.Trim(strings.TrimSpace(value), "/")
	var parts []string
	if text != "" {
		parts = strings.Split(text, "/")
	}
	trimmed := strings.TrimSpace(value)
	if text == "" || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "~") || strings.ContainsAny(text, `\:`) ||
		slices.ContainsFunc(parts, func(p string) bool { return p == "" || p == "." || p == ".." }) || parts[0] == ".factory" {
		return "", false
	}
	return strings.Join(parts, "/"), true
}

// FolderOf is the ADR folder relative to the repository root, and a problem when adr.dir cannot be used (the default
// folder is then read).
func FolderOf(c config.ADR) (string, string) {
	if folder, ok := folderSetting(c.Dir); ok {
		return folder, ""
	}
	return DefaultDir, fmt.Sprintf("adr.dir in .factory/config.json (%q) is not a folder inside the repository, such as "+
		"docs/adr; %s is read instead until it is fixed.", cut(c.Dir, 80), DefaultDir)
}

// InFolder reports whether a repository path lies inside the ADR folder (at any depth).
func InFolder(name, folder string) bool {
	return name == folder || strings.HasPrefix(name, strings.TrimRight(folder, "/")+"/")
}

// directlyIn reports whether a repository path is a file directly inside folder.
func directlyIn(name, folder string) bool {
	rest, ok := strings.CutPrefix(name, strings.TrimRight(folder, "/")+"/")
	return ok && !strings.Contains(rest, "/")
}

// ReadFolder reads every ADR among files ({repository path: text}) directly inside folder, and the folder's problems.
//
// A Markdown file whose name starts with a digit is meant to be an ADR: a bad name is a problem. Other files (a
// README, a template) are not ADRs. Two files with one number are a problem on both; the problem names the later one
// (by arrived, when it reached the branch, a commit time; by name without it) and the command that renumbers it.
func ReadFolder(files map[string]string, folder string, arrived func(name string) int64) ([]*Record, []string) {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	records := []*Record{}
	for _, name := range names {
		base := name[strings.LastIndex(name, "/")+1:]
		if !directlyIn(name, folder) || !strings.HasSuffix(base, ".md") || base == "" || base[0] < '0' || base[0] > '9' {
			continue
		}
		records = append(records, Parse(files[name], name))
	}
	byNumber := map[int][]*Record{}
	var numbers []int
	for _, r := range records {
		if r.Number != nil {
			if _, ok := byNumber[*r.Number]; !ok {
				numbers = append(numbers, *r.Number)
			}
			byNumber[*r.Number] = append(byNumber[*r.Number], r)
		}
	}
	for _, n := range numbers {
		same := byNumber[n]
		if len(same) < 2 {
			continue
		}
		order := slices.Clone(same)
		slices.SortStableFunc(order, func(a, b *Record) int {
			if arrived != nil {
				if x, y := arrived(a.File), arrived(b.File); x != y {
					if x < y {
						return -1
					}
					return 1
				}
			}
			return strings.Compare(a.File, b.File)
		})
		var later []string
		for _, r := range order[1:] {
			later = append(later, RenumberCommand(r.File)+", then commit the change by pull request")
		}
		for _, r := range same {
			var others []string
			for _, o := range same {
				if o != r {
					others = append(others, o.File)
				}
			}
			r.Problems = append(r.Problems, fmt.Sprintf("another file has the same number: %s. Neither binds until the later one is renumbered: %s",
				strings.Join(others, ", "), strings.Join(later, "; ")))
			r.Binding = false
		}
	}
	ids := map[string]bool{}
	for _, r := range records {
		if r.ID != nil {
			ids[*r.ID] = true
		}
	}
	for _, r := range records {
		if by := r.SupersededByText(); by != "" && !ids[by] {
			r.Problems = append(r.Problems, fmt.Sprintf("it is superseded by %s, which does not exist", by))
			r.Binding = false
		}
	}
	var problems []string
	for _, r := range records {
		for _, p := range r.Problems {
			problems = append(problems, r.File+": "+p)
		}
	}
	return records, problems
}

// FilesAt are the Markdown files directly in folder at commit rev: {path: text}.
func FilesAt(ctx context.Context, dir, rev, folder string) (map[string]string, error) {
	repo := gitx.At(dir)
	found := map[string]string{}
	listed, err := repo.Run(ctx, "ls-tree", "-z", "--name-only", rev+":"+folder)
	if err != nil {
		return nil, err
	}
	if !listed.OK() {
		return found, nil
	}
	for _, base := range strings.Split(listed.Stdout, "\x00") {
		if !strings.HasSuffix(base, ".md") {
			continue
		}
		// The text exactly as committed (gitx.Out would trim it, and the digest is of the exact text).
		shown, err := repo.Run(ctx, "show", rev+":"+folder+"/"+base)
		if err != nil {
			return nil, err
		}
		if shown.OK() {
			found[folder+"/"+base] = shown.Stdout
		}
	}
	return found, nil
}

// FilesOnDisk are the Markdown files directly in folder under root, as they are on disk. Links are not followed.
func FilesOnDisk(root, folder string) map[string]string {
	found := map[string]string{}
	dir := filepath.Join(root, filepath.FromSlash(folder))
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return found
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".md") || !e.Type().IsRegular() {
			continue
		}
		if data, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil {
			found[folder+"/"+e.Name()] = strings.ToValidUTF8(string(data), "�")
		}
	}
	return found
}

// arrival is when each file first reached rev: the commit time of the commit that added it there. Asked only for
// files that share a number, so it costs nothing in the usual case. A file Git cannot date sorts last.
func arrival(ctx context.Context, dir, rev string) func(string) int64 {
	return func(name string) int64 {
		out, err := gitx.At(dir).Out(ctx, "log", "--diff-filter=A", "--format=%ct", rev, "--", name)
		fields := strings.Fields(out)
		if err != nil || len(fields) == 0 {
			return 1 << 62
		}
		t, err := strconv.ParseInt(fields[len(fields)-1], 10, 64)
		if err != nil {
			return 1 << 62
		}
		return t
	}
}

// Listing is the project's ADRs as read from its own folder: from a commit, or from the working tree of a project
// with no commit yet.
type Listing struct {
	Dir      string    `json:"dir"`
	Source   string    `json:"source"` // "commit" or "working-tree"
	Commit   *string   `json:"commit"`
	ADRs     []*Record `json:"adrs"`
	Problems []string  `json:"problems"`
	// Files are the texts read, by path.
	Files map[string]string `json:"-"`
	// Uncommitted and DeletedNotCommitted are set by FullListing.
	Uncommitted         []string `json:"uncommitted,omitzero"`
	DeletedNotCommitted []string `json:"deleted_not_committed,omitzero"`
}

// CommitText is the commit read, or "".
func (l Listing) CommitText() string { return deref(l.Commit) }

// MainListing is the project's ADRs as its own folder has them committed (HEAD, or commit when it is not ""); its
// working tree when it has no commit yet. It only reads. A caller that needs it more than once in one command keeps
// it: nothing is remembered here.
func MainListing(ctx context.Context, project string, c config.ADR, commit string) (Listing, error) {
	folder, setting := FolderOf(c)
	rev := commit
	if rev == "" {
		rev = gitx.At(project).Head(ctx)
	}
	l := Listing{Dir: folder, Source: "working-tree", Problems: []string{}}
	var arrived func(string) int64
	if rev != "" {
		files, err := FilesAt(ctx, project, rev, folder)
		if err != nil {
			return Listing{}, fmt.Errorf("reading the ADRs at %s: %w", rev, err)
		}
		l.Source, l.Commit, l.Files, arrived = "commit", &rev, files, arrival(ctx, project, rev)
	} else {
		l.Files = FilesOnDisk(project, folder)
	}
	records, problems := ReadFolder(l.Files, folder, arrived)
	for _, r := range records {
		r.Origin = "main"
	}
	if setting != "" {
		l.Problems = append(l.Problems, setting)
	}
	l.ADRs, l.Problems = records, append(l.Problems, problems...)
	return l, nil
}

// FullListing is `adr list`: the committed ADRs, plus files in the project's own folder that are new or edited and
// not committed yet (they bind nothing until they are merged).
func FullListing(ctx context.Context, project string, c config.ADR) (Listing, error) {
	main, err := MainListing(ctx, project, c, "")
	if err != nil {
		return Listing{}, err
	}
	folder := main.Dir
	disk := FilesOnDisk(project, folder)
	committed := map[string]string{}
	if main.Source == "commit" {
		committed = main.Files
	}
	pending := []string{}
	removed := []string{}
	merged := map[string]string{}
	var arrived func(string) int64
	if main.Source == "commit" {
		for name, text := range disk {
			if old, ok := committed[name]; !ok || old != text {
				pending = append(pending, name)
			}
		}
		for name := range committed {
			if _, ok := disk[name]; !ok {
				removed = append(removed, name)
			}
		}
		for name, text := range committed {
			merged[name] = text
		}
		onMain := arrival(ctx, project, main.CommitText())
		arrived = func(name string) int64 {
			if _, ok := committed[name]; ok {
				return onMain(name)
			}
			return 1 << 62
		}
	}
	for name, text := range disk {
		merged[name] = text
	}
	slices.Sort(pending)
	slices.Sort(removed)
	records, problems := ReadFolder(merged, folder, arrived)
	for _, r := range records {
		r.Committed = ptr(main.Source == "commit" && !slices.Contains(pending, r.File))
		r.Origin = "main"
	}
	l := Listing{Dir: folder, Source: main.Source, Commit: main.Commit, ADRs: records, Problems: []string{}, Files: merged,
		Uncommitted: pending, DeletedNotCommitted: removed}
	if _, setting := FolderOf(c); setting != "" {
		l.Problems = append(l.Problems, setting)
	}
	l.Problems = append(l.Problems, problems...)
	return l, nil
}

// ByID is the records that have an ID, by it; the first of two with one ID wins.
func ByID(records []*Record) map[string]*Record {
	out := map[string]*Record{}
	for _, r := range records {
		if r.ID != nil {
			if _, ok := out[*r.ID]; !ok {
				out[*r.ID] = r
			}
		}
	}
	return out
}

// Head is the commit checked out in dir, or "" in a repository with no commit (or none at all).
func Head(ctx context.Context, dir string) string { return gitx.At(dir).Head(ctx) }
