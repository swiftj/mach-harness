// Package doctor checks that this computer and a project are ready for MACH (`mach doctor`), says whether a background
// Factory execution can run here (Background, which pull asks before it hands work over), and gives its rows as data
// (Diagnose, which status shows). Its two sub-packages are release qualification (qualify, `mach release`) and MACH's
// two browser apps (apps, `mach app` and `mach floor`); Commands puts all of them on the tree.
//
// The doctor measures and reports. A check that could not be made is "not_checked", never "ok", and every row that
// is not ok says what to do next, and never suggests a fix that is already in place. What it writes, and only then:
//
//   - with --fix, the installer's standard data folders that are missing, when .factory exists;
//   - one throwaway ticket checkout under .factory/worktrees, made and removed to prove one can be made (and, under
//     workspace.isolation "auto", what it found in .factory/local/workspace.json, as a first ticket would);
//   - Git's records of worktrees whose folders are gone (git worktree prune, which touches no file);
//   - what the models check records on this machine (the models' owner writes it, through Needs.Models).
//
// It never writes .factory/config.json, never enables or installs anything, and starts no station or agent. Its
// network access is `gh` (auth status, label list, a few api reads and one run list) when origin is on github.com or
// the settings use GitHub; gh's output is never shown, only exit codes and parsed fields.
//
// 0.50.0 has no Python: the rows about Python's version, the native program (native, native.<station>,
// native.factory, mach.off) and mixed Python and Go versions are gone. In their place the "mach" row checks the one
// program, .factory/bin/mach: that it is there, runs, and is the version of the skill files the install record names.
package doctor
