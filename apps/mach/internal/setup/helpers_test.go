package setup

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"

	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/testkit"
)

const repoRoot = "../../../.."

var (
	fillOnce sync.Once
	filled   string
	fillErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if filled != "" {
		os.RemoveAll(filled)
	}
	os.Exit(code)
}

// carried is what a filled build carries, filled once for the test process from this repository through Fill.
func carried(t testing.TB) fs.FS {
	t.Helper()
	fillOnce.Do(func() {
		if filled, fillErr = os.MkdirTemp("", "mach-setup-files-"); fillErr == nil {
			fillErr = Fill(repoRoot, filled)
		}
	})
	if fillErr != nil {
		t.Fatal(fillErr)
	}
	return os.DirFS(filled)
}

// world is a scratch project and a mach of one version, built to install itself into it.
type world struct {
	t    testing.TB
	p    *testkit.Project
	n    Needs
	self string
}

// stand-in programs are shell scripts, so these tests run where sh does.
func needsShell(t testing.TB) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in programs are shell scripts")
	}
}

// machScript is a stand-in mach of version: it answers `version` (and anything else) with its version, as JSON with
// --json and as "mach <version>" without, and records each command in the file named by MACH_TEST_LOG with where it
// came from.
func machScript(version string) string {
	return "#!/bin/sh\n" +
		"if [ -n \"$MACH_TEST_LOG\" ]; then echo \"$1 " + version + " $MACH_INSTALL_SOURCE | $MACH_INSTALL_CHECKED\" >> \"$MACH_TEST_LOG\"; fi\n" +
		"for a in \"$@\"; do if [ \"$a\" = --json ]; then echo '{\"version\": \"" + version + "\"}'; exit 0; fi; done\n" +
		"echo 'mach " + version + "'\n"
}

// newWorld is a world for a test that may run beside others.
func newWorld(t *testing.T, version string) *world {
	t.Helper()
	needsShell(t)
	t.Parallel()
	return makeWorld(t, version)
}

// serialWorld is a world for a test that puts stand-in programs on PATH (testkit's Program), so cannot run beside others.
func serialWorld(t *testing.T, version string) *world {
	t.Helper()
	needsShell(t)
	return makeWorld(t, version)
}

func makeWorld(t testing.TB, version string) *world {
	t.Helper()
	p := testkit.New(t)
	self := filepath.Join(t.TempDir(), "mach")
	if err := os.WriteFile(self, []byte(machScript(version)), 0o755); err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, p: p, self: self,
		n: Needs{Version: version, Self: self, Files: carried(t), GOOS: "darwin", GOARCH: "arm64"}}
	p.Env["MACH_STUDIO"], p.Env["MACH_FLOOR"] = "skip", "skip"
	for _, name := range []string{"MACH_STUDIO_URL", "MACH_FLOOR_URL", "MACH_RELEASE_URL", "MACH_REPO", "MACH_ISOLATION", "MACH_MERGE_METHOD",
		"MACH_INSTALL_SOURCE", "MACH_INSTALL_CHECKED", "MACH_REQUIRE_PROVENANCE"} {
		p.Env[name] = ""
	}
	w.sync()
	return w
}

// sync makes the command tree see w.n as it is now.
func (w *world) sync() { w.p.Root = &cli.Command{Name: "mach", Sub: Commands(w.n)} }

func (w *world) mach(args ...string) *testkit.Ran {
	w.t.Helper()
	w.sync()
	return w.p.Mach(args...)
}

func (w *world) install(args ...string) Install {
	w.t.Helper()
	var a Install
	w.mach(append([]string{"install"}, args...)...).OK().Into(&a)
	return a
}

func (w *world) manifest() *Manifest {
	w.t.Helper()
	m, found, err := readManifest(w.p.Dir)
	if err != nil || !found {
		w.t.Fatalf("no install record (%v)", err)
	}
	return m
}

// snapshot is every file of the project outside .git, by path.
func snapshot(t testing.TB, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.IsDir() && rel == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			data, _ := os.ReadFile(p)
			out[filepath.ToSlash(rel)] = string(data)
		}
		return nil
	})
	return out
}

func changed(a, b map[string]string) []string {
	var out []string
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			out = append(out, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// releaseFolder is a release's files in a local folder, with SHA256SUMS listing them (or the sums given), and its
// file:// address.
func releaseFolder(t testing.TB, files map[string][]byte, sumsOverride map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	var lines []string
	for _, name := range sortedKeys(files) {
		if err := os.WriteFile(filepath.Join(dir, name), files[name], 0o644); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, sha(files[name])+"  "+name)
	}
	for name, sum := range sumsOverride {
		lines = append(lines, sum+"  "+name)
	}
	if sumsOverride == nil || len(files) > 0 {
		if err := os.WriteFile(filepath.Join(dir, sumsName), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return "file://" + filepath.ToSlash(dir)
}

// github is a stand-in for github.com: every https request is answered from a folder, host and path as folders, and
// github.com/<repo>/releases/latest redirects to the tag named by latest.
type github struct {
	dir    string
	latest string
	seen   []string
	mu     sync.Mutex
}

func (g *github) RoundTrip(req *http.Request) (*http.Response, error) {
	g.mu.Lock()
	g.seen = append(g.seen, req.Method+" "+req.URL.String())
	g.mu.Unlock()
	if strings.HasSuffix(req.URL.Path, "/releases/latest") && g.latest != "" {
		h := http.Header{}
		h.Set("Location", "https://github.com"+strings.TrimSuffix(req.URL.Path, "latest")+"tag/v"+g.latest)
		return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(bytes.NewReader(nil)), Request: req}, nil
	}
	data, err := os.ReadFile(filepath.Join(g.dir, req.URL.Host, filepath.FromSlash(req.URL.Path)))
	if err != nil {
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("not found")), Request: req}, nil
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data)), Request: req}, nil
}

// publish puts a release's files on the stand-in GitHub, with SHA256SUMS.
func (g *github) publish(t testing.TB, version string, files map[string][]byte) {
	t.Helper()
	dir := filepath.Join(g.dir, "github.com", defaultRepo, "releases", "download", "v"+version)
	var lines []string
	for _, name := range sortedKeys(files) {
		if err := store.WriteFile(filepath.Join(dir, name), files[name], 0o644); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, sha(files[name])+"  "+name)
	}
	if err := store.WriteFile(filepath.Join(dir, sumsName), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (w *world) github() *github {
	g := &github{dir: w.t.TempDir()}
	w.n.Client = &http.Client{Transport: g}
	return g
}

func contains(t testing.TB, haystack, needle string) {
	t.Helper()
	if !strings.Contains(haystack, needle) {
		t.Fatalf("wanted %q in:\n%s", needle, haystack)
	}
}

func lacks(t testing.TB, haystack, needle string) {
	t.Helper()
	if strings.Contains(haystack, needle) {
		t.Fatalf("did not want %q in:\n%s", needle, haystack)
	}
}

func joined(lines []string) string { return strings.Join(lines, "\n") }

func changesOf(a Install) string {
	var lines []string
	for _, c := range a.Changes {
		lines = append(lines, fmt.Sprintf("%s %s %s", c.Action, c.Path, c.Note))
	}
	return joined(lines)
}
