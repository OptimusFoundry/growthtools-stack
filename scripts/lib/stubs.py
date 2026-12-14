"""Build a service's integration stubs once and reuse them across runs.

scripts/gate --integ and scripts/check share this cache. A service has stubs when it has
tests/testenv/cmd/buildstubs; `go run ./tests/testenv/cmd/buildstubs <dir>` writes the stub
binaries into <dir>, and tests find them through TESTENV_STUB_DIR.

The cache dir is ~/.cache/harness/stubs/<key> (HARNESS_CACHE_DIR replaces ~/.cache/harness).
The key hashes the checkout root and the contents of every file the stubs are built from:
tests/testenv/, the service's cmd/ (stub binaries such as cmd/gitaskpass live there), go.mod and
go.sum. A change to any of them gives a new key, so a stale build is never reused. A stub built
from code outside those paths needs its path added to STUB_SOURCES.
"""

from __future__ import annotations

import hashlib
import os
import shutil
import subprocess

STUB_SOURCES = ("tests/testenv", "cmd")
BUILD_TIMEOUT_S = 900


def cache_dir(root: str, svc_root: str) -> str:
    """The persistent stub dir for this checkout and the current stub sources."""
    h = hashlib.sha256(root.encode())
    for src in STUB_SOURCES:
        for d, dirs, files in os.walk(os.path.join(root, svc_root, src)):
            dirs.sort()
            for name in sorted(files):
                if name.endswith("_test.go"):
                    continue
                path = os.path.join(d, name)
                h.update(os.path.relpath(path, root).encode())
                with open(path, "rb") as f:
                    h.update(f.read())
    for name in ("go.mod", "go.sum"):
        path = os.path.join(root, svc_root, name)
        if os.path.exists(path):
            with open(path, "rb") as f:
                h.update(f.read())
    base = os.environ.get("HARNESS_CACHE_DIR") or os.path.expanduser("~/.cache/harness")
    return os.path.join(base, "stubs", h.hexdigest()[:20])


def build(root: str, svc_root: str, env: dict) -> tuple[str, list[str]]:
    """(stub dir, error lines). Reuses the cached build while the stub sources stay the same."""
    d = cache_dir(root, svc_root)
    if os.path.exists(os.path.join(d, ".ok")):
        return d, []
    tmp = f"{d}.tmp{os.getpid()}"
    shutil.rmtree(tmp, ignore_errors=True)
    os.makedirs(tmp)
    try:
        p = subprocess.run(["go", "run", "./tests/testenv/cmd/buildstubs", tmp], cwd=os.path.join(root, svc_root),
                           env=env, capture_output=True, encoding="utf-8", errors="replace", timeout=BUILD_TIMEOUT_S)
    except (OSError, subprocess.TimeoutExpired) as exc:
        shutil.rmtree(tmp, ignore_errors=True)
        return "", [f"stub build failed: {exc}"]
    if p.returncode != 0:
        shutil.rmtree(tmp, ignore_errors=True)
        return "", ["stub build failed (the same step `make test` runs):"] + (p.stdout + p.stderr).splitlines()[-25:]
    open(os.path.join(tmp, ".ok"), "w").close()
    try:
        os.replace(tmp, d)
    except OSError:
        # Another run finished the same key first; its build is just as good.
        shutil.rmtree(tmp, ignore_errors=True)
        if not os.path.exists(os.path.join(d, ".ok")):
            return "", [f"stub build finished but {d} could not be written"]
    return d, []
