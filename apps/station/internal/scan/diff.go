// Package scan is scan.py, MACH's secrets scan: pure functions over a unified diff. Only what the build station
// reaches is here: Secrets, SecretsInText and what they use (ParseDiff, SecretsInLine, Entropy, Preview).
// A secret's value is never returned: a candidate carries its file, line, kind and a masked preview.
package scan

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DiffLine is one line of a hunk: Python's (sign, old line number or None, new line number or None, text).
type DiffLine struct {
	Sign           string // "+", "-" or " "
	Old, New       int
	HasOld, HasNew bool
	Text           string
}

// DiffFile is one file of a unified diff, as parse_diff gives it.
type DiffFile struct {
	File, OldFile       string
	HasFile, HasOldFile bool // false where Python has None
	Lines               []DiffLine
	Binary              bool
	Headed              bool
	DeletedMode         bool
	NewMode             bool
	Path                string
	Deleted             bool
}

var (
	gitHeaderRe = regexp.MustCompile(`^diff --git a/(.*) b/(.*)$`)
	// Python's \d is any Unicode decimal digit, and int() reads any of them.
	hunkRe = regexp.MustCompile(`^@@ -(\p{Nd}+)(?:,(\p{Nd}+))? \+(\p{Nd}+)(?:,(\p{Nd}+))? @@`)
)

// pyInt is int() of a run of Unicode decimal digits.
func pyInt(s string) int {
	n := 0
	for _, r := range s {
		n = n*10 + digitValue(r)
	}
	return n
}

func digitValue(r rune) int {
	if r >= '0' && r <= '9' {
		return int(r - '0')
	}
	for _, rg := range unicode.Nd.R16 {
		if rune(rg.Lo) <= r && r <= rune(rg.Hi) {
			return int(r-rune(rg.Lo)) % 10
		}
	}
	for _, rg := range unicode.Nd.R32 {
		if rune(rg.Lo) <= r && r <= rune(rg.Hi) {
			return int(r-rune(rg.Lo)) % 10
		}
	}
	return 0
}

// firstChar is raw[:1], raw[1:] on a str.
func firstChar(raw string) (string, string) {
	if raw == "" {
		return "", ""
	}
	_, w := utf8.DecodeRuneInString(raw)
	return raw[:w], raw[w:]
}

func fileName(raw, prefix string) (string, bool) {
	name := strings.Split(raw[4:], "\t")[0]
	if name == "/dev/null" {
		return "", false
	}
	return strings.TrimPrefix(name, prefix), true
}

// ParseDiff is parse_diff(): each file in a unified diff, its new path (old path for a deletion), and its lines in order.
func ParseDiff(diff string) []*DiffFile {
	var files []*DiffFile
	var current *DiffFile
	old, new, leftOld, leftNew := 0, 0, 0, 0
	for _, raw := range strings.Split(diff, "\n") {
		inHunk := leftOld > 0 || leftNew > 0
		if inHunk && current != nil {
			if strings.HasPrefix(raw, "\\") {
				continue
			}
			sign, text := firstChar(raw)
			if sign == "+" && leftNew > 0 {
				current.Lines = append(current.Lines, DiffLine{Sign: "+", New: new, HasNew: true, Text: text})
				new, leftNew = new+1, leftNew-1
				continue
			}
			if sign == "-" && leftOld > 0 {
				current.Lines = append(current.Lines, DiffLine{Sign: "-", Old: old, HasOld: true, Text: text})
				old, leftOld = old+1, leftOld-1
				continue
			}
			if (sign == " " || sign == "") && leftOld > 0 && leftNew > 0 {
				current.Lines = append(current.Lines, DiffLine{Sign: " ", Old: old, New: new, HasOld: true, HasNew: true, Text: text})
				old, new, leftOld, leftNew = old+1, new+1, leftOld-1, leftNew-1
				continue
			}
			leftOld, leftNew = 0, 0 // a malformed hunk: stop reading it
		}
		if strings.HasPrefix(raw, "diff --git ") {
			current = &DiffFile{}
			files = append(files, current)
			if m := gitHeaderRe.FindStringSubmatch(raw); m != nil {
				current.OldFile, current.HasOldFile = m[1], true
				current.File, current.HasFile = m[2], true
			}
			continue
		}
		if strings.HasPrefix(raw, "--- ") && (current == nil || len(current.Lines) > 0 || current.Headed) {
			current = &DiffFile{} // a diff without the git header line
			files = append(files, current)
		}
		if current == nil {
			continue
		}
		if strings.HasPrefix(raw, "--- ") {
			current.OldFile, current.HasOldFile = fileName(raw, "a/")
			current.Headed = true
			continue
		}
		if strings.HasPrefix(raw, "+++ ") {
			current.File, current.HasFile = fileName(raw, "b/")
			continue
		}
		if strings.HasPrefix(raw, "Binary files ") || strings.HasPrefix(raw, "GIT binary patch") {
			current.Binary = true
			continue
		}
		if strings.HasPrefix(raw, "deleted file mode") {
			current.DeletedMode = true
		}
		if strings.HasPrefix(raw, "new file mode") {
			current.NewMode = true
		}
		if m := hunkRe.FindStringSubmatch(raw); m != nil {
			old, new = pyInt(m[1]), pyInt(m[3])
			leftOld, leftNew = 1, 1
			if m[2] != "" {
				leftOld = pyInt(m[2])
			}
			if m[4] != "" {
				leftNew = pyInt(m[4])
			}
			if leftOld == 0 {
				old++
			}
			if leftNew == 0 {
				new++
			}
		}
	}
	var out []*DiffFile
	for _, item := range files {
		switch {
		case item.HasFile && item.File != "":
			item.Path = item.File
		case item.HasOldFile && item.OldFile != "":
			item.Path = item.OldFile
		}
		item.Deleted = !item.HasFile
		if item.Path != "" {
			out = append(out, item)
		}
	}
	return out
}
