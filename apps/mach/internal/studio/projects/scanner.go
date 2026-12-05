package projects

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/scan"
)

// What must never be inside an archive (M21 section 2.4): the repository, a GitHub login this workspace or GitHub's
// issues name, an absolute path on this computer, or text shaped like a secret. Export reads every text it is
// about to write and refuses on any, naming the file and line. It never redacts.

// distinctLoginLength: a login made only of letters and shorter than this may be an ordinary word ("ux", "max",
// "design"), so it is matched only where it reads as an account. A login with a digit, hyphen or underscore, or
// this long or longer, is matched as a whole word anywhere.
const distinctLoginLength = 8

// peopleWords are the words Studio's records and people use for an account beside it: "by ada", "approved by:
// ada", "author ada", "owner: @ada".
const peopleWords = `by|approved[ _]by|accepted[ _]by|asked[ _]by|labell?ed[ _]by|picked[ _]up[ _]by|author|login|owner|user|account|assignee|reviewer|cc`

var (
	loginKeys       = map[string]bool{"by": true, "approved_by": true, "login": true, "author": true, "labelled_by": true, "picked_up_by": true}
	machIDRE        = regexp.MustCompile(`^[A-Z]+-[0-9]+$`) // a slice, epic, idea or rule ID is never taken for a login
	peopleRE        = regexp.MustCompile(`(?i)(?:` + peopleWords + `)`)
	textSeparator   = regexp.MustCompile(`^["']?[ \t]*[:=]?[ \t]*["']?@?$`)
	byteSeparator   = regexp.MustCompile(`^["']?(?:[ \t]*[:=][ \t]*|[ \t]+)["']?@?$`)
	githubTextLead  = regexp.MustCompile(`(?i)github\.com[/:]`)
	githubBytesLead = regexp.MustCompile(`(?i)github\.com/`)
	remoteGitHubRE  = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:|ssh://git@github\.com/)([A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}?)(?:\.git)?/?$`)
	remoteOtherRE   = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9+.-]*://[^/]+/|[^/@\s:]+@[^/:\s]+:)(?:.*/)?([A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}?)(?:\.git)?/?$`)
)

// remoteRepository is OWNER/REPO from the shared remote's configured address: GitHub's forms, or any other host's
// URL or scp form. A local path names no repository.
func remoteRepository(address string) string {
	if m := remoteGitHubRE.FindStringSubmatch(address); m != nil {
		return m[1]
	}
	if m := remoteOtherRE.FindStringSubmatch(address); m != nil {
		return m[1]
	}
	return ""
}

// recorded is the repositories and GitHub logins this workspace has recorded: the remote's address, Studio's
// ledgers (issues.json, ideas.json, requests.json) and the drafts' ideas before stripping, with those GitHub's
// issues named as export read them now. Sorted, each once.
func (s *Studio) recorded(ctx context.Context, moreRepositories, moreLogins []string) (repositories, logins []string) {
	repos, names := map[string]bool{}, map[string]bool{}
	for _, r := range moreRepositories {
		if rules.IsRepository(r) {
			repos[r] = true
		}
	}
	for _, l := range moreLogins {
		if rules.IsLogin(l) && !machIDRE.MatchString(l) {
			names[l] = true
		}
	}
	if address, err := gitx.At(s.Project).Out(ctx, "config", "--get", "remote.origin.url"); err == nil {
		if named := remoteRepository(strings.TrimSpace(address)); named != "" {
			repos[named] = true
		}
	}
	var visit func(key string, value any)
	walk := func(value any) {}
	walk = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			for key, item := range v {
				visit(key, item)
				walk(item)
			}
		case []any:
			for _, item := range v {
				walk(item)
			}
		}
	}
	visit = func(key string, value any) {
		if text, ok := value.(string); ok && key == "repository" && rules.IsRepository(text) {
			repos[text] = true
		}
		if loginKeys[key] {
			items := []any{value}
			if l, ok := value.([]any); ok {
				items = l
			}
			for _, item := range items {
				if text, ok := item.(string); ok && rules.IsLogin(text) && !machIDRE.MatchString(text) {
					names[text] = true
				}
			}
		}
	}
	sources := []string{filepath.Join(s.Home, "issues.json"), filepath.Join(s.Home, "ideas.json"), filepath.Join(s.Home, "requests.json")}
	if isDir(s.draftPath("product/ideas")) {
		sources = append(sources, listFiles(s.draftPath("product/ideas"), func(name string) bool {
			return strings.HasPrefix(name, "IDEA-") && strings.HasSuffix(name, ".json")
		})...)
	}
	for _, path := range sources {
		if o, ok := readObj(path); ok {
			walk(o)
		}
	}
	return sortedFold(repos), sortedFold(names)
}

func sortedFold(set map[string]bool) []string {
	out := keys(set)
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

// paths is the project's absolute path and the home folder, as written and as resolved; never "/" alone. Longest
// first, so the longest is found first.
func (s *Studio) paths() []string {
	found := map[string]bool{}
	home := ""
	if s.Env != nil {
		home = s.Env("HOME")
	}
	for _, path := range []string{s.Project, home} {
		if path == "" {
			continue
		}
		forms := []string{path}
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			forms = append(forms, resolved)
		}
		if abs, err := filepath.Abs(path); err == nil {
			forms = append(forms, abs)
		}
		for _, form := range forms {
			if trimmed := strings.TrimRight(form, `/\`); trimmed != "" {
				found[trimmed] = true
			}
		}
	}
	out := keys(found)
	sort.SliceStable(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func distinctiveLogin(login string) bool {
	return strings.ContainsAny(login, "0123456789_-") || len(login) >= distinctLoginLength
}

func longestFirst(items []string) []string {
	out := append([]string(nil), items...)
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// scanner is one pass over each line of a text: the repository (case-insensitive), a login where it reads as an
// account, an absolute path, and the intent station's secret shapes.
type scanner struct {
	repositories []string
	logins       []string // longest first
	distinct     []string // longest first
	paths        []string
}

func (s *Studio) scanner(ctx context.Context, moreRepositories, moreLogins []string) *scanner {
	repositories, logins := s.recorded(ctx, moreRepositories, moreLogins)
	sc := &scanner{repositories: longestFirst(repositories), logins: longestFirst(logins), paths: s.paths()}
	for _, l := range sc.logins {
		if distinctiveLogin(l) {
			sc.distinct = append(sc.distinct, l)
		}
	}
	return sc
}

func isAlnum(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

func inSet(set string) func(byte) bool {
	return func(b byte) bool { return isAlnum(b) || strings.IndexByte(set, b) >= 0 }
}

// at reports which of names starts at i of text (case-insensitive when fold), with the character after it not one
// the after test refuses; "" when none.
func at(text string, i int, names []string, fold bool, after func(byte) bool) string {
	for _, name := range names {
		end := i + len(name)
		if end > len(text) {
			continue
		}
		piece := text[i:end]
		if (fold && strings.EqualFold(piece, name)) || (!fold && piece == name) {
			if after == nil || end == len(text) || !after(text[end]) {
				return piece
			}
		}
	}
	return ""
}

// bounded finds the first of names in text not preceded by a character the before test refuses.
func bounded(text string, names []string, fold bool, before, after func(byte) bool) string {
	if len(names) == 0 {
		return ""
	}
	for i := 0; i < len(text); i++ {
		if i > 0 && before != nil && before(text[i-1]) {
			continue
		}
		if found := at(text, i, names, fold, after); found != "" {
			return found
		}
	}
	return ""
}

// led finds a name that follows a lead (a regular expression) and a separator, the lead not preceded by a
// character the before test refuses.
func led(text string, lead *regexp.Regexp, before func(byte) bool, separator *regexp.Regexp, names []string, after func(byte) bool) string {
	if len(names) == 0 {
		return ""
	}
	for _, span := range lead.FindAllStringIndex(text, -1) {
		if span[0] > 0 && before != nil && before(text[span[0]-1]) {
			continue
		}
		ends := []int{span[1]}
		if separator != nil {
			ends = nil
			for k := 0; k <= 12 && span[1]+k <= len(text); k++ {
				if separator.MatchString(text[span[1] : span[1]+k]) {
					ends = append(ends, span[1]+k)
				}
			}
		}
		for i := len(ends) - 1; i >= 0; i-- {
			if found := at(text, ends[i], names, true, after); found != "" {
				return found
			}
		}
	}
	return ""
}

// leadAnywhere is FindAllStringIndex for overlapping leads: a people word may start inside another one.
func leadAnywhere(re *regexp.Regexp) *regexp.Regexp { return re }

var notLoginTail = inSet("-")

// first is (line, kind, what was found) for the first finding in a text, or found false.
func (sc *scanner) first(text string) (line int, kind, value string, found bool) {
	for n, l := range strings.Split(text, "\n") {
		if v := sc.inLine(l); v[0] != "" {
			return n + 1, v[0], v[1], true
		}
		if found, _ := scan.InLine("", l); len(found) > 0 {
			return n + 1, "secret", "", true
		}
	}
	return 0, "", "", false
}

func (sc *scanner) inLine(l string) [2]string {
	if v := bounded(l, sc.repositories, true, inSet("_.-"), inSet("_-")); v != "" {
		return [2]string{"repository", v}
	}
	if v := bounded(l, sc.distinct, true, inSet("-"), notLoginTail); v != "" {
		return [2]string{"login", v}
	}
	if v := led(l, regexp.MustCompile(`@`), inSet("_.@-"), nil, sc.logins, notLoginTail); v != "" {
		return [2]string{"login", v}
	}
	if v := led(l, githubTextLead, nil, nil, sc.logins, notLoginTail); v != "" {
		return [2]string{"login", v}
	}
	if v := led(l, leadAnywhere(peopleRE), isAlnum, textSeparator, sc.logins, notLoginTail); v != "" {
		return [2]string{"login", v}
	}
	if v := bounded(l, sc.paths, false, nil, inSet("_.-")); v != "" {
		return [2]string{"path", v}
	}
	return [2]string{}
}

// inBytes is (kind, what was found) in a picture's bytes read as Latin-1, so text a PNG or JPEG carries (a comment,
// an author, a path the picture was saved from) is read as text is. In a picture's data the bytes after a name are
// arbitrary, so nothing is asked of them; the secret shapes are left to text, as picture data would match them by
// chance.
func (sc *scanner) inBytes(data []byte) (kind, value string) {
	text := string(data) // each byte one character, as Latin-1 reads it; only ASCII names are looked for
	if v := bounded(text, sc.repositories, true, inSet("_.-"), nil); v != "" {
		return "repository", v
	}
	if v := bounded(text, sc.distinct, true, inSet("-"), nil); v != "" {
		return "login", v
	}
	if v := led(text, githubBytesLead, nil, nil, sc.logins, nil); v != "" {
		return "login", v
	}
	if v := led(text, peopleRE, isAlnum, byteSeparator, sc.logins, nil); v != "" {
		return "login", v
	}
	if v := bounded(text, sc.paths, false, nil, nil); v != "" {
		return "path", v
	}
	return "", ""
}

// ---- what a member is, in the product manager's words ----

var memberWords = []struct {
	re   *regexp.Regexp
	what string
	noun string
}{
	{regexp.MustCompile(`^facts\.json$`), "The archive's facts", "workspace"},
	{regexp.MustCompile(`^workspace/product/project\.json$`), "The project's record", "project"},
	{regexp.MustCompile(`^workspace/product/epics/(EPIC-[0-9]+)\.json$`), "%s's record", "epic"},
	{regexp.MustCompile(`^workspace/product/slices/(SLICE-[0-9]+)\.json$`), "%s's work order", "work order"},
	{regexp.MustCompile(`^workspace/product/intents/(SLICE-[0-9]+)\.md$`), "%s's why", "why"},
	{regexp.MustCompile(`^workspace/specs/slices/(SLICE-[0-9]+)-.*\.md$`), "%s's spec", "spec"},
	{regexp.MustCompile(`^workspace/product/principles\.json$`), "The product principles", "principles"},
	{regexp.MustCompile(`^workspace/product/needs\.json$`), "The technical needs", "technical needs"},
	{regexp.MustCompile(`^workspace/product/ideas/(IDEA-[0-9]+)\.json$`), "%s's record", "idea"},
	{regexp.MustCompile(`^workspace/product/ideas/(IDEA-[0-9]+)\.lookups\.json$`), "%s's lookups", "lookups"},
	{regexp.MustCompile(`^workspace/product/ideas/(IDEA-[0-9]+)\.map\.json$`), "%s's map", "map"},
	{regexp.MustCompile(`^workspace/product/briefs/(IDEA-[0-9]+)\.md$`), "%s's brief", "brief"},
	{regexp.MustCompile(`^workspace/product/briefs/(IDEA-[0-9]+)\.case\.md$`), "%s's case", "case"},
	{regexp.MustCompile(`^workspace/product/prds/(PRD-[0-9]+)/prd\.json$`), "%s's record", "record"},
	{regexp.MustCompile(`^workspace/product/prds/(PRD-[0-9]+)/map\.json$`), "%s's map", "map"},
	{regexp.MustCompile(`^workspace/product/prds/(PRD-[0-9]+)/document\.(?:md|txt)$`), "%s's document", "document"},
	{regexp.MustCompile(`^workspace/product/prds/(PRD-[0-9]+)/answers/.*\.json$`), "%s's drafted answers", "answers"},
	{regexp.MustCompile(`^workspace/product/designs/(DES-[0-9]+)/import\.json$`), "%s's record", "record"},
	{regexp.MustCompile(`^workspace/product/designs/(DES-[0-9]+)/map\.json$`), "%s's map", "map"},
	{regexp.MustCompile(`^workspace/product/designs/(DES-[0-9]+)/design\.(?:md|txt)$`), "%s's document", "document"},
	{regexp.MustCompile(`^workspace/product/mocks/(SLICE-[0-9]+)/.*$`), "%s's design mock", "design mock"},
}

// described is (what, noun) for a member: "SLICE-004's spec", "spec".
func described(member string) (string, string) {
	for _, w := range memberWords {
		if m := w.re.FindStringSubmatch(member); m != nil {
			if len(m) > 1 {
				return strings.Replace(w.what, "%s", m[1], 1), w.noun
			}
			return w.what, w.noun
		}
	}
	return member, "file"
}

func foundSentence(member string, line int, kind, value string) string {
	what, noun := described(member)
	fix := "Take it out of the " + noun + ", then export again."
	if noun == "document" {
		fix = "Take it out of the " + noun + ", import the document again, then export again."
	}
	switch kind {
	case "repository":
		return sprintf("%s names this repository (%s) on line %d. The archive must not name the repository, so nothing was exported. %s", what, value, line, fix)
	case "login":
		return sprintf("%s names the GitHub account %s on line %d. The archive must not name an account, so nothing was exported. %s", what, value, line, fix)
	case "path":
		return sprintf("%s names a folder on this computer (%s) on line %d. The archive must not name a folder on this computer, so nothing was exported. %s", what, value, line, fix)
	}
	return sprintf("%s holds text shaped like a password or key on line %d. The archive must not carry a secret, so nothing was exported. %s", what, line, fix)
}

func pictureSentence(member, kind, value string) string {
	what, _ := described(member)
	digest := member[strings.LastIndex(member, "/")+1:]
	if len(digest) > 12 {
		digest = digest[:12]
	}
	named := map[string]string{"repository": "this repository (" + value + ")", "login": "the GitHub account " + value,
		"path": "a folder on this computer (" + value + ")"}[kind]
	must := map[string]string{"repository": "the repository", "login": "an account", "path": "a folder on this computer"}[kind]
	return sprintf("%s %s holds text naming %s inside the picture file. The archive must not name %s, so nothing was "+
		"exported. Save the picture again without that text, add it to the slice in place of this one, then export again.", what, digest, named, must)
}

// foundWords is a finding as part of a sentence; line nil is a picture, 0 a record read whole.
func foundWords(kind, value string, line *int) string {
	at := " inside the picture file"
	if line != nil {
		at = ""
		if *line > 0 {
			at = sprintf(" on line %d", *line)
		}
	}
	switch kind {
	case "repository":
		return "names this repository (" + value + ")" + at
	case "login":
		return "names the GitHub account " + value + at
	case "path":
		return "names a folder on this computer (" + value + ")" + at
	}
	return "holds text shaped like a password or key" + at
}

// pluralWords is foundWords for a plural subject: "names" becomes "name", "holds" "hold".
func pluralWords(words string) string {
	head, rest, _ := strings.Cut(words, " ")
	if head == "names" || head == "holds" {
		head = head[:len(head)-1]
	}
	return head + " " + rest
}

func validText(data []byte) bool { return utf8.Valid(data) }

var _ = os.ReadFile
