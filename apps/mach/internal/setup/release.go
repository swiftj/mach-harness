package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"mach/internal/proc"
)

// Where a release's files come from: github.com/<MACH_REPO>/releases/download/v<version>, or a mirror or a local folder
// (file://...) named by an environment variable.
const (
	defaultRepo     = "swiftj/mach-harness"
	sumsName        = "SHA256SUMS"
	maxBytes        = 200 << 20
	releaseWorkflow = ".github/workflows/release.yml"
	requireEnv      = "MACH_REQUIRE_PROVENANCE"
	// The newest release is asked for with a short limit: asking never holds anything up for long.
	latestLimit = 2 * time.Second
	ghLimit     = 2 * time.Minute
	ghNotSigned = 4 // gh's exit status when it is not signed in
	noGH        = "GitHub CLI not available"
	// A GitHub CLI that could not reach GitHub's attestation service, or was refused by it, verified nothing: it counts as
	// no GitHub CLI. Told apart from a verification that ran and failed by these words in its output (the same in
	// install.sh). "No attestations found" and HTTP 404 are not among them: for an attested release they mean the file is
	// not the one that was built, which is refused.
	ghRefused = "the GitHub CLI could not reach GitHub's attestation service, or was refused by it"
)

var ghRefusedWords = regexp.MustCompile(`(?i)HTTP (401|403|407|429|5[0-9][0-9])|not accessible|forbidden|rate limit|dial tcp|no such host|` +
	`connection (refused|reset|timed out)|i/o timeout|deadline exceeded|network is unreachable|could not resolve|` +
	`tls handshake|unknown authority|proxy|sandbox|operation not permitted|error connecting`)

// release is one MACH release's files, as one call sees them.
type release struct {
	n       Needs
	env     func(string) string
	environ []string
}

func (r release) repo() string {
	if v := r.env("MACH_REPO"); v != "" {
		return v
	}
	return defaultRepo
}

// override is the environment variable that points a program's release somewhere else, if one is set.
func (r release) override(p program) string {
	for _, name := range p.urlEnvs {
		if r.env(name) != "" {
			return name
		}
	}
	return ""
}

func (r release) base(p program, version string) string {
	if name := r.override(p); name != "" {
		return strings.TrimRight(r.env(name), "/")
	}
	return fmt.Sprintf("https://github.com/%s/releases/download/v%s", r.repo(), version)
}

// failure is a release file or program that could not be had, as words that end a sentence.
type failure struct{ words string }

func (f *failure) Error() string { return f.words }

func failf(format string, args ...any) error { return &failure{fmt.Sprintf(format, args...)} }

// notPublished is a release that does not carry a program at all: one from before it shipped.
type notPublished struct{ failure }

func (r release) client() *http.Client {
	if r.n.Client != nil {
		return r.n.Client
	}
	return &http.Client{Timeout: 60 * time.Second}
}

// fetch reads one file of a release: https, or a local file:// folder. Nothing else is ever fetched.
func (r release) fetch(ctx context.Context, base, name, version string) ([]byte, error) {
	absent := fmt.Sprintf("release v%s does not have the file %s", version, name)
	if name == sumsName {
		absent = fmt.Sprintf("release v%s was not found, or it has no checksum file (%s)", version, name)
	}
	link := base + "/" + name
	switch {
	case strings.HasPrefix(link, "file://"):
		u, err := url.Parse(link)
		if err != nil {
			return nil, failf("%s is not a file address", link)
		}
		f, err := os.Open(filepath.FromSlash(u.Path))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, &failure{absent}
		}
		if err != nil {
			return nil, failf("%s could not be read", name)
		}
		defer f.Close()
		return limited(f, link)
	case strings.HasPrefix(link, "https://"):
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
		if err != nil {
			return nil, failf("%s is not an address", link)
		}
		req.Header.Set("User-Agent", "mach")
		resp, err := r.client().Do(req)
		if err != nil {
			return nil, failf("%s could not be downloaded; check the internet connection", name)
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, &failure{absent}
		}
		if resp.StatusCode != http.StatusOK {
			return nil, failf("the release's server refused the download of %s (HTTP %d)", name, resp.StatusCode)
		}
		return limited(resp.Body, link)
	}
	return nil, failf("refusing to download from %s: only https:// (or a local file://) is used", link)
}

func limited(body io.Reader, link string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return nil, failf("%s could not be read whole; check the internet connection", link)
	}
	if len(data) > maxBytes {
		return nil, failf("%s is larger than expected", link)
	}
	return data, nil
}

// sums reads a SHA256SUMS file: file name -> SHA-256.
func sums(data []byte) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.Fields(line)
		if len(parts) == 2 {
			out[strings.TrimPrefix(parts[1], "*")] = strings.ToLower(parts[0])
		}
	}
	return out
}

// download is this machine's build of a program for a version, checked against the release's SHA256SUMS and then,
// when it can be, its build provenance. It returns the program, its asset name, and what was checked, in words.
func (r release) download(ctx context.Context, p program, version string) (data []byte, asset, checked string, err error) {
	goos, goarch := r.n.system()
	asset = p.asset(goos, goarch)
	if asset == "" {
		return nil, "", "", failf("no build is published for %s %s", goos, goarch)
	}
	base := r.base(p, version)
	list, err := r.fetch(ctx, base, sumsName, version)
	if err != nil {
		return nil, asset, "", err
	}
	expected := sums(list)
	want, ok := expected[asset]
	if !ok {
		// Not one build of it is listed (by exact names: "mach-" alone would match every file of the release).
		listed := false
		for _, b := range p.builds {
			if _, ok := expected[p.name+"-"+b]; ok {
				listed = true
			}
		}
		if p.optional && !listed {
			return nil, asset, "", &notPublished{failure{fmt.Sprintf("MACH %s's release does not include it; it is published from a later release", version)}}
		}
		return nil, asset, "", failf("release v%s does not list %s", version, asset)
	}
	if data, err = r.fetch(ctx, base, asset, version); err != nil {
		return nil, asset, "", err
	}
	if sha(data) != want {
		return nil, asset, "", failf("%s does not match the release's published checksum, so it was refused", asset)
	}
	checked, err = r.provenance(ctx, p, asset, data)
	return data, asset, checked, err
}

// provenance verifies a program's build provenance after its checksum passed, or says plainly why it was not. It fails
// when the verification ran and failed, or when MACH_REQUIRE_PROVENANCE=1 and it could not run.
func (r release) provenance(ctx context.Context, p program, asset string, data []byte) (string, error) {
	required := false
	switch strings.ToLower(strings.TrimSpace(r.env(requireEnv))) {
	case "1", "yes", "true", "on":
		required = true
	}
	var reason string
	if name := r.override(p); name != "" {
		reason = name + " points at a local or mirrored release, which carries no attestation"
	} else {
		var err error
		if reason, err = r.attest(ctx, asset, data); err != nil {
			return "", err
		}
		if reason == "" {
			return fmt.Sprintf("checked against the release's checksum and its build provenance was verified with the GitHub CLI "+
				"(gh attestation verify, %s)", r.repo()), nil
		}
	}
	if required {
		return "", failf("its build provenance could not be verified (%s) and %s=1 requires it, so it was refused", reason, requireEnv)
	}
	return fmt.Sprintf("checked against the release's checksum; its build provenance was not verified (%s)", reason), nil
}

// attest runs `gh attestation verify`: "" when it passed, the reason it could not run otherwise, an error when it ran
// and failed.
func (r release) attest(ctx context.Context, asset string, data []byte) (string, error) {
	gh := lookPath("gh", r.environ)
	if gh == "" {
		return noGH, nil
	}
	dir, err := os.MkdirTemp("", "mach-provenance-")
	if err != nil {
		return noGH, nil
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, asset)
	if err := os.WriteFile(file, data, 0o644); err != nil {
		return noGH, nil
	}
	repo := r.repo()
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{gh, "attestation", "verify", file, "--repo", repo, "--signer-workflow", repo + "/" + releaseWorkflow},
		Env: r.environ, Timeout: ghLimit})
	switch {
	case err != nil:
		return noGH, nil
	case res.TimedOut:
		return ghRefused, nil
	case res.OK():
		return "", nil
	case res.Code == ghNotSigned:
		return noGH, nil
	case ghRefusedWords.MatchString(res.Output()):
		return ghRefused, nil
	}
	return "", failf("%s matched the release's checksum, but its build provenance did not verify (gh attestation verify, %s), so it was refused and removed", asset, repo)
}

// lookPath finds a program on the PATH of environ (the command's environment, not this process's).
func lookPath(name string, environ []string) string {
	pathList := ""
	for _, kv := range environ {
		if strings.HasPrefix(kv, "PATH=") {
			pathList = kv[len("PATH="):]
		}
	}
	for _, dir := range filepath.SplitList(pathList) {
		if dir == "" {
			continue
		}
		for _, candidate := range []string{name, name + ".exe"} {
			p := filepath.Join(dir, candidate)
			if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode()&0o111 != 0) {
				return p
			}
		}
	}
	return ""
}

var versionRE = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(?:-rc\.(\d+))?$`)

// versionKey orders releases: 0.26.0 < 0.27.0-rc.1 < 0.27.0. ok is false for "dev" or anything else.
func versionKey(v string) (key [4]int, ok bool) {
	m := versionRE.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return key, false
	}
	for i := 0; i < 3; i++ {
		fmt.Sscan(m[i+1], &key[i])
	}
	key[3] = 1 << 30
	if m[4] != "" {
		fmt.Sscan(m[4], &key[3])
	}
	return key, true
}

func later(a, b string) bool {
	ka, oka := versionKey(a)
	kb, okb := versionKey(b)
	if !oka || !okb {
		return false
	}
	for i := range ka {
		if ka[i] != kb[i] {
			return ka[i] > kb[i]
		}
	}
	return false
}

var latestTag = regexp.MustCompile(`/releases/tag/v([0-9][0-9A-Za-z.-]*)$`)

// latest is the newest published MACH release, from where github.com/<repo>/releases/latest redirects to, or "" when it
// cannot be known within limit. A mirror or a local folder has no "latest".
func (r release) latest(ctx context.Context, p program, limit time.Duration) string {
	if r.override(p) != "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://github.com/"+r.repo()+"/releases/latest", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "mach")
	c := *r.client()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return ""
	}
	resp.Body.Close()
	m := latestTag.FindStringSubmatch(resp.Header.Get("Location"))
	if m == nil {
		return ""
	}
	if _, ok := versionKey(m[1]); !ok {
		return ""
	}
	return m[1]
}
