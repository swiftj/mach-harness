package setup

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/proc"
	"mach/internal/refusal"
)

// Upgrade is the answer of `mach upgrade`.
type Upgrade struct {
	Project  string `json:"project"`
	From     string `json:"from"` // the version that was in place
	To       string `json:"to"`
	Upgraded bool   `json:"upgraded"` // false: the release asked for was already in place, or the earlier one was put back
	Back     bool   `json:"back"`     // --back: the program before the last upgrade was put back
	Checked  string `json:"checked,omitzero"`
	// Install is what the program now in place said when it installed its files: its JSON answer with --json, its
	// words otherwise.
	Install jsontext.Value `json:"install,omitzero"`
	said    string         `json:"-"` // what it said, when that was words
}

func (a Upgrade) Words() string {
	var b strings.Builder
	switch {
	case a.Back:
		fmt.Fprintf(&b, "MACH %s is back in place at %s (it was %s).\n", a.To, MachDest, a.From)
	case !a.Upgraded:
		fmt.Fprintf(&b, "MACH %s is already in place at %s.\n", a.To, MachDest)
		return strings.TrimRight(b.String(), "\n")
	default:
		fmt.Fprintf(&b, "MACH %s is in place at %s; it was %s, kept as %s (put it back with  %s upgrade --back ).\n", a.To, MachDest, a.From, PreviousDest, MachDest)
		if a.Checked != "" {
			fmt.Fprintf(&b, "It was %s.\n", a.Checked)
		}
	}
	if a.said != "" {
		b.WriteString("\n" + a.said + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

const answerLimit = 10 * time.Second

// noBuild says that no prebuilt program exists for this machine, and how to build one.
func noBuild(goos, goarch string) error {
	target := "mach-linux"
	if goos == "windows" {
		target = "mach-windows"
	}
	return refusal.Newf("no-build", "No prebuilt MACH program exists for %s %s; MACH is released for macOS on Apple silicon only.", goos, goarch).
		Then(fmt.Sprintf("Build it from a checkout of MACH's repository: run  make %s  there, then run the program it builds in apps/mach/bin/ "+
			"with  install --project <this project>.", target))
}

// upgrade downloads a release's program beside the one in place, checks it, has it answer `version`, and only then puts
// it in place, keeping the one before as .factory/bin/mach.previous. Then the new program installs its own files.
func upgrade(c *cli.Call, n Needs, releaseName string, back bool) (any, error) {
	project := c.Project
	m, found, err := readManifest(project)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, refusal.Newf("not-installed", "MACH is not installed in %s, so there is nothing to upgrade.", project).
			Then("Install it with install.sh.")
	}
	s := &session{c: c, n: n, project: project}
	dest, previous, fresh := s.path(MachDest), s.path(PreviousDest), s.path(newDest)
	from := askVersion(c, dest, c.Environ)
	if from == "" {
		from = m.Version
	}
	if back {
		if !isFile(previous) {
			return nil, refusal.New("no-previous", "There is no earlier program to put back: "+PreviousDest+" is not there.").
				Then("Install the release you want with  MACH_VERSION=<version>  and install.sh.")
		}
		to := askVersion(c, previous, c.Environ)
		if to == "" {
			return nil, refusal.New("previous-broken", PreviousDest+" does not answer as MACH's program, so it was not put back.").
				Then("Install the release you want with  MACH_VERSION=<version>  and install.sh.")
		}
		if err := os.Rename(previous, dest); err != nil {
			return nil, fmt.Errorf("putting %s back: %w", PreviousDest, err)
		}
		a := Upgrade{Project: project, From: from, To: to, Back: true}
		return s.installWith(a, "the program kept as "+PreviousDest+" by mach upgrade", "checked when it was first installed")
	}
	goos, goarch := n.system()
	if machProgram.asset(goos, goarch) == "" {
		return nil, noBuild(goos, goarch)
	}
	r := s.release()
	to := strings.TrimPrefix(releaseName, "v")
	if to == "" {
		if to = r.latest(c, machProgram, 30*time.Second); to == "" {
			return nil, refusal.New("no-release", "The newest MACH release could not be found.").
				Then("Name the release with --release <version>, and check the internet connection; a mirror or local folder " +
					"(MACH_RELEASE_URL) always needs --release.")
		}
	}
	if !released(to) {
		return nil, refusal.Newf("bad-release", "'%s' is not a MACH release version.", to).Then("Give it as x.y.z, or x.y.z-rc.N for a release candidate.")
	}
	if to == from {
		return Upgrade{Project: project, From: from, To: to}, nil
	}
	data, asset, checked, err := r.download(c, machProgram, to)
	if err != nil {
		var f *failure
		if errors.As(err, &f) {
			return nil, refusal.Newf("download-failed", "MACH %s was not installed: %s.", to, strings.TrimRight(f.words, ".")).
				Then("Nothing was changed. Run this again once the reason is gone.")
		}
		return nil, err
	}
	if err := os.WriteFile(fresh, data, 0o755); err != nil {
		return nil, fmt.Errorf("writing %s: %w", newDest, err)
	}
	if said := askVersion(c, fresh, c.Environ); said != to {
		os.Remove(fresh)
		return nil, refusal.Newf("wrong-program", "The program downloaded for MACH %s did not answer as MACH %s, so it was removed.", to, to).
			Then("Nothing was changed. Report it at https://github.com/" + r.repo() + "/issues.")
	}
	if isFile(dest) {
		if err := os.Rename(dest, previous); err != nil {
			os.Remove(fresh)
			return nil, fmt.Errorf("keeping %s as %s: %w", MachDest, PreviousDest, err)
		}
	}
	if err := os.Rename(fresh, dest); err != nil {
		_ = os.Rename(previous, dest)
		return nil, fmt.Errorf("putting MACH %s in place: %w", to, err)
	}
	source := fmt.Sprintf("github.com/%s release v%s (%s)", r.repo(), to, asset)
	if name := r.override(machProgram); name != "" {
		source = name + " (a mirror or local folder)"
	}
	a := Upgrade{Project: project, From: from, To: to, Upgraded: true, Checked: checked}
	return s.installWith(a, source, checked)
}

// installWith runs the program now in place, .factory/bin/mach, to install its own files: a separate process, since it
// is another version of MACH. A failure there leaves the program in place and says so.
func (s *session) installWith(a Upgrade, source, checked string) (any, error) {
	argv := []string{s.path(MachDest), "install", "--project", s.project}
	if s.c.Out.JSON {
		argv = append(argv, "--json")
	}
	env := append(append([]string{}, s.c.Environ...), "MACH_INSTALL_SOURCE="+source, "MACH_INSTALL_CHECKED="+checked)
	res, err := proc.Run(s.c, proc.Cmd{Argv: argv, Dir: s.project, Env: env, Timeout: 10 * time.Minute})
	if err != nil {
		return nil, fmt.Errorf("running %s install: %w", MachDest, err)
	}
	out := strings.TrimSpace(res.Stdout)
	if s.c.Out.JSON && jsontext.Value(out).IsValid() {
		a.Install = jsontext.Value(out)
	} else {
		a.said = out
	}
	if !res.OK() {
		return nil, refusal.Newf("install-failed", "MACH %s is in place, but installing its files ended with status %d: %s",
			a.To, res.Code, strings.TrimSpace(res.Output())).
			Then("Run  " + MachDest + " install  in this project to try again, or  " + MachDest + " upgrade --back  to put the earlier program back.")
	}
	return a, nil
}
