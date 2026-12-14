#!/usr/bin/env python3
r"""iOS corpus check for the consistency-auditor (directions 1 and 2).

Run from the repository root: `python3 .claude/agents/qa/consistency-auditor-scripts/ios-corpus.py`
It prints a `scanned ...` summary line, then each finding, or `0 findings`.

1. Forward: every `-> ios/docs/engineering/X.md#anchor` or `-> CLAUDE.md#anchor` pointer in an
   ios-*-rules skill resolves to a heading.
2. Reverse: every `-> skill: ios-<name> <IDs>` backlink in those docs cites a rule ID that the
   skill still declares. No doc carries such a backlink today, so a 0 there means nothing was
   checked, not that the corpus is clean.

Skill-name citations of ios-*-rules need no scan here: direction 5 of frontend-corpus.py already
covers every place that cites one. The notes in frontend-corpus.py apply to this script too.
A missing CLAUDE.md (as in the harness repository) is skipped: pointers to it are neither counted
nor reported.
"""

import re, pathlib
def slug(h): return re.sub(r'[^a-z0-9 \-]', '', h.strip().lower()).replace(' ', '-')
docs = {}
for p in sorted(pathlib.Path('ios/docs/engineering').glob('*.md')):
    fence = False; s = {}
    for i, l in enumerate(p.read_text().splitlines(), 1):
        if l.lstrip().startswith('```'): fence = not fence; continue
        if fence: continue
        m = re.match(r'^#{1,6}\s+(.*)', l)
        if m: s.setdefault(slug(m.group(1)), (i, m.group(1)))
    docs[f'ios/docs/engineering/{p.name}'] = s
for p in [q for q in [pathlib.Path('CLAUDE.md')] if q.exists()]:
    fence = False; s = {}
    for i, l in enumerate(p.read_text().splitlines(), 1):
        if l.lstrip().startswith('```'): fence = not fence; continue
        if fence: continue
        m = re.match(r'^#{1,6}\s+(.*)', l)
        if m: s.setdefault(slug(m.group(1)), (i, m.group(1)))
    docs[p.name] = s

# 1. forward - every ios-*-rules pointer resolves to a real heading
PTR = re.compile(r'→ `?(ios/docs/engineering/[\w.\-]+\.md|CLAUDE\.md)#([a-z0-9\-]+)')
fwd, out = 0, []
for sk in sorted(pathlib.Path('.claude/skills').glob('ios-*-rules/SKILL.md')):
    for doc, anc in PTR.findall(sk.read_text()):
        if doc == 'CLAUDE.md' and doc not in docs: continue   # missing CLAUDE.md: skip its pointers
        fwd += 1
        if not docs.get(doc, {}).get(anc):
            out.append(f"FORWARD  {sk.parent.name}: {doc}#{anc} does not resolve")

# 2. reverse - every doc backlink cites a rule the skill still declares
rev = 0
SK = pathlib.Path('.claude/skills')
BL = re.compile(r'→ skill: (ios-[a-z\-]+) ([^\n]+)')
ids_cache = {}
for docname in docs:
    p = pathlib.Path(docname)
    for m in BL.finditer(p.read_text()):
        skname, idlist = m.group(1), m.group(2)
        f = SK / skname / 'SKILL.md'
        if not f.exists():
            out.append(f"REVERSE  {p} cites missing skill {skname}"); continue
        if skname not in ids_cache:
            ids_cache[skname] = set(re.findall(r'\*\*([A-Z]+-\d+)\*\*', f.read_text()))
        for rid in [x.strip() for x in idlist.split(',')]:
            rev += 1
            if rid not in ids_cache[skname]:
                out.append(f"REVERSE  {p} cites {rid}, absent from {skname}")

print(f"scanned {fwd} forward pointers, {rev} reverse rule-IDs, across {len(docs)} source docs")
print('\n'.join(out) if out else "0 findings")
