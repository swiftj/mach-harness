// Package archive is the project archive: one ZIP file that carries a Product Studio project to another
// repository (M21, docs/mach-next/M21_EXPORT_IMPORT.md sections 2.1 to 2.3 and 7.2).
//
// Write makes the archive from the members an export collected; Read takes an archive someone handed over and
// returns its manifest and members, or refuses it. The reader treats the file as hostile: it never extracts to
// disk and never uses a member's name as a path; it checks every name, kind, size and the manifest's own list
// before it hands anything back, and reads each member into memory with a cap. Whether a slice is in the form
// Product Studio writes is the importer's check, not this package's.
//
// The format is held to MACH 0.38.1 (project_archive.py): an archive 0.38.1 exported reads here, and one written
// here holds the same members under the same names, with the same manifest, so 0.38.1 reads it too.
package archive

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"compress/flate"
	"hash/crc32"
)

// The format's name and version, and the two members every archive holds besides the workspace.
const (
	Format        = "mach-project-archive"
	FormatVersion = 1
	ManifestName  = "mach-project.json"
	FactsName     = "facts.json"
)

const (
	kib = 1024
	mib = 1024 * 1024
)

// Limits bound what one archive may hold. Default is the one every command uses; a test may make a smaller one.
type Limits struct {
	JSON       int64 // the manifest, facts.json and every record
	Markdown   int64 // specs, whys, briefs and cases
	Document   int64 // a PRD or design document
	Mock       int64 // a design mock picture
	Archive    int64 // the ZIP file itself
	Total      int64 // every member's declared size, added up
	Members    int   // members, the manifest included
	Ratio      int64 // a member over RatioFloor that unpacks to more than this many times its packed size is a bomb
	RatioFloor int64
	Name       int // characters in one member's name
}

// Default is 0.38.1's limits (project_archive.LIMITS).
func Default() Limits {
	return Limits{JSON: 1 * mib, Markdown: 1 * mib, Document: 512 * kib, Mock: 5 * mib, Archive: 256 * mib,
		Total: 512 * mib, Members: 5000, Ratio: 200, RatioFloor: 1 * mib, Name: 255}
}

func (l Limits) of(kind string) int64 {
	switch kind {
	case "json":
		return l.JSON
	case "markdown":
		return l.Markdown
	case "document":
		return l.Document
	case "mock":
		return l.Mock
	}
	return 0
}

const (
	id3   = `[0-9]{3,}`
	id2   = `[0-9]{2,}`
	kebab = `[a-z0-9]+(?:-[a-z0-9]+)*`
	mapKy = `[A-Za-z][A-Za-z0-9-]{0,31}` // prd.MAP_KEY_RE
)

// memberPatterns is every member name an archive may hold, with the kind of limit it is held to.
var memberPatterns = []struct {
	re   *regexp.Regexp
	kind string
}{
	{regexp.MustCompile(`^mach-project\.json$`), "json"},
	{regexp.MustCompile(`^facts\.json$`), "json"},
	{regexp.MustCompile(`^workspace/product/project\.json$`), "json"},
	{regexp.MustCompile(`^workspace/product/epics/EPIC-` + id3 + `\.json$`), "json"},
	{regexp.MustCompile(`^workspace/product/slices/SLICE-` + id3 + `\.json$`), "json"},
	{regexp.MustCompile(`^workspace/product/intents/SLICE-` + id3 + `\.md$`), "markdown"},
	{regexp.MustCompile(`^workspace/specs/slices/SLICE-` + id3 + `-` + kebab + `\.md$`), "markdown"},
	{regexp.MustCompile(`^workspace/product/principles\.json$`), "json"},
	{regexp.MustCompile(`^workspace/product/needs\.json$`), "json"},
	{regexp.MustCompile(`^workspace/product/mocks/SLICE-` + id3 + `/[0-9a-f]{64}\.(?:png|jpg)$`), "mock"},
	{regexp.MustCompile(`^workspace/product/ideas/IDEA-` + id3 + `(?:\.lookups|\.map)?\.json$`), "json"},
	{regexp.MustCompile(`^workspace/product/briefs/IDEA-` + id3 + `(?:\.case)?\.md$`), "markdown"},
	{regexp.MustCompile(`^workspace/product/prds/PRD-` + id2 + `/(?:prd|map)\.json$`), "json"},
	{regexp.MustCompile(`^workspace/product/prds/PRD-` + id2 + `/document\.(?:md|txt)$`), "document"},
	{regexp.MustCompile(`^workspace/product/prds/PRD-` + id2 + `/answers/` + mapKy + `\.json$`), "json"},
	{regexp.MustCompile(`^workspace/product/designs/DES-` + id2 + `/(?:import|map)\.json$`), "json"},
	{regexp.MustCompile(`^workspace/product/designs/DES-` + id2 + `/design\.(?:md|txt)$`), "document"},
}

// KindOf is the limit kind of a member name ("json", "markdown", "document", "mock"), or "" when the name is not
// one an archive holds.
func KindOf(name string) string {
	for _, p := range memberPatterns {
		if p.re.MatchString(name) {
			return p.kind
		}
	}
	return ""
}

// LimitOf is the most bytes a member of that name may hold; 0 for a name an archive does not hold.
func (l Limits) LimitOf(name string) int64 { return l.of(KindOf(name)) }

var (
	projectRE    = regexp.MustCompile(`^[a-z][a-z0-9-]{1,63}$`) // product.PROJECT_RE
	exportedAtRE = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`)
	// HexRE is a SHA-256 as the manifest holds it.
	HexRE     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	nameChars = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	driveRE   = regexp.MustCompile(`^[A-Za-z]:`)
	countKey  = regexp.MustCompile(`^[a-z_]{1,32}$`)
	integerRE = regexp.MustCompile(`^-?[0-9]+$`)
)

// Error is a refusal: its message is the sentence the person reads, without the "Nothing was changed." ending
// the caller adds.
type Error struct{ Sentence string }

func (e *Error) Error() string { return e.Sentence }

func refuse(format string, args ...any) *Error { return &Error{Sentence: fmt.Sprintf(format, args...)} }

// Entry is one member the manifest lists.
type Entry struct {
	Bytes  int64  `json:"bytes"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// Manifest is mach-project.json. Its fields are declared in the order 0.38.1 writes them (sorted), so the
// manifest's bytes are the same as 0.38.1's for the same archive.
//
// No Rest, on purpose: the format is strict. readManifest refuses a manifest with a key it does not know as not an
// archive from MACH, as 0.38.1 did (project_archive.py _manifest); a later format that adds a field raises
// format_version and is refused by name as from a newer MACH.
type Manifest struct {
	Counts        map[string]int `json:"counts"`
	ExportedAt    string         `json:"exported_at"`
	Files         []Entry        `json:"files"`
	Format        string         `json:"format"`
	FormatVersion int            `json:"format_version"`
	MachVersion   *string        `json:"mach_version"`
	ProjectID     string         `json:"project_id"`
}

// Meta is what the caller gives Write besides the members.
type Meta struct {
	MachVersion *string // nil when MACH's version cannot be read: said, not guessed
	ExportedAt  string  // YYYY-MM-DDTHH:MM:SSZ
	ProjectID   string
	Counts      map[string]int
}

// SHA256 is the hex SHA-256 of data.
func SHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Words is a limit as a person reads it: 1 MB, 512 KB, 5 MB.
func Words(size int64) string {
	switch {
	case size >= mib && size%mib == 0:
		return fmt.Sprintf("%d MB", size/mib)
	case size >= kib && size%kib == 0:
		return fmt.Sprintf("%d KB", size/kib)
	}
	return fmt.Sprintf("%d bytes", size)
}

// Shown is a member or file name safe to put in a sentence: printable, one line, not too long.
func Shown(name string) string {
	var b strings.Builder
	n := 0
	for _, r := range name {
		if !unicode.IsPrint(r) || r == '\r' || r == '\n' || r == '\t' {
			r = '?'
		}
		b.WriteRune(r)
		n++
	}
	if n <= 120 {
		return b.String()
	}
	runes := []rune(b.String())
	return string(runes[:117]) + "..."
}

// fold is the key under which two names count as the same on a case-insensitive file system: every rune taken to
// the smallest rune of its case-folding orbit, the equivalence strings.EqualFold uses. (0.38.1 also normalised
// Unicode; a name that is not plain ASCII is refused anyway, so only the manifest's own name could differ.)
func fold(name string) string {
	var b strings.Builder
	for _, r := range name {
		low := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < low {
				low = f
			}
		}
		b.WriteRune(low)
	}
	return b.String()
}

func megabytes(size int64) int64 { return (size + mib - 1) / mib }

// ---- writing ----

// Write makes the archive of files (member name to bytes, the manifest not among them) at target, whole or not at
// all, and returns its manifest. It refuses a name an archive does not hold, a member over its limit, and an
// archive the reader would refuse for its size; a meta that is not well formed is a mistake of the caller's and
// an ordinary error. The same files and meta always give the same bytes.
func (l Limits) Write(target string, files map[string][]byte, meta Meta) (*Manifest, error) {
	if problem := metaProblem(meta.MachVersion, meta.ExportedAt, meta.ProjectID, meta.Counts); problem != "" {
		return nil, fmt.Errorf("archive meta: %s", problem)
	}
	if _, ok := files[ManifestName]; ok {
		return nil, fmt.Errorf("%s is written by the archive, not passed in", ManifestName)
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names)+1 > l.Members {
		return nil, refuse("The project has more than %s files, more than an archive may hold.", thousands(l.Members))
	}
	folded := map[string]string{}
	var total int64
	for _, name := range names {
		data := files[name]
		kind := ""
		if len(name) <= l.Name {
			kind = KindOf(name)
		}
		if kind == "" || name == ManifestName {
			return nil, refuse("%s is not a file a project archive holds.", Shown(name))
		}
		if int64(len(data)) > l.of(kind) {
			return nil, refuse("%s is larger than %s, the most a file in an archive may be.", Shown(name), Words(l.of(kind)))
		}
		if other, ok := folded[fold(name)]; ok {
			return nil, refuse("%s and %s have the same name but for case.", Shown(name), Shown(other))
		}
		folded[fold(name)] = name
		total += int64(len(data))
	}
	manifest := &Manifest{Format: Format, FormatVersion: FormatVersion, MachVersion: meta.MachVersion,
		ExportedAt: meta.ExportedAt, ProjectID: meta.ProjectID, Counts: meta.Counts, Files: []Entry{}}
	for _, name := range names {
		manifest.Files = append(manifest.Files, Entry{Path: name, Bytes: int64(len(files[name])), SHA256: SHA256(files[name])})
	}
	manifestBytes, err := ManifestBytes(manifest)
	if err != nil {
		return nil, err
	}
	if int64(len(manifestBytes)) > l.JSON {
		return nil, refuse("The archive's list of files is larger than %s, more than an archive may hold.", Words(l.JSON))
	}
	total += int64(len(manifestBytes))
	if total > l.Total {
		return nil, refuse("The project is %d MB unpacked, more than the %s an archive may hold. "+
			"Remove design mocks that are no longer needed, then export again.", megabytes(total), Words(l.Total))
	}
	members := map[string][]byte{ManifestName: manifestBytes}
	for name, data := range files {
		members[name] = data
	}
	all := append(slices.Clone(names), ManifestName)
	sort.Strings(all)

	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range all {
		data := members[name]
		packed, err := deflate(data)
		if err != nil {
			return nil, fmt.Errorf("packing %s: %w", name, err)
		}
		if l.bomb(int64(len(data)), int64(len(packed))) {
			return nil, refuse("%s packs so tightly that an archive holding it would be refused as unsafe where it is brought in.", Shown(name))
		}
		header := &zip.FileHeader{Name: name, Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(data),
			CompressedSize64: uint64(len(packed)), UncompressedSize64: uint64(len(data)),
			// Made on a Unix system, a regular file with mode 0644, at 1980-01-01 00:00:00 with no extended time
			// field (Modified is left zero), as 0.38.1 writes every member: the time is the manifest's alone.
			CreatorVersion: 3<<8 | 20, ReaderVersion: 20, ExternalAttrs: 0o100644 << 16, ModifiedDate: 1<<5 | 1}
		out, err := w.CreateRaw(header)
		if err != nil {
			return nil, fmt.Errorf("writing %s into the archive: %w", name, err)
		}
		if _, err := out.Write(packed); err != nil {
			return nil, fmt.Errorf("writing %s into the archive: %w", name, err)
		}
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("finishing the archive: %w", err)
	}
	if int64(buf.Len()) > l.Archive {
		return nil, refuse("The project is %d MB, more than the %s an archive may be. "+
			"Remove design mocks that are no longer needed, then export again.", megabytes(int64(buf.Len())), Words(l.Archive))
	}
	if err := writeWhole(target, buf.Bytes()); err != nil {
		return nil, err
	}
	return manifest, nil
}

// writeWhole puts data at target through a temporary file beside it, never following a link at either name. A
// stale temporary file, or a link in its place, is removed first, never written through.
func writeWhole(target string, data []byte) error {
	temporary := target + ".tmp"
	if info, err := os.Lstat(temporary); err == nil && info.Mode()&os.ModeDir == 0 {
		if err := os.Remove(temporary); err != nil {
			return fmt.Errorf("removing the stale %s: %w", temporary, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("making the folder for %s: %w", target, err)
	}
	f, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("writing %s: %w", target, err)
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temporary, target)
	}
	if err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("writing %s: %w", target, err)
	}
	return nil
}

func deflate(data []byte) ([]byte, error) {
	var out bytes.Buffer
	w, err := flate.NewWriter(&out, 6)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func (l Limits) bomb(size, packed int64) bool {
	return size > l.RatioFloor && size > l.Ratio*max(packed, 1)
}

// ManifestBytes is the manifest as the archive holds it: two-space indent, keys sorted, a final newline.
func ManifestBytes(m *Manifest) ([]byte, error) {
	counts := m.Counts
	if counts == nil {
		counts = map[string]int{}
	}
	copy := *m
	copy.Counts = counts
	if copy.Files == nil {
		copy.Files = []Entry{}
	}
	return Canonical(copy)
}

// Canonical is a value as Product Studio writes every record (studio.canonical): two-space indent, object keys
// sorted, non-ASCII written as itself, a final newline.
func Canonical(v any) ([]byte, error) {
	raw, err := marshal(v)
	if err != nil {
		return nil, err
	}
	value := jsontext.Value(raw)
	if err := value.Canonicalize(); err != nil {
		return nil, err
	}
	if err := value.Indent(jsontext.WithIndent("  ")); err != nil {
		return nil, err
	}
	return append([]byte(value), '\n'), nil
}

// ---- reading ----

// Read checks an archive someone handed over (every check of section 2.3 but content) and returns its manifest,
// its members by name (the manifest not among them) and the SHA-256 of the very bytes it read: the file is read
// once, into memory, so every check and the hash are of the same bytes. A refusal is an *Error.
func (l Limits) Read(source string) (*Manifest, map[string][]byte, string, error) {
	label := Shown(filepath.Base(source))
	if label == "" || label == "." || label == string(filepath.Separator) {
		label = "The file"
	}
	noFile := refuse("There is no file at %s.", Shown(source))
	info, err := os.Lstat(source)
	if err != nil {
		return nil, nil, "", noFile
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, nil, "", unsafe(label, "it is a link to another file")
	}
	if !info.Mode().IsRegular() {
		return nil, nil, "", noFile
	}
	tooLarge := unsafe(label, "it is larger than "+Words(l.Archive))
	if info.Size() > l.Archive {
		return nil, nil, "", tooLarge
	}
	f, err := os.Open(source)
	if err != nil {
		return nil, nil, "", noFile
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, nil, "", noFile // changed between the look and the open: never read through a swapped name
	}
	if opened.Size() > l.Archive {
		return nil, nil, "", tooLarge
	}
	raw, err := io.ReadAll(io.LimitReader(f, l.Archive+1))
	if err != nil {
		return nil, nil, "", noFile
	}
	if int64(len(raw)) > l.Archive {
		return nil, nil, "", tooLarge
	}
	digest := SHA256(raw)
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, nil, "", notOurs(label)
	}
	manifest, members, err := l.readOpen(reader, label)
	if err != nil {
		return nil, nil, "", err
	}
	return manifest, members, digest, nil
}

func unsafe(label, reason string) *Error {
	return refuse("%s is not in a form MACH can read safely: %s.", label, reason)
}

func notOurs(label string) *Error { return refuse("%s is not a project archive from MACH.", label) }

func changed(label, member string) *Error {
	return refuse("%s has been changed since it was exported: %s does not match the archive's own list.", label, Shown(member))
}

func (l Limits) readOpen(r *zip.Reader, label string) (*Manifest, map[string][]byte, error) {
	files := r.File
	if len(files) > l.Members {
		return nil, nil, unsafe(label, "it holds more than "+thousands(l.Members)+" files")
	}
	// The manifest first, under every check the other members get, so an archive from a newer MACH is named as such
	// rather than refused for a member this version does not know.
	var manifests []*zip.File
	for _, f := range files {
		if fold(f.Name) == fold(ManifestName) {
			manifests = append(manifests, f)
		}
	}
	if len(manifests) == 0 {
		return nil, nil, notOurs(label)
	}
	if len(manifests) > 1 {
		return nil, nil, unsafe(label, "two files in it have the same name")
	}
	if manifests[0].Name != ManifestName {
		return nil, nil, notOurs(label)
	}
	if err := l.checkEntry(manifests[0], label); err != nil {
		return nil, nil, err
	}
	data, err := l.readMember(manifests[0], label)
	if err != nil {
		return nil, nil, err
	}
	manifest, err := readManifest(data, label)
	if err != nil {
		return nil, nil, err
	}

	for _, f := range files {
		if err := l.checkName(f, label); err != nil {
			return nil, nil, err
		}
	}
	seen := map[string]bool{}
	for _, f := range files {
		if seen[fold(f.Name)] {
			return nil, nil, unsafe(label, "two files in it have the same name")
		}
		seen[fold(f.Name)] = true
	}
	for _, check := range []func(*zip.File, string) error{checkKind, checkPacking, l.checkDeclared} {
		for _, f := range files {
			if err := check(f, label); err != nil {
				return nil, nil, err
			}
		}
	}
	var total uint64
	for _, f := range files {
		total += f.UncompressedSize64
	}
	if total > uint64(l.Total) {
		return nil, nil, unsafe(label, "it unpacks to more than "+Words(l.Total))
	}
	for _, f := range files {
		if l.bomb(int64(f.UncompressedSize64), int64(f.CompressedSize64)) {
			return nil, nil, unsafe(label, "it unpacks to far more than it holds")
		}
	}
	ordered := slices.Clone(files)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Name < ordered[j].Name })
	members := map[string][]byte{}
	for _, f := range ordered {
		if f.Name == ManifestName {
			continue
		}
		data, err := l.readMember(f, label)
		if err != nil {
			return nil, nil, err
		}
		members[f.Name] = data
	}
	listed := map[string]Entry{}
	for _, entry := range manifest.Files {
		listed[entry.Path] = entry
	}
	every := map[string]bool{}
	for name := range listed {
		every[name] = true
	}
	for name := range members {
		every[name] = true
	}
	names := make([]string, 0, len(every))
	for name := range every {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		entry, isListed := listed[name]
		data, isMember := members[name]
		if !isListed || !isMember || entry.Bytes != int64(len(data)) || entry.SHA256 != SHA256(data) {
			return nil, nil, changed(label, name)
		}
	}
	return manifest, members, nil
}

func (l Limits) checkEntry(f *zip.File, label string) error {
	for _, check := range []func(*zip.File, string) error{l.checkName, checkKind, checkPacking, l.checkDeclared} {
		if err := check(f, label); err != nil {
			return err
		}
	}
	if l.bomb(int64(f.UncompressedSize64), int64(f.CompressedSize64)) {
		return unsafe(label, "it unpacks to far more than it holds")
	}
	return nil
}

func (l Limits) checkName(f *zip.File, label string) error {
	raw := f.Name
	if raw == "" || strings.ContainsRune(raw, 0) {
		return unsafe(label, "a file in it would be written outside the project ("+Shown(raw)+")")
	}
	if strings.HasSuffix(raw, "/") || f.ExternalAttrs&0x10 != 0 {
		return unsafe(label, "it holds a folder or file MACH does not know ("+Shown(raw)+")")
	}
	if strings.Contains(raw, `\`) || strings.HasPrefix(raw, "/") || driveRE.MatchString(raw) {
		return unsafe(label, "a file in it would be written outside the project ("+Shown(raw)+")")
	}
	for _, part := range strings.Split(raw, "/") {
		if part == "" || part == "." || part == ".." {
			return unsafe(label, "a file in it would be written outside the project ("+Shown(raw)+")")
		}
	}
	if len(raw) > l.Name || !nameChars.MatchString(raw) || KindOf(raw) == "" {
		return unsafe(label, "it holds a folder or file MACH does not know ("+Shown(raw)+")")
	}
	return nil
}

// checkKind: only a regular file. No file type recorded (a mode of 0, or permission bits only, as some writers
// leave it) or a regular file; a link or any other type refuses.
func checkKind(f *zip.File, label string) error {
	mode := f.ExternalAttrs >> 16
	switch mode & 0o170000 {
	case 0, 0o100000:
		return nil
	case 0o120000:
		return unsafe(label, "it holds a link to another file")
	}
	return unsafe(label, "it holds a folder or file MACH does not know ("+Shown(f.Name)+")")
}

func checkPacking(f *zip.File, label string) error {
	if f.Flags&0x1 != 0 {
		return unsafe(label, "it is encrypted")
	}
	if f.Method != zip.Store && f.Method != zip.Deflate {
		return unsafe(label, "a file in it is packed in a way MACH does not read ("+Shown(f.Name)+")")
	}
	return nil
}

func (l Limits) checkDeclared(f *zip.File, label string) error {
	limit := l.LimitOf(f.Name)
	if f.UncompressedSize64 > uint64(limit) {
		return unsafe(label, "a file in it is larger than "+Words(limit)+" ("+Shown(f.Name)+")")
	}
	return nil
}

// readMember reads one member into memory, never more than its limit plus one byte; a size or checksum that
// disagrees with what the archive declares refuses.
func (l Limits) readMember(f *zip.File, label string) ([]byte, error) {
	limit := l.LimitOf(f.Name)
	damaged := unsafe(label, "a file in it is damaged ("+Shown(f.Name)+")")
	rc, err := f.Open()
	if err != nil {
		return nil, damaged
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if int64(len(data)) > limit {
		return nil, unsafe(label, "a file in it is larger than "+Words(limit)+" ("+Shown(f.Name)+")")
	}
	if err != nil {
		return nil, damaged
	}
	// One read past the end makes the reader check the size and checksum it was given.
	var extra [1]byte
	n, err := rc.Read(extra[:])
	if n > 0 || (err != nil && err != io.EOF) || uint64(len(data)) != f.UncompressedSize64 {
		return nil, damaged
	}
	return data, nil
}

// readManifest is the manifest's own shape. A newer format is named; anything else that is not this format is
// not an archive MACH made.
func readManifest(data []byte, label string) (*Manifest, error) {
	ours := notOurs(label)
	var members map[string]jsontext.Value
	if err := unmarshal(data, &members); err != nil || members == nil {
		return nil, ours
	}
	var format string
	if unmarshal(members["format"], &format) != nil || format != Format {
		return nil, ours
	}
	version, ok := integer(members["format_version"])
	if !ok {
		return nil, ours
	}
	if version > FormatVersion {
		return nil, refuse("%s was made by a newer MACH (archive format %d). Update MACH here, then import it again.", label, version)
	}
	if version < 1 {
		return nil, ours
	}
	want := []string{"counts", "exported_at", "files", "format", "format_version", "mach_version", "project_id"}
	if len(members) != len(want) {
		return nil, ours
	}
	for _, key := range want {
		if _, ok := members[key]; !ok {
			return nil, ours
		}
	}
	var machVersion *string
	if members["mach_version"].Kind() != 'n' {
		var text string
		if unmarshal(members["mach_version"], &text) != nil {
			return nil, ours
		}
		machVersion = &text
	}
	var exportedAt, projectID string
	if unmarshal(members["exported_at"], &exportedAt) != nil || unmarshal(members["project_id"], &projectID) != nil {
		return nil, ours
	}
	var rawCounts map[string]jsontext.Value
	if unmarshal(members["counts"], &rawCounts) != nil || rawCounts == nil {
		return nil, ours
	}
	counts := map[string]int{}
	for key, value := range rawCounts {
		n, ok := integer(value)
		if !ok || n < 0 || n > 1_000_000_000 {
			return nil, ours
		}
		counts[key] = int(n)
	}
	if metaProblem(machVersion, exportedAt, projectID, counts) != "" {
		return nil, ours
	}
	var rawFiles []map[string]jsontext.Value
	if unmarshal(members["files"], &rawFiles) != nil {
		return nil, ours
	}
	manifest := &Manifest{Format: format, FormatVersion: int(version), MachVersion: machVersion, ExportedAt: exportedAt,
		ProjectID: projectID, Counts: counts, Files: []Entry{}}
	paths := map[string]bool{}
	for _, entry := range rawFiles {
		var path, digest string
		size, sizeOK := integer(entry["bytes"])
		if len(entry) != 3 || unmarshal(entry["path"], &path) != nil || !sizeOK || size < 0 || size > 1_000_000_000 ||
			unmarshal(entry["sha256"], &digest) != nil || !HexRE.MatchString(digest) {
			return nil, ours
		}
		if paths[path] || path == ManifestName {
			return nil, changed(label, path)
		}
		paths[path] = true
		manifest.Files = append(manifest.Files, Entry{Path: path, Bytes: size, SHA256: digest})
	}
	return manifest, nil
}

// integer reads a JSON whole number; a fraction, a bool or anything else is not one.
func integer(v jsontext.Value) (int64, bool) {
	text := strings.TrimSpace(string(v))
	if !integerRE.MatchString(text) {
		return 0, false
	}
	n, err := strconv.ParseInt(text, 10, 64)
	return n, err == nil
}

func metaProblem(machVersion *string, exportedAt, projectID string, counts map[string]int) string {
	if machVersion != nil && (*machVersion == "" || len(*machVersion) > 64) {
		return "mach_version must be a short string or null."
	}
	if !exportedAtRE.MatchString(exportedAt) {
		return "exported_at must be YYYY-MM-DDTHH:MM:SSZ."
	}
	if !projectRE.MatchString(projectID) {
		return "project_id is not a project's ID."
	}
	if len(counts) > 32 {
		return "counts must map short names to whole numbers."
	}
	for key, value := range counts {
		if !countKey.MatchString(key) || value < 0 || value > 1_000_000_000 {
			return "counts must map short names to whole numbers."
		}
	}
	return ""
}

func thousands(n int) string {
	text := strconv.Itoa(n)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}
