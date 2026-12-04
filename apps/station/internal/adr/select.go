package adr

// ---------------------------------------------------------------- selecting what applies (adr.py's section of that name)

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

var (
	wordRE        = regexp.MustCompile(`[a-z0-9]+(?:-[a-z0-9]+)*`)
	engineeringRE = regexp.MustCompile(`(?m)^##` + ws + `+Engineering decisions` + ws + `*$`)
	globCache     sync.Map
)

// GlobProblem is glob_problem(pattern): why a path glob cannot be used ("" where Python returns None).
func GlobProblem(pattern string) string {
	if pattern == "" || strings.HasPrefix(pattern, "/") || strings.HasPrefix(pattern, "~") || strings.Contains(pattern, "\\") {
		return "a path glob is relative to the repository root, such as src/api/**"
	}
	for _, part := range strings.Split(pattern, "/") {
		if part == "." || part == ".." {
			return "a path glob may not use '.' or '..'"
		}
	}
	if strings.ContainsAny(pattern, "[]{}!") {
		return "a path glob uses only *, ** and ?"
	}
	return ""
}

// GlobRegex is glob_regex(pattern): `**` crosses folders, `*` and `?` stay within one; a pattern ending in '/' or
// naming a folder covers what is in it.
func GlobRegex(pattern string) *regexp.Regexp {
	if cached, ok := globCache.Load(pattern); ok {
		return cached.(*regexp.Regexp)
	}
	p := pattern
	if strings.HasSuffix(p, "/") {
		p = strings.TrimRight(p, "/")
	}
	var out strings.Builder
	for index := 0; index < len(p); {
		switch {
		case strings.HasPrefix(p[index:], "**/"):
			out.WriteString("(?:.*/)?")
			index += 3
		case strings.HasPrefix(p[index:], "**"):
			out.WriteString(".*")
			index += 2
		case p[index] == '*':
			out.WriteString("[^/]*")
			index++
		case p[index] == '?':
			out.WriteString("[^/]")
			index++
		default:
			r, size := utf8.DecodeRuneInString(p[index:])
			out.WriteString(regexp.QuoteMeta(string(r)))
			index += size
		}
	}
	compiled := regexp.MustCompile("^" + out.String() + "(?:/.*)?" + eos)
	globCache.Store(pattern, compiled)
	return compiled
}

// GlobMatch is glob_match(pattern, path).
func GlobMatch(pattern, path string) bool {
	path = strings.TrimPrefix(path, "./")
	return GlobProblem(pattern) == "" && GlobRegex(pattern).MatchString(path)
}

// Words is words(text): lowercase words and hyphen-joined pairs of words, sorted: what a topic is matched against.
func Words(text any) []string {
	raw := ""
	if pyjson.Truthy(text) {
		raw = pyStr(text)
	}
	found := wordRE.FindAllString(lower(raw), -1)
	plain := []string{}
	for _, token := range found {
		plain = append(plain, strings.Split(token, "-")...)
	}
	set := map[string]bool{}
	for _, word := range found {
		set[word] = true
	}
	for _, word := range plain {
		set[word] = true
	}
	for i := 0; i+1 < len(plain); i++ {
		set[plain[i]+"-"+plain[i+1]] = true
	}
	out := make([]string, 0, len(set))
	for word := range set {
		out = append(out, word)
	}
	sort.Strings(out)
	return out
}

// readText is Path.read_text(encoding="utf-8"): universal newlines, and an error for bytes that are not UTF-8.
func readText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", &decodeError{path: path}
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n"), nil
}

type decodeError struct{ path string }

func (e *decodeError) Error() string { return "'utf-8' codec can't decode " + e.path }

// engineeringDecisions is the first group of
// re.search(r"^##\s+Engineering decisions\s*$(.*?)(?=^##\s|\Z)", plan, re.MULTILINE | re.DOTALL).
// Go's regexp has no lookahead, so the lazy group's end is found by hand: the first line start at or after the
// heading's end where '##' and a space follow, or the end of the text.
func engineeringDecisions(plan string) (string, bool) {
	loc := engineeringRE.FindStringIndex(plan)
	if loc == nil {
		return "", false
	}
	start := loc[1]
	for p := start; p < len(plan); p++ {
		if (p == 0 || plan[p-1] == '\n') && strings.HasPrefix(plan[p:], "##") {
			r, _ := utf8.DecodeRuneInString(plan[p+2:])
			if p+2 < len(plan) && isSpace(r) {
				return plan[start:p], true
			}
		}
	}
	return plan[start:], true
}

// CellTopics is cell_topics(cell_root): the words of the slice's spec (title, requirements, scenarios) and of the
// plan's engineering decisions. The error is where Python stops with an exception: a plan.md that is not UTF-8, or a
// spec list field holding a truthy number (TypeError).
func CellTopics(cellRoot string) ([]string, error) {
	text := []string{}
	var spec any = pyjson.NewMap()
	if raw, err := readText(filepath.Join(cellRoot, "spec.json")); err == nil {
		if loaded, err := pyjson.Loads([]byte(raw)); err == nil {
			spec = loaded
		}
	}
	if m := pyjson.Dict(spec); m != nil {
		title := ""
		if pyjson.Truthy(m.Get("title")) {
			title = pyStr(m.Get("title"))
		}
		text = append(text, title)
		for _, pair := range [][2]string{{"functional_requirements", "text"}, {"invariants", "text"}, {"scenarios", "title"}} {
			entries, err := iterate(m.Get(pair[0]))
			if err != nil {
				return nil, err
			}
			for _, entry := range entries {
				if e := pyjson.Dict(entry); e != nil {
					said := ""
					if pyjson.Truthy(e.Get(pair[1])) {
						said = pyStr(e.Get(pair[1]))
					}
					text = append(text, said)
				}
			}
		}
	}
	plan, err := readText(filepath.Join(cellRoot, "plan.md"))
	if err != nil {
		if _, bad := err.(*decodeError); bad {
			return nil, err
		}
		plan = ""
	}
	if section, ok := engineeringDecisions(plan); ok {
		text = append(text, section)
	}
	return Words(strings.Join(text, "\n")), nil
}

// SelectOpts are select's keyword arguments. Python's default for binding_only is True: set BindingOnly to keep it.
// AppType "" is Python's None (a non-string app type matches nothing either, so pass "").
type SelectOpts struct {
	Files       []string
	AppType     string
	Topics      []string
	Named       []string
	BindingOnly bool
}

var publicKeys = []string{"id", "file", "title", "status", "superseded_by", "applies_to", "applies_to_given", "serves", "digest",
	"origin", "binding", "problems", "committed"}

// Public is public(record): an ADR without its text, the keys in adr.py's order.
func Public(record *pyjson.Map) *pyjson.Map {
	out := pyjson.NewMap()
	for _, key := range publicKeys {
		if record.Has(key) {
			out.Set(key, record.Get(key))
		}
	}
	return out
}

// Select is select(records, files=, app_type=, topics=, named=, binding_only=): the ADRs that apply, each as Public
// gives it with `because`: the applies-to items that matched (and 'named in the plan').
func Select(records []*pyjson.Map, opts SelectOpts) []*pyjson.Map {
	topics := map[string]bool{}
	for _, topic := range opts.Topics {
		topics[topic] = true
	}
	named := map[string]bool{}
	for _, name := range opts.Named {
		named[name] = true
	}
	chosen := []*pyjson.Map{}
	for _, record := range records {
		if opts.BindingOnly && !pyjson.Truthy(record.Get("binding")) {
			continue
		}
		because := []any{}
		items, _ := iterate(record.Get("applies_to"))
		for _, raw := range items {
			item, _ := raw.(string)
			kind, value, _ := strings.Cut(item, ":")
			switch {
			case item == "all":
				because = append(because, "all")
			case kind == "app" && opts.AppType != "" && value == opts.AppType:
				because = append(because, item)
			case kind == "topic" && topics[value]:
				because = append(because, item)
			case kind == "path":
				matched := []string{}
				for _, name := range opts.Files {
					if GlobMatch(value, name) {
						matched = append(matched, name)
					}
				}
				if len(matched) > 0 {
					more := ")"
					if len(matched) > 1 {
						more = fmt.Sprintf(" and %d more)", len(matched)-1)
					}
					because = append(because, item+" ("+matched[0]+more)
				}
			}
		}
		if id, ok := record.Get("id").(string); ok && named[id] {
			because = append(because, "named in the plan")
		}
		if len(because) > 0 {
			chosen = append(chosen, Public(record).Set("because", because))
		}
	}
	return chosen
}
