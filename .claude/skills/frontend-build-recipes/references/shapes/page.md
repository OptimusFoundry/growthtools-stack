# Shape: page

A page card builds new routes, pages, forms and tabs. You compose quiet components in the fixed order of the page: shell, heading, section and empty state. You do not design new components.

The words in this file have these meanings. A card is an Aijira ticket that names one Shape and lists the files to write. A Shape is a kind of card, such as `page` or `e2e`, with its own build steps. quiet is the design system, vendored in `webapp/vendor/quiet/`. The supervisor (`frontend-supervisor`) dispatches the builders and runs the gate, `scripts/gate frontend`. A rule ID such as FC-5 or PL-2 points to a rule in a preloaded frontend rule skill.

## Procedure

1. If the card holds a JavaScript XML (JSX) shell, use it. If not, take the shell from `PAGE-TEMPLATES.md`.
2. If the card does not give the props of a quiet component, use the Language Server Protocol (LSP) tool. Go to the definition of the component. Its `.tsx` source shows the props.
3. Make sure that the hook that the card names exists. Run `ls webapp/src/hooks/`. If the hook does not exist, reply `CARD GAP`, the builder reply that names a missing piece of the card. Do not write a hook that the card does not give, because another card owns that hook.
4. If the screen layout changes, read "Lay out a screen" in `.claude/skills/quiet/skills/quiet-app/SKILL.md` first. Then read the rule skills. If `webapp/docs/TEMPLATE-PATTERNS.md` exists, read it next.
5. Before you write JSX, load `frontend-composition-rules`. Its rules apply to every route file.
6. Choose the layout. If the page matches a template in `PAGE-TEMPLATES.md`, copy that template, rename it and connect the data. If no template matches, choose the layout for the job of the user (`quiet-app` "Lay out a screen", C-1).
7. If the page has a state with no data, add `<EmptyState icon={<AppIcon icon={X} size="2xl" />} title description actions />`. The `icon` prop is a JSX node, not a string. Give an icon in every empty state, because the quiet empty-state pattern needs one.
8. Put a new route in `webapp/src/routes/<route-name>.tsx`. If the styles need more than tokens, add `<route-name>.module.scss`. Add no `.page` padding class at route level, because Layout's `<main>` gives the padding.
9. If the page has 2 or more subcomponents, put it in `webapp/src/features/<feature>/components/<PageName>/component.tsx`. The route then imports it.
10. If the page needs a new component that the plan does not have, reply `CARD GAP`. A `component` card, which `frontend-builder` builds, adds new components.

## Composition rules for route files

`frontend-composition-rules` owns the rules for route files. This list is a short checklist of them. If a rule is not clear, read the skill:

- Do not nest ternaries more than 2 levels deep, because deep nesting is hard to read and review.
- Do not copy `timeAgo`, `truncate` or `STATUS_LABELS` into a route, because a copy drifts from the shared helper.
- Do not hardcode a string that the user sees, because shared copy belongs in one place.
- Do not wire a delete with `useState<string | null>` and a `<Dialog>`. Use `useConfirmableDelete`, because it already holds the confirm state and the error path.
- Use shells with slots and custom hooks, for example `useConfirmableDelete` and `useFilterCounts`.
- Put a `*_STATUS_META` configuration next to its type.
- If a sibling route does a similar job, move the shared shell into one place. Then use it, and add no second copy.

## Invariants

Each invariant has a rule ID that a review can cite:

- Shell: PL-2, PL-3, PL-5 (`frontend-page-rules`).
  - A product route renders inside Layout's `<main>`, which sets the padding and the maximum width (SP-5). The route opens with the Topbar title, which is the `h1` of the route.
  - A list or index page adds no `PageHero`.
  - A detail page adds one `PageHero size="md" ruled={false} as="h2"` and the class that sets the padding to zero. It has no eyebrow and no `accent`.
  - Blocks sit on `Grid` and `Col`. `Stack` is for flow inside one block only.
  - A `<Topbar>` stays a sibling before the page.
  - `PageShell narrow as="main"` is only for public pages outside the shell.
  - Do not use an animated `PageShell`, a motion wrapper or a bare `<div>` as the shell. Do not set your own page `max-width` or padding. Layout's `<main>` owns both.
- Page header: `PageHero` (J-3 in `frontend-design-rules`, and "Page header" in `frontend-page-rules`).
- Section heading: `SectionHeader size="sm" as="h2"` (PL-3, C-5). Its ink top rule is the divider, so add no `<Divider />`.
- Form layout: one column, aligned left, with a maximum width of `var(--q-w-form)` (R-4.2 in `frontend-recipe-rules`).
  - Fields use `Stack gap="md"` between fields, `gap="lg"` between groups and `gap="xl"` between sections.
  - The save row is `Stack direction="row" gap="xs" justify="end"` at the bottom.
- Text and fields use quiet components, not raw HTML: FC-7. Rest props go on a native wrapper element: FC-6.
- Template helpers: feedback is `useNotify()`, icons are `AppIcon`, and links are `Button href` or `Link`, which `linkComponent` routes (FC-5).

## Anti-patterns

Do not use these patterns:

- `PageShell` or `Container` in a product route. Layout's `<main>` owns the padding and the width (PL-2).
- `color="secondary"` on a page title. Use `color="muted"`.
- A title or accent that ends in a period without `trimTrailingPeriod`. quiet adds its own period.
- The retired banner-center hook. Send toasts through `useNotify()`.

## Checklist

Before you reply, make sure that each item is true:

- The layout fits the job of the user, and it matches a shape in `PAGE-TEMPLATES.md` where one fits.
- A product route has no `PageShell` or `Container`. A public page uses `PageShell narrow as="main"`.
- A list or index page has only the Topbar title and actions, with no `PageHero`. A detail page has one `PageHero`. Labels are in sentence case.
- Sections use `SectionHeader`, blocks use `Grid` and `Col`, and there is no `<Divider />`.
- Empty states use `EmptyState` with an `AppIcon`. There is no raw `<h*>`, `<p>` or `<strong>`.
- A form has one column, `TextField` with `label`, `helperText` and `error`, and the save row at the bottom right.
- `id`, `data-*` and `aria-*` are on a native wrapper element where quiet drops them.
- Toasts come from `useNotify()`, icons from `AppIcon`, and links from `Button href` or `Link`.
- Before your reply, you ran `scripts/check <folder>` and it passed. It runs the lint and the type check.
