A project as MACH 0.38.1's installer left it, trimmed: `git archive v0.38.1`, then MACH 0.38.1's own installer
(`bin/mach install`, with Product Studio and the Factory Floor skipped) run on a new Git repository, and a few of its
files kept, with the install record cut down to list exactly those (their SHA-256 unchanged).

0.38.1's Python files are not kept here: its installer at `.factory/bin/mach` and three station scripts. The test
writes each of them by name (`python0381` in upgrade_test.go) as a short Python file and puts its SHA-256 in the install
record, as 0.38.1 recorded every file it wrote.

Folder names are changed so no tool takes them for a real project's: `dot-claude` is `.claude`, `dot-factory` is
`.factory`, and `git-info-exclude` is `.git/info/exclude`. The tests put them back (upgrade_test.go, fixture0381).
