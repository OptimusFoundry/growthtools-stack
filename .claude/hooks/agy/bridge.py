#!/usr/bin/env python3
"""Run a Claude Code hook for Antigravity (agy): one hook script serves both runtimes.

    bridge.py <PreToolUse|PostToolUse|SessionStart> <hook script> [--timeout SECONDS] [--fail-closed]

--timeout is the inner timeout for the hook script; it defaults to 25. harness-sync sets the agy
handler timeout a margin above it, so the bridge answers before agy gives up. The bridge ignores a
flag it does not know.

.agents/hooks.json calls this; harness-sync generates that file from .claude/settings.json.
The bridge turns agy's stdin (toolCall.name, toolCall.args) into the Claude payload (tool_name,
tool_input), runs the hook, and turns its answer into agy's reply: a permissionDecision or exit 2
becomes a decision, and SessionStart additionalContext becomes an injected system message.

agy ignores a hook that exits non-zero, and agy itself fails open when a hook fails (App v2.39.0).
So the bridge always exits 0 and decides for itself. With --fail-closed, a PreToolUse hook that
exits other than 0 or 2, times out, prints output that is not a JSON object, gets a payload with no
toolCall object, no tool name, non-object args or an invoke_subagent call with no subagent, or breaks
the bridge
gets a deny with the reason "harness guard <name> failed: <cause>". harness-sync sets --fail-closed
for the three safety guards (agy.FAIL_CLOSED). Every other hook fails open.

The bridge cannot cover its own failure. If python3 cannot start, bridge.py is missing or git cannot
find the repo, the agy command prints a deny for a fail-closed guard and {} for every other hook.
If agy kills the bridge on its timeout, agy allows the call.
"""

from __future__ import annotations

import json
import math
import os
import subprocess
import sys
from pathlib import Path

TOOLS = {
    "run_command": "Bash",
    "write_file": "Write",
    "edit_file": "Edit",
    "read_file": "Read",
    "invoke_subagent": "Agent",
}
PATH_KEYS = ("Path", "AbsolutePath", "TargetFile", "FilePath", "file_path", "path")
DECISIONS = {"allow": "allow", "deny": "deny", "ask": "ask", "block": "deny"}
TIMEOUT_S = 25


class GuardFailure(Exception):
    """A fail-closed guard did not give a usable answer; the message is the cause."""


def first(args: dict, *keys) -> str:
    for key in keys:
        value = args.get(key)
        if isinstance(value, str) and value:
            return value
    return ""


def tool_inputs(tool: str, args: dict, cwd: str) -> list:
    """The Claude tool_input for each call the agy tool makes; invoke_subagent can start several."""
    if tool == "Bash":
        return [{"command": first(args, "CommandLine", "command")}]
    if tool in ("Write", "Edit", "Read"):
        path = first(args, *PATH_KEYS)
        if path and not os.path.isabs(path):
            path = os.path.join(cwd, path)
        return [{"file_path": path}]
    if tool == "Agent":
        listed = args.get("Subagents")
        calls = listed if isinstance(listed, list) else [args]
        out = []
        for call in calls:
            if isinstance(call, dict):
                kind = first(call, "TypeName", "subagent_type")
                out.append({"subagent_type": "general-purpose" if kind in ("", "self") else kind,
                            "prompt": first(call, "Prompt", "prompt"),
                            "description": first(call, "Role", "description")})
        return out
    return [args]


def run(script: Path, payload: dict, cwd: str, root: str, strict: bool = False):
    if not script.is_file():
        if strict:
            raise GuardFailure("missing; run scripts/harness/harness-sync")
        return 0, {}, ""
    cmd = ["sh", str(script)] if script.suffix == ".sh" else [sys.executable, str(script)]
    env = dict(os.environ, CLAUDE_PROJECT_DIR=root, FOUNDRY_HOOK_RUNTIME="agy")
    try:
        p = subprocess.run(cmd, input=json.dumps(payload), capture_output=True, text=True, cwd=cwd,
                           env=env, timeout=TIMEOUT_S)
    except subprocess.TimeoutExpired:
        raise GuardFailure("timed out after %gs" % TIMEOUT_S)
    if strict and p.returncode not in (0, 2):
        raise GuardFailure("exited %d" % p.returncode)
    try:
        answer = json.loads(p.stdout) if p.stdout.strip() else {}
    except ValueError:
        if strict and p.returncode == 0:
            raise GuardFailure("printed output that is not a JSON object")
        answer = {"text": p.stdout.strip()}
    if strict and p.returncode == 0 and not isinstance(answer, dict):
        raise GuardFailure("printed output that is not a JSON object")
    return p.returncode, answer if isinstance(answer, dict) else {}, p.stderr.strip()


def decision(rc: int, answer: dict, stderr: str):
    if rc == 2:
        return "deny", stderr or "blocked by a harness hook"
    out = answer.get("hookSpecificOutput") or {}
    value = out.get("permissionDecision") or answer.get("decision")
    reason = out.get("permissionDecisionReason") or answer.get("reason") or ""
    return DECISIONS.get(value, "allow"), reason


def inner_timeout(flags: list) -> float:
    """The value after --timeout, or the default when it is missing, not a finite number or not positive."""
    if "--timeout" in flags:
        i = flags.index("--timeout")
        try:
            value = float(flags[i + 1])
        except (IndexError, ValueError):
            return TIMEOUT_S
        return value if math.isfinite(value) and value > 0 else TIMEOUT_S
    return TIMEOUT_S


def main(argv) -> dict:
    global TIMEOUT_S
    event, script = argv[1], Path(argv[2])
    flags = list(argv[3:])
    TIMEOUT_S = inner_timeout(flags)
    strict = "--fail-closed" in flags and event == "PreToolUse"
    payload = json.load(sys.stdin)
    if not isinstance(payload, dict):
        raise ValueError("payload is not an object")
    root = str(script).split("/.claude/")[0]
    cwd = payload.get("cwd") if os.path.isdir(str(payload.get("cwd") or "")) else root
    base = {"session_id": payload.get("conversationId", ""), "transcript_path": payload.get("transcriptPath", ""),
            "cwd": cwd, "hook_event_name": event, "permission_mode": "default"}
    if event == "SessionStart":
        rc, answer, _ = run(script, dict(base, source="startup"), cwd, root)
        text = (answer.get("hookSpecificOutput") or {}).get("additionalContext") or answer.get("text") or ""
        return {"injectSteps": [{"systemMessage": {"systemMessage": text}}]} if rc == 0 and text else {}
    call = payload.get("toolCall")
    if strict and not isinstance(call, dict):
        raise GuardFailure("bad payload")
    call = call if isinstance(call, dict) else {}
    name = call.get("name")
    raw = call.get("args")
    if strict and not (isinstance(name, str) and name):
        raise GuardFailure("bad payload")
    tool = TOOLS.get(str(name or ""))
    if tool is None:
        return {"decision": "allow"} if event == "PreToolUse" else {}
    if strict and raw is not None and not isinstance(raw, dict):
        raise GuardFailure("bad payload")
    args: dict = raw if isinstance(raw, dict) else {}
    if event == "PostToolUse":
        if not payload.get("error"):
            for tool_input in tool_inputs(tool, args, cwd):
                run(script, dict(base, tool_name=tool, tool_input=tool_input, tool_response={}), cwd, root)
        return {}
    inputs = tool_inputs(tool, args, cwd)
    if strict and not inputs:
        raise GuardFailure("bad payload")
    for tool_input in inputs:
        verdict, reason = decision(*run(script, dict(base, tool_name=tool, tool_input=tool_input), cwd, root, strict))
        if verdict != "allow":
            return {"decision": verdict, "reason": reason}
    return {"decision": "allow"}


if __name__ == "__main__":
    try:
        reply = main(sys.argv)
    except Exception as error:
        pre = len(sys.argv) > 1 and sys.argv[1] == "PreToolUse"
        if pre and "--fail-closed" in sys.argv[3:]:
            cause = str(error) if isinstance(error, GuardFailure) else "%s: %s" % (type(error).__name__, error)
            reply = {"decision": "deny", "reason": "harness guard %s failed: %s" % (Path(sys.argv[2]).name, cause)}
        else:
            reply = {"decision": "allow"} if pre else {}
    print(json.dumps(reply))
    sys.exit(0)
