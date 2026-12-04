package setup

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"mach/internal/refusal"
	"mach/internal/store"
)

// Manifest is the install record, .factory/.mach-manifest.json, in the shape 0.38.1's installer wrote it. This package
// is its one writer; the doctor reads version, files and programs[.factory/bin/mach].source.
type Manifest struct {
	Version     string                   `json:"version"`
	InstalledAt string                   `json:"installed_at,omitzero"`
	UpdatedAt   string                   `json:"updated_at,omitzero"`
	Components  []string                 `json:"components"`
	Files       map[string]string        `json:"files"`  // path in the project -> SHA-256 of what was written
	Blocks      map[string]BlockRecord   `json:"blocks"` // file -> whether MACH created it for its section
	Settings    string                   `json:"settings,omitzero"`
	Source      *SourceRecord            `json:"source,omitzero"`
	Said        []string                 `json:"said,omitzero"` // one-time notes already given in this project
	Programs    map[string]ProgramRecord `json:"programs,omitzero"`
	Rest        store.Rest               `json:"-"`
}

// BlockRecord is one file MACH keeps a section in.
type BlockRecord struct {
	Created bool       `json:"created"`
	Rest    store.Rest `json:"-"`
}

// SourceRecord says where this MACH came from and how it was checked (install.sh says so in MACH_INSTALL_SOURCE and
// MACH_INSTALL_CHECKED; never a local path).
type SourceRecord struct {
	From    string     `json:"from"`
	Checked string     `json:"checked"`
	Rest    store.Rest `json:"-"`
}

// ProgramRecord is which release a program in .factory/bin came from, from where, and what was checked.
type ProgramRecord struct {
	Version string     `json:"version"`
	Asset   string     `json:"asset,omitzero"`
	Source  string     `json:"source"`
	Checked string     `json:"checked"`
	Rest    store.Rest `json:"-"`
}

// Settings values: everything kept out of Git, or the project's settings left for Git (--share-settings).
const (
	personal = "personal"
	shared   = "shared"
)

// readManifest is the project's install record; found is false when there is none. A record that is not JSON is
// refused, since an install over it could not tell what it owns.
func readManifest(project string) (m *Manifest, found bool, err error) {
	m = &Manifest{}
	path := filepath.Join(project, filepath.FromSlash(ManifestPath))
	found, err = store.ReadOr(path, m)
	if err != nil {
		return nil, false, refusal.Newf("bad-manifest", "%s cannot be read as MACH's install record.", ManifestPath).
			Then("Fix or delete it, then run this again.")
	}
	if m.Files == nil {
		m.Files = map[string]string{}
	}
	if m.Blocks == nil {
		m.Blocks = map[string]BlockRecord{}
	}
	return m, found, nil
}

func writeManifest(project string, m *Manifest) error {
	return store.Write(filepath.Join(project, filepath.FromSlash(ManifestPath)), m)
}

func sha(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// fileSHA is the SHA-256 of a file in the project; ok is false when it is not a readable regular file.
func fileSHA(project, dest string) (string, bool) {
	p := filepath.Join(project, filepath.FromSlash(dest))
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", false
	}
	return sha(data), true
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// place puts a file in the project whole: a new file moved into place, never the old one rewritten (macOS remembers a
// program's code signature by file, and stops a program whose file was overwritten). Unlike a record it is not synced
// to the disk first: an install writes a hundred files, a sync each makes it take seconds, and an install cut short is
// finished by running it again.
func place(path string, data []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// isPythonScript reports whether a file is a Python script ("#!" and python on its first line): the installer MACH
// 0.38 left at .factory/bin/mach. It is never run to ask its version.
func isPythonScript(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 128)
	n, _ := f.Read(head)
	line, _, _ := strings.Cut(string(head[:n]), "\n")
	return strings.HasPrefix(line, "#!") && strings.Contains(line, "python")
}
