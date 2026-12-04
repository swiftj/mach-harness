package explain

import (
	"strings"
	"unicode"
)

// Limit is how much of a piece of untrusted text is shown by default.
const Limit = 400

// Clean is untrusted text made inert: control and format characters removed (tabs and line ends become spaces),
// whitespace folded, at most limit characters with "…" where it was cut. Text written by reviewers, the verifier, a test
// run, a ticket or a person is data: it is shown only through Clean, and never as a label, a route or what an option
// does.
func Clean(s string, limit int) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteRune(' ')
		case unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z):
			b.WriteRune(r)
		default:
			// control, format, surrogate, private-use and unassigned code points (Unicode's category C)
		}
	}
	text := strings.Join(strings.Fields(b.String()), " ")
	if r := []rune(text); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return text
}

// CleanP is Clean of text that may be absent: nil stays nil.
func CleanP(s *string, limit int) *string {
	if s == nil {
		return nil
	}
	c := Clean(*s, limit)
	return &c
}

// Opt is Clean of text, nil when the text was not given ("").
func Opt(s string, limit int) *string {
	if s == "" {
		return nil
	}
	c := Clean(s, limit)
	return &c
}

// Ptr is a pointer to s.
func Ptr[T any](v T) *T { return &v }

// Val is a string pointer's value, "" for nil.
func Val(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Sentence is text on one line that ends as a sentence does.
func Sentence(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" || strings.HasSuffix(text, ".") || strings.HasSuffix(text, "!") || strings.HasSuffix(text, "?") {
		return text
	}
	return text + "."
}

// Plural is one or many by n.
func Plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
