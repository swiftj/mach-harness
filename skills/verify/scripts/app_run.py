"""MACH runs the app for verification: start it, wait until it is ready, seed it, and always stop it.

The recipe is the project's `verify.run` setting in .factory/config.json:

    "verify": {"run": {
        "start": "npm run dev -- --port 4173",          # any command: docker compose up, an emulator, a server
        "ready": {"url": "http://127.0.0.1:4173/"},     # or {"port": 4173}, or {"log": "Listening on"}
        "stop": "docker compose down",                  # optional; MACH always ends the process group as well
        "env": {"APP_ENV": "test"},                     # optional, synthetic values only
        "seed": "python3 .factory/verify-kit/seed.py",  # optional, run once the app is ready
        "base_url": "http://127.0.0.1:4173",            # optional; else taken from ready
        "timeout": 120                                  # seconds to wait for ready
    }}

`ready` may also be written as a plain string: an address (http://...), a port number, or a line the app prints.
`{port}` written anywhere in the recipe makes MACH pick a free port for each start. Nothing may answer at the ready address
before MACH starts the app, and ready means the started process is alive: MACH never drives another program by mistake.
A recipe may instead be keyed by app type ({"web": {...}, "api": {...}}).

Only the local machine: a ready address or base address must be on localhost, 127.0.0.1 or [::1].
Standard library only.
"""

import json
import os
import re
import shlex
import shutil
import signal
import socket
import subprocess
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any, Callable, Dict, List, Optional, Tuple

READY_TIMEOUT = 120
SETTLE = 0.5  # seconds the started process must stay alive once it looks ready
PORT_TOKEN = "{port}"  # written in a recipe where the port goes: MACH picks a free port for each start
STOP_TIMEOUT = 30
LOCAL_HOSTS = ("localhost", "127.0.0.1", "::1", "[::1]")
SECRET_NAME_RE = re.compile(r"(TOKEN|SECRET|PASSWORD|PASSWD|PRIVATE|API_?KEY|CREDENTIAL)", re.I)


class RecipeError(ValueError):
    """The recipe cannot be used as written; the message says what to change."""


def normalise(raw: Any) -> Dict[str, Any]:
    """The recipe in one shape, checked. Raises RecipeError with a plain sentence."""
    if not isinstance(raw, dict):
        raise RecipeError("verify.run must be an object with at least 'start' and 'ready'.")
    start = raw.get("start")
    if not isinstance(start, str) or not start.strip():
        raise RecipeError("verify.run needs 'start': the command that starts the app.")
    try:
        shlex.split(start)
    except ValueError as exc:
        raise RecipeError(f"verify.run 'start' cannot be read as a command: {exc}.")
    ready = raw.get("ready")
    if isinstance(ready, (int, float)) and not isinstance(ready, bool):
        ready = {"port": int(ready)}
    elif isinstance(ready, str):
        text = ready.strip()
        ready = ({"url": text} if re.match(r"^https?://", text, re.I) else {"port": int(text)} if text.isdigit()
                 else {"port": PORT_TOKEN} if text == PORT_TOKEN else {"log": text})
    if not isinstance(ready, dict) or not any(key in ready for key in ("url", "port", "log")):
        raise RecipeError("verify.run needs 'ready': an address to answer (url), a port to open (port) or a line the app prints (log).")
    recipe: Dict[str, Any] = {"start": start.strip(), "ready": {}}
    if ready.get("url"):
        url = str(ready["url"]).strip()
        if not is_local(url):
            raise RecipeError(f"verify.run 'ready' address {url} is not on this machine. MACH runs the app on localhost only.")
        recipe["ready"]["url"] = url
    if ready.get("port") is not None:
        if str(ready["port"]).strip() == PORT_TOKEN:
            recipe["ready"]["port"] = PORT_TOKEN
        else:
            try:
                port = int(ready["port"])
            except (TypeError, ValueError):
                raise RecipeError(f"verify.run 'ready' port must be a number, or {PORT_TOKEN} for one MACH picks.")
            if not 0 < port < 65536:
                raise RecipeError("verify.run 'ready' port must be from 1 to 65535.")
            recipe["ready"]["port"] = port
    if ready.get("log"):
        recipe["ready"]["log"] = str(ready["log"])
    stop = raw.get("stop")
    if isinstance(stop, str) and stop.strip() and not re.fullmatch(r"\s*kill( the)? process group\s*", stop, re.I):
        recipe["stop"] = stop.strip()
    seed = raw.get("seed")
    if isinstance(seed, str) and seed.strip():
        recipe["seed"] = seed.strip()
    env = raw.get("env")
    if env is not None:
        if not isinstance(env, dict) or not all(isinstance(k, str) and isinstance(v, (str, int, float)) for k, v in env.items()):
            raise RecipeError("verify.run 'env' must map names to plain values.")
        recipe["env"] = {key: str(value) for key, value in env.items()}
    base = raw.get("base_url") or base_from(recipe["ready"])
    if base:
        if not is_local(str(base)):
            raise RecipeError(f"verify.run 'base_url' {base} is not on this machine. MACH runs the app on localhost only.")
        recipe["base_url"] = str(base).rstrip("/")
    if raw.get("detached") is True:
        recipe["detached"] = True  # the start command starts the app in the background and ends; only `stop` stops it
    timeout = raw.get("timeout", READY_TIMEOUT)
    recipe["timeout"] = int(timeout) if isinstance(timeout, (int, float)) and not isinstance(timeout, bool) and 1 <= timeout <= 1800 else READY_TIMEOUT
    return recipe


def likely_stop(start: str) -> Optional[str]:
    """The command that most likely stops what a background start started, when the start's form says it; else None."""
    for up, down in ((r"\bdocker compose\b(.*?)\bup\b", "docker compose{} down"), (r"\bdocker-compose\b(.*?)\bup\b", "docker-compose{} down"),
                     (r"\bpodman compose\b(.*?)\bup\b", "podman compose{} down")):
        match = re.search(up, start)
        if match:
            files = " ".join(re.findall(r"(?:-f|--file|-p|--project-name)\s+\S+", match.group(1)))
            return down.format(" " + files if files else "")
    match = re.search(r"\bdocker run\b.*?--name[ =](\S+)", start)
    if match:
        return f"docker rm -f {match.group(1)}"
    return None


def secret_names(env: Dict[str, str]) -> List[str]:
    """Names that look like they hold a secret. A recipe is kept in the project's settings, so it holds none."""
    return sorted(name for name in env if SECRET_NAME_RE.search(name))


def is_local(url: str) -> bool:
    host = (urllib.parse.urlparse(url).hostname or "").lower()
    return host in LOCAL_HOSTS


def base_from(ready: Dict[str, Any]) -> Optional[str]:
    if ready.get("url"):
        parts = urllib.parse.urlparse(ready["url"])
        return f"{parts.scheme}://{parts.netloc}"
    if ready.get("port"):
        return f"http://127.0.0.1:{ready['port']}"
    return None


def describe(recipe: Dict[str, Any]) -> str:
    ready = recipe["ready"]
    how = (f"{ready['url']} answers" if ready.get("url") else f"port {ready['port']} opens" if ready.get("port") else f"it prints '{ready['log']}'")
    return (f"MACH starts the app with '{recipe['start']}'" + (" (in the background)" if recipe.get("detached") else "") + f", waits up to {recipe['timeout']} seconds until {how}"
            + (f", seeds it with '{recipe['seed']}'" if recipe.get("seed") else "")
            + (f", and stops it with '{recipe['stop']}' and by ending its process group." if recipe.get("stop") else ", and stops it by ending its process group."))


class LocalOnly(urllib.request.HTTPRedirectHandler):
    """Follow a redirect only while it stays on this machine."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):  # noqa: ANN001
        if not is_local(newurl):
            raise urllib.error.HTTPError(newurl, code, f"redirect to {newurl}, which is not on this machine, not followed", headers, fp)
        return super().redirect_request(req, fp, code, msg, headers, newurl)


LOCAL_OPENER = urllib.request.build_opener(LocalOnly)


def _answers(url: str) -> bool:
    if not is_local(url):
        return False
    try:
        with LOCAL_OPENER.open(url, timeout=2):
            return True
    except urllib.error.HTTPError:
        return True  # it answered; a 404 or 500 still means it is up
    except Exception:  # noqa: BLE001
        return False


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def fill(value: Any, port: int) -> Any:
    """The recipe with {port} replaced by the port MACH picked, everywhere it is written."""
    if isinstance(value, str):
        return value.replace(PORT_TOKEN, str(port))
    if isinstance(value, dict):
        return {key: (port if key == "port" and item == PORT_TOKEN else fill(item, port)) for key, item in value.items()}
    if isinstance(value, list):
        return [fill(item, port) for item in value]
    return value


def who_listens(port: int) -> str:
    """Which process listens on the port, when this machine can tell (lsof); else empty."""
    if not shutil.which("lsof"):
        return ""
    try:
        done = subprocess.run(["lsof", "-nP", f"-iTCP:{port}", "-sTCP:LISTEN", "-Fpc"], capture_output=True, text=True, timeout=5)
    except (OSError, subprocess.TimeoutExpired):
        return ""
    pid = next((line[1:] for line in done.stdout.splitlines() if line.startswith("p")), "")
    name = next((line[1:] for line in done.stdout.splitlines() if line.startswith("c")), "")
    return f" (process {pid}{', ' + name if name else ''})" if pid else ""


def _port_open(port: int) -> bool:
    for host in ("127.0.0.1", "::1"):
        try:
            with socket.create_connection((host, port), timeout=1):
                return True
        except OSError:
            continue
    return False


class App:
    """One run of the app. Use as a context manager: it is stopped on leaving, whatever happened."""

    def __init__(self, recipe: Dict[str, Any], cwd: Path, env: Dict[str, str], log: Path,
                 environment: Optional[Callable[[List[str]], Tuple[Dict[str, str], List[str]]]] = None) -> None:
        self.recipe, self.cwd, self.log = recipe, cwd, log
        self.port: Optional[int] = None
        if PORT_TOKEN in json.dumps(recipe):  # the recipe leaves the port to MACH: a free one for each start
            self.port = free_port()
            recipe = fill(recipe, self.port)
            self.recipe = recipe
        self.env = dict(env, **recipe.get("env", {}))
        if self.port is not None:
            self.env["MACH_APP_PORT"] = str(self.port)
        if recipe.get("base_url"):
            self.env["MACH_BASE_URL"] = recipe["base_url"]
        self.environment = environment
        self.process: Optional[subprocess.Popen] = None
        self.handle: Any = None
        self.ready = False
        self.problem: Optional[str] = None
        self.seconds = 0.0
        self.stopped_how: List[str] = []
        self.detached = False  # the start command ended well and the app runs on in the background (said, or inferred)
        self.needs_stop: Optional[str] = None  # set when a background start has no stop command: the likely one, or ""

    def _argv(self, command: str) -> Tuple[Dict[str, str], List[str]]:
        argv = shlex.split(command)
        if self.environment is not None:
            env, argv = self.environment(argv)
            env.update(self.env)
            return env, argv
        return dict(os.environ, **self.env), argv

    def _write(self, text: str) -> None:
        with self.log.open("a", encoding="utf-8") as handle:
            handle.write(text)

    def taken(self) -> Optional[str]:
        """What already answers where this app should, before MACH starts it; None when nothing does."""
        ready = self.recipe["ready"]
        if ready.get("url") and _answers(ready["url"]):
            port = urllib.parse.urlparse(ready["url"]).port or (443 if ready["url"].startswith("https") else 80)
            return f"{ready['url']} already answers, on port {port}{who_listens(port)}"
        if ready.get("port") and _port_open(int(ready["port"])):
            return f"port {ready['port']} is already taken{who_listens(int(ready['port']))}"
        return None

    def stop_needed(self) -> str:
        likely = likely_stop(self.recipe["start"])
        self.needs_stop = likely or ""
        return ("The app starts in the background, so MACH can stop it only with a stop command, and the recipe has none"
                + (f": add --stop \"{likely}\"." if likely else ": add --stop with the command that stops it."))

    def start(self) -> bool:
        self.log.parent.mkdir(parents=True, exist_ok=True)
        if self.recipe.get("detached") and not self.recipe.get("stop"):
            self.problem = self.stop_needed() + " MACH did not start it."
            return False
        busy = self.taken()
        if busy:
            # Never drive whatever happens to answer there: say what, and how to go on.
            self.problem = (f"Before MACH started the app, {busy}. MACH did not start it, so it cannot drive another program by mistake. "
                            f"Stop that program, or write {PORT_TOKEN} in verify.run where the port goes (for example "
                            f"'--port {PORT_TOKEN}' and ready 'http://127.0.0.1:{PORT_TOKEN}/'), and MACH picks a free port for each start.")
            self._write(f"\n=== {time.strftime('%Y-%m-%d %H:%M:%S')} not started: {busy}\n")
            return False
        self._write(f"\n=== {time.strftime('%Y-%m-%d %H:%M:%S')} $ {self.recipe['start']} (in {self.cwd})\n")
        started = time.monotonic()
        env, argv = self._argv(self.recipe["start"])
        self.handle = self.log.open("ab")
        try:
            self.process = subprocess.Popen(argv, cwd=str(self.cwd), stdout=self.handle, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL,
                                            env=env, start_new_session=True)
        except OSError as exc:
            self.problem = f"The start command could not run: {exc}."
            return False
        ready, limit = self.recipe["ready"], self.recipe["timeout"]
        while True:
            # Ready means the process MACH started is alive and answers. A start command that ends with an error is a failed start.
            # One that ends well started the app in the background (`docker compose up -d`): readiness is then the only sign of
            # life (nothing answered before MACH started it), and only the recipe's stop command can stop it.
            code = self.process.poll()
            if code is not None and code != 0:
                self.problem = (f"The start command ended (exit code {code}) before the app was ready, so MACH did not drive anything. "
                                f"What it printed:\n{self.tail(15)}")
                break
            if code == 0 and not self.detached:
                self.detached = True
                self._write("\n(the start command ended well: the app runs in the background; MACH waits for it to be ready)\n")
            if self._is_ready(ready):
                if not self.detached:
                    time.sleep(SETTLE)  # still alive a moment later: a start that answers and ends at once is not ready
                    if self.process.poll() is not None:
                        continue
                self.ready = True
                break
            if time.monotonic() - started >= limit:
                self.problem = f"The app was not ready after {limit} seconds, so MACH stopped it."
                break
            if time.monotonic() - started >= limit:
                self.problem = f"The app was not ready after {limit} seconds, so MACH stopped it."
                break
            time.sleep(0.25)
        self.seconds = round(time.monotonic() - started, 1)
        if self.ready and self.detached and not self.recipe.get("stop"):
            # Started in the background with no way to stop it: never driven. stop() tries the likely command once, to clean up.
            self.ready, self.problem = False, self.stop_needed()
        if self.ready and self.recipe.get("seed"):
            self._write(f"\n=== seed $ {self.recipe['seed']}\n")
            env, argv = self._argv(self.recipe["seed"])
            try:
                done = subprocess.run(argv, cwd=str(self.cwd), capture_output=True, text=True, errors="replace", env=env, stdin=subprocess.DEVNULL,
                                      timeout=max(30, limit))
                self._write(done.stdout + done.stderr + f"\n(seed exit code {done.returncode})\n")
                if done.returncode != 0:
                    self.ready, self.problem = False, f"The seed command failed (exit code {done.returncode})."
            except (OSError, subprocess.TimeoutExpired) as exc:
                self.ready, self.problem = False, f"The seed command did not finish: {exc}."
        return self.ready

    def _log_has(self, line: str) -> bool:
        try:
            return line in self.log.read_text(encoding="utf-8", errors="replace").rsplit("\n=== ", 1)[-1]
        except OSError:
            return False

    def _is_ready(self, ready: Dict[str, Any]) -> bool:
        if self.process is None or (self.process.poll() is not None and not self.detached):
            return False
        if ready.get("log") and not self._log_has(ready["log"]):
            return False
        if ready.get("port") and not _port_open(int(ready["port"])):
            return False
        if ready.get("url") and not _answers(ready["url"]):
            return False
        return True

    def stop(self) -> None:
        """Always safe to call; runs the stop command if any, then ends the whole process group. A background start with no stop
        command, that did start something, gets the likely stop command once, so nothing is left running."""
        command = self.recipe.get("stop") or (self.needs_stop if self.detached and self.needs_stop else None)
        if command:
            try:
                env, argv = self._argv(command)
                done = subprocess.run(argv, cwd=str(self.cwd), capture_output=True, text=True, errors="replace", env=env,
                                      stdin=subprocess.DEVNULL, timeout=STOP_TIMEOUT)
                self._write(f"\n=== stop $ {command} (exit code {done.returncode})\n{done.stdout}{done.stderr}")
                self.stopped_how.append("stop command")
            except (OSError, subprocess.TimeoutExpired) as exc:
                self._write(f"\n=== stop command did not finish: {exc}\n")
        if self.process is not None:
            for sig, wait in ((signal.SIGTERM, 10), (signal.SIGKILL, 5)):
                try:
                    os.killpg(self.process.pid, sig)
                except (ProcessLookupError, PermissionError, OSError):
                    break
                try:
                    self.process.wait(timeout=wait)
                    # The leader is gone; another member of its group may not be. Ask once more, quietly.
                    try:
                        os.killpg(self.process.pid, signal.SIGKILL)
                    except OSError:
                        pass
                    break
                except subprocess.TimeoutExpired:
                    continue
            self.stopped_how.append("process group ended")
            try:
                self.process.wait(timeout=1)
            except subprocess.TimeoutExpired:
                pass
        if self.handle is not None:
            try:
                self.handle.close()
            except OSError:
                pass
            self.handle = None

    def tail(self, lines: int = 30) -> str:
        try:
            return "\n".join(self.log.read_text(encoding="utf-8", errors="replace").splitlines()[-lines:])
        except OSError:
            return ""

    def __enter__(self) -> "App":
        previous = signal.getsignal(signal.SIGTERM)

        def stopped(signum: int, frame: Any) -> None:  # a stopped verify run still stops the app (the finally below)
            raise SystemExit(143)
        try:
            signal.signal(signal.SIGTERM, stopped)
            self._previous = previous
        except ValueError:  # not the main thread
            self._previous = None
        try:
            self.start()
        except BaseException:
            self.__exit__()
            raise
        return self

    def __exit__(self, *exc: Any) -> None:
        self.stop()
        if getattr(self, "_previous", None) is not None:
            try:
                signal.signal(signal.SIGTERM, self._previous)
            except ValueError:
                pass
