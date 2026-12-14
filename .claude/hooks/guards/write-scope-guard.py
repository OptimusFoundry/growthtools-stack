#!/usr/bin/env python3
"""PreToolUse(Write|Edit) guard that confines an agent's writes. Pick the scope with `--scope`.

--scope card       Card builders write only inside their card. Looks up
                   .claude/state/agents/<agent_id> (written by builder-bash-guard when the builder
                   ran `scripts/card-start KEY`), then .claude/state/cards/KEY.json in the bound
                   worktree (else in ROOT). If neither card json exists, it allows the write. Paths
                   outside the repository are not the card's concern and are allowed. A call with
                   no agent_id (the main session) is allowed. Denies, deliberately: no card started
                   yet, or a path outside the card. A card allows:
                   - any file directly in one of its packages (`packages`, else `package`). This
                     covers new files and test files, such as the generated `mocks_test.go`.
                   - any file under a package's `testdata/`.
                   - the whole subtree of a package under `webapp/` (a feature folder).
                   - each path in `files` (`## Files`) and `extra_files` (`## Extra files`).
                   - a migration `V<N>__<name>.sql` when the card lists `V<M>__<name>.sql` in the
                     same directory: the builder takes the next free version if M is taken.
                   A Go subdirectory of a package is another package, so it is not allowed. A
                   `migrations` package allows only its listed migrations and their test files,
                   because each migration is a schema change the plan names.
--scope fragments  A planning worker (plan-scout, plan-researcher, plan-card-writer) writes only
                   under docs/plans/.fragments/ and docs/plans/.research/. A scout or a researcher
                   writes its research file there, and a card writer writes its ticket sections
                   into a plan fragment (scripts/plan-assemble joins them). Editing source, docs
                   or the assembled plan is out of role.
--scope meta-rewrite
                   meta-harness-rewriter writes only harness files under .claude/agents/,
                   .claude/skills/, templates/ and evals/, plus the temp directory (long
                   reports). It never writes the vendored specs in
                   .claude/skills/meta-harness-authoring/references/vendor/. This scope fails
                   closed (decision U-6): an error or an unreadable payload denies the write.
--scope paths      A worker writes only repo paths that match one of its `--allow GLOB` arguments
                   (fnmatch, matched against the path relative to the git root that holds the
                   target, so a write into a worktree is matched inside that worktree). Outside a
                   repo, only the temp directory is allowed. Used by the iOS scaffolders and test
                   writers, ios-mockups-screen-builder and frontend-theme-designer, each with the
                   folders its "Scope and boundaries" section names. Fails closed, like meta-rewrite.

Attached through each agent's frontmatter, not settings.json. The card and fragments scopes fail
open on any error; meta-rewrite and paths fail closed. A missing or unknown scope allows the write.
"""

from __future__ import annotations

import fnmatch
import json
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.realpath(__file__)))))
FRAGMENTS = os.path.join("docs", "plans", ".fragments")
RESEARCH = os.path.join("docs", "plans", ".research")
CARD_SCOPE_LIB = os.path.join(ROOT, "scripts", "lib", "card_scope.py")

# The card scope logic is shared with scripts/slice-commit. If the library is missing, the guard
# exits 2 and every write blocks: this guard fails closed (decision U-6).
sys.path.insert(0, os.path.dirname(CARD_SCOPE_LIB))
try:
    from card_scope import allowed, card_files, card_packages, card_path, state_dir
except ImportError as exc:
    print(f"harness library missing: {CARD_SCOPE_LIB} ({exc}); run scripts/harness/harness-sync",
          file=sys.stderr)
    sys.exit(2)


def deny(reason: str) -> int:
    json.dump({"hookSpecificOutput": {
        "hookEventName": "PreToolUse",
        "permissionDecision": "deny",
        "permissionDecisionReason": reason,
    }}, sys.stdout)
    return 0


def scope_arg(argv: list) -> str:
    for i, arg in enumerate(argv):
        if arg == "--scope" and i + 1 < len(argv):
            return argv[i + 1]
        if arg.startswith("--scope="):
            return arg.split("=", 1)[1]
    return ""


def rel_to_root(path: str, cwd: str, root: str = ROOT) -> str | None:
    full = os.path.realpath(os.path.join(cwd, os.path.expanduser(path)))
    if full == root or full.startswith(root + os.sep):
        return os.path.relpath(full, root)
    return None


def read_agent_binding(agent_id: str) -> tuple[str, str]:
    agent_file = os.path.join(state_dir(ROOT), "agents", re.sub(r"[^\w.-]", "_", str(agent_id)))
    try:
        with open(agent_file, encoding="utf-8") as fh:
            lines = [line.strip() for line in fh.read().splitlines() if line.strip()]
    except OSError:
        return "", ROOT
    if not lines:
        return "", ROOT
    key = lines[0]
    target_root = os.path.realpath(lines[1]) if len(lines) >= 2 else ROOT
    return key, target_root


def card_scope(payload: dict) -> int:
    try:
        agent_id = payload.get("agent_id")
        path = (payload.get("tool_input") or {}).get("file_path")
        if not agent_id or not isinstance(path, str) or not path:
            return 0
        cwd = payload.get("cwd") or os.getcwd()
        key, target_root = read_agent_binding(str(agent_id))
        rel = rel_to_root(path, cwd, target_root)
        if not key:
            if rel is None:
                return 0
            return deny("Blocked: no card is started for this builder. Run `scripts/card-start KEY` "
                        "with your card's key first, then write only the files it lists.")
        if rel is None:
            if target_root != ROOT:
                rel_main = rel_to_root(path, cwd, ROOT)
                if rel_main is not None:
                    return deny(
                        f"Blocked: `{path}` is under `{ROOT}`, but card {key} is bound to the "
                        f"worktree `{target_root}`. Write `{rel_main}` under `{target_root}` instead."
                    )
            return 0
        with open(card_path(key, target_root, ROOT), encoding="utf-8") as fh:
            card = json.load(fh)
        files = card_files(card)
        packages = card_packages(card)
    except Exception:
        return 0
    if allowed(os.path.normpath(rel), files, packages):
        return 0
    listed = ", ".join(sorted(files)) or "none"
    return deny(f"Blocked: `{rel}` is outside card {key}. Write only files in the card's packages "
                f"({', '.join(packages) or 'none'}) and its listed files ({listed}). "
                f"If the card needs another file, reply "
                f"`CARD GAP {key}: needs {rel}` and stop. If `scripts/card-start {key}` changed "
                "the card since, run it again.")


def repo_root(cwd: str) -> str | None:
    # `.git` is a file in a worktree, so test existence rather than isdir.
    cur = os.path.realpath(cwd)
    while True:
        if os.path.exists(os.path.join(cur, ".git")):
            return cur
        parent = os.path.dirname(cur)
        if parent == cur:
            return None
        cur = parent


def fragments_scope(payload: dict) -> int:
    try:
        path = (payload.get("tool_input") or {}).get("file_path", "")
        cwd = payload.get("cwd") or os.getcwd()
        root = repo_root(cwd)
        if not path or not root:
            return 0
        target = os.path.realpath(os.path.join(cwd, path))
        allowed = tuple(os.path.join(root, d) + os.sep for d in (FRAGMENTS, RESEARCH))
    except Exception:
        return 0
    if target.startswith(allowed):
        return 0
    return deny(
        f"Blocked: a planning worker may only write under {FRAGMENTS}/<slug>/ or {RESEARCH}/<slug>/. "
        "Write to the path that your brief names. Report anything else (a contract conflict, "
        "a missing ticket) in your reply instead of editing it."
    )


META_ALLOWED = (".claude/agents/", ".claude/skills/", "templates/", "evals/")
META_DENIED = (".claude/skills/meta-harness-authoring/references/vendor/",)


def meta_rewrite_scope(payload: dict) -> int:
    try:
        path = (payload.get("tool_input") or {}).get("file_path", "")
        cwd = payload.get("cwd") or os.getcwd()
        root = repo_root(cwd)
        if not isinstance(path, str) or not path or not root:
            return deny("Blocked: meta-harness-rewriter could not resolve the write target. "
                        "Report the file you meant to write instead of writing it.")
        target = os.path.realpath(os.path.join(cwd, os.path.expanduser(path)))
        root = os.path.realpath(root)
        if not target.startswith(root + os.sep):
            # Outside the repo, only the temp directory is allowed (for long reports).
            # On macOS /tmp is a link to /private/tmp and TMPDIR is another folder: allow both.
            temps = {os.path.realpath("/tmp") + os.sep}
            if os.environ.get("TMPDIR"):
                temps.add(os.path.realpath(os.environ["TMPDIR"]) + os.sep)
            if target.startswith(tuple(temps)):
                return 0
            return deny(f"Blocked: `{target}` is outside the repo and the temp directory. "
                        "Put the change you need in your report instead.")
        rel = os.path.relpath(target, root).replace(os.sep, "/")
    except Exception:
        return deny("Blocked: write-scope-guard failed on this write, and meta-rewrite fails closed. "
                    "Report the write instead of making it.")
    if rel.startswith(META_DENIED):
        return deny(f"Blocked: `{rel}` is an exact copy of an open standard. Leave it as it is.")
    if rel.startswith(META_ALLOWED):
        return 0
    return deny(f"Blocked: meta-harness-rewriter writes only under {', '.join(META_ALLOWED)} and the "
                f"temp directory, not `{rel}`. Put the change you need in your report instead.")


def allow_args(argv: list) -> list:
    out = []
    for i, arg in enumerate(argv):
        if arg == "--allow" and i + 1 < len(argv):
            out.append(argv[i + 1])
        elif arg.startswith("--allow="):
            out.append(arg.split("=", 1)[1])
    return out


def enclosing_root(target: str) -> str | None:
    """The git root (a folder holding `.git`, a file in a worktree) of the nearest existing parent."""
    cur = os.path.dirname(target)
    while cur and not os.path.isdir(cur):
        parent = os.path.dirname(cur)
        if parent == cur:
            return None
        cur = parent
    return repo_root(cur) if cur else None


def paths_scope(payload: dict) -> int:
    patterns = allow_args(sys.argv[1:])
    try:
        path = (payload.get("tool_input") or {}).get("file_path", "")
        cwd = payload.get("cwd") or os.getcwd()
        if not isinstance(path, str) or not path or not patterns:
            return deny("Blocked: write-scope-guard has no target path or no --allow pattern for this agent. "
                        "Report the write instead of making it.")
        target = os.path.realpath(os.path.join(cwd, os.path.expanduser(path)))
        root = enclosing_root(target)
        if root is None:
            tmp = os.path.realpath(os.environ.get("TMPDIR") or "/tmp")
            # realpath("/tmp") is /private/tmp on macOS, so compare against the resolved form.
            if target.startswith(tmp + os.sep) or target.startswith(os.path.realpath("/tmp") + os.sep):
                return 0
            return deny(f"Blocked: `{target}` is outside the repo and the temp directory. "
                        "Put the change you need in your report instead.")
        rel = os.path.relpath(target, os.path.realpath(root)).replace(os.sep, "/")
    except Exception:
        return deny("Blocked: write-scope-guard failed on this write, and the paths scope fails closed. "
                    "Report the write instead of making it.")
    if any(fnmatch.fnmatchcase(rel, pat) for pat in patterns):
        return 0
    return deny(f"Blocked: this agent writes only paths that match {', '.join(patterns)}, not `{rel}`. "
                "Report the change you need as a step for the agent that dispatched you.")


SCOPES = {"card": card_scope, "fragments": fragments_scope, "meta-rewrite": meta_rewrite_scope,
          "paths": paths_scope}
FAIL_CLOSED = ("meta-rewrite", "paths")


def main() -> int:
    try:
        scope = scope_arg(sys.argv[1:])
        handler = SCOPES.get(scope)
        if handler is None:
            return 0
        payload = json.load(sys.stdin)
    except Exception:
        if scope_arg(sys.argv[1:]) in FAIL_CLOSED:
            return deny("Blocked: write-scope-guard could not read the hook payload, and "
                        "this scope fails closed. Report the write instead of making it.")
        return 0
    return handler(payload)


if __name__ == "__main__":
    sys.exit(main())
