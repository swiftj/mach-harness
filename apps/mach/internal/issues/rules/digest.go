package rules

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// The digests below are compared with ones 0.38.1 wrote into GitHub issues, approval comments, fault lines and scan
// ledgers, so the bytes they are taken over are held exactly: the text Python's json.dumps gave for the same value.
// This is the one place MACH imitates Python's JSON, and only to compute a digest; nothing is written with it.

// canon is a value for pyDumps: string, int, int64, bool, nil, []any, or obj.
type obj map[string]any

// pyDumps is json.dumps(v, ensure_ascii=asciiOnly, sort_keys=True) with the separators given.
func pyDumps(v any, asciiOnly bool, itemSep, keySep string) string {
	var b strings.Builder
	var write func(any)
	write = func(v any) {
		switch v := v.(type) {
		case nil:
			b.WriteString("null")
		case bool:
			b.WriteString(strconv.FormatBool(v))
		case int:
			b.WriteString(strconv.Itoa(v))
		case int64:
			b.WriteString(strconv.FormatInt(v, 10))
		case string:
			pyString(&b, v, asciiOnly)
		case []any:
			b.WriteByte('[')
			for i, item := range v {
				if i > 0 {
					b.WriteString(itemSep)
				}
				write(item)
			}
			b.WriteByte(']')
		case []string:
			items := make([]any, len(v))
			for i, s := range v {
				items[i] = s
			}
			write(items)
		case obj:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys) // byte order of UTF-8 is code point order, as Python sorts
			b.WriteByte('{')
			for i, k := range keys {
				if i > 0 {
					b.WriteString(itemSep)
				}
				pyString(&b, k, asciiOnly)
				b.WriteString(keySep)
				write(v[k])
			}
			b.WriteByte('}')
		default:
			pyString(&b, fmt.Sprint(v), asciiOnly)
		}
	}
	write(v)
	return b.String()
}

func pyString(b *strings.Builder, s string, asciiOnly bool) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			switch {
			case r < 0x20:
				fmt.Fprintf(b, `\u%04x`, r)
			case asciiOnly && r > 0x7e:
				if r > 0xffff {
					hi, lo := utf16.EncodeRune(r)
					fmt.Fprintf(b, `\u%04x\u%04x`, hi, lo)
				} else {
					fmt.Fprintf(b, `\u%04x`, r)
				}
			default:
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

// pyList is json.dumps(list, ensure_ascii=False): ", " between items.
func pyList(items ...any) string { return pyDumps(items, false, ", ", ": ") }

// compactJSON is json.dumps(v, sort_keys=True, ensure_ascii=False, separators=(",", ":")).
func compactJSON(v any) string { return pyDumps(v, false, ",", ":") }

// SHA256Hex is the hexadecimal SHA-256 of text.
func SHA256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func sha1Hex(text string) string {
	sum := sha1.Sum([]byte(text))
	return hex.EncodeToString(sum[:])
}

// PyListDigest is the SHA-256 of json.dumps(items, ensure_ascii=False): the form a scan finding's fingerprint is taken
// over (0.38.1 scans.py fingerprint).
func PyListDigest(items ...any) string { return SHA256Hex(pyList(items...)) }

// PyASCIISortedSHA1 is the SHA-1 of json.dumps(items, sort_keys=True, default=str): the form a telemetry fault's
// fingerprint is taken over (0.38.1 ticket.py cmd_ingest).
func PyASCIISortedSHA1(items ...any) string { return sha1Hex(pyDumps(items, true, ", ", ": ")) }

// PyPairs is json.dumps(sorted((str(k), str(v)) ...)): a scanner's partial fingerprints as one text.
func PyPairs(pairs [][2]string) string {
	sorted := append([][2]string(nil), pairs...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i][0] != sorted[j][0] {
			return sorted[i][0] < sorted[j][0]
		}
		return sorted[i][1] < sorted[j][1]
	})
	items := make([]any, len(sorted))
	for i, p := range sorted {
		items[i] = []any{p[0], p[1]}
	}
	return pyDumps(items, true, ", ", ": ")
}
