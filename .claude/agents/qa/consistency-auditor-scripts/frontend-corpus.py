#!/usr/bin/env python3
r"""Frontend corpus, budget, numeric and skill-name checks for the consistency-auditor (directions 1 to 5).

Run from the repository root: `python3 .claude/agents/qa/consistency-auditor-scripts/frontend-corpus.py`
It prints a `scanned ...` summary line, then each finding on its own line, or `0 findings`.

Directions:
1. Forward: every depth pointer in a frontend-*-rules skill (`webapp/docs/X.md#anchor` or
   `.claude/skills/<name>/SKILL.md#anchor`) resolves: the file exists and holds a heading whose
   GitHub slug equals the anchor.
2. Reverse: every `-> skill: <name> <IDs>` backlink in webapp/docs/ cites a rule that the skill
   still declares as `- **<ID>**`.
3. Budget: no preloaded skill body reaches 24,000 bytes, and no agent's `skills:` bodies sum to
   48,000 bytes. A body is the SKILL.md text after its frontmatter. These are the meta-harness gate's
   limits (SKL-38 and decision SKL Q3, `.claude/skills/meta-harness-authoring/scripts/measure_lib/skl.py`),
   so a file the gate accepts raises no BUDGET finding here. `shared-repo-tooling` and `quiet-app`
   (EX) are exempt from both: quiet-app is copied verbatim from its package, and shared-repo-tooling
   predates the ceilings. Per-agent sums leave them out, so an agent that preloads either loads more
   than its sum. The ceiling applies only to skills that some agent preloads; frontend-composition-rules
   and frontend-e2e-rules load on demand and are out of scope.
4. Numeric: (4a) a number that a skill rule line restates appears in the section that its own
   pointer names; (4b) every constant registered in the pinned-constant table (`PIN`) states one value in every file that
   carries it. Directions 1 and 2 prove only that an ID exists at both ends, so they cannot see a
   number that drifted while both IDs stayed correct; direction 4 can. PIN is empty today, because
   the frontend skills cite quiet's docs instead of restating constants. 4a is silent when no rule
   line carries both a unit number and a pointer. A silent direction 4 is a broken check only once
   PIN holds entries or a rule line restates a number next to its pointer. 4b is a spot check of a
   named registry, not a proof: grow PIN when a new cross-file constant appears.
5. Skill names: every skill name cited anywhere resolves to a real .claude/skills/<name>/SKILL.md
   (or a skill of a plugin under .claude/skills/<plugin>/skills/). Five citation shapes: a
   `skills:` frontmatter entry, prose `` `<name>` skill ``, the `skill:<name>` routing target, the
   qualified `<name>:<ID>` declaration and the `-> skill: <name> <IDs>` backlink. The scan covers all
   of .claude/agents/**, .claude/skills/*/SKILL.md, the root and package AGENTS.md and CLAUDE.md
   files, .claude/rules/, webapp/docs/, every services/<svc>/docs/ and docs/plans/.

Pragmas for direction 5, because its scan set holds files whose job is to quote dead names (the
rename table in `.claude/agents/README.md`, drift tickets, shipped plans):
- `<!-- skillname-ok -->` anywhere on a line exempts that line.
- `<!-- skillname-ok: file -->` alone on a line exempts the whole file. Match it by stripped
  equality, never by substring, because this file quotes both literals.

Behaviors that no script may change (each confirmed against the tree):
- ` - ` (em-dash), ` & ` and ` / ` each become a double hyphen in a slug: the character goes, both
  spaces stay (`List Operations - Nil Slice Gotcha` with an em-dash gives
  `list-operations--nil-slice-gotcha`).
- No flanking spaces means no hyphen: `Request/Response DTOs` gives `requestresponse-dtos`.
- Skip code fences, or a `#` comment line inside a fence counts as a heading (TESTING.md has one).
- A rule-ID regex must accept digits in the skill name: frontend-a11y-rules has a 1, and a
  `[a-z-]+` class skips its backlinks while it still reports success. Direction 5's class has no
  prefix, so it also matches backend-*, shared-* and dead names such as react-composition-patterns,
  playwright-coverage-check and repo-tooling.
- Direction 5's prose shape is `` `<name>` `` followed directly by whitespace and `skill`. A wider
  window turns agent names in sentences like "`frontend-builder` with this skill" into findings.
- A family label such as `**AP-\*** ` needs the `(?=\s)` lookahead to capture the escaped asterisk.
  Without it the label reads as `AP-` and every family backlink is a false finding.
- 4a compares numeric values, not value and unit, because a doc table can state a bare number
  under a unit column. 4b is the strict half.
- 4a checks a number only against the section that the line's own pointer names.
- `quiet:<path>#<anchor>` citations are prose, never a pointer, and the pointer pattern (`PTR`) cannot match them. They
  have no anchor check, because the harness CI job has no node_modules.
- Both direction-2 loops check that the skill file exists before they read it. A backlink to a
  renamed or missing skill is a REVERSE finding, not a FileNotFoundError.
- On a clean tree backend-corpus.py prints nothing, and the other three scripts print a summary
  line and `0 findings`. Each count in a summary line is a floor: a run that checks far fewer items
  than the last run has a broken regex, and that is a finding too.
- The frontend size-budget findings (`BUDGET` lines) must count 0. Add a pragma only where direction 5 truly trips.
- proto-remnants.py must read `0 findings`.

Seeded mismatches that verified the checks (each in a scratch copy, reverted after):
| Seed | Mutation | Expected |
| ID | append `-> skill: frontend-a11y-rules A-99` to `webapp/docs/A11Y-PATTERNS.md` | one REVERSE naming A-99 |
| Budget | pad the frontend-a11y-rules body to 24,000 bytes | one BUDGET for the skill, plus one for each agent pushed to 48,000 bytes |
| Skill name | misspell a cited skill name in a scanned file | one SKILLNAME with file:line and the closest real skill; directions 1 to 4 stay silent |
| Proto remnant | add an `@/proto-design-system` import to a webapp/src file | one `PROTO   PROTO-IMPORT` from proto-remnants.py |
| iOS forward | append -typo to the #3-layer-map anchor of ios-architecture-rules | two FORWARD findings from ios-corpus.py |
| iOS reverse | append `-> skill: ios-architecture-rules A-99` to `ios/docs/engineering/01-architecture.md` | one REVERSE naming A-99 |
| Missing skill | append `-> skill: <missing> S-1` to a services/core/docs file | one REVERSE "cites missing skill" from backend-corpus.py and one SKILLNAME from this script |
The numeric seed is dropped while PIN is empty. When PIN gains an entry, restore one.

In this file, `->` stands for the arrow character that the docs use.
"""

import re, pathlib, difflib
SK = pathlib.Path('.claude/skills'); AG = pathlib.Path('.claude/agents')
FE = sorted(SK.glob('frontend-*-rules/SKILL.md'))
S = '.claude/skills/'
def slug(h): return re.sub(r'[^a-z0-9 \-]', '', h.strip().lower()).replace(' ', '-')
def flat(t):                      # fold a skill's wrapped `- **ID** …` bullet onto one line
    o, b = [], None
    for l in t.split('\n'):
        if l.startswith('- **'):
            if b is not None: o.append(b)
            b = l
        elif b is not None and l.startswith('  '): b += ' ' + l.strip()
        else:
            if b is not None: o.append(b); b = None
            o.append(l)
    if b is not None: o.append(b)
    return o
def heads(p):                     # slug -> (line, level) for every heading outside a code fence
    s, f = {}, False
    for i, l in enumerate(p.read_text().split('\n'), 1):
        if l.lstrip().startswith('```'): f = not f; continue
        if f: continue
        m = re.match(r'^(#{1,6})\s+(.*)', l)
        if m: s.setdefault(slug(m.group(2)), (i, len(m.group(1))))
    return s
DOCS = {str(p): heads(p) for p in list(pathlib.Path('webapp/docs').glob('*.md')) +
        list(SK.glob('*/SKILL.md'))}
PTR = re.compile(r'((?:webapp/docs|\.claude/skills)/[\w./-]+\.md)#([a-z0-9-]+)')
out = []

# 1. forward - every frontend skill pointer resolves to a real heading
fwd = 0
for sk in FE:
    for doc, anc in PTR.findall(sk.read_text()):
        fwd += 1
        if not DOCS.get(doc, {}).get(anc):
            out.append(f"FORWARD  {sk.parent.name}: {doc}#{anc} does not resolve")

# 2. reverse - every doc backlink cites a rule the skill still declares
rev = 0
BL = re.compile(r'→ skill: (frontend-[a-z0-9-]+) ([^\n]+)')
for p in sorted(pathlib.Path('webapp/docs').glob('*.md')):
    for m in BL.finditer(p.read_text()):
        f = SK / m.group(1) / 'SKILL.md'
        if not f.exists(): out.append(f"REVERSE  {p.name} cites missing skill {m.group(1)}"); continue
        labs = {re.sub(r'\\', '', x).strip() for x in
                re.findall(r'^- \*\*(.+?)\*\*(?=\s)', f.read_text(), re.M)}
        low = {l.lower() for l in labs}
        for rid in [x.strip() for x in m.group(2).split(',')]:
            rev += 1
            if rid.startswith('('):                    # prose label, not a rule ID
                w = set(rid.strip('()').lower().split())
                if not any(w <= set(l.split()) or set(l.split()) <= w for l in low):
                    out.append(f"REVERSE  {p.name} cites label {rid}, no match in {m.group(1)}")
            elif rid not in labs:
                out.append(f"REVERSE  {p.name} cites {rid}, absent from {m.group(1)}")

# 3. budget - AC6 per preloaded skill, AC9 per agent; EX is excluded from both
EX = {'shared-repo-tooling', 'quiet-app'}; pre = {}
SKL = re.compile(r'^skills:\s*\[(.*?)\]\s*$', re.M)      # reused as direction 5's shape (a)
for a in sorted(AG.rglob('*.md')):
    m = SKL.search(a.read_text())
    if m: pre[a.stem] = [s.strip() for s in m.group(1).split(',') if s.strip()]
PLUG = {p.parent.name: p for p in SK.glob('*/skills/*/SKILL.md')}   # skills of a plugin in .claude/skills/<plugin>/ (quiet's)
BODY_MAX, PRELOAD_MAX = 24000, 48000                     # the gate's SKL-38 and SKL Q3 limits
def body_bytes(p):                                       # same split as measure_lib split_frontmatter
    t = p.read_text(encoding='utf-8', errors='replace')
    if t.startswith('---\n') and (e := t.find('\n---', 4)) != -1:
        a = t[e + 4:]; n = a.find('\n'); t = (a[n + 1:] if n != -1 else '').lstrip('\n')
    return len(t.encode('utf-8'))
sizes = {s: body_bytes(SK/s/'SKILL.md' if (SK/s/'SKILL.md').exists() else PLUG[s])
         for v in pre.values() for s in v if (SK/s/'SKILL.md').exists() or s in PLUG}
for s in sorted(sizes):
    if s not in EX and sizes[s] >= BODY_MAX:
        out.append(f"BUDGET   skill {s} body is {sizes[s]} B, limit < {BODY_MAX}")
for a in sorted(pre):
    t = sum(sizes.get(s, 0) for s in pre[a] if s not in EX)
    if t >= PRELOAD_MAX: out.append(f"BUDGET   agent {a} preloads {t} B, limit < {PRELOAD_MAX}")

# 4a. every number in a skill rule line appears in the section that line points at
UNIT = re.compile(r'((?:\d+(?:\.\d+)?\s*[/–-]\s*)*\d+(?:\.\d+)?)\s*(?:px|rem|em|ch|ms)\b')
RATIO = re.compile(r'(\d+(?:\.\d+)?):(\d+(?:\.\d+)?)'); ANY = re.compile(r'\d+(?:\.\d+)?')
def sk_nums(t):
    t = re.sub(r'`[^`]*`', ' ', t)                     # tokens/classes/CSS are not prose constants
    t = re.sub(r'\b[A-Z]{1,4}-\d+(?:\.\d+)*\b', ' ', t)             # rule-ID citations
    n = {float(x) for a, b in RATIO.findall(t) for x in (a, b)}
    for run in UNIT.findall(t): n |= {float(x) for x in re.split(r'[/–-]', run) if x.strip()}
    return n
def section(doc, anc):
    ln, lv = DOCS[doc][anc]; o = []
    for l in pathlib.Path(doc).read_text().split('\n')[ln:]:
        m = re.match(r'^(#{1,6})\s', l)
        if m and len(m.group(1)) <= lv: break
        o.append(l)
    return '\n'.join(o)
for sk in FE:
    for line in flat(sk.read_text()):
        m = re.match(r'^- \*\*(.+?)\*\*', line)
        if not m: continue
        p = PTR.search(line)
        if not p or not DOCS.get(p.group(1), {}).get(p.group(2)): continue
        have = {float(x) for x in ANY.findall(section(p.group(1), p.group(2)))}
        for n in sorted(sk_nums(line[:p.start()]) - have):
            out.append(f"NUMERIC  {sk.parent.name} {m.group(1)}: {n:g} absent from "
                       f"{p.group(1)}#{p.group(2)}")

# 4b. pinned constants - every file that restates one must state the same value
# quiet's docs are cited, not restated, so no constant lives in two places; grow this when one does
PIN = []
for label, exp, locs in PIN:
    seen = {}
    for path, rx in locs:
        if not pathlib.Path(path).exists():
            out.append(f"PINNED   {label}: {path} is missing"); continue
        seen.setdefault(path, set()).update(
            float(x) for g in re.findall(rx, pathlib.Path(path).read_text())
            for x in (g if isinstance(g, tuple) else (g,)))
    for path in sorted(seen):
        if not seen[path]: out.append(f"PINNED   {label}: locator matched nothing in {path}")
        elif seen[path] != exp:
            out.append(f"PINNED   {label}: {path} states {sorted(seen[path])}, "
                       f"authoritative is {sorted(exp)}")

# 5. skill names - every name cited in any shape resolves to a real .claude/skills/<name>/SKILL.md
REAL = {p.parent.name for p in SK.glob('*/SKILL.md')} | {p.parent.name for p in SK.glob('*/skills/*/SKILL.md')}
NM = r'[a-z][a-z0-9]*(?:-[a-z0-9]+)+'                    # digits required: frontend-a11y-rules
CITE = [re.compile(r'`(' + NM + r')`\s+skills?\b'),      # (b) `<name>` skill
        re.compile(r'\bskill:\s*(' + NM + r')\b'),       # (c)+(e) skill:<name>, → skill: <name>
        re.compile(r'\b(' + NM + r'):[A-Z]{1,4}-\d')]    # (d) <name>:<ID>
names = 0
for p in sorted(set(list(AG.rglob('*.md')) + list(SK.glob('*/SKILL.md')) +
                    [pathlib.Path(f) for f in
                     ('CLAUDE.md', 'AGENTS.md', 'webapp/AGENTS.md', 'webapp/CLAUDE.md')] +
                    list(pathlib.Path('services').glob('*/AGENTS.md')) +
                    list(pathlib.Path('.claude/rules').rglob('*.md')) +
                    [q for d in ('webapp/docs', 'docs/plans')
                     for q in pathlib.Path(d).glob('*.md')] +
                    list(pathlib.Path('services').glob('*/docs/*.md')))):
    if not p.is_file(): continue
    lines = p.read_text().split('\n')
    if any(l.strip() == '<!-- skillname-ok: file -->' for l in lines): continue
    for i, l in enumerate(lines, 1):
        if '<!-- skillname-ok -->' in l: continue
        cited = {n for c in CITE for n in c.findall(l)}
        fm = SKL.match(l)                                # (a) skills: [...] frontmatter
        if fm: cited |= {s.strip() for s in fm.group(1).split(',') if s.strip()}
        for n in sorted(cited):
            names += 1
            if n in REAL: continue
            near = difflib.get_close_matches(n, sorted(REAL), 1, 0.6)
            out.append("SKILLNAME {}:{} cites '{}': no .claude/skills/{}/SKILL.md{}".format(
                p, i, n, n, "; closest is " + near[0] if near else ""))

print(f"scanned {fwd} forward pointers, {rev} reverse rule-IDs, "
      f"{len(FE)} frontend skills, {len(pre)} agents, {names} skill-name citations")
print('\n'.join(out) if out else "0 findings")
