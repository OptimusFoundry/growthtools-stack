#!/usr/bin/env python3
"""SessionStart(compact): re-inject working state from disk, so it survives a lossy summary.

Prints worktree, branch, dirty files, and the product's in-progress tickets from Aijira. Always exits 0.
"""

from __future__ import annotations

import json
import os
import re
import subprocess
import sys
import urllib.parse
import urllib.request
from pathlib import Path

MAX_DIRTY = 20
DEFAULT_URL = "https://aijira.protoapp.xyz"
TIMEOUT_SECONDS = 3
TICKET_KINDS = {"task", "feature", "bug", "chore", "spike"}


def git(*args: str) -> str:
    out = subprocess.run(["git", *args], capture_output=True, text=True, timeout=5)
    return out.stdout.strip() if out.returncode == 0 else ""


def get_json(base: str, path: str):
    req = urllib.request.Request(base + path, headers={"Accept": "application/json"})
    with urllib.request.urlopen(req, timeout=TIMEOUT_SECONDS) as resp:
        return json.loads(resp.read())


def product_slug(base: str) -> str:
    product = (os.environ.get("AIJIRA_PRODUCT") or "").strip()
    if product:
        return product
    remote = git("remote", "get-url", "origin").rstrip("/")
    if remote.endswith(".git"):
        remote = remote[: -len(".git")]
    parts = [p for p in re.split(r"[/:]", remote) if p]
    if len(parts) < 2:
        return ""
    owner, name = (urllib.parse.quote(p.lower()) for p in parts[-2:])
    found = get_json(base, f"/api/public/repos/{owner}/{name}")
    return str(found.get("product") or "") if isinstance(found, dict) else ""


def in_progress_items() -> list[str]:
    """Any failure (offline, unregistered repo, 409 PRODUCT_NOT_MIGRATED, bad JSON) yields no rows."""
    try:
        base = (os.environ.get("AIJIRA_URL") or DEFAULT_URL).strip().rstrip("/")
        slug = product_slug(base)
        if not slug:
            return []
        items = get_json(base, f"/api/public/products/{urllib.parse.quote(slug)}/items?status=in_progress")
    except Exception:  # noqa: BLE001
        return []
    if isinstance(items, dict):
        items = items.get("items")
    rows = []
    for item in items if isinstance(items, list) else []:
        if not isinstance(item, dict) or item.get("kind") not in TICKET_KINDS:
            continue
        claim = item.get("claim")
        holder = claim.get("agent_name") if isinstance(claim, dict) else None
        rows.append(f"{item.get('key')} {item.get('title')} ({f'claimed by {holder}' if holder else 'unclaimed'})")
    return rows


def main() -> None:
    top = git("rev-parse", "--show-toplevel")
    if not top:
        return
    # A linked worktree's git-dir differs from the shared common dir.
    linked = Path(git("rev-parse", "--absolute-git-dir")) != Path(top, git("rev-parse", "--git-common-dir")).resolve()
    lines = [
        "State after compaction (read from disk; trust this over the summary where they differ):",
        f"- Working directory: {top}" + (" (git worktree)" if linked else " (main checkout)"),
        f"- Branch: {git('branch', '--show-current') or '(detached HEAD)'}",
        f"- Last commit: {git('log', '-1', '--format=%h %s')}",
    ]
    dirty = git("status", "--short").splitlines()
    if dirty:
        lines.append(f"- Uncommitted changes ({len(dirty)}):")
        lines += [f"  {d}" for d in dirty[:MAX_DIRTY]]
        if len(dirty) > MAX_DIRTY:
            lines.append(f"  … and {len(dirty) - MAX_DIRTY} more")
    rows = in_progress_items()
    if rows:
        lines.append("- In progress in Aijira:")
        lines += [f"  {r}" for r in rows]
    print(json.dumps({"hookSpecificOutput": {"hookEventName": "SessionStart", "additionalContext": "\n".join(lines)}}))


if __name__ == "__main__":
    try:
        main()
    except Exception:  # noqa: BLE001 — a hook must never block the session
        pass
    sys.exit(0)
