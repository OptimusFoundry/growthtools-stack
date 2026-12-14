#!/usr/bin/env python3
"""UserPromptSubmit: tell the main session when it has grown past the point where a fresh one is cheaper.

The transcript audit found that 33 main sessions of 100 turns or more spent 87% of main-session
cost and caused 72 of its 76 compactions. Every turn replays the whole context, so a long session
pays for its history again on each prompt.

When the session reaches SESSION_PROMPT_CAP prompts (default 80) or its last reply used
SESSION_CONTEXT_CAP context tokens (default 150000), this hook adds a note: finish the current
step, commit, write a handoff, and start a fresh session for the next epic. The note repeats every
10 prompts after that. It never blocks a prompt.

The prompt count lives in <git-common-dir>/harness-state/sessions/<session_id>.json
(HARNESS_STATE_DIR overrides the folder). The context size comes from the usage of the last
assistant message in the transcript; only the transcript's tail is read. Fail open: any error
prints nothing.
"""

from __future__ import annotations

import json
import os
import re
import subprocess
import sys

REPEAT = 10
TAIL_BYTES = 512 * 1024
SAFE_ID = re.compile(r"[^A-Za-z0-9._-]")


def cap(name: str, default: int) -> int:
    try:
        return int(os.environ.get(name, default))
    except ValueError:
        return default


def state_path(payload: dict) -> str | None:
    base = os.environ.get("HARNESS_STATE_DIR")
    if not base:
        proc = subprocess.run(["git", "rev-parse", "--path-format=absolute", "--git-common-dir"],
                              cwd=payload.get("cwd") or os.getcwd(), capture_output=True, text=True, timeout=5)
        if proc.returncode != 0 or not proc.stdout.strip():
            return None
        base = os.path.join(proc.stdout.strip(), "harness-state")
    sid = SAFE_ID.sub("_", str(payload.get("session_id") or ""))
    return os.path.join(base, "sessions", sid + ".json") if sid else None


def context_tokens(transcript: str) -> int:
    """Input-side tokens of the last main-thread assistant message: what the next turn replays."""
    try:
        with open(transcript, "rb") as fh:
            fh.seek(0, os.SEEK_END)
            fh.seek(max(0, fh.tell() - TAIL_BYTES))
            lines = fh.read().decode("utf-8", "replace").splitlines()
    except OSError:
        return 0
    for line in reversed(lines):
        try:
            entry = json.loads(line)
        except ValueError:
            continue
        if entry.get("type") != "assistant" or entry.get("isSidechain"):
            continue
        usage = (entry.get("message") or {}).get("usage") or {}
        total = sum(int(usage.get(k) or 0) for k in
                    ("input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"))
        if total:
            return total
    return 0


def main() -> int:
    try:
        payload = json.load(sys.stdin)
        path = state_path(payload)
        if not path:
            return 0
        try:
            with open(path, encoding="utf-8") as fh:
                state = json.load(fh)
        except (OSError, ValueError):
            state = {}
        prompts = int(state.get("prompts", 0)) + 1
        warned = state.get("warned_at")
        tokens = context_tokens(str(payload.get("transcript_path") or ""))
        prompt_cap, context_cap = cap("SESSION_PROMPT_CAP", 80), cap("SESSION_CONTEXT_CAP", 150000)
        over = prompts >= prompt_cap or tokens >= context_cap
        say = over and (warned is None or prompts - int(warned) >= REPEAT)
        if say:
            warned = prompts
        os.makedirs(os.path.dirname(path), exist_ok=True)
        tmp = f"{path}.{os.getpid()}.tmp"
        with open(tmp, "w", encoding="utf-8") as fh:
            json.dump({"prompts": prompts, "warned_at": warned}, fh)
        os.replace(tmp, path)
        if say:
            size = f"{tokens // 1000}k context tokens" if tokens else "an unknown context size"
            note = (f"This session is at prompt {prompts} with {size}. Each turn replays the whole context. "
                    "Before you start new work, tell the user: finish the current step, commit, write a "
                    "short handoff (branch, worktree, epic, next step), and start a fresh session for the "
                    "next epic. Delegate searches across many files to code-explorer, and smoke runs to an "
                    "agent with model: sonnet, instead of running them in this context.")
            print(json.dumps({"hookSpecificOutput": {"hookEventName": "UserPromptSubmit",
                                                     "additionalContext": note}}))
    except Exception:
        pass
    return 0


if __name__ == "__main__":
    sys.exit(main())
