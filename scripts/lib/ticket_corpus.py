"""Plan and rule parsing shared by scripts/tickets, scripts/plan-lint and scripts/plan-assemble.

Stdlib only. Holds what a plan or a rule declaration means; items, status and
indexing live in Aijira. Imports nothing from scripts/tickets.
"""

from __future__ import annotations

import functools
import re
import subprocess
from dataclasses import dataclass
from pathlib import Path

SKILLS_REL = ".claude/skills"
AGENTS_REL = ".claude/agents"
# routing.yml sections that may open a third level (`paths:` → `owned:` / `exempt:`).
NESTED_SECTIONS = ("paths",)
SKILL_PREFIX = "skill:"
DASH = "—"


class SubsetError(Exception):
    """routing.yml (or a ticket front matter block) fell outside the parsing subset."""

    def __init__(self, path, line, msg):
        location = f"{path}:{line}" if line else str(path)
        super().__init__(f"{location}: {msg}")
        self.path = path
        self.line = line
        self.msg = msg


@functools.cache
def repo_root():
    """The worktree this file lives in. Resolved on first use, so `--help` and argument errors
    never pay for a git call."""
    script_dir = Path(__file__).resolve().parent
    try:
        proc = subprocess.run(
            ["git", "rev-parse", "--show-toplevel"],
            cwd=script_dir,
            capture_output=True,
            text=True,
            timeout=10,
        )
    except (OSError, subprocess.SubprocessError):
        return script_dir.parent.parent
    # cwd is the script's own directory, never the process cwd: that is what makes the CLI work
    # from anywhere and still resolve to the worktree the script itself lives in.
    if proc.returncode != 0 or not proc.stdout.strip():
        return script_dir.parent.parent
    return Path(proc.stdout.strip())


def _strip_comment(line):
    in_quote = False
    for i, ch in enumerate(line):
        if ch == '"':
            in_quote = not in_quote
        elif ch == "#" and not in_quote and (i == 0 or line[i - 1] in " \t"):
            return line[:i].rstrip()
    return line.rstrip()


_NON_SCALAR_LEAD = "[{&*!|>'\"%@`"


def _check_scalar(path, lineno, value):
    if value[0] in _NON_SCALAR_LEAD:
        raise SubsetError(
            path,
            lineno,
            f"{value!r} is not a plain unquoted scalar "
            "(no quotes, flow collections, anchors, aliases, tags, or block scalars)",
        )
    if value.endswith(":") or re.search(r":(?=\s)", value):
        raise SubsetError(path, lineno, f"{value!r} opens a nested mapping, which is outside the subset")


def _split_entry(path, lineno, body):
    """Return (key, value|None) splitting on the first unquoted `:` that opens a mapping.

    A `:` only opens a mapping when followed by whitespace or end of line — that is what lets
    `skill:shared-repo-tooling` stay a plain scalar, and it is the one place a naive first-colon split
    would read the file differently from a real YAML parser.
    """
    if body.startswith('"'):
        end = body.find('"', 1)
        if end == -1:
            raise SubsetError(path, lineno, "unterminated quoted key")
        key = body[1:end]
        rest = body[end + 1 :]
        if not rest.startswith(":") or (len(rest) > 1 and rest[1] not in " \t"):
            raise SubsetError(path, lineno, "expected `: ` after a quoted key")
        value = rest[1:].strip()
    else:
        match = re.search(r":(?=\s|$)", body)
        if match is None:
            raise SubsetError(path, lineno, f"expected `key: value`, got {body!r}")
        key = body[: match.start()].strip()
        value = body[match.end() :].strip()
        bad = [c for c in " ():#" if c in key]
        if bad:
            raise SubsetError(path, lineno, f"key {key!r} contains {''.join(bad)!r} and must be double-quoted")
    if not key:
        raise SubsetError(path, lineno, "empty key")
    return key, (value or None)


def _list_item(path, lineno, body):
    if body == "-" or not body[1:].strip():
        raise SubsetError(path, lineno, "empty list item")
    if body[1] not in " \t":
        raise SubsetError(path, lineno, f"expected `- value`, got {body!r}")
    item = body[1:].strip()
    _check_scalar(path, lineno, item)
    return item


def read_subset_yaml(path):
    """Parse the documented routing.yml subset. Raises SubsetError(path, 1-based line, msg).

    Line 0 means the failure has no line — an unreadable file or a wrong-shaped section.
    """
    path = Path(path)
    try:
        text = path.read_text(encoding="utf-8")
    except OSError as exc:
        raise SubsetError(path, 0, f"cannot read: {exc.strerror or exc}") from exc
    return parse_subset(text, path)


def parse_subset(text, path, offset=0):
    """The subset reader over already-read text. `offset` keeps reported line numbers pointing at
    the real file when the block is embedded, as ticket front matter is."""
    root = {}
    section = section_name = section_kind = None
    nested = nested_name = nested_kind = None

    def open_container(parent, key, kind, kind_seen, lineno):
        """Swap a freshly-opened `{}` for a `[]` the first time a `- item` shows up under it."""
        if kind_seen is not None and kind_seen != kind:
            raise SubsetError(path, lineno, f"`{key}:` mixes `key: value` entries with `- items`")
        if kind == "list" and isinstance(parent[key], dict):
            parent[key] = []
        return parent[key]

    for lineno, raw in enumerate(text.splitlines(), 1 + offset):
        if "\t" in raw:
            raise SubsetError(path, lineno, "tab character; the subset is spaces-only")
        line = _strip_comment(raw)
        body = line.strip()
        if not body:
            continue
        if body in ("---", "..."):
            raise SubsetError(path, lineno, "multi-document marker is outside the subset")
        indent = len(line) - len(line.lstrip(" "))

        if indent == 0:
            key, value = _split_entry(path, lineno, body)
            if key in root:
                raise SubsetError(path, lineno, f"duplicate key {key!r}")
            nested = nested_name = nested_kind = None
            if value is None:
                # A section with zero entries normalizes to {} (real YAML yields null here);
                # every consumer does a dict lookup, and `None.get` is the crash to avoid.
                root[key] = {}
                section, section_name, section_kind = root[key], key, None
            else:
                _check_scalar(path, lineno, value)
                root[key] = value
                section = section_name = section_kind = None
            continue

        if indent == 2:
            if section_name is None:
                raise SubsetError(path, lineno, "entry at 2-space indent with no open section")
            nested = nested_name = nested_kind = None
            if body.startswith("-"):
                section = open_container(root, section_name, "list", section_kind, lineno)
                section_kind = "list"
                section.append(_list_item(path, lineno, body))
                continue
            section = open_container(root, section_name, "map", section_kind, lineno)
            section_kind = "map"
            key, value = _split_entry(path, lineno, body)
            if key in section:
                raise SubsetError(path, lineno, f"duplicate key {key!r} in `{section_name}:`")
            if value is None:
                if section_name not in NESTED_SECTIONS:
                    raise SubsetError(
                        path,
                        lineno,
                        f"`{key}:` opens a third level under `{section_name}:`; "
                        f"the subset allows that only under {', '.join(NESTED_SECTIONS)}",
                    )
                section[key] = {}
                nested, nested_name, nested_kind = section[key], key, None
            else:
                _check_scalar(path, lineno, value)
                section[key] = value
            continue

        if indent == 4:
            if nested_name is None:
                raise SubsetError(path, lineno, "4-space indent outside a nested block")
            if body.startswith("-"):
                nested = open_container(section, nested_name, "list", nested_kind, lineno)
                nested_kind = "list"
                nested.append(_list_item(path, lineno, body))
                continue
            nested = open_container(section, nested_name, "map", nested_kind, lineno)
            nested_kind = "map"
            key, value = _split_entry(path, lineno, body)
            if key in nested:
                raise SubsetError(path, lineno, f"duplicate key {key!r} in `{nested_name}:`")
            if value is None:
                raise SubsetError(path, lineno, f"`{key}:` nests deeper than the subset allows")
            _check_scalar(path, lineno, value)
            nested[key] = value
            continue

        raise SubsetError(path, lineno, f"unexpected indent {indent}; the subset allows 0, 2, or 4")

    return root


TABLE_HEADER = "| Ticket | Epic | Layer | Depends-on | AC refs | Status |"
TABLE_COLUMNS = 6
SEPARATOR_RE = re.compile(r"^\|[\s:|-]+\|$")

LOCAL_PAT = r"[A-Z]{1,3}\d{1,3}"
ITEM_KEY_RE = re.compile(r"^([A-Z]{2,5})-([1-9][0-9]*)(?:\.([1-9][0-9]*))?$")
DEP_RANGE_RE = re.compile(r"([A-Z]{1,3})(\d{1,3})\s*[–—-]\s*\1?(\d{1,3})")
DEP_TOKEN_RE = re.compile(rf"\b{LOCAL_PAT}\b")
DEP_PROSE_RE = re.compile(r"\([^)]*\)")
DEP_FILLER_RE = re.compile(r"[\s,;.–—-]+")


@dataclass(frozen=True)
class Warn:
    """Named Warn, not Warning, so it cannot shadow the builtin exception class."""

    kind: str
    source: str
    detail: str



@dataclass(frozen=True)
class Row:
    local: str
    epic: str
    layer: str
    deps_cell: str
    ac_refs: str
    status_cell: str
    source: str
    line: int


def _rel(path, root=None):
    try:
        return Path(path).relative_to(root or repo_root()).as_posix()
    except ValueError:
        return str(path)


def split_row_cells(line):
    """Cells of one table row; `\\|` is a literal pipe inside a cell, not a separator."""
    text = line.strip()
    cells, cur, i = [], [], 0
    if text.startswith("|"):
        i = 1
    while i < len(text):
        ch = text[i]
        if ch == "\\" and text[i + 1 : i + 2] == "|":
            cur.append("|")
            i += 2
            continue
        if ch == "|":
            cells.append("".join(cur).strip())
            cur = []
        else:
            cur.append(ch)
        i += 1
    tail = "".join(cur).strip()
    if tail or not text.endswith("|") or text.endswith("\\|"):
        cells.append(tail)
    return cells


def parse_plan_tables(plan_path, root=None):
    """Rows from every canonical table in one plan file, plus warnings. Never raises."""
    path = Path(plan_path)
    rel = _rel(path, root)
    try:
        lines = path.read_text(encoding="utf-8").splitlines()
    except OSError as exc:
        return [], [Warn("unreadable plan", rel, f"cannot read: {exc.strerror or exc}")]

    rows, warnings, tables = [], [], 0
    i = 0
    while i < len(lines):
        if lines[i].strip() != TABLE_HEADER:
            i += 1
            continue
        tables += 1
        i += 1
        if i < len(lines) and SEPARATOR_RE.match(lines[i].strip()):
            i += 1
        while i < len(lines) and lines[i].startswith("|"):
            cells = split_row_cells(lines[i])
            if len(cells) != TABLE_COLUMNS:
                warnings.append(
                    Warn("malformed row", f"{rel}:{i + 1}", f"{len(cells)} cells, expected {TABLE_COLUMNS}")
                )
                break
            rows.append(Row(cells[0], cells[1], cells[2], cells[3], cells[4], cells[5], rel, i + 1))
            i += 1

    if not tables:
        warnings.append(Warn("tableless plan", rel, "no canonical ticket table; contributes no tickets"))
    return rows, warnings


V1_EPIC_RE = re.compile(r"^(?:EP|CH)-\d{3}$")
HEADER_EPIC_RE = re.compile(r"\*\*Epic:\*\*\s*`?([^\s`]+)`?")
ITEM_KEY_PAT = r"[A-Z]{2,5}-[1-9][0-9]*(?:\.[1-9][0-9]*)?"
DEP_KEY_RE = re.compile(rf"(?<![A-Za-z0-9-]){ITEM_KEY_PAT}(?![A-Za-z0-9.-])")
TICKET_LIST_RE = re.compile(rf"^\d+\.\s+({ITEM_KEY_PAT})\s+{DASH}\s+(.+)$")
LABEL_HEADING_RE = re.compile(r"^##\s+(.+?)\s*$")
FENCE_RE = re.compile(r"^\s*(`{3,}|~{3,})")
TICKET_KINDS = ("task", "feature", "bug", "chore", "spike")
TICKET_SECTION_RE = re.compile(r"^##\s+([A-Z]{1,3}\d{1,3})\b")
SECTION_END_RE = re.compile(r"^#{1,2}\s")


def fence_flags(lines):
    """One bool per line: True for a fence line and every line inside a fence. As in CommonMark, a
    fence closes only on the same character repeated at least as often, so a ``` line inside a
    ~~~ block is content, not a closer."""
    flags, marker = [], None
    for line in lines:
        match = FENCE_RE.match(line)
        if marker is None:
            if match:
                marker = match.group(1)
            flags.append(match is not None)
            continue
        flags.append(True)
        if match and match.group(1)[0] == marker[0] and len(match.group(1)) >= len(marker) \
                and not line.strip()[len(match.group(1)):].strip():
            marker = None
    return flags


def plan_header_epic(text):
    """The head's `**Epic:**` value verbatim, or None. Callers decide whether it is an item key:
    `EP-NNN`/`CH-NNN` match ITEM_KEY_RE too, so test V1_EPIC_RE first."""
    head = []
    for line in (text or "").splitlines():
        if line.startswith("## "):
            break
        head.append(line)
    match = HEADER_EPIC_RE.search("\n".join(head))
    return match.group(1) if match else None


def parse_deps_v2(cell):
    """(local tokens, item keys, warnings): keys verbatim, then ranges and bare local tokens."""
    locals_, keys, warnings = [], [], []

    def take_key(match):
        if match.group(0) not in keys:
            keys.append(match.group(0))
        return " "

    def add(local):
        if local not in locals_:
            locals_.append(local)

    def expand(match):
        prefix, start, end = match.group(1), int(match.group(2)), int(match.group(3))
        step = 1 if end >= start else -1
        for number in range(start, end + step, step):
            add(f"{prefix}{number}")
        return " "

    def take(match):
        add(match.group(0))
        return " "

    text = DEP_TOKEN_RE.sub(take, DEP_RANGE_RE.sub(expand, DEP_KEY_RE.sub(take_key, cell or "")))
    leftover = DEP_FILLER_RE.sub("", DEP_PROSE_RE.sub("", text)).strip()
    if leftover:
        warnings.append(Warn("unparsed dependency", cell or "", f"{cell!r} left {leftover!r} unaccounted for"))
    return locals_, keys, warnings


def tickets_list_lines(text):
    """[(line number, text)] of the non-blank lines in the last `## Tickets` section, or None when
    the plan has no such section."""
    lines = (text or "").splitlines()
    fenced = fence_flags(lines)
    starts = [i for i, line in enumerate(lines) if line.strip() == "## Tickets" and not fenced[i]]
    if not starts:
        return None
    found = []
    for i in range(starts[-1] + 1, len(lines)):
        if not fenced[i] and SECTION_END_RE.match(lines[i]):
            break
        if lines[i].strip():
            found.append((i + 1, lines[i].strip()))
    return found


def plan_ticket_keys(text):
    """Ordered [(key, title, line)] from a v2 plan's `## Tickets` list. Lines of another shape are
    skipped here; plan-lint reports them."""
    out = []
    for lineno, line in tickets_list_lines(text) or []:
        match = TICKET_LIST_RE.match(line)
        if match:
            out.append((match.group(1), match.group(2).strip(), lineno))
    return out


def labels_from_body(body):
    """A body with each `## <Label>` block folded into one `**<Label>:** …` line, the shape the
    Mirrors, placeholder and migration checks read."""
    out, label, block = [], None, []

    def flush():
        if label is not None:
            out.append(f"**{label}:** {' '.join(block)}".rstrip())

    lines = (body or "").splitlines()
    for line, fenced in zip(lines, fence_flags(lines)):
        heading = None if fenced else LABEL_HEADING_RE.match(line)
        if heading:
            flush()
            label, block = heading.group(1), []
        elif label is None:
            out.append(line)
        elif line.strip():
            block.append(line.strip())
    flush()
    return "\n".join(out)

RULE_SEP = ":"

# `(?=\s)` is load-bearing: without it an escaped family label `- **AP-\*** ` captures as `AP-`,
# and every reference to that family reads as a miss while the parse still reports success.
RULE_BULLET_RE = re.compile(r"^- \*\*(.+?)\*\*(?=\s)")
# A depth pointer, in any of its three forms: code font on the rule line (`` `→ doc.md#anchor` ``,
# the current form), a bare arrow at the end of the rule line, or a continuation line `→ doc.md#anchor`.
RULE_POINTER_RE = re.compile(r"→\s*`?([\w./\-]+\.md(?:#[\w\-]+)?)`?")
RULE_FENCE_RE = re.compile(r"^\s*```")


@dataclass(frozen=True)
class Rule:
    qualified: str
    skill: str
    rule_id: str
    text: str  # the bullet verbatim, soft wraps unfolded and its pointer kept
    pointer: str  # `<doc>#<anchor>`, "" when the bullet carries none
    source_line: str


def _rule_from_block(skill_name, rule_id, lineno, parts):
    pointer = ""
    for part in parts:
        match = RULE_POINTER_RE.search(part)
        if match:
            pointer = match.group(1)
    return Rule(
        qualified=skill_name + RULE_SEP + rule_id,
        skill=skill_name,
        rule_id=rule_id,
        text=" ".join(part for part in parts if part),
        pointer=pointer,
        source_line=f"{skill_name}/SKILL.md:{lineno}",
    )


def skill_rules(skill_name, root=None):
    """One skill's rules, keyed by bare ID.

    A missing skill directory or SKILL.md yields {} rather than raising: the caller reports an
    unknown *skill*, which is a more useful message than one miss per requested ID.
    """
    path = Path(root or repo_root()) / SKILLS_REL / skill_name / "SKILL.md"
    try:
        lines = path.read_text(encoding="utf-8").splitlines()
    except OSError:
        return {}
    rules = {}
    fenced = False
    rule_id = ""
    lineno = 0
    parts = []
    for index, line in enumerate(lines, 1):
        # A fenced example of the rule-line shape is documentation, not a declaration.
        if RULE_FENCE_RE.match(line):
            fenced = not fenced
            continue
        if fenced:
            continue
        match = RULE_BULLET_RE.match(line)
        if match:
            if rule_id:
                rules[rule_id] = _rule_from_block(skill_name, rule_id, lineno, parts)
            rule_id = match.group(1).replace("\\", "").strip()
            lineno = index
            parts = [line[match.end() :].strip()]
            continue
        if not rule_id:
            continue
        if line.strip() and line[:1].isspace():
            parts.append(line.strip())
            continue
        rules[rule_id] = _rule_from_block(skill_name, rule_id, lineno, parts)
        rule_id = ""
    if rule_id:
        rules[rule_id] = _rule_from_block(skill_name, rule_id, lineno, parts)
    return rules


_RULE_REGISTRY_CACHE = {}


def load_rule_registry(root=None):
    """Every skill's rules keyed `<skill>:<ID>`, memoised: show, sync and next may each call it."""
    base = Path(root or repo_root())
    key = str(base)
    if key not in _RULE_REGISTRY_CACHE:
        registry = {}
        for path in sorted((base / SKILLS_REL).glob("*/SKILL.md")):
            for rule in skill_rules(path.parent.name, base).values():
                registry[rule.qualified] = rule
        _RULE_REGISTRY_CACHE[key] = registry
    return _RULE_REGISTRY_CACHE[key]


def _rule_miss(wanted, declared_by, skill_ids):
    skill, sep, _ = wanted.partition(RULE_SEP)
    if not sep:
        owners = sorted(declared_by.get(wanted, ()))
        if not owners:
            return "bare ID — qualify it; declared by no skill"
        return "bare ID — qualify it; declared by: " + ", ".join(owners)
    if skill not in skill_ids:
        return f"no skill named '{skill}'"
    listed = ", ".join(sorted(skill_ids[skill]))
    return f"'{skill}' declares: {listed}"


def resolve_rules(ids, registry):
    """(found, unknown) in declaration order; unknown entries are `<id> — <reason>` strings.

    Which skills exist is read off the registry, so a skill absent from it reports once as an
    unknown skill instead of once per requested ID. A repeat is expanded once and noted, never
    dropped silently — a silent pick is indistinguishable from a correct answer.
    """
    declared_by = {}
    skill_ids = {}
    for rule in registry.values():
        declared_by.setdefault(rule.rule_id, set()).add(rule.skill)
        skill_ids.setdefault(rule.skill, set()).add(rule.rule_id)
    found = []
    unknown = []
    seen = set()
    noted = set()
    for raw in ids:
        wanted = str(raw).strip()
        if not wanted:
            continue
        if wanted in seen:
            if wanted not in noted:
                noted.add(wanted)
                unknown.append(f"{wanted} — declared more than once; expanded once")
            continue
        seen.add(wanted)
        rule = registry.get(wanted)
        if rule is None:
            unknown.append(wanted + " — " + _rule_miss(wanted, declared_by, skill_ids))
        else:
            found.append(rule)
    return tuple(found), tuple(unknown)


RULE_DECL_RE = re.compile(r"^\*\*Rules:\*\*\s*(.+)$", re.MULTILINE)
# `**Rules:**` predates this channel as a free-prose label in older plans, so *shape* decides whether
# a line declares anything: an identifier starting with a letter, ending in a letter/digit/`*`, and
# made only of characters an ID can contain — no whitespace, no brackets, no trailing punctuation.
# `*` and `…` are in the class because `AAP-*` and `V-2…V-9` are real registry keys.
# The test is shape, never resolvability, so a real typo is still a declaration and still fails loud.
# The looseness is one-way on purpose: over-accepting surfaces as UNKNOWN, whereas over-rejecting
# would drop a genuine declaration in silence — the one failure this whole channel exists to prevent.
RULE_TOKEN_RE = re.compile(r"^[A-Za-z](?:[A-Za-z0-9.:…*-]*[A-Za-z0-9*])?$")
AGENT_SKILLS_RE = re.compile(r"^skills:\s*\[(.*)\]\s*$")
NO_RULES = "(no rules declared)"
RULES_CAP = 4096
ORACLE_LINE = "oracle: `shared-docs-oracle` — invoke for the source section behind any rule above"


def split_rule_ids(payload):
    """`a, b, `c`` -> ("a", "b", "c"). Backticks are stripped: prose writes IDs in code spans."""
    ids = []
    for token in str(payload or "").split(","):
        token = token.strip().strip("`").strip()
        if token:
            ids.append(token)
    return tuple(ids)


def is_rule_decl(tokens):
    """Whether a `**Rules:**` payload declares IDs, as opposed to labelling prose.

    All-or-nothing per line: every token must be identifier-shaped. A payload that mixes an ID with
    prose is therefore not a declaration, which `sync` reports as "no rules declared" for that
    ticket — visible, not silent.
    """
    return bool(tokens) and all(RULE_TOKEN_RE.match(token) for token in tokens)


def parse_rule_decl(text):
    """Declared IDs from a plan section body.

    Several `**Rules:**` lines concatenate in declaration order rather than the last winning: a
    section may split its declaration across sub-bullets, and dropping the rest would silently
    narrow the worker's context — the one failure this whole channel exists to prevent.

    Prose payloads are skipped without a warning. Legacy plans used this exact line as a free-text
    label, and a channel that cries wolf on valid legacy tickets teaches the controller to ignore
    exit 4 — which would silently re-open the hole the fail-loud tier closes.
    """
    ids = []
    for match in RULE_DECL_RE.finditer(text or ""):
        tokens = split_rule_ids(match.group(1))
        if is_rule_decl(tokens):
            ids.extend(tokens)
    return tuple(ids)


def executor_namespaces(agent, root=None):
    """Skill names the resolved executor preloads — names only, never rule content.

    Declaration is authoritative; this derived line only tells the worker which oracle namespaces
    are already in its floor. A `skill:<name>` executor *is* its skill, so it reports that one.
    """
    if not agent:
        return ()
    if agent.startswith(SKILL_PREFIX):
        return (agent[len(SKILL_PREFIX) :],)
    for path in sorted((Path(root or repo_root()) / AGENTS_REL).rglob(agent + ".md")):
        try:
            lines = path.read_text(encoding="utf-8").splitlines()
        except OSError:
            return ()
        if not lines or lines[0].strip() != "---":
            return ()
        for line in lines[1:]:
            if line.strip() == "---":
                break
            match = AGENT_SKILLS_RE.match(line)
            if match:
                return tuple(name.strip() for name in match.group(1).split(",") if name.strip())
        return ()
    return ()


def render_rules_block(found, unknown, namespaces):
    """The `--- rules ---` body: found rules verbatim, then the misses, then the derived pointers."""
    if not found and not unknown:
        return NO_RULES
    tail = [f"UNKNOWN  {entry}" for entry in unknown]
    tail.append("namespaces: " + (" ".join(namespaces) if namespaces else DASH))
    tail.append(ORACLE_LINE)
    # Bytes, not characters: rule text is dense in `→` and `—`, each 3 bytes, so a character
    # count would let the block run ~10% past a cap whose whole point is a bounded payload.
    budget = RULES_CAP - sum(len(line.encode("utf-8")) + 1 for line in tail)
    kept, elided, size = [], 0, 0
    for position, rule in enumerate(found):
        line = rule.qualified + "  " + rule.text
        # Truncate at a rule boundary, never mid-line: a counted omission is legible, whereas a
        # severed rule reads as a complete one and is followed as written.
        if size + len(line.encode("utf-8")) + 1 > budget:
            elided = len(found) - position
            break
        kept.append(line)
        size += len(line.encode("utf-8")) + 1
    if elided:
        kept.append(f"... {elided} more rules elided — declare fewer")
    return "\n".join(kept + tail)


# ---------------------------------------------------------------------------------------------
# Cards: the ticket body a builder implements from. Shared by plan-assemble (builds them),
# plan-lint (checks them) and plan-section (prints a plan's sections).
# ---------------------------------------------------------------------------------------------

SHAPES = (
    "contract", "migration", "store", "processor", "handler", "worker", "client", "wiring",
    "edit-existing", "integration-tests", "page", "component", "hook", "e2e", "fe-wiring",
    "ios-model", "ios-store", "ios-networking", "ios-design-system", "ios-screen", "ios-uitest", "ios-wiring",
)
HEADING_RE = re.compile(r"^(#{1,6})\s+(.*?)\s*$")
SHAPE_RE = re.compile(r"^\*\*Shape:\*\*\s*`?([^`\s]+)`?\s*$")
CONTRACT_REFS_RE = re.compile(r"^\*{0,2}Contract refs:\*{0,2}\s*(.+?)\s*$")
RULES_LINE_RE = re.compile(r"^\*{0,2}Rules:\*{0,2}\s*(.+?)\s*$")
SIBLING_PREFIX = "~/Workspaces/"
# Routing targets whose tickets are cards. The worker names are listed so a plan written before the
# builders exist still gets checked.
BUILDER_AGENTS = {"backend-builder", "frontend-builder", "ios-builder"}
OLD_WORKER_AGENTS = {
    "backend-api-endpoint", "backend-code-editor", "backend-kafka-integration", "backend-migration-gen",
    "backend-store-crud", "backend-unit-test-writer", "frontend-code-editor", "frontend-e2e-test-writer",
}


def md_sections(text):
    """Every markdown heading as {level, title, start, end}: `end` is the first line after the
    section, i.e. the next heading of the same or a higher level. Headings in fences are ignored."""
    lines = (text or "").splitlines()
    heads = []
    for i, (line, fenced) in enumerate(zip(lines, fence_flags(lines))):
        match = None if fenced else HEADING_RE.match(line)
        if match:
            heads.append({"level": len(match.group(1)), "title": match.group(2), "start": i, "end": len(lines)})
    for n, head in enumerate(heads):
        for later in heads[n + 1 :]:
            if later["level"] <= head["level"]:
                head["end"] = later["start"]
                break
    return heads


def paragraph_blocks(lines):
    """Blank-line separated blocks of `lines`; a fence keeps its blank lines inside one block."""
    blocks, cur = [], []
    for line, fenced in zip(lines, fence_flags(lines)):
        if not line.strip() and not fenced:
            if cur:
                blocks.append(cur)
            cur = []
        else:
            cur.append(line)
    if cur:
        blocks.append(cur)
    return blocks


def split_body_sections(body):
    """[(name, lines)] for a `## ` body; the first entry has name None and holds what precedes
    the first heading. Fence-aware."""
    out = [[None, []]]
    lines = (body or "").splitlines()
    for line, fenced in zip(lines, fence_flags(lines)):
        match = None if fenced else LABEL_HEADING_RE.match(line)
        if match:
            out.append([match.group(1), [line]])
        else:
            out[-1][1].append(line)
    return out


def join_body_sections(sections):
    return "\n".join(line for _name, lines in sections for line in lines).strip("\n")


def parse_card(body):
    """{"shape": str|None, "sections": {name: text}} from a `## `-headed card body."""
    parts = split_body_sections(body)
    shape = None
    for line in parts[0][1]:
        match = SHAPE_RE.match(line.strip())
        if match:
            shape = match.group(1)
    sections = {}
    for name, lines in parts[1:]:
        sections.setdefault(name, "\n".join(lines[1:]).strip("\n"))
    return {"shape": shape, "sections": sections}


def _split_cells(line):
    cells = re.split(r"(?<!\\)\|", line.strip())
    if cells and not cells[0].strip():
        cells = cells[1:]
    if cells and not cells[-1].strip():
        cells = cells[:-1]
    return [c.strip().replace("\\|", "|") for c in cells]


def table_first_column(text):
    """(header of the first column, [first cell of each row]) for the first markdown table in
    `text`, or None."""
    lines = (text or "").splitlines()
    for i, line in enumerate(lines):
        if line.strip().startswith("|") and i + 1 < len(lines) and SEPARATOR_RE.match(lines[i + 1].strip()):
            header = _split_cells(line)
            rows = []
            for row in lines[i + 2 :]:
                if not row.strip().startswith("|"):
                    break
                cells = _split_cells(row)
                rows.append(cells[0] if cells else "")
            return (header[0] if header else ""), rows
    return None


def table_column(text, header):
    """Cells of the column named `header` (case-insensitive) in the first markdown table of
    `text`, one per row; None when there is no such table or column."""
    lines = (text or "").splitlines()
    for i, line in enumerate(lines):
        if line.strip().startswith("|") and i + 1 < len(lines) and SEPARATOR_RE.match(lines[i + 1].strip()):
            names = [c.strip("` ").lower() for c in _split_cells(line)]
            if header.lower() not in names:
                return None
            at = names.index(header.lower())
            cells = []
            for row in lines[i + 2 :]:
                if not row.strip().startswith("|"):
                    break
                parts = _split_cells(row)
                cells.append(parts[at] if at < len(parts) else "")
            return cells
    return None


def table_rows(text):
    """Rows of the first markdown table in `text` as {lowercased header: cell}; [] when none."""
    lines = (text or "").splitlines()
    for i, line in enumerate(lines):
        if line.strip().startswith("|") and i + 1 < len(lines) and SEPARATOR_RE.match(lines[i + 1].strip()):
            names = [c.strip("` ").lower() for c in _split_cells(line)]
            rows = []
            for row in lines[i + 2 :]:
                if not row.strip().startswith("|"):
                    break
                cells = _split_cells(row)
                rows.append({n: (cells[at] if at < len(cells) else "") for at, n in enumerate(names)})
            return rows
    return []


ACCEPTANCE_COLUMNS = ("ac", "outcome", "proven by")
AC_REF_RE = re.compile(r"\bAC\d+\b")
MANUAL_RE = re.compile(r"\bmanual\s*:", re.IGNORECASE)


def acceptance_rows(text):
    """Rows of a card's `## Acceptance` table (`| AC | outcome | proven by |`) as
    {"ac": [AC refs], "outcome", "proven_by": [names] | None, "manual": bool}; None when the
    section is the old free-text form, so old plans stay readable."""
    rows = table_rows(text)
    if not rows or not all(c in rows[0] for c in ACCEPTANCE_COLUMNS):
        return None
    out = []
    for row in rows:
        # Text after `manual:` is prose (it may hold commas), so only the part before it names tests.
        found = MANUAL_RE.search(row["proven by"])
        manual = bool(found)
        proof = row["proven by"][: found.start()] if found else row["proven by"]
        names = [n.strip("` ") for n in re.split(r"[,;]|<br\s*/?>", proof) if n.strip("` ")]
        out.append({"ac": AC_REF_RE.findall(row["ac"]), "outcome": row["outcome"], "proven_by": names, "manual": manual})
    return out


def proof_in_tests(name, listed):
    """A proven-by name matches a Tests-table name exactly or as a parent/subtest of it."""
    return any(name == t or name.startswith(t + "/") or t.startswith(name + "/") for t in listed)


def expand_braces(path):
    m = re.search(r"\{([^{}]*)\}", path)
    if not m:
        return [path]
    out = []
    for alt in m.group(1).split(","):
        out += expand_braces(path[: m.start()] + alt.strip() + path[m.end() :])
    return out


MIGRATIONS_REL = "database/migrations"
MIGRATION_FILE_RE = re.compile(r"^V(\d+)__")
MAIN_REF = "origin/main"


def migration_version(name):
    match = MIGRATION_FILE_RE.match(Path(name).name)
    return int(match.group(1)) if match else None


def migration_versions(root):
    """({version: path} in the working tree, {versions} on origin/main or None when that ref is
    unreadable). next-migration and plan-lint both count from here, so the version one suggests
    is the version the other accepts."""
    directory = Path(root) / MIGRATIONS_REL
    local = {v: p for p in sorted(directory.iterdir()) for v in [migration_version(p.name)] if v is not None}
    try:
        proc = subprocess.run(["git", "-C", str(root), "ls-tree", "--name-only", MAIN_REF, f"{MIGRATIONS_REL}/"],
                              capture_output=True, text=True, timeout=30)
    except (OSError, subprocess.SubprocessError):
        return local, None
    if proc.returncode != 0:
        return local, None
    return local, {v for n in proc.stdout.splitlines() for v in [migration_version(n)] if v is not None}


def resolve_executor(layer, routing):
    """The routing target for a ticket layer, by the three levels documented in routing.yml, or None."""
    norm = " ".join(str(layer or "").lower().split())
    exact = routing.get("exact") or {}
    if norm in exact:
        return exact[norm]
    aliases = routing.get("aliases") or {}
    paren = re.match(r"^([^(]*)\((.*)\)", norm)
    head = (paren.group(1) if paren else norm).strip()
    head = aliases.get(head, head)
    if paren:
        qualifiers = routing.get("qualifiers") or []
        for token in [t for t in re.split(r"[^a-z0-9]+", paren.group(2)) if t]:
            hit = next((q for q in qualifiers if token == q or token.startswith(q)), None)
            if hit:
                found = (routing.get("qualified") or {}).get(f"{head}.{hit}")
                if found:
                    return found
                break
    return (routing.get("heads") or {}).get(head)


def is_builder_agent(agent):
    return agent in BUILDER_AGENTS or agent in OLD_WORKER_AGENTS


def agent_layer(agent):
    """`backend`, `frontend` or `ios` from a routing target's name."""
    for layer in ("frontend", "ios"):
        if str(agent).startswith(layer + "-"):
            return layer
    return "backend"


# --- mirror code -------------------------------------------------------------------------------

class MirrorError(Exception):
    pass


def _scan_end(src, start, ts, close_ends):
    """Index just past the declaration that begins at `start`. Brackets nest; strings and comments
    are skipped. A Go declaration, or a TS function/class/interface/enum, ends at the brace that
    closes it; anything else ends at a `;` or at a newline with nothing pending."""
    n, i, depth, braced = len(src), start, 0, False
    while i < n:
        c = src[i]
        two = src[i : i + 2]
        if two == "//":
            i = src.find("\n", i)
            i = n if i < 0 else i
            continue
        if two == "/*":
            j = src.find("*/", i + 2)
            i = n if j < 0 else j + 2
            continue
        if c in "\"'`":
            j = i + 1
            while j < n and src[j] != c and not (src[j] == "\n" and c != "`"):
                j += 2 if src[j] == "\\" and c != "`" else 1
            i = j + 1 if j < n and src[j] == c else j
            continue
        if c in "({[":
            depth += 1
            braced = braced or c == "{"
        elif c in ")}]":
            depth -= 1
            if depth <= 0 and c == "}" and braced and close_ends:
                return i + 1
        elif c == ";" and depth == 0 and ts:
            return i + 1
        elif c == "\n" and depth == 0:
            before = src[start:i].rstrip()
            after = src[i + 1 :].lstrip()
            cont = before.endswith(("=", ",", "|", "&", "(", "=>", "?", ":")) or after[:1] in ("|", "&", ".", "?", ":")
            if not cont and (not ts or braced or before):
                return i
        i += 1
    return n


def _go_decl(lines, symbol):
    recv, _, name = symbol.rpartition(".")
    name = re.escape(name)
    if recv:
        pat = rf"^func\s*\(\s*\w*\s*\*?{re.escape(recv)}(?:\[[^\]]*\])?\s*\)\s*{name}\b"
        pats = [pat]
    else:
        pats = [rf"^func\s+{name}\b", rf"^func\s*\([^)]*\)\s*{name}\b", rf"^type\s+{name}\b", rf"^(?:var|const)\s+{name}\b"]
    for pat in pats:
        for i, line in enumerate(lines):
            if re.match(pat, line):
                return i
    return None


def _ts_decl(lines, symbol):
    name = re.escape(symbol)
    kinds = r"(?:function\*?|const|let|class|abstract\s+class|interface|type|enum)"
    pats = [rf"^\s*export\s+(?:default\s+)?(?:async\s+)?{kinds}\s+{name}\b", rf"^\s*(?:async\s+)?{kinds}\s+{name}\b"]
    for pat in pats:
        for i, line in enumerate(lines):
            if re.match(pat, line):
                return i
    return None


def extract_symbol(root, spec):
    """(language, source) of the declaration named by `path#Symbol`, with its doc comment.
    Raises MirrorError saying why it cannot."""
    path, _, symbol = spec.partition("#")
    full = Path(root) / path.lstrip("/")
    ext = full.suffix.lower()
    if ext not in (".go", ".ts", ".tsx"):
        raise MirrorError(f"cannot extract symbols from a {ext or 'extensionless'} file (only .go, .ts, .tsx)")
    try:
        src = full.read_text(encoding="utf-8")
    except OSError:
        raise MirrorError("file does not exist")
    lines = src.splitlines()
    ts = ext != ".go"
    at = _ts_decl(lines, symbol) if ts else _go_decl(lines, symbol)
    if at is None:
        raise MirrorError(f"no declaration named {symbol} in the file")
    first = at
    if ts and first > 0 and lines[first - 1].rstrip().endswith("*/"):
        first -= 1
        while first > 0 and "/*" not in lines[first]:
            first -= 1
    else:
        while first > 0 and lines[first - 1].lstrip().startswith("//"):
            first -= 1
    offset = sum(len(l) + 1 for l in lines[:at])
    close_ends = not ts or bool(re.search(r"\b(?:function|class|interface|enum)\b", lines[at].split("=")[0]))
    end = _scan_end(src, offset, ts, close_ends)
    code = "\n".join(lines[first:at]) + ("\n" if first < at else "") + src[offset:end]
    return ("go" if not ts else ("tsx" if ext == ".tsx" else "ts")), code.rstrip("\n")


def mirror_specs(mirrors_text):
    """[(spec, path, symbol)] for each backticked `path#Symbol` entry, brace sets expanded."""
    out = []
    for raw in re.findall(r"`([^`]+)`", mirrors_text or ""):
        raw = raw.strip()
        if "#" not in raw or raw.startswith(SIBLING_PREFIX):
            continue
        path, _, symbol = raw.partition("#")
        for p in expand_braces(path):
            out.append((f"{p}#{symbol}", p, symbol))
    return out


def insert_mirror_code(body, root):
    """(body, warnings): `## Mirror code` inserted after `## Mirrors`, one fenced block per
    `path#Symbol`. A symbol that cannot be extracted is a warning, not an error."""
    sections = split_body_sections(body)
    names = [name for name, _ in sections]
    if "Mirrors" not in names or "Mirror code" in names:
        return body, []
    at = names.index("Mirrors")
    blocks, warns, seen = [], [], set()
    for spec, _path, _symbol in mirror_specs("\n".join(sections[at][1][1:])):
        if spec in seen:
            continue
        seen.add(spec)
        try:
            lang, code = extract_symbol(root, spec)
        except MirrorError as exc:
            warns.append(f"mirror `{spec}`: {exc}")
            continue
        blocks.append(f"### `{spec}`\n\n```{lang}\n{code}\n```")
    if not blocks:
        return body, warns
    new = ["## Mirror code", ""] + "\n\n".join(blocks).splitlines() + [""]
    sections.insert(at + 1, ["Mirror code", new])
    return join_body_sections(sections), warns


# --- contract refs -----------------------------------------------------------------------------

def _find_heading(heads, wanted, within=None):
    wanted = wanted.lower()
    pool = [h for h in heads if within is None or (within["start"] < h["start"] < within["end"] and h["level"] > within["level"])]
    exact = [h for h in pool if h["title"].lower() == wanted]
    return (exact or [h for h in pool if wanted in h["title"].lower()] or [None])[0]


def resolve_contract_ref(head_text, ref):
    """The text of plan-head subsections named by `A` or `A > B`, or None. `A` is a heading; `B`
    is a sub-heading of A, else the paragraph(s) of A whose first line mentions B."""
    lines = head_text.splitlines()
    heads = md_sections(head_text)
    parts = [p.strip() for p in ref.split(">") if p.strip()]
    if not parts:
        return None
    cur = _find_heading(heads, parts[0])
    if cur is None:
        return None
    for n, part in enumerate(parts[1:], 1):
        sub = _find_heading(heads, part, cur)
        if sub is not None:
            cur = sub
            continue
        if n != len(parts) - 1:
            return None
        body = lines[cur["start"] + 1 : cur["end"]]
        hits = [b for b in paragraph_blocks(body) if part.lower() in b[0].lower()]
        return "\n\n".join("\n".join(b) for b in hits) if hits else None
    return "\n".join(lines[cur["start"] : cur["end"]]).strip("\n")


def validate_contract_refs(body, head_text):
    """Verify every `Contract refs:` pointer in `## Contract` resolves in `head_text`, without
    copy-pasting the contract prose into the ticket body. Returns list of missing ref names."""
    sections = split_body_sections(body)
    missing = []
    for entry in sections:
        if entry[0] != "Contract":
            continue
        for line, fenced in zip(entry[1], fence_flags(entry[1])):
            match = None if fenced else CONTRACT_REFS_RE.match(line.strip())
            if not match:
                continue
            for ref in [r.strip() for r in match.group(1).split(";") if r.strip()]:
                if resolve_contract_ref(head_text, ref) is None:
                    missing.append(ref)
    return missing


def apply_contract_refs(body, head_text):
    """(body, missing): the `Contract refs:` line in `## Contract` replaced by the named plan-head
    subsections. `missing` lists refs that resolved to nothing."""
    sections = split_body_sections(body)
    missing = []
    for entry in sections:
        if entry[0] != "Contract":
            continue
        kept, copied = [], []
        for line, fenced in zip(entry[1], fence_flags(entry[1])):
            match = None if fenced else CONTRACT_REFS_RE.match(line.strip())
            if not match:
                kept.append(line)
                continue
            for ref in [r.strip() for r in match.group(1).split(";") if r.strip()]:
                text = resolve_contract_ref(head_text, ref)
                if text is None:
                    missing.append(ref)
                elif text not in copied:
                    copied.append(text)
        if copied:
            while kept and not kept[-1].strip():
                kept.pop()
            if len(kept) > 1:
                kept.append("")
            entry[1] = kept + "\n\n".join(copied).splitlines() + [""]
        else:
            entry[1] = kept
    return join_body_sections(sections), missing
