"""Pass stamps for scripts/check, read by the card-done-check hook.

Stdlib only. A stamp says: this package, with exactly these file contents and
exactly these --tests names, passed scripts/check. Any error here must make the caller run the
check, never skip it.

A stamp covers what scripts/check checks. Biome and Stylelint lint a webapp folder recursively,
and `go test ./pkg` reads pkg/testdata and embedded files but never pkg/sub, a package of its own.
So the hash walks the folder but skips any subdirectory that holds .go files, except testdata.
"""

from __future__ import annotations

import hashlib
import os
from typing import Optional

SKIP_DIRS = {"node_modules", "__pycache__", ".git"}
RED_MARK = "--red"  # in the test list of a stamp: `scripts/check --red` passed, not the green check
ANY_RED_MARK = "--any-red"  # with RED_MARK: `scripts/check --red --any-red` passed (edit-existing)


def red_tests(tests: list, any_red: bool = False, any_red_groups: list[list[str]] | None = None) -> list:
    """The test list that keys the stamp of a red check, so that it never counts as a green pass."""
    marks = [RED_MARK]
    if any_red_groups:
        marks += sorted(
            f"--any-red-tests={','.join(sorted(str(t) for t in g))}"
            for g in any_red_groups if g
        )
    elif any_red:
        marks.append(ANY_RED_MARK)
    return [str(t) for t in tests] + marks


def has_red_stamp(root: str, package: str, tests: list, any_red: bool = False,
                  any_red_groups: list[list[str]] | None = None) -> bool:
    """True when a red stamp exists. A strict --red stamp also satisfies any_red / any_red_groups."""
    if has_stamp(root, package, red_tests(tests)):
        return True
    if any_red_groups and has_stamp(root, package, red_tests(tests, any_red_groups=any_red_groups)):
        return True
    return bool(any_red) and not any_red_groups and has_stamp(root, package, red_tests(tests, any_red=True))


def state_dir(root: str) -> str:
    return os.environ.get("HARNESS_STATE_DIR") or os.path.join(root, ".claude", "state")


def stray(name: str) -> bool:
    """Editor and OS litter (.DS_Store, vim swap, emacs backup) that no check reads."""
    return name.startswith(".") or name.endswith(("~", ".swp", ".swo")) or (name.startswith("#") and name.endswith("#"))


def subpackage(path: str) -> bool:
    try:
        return any(n.endswith(".go") and os.path.isfile(os.path.join(path, n)) for n in os.listdir(path))
    except OSError:
        return False


def stamp_file(root: str, package: str, tests: list) -> str:
    where = os.path.join(root, package)
    if not os.path.isfile(where) and not os.path.isdir(where):
        raise OSError("not a file or directory: " + package)
    digest = hashlib.sha256()
    digest.update(package.encode() + b"\0" + ",".join(sorted(tests)).encode() + b"\0")
    if os.path.isfile(where):
        digest.update(os.path.basename(where).encode() + b"\0")
        with open(where, "rb") as fh:
            digest.update(hashlib.sha256(fh.read()).digest())
        return os.path.join(state_dir(root), "checks", digest.hexdigest() + ".stamp")
    for base, dirs, names in os.walk(where):
        dirs[:] = sorted(d for d in dirs if d not in SKIP_DIRS and not d.startswith(".")
                         and (d == "testdata" or not subpackage(os.path.join(base, d))))
        for name in sorted(names):
            if stray(name):
                continue
            path = os.path.join(base, name)
            digest.update(os.path.relpath(path, where).encode() + b"\0")
            with open(path, "rb") as fh:
                digest.update(hashlib.sha256(fh.read()).digest())
    return os.path.join(state_dir(root), "checks", digest.hexdigest() + ".stamp")


def try_stamp_file(root: str, package: str, tests: list) -> tuple[Optional[str], Optional[str]]:
    """(path, None), or (None, error text). Hash before the checks run, so an edit made while
    they run yields a stamp that no longer matches the files."""
    try:
        return stamp_file(root, package, tests), None
    except Exception as exc:
        return None, str(exc)


def write_stamp_at(path: str, package: str) -> None:
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8") as fh:
        fh.write(package + "\n")


def write_stamp(root: str, package: str, tests: list) -> None:
    write_stamp_at(stamp_file(root, package, tests), package)


def has_stamp(root: str, package: str, tests: list) -> bool:
    """False on any doubt, including an unreadable state directory."""
    try:
        with open(stamp_file(root, package, tests), encoding="utf-8") as fh:
            return fh.read().strip() == package
    except Exception:
        return False


def try_write_stamp_at(path: str, package: str) -> Optional[str]:
    """Returns an error text instead of raising; a failed stamp only costs a later re-check."""
    try:
        write_stamp_at(path, package)
    except Exception as exc:
        return str(exc)
    return None


def try_write_stamp(root: str, package: str, tests: list) -> Optional[str]:
    try:
        write_stamp(root, package, tests)
    except Exception as exc:
        return str(exc)
    return None
