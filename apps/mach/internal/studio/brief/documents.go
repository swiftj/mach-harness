package brief

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mach/internal/docread"
	"mach/internal/work"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/studio/product"
)

// Documents a product manager imports (a PRD, M13 D; a design, M17 B): copied in byte for byte, data from that moment
// on, shown only numbered, cleaned, redacted, bounded and fenced, never followed and never sent to GitHub.
// 0.38.1: prd.py's Imported, check_document, sections_of, parse_range, merge and fence_lines, shared with design.py.

// Limits of an imported document and of what is shown of it: internal/docread's, which the ADR baseline shares.
const (
	MaxDocumentBytes = docread.MaxBytes
	MaxDocumentLines = docread.MaxLines
	MaxInputBytes    = 1024 * 1024 // a --from JSON file larger than this is refused
	ShowLines        = docread.ShowLines
	TitleChars       = docread.TitleChars
	MaxCites         = 20
)

// CodeDocument is the refusal of a document, a line range or an input file that cannot be used; CodeNoDocument of an
// ID that was not imported.
const (
	CodeDocument   = docread.Code
	CodeNoDocument = "no-document"
	CodeChanged    = "document-changed" // the copy in the workspace no longer matches what was imported
)

func docRefused(format string, args ...any) *refusal.Refusal { return docread.Refused(format, args...) }

// checkDocument is the document's format and its lines, or a refusal saying why it is not one Studio takes in. noun
// names the kind of document ("a PRD", "a design").
func checkDocument(raw []byte, suffix, noun string) (string, []string, error) {
	return docread.Check(raw, suffix, docread.Words{Noun: noun, Done: "imported", Do: "import"})
}

// Section is one section of a document, and Shown lines of one fenced as data (internal/docread).
type (
	Section = docread.Section
	Shown   = docread.Shown
)

// readNamed is the bytes of the one file named, no more of it than a document may hold: never a link or a folder.
func readNamed(file string) ([]byte, string, error) {
	if strings.HasPrefix(file, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			file = filepath.Join(home, file[2:])
		}
	}
	if product.IsLink(file) {
		return nil, "", docRefused("%s is a symbolic link. Name the document itself.", file)
	}
	if !product.IsFile(file) {
		return nil, "", docRefused("%s is not a file. Name one Markdown or plain-text document.", file)
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, "", fmt.Errorf("reading %s: %w", file, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxDocumentBytes+1))
	return data, file, err
}

func overlaps(ranges [][2]int, start, end int) bool {
	for _, r := range ranges {
		if r[0] <= end && start <= r[1] {
			return true
		}
	}
	return false
}

// readInput is a --from JSON file, decoded into a generic value as a model proposed it.
func readInput(path, what string) (any, error) {
	if product.IsLink(path) || !product.IsFile(path) {
		return nil, docRefused("%s is not a file, so the %s could not be read.", path, what)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > MaxInputBytes {
		return nil, docRefused("%s is larger than %d bytes, so the %s was not read.", path, MaxInputBytes, what)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var v any
	if err := jsonUnmarshal(data, &v); err != nil {
		return nil, docRefused("%s is not JSON, so the %s was not read.", path, what)
	}
	return v, nil
}

// Document is the record of an imported document (prd.json, import.json): its ID, name, format, bytes, SHA-256, line
// count and sections.
type Document struct {
	Bytes         int        `json:"bytes"`
	DesignID      string     `json:"design_id,omitzero"`
	File          string     `json:"file"`
	Format        string     `json:"format"`
	ImportedAt    string     `json:"imported_at"`
	LineCount     int        `json:"line_count"`
	Name          string     `json:"name"`
	PRDID         string     `json:"prd_id,omitzero"`
	SchemaVersion int        `json:"schema_version"`
	Sections      []Section  `json:"sections"`
	SHA256        string     `json:"sha256"`
	Rest          store.Rest `json:"-"`
}

// ID is the document's ID.
func (d *Document) ID() string {
	if d.PRDID != "" {
		return d.PRDID
	}
	return d.DesignID
}

// kindOf is one kind of imported document: its folder, IDs, record file and nouns.
type kindOf struct {
	folder, prefix, meta, base, noun, plural, fence, fenceWhat string
	re                                                         *regexp.Regexp
}

var (
	prdKind = kindOf{folder: "prds", prefix: "PRD", meta: "prd.json", base: "document", noun: "PRD", plural: "PRDs", fence: "PRD-DATA",
		fenceWhat: "a product document the product manager imported", re: product.PRDRE}
	designKind = kindOf{folder: "designs", prefix: "DES", meta: "import.json", base: "design", noun: "design", plural: "designs", fence: "DESIGN-DATA",
		fenceWhat: "a design document the product manager brought in", re: product.DesignRE}
)

// imported is the documents of one kind in one memory.
type imported struct {
	k    kindOf
	m    *product.Memory
	root string
}

func (e *env) documents(k kindOf) (*imported, error) {
	root := e.m.Product(k.folder)
	if product.IsLink(root) {
		return nil, docRefused("%s is a symbolic link. Product Studio only works in a real folder.", root)
	}
	return &imported{k: k, m: e.m, root: root}, nil
}

func (d *imported) folder(ident string) (string, error) {
	if !d.k.re.MatchString(ident) {
		return "", refusal.Newf(CodeNoDocument, "'%s' is not a %s ID, such as %s-01.", work.Cut(ident, 40), d.k.noun, d.k.prefix)
	}
	path := filepath.Join(d.root, ident)
	if product.IsLink(path) {
		return "", docRefused("%s's folder is a symbolic link, so it was left alone.", ident)
	}
	return path, nil
}

func (d *imported) ids() []string {
	entries, err := os.ReadDir(d.root)
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() && d.k.re.MatchString(e.Name()) && product.IsFile(filepath.Join(d.root, e.Name(), d.k.meta)) {
			ids = append(ids, e.Name())
		}
	}
	sort.Slice(ids, func(i, j int) bool { return idNum(ids[i]) < idNum(ids[j]) })
	return ids
}

func idNum(id string) int {
	_, digits, _ := strings.Cut(id, "-")
	n, _ := strconv.Atoi(digits)
	return n
}

func (d *imported) meta(ident string) (*Document, error) {
	folder, err := d.folder(ident)
	if err != nil {
		return nil, err
	}
	var doc Document
	found, err := store.ReadOr(filepath.Join(folder, d.k.meta), &doc)
	if err != nil {
		return nil, docRefused("%s in the workspace cannot be read.", d.k.meta)
	}
	if !found {
		names := strings.Join(d.ids(), ", ")
		if names == "" {
			names = "none"
		}
		return nil, refusal.Newf(CodeNoDocument, "No %s has been imported. The imported %s are: %s.", ident, d.k.plural, names)
	}
	return &doc, nil
}

// document is the stored document and whether it still has the SHA-256 recorded when it was imported.
func (d *imported) document(doc *Document) ([]byte, bool) {
	folder, err := d.folder(doc.ID())
	if err != nil {
		return nil, false
	}
	path := filepath.Join(folder, doc.File)
	if product.IsLink(path) || !product.IsFile(path) {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	raw, _ := io.ReadAll(io.LimitReader(f, MaxDocumentBytes+1))
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:]) == doc.SHA256
}

func (d *imported) intact(doc *Document) ([]string, error) {
	raw, ok := d.document(doc)
	if !ok {
		return nil, refusal.Newf(CodeChanged, "The copy of %s in the workspace no longer matches what was imported, so nothing was done.", doc.ID()).
			Then(fmt.Sprintf("Import the document again; it becomes a new %s.", d.k.noun))
	}
	return docread.LinesOf(raw), nil
}

func (d *imported) mapPath(ident string) (string, error) {
	folder, err := d.folder(ident)
	if err != nil {
		return "", err
	}
	return filepath.Join(folder, "map.json"), nil
}

// hold is one writer at a time for a map or an answers file.
func (d *imported) hold(path string) (func(), error) {
	return product.Hold(path, product.LockWait, "this "+d.k.noun)
}

func (d *imported) fenced(e *env, doc *Document, lines []string, ranges [][2]int) Shown {
	shown := docread.FenceLines(lines, ranges, d.k.fence, d.k.fenceWhat, doc.ID(), doc.SHA256)
	if shown.Truncated {
		shown.TruncatedNote = e.say(fmt.Sprintf("Only the first %d lines are shown. Ask for the rest with --lines.", shown.Count),
			fmt.Sprintf("Only the first %d lines are shown.", shown.Count))
	}
	return shown
}

// importFile copies one Markdown or plain-text file in, byte for byte, as the next ID, with its record. It returns the
// record and true, or the record of the same document imported before and false (nothing is changed).
func (d *imported) importFile(e *env, file string) (*Document, bool, error) {
	raw, named, err := readNamed(file)
	if err != nil {
		return nil, false, err
	}
	format, lines, err := checkDocument(raw, filepath.Ext(named), "a "+d.k.noun)
	if err != nil {
		return nil, false, err
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	for _, existing := range d.ids() {
		if doc, err := d.meta(existing); err == nil && doc.SHA256 == digest {
			return doc, false, nil
		}
	}
	ident := d.m.NextNumber(d.k.prefix, d.ids())
	folder, err := d.folder(ident)
	if err != nil {
		return nil, false, err
	}
	ext := ".txt"
	if format == "markdown" {
		ext = ".md"
	}
	doc := &Document{SchemaVersion: 1, Name: docread.OneLine(filepath.Base(named), TitleChars), Format: format, File: d.k.base + ext,
		Bytes: len(raw), SHA256: digest, LineCount: len(lines), Sections: docread.Sections(lines), ImportedAt: e.now()}
	if d.k.prefix == "PRD" {
		doc.PRDID = ident
	} else {
		doc.DesignID = ident
	}
	if err := os.MkdirAll(d.root, 0o755); err != nil {
		return nil, false, err
	}
	if err := os.Mkdir(folder, 0o755); err != nil {
		return nil, false, fmt.Errorf("making %s: %w", folder, err)
	}
	if err := store.WriteFile(filepath.Join(folder, doc.File), raw, 0o644); err != nil {
		return nil, false, err
	}
	if _, err := product.WriteRecord(filepath.Join(folder, d.k.meta), doc); err != nil {
		return nil, false, err
	}
	return doc, true, nil
}
