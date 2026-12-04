package qualify

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"mach/internal/gitx"
	"mach/internal/proc"
	"mach/internal/station/merge/record"
	"mach/internal/work"
)

// Release qualification reads Git and never writes it: every Git command here is one of merge-base, show, rev-parse,
// archive, ls-tree, log and rev-list. It lands, publishes, labels and checks out nothing.

var (
	commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)
	specRE   = regexp.MustCompile(`^specs/slices/(SLICE-[0-9]{3,})-[a-z0-9-]+\.md$`)
	// headerRE is the line intake puts under a committed spec's title (0.38.1 intake.HEADER_RE).
	headerRE = regexp.MustCompile(`^> Epic: (.{1,200}) \((EPIC-[0-9]{3,})(?:, issue #([0-9]{1,9}))?\)\. Slice issue: (?:#([0-9]{1,9})|none)\.` +
		`(?: Serves: (IDEA-[0-9]{3,}) (O-[1-9][0-9]{0,3}(?:, O-[1-9][0-9]{0,3}){0,49})\.)?$`)
)

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// reader is the project's Git, read only, with what it has read once remembered for the run.
type reader struct {
	ctx  context.Context
	root string
	repo gitx.Repo
}

func (g *reader) out(args ...string) string {
	res, err := g.repo.Run(g.ctx, args...)
	if err != nil || !res.OK() {
		return ""
	}
	return strings.TrimSpace(res.Stdout)
}

// bytesOf is a Git command's standard output exactly as written (a blob, an archive), or nil when it failed.
func (g *reader) bytesOf(args ...string) []byte {
	var buf bytes.Buffer
	res, err := proc.Run(g.ctx, proc.Cmd{Argv: append([]string{"git"}, args...), Dir: g.root, Stdout: &buf, Timeout: gitx.Timeout,
		Env: proc.Env("GIT_TERMINAL_PROMPT=0", "LC_ALL=C")})
	if err != nil || !res.OK() {
		return nil
	}
	return buf.Bytes()
}

func (g *reader) fileAt(commit, path string) []byte {
	if commit == "" {
		return nil
	}
	return g.bytesOf("show", commit+":"+path)
}

func (g *reader) contains(commit, release string) bool {
	if commit == "" {
		return false
	}
	res, err := g.repo.Run(g.ctx, "merge-base", "--is-ancestor", commit, release)
	return err == nil && res.OK()
}

// withoutHeader is the approved text of a committed spec and the header intake put under its title (0.38.1
// intake.without_header), nil when it has none.
func withoutHeader(text string) (string, []string) {
	text = strings.TrimPrefix(text, string(rune(0xFEFF)))
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "# ") {
			continue
		}
		if len(lines) > i+2 && lines[i+1] == "" {
			if m := headerRE.FindStringSubmatch(lines[i+2]); m != nil {
				return strings.Join(append(append([]string{}, lines[:i+1]...), lines[i+3:]...), "\n"), m
			}
		}
		break
	}
	return text, nil
}

// spec is one slice spec at the release commit.
type spec struct {
	path      string
	text      string // the approved text, header taken off
	sha       string
	epicID    string
	epicIssue *int64
	issue     *int64
}

func parseInt(s string) *int64 {
	if s == "" {
		return nil
	}
	var n int64
	for _, c := range s {
		n = n*10 + int64(c-'0')
	}
	return &n
}

// specsAt is every slice spec at the commit, by slice ID; the first file for an ID wins.
func (g *reader) specsAt(commit string) map[string]*spec {
	found := map[string]*spec{}
	for _, path := range strings.Split(g.out("ls-tree", "--name-only", commit, "--", "specs/slices/"), "\n") {
		m := specRE.FindStringSubmatch(path)
		if m == nil || found[m[1]] != nil {
			continue
		}
		data := g.fileAt(commit, path)
		if data == nil {
			continue
		}
		text, header := withoutHeader(string(data))
		s := &spec{path: path, text: text, sha: digest([]byte(text))}
		if header != nil {
			s.epicID, s.epicIssue, s.issue = header[2], parseInt(header[3]), parseInt(header[4])
		}
		found[m[1]] = s
	}
	return found
}

// changeRecord is a version 2 change record at the release commit and the facts it carries.
type changeRecord struct {
	path  string
	sha   string
	facts record.V
	bound *bound
}

func (r *changeRecord) commits() record.V { return r.facts.Get("commits") }
func (r *changeRecord) specFacts() record.V {
	return r.facts.Get("spec")
}

// bound is whether a record at the release commit is the one the merge station landed, unchanged.
type bound struct {
	added    string // its record commit
	landedIn string // the commit on the integration branch's own line that brought it in
	problem  string
}

// committedRecords is every version 2 change record in the records folder at the commit. A file that is not one (an
// earlier version, a person's note) is passed over.
func (g *reader) committedRecords(commit, folder string) []*changeRecord {
	var found []*changeRecord
	paths := strings.Split(g.out("ls-tree", "--name-only", commit, "--", folder+"/"), "\n")
	sort.Strings(paths)
	for _, path := range paths {
		if !record.PathRE.MatchString(path) {
			continue
		}
		data := g.fileAt(commit, path)
		if data == nil {
			continue
		}
		facts := record.ReadFacts(string(data))
		if facts == nil {
			continue
		}
		found = append(found, &changeRecord{path: path, sha: digest(data), facts: record.Of(facts)})
	}
	return found
}

// bind says whether a record counts at the release commit (0.38.1 qualify.Release.bind).
func (g *reader) bind(r *changeRecord, commit string) *bound {
	if r.bound != nil {
		return r.bound
	}
	commits := r.commits()
	base, baseOK := commits.Get("base").Str()
	approved, approvedOK := commits.Get("approved").Str()
	added := g.out("log", "-1", "--format=%H", commit, "--", r.path)
	b := &bound{}
	switch {
	case !commitRE.MatchString(added) || !baseOK || !approvedOK:
		b.problem = "it does not name the commits it was written for"
	case base != approved && base != commits.Get("revalidated").S():
		b.problem = "it was not written on top of the commit review approved, or of that commit brought up to date and tested again"
	case !record.Holds(g.ctx, g.root, &work.ChangeRecord{Path: r.path, Parent: base, Commit: &added}, added, base):
		b.problem = "the last commit to touch it (" + added[:12] + ") is not the merge station's record commit, which adds only the record on top of " +
			short(base) + ": the record was changed after it landed, or did not land with its ticket"
	default:
		line := strings.Fields(g.out("rev-list", "--first-parent", "--ancestry-path", added+".."+commit))
		merge := ""
		if len(line) > 0 {
			merge = line[len(line)-1]
		}
		var then []byte
		if path, ok := r.specFacts().Get("path").Str(); ok {
			then = g.fileAt(added, path)
		}
		if merge == "" || g.contains(added, merge+"^1") {
			b.problem = "its commit was made on the integration branch itself, not merged in with a ticket's branch"
		} else {
			b.landedIn = merge
			text, _ := withoutHeader(string(then))
			if then == nil || digest([]byte(text)) != r.specFacts().Get("sha256").S() {
				b.problem = "the spec on its branch is not the spec whose SHA-256 it names"
			}
		}
	}
	if commitRE.MatchString(added) {
		b.added = added
	}
	if b.problem != "" {
		b.landedIn = ""
	}
	r.bound = b
	return b
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// archiveFiles is every file in a cleaned-up ticket's archive, by its path inside the ticket's folder. An archive that
// is not under .factory/archive, or cannot be read, holds nothing.
func archiveFiles(project, relative, ticket string) map[string][]byte {
	files := map[string][]byte{}
	if relative == "" {
		return files
	}
	path := filepath.Join(project, relative)
	home, err1 := filepath.EvalSymlinks(filepath.Join(project, ".factory", "archive"))
	real, err2 := filepath.EvalSymlinks(path)
	if err1 != nil || err2 != nil {
		return files
	}
	if rel, err := filepath.Rel(home, real); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return files
	}
	f, err := os.Open(real)
	if err != nil {
		return files
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return files
	}
	t := tar.NewReader(z)
	for {
		h, err := t.Next()
		if err != nil {
			break
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := strings.TrimPrefix(h.Name, "./")
		if rest, ok := strings.CutPrefix(name, ticket+"/"); ok {
			name = rest
		}
		data, err := io.ReadAll(io.LimitReader(t, 64<<20))
		if err != nil {
			break
		}
		files[name] = data
	}
	return files
}

// checkout writes the tracked tree at exactly this commit into folder, from Git's objects; no checkout is touched.
func (g *reader) checkout(commit, folder string) bool {
	data := g.bytesOf("archive", "--format=tar", commit)
	if data == nil {
		return false
	}
	t := tar.NewReader(bytes.NewReader(data))
	for {
		h, err := t.Next()
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
		name := filepath.FromSlash(h.Name)
		if filepath.IsAbs(name) || strings.HasPrefix(h.Name, "/") || hasDotDot(h.Name) {
			continue
		}
		target := filepath.Join(folder, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if os.MkdirAll(target, 0o755) != nil {
				return false
			}
		case tar.TypeReg:
			if os.MkdirAll(filepath.Dir(target), 0o755) != nil {
				return false
			}
			mode := os.FileMode(0o644)
			if h.FileInfo().Mode()&0o111 != 0 {
				mode = 0o755
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return false
			}
			_, err = io.Copy(out, t)
			out.Close()
			if err != nil {
				return false
			}
		}
	}
}

func hasDotDot(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}
