---
name: frontend-design-rules
description: "Gives the core quiet design rules of the webapp, each with a stable ID to cite. They cover job-token gaps, density, the eight type roles, ink, gray and molten color roles and one primary action per view. They also cover fonts and file conventions. Use when a task builds, styles, themes or reviews webapp UI, or for a design review. Not for page layout (use frontend-page-rules)."
---

# Frontend design rules

This skill holds the core design rules of the webapp. The webapp uses quiet (`@optimusfoundry/quiet`), a design system of React components and `--q-*` CSS tokens. These components and tokens are the whole design vocabulary of a screen. `quiet-app` (the quiet procedure skill) holds the procedure: the read order, the steps to lay out a screen and the checks before you finish. This skill holds the rules that you cite, and the places where this template differs from quiet.

Use the rules in this way:

- Each rule is one bullet with an ID. Other files cite a rule as `frontend-design-rules:<ID>`.
- A `quiet:<path>` citation names a file in `webapp/vendor/quiet/`. If you need its table or an exact value, read the cited section.
- Take component props from the vendored `.tsx` source file of the component.
- When you flag a violation, cite the rule ID first, for example `J-1: a raw 20px gap`.

These terms have a special meaning in the rules:

- A job token is a spacing token named for its job, such as `--q-space-field`. Its value changes with the density.
- Ink is the foreground color `--q-fg`. Molten is the accent color `--q-accent`.
- An eyebrow is a small label on top of a title.
- The Hinzel loader is the mascot loader of this app.

## Gotchas

These corrections come from earlier work in this template:

- The `quiet:` files are vendored in `webapp/vendor/quiet/`, so you can read them before `npm install`.
- This template overrides quiet in some places. For example, the first load of a block shows the Hinzel mascot loader, not a `Skeleton`. The rule is `frontend-page-rules:S-2`.

## Rules

Apply these rules to every webapp screen and component:

- **J-1** Set every gap with a job token: inline, stack, field, card-pad, card-gap, block, section or page-x (`--q-space-*`, `--q-grid-gutter`). Do not use a raw spacing step, a margin on a quiet component or a marketing gap. The job tokens follow the density, and raw values do not.
  Source: `quiet:docs/guidelines/spacing.md#job-tokens`.
- **J-2** Color text by its role. Use `--q-fg` for headings and values, `--q-fg-body` for paragraphs and `--q-fg-muted` for secondary text. Use `--q-fg-subtle` only for decoration, because its contrast is too low for text under the Web Content Accessibility Guidelines (WCAG). Show emphasis with a type role, not with a color.
  Source: `quiet:docs/guidelines/foundations.md#the-ladder`.
- **J-3** Set each of the eight type roles with a component prop of `PageHero`, `SectionHeader`, `Text` or `StatCard`. Do not set `font-size` by hand, because the role sets the size. The heading level follows the outline, and the size follows the role. On product screens, do not use the `accent` italic or bold body text, because they compete with the headings. Write labels in sentence case.
  Source: `quiet:docs/guidelines/typography.md#roles-app`.
- **J-5** Render products at `density="app"`, or at `compact` for a dense admin screen. Use one density for each surface. Do not use marketing gaps or marketing sizes in the app, because they belong to the marketing density.
  Source: `quiet:docs/guidelines/foundations.md#density`.
- **J-6** Give each view one primary `Button`, which is ink. Do not put eyebrows on product screens, because a status or a count belongs in a `Badge`. Use molten only as punctuation: the title period or one status mark. A second molten mark competes with the one lead of the page.
  Source: `quiet:docs/guidelines/foundations.md#the-molten-rule`.
- **T-1** Use two font families, `--q-font-sans` and `--q-font-mono`. Use mono for labels, IDs, timestamps and code, and use sans for sentences. A screen does not name a font family, because the theme sets the families.
  Source: `quiet:docs/guidelines/typography.md#measure-numbers-wrapping`.
- **T-5** Show each metric in a `StatCard`. Make numbers that the user compares in columns tabular and right-aligned with the `columns[].align` prop of `Table`.
- **T-6** Body text is 15px and small text is 13px. Cap a line of text at `--q-w-form` (640px) and a reading column at `--q-w-content` (1040px).
- **T-11** The component sets the font weight. Body text is 400, buttons are 500, section and card titles are 600, and the page title and metrics are 700. Use a heading component for a heading. Bold body text is not a heading.
  Source: `quiet:docs/guidelines/typography.md#the-scale`.
- **SP-1** On screens, use job tokens only. Spacing steps under 8px and the 20px step exist only inside components. Do not divide a token with `calc()`, because the result falls off the spacing scale.
  Source: `quiet:docs/guidelines/spacing.md#the-scale`.
- **SP-5** The shell owns the page spacing. The Layout `<main>` pads `--q-space-section` at the top and bottom and `--q-space-page-x` at the sides, up to `--q-w-max` (1280px). A route inside the shell sets no page padding and uses no `PageShell`. Only public pages outside the shell use `PageShell narrow as="main"`.
  Source: `quiet:docs/guidelines/layouts.md#app-shell`.
- **SP-7** Make gaps grow with the structure: inline, then stack, field, block and section. Put a smaller gap inside a larger one, because a larger gap inside a smaller one breaks the grouping.
  Source: `quiet:docs/guidelines/spacing.md#what-goes-between-what`.
- **FC-1** Do not add a barrel export file (`index.ts`). Import each module from its source file, so that the import names the real source.
- **FC-2** Do not use `any`. Write a real type, or `unknown` with a type guard. TypeScript runs in strict mode.
- **FC-3** Style with Sass modules (`*.module.scss`). Do not use inline styles, because a theme cannot restyle them. The "Style prop" rule in `frontend-style-rules` lists the exceptions.
- **FC-4** Use `--q-*` tokens for every value. Do not write a hex color or a px value, because `npm run lint:scss` fails them.
  Source: `quiet:docs/guidelines/foundations.md`.
- **FC-5** Use the template helpers, not raw parts: `AppIcon` for icons, `useNotify` for toasts and `linkComponent` (`RouterLink`) for in-app links. If quiet has no primitive for a need, build one in `webapp/src/components` on `--q-*` tokens. Then flag it for quiet.
  Source: `quiet:docs/guidelines/components.md#never-reinvent`.
- **FC-6** Every quiet core and forms component except `FormField`, `FormHint` and `Label` spreads `id`, `data-*` and `aria-*` onto its root. A form widget spreads them onto its focusable control. If a component drops them, put them on a wrapping native element.
- **FC-7** Write text with `Text`, `PageHero` and `SectionHeader`, not with raw `<h1>`, `<p>` or `<strong>`, because the components set the type roles. Build each field with `TextField` and its `label`, `helperText` and `error` props, not with a hand-built label and input. A quiet field fills its column, so it has no full-width prop.
