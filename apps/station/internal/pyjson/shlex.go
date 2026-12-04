package pyjson

import (
	"regexp"
	"strings"
)

// ShlexSplit is shlex.split(s) (POSIX mode, whitespace splitting, no comments). The error is the ValueError Python raises:
// "No closing quotation" or "No escaped character".
func ShlexSplit(s string) ([]string, error) {
	const whitespace = " \t\r\n"
	out := []string{}
	runes := []rune(s)
	i := 0
	for {
		var token strings.Builder
		quoted := false
		state := ' '
		escaped := ' '
		ended := false
		for !ended {
			var next rune
			eof := i >= len(runes)
			if !eof {
				next = runes[i]
				i++
			}
			switch {
			case state == ' ':
				switch {
				case eof:
					ended = true
					state = 0
				case strings.ContainsRune(whitespace, next):
					if token.Len() > 0 || quoted {
						ended = true
					}
				case next == '\\':
					escaped, state = 'a', '\\'
				case next == '\'' || next == '"':
					state = next
				default:
					token.WriteRune(next)
					state = 'a'
				}
			case state == '\'' || state == '"':
				quoted = true
				switch {
				case eof:
					return nil, &ValueError{"No closing quotation"}
				case next == state:
					state = 'a'
				case next == '\\' && state == '"':
					escaped, state = state, '\\'
				default:
					token.WriteRune(next)
				}
			case state == '\\':
				if eof {
					return nil, &ValueError{"No escaped character"}
				}
				if (escaped == '\'' || escaped == '"') && next != state && next != escaped {
					token.WriteRune(state)
				}
				token.WriteRune(next)
				state = escaped
			default: // 'a'
				switch {
				case eof:
					ended = true
					state = 0
				case strings.ContainsRune(whitespace, next):
					state = ' '
					if token.Len() > 0 || quoted {
						ended = true
					}
				case next == '\'' || next == '"':
					state = next
				case next == '\\':
					escaped, state = 'a', '\\'
				default:
					token.WriteRune(next)
				}
			}
		}
		if token.Len() == 0 && !quoted {
			return out, nil
		}
		out = append(out, token.String())
		if state == 0 {
			return out, nil
		}
	}
}

// ValueError is the ValueError a pyjson helper reports.
type ValueError struct{ Msg string }

func (e *ValueError) Error() string  { return e.Msg }
func (e *ValueError) PyName() string { return "ValueError" }

var shlexUnsafe = regexp.MustCompile(`[^A-Za-z0-9_@%+=:,./-]`)

// ShlexQuote is shlex.quote(s).
func ShlexQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !shlexUnsafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}
