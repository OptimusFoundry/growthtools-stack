#!/usr/bin/env python3
"""Append one JSON line per hook event to .claude/logs/<event>.jsonl (gitignored).

SubagentStop feeds `subagents.jsonl`, a mechanical record of which agent types actually ran and for
how long — the fleet censuses that validate routing and supervisor discipline, and the timing
analyses that tune the planning pipeline, were previously reconstructed by hand from transcripts
that Claude Code eventually deletes. SessionEnd feeds `sessions.jsonl`. Both also sum the
transcript's token usage into the record and price it from model-prices.json. InstructionsLoaded feeds
`instructions.jsonl` only when LAUNCHPAD_LOG_INSTRUCTIONS=1, for debugging which CLAUDE.md /
.claude/rules files loaded and why. A `backend-builder` or `frontend-builder` row also carries
`card`, `shape`, `searches`, `lsp_calls`, `check_runs` and `outcome`, which `scripts/harness/card-report`
turns into searches per card. Never blocks, never prints: fail open.

Every linked worktree writes to the main checkout's .claude/logs, because scripts/ship and
scripts/harness/prune-worktrees delete worktrees. The main checkout is the parent of the
`--git-common-dir` when that folder is named `.git`. Otherwise the hook writes next to itself.
"""

from __future__ import annotations

import json
import os
import re
import shlex
import sys
import time
from datetime import datetime

FIELDS = {
    "SubagentStop": ("session_id", "agent_type", "agent_id", "cwd"),
    "SessionEnd": ("session_id", "reason", "cwd"),
    "InstructionsLoaded": ("session_id", "file_path", "memory_type", "load_reason", "globs"),
}
LOG_FILES = {
    "SubagentStop": "subagents.jsonl",
    "SessionEnd": "sessions.jsonl",
    "InstructionsLoaded": "instructions.jsonl",
}
TOKEN_KEYS = ("input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens")
BUILDERS = ("backend-builder", "frontend-builder")
SEARCH_COMMANDS = ("grep", "rg", "find", "ls")
# Longest first: "CARD GAP" must not be read as anything shorter.
OUTCOMES = (("CARD GAP", "card_gap"), ("FAILED", "failed"), ("DONE", "done"))


def bash_segments(command: str) -> list:
    """Word lists of each simple command in a Bash command line; an unparsable line gives []."""
    try:
        lexer = shlex.shlex(command.replace("\n", " ; "), posix=True, punctuation_chars=";&|")
        lexer.whitespace_split = True
        lexer.commenters = ""
        words = list(lexer)
    except ValueError:
        return []
    segments, current = [], []
    for word in words:
        if re.fullmatch(r"[;&|]+", word):
            segments.append(current)
            current = []
        else:
            current.append(word)
    segments.append(current)
    return [s for s in segments if s]


def is_script(word: str, name: str) -> bool:
    return word == f"scripts/{name}" or word.endswith(f"/scripts/{name}")


def empty_builder() -> dict:
    return {"card": "", "bash_searches": 0, "lsp_calls": 0, "check_runs": 0, "reports": []}


def builder_block(out: dict, block: dict) -> None:
    """Search, LSP and check counts, the card key and the closing report of a builder's transcript.
    A `grep` piped into `head` is one search; `scripts/check` is counted apart from searches."""
    args = block.get("input") if isinstance(block.get("input"), dict) else {}
    if block.get("type") == "text":
        out["reports"] = [str(block.get("text") or "")]
    elif block.get("name") == "SubagentHandback":
        out["reports"].append(str(args.get("message") or ""))
    elif block.get("name") == "LSP" or str(block.get("name") or "").startswith("mcp__lsp__"):
        out["lsp_calls"] += 1
    elif block.get("name") == "Bash":
        segments = bash_segments(str(args.get("command") or ""))
        heads = [s[0] for s in segments]
        out["bash_searches"] += any(os.path.basename(h) in SEARCH_COMMANDS for h in heads)
        out["check_runs"] += any(is_script(h, "check") for h in heads)
        for s in segments:
            if is_script(s[0], "card-start") and len(s) > 1 and not out["card"]:
                out["card"] = s[1]


def read_transcript(path: str, skip_sidechain: bool, builder: bool) -> tuple:
    """(stats, usage totals, builder counts or None) from one read of the transcript.

    stats: wall time (first to last timestamp) and tool-call count; {} when a timestamp is missing
    or unreadable. usage: token totals per model. A session transcript embeds its subagents'
    records flagged `isSidechain`, which the subagents' own transcripts already count, so the
    session skips them. One API message can span several records that repeat its usage; the last
    one per id wins."""
    first = last = None
    stamps_ok, tool_uses = True, 0
    by_message: dict = {}
    seen = empty_builder() if builder else None
    with open(path, encoding="utf-8", errors="replace") as fh:
        for n, line in enumerate(fh):
            try:
                rec = json.loads(line)
            except ValueError:
                continue
            if not isinstance(rec, dict):
                continue
            stamp = rec.get("timestamp")
            if stamp and stamps_ok:
                try:
                    t = datetime.fromisoformat(stamp.replace("Z", "+00:00"))
                    first = first or t
                    last = t
                except (ValueError, AttributeError, TypeError):
                    stamps_ok = False
            if rec.get("type") != "assistant":
                continue
            msg = rec.get("message")
            msg = msg if isinstance(msg, dict) else {}
            content = msg.get("content")
            if isinstance(content, list):
                tool_uses += sum(1 for c in content if isinstance(c, dict) and c.get("type") == "tool_use")
                if seen is not None:
                    for block in content:
                        if isinstance(block, dict):
                            builder_block(seen, block)
            if isinstance(msg.get("usage"), dict) and not (skip_sidechain and rec.get("isSidechain")):
                by_message[msg.get("id") or f"line-{n}"] = (msg.get("model") or "", msg["usage"])
    stats = {}
    if stamps_ok and first and last:
        stats = {"duration_s": round((last - first).total_seconds()), "tool_uses": tool_uses}
    totals: dict = {}
    for model, usage in by_message.values():
        bucket = totals.setdefault(model, dict.fromkeys(TOKEN_KEYS, 0))
        bucket["input_tokens"] += int(usage.get("input_tokens") or 0)
        bucket["output_tokens"] += int(usage.get("output_tokens") or 0)
        bucket["cache_read_tokens"] += int(usage.get("cache_read_input_tokens") or 0)
        bucket["cache_write_tokens"] += int(usage.get("cache_creation_input_tokens") or 0)
    return stats, totals, seen


def builder_outcome(reports: list, last_message: str) -> str:
    """done, card_gap or failed from the builder's closing text or handback, else unknown. The same
    leading words card-done-check reads."""
    for text in [last_message] + list(reversed(reports)):
        head = str(text or "").lstrip()
        for prefix, outcome in OUTCOMES:
            if head.startswith(prefix):
                return outcome
    return "unknown"


def builder_fields(root: str, payload: dict, seen: dict) -> dict:
    """The per-card fields of a builder's SubagentStop row. The card key comes from the
    `scripts/card-start` call in the transcript, else from the agent's state file."""
    state_env = os.environ.get("HARNESS_STATE_DIR")
    state = state_env or os.path.join(root, "state")
    card = seen["card"]
    worktree_root = ""
    if payload.get("agent_id"):
        try:
            with open(os.path.join(state, "agents", re.sub(r"[^\w.-]", "_", str(payload["agent_id"]))),
                      encoding="utf-8") as fh:
                lines = [line.strip() for line in fh.read().splitlines() if line.strip()]
            if lines:
                if not card:
                    card = lines[0]
                if len(lines) >= 2:
                    worktree_root = os.path.realpath(lines[1])
        except OSError:
            pass
    shape = ""
    if card:
        card_states = []
        if not state_env and worktree_root:
            card_states.append(os.path.join(worktree_root, ".claude", "state"))
        card_states.append(state)
        for card_state in card_states:
            try:
                with open(os.path.join(card_state, "cards", f"{card}.json"), encoding="utf-8") as fh:
                    shape = str(json.load(fh).get("shape") or "")
                break
            except (OSError, ValueError, AttributeError):
                continue
    return {"card": card, "shape": shape, "searches": seen["bash_searches"] + seen["lsp_calls"],
            "lsp_calls": seen["lsp_calls"], "check_runs": seen["check_runs"],
            "outcome": builder_outcome(seen["reports"], str(payload.get("last_assistant_message") or ""))}


def price_for(model: str, prices: dict):
    matches = [k for k in prices if model.startswith(k)]
    return prices[max(matches, key=len)] if matches else None


def usage_fields(totals: dict, prices: dict) -> dict:
    """Ledger token fields and USD cost. A model with no price contributes 0 and flags `unpriced`,
    so a total can understate; nothing guesses a rate."""
    if not totals:
        return {}
    sums = dict.fromkeys(TOKEN_KEYS, 0)
    cost, unpriced = 0.0, False
    for model, bucket in totals.items():
        for key in TOKEN_KEYS:
            sums[key] += bucket[key]
        rate = price_for(model, prices)
        if rate is None:
            unpriced = True
            continue
        cost += (
            bucket["input_tokens"] * rate["input"]
            + bucket["output_tokens"] * rate["output"]
            + bucket["cache_read_tokens"] * rate["cache_read"]
            + bucket["cache_write_tokens"] * rate["cache_write"]
        ) / 1_000_000
    fields = {"model": max(totals, key=lambda m: totals[m]["output_tokens"]), **sums, "cost_usd": round(cost, 6)}
    if unpriced:
        fields["unpriced"] = True
    return fields


def subagent_paths(payload: dict):
    """(transcript, meta) of a subagent. Some SubagentStop payloads omit agent_transcript_path, but
    the files sit at <session transcript minus .jsonl>/subagents/agent-<agent_id>.{jsonl,meta.json}."""
    transcript = payload.get("agent_transcript_path")
    if not transcript:
        main_path, agent_id = payload.get("transcript_path"), payload.get("agent_id")
        if not main_path or not agent_id:
            return None, None
        base = os.path.join(os.path.splitext(main_path)[0], "subagents", f"agent-{agent_id}")
        transcript = base + ".jsonl"
    meta = os.path.splitext(transcript)[0] + ".meta.json"
    return (transcript if os.path.isfile(transcript) else None), meta


def resolve_agent_type(payload: dict, meta: str | None) -> str:
    """Empty `agent_type` is normal for Claude Code's internal agents, and 563 of 698 rows were
    blank; the meta file written next to a real subagent's transcript names its type."""
    if payload.get("agent_type"):
        return payload["agent_type"]
    if not meta:
        return "unknown"
    try:
        with open(meta, encoding="utf-8") as fh:
            return json.load(fh).get("agentType") or "unknown"
    except (OSError, ValueError, TypeError, AttributeError):
        return "unknown"


def harness_arm(root: str) -> str:
    if os.environ.get("HARNESS_ARM"):
        return os.environ["HARNESS_ARM"]
    try:
        with open(os.path.join(root, "harness-arm"), encoding="utf-8") as fh:
            return fh.read().strip()
    except OSError:
        return ""


def logs_dir(root: str) -> str:
    """The main checkout's .claude/logs. `root` is this hook's .claude folder; when it is not the
    top of a git checkout, or the common dir is not named .git, the logs stay under `root`."""
    import subprocess
    checkout = os.path.dirname(root)
    try:
        proc = subprocess.run(["git", "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir"],
                              cwd=checkout, capture_output=True, text=True, timeout=5)
        lines = proc.stdout.splitlines()
        if proc.returncode == 0 and len(lines) == 2 and os.path.realpath(lines[0]) == os.path.realpath(checkout):
            common = lines[1].rstrip("/")
            if os.path.basename(common) == ".git":
                return os.path.join(os.path.dirname(common), ".claude", "logs")
    except (OSError, subprocess.SubprocessError):
        pass
    return os.path.join(root, "logs")


def main() -> int:
    try:
        payload = json.load(sys.stdin)
        event = payload.get("hook_event_name", "")
        if event not in FIELDS:
            return 0
        if event == "InstructionsLoaded" and os.environ.get("LAUNCHPAD_LOG_INSTRUCTIONS") != "1":
            return 0
        root = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
        logs = logs_dir(root)
        os.makedirs(logs, exist_ok=True)
        record = {"ts": time.strftime("%Y-%m-%dT%H:%M:%S%z")}
        record.update({k: payload.get(k) for k in FIELDS[event]})
        if event == "SubagentStop":
            path, meta = subagent_paths(payload)
            record["agent_type"] = resolve_agent_type(payload, meta)
            record["arm"] = harness_arm(root)
        else:
            path = payload.get("transcript_path")
        builder = event == "SubagentStop" and record["agent_type"] in BUILDERS
        seen = empty_builder() if builder else None
        if event != "InstructionsLoaded" and path:
            try:
                stats, totals, seen = read_transcript(path, event == "SessionEnd", builder)
            except (OSError, ValueError, TypeError):
                stats, totals, seen = {}, None, None
            record.update(stats)
            if totals is not None:
                try:
                    with open(os.path.join(root, "hooks", "ledger", "model-prices.json"), encoding="utf-8") as fh:
                        prices = json.load(fh)
                    record.update(usage_fields(totals, prices))
                except (OSError, ValueError, KeyError, TypeError):
                    pass
        if builder and seen is not None:
            try:
                record.update(builder_fields(root, payload, seen))
            except (OSError, ValueError, TypeError):
                pass
        with open(os.path.join(logs, LOG_FILES[event]), "a", encoding="utf-8") as fh:
            fh.write(json.dumps(record) + "\n")
    except Exception:
        pass
    return 0


if __name__ == "__main__":
    sys.exit(main())
