// Package specs is what the Factory's intake and its readers share about a slice spec Product Studio handed over: the
// header line MACH puts under a spec's title when it commits it on a ticket's branch, the spec's identity (its SHA-256 as
// intake takes it, without that header), the integration branch every Factory reads from, and which slice specs are on
// it already. It reads Git and nothing else, and writes nothing.
//
// 0.38.1: skills/run/scripts/intake.py (HEADER_RE, spec_header, with_header, without_header, spec_name, text_sha,
// digest_of, Factory.integration, Factory.merged_in_git, already_landed, landed_message).
package specs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/store"
)

const (
	// MaxTextBytes is the largest spec, why or slice.json a ready folder may hold; anything larger is refused, never parsed.
	MaxTextBytes = 256 * 1024
	// ReadyDir is where Product Studio commits a ready slice's folder on the integration branch.
	ReadyDir = "product/ready"
	// SpecsDir is where a ticket's spec lands with its code, and so where a shipped slice spec is.
	SpecsDir = "specs/slices/"
)

var (
	// HeaderRE is the header line under a committed spec's title (decision 2): epic name, epic ID, epic issue, slice
	// issue, and, for a slice made from an idea, the idea and the outcomes it serves.
	HeaderRE = regexp.MustCompile(`^> Epic: (.{1,200}) \((EPIC-[0-9]{3,})(?:, issue #([0-9]{1,9}))?\)\. Slice issue: (?:#([0-9]{1,9})|none)\.` +
		`(?: Serves: (IDEA-[0-9]{3,}) (O-[1-9][0-9]{0,3}(?:, O-[1-9][0-9]{0,3}){0,49})\.)?$`)
	servesRE   = regexp.MustCompile(`^- \*\*Serves:\*\* (IDEA-[0-9]{3,}) (O-[1-9][0-9]{0,3}(?:, O-[1-9][0-9]{0,3}){0,49})\s*$`)
	SliceIDRE  = regexp.MustCompile(`^SLICE-[0-9]{3,}$`)
	notPlainRE = regexp.MustCompile(`[^A-Za-z0-9 .,:;'&+/-]`)
	wordRE     = regexp.MustCompile(`[a-z0-9]+`)
	specFileRE = regexp.MustCompile(`^(SLICE-[0-9]{3,})-`)
	sha256RE   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	trailingN  = regexp.MustCompile(`(\d+)$`)
)

// SHA is the hex SHA-256 of bytes.
func SHA(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

// TextSHA is the hex SHA-256 of a text's UTF-8 bytes.
func TextSHA(text string) string { return SHA([]byte(text)) }

// SpecSHA256 is a committed spec's SHA-256 as intake takes it: of its text without MACH's header line. The merge station
// records it in the change record's facts.
func SpecSHA256(text string) string { body, _ := WithoutHeader(text); return TextSHA(body) }

// DigestOf is one slice revision's identity: its why and its spec together, its design mocks' digest when it has mocks,
// and a small change's identifiers as its marker carries them, so a revision that only left the light path is new too.
func DigestOf(why, spec, mocksSHA256, small string) string {
	data := []byte(why + "\x00" + spec)
	if mocksSHA256 != "" {
		data = append(data, []byte("\x00mocks="+mocksSHA256)...)
	}
	if small = strings.TrimSpace(small); small != "" {
		data = append(data, []byte("\x00small="+small)...)
	}
	return SHA(data)
}

// Number is the number a name ends in ("SLICE-012" is 12); 0 when it ends in none.
func Number(identifier string) int {
	m := trailingN.FindStringSubmatch(identifier)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// PlainName is an epic's name as the header carries it: one line, letters, digits and plain punctuation only.
func PlainName(text string) string {
	cleaned := strings.TrimSpace(notPlainRE.ReplaceAllString(strings.Join(strings.Fields(text), " "), ""))
	if r := []rune(cleaned); len(r) > 120 {
		cleaned = string(r[:120])
	}
	if cleaned == "" {
		return "Untitled epic"
	}
	return cleaned
}

// Serves is the idea and outcomes a slice made from an idea serves (M16 B).
type Serves struct{ Idea, Outcomes string }

// ServesOf is what the approved why says the slice serves, from its header (the lines before its first section); nil
// when it names none, or names them more than once.
func ServesOf(why string) *Serves {
	var found []Serves
	for _, line := range strings.Split(why, "\n") {
		if strings.HasPrefix(line, "## ") {
			break
		}
		if m := servesRE.FindStringSubmatch(line); m != nil {
			found = append(found, Serves{m[1], m[2]})
		}
	}
	if len(found) != 1 {
		return nil
	}
	return &found[0]
}

// Epic is what the header names of a slice's epic.
type Epic struct {
	ID    string
	Title string
	Issue int // 0: the epic has no issue
}

// Header is the line MACH writes under a spec's title. issue 0 is "Slice issue: none."
func Header(epic Epic, issue int, serves *Serves) string {
	where := epic.ID
	if epic.Issue != 0 {
		where = fmt.Sprintf("%s, issue #%d", epic.ID, epic.Issue)
	}
	slice := "none."
	if issue != 0 {
		slice = fmt.Sprintf("#%d.", issue)
	}
	line := fmt.Sprintf("> Epic: %s (%s). Slice issue: %s", PlainName(epic.Title), where, slice)
	if serves != nil {
		line += fmt.Sprintf(" Serves: %s %s.", serves.Idea, serves.Outcomes)
	}
	return line
}

func titleLine(lines []string) int {
	for i, line := range lines {
		if strings.HasPrefix(line, "# ") {
			return i
		}
	}
	return -1
}

// WithHeader is the spec as committed: the approved text with the header line after its title, nothing else changed.
func WithHeader(spec, header string) (string, error) {
	lines := strings.Split(spec, "\n")
	i := titleLine(lines)
	if i < 0 {
		return "", fmt.Errorf("the spec has no '# SLICE-NNN: Title' line to put its header under")
	}
	out := append(append(append([]string{}, lines[:i+1]...), "", header), lines[i+1:]...)
	return strings.Join(out, "\n"), nil
}

// Read is a header line as read back.
type Read struct {
	EpicTitle string
	EpicID    string
	EpicIssue int // 0: none
	Issue     int // 0: "none"
	Idea      string
	Outcomes  string
}

// WithoutHeader is the approved text back from a committed spec, and its header as read (nil when it has none).
func WithoutHeader(text string) (string, *Read) {
	lines := strings.Split(text, "\n")
	i := titleLine(lines)
	if i >= 0 && len(lines) > i+2 && lines[i+1] == "" {
		if m := HeaderRE.FindStringSubmatch(lines[i+2]); m != nil {
			r := &Read{EpicTitle: m[1], EpicID: m[2], Idea: m[5], Outcomes: m[6]}
			r.EpicIssue, _ = strconv.Atoi(m[3])
			r.Issue, _ = strconv.Atoi(m[4])
			body := append(append([]string{}, lines[:i+1]...), lines[i+3:]...)
			return strings.Join(body, "\n"), r
		}
	}
	return text, nil
}

// SpecName is the file name a slice's spec is committed under: SLICE-NNN-<the title's first eight words>.md.
func SpecName(sliceID, spec string) string {
	title := ""
	for _, line := range strings.Split(spec, "\n") {
		if strings.HasPrefix(line, "# ") {
			title = line[2:]
			break
		}
	}
	if _, after, ok := strings.Cut(title, ":"); ok {
		title = after
	}
	words := wordRE.FindAllString(strings.ToLower(title), -1)
	if len(words) > 8 {
		words = words[:8]
	}
	name := strings.Join(words, "-")
	if name == "" {
		name = "slice"
	}
	return sliceID + "-" + name + ".md"
}

// Integration is the locally available revision of the integration branch. Commit is the local branch's head (where
// this Factory's merges land, and what "integrated" is checked against); ProductCommit is where ready folders are read
// from: the newest commit the local branch shares with origin's, so a folder is only taken from a merged revision.
type Integration struct {
	Branch        string
	Ref           string
	Commit        string
	ProductCommit string
	HasRemote     bool
	Behind        int
	Problems      []string
	Notes         []string
}

// NamedBranch is the integration branch the settings name (factory.integration_branch, else merge.into); "" for none.
func NamedBranch(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	if raw, ok := cfg.Factory.Rest["integration_branch"]; ok {
		var name string
		if store.Unmarshal(raw, &name) == nil && name != "" {
			return name
		}
	}
	return cfg.Merge.Into
}

// ReadIntegration names the integration branch and its revisions. named is NamedBranch's answer.
func ReadIntegration(ctx context.Context, project, named string) Integration {
	g := gitx.At(project)
	out := func(args ...string) string { s, _ := g.Out(ctx, args...); return s }
	branch := named
	if branch == "" {
		if head := out("symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"); head != "" {
			_, after, _ := strings.Cut(head, "/")
			branch = after
			if !strings.Contains(head, "/") {
				branch = head
			}
		}
	}
	if branch == "" {
		for _, name := range []string{"main", "master"} {
			if g.Has(ctx, "show-ref", "--verify", "-q", "refs/heads/"+name) {
				branch = name
				break
			}
		}
	}
	info := Integration{Branch: branch, Problems: []string{}, Notes: []string{}}
	if branch == "" {
		info.Problems = append(info.Problems, "This repository has no integration branch (no main or master, and none is configured).")
		return info
	}
	ref := "refs/heads/" + branch
	commit := out("rev-parse", "--verify", "-q", ref)
	if commit == "" {
		info.Problems = append(info.Problems, fmt.Sprintf("There is no local '%s' branch. Check it out once so the Factory has a revision to read.", branch))
		return info
	}
	info.Ref, info.Commit, info.ProductCommit = ref, commit, commit
	remote := out("rev-parse", "--verify", "-q", "refs/remotes/origin/"+branch)
	if remote == "" {
		return info
	}
	info.HasRemote = true
	shared := out("merge-base", commit, remote)
	if shared == "" {
		info.Problems = append(info.Problems, fmt.Sprintf("Local '%s' shares no history with the shared '%s' branch, so no merged ready folder can be read from it.", branch, branch))
		return info
	}
	if shared == commit {
		info.ProductCommit = remote
	} else {
		info.ProductCommit = shared
		if !g.Has(ctx, "diff", "--quiet", shared, commit, "--", ReadyDir) {
			info.Notes = append(info.Notes, fmt.Sprintf("Local '%s' has unshared commits that change %s/. They are ignored: a ready folder is only taken from a merged revision.", branch, ReadyDir))
		}
	}
	if n, err := strconv.Atoi(out("rev-list", "--count", commit+".."+remote)); err == nil && n > 0 {
		info.Behind = n
		info.Notes = append(info.Notes, fmt.Sprintf("Local '%s' is %d commit(s) behind the shared branch as last fetched. Update the checkout before dispatching.", branch, n))
	}
	return info
}

// Blob is a file's bytes at a revision; ok false when Git cannot give it.
func Blob(ctx context.Context, project, rev, path string) ([]byte, bool) {
	res, err := gitx.At(project).Run(ctx, "show", rev+":"+path)
	if err != nil || !res.OK() {
		return nil, false
	}
	return []byte(res.Stdout), true
}

// Text is bytes read as UTF-8, any invalid byte replaced.
func Text(data []byte) string { return strings.ToValidUTF8(string(data), "�") }

// InGit is which slices' specs are on a branch: by slice ID, by the issue number their header names, and (M20 A5) by
// the SHA-256 of each approved spec, so which revision is there is known.
type InGit struct {
	Slices map[string]bool
	Issues map[int]bool
	Specs  map[string]map[string]bool
}

// Has reports whether this revision's approved spec (by its SHA-256) is there.
func (g InGit) Has(sliceID, specSHA string) bool { return specSHA != "" && g.Specs[sliceID][specSHA] }

// MergedInGit reads the slice specs at ref. A dependency this Factory never took in counts as merged when its spec is
// there. An empty ref is nothing.
func MergedInGit(ctx context.Context, project, ref string) InGit {
	found := InGit{Slices: map[string]bool{}, Issues: map[int]bool{}, Specs: map[string]map[string]bool{}}
	if ref == "" {
		return found
	}
	paths, _ := gitx.At(project).Lines(ctx, "ls-tree", "--name-only", ref, "--", SpecsDir)
	for _, path := range paths {
		name := path[strings.LastIndex(path, "/")+1:]
		m := specFileRE.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		found.Slices[m[1]] = true
		data, ok := Blob(ctx, project, ref, path)
		if !ok || len(data) > MaxTextBytes {
			continue
		}
		text, header := WithoutHeader(Text(data))
		if header != nil && header.Issue != 0 {
			found.Issues[header.Issue] = true
		}
		if found.Specs[m[1]] == nil {
			found.Specs[m[1]] = map[string]bool{}
		}
		found.Specs[m[1]][TextSHA(text)] = true
	}
	return found
}

// Landed is where a slice revision already is on a branch: the ref, the spec's path and the commit that first brought it
// there ("" when Git could not say).
type Landed struct {
	Ref    string `json:"ref"`
	Path   string `json:"path"`
	Commit string `json:"commit"`
}

// AlreadyLanded is where this slice revision has already landed (M20), or nil: several Factories may build one slice and
// the shared main takes it once. A copy whose approved spec (this very revision, by the SHA-256 of its text without the
// header) is on one of refs must not be merged again; a newer revision has another SHA-256 and is new work. The caller
// decides whether the landed copy is its own.
func AlreadyLanded(ctx context.Context, project, sliceID, specSHA string, refs []string) (*Landed, error) {
	if !SliceIDRE.MatchString(sliceID) || !sha256RE.MatchString(specSHA) {
		return nil, nil
	}
	g := gitx.At(project)
	for _, ref := range refs {
		paths, _ := g.Lines(ctx, "ls-tree", "--name-only", ref, "--", SpecsDir)
		for _, path := range paths {
			if !strings.HasPrefix(path[strings.LastIndex(path, "/")+1:], sliceID+"-") {
				continue
			}
			data, ok := Blob(ctx, project, ref, path)
			if !ok || len(data) > MaxTextBytes || SpecSHA256(Text(data)) != specSHA {
				continue
			}
			commits, _ := g.Lines(ctx, "log", "--first-parent", "--diff-filter=A", "--format=%H", ref, "--", path)
			landed := &Landed{Ref: ref, Path: path}
			if len(commits) > 0 {
				landed.Commit = commits[len(commits)-1]
			}
			return landed, nil
		}
	}
	return nil, nil
}

// LandedMessage is what a person is told about a copy that was not merged because the slice landed first from another
// Factory.
func LandedMessage(sliceID string, l *Landed) string {
	where := l.Commit
	if len(where) > 12 {
		where = where[:12]
	}
	if where == "" {
		where = l.Ref
	}
	return fmt.Sprintf("%s was already shipped from another Factory (merged as %s). This copy was not merged.", sliceID, where)
}
