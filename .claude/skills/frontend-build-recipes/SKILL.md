---
name: frontend-build-recipes
description: Gives the build steps for one frontend lane, the cards of a slice that share a feature folder, in webapp/. It has one file for each card Shape (page, component, hook, e2e, fe-wiring, edit-existing), the audit checklist for Playwright specs, and the steps to fix review findings or a failing gate. Use when a test writer or a builder builds or fixes frontend cards.
---

# Frontend build recipes

This skill tells you how to build one frontend lane in `webapp/`. A card is an Aijira ticket that `plan-writer` wrote. The first line of the card names its Shape, for example `**Shape:** page`. The card fixes the component name, the props, the hook signature, the import paths, the selector contract and the files. If the card holds a skeleton of JavaScript XML (JSX) markup, use it as written.

A lane is the cards of one slice that share a feature folder under `webapp/src/`, or a standalone `e2e` card. `scripts/lanes --layer frontend` gives a lane first to `frontend-test-writer`, which writes TypeScript stubs and Playwright specs, and then to `frontend-builder`, which builds the UI and hooks. A lane key, such as `frontend-S3.L2`, works where a card key works.

The `## Acceptance` table of the card (`| AC | outcome | proven by |`) is your list of done items. Changed Playwright specs run in `scripts/gate frontend`. The full `npm run test:e2e` suite and `quiet-audit` stay manual steps for the user.

## Every lane

Do these steps for each lane. Your agent file says which steps are yours.

1. Run `scripts/card-start <lane key>`. It prints your task, the research files for the packages, each card in build order, and sets your write set. The write set is the packages of the lane (the whole subtree of each feature folder), the `## Files` list and the `## Extra files` list.
2. Read the `## Mirror code` blocks in each card, and copy their structure.
3. Read the Shape file for each Shape in the lane from "Shape files". Read no other Shape file, because the others do not apply to your lane.
4. Use the preloaded rule skills: `quiet-app`, `frontend-design-rules` and the skills that the card lists under `Rules:`. If a rule gives a `quiet:` pointer, open that path under `webapp/vendor/quiet/`.
5. For each quiet component that you use, read its source at `webapp/vendor/quiet/src/components/<group>/<Name>.tsx`. To check its props, go to the definition of the `@optimusfoundry/quiet` import with the Language Server Protocol (LSP) tool. Read no other component file in full, because the props are all that you need.
6. To find a symbol, use the LSP tool: go to the definition, find the references, or show the hover type. To find text, use `rg`. To find a file by name, use `find`.
7. Write a JSDoc comment only for a prop whose purpose the name does not show. The Comments rule in `webapp/AGENTS.md` gives the detail.
8. `frontend-test-writer` writes TypeScript stubs, MSW scenarios (when listed) and Playwright specs, checks them against `references/audit-checklist.md`, and runs `scripts/check --red --tests <names> <paths>` (or `scripts/check --red <paths>` for an `e2e` card with no test table).
9. `frontend-builder` implements the cards in order and runs `scripts/check <paths>` until it passes. If you wrote or changed a spec, check it against `references/audit-checklist.md` before you reply. `test-auditor` audits against the same list.
10. If `scripts/check` still fails after two fix attempts, stop and reply `FAILED <key>: <failing lines>`. `scripts/check` runs Biome, `tsc --noEmit` and `playwright test <specs> --list`, never a browser.
11. If a card has no file, signature, selector contract or decision that you need, stop and reply `CARD GAP <key>: <what is missing>`. If a card asks for work that its Shape cannot hold, reply `CARD GAP <key>` and name the missing card.
12. Reply `DONE <key>` with the files that you changed.

## Fix review findings

When your brief holds `ledger=<path>`, the lane audit found defects:

1. Run `scripts/ledger list <path> --open`. Each row holds an ID, a severity, a file and line, a rule and the finding.
2. Fix each `critical` row. For a finding on a Playwright spec or MSW handler, read `references/audit-checklist.md` first, so that the fix passes the next audit.
3. Run `scripts/check <all paths>` (or `scripts/check --red <all paths>` for `frontend-test-writer` on an `e2e` lane).
4. Run `scripts/ledger fixed <path> <ID> ...` with each row that you fixed. The auditor of each row checks it again.
5. If you disagree with a row, run `scripts/ledger dispute <path> <ID> <your reason>`. The auditor of the row reads the reason and decides. Do not leave a `critical` row open, because `scripts/lanes` then sends the lane back to you.

## Shape files

Each Shape has its own file, so that you read only the text for your card. Read one file, by the Shape of the card or by your task:

- If the Shape is `page`, read `references/shapes/page.md`.
- If the Shape is `component`, read `references/shapes/component.md`.
- If the Shape is `e2e`, read `references/shapes/e2e.md`.
- If the Shape is `edit-existing`, read `references/shapes/edit-existing.md`.
- If the Shape is `hook` or `fe-wiring`, use its section in this file.
- If a Playwright spec fails in `scripts/gate frontend` or a user reports a red spec, read `references/shapes/fix-failing-spec.md`.
- If a run of `scripts/gate` reports a lint, format or type failure, read `references/shapes/fix-failing-gate.md`.

Other reference files:

- If you write or review Playwright specs, read `references/audit-checklist.md`.
- If you build or audit a quiet product theme, read `references/theme-pair.md`.
- If you are `frontend-supervisor` and you commit or ship a slice, read `references/slice-ship.md`.

## Shape: hook

1. Make sure that no hook with the same job exists. Run `ls webapp/src/hooks/`.
2. Write the hook as `webapp/src/hooks/use<Verb><Noun>.ts`. Copy the mirror, `useGetAPIKeys.ts`.
3. Take the response types from the card. Put them in `webapp/src/types/api.types.ts`.
4. Use `use()` to read a promise or a context. Use the React 19 patterns, not the legacy ones.

## Shape: fe-wiring

A fe-wiring card connects pieces that are complete: the route tree, the handlers index (`e2e/handlers/index.ts`) and the navigation entries.

1. Find the references of the symbol that you extend with the LSP tool.
2. Edit only the lines that the card names.

## Gotchas

- The design system is quiet. Use only quiet components and `--q-*` tokens. The design-system imports and the `--space-N` style variables from the time of the old design system are retired.
- The quiet plugin holds `quiet-app`, at `.claude/skills/quiet/skills/quiet-app/SKILL.md`, not in `.claude/skills/quiet-app/`.
- Run `scripts/check` to check lint, types and `playwright test --list` only. A pass does not prove that a Playwright spec passes in a browser; `scripts/gate frontend` runs the changed specs.
