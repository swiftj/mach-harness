// Package build is skills/build/scripts/build.py, the build station, in Go: `mach build <command> ...` behaves as
// `build.py <command> ...` does, byte for byte (stdout, stderr, exit code, every file written). build.py stays the
// reference: where unsure, run it and look. Each part of build.py lives in its own file, named in that file's first line.
//
// Conventions every file of this package follows:
//
// Refusals. `raise BuildError(message, code=...)` is `return ..., Refuse(message, code)` (Refusef formats). A refusal is
// an ordinary Go error of type *BuildError {Message, Code}; `except BuildError as exc` is `if b, ok := AsBuildError(err)`.
// Main prints "refused: <Message>" on stderr, records gate.evaluated with Code, and exits 1. A command not ported yet
// refuses with code "not-ported".
//
// Other exceptions. A function that can raise returns error as its last result. Python's OSError is any os-package
// error (or *OSError); ValueError is *ValueError, pyjson's *JSONDecodeError and *DecodeError; IsOSError and IsValueError
// are `except OSError` / `except ValueError`, so `except (OSError, ValueError)` is `IsOSError(err) || IsValueError(err)`,
// and any other error (adr's TypeError, ...) is not caught by them. An exception build.py catches nowhere may instead be
// raised with Raise(err) (a panic carrying *Exception), as Git does; Catch(func() error) is `except Exception` and turns a
// Raise (or any panic) and a returned error alike into the error. A non-refusal error that reaches Main is raised there,
// so the program's main hands it to the fault recorder and exits 1, as Python's traceback does.
//
// Answers. A command prints its JSON answer with Answer(value, ensureASCII): ensureASCII true is
// `print(json.dumps(v, indent=2))`, false is `..., ensure_ascii=False))`; copy which the Python line uses. Other lines go
// through Print (stdout) and Warn (stderr), never fmt.Print or os.Stdout: the lib `run` command captures Stdout/Stderr.
// Build answers as *pyjson.Map (pyjson.M("key", value, ...)) in the Python dict's key order.
//
// Arguments. args is *Args: one field per argparse dest, CamelCase. An optional string is *string, nil for None (Given(p)
// is `if args.x:`, Str(p) is `args.x or ""`); lists ([]string) are nil for None; flags are bool; --grant is *int64;
// --via is "terminal" by default where the command has it and "" where it has not; args.TaskValue() is
// getattr(args, "task", None) as a JSON value. Kind is a string (required where defined).
//
// State. A Cell holds cell.json (Info), the settings (Config) and build.json (State) as *pyjson.Map: change them in place
// and call cell.Save() (build.json, ensure_ascii=False) or cell.SaveInfo() (cell.json, ASCII), each of which sets
// updated_at first, exactly as Python. Read values with the pyjson helpers (Get, GetOr for dict.get(k, default), Dict,
// List, Str, Int, Truthy, Equal for ==); Key(d, k) is d[k] (a KeyError is raised); OrEmpty(v) is `(v or {})`. A Lane or
// the join's Checkout is a *Cell whose Kind (CellKind) overrides Work, Save, SaveInfo, Tick and AllDoneHint, with Parent
// set to the ticket's cell; `isinstance(cell, Lane)` is a type assertion on cell.Kind.
//
// Commands run. Git(cwd, args...) is build.py's git(): capture_output, text, this program's stdin, the environment Python's
// children get (pyjson.Environ: the process's own, with Python's LC_CTYPE=C.UTF-8 coercion); git or the folder missing is
// raised. RunCommand(cell, command, timeout, folder) is run_command: a project command through shlex and commandenv's
// environment, stdin /dev/null, errors="replace", 124 on timeout. Any other subprocess.run is Run(argv, cwd, RunOpts{...})
// with the same arguments as the Python call. Which is shutil.which.
//
// Time and randomness. NowISO() is now(); Now is the clock and Monotonic is time.monotonic(): package variables that tests
// set. A float that must equal Python's is rounded with pyjson.Round(x, n) (round(x, n)) or pyjson.RoundInt (round(x));
// write products as float64(a*b) so Go does not fuse them.
//
// Text. Python's str and re work on Unicode; Go's do not. Use pyjson's Split (str.split()), Strip/LStrip/RStrip,
// Splitlines, Len and Slice (by code point), ReadText (read_text: strict UTF-8, universal newlines), Path/Join/Resolve
// (pathlib); in patterns, S, D and W are Python's \s, \d and \w; a `$` that Python lets match before a final newline is
// `\n?\z`; a look-around, a backreference or a Unicode \b is written by hand (see IDFindAll, HexColorSearch, PlanSection).
//
// Messages are build.py's, character for character: they still say "build.py" where Python's do.
package build
