"""Review ledger: the findings of one lane, one row for each finding, in a Markdown file.

A lane is the set of cards that one builder owns in a slice (`scripts/lanes`). An auditor adds
rows, the builder marks a row `fixed`, and an auditor of a later round marks it `verified` or
`reopened`. `scripts/lanes` reads the file to decide whether a lane is clean. `scripts/ledger` is
the command line of this module.

File format:

    # Review ledger: <lane key>

    | ID | Severity | Status | By | Round | At | Rule | Finding | Reopens |
    |---|---|---|---|---|---|---|---|---|
    | F1 | critical | open | test-auditor | 1 | internal/x/x_test.go:88 | TS-11 | asserts only an error | 0 |

    Signed: test-auditor round 1

Severity is `critical` or `warning`. Status is `open`, `fixed`, `disputed`, `verified`,
`reopened` or `follow-up`. A row blocks the lane when it is `critical` and not `verified` or
`follow-up`. The builder marks a row `disputed`, with its reason, when it does not agree; the
auditor of the row then verifies or reopens it, as for a `fixed` row.
A `Signed:` line records that one auditor finished one round.

Two auditors write the same ledger at the same time. Each change must run inside `locked(path)`,
which holds an exclusive lock from the load to the save.
Stdlib only.
"""

from __future__ import annotations

import contextlib
import os
import re

try:
    import fcntl
except ImportError:  # not POSIX: no lock
    fcntl = None

HEADER = ["ID", "Severity", "Status", "By", "Round", "At", "Rule", "Finding", "Reopens"]
SEVERITIES = ("critical", "warning")
STATUSES = ("open", "fixed", "disputed", "verified", "reopened", "follow-up")
ANSWERED = ("fixed", "disputed")  # the builder answered; the auditor of the row decides
SETTLED = ("verified", "follow-up")
SIGNED = re.compile(r"^Signed:\s*(\S+)\s+round\s+(\d+)\s*$")
ROW_ID = re.compile(r"^F\d+$")


class LedgerError(Exception):
    pass


def _cell(text: str) -> str:
    return " ".join(str(text).split()).replace("|", "\\|")


def _split(line: str) -> list:
    cells = re.split(r"(?<!\\)\|", line.strip().strip("|"))
    return [c.strip().replace("\\|", "|") for c in cells]


def empty(key: str = "") -> dict:
    return {"key": key, "rows": [], "signed": []}


@contextlib.contextmanager
def locked(path: str):
    """Hold the exclusive lock of the ledger at path. Load, change and save inside the block."""
    folder = os.path.dirname(path)
    if folder:
        os.makedirs(folder, exist_ok=True)
    with open(path + ".lock", "w") as fh:
        if fcntl:
            fcntl.flock(fh, fcntl.LOCK_EX)
        try:
            yield
        finally:
            if fcntl:
                fcntl.flock(fh, fcntl.LOCK_UN)


def load(path: str) -> dict:
    """The ledger at path. A missing file is an empty ledger."""
    ledger = empty()
    try:
        with open(path, encoding="utf-8") as fh:
            lines = fh.read().splitlines()
    except FileNotFoundError:
        return ledger
    for line in lines:
        if line.startswith("# Review ledger:"):
            ledger["key"] = line.split(":", 1)[1].strip()
            continue
        m = SIGNED.match(line)
        if m:
            ledger["signed"].append((m.group(1), int(m.group(2))))
            continue
        if not line.startswith("|"):
            continue
        cells = _split(line)
        if len(cells) != len(HEADER) or not ROW_ID.match(cells[0]):
            continue
        row = dict(zip([h.lower() for h in HEADER], cells))
        row["round"] = int(row["round"]) if row["round"].isdigit() else 1
        row["reopens"] = int(row["reopens"]) if row["reopens"].isdigit() else 0
        ledger["rows"].append(row)
    return ledger


def save(path: str, ledger: dict) -> None:
    out = [f"# Review ledger: {ledger.get('key') or os.path.splitext(os.path.basename(path))[0]}", "",
           "| " + " | ".join(HEADER) + " |", "|" + "---|" * len(HEADER)]
    for row in ledger["rows"]:
        out.append("| " + " | ".join(_cell(row[h.lower()]) for h in HEADER) + " |")
    out.append("")
    for name, rnd in ledger["signed"]:
        out.append(f"Signed: {name} round {rnd}")
    folder = os.path.dirname(path)
    if folder:
        os.makedirs(folder, exist_ok=True)
    tmp = os.path.join(folder, f".{os.path.basename(path)}.{os.getpid()}.tmp")
    with open(tmp, "w", encoding="utf-8") as fh:
        fh.write("\n".join(out).rstrip("\n") + "\n")
    os.replace(tmp, path)


def add(ledger: dict, by: str, rnd: int, severity: str, at: str, rule: str, finding: str) -> str:
    """Add one open row and return its ID."""
    if severity not in SEVERITIES:
        raise LedgerError(f"severity must be one of {', '.join(SEVERITIES)}, not {severity!r}")
    if not finding.strip():
        raise LedgerError("a finding needs its text")
    number = 1 + max([int(r["id"][1:]) for r in ledger["rows"]] or [0])
    row = {"id": f"F{number}", "severity": severity, "status": "open", "by": by, "round": rnd,
           "at": at.strip() or "-", "rule": rule.strip() or "-", "finding": finding.strip(), "reopens": 0}
    ledger["rows"].append(row)
    return row["id"]


def parse_line(line: str) -> tuple:
    """`severity | file:line | rule | text` from one stdin line of `ledger add`."""
    parts = [p.strip() for p in line.split("|", 3)]
    if len(parts) != 4:
        raise LedgerError(f"expected `severity | file:line | rule | text`, got: {line.strip()[:120]}")
    return parts[0].lower(), parts[1], parts[2], parts[3]


def set_status(ledger: dict, ids: list, status: str) -> None:
    """Move each row to status. `reopened` counts one more reopen of the row."""
    if status not in STATUSES:
        raise LedgerError(f"status must be one of {', '.join(STATUSES)}")
    rows = {r["id"]: r for r in ledger["rows"]}
    missing = [i for i in ids if i not in rows]
    if missing:
        raise LedgerError(f"no such row: {' '.join(missing)}")
    for i in ids:
        row = rows[i]
        if status == "verified" and row["status"] not in ANSWERED + ("verified",):
            raise LedgerError(f"{i} is {row['status']}; only a fixed or disputed row can be verified")
        if status == "reopened" and row["status"] != "reopened":
            row["reopens"] += 1
        row["status"] = status


def dispute(ledger: dict, row_id: str, reason: str) -> None:
    """The builder does not agree with a row: keep its reason in the row for the auditor."""
    if not reason.strip():
        raise LedgerError("dispute needs the reason")
    set_status(ledger, [row_id], "disputed")
    row = next(r for r in ledger["rows"] if r["id"] == row_id)
    row["finding"] = f"{row['finding']} [builder disputes: {reason.strip()}]"


def sign(ledger: dict, by: str, rnd: int) -> None:
    if (by, rnd) not in ledger["signed"]:
        ledger["signed"].append((by, rnd))


def signed(ledger: dict, by: str, rnd: int) -> bool:
    return (by, rnd) in ledger["signed"]


def blocking(ledger: dict) -> list:
    """Critical rows that are not settled."""
    return [r for r in ledger["rows"] if r["severity"] == "critical" and r["status"] not in SETTLED]


def to_fix(ledger: dict) -> list:
    """Critical rows that the builder must change: open or reopened."""
    return [r for r in ledger["rows"] if r["severity"] == "critical" and r["status"] in ("open", "reopened")]


def to_verify(ledger: dict) -> list:
    """Rows that the builder marked fixed or disputed and that no auditor decided yet."""
    return [r for r in ledger["rows"] if r["status"] in ANSWERED]


def stuck(ledger: dict, limit: int = 2) -> list:
    """Rows that an auditor reopened `limit` times or more."""
    return [r for r in ledger["rows"] if r["reopens"] >= limit and r["status"] not in SETTLED]


def summary(ledger: dict) -> str:
    tally: dict = {}
    for row in ledger["rows"]:
        name = f"{row['severity']} {row['status']}"
        tally[name] = tally.get(name, 0) + 1
    if not tally:
        return "no findings"
    return ", ".join(f"{n} {k}" for k, n in sorted(tally.items()))
