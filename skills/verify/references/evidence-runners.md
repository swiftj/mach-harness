# Evidence runners by app type

Read only the section for the cell's `app_type`. Each says how to drive the slice from outside, what to capture, and what to name the files so `verify.py finish` finds the evidence it requires. This applies to checks marked `drive`; a check marked `tests` is audited from its `tests.log` and needs nothing here.

In every type:

- **MACH runs the app.** For a server, emulator or desktop program, `verify.py capture` starts it from the project's `verify.run`, waits until it is ready, seeds it, passes its address to every driver (`mv.base_url()`), and stops it afterwards. Never start, wait for or stop the app in a driver. Without a `verify.run`, find the way once and keep it with `verify.py save-run` (the skill's step 2).
- **One small driver per check**, `evidence/checks/<ID>/driver.py`, run with `verify.py capture <ticket> <ID>` (several IDs, or `all`, share one start of the app). Use the helper module (`import mach_verify as mv`): it saves every request, command, screenshot and note into that check's folder with names that say what they are. Import shared setup from the project's verify kit, and add to it with `verify.py kit` what later tickets can use.
- **One plain command per call (a Factory run is unattended).** Only the station scripts and Python may run. Never chain commands, never redirect (`>`, a heredoc), never `cd`, and never set shell variables. A tool this section names that is refused there (a browser, a terminal recorder, `curl`) is a gap to report: let `verify.py finish` say the evidence is incomplete, and do not route the tool around the refusal. A browser or screen capture is the exception: `verify.py start` checks itself whether one can start here, and when none can it asks for evidence that needs no screen (`capture_instead`; see "Without a screen" below).
- Use synthetic data, on the app's own test data store, so nothing touches the project's own folder or real data.

## web

- **Drive it:** `mv.http` for what the server answers (each request and response saved as a `.http` file), and `mv.screenshot(path, name)` at each Then step that shows something to a person (a PNG, through the project's Playwright or one on this machine). Take before and after screenshots for anything that changes what is displayed.
- **Capture:** screenshots (`.png`). A recording (`.webm`, `.mp4`) or a Playwright trace (`.zip`) only when the project's `verify.required_evidence` asks for one for `web`.
- **Work with what is installed; download nothing.** `mv.screenshot` raises `NoScreen` when no browser can start; save the page's HTML with `mv.http` instead and say so in the note.
- **Also check, and note in the record:** the exact visible text of every message; that controls are labelled; that a refusal leaves the displayed state unchanged.

### Without a screen (web, desktop, mobile)

When `verify.py start` says `evidence_mode: headless`, no screen can be captured here. Do not try a browser. For web, `mv.http` against the app MACH started: each request and response, and the page's HTML as served. For desktop and mobile, the app's own test harness or command line through `mv.run`. Check the exact text of every message in what was saved. Say in your report that there are no screenshots, in the station's words.

## cli

- **Drive it:** `mv.run([...])` for each command, in a clean temporary directory. It writes a transcript with the command, standard output, standard error and exit code, and adds an entry to the check's `exit-codes.json`; `verify.py finish` checks that every driven check has one.
- **Also check:** `--help` output for the new command or flag; that errors go to standard error with a non-zero exit code; that a refusal writes nothing.

## api, rest, grpc

- **Drive it:** `mv.http(method, path, json_body=...)` against the service MACH started; `mv.run(["grpcurl", ...])` for gRPC when it is installed.
- **Capture:** each request and full response (status and headers) is saved by the helper. For a check that asserts a side effect, or that none happened, save the data store's state before and after (`mv.save("db-before.json", ...)`).
- **Contracts:** compare each response with the contract file listed in the plan: every field and error the contract names, nothing it does not. `verify.py start` already checked the contract files are well formed and saved `contract-check.log`.

## desktop, mobile

- **Drive it:** the platform's automation through `mv.run`: the iOS Simulator tools (`xcrun simctl`), Android `adb`, or OS-level input tools such as `cliclick` or `xdotool`, against the app MACH started from `verify.run` in a simulator, emulator or scratch profile.
- **Capture:** a screenshot (`.png`) at each Then step, and a recording (`.mp4`, `.mov`) of each flow. `xcrun simctl io` and `adb shell screenrecord` can record.
- **When it cannot run here:** a mobile app with no `verify.run` and no `xcrun`, `adb` or emulator is proven by its tests for that ticket; `start` says so.

## library

- **Drive it:** as a consumer would. The driver imports the package only through its public interface, the one in the plan's contract (`capture` runs it from the `workdir` with the `workdir` on the import path), performs the check and prints what it called and what came back. Do not import internals, and do not reuse the builder's fakes: write your own stand-ins, or take them from the kit.
- **Also check:** that the public interface matches the contract file: every name it declares exists with that shape, and nothing extra is exported. Save what you compared with `mv.save("api-surface.txt", ...)`.
