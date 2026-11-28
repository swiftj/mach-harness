"""MACH's tools for a verification driver: a few lines per check instead of a harness.

A driver is one small Python file per check, evidence/checks/<ID>/driver.py, run by `verify.py capture <ticket> <ID>`.
MACH has already started the app (verify.run), waited for it and seeded it, and stops it afterwards, so a driver only
drives and saves what it saw:

    import mach_verify as mv

    page = mv.http("GET", "/invites")                       # saved as checks/<ID>/01-get-invites.http
    mv.expect("Invitation sent" in page.text, "the page says Invitation sent")
    mv.screenshot("/invites", "after-invite")               # checks/<ID>/after-invite.png, when a browser can start
    mv.run(["./tool", "count", "a.txt"])                     # transcript and exit code, also in exit-codes.json

Everything is written into this check's own folder, with names that say what it is, so a fix to one check never touches
another's evidence. Standard library only; a screenshot uses Playwright when the project or this machine has it.

The driver's exit code says whether the driver did its job, not whether the check passed: a check that fails is an
observation to record (`verify.py record ... --result fail`). `expect` notes what was seen and never stops the driver.
"""

import json
import os
import re
import shutil
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any, Callable, Dict, List, Optional, Sequence, Union

__all__ = ["base_url", "check_id", "folder", "workdir", "kit_dir", "path", "save", "note", "expect", "http", "Response", "run", "discover",
           "wait_for", "port_open", "screenshot", "NoScreen"]

_counter = {"n": 0}


def _env(name: str, default: str = "") -> str:
    return os.environ.get(name, default)


def base_url() -> str:
    """The running app's base address: --base-url from the command line, else MACH_BASE_URL. Empty when MACH started no app."""
    argv = sys.argv[1:]
    for index, item in enumerate(argv):
        if item == "--base-url" and index + 1 < len(argv):
            return argv[index + 1].rstrip("/")
        if item.startswith("--base-url="):
            return item.split("=", 1)[1].rstrip("/")
    return _env("MACH_BASE_URL").rstrip("/")


def check_id() -> str:
    """The check this driver proves, such as AC-01 (MACH_VERIFY_CHECK)."""
    return _env("MACH_VERIFY_CHECK", "check")


def folder() -> Path:
    """This check's evidence folder: everything the driver saves goes here."""
    given = _env("MACH_VERIFY_CHECK_DIR")
    place = Path(given) if given else Path(_env("MACH_VERIFY_EVIDENCE", ".")) / "checks" / check_id()
    place.mkdir(parents=True, exist_ok=True)
    return place


def workdir() -> Path:
    """The cell's checkout, where the built code is. Read it; never change it."""
    return Path(_env("MACH_VERIFY_WORKDIR", "."))


def kit_dir() -> Optional[Path]:
    """The project's verify kit (.factory/verify-kit): shared seeding, faked services and sign-in helpers. Already importable."""
    given = _env("MACH_VERIFY_KIT")
    return Path(given) if given and Path(given).is_dir() else None


def _slug(text: str) -> str:
    return re.sub(r"[^A-Za-z0-9]+", "-", text).strip("-").lower()[:60] or "item"


def path(name: str) -> Path:
    """A file in this check's folder. The name stays inside the folder."""
    clean = Path(name).name
    if not clean or clean in (".", ".."):
        raise ValueError(f"'{name}' is not a usable file name.")
    return folder() / clean


def _next(label: str, suffix: str, name: Optional[str]) -> Path:
    if name:
        return path(name if Path(name).suffix else name + suffix)
    _counter["n"] += 1
    return path(f"{_counter['n']:02d}-{_slug(label)}{suffix}")


def save(name: str, content: Union[str, bytes, Dict[str, Any], List[Any]]) -> Path:
    """Save text, bytes or JSON into this check's folder; returns the path."""
    target = path(name)
    if isinstance(content, bytes):
        target.write_bytes(content)
    elif isinstance(content, (dict, list)):
        target.write_text(json.dumps(content, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    else:
        target.write_text(str(content), encoding="utf-8")
    return target


def note(text: str) -> None:
    """Print an observation and keep it in observed.txt in this check's folder."""
    line = f"[{check_id()}] {text}"
    print(line, flush=True)
    with path("observed.txt").open("a", encoding="utf-8") as handle:
        handle.write(line + "\n")


def expect(condition: Any, what: str) -> bool:
    """Note whether what the spec says was seen. Never raises: a check that does not hold is recorded as a failure."""
    held = bool(condition)
    note(("seen: " if held else "NOT seen: ") + what)
    return held


class Response:
    """What came back from an HTTP request."""

    def __init__(self, status: int, headers: Dict[str, str], body: bytes, url: str) -> None:
        self.status, self.headers, self.body, self.url = status, headers, body, url

    @property
    def text(self) -> str:
        return self.body.decode("utf-8", "replace")

    def json(self) -> Any:
        return json.loads(self.text or "null")

    def __repr__(self) -> str:
        return f"<Response {self.status} {self.url}>"


LOCAL_HOSTS = ("localhost", "127.0.0.1", "::1", "[::1]")


def _local(url: str) -> bool:
    return (urllib.parse.urlparse(url).hostname or "").lower() in LOCAL_HOSTS


class _LocalOnly(urllib.request.HTTPRedirectHandler):
    """A redirect is followed only while it stays on this machine."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):  # noqa: ANN001
        if not _local(newurl):
            raise urllib.error.HTTPError(newurl, code, f"redirect to {newurl}, which is not on this machine, not followed", headers, fp)
        return super().redirect_request(req, fp, code, msg, headers, newurl)


_OPENER = urllib.request.build_opener(_LocalOnly)


def _url(target: str) -> str:
    if re.match(r"^[a-z][a-z0-9+.-]*://", target, re.I):
        if not _local(target):
            raise ValueError(f"{target} is not on this machine. MACH drives the app on localhost only.")
        return target
    base = base_url()
    if not base:
        raise RuntimeError("MACH started no app, so there is no base address. Give a full URL, or set verify.run so MACH starts the app.")
    return base + ("" if target.startswith("/") else "/") + target


def http(method: str, target: str, *, json_body: Any = None, data: Union[str, bytes, Dict[str, str], None] = None,
         headers: Optional[Dict[str, str]] = None, name: Optional[str] = None, timeout: float = 30) -> Response:
    """Send one request to the app (a path is joined to the base address) and save the request and the full response as a
    .http file in this check's folder. A 4xx or 5xx answer is returned, not raised: it may be exactly what the spec expects."""
    url = _url(target)
    sent_headers = dict(headers or {})
    body: Optional[bytes] = None
    if json_body is not None:
        body = json.dumps(json_body).encode("utf-8")
        sent_headers.setdefault("Content-Type", "application/json")
    elif isinstance(data, dict):
        body = urllib.parse.urlencode(data).encode("utf-8")
        sent_headers.setdefault("Content-Type", "application/x-www-form-urlencoded")
    elif isinstance(data, str):
        body = data.encode("utf-8")
    elif isinstance(data, bytes):
        body = data
    request = urllib.request.Request(url, data=body, method=method.upper(), headers=sent_headers)
    try:
        with _OPENER.open(request, timeout=timeout) as answer:  # localhost only, and no redirect off it
            response = Response(answer.status, dict(answer.headers.items()), answer.read(), url)
    except urllib.error.HTTPError as error:
        response = Response(error.code, dict(error.headers.items()) if error.headers else {}, error.read() or b"", url)
    shown_body = body.decode("utf-8", "replace") if body else ""
    dump = (f"### {check_id()}\n{method.upper()} {url}\n" + "".join(f"{key}: {value}\n" for key, value in sent_headers.items())
            + (f"\n{shown_body}\n" if shown_body else "") + f"\n--- response ---\nHTTP {response.status}\n"
            + "".join(f"{key}: {value}\n" for key, value in response.headers.items()) + f"\n{response.text}\n")
    saved = _next(f"{method}-{urllib.parse.urlparse(url).path}", ".http", name)
    saved.write_text(dump, encoding="utf-8")
    print(f"[{check_id()}] {method.upper()} {url} -> {response.status} (saved {saved.name})", flush=True)
    return response


def discover(start: str = "/", name: str = "discovered.json") -> List[Dict[str, Any]]:
    """What the app answers, without reading its code: the start page and every same-origin link on it, one level deep, each
    with its status. Saved in this check's folder. Use it when the builder left no entry points note, instead of guessing."""
    first = http("GET", start, name="discover-start")
    origin = urllib.parse.urlparse(first.url)
    links = re.findall(r"""(?:href|action)\s*=\s*["']([^"'#]+)""", first.text, re.I)
    seen: List[Dict[str, Any]] = [{"path": origin.path or "/", "status": first.status}]
    for link in links:
        absolute = urllib.parse.urljoin(first.url, link)
        parts = urllib.parse.urlparse(absolute)
        if (parts.scheme, parts.netloc) != (origin.scheme, origin.netloc):
            continue
        path = parts.path + (f"?{parts.query}" if parts.query else "")
        if any(item["path"] == path for item in seen):
            continue
        try:
            request = urllib.request.Request(absolute, method="GET")
            with _OPENER.open(request, timeout=10) as answer:
                status = answer.status
        except urllib.error.HTTPError as error:
            status = error.code
        except Exception as exc:  # noqa: BLE001
            status = f"no answer: {exc}"
        seen.append({"path": path, "status": status})
        if len(seen) >= 60:
            break
    save(name, seen)
    for item in seen:
        print(f"[{check_id()}] {item['status']}  {item['path']}", flush=True)
    return seen


def run(argv: Sequence[str], *, name: Optional[str] = None, input: Optional[str] = None, timeout: float = 120,  # noqa: A002
        cwd: Optional[Union[str, Path]] = None, env: Optional[Dict[str, str]] = None) -> subprocess.CompletedProcess:
    """Run one command (a list, no shell) and save a transcript: the command, its output, its errors and its exit code.
    Also adds {command, exit_code, check} to exit-codes.json in this check's folder."""
    shown = " ".join(argv)
    merged = dict(os.environ, **(env or {}))
    started = time.monotonic()
    try:
        done = subprocess.run(list(argv), input=input, capture_output=True, text=True, errors="replace", timeout=timeout,
                              cwd=str(cwd or workdir()), env=merged)
        code, out, err = done.returncode, done.stdout, done.stderr
    except subprocess.TimeoutExpired as exc:
        code, out, err = 124, (exc.stdout or "") if isinstance(exc.stdout, str) else "", f"Still running after {timeout} seconds; stopped."
        done = subprocess.CompletedProcess(list(argv), code, out, err)
    except OSError as exc:
        code, out, err = 127, "", f"Could not run it: {exc}"
        done = subprocess.CompletedProcess(list(argv), code, out, err)
    seconds = round(time.monotonic() - started, 1)
    saved = _next(Path(argv[0]).name if argv else "command", ".log", name)
    saved.write_text(f"$ {shown}\n" + (f"(standard input: {input!r})\n" if input else "") + f"\n--- standard output ---\n{out.rstrip()}\n\n"
                     f"--- standard error ---\n{err.rstrip()}\n\nexit code: {code}\nseconds: {seconds}\n", encoding="utf-8")
    codes = path("exit-codes.json")
    try:
        listed = json.loads(codes.read_text(encoding="utf-8")) if codes.is_file() else []
    except ValueError:
        listed = []
    listed.append({"command": shown, "exit_code": code, "check": check_id()})
    codes.write_text(json.dumps(listed, indent=2) + "\n", encoding="utf-8")
    print(f"[{check_id()}] $ {shown} -> exit {code} (saved {saved.name})", flush=True)
    return done


def wait_for(condition: Callable[[], Any], what: str, timeout: float = 30, every: float = 0.5) -> bool:
    """Ask condition() until it is true or the time is up. Notes the answer; never raises."""
    end = time.monotonic() + timeout
    while True:
        try:
            if condition():
                note(f"waited for {what}: yes")
                return True
        except Exception:  # noqa: BLE001  not yet
            pass
        if time.monotonic() >= end:
            note(f"waited {timeout} seconds for {what}: it did not happen")
            return False
        time.sleep(every)


def port_open(port: int, host: str = "127.0.0.1") -> bool:
    try:
        with socket.create_connection((host, int(port)), timeout=1):
            return True
    except OSError:
        return False


class NoScreen(RuntimeError):
    """No browser could take the screenshot here."""


def _playwright_cli() -> Optional[str]:
    local = workdir() / "node_modules" / ".bin" / "playwright"
    if local.exists():
        return str(local)
    return shutil.which("playwright")


def screenshot(target: str, name: str, *, selector: Optional[str] = None, full_page: bool = True, timeout: float = 30) -> Path:
    """A PNG of a page of the app (a path is joined to the base address), in this check's folder. With selector, of that
    element (Python Playwright), or of the page once it shows (Playwright's command line). Raises NoScreen when no browser can."""
    url = _url(target)
    out = path(name if name.lower().endswith((".png", ".jpg", ".jpeg")) else name + ".png")
    try:
        from playwright.sync_api import sync_playwright  # type: ignore
    except Exception:  # noqa: BLE001
        sync_playwright = None
    if sync_playwright is not None:
        try:
            with sync_playwright() as play:
                browser = play.chromium.launch()
                page = browser.new_page()
                page.goto(url, timeout=timeout * 1000)
                if selector:
                    page.locator(selector).first.screenshot(path=str(out), timeout=timeout * 1000)
                else:
                    page.screenshot(path=str(out), full_page=full_page)
                browser.close()
            print(f"[{check_id()}] screenshot of {url} saved as {out.name}", flush=True)
            return out
        except Exception as exc:  # noqa: BLE001  fall through to the command line
            last = str(exc)
    else:
        last = "Python Playwright is not installed"
    cli = _playwright_cli()
    if cli:
        argv = [cli, "screenshot"] + (["--full-page"] if full_page else []) + (["--wait-for-selector", selector] if selector else []) + [url, str(out)]
        try:
            done = subprocess.run(argv, capture_output=True, text=True, errors="replace", timeout=timeout + 30, cwd=str(workdir()))
            if done.returncode == 0 and out.is_file():
                print(f"[{check_id()}] screenshot of {url} saved as {out.name}", flush=True)
                return out
            last = (done.stderr or done.stdout).strip()[-300:]
        except (OSError, subprocess.TimeoutExpired) as exc:
            last = str(exc)
    raise NoScreen(f"No screenshot of {url}: {last or 'no Playwright here'}. Save the page's HTML instead (mv.http('GET', ...)).")
