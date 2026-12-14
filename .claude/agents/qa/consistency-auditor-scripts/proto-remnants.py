#!/usr/bin/env python3
r"""Proto remnants check for the consistency-auditor (Frontend group, "No Proto remnants").

A Proto remnant is code or text left from Proto, the design system that quiet replaced.

Run from the repository root: `python3 .claude/agents/qa/consistency-auditor-scripts/proto-remnants.py`
It walks every text file under the root with the standard library only. A label fires only under
its path prefix (webapp/ for the CSS variable, theme-name and toast-locator labels, the whole
repository for the rest). The exception registry (`EXC`) maps a path glob to the labels
allowed there. It is the only place that grants an exception. Each `PROTO` line is one
finding. A clean tree prints a summary line and `0 findings`.
"""

import os, re, fnmatch
SKIP = {'.git', 'node_modules', 'dist', 'playwright-report', 'test-results'}
SKIP_PATHS = {'.claude/worktrees', 'webapp/vendor'}  # sibling checkouts; read-only vendored quiet
ALL = 'all'
LABELS = [                               # (label, pattern, path prefix it applies under)
 ('PROTO-IMPORT', r'@/proto-design-system', ''),
 ('PROTO-PKG', r'(?<!@/)proto-design-system', ''),        # the @/ form is PROTO-IMPORT's
 ('PROTO-VAR', r'--(?:color|space|font|line-height|letter-spacing|border-width|radius|shadow'
               r'|duration|ease|z|max-width|page)-', 'webapp/'),
 ('PROTO-BANNER', r'BannerCenter', ''),
 ('PROTO-TOKENS', r'design-tokens', ''),
 ('PROTO-FONT', r'Fraunces', ''),
 ('PROTO-THEMEGRID', r'ThemeSwitcherGrid', ''),
 ('PROTO-THEMEKEY', r'proto-theme', ''),
 ('PROTO-THEMENAME', r'["\'](?:paper|carbon)["\']', 'webapp/'),
 ('PROTO-TOASTLOC', r'output\[aria-live|locator\(["\']output["\']', 'webapp/'),
 ('PROTO-STORYBOOK', r'ui\.protoapp\.xyz', ''),
]
LABELS = [(l, re.compile(p), s) for l, p, s in LABELS]
EXC = {                                  # path glob -> labels allowed there
 'webapp/src/lib/migrateTheme.ts': {'PROTO-THEMEKEY', 'PROTO-THEMENAME'},
 'webapp/e2e/shell.spec.ts': {'PROTO-THEMEKEY', 'PROTO-THEMENAME'},
 'webapp/.stylelintrc.json': {'PROTO-VAR'},
 'webapp/docs/scss-validation-setup.md': {'PROTO-VAR'},
 'webapp/src/routes/api-keys.tsx': {'PROTO-THEMENAME'},
 '.claude/skills/frontend-e2e-rules/SKILL.md': {'PROTO-THEMEKEY'},
 'README.md': {'PROTO-STORYBOOK'},
 'docs/design-system-migration.md': ALL,
 'docs/briefs/*': ALL,
 'docs/plans/*': ALL,
 'docs/superpowers/*': ALL,
 'landing/*': {'PROTO-VAR'},
 'help-docs/*': {'PROTO-VAR'},
 'ios/*': {'PROTO-FONT', 'PROTO-TOKENS'},
 'mockups/*': {'PROTO-FONT', 'PROTO-TOKENS'},
 '.claude/agents/engineering/ios/*': {'PROTO-FONT', 'PROTO-TOKENS'},
 '.claude/skills/ios-*/*': {'PROTO-FONT', 'PROTO-TOKENS'},
 '.claude/agents/qa/consistency-auditor.md': ALL,
 '.claude/agents/qa/consistency-auditor-scripts/*': ALL,
}
def allowed(path, label):
    return any(fnmatch.fnmatch(path, g) and (labs == ALL or label in labs) for g, labs in EXC.items())
files, out = 0, []
for root, dirs, names in os.walk('.'):
    rel = os.path.relpath(root, '.').replace(os.sep, '/')
    rel = '' if rel == '.' else rel + '/'
    dirs[:] = sorted(d for d in dirs if d not in SKIP and rel + d not in SKIP_PATHS)
    for n in sorted(names):
        path = rel + n
        try: data = open(path, 'rb').read()
        except OSError: continue
        if b'\0' in data[:8192]: continue                 # binary
        files += 1
        for i, line in enumerate(data.decode('utf-8', 'replace').split('\n'), 1):
            for label, rx, scope in LABELS:
                if path.startswith(scope) and rx.search(line) and not allowed(path, label):
                    out.append(f"PROTO   {label} {path}:{i}")
print(f"scanned {files} files, {len(out)} matches")
print('\n'.join(out) if out else "0 findings")
