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
A recipe may instead be keyed by app type ({"web": {...}, "api": {...}}).

Only the local machine: a ready address or base address must be on localhost, 127.0.0.1 or [::1].
Standard library only.
"""

import os
import re
import shlex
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
        ready = {"url": text} if re.match(r"^https?://", text, re.I) else {"port": int(text)} if text.isdigit() else {"log": text}
    if not isinstance(ready, dict) or not any(key in ready for key in ("url", "port", "log")):
        raise RecipeError("verify.run needs 'ready': an address to answer (url), a port to open (port) or a line the app prints (log).")
    recipe: Dict[str, Any] = {"start": start.strip(), "ready": {}}
    if ready.get("url"):
        url = str(ready["url"]).strip()
        if not is_local(url):
            raise RecipeError(f"verify.run 'ready' address {url} is not on this machine. MACH runs the app on localhost only.")
        recipe["ready"]["url"] = url
    if ready.get("port") is not None:
        try:
            port = int(ready["port"])
        except (TypeError, ValueError):
            raise RecipeError("verify.run 'ready' port must be a number.")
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
    timeout = raw.get("timeout", READY_TIMEOUT)
    recipe["timeout"] = int(timeout) if isinstance(timeout, (int, float)) and not isinstance(timeout, bool) and 1 <= timeout <= 1800 else READY_TIMEOUT
    return recipe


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
    return (f"MACH starts the app with '{recipe['start']}', waits up to {recipe['timeout']} seconds until {how}"
            + (f", seeds it with '{recipe['seed']}'" if recipe.get("seed") else "")
            + (f", and stops it with '{recipe['stop']}' and by ending its process group." if recipe.get("stop") else ", and stops it by ending its process group."))


def _answers(url: str) -> bool:
    try:
        with urllib.request.urlopen(url, timeout=2):  # noqa: S310  localhost only, checked above
            return True
    except urllib.error.HTTPError:
        return True  # it answered; a 404 or 500 still means it is up
    except Exception:  # noqa: BLE001
        return False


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
        self.env = dict(env, **recipe.get("env", {}))
        if recipe.get("base_url"):
            self.env["MACH_BASE_URL"] = recipe["base_url"]
        self.environment = environment
        self.process: Optional[subprocess.Popen] = None
        self.handle: Any = None
        self.ready = False
        self.problem: Optional[str] = None
        self.seconds = 0.0
        self.stopped_how: List[str] = []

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

    def start(self) -> bool:
        self.log.parent.mkdir(parents=True, exist_ok=True)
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
            if self._is_ready(ready):
                self.ready = True
                break
            # A start command that ends well (docker compose up -d) may leave the app running: MACH keeps asking until the
            # time is up. One that ends with an error, or ends while MACH waits for a line it prints, will not become ready.
            code = self.process.poll()
            if code is not None and (code != 0 or ready.get("log")):
                self.problem = f"The app stopped (exit code {code}) before it was ready."
                break
            if time.monotonic() - started >= limit:
                self.problem = f"The app was not ready after {limit} seconds, so MACH stopped it."
                break
            time.sleep(0.25)
        self.seconds = round(time.monotonic() - started, 1)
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
        if ready.get("log") and not self._log_has(ready["log"]):
            return False
        if ready.get("port") and not _port_open(int(ready["port"])):
            return False
        if ready.get("url") and not _answers(ready["url"]):
            return False
        return True

    def stop(self) -> None:
        """Always safe to call; runs the stop command if any, then ends the whole process group."""
        if self.recipe.get("stop"):
            try:
                env, argv = self._argv(self.recipe["stop"])
                done = subprocess.run(argv, cwd=str(self.cwd), capture_output=True, text=True, errors="replace", env=env,
                                      stdin=subprocess.DEVNULL, timeout=STOP_TIMEOUT)
                self._write(f"\n=== stop $ {self.recipe['stop']} (exit code {done.returncode})\n{done.stdout}{done.stderr}")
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
