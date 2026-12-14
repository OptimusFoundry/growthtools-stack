---
name: frontend-style-rules
description: "Gives the styling rules of the webapp, each with a stable ID to cite. The rules cover quiet tokens as the only values, Sass module scope, no grid in Sass, and the radius, border and shadow ladders. They also cover motion tokens, themes and the cases that allow the style prop. Use when a task writes, edits or reviews a webapp SCSS module or makes any styling decision."
---

# Frontend style rules

This skill holds the styling rules of the webapp. The webapp uses quiet (`@optimusfoundry/quiet`), a design system of React components and `--q-*` CSS tokens. A page styles itself with a Sass module (`*.module.scss`) for layout glue only.

Use the rules in this way:

- Each rule is one bullet with an ID. Other files cite a rule as `frontend-style-rules:<ID>`.
- A `quiet:<path>` citation names a file in `webapp/vendor/quiet/`. If you need the worked CSS, read the cited section.
- When you flag a violation, cite the rule ID first, for example `J-10.5: a shadow on a card at rest`.

## Gotchas

This correction comes from earlier work in this template. `npm run lint:scss` accepts a bare px value under 4px. Use it only for geometry such as a 1px offset, not for spacing.

## Rules

Apply these rules to every Sass module and styling decision in the webapp:

- **Tokens only** Write each value in a `*.module.scss` file as a `var(--q-…)` token. `npm run lint:scss` reads `webapp/.stylelintrc.json` and fails a hex color, `rgb()`, a named color or a raw px value. The allowed literals are `transparent`, `currentColor` and a bare px value under 4px for geometry.
  Source: `quiet:docs/guidelines/foundations.md`.
- **I-1** Style in layers. quiet tokens and components come first, and the `*.module.scss` file of the page adds layout glue only. App CSS has no layer, so it overrides every `q.*` layer. For this reason, do not restyle the inside of a quiet component, ship a global class or use `!important`.
  Source: `quiet:README.md#coexisting-with-another-design-system`.
- **I-2** Do not write `display: grid` in Sass. The page structure is `Grid` and `Col`, and fixed panes sit next to the grid. `display: flex` is correct for small alignment inside one block.
  Source: `quiet:docs/guidelines/grid.md#pane-or-grid`.
- **I-3** Take breakpoints from `@use "@/styles/breakpoints" as *;`, with the `breakpoint` and `breakpoint-down` mixins. Do not write a raw `@media` px query, because the breakpoints then drift apart. quiet components adapt to the width themselves.
  Source: `quiet:docs/guidelines/grid.md#responsive`.
- **I-4** Put the identity of a product in a theme. The palette, accent, `--q-status-*` tokens, fonts and radius go in a `[data-theme]` block in `@layer q.themes`, registered with `defineThemes`. A screen does not override the theme, because a theme switch then misses that screen.
  Source: `quiet:DESIGN.md#product-themes`.
- **J-9** Set motion with `--q-dur-hover`, `--q-dur-enter`, `--q-dur-exit` and `--q-dur-expand`, and with `--q-ease-soft`. Motion is slow and ease-out, with no bounce, spring or press shrink. Move one thing per surface. Do not write your own `transition: 0.3s`, because the duration tokens drop to 0 for reduced motion.
  Source: `quiet:docs/guidelines/foundations.md#motion`.
- **J-10.1** Set the radius by surface. Use `--q-radius-xs` for a checkbox, `sm` for a tooltip or menu item, and `md` for an input or alert. Use `lg` for a card, table, popover or toast. Use `xl` for a dialog or drawer, and `pill` for a button, tag or switch. Give every container a radius above 0, because a square container breaks the shape ladder.
  Source: `quiet:docs/guidelines/foundations.md#shape-and-depth`.
- **J-10.4** A border is the 1px `--q-border` hairline. Use `--q-border-strong` for hover and emphasis. Use an ink rule (`--q-fg`) only on the top of a section. Prefer a hairline to a shadow.
  Source: `quiet:docs/guidelines/foundations.md#shape-and-depth`.
- **J-10.5** Use a shadow only on a surface that floats. `--q-shadow-1` is for a selected segment, and `-2` is for a popover, menu, toast or card hover. `-3` is for a dialog or drawer. Keep shadows off surfaces at rest and off text, because depth then means nothing.
  Source: `quiet:docs/guidelines/foundations.md#shape-and-depth`.
- **Style prop** Use the `style` prop only for a value that changes at runtime or for a custom property handoff. Do not use it for layout, color, spacing or other themed values. A theme cannot reach an inline style.
