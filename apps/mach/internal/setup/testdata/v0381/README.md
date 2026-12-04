A project as MACH 0.38.1's installer left it, trimmed: `git archive v0.38.1`, then

    MACH_STUDIO=skip MACH_FLOOR=skip python3 bin/mach install --project <a new Git repository>

and a few of its files kept, with the install record cut down to list exactly those (their SHA-256 unchanged). Its
Python installer is `.factory/bin/mach`. Folder names are changed so no tool takes them for a real project's:
`dot-claude` is `.claude`, `dot-factory` is `.factory`, `dot-factory/program` is `.factory/bin`, and
`git-info-exclude` is `.git/info/exclude`. The tests put them back (upgrade_test.go, fixture0381).
