"""Card scope: which repo files a card lets its builder change. A builder is the agent that builds
one card, and a card is one ticket of a plan.

A card json (`.claude/state/cards/<KEY>.json`, written by `scripts/card-start`) lists the card's
`files`, `extra_files` and `packages` (older cards: one `package`). A path is in the card's scope
in these cases:
- The card lists the path in `files` or `extra_files`.
- The path is directly in a card package. A `migrations` package allows only its `*_test.go`
  files this way, because each migration is a schema change the plan names.
- The path is under the `testdata/` folder of a card package.
- The path is under a card package in `webapp/` (a feature folder subtree).
- The path is a snapshot image of a listed Swift test file: `<dir>/__Snapshots__/<file name>/`.
- The path is a listed migration `V<N>__<name>.sql` with another version number, in the same
  directory.
A Go subdirectory of a package is another package, so it is not in scope.

`write-scope-guard.py --scope card` checks each write of a builder against this scope.
`scripts/slice-commit` checks each commit against the cards of its `Ticket:` trailers.
`check_argv` gives the `scripts/check` command of a card, for `card-done-check.py` and
`scripts/card-verify`.
The module uses only the Python standard library.
"""

from __future__ import annotations

import json
import os
import re
import subprocess

MIGRATION = re.compile(r"^V\d+__(.+\.sql)$")
TICKET = re.compile(r"^Ticket:\s*(\S+)\s*$")


def state_dir(root: str) -> str:
    return os.environ.get("HARNESS_STATE_DIR") or os.path.join(root, ".claude", "state")


def card_path(key: str, target_root: str, root: str) -> str:
    """The card json in the bound worktree's state, else in root's state (card-start run from root)."""
    path = os.path.join(state_dir(target_root), "cards", f"{key}.json")
    if not os.path.exists(path) and target_root != root:
        fallback = os.path.join(state_dir(root), "cards", f"{key}.json")
        if os.path.exists(fallback):
            return fallback
    return path


def card_packages(card: dict) -> list:
    """The card's package dirs: `packages` from card-start, else the single `package` of older cards."""
    packages = [str(p) for p in card.get("packages") or [] if p]
    if not packages and card.get("package"):
        packages = [str(card["package"])]
    return [os.path.normpath(p.strip("/")) for p in packages]


def check_targets(card: dict) -> list[str]:
    """The package dirs, `webapp/e2e/` files and `ios/` Swift files that `scripts/check` checks for the card."""
    targets: list[str] = []
    for p in card_packages(card):
        if p not in targets:
            targets.append(p)
    for f in card.get("files") or []:
        if not f:
            continue
        norm = os.path.normpath(str(f).strip("/"))
        if norm.startswith("webapp/e2e/") and norm not in targets:
            targets.append(norm)
        if norm.startswith("ios/") and norm.endswith(".swift") and norm not in targets:
            targets.append(norm)
    return targets


def lane_card_dict(key: str, state: dict, lane_id: str, red: bool) -> dict:
    """Build the lane card JSON shared by `scripts/lanes` and `scripts/card-start`."""
    lane = state["lanes"][lane_id]
    cards = state.get("cards") or {}
    any_red_groups: list[list[str]] = []
    if red:
        for k in lane["cards"]:
            c = cards.get(k) or {}
            if c.get("shape") == "edit-existing":
                g = [str(t) for t in c.get("tests") or [] if str(t).strip()]
                if g:
                    any_red_groups.append(g)
    return {
        "key": key,
        "packages": list(lane.get("packages") or []),
        "package": lane["packages"][0] if lane.get("packages") else "",
        "files": list(lane.get("files") or []),
        "extra_files": [],
        "tests": list(lane.get("tests") or []),
        "shape": "lane",
        "cards": list(lane.get("cards") or []),
        "red": bool(red),
        "any_red": bool(any_red_groups),
        "any_red_groups": any_red_groups,
    }


def check_argv(card: dict, check_cmd: str) -> list[str]:
    """The `scripts/check` argv for the card: `--red` when `red` is set, `--tests a,b` when the
    card lists tests, then each check target (card packages plus `webapp/e2e/` files). The
    builder's stop hook and `scripts/card-verify` both run it."""
    argv = [check_cmd]
    tests = [str(t) for t in card.get("tests") or []]
    if card.get("red"):
        # A lane in its red stage (scripts/lanes): the card's tests must run and fail.
        argv.append("--red")
        groups = [g for g in (card.get("any_red_groups") or []) if g]
        if groups:
            for g in groups:
                argv += ["--any-red-tests", ",".join(str(t) for t in g)]
        elif card.get("any_red"):
            argv.append("--any-red")
    if tests:
        argv += ["--tests", ",".join(tests)]
    return argv + check_targets(card)


def migration_twin(rel: str, files: set) -> bool:
    """True when `rel` is a listed migration with only its version number changed, in the same dir."""
    m = MIGRATION.match(os.path.basename(rel))
    if not m:
        return False
    head = os.path.dirname(rel)
    for f in files:
        other = MIGRATION.match(os.path.basename(f))
        if other and other.group(1) == m.group(1) and os.path.dirname(f) == head:
            return True
    return False


def card_files(card: dict) -> set:
    """The card's listed `files` and `extra_files`, normalized."""
    return {os.path.normpath(f) for f in list(card.get("files") or []) + list(card.get("extra_files") or [])}


def snapshot_dir(test_file: str) -> str:
    """Where swift-snapshot-testing keeps the images of a Swift test file."""
    return os.path.join(os.path.dirname(test_file), "__Snapshots__", os.path.splitext(os.path.basename(test_file))[0])


def allowed(rel: str, files: set, packages: list) -> bool:
    """`rel` (normalized, repo-relative) is in a card package, is a listed or extra file, or is a
    renumbered listed migration. The write guard and `scripts/slice-commit` both check with it."""
    if rel in files or migration_twin(rel, files):
        return True
    if "__Snapshots__" in rel.split(os.sep) and any(
            f.endswith(".swift") and rel.startswith(snapshot_dir(f) + os.sep) for f in files):
        return True
    for pkg in packages:
        parent = os.path.dirname(rel) or "."
        if os.path.basename(pkg) == "migrations":
            # A migration is a schema commitment: only the listed ones (and their renumbered twins).
            if parent == pkg and rel.endswith("_test.go"):
                return True
            continue
        if parent == pkg:
            return True
        if rel.startswith(os.path.normpath(os.path.join(pkg, "testdata")) + os.sep):
            return True
        if pkg.startswith("webapp" + os.sep) and rel.startswith(pkg + os.sep):
            return True
    return False


def worktrees(root: str) -> list[str]:
    """The path of each `git worktree list` entry of the repository at root, main checkout first."""
    proc = subprocess.run(["git", "-C", root, "worktree", "list", "--porcelain"],
                          capture_output=True, text=True)
    if proc.returncode != 0:
        return []
    return [line[len("worktree "):] for line in proc.stdout.splitlines() if line.startswith("worktree ")]


def load_card(key: str, root: str) -> dict | None:
    """The card json of key from root's state, else from the state of each worktree of the
    repository. None when no card json exists. A card json that is not a valid JSON object raises
    ValueError."""
    for base in [root] + worktrees(root):
        path = card_path(key, base, base)
        if os.path.exists(path):
            with open(path, encoding="utf-8") as fh:
                card = json.load(fh)
            if not isinstance(card, dict):
                raise ValueError(f"{path} holds a JSON {type(card).__name__}, not an object")
            return card
    return None


def ticket_keys(messages: list[str]) -> list[str]:
    """The ticket key of each `Ticket: <KEY>` line in the message paragraphs, in order, without
    duplicates."""
    keys = []
    for message in messages:
        for line in message.splitlines():
            m = TICKET.match(line)
            if m and m.group(1) not in keys:
                keys.append(m.group(1))
    return keys


def outside(paths: list[str], cards: list[dict]) -> list[str]:
    """Each repo-relative path that no card allows, in the given order."""
    scopes = [(card_files(card), card_packages(card)) for card in cards]
    return [p for p in paths
            if not any(allowed(os.path.normpath(p), files, packages) for files, packages in scopes)]
