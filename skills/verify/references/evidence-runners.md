# Evidence runners by app type

Read only the section for the cell's `app_type`. Each says how to drive the slice from outside, what to capture, and what to name the files so `VERIFY finish` finds the evidence it requires. This applies to checks marked `drive`; a check marked `tests` is audited from its `tests.log` and needs nothing here.

In every type:

- **MACH runs the app.** For a server, emulator or desktop program, `VERIFY capture` starts it from the project's `verify.run`, waits until it is ready, seeds it, passes its address to every driver (`MACH_BASE_URL`), and stops it afterwards. Never start, wait for or stop the app in a driver. Without a `verify.run`, find the way once and keep it with `VERIFY save-run` (the skill's step 2).
- **One small driver per check**, `evidence/checks/<ID>/driver.sh`, a shell script run with `VERIFY capture <ticket> <ID>` (several IDs, or `all`, share one start of the app). Use the helper commands (`mach verify do <helper>`, with `http`, `run`, `screenshot`, `expect`, `note`, `save`, `wait-for`, `discover`, `port-open` or `path` as the helper): each saves what it saw into that check's folder with a name that says what it is. Use shared setup from the project's verify kit (`$MACH_VERIFY_KIT`), and add to it with `VERIFY kit` what later tickets can use.
- **One plain command per call (a Factory run is unattended).** Only MACH's program may run, as `VERIFY` commands; a driver's own lines run inside `VERIFY capture`, not as your commands. Never chain commands, never redirect (`>`, a heredoc), never `cd`, and never set shell variables. A tool this section names that is refused there (a browser, a terminal recorder, `curl`) is a gap to report: let `VERIFY finish` say the evidence is incomplete. The commands allowed there are the person's choice, so do not run that tool by another route. A browser or screen capture is the exception: `VERIFY start` checks itself whether one can start here, and when none can it asks for evidence that needs no screen (`capture_instead`; see "Without a screen" below).
- Use synthetic data, on the app's own test data store, so nothing touches the project's own folder or real data.

## Signing in (every type)

A check that needs a signed-in user signs in the way the project's `verify.sign_in` says, which `VERIFY start` gives as `sign_in` in `verify-start.json`. MACH signs in to nothing itself.

- **`kind: stand-in`**: the app has a local stand-in for its identity provider, used only when it runs for verification. `how` names the route or command that signs a test user in; call it from the driver (`mach verify do http GET /test/sign-in?user=pat`, or `mach verify do run -- <command>`) before the steps that need the user, and keep what came back like any other evidence.
- **`kind: test-accounts`**: test identities sign in through the app's own sign-in. Drive that sign-in as `how` says, as one of `users`.
- **`kind: none`**: the app has no sign-in; nothing to do.
- **The settings it names** (`env`) reach the app and the driver from the session MACH runs in. A driver reads them by name, for example `"$TEST_SIGN_IN_KEY"`, and never writes a value into evidence, a driver, the kit or a transcript. `env_not_set` lists the ones missing here: a check that needs one cannot sign in, so run `VERIFY cannot-drive` naming it.
- **Not set at all** (`set: false`): look for a way in first (the entry points note, the kit). With none, run `VERIFY cannot-drive` and say that signing in is what stops the checks; the person is told how to add `verify.sign_in`.
- A way of signing in that works and that later tickets can use (a short shell file that calls the stand-in) belongs in the kit: `VERIFY kit <ticket> --add <file> --as sign-in.sh`.

## web

- **Drive it:** `mach verify do http` for what the server answers (each request and response saved as a `.http` file), and `mach verify do screenshot <path> <name>` at each Then step that shows something to a person (a PNG, through the project's Playwright or one on this machine). Take before and after screenshots for anything that changes what is displayed.
- **Capture:** screenshots (`.png`). A recording (`.webm`, `.mp4`) or a Playwright trace (`.zip`) only when the project's `verify.required_evidence` asks for one for `web`.
- **Work with what is installed; download nothing.** `mach verify do screenshot` exits 1 (`no-screen`) when no browser can start; save the page's HTML with `mach verify do http GET <path> --name <name>.html` instead and say so in the note.
- **Also check, and note in the record:** the exact visible text of every message; that controls are labelled; that a refusal leaves the displayed state unchanged.

### Without a screen (web, desktop, mobile)

When `VERIFY start` says `evidence_mode: headless`, no screen can be captured here. Do not try a browser. For web, `mach verify do http` against the app MACH started: each request and response, and the page's HTML as served. For desktop and mobile, the app's own test harness or command line through `mach verify do run`. Check the exact text of every message in what was saved. Say in your report that there are no screenshots, in the station's words.

## cli

- **Drive it:** `mach verify do run -- <command> [<argument>...]` for each command, in a clean temporary directory (`--dir`). It writes a transcript with the command, standard output, standard error and exit code, and adds an entry to the check's `exit-codes.json`; `VERIFY finish` checks that every driven check has one.
- **Also check:** `--help` output for the new command or flag; that errors go to standard error with a non-zero exit code; that a refusal writes nothing.

## api, rest, grpc

- **Drive it:** `mach verify do http <METHOD> <path> --json-body '<JSON>'` against the service MACH started; `mach verify do run -- grpcurl ...` for gRPC when it is installed.
- **Capture:** each request and full response (status and headers) is saved by the helper. For a check that asserts a side effect, or that none happened, save the data store's state before and after (`mach verify do save db-before.json`).
- **Contracts:** compare each response with the contract file listed in the plan: every field and error the contract names, nothing it does not. `VERIFY start` already checked the contract files are well formed and saved `contract-check.log`.

## desktop, mobile

- **Drive it:** the platform's automation through `mach verify do run`: the iOS Simulator tools (`xcrun simctl`), Android `adb`, or OS-level input tools such as `cliclick` or `xdotool`, against the app MACH started from `verify.run` in a simulator, emulator or scratch profile.
- **Capture:** a screenshot (`.png`) at each Then step, and a recording (`.mp4`, `.mov`) of each flow. `xcrun simctl io` and `adb shell screenrecord` can record.
- **When it cannot run here:** a mobile app with no `verify.run` and no `xcrun`, `adb` or emulator is proven by its tests for that ticket; `start` says so.

## library

- **Drive it:** as a consumer would. The driver uses the package only through its public interface, the one in the plan's contract, through a small consumer program it runs with `mach verify do run` (`capture` runs the driver from the `workdir`), performs the check and keeps what it called and what came back. Do not import internals, and do not reuse the builder's fakes: write your own stand-ins, or take them from the kit.
- **Also check:** that the public interface matches the contract file: every name it declares exists with that shape, and nothing extra is exported. Save what you compared with `mach verify do save api-surface.txt`.
