#!/usr/bin/env python3
"""PreToolUse(Bash|Monitor) guard against shell polling loops and Monitor timers.

A transcript census found supervisors waiting on `scripts/gate`
with `until …; do sleep …; done` and `pgrep` loops, which burn turns and hit the Bash timeout.
The harness already re-invokes the model when a background command exits, so a Bash loop that
runs `sleep` is never the right way to wait.

For `Bash`, this denies any `until`/`while`/`for` loop whose condition or body runs `sleep`,
including one inside `sh -c '…'`.

For `Monitor`, this denies only a pure timer: a command that sleeps or loops but checks nothing,
such as `sleep 1700; echo tick` or `while true; do sleep 30; echo tick; done`. A loop that
checks a real condition (`until gh pr view 7 | grep -q MERGED; do sleep 30; done`) and a stream
(`tail -f log | grep --line-buffered ERR`, `… | while read l; do …; done`) are allowed. A subagent
cannot wait for an exit notification, so Monitor on a condition is how it waits.

`sleep` is seen behind `VAR=1`, `env`, `nohup`, `command`, `exec`, `nice` and `timeout N`, and a
`python3 -c '…time.sleep(…)…'` that does nothing else counts as `sleep`.

settings.base.json starts this hook for `Bash` commands containing "sleep" (`"if": "Bash(*sleep*)"`)
and for every `Monitor` call (no `"if"` filter, so `while true` loops without `sleep` are caught).

Fail open: an unparseable command or payload allows the call.
"""

from __future__ import annotations

import json
import os
import re
import shlex
import sys

OPERATORS = {"|", "||", "&", "&&", ";", ";;", "(", ")", "|&"}
# Words that open or close a compound command; the rest of the segment, if any, is a command.
KEYWORDS = {"do", "then", "else", "elif", "if", "time", "!", "{", "}", "done", "fi", "esac"}
LOOPS = {"until", "while"}
SHELLS = {"sh", "bash", "zsh", "dash"}
INTERPRETER = re.compile(r"^python[0-9.]*$")
# Commands that check nothing: a loop or script made only of these and `sleep` is a timer.
TRIVIAL = {"echo", "printf", "true", "false", ":", "date", "break", "continue", "exit", "cd",
           "export", "set", "trap", "clear"}
PREFIXES = {"env", "nohup", "command", "exec", "nice", "timeout", "builtin", "stdbuf"}
ENV_ASSIGN = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*=")
HEREDOC = re.compile(r"<<-?\s*(['\"]?)([A-Za-z_][A-Za-z0-9_]*)\1")
PY_TRIVIAL = re.compile(
    r"^(?:import [\w., ]+|from \w+ import [\w., ]+|(?:time\.)?sleep\(.*\)|print\(.*\)"
    r"|while (?:True|1)\s*:|for \w+ in range\(.*\)\s*:|pass)$"
)

REASON = (
    "Blocked: this command polls with a shell loop that runs `sleep`. Run the long command "
    "itself with `run_in_background: true` on the Bash call. In the main session, wait for the exit "
    "notification. In a subagent, wait with Monitor on an until-loop that checks the job's exit or "
    "output. Do not poll from Bash, and do not take a lock around it."
)
MONITOR_REASON = (
    "Blocked: this Monitor command is a timer: it sleeps or loops but checks nothing. "
    "Run the long command with `run_in_background: true` on the Bash call. In the main session, "
    "wait for the exit notification. In a subagent, wait with Monitor on a condition, for example "
    "`until grep -q DONE /tmp/job.log; do sleep 30; done`, or stream with `tail -f`."
)


class Scan:
    def __init__(self) -> None:
        self.sleeps = 0
        self.sleeps_in_loop = 0
        self.loops = 0
        self.real = 0


def strip_heredoc_bodies(command: str) -> str:
    out, pending = [], []
    for line in command.split("\n"):
        if pending:
            if line.strip() == pending[0]:
                pending.pop(0)
            continue
        out.append(line)
        pending.extend(m.group(2) for m in HEREDOC.finditer(line))
    return "\n".join(out)


def tokenize(command: str) -> list[str]:
    # Newlines separate commands just as `;` does; non-POSIX mode keeps quotes on the token.
    text = strip_heredoc_bodies(command).replace("\n", " ; ")
    lexer = shlex.shlex(text, posix=False, punctuation_chars="|&;()<>")
    lexer.whitespace_split = True
    lexer.commenters = ""
    return list(lexer)


def unquote(token: str) -> str:
    if len(token) >= 2 and token[0] == token[-1] and token[0] in "'\"":
        return token[1:-1]
    return token


def split_segments(tokens: list[str]) -> list[tuple[list[str], str]]:
    segs, cur = [], []
    for tok in tokens:
        if tok in OPERATORS:
            segs.append((cur, tok))
            cur = []
        else:
            cur.append(tok)
    segs.append((cur, ""))
    return segs


def strip_prefixes(words: list[str]) -> list[str]:
    """Drop `VAR=val`, `env [-flags] [VAR=val]`, `nohup`, `timeout N` and the like before a program."""
    i = 0
    while i < len(words):
        word = unquote(words[i])
        if ENV_ASSIGN.match(word):
            i += 1
            continue
        prog = os.path.basename(word)
        if prog not in PREFIXES:
            break
        i += 1
        # Skip the prefix's own flags and operands (`timeout -s KILL 60`, `nice -n 5`, `env -u X`).
        while i < len(words):
            arg = unquote(words[i])
            if arg.startswith("-"):
                i += 1
                if prog in ("nice", "env", "timeout") and arg in ("-n", "-u", "-s", "-k") and i < len(words):
                    i += 1
                continue
            if prog == "timeout" and re.fullmatch(r"[0-9.]+[smhd]?", arg):
                i += 1
                break
            break
    return words[i:]


def python_timer(code: str) -> bool:
    """True when an inline python script only imports, sleeps and prints."""
    if "sleep" not in code:
        return False
    stmts = [s.strip() for s in re.split(r"[;\n]", code) if s.strip()]
    return all(PY_TRIVIAL.match(s) for s in stmts)


def scan(command: str, out: Scan, loop_depth: int = 0, depth: int = 0) -> None:
    if depth > 3:
        return
    in_case = False
    for words, op in split_segments(tokenize(command)):
        words = list(words)
        # Leading keywords: `do X`, `then X`, `! X`, `while X`, `{ X`.
        while words:
            head = words[0]
            if head in LOOPS:
                out.loops += 1
                loop_depth += 1
                words = words[1:]
            elif head == "for":
                out.loops += 1
                loop_depth += 1
                words = []
            elif head == "done":
                loop_depth = max(loop_depth - 1, 0)
                words = words[1:]
            elif head == "case":
                in_case = True
                words = []
            elif head == "esac":
                in_case = False
                words = words[1:]
            elif head in KEYWORDS:
                words = words[1:]
            else:
                break
        if in_case and op == ")":  # a `case` pattern, not a command
            continue
        words = strip_prefixes(words)
        if not words:
            continue
        prog = os.path.basename(unquote(words[0]))
        if prog in SHELLS:
            code = next((unquote(words[j + 1]) for j in range(1, len(words) - 1)
                         if re.fullmatch(r"-[A-Za-z]*c", words[j])), None)
            if code is not None:
                scan(code, out, loop_depth, depth + 1)
                continue
        is_sleep = prog == "sleep"
        if INTERPRETER.match(prog):
            code = next((unquote(words[j + 1]) for j in range(1, len(words) - 1) if words[j] == "-c"), None)
            is_sleep = code is not None and python_timer(code)
        if is_sleep:
            out.sleeps += 1
            out.sleeps_in_loop += loop_depth > 0
        elif prog not in TRIVIAL:
            out.real += 1


def main() -> int:
    try:
        payload = json.load(sys.stdin)
        tool_name = payload.get("tool_name", "")
        command = (payload.get("tool_input") or {}).get("command", "")
        if not isinstance(command, str) or not command.strip():
            return 0
        result = Scan()
        if tool_name == "Monitor":
            scan(command, result)
            if not (result.sleeps or result.loops) or result.real:
                return 0
            reason = MONITOR_REASON
        else:
            if "sleep" not in command:
                return 0
            scan(command, result)
            if not result.sleeps_in_loop:
                return 0
            reason = REASON
    except Exception:
        return 0
    json.dump(
        {
            "hookSpecificOutput": {
                "hookEventName": "PreToolUse",
                "permissionDecision": "deny",
                "permissionDecisionReason": reason,
            }
        },
        sys.stdout,
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
