---
name: frontend-page-rules
description: "Gives the page rules of the webapp, each with a stable ID to cite. The rules cover the layout for the job of the user, the page header, sections, containers, grid splits and the heading ladder. They also cover the loading, empty and error states. Use when a task builds or reviews a webapp route, page or tab."
---

# Frontend page rules

This skill holds the page rules of the webapp. The webapp uses quiet (`@optimusfoundry/quiet`), a design system of React components and `--q-*` CSS tokens. `quiet-app` (the quiet procedure skill) holds the order of work in "Lay out a screen". This skill holds the rules that you cite.

Use the rules in this way:

- Each rule is one bullet with an ID. Other files cite a rule as `frontend-page-rules:<ID>`.
- A `quiet:<path>` citation names a file in `webapp/vendor/quiet/`. If you need its table or recipe, read the cited section.
- For the template page patterns (`AsyncList`, gating and `useNotify`), read `webapp/docs/TEMPLATE-PATTERNS.md`.
- When you flag a violation, cite the rule ID first, for example `PL-2: route wrapped in PageShell`.

## Gotchas

These corrections come from earlier work in this template:

- A `Table` has its own loading rows. Do not use them for a first load. Rule S-2 asks for the Hinzel loader.
- A route that adds `PageShell` doubles the padding of the shell. The `consistency-auditor` agent reports this drift.

## Rules

Apply these rules to every webapp route, page and tab:

- **PL-2** A product route renders inside the one Layout `<main>`, which owns the padding and the maximum width (`frontend-design-rules:SP-5`). The Topbar title opens the route and is its `h1`, so a list or index page has no `PageHero`. A detail page adds one `PageHero size="md" ruled={false}`, with `as="h2"` and a class that sets its padding to zero. Do not wrap the route in `PageShell` or `Container`, because the shell already pads it. Only public pages use `PageShell narrow as="main"`.
  Source: `quiet:docs/guidelines/layouts.md#app-shell`.
- **PL-3** A section is a heading plus its content. Start it with `SectionHeader size="sm" as="h2"`. The ink top rule of the header is the divider, so add no other divider. Put blocks `--q-space-block` apart, and put the destructive section last.
  Source: `quiet:docs/guidelines/sections.md#section-headings`.
- **PL-4** Place page blocks on `Grid columns={12}` with `Col span`. Use only the splits 12, 8+4, 6+6, 4+4+4 and 9+3. Four `Col span={3}` blocks hold key performance indicator (KPI) cards. Set `rowGap` equal to `gap`. Do not use a 7+5 split or a percent width, because they fall off the grid.
  Source: `quiet:docs/guidelines/grid.md#allowed-splits`.
- **PL-5** Use `Grid` for page blocks and `Stack` for the flow inside one block. A nav, list or inspector column is a fixed pane of 240, 200, 360, 400 or 640px, not a `Col`. A pane keeps its width when the grid changes.
  Source: `quiet:docs/guidelines/grid.md#pane-or-grid`.
- **PL-6** Show 2 to 4 peer views of one object as `Tabs` under the `PageHero`. Do not nest tabs or put a section nav next to tabs, because the page then has two navigation levels. If the object has more than 4 groups, use the Settings layout.
  Source: `quiet:docs/guidelines/sections.md#long-pages-scroll-tabs-or-nav`.
- **Page header** A detail page has one `PageHero size="md"` with the title, a one-line intro and actions with one primary. Do not give it an eyebrow or `accent`, because the accent color is punctuation only. Show a status, a plan or a count as a `Badge`, and set `trimTrailingPeriod` on the copy. Write labels in sentence case, not in capital letters. Put one page-wide status `Alert` or `Banner` directly under the header.
  Source: `quiet:docs/guidelines/sections.md#section-types`.
- **C-1** Choose the layout for the job of the user (`quiet-app` step 2), at the dimensions of that layout. If a page fits no layout, make it two pages. Signed-out pages sit outside the shell.
  Source: `quiet:docs/guidelines/layouts.md#choosing`.
- **C-5** Give each route one `<h1>`: the Topbar title, or the `PageHero` on a route with no Topbar. Use `<h2>` for each section and `<h3>` for each panel. The `as` prop sets the level from the outline, and the role sets the size. Do not skip a level to get a size, because screen readers move through a page by heading level.
  Source: `quiet:docs/guidelines/typography.md#hierarchy`.
- **C-9** Use one collapse point. `SidebarProvider breakpoint={720}` swaps the `Sidebar` for its drawer. A `Grid` stacks by its own width (`spanMd`, `spanSm`). Panes become routes or `Drawer` components.
  Source: `quiet:docs/guidelines/grid.md#responsive`.
- **S-1** Design the loading, empty and error states of each data block (`quiet-app` step 8). The component supplies the hover, focus, disabled and selected states.
  Source for S-1 to S-3: `quiet:docs/guidelines/components.md#waiting-empty-error`.
- **S-2** Show the first load of a page, tab, pane, panel or list with the Hinzel mascot loader. The loader is `HinzelBlockLoader`, or `HinzelLoader` in an `AsyncList` fallback. Do not use a `Skeleton` or a generic spinner for a first load, because this app overrides quiet here. Use a `Skeleton` only for one value inside a view that already shows its data. A busy control is `Button loading`, and a long job shows `Progress`.
- **S-3** Two empty states exist. If nothing exists yet, show `EmptyState` with one Create action. If a filter hides every item, show `EmptyState` with Clear filters. Center only an `EmptyState`, because other content reads from the left edge.
- **S-4** Show each error at exactly one scope. The scopes are a field `error`, a block `Alert` with a retry, a page `Banner` and a toast for an action of the user. Say what happened and what to do next. Do not show a status code, because the user cannot act on it.
  Source: `quiet:docs/guidelines/components.md#feedback-channel`.
