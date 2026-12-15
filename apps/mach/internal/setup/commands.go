package setup

import (
	"flag"
	"os"
	"path/filepath"

	"mach/internal/cli"
)

// CheckoutOf is the MACH repository a program at self was built in (self is <root>/apps/mach/bin/<name>, beside the
// module), or "" for a program anywhere else.
func CheckoutOf(self string) string {
	if self == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	bin := filepath.Dir(self)
	module := filepath.Dir(bin)
	if filepath.Base(bin) != "bin" || filepath.Base(module) != "mach" || filepath.Base(filepath.Dir(module)) != "apps" {
		return ""
	}
	if _, err := os.Stat(filepath.Join(module, "go.mod")); err != nil {
		return ""
	}
	return filepath.Dir(filepath.Dir(module))
}

const forceHelp = "also replace files outside MACH's own folders that you changed or MACH did not install, after backing them up " +
	"(MACH's own files, in .claude/skills/mach*/, .claude/agents/mach-*, .claude/workflows/mach-* and .factory/bin/, are always " +
	"brought to this version, and a changed one is backed up first)"

func installFlagSet() func(fs *flag.FlagSet) any {
	return func(fs *flag.FlagSet) any {
		f := &installFlags{}
		fs.BoolVar(&f.dryRun, "dry-run", false, "show what would change without changing anything")
		fs.BoolVar(&f.force, "force", false, forceHelp)
		fs.BoolVar(&f.noScaffold, "no-scaffold", false, "install only the skills, agents and workflow")
		fs.BoolVar(&f.noStudio, "no-studio", false, "do not fetch the visual Product Studio app (or set MACH_STUDIO=skip)")
		fs.BoolVar(&f.noFloor, "no-floor", false, "do not fetch the Factory Floor (or set MACH_FLOOR=skip)")
		fs.StringVar(&f.isolation, "isolation", "", "how each ticket's work is kept apart: auto, worktree or clone (workspace.isolation; "+
			"default auto, or "+isolationEnv+"); asked at a terminal when the settings do not say")
		fs.StringVar(&f.mergeMethod, "merge-method", "", "how each approved ticket is merged in a new project: local (into main here, "+
			"never pushed; for one person) or pr (a pull request for each ticket; for a team) (merge.method, or "+mergeEnv+"); "+
			"chosen from how many people GitHub lets push, and asked at a terminal when GitHub cannot be asked")
		fs.Var(boolPointer{&f.share, true}, "share-settings", "leave the project's settings (.factory/config.json), REVIEW.md, AGENTS.md "+
			"and the verify kit visible to Git, for a team that commits them; MACH's own files stay out of Git either way")
		fs.Var(boolPointer{&f.share, false}, "no-share-settings", "keep everything MACH writes out of Git (the default); a file Git "+
			"already tracks stays tracked")
		return f
	}
}

type changeFlags struct{ dryRun, force bool }

type programsFlags struct {
	only    cli.List
	release string
	newer   bool
}

type upgradeFlags struct {
	release string
	back    bool
}

// Commands are `mach install`, `mach uninstall`, `mach upgrade`, `mach installed` and `mach programs`.
// `mach installed` is what 0.38.1's installer called status: `mach status` is the Factory's, each ticket's next step.
func Commands(n Needs) []*cli.Command {
	return []*cli.Command{
		{Name: "install", NoProject: true, Flags: installFlagSet(),
			Summary: "install or update MACH in a project, for you alone: everything is kept out of Git, and what an earlier MACH " +
				"left is removed first; a changed file of MACH's own is backed up before it is replaced",
			Run: func(c *cli.Call) (any, error) { return install(c, n, c.Flags.(*installFlags)) }},
		{Name: "uninstall", Summary: "remove what MACH installed; your tickets, specs and records are kept",
			Flags: func(fs *flag.FlagSet) any {
				f := &changeFlags{}
				fs.BoolVar(&f.dryRun, "dry-run", false, "show what would be removed without removing anything")
				fs.BoolVar(&f.force, "force", false, "also remove files you changed after they were installed, after backing them up")
				return f
			},
			Run: func(c *cli.Call) (any, error) {
				f := c.Flags.(*changeFlags)
				return uninstall(c, n, f.dryRun, f.force)
			}},
		{Name: "installed", Summary: "what MACH has installed here, what you changed, the programs in .factory/bin and the open tickets",
			Run: func(c *cli.Call) (any, error) { return installed(c, n) }},
		{Name: "upgrade", Summary: "bring .factory/bin/mach to a newer release, checked before it replaces the one in place, then install its files",
			Flags: func(fs *flag.FlagSet) any {
				f := &upgradeFlags{}
				fs.StringVar(&f.release, "release", "", "the MACH release to upgrade to (default: the newest)")
				fs.BoolVar(&f.back, "back", false, "put back the program the last upgrade replaced (.factory/bin/mach.previous)")
				return f
			},
			Run: func(c *cli.Call) (any, error) {
				f := c.Flags.(*upgradeFlags)
				return upgrade(c, n, f.release, f.back)
			}},
		{Name: "programs", Summary: "bring the visual Product Studio app and the Factory Floor in .factory/bin to the MACH release installed " +
			"here, checked as install checks them; nothing else changes",
			Flags: func(fs *flag.FlagSet) any {
				f := &programsFlags{}
				fs.Var(&f.only, "only", "only this program, mach-studio or mach-observer (may be repeated)")
				fs.StringVar(&f.release, "release", "", "the MACH release to bring them to (default: the one installed here)")
				fs.BoolVar(&f.newer, "newer", false, "also say whether a newer MACH release is published (asked for at most 2 seconds)")
				return f
			},
			Run: func(c *cli.Call) (any, error) {
				f := c.Flags.(*programsFlags)
				for _, name := range f.only {
					if name != studioProgram.name && name != floorProgram.name {
						return nil, cli.Usagef("--only takes mach-studio or mach-observer, not %q", name)
					}
				}
				return bringPrograms(c, n, c.Env, c.Environ, c.Project, f.only, f.release, f.newer)
			}},
	}
}
