package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mach/internal/factory/doctor/apps"
	"mach/internal/proc"
	"mach/internal/store"
)

// program is a prebuilt program in .factory/bin.
type program struct {
	name     string   // the file name prefix in a release: <name>-<os>-<arch>
	title    string   // how notes name it
	dest     string   // where it goes in the project
	local    string   // a copy built in a MACH checkout, relative to the checkout
	skipEnv  string   // set to skip, off, 0 or no to skip it
	urlEnvs  []string // variables naming another place for the release's files, first set wins
	without  string   // what still works without it
	optional bool     // a release that does not list it is normal: it came later
	builds   []string // the machines a release publishes it for, <os>-<arch>
}

var (
	machProgram = program{name: "mach", title: "MACH's program", dest: MachDest, local: "apps/mach/bin/mach",
		urlEnvs: []string{"MACH_RELEASE_URL", "MACH_STUDIO_URL"}, builds: []string{"darwin-arm64"}}
	studioProgram = program{name: "mach-studio", title: "The visual Product Studio app", dest: StudioDest, local: "apps/studio/bin/mach-studio",
		skipEnv: "MACH_STUDIO", urlEnvs: []string{"MACH_STUDIO_URL", "MACH_RELEASE_URL"},
		without: "Everything else works without it, including Product Studio in the terminal.",
		builds:  []string{"darwin-arm64", "linux-arm64", "linux-amd64"}}
	floorProgram = program{name: "mach-observer", title: "The Factory Floor", dest: FloorDest, local: "apps/observer/bin/mach-observer",
		skipEnv: "MACH_FLOOR", urlEnvs: []string{"MACH_FLOOR_URL", "MACH_STUDIO_URL", "MACH_RELEASE_URL"},
		without:  "Everything else works without it; the Factory Floor only watches the Factory.",
		optional: true, builds: []string{"darwin-arm64", "linux-arm64", "linux-amd64"}}
	appPrograms = []program{studioProgram, floorProgram}
)

func (p program) asset(goos, goarch string) string {
	switch goarch {
	case "aarch64":
		goarch = "arm64"
	case "x86_64":
		goarch = "amd64"
	}
	if slices.Contains(p.builds, goos+"-"+goarch) {
		return p.name + "-" + goos + "-" + goarch
	}
	return ""
}

func (p program) lower() string { return strings.ToLower(p.title[:1]) + p.title[1:] }

func skipWord(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "skip", "off", "0", "no":
		return true
	}
	return false
}

// released reports whether a version is a release, which has files to fetch; "dev" is a local build.
func released(version string) bool { _, ok := versionKey(version); return ok }

// appItem is one app's host for an install, a note saying what happened, and its record (nil: keep what the record
// says). A copy built in this MACH checkout is used as it is; otherwise the release's build for this machine is
// downloaded and checked. A failure never fails the install: the rest of MACH does not need the app, and a copy already
// installed is kept (0.38.1: program_item).
func (s *session) appItem(p program, skip bool) (*item, string, *ProgramRecord) {
	var kept *item
	if data, err := os.ReadFile(s.path(p.dest)); err == nil {
		kept = &item{dest: p.dest, data: data, executable: true}
	}
	keptTail := func() string {
		if kept != nil {
			return " The copy already installed was kept."
		}
		return ""
	}
	if skip || skipWord(s.c.Env(p.skipEnv)) {
		return kept, p.title + " was not installed (skipped).", nil
	}
	if s.n.Checkout != "" {
		if data, err := os.ReadFile(filepath.Join(s.n.Checkout, filepath.FromSlash(p.local))); err == nil {
			return &item{dest: p.dest, data: data, executable: true}, p.title + " was installed from this MACH checkout's own build.",
				&ProgramRecord{Version: s.n.Version, Source: LocalBuild, Checked: "not checked (built here)"}
		}
	}
	if !released(s.n.Version) {
		return kept, fmt.Sprintf("%s was not installed: this mach is a local build (%s), which has no release to fetch it from.%s "+
			"Build it in the MACH checkout (sh %s) and run mach install again. %s", p.title, s.n.Version, keptTail(),
			strings.Replace(p.local, "bin/"+p.name, "build.sh", 1), p.without), nil
	}
	r := s.release()
	goos, goarch := s.n.system()
	if s.dry {
		asset := p.asset(goos, goarch)
		if asset == "" {
			asset = "no build for this machine"
		}
		return kept, fmt.Sprintf("Would download %s (%s) from %s.", p.lower(), asset, r.base(p, s.n.Version)), nil
	}
	data, asset, checked, err := r.download(s.c, p, s.n.Version)
	if err != nil {
		var np *notPublished
		if errors.As(err, &np) {
			return kept, fmt.Sprintf("%s was not installed: %s.%s %s", p.title, err, keptTail(), p.without), nil
		}
		return kept, fmt.Sprintf("%s was not installed: %s.%s\n%s Run mach install again to retry.", p.title, err, keptTail(), p.without), nil
	}
	source := fmt.Sprintf("github.com/%s release v%s", r.repo(), s.n.Version)
	if name := r.override(p); name != "" {
		source = name + " (a mirror or local folder)"
	}
	return &item{dest: p.dest, data: data, executable: true},
		fmt.Sprintf("%s was downloaded and %s (%s, MACH %s).", p.title, checked, asset, s.n.Version),
		&ProgramRecord{Version: s.n.Version, Asset: asset, Source: source, Checked: checked}
}

// ProgramState is what `mach programs` found and did for one app.
type ProgramState struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Version string `json:"version"` // what it says it is; "" when it is not there or cannot say
	Updated bool   `json:"updated"`
	Checked string `json:"checked,omitzero"`
	Problem string `json:"problem,omitzero"`
}

// Programs is the answer of `mach programs`.
type Programs struct {
	Version  string         `json:"version"`
	Programs []ProgramState `json:"programs"`
	Newer    string         `json:"newer,omitzero"`
}

func (a Programs) Words() string {
	var b strings.Builder
	for _, p := range a.Programs {
		switch {
		case p.Updated:
			fmt.Fprintf(&b, "%s %s is in place (%s).\n", p.Name, a.Version, p.Checked)
		case p.Problem != "":
			fmt.Fprintf(&b, "%s: %s\n", p.Name, p.Problem)
		default:
			fmt.Fprintf(&b, "%s %s is already in place.\n", p.Name, p.Version)
		}
	}
	if a.Newer != "" {
		fmt.Fprintf(&b, "MACH %s is available; this project has %s. Run .factory/bin/mach upgrade to update it.\n", a.Newer, a.Version)
	}
	return strings.TrimRight(b.String(), "\n")
}

// appVersion is what an app says it was built for ('<name> <release>' from --version); "" when it cannot say.
func appVersion(ctx context.Context, path string, environ []string) string {
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{path, "--version"}, Env: environ, Timeout: 10 * time.Second})
	if err != nil || !res.OK() {
		return ""
	}
	words := strings.Fields(res.Stdout)
	if len(words) != 2 {
		return ""
	}
	return words[1]
}

// refresh brings one app in .factory/bin to version: kept when it already says that release (or is a local build),
// otherwise replaced by this checkout's build or the release's, downloaded and checked as install does. One that cannot
// be had is left as it was, and Problem says why in one sentence (0.38.1: refresh_program).
func refresh(ctx context.Context, n Needs, r release, project string, p program, version string, m *Manifest) ProgramState {
	path := filepath.Join(project, filepath.FromSlash(p.dest))
	state := ProgramState{Name: p.name, Path: path}
	if isFile(path) {
		state.Version = appVersion(ctx, path, r.environ)
	}
	if state.Version != "" && (state.Version == version || state.Version == "dev") {
		return state
	}
	if skipWord(r.env(p.skipEnv)) {
		state.Problem = p.skipEnv + " is set to skip it, so MACH did not fetch it."
		return state
	}
	var data []byte
	var rec ProgramRecord
	local := ""
	if n.Checkout != "" {
		local = filepath.Join(n.Checkout, filepath.FromSlash(p.local))
	}
	if local != "" && isFile(local) {
		var err error
		if data, err = os.ReadFile(local); err != nil {
			state.Problem = fmt.Sprintf("MACH could not read its local build at %s.", local)
			return state
		}
		state.Checked = "not checked (built here)"
		rec = ProgramRecord{Version: version, Source: LocalBuild, Checked: state.Checked}
	} else if !released(version) {
		state.Problem = fmt.Sprintf("this mach is a local build (%s), which has no release to fetch it from. Build it in the MACH checkout (sh %s) and run this again.",
			version, strings.Replace(p.local, "bin/"+p.name, "build.sh", 1))
		return state
	} else {
		var asset string
		var err error
		data, asset, state.Checked, err = r.download(ctx, p, version)
		if err != nil {
			state.Problem = "MACH could not fetch it: " + strings.TrimRight(err.Error(), ".") + "."
			return state
		}
		source := fmt.Sprintf("github.com/%s release v%s", r.repo(), version)
		if name := r.override(p); name != "" {
			source = name + " (a mirror or local folder)"
		}
		rec = ProgramRecord{Version: version, Asset: asset, Source: source, Checked: state.Checked}
	}
	if err := place(path, data, 0o755); err != nil {
		state.Problem = fmt.Sprintf("MACH could not write %s (%v).", p.dest, err)
		return state
	}
	if m != nil {
		m.Files[p.dest] = sha(data)
		if m.Programs == nil {
			m.Programs = map[string]ProgramRecord{}
		}
		m.Programs[p.dest] = rec
	}
	state.Updated = true
	if v := appVersion(ctx, path, r.environ); v != "" {
		state.Version = v
	} else {
		state.Version = version
	}
	return state
}

// bringPrograms is `mach programs` for chosen apps: the two hosts brought to a release, nothing else touched.
func bringPrograms(ctx context.Context, n Needs, env func(string) string, environ []string, project string, only []string, releaseName string, newer bool) (Programs, error) {
	m, found, err := readManifest(project)
	if err != nil {
		return Programs{}, err
	}
	version := releaseName
	if version == "" && found {
		version = m.Version
	}
	if version == "" {
		version = n.Version
	}
	if !isDir(store.In(project).Factory()) {
		return Programs{}, refuseNotInstalled(project)
	}
	r := release{n: n, env: env, environ: environ}
	answer := Programs{Version: version, Programs: []ProgramState{}}
	var record *Manifest
	if found {
		record = m
	}
	for _, p := range appPrograms {
		if len(only) > 0 && !slices.Contains(only, p.name) {
			continue
		}
		answer.Programs = append(answer.Programs, refresh(ctx, n, r, project, p, version, record))
	}
	if found {
		for _, s := range answer.Programs {
			if s.Updated {
				if err := writeManifest(project, m); err != nil {
					return answer, fmt.Errorf("writing the install record: %w", err)
				}
				break
			}
		}
	}
	if newer {
		if newest := r.latest(ctx, studioProgram, latestLimit); newest != "" && (later(newest, version) || !released(version)) {
			answer.Newer = newest
		}
	}
	return answer, nil
}

// AppsPrograms supplies the Factory Floor and Product Studio's need for their own program (apps.Needs.Programs): one app
// brought to a release with the same download and checks as install, and whether a newer release exists when asked.
// env and environ are the environment the fetch reads (MACH_STUDIO_URL and the rest) and the one gh runs in.
func AppsPrograms(n Needs, env func(string) string, environ []string) func(ctx context.Context, project, name, releaseName string, newer bool) (apps.ProgramsResult, error) {
	return func(ctx context.Context, project, name, releaseName string, newer bool) (apps.ProgramsResult, error) {
		got, err := bringPrograms(ctx, n, env, environ, project, []string{name}, releaseName, newer)
		if err != nil {
			return apps.ProgramsResult{}, err
		}
		res := apps.ProgramsResult{Newer: got.Newer}
		for _, p := range got.Programs {
			res.Updated, res.Problem = p.Updated, p.Problem
		}
		return res, nil
	}
}
