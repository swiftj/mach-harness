// Package scan is MACH's secrets and dependency scan: pure functions over a unified diff.
//
//	FindSecrets(diff)       candidates for a committed credential, read from the diff's added lines only
//	FindDependencies(diff)  every dependency a manifest change adds or changes the version of, and lock files changed alone
//
// It finds candidates; it judges nothing. The build station refuses a commit that holds a candidate unless the builder
// records why it is not a secret, and the review station hands every candidate and every new dependency to the security
// seat to answer. Nothing here is a vulnerability check: no package is looked up anywhere.
//
// A secret's value is never returned. A candidate carries its file, line, kind and a preview of at most its first four
// characters followed by a fixed mask. No network, no program, no file reads: the same diff gives the same answer.
package scan

import (
	"regexp"
	"strconv"
	"strings"
)

// Line is one line of a hunk. Old and New are line numbers, 0 where the line has none (an added line has no old
// number, a removed line no new one).
type Line struct {
	Sign     byte // '+', '-' or ' '
	Old, New int
	Text     string
}

// File is one file of a unified diff.
type File struct {
	Path    string // the new path, or the old one for a deletion
	OldPath string // "" for a new file
	NewPath string // "" for a deletion
	Lines   []Line
	Binary  bool
	Deleted bool
	headed  bool
}

var (
	gitHeader = regexp.MustCompile(`^diff --git a/(.*) b/(.*)$`)
	hunkHead  = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
)

// ParseDiff reads a unified diff, with or without git's own header lines, into its files. A file with no path is
// left out.
func ParseDiff(diff string) []*File {
	var files []*File
	var current *File
	old, new, leftOld, leftNew := 0, 0, 0, 0
	for _, raw := range strings.Split(diff, "\n") {
		if (leftOld > 0 || leftNew > 0) && current != nil {
			if strings.HasPrefix(raw, `\`) {
				continue // "\ No newline at end of file"
			}
			var sign byte
			text := raw
			if raw != "" {
				sign, text = raw[0], raw[1:]
			}
			switch {
			case sign == '+' && leftNew > 0:
				current.Lines = append(current.Lines, Line{Sign: '+', New: new, Text: text})
				new, leftNew = new+1, leftNew-1
				continue
			case sign == '-' && leftOld > 0:
				current.Lines = append(current.Lines, Line{Sign: '-', Old: old, Text: text})
				old, leftOld = old+1, leftOld-1
				continue
			case (sign == ' ' || sign == 0) && leftOld > 0 && leftNew > 0:
				current.Lines = append(current.Lines, Line{Sign: ' ', Old: old, New: new, Text: text})
				old, new, leftOld, leftNew = old+1, new+1, leftOld-1, leftNew-1
				continue
			}
			leftOld, leftNew = 0, 0 // a malformed hunk: stop reading it
		}
		if strings.HasPrefix(raw, "diff --git ") {
			current = &File{}
			files = append(files, current)
			if m := gitHeader.FindStringSubmatch(raw); m != nil {
				current.OldPath, current.NewPath = m[1], m[2]
			}
			continue
		}
		if strings.HasPrefix(raw, "--- ") && (current == nil || len(current.Lines) > 0 || current.headed) {
			current = &File{} // a diff without git's header line
			files = append(files, current)
		}
		if current == nil {
			continue
		}
		switch {
		case strings.HasPrefix(raw, "--- "):
			current.OldPath, current.headed = headerPath(raw, "a/"), true
			continue
		case strings.HasPrefix(raw, "+++ "):
			current.NewPath = headerPath(raw, "b/")
			continue
		case strings.HasPrefix(raw, "Binary files ") || strings.HasPrefix(raw, "GIT binary patch"):
			current.Binary = true
			continue
		}
		if m := hunkHead.FindStringSubmatch(raw); m != nil {
			old, new = atoi(m[1]), atoi(m[3])
			leftOld, leftNew = 1, 1
			if m[2] != "" {
				leftOld = atoi(m[2])
			}
			if m[4] != "" {
				leftNew = atoi(m[4])
			}
			if leftOld == 0 {
				old++
			}
			if leftNew == 0 {
				new++
			}
		}
	}
	var out []*File
	for _, f := range files {
		f.Path = f.NewPath
		if f.Path == "" {
			f.Path = f.OldPath
		}
		f.Deleted = f.NewPath == ""
		if f.Path != "" {
			out = append(out, f)
		}
	}
	return out
}

func headerPath(raw, prefix string) string {
	name, _, _ := strings.Cut(raw[4:], "\t")
	if name == "/dev/null" {
		return ""
	}
	return strings.TrimPrefix(name, prefix)
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// lines splits text into lines as a person reads them: "\n", "\r\n" and "\r" all end one.
func lines(text string) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}
