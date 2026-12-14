"""Builder waves for a slice: which cards can run at once.

A card runs once every card it depends on has run. Two cards in one wave never share a Package or
a `## Files` path, because builders share the worktree: they would break each other's build or
overwrite one file. A wave holds at most MAX_WAVE cards. Cards that share a Package or a file but
do not depend on each other need no Depends-on link: schedule() puts them in different waves.

Used by scripts/waves (the supervisor's wave plan) and scripts/plan-lint (the serial-chain warning).
"""

from __future__ import annotations

MAX_WAVE = 6


def schedule(cards: dict, deps: dict, max_wave: int = MAX_WAVE, files: dict | None = None) -> tuple[list, list]:
    """(waves, stuck). cards maps KEY -> Package list, in plan order. deps maps KEY -> keys it
    depends on; a dependency outside `cards` (done, or another slice) is treated as met. files
    maps KEY -> normalized `## Files` paths; two cards that list one path never share a wave.
    stuck lists the cards a dependency cycle keeps from running."""
    files = files or {}
    left = list(cards)
    done: set = set()
    waves = []
    while left:
        ready = [k for k in left if all(d in done or d not in cards for d in deps.get(k, ()))]
        if not ready:
            return waves, left
        wave, used = [], set()
        for key in ready:
            claims = {("package", p) for p in cards[key]} | {("file", f) for f in files.get(key, ())}
            if len(wave) < max_wave and not claims & used:
                wave.append(key)
                used |= claims
        waves.append(wave)
        done |= set(wave)
        left = [k for k in left if k not in done]
    return waves, []


def longest_chain(cards: dict, deps: dict) -> list:
    """The longest Depends-on chain among `cards`, first card first. A cycle ends a chain."""
    memo: dict = {}

    def chain(key, seen):
        if key in memo:
            return memo[key]
        best: list = []
        for d in deps.get(key, ()):
            if d in cards and d not in seen:
                sub = chain(d, seen | {d})
                if len(sub) > len(best):
                    best = sub
        memo[key] = best + [key]
        return memo[key]

    return max((chain(k, {k}) for k in cards), key=len, default=[])
