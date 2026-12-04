package rules

import (
	"regexp"
	"strings"
	"unicode"
)

// One redaction for telemetry, scan findings and issue text. Best effort: common formats are masked, but nothing here
// can recognise every secret. Each pattern is anchored on a fixed prefix or bounded, and Go's regular expressions run
// in time linear in the text, so no text can make redaction slow.
var (
	pemRE           = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]{0,40}PRIVATE KEY-----(?:.*?-----END [A-Z0-9 ]{0,40}PRIVATE KEY-----|.*\z)`)
	credentialURLRE = regexp.MustCompile(`\b([A-Za-z][A-Za-z0-9+.\-]{0,20}://[^\s:/@]{1,256}:)[^\s@/]{1,256}(@)`)
	secretRE        = regexp.MustCompile(`(?i)\b(bearer|token|api[_-]?key|secret|password|passwd|authorization|cookie|session(?:id)?)\b(\s*[=:]\s*|\s+)((?:bearer\s+|basic\s+)?(?:"[^"]*"|'[^']*'|\S+))`)
	// A key word anywhere in a name (aws_secret_access_key, DB_PASSWORD) followed by = or : and a value.
	assignedSecretRE = regexp.MustCompile(`(?i)((?:secret|token|password|passwd|pwd|pass|api_key|apikey|access_key)[A-Za-z0-9_\-]{0,64}\s{0,8}[=:]\s{0,8})("[^"\n]{0,512}"|'[^'\n]{0,512}'|[^\s"',;]+)`)
	knownTokenRE     = regexp.MustCompile(`\b(?:(?:AKIA|ASIA)[A-Z0-9]{16}` + // AWS access key IDs
		`|(?:sk|rk)_live_[A-Za-z0-9]{8,}|sk_test_[A-Za-z0-9]{8,}` + // Stripe
		`|xox[abprs]-[A-Za-z0-9\-]{8,}` + // Slack
		`|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`) // GitHub
	// 0.38.1 had a look-behind so an address could not start inside a longer run; Go's leftmost match starts at the
	// run's beginning anyway.
	emailRE = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
)

// Redact masks personal data and common credential formats before text leaves a raw payload.
func Redact(text string) string {
	text = pemRE.ReplaceAllLiteralString(text, "<redacted private key>")
	text = credentialURLRE.ReplaceAllString(text, "${1}<redacted>${2}")
	text = secretRE.ReplaceAllString(text, "${1}${2}<redacted>")
	text = assignedSecretRE.ReplaceAllString(text, "${1}<redacted>")
	text = knownTokenRE.ReplaceAllLiteralString(text, "<redacted>")
	text = emailRE.ReplaceAllLiteralString(text, "<email>")
	return longTokens(text)
}

func tokenChar(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// longTokens masks every whole run of 32 or more token characters that looks like a token: it mixes letters and
// digits and is not a name made of plain words.
func longTokens(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); {
		if !tokenChar(text[i]) {
			b.WriteByte(text[i])
			i++
			continue
		}
		j := i
		for j < len(text) && tokenChar(text[j]) {
			j++
		}
		run := text[i:j]
		if j-i >= 32 {
			run = longToken(run)
		}
		b.WriteString(run)
		i = j
	}
	return b.String()
}

func longToken(run string) string {
	core := strings.Trim(run, "-") // hyphens at either end of a run were never part of a token
	if len(core) < 32 || !strings.ContainsFunc(core, unicode.IsDigit) || !strings.ContainsFunc(core, unicode.IsLetter) {
		return run
	}
	// A name made of plain words and numbers joined by hyphens or underscores (SLICE-012-readme-running-the-tests)
	// is a file or slice name, not a token: three or more parts, none mixing letters with digits, no word over 20 long.
	parts := strings.FieldsFunc(core, func(r rune) bool { return r == '-' || r == '_' })
	plain := len(parts) >= 3
	for _, part := range parts {
		digits := !strings.ContainsFunc(part, func(r rune) bool { return !unicode.IsDigit(r) })
		letters := !strings.ContainsFunc(part, func(r rune) bool { return !unicode.IsLetter(r) }) && len(part) <= 20
		if !digits && !letters {
			plain = false
		}
	}
	if plain {
		return run
	}
	start := strings.Index(run, core)
	return run[:start] + "<redacted>" + run[start+len(core):]
}
