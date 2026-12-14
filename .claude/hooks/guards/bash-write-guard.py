#!/usr/bin/env python3
"""PreToolUse(Bash) guard: repository files are written with the Write and Edit tools, never the shell.

Wired twice. settings.json runs it for every session and agent: a 90-day census found 18,860
shell edits (python `s.replace` heredocs, `cat <<EOF >`, `sed -i`) beside 46,650 Edit/Write
calls, with `cat` heredocs failing 46% of the time and `sed -i` 18%. Each Bash-without-Write
agent (supervisors, critics, reviewers, auditors) also carries it in its own frontmatter
`hooks:` block, because frontmatter is what `scripts/harness/agents-frontmatter-check` enforces in CI.

Scope is deliberately narrow: shell *authoring* of files inside the repository — output
redirection, `tee`, in-place `sed`/`perl`, `patch`, and inline python/node/ruby scripts that
write files. Writes outside the repo (TMPDIR, the session scratchpad) are allowed, as are
formatters and build tools that happen to write (`gofmt -w`, `npm run build`) — those are gate
steps, not authoring. Script files (`python3 tool.py`) are not inspected. It is a guard against
a habit, not a sandbox.

Always on, beside the file-write rule: deny a command that sets or exports `SHIP_SKIP_STAMPS`.
That variable skips the pre-merge stamps in `scripts/ship`; only selftests set it, through the
subprocess environment, so they never pass through this hook. An urgent revert uses
`scripts/ship --revert-reason "<why>"` instead, which this hook allows.

Optional CLI flags (all off by default, enabled in specific agent frontmatters):
- `--block-raw-go-test`: deny direct `go test`, `go -C <dir> test` and `gotestsum` in favor of
  `scripts/gate` or `scripts/check`.
- `--require-search-cap`: deny `rg`/`grep`/`egrep`/`fgrep`/`find`/`git grep` without an output
  cap: a cap flag, or `head`/`tail`/`wc` anywhere later in the same pipeline.
- `--block-browser-tests`: deny Playwright (`playwright`, `npx playwright`, `npx @playwright/test`,
  `npm exec`/`pnpm exec`/`pnpm dlx playwright`) and the npm test scripts (`npm test`,
  `npm run test*`, `npm run e2e*`, `npm run playwright*`, with any flags before or after `run`),
  because the user runs browser specs by hand.
All three see through `{`, `do`, `then`, `!`, `time`, `VAR=val`, `env`, `command`, `nohup`, `xargs`
and `sh -c "..."`.

Fail open: an unparseable command or payload allows the call.
"""

from __future__ import annotations

import json
import os
import re
import shlex
import sys

OPERATORS = {"|", "||", "&", "&&", ";", ";;", "(", ")", "|&"}
PIPELINE_SEPS = {";", ";;", "&&", "||", "&", "(", ")"}
PIPE_OPS = {"|", "|&"}
WRITE_REDIRECTS = {">", ">>", ">|", "&>", "&>>"}
SAFE_TARGETS = {"/dev/null", "/dev/stdout", "/dev/stderr", "/dev/tty"}
ENV_ASSIGN = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*=")
SEARCH_PROGS = {"rg", "grep", "egrep", "fgrep"}
CAP_PROGS = {"head", "tail", "wc"}
SEARCH_SHORT_CAP_FLAGS = {"m", "c", "l", "q"}
SEARCH_SHORT_VALUE_FLAGS = {"e", "f", "g", "t", "T", "A", "B", "C", "d", "D"}
SEARCH_LONG_CAP_FLAGS = {
    "--max-count",
    "--count",
    "--files-with-matches",
    "--files-without-match",
    "--quiet",
}
SEARCH_LONG_VALUE_FLAGS = {
    "--regexp",
    "--file",
    "--glob",
    "--iglob",
    "--type",
    "--type-not",
    "--after-context",
    "--before-context",
    "--context",
    "--devices",
    "--directories",
}
HEREDOC = re.compile(r"<<-?\s*(['\"]?)([A-Za-z_][A-Za-z0-9_]*)\1")
INTERPRETER = re.compile(r"^(python[0-9.]*|node|ruby)$")
WRITE_CALL = re.compile(
    r"\.write_(?:text|bytes)\("
    r"|\bopen\([^)]*,\s*(?:mode\s*=\s*)?['\"](?:[wax]|r\+)[bt+]*['\"]"
    r"|\b(?:writeFileSync|appendFileSync|writeFile)\("
    r"|\bFile\.write\("
)
PATH_LITERAL = re.compile(r"['\"]([^'\"\s]+)['\"]")
LEADING_CD = re.compile(r"^\s*cd\s+(\"[^\"]+\"|'[^']+'|[^\s;&|]+)\s*(?:&&|;|\n)")
SCRATCH = re.compile(r"/tmp\b|TMPDIR|tempfile|scratchpad")

REASON = (
    "Blocked: `{what}` writes a file inside the repository through the shell. Use the Write tool "
    "to create or replace a file, or the Edit tool to change part of one (several Edit calls in "
    "one message are fine). If you have neither tool, you are not meant to change repo files: "
    "report the change upward so a supervisor can put it on a card for backend-builder or "
    "frontend-builder. Scratch output under $TMPDIR or the session scratchpad is allowed."
)
RAW_GO_TEST_REASON = (
    "Blocked: raw `go test` bypasses the gate and leaks raw test output. "
    "Run `scripts/gate --changed --integ` or `scripts/check <pkg>` instead."
)
BROWSER_TEST_REASON = (
    "Blocked: `{what}` runs the browser specs, and the user runs them by hand. "
    "Run `scripts/gate frontend` for the static gate, and report the specs to run as a manual step."
)
SEARCH_CAP_REASON = (
    "Blocked: `{prog}` has no output cap. "
    "Pipe `{prog}` through `| head -n 80`, `| tail -n 80`, or `| wc -l`. "
    "For grep or rg, you can also pass `-m`, `-c`, `-l`, or `-q`."
)


def strip_heredoc_bodies(command: str) -> str:
    lines = command.split("\n")
    out, pending = [], []
    for line in lines:
        if pending:
            if line.strip() == pending[0]:
                pending.pop(0)
            continue
        out.append(line)
        pending.extend(m.group(2) for m in HEREDOC.finditer(line))
    return "\n".join(out)


def tokenize(command: str) -> list[str]:
    # Non-POSIX keeps quotes on the token, so a quoted '>' stays an argument, not a redirect.
    # Unescaped newlines separate commands just as `;` does.
    text = re.sub(r"\\\n", " ", strip_heredoc_bodies(command)).replace("\n", " ; ")
    lexer = shlex.shlex(text, posix=False, punctuation_chars="|&;()<>")
    lexer.whitespace_split = True
    lexer.commenters = ""
    return list(lexer)


def repo_root(cwd: str) -> str | None:
    # `.git` is a file in a worktree, so test existence rather than isdir. A subprocess
    # `git rev-parse` cost about 30 ms on every Bash call.
    cur = os.path.realpath(cwd)
    while True:
        if os.path.exists(os.path.join(cur, ".git")):
            return cur
        parent = os.path.dirname(cur)
        if parent == cur:
            return None
        cur = parent


def unquote(token: str) -> str:
    if len(token) >= 2 and token[0] == token[-1] and token[0] in "'\"":
        return token[1:-1]
    return token


def inside(path: str, cwd: str, root: str) -> bool:
    path = unquote(path)
    if not path or "$" in path or path.startswith("&") or path in SAFE_TARGETS:
        return False
    full = os.path.realpath(os.path.join(cwd, os.path.expanduser(path)))
    return full == root or full.startswith(root + os.sep)


def segments(tokens: list[str]) -> list[list[str]]:
    segs, cur = [], []
    for tok in tokens:
        if tok in OPERATORS:
            if cur:
                segs.append(cur)
            cur = []
        else:
            cur.append(tok)
    if cur:
        segs.append(cur)
    return segs


def inline_scripts(command: str) -> list:
    """(interpreter, code) for each heredoc body or -c/-e argument fed to python/node/ruby."""
    scripts, lines, i = [], command.split("\n"), 0
    while i < len(lines):
        line = lines[i]
        markers = [m.group(2) for m in HEREDOC.finditer(line)]
        prog = next((os.path.basename(w) for w in re.split(r"[\s;&|()]+", line)
                     if INTERPRETER.match(os.path.basename(w))), None)
        i += 1
        for marker in markers:
            body = []
            while i < len(lines) and lines[i].strip() != marker:
                body.append(lines[i])
                i += 1
            i += 1
            if prog:
                scripts.append((prog, "\n".join(body)))
    try:
        words = shlex.split(strip_heredoc_bodies(command))
    except ValueError:
        words = []
    for j, word in enumerate(words[:-2]):
        prog = os.path.basename(word)
        if INTERPRETER.match(prog) and words[j + 1] in ("-c", "-e"):
            scripts.append((prog, words[j + 2]))
    return scripts


def script_writes_repo(command: str, code: str, cwd: str, root: str) -> bool:
    write_lines = [ln for ln in code.split("\n") if WRITE_CALL.search(ln)]
    if not write_lines:
        return False
    for ln in write_lines:
        for literal in PATH_LITERAL.findall(ln):
            looks_like_path = "/" in literal or re.search(r"\.\w{1,8}$", literal)
            if looks_like_path and inside(literal, cwd, root):
                return True
    # A write whose target is a variable: trust it only when the command names a scratch location.
    return not SCRATCH.search(command)


def find_violation(command: str, cwd: str, root: str) -> str | None:
    for prog, code in inline_scripts(command):
        if script_writes_repo(command, code, cwd, root):
            return f"{prog} inline script that writes a file"

    tokens = tokenize(command)
    for i, tok in enumerate(tokens[:-1]):
        if tok in WRITE_REDIRECTS and inside(tokens[i + 1], cwd, root):
            return f"{tok} {tokens[i + 1]}"

    for seg in segments(tokens):
        seg = [t for j, t in enumerate(seg)
               if t not in WRITE_REDIRECTS and (j == 0 or seg[j - 1] not in WRITE_REDIRECTS)]
        if not seg:
            continue
        prog = os.path.basename(unquote(seg[0]))
        args = seg[1:]
        files = [a for a in args if not a.startswith("-")]
        if prog == "tee":
            hit = next((f for f in files if inside(f, cwd, root)), None)
            if hit:
                return f"tee {hit}"
        elif prog in ("sed", "gsed", "perl"):
            in_place = any(
                a.startswith("-i") or a == "--in-place" or (prog == "perl" and re.fullmatch(r"-\w*i\w*", a))
                for a in args
            )
            existing = [f for f in files if os.path.exists(os.path.join(cwd, unquote(f)))]
            hit = next((f for f in existing if inside(f, cwd, root)), None)
            if in_place and hit:
                return f"{prog} -i {hit}"
        elif prog == "patch" and "--dry-run" not in args:
            return "patch"
    return None


KEYWORDS = {"{", "}", "do", "then", "else", "elif", "if", "while", "until", "!", "time", "done", "fi"}
PREFIXES = {"env", "command", "nohup", "exec", "nice", "timeout", "builtin", "xargs"}
# Prefix flags that take a value: `env -u X`, `nice -n 5`, `timeout -s KILL`, `xargs -n 1 -I {}`.
PREFIX_VALUE_FLAGS = {
    "env": {"-u", "-C", "-S"},
    "nice": {"-n"},
    "timeout": {"-s", "-k"},
    "xargs": {"-n", "-I", "-i", "-P", "-L", "-l", "-d", "-E", "-e", "-s", "-a"},
}
SHELLS = {"sh", "bash", "zsh", "dash"}
GO_TEST_RUNNERS = {"gotestsum"}
SKIP_STAMPS = re.compile(r"^SHIP_SKIP_STAMPS(?:=|$)")
EXPORTERS = {"export", "declare", "typeset", "local", "readonly"}
SKIP_STAMPS_REASON = (
    "Blocked: `SHIP_SKIP_STAMPS` skips the pre-merge verification stamps in `scripts/ship`. It is for "
    "selftests only, which set it through the subprocess environment. Run `scripts/ship <PR>` "
    "without it. If a stamp is missing, run the gate or review step that writes it. For an urgent "
    "PR of `git revert` commits only, run `scripts/ship --revert-reason \"<why>\" <PR>`."
)


def command_tokens(seg: list[str]) -> list[str]:
    """The program and its arguments, past redirects, keywords, `VAR=val` and wrappers such as
    `env`, `command`, `nohup`, `time`, `timeout N` and `xargs [flags]`."""
    cleaned = [t for j, t in enumerate(seg)
               if t not in WRITE_REDIRECTS and (j == 0 or seg[j - 1] not in WRITE_REDIRECTS)]
    i = 0
    while i < len(cleaned):
        word = unquote(cleaned[i])
        if word in KEYWORDS or ENV_ASSIGN.match(word):
            i += 1
            continue
        if word == "for":
            return []
        prog = os.path.basename(word)
        if prog not in PREFIXES:
            break
        i += 1
        value_flags = PREFIX_VALUE_FLAGS.get(prog, set())
        while i < len(cleaned):
            arg = unquote(cleaned[i])
            if arg.startswith("-") and len(arg) > 1:
                i += 2 if arg in value_flags else 1
            elif prog == "env" and ENV_ASSIGN.match(arg):
                i += 1
            elif prog == "timeout" and re.fullmatch(r"[0-9.]+[smhd]?", arg):
                i += 1
                break
            else:
                break
    return cleaned[i:]


def shell_script(cmd: list[str]) -> str | None:
    """The script string of `sh -c "..."` or `bash -lc "..."`, else None."""
    if not cmd or os.path.basename(unquote(cmd[0])) not in SHELLS:
        return None
    for j in range(1, len(cmd) - 1):
        if re.fullmatch(r"-[A-Za-z]*c[A-Za-z]*", unquote(cmd[j])):
            return unquote(cmd[j + 1])
    return None


def pipelines(tokens: list[str]) -> list[list[list[str]]]:
    result: list[list[list[str]]] = []
    pipe: list[list[str]] = []
    seg: list[str] = []
    for tok in tokens:
        if tok in PIPELINE_SEPS:
            if seg:
                pipe.append(seg)
                seg = []
            if pipe:
                result.append(pipe)
                pipe = []
        elif tok in PIPE_OPS:
            if seg:
                pipe.append(seg)
                seg = []
        else:
            seg.append(tok)
    if seg:
        pipe.append(seg)
    if pipe:
        result.append(pipe)
    return result


def is_go_test(cmd: list[str]) -> bool:
    prog = os.path.basename(unquote(cmd[0]))
    if prog in GO_TEST_RUNNERS:
        return True
    if prog != "go":
        return False
    args = [unquote(a) for a in cmd[1:]]
    i = 0
    while i < len(args) and args[i].startswith("-"):
        i += 2 if args[i] == "-C" else 1  # `go -C <dir> test`
    return i < len(args) and args[i] == "test"


def find_raw_go_test(tokens: list[str], depth: int = 0) -> str | None:
    if depth > 3:
        return None
    for seg in segments(tokens):
        cmd = command_tokens(seg)
        if not cmd:
            continue
        script = shell_script(cmd)
        if script is not None:
            try:
                if find_raw_go_test(tokenize(script), depth + 1):
                    return "go test"
            except ValueError:
                pass
            continue
        if is_go_test(cmd):
            return "go test"
    return None


NPM_VALUE_FLAGS = ("--prefix", "-C", "--workspace", "-w", "-F", "--filter", "--cwd")


def runs_playwright(args: list[str]) -> bool:
    """True if a package runner (npx, npm exec, pnpm dlx, ...) given args starts Playwright."""
    rest = [a for a in args if not a.startswith("-")]
    return bool(rest) and (rest[0].startswith("@playwright/")
                           or os.path.basename(rest[0]).startswith("playwright"))


def browser_test(cmd: list[str]) -> str | None:
    """The browser-test command that cmd runs: Playwright or an npm test script, else None."""
    prog = os.path.basename(unquote(cmd[0]))
    args = [unquote(a) for a in cmd[1:]]
    if prog == "playwright":
        return "playwright"
    if prog in ("npx", "pnpx", "bunx"):
        return "%s playwright" % prog if runs_playwright(args) else None
    if prog in ("npm", "pnpm", "yarn"):
        i = 0
        while i < len(args) and args[i].startswith("-"):
            i += 2 if args[i] in NPM_VALUE_FLAGS else 1
        if i >= len(args):
            return None
        verb = args[i]
        if verb in ("test", "t"):
            return "%s test" % prog
        if verb in ("exec", "x", "dlx"):
            return "%s %s playwright" % (prog, verb) if runs_playwright(args[i + 1:]) else None
        if verb in ("run", "run-script"):
            j = i + 1
            while j < len(args) and args[j].startswith("-"):
                j += 2 if args[j] in NPM_VALUE_FLAGS else 1
            if j < len(args) and args[j].startswith(("test", "e2e", "playwright")):
                return "%s run %s" % (prog, args[j])
            return None
        if prog != "npm" and verb.startswith(("test", "e2e", "playwright")):
            return "%s %s" % (prog, verb)
    return None


def find_browser_test(tokens: list[str], depth: int = 0) -> str | None:
    if depth > 3:
        return None
    for seg in segments(tokens):
        cmd = command_tokens(seg)
        if not cmd:
            continue
        script = shell_script(cmd)
        if script is not None:
            try:
                found = find_browser_test(tokenize(script), depth + 1)
            except ValueError:
                found = None
            if found:
                return found
            continue
        found = browser_test(cmd)
        if found:
            return found
    return None


def search_args(cmd: list[str]) -> tuple[str, list[str]] | None:
    """(program, arguments) when cmd is a search: rg, grep, egrep, fgrep, find or git grep."""
    prog = os.path.basename(unquote(cmd[0]))
    if prog in SEARCH_PROGS or prog == "find":
        return prog, cmd[1:]
    if prog == "git":
        args = [unquote(a) for a in cmd[1:]]
        i = 0
        while i < len(args) and args[i].startswith("-"):
            i += 2 if args[i] in ("-C", "-c") else 1
        if i < len(args) and args[i] == "grep":
            return "git grep", cmd[i + 2:]
    return None


def search_has_cap_flag(args: list[str]) -> bool:
    skip_next = False
    for raw in args:
        arg = unquote(raw)
        if skip_next:
            skip_next = False
            continue
        if arg == "--":
            break
        if arg.startswith("--"):
            flag = arg.split("=", 1)[0]
            if flag in SEARCH_LONG_CAP_FLAGS:
                return True
            if "=" not in arg and flag in SEARCH_LONG_VALUE_FLAGS:
                skip_next = True
        elif arg.startswith("-") and len(arg) > 1:
            for idx, ch in enumerate(arg[1:]):
                if ch in SEARCH_SHORT_CAP_FLAGS:
                    return True
                if ch in SEARCH_SHORT_VALUE_FLAGS:
                    if idx == len(arg) - 2:
                        skip_next = True
                    break
    return False


def find_uncapped_search(tokens: list[str], capped: bool = False, depth: int = 0) -> str | None:
    """The first search with no output cap. A cap anywhere downstream in its pipeline counts."""
    if depth > 3:
        return None
    for pipe in pipelines(tokens):
        cmds = [c for seg in pipe if (c := command_tokens(seg))]
        for k, cmd in enumerate(cmds):
            downstream = capped or any(os.path.basename(unquote(c[0])) in CAP_PROGS for c in cmds[k + 1:])
            script = shell_script(cmd)
            if script is not None:
                try:
                    found = find_uncapped_search(tokenize(script), downstream, depth + 1)
                except ValueError:
                    found = None
                if found:
                    return found
                continue
            search = search_args(cmd)
            if not search or downstream:
                continue
            prog, args = search
            if prog == "find" or not search_has_cap_flag(args):
                return prog
    return None


def sets_skip_stamps(tokens: list[str], depth: int = 0) -> bool:
    """True when the command assigns or exports SHIP_SKIP_STAMPS, also inside `sh -c "..."`."""
    if depth > 3:
        return False
    for seg in segments(tokens):
        words = [unquote(t) for j, t in enumerate(seg)
                 if t not in WRITE_REDIRECTS and (j == 0 or seg[j - 1] not in WRITE_REDIRECTS)]
        cmd = command_tokens(seg)
        # Assignments sit before the program: `SHIP_SKIP_STAMPS=1 x`, `env SHIP_SKIP_STAMPS=1 x`.
        if any(SKIP_STAMPS.match(w) and "=" in w for w in words[: len(words) - len(cmd)]):
            return True
        if cmd and unquote(cmd[0]) in EXPORTERS and any(SKIP_STAMPS.match(unquote(w)) for w in cmd[1:]):
            return True
        script = shell_script(cmd)
        if script is not None:
            try:
                if sets_skip_stamps(tokenize(script), depth + 1):
                    return True
            except ValueError:
                pass
    return False


def deny(reason: str) -> int:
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


def main() -> int:
    flags = set(sys.argv[1:])
    block_raw_go_test = "--block-raw-go-test" in flags
    require_search_cap = "--require-search-cap" in flags
    block_browser_tests = "--block-browser-tests" in flags
    try:
        payload = json.load(sys.stdin)
        command = (payload.get("tool_input") or {}).get("command", "")
        cwd = payload.get("cwd") or os.getcwd()
        if not isinstance(command, str) or not command.strip():
            return 0
        # Commands usually open with `cd <dir> &&`; relative targets resolve against that dir.
        lead = LEADING_CD.match(command)
        if lead:
            target = os.path.join(cwd, os.path.expanduser(unquote(lead.group(1))))
            if "$" not in target and os.path.isdir(target):
                cwd = target
        root = repo_root(cwd)
        if root:
            what = find_violation(command, os.path.realpath(cwd), root)
            if what:
                return deny(REASON.format(what=what))
        if "SHIP_SKIP_STAMPS" in command and sets_skip_stamps(tokenize(command)):
            return deny(SKIP_STAMPS_REASON)
        if block_raw_go_test or require_search_cap or block_browser_tests:
            tokens = tokenize(command)
            if block_browser_tests:
                what = find_browser_test(tokens)
                if what:
                    return deny(BROWSER_TEST_REASON.format(what=what))
            if block_raw_go_test and find_raw_go_test(tokens):
                return deny(RAW_GO_TEST_REASON)
            if require_search_cap:
                prog = find_uncapped_search(tokens)
                if prog:
                    return deny(SEARCH_CAP_REASON.format(prog=prog))
    except Exception:
        return 0
    return 0


if __name__ == "__main__":
    sys.exit(main())
