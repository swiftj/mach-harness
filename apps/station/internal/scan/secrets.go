package scan

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

const (
	Version        = 1
	MaxSecrets     = 50
	MaxSkipped     = 50
	MaxLine        = 20000
	Mask           = "****"
	GenericMin     = 16
	GenericEntropy = 3.2
)

// rule is one of SECRET_RULES. Go's regexp has no lookaround, so a rule's lookbehind (the character before the match
// must not be one of `behind`) and, for a fixed-length pattern, its lookahead (`ahead`) are checked by hand around
// the Go match, retrying one character further on as Python's search does. Where the lookahead follows a variable
// part (aws-secret-access-key), the Go pattern consumes the next character (or the end) instead, and the match is
// taken to end where the value group ends (endAtGroup), as Python's does.
type rule struct {
	kind       string
	re         *regexp.Regexp
	group      int // the group holding the value; 0 is the whole match
	behind     string
	ahead      string
	endAtGroup bool
}

const (
	upperDigits = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	alnum       = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
)

// secretRules is SECRET_RULES, in its order. Each comment is the Python pattern.
var secretRules = []rule{
	// -----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----
	{kind: "private-key", re: regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`)},
	// (?<![A-Z0-9])(?:AKIA|ASIA|ABIA|ACCA)[0-9A-Z]{16}(?![A-Z0-9])
	{kind: "aws-access-key-id", re: regexp.MustCompile(`(?:AKIA|ASIA|ABIA|ACCA)[0-9A-Z]{16}`), behind: upperDigits, ahead: upperDigits},
	// (?i)aws_?secret_?(?:access_?)?key["']?\s*(?:[:=]|:=|=>)\s*["']?([A-Za-z0-9/+=]{40})(?![A-Za-z0-9/+=])
	{kind: "aws-secret-access-key", re: regexp.MustCompile(pyRe(`aws_?secret_?(?:access_?)?key["']?\s*(?:[:=]|:=|=>)\s*["']?([A-Za-z0-9/+=]{40})(?:[^A-Za-z0-9/+=]|$)`, true)),
		group: 1, endAtGroup: true},
	// (?<![A-Za-z0-9_])(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})
	{kind: "github-token", re: regexp.MustCompile(`(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})`), behind: alnum + "_"},
	// (?<![A-Za-z0-9])xox[abposre]-[A-Za-z0-9-]{10,}
	{kind: "slack-token", re: regexp.MustCompile(`xox[abposre]-[A-Za-z0-9-]{10,}`), behind: alnum},
	{kind: "slack-webhook", re: regexp.MustCompile(`https://hooks\.slack\.com/services/T[A-Za-z0-9_]+/B[A-Za-z0-9_]+/[A-Za-z0-9_]+`)},
	// (?<![A-Za-z0-9_])(?:sk|rk)_live_[A-Za-z0-9]{16,}
	{kind: "stripe-live-key", re: regexp.MustCompile(`(?:sk|rk)_live_[A-Za-z0-9]{16,}`), behind: alnum + "_"},
	// (?<![A-Za-z0-9_-])AIza[0-9A-Za-z_-]{35}(?![0-9A-Za-z_-])
	{kind: "google-api-key", re: regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`), behind: alnum + "_-", ahead: alnum + "_-"},
	// (?<![A-Za-z0-9_-])eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}
	{kind: "jwt", re: regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), behind: alnum + "_-"},
	// (?<![A-Za-z0-9_-])sk-(?:proj-|ant-[a-z0-9]+-|live-|test-)?[A-Za-z0-9_-]{20,}
	{kind: "api-key", re: regexp.MustCompile(`sk-(?:proj-|ant-[a-z0-9]+-|live-|test-)?[A-Za-z0-9_-]{20,}`), behind: alnum + "_-"},
	// (?<![A-Za-z0-9+.-])[A-Za-z][A-Za-z0-9+.-]{1,20}://[^\s:/@"'`<>]+:([^\s@/"'`<>]+)@[^\s/"'`<>]+
	{kind: "url-password", re: regexp.MustCompile(pyRe(`[A-Za-z][A-Za-z0-9+.-]{1,20}://[^\s:/@"'`+"`"+`<>]+:([^\s@/"'`+"`"+`<>]+)@[^\s/"'`+"`"+`<>]+`, false)),
		group: 1, behind: alnum + "+.-"},
}

// SecretName is SECRET_NAME.
const SecretName = `[A-Za-z0-9_.-]*(?:secret|token|passw(?:or)?d|pwd|api[_.-]?key|apikey|credential|private[_.-]?key|access[_.-]?key|auth[_.-]?key)[A-Za-z0-9_.-]*`

var (
	// (?i)["']?(SECRET_NAME)["']?\s*(?::=|=>|==?|:)\s*(?:[rbuf]{0,2})(["'`])([^"'`\s]*)\2
	// Go has no backreference: the quote, the value and the same quote again are written out for each of the three
	// quotes. The value excludes every quote, so this matches exactly what \2 does. The value is group 2, 3 or 4.
	genericQuoted = regexp.MustCompile(pyRe(`["']?(`+SecretName+`)["']?\s*(?::=|=>|==?|:)\s*(?:[rbuf]{0,2})`+
		`(?:"([^"'`+"`"+`\s]*)"|'([^"'`+"`"+`\s]*)'|`+"`"+`([^"'`+"`"+`\s]*)`+"`"+`)`, true))
	genericBare = regexp.MustCompile(pyRe(`^\s*(?:export\s+)?(`+SecretName+`)\s*[=:]\s*([^\s"'`+"`"+`#]+)\s*(?:#.*)?$`, true))
	bareFiles   = regexp.MustCompile(`(?:^|/)\.env(?:\.[^/]*)?$|\.(?:env|properties|ini|cfg|conf|ya?ml|toml)$`)
	placeholder = regexp.MustCompile(pyRe(
		`x{4,}|\*{3,}|\.{3}|changeme|change[_-]me|replace[_-]?me|your[_-]|example|placeholder|dummy|redacted|sample|not[_-]?a[_-]?secret|`+
			`<[^>]*>|\$\{[^}]*\}|\{\{[^}]*\}\}|%\([^)]*\)s|^\$[A-Za-z_][A-Za-z0-9_]*$|^%[A-Za-z_]+%$|^\{[A-Za-z_][A-Za-z0-9_.]*\}$|^%s$|`+
			`process\.env|os\.environ|os\.getenv|getenv\(|ENV\[|System\.getenv|secrets\.|vault:|^none$|^null$|^true$|^false$`, true))
	envRead  = regexp.MustCompile(`process\.env|os\.environ|os\.getenv|getenv\(|ENV\[|System\.getenv|Environment\.GetEnvironmentVariable|std::env::var`)
	lockFile = regexp.MustCompile(`(?:^|/)(?:package-lock\.json|npm-shrinkwrap\.json|yarn\.lock|pnpm-lock\.yaml|poetry\.lock|Pipfile\.lock|uv\.lock|` +
		`Cargo\.lock|Gemfile\.lock|composer\.lock|go\.sum|packages\.lock\.json|gradle\.lockfile|bun\.lockb?)$`)
	testPath = regexp.MustCompile(`(?:^|/)(?:tests?|__tests__|spec|specs|fixtures?|testdata|test_data|__fixtures__|mocks?)/` +
		`|(?:^|/)(?:test_[^/]*|[^/]*_test\.[A-Za-z0-9]+|[^/]*\.(?:test|spec)\.[A-Za-z0-9]+|conftest\.py)$`)
)

// match is one match of a rule: its span and the value's span, in bytes of the text.
type match struct{ start, end, vstart, vend int }

func runeBefore(s string, i int) (rune, bool) {
	if i == 0 {
		return 0, false
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return r, true
}

func runeAt(s string, i int) (rune, int) {
	if i >= len(s) {
		return 0, 0
	}
	return utf8.DecodeRuneInString(s[i:])
}

// finditer is pattern.finditer(text) for one rule.
func (r rule) finditer(text string) []match {
	var out []match
	for pos := 0; pos <= len(text); {
		loc := r.re.FindStringSubmatchIndex(text[pos:])
		if loc == nil {
			break
		}
		for i := range loc {
			if loc[i] >= 0 {
				loc[i] += pos
			}
		}
		m := match{start: loc[0], end: loc[1], vstart: loc[2*r.group], vend: loc[2*r.group+1]}
		if r.endAtGroup {
			m.end = m.vend
		}
		ok := true
		if c, has := runeBefore(text, m.start); has && r.behind != "" && strings.ContainsRune(r.behind, c) {
			ok = false
		}
		if c, w := runeAt(text, m.end); w > 0 && r.ahead != "" && strings.ContainsRune(r.ahead, c) {
			ok = false
		}
		if ok {
			out = append(out, m)
			pos = m.end
			if m.end == m.start {
				_, w := runeAt(text, m.end)
				pos += max(w, 1)
			}
			continue
		}
		_, w := runeAt(text, m.start)
		pos = m.start + max(w, 1)
	}
	return out
}

// Entropy is entropy(): Shannon entropy in bits per character, summed as Python's sum() sums floats (Neumaier).
func Entropy(value string) float64 {
	if value == "" {
		return 0.0
	}
	counts := map[rune]int{}
	var order []rune
	n := 0
	for _, c := range value {
		if counts[c] == 0 {
			order = append(order, c)
		}
		counts[c]++
		n++
	}
	var total, comp float64
	for i, c := range order {
		p := float64(counts[c]) / float64(n)
		x := float64(p * log2(p)) // rounded as Python rounds it: never fused into the add below
		if i == 0 {
			total = x // 0 + the first float
			continue
		}
		t := total + x
		if math.Abs(total) >= math.Abs(x) {
			comp += (total - t) + x
		} else {
			comp += (x - t) + total
		}
		total = t
	}
	if comp != 0 && !math.IsInf(comp, 0) && !math.IsNaN(comp) {
		total += comp
	}
	return -total
}

// Preview is preview(): at most the first four characters, and fewer for a short value, then a fixed mask.
func Preview(value string) string {
	return firstRunes(value, min(4, utf8.RuneCountInString(value)/4)) + Mask
}

func isPlaceholder(value, line string) bool {
	return placeholder.MatchString(value) || envRead.MatchString(line)
}

// Found is one (kind, value) or (kind, rule that skipped it) of SecretsInLine.
type Found struct{ Kind, Value string }

// SecretsInLine is secrets_in_line(): (kind, value) found on one added line, and (kind, rule that skipped it) for each
// candidate set aside.
func SecretsInLine(path, text string) ([]Found, []Found) {
	text = firstRunes(text, MaxLine)
	var found, skipped []Found
	var spans [][2]int
	for _, r := range secretRules {
		for _, m := range r.finditer(text) {
			value := text[m.vstart:m.vend]
			if r.kind != "private-key" && placeholder.MatchString(value) {
				skipped = append(skipped, Found{r.kind, "placeholder"})
				continue
			}
			found = append(found, Found{r.kind, value})
			spans = append(spans, [2]int{m.start, m.end})
		}
	}
	type generic struct {
		value  string
		vstart int
	}
	var generics []generic
	for _, loc := range genericQuoted.FindAllStringSubmatchIndex(text, -1) {
		for g := 2; g <= 4; g++ {
			if loc[2*g] >= 0 {
				generics = append(generics, generic{text[loc[2*g]:loc[2*g+1]], loc[2*g]})
				break
			}
		}
	}
	if bareFiles.MatchString(path) {
		if loc := genericBare.FindStringSubmatchIndex(text); loc != nil {
			generics = append(generics, generic{text[loc[4]:loc[5]], loc[4]})
		}
	}
	for _, g := range generics {
		inside := false
		for _, span := range spans {
			if span[0] <= g.vstart && g.vstart < span[1] {
				inside = true
			}
		}
		if inside {
			continue // already a specific shape
		}
		reason := ""
		switch {
		case lockFile.MatchString(path):
			reason = "lockfile"
		case testPath.MatchString(path):
			reason = "test-path"
		case isPlaceholder(g.value, text):
			reason = "placeholder"
		case utf8.RuneCountInString(g.value) < GenericMin:
			reason = "short-value"
		case Entropy(g.value) < GenericEntropy:
			reason = "low-entropy"
		}
		if reason != "" {
			if g.value != "" {
				skipped = append(skipped, Found{"assigned-secret", reason})
			}
			continue
		}
		found = append(found, Found{"assigned-secret", g.value})
	}
	return found, skipped
}

type entry struct {
	file       string
	line       int
	kind, last string // preview, or skipped_by
}

// sortedUnique is sorted({key: entry}.values(), key=order): the key holds every field, so this is each entry once.
func sortedUnique(items []entry) []entry {
	seen := map[entry]bool{}
	var out []entry
	for _, item := range items {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.file != b.file {
			return a.file < b.file
		}
		if a.line != b.line {
			return a.line < b.line
		}
		if a.kind != b.kind {
			return a.kind < b.kind
		}
		return a.last < b.last
	})
	return out
}

// Secrets is secrets(): candidates for a committed secret on the diff's added lines, sorted by file, line and kind.
// The answer is the same dict as Python's: version, candidates, truncated, total, skipped, skipped_total.
func Secrets(diff string) *pyjson.Map {
	var candidates, skipped []entry
	for _, item := range ParseDiff(diff) {
		if item.Binary || item.Deleted {
			continue
		}
		for _, line := range item.Lines {
			if line.Sign != "+" {
				continue
			}
			found, setAside := SecretsInLine(item.Path, line.Text)
			for _, f := range found {
				candidates = append(candidates, entry{item.Path, line.New, f.Kind, Preview(f.Value)})
			}
			for _, f := range setAside {
				skipped = append(skipped, entry{item.Path, line.New, f.Kind, f.Value})
			}
		}
	}
	candidates, skipped = sortedUnique(candidates), sortedUnique(skipped)
	listOf := func(items []entry, limit int, last string) []any {
		out := []any{}
		for i, item := range items {
			if i == limit {
				break
			}
			out = append(out, pyjson.M("file", item.file, "line", item.line, "kind", item.kind, last, item.last))
		}
		return out
	}
	return pyjson.M("version", Version, "candidates", listOf(candidates, MaxSecrets, "preview"), "truncated", len(candidates) > MaxSecrets,
		"total", len(candidates), "skipped", listOf(skipped, MaxSkipped, "skipped_by"), "skipped_total", len(skipped))
}

// SecretsInText is secrets_in_text(): the kinds of secret a piece of free text (a reason, a finding) would carry.
func SecretsInText(text string) []string {
	lines := splitlines(text)
	if len(lines) == 0 {
		lines = []string{""}
	}
	kinds := map[string]bool{}
	for _, line := range lines {
		found, _ := SecretsInLine("", line)
		for _, f := range found {
			kinds[f.Kind] = true
		}
	}
	out := []string{}
	for kind := range kinds {
		out = append(out, kind)
	}
	sort.Strings(out)
	return out
}
