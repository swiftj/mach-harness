package build

// build.py's module constants and patterns (its first 180 lines). Python's re works on Unicode where Go's regexp is ASCII:
// \s, \d and \w are spelled out with pyjson's classes (S, D, W below), a `$` that Python lets match before a final
// newline is written `\n?\z`, and the patterns Go cannot express (a look-behind, a Unicode \b) are functions.

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

const (
	S = `[` + pyjson.SpaceClass + `]` // Python's \s
	D = pyjson.DigitClass             // Python's \d
	W = `[` + pyjson.WordClass + `]`  // Python's \w
)

// TicketIDRe is TICKET_ID_RE, used with .match: Python's `$` also matches before a final newline.
var TicketIDRe = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*\n?\z`)

// TaskRe is TASK_RE (.match on one line): the groups are the box, the ID, the kind and the rest.
var TaskRe = regexp.MustCompile(`\A` + S + `*[-*+]` + S + `+\[([ xX])\]` + S + `+((?:R` + D + `+-)?T` + D + `+)` + S +
	`+\[(test|impl|contract|refactor|docs)\]` + S + `+(.*)\n?\z`)

// IDFindAll is ID_RE.findall(text), r"\b(?:FR|INV|AC)-\d{2,}\b": Go has no Unicode \b, so the boundaries are checked by
// hand. A candidate whose closing \b fails cannot be shortened into a match (a digit would follow), so the longest run
// of digits is the only one tried.
func IDFindAll(text string) []string {
	out := []string{}
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		if i > 0 && pyjson.IsWord(runes[i-1]) {
			continue
		}
		var prefix string
		for _, p := range []string{"FR", "INV", "AC"} {
			if strings.HasPrefix(string(runes[i:min(len(runes), i+len(p))]), p) {
				prefix = p
				break
			}
		}
		if prefix == "" {
			continue
		}
		j := i + len(prefix)
		if j >= len(runes) || runes[j] != '-' {
			continue
		}
		j++
		start := j
		for j < len(runes) && isDigit(runes[j]) {
			j++
		}
		if j-start < 2 || (j < len(runes) && pyjson.IsWord(runes[j])) {
			continue
		}
		out = append(out, string(runes[i:j]))
		i = j - 1
	}
	return out
}

// isDigit is Python's \d for one character: a decimal digit of any script.
func isDigit(r rune) bool { return unicode.Is(unicode.Nd, r) }

// SuiteLog is SUITE_LOG: in the cell folder, the finish's whole-suite run, which the verify station may reuse.
const SuiteLog = "build-suite.log"

// PathRe is PATH_RE: a backticked path, no whitespace, parentheses or angle brackets inside.
var PathRe = regexp.MustCompile("`([^`" + pyjson.SpaceClass + "()<>]+)`")

// FilesSeparator is FILES_SEPARATOR: a task's files follow an em dash, in backticks, before its ID list.
const FilesSeparator = " — "

// PathTokenRe is PATH_TOKEN_RE (.match).
var PathTokenRe = regexp.MustCompile(`\A[` + pyjson.WordClass + `.+\-\[\]]+(?:/[` + pyjson.WordClass + `.+\-\[\]]+)*\n?\z`)

// Kinds is KINDS.
var Kinds = []string{"test", "impl", "contract", "refactor", "docs"}

// CommitPrefix is COMMIT_PREFIX; StepFor is STEP_FOR.
var (
	CommitPrefix = map[string]string{"test": "test", "impl": "feat", "contract": "chore", "refactor": "refactor", "docs": "docs"}
	StepFor      = map[string]string{"test": "red", "impl": "green", "contract": "done", "refactor": "done", "docs": "done"}
)

const HardeningLabel = "repo-hardening"

// SetByVia is SET_BY_VIA: set-commands --by, where the person who named the command decided (--via).
var SetByVia = map[string]string{"terminal": "an agent, on the person's instruction in conversation", "floor": "a person, in the Factory Floor"}

// OverriddenGate is OVERRIDDEN_GATE: the gate each recorded override passes, for the lifecycle log.
var OverriddenGate = map[string]string{"test-amended": "frozen-tests", "files-outside-plan": "scope", "test-passed-first-run": "red-before-green",
	"red-not-attributed": "red-attribution", "test-written-early": "red-before-green", "no-baseline": "baseline",
	"impl-already-done": "changed-no-files", "not-a-secret": "secrets"}

// UIFileRe is UI_FILE_RE (.search); InlineStyleRe is INLINE_STYLE_RE (.search).
var (
	UIFileRe      = regexp.MustCompile(`\.(tsx|jsx|vue|svelte|html|astro)\n?\z`)
	InlineStyleRe = regexp.MustCompile(`style` + S + `*=` + S + `*("|'|\{\{)`)
)

// hexCandidate is HEX_COLOR_RE without its look-behind and its \b, which HexColorSearch checks by hand.
var hexCandidate = regexp.MustCompile(`#(?:[0-9a-fA-F]{8}|[0-9a-fA-F]{6}|[0-9a-fA-F]{3})`)

// HexColorSearch is bool(HEX_COLOR_RE.search(line)), r"(?<![\w&])#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})\b": a
// '#' not after a word character or '&', then 3, 6 or 8 hex digits ending at a word boundary. Python tries 3 first and
// backtracks to 6 and 8; since a hex digit is a word character, only a run that ends exactly at 3, 6 or 8 digits matches,
// so trying each length is the same.
func HexColorSearch(line string) bool {
	for i := 0; i < len(line); i++ {
		if line[i] != '#' {
			continue
		}
		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(line[:i])
			if prev == '&' || pyjson.IsWord(prev) {
				continue
			}
		}
		for _, n := range []int{3, 6, 8} {
			end := i + 1 + n
			if end > len(line) || !isHex(line[i+1:end]) {
				continue
			}
			if end < len(line) {
				next, _ := utf8.DecodeRuneInString(line[end:])
				if pyjson.IsWord(next) {
					continue
				}
			}
			return true
		}
	}
	return false
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

const ExcludeLine = ".factory/worktrees/"

// The defaults when the project's settings name none. cell.py's DEFAULT_MAX_LANES is the same number.
const (
	DefaultMaxLanes     = 3
	DefaultMaxParallel  = 4
	DefaultClaimMinutes = 90
	DefaultBuildModel   = "opus"
)

// HolderRe is HOLDER_RE (.match).
var HolderRe = regexp.MustCompile(`\A[A-Za-z0-9_-]{8,64}\n?\z`)

const (
	JoinTask     = "J-T01"
	LanesNext    = "Stop here and report. The line starts one builder per lane."
	LaneDoneNext = "Report and stop. The line joins the lanes."
)

// SetCommandsHint is set_commands_hint: the command that gives a build in progress its test command, or changes it.
func SetCommandsHint(ticketID string) string {
	return `build.py set-commands ` + ticketID + ` --test-cmd "<command>" --reason "<why>"`
}

// SetAsideHint is set_aside_hint: how a person sets uncommitted files aside without losing them, and brings them back.
func SetAsideHint(work, ticketID, what string) string {
	return `sets them aside with: git -C "` + work + `" stash push --include-untracked -m "` + ticketID + ` ` + what + `" ` +
		`(nothing is lost: git -C "` + work + `" stash list shows them, and git -C "` + work + `" stash apply brings them back)`
}

// byproductRe is BYPRODUCT_RE: files that running a build or test suite leaves behind.
var byproductRe = regexp.MustCompile(`(^|/)(__pycache__|\.pytest_cache|\.mypy_cache|\.ruff_cache|\.tox|\.nox|htmlcov|\.hypothesis|node_modules|\.gradle|\.next|\.turbo|coverage)(/|\n?\z)` +
	`|\.py[co]\n?\z|(^|/)\.coverage(\..*)?\n?\z|(^|/)\.DS_Store\n?\z|\.egg-info(/|\n?\z)|\.tsbuildinfo\n?\z`)

// IsByproduct is is_byproduct.
func IsByproduct(name string) bool { return byproductRe.MatchString(name) }

// Reads is READS: the commands that change nothing; a holderless call of one is never refused.
var Reads = []string{"status", "next", "lint", "try"}

// SecretRemedy is SECRET_REMEDY.
const SecretRemedy = "Never commit a credential. Read it at run time from the environment or a secret store; in a test, build a fake one at run time " +
	"(for example by joining two strings) so that no file holds it. If what was found is not a secret at all, rerun with " +
	"--not-a-secret \"<why>\"; the reason and the places (never the value) go to the reviewers. Never use it for a real credential."
