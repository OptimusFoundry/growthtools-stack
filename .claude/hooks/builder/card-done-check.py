#!/usr/bin/env python3
"""SubagentStop check for card builders (a builder's frontmatter `Stop` hook becomes SubagentStop).

When the builder stops, run `scripts/check --tests <card tests> <package> [<package> ...]` over
every package the card owns (`packages`, else the older single `package`) with an isolated test
database (BUILDER_ID). If it fails, block the stop and hand the failing lines back as the
reason, so the builder fixes them before it finishes.

Allows the stop when: a stop hook is already active (so the builder gets one retry per block and
the loop ends; the check runs again only to record the outcome, and a red card is marked failed), the builder's report starts with `CARD GAP` or `FAILED`, no card was started, or
the check cannot run (exit other than 0 or 1, timeout). Fail open on any error.

A card json with `red` set belongs to a lane in its red stage (`scripts/lanes`): the check runs
with `--red`, so it passes when each named test runs and fails.

Also allows the stop, without running check, when `scripts/check` left a pass stamp in
.claude/state/checks/ for every card package's current file contents and the card's test names.

Each time it allows a bound builder to stop, it writes .claude/state/done/<KEY>.json:
{"key", "agent_id", "outcome", "checked", "report"}. `outcome` is `done`, `card_gap` or `failed`,
from the start of the builder's report. `checked` is true when scripts/check ran (or a pass
stamp covered the card). A builder that stops a second time with a red check gets `failed`. `scripts/swarm wait` reads these markers to learn that a background
builder finished.

The card json is read from the bound worktree's .claude/state, else from ROOT's.

The check argv and the card packages come from scripts/lib/card_scope.py, which
`scripts/card-verify` also uses. Without that file, the hook allows the stop.

Env CARD_CHECK_CMD replaces scripts/check (selftests). HARNESS_STATE_DIR overrides .claude/state.
"""

from __future__ import annotations

import json
import os
import re
import shlex
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.realpath(__file__)))))
TIMEOUT_S = 900
REPORT_TAIL_LINES = 40
GIVE_UP = ("CARD GAP", "FAILED")


def state_dir(root: str = ROOT) -> str:
    return os.environ.get("HARNESS_STATE_DIR") or os.path.join(root, ".claude", "state")


def card_path(key: str, target_root: str) -> str:
    """The card json in the bound worktree's state, else in ROOT's state (card-start run from ROOT)."""
    path = os.path.join(state_dir(target_root), "cards", f"{key}.json")
    if not os.path.exists(path) and target_root != ROOT:
        fallback = os.path.join(state_dir(ROOT), "cards", f"{key}.json")
        if os.path.exists(fallback):
            return fallback
    return path


def read_agent_binding(agent_id: str) -> tuple[str, str]:
    agent_file = os.path.join(state_dir(ROOT), "agents", re.sub(r"[^\w.-]", "_", str(agent_id)))
    with open(agent_file, encoding="utf-8") as fh:
        lines = [line.strip() for line in fh.read().splitlines() if line.strip()]
    if not lines:
        return "", ROOT
    key = lines[0]
    target_root = os.path.realpath(lines[1]) if len(lines) >= 2 else ROOT
    return key, target_root


def handback_message(transcript: str) -> str:
    """Last SubagentHandback report in the transcript. `last_assistant_message` holds only the
    closing text when the builder delivers its report through that tool."""
    found = ""
    try:
        with open(transcript, encoding="utf-8", errors="replace") as fh:
            for line in fh:
                if "SubagentHandback" not in line:
                    continue
                try:
                    content = (json.loads(line).get("message") or {}).get("content")
                except ValueError:
                    continue
                for block in content if isinstance(content, list) else []:
                    if isinstance(block, dict) and block.get("name") == "SubagentHandback":
                        found = str((block.get("input") or {}).get("message") or "")
    except OSError:
        pass
    return found


def gave_up(payload: dict) -> bool:
    texts = [str(payload.get("last_assistant_message") or "")]
    if payload.get("agent_transcript_path"):
        texts.append(handback_message(payload["agent_transcript_path"]))
    return any(t.lstrip().startswith(GIVE_UP) for t in texts)


def report_text(payload: dict) -> str:
    text = str(payload.get("last_assistant_message") or "").strip()
    if payload.get("agent_transcript_path"):
        handback = handback_message(payload["agent_transcript_path"]).strip()
        if handback.startswith(("DONE",) + GIVE_UP) or not text:
            text = handback or text
    return text


def mark_done(key: str, target_root: str, agent_id: str, payload: dict, checked: bool, red: bool = False) -> None:
    """Write the done marker that scripts/swarm wait reads. `red` records a builder that stopped
    with a failing check, so its dependents do not start. Never raises."""
    try:
        report = report_text(payload)
        head = report.lstrip()
        outcome = "card_gap" if head.startswith("CARD GAP") else "failed" if head.startswith("FAILED") or red else "done"
        folder = os.path.join(state_dir(target_root), "done")
        os.makedirs(folder, exist_ok=True)
        tmp = os.path.join(folder, f".{key}.json.tmp")
        with open(tmp, "w", encoding="utf-8") as fh:
            json.dump({"key": key, "agent_id": str(agent_id), "outcome": outcome, "checked": checked,
                       "report": report[:2000]}, fh, indent=2)
        os.replace(tmp, os.path.join(folder, f"{key}.json"))
    except Exception:
        pass


def stamped(card: dict, target_root: str = ROOT) -> bool:
    """True when scripts/check already passed every card check target with these exact contents and
    tests. Any doubt, including an import or read error, returns False so the check runs."""
    try:
        sys.path.insert(0, os.path.join(ROOT, "scripts", "lib"))
        import card_scope
        import check_stamp
        tests = [str(t) for t in card.get("tests") or []]
        targets = card_scope.check_targets(card)
        if card.get("red"):
            any_red = bool(card.get("any_red"))
            groups = card.get("any_red_groups") or None
            return bool(targets) and all(
                check_stamp.has_red_stamp(target_root, t, tests, any_red=any_red, any_red_groups=groups)
                for t in targets
            )
        return bool(targets) and all(check_stamp.has_stamp(target_root, t, tests) for t in targets)
    except Exception:
        return False


def main() -> int:
    key, target_root, agent_id, payload = "", ROOT, "", {}
    try:
        payload = json.load(sys.stdin)
        agent_id = payload.get("agent_id")
        if not agent_id:
            return 0
        try:
            key, target_root = read_agent_binding(str(agent_id))
        except OSError:
            key = ""
        if not key:
            return 0
        if gave_up(payload):
            mark_done(key, target_root, agent_id, payload, checked=False)
            return 0
        second_stop = bool(payload.get("stop_hook_active"))
        with open(card_path(key, target_root), encoding="utf-8") as fh:
            card = json.load(fh)
        sys.path.insert(0, os.path.join(ROOT, "scripts", "lib"))
        import card_scope
        if not card_scope.check_targets(card):
            mark_done(key, target_root, agent_id, payload, checked=False)
            return 0
        if stamped(card, target_root):
            mark_done(key, target_root, agent_id, payload, checked=True)
            return 0
        default_cmd = os.path.join(target_root, "scripts", "check")
        if not os.path.exists(default_cmd):
            default_cmd = os.path.join(ROOT, "scripts", "check")
        args = card_scope.check_argv(card, os.environ.get("CARD_CHECK_CMD") or default_cmd)
        env = dict(os.environ, BUILDER_ID=re.sub(r"[^a-z0-9]", "", str(agent_id).lower())[:8] or "b")
        proc = subprocess.run(args, capture_output=True, text=True, timeout=TIMEOUT_S, env=env, cwd=target_root)
    except Exception:
        if key:
            mark_done(key, target_root, agent_id, payload, checked=False)
        return 0
    if proc.returncode != 1:
        mark_done(key, target_root, agent_id, payload, checked=proc.returncode == 0)
        return 0
    if second_stop:
        # The builder already got one block. Let it stop, and record the card as failed.
        mark_done(key, target_root, agent_id, payload, checked=True, red=True)
        return 0
    lines = (proc.stdout + proc.stderr).strip().splitlines()[-REPORT_TAIL_LINES:]
    # Subtest names hold spaces; quoted, the command still runs when the builder copies it.
    cmd = " ".join(shlex.quote(a) for a in card_scope.check_argv(card, "scripts/check"))
    json.dump({"decision": "block", "reason": (
        f"Card {key} is not done: `scripts/check` failed. Fix these, run `{cmd}` until it passes, then reply "
        f"`DONE {key}`. If you cannot fix it, reply `FAILED {key}: <failing lines>`.\n\n"
        + "\n".join(lines))}, sys.stdout)
    return 0


if __name__ == "__main__":
    sys.exit(main())
