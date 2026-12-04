# Writing a driver

A driver proves one check from outside. It is a short shell script the verifier writes at
`evidence/checks/<ID>/driver.sh`, and `mach verify capture <ticket> <ID>` runs it (several IDs, or `all`, share one
start of the app). A scenario of ordinary size is about a dozen lines.

MACH does the rest. Before the driver runs, MACH starts the app from `verify.run`, waits until it is ready and seeds
it. Afterwards it stops the app and everything the driver started, also when the driver fails or runs out of time. A
driver never starts, waits for or stops the app, never cleans up processes, and never names evidence files by hand.

## How a driver runs

- With `sh`, from the build's checkout (the working folder, `$MACH_VERIFY_WORKDIR`). Read the checkout; never change it.
- With `mach` first on its PATH: the program running the verification, so the commands below are always this version's.
- Its standard output and standard error are kept in the check's `run.log`.
- Its exit code says whether the driver did its work, not whether the check passed. A check that does not hold is
  something to record as a failure (`mach verify record <ticket> <ID> --result fail`).
- On Windows, `sh` comes with Git for Windows; its `usr\bin` folder must be on PATH.

## What the driver gets from the environment

| Variable | What it holds |
|---|---|
| `MACH_BASE_URL` | The running app's base address, such as `http://127.0.0.1:4173`. Not set when MACH started no app. |
| `MACH_VERIFY_CHECK` | The check this driver proves, such as `AC-01`. |
| `MACH_VERIFY_CHECK_DIR` | The check's evidence folder. Every helper below saves into it. |
| `MACH_VERIFY_EVIDENCE` | The ticket's evidence folder. |
| `MACH_VERIFY_WORKDIR` | The build's checkout. |
| `MACH_VERIFY_KIT` | The project's verify kit (`.factory/verify-kit`), when it exists. |

## The helper commands

Every helper is `mach verify do <helper> ...`. Each one saves what it saw into the check's folder, with a name that
says what it is. Numbered files count from `01` in each capture (`01-get-cart.http`, `02-post-cart.http`,
`03-tool.log`). `--name` gives a file a name of your own instead.

What a script needs is printed on standard output: a response body, a saved file's path, a command's output. A line
saying what was done goes to standard error. Both end up in `run.log`.

Exit codes:

- **0**: done.
- **1**: an expectation did not hold, or the helper refused, and it says why on standard error. A `NOT seen` line is
  then kept in `observed.txt`.
- **2**: the command line was not understood.

So `set -e` stops the driver at the first expectation that does not hold, and `if mach verify do ...; then` works.
When a driver stops at an expectation, capture answers `NOT_SEEN`: record the check as failed, with its folder as the
evidence. To check several things and go on past one that fails, end that line with `|| true`.

Flags may come before or after the arguments. Put `--` before a command to run and before text that starts with `-`.

### http

```
mach verify do http <METHOD> <path or local URL> [flags]
```

Sends one request to the app. A path such as `/cart` is joined to `MACH_BASE_URL`. Saves the request and the whole
response (status, headers, body) as a `.http` file. A 4xx or 5xx answer is an answer, not a failure: it may be exactly
what the spec expects.

| Flag | Meaning |
|---|---|
| `--json-body JSON` | A JSON body, sent with `Content-Type: application/json`. Quote it for the shell: `'{"item": 42}'`. |
| `--data TEXT` | A body as given. |
| `--data-file FILE` | A body read from a file. |
| `--form NAME=VALUE` | A form body (repeatable). |
| `--header 'Name: value'` | A request header (repeatable). |
| `--name NAME` | The saved file's name (`.http` is added when it has no extension). |
| `--print body\|status\|path` | What to print: the response body (the default), the status code, or the saved file's path. |
| `--expect-status N` | Exit 1 when the status is not N. |
| `--expect-text TEXT` | Exit 1 when the body does not contain TEXT. |
| `--what TEXT` | What the expectation shows, in the spec's words, for `observed.txt`. |
| `--timeout SECONDS` | How long to wait for the answer (default 30). |

It fails (exit 1) when the address is not on this machine (`not-local`), when MACH started no app and a path was given
(`no-app`), and when nothing answers (`no-answer`). It reaches `localhost`, `127.0.0.1` and `::1` only. A redirect is
followed only while it stays on this machine; a redirect elsewhere is returned as the answer.

### screenshot

```
mach verify do screenshot <path or local URL> <name> [--selector CSS] [--viewport] [--timeout SECONDS]
```

Saves a PNG of a page (`.png` is added unless the name ends in `.png`, `.jpg` or `.jpeg`) through the Playwright
command line: the project's own (`node_modules/.bin/playwright`) first, then one on PATH. Prints the file's path. The
whole page by default; `--viewport` for only what fits in the window. `--selector` waits until that element is on the
page.

When no browser can take it, it exits 1 (`no-screen`) and says what Playwright said. Save the page's HTML instead with
`mach verify do http GET <path> --name <name>.html`, and say so in the record's note. When `mach verify start` says
`evidence_mode: headless`, do not try at all.

### run

```
mach verify do run [flags] -- <command> [<argument>...]
```

Runs one command, without a shell, in the build's checkout. Saves a transcript (the command, its standard output, its
standard error, its exit code and how long it took) and adds `{command, exit_code, check}` to the check's
`exit-codes.json`. Prints the command's standard output. The command's own exit code is something it saw, not a
failure of the helper: `run` exits 0 whatever it was, unless `--expect-exit` says otherwise.

| Flag | Meaning |
|---|---|
| `--expect-exit N` | Exit 1 when the command ends with another code. |
| `--what TEXT` | What `--expect-exit` shows, for `observed.txt`. |
| `--input TEXT` | Text for its standard input. |
| `--env NAME=VALUE` | An environment variable for it (repeatable). |
| `--dir FOLDER` | Where to run it (default: the build's checkout). |
| `--name NAME` | The transcript's name (`.log` is added when it has no extension). |
| `--print output\|errors\|code\|path` | Its standard output (the default), its standard error, its exit code, or the transcript's path. |
| `--timeout SECONDS` | When to stop it (default 120). It then has exit code 124. |

A program that is not installed has exit code 127, and the transcript says so. For a shell pipeline, run
`sh -c '...'` as the command.

### expect

```
mach verify do expect "<what the spec says>" [--text TEXT | --file FILE] <conditions>
mach verify do expect "<what the spec says>" --held yes|no
```

Notes in `observed.txt` whether what the spec says was seen (`seen: ...` or `NOT seen: ...`), and exits 1 when it was
not. Write the first argument in the spec's own words. A pass cannot be recorded for a check whose latest capture noted
something NOT seen.

The text to look in is `--text`, a file (`--file`), or else standard input. The conditions, all of which must hold:

| Flag | Holds when |
|---|---|
| `--contains TEXT` | The text contains TEXT (repeatable). |
| `--lacks TEXT` | The text does not contain TEXT (repeatable). |
| `--equals TEXT` | The text is TEXT, leading and trailing space aside. |
| `--matches RE` | The text matches the regular expression (Go syntax). |
| `--field PATH` | Look at one value of JSON text first, by a dotted path such as `items.0.name` (a number picks from a list). A string is compared as it is, anything else as compact JSON. |

`--held yes|no` stands alone, for something the driver worked out itself.

### wait-for

```
mach verify do wait-for "<what>" (--url PATH [--status N] [--contains TEXT] | --port N | --file NAME | -- <command>...)
```

Asks again and again until it is so, or the time is up: a page answers (with that status, or containing that text), a
port on this machine accepts a connection, a file exists, or a command ends with 0. `--timeout SECONDS` (default 30),
`--every SECONDS` between tries (default 0.5). Notes `waited for <what>: yes`, or `waited N seconds for <what>: it did
not happen` and exits 1.

### note

```
mach verify do note "<what was observed>"
```

Prints `[<ID>] <text>` and keeps it in `observed.txt`.

### save

```
mach verify do save <name> [--text TEXT | --file FILE]
```

Saves text, a file, or else standard input into the check's folder under that name. Prints the saved file's path.
Use it for what the app holds before and after a step (`db-before.json`, `db-after.json`).

### discover

```
mach verify do discover [<start path>] [--name discovered.json]
```

What the app answers, without reading its code: the start page (default `/`, saved as `discover-start.http`) and each
link and form on it that stays on the same address, one level deep, with its status, at most 60. Saves the list as JSON
and prints one line per path (`200  /cart`). Use it when the builder left no entry points note, instead of guessing
routes.

### port-open

```
mach verify do port-open <port> [--host localhost|127.0.0.1|::1]
```

Prints `open` when a connection is accepted; otherwise exits 1 (`port-closed`).

### path

```
mach verify do path <name>
```

Prints the path of a file in the check's folder, for a program that writes evidence itself. The name always stays
inside the folder: `../x.txt` is `x.txt` there.

## The verify kit

`.factory/verify-kit/` holds what earlier tickets found works: seeding, faked outside services, signing in. A driver
finds it in `$MACH_VERIFY_KIT`: source a shell file (`. "$MACH_VERIFY_KIT/seed.sh"`) or read a data file. Add a file
you wrote in the evidence folder with `mach verify kit <ticket> --add <file> --as <name>` (`.sh`, `.json`, `.sql`,
`.txt` and other text files; never a secret).

## Drivers from MACH 0.38.1

MACH 0.38.1 drivers were Python (`driver.py`, importing `mach_verify`). This version never runs them. A check whose
only driver is a `driver.py` is a check with no driver yet: capture says it was written for an earlier version, and
the verifier writes it again as `driver.sh`. A Python file in the kit is listed the same way: write what it did again
as a shell file.

## Examples

### An API call with an expectation

```sh
set -e
mach verify do http GET /cart --name cart-before > /dev/null
added=$(mach verify do http POST /cart --json-body '{"item": 42}' --expect-status 201 --what "the item is added")
mach verify do expect "the cart holds one item" --text "$added" --field count --equals 1
mach verify do http GET /cart --expect-text '"items":[42]' --what "the cart lists item 42" > /dev/null
status=$(mach verify do http POST /cart --json-body '{}' --print status)
mach verify do expect "an add without an item is refused" --held "$([ "$status" = 400 ] && echo yes || echo no)"
```

### A page screenshot

```sh
set -e
page=$(mach verify do http POST /invites --form email=sam@example.com --expect-status 200 --what "the invitation is accepted")
mach verify do expect "the exact message" --text "$page" --contains "Invitation sent to sam@example.com"
team=$(mach verify do http GET /team --name team.html)
mach verify do expect "the Members page shows 4 of 5 seats" --text "$team" --contains "4 of 5 seats"
if ! mach verify do screenshot /team after-invite --selector ".members"; then
  mach verify do note "no browser here: the Members page is kept as team.html"
fi
```

### A command-line check

```sh
set -e
mach verify do save input.txt --text "alpha
beta"
out=$(mach verify do run --expect-exit 0 -- ./tool count "$(mach verify do path input.txt)")
mach verify do expect "it counts two lines" --text "$out" --equals 2
mach verify do run --expect-exit 2 --what "a missing file is an error" -- ./tool count missing.txt > /dev/null
err=$(mach verify do run --print errors -- ./tool count missing.txt)
mach verify do expect "the error names the file" --text "$err" --contains "missing.txt: no such file"
```
