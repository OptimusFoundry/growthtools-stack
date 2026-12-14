"""Changed-file discovery shared by scripts/check and scripts/gate. Stdlib only."""

from __future__ import annotations

import subprocess


def git_lines(root: str, *args: str) -> list[str] | None:
    """Non-empty stdout lines of `git ARGS` in root; None when git fails or is missing."""
    try:
        p = subprocess.run(["git", *args], cwd=root, capture_output=True, text=True, timeout=30)
    except (OSError, subprocess.SubprocessError):
        return None
    if p.returncode != 0:
        return None
    return [l for l in p.stdout.splitlines() if l.strip()]


def changed_files(root: str, include_deleted: bool = True, last_commit_if_none: bool = False,
                  base: str | None = None) -> list[str] | None:
    """Files changed on this branch: committed since `merge-base HEAD <base|origin/main>`, staged,
    unstaged and untracked. Without origin/main the base is HEAD, so only the working tree counts.

    last_commit_if_none falls back to HEAD~1..HEAD when nothing differs, as on main after a
    merge. None means git could not answer; the caller must not read that as "nothing changed".
    """
    ref = base or "origin/main"
    merge_base = (git_lines(root, "merge-base", "HEAD", ref) or ["HEAD"])[0]
    diff = ["diff", "--name-only"] + ([] if include_deleted else ["--diff-filter=d"]) + [merge_base]
    committed = git_lines(root, *diff)
    untracked = git_lines(root, "ls-files", "--others", "--exclude-standard")
    if committed is None or untracked is None:
        return None
    files = sorted(set(committed) | set(untracked))
    if not files and last_commit_if_none:
        files = git_lines(root, "diff", "--name-only", "HEAD~1..HEAD") or []
    return files
