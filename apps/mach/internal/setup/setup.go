// Package setup is how mach puts MACH into a project and takes it out again: install, scaffold, uninstall, upgrade,
// installed (what is installed and what a person changed) and programs (the two apps' hosts). It replaces 0.38.1's
// installer (bin/mach-installer), without anything about Python.
//
// The program carries what it installs (files.go): the skill files, agent definitions, templates and belt workflow,
// so one file is a whole install and the files it writes always match its own version. It copies itself to
// .factory/bin/mach. The two apps, mach-studio and mach-observer, are separate downloads from the same release, or a
// local build in a MACH checkout.
//
// Rules kept from 0.38.1:
//
//   - MACH is a personal install: everything it writes is kept out of Git by the clone's own .git/info/exclude, and its
//     guidance for agents goes in CLAUDE.local.md. Nothing Git tracks is written to, except to take out what an older
//     MACH put in files a project commits (CLAUDE.md and .gitignore sections, the Makefile line for .factory/mach.mk).
//   - The record of an install is .factory/.mach-manifest.json: the version and the SHA-256 of every file written.
//   - MACH's own files (.claude/skills/mach/, .claude/skills/mach-*, .claude/agents/mach-*, .claude/workflows/mach-*,
//     .factory/bin/) are always brought to the version installed; one a person changed is saved under
//     .factory/mach-backup-<time>/ first. Anywhere else a changed file is kept unless --force is given.
//   - Records (tickets, cells, specs, the Factory's ledgers, settings) are never touched.
package setup

import (
	"io/fs"
	"net/http"
	"runtime"
	"strings"
)

// Needs is what this package needs from the rest of mach. The lead fills it when the commands join the tree.
type Needs struct {
	// Version is this mach's own release ("dev" for a local build): the version an install records and writes.
	Version string
	// Self is the path of the running program (os.Executable, taken when the tree is built), which install copies to
	// .factory/bin/mach. "" when it cannot be known: install then refuses.
	Self string
	// Checkout is the MACH repository this mach was built in, where apps/studio/bin and apps/observer/bin hold local
	// builds of the apps; "" for a released program. CheckoutOf finds it from Self.
	Checkout string
	// Files is what an install writes; nil for what this build carries (Embedded).
	Files fs.FS
	// Client fetches release files over https; nil for one with a time limit. Tests give one that never leaves the
	// machine.
	Client *http.Client
	// GOOS and GOARCH name the machine whose release files are fetched; "" for this one's.
	GOOS, GOARCH string
}

func (n Needs) files() fs.FS {
	if n.Files != nil {
		return n.Files
	}
	return Embedded()
}

func (n Needs) system() (goos, goarch string) {
	goos, goarch = n.GOOS, n.GOARCH
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	return goos, goarch
}

// Paths in a project, slash-separated as the install record holds them.
const (
	ManifestPath = ".factory/.mach-manifest.json"
	MachDest     = ".factory/bin/mach"
	PreviousDest = ".factory/bin/mach.previous" // the program before the last upgrade (mach upgrade --back)
	newDest      = ".factory/bin/mach.new"      // an upgrade's download, before it has answered
	StudioDest   = ".factory/bin/mach-studio"
	FloorDest    = ".factory/bin/mach-observer"
	configDest   = ".factory/config.json"
	machMK       = ".factory/mach.mk" // shipped before 0.33.0
	// installerDest is where the installer was in the projects of this branch before it became one program.
	installerDest = ".factory/bin/mach-installer"
)

// LocalBuild is the install record's source for a program built in a MACH checkout; the doctor reads it.
const LocalBuild = "this MACH checkout's own build"

// ownPrefixes are MACH's own files: always brought to the installed version.
var ownPrefixes = []string{".claude/skills/mach/", ".claude/skills/mach-", ".claude/agents/mach-", ".claude/workflows/mach-", ".factory/bin/"}

// ownCode reports whether a path in a project is MACH's own code.
func ownCode(dest string) bool {
	if dest == machMK {
		return true
	}
	for _, p := range ownPrefixes {
		if strings.HasPrefix(dest, p) {
			return true
		}
	}
	return false
}

// DataDirs are the folders an install makes; the doctor makes the same ones with --fix.
var DataDirs = []string{".factory/tickets", ".factory/inbox", ".factory/worktrees", ".factory/archive", "specs/slices"}

// seeds are created when absent and never written again: they are the project's from then on.
var seeds = map[string]string{configDest: "templates/config.json", "REVIEW.md": "templates/REVIEW.md", "AGENTS.md": "templates/AGENTS.md"}

// notInstalled are skills of the repository that a project install does not take (init set up the plugin form, which
// 0.50.0 dropped).
var notInstalled = map[string]bool{"init": true}

// gitMissing is the same words Product Studio uses when Git is missing.
const gitMissing = "MACH needs Git, and Git is not installed on this computer. On a Mac, open Terminal, run  xcode-select --install  " +
	"and click Install in the window that appears (it installs Apple's command line tools, which include Git); " +
	"on Linux, install the 'git' package. Then run this again."
