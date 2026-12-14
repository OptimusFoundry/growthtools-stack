"""Content-fingerprinted ship stamps shared by scripts/gate, scripts/review-stamp, and scripts/ship.

Stdlib only. Stamps record that a specific set of changed product files passed a gate or QA review.
Fingerprints hash the merge-base commit id, then `(path, git blob id)` for each existing file, and
mark deleted files explicitly. The working-tree side takes blob ids from `git hash-object` (clean
filters applied) and the commit side from the tree, so eol, autocrlf and LFS attributes give the
same id on both sides. So:
- committing right after running scripts/gate keeps the stamp valid,
- editing webapp/ leaves the go stamp valid,
- adding docs/ commits leaves go, frontend, and qa stamps valid,
- editing or deleting any file in scope immediately invalidates that scope's stamp, and
- merging the base branch into the branch, or rebasing onto a newer base, invalidates every stamp.
  The branch's files keep their blob ids, but the merge-base moves, and the base's new commits
  can break the build.

scripts/gate and scripts/review-stamp take the merge-base of HEAD and origin/main (or --base).
scripts/ship takes the merge-base of the PR head and the fetched origin/<PR base>. Both give the
same commit while nothing is merged into the branch, because moving the base forward does not
move the merge-base.

QA can also be recorded per commit range (`qarange` stamps), so main can review each slice in the
background as it commits. A range stamp names two commits, START..END. A branch is reviewed when
every first-parent commit from the merge-base to HEAD that changes a product path falls inside
some reviewed range. A commit that changes no product path needs no review. A merge of the base
branch into the branch is such a commit when the base changed a product path, so it needs its
own review.

Stamps fail closed: any missing, unreadable, corrupt, or mismatched stamp reads as None.
"""

from __future__ import annotations

import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
from datetime import datetime, timezone

_LIB_DIR = os.path.dirname(os.path.abspath(__file__))
if _LIB_DIR not in sys.path:
    sys.path.insert(0, _LIB_DIR)
import gitutil  # noqa: E402

REQUIRED_REVIEWERS = frozenset({"code-reviewer", "test-auditor"})
GO_PREFIXES = ("services/", "platform/", "contracts/", "database/")
GO_EXACT = ("go.work", "go.work.sum")
FRONTEND_PREFIXES = ("webapp/",)
IOS_PREFIXES = ("ios/",)
# Documents beside the app: no build or test reads them.
IOS_DOCS = ("ios/docs/", "ios/design-docs/")
PRODUCT_PREFIXES = ("services/", "platform/", "contracts/", "database/", "webapp/", "ios/")

_SCOPES = ("go", "frontend", "ios", "product")
# Without --base, the merge-base is taken against the first of these that exists.
DEFAULT_BASES = ("origin/main", "main")
_SAFE_TOKEN_RE = re.compile(r"^[A-Za-z0-9_.-]+$")
_GIT_TIMEOUT_S = 30


class StampError(Exception):
    """Raised when git refs, commits, or file contents cannot be resolved."""


def in_scope(path: str, scope: str) -> bool:
    """Return True when repo-relative path belongs to scope ('go', 'frontend', 'ios', or 'product')."""
    if path.startswith("./"):
        path = path[2:]
    if scope == "go":
        return path in GO_EXACT or path.startswith(GO_PREFIXES)
    if scope == "frontend":
        return path.startswith(FRONTEND_PREFIXES)
    if scope == "ios":
        return path.startswith(IOS_PREFIXES) and not path.startswith(IOS_DOCS) and not path.endswith(".md")
    if scope == "product":
        return path in GO_EXACT or path.startswith(PRODUCT_PREFIXES)
    raise ValueError(f"unknown scope: {scope!r}")


def stamp_dir(root: str) -> str:
    """Directory holding ship stamps: HARNESS_STATE_DIR/ship or <git-common-dir>/harness-state/ship."""
    env_dir = os.environ.get("HARNESS_STATE_DIR")
    if env_dir:
        return os.path.join(env_dir, "ship")
    lines = gitutil.git_lines(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
    if not lines:
        raise StampError(f"cannot resolve git common dir in {root!r}")
    return os.path.join(lines[0], "harness-state", "ship")


def _run_git_bytes(root: str, *args: str) -> bytes:
    try:
        proc = subprocess.run(["git", "-C", root, *args], capture_output=True, timeout=_GIT_TIMEOUT_S)
    except (OSError, subprocess.SubprocessError) as exc:
        raise StampError(f"git {' '.join(args[:2])} failed: {exc}") from exc
    if proc.returncode != 0:
        detail = proc.stderr.decode("utf-8", errors="replace").strip()
        raise StampError(f"git {' '.join(args[:2])} failed: {detail or f'exit {proc.returncode}'}")
    return proc.stdout


def _decode_path(raw: bytes) -> str:
    """Decode a git path; bytes that are not UTF-8 round-trip through surrogateescape."""
    return raw.decode("utf-8", "surrogateescape")


def _encode_path(path: str) -> bytes:
    return path.encode("utf-8", "surrogateescape")


def _split_nul(raw: bytes) -> list[str]:
    if not raw:
        return []
    trimmed = raw[:-1] if raw.endswith(b"\0") else raw
    if not trimmed:
        return []
    return [_decode_path(tok) for tok in trimmed.split(b"\0")]


def _resolve_merge_base(root: str, target: str, base: str | None, allow_target_fallback: bool) -> str:
    if base is not None:
        lines = gitutil.git_lines(root, "merge-base", target, base)
        if lines:
            return lines[0]
        raise StampError(
            f"cannot resolve merge-base between {target} and {base}; run `git fetch` and retry"
        )
    for candidate in DEFAULT_BASES:
        lines = gitutil.git_lines(root, "merge-base", target, candidate)
        if lines:
            return lines[0]
    if allow_target_fallback:
        lines = gitutil.git_lines(root, "rev-parse", "--verify", f"{target}^{{commit}}")
        if lines:
            return lines[0]
    raise StampError(
        f"cannot resolve merge-base for {target} against origin/main or main; run `git fetch` and retry"
    )


def _compute_scope_fingerprints(entries: dict[str, tuple[str, str] | None], merge_base: str) -> dict[str, str | None]:
    """entries maps path -> (kind, blob id) or None for a deletion. kind is F (file) or L (symlink).

    Each digest starts with the merge-base commit id. After a merge of the base branch the branch's
    files keep their blob ids, so without it a stamp would survive the merge."""
    result: dict[str, str | None] = {}
    for scope in _SCOPES:
        paths = sorted((p for p in entries if in_scope(p, scope)), key=_encode_path)
        if not paths:
            result[scope] = None
            continue
        digest = hashlib.sha256()
        digest.update(b"B\0" + merge_base.encode("ascii") + b"\0")
        for path in paths:
            path_bytes = _encode_path(path)
            entry = entries[path]
            if entry is None:
                digest.update(b"D\0" + path_bytes + b"\0")
            else:
                kind, blob = entry
                digest.update(kind.encode("ascii") + b"\0" + path_bytes + b"\0" + blob.encode("ascii") + b"\0")
        result[scope] = digest.hexdigest()
    return result


def changed_paths(root: str, base: str | None = None) -> list[str]:
    """Paths changed since the merge-base with base (committed, staged, unstaged, untracked)."""
    return _changed_since(root, _resolve_merge_base(root, "HEAD", base, allow_target_fallback=True))


def _changed_since(root: str, merge_base: str) -> list[str]:
    diff_paths = _split_nul(_run_git_bytes(root, "diff", "--no-renames", "--name-only", "-z", merge_base))
    untracked_paths = _split_nul(_run_git_bytes(root, "ls-files", "--others", "--exclude-standard", "-z"))
    return sorted(set(diff_paths) | set(untracked_paths))


def _hash_files(root: str, paths: list[str]) -> dict[str, str]:
    """Blob ids git would store for these working-tree files, after clean filters (eol, LFS)."""
    out: dict[str, str] = {}
    # --stdin-paths reads one name per line and unquotes a line that starts with a double quote.
    batch = [p for p in paths if "\n" not in p and not p.startswith('"')]
    if batch:
        stdin = b"".join(_encode_path(p) + b"\n" for p in batch)
        try:
            proc = subprocess.run(
                ["git", "-C", root, "hash-object", "--stdin-paths"],
                input=stdin, capture_output=True, timeout=_GIT_TIMEOUT_S,
            )
        except (OSError, subprocess.SubprocessError) as exc:
            raise StampError(f"git hash-object failed: {exc}") from exc
        if proc.returncode != 0:
            detail = proc.stderr.decode("utf-8", errors="replace").strip()
            raise StampError(f"git hash-object failed: {detail or f'exit {proc.returncode}'}")
        ids = proc.stdout.decode("ascii").split()
        if len(ids) != len(batch):
            raise StampError("unexpected output from git hash-object --stdin-paths")
        out.update(zip(batch, ids))
    for path in paths:
        if path not in out:
            # A newline in the name cannot go through --stdin-paths.
            raw = _run_git_bytes(root, "hash-object", f"--path={path}", "--", path)
            out[path] = raw.decode("ascii").strip()
    return out


def _hash_symlink(root: str, path: str) -> str:
    """Blob id of a symlink: its target text, unfiltered, exactly as git stores it."""
    try:
        target = os.readlink(os.path.join(root, path))
    except OSError as exc:
        raise StampError(f"cannot read symlink {path}: {exc}") from exc
    try:
        proc = subprocess.run(
            ["git", "-C", root, "hash-object", "--stdin"],
            input=os.fsencode(target), capture_output=True, timeout=_GIT_TIMEOUT_S,
        )
    except (OSError, subprocess.SubprocessError) as exc:
        raise StampError(f"git hash-object failed: {exc}") from exc
    if proc.returncode != 0:
        raise StampError(f"git hash-object failed for symlink {path}")
    return proc.stdout.decode("ascii").strip()


def dirty_paths(root: str) -> list[str]:
    """Paths `git status --porcelain` lists: staged, unstaged and untracked (both sides of a rename)."""
    tokens = _split_nul(_run_git_bytes(root, "status", "--porcelain=v1", "-z", "--untracked-files=all"))
    paths: list[str] = []
    idx = 0
    while idx < len(tokens):
        entry = tokens[idx]
        idx += 1
        if len(entry) < 4:
            raise StampError("unexpected output from git status --porcelain")
        paths.append(entry[3:])
        if entry[0] in "RC" and idx < len(tokens):
            paths.append(tokens[idx])
            idx += 1
    return paths


def fingerprints_working_tree(root: str, base: str | None = None) -> dict[str, str | None]:
    """Compute scope fingerprints for committed + staged + unstaged + untracked working-tree files.

    Each file counts by the blob id `git hash-object` gives it, so clean filters (eol, autocrlf,
    LFS) apply exactly as they do when the file is committed."""
    merge_base, entries = _working_tree_entries(root, base)
    return _compute_scope_fingerprints(entries, merge_base)


def _working_tree_entries(root: str, base: str | None = None) -> tuple[str, dict[str, tuple[str, str] | None]]:
    merge_base = _resolve_merge_base(root, "HEAD", base, allow_target_fallback=True)
    entries: dict[str, tuple[str, str] | None] = {}
    files: list[str] = []
    for path in _changed_since(root, merge_base):
        if not any(in_scope(path, scope) for scope in _SCOPES):
            continue
        full = os.path.join(root, path)
        if os.path.islink(full):
            entries[path] = ("L", _hash_symlink(root, path))
        elif os.path.isfile(full):
            files.append(path)
        else:
            entries[path] = None
    for path, blob in _hash_files(root, files).items():
        entries[path] = ("F", blob)
    return merge_base, entries


def working_tree_go_state(root: str, base: str | None = None) -> tuple[str, dict[str, list[str] | None]]:
    """(merge_base, {path: [kind, blob] | None}) for changed files in the 'go' scope."""
    merge_base, entries = _working_tree_entries(root, base)
    go_entries: dict[str, list[str] | None] = {
        path: (None if val is None else [val[0], val[1]])
        for path, val in entries.items()
        if in_scope(path, "go")
    }
    return merge_base, go_entries


GO_GREEN_KIND = "gogreen"


def write_go_green_state(root: str, merge_base: str, entries: dict[str, list[str] | None]) -> str:
    """Record the Go-scope file-blob snapshot at the last green gate --integ/--full run."""
    return write_stamp(root, GO_GREEN_KIND, merge_base, {"merge_base": merge_base, "entries": entries})


def read_go_green_state(root: str, merge_base: str) -> dict[str, list[str] | None] | None:
    """Read the last green Go-scope file-blob snapshot for merge_base, or None."""
    data = read_stamp(root, GO_GREEN_KIND, merge_base)
    if data is None:
        return None
    entries = data["meta"].get("entries")
    if data["meta"].get("merge_base") != merge_base or not isinstance(entries, dict):
        return None
    return entries


def delta_since_go_green(root: str, base: str | None = None) -> tuple[str, list[str]] | None:
    """(merge_base, changed Go-scope paths since last green go gate stamp), or None if no prior green stamp."""
    merge_base, current = working_tree_go_state(root, base)
    prev = read_go_green_state(root, merge_base)
    if prev is None:
        return None
    delta = sorted(p for p in set(prev) | set(current) if prev.get(p) != current.get(p))
    return merge_base, delta


def fingerprints_commit(root: str, commit: str, base: str | None = None) -> dict[str, str | None]:
    """Compute scope fingerprints for commit relative to merge-base; raises StampError if missing locally."""
    resolved = gitutil.git_lines(root, "rev-parse", "--verify", "--quiet", f"{commit}^{{commit}}")
    if not resolved:
        raise StampError(f"commit {commit} not found locally; run `git fetch` and retry")
    commit_sha = resolved[0]

    merge_base = _resolve_merge_base(root, commit_sha, base, allow_target_fallback=False)
    # --raw lists `:<old mode> <new mode> <old id> <new id> <status>` then the path: the tree's own
    # blob ids, which is what the working-tree side reproduces with hash-object.
    tokens = _split_nul(
        _run_git_bytes(root, "diff", "--no-renames", "--raw", "--no-abbrev", "-z", merge_base, commit_sha)
    )
    if len(tokens) % 2 != 0:
        raise StampError("unexpected output from git diff --raw")

    entries: dict[str, tuple[str, str] | None] = {}
    for idx in range(0, len(tokens), 2):
        meta = tokens[idx].lstrip(":").split()
        path = tokens[idx + 1]
        if len(meta) != 5:
            raise StampError("unexpected output from git diff --raw")
        _old_mode, new_mode, _old_id, new_id, status = meta
        if not any(in_scope(path, scope) for scope in _SCOPES):
            continue
        if status == "D":
            entries[path] = None
        else:
            entries[path] = ("L" if new_mode == "120000" else "F", new_id)
    return _compute_scope_fingerprints(entries, merge_base)


def _valid_token(value: str) -> bool:
    return (
        isinstance(value, str)
        and bool(_SAFE_TOKEN_RE.match(value))
        and value not in (".", "..")
        and ".." not in value
    )


def write_stamp(root: str, kind: str, fingerprint: str, meta: dict) -> str:
    """Atomically write a stamp JSON file and return its path."""
    if not _valid_token(kind):
        raise ValueError(f"invalid stamp kind: {kind!r}")
    if not _valid_token(fingerprint):
        raise ValueError(f"invalid stamp fingerprint: {fingerprint!r}")
    if not isinstance(meta, dict):
        raise ValueError("stamp meta must be a dict")

    dest_dir = stamp_dir(root)
    os.makedirs(dest_dir, exist_ok=True)
    dest = os.path.join(dest_dir, f"{kind}-{fingerprint}.json")
    payload = {
        "kind": kind,
        "fingerprint": fingerprint,
        "created_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "meta": dict(meta),
    }

    tmp_path: str | None = None
    try:
        with tempfile.NamedTemporaryFile(
            mode="w",
            encoding="utf-8",
            dir=dest_dir,
            prefix=f".{kind}-{fingerprint}.",
            suffix=".tmp",
            delete=False,
        ) as fh:
            tmp_path = fh.name
            json.dump(payload, fh, indent=2, sort_keys=True)
            fh.write("\n")
        os.replace(tmp_path, dest)
        tmp_path = None
    finally:
        if tmp_path is not None:
            try:
                os.unlink(tmp_path)
            except OSError:
                pass
    return dest


def read_stamp(root: str, kind: str, fingerprint: str) -> dict | None:
    """Read and validate a stamp JSON file; return None on any missing, corrupt, or mismatched stamp."""
    if not _valid_token(kind) or not _valid_token(fingerprint):
        return None
    try:
        path = os.path.join(stamp_dir(root), f"{kind}-{fingerprint}.json")
        with open(path, encoding="utf-8") as fh:
            data = json.load(fh)
    except (StampError, OSError, ValueError, TypeError):
        return None
    if not isinstance(data, dict):
        return None
    if data.get("kind") != kind or data.get("fingerprint") != fingerprint:
        return None
    if not isinstance(data.get("meta"), dict):
        return None
    return data


RANGE_KIND = "qarange"
_SHA_RE = re.compile(r"^[0-9a-f]{40}([0-9a-f]{24})?$")


def resolve_commit(root: str, ref: str) -> str:
    lines = gitutil.git_lines(root, "rev-parse", "--verify", "--quiet", f"{ref}^{{commit}}")
    if not lines:
        raise StampError(f"commit {ref} not found locally; run `git fetch` and retry")
    return lines[0]


def write_range_stamp(root: str, start: str, end: str, meta: dict) -> str:
    """Record that START..END was reviewed. START must be an ancestor of END."""
    start_sha, end_sha = resolve_commit(root, start), resolve_commit(root, end)
    if start_sha == end_sha:
        raise StampError(f"empty range {start}..{end}")
    code = subprocess.run(["git", "-C", root, "merge-base", "--is-ancestor", start_sha, end_sha],
                          capture_output=True, timeout=_GIT_TIMEOUT_S).returncode
    if code != 0:
        raise StampError(f"{start} is not an ancestor of {end}")
    return write_stamp(root, RANGE_KIND, f"{start_sha}-{end_sha}",
                       dict(meta, start=start_sha, end=end_sha))


def reviewed_ranges(root: str) -> list[tuple[str, str]]:
    """(start, end) of every valid range stamp with both required reviewers and an APPROVE verdict."""
    try:
        names = os.listdir(stamp_dir(root))
    except OSError:
        return []
    out = []
    for name in names:
        if not (name.startswith(RANGE_KIND + "-") and name.endswith(".json")):
            continue
        fingerprint = name[len(RANGE_KIND) + 1:-5]
        data = read_stamp(root, RANGE_KIND, fingerprint)
        if data is None:
            continue
        meta = data["meta"]
        reviewers = meta.get("reviewers")
        start, end = meta.get("start"), meta.get("end")
        if (isinstance(reviewers, list) and REQUIRED_REVIEWERS.issubset(set(map(str, reviewers)))
                and meta.get("verdict") in (None, "APPROVE")
                and isinstance(start, str) and isinstance(end, str)
                and _SHA_RE.match(start) and _SHA_RE.match(end)
                and fingerprint == f"{start}-{end}"):
            out.append((start, end))
    return out


def _touches_product(root: str, commit: str) -> bool:
    raw = _run_git_bytes(root, "diff-tree", "--no-commit-id", "--name-only", "-r", "-z",
                         "--first-parent", "-m", "--root", commit)
    return any(in_scope(p, "product") for p in _split_nul(raw))


def uncovered_commits(root: str, head: str = "HEAD", base: str | None = None) -> tuple[str, list[str]]:
    """(merge-base, first-parent commits after it that change product paths and no range covers)."""
    head_sha = resolve_commit(root, head)
    merge_base = _resolve_merge_base(root, head_sha, base, allow_target_fallback=False)
    chain = gitutil.git_lines(root, "rev-list", "--first-parent", "--reverse", f"{merge_base}..{head_sha}")
    if chain is None:
        raise StampError(f"cannot list the commits in {merge_base}..{head_sha}")
    index = {sha: i for i, sha in enumerate([merge_base] + chain)}
    if chain:
        # After a merge of the base branch the merge-base moves past the first commit's parent. A
        # range that starts at that parent still covers the first commit.
        parent = gitutil.git_lines(root, "rev-parse", "--verify", "--quiet", f"{chain[0]}^")
        if parent:
            index.setdefault(parent[0], 0)
    covered: set[int] = set()
    for start, end in reviewed_ranges(root):
        if start in index and end in index and index[start] < index[end]:
            covered.update(range(index[start] + 1, index[end] + 1))
    missing = [sha for i, sha in enumerate(chain, start=1)
               if i not in covered and _touches_product(root, sha)]
    return merge_base, missing
