package record

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/internal/issues/rules"
)

// Limits on what is taken from the ticket's folder.
const (
	IntentLimit = 4000
	DetailLimit = 600
	TitleLimit  = 200
	ReasonLimit = 600
	NoteLimit   = 300
	TaskLimit   = 300
	LineLimit   = 120
	MaxTasks    = 200
	MaxChecks   = 300
	MaxFiles    = 300
	MaxFindings = 100
	MaxItems    = 100
)

// Break is a zero-width space: put after an issue marker or an @, it leaves text readable and links nothing.
const Break = "​"

const mask = "[masked]"

var (
	shaRE    = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
	sha256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// referenceRE is an issue or pull request reference GitHub would link (#12, owner/name#12, GH-12, .../issues/12).
	referenceRE = regexp.MustCompile(`(?i)(#|\bGH-|/issues/|/pull/|/discussions/)([0-9])`)
	mentionRE   = regexp.MustCompile(`@([A-Za-z0-9_])`)
	tagRE       = regexp.MustCompile(`<([A-Za-z!/?])`)
)

// IsCommit reports whether s is a full commit ID.
func IsCommit(s string) bool { return shaRE.MatchString(s) }

// IsSHA256 reports whether s is a SHA-256 in hex.
func IsSHA256(s string) bool { return sha256RE.MatchString(s) }

// Unlink breaks every issue reference and mention in text, so nothing taken from a ticket can notify anyone or close,
// or cross-reference, an issue.
func Unlink(text string) string {
	text = referenceRE.ReplaceAllString(text, "${1}"+Break+"${2}")
	return mentionRE.ReplaceAllString(text, "@"+Break+"${1}")
}

// Inert is Unlink that also makes HTML and Markdown links plain text: every "<" that could open a tag is written
// "&lt;", which also keeps free text from ever making the facts' marker line.
func Inert(text string) string {
	text = tagRE.ReplaceAllString(text, "&lt;${1}")
	text = strings.ReplaceAll(text, "](", "]"+Break+"(")
	return Unlink(text)
}

// text quotes free text from the ticket's folder: redacted and bounded by the ticket station's rules, then inert.
type text struct{}

// one is a value on one line; empty (default "(not recorded)") when there is nothing.
func (text) one(v any, limit int, empty ...string) string {
	none := "(not recorded)"
	if len(empty) > 0 {
		none = empty[0]
	}
	s := words(v)
	if strings.TrimSpace(s) == "" {
		return none
	}
	out, cut := rules.BoundText(s, limit, true)
	out = strings.ReplaceAll(Inert(out), "`", "'")
	if cut {
		out += " (cut)"
	}
	return out
}

// block is several lines, quoted, with a plain note when cut.
func (text) block(v any, limit int) []string {
	s, ok := v.(string)
	if vv, isV := v.(V); isV {
		s, ok = vv.Str()
	}
	if !ok || strings.TrimSpace(s) == "" {
		return []string{"> (not recorded)"}
	}
	out, cut := rules.BoundText(s, limit, false)
	var lines []string
	for _, line := range strings.Split(strings.Trim(out, "\n"), "\n") {
		lines = append(lines, strings.TrimRight("> "+Inert(line), " \t"))
	}
	if cut {
		lines = append(lines, ">", fmt.Sprintf("> (Cut at %d characters; %s.)", limit, keptText))
	}
	return lines
}

// words is any value as text: a V or a string as it is, anything else as V would say it.
func words(v any) string {
	switch x := v.(type) {
	case V:
		return x.Text()
	case string:
		return x
	case nil:
		return ""
	case int:
		return strconv.Itoa(x)
	}
	return Of(v).Text()
}

// sha is a commit or digest in backquotes, or "(not recorded)".
func sha(v any) string {
	s := ""
	switch x := v.(type) {
	case V:
		s = x.S()
	case string:
		s = x
	}
	if shaRE.MatchString(s) {
		return "`" + s + "`"
	}
	return "(not recorded)"
}

// natural orders IDs the way a person reads them: AC-2 before AC-10.
func natural(a, b string) bool {
	pa, pb := naturalParts(a), naturalParts(b)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, y := pa[i], pb[i]
		nx, ex := strconv.Atoi(x)
		ny, ey := strconv.Atoi(y)
		switch {
		case ex == nil && ey == nil:
			if nx != ny {
				return nx < ny
			}
		case x != y:
			return x < y
		}
	}
	return len(pa) < len(pb)
}

var digitsRE = regexp.MustCompile(`[0-9]+`)

func naturalParts(s string) []string {
	var parts []string
	last := 0
	for _, loc := range digitsRE.FindAllStringIndex(s, -1) {
		parts = append(parts, s[last:loc[0]], s[loc[0]:loc[1]])
		last = loc[1]
	}
	return append(parts, s[last:])
}

func sortNatural(items []string) []string {
	out := append([]string(nil), items...)
	sort.SliceStable(out, func(i, j int) bool { return natural(out[i], out[j]) })
	return out
}

// numbered is the folders prefix-N and prefix-N.M (a repeat round) under dir, in numeric order; no symbolic links.
func numbered(dir, prefix string) []string {
	re := regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `-(\d+)(?:\.(\d+))?$`)
	entries, _ := os.ReadDir(dir)
	type found struct {
		a, b int
		path string
	}
	var all []found
	for _, e := range entries {
		m := re.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[2])
		all = append(all, found{a, b, filepath.Join(dir, e.Name())})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].a != all[j].a {
			return all[i].a < all[j].a
		}
		return all[i].b < all[j].b
	})
	out := make([]string, len(all))
	for i, f := range all {
		out[i] = f.path
	}
	return out
}

// capped is lines with a line saying how many more there were.
func capped(lines []string, items, limit int, what string) []string {
	if items > limit {
		lines = append(lines, fmt.Sprintf("- %d more %s not listed here; the ticket's archive holds every one when one is kept.", items-limit, what))
	}
	return lines
}

func first[T any](items []T, n int) []T {
	if len(items) > n {
		return items[:n]
	}
	return items
}

func readText(path string) any {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.ToValidUTF8(string(data), "�")
}
