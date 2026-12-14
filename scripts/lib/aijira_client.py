"""HTTP client for Aijira's public and agent APIs, shared by `scripts/tickets`, `scripts/plan-assemble`,
and `scripts/plan-lint`.

Python 3 stdlib only. Callers put `scripts/lib` on `sys.path` and import it, as `scripts/tickets` does.
"""

# Stock macOS ships Python 3.9 (`/usr/bin/python3`); deferring annotations keeps it importable there.
from __future__ import annotations

import functools
import hashlib
import json
import os
import re
import secrets
import socket
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent

DEFAULT_URL = "https://aijira.protoapp.xyz"
TIMEOUT_SECONDS = 90
AGENT_HEADER = "X-Aijira-Agent"
SESSION_HEADER = "X-Aijira-Session"
AGENT_KEY_HEADER = "X-Aijira-Agent-Key"
SESSION_ENV = "CLAUDE_SESSION_URL"
SESSION_URL_MAX = 500
AGENT_NAME_MAX = 200
USER_AGENT = "aijira-tickets/1"
DEFAULT_CACHE_TTL = 60
USE_CACHE = True
# Only product discovery is cached. Item and package reads always go to Aijira, because other
# worktrees, agents and the server itself change items without telling this cache.
_DISCOVERY_PREFIX = "/api/public/repos/"
_DISCOVERY_PATHS = ("/api/public/products",)

_REPO_LOOKUPS = {}
_PRODUCT_INFO = {}
_SESSION_NOTED = []


class UsageError(Exception):
    """A malformed invocation, or a server 400. Exit 1."""


class ApiError(Exception):
    def __init__(self, code, message, api_code="", details=None):
        super().__init__(message)
        self.code = code
        self.message = message
        self.api_code = api_code
        self.details = details


def base_url():
    return (os.environ.get("AIJIRA_URL") or DEFAULT_URL).strip().rstrip("/")


def git_output(*args):
    try:
        proc = subprocess.run(
            ["git", *args], capture_output=True, text=True, timeout=10, cwd=os.getcwd()
        )
    except (OSError, subprocess.SubprocessError):
        return None
    if proc.returncode != 0:
        return None
    return proc.stdout.strip() or None


@functools.cache
def git_toplevel():
    top = git_output("rev-parse", "--show-toplevel")
    return Path(top) if top else HERE.parent.parent


def agent_name():
    for var in ("AIJIRA_AGENT", "CLAUDE_CODE_SESSION_ID", "ANTIGRAVITY_CONVERSATION_ID"):
        value = (os.environ.get(var) or "").strip()
        if value:
            return value[:AGENT_NAME_MAX]
    host = socket.gethostname() or "unknown-host"
    return f"{host}:{git_toplevel().name}"[:AGENT_NAME_MAX]


def session_url():
    """The session URL to send, or None. A set-but-unusable value is noted once on stderr."""
    value = (os.environ.get(SESSION_ENV) or "").strip()
    if not value:
        return None
    if value.startswith("https://") and len(value) <= SESSION_URL_MAX:
        return value
    if not _SESSION_NOTED:
        _SESSION_NOTED.append(True)
        print(
            f"note: {SESSION_ENV} is not an https:// URL of at most {SESSION_URL_MAX} characters; "
            f"{SESSION_HEADER} not sent",
            file=sys.stderr,
        )
    return None


@functools.lru_cache(maxsize=1)
def agent_key():
    """The key sent as X-Aijira-Agent-Key: AIJIRA_AGENT_KEY, else this Mac's serial number, else "".
    Aijira's AGENT_API_KEY holds the owner's serial, so no key lives in a repo."""
    key = os.environ.get("AIJIRA_AGENT_KEY", "").strip()
    if key:
        return key
    try:
        out = subprocess.run(
            ["/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice"],
            capture_output=True, text=True, timeout=5, check=False,
        ).stdout
    except (OSError, subprocess.SubprocessError):
        return ""
    match = re.search(r'"IOPlatformSerialNumber" = "([^"]+)"', out)
    return match.group(1) if match else ""


def request(method, path, body=None, agent=False, text=False):
    """(status, parsed JSON, or the decoded body when `text`). Raises ApiError for every non-2xx and
    every transport failure."""
    url = base_url() + path
    headers = {"Accept": "text/markdown" if text else "application/json", "User-Agent": USER_AGENT}
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    if agent:
        headers[AGENT_HEADER] = agent_name()
        key = agent_key()
        if key:
            headers[AGENT_KEY_HEADER] = key
        session = session_url()
        if session:
            headers[SESSION_HEADER] = session
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=TIMEOUT_SECONDS) as resp:
            status, raw = resp.status, resp.read()
    except urllib.error.HTTPError as exc:
        status, raw = exc.code, exc.read()
    except (urllib.error.URLError, OSError, ValueError) as exc:
        raise ApiError(
            5, f"Aijira unreachable at {url} ({getattr(exc, 'reason', exc)}); nothing was allocated or written"
        ) from exc

    if text and 200 <= status < 300:
        try:
            return status, raw.decode("utf-8")
        except UnicodeDecodeError as exc:
            raise ApiError(8, f"{method} {url}: {status} with an undecodable body") from exc
    parsed = None
    if raw:
        try:
            parsed = json.loads(raw.decode("utf-8"))
        except (ValueError, UnicodeDecodeError):
            parsed = None
    if 200 <= status < 300:
        if status != 204 and parsed is None:
            raise ApiError(8, f"{method} {url}: {status} with an unparsable body")
        return status, parsed
    raise error_for(status, parsed, method, url)


def error_for(status, parsed, method, url):
    code = ""
    message = ""
    details = None
    if isinstance(parsed, dict):
        code = str(parsed.get("code") or "")
        message = str(parsed.get("error") or parsed.get("message") or "")
        details = parsed.get("details") if isinstance(parsed.get("details"), dict) else None
    if status >= 500 or (parsed is None and status != 404):
        return ApiError(8, message or f"{method} {url}: server error {status}", code, details)
    message = message or f"{method} {url}: HTTP {status}"
    if status == 401 and code == "AGENT_KEY_INVALID":
        return ApiError(6, message + " (set AIJIRA_AGENT_KEY to a valid agent key)", code, details)
    if status == 403 or (status == 400 and code == "AGENT_NAME_REQUIRED"):
        return ApiError(6, message, code, details)
    if status == 400:
        return ApiError(1, message, code, details)
    if status == 404:
        return ApiError(3, message, code, details)
    if status == 409:
        return ApiError(7, message, code, details)
    return ApiError(8, message, code, details)


def normalize_remote(url):
    """https or ssh remote -> lower-case `owner/name`, or None."""
    text = (url or "").strip()
    if text.endswith("/"):
        text = text[:-1]
    if text.endswith(".git"):
        text = text[: -len(".git")]
    parts = [p for p in re.split(r"[/:]", text) if p]
    if len(parts) < 2:
        return None
    return f"{parts[-2]}/{parts[-1]}".lower()


def cache_dir() -> Path:
    """HARNESS_STATE_DIR/tickets-cache, else <git-common-dir>/harness-state/tickets-cache, so every
    worktree of one clone shares the discovery cache."""
    state = (os.environ.get("HARNESS_STATE_DIR") or "").strip()
    if state:
        return Path(state) / "tickets-cache"
    common = git_output("rev-parse", "--path-format=absolute", "--git-common-dir")
    if common:
        return Path(common) / "harness-state" / "tickets-cache"
    return git_toplevel() / ".claude" / "state" / "tickets-cache"


def is_discovery_path(path: str) -> bool:
    return path.startswith(_DISCOVERY_PREFIX) or path in _DISCOVERY_PATHS


def cache_ttl() -> float:
    raw = (os.environ.get("AIJIRA_CACHE_TTL") or "").strip()
    if not raw:
        return float(DEFAULT_CACHE_TTL)
    try:
        value = float(raw)
    except ValueError:
        return float(DEFAULT_CACHE_TTL)
    return float(DEFAULT_CACHE_TTL) if value != value else value


def _cache_path(path: str) -> Path:
    digest = hashlib.sha256(f"{base_url()}\0{path}".encode("utf-8")).hexdigest()
    return cache_dir() / f"{digest}.json"


def _read_cache(target: Path, ttl: float) -> tuple[int, object] | None:
    try:
        st = target.stat()
        if (time.time() - st.st_mtime) >= ttl:
            return None
        payload = json.loads(target.read_text(encoding="utf-8"))
    except (OSError, ValueError, UnicodeDecodeError):
        return None
    if not isinstance(payload, dict):
        return None
    status = payload.get("status")
    if (
        not isinstance(status, int)
        or isinstance(status, bool)
        or "data" not in payload
        or not isinstance(payload.get("path"), str)
    ):
        return None
    return status, payload["data"]


def _write_cache(target: Path, status: int, data: object, path: str) -> None:
    tmp = None
    try:
        target.parent.mkdir(parents=True, exist_ok=True)
        tmp = target.parent / f".tmp-{os.getpid()}-{threading.get_ident()}-{secrets.token_hex(6)}"
        tmp.write_text(
            json.dumps({"status": status, "data": data, "path": path}, ensure_ascii=False),
            encoding="utf-8",
        )
        os.replace(tmp, target)
        tmp = None
    except OSError:
        if tmp is not None:
            try:
                tmp.unlink()
            except OSError:
                pass


def cached_get(path: str, *, agent: bool = False, use_cache: bool = True) -> tuple[int, object]:
    """GET `path`, served from the disk cache when it is a discovery path and the cache is on.
    Every other path goes straight to Aijira."""
    effective = use_cache and USE_CACHE and is_discovery_path(path)
    ttl = cache_ttl() if effective else 0.0
    target = _cache_path(path) if (effective and ttl > 0) else None
    if target is not None:
        hit = _read_cache(target, ttl)
        if hit is not None:
            return hit
    status, data = request("GET", path, agent=agent)
    if target is not None:
        _write_cache(target, status, data, path)
    return status, data


def clear_discovery_cache() -> None:
    """Remove every cached discovery response, and forget this process's lookups."""
    _REPO_LOOKUPS.clear()
    _PRODUCT_INFO.clear()
    cdir = cache_dir()
    try:
        entries = list(cdir.iterdir())
    except OSError:
        return
    for entry in entries:
        if entry.name.startswith(".") or entry.suffix != ".json":
            continue
        try:
            entry.unlink()
        except OSError:
            pass


def _repo_lookup(owner, name):
    """Cached per process, so product discovery and `product_info` share one repo lookup."""
    key = (owner, name)
    if key not in _REPO_LOOKUPS:
        _, found = cached_get(f"/api/public/repos/{urllib.parse.quote(owner)}/{urllib.parse.quote(name)}")
        _REPO_LOOKUPS[key] = found
    return _REPO_LOOKUPS[key]


def discover_product():
    product = (os.environ.get("AIJIRA_PRODUCT") or "").strip()
    if product:
        return product
    remote = git_output("remote", "get-url", "origin")
    slug = normalize_remote(remote) if remote else None
    if not slug:
        raise UsageError(
            "cannot tell which product this is: no AIJIRA_PRODUCT and no git remote `origin`. "
            "Set AIJIRA_PRODUCT"
        )
    owner, name = slug.split("/", 1)
    try:
        found = _repo_lookup(owner, name)
    except ApiError as exc:
        if exc.code == 3:
            raise ApiError(3, f"repo {slug} is not registered with Aijira ({exc.message})") from exc
        raise
    product = str((found or {}).get("product") or "").strip() if isinstance(found, dict) else ""
    if not product:
        raise ApiError(8, f"GET /api/public/repos/{slug}: response has no product")
    return product


def product_info():
    """{product, code} for the discovered product, cached per process."""
    if _PRODUCT_INFO:
        return dict(_PRODUCT_INFO)
    product = discover_product()
    entry = None
    if (os.environ.get("AIJIRA_PRODUCT") or "").strip():
        _, listed = cached_get("/api/public/products")
        if not isinstance(listed, list):
            raise ApiError(8, "GET /api/public/products: response is not a list")
        entry = next((p for p in listed if isinstance(p, dict) and p.get("slug") == product), None)
        if entry is None:
            raise ApiError(3, f"product {product!r} is not registered with Aijira")
    else:
        entry = next((v for v in _REPO_LOOKUPS.values() if isinstance(v, dict)), None) or {}
    _PRODUCT_INFO.update(product=product, code=str(entry.get("code") or ""))
    return dict(_PRODUCT_INFO)
