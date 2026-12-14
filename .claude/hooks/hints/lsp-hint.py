#!/usr/bin/env python3
"""PreToolUse(Bash|Grep|Read) hint: point symbol-shaped lookups at LSP. Never blocks.

A grep for a code symbol, a whole-file read of a large Go/TS/Swift file, a `find -name` and a
`ps | grep` poll each get a one-time `additionalContext` hint naming the better tool. No path
sets `permissionDecision`: the classifier is about 72% precise, and a deny would kill the whole
compound command it sits in.

The classifier rules come from a hand-labelled census of real agent transcripts:
  * A bare token must look structured (a case transition, an underscore, a dotted qualifier),
    so English words that sit in a .ts file (`blueprint`, `cost`) stay silent.
  * One definition branch is enough (`^func Test\\|^}`): BRANCH_RULE = "any_definition" scored
    F1 84.5 against 83.2 for "all_branches".
  * A grep over a directory with no extension counts as a code search when the directory holds
    Go/TS/Swift files, resolved against the payload's cwd.

The `LSP` tool starts its servers in the start folder of the session, so it cannot resolve a Go or
TypeScript file in a different checkout or git worktree. For such a file, the hint names the
`mcp__lsp__*` tools, which start a server for the checkout of each file.

Each hint carries MARKER, so a transcript mine can count hint-to-LSP conversion. One hint per
subject per session, at most MAX_HINTS_PER_SESSION. State lives in HARNESS_STATE_DIR, or
.claude/state/lsp-hint/. Fails open everywhere.
"""

from __future__ import annotations

import json
import os
import posixpath
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.realpath(__file__)))))
MARKER = "[lsp-hint]"

# At 200 lines this missed a 189-line store file, exactly the lookup an outline serves.
LARGE_FILE_LINES = 100

MAX_HINTS_PER_SESSION = 12
BRANCH_RULE = "any_definition"

CODE_EXT = (".go", ".ts", ".tsx", ".swift")
CODE_EXT_RE = re.compile(r"\.(go|ts|tsx|swift)\b")
INCLUDE_CODE_RE = re.compile(r"--include=['\"]?\*?\.(go|ts|tsx|swift)\b")
NONCODE_EXT_RE = re.compile(
    r"\.(scss|css|md|sql|jsonl?|ya?ml|txt|log|html|py|sh|toml|lock|mod|sum|env|example)\b"
)
SKIP_DIRS = {"node_modules", "vendor", "dist", "build"}
# Bounds the directory scan so a grep over a huge tree costs milliseconds, not seconds.
MAX_SCAN_ENTRIES = 2000

NON_LOOKUP_FLAGS = re.compile(r"(^|\s)-[A-Za-z]*[cv][A-Za-z]*(\s|$)")

STRUCTURED_TOKEN_RE = re.compile(
    r"^(?:"
    r"[A-Za-z_]\w*[a-z]\w*[A-Z]\w*"
    r"|[A-Z][A-Z0-9]{2,}(?:_[A-Z0-9]+)*"
    r"|\w+_\w+"
    r"|[A-Za-z_]\w*\.[A-Za-z_]\w*"
    r"|[A-Z][a-z]+[A-Za-z0-9]*"
    r")$"
)

DEFN_PHRASE_RE = re.compile(
    r"^(?:export\s+)?(?:(?:static|private|public|internal|fileprivate|open)\s+)*(?:"
    r"type\s+[A-Za-z_]\w*\s+(?:struct|interface)\b"
    r"|func\s*(?:\([^)]*\)\s*)?[A-Za-z_.*]*\w*\s*\(?"
    r"|func[.*\\s]*[A-Za-z_]\w*"
    # A trailing `:` or `{` is a Swift conformance list or brace (`struct Trip:`).
    r"|(?:interface|class|function|const|let|var|type|enum|struct|protocol|extension)\s+[A-Za-z_]\w*\b[:{]?"
    r"|[A-Za-z_]\w*\s+(?:struct\b|interface\b|=)"
    r")$"
)

# grep -E spells a literal paren or dot with a backslash, which defeats every identifier shape.
_ESCAPED_CHAR_RE = re.compile(r"\\([().])")


def normalize_alt(alt: str) -> str:
    a = _ESCAPED_CHAR_RE.sub(r"\1", alt)
    a = re.sub(r"\\b", "", a).strip()
    a = a.lstrip("^").rstrip("$").strip()
    return re.sub(r"\s+", " ", a)


def alt_kind(alt: str) -> str:
    """'defn' | 'symbol' | 'text' for one alternation branch."""
    a = normalize_alt(alt)
    if not a:
        return "text"
    if DEFN_PHRASE_RE.match(a):
        return "defn"
    # A trailing `(` is a call site and a trailing `.` is member access; both are symbol lookups.
    bare = re.sub(r"[.(]+$", "", a).strip()
    if STRUCTURED_TOKEN_RE.match(bare):
        return "symbol"
    return "text"


def classify_pattern(pattern: str) -> str | None:
    """Return the symbol worth hinting about, or None."""
    p = re.sub(r"\\b", "", pattern or "").strip()
    if not p:
        return None
    alts = [a for a in re.split(r"\\?\|", p) if a.strip()]
    if not alts:
        return None
    kinds = [alt_kind(a) for a in alts]
    if BRANCH_RULE == "all_branches":
        ok = all(k != "text" for k in kinds)
    else:
        ok = any(k == "defn" for k in kinds) or (
            all(k != "text" for k in kinds) and any(k == "symbol" for k in kinds)
        )
    if not ok:
        return None
    for a, k in zip(alts, kinds):
        if k != "text":
            return normalize_alt(a)
    return None


def resolve(cwd: str, operand: str) -> str:
    operand = (operand or "").strip().rstrip(":")
    if operand.startswith("~"):
        operand = os.path.expanduser(operand)
    if operand.startswith("/"):
        return posixpath.normpath(operand)
    return posixpath.normpath(posixpath.join(cwd or "/", operand))


def dir_holds_code(path: str) -> bool:
    if not os.path.isdir(path):
        return False
    scanned = 0
    for _, dirs, files in os.walk(path):
        if any(f.endswith(CODE_EXT) for f in files):
            return True
        dirs[:] = [d for d in dirs if d not in SKIP_DIRS and not d.startswith(".")]
        scanned += len(files) + len(dirs)
        if scanned > MAX_SCAN_ENTRIES:
            return False
    return False


def segment_targets_code(segment: str, cwd: str) -> bool:
    if INCLUDE_CODE_RE.search(segment) or CODE_EXT_RE.search(segment):
        return True
    for tok in segment.split():
        if tok.startswith("-") or not re.search(r"[/.]", tok):
            continue
        tok = tok.strip("'\"")
        if NONCODE_EXT_RE.search(posixpath.basename(tok)):
            continue
        p = resolve(cwd, tok)
        if not posixpath.splitext(p)[1] and dir_holds_code(p):
            return True
    return False


def find_grep_segments(command: str):
    segments, cur = [], []
    in_sq = in_dq = False
    i, n = 0, len(command)
    while i < n:
        ch = command[i]
        if in_sq:
            cur.append(ch); in_sq = ch != "'"; i += 1; continue
        if in_dq:
            cur.append(ch)
            if ch == '"' and command[i - 1] != "\\":
                in_dq = False
            i += 1; continue
        if ch == "'":
            in_sq = True; cur.append(ch); i += 1; continue
        if ch == '"':
            in_dq = True; cur.append(ch); i += 1; continue
        if ch in "\n;":
            segments.append("".join(cur)); cur = []; i += 1; continue
        if ch == "&" and i + 1 < n and command[i + 1] == "&":
            segments.append("".join(cur)); cur = []; i += 2; continue
        if ch == "|":
            segments.append("".join(cur)); cur = []
            i += 2 if (i + 1 < n and command[i + 1] == "|") else 1
            continue
        cur.append(ch); i += 1
    segments.append("".join(cur))
    return [s for s in segments if re.search(r"(^|[\s;|&(])e?grep\b", s)]


def extract_pattern(segment: str):
    for quote in ("'", '"'):
        m = re.search(
            r"""\be?grep\b\s+(?:-[A-Za-z]+(?:\s+\S+)?\s+)*%s([^%s]+)%s""" % (quote, quote, quote),
            segment,
        )
        if m:
            return m.group(1)
    m = re.search(r"\be?grep\b\s+(?:-[A-Za-z]+\s+)*([A-Za-z_][\w.]*)\s", segment + " ")
    return m.group(1) if m else None


def cwd_of(payload: dict) -> str:
    return payload.get("cwd") or os.getcwd()


def state_path(session_id: str) -> str:
    d = os.environ.get("HARNESS_STATE_DIR") or os.path.join(ROOT, ".claude", "state")
    return os.path.join(d, "lsp-hint", (session_id or "unknown").replace("/", "_") + ".json")


def load_state(session_id: str) -> dict:
    try:
        with open(state_path(session_id)) as fh:
            s = json.load(fh)
            return s if isinstance(s, dict) else {}
    except Exception:
        return {}


def save_state(session_id: str, state: dict) -> None:
    try:
        p = state_path(session_id)
        os.makedirs(os.path.dirname(p), exist_ok=True)
        with open(p, "w") as fh:
            json.dump(state, fh)
    except Exception:
        pass


def should_emit(session_id: str, key: str) -> bool:
    state = load_state(session_id)
    seen = state.get("seen") or []
    if key in seen or len(seen) >= MAX_HINTS_PER_SESSION:
        return False
    seen.append(key)
    state["seen"] = seen
    save_state(session_id, state)
    return True


def checkout_of(path: str) -> str | None:
    """The nearest ancestor of path that holds `.git`: a main checkout or a git worktree."""
    d = os.path.realpath(path)
    while True:
        if os.path.exists(os.path.join(d, ".git")):
            return d
        parent = os.path.dirname(d)
        if parent == d:
            return None
        d = parent


def outside_session(path: str) -> bool:
    """True if path is in a different checkout than the start folder of the session, so only the
    `mcp__lsp__*` tools resolve it. Swift stays with `LSP`, because those tools have no Swift."""
    start = os.environ.get("CLAUDE_PROJECT_DIR")
    if not start or not path or path.endswith(".swift"):
        return False
    here, there = checkout_of(start), checkout_of(path)
    return bool(here and there and here != there)


CD_RE = re.compile(r"(?:^|[;&|(\n])\s*cd\s+(['\"]?)([^'\"\s;&|)]+)\1")


def bash_outside_session(command: str, segment: str, cwd: str) -> bool:
    """A grep in a worktree runs after `cd <worktree>`, names an absolute path inside the worktree,
    or runs with the worktree as cwd."""
    if ".swift" in segment:
        return False
    places = [resolve(cwd, m.group(2)) for m in CD_RE.finditer(command)][-1:] or [cwd]
    places += [tok.strip("'\"") for tok in segment.split() if tok.strip("'\"").startswith("/")]
    return any(outside_session(place) for place in places)


# In agy, the bridge sets FOUNDRY_HOOK_RUNTIME, and the same tools belong to the lsp-go and lsp-ts
# MCP servers, with no mcp__lsp__ prefix.
AGY = os.environ.get("FOUNDRY_HOOK_RUNTIME") == "agy"
P = "" if AGY else "mcp__lsp__"
WORKTREE_TOOLS = "lsp-go and lsp-ts MCP tools" if AGY else "mcp__lsp__* tools"
WORKTREE_NOTE = f"""This code is in a git worktree outside the start folder of the session, where the
LSP tool cannot resolve it. The {WORKTREE_TOOLS} can. Give each one an absolute path."""


def symbol_hint(symbol: str, outside: bool = False) -> str:
    if outside:
        return f"""{MARKER} `{symbol}` looks like a code symbol, and a language server answers
symbol questions directly instead of by text match + reading the surrounding file:

  Where is it defined?   {P}lsp_definition / {P}lsp_hover
  Who calls it?          {P}lsp_references
  Which file holds it?   {P}lsp_workspace_symbols (query: the symbol name,
                         file: any source file of that module)

{WORKTREE_NOTE}

The search already ran; this is for the next one. If the target is a string
literal, a generated file, or otherwise not a symbol, grep was the right call."""
    return f"""{MARKER} `{symbol}` looks like a code symbol, and LSP answers symbol
questions directly instead of by text match + reading the surrounding file:

  Where is it defined?   LSP goToDefinition / hover
  Who calls it?          LSP findReferences
  Which file holds it?   LSP workspaceSymbol (query: the symbol name)

LSP is a deferred tool -- load it once per session with
ToolSearch(query: "select:LSP", max_results: 1).

The search already ran; this is for the next one. If the target is a string
literal, a generated file, or otherwise not a symbol, grep was the right call."""


def read_hint(path: str, lines: int) -> str:
    if outside_session(path):
        return f"""{MARKER} reading all {lines} lines of `{posixpath.basename(path)}`. If the goal is
to locate something rather than study the whole file, {P}lsp_document_symbols
returns its outline, and {P}lsp_definition plus a ranged Read (offset/limit)
fetches just the part you need.

{WORKTREE_NOTE}"""
    return f"""{MARKER} reading all {lines} lines of `{posixpath.basename(path)}`. If the goal is
to locate something rather than study the whole file, LSP documentSymbol returns
its outline, and goToDefinition plus a ranged Read (offset/limit) fetches just the
part you need.

LSP is deferred: ToolSearch(query: "select:LSP", max_results: 1)."""


FIND_NAME_RE = re.compile(r"(^|[\s;|&(])find\b[^|;&]*?\s-i?name\s+(['\"]?)([^'\"\s]+)\2")


def find_name_pattern(segment: str) -> str | None:
    if re.search(r"-(exec|delete|print0)\b", segment):
        return None
    m = FIND_NAME_RE.search(segment)
    return m.group(3) if m else None


PROCESS_POLL_RE = re.compile(
    r"(^|[\s;|&(])ps\b[^|]*\|[^|]*grep[^|]*?['\"]?\b(go test|go build|npm run|npx|vite|playwright)\b"
)


def process_poll_target(segment: str) -> str | None:
    m = PROCESS_POLL_RE.search(segment)
    return m.group(2) if m else None


def glob_hint(pattern: str) -> str:
    return f"""{MARKER} `find -name {pattern}` walks every folder, ignored ones included.
To locate files by name, list them with ripgrep, which skips the folders that .gitignore names:

  rg --files -g '{pattern}' | head -n 80

Use Bash `find` when you need its predicates -- `-newer`, `-size`, `-exec`, pruning."""


def wait_hint(target: str) -> str:
    return f"""{MARKER} polling the process table to see whether `{target}` has finished is
a busy-wait. Bash tool calls support this directly:

  Bash(command: "...", run_in_background: true)   -> returns immediately;
                                                     you are re-invoked when it exits

For the repo's build and test gate, `scripts/gate` runs it and returns a verdict
rather than output to page through."""


def emit(context: str) -> int:
    json.dump(
        {"hookSpecificOutput": {
            "hookEventName": "PreToolUse",
            "additionalContext": context,
        }},
        sys.stdout,
    )
    return 0


CAT_RE = re.compile(r"(^|[\s;|&(])cat\b")


def cat_whole_file_target(segment: str, cwd: str) -> str | None:
    # `cat > f`, `cat >> f` and a heredoc body write; they are not reads.
    if not CAT_RE.search(segment) or ">" in segment or "<<" in segment:
        return None
    for tok in segment.split()[1:]:
        tok = tok.strip("'\"")
        if tok.startswith("-"):
            continue
        if tok.endswith(CODE_EXT):
            return resolve(cwd, tok)
    return None


def line_count(path: str) -> int | None:
    try:
        with open(path, errors="replace") as fh:
            return sum(1 for _ in fh)
    except OSError:
        return None


def handle_bash(payload: dict, tool_input: dict, session: str) -> int:
    command = tool_input.get("command")
    if not isinstance(command, str) or not command.strip():
        return 0
    cwd = cwd_of(payload)

    for segment in re.split(r"[;|&\n]", command):
        path = cat_whole_file_target(segment, cwd)
        lines = line_count(path) if path else None
        if lines is not None and lines >= LARGE_FILE_LINES and should_emit(session, "read:" + path):
            return emit(read_hint(path, lines))

    for segment in re.split(r"[;&\n]", command):
        pattern = find_name_pattern(segment)
        if pattern and should_emit(session, "glob:" + pattern):
            return emit(glob_hint(pattern))

    for segment in re.split(r"[;&\n]", command):
        target = process_poll_target(segment)
        if target and should_emit(session, "poll:" + target):
            return emit(wait_hint(target))

    for segment in find_grep_segments(command):
        if NON_LOOKUP_FLAGS.search(segment):
            continue
        if not segment_targets_code(segment, cwd):
            continue
        symbol = classify_pattern(extract_pattern(segment))
        if symbol and should_emit(session, "sym:" + symbol):
            outside = bash_outside_session(command, segment, cwd)
            return emit(symbol_hint(symbol, outside))
    return 0


def handle_grep(payload: dict, tool_input: dict, session: str) -> int:
    glob = str(tool_input.get("glob") or "")
    if NONCODE_EXT_RE.search(glob):
        return 0
    blob = " ".join(str(tool_input.get(k) or "") for k in ("path", "glob", "type"))
    path = str(tool_input.get("path") or "")
    is_code = bool(re.search(r"\b(go|ts|tsx|swift)\b", blob)) or path.endswith(CODE_EXT)
    if not is_code:
        is_code = dir_holds_code(resolve(cwd_of(payload), path))
    if not is_code:
        return 0
    symbol = classify_pattern(tool_input.get("pattern"))
    if symbol and should_emit(session, "sym:" + symbol):
        outside = outside_session(resolve(cwd_of(payload), path)) and "swift" not in blob
        return emit(symbol_hint(symbol, outside))
    return 0


def handle_read(payload: dict, tool_input: dict, session: str) -> int:
    path = str(tool_input.get("file_path") or "")
    if not path.endswith(CODE_EXT):
        return 0
    if tool_input.get("offset") is not None or tool_input.get("limit") is not None:
        return 0
    lines = line_count(path)
    if lines is None or lines < LARGE_FILE_LINES:
        return 0
    if should_emit(session, "read:" + path):
        return emit(read_hint(path, lines))
    return 0


def main() -> int:
    try:
        payload = json.load(sys.stdin)
    except (json.JSONDecodeError, ValueError):
        return 0
    try:
        if not isinstance(payload, dict):
            return 0
        tool_input = payload.get("tool_input")
        if not isinstance(tool_input, dict):
            return 0
        session = str(payload.get("session_id") or "unknown")
        handler = {
            "Bash": handle_bash,
            "Grep": handle_grep,
            "Read": handle_read,
        }.get(payload.get("tool_name"))
        return handler(payload, tool_input, session) if handler else 0
    except Exception:
        return 0


if __name__ == "__main__":
    sys.exit(main())
