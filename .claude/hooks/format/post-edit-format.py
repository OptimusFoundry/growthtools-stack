#!/usr/bin/env python3
"""Format the Go and webapp files an agent wrote, once per turn instead of after every edit.

PostToolUse(Edit|Write) records the file path. Stop (main session) and SubagentStop (a subagent)
run gofmt or Biome once on the files that session or agent recorded, then forget them.

Formatting after each edit changed whitespace and imports behind the agent's back, so its next
Edit of the same file failed with "String to replace not found": 68% of all Edit failures in the
transcript audit. Builders also get formatting from scripts/check, which formats the card's
packages before it checks them.

The list lives under <git-common-dir>/harness-state/format-pending/<agent or session ID>, so an
agent that moves between the main checkout and a linked worktree keeps one list.
HARNESS_STATE_DIR overrides the folder (selftests).

Under Antigravity (FOUNDRY_HOOK_RUNTIME=agy) there is no Stop event, so the hook does nothing: it
neither formats nor records the edit. Formatting at once kept the Edit failures alive in agy.
scripts/check formats Go and webapp files before it checks them. Missing formatters and any
failure are silent: fail open.
"""

from __future__ import annotations

import json
import os
import re
import sys

BIOME_EXTS = (".ts", ".tsx", ".js", ".jsx", ".json")
FORMATTED = (".go",) + BIOME_EXTS
SAFE_ID = re.compile(r"[^A-Za-z0-9._-]")


def webapp_dir(path: str) -> str | None:
    parts = path.split(os.sep)
    if "webapp" not in parts:
        return None
    return os.sep.join(parts[: len(parts) - parts[::-1].index("webapp")])


def format_file(path: str) -> None:
    import shutil
    import subprocess
    if not os.path.isfile(path):
        return
    if path.endswith(".go"):
        if shutil.which("gofmt"):
            subprocess.run(["gofmt", "-w", path], capture_output=True, timeout=20)
    elif path.endswith(BIOME_EXTS):
        app = webapp_dir(path)
        biome = app and os.path.join(app, "node_modules", ".bin", "biome")
        if biome and os.access(biome, os.X_OK):
            subprocess.run([biome, "format", "--write", path], cwd=app, capture_output=True, timeout=30)


def pending_dir(payload: dict) -> str | None:
    base = os.environ.get("HARNESS_STATE_DIR")
    if base:
        return os.path.join(base, "format-pending")
    import subprocess
    cwd = payload.get("cwd") or os.getcwd()
    proc = subprocess.run(["git", "rev-parse", "--path-format=absolute", "--git-common-dir"],
                          cwd=cwd, capture_output=True, text=True, timeout=5)
    common = proc.stdout.strip()
    if proc.returncode != 0 or not common:
        return None
    return os.path.join(common, "harness-state", "format-pending")


def owner(payload: dict) -> str:
    """The agent's ID inside a subagent, else the session's: each flushes only its own files."""
    return SAFE_ID.sub("_", str(payload.get("agent_id") or payload.get("session_id") or ""))


def record(payload: dict) -> None:
    path = (payload.get("tool_input") or {}).get("file_path", "")
    if not isinstance(path, str) or not path.endswith(FORMATTED):
        return
    folder = pending_dir(payload)
    who = owner(payload)
    if not folder or not who:
        format_file(path)
        return
    os.makedirs(folder, exist_ok=True)
    with open(os.path.join(folder, who), "a", encoding="utf-8") as fh:
        fh.write(os.path.abspath(path) + "\n")


def flush(payload: dict) -> None:
    folder, who = pending_dir(payload), owner(payload)
    if not folder or not who:
        return
    pending = os.path.join(folder, who)
    try:
        with open(pending, encoding="utf-8") as fh:
            paths = list(dict.fromkeys(line.strip() for line in fh if line.strip()))
        os.remove(pending)
    except OSError:
        return
    for path in paths:
        try:
            format_file(path)
        except Exception:
            pass


def main() -> int:
    try:
        if os.environ.get("FOUNDRY_HOOK_RUNTIME") == "agy":
            return 0
        payload = json.load(sys.stdin)
        if payload.get("hook_event_name") in ("Stop", "SubagentStop"):
            flush(payload)
        else:
            record(payload)
    except Exception:
        pass
    return 0


if __name__ == "__main__":
    sys.exit(main())
