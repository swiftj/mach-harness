package archive

import (
	"archive/zip"
	"bytes"
	"encoding/json/v2"
	"errors"
	"hash/crc32"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	spec  = "workspace/specs/slices/SLICE-001-invite.md"
	slice = "workspace/product/slices/SLICE-001.json"
)

var mock = "workspace/product/mocks/SLICE-001/" + strings.Repeat("a", 64) + ".png"

func version(v string) *string { return &v }

func meta() Meta {
	return Meta{MachVersion: version("0.24.0"), ExportedAt: "2026-11-24T13:06:00Z", ProjectID: "team-space",
		Counts: map[string]int{"epics": 1, "slices": 1, "principles": 0, "needs": 0, "ideas": 0, "prds": 0, "designs": 0, "mocks": 0}}
}

func sample() map[string][]byte {
	return map[string][]byte{
		"facts.json":                             []byte("{\"schema_version\": 1}\n"),
		"workspace/product/project.json":         []byte("{\"project_id\": \"team-space\"}\n"),
		"workspace/product/epics/EPIC-001.json":  []byte("{\"epic_id\": \"EPIC-001\"}\n"),
		slice:                                    []byte("{\"slice_id\": \"SLICE-001\"}\n"),
		"workspace/product/intents/SLICE-001.md": []byte("# Intent: invite a teammate\n\nWhy it matters \u2014 a note.\n"),
		spec:                                     []byte("# SLICE-001: Invite a teammate\n"),
		"workspace/product/principles.json":      []byte("{}\n"),
		"workspace/product/needs.json":           []byte("{}\n"),
		mock:                                     []byte("\x89PNG\r\n\x1a\nnot really"),
		"workspace/product/ideas/IDEA-001.json":  []byte("{}\n"),
		"workspace/product/ideas/IDEA-001.lookups.json":          []byte("{}\n"),
		"workspace/product/ideas/IDEA-001.map.json":              []byte("{}\n"),
		"workspace/product/briefs/IDEA-001.md":                   []byte("# Brief\n"),
		"workspace/product/briefs/IDEA-001.case.md":              []byte("# Case\n"),
		"workspace/product/prds/PRD-01/prd.json":                 []byte("{}\n"),
		"workspace/product/prds/PRD-01/map.json":                 []byte("{}\n"),
		"workspace/product/prds/PRD-01/document.md":              []byte("# PRD\n"),
		"workspace/product/prds/PRD-01/answers/invite-flow.json": []byte("{}\n"),
		"workspace/product/designs/DES-01/import.json":           []byte("{}\n"),
		"workspace/product/designs/DES-01/map.json":              []byte("{}\n"),
		"workspace/product/designs/DES-01/design.txt":            []byte("Design\n"),
	}
}

func manifestFor(members map[string][]byte, change func(map[string]any)) []byte {
	var files []map[string]any
	names := sortedKeys(members)
	for _, name := range names {
		files = append(files, map[string]any{"path": name, "bytes": len(members[name]), "sha256": SHA256(members[name])})
	}
	m := map[string]any{"format": Format, "format_version": FormatVersion, "mach_version": "0.24.0",
		"exported_at": "2026-11-24T13:06:00Z", "project_id": "team-space", "counts": meta().Counts, "files": files}
	if change != nil {
		change(m)
	}
	data, _ := json.Marshal(m)
	return data
}

func sortedKeys(m map[string][]byte) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// entry is one raw member of a hand-built archive.
type entry struct {
	name   string
	data   []byte
	header func(*zip.FileHeader)
	raw    bool // write data as given, with the header's sizes and checksum as set
}

// hostile builds an archive by hand: the manifest (true to the members unless given), then the members, then
// extra raw entries.
func hostile(t *testing.T, members map[string][]byte, manifest []byte, extra ...entry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "in.zip")
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	add := func(e entry) {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(0o644)
		if e.header != nil {
			e.header(h)
		}
		if e.raw {
			out, err := w.CreateRaw(h)
			if err != nil {
				t.Fatal(err)
			}
			out.Write(e.data)
			return
		}
		out, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		out.Write(e.data)
	}
	if manifest == nil {
		manifest = manifestFor(members, nil)
	}
	if len(manifest) > 0 {
		add(entry{name: ManifestName, data: manifest})
	}
	for _, name := range sortedKeys(members) {
		add(entry{name: name, data: members[name]})
	}
	for _, e := range extra {
		add(e)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func refused(t *testing.T, l Limits, path, sentence string) {
	t.Helper()
	_, _, _, err := l.Read(path)
	var refusal *Error
	if !errors.As(err, &refusal) {
		t.Fatalf("not refused: %v", err)
	}
	if refusal.Sentence != sentence {
		t.Fatalf("refused with\n  %q\nwant\n  %q", refusal.Sentence, sentence)
	}
}

func unsafeSaid(reason string) string {
	return "in.zip is not in a form MACH can read safely: " + reason + "."
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()
	target := filepath.Join(t.TempDir(), "out.zip")
	files := sample()
	manifest, err := Default().Write(target, files, meta())
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Format != "mach-project-archive" || manifest.FormatVersion != 1 || manifest.ProjectID != "team-space" {
		t.Fatalf("manifest: %+v", manifest)
	}
	var paths []string
	for _, e := range manifest.Files {
		paths = append(paths, e.Path)
	}
	if strings.Join(paths, ",") != strings.Join(sortedKeys(files), ",") {
		t.Fatalf("listed %v", paths)
	}
	read, members, digest, err := Default().Read(target)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(target)
	if digest != SHA256(data) {
		t.Fatal("the digest is not of the bytes read")
	}
	if !maps.EqualFunc(members, files, bytes.Equal) {
		t.Fatal("members differ")
	}
	if *read.MachVersion != "0.24.0" || read.ExportedAt != manifest.ExportedAt || len(read.Files) != len(manifest.Files) {
		t.Fatalf("read back %+v", read)
	}
	if _, err := os.Stat(target + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("the temporary file is left")
	}
	want, _ := ManifestBytes(manifest)
	r, _ := zip.OpenReader(target)
	defer r.Close()
	for _, f := range r.File {
		if f.Name == ManifestName {
			rc, _ := f.Open()
			got := new(bytes.Buffer)
			got.ReadFrom(rc)
			rc.Close()
			if !bytes.Equal(got.Bytes(), want) {
				t.Fatalf("manifest bytes:\n%s\nwant\n%s", got, want)
			}
		}
	}
}

func TestTheSameInputGivesTheSameBytes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first, second := filepath.Join(dir, "a.zip"), filepath.Join(dir, "b.zip")
	if _, err := Default().Write(first, sample(), meta()); err != nil {
		t.Fatal(err)
	}
	if _, err := Default().Write(second, sample(), meta()); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(first)
	b, _ := os.ReadFile(second)
	if !bytes.Equal(a, b) {
		t.Fatal("two writes of the same input differ")
	}
	r, _ := zip.OpenReader(first)
	defer r.Close()
	if r.Comment != "" {
		t.Fatal("a comment was written")
	}
	var names []string
	for _, f := range r.File {
		names = append(names, f.Name)
		if f.Method != zip.Deflate || f.ExternalAttrs>>16 != 0o100644 || len(f.Extra) != 0 || f.Comment != "" {
			t.Fatalf("%s: method %d, mode %o, extra %d", f.Name, f.Method, f.ExternalAttrs>>16, len(f.Extra))
		}
		if f.ModifiedDate != 1<<5|1 || f.ModifiedTime != 0 {
			t.Fatalf("%s is not dated 1980-01-01 00:00:00", f.Name)
		}
	}
	want := append(sortedKeys(sample()), ManifestName)
	sort.Strings(want)
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("members in order %v", names)
	}
	later := meta()
	later.ExportedAt = "2026-11-24T13:07:00Z"
	third := filepath.Join(dir, "c.zip")
	Default().Write(third, sample(), later)
	c, _ := os.ReadFile(third)
	if bytes.Equal(a, c) {
		t.Fatal("another time gave the same bytes")
	}
}

func TestAMemberAtItsLimitIsWrittenAndReadOneByteMoreIsRefused(t *testing.T) {
	t.Parallel()
	l := Default()
	for _, name := range []string{spec, "workspace/product/prds/PRD-01/document.md", slice} {
		limit := l.LimitOf(name)
		target := filepath.Join(t.TempDir(), "out.zip")
		at := bytes.Repeat([]byte("x"), int(limit))
		if _, err := l.Write(target, map[string][]byte{name: at}, meta()); err != nil {
			t.Fatal(err)
		}
		_, members, _, err := l.Read(target)
		if err != nil || !bytes.Equal(members[name], at) {
			t.Fatalf("%s at its limit: %v", name, err)
		}
		_, err = l.Write(target, map[string][]byte{name: append(at, 'x')}, meta())
		var refusal *Error
		if !errors.As(err, &refusal) || refusal.Sentence != name+" is larger than "+Words(limit)+", the most a file in an archive may be." {
			t.Fatalf("one byte more: %v", err)
		}
		if _, members, _, _ := l.Read(target); !bytes.Equal(members[name], at) {
			t.Fatal("the earlier archive was touched")
		}
	}
	if Words(l.Document) != "512 KB" {
		t.Fatal(Words(l.Document))
	}
}

func TestANameNoPatternMatchesIsRefusedAndNothingIsWritten(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, name := range []string{"notes.txt", "workspace/../x.json", "workspace/product/slices/slice-001.json", ManifestName} {
		_, err := Default().Write(filepath.Join(dir, "out.zip"), map[string][]byte{name: []byte("{}")}, meta())
		if name == ManifestName {
			if err == nil {
				t.Fatal("the manifest was passed in")
			}
			continue
		}
		var refusal *Error
		if !errors.As(err, &refusal) || refusal.Sentence != name+" is not a file a project archive holds." {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("written: %v", entries)
	}
	bad := meta()
	bad.ExportedAt = "yesterday"
	if _, err := Default().Write(filepath.Join(dir, "out.zip"), sample(), bad); err == nil {
		t.Fatal("a bad time was accepted")
	}
	none := meta()
	none.MachVersion = nil
	target := filepath.Join(dir, "none.zip")
	if _, err := Default().Write(target, sample(), none); err != nil {
		t.Fatal(err)
	}
	if read, _, _, err := Default().Read(target); err != nil || read.MachVersion != nil {
		t.Fatalf("mach_version not null: %v", err)
	}
}

func TestTwoNamesEqualButForCaseAreRefused(t *testing.T) {
	t.Parallel()
	lower := "workspace/product/briefs/IDEA-001.md"
	upper := "workspace/product/briefs/IDEA-001.MD"
	// The second is no name an archive holds, so it is refused for that; a true case clash is between two names
	// that both match, which only the manifest's own name can be. Write sees the clash through fold.
	if fold(lower) != fold(strings.ToUpper(lower)) {
		t.Fatal("fold differs by case")
	}
	_, err := Default().Write(filepath.Join(t.TempDir(), "out.zip"), map[string][]byte{lower: nil, upper: nil}, meta())
	if err == nil {
		t.Fatal("not refused")
	}
}

func TestAnArchiveOverItsSizeOrTotalIsRefusedAndLeavesNoFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	small := Default()
	small.Archive = 1000
	random := make([]byte, 600*1024)
	for i := range random {
		random[i] = byte(i*7919 + i/13)
	}
	_, err := small.Write(filepath.Join(dir, "out.zip"), map[string][]byte{spec: random}, meta())
	var refusal *Error
	if !errors.As(err, &refusal) || !strings.HasPrefix(refusal.Sentence, "The project is 1 MB, more than the 1000 bytes an archive may be.") {
		t.Fatalf("size: %v", err)
	}
	tight := Default()
	tight.Total = 2 * mib
	_, err = tight.Write(filepath.Join(dir, "out.zip"), map[string][]byte{spec: bytes.Repeat([]byte("a"), mib), slice: bytes.Repeat([]byte("b"), mib),
		"workspace/product/intents/SLICE-001.md": bytes.Repeat([]byte("c"), 900*1024)}, meta())
	if !errors.As(err, &refusal) || refusal.Sentence != "The project is 3 MB unpacked, more than the 2 MB an archive may hold. "+
		"Remove design mocks that are no longer needed, then export again." {
		t.Fatalf("total: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("left: %v", entries)
	}
}

func TestAMemberTheReaderWouldCallABombIsRefused(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tight := Default()
	tight.Markdown = 8 * mib
	_, err := tight.Write(filepath.Join(dir, "out.zip"), map[string][]byte{spec: bytes.Repeat([]byte("a"), 4*mib)}, meta())
	if err == nil || !strings.Contains(err.Error(), "packs so tightly") {
		t.Fatalf("not refused: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("left: %v", entries)
	}
}

func TestAStaleTemporaryFileOrLinkIsReplacedNotFollowed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	elsewhere := filepath.Join(dir, "elsewhere")
	os.WriteFile(elsewhere, []byte("keep"), 0o644)
	target := filepath.Join(dir, "out.zip")
	if err := os.Symlink(elsewhere, target+".tmp"); err != nil {
		t.Skip("no symbolic links here")
	}
	if _, err := Default().Write(target, sample(), meta()); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(elsewhere); string(data) != "keep" {
		t.Fatal("the link was followed")
	}
	if _, err := os.Lstat(target + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("the temporary name is left")
	}
}

func TestReadingTheFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.zip")
	refused(t, Default(), missing, "There is no file at "+missing+".")
	refused(t, Default(), dir, "There is no file at "+dir+".")

	good := hostile(t, sample(), nil)
	link := filepath.Join(filepath.Dir(good), "link.zip")
	if os.Symlink(good, link) == nil {
		refused(t, Default(), link, "link.zip is not in a form MACH can read safely: it is a link to another file.")
	}
	small := Default()
	small.Archive = 100
	refused(t, small, good, unsafeSaid("it is larger than 100 bytes"))

	notZip := filepath.Join(dir, "in.zip")
	os.WriteFile(notZip, []byte("not a zip at all"), 0o644)
	refused(t, Default(), notZip, "in.zip is not a project archive from MACH.")
}

func TestTheManifest(t *testing.T) {
	t.Parallel()
	refused(t, Default(), hostile(t, sample(), []byte{}), "in.zip is not a project archive from MACH.")
	refused(t, Default(), hostile(t, map[string][]byte{"MACH-PROJECT.JSON": manifestFor(sample(), nil)}, []byte{}),
		"in.zip is not a project archive from MACH.")
	for name, manifest := range map[string][]byte{
		"not JSON":       []byte("{"),
		"a list":         []byte("[]"),
		"another format": manifestFor(sample(), func(m map[string]any) { m["format"] = "zip" }),
		"no version":     manifestFor(sample(), func(m map[string]any) { delete(m, "format_version") }),
		"a bool version": manifestFor(sample(), func(m map[string]any) { m["format_version"] = true }),
		"version zero":   manifestFor(sample(), func(m map[string]any) { m["format_version"] = 0 }),
		"a key too many": manifestFor(sample(), func(m map[string]any) { m["extra"] = 1 }),
		"a bad time":     manifestFor(sample(), func(m map[string]any) { m["exported_at"] = "2026-11-24" }),
		"a bad project":  manifestFor(sample(), func(m map[string]any) { m["project_id"] = "Team Space" }),
		"bad counts":     manifestFor(sample(), func(m map[string]any) { m["counts"] = map[string]any{"Epics": 1} }),
		"a bad entry":    manifestFor(sample(), func(m map[string]any) { m["files"] = []any{map[string]any{"path": "facts.json"}} }),
	} {
		t.Run(name, func(t *testing.T) {
			refused(t, Default(), hostile(t, sample(), manifest), "in.zip is not a project archive from MACH.")
		})
	}
	refused(t, Default(), hostile(t, sample(), manifestFor(sample(), func(m map[string]any) { m["format_version"] = 2 })),
		"in.zip was made by a newer MACH (archive format 2). Update MACH here, then import it again.")
	future := sample()
	future["workspace/product/roadmap.json"] = []byte("{}")
	refused(t, Default(), hostile(t, future, manifestFor(future, func(m map[string]any) { m["format_version"] = 7 })),
		"in.zip was made by a newer MACH (archive format 7). Update MACH here, then import it again.")
}

func TestMemberNames(t *testing.T) {
	t.Parallel()
	few := Default()
	few.Members = 5
	refused(t, few, hostile(t, sample(), nil), unsafeSaid("it holds more than 5 files"))
	for _, name := range []string{"../x.json", "/etc/x.json", "workspace/../../x.json", `workspace/product/slices/..\x.json`, "C:/x.json",
		"workspace//product/project.json", "./facts.json"} {
		refused(t, Default(), hostile(t, sample(), nil, entry{name: name, data: []byte("{}")}),
			unsafeSaid("a file in it would be written outside the project ("+name+")"))
	}
	refused(t, Default(), hostile(t, sample(), nil, entry{name: "facts.json\x00workspace", data: []byte("{}")}),
		unsafeSaid("a file in it would be written outside the project (facts.json?workspace)"))
	for _, name := range []string{"notes.txt", "workspace/product/slices/SLICE-1.json", "workspace/product/project.JSON",
		"workspace/specs/slices/SLICE-001-Invite.md", "workspace/product/mocks/SLICE-001/" + strings.Repeat("a", 64) + ".gif"} {
		refused(t, Default(), hostile(t, sample(), nil, entry{name: name, data: []byte("{}")}),
			unsafeSaid("it holds a folder or file MACH does not know ("+name+")"))
	}
	refused(t, Default(), hostile(t, sample(), nil, entry{name: "workspace/product/", data: nil}),
		unsafeSaid("it holds a folder or file MACH does not know (workspace/product/)"))
	members := sample()
	delete(members, "workspace/product/project.json")
	refused(t, Default(), hostile(t, members, manifestFor(sample(), nil), entry{name: "workspace/product/project.json",
		data: sample()["workspace/product/project.json"], header: func(h *zip.FileHeader) { h.ExternalAttrs |= 0x10 }}),
		unsafeSaid("it holds a folder or file MACH does not know (workspace/product/project.json)"))
}

func TestTwoMembersWithTheSameName(t *testing.T) {
	t.Parallel()
	refused(t, Default(), hostile(t, sample(), nil, entry{name: spec, data: []byte("again")}), unsafeSaid("two files in it have the same name"))
	refused(t, Default(), hostile(t, sample(), nil, entry{name: ManifestName, data: manifestFor(sample(), nil)}), unsafeSaid("two files in it have the same name"))
}

func TestMemberKindsAndPacking(t *testing.T) {
	t.Parallel()
	members := sample()
	delete(members, spec)
	all := manifestFor(sample(), nil)
	refused(t, Default(), hostile(t, members, all, entry{name: spec, data: sample()[spec], header: func(h *zip.FileHeader) { h.ExternalAttrs = 0o120777 << 16 }}),
		unsafeSaid("it holds a link to another file"))
	refused(t, Default(), hostile(t, members, all, entry{name: spec, data: sample()[spec], header: func(h *zip.FileHeader) { h.ExternalAttrs = 0o010644 << 16 }}),
		unsafeSaid("it holds a folder or file MACH does not know ("+spec+")"))
	plain := hostile(t, members, all, entry{name: spec, data: sample()[spec], header: func(h *zip.FileHeader) { h.ExternalAttrs = 0 }})
	if _, read, _, err := Default().Read(plain); err != nil || string(read[spec]) != string(sample()[spec]) {
		t.Fatalf("a member with no mode: %v", err)
	}
	refused(t, Default(), hostile(t, members, all, entry{name: spec, data: sample()[spec], header: func(h *zip.FileHeader) { h.Flags |= 1 }}),
		unsafeSaid("it is encrypted"))
	refused(t, Default(), hostile(t, members, all, entry{name: spec, data: sample()[spec], raw: true, header: func(h *zip.FileHeader) {
		h.Method = 12
		h.CRC32 = crc32.ChecksumIEEE(sample()[spec])
		h.CompressedSize64, h.UncompressedSize64 = uint64(len(sample()[spec])), uint64(len(sample()[spec]))
	}}), unsafeSaid("a file in it is packed in a way MACH does not read ("+spec+")"))
}

func TestMemberSizes(t *testing.T) {
	t.Parallel()
	members := sample()
	delete(members, spec)
	all := manifestFor(sample(), nil)
	stored := func(data []byte, declared uint64) entry {
		return entry{name: spec, data: data, raw: true, header: func(h *zip.FileHeader) {
			h.Method = zip.Store
			h.CRC32 = crc32.ChecksumIEEE(data)
			h.CompressedSize64, h.UncompressedSize64 = uint64(len(data)), declared
		}}
	}
	refused(t, Default(), hostile(t, members, all, stored(sample()[spec], 2*mib)), unsafeSaid("a file in it is larger than 1 MB ("+spec+")"))
	refused(t, Default(), hostile(t, members, all, stored(sample()[spec], uint64(len(sample()[spec]))-3)), unsafeSaid("a file in it is damaged ("+spec+")"))
	refused(t, Default(), hostile(t, members, all, stored(sample()[spec], uint64(len(sample()[spec]))+3)), unsafeSaid("a file in it is damaged ("+spec+")"))

	at := bytes.Repeat([]byte("x"), mib)
	exact := sample()
	exact[spec] = at
	if _, read, _, err := Default().Read(hostile(t, exact, nil)); err != nil || !bytes.Equal(read[spec], at) {
		t.Fatalf("at the limit: %v", err)
	}
	over := sample()
	over[spec] = append(at, 'x')
	refused(t, Default(), hostile(t, over, nil), unsafeSaid("a file in it is larger than 1 MB ("+spec+")"))
	big := manifestFor(sample(), func(m map[string]any) { m["mach_version"] = strings.Repeat("v", 64) })
	big = append(big, bytes.Repeat([]byte(" "), mib)...)
	refused(t, Default(), hostile(t, sample(), big), unsafeSaid("a file in it is larger than 1 MB ("+ManifestName+")"))

	tight := Default()
	tight.Total = 100
	refused(t, tight, hostile(t, sample(), nil), unsafeSaid("it unpacks to more than 100 bytes"))
	bomb := sample()
	bomb[spec] = bytes.Repeat([]byte("a"), mib)
	loose := Default()
	loose.RatioFloor = 1000
	refused(t, loose, hostile(t, bomb, nil), unsafeSaid("it unpacks to far more than it holds"))
}

func TestTheManifestsListMustMatch(t *testing.T) {
	t.Parallel()
	changedSpec := sample()
	changedSpec[spec] = []byte("# SLICE-001: Invite a teammate!\n")
	refused(t, Default(), hostile(t, changedSpec, manifestFor(sample(), nil)),
		"in.zip has been changed since it was exported: "+spec+" does not match the archive's own list.")
	added := sample()
	added["workspace/product/briefs/IDEA-002.md"] = []byte("# Brief\n")
	refused(t, Default(), hostile(t, added, manifestFor(sample(), nil)),
		"in.zip has been changed since it was exported: workspace/product/briefs/IDEA-002.md does not match the archive's own list.")
	removed := sample()
	delete(removed, slice)
	refused(t, Default(), hostile(t, removed, manifestFor(sample(), nil)),
		"in.zip has been changed since it was exported: "+slice+" does not match the archive's own list.")
}

// An archive MACH 0.38.1 exported (testdata/lending-0381.zip: two epics, three slices, two of them ready, a
// principle) reads here, member for member.
func TestAnArchive0381ExportedReadsHere(t *testing.T) {
	t.Parallel()
	manifest, members, digest, err := Default().Read(filepath.Join("testdata", "lending-0381.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if manifest.ProjectID != "lending" || manifest.Counts["slices"] != 3 || manifest.Counts["epics"] != 2 || len(manifest.Files) != 12 {
		t.Fatalf("manifest: %+v", manifest)
	}
	for _, name := range []string{FactsName, "workspace/product/project.json", "workspace/specs/slices/SLICE-002-invite-teammate.md"} {
		if len(members[name]) == 0 {
			t.Fatalf("%s is missing", name)
		}
	}
	if len(digest) != 64 {
		t.Fatal(digest)
	}
	// Written again here, the same members come out under the same names, and the manifest lists them the same.
	target := filepath.Join(t.TempDir(), "again.zip")
	again, err := Default().Write(target, members, Meta{MachVersion: manifest.MachVersion, ExportedAt: manifest.ExportedAt,
		ProjectID: manifest.ProjectID, Counts: manifest.Counts})
	if err != nil {
		t.Fatal(err)
	}
	if !equalEntries(again.Files, manifest.Files) {
		t.Fatal("the manifest lists them differently")
	}
	_, back, _, err := Default().Read(target)
	if err != nil || !maps.EqualFunc(back, members, bytes.Equal) {
		t.Fatalf("read back: %v", err)
	}
	// The manifest written here is byte for byte the one 0.38.1 wrote for the same archive.
	r, err := zip.OpenReader(filepath.Join("testdata", "lending-0381.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Name != ManifestName {
			continue
		}
		rc, _ := f.Open()
		written := new(bytes.Buffer)
		written.ReadFrom(rc)
		rc.Close()
		if mine, err := ManifestBytes(manifest); err != nil || !bytes.Equal(mine, written.Bytes()) {
			t.Fatalf("manifest differs:\n%s\n0.38.1 wrote:\n%s", mine, written)
		}
	}
}

func equalEntries(a, b []Entry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestPatterns(t *testing.T) {
	t.Parallel()
	for name, kind := range map[string]string{
		ManifestName: "json", FactsName: "json", spec: "markdown", mock: "mock", slice: "json",
		"workspace/product/prds/PRD-01/document.txt": "document", "workspace/product/designs/DES-12/design.md": "document",
		"workspace/product/prds/PRD-01/answers/a-b.json": "json", "workspace/product/ideas/IDEA-0012.map.json": "json",
		"workspace/product/ideas/IDEA-01.json": "", "workspace/specs/slices/SLICE-001.md": "", "workspace/product/mocks/SLICE-001/x.png": "",
	} {
		if got := KindOf(name); got != kind {
			t.Errorf("%s: %q, want %q", name, got, kind)
		}
	}
}
