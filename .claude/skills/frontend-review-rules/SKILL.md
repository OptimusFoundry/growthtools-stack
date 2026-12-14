---
name: frontend-review-rules
description: "Gives the review rules of the webapp UI. They cover the quiet screen checklist, the self-audit before review, the sweep for a reviewer and the named anti-patterns that a finding cites. Use when a task reviews webapp UI or audits it for drift from the quiet design rules."
---

# Frontend review rules

This skill holds the review rules of the webapp UI. It names what is wrong and what each problem is called. The webapp uses quiet (`@optimusfoundry/quiet`), a design system of React components and `--q-*` CSS tokens.

Use the rules in this way:

- Each rule is one bullet with an ID. Other files cite a rule as `frontend-review-rules:<ID>`.
- A `quiet:<path>` citation names a file in `webapp/vendor/quiet/`. For the full list of an item, read the cited section.
- Molten is the accent color `--q-accent`. The Hinzel loader is the mascot loader of this app. A squint test views the screen out of focus to find the one lead block.
- When you flag a violation, cite the rule ID first, for example `AP-15: a card with a shadow at rest`.

## Gotchas

These corrections come from earlier work in this template:

- `quiet-audit` comes from the installed quiet package, and `webapp/package-lock.json` pins its version. Run the installed binary, so that no other version downloads.
- A screen passes only in both themes and at both widths. A check in one theme at 1280px misses most drift.

## Rules

Apply these rules to every review of webapp UI:

- **V-1** The checklist is the rubric. Run it on every new or changed screen in the `foundry` and `foundry-dark` themes, at 1280px and at 390px wide. Each item is yes, or it carries a one-line reason. Give no score.
  Source: `quiet:docs/guidelines/checklist.md`.
- **V-10** Before you ask for a review, audit your own work as in "Before you finish" of `quiet-app` (the quiet procedure skill). First, run `./node_modules/.bin/quiet-audit <url> --width 1280,390 --theme foundry,foundry-dark` in `webapp/` and get a clean result. Then do a keyboard-only pass, a squint test for one lead block, a theme swap and a resize to 390px. Fix each failure, and do not only note it.
  Source: `quiet:docs/guidelines/checklist.md`.
- **V-13** To review the work of someone else, do these checks in order. Confirm that the checklist is present, and sample three deviations. Do a squint test, press Tab one time, resize to 390px and toggle the theme. Read the first screen aloud. Go deep only on what these checks find.
  Source: `quiet:docs/guidelines/checklist.md`.
- **AP-\*** Cite an anti-pattern by its number from this list:
  - AP-1: a second `h1`, or a 40px heading in the page.
  - AP-2: a card in a card, or a panel around a table.
  - AP-3: a 12px, 20px or 28px gap, or a margin on a quiet component.
  - AP-4: molten as a fill, as a button or as a second accent.
  - AP-5: a hairline under a `SectionHeader`.
  - AP-6: stacked `Alert` components.
  - AP-7: an off-grid split, such as 7+5 or a percent width, or a `Grid` with no `rowGap`.
  - AP-8: a modal, menu, tabs, table or chart built by hand.
  - AP-9: blocks of equal weight with no lead.
  - AP-10: a raw color (hex, `rgb()` or a named color) or a `font-size` in a screen.
  - AP-11: centered paragraphs, or sans text in capital letters.
  - AP-12: banned words, "OK" or "Submit" labels, exclamation marks or emoji.
  - AP-13: a `Skeleton`, the loading rows of a `Table` or a generic spinner where a block loads, in place of the Hinzel loader.
  - AP-14: a toast for a message that the user must acknowledge.
  - AP-15: a shadow on a surface at rest, or bounce and ambient motion.
  Source: `quiet:docs/guidelines/checklist.md`.
- **Auto-blocks** The repo-specific auto-blocks are nested render ternaries, inline strings, `timeAgo` or `truncate` copies in a page, and delete dialogs wired by hand. The red flag table in `frontend-composition-rules` lists them. Cite that table, and do not copy it, so that each red flag has one source. `→ .claude/skills/frontend-composition-rules/SKILL.md#red-flags-auto-block-in-review`.
