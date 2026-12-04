package scan

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	Version         = 1 // the "version" of every answer here
	MaxSecrets      = 50
	MaxSkipped      = 50
	MaxDependencies = 200
	MaxLine         = 20000 // characters of one line read; the rest is not scanned
	Mask            = "****"
	genericMin      = 16
	genericEntropy  = 3.2
)

// NoVulnerabilityDatabase is said wherever dependencies are shown to the security seat.
const NoVulnerabilityDatabase = "Dependencies were not checked against a vulnerability database: a model's knowledge ends at its training date. " +
	"Known-vulnerable versions it does not know of will not be caught here."

// ScanLabel marks a ticket filed from a scanner's export. Its risk is a floor: see RiskFloor.
const ScanLabel = "security-scan"

// FloorWhy says why a security-scan ticket's risk cannot go below its floor, by floor.
var FloorWhy = map[string]string{
	"Medium": "a security-scan ticket is never groomed or reviewed below Medium",
	"High":   "a security-scan ticket labelled risk-high is never groomed or reviewed below High",
}

// RiskFloor is the lowest risk a ticket with these labels may have: "High" for security-scan with risk-high, "Medium"
// for any other security-scan ticket, "" for every other ticket. The labels are the only source.
func RiskFloor(labels []string) string {
	names := map[string]bool{}
	for _, l := range labels {
		names[strings.ToLower(strings.TrimSpace(l))] = true
	}
	switch {
	case !names[ScanLabel]:
		return ""
	case names["risk-high"]:
		return "High"
	}
	return "Medium"
}

// Candidate is a possible committed secret. It never holds the value.
type Candidate struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Kind    string `json:"kind"`
	Preview string `json:"preview"`
}

// Skip is a candidate set aside, and the rule that set it aside: placeholder, lockfile, test-path, short-value or
// low-entropy.
type Skip struct {
	File      string `json:"file"`
	Line      int    `json:"line"`
	Kind      string `json:"kind"`
	SkippedBy string `json:"skipped_by"`
}

// Secrets is the secrets scan's answer, as the build and review stations record it.
type Secrets struct {
	Version      int         `json:"version"`
	Candidates   []Candidate `json:"candidates"`
	Truncated    bool        `json:"truncated"`
	Total        int         `json:"total"`
	Skipped      []Skip      `json:"skipped"`
	SkippedTotal int         `json:"skipped_total"`
}

// rule is one well-known secret shape. Go's regexp has no lookaround, so a rule's lookbehind (the character before the
// match must not be in behind) and fixed-length lookahead (the character after must not be in ahead) are checked
// around the match. Where the lookahead follows a value of fixed length but the pattern before it varies
// (aws-secret-access-key), the pattern takes the next character (or the end) and the match ends where the value does.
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

var rules = []rule{
	{kind: "private-key", re: regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`)},
	{kind: "aws-access-key-id", re: regexp.MustCompile(`(?:AKIA|ASIA|ABIA|ACCA)[0-9A-Z]{16}`), behind: upperDigits, ahead: upperDigits},
	{kind: "aws-secret-access-key", re: regexp.MustCompile(`(?i)aws_?secret_?(?:access_?)?key["']?\s*(?:[:=]|:=|=>)\s*["']?([A-Za-z0-9/+=]{40})(?:[^A-Za-z0-9/+=]|$)`),
		group: 1, endAtGroup: true},
	{kind: "github-token", re: regexp.MustCompile(`(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})`), behind: alnum + "_"},
	{kind: "slack-token", re: regexp.MustCompile(`xox[abposre]-[A-Za-z0-9-]{10,}`), behind: alnum},
	{kind: "slack-webhook", re: regexp.MustCompile(`https://hooks\.slack\.com/services/T[A-Za-z0-9_]+/B[A-Za-z0-9_]+/[A-Za-z0-9_]+`)},
	{kind: "stripe-live-key", re: regexp.MustCompile(`(?:sk|rk)_live_[A-Za-z0-9]{16,}`), behind: alnum + "_"},
	{kind: "google-api-key", re: regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`), behind: alnum + "_-", ahead: alnum + "_-"},
	{kind: "jwt", re: regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), behind: alnum + "_-"},
	{kind: "api-key", re: regexp.MustCompile(`sk-(?:proj-|ant-[a-z0-9]+-|live-|test-)?[A-Za-z0-9_-]{20,}`), behind: alnum + "_-"},
	{kind: "url-password", re: regexp.MustCompile("[A-Za-z][A-Za-z0-9+.-]{1,20}://[^\\s:/@\"'`<>]+:([^\\s@/\"'`<>]+)@[^\\s/\"'`<>]+"),
		group: 1, behind: alnum + "+.-"},
}

// secretName is a name that says it holds a secret.
const secretName = `[A-Za-z0-9_.-]*(?:secret|token|passw(?:or)?d|pwd|api[_.-]?key|apikey|credential|private[_.-]?key|access[_.-]?key|auth[_.-]?key)[A-Za-z0-9_.-]*`

var (
	// A secret's name assigned a quoted value. Go has no backreference, so the closing quote is written out for each of
	// the three quotes; the value holds no quote, so that matches exactly the same text. The value is group 2, 3 or 4.
	genericQuoted = regexp.MustCompile("(?i)[\"']?(" + secretName + ")[\"']?\\s*(?::=|=>|==?|:)\\s*(?:[rbuf]{0,2})" +
		"(?:\"([^\"'`\\s]*)\"|'([^\"'`\\s]*)'|`([^\"'`\\s]*)`)")
	// An unquoted assignment counts only in an environment or settings file.
	genericBare = regexp.MustCompile("(?i)^\\s*(?:export\\s+)?(" + secretName + ")\\s*[=:]\\s*([^\\s\"'`#]+)\\s*(?:#.*)?$")
	bareFiles   = regexp.MustCompile(`(?:^|/)\.env(?:\.[^/]*)?$|\.(?:env|properties|ini|cfg|conf|ya?ml|toml)$`)
	placeholder = regexp.MustCompile(`(?i)x{4,}|\*{3,}|\.{3}|changeme|change[_-]me|replace[_-]?me|your[_-]|example|placeholder|dummy|redacted|sample|not[_-]?a[_-]?secret|` +
		`<[^>]*>|\$\{[^}]*\}|\{\{[^}]*\}\}|%\([^)]*\)s|^\$[A-Za-z_][A-Za-z0-9_]*$|^%[A-Za-z_]+%$|^\{[A-Za-z_][A-Za-z0-9_.]*\}$|^%s$|` +
		`process\.env|os\.environ|os\.getenv|getenv\(|ENV\[|System\.getenv|secrets\.|vault:|^none$|^null$|^true$|^false$`)
	envRead  = regexp.MustCompile(`process\.env|os\.environ|os\.getenv|getenv\(|ENV\[|System\.getenv|Environment\.GetEnvironmentVariable|std::env::var`)
	lockFile = regexp.MustCompile(`(?:^|/)(?:package-lock\.json|npm-shrinkwrap\.json|yarn\.lock|pnpm-lock\.yaml|poetry\.lock|Pipfile\.lock|uv\.lock|` +
		`Cargo\.lock|Gemfile\.lock|composer\.lock|go\.sum|packages\.lock\.json|gradle\.lockfile|bun\.lockb?)$`)
	testPath = regexp.MustCompile(`(?:^|/)(?:tests?|__tests__|spec|specs|fixtures?|testdata|test_data|__fixtures__|mocks?)/` +
		`|(?:^|/)(?:test_[^/]*|[^/]*_test\.[A-Za-z0-9]+|[^/]*\.(?:test|spec)\.[A-Za-z0-9]+|conftest\.py)$`)
)

type span struct{ start, end, vstart, vend int }

// find is every match of the rule in text, left to right, with the lookaround checked by hand: a match whose
// neighbours fail is tried again one character further on, as a regexp with lookaround would.
func (r rule) find(text string) []span {
	var out []span
	for pos := 0; pos <= len(text); {
		loc := r.re.FindStringSubmatchIndex(text[pos:])
		if loc == nil {
			break
		}
		m := span{loc[0] + pos, loc[1] + pos, loc[2*r.group] + pos, loc[2*r.group+1] + pos}
		if r.endAtGroup {
			m.end = m.vend
		}
		ok := true
		if before, w := utf8.DecodeLastRuneInString(text[:m.start]); w > 0 && strings.ContainsRune(r.behind, before) {
			ok = false
		}
		if after, w := utf8.DecodeRuneInString(text[m.end:]); w > 0 && strings.ContainsRune(r.ahead, after) {
			ok = false
		}
		if ok {
			out = append(out, m)
			pos = m.end
			if m.end == m.start {
				pos++
			}
			continue
		}
		_, w := utf8.DecodeRuneInString(text[m.start:])
		pos = m.start + max(w, 1)
	}
	return out
}

// Entropy is the Shannon entropy of value in bits per character.
func Entropy(value string) float64 {
	counts := map[rune]int{}
	n := 0
	for _, c := range value {
		counts[c]++
		n++
	}
	total := 0.0
	for _, count := range counts {
		p := float64(count) / float64(n)
		total -= p * math.Log2(p)
	}
	return total
}

// Preview is at most the first four characters of a value (fewer for a short one) and the mask: never the value.
func Preview(value string) string {
	return firstRunes(value, min(4, utf8.RuneCountInString(value)/4)) + Mask
}

func firstRunes(s string, n int) string {
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

// Found is one secret found on a line: its kind and its value. The value is for masking text in this program, never
// for an answer or a record.
type Found struct{ Kind, Value string }

// InLine is the secrets found on one added line of the file at path, and the kinds set aside with the rule that set
// each aside (Found.Value then holds the rule).
func InLine(path, text string) (found, skipped []Found) {
	text = firstRunes(text, MaxLine)
	var spans []span
	for _, r := range rules {
		for _, m := range r.find(text) {
			value := text[m.vstart:m.vend]
			if r.kind != "private-key" && placeholder.MatchString(value) {
				skipped = append(skipped, Found{r.kind, "placeholder"})
				continue
			}
			found = append(found, Found{r.kind, value})
			spans = append(spans, m)
		}
	}
	type generic struct {
		value string
		start int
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
next:
	for _, g := range generics {
		for _, s := range spans {
			if s.start <= g.start && g.start < s.end {
				continue next // already found as a specific shape
			}
		}
		reason := ""
		switch {
		case lockFile.MatchString(path):
			reason = "lockfile"
		case testPath.MatchString(path):
			reason = "test-path"
		case placeholder.MatchString(g.value) || envRead.MatchString(text):
			reason = "placeholder"
		case utf8.RuneCountInString(g.value) < genericMin:
			reason = "short-value"
		case Entropy(g.value) < genericEntropy:
			reason = "low-entropy"
		}
		if reason == "" {
			found = append(found, Found{"assigned-secret", g.value})
		} else if g.value != "" {
			skipped = append(skipped, Found{"assigned-secret", reason})
		}
	}
	return found, skipped
}

// FindSecrets is the secrets scan of a diff's added lines: the candidates sorted by file, line and kind, each once, at most
// MaxSecrets of them, and the ones set aside, at most MaxSkipped.
func FindSecrets(diff string) Secrets {
	var candidates []Candidate
	var skipped []Skip
	for _, f := range ParseDiff(diff) {
		if f.Binary || f.Deleted {
			continue
		}
		for _, line := range f.Lines {
			if line.Sign != '+' {
				continue
			}
			found, aside := InLine(f.Path, line.Text)
			for _, x := range found {
				candidates = append(candidates, Candidate{f.Path, line.New, x.Kind, Preview(x.Value)})
			}
			for _, x := range aside {
				skipped = append(skipped, Skip{f.Path, line.New, x.Kind, x.Value})
			}
		}
	}
	candidates = sortedOnce(candidates, func(c Candidate) string { return c.Preview }, func(c Candidate) (string, int, string) { return c.File, c.Line, c.Kind })
	skipped = sortedOnce(skipped, func(s Skip) string { return s.SkippedBy }, func(s Skip) (string, int, string) { return s.File, s.Line, s.Kind })
	return Secrets{Version: Version, Candidates: head(candidates, MaxSecrets), Truncated: len(candidates) > MaxSecrets, Total: len(candidates),
		Skipped: head(skipped, MaxSkipped), SkippedTotal: len(skipped)}
}

func sortedOnce[T comparable](items []T, last func(T) string, key func(T) (string, int, string)) []T {
	seen := map[T]bool{}
	out := []T{}
	for _, item := range items {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		fi, li, ki := key(out[i])
		fj, lj, kj := key(out[j])
		if fi != fj {
			return fi < fj
		}
		if li != lj {
			return li < lj
		}
		if ki != kj {
			return ki < kj
		}
		return last(out[i]) < last(out[j])
	})
	return out
}

func head[T any](items []T, n int) []T {
	if len(items) > n {
		return items[:n]
	}
	return items
}

// InText is the kinds of secret a piece of free text (a reason, a finding) would carry, sorted, each once. The build
// and review stations refuse such text.
func InText(text string) []string {
	ls := lines(text)
	if len(ls) == 0 {
		ls = []string{""}
	}
	kinds := map[string]bool{}
	for _, line := range ls {
		found, _ := InLine("", line)
		for _, f := range found {
			kinds[f.Kind] = true
		}
	}
	out := []string{}
	for k := range kinds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// MaskText replaces every secret InLine finds in text with "<redacted>".
func MaskText(text string) string {
	seen := map[string]bool{}
	for _, line := range lines(text) {
		if seen[line] {
			continue
		}
		seen[line] = true
		found, _ := InLine("", line)
		for _, f := range found {
			if f.Value != "" {
				text = strings.ReplaceAll(text, f.Value, "<redacted>")
			}
		}
	}
	return text
}
