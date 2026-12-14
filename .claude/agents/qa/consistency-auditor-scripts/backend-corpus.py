#!/usr/bin/env python3
r"""Backend corpus check for the consistency-auditor (directions 1 and 2).

Run from the repository root: `python3 .claude/agents/qa/consistency-auditor-scripts/backend-corpus.py`
Each printed line is one finding. A clean tree prints nothing; this script has no summary line.

1. Forward: every `DOC.md#anchor` pointer in a backend-*-rules skill resolves to a heading of a
   `services/<svc>/docs/` file, compared by GitHub heading slug.
2. Reverse: every `-> skill: <name> <IDs>` backlink in a `services/<svc>/docs/` file cites a rule ID
   that the skill still declares as **<ID>**.

Before you change this script, read "Behaviors that no script may change" in `frontend-corpus.py`.
"""

import re, pathlib
def slug(h):                     # GitHub heading-slug
    return re.sub(r'[^a-z0-9 \-]', '', h.strip().lower()).replace(' ', '-')
docs = {}
for p in sorted(pathlib.Path('services').glob('*/docs/*.md')):   # every service's docs
    fence = False; s = docs.setdefault(p.name, {})
    for i, l in enumerate(p.read_text().splitlines(), 1):
        if l.lstrip().startswith('```'): fence = not fence; continue   # skip code fences
        if fence: continue
        m = re.match(r'^#{1,6}\s+(.*)', l)
        if m: s.setdefault(slug(m.group(1)), (i, m.group(1)))
for sk in sorted(pathlib.Path('.claude/skills').glob('backend-*-rules/SKILL.md')):
    for doc, anc in re.findall(r'([A-Z_]+[A-Z_\-]*\.md)#([a-z0-9\-]+)', sk.read_text()):
        if not docs.get(doc, {}).get(anc):
            print(f"FORWARD  {sk.parent.name}: {doc}#{anc} does not resolve")
for p in sorted(pathlib.Path('services').glob('*/docs/*.md')):
    for m in re.finditer(r'→ skill: (backend-[a-z\-]+) ([A-Z]+-[0-9]+(?:, ?[A-Z]+-[0-9]+)*)', p.read_text()):
        f = pathlib.Path('.claude/skills')/m.group(1)/'SKILL.md'
        if not f.exists(): print(f"REVERSE  {p.name} cites missing skill {m.group(1)}"); continue
        body = f.read_text()
        for rid in [x.strip() for x in m.group(2).split(',')]:
            if not re.search(rf'\*\*{re.escape(rid)}\*\*', body):
                print(f"REVERSE  {p.name} cites {rid}, absent from {m.group(1)}")
