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

Product Studio also has a visual app that runs on your own machine. Its host is one small program, built for Apple silicon Macs and for Linux (arm64 and amd64) and attached to each [MACH release](https://github.com/swiftj/mach-harness/releases). There is no build for Intel Macs or Windows. The macOS programs are not notarised, so macOS refuses a copy downloaded in a browser; install them through the installer. The installer fetches it for you: `mach install` and `mach programs` download the file for your machine from the release that matches the installed MACH version, check it (see below), and put it at `.factory/bin/mach-studio` (git-ignored). Nothing else is downloaded. Each time you start Product Studio, MACH starts the app quietly on your computer, if it is not already running for the project, and shows you its link. It opens your browser when you type `/mach-studio` with nothing after it, when you say "open the app", or when you click the link. The app keeps running until `/mach-studio stop` or until the computer restarts. `/mach floor` opens the Factory Floor the same way.

If the download is not possible (offline, no build for your machine, or a version with no release yet), the install still succeeds and says so; everything else works without the app. Pass `--no-studio` to skip it.

## The Factory Floor

The Factory Floor is a live view of the Factory in your browser: slices and tickets moving through the stations, review rounds, executions and their evidence. It has four workspaces: the Line (stations as columns, tickets as rows; the default, key `1`), the Floor (the isometric Factory Atlas, key `2`), Analytics (key `3`) and Decisions (the architecture decisions in force, key `4`). Selecting a ticket on the Line says why it is there, what it needs from a person and where the time went. Its program, `mach-observer`, is published beside the Product Studio host, for the same machines, and the installers fetch and check it the same way and put it at `.factory/bin/mach-observer` (git-ignored). Releases made before it shipped have no such file; the install then says so in one line and succeeds. Pass `--no-floor` (or set `MACH_FLOOR=skip`) to skip it; `MACH_FLOOR_URL` fetches it from another place, as `MACH_STUDIO_URL` does for the studio. Evidence screenshots and recordings are shown only when `.factory/config.json` sets `"floor": {"evidence_media": true}`. `.factory/bin/mach installed` says whether each program is installed, and `mach-studio --version` / `mach-observer --version` which release it was built for (the install manifest records the same).

Ask the run skill to "open the Factory Floor" (or "watch the factory"). It starts the observer for the session, which prints a one-time link to `127.0.0.1`; the link for a second browser is kept in `.factory/local/observer/link`. There is no new command. The observer reads the Factory's files. A person can decide there what waits for them and stop a running Factory; it never starts, enables, pauses or dispatches anything, holds no MACH lock, and stopping it never affects the line. With no Factory state on the machine, it shows a clearly labelled Simulation instead of Live Factory.

## MACH's program, `mach`

MACH is one program, `mach`, at `.factory/bin/mach` (git-ignored). It carries the skill files, agent definitions, templates and belt workflow it installs, so the files in a project always match the program's version. `install.sh` downloads it and runs `.factory/bin/mach install`, which writes those files and copies the program into place. Its own commands:

| Command | What it does |
| --- | --- |
| `mach install` | Installs or updates MACH in the project (flags: `--dry-run`, `--force`, `--no-scaffold`, `--no-studio`, `--no-floor`, `--isolation`, `--share-settings`). |
| `mach installed` | What is installed, what you changed, the programs in `.factory/bin` and the open tickets. (`/mach status` is the Factory's: each ticket's next step.) |
| `mach upgrade` | Brings `.factory/bin/mach` to the newest release, or `--release <version>`, then installs that release's files. |
| `mach upgrade --back` | Puts back the program the last upgrade replaced. |
| `mach programs` | Brings the two apps to the installed release (`--only`, `--release`, `--newer`). |
| `mach uninstall` | Removes what MACH installed (`--dry-run`, `--force`). Your tickets, specs and records stay. |

`mach upgrade` downloads the new program beside the one in place (`.factory/bin/mach.new`), checks it against the release's `SHA256SUMS` and its build provenance as below, and has it answer `mach version`. Only then does it replace the program, keeping the one before as `.factory/bin/mach.previous`, and run the new program's `install`. A download that fails a check, or a program that answers as another release, changes nothing. `MACH_RELEASE_URL` fetches a release from a mirror or a local folder (`file://...`); a mirror has no "newest", so give `--release` with it.

## Updating from MACH 0.38

MACH 0.38.1 (also tagged `python-final`) was the last version written in Python; a project on 0.38 updates in place. Run `install.sh` again in the project. It puts the program at `.factory/bin/mach` in place of the 0.38 installer, and the first `mach install` removes every file 0.38 installed that this version does not write, as its install record lists them (each skill's `scripts/` folder and the old installer among them). A file of MACH's own that you changed is saved in `.factory/mach-backup-<time>/` before it is removed, and the install says so. Your tickets, specs, ticket folders, the Factory's records (`.factory/intake`, `.factory/local`) and your settings stay as they are; the update adds any setting your `.factory/config.json` does not have yet, at its default, and names it. The internal errors recorded on this machine by the earlier version (`.factory/local/faults`) are cleared, as every update does.

Two things to know afterwards:

- **The background Factory asks for your consent again.** The tools an unattended run may use now name MACH's own program in place of 0.38's scripts, so a consent recorded by 0.38 no longer covers them. `/mach factory status` says so; start it again with `/mach factory start`.
- **Verify drivers are written again.** A check's driver is now a shell script that calls `mach verify do`. A driver 0.38 saved is written again the first time its check is verified; nothing else is needed.

## Other machines

`mach` is released for macOS on Apple silicon only. On any other machine `install.sh` says so and how to build it from a checkout of MACH's repository, which needs Go: `make mach-linux` builds `apps/mach/bin/mach-linux-amd64` and `-arm64`, `make mach-windows` builds `apps/mach/bin/mach-windows-amd64.exe` and `-arm64.exe`. Run the one for your machine in your project with `install`, or run `install.sh` with `MACH_SOURCE=<checkout>`. These builds are not released and not verified, and `mach upgrade` does not fetch them. The two apps are published for Linux too, and `mach programs` fetches them there.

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

**MACH itself.** Each release from 0.50.0 carries `mach-darwin-arm64`, listed in `SHA256SUMS` and attested by the release workflow like the apps. `install.sh` downloads it and `SHA256SUMS`, compares its SHA-256 with `sha256sum` or `shasum`, and, when the GitHub CLI (`gh`) is installed and signed in, runs `gh attestation verify` on it with the same rule as for the apps below. Then the program must answer `mach version` as the release it was downloaded as. All of this happens before the program is put in place. A failed check refuses the install: nothing is installed, the downloads are removed, and nothing unchecked is tried instead. A release without `mach-darwin-arm64` (every release before 0.50.0) is refused. Without `gh` the line says the build provenance was not verified; `MACH_REQUIRE_PROVENANCE=1` refuses instead. `MACH_SOURCE=<checkout>` installs a build made in a checkout, unverified (refused under `MACH_REQUIRE_PROVENANCE=1`); `MACH_REF` is no longer used, since a branch has no prebuilt program. `mach upgrade` checks a new program the same way. The install manifest (`.factory/.mach-manifest.json`: `source`, and `programs` for `.factory/bin/mach`) records where the program came from and how it was checked. Not verified: `install.sh` itself, which comes from the `main` branch (each release also carries the copy it was built with); to avoid trusting that, read it before running it.

**The programs.** Each downloaded program is compared with the SHA-256 listed in the release's `SHA256SUMS`. That file comes from the same place as the program, so on its own it catches a broken or incomplete download, not a replaced one. When the program comes from the project's GitHub release and the GitHub CLI (`gh`) is installed and signed in, the installer also runs `gh attestation verify` on it, which checks that the release workflow built it; if that check fails the program is refused (the rest of MACH still installs). Without `gh` the note says the build provenance was not verified; set `MACH_REQUIRE_PROVENANCE=1` to refuse the program instead. A release fetched from `MACH_STUDIO_URL`, `MACH_FLOOR_URL` or `MACH_RELEASE_URL` (a mirror or a local folder) is checked against its checksum only, and the note says so. Each release also carries an SPDX SBOM per program (`<program>.spdx.json`).
