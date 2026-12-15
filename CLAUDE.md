# MACH: working on this repository

MACH is an agentic software factory that runs in Claude Code. This repository is its source:
one Go program, `mach`, in `apps/mach` (every station, the orchestrator, the Factory, Product
Studio's commands, and installing MACH), the skill files in `skills/`, agent definitions in
`agents/`, a belt workflow in `workflows/`, the templates a project is given in `templates/`,
two more Go programs in `apps/` (Product Studio's host and the Factory Floor's observer), and a
pnpm workspace in `web/`.

## Where things are written down

- What MACH does, station by station: `docs/BLUEPRINT.md`. Read the section for the area you
  are changing, not the whole file.
- How each station behaves: its `skills/<station>/SKILL.md`. Where it and the blueprint
  differ, the skill is right.
- How `mach` is written (packages, records, errors, words, tests): `apps/mach/CONVENTIONS.md`.
  Read it before changing `apps/mach`. What a command does and takes: `mach <command> --help`.
- Where the work stands and what is next: `docs/mach-next/NEXT.md`. Read it first in a new session, and keep it current.
- What was built in each milestone, and how far it was tested: `docs/mach-next/`.
- How the two apps should look and read: `docs/mach-next/STYLE_GUIDE.md`.

When a change alters what MACH does, update the matching section of `docs/BLUEPRINT.md`.

## Commands

- All Go tests: `make test` (mach, Product Studio's host and the observer). One area:
  `cd apps/mach && go test ./internal/<package>/...`. `go test` reruns only packages whose code
  changed, so `make test` while working is quick; `-count=1` runs everything again. The whole
  `apps/mach` suite takes a while: give it `-timeout 40m`.
- The texts and front matter: `make validate`. Both: `make check`.
- Before tagging a release: `make release-check` (`VERSION`, the README, the release notes and `NEXT.md` name the same
  release). The release workflow runs it first.
- Before finishing a change to `apps/mach`: `gofmt -l .` and `go vet ./...` there.
- Build the program: `make mach` (into `apps/mach/bin/mach`); `make mach-linux`,
  `make mach-windows` for other machines.
- Web, from `web/`: `pnpm typecheck`, `pnpm lint`, `pnpm build`;
  one app's unit tests: `pnpm --filter @mach/product-studio test`,
  `pnpm --filter @mach/factory-floor test`.

## Two kinds of rules, kept apart

The blueprint's invariants bind the Factory's own agents inside a project where MACH is
installed. They describe the product. They are not instructions for changing this repository.
