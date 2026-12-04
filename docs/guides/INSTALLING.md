# Installing MACH: the programs and what is verified

The [README](../../README.md) has the two install commands. This page covers where MACH's own tickets go, the two optional browser programs, and exactly what the installer checks.

## Where MACH's own tickets go

The first install writes `.factory/config.json` and sets `tickets.provider` in it. When the project is the top of a Git repository whose `origin` remote is on GitHub, it is `github`: tickets MACH files itself, such as the hardening ticket a weak first audit asks for, are GitHub issues in that repository, and their IDs are the issue numbers. Otherwise it is `local`: they are Markdown files in `.factory/tickets/`. A `.git` folder alone is not enough; the remote must be on GitHub. The installer reads only the repository's own settings, not the network, and says which it chose:

```
  tickets  MACH's own tickets will be GitHub issues in acme/widgets, the repository's origin remote
           To keep them on this computer instead, set "tickets.provider" to "local" in .factory/config.json.
```

or `MACH's own tickets will be kept in .factory/tickets/`, with the reason when the repository has no GitHub remote. `--dry-run` says what it would choose.

An install never changes `tickets.provider` once the file exists. A project installed before this that keeps its tickets locally, though it is on GitHub, stays local; the next update says once how to switch.

When GitHub cannot take a ticket (no `gh`, not signed in, no network, no permission), MACH files it in `.factory/tickets/` instead, says why, and carries on. `/mach doctor` says which tracker is set and, when `gh` is missing or not signed in, that MACH's own tickets are kept on this computer until it is.

## The visual Product Studio app

Product Studio also has a visual app that runs on your own machine. Its host is one small program, built for Apple silicon Macs and for Linux (arm64 and amd64) and attached to each [MACH release](https://github.com/swiftj/mach-harness/releases). There is no build for Intel Macs or Windows. The macOS programs are not notarised, so macOS refuses a copy downloaded in a browser; install them through the installer. Both installs fetch it for you: the one-command installer and `/mach:init` download the file for your machine from the release that matches the installed MACH version, check it (see below), and put it at `.factory/bin/mach-studio` (git-ignored). Nothing else is downloaded. Each time you start Product Studio, MACH starts the app quietly on your computer, if it is not already running for the project, and shows you its link. It opens your browser when you type `/mach-studio` with nothing after it (`/mach:studio` with the plugin), when you say "open the app", or when you click the link. The app keeps running until `/mach-studio stop` or until the computer restarts. `/mach floor` (`/mach:run floor`) opens the Factory Floor the same way.

If the download is not possible (offline, no build for your machine, or a version with no release yet), the install still succeeds and says so; everything else works without the app. Pass `--no-studio` to skip it.

## The Factory Floor

The Factory Floor is a live view of the Factory in your browser: slices and cells moving through the stations, review rounds, executions and their evidence. It has four workspaces: the Line (stations as columns, tickets as rows; the default, key `1`), the Floor (the isometric Factory Atlas, key `2`), Analytics (key `3`) and Decisions (the architecture decisions in force, key `4`). Selecting a ticket on the Line says why it is there, what it needs from a person and where the time went. Its program, `mach-observer`, is published beside the Product Studio host, for the same machines, and the installers fetch and check it the same way and put it at `.factory/bin/mach-observer` (git-ignored). Releases made before it shipped have no such file; the install then says so in one line and succeeds. Pass `--no-floor` (or set `MACH_FLOOR=skip`) to skip it; `MACH_FLOOR_URL` fetches it from another place, as `MACH_STUDIO_URL` does for the studio. Evidence screenshots and recordings are shown only when `.factory/config.json` sets `"floor": {"evidence_media": true}`. `bin/mach status` says whether each program is installed, and `mach-studio --version` / `mach-observer --version` which release it was built for (the install manifest records the same).

Ask the run skill to "open the Factory Floor" (or "watch the factory"). It starts the observer for the session, which prints a one-time link to `127.0.0.1`; the link for a second browser is kept in `.factory/local/observer/link`. There is no new command. The observer reads the Factory's files. A person can decide there what waits for them and stop a running Factory; it never starts, enables, pauses or dispatches anything, holds no MACH lock, and stopping it never affects the line. With no Factory state on the machine, it shows a clearly labelled Simulation instead of Live Factory.

## The native program (macOS on Apple silicon)

On a Mac with Apple silicon the installer also fetches `mach`, MACH's native program, from the same release, checked the same way, and puts it at `.factory/bin/mach` (git-ignored). Each station it has ported then runs as that program (`.factory/bin/mach stations` lists them; today the build station), and every other station runs in Python. On every other machine every station runs in Python, as before, and nothing about the program is downloaded or said. It is never kept from an earlier release: when the installer, an update or `mach-installer programs` cannot put this release's copy in place, it removes the one already there and says every station runs in Python here. Pass `--no-native` (or set `MACH_NATIVE=skip`) to skip it; that removes a copy already there too. `MACH_NATIVE_URL` fetches it from a mirror or a local folder, like `MACH_STUDIO_URL`. When `/mach doctor` finds that the program cannot run or answers for another release, `/mach doctor --fix` switches it off (`.factory/bin/mach.off`), so every station runs in Python; once the program answers correctly again, `/mach doctor --fix` switches it back on.

## The installer's name

The installer is `mach-installer`: `python3 .factory/bin/mach-installer status` shows what is installed, and `python3 .factory/bin/mach-installer uninstall` removes MACH. Until 0.50.0 it was `.factory/bin/mach`. Updating from such a release moves it: the new installer is written first, and only then is the old one replaced by the native program (on an Apple silicon Mac) or removed. The update says so once.

## How each ticket's work is kept apart

Each ticket is built in a checkout of its own under `.factory/worktrees/`. The first install writes `workspace.isolation` in `.factory/config.json`:

| Value | What it does |
| --- | --- |
| `auto` (the default) | A Git worktree, or a clone for each ticket where a sandbox stops Git making worktrees. MACH finds out for itself, says so once, and remembers it on this machine. |
| `worktree` | Always a Git worktree. Under a sandbox that protects the repository's Git folders, a ticket then cannot be opened, and `/mach doctor` says so. |
| `clone` | Always a clone for each ticket. |

Under Claude Code's sandbox a clone cannot be made (the sandbox refuses a new repository its own `.git/config`), and a worktree can: leave the setting at `auto`. `bash docs/guides/sandbox-probe.sh`, run in the project inside the sandbox, shows what a sandbox refuses.

When the installer runs in a terminal and the configuration does not say yet, it asks: "How should MACH keep each ticket's work apart?", with those three choices (Return takes the first). Otherwise it takes `auto` without a question. `--isolation auto|worktree|clone`, or `MACH_ISOLATION=auto|worktree|clone`, chooses without a question. An update never changes a value already in the file.

An update also adds every setting the file does not say yet, at its default, and names what it added, so each setting can be seen and changed in `.factory/config.json`. MACH behaves the same afterwards: a missing setting already meant its default.

## Claude Code in a sandbox

When Claude Code runs in its sandbox, commands cannot write in your home folder, where package managers keep their caches. MACH needs nothing from you for this: for the commands its stations run, it points the cache of each package manager the project uses (npm, Yarn, pip, uv, Poetry, Gradle, Maven, Go, Bundler, Composer, NuGet, and Playwright's and Cypress's downloads) at `.factory/cache/` in the project when the usual one cannot be written. Your own settings are not changed, and the folder is never committed. For any other tool, give its variable in `commands.env` in `.factory/config.json`, for example `"CARGO_HOME": "{cache}/cargo"`; `/mach doctor` shows what MACH does for each tool. The sandbox's network rules are yours to set, in Claude Code's own settings: MACH does not change them. When the sandbox protects the repository's Git folders, MACH keeps each ticket's work in its own clone (see above); the sandbox must still let Git write under `.factory/worktrees` and fetch into the project's `.git`, which `/mach doctor` checks.

## What the installer verifies

**MACH itself.** Each release (after v0.12.0) carries `mach-<version>-source.tar.gz`, the repository at the release tag, listed in `SHA256SUMS` and attested by the release workflow like the programs. `install.sh` downloads that archive and `SHA256SUMS`, compares the archive's SHA-256 with `sha256sum` or `shasum`, and, when the GitHub CLI (`gh`) is installed and signed in, runs `gh attestation verify` on it with the same rule as for the programs below. All of this happens before any downloaded code runs. A failed check refuses the install: nothing is installed, the downloads are removed, and nothing unchecked is tried instead. A release newer than v0.12.0 without its archive is refused. Without `gh` the line says the build provenance was not verified; `MACH_REQUIRE_PROVENANCE=1` refuses instead. Releases up to v0.12.0 have no archive: their tag is downloaded and the line says the source was not verified (refused under `MACH_REQUIRE_PROVENANCE=1`, as are `MACH_REF` and `MACH_SOURCE`). The install manifest (`.factory/.mach-manifest.json`, `source`) records where the source came from and how it was checked. Not verified: `install.sh` itself, which comes from the `main` branch; to avoid trusting that, read it before running it.

**The programs.** Each downloaded program is compared with the SHA-256 listed in the release's `SHA256SUMS`. That file comes from the same place as the program, so on its own it catches a broken or incomplete download, not a replaced one. When the program comes from the project's GitHub release and the GitHub CLI (`gh`) is installed and signed in, the installer also runs `gh attestation verify` on it, which checks that the release workflow built it; if that check fails the program is refused (the rest of MACH still installs). Without `gh` the note says the build provenance was not verified; set `MACH_REQUIRE_PROVENANCE=1` to refuse the program instead. A release fetched from `MACH_STUDIO_URL` or `MACH_FLOOR_URL` (a mirror or a local folder) is checked against its checksum only, and the note says so. Each release also carries an SPDX SBOM per program (`<program>.spdx.json`).
