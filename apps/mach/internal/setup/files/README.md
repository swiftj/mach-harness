This folder is filled before mach is built, with the files `mach install` writes into a project: the skill files,
agent definitions, templates and belt workflow from the repository's root. Everything here but this file is ignored by
Git. `sh apps/mach/build.sh` fills it; so does `go generate ./internal/setup` or
`go run ./internal/setup/fill ../..` from `apps/mach`. A mach built while it holds only this file cannot install.
