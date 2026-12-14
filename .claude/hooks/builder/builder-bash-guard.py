#!/usr/bin/env python3
"""PreToolUse(Bash) guard for card builders: only the card toolchain and read-only git.

A builder works from one card or one lane of cards. Its shell is limited to `scripts/card-start`,
`scripts/check`, `scripts/pattern-lint`, `scripts/next-migration`, `scripts/plan-section`,
`scripts/port-copy`, `scripts/ledger list|status|fixed|dispute`, `scripts/tickets show`, `go generate`, `git status|diff|log|show` and read-only search: `grep`, `rg`, `ls`, `wc` and `find`
(without an action that runs or writes). Commands may be joined with `&&` or `;`, and may pipe into
`tail`, `head` or a search command. Redirects other than `2>&1` and `/dev/null`, command substitution
and every other program are denied.

A leading `cd <dir>` is allowed when dir is inside ROOT or a linked worktree of the same
repository. After it, a script path must name that copy's scripts/: `scripts/X` only when dir is
the worktree's top folder, and an absolute path only under `<that top folder>/scripts/`.

Side effect: on `scripts/card-start KEY` it records .claude/state/agents/<agent_id> = KEY
(plus a second line with the linked worktree root when preceded by `cd <worktree>`), so
write-scope-guard and card-done-check can find the builder's card.

Fail open: an unparseable payload or command allows the call.
"""

from __future__ import annotations

import json
import os
import re
import shlex
import subprocess
import sys

SCRIPTS = ("card-start", "check", "pattern-lint", "next-migration", "plan-section", "port-copy", "swift-lsp-query")
# A builder reads the review ledger of its lane and marks a row fixed or disputed. Only an auditor settles a row.
LEDGER_COMMANDS = ("list", "status", "fixed", "dispute")
GIT_READ = ("status", "diff", "log", "show")
SEARCH = ("grep", "rg", "ls", "wc", "find")
# find actions that run a program or write a file; rg flags that run one.
FIND_ACTIONS = {"-exec", "-execdir", "-ok", "-okdir", "-delete", "-fprint", "-fprint0", "-fprintf", "-fls"}
RG_RUNS = ("--pre", "--hostname-bin")
SAFE_REDIRECT = re.compile(r"\d*>&\d+|\d*>>?\s*/dev/null")
KEY = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]*$")
OPERATORS = {"&&", ";", "|"}
ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.realpath(__file__)))))
GIT_TIMEOUT_S = 5
_COMMON_DIR_CACHE: dict[str, str | None] = {}
_TOPLEVEL_CACHE: dict[str, str | None] = {}

REASON = (
    "Blocked: builders run only {allowed}. Got `{what}`. Write and edit files with the Write and "
    "Edit tools, search with `grep`, `rg`, `ls` or `find` (no -exec or -delete), and run "
    "`scripts/check --tests NAME,NAME <package> [<package> ...]` to build and test. If the "
    "card needs anything else, reply `CARD GAP <KEY>: <what is missing>`."
)
ALLOWED = (
    "scripts/card-start, scripts/check, scripts/pattern-lint, scripts/next-migration, "
    "scripts/plan-section, scripts/port-copy, scripts/ledger list|status|fixed|dispute, "
    "scripts/tickets show, go generate, git status/diff/log/show, "
    "and read-only grep, rg, ls, wc and find"
)


def tokens(command: str) -> list:
    command = SAFE_REDIRECT.sub(" ", command).replace("\n", " ; ")
    lexer = shlex.shlex(command, posix=True, punctuation_chars=";&|<>()")
    lexer.whitespace_split = True
    lexer.commenters = ""
    return list(lexer)


def segments(toks: list) -> list:
    segs, cur = [], []
    for tok in toks:
        if re.fullmatch(r"[;&|<>()]+", tok):
            if tok not in OPERATORS:
                raise ValueError(tok)
            segs.append((cur, tok))
            cur = []
        else:
            cur.append(tok)
    segs.append((cur, ""))
    return segs


def _git_rev_parse(path: str, flag: str, cache: dict[str, str | None]) -> str | None:
    if path in cache:
        return cache[path]
    try:
        proc = subprocess.run(
            ["git", "-C", path, "rev-parse", "--path-format=absolute", flag],
            capture_output=True, text=True, timeout=GIT_TIMEOUT_S,
        )
        val = os.path.realpath(proc.stdout.strip()) if proc.returncode == 0 and proc.stdout.strip() else None
    except (OSError, subprocess.SubprocessError):
        val = None
    cache[path] = val
    return val


def git_common_dir(path: str) -> str | None:
    return _git_rev_parse(path, "--git-common-dir", _COMMON_DIR_CACHE)


def git_toplevel(path: str) -> str | None:
    return _git_rev_parse(path, "--show-toplevel", _TOPLEVEL_CACHE)


def allowed_cd_target(raw_dir: str, cwd: str) -> tuple[str, str] | None:
    """(toplevel, target) for a `cd` into ROOT or a linked worktree of the same repository."""
    if not raw_dir or raw_dir == "-" or "$" in raw_dir:
        return None
    target = os.path.realpath(os.path.join(cwd, os.path.expanduser(raw_dir)))
    if not os.path.isdir(target):
        return None
    top = git_toplevel(target)
    if not top:
        return None
    if top == ROOT:
        return top, target
    root_common = git_common_dir(ROOT)
    if root_common and git_common_dir(top) == root_common:
        return top, target
    return None


def script_name(word: str, root: str = ROOT, relative_ok: bool = True) -> str | None:
    """`check` for scripts/check, ./scripts/check or `<root>/scripts/check`.

    After `cd <dir>`, root is the toplevel of dir: an absolute path must sit under that copy's
    scripts/, and a relative one counts only when dir is that toplevel."""
    if word.startswith("/"):
        full = os.path.realpath(word)
        return os.path.basename(full) if os.path.dirname(full) == os.path.join(root, "scripts") else None
    m = re.fullmatch(r"(?:\./)?scripts/([\w.-]+)", word)
    return m.group(1) if m and relative_ok else None


def classify(seg: list, root: str = ROOT, relative_ok: bool = True):
    """(allowed, card_key). card_key is set for a valid `scripts/card-start KEY`."""
    if not seg:
        return False, None
    head, args = seg[0], seg[1:]
    name = script_name(head, root, relative_ok)
    if name in SCRIPTS:
        if name == "card-start" and len(args) == 1 and KEY.match(args[0]):
            return True, args[0]
        return True, None
    if name == "ledger":
        return bool(args) and args[0] in LEDGER_COMMANDS, None
    if name == "tickets":
        rest = [a for a in args if a not in ("--json", "--no-cache")]
        return bool(rest) and rest[0] == "show", None
    if head in SEARCH:
        if head == "find":
            return not FIND_ACTIONS.intersection(args), None
        if head == "rg":
            return not any(a.split("=")[0] in RG_RUNS for a in args), None
        return True, None
    if head == "git":
        return bool(args) and args[0] in GIT_READ and not any(a.startswith("--output") for a in args), None
    # Mocks are generated, never hand-written, so a builder that changes an interface regenerates them.
    if head == "go":
        return bool(args) and args[0] == "generate", None
    return False, None


def check(command: str, cwd: str = "") -> tuple[str | None, str | None, str | None]:
    """(denied_fragment_or_None, card_key_or_None, worktree_root_or_None)."""
    segs = segments(tokens(command))
    key = None
    wt_root: str | None = None
    root, relative_ok = ROOT, True
    for i, (seg, op) in enumerate(segs):
        if not seg:
            if op or i < len(segs) - 1:
                return command.strip(), None, None
            continue
        if i == 0 and len(seg) == 2 and seg[0] == "cd" and op in ("&&", ";"):
            found_cd = allowed_cd_target(seg[1], cwd or os.getcwd())
            if not found_cd:
                return " ".join(seg), None, None
            wt_root, target = found_cd
            # `scripts/X` resolves against the cd target, so it names a real script only at a toplevel.
            root, relative_ok = wt_root, target == wt_root
            continue
        piped = i > 0 and segs[i - 1][1] == "|"
        if piped:
            if seg[0] in ("tail", "head") or (seg[0] in SEARCH and classify(seg, root, relative_ok)[0]):
                continue
            return " ".join(seg), None, None
        ok, found = classify(seg, root, relative_ok)
        if not ok:
            return " ".join(seg), None, None
        key = found or key
    return None, key, wt_root


def record(agent_id: str, key: str, worktree_root: str | None = None) -> None:
    safe_id = re.sub(r"[^\w.-]", "_", agent_id)
    wt = os.path.realpath(worktree_root) if worktree_root else None
    content = f"{key}\n{wt}\n" if wt and wt != ROOT else f"{key}\n"
    state_env = os.environ.get("HARNESS_STATE_DIR")
    state = state_env or os.path.join(ROOT, ".claude", "state")
    agents = os.path.join(state, "agents")
    os.makedirs(agents, exist_ok=True)
    with open(os.path.join(agents, safe_id), "w", encoding="utf-8") as fh:
        fh.write(content)
    if not state_env and wt and wt != ROOT:
        wt_agents = os.path.join(wt, ".claude", "state", "agents")
        os.makedirs(wt_agents, exist_ok=True)
        with open(os.path.join(wt_agents, safe_id), "w", encoding="utf-8") as fh:
            fh.write(content)


def main() -> int:
    try:
        payload = json.load(sys.stdin)
        command = payload.get("tool_input", {}).get("command", "")
        if not isinstance(command, str) or not command.strip():
            return 0
        cwd = payload.get("cwd") or os.getcwd()
        if "$(" in command or "`" in command:
            what, key, wt_root = command.strip(), None, None
        else:
            try:
                what, key, wt_root = check(command, cwd)
            except ValueError:  # a redirect or subshell operator
                what, key, wt_root = command.strip(), None, None
        agent_id = payload.get("agent_id")
    except Exception:
        return 0
    if what:
        json.dump({"hookSpecificOutput": {
            "hookEventName": "PreToolUse",
            "permissionDecision": "deny",
            "permissionDecisionReason": REASON.format(allowed=ALLOWED, what=what[:200]),
        }}, sys.stdout)
        return 0
    if key and agent_id:
        try:
            record(str(agent_id), key, wt_root)
        except OSError:
            pass
    return 0


if __name__ == "__main__":
    sys.exit(main())
