package rules

import (
	"bytes"
	"encoding/binary"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Design mocks. A picture is never carried in an issue's text or fetched from an address. The slice's issue names
// each picture by its SHA-256 (the marker carries the digest of the whole list, and the approval approves that
// digest); the picture itself is a file committed at product/ready/SLICE-NNN/mocks/<sha256>.<ext>. Every reader checks
// the file by its hash and by its content: a real PNG or JPEG, read from its own bytes with no image library.

var MockFormats = map[string]string{"png": ".png", "jpeg": ".jpg"}

const (
	MockLimit      = 4 // pictures on one slice
	MockMaxBytes   = 5 * 1024 * 1024
	MockMaxSide    = 10000 // pixels, each side
	MockNoteLimit  = 200
	mocksHeadingFm = "Design mocks (the pictures are files in product/ready/%s/mocks/ on the main branch):\n"
)

var (
	scenarioIDRE = regexp.MustCompile(`\AAC-[0-9]{2,}\z`)
	mockLineRE   = regexp.MustCompile(`\A- ` + "`" + `([0-9a-f]{64})(\.png|\.jpg)` + "`" + `: ([0-9]{1,5}) by ([0-9]{1,5}) pixels, ([0-9]{1,8}) bytes, ` +
		`for (AC-[0-9]{2,}|the whole slice)(, binding)?\.(?: Note: ([^\n]{1,200}))?\z`)
	pngSignature = []byte("\x89PNG\r\n\x1a\n")
)

// Mock is one design mock as Product Studio writes it.
type Mock struct {
	SHA256  string  `json:"sha256"`
	Format  string  `json:"format"` // "png" or "jpeg"
	Width   int     `json:"width"`
	Height  int     `json:"height"`
	Bytes   int     `json:"bytes"`
	For     *string `json:"for"` // a scenario ID, or nil for the whole slice
	Binding bool    `json:"binding"`
	Note    *string `json:"note"`
}

func mocksHeading(sliceID string) string { return strings.Replace(mocksHeadingFm, "%s", sliceID, 1) }

func pngSize(data []byte) (int, int, bool) {
	at, w, h, have := 8, 0, 0, false
	for at+12 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[at : at+4]))
		kind := data[at+4 : at+8]
		end := at + 12 + length
		if length < 0 || end > len(data) || !isAlpha(kind) {
			return 0, 0, false
		}
		if at == 8 {
			if string(kind) != "IHDR" || length != 13 {
				return 0, 0, false
			}
			w, h, have = int(binary.BigEndian.Uint32(data[at+8:at+12])), int(binary.BigEndian.Uint32(data[at+12:at+16])), true
		}
		if string(kind) == "IEND" {
			return w, h, have && length == 0 && end == len(data)
		}
		at = end
	}
	return 0, 0, false
}

func isAlpha(b []byte) bool {
	for _, c := range b {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') {
			return false
		}
	}
	return len(b) > 0
}

func jpegFrame(m byte) bool { return m >= 0xC0 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC }

func jpegSize(data []byte) (int, int, bool) {
	if !bytes.HasSuffix(data, []byte{0xFF, 0xD9}) {
		return 0, 0, false
	}
	at := 2
	for at+4 <= len(data) {
		if data[at] != 0xFF {
			return 0, 0, false
		}
		m := data[at+1]
		switch {
		case m == 0xFF:
			at++
			continue
		case m == 0x01 || m >= 0xD0 && m <= 0xD7:
			at += 2
			continue
		case m == 0xD8 || m == 0xD9 || m == 0xDA:
			return 0, 0, false // image data, or the end, before any frame header
		}
		length := int(binary.BigEndian.Uint16(data[at+2 : at+4]))
		if length < 2 || at+2+length > len(data) {
			return 0, 0, false
		}
		if jpegFrame(m) {
			if length < 8 {
				return 0, 0, false
			}
			return int(binary.BigEndian.Uint16(data[at+7 : at+9])), int(binary.BigEndian.Uint16(data[at+5 : at+7])), true
		}
		at += 2 + length
	}
	return 0, 0, false
}

// ImageFacts is what a picture is, from its bytes alone.
type ImageFacts struct {
	SHA256 string `json:"sha256"`
	Format string `json:"format"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Bytes  int    `json:"bytes"`
}

// ImageFactsOf reads a picture's facts, or says in plain words why it is not a picture MACH takes.
func ImageFactsOf(data []byte) (*ImageFacts, string) {
	if len(data) == 0 {
		return nil, "it is empty"
	}
	if len(data) > MockMaxBytes {
		return nil, "it is larger than " + itoa(MockMaxBytes/(1024*1024)) + " MB"
	}
	var kind string
	var w, h int
	ok := false
	switch {
	case bytes.HasPrefix(data, pngSignature):
		kind = "png"
		w, h, ok = pngSize(data)
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		kind = "jpeg"
		w, h, ok = jpegSize(data)
	}
	if !ok {
		return nil, "it is not a whole PNG or JPEG picture (judged by its content, whatever its name)"
	}
	if w < 1 || w > MockMaxSide || h < 1 || h > MockMaxSide {
		return nil, "it is " + itoa(w) + " by " + itoa(h) + " pixels; each side must be from 1 to " + itoa(MockMaxSide)
	}
	return &ImageFacts{SHA256: SHA256Hex(string(data)), Format: kind, Width: w, Height: h, Bytes: len(data)}, ""
}

// IsMockNote reports whether s is a note on a mock: one line of plain text, at most 200 characters, with nothing that
// could close a marker or a code span.
func IsMockNote(s string) bool {
	if s == "" || Runes(s) > MockNoteLimit || s != OneLine(s) {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return strings.ContainsRune("`<>", r) || unicode.In(r, unicode.C) || unassigned(r) })
}

// MockProblems says why a list of design mocks is not in the form Product Studio writes; none when it is.
func MockProblems(items []Mock) []string {
	if len(items) < 1 || len(items) > MockLimit {
		return []string{"design mocks are a list of 1 to " + itoa(MockLimit) + " pictures"}
	}
	var problems []string
	names := make([]string, len(items))
	for i, m := range items {
		names[i] = m.SHA256
		_, format := MockFormats[m.Format]
		ok := Hex64RE.MatchString(m.SHA256) && format && m.Width >= 1 && m.Width <= MockMaxSide && m.Height >= 1 && m.Height <= MockMaxSide &&
			m.Bytes >= 1 && m.Bytes <= MockMaxBytes && (m.For == nil || scenarioIDRE.MatchString(*m.For)) && !(m.Binding && m.For == nil) &&
			(m.Note == nil || IsMockNote(*m.Note))
		if !ok {
			problems = append(problems, "a design mock is not in the form Product Studio writes")
		}
	}
	if len(sortedUnique(names)) != len(names) || !sort.StringsAreSorted(names) {
		problems = append(problems, "design mocks are listed once each, in SHA-256 order")
	}
	return problems
}

// MockFileName is the file a mock is kept in.
func MockFileName(m Mock) string { return m.SHA256 + MockFormats[m.Format] }

// MocksSHA256 is the one digest that names a slice's whole list of mocks, in the marker and in the approval.
func MocksSHA256(items []Mock) string {
	list := make([]any, len(items))
	for i, m := range items {
		o := obj{"sha256": m.SHA256, "format": m.Format, "width": m.Width, "height": m.Height, "bytes": m.Bytes, "binding": m.Binding, "for": nil, "note": nil}
		if m.For != nil {
			o["for"] = *m.For
		}
		if m.Note != nil {
			o["note"] = *m.Note
		}
		list[i] = o
	}
	return SHA256Hex(compactJSON(list))
}

// CheckMockFile is "" when the file is exactly the approved picture (hash and content); otherwise why not.
func CheckMockFile(m Mock, data []byte) string {
	facts, problem := ImageFactsOf(data)
	if facts == nil {
		return problem
	}
	if facts.SHA256 != m.SHA256 {
		return "its SHA-256 is not the approved one"
	}
	if facts.Format != m.Format || facts.Width != m.Width || facts.Height != m.Height || facts.Bytes != m.Bytes {
		return "it is not the picture that was approved (its kind, size or length differ)"
	}
	return ""
}

// MocksBlock is the visible list in a slice issue's body, after the marker and before the why.
func MocksBlock(sliceID string, items []Mock) string {
	var b strings.Builder
	b.WriteString(mocksHeading(sliceID))
	for _, m := range items {
		target := "the whole slice"
		if m.For != nil {
			target = *m.For
		}
		b.WriteString("- `" + MockFileName(m) + "`: " + itoa(m.Width) + " by " + itoa(m.Height) + " pixels, " + itoa(m.Bytes) + " bytes, for " + target)
		if m.Binding {
			b.WriteString(", binding")
		}
		b.WriteString(".")
		if m.Note != nil {
			b.WriteString(" Note: " + *m.Note)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// readMocksBlock is the mocks a body lists and the text after them; nil when the block is not as Product Studio
// writes it.
func readMocksBlock(sliceID, rest string) ([]Mock, string) {
	heading := mocksHeading(sliceID)
	if !strings.HasPrefix(rest, heading) {
		return nil, rest
	}
	rest = rest[len(heading):]
	var items []Mock
	for strings.HasPrefix(rest, "- `") {
		line, after, _ := strings.Cut(rest, "\n")
		m := mockLineRE.FindStringSubmatch(line)
		if m == nil {
			return nil, rest
		}
		w, _ := strconv.Atoi(m[3])
		h, _ := strconv.Atoi(m[4])
		n, _ := strconv.Atoi(m[5])
		item := Mock{SHA256: m[1], Format: "jpeg", Width: w, Height: h, Bytes: n, Binding: m[7] != ""}
		if m[2] == ".png" {
			item.Format = "png"
		}
		if m[6] != "the whole slice" {
			target := m[6]
			item.For = &target
		}
		if m[8] != "" {
			note := m[8]
			item.Note = &note
		}
		items = append(items, item)
		rest = after
	}
	if len(MockProblems(items)) > 0 {
		return nil, rest
	}
	return items, rest
}
