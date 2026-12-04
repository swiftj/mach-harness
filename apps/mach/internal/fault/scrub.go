package fault

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"mach/internal/scan"
)

// Scrubber makes a line of text safe to keep in a record that may be reported in public: nothing of the person's, the
// project's or the machine's is left in it. It knows the values that are theirs (the run's arguments and environment,
// the user, host and home, the project's folder, its remotes' owners and names, its tickets' IDs and titles) and a
// vocabulary of words that are mach's or a program error's own.
type Scrubber struct {
	known []string        // longest first
	vocab map[string]bool // lower case
}

// NewScrubber is the Scrubber for faults of the run in. The fault's own frames add their names to the vocabulary.
func NewScrubber(in Context, f Fault) *Scrubber {
	s := &Scrubber{vocab: map[string]bool{}}
	for _, w := range strings.Fields(errorWords) {
		s.vocab[w] = true
	}
	addWords := func(text string) {
		for _, w := range wordRE.FindAllString(text, -1) {
			s.vocab[strings.ToLower(w)] = true
		}
	}
	for _, frame := range f.Frames {
		addWords(frame.File + " " + frame.Function)
	}
	addWords(strings.Join(in.Command, " "))
	addWords(f.Exception)
	s.known = knownValues(in)
	return s
}

// knownValues is every value that is the person's, the project's or the machine's and could appear in a message,
// longest first. The command names typed are mach's own words, not values.
func knownValues(in Context) []string {
	values := map[string]bool{}
	commands := map[string]bool{}
	for _, c := range in.Command {
		commands[c] = true
	}
	for _, a := range in.Args {
		if strings.HasPrefix(a, "-") {
			if _, v, ok := strings.Cut(a, "="); ok {
				values[v] = true
			}
			continue
		}
		if !commands[a] {
			values[a] = true
		}
	}
	for _, kv := range in.Environ {
		if _, v, ok := strings.Cut(kv, "="); ok && utf8.RuneCountInString(v) >= 4 {
			values[v] = true
		}
	}
	for _, v := range []string{in.User, in.Host, in.Home} {
		if v != "" {
			values[v] = true
			first, _, _ := strings.Cut(v, ".")
			values[first] = true
			values[filepath.Base(v)] = true
		}
	}
	if in.Project != "" {
		values[in.Project] = true
		inside := in.Project
		if in.Home != "" {
			if rest, ok := strings.CutPrefix(in.Project, in.Home+string(filepath.Separator)); ok {
				inside = rest
			}
		}
		for _, part := range strings.Split(inside, string(filepath.Separator)) {
			if utf8.RuneCountInString(part) >= 3 {
				values[part] = true
			}
		}
		for _, v := range originNames(in.Project) {
			values[v] = true
		}
		for _, v := range ticketNames(in.Project) {
			values[v] = true
		}
	}
	var out []string
	for v := range values {
		if strings.TrimSpace(v) != "" && v != "/" && v != "." && v != ".." {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := utf8.RuneCountInString(out[i]), utf8.RuneCountInString(out[j]); a != b {
			return a > b
		}
		return out[i] < out[j]
	})
	return out
}

// head is up to limit bytes of a file; "" when it cannot be read.
func head(path string, limit int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, limit)
	n, _ := f.Read(buf)
	return string(buf[:n])
}

var remoteURL = regexp.MustCompile(`^\s*url\s*=\s*(\S+)`)

// originNames is the owner and name of every remote in the project's Git settings, read from the file: no program is
// run.
func originNames(project string) []string {
	dotGit := filepath.Join(project, ".git")
	config := filepath.Join(dotGit, "config")
	if info, err := os.Stat(dotGit); err == nil && !info.IsDir() {
		pointer := strings.TrimSpace(head(dotGit, 4096))
		rest, ok := strings.CutPrefix(pointer, "gitdir:")
		if !ok {
			return nil
		}
		gitdir := strings.TrimSpace(rest)
		if !filepath.IsAbs(gitdir) {
			gitdir = filepath.Join(project, gitdir)
		}
		if real, err := filepath.EvalSymlinks(gitdir); err == nil {
			gitdir = real
		}
		config = filepath.Join(filepath.Dir(filepath.Dir(gitdir)), "config")
	}
	var names []string
	for i, line := range strings.Split(head(config, 2_000_000), "\n") {
		if i >= 2000 {
			break
		}
		m := remoteURL.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		parts := strings.FieldsFunc(strings.TrimRight(m[1], "/"), func(r rune) bool { return r == '/' || r == ':' })
		if len(parts) >= 2 {
			owner, repo := parts[len(parts)-2], strings.TrimSuffix(parts[len(parts)-1], ".git")
			names = append(names, owner, repo, owner+"/"+repo)
		}
	}
	return names
}

var ticketTitle = regexp.MustCompile(`(?m)^title:\s*["']?(.+?)["']?\s*$`)

// ticketNames is the ticket IDs and titles this project holds (tickets in flight, local tickets, the inbox).
func ticketNames(project string) []string {
	var found []string
	factory := filepath.Join(project, ".factory")
	for _, place := range []struct{ folder, suffix string }{{"worktrees", ""}, {"tickets", ".md"}, {"inbox", ".json"}} {
		entries, err := os.ReadDir(filepath.Join(factory, place.folder))
		if err != nil {
			continue
		}
		for i, e := range entries {
			if i >= 500 {
				break
			}
			name, ok := strings.CutSuffix(e.Name(), place.suffix)
			if !ok {
				continue
			}
			found = append(found, name)
			if place.folder == "tickets" {
				if m := ticketTitle.FindStringSubmatch(head(filepath.Join(factory, place.folder, e.Name()), 4000)); m != nil {
					found = append(found, m[1])
				}
			}
		}
	}
	return found
}

var (
	urlRE        = regexp.MustCompile("\\b[A-Za-z][A-Za-z0-9+.-]{1,20}://[^\\s'\"`<>]+")
	pathRE       = regexp.MustCompile("(?:~|/)[^\\s'\"`,;()\\[\\]{}<>]*")
	ticketlikeRE = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9_]*-\d+\b`)
	issueRE      = regexp.MustCompile(`#\d+\b`)
	wordRE       = regexp.MustCompile(`[A-Za-z0-9_]+`)
	elidedRun    = regexp.MustCompile(`…(?:[\s_.\-/:'"]*…)+`)
)

// While text is scrubbed, what was replaced is held as a private-use character no input can contain (Scrub turns
// those into spaces first), so a later step never rewrites an earlier replacement. Each becomes its <word> at the end.
const (
	heldAddress = "\ue010"
	heldPath    = "\ue011"
	heldValue   = "\ue012"
	heldID      = "\ue013"
	heldIssue   = "\ue014"
)

var shown = strings.NewReplacer(heldAddress, "<address>", heldPath, "<path>", heldValue, "<value>", heldID, "<id>", heldIssue, "#<n>")

// Scrub is one line of text, at most limit characters, with nothing of the person's, the project's or the machine's
// left in it. In order: addresses, paths, every known value, credentials and secrets by their shape, anything shaped
// like a ticket ID or an issue number, and every word that is neither mach's nor a program error's own.
func (s *Scrubber) Scrub(text string, limit int) string {
	text = cut(text, limit*12)
	text = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || r >= 0xe000 && r <= 0xf8ff {
			return ' '
		}
		return r
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	text = urlRE.ReplaceAllString(text, heldAddress)
	text = replaceWhere(text, pathRE, heldPath, func(before rune) bool {
		return !(before == '_' || before == '.' || before == ':' || before == '/' || before == '-' || unicode.IsLetter(before) || unicode.IsDigit(before))
	})
	for _, v := range s.known {
		if utf8.RuneCountInString(v) >= 4 {
			text = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(v)).ReplaceAllString(text, heldValue)
		} else {
			text = replaceWord(text, v, heldValue)
		}
	}
	text = scan.MaskText(redact(text))
	text = ticketlikeRE.ReplaceAllString(text, heldID)
	text = issueRE.ReplaceAllString(text, heldIssue)
	text = wordRE.ReplaceAllStringFunc(text, func(w string) string {
		if s.vocab[strings.ToLower(w)] || len(w) <= 6 && strings.Trim(w, "0123456789") == "" {
			return w
		}
		return "…"
	})
	text = elidedRun.ReplaceAllString(text, "…")
	text = shown.Replace(text)
	if utf8.RuneCountInString(text) > limit {
		text = strings.TrimRightFunc(cut(text, limit-1), unicode.IsSpace) + "…"
	}
	return text
}

// replaceWhere replaces each match of re whose preceding character passes ok; a match whose does not is tried again
// one character further on (a regexp lookbehind, by hand).
func replaceWhere(text string, re *regexp.Regexp, with string, ok func(before rune) bool) string {
	var b strings.Builder
	done := 0
	for pos := 0; pos < len(text); {
		loc := re.FindStringIndex(text[pos:])
		if loc == nil {
			break
		}
		start, end := loc[0]+pos, loc[1]+pos
		if before, w := utf8.DecodeLastRuneInString(text[:start]); w > 0 && !ok(before) {
			_, size := utf8.DecodeRuneInString(text[start:])
			pos = start + max(size, 1)
			continue
		}
		b.WriteString(text[done:start])
		b.WriteString(with)
		done = end
		pos = max(end, start+1)
	}
	b.WriteString(text[done:])
	return b.String()
}

// replaceWord replaces v where it stands as a word of its own: no letter, digit or _ on either side.
func replaceWord(text, v, with string) string {
	isWord := func(r rune) bool { return r == '_' || r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r)) }
	var b strings.Builder
	for {
		i := strings.Index(text, v)
		if i < 0 {
			b.WriteString(text)
			return b.String()
		}
		before, bw := utf8.DecodeLastRuneInString(text[:i])
		after, aw := utf8.DecodeRuneInString(text[i+len(v):])
		if (bw == 0 || !isWord(before)) && (aw == 0 || !isWord(after)) {
			b.WriteString(text[:i])
			b.WriteString(with)
		} else {
			b.WriteString(text[:i+len(v)])
		}
		text = text[i+len(v):]
	}
}

// The credential shapes the ticket station's redaction masks (0.38.1: issue_rules.redact), kept here so recording a
// fault depends on nothing outside this package and scan.
var (
	pemRE           = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]{0,40}PRIVATE KEY-----(?:.*?-----END [A-Z0-9 ]{0,40}PRIVATE KEY-----|.*$)`)
	credentialURLRE = regexp.MustCompile(`\b([A-Za-z][A-Za-z0-9+.\-]{0,20}://[^\s:/@]{1,256}:)[^\s@/]{1,256}(@)`)
	secretRE        = regexp.MustCompile(`(?i)\b(bearer|token|api[_-]?key|secret|password|passwd|authorization|cookie|session(?:id)?)\b(\s*[=:]\s*|\s+)((?:bearer\s+|basic\s+)?(?:"[^"]*"|'[^']*'|\S+))`)
	assignedRE      = regexp.MustCompile(`(?i)((?:secret|token|password|passwd|pwd|pass|api_key|apikey|access_key)[A-Za-z0-9_\-]{0,64}\s{0,8}[=:]\s{0,8})("[^"\n]{0,512}"|'[^'\n]{0,512}'|[^\s"',;]+)`)
	knownTokenRE    = regexp.MustCompile(`\b(?:(?:AKIA|ASIA)[A-Z0-9]{16}|(?:sk|rk)_live_[A-Za-z0-9]{8,}|sk_test_[A-Za-z0-9]{8,}|xox[abprs]-[A-Za-z0-9\-]{8,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`)
	// An e-mail address and a long run of token characters. Matched leftmost and greedily, neither needs the
	// lookaround 0.38.1 wrote: a match always starts and ends at the edge of its run.
	emailRE     = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	longTokenRE = regexp.MustCompile(`[A-Za-z0-9_\-]{32,}`)
	tokenParts  = regexp.MustCompile(`[-_]`)
)

func redact(text string) string {
	text = pemRE.ReplaceAllString(text, "<redacted private key>")
	text = credentialURLRE.ReplaceAllString(text, "${1}<redacted>${2}")
	text = secretRE.ReplaceAllString(text, "${1}${2}<redacted>")
	text = assignedRE.ReplaceAllString(text, "${1}<redacted>")
	text = knownTokenRE.ReplaceAllString(text, "<redacted>")
	text = emailRE.ReplaceAllString(text, "<email>")
	return longTokenRE.ReplaceAllStringFunc(text, longToken)
}

// longToken masks a long run of token characters that holds both letters and digits, unless it reads as a name made
// of plain words and numbers (SLICE-012-readme-running-the-tests).
func longToken(run string) string {
	core := strings.Trim(run, "-")
	hasDigit := strings.ContainsAny(core, "0123456789")
	hasLetter := strings.IndexFunc(core, unicode.IsLetter) >= 0
	if len(core) < 32 || !hasDigit || !hasLetter {
		return run
	}
	var parts []string
	for _, p := range tokenParts.Split(core, -1) {
		if p != "" {
			parts = append(parts, p)
		}
	}
	plain := len(parts) >= 3
	for _, p := range parts {
		digits := strings.Trim(p, "0123456789") == ""
		letters := strings.IndexFunc(p, func(r rune) bool { return !unicode.IsLetter(r) }) < 0 && len(p) <= 20
		plain = plain && (digits || letters)
	}
	if plain {
		return run
	}
	start := strings.Index(run, core)
	return run[:start] + "<redacted>" + run[start+len(core):]
}

// errorWords are the words program errors use, Python's (0.38.1 records) and Go's, so a scrubbed message keeps its
// meaning after every other word is replaced.
const errorWords = `
a an and are as at be by can cannot char column could decode decoder delimiter dict directory does empty encoding errno
expected expecting extra file for found from got has have in index int into invalid is item key keyword list literal
line many missing module must name no none nonetype not object of on only or out property range read required
str string such support supported than the to too type unexpected unhashable unicode utf value values was with without
write zero argument arguments attribute positional unsupported operand operands subscriptable iterable callable
concatenate base division modulo permission denied exists timeout timed refused connection reset broken pipe
recursion depth exceeded maximum unpack bytes float bool tuple set path id email redacted private address
n os json subprocess unterminated enclosed double quotes
runtime error nil pointer dereference memory segmentation violation signal sigsegv code addr pc map slice bounds length
len cap capacity assignment entry conversion interface convert method field unexported closed channel send close
negative divide integer overflow end eof unmarshal marshal syntax character looking beginning after before array
open stat lstat mkdir rename remove unlink chmod create exit status killed deadline context canceled cancelled
too files exist already busy resource temporarily unavailable operation permitted denied input output device space
left disk quota exec executable executables format number parse parsing failed failure fault panic goroutine
reading writing record records ticket tickets plan step task stage round claim lock held mach factory config
settings setting command commands project folder working copy branch commit git main worktree worktrees
is was were be been being do did done this that these those it its there here when where which while what who why
how all any each every some one two three first last next new old same other own more most less least but see
`
