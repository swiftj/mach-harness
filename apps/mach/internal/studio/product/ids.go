package product

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"mach/internal/issues/rules"
	"mach/internal/work"
)

// The forms of a product memory's IDs and fields. 0.38.1: product.py.
var (
	ProjectRE = regexp.MustCompile(`^[a-z][a-z0-9-]{1,63}$`)
	EpicRE    = regexp.MustCompile(`^EPIC-[0-9]{3,}$`)
	SliceRE   = regexp.MustCompile(`^SLICE-[0-9]{3,}$`)
	HexRE     = regexp.MustCompile(`^[a-f0-9]{64}$`)
	// SpecNameRE is a spec's file name, the intent station's own rule; group 1 is its slice ID.
	SpecNameRE      = regexp.MustCompile(`^(SLICE-[0-9]{3,})-[a-z0-9]+(?:-[a-z0-9]+)*\.md$`)
	ShippedRuleRE   = regexp.MustCompile(`^SLICE-[0-9]{3,}/(?:(?:INV|FR)-[0-9]{2,}|R[0-9]+)$`)
	SmallRuleRE     = regexp.MustCompile(`^[a-z]+(?:-[a-z]+)*$`)
	IdeaRE          = regexp.MustCompile(`^IDEA-[0-9]{3,}$`)
	OutcomeRE       = regexp.MustCompile(`^O-[1-9][0-9]{0,3}$`)
	ScenarioRE      = regexp.MustCompile(`^AC-[0-9]{2,}$`)
	JiraRE          = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,31}-[1-9][0-9]{0,8}$`)
	RepositoryRE    = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}$`)
	PRDRE           = regexp.MustCompile(`^PRD-[0-9]{2,}$`)
	DesignRE        = regexp.MustCompile(`^DES-[0-9]{2,}$`)
	MapSliceRE      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,31}$`)
	PrincipleRE     = regexp.MustCompile(`^PP-[0-9]{2,}$`)
	NeedRE          = regexp.MustCompile(`^TN-[0-9]{2,}$`)
	nonAlnumRE      = regexp.MustCompile(`[^a-z0-9]+`)
	SmallChanges    = []string{"fix", "adjustment"}
	ProjectStatuses = []string{"draft", "active", "archived"}
	EpicStatuses    = []string{EpicOpen, EpicDeferred}
	SliceStatuses   = []string{Draft, Interviewing, ReadyForApproval, Approved, Superseded}
	// NeedKinds are the six kinds of technical need, in the order they are asked about.
	NeedKinds = rules.NeedKinds
)

// ProjectIDFrom is the project's ID, made from the product's name and always one ProjectRE accepts: the name's letters
// and digits in lower case, joined by hyphens. A name that starts with a digit, is one character long or has no
// letters or digits gets "project" in front, and a long one is cut. A person never types it.
func ProjectIDFrom(name string) string {
	var b strings.Builder
	for _, r := range name {
		for _, f := range foldASCII(r) {
			b.WriteRune(unicode.ToLower(f))
		}
	}
	text := strings.Trim(nonAlnumRE.ReplaceAllString(b.String(), "-"), "-")
	if len(text) < 2 || !(text[0] >= 'a' && text[0] <= 'z') {
		text = strings.TrimRight("project-"+text, "-")
	}
	if len(text) > 64 {
		text = text[:64]
	}
	text = strings.TrimRight(text, "-")
	if ProjectRE.MatchString(text) {
		return text
	}
	return "project"
}

// taken is the numbers of a kind other parts hold.
func (m *Memory) taken(prefix string) []int {
	if m.Taken == nil {
		return nil
	}
	return m.Taken(prefix)
}

// NextSliceID is the next free slice ID: past every slice number the project has taken or reserved (every spec, ticket,
// draft and work order, and an unfinished import's numbers, work.SliceIDs), and every number Taken holds.
func (m *Memory) NextSliceID() string {
	used, reserved := work.SliceIDs(m.Project)
	highest := 0
	for n := range used {
		highest = max(highest, n)
	}
	for n := range reserved {
		highest = max(highest, n)
	}
	for _, n := range m.taken("SLICE") {
		highest = max(highest, n)
	}
	return fmt.Sprintf("SLICE-%03d", highest+1)
}

// NextEpicID is the next free epic ID: past every epic in the draft and in the project's own product folder, and every
// number Taken holds.
func (m *Memory) NextEpicID() string {
	highest := 0
	for _, folder := range []string{filepath.Join(m.Project, "product", "epics"), m.Product("epics")} {
		for _, id := range idsIn(folder, epicFileRE) {
			highest = max(highest, idNumber(id))
		}
	}
	for _, n := range m.taken("EPIC") {
		highest = max(highest, n)
	}
	return fmt.Sprintf("EPIC-%03d", highest+1)
}

// NextNumber is the next free number of a two-digit kind ("PP", "TN"), past the IDs given (the draft's, the published
// ones, the ones GitHub held at the last refresh) and every number Taken holds. Never one used before.
func (m *Memory) NextNumber(prefix string, used []string) string {
	highest := 0
	for _, id := range used {
		if p, digits, ok := strings.Cut(id, "-"); ok && p == prefix {
			if n, err := strconv.Atoi(digits); err == nil {
				highest = max(highest, n)
			}
		}
	}
	for _, n := range m.taken(prefix) {
		highest = max(highest, n)
	}
	return fmt.Sprintf("%s-%02d", prefix, highest+1)
}

// NextDocumentID is the next ID of an imported document's folder (product/prds/PRD-NN, product/designs/DES-NN).
func (m *Memory) NextDocumentID(prefix, folder string) string {
	var used []string
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		used = append(used, e.Name())
	}
	return m.NextNumber(prefix, used)
}

// SliceIDs is the slice numbers taken and reserved, for a new slice's interview: the next six free IDs and the IDs
// earlier specs reserved for a deferred feature that no spec has taken yet.
type SliceIDs struct {
	Next     []string        `json:"next"`
	Reserved []ReservedSlice `json:"reserved_without_spec"`
}

// ReservedSlice is an ID an earlier spec deferred a feature to.
type ReservedSlice struct {
	ID         string `json:"id"`
	Feature    string `json:"feature"`
	ReservedBy string `json:"reserved_by"`
}

// ReservedIDs is the IDs a new slice may take or defer to. 0.38.1: studio.py reserved_ids.
func (m *Memory) ReservedIDs() SliceIDs {
	used, reserved := work.SliceIDs(m.Project)
	highest := 0
	for n := range used {
		highest = max(highest, n)
	}
	var numbers []int
	for n := range reserved {
		highest = max(highest, n)
		numbers = append(numbers, n)
	}
	out := SliceIDs{Reserved: []ReservedSlice{}}
	for i := 1; i <= 6; i++ {
		out.Next = append(out.Next, fmt.Sprintf("SLICE-%03d", highest+i))
	}
	sortInts(numbers)
	for _, n := range numbers {
		if _, ok := used[n]; ok {
			continue
		}
		for _, entry := range reserved[n] {
			out.Reserved = append(out.Reserved, ReservedSlice{ID: fmt.Sprintf("SLICE-%03d", n), Feature: entry.Feature, ReservedBy: entry.ReservedBy})
		}
	}
	return out
}

func sortInts(list []int) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j] < list[j-1]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// foldASCII is a character as 0.38.1 kept it for an ID (Unicode NFKD, then ASCII only): a plain letter or digit as it
// is, an accented Latin letter as its base letter, a ligature as its letters, anything else nothing. The standard
// library has no Unicode normalization, so the Latin letters a product name holds are folded from this table.
func foldASCII(r rune) []rune {
	if r < 128 {
		return []rune{r}
	}
	if s, ok := latinFold[r]; ok {
		return []rune(s)
	}
	return nil
}

var latinFold = func() map[rune]string {
	groups := map[string]string{
		"A": "ÀÁÂÃÄÅĀĂĄǍȀȂȦ", "a": "àáâãäåāăąǎȁȃȧª", "C": "ÇĆĈĊČ", "c": "çćĉċč", "D": "ĎḌ", "d": "ďḍ",
		"E": "ÈÉÊËĒĔĖĘĚȄȆȨ", "e": "èéêëēĕėęěȅȇȩ", "G": "ĜĞĠĢǦ", "g": "ĝğġģǧ", "H": "ĤȞ", "h": "ĥȟ",
		"I": "ÌÍÎÏĨĪĬĮİǏȈȊ", "i": "ìíîïĩīĭįǐȉȋ", "J": "Ĵ", "j": "ĵǰ", "K": "ĶǨ", "k": "ķǩ", "L": "ĹĻĽ", "l": "ĺļľ",
		"N": "ÑŃŅŇǸ", "n": "ñńņňǹ", "O": "ÒÓÔÕÖŌŎŐƠǑȌȎȮ", "o": "òóôõöōŏőơǒȍȏȯº", "R": "ŔŖŘȐȒ", "r": "ŕŗřȑȓ",
		"S": "ŚŜŞŠȘ", "s": "śŝşšș", "T": "ŢŤȚ", "t": "ţťț", "U": "ÙÚÛÜŨŪŬŮŰŲƯǓǕǗǙǛȔȖ", "u": "ùúûüũūŭůűųưǔǖǘǚǜȕȗ",
		"W": "Ŵ", "w": "ŵ", "Y": "ÝŶŸȲ", "y": "ýÿŷȳ", "Z": "ŹŻŽ", "z": "źżž",
		"0": "⁰₀０", "1": "¹₁１", "2": "²₂２", "3": "³₃３", "4": "⁴₄４", "5": "⁵₅５", "6": "⁶₆６", "7": "⁷₇７", "8": "⁸₈８", "9": "⁹₉９",
	}
	out := map[rune]string{'ﬀ': "ff", 'ﬁ': "fi", 'ﬂ': "fl", 'ﬃ': "ffi", 'ﬄ': "ffl", 'Ĳ': "IJ", 'ĳ': "ij", 'Ŀ': "L", 'ŀ': "l", 'ŉ': "n"}
	for base, letters := range groups {
		for _, r := range letters {
			out[r] = base
		}
	}
	for r := 'Ａ'; r <= 'Ｚ'; r++ {
		out[r] = string('A' + (r - 'Ａ'))
	}
	for r := 'ａ'; r <= 'ｚ'; r++ {
		out[r] = string('a' + (r - 'ａ'))
	}
	return out
}()
