---
name: frontend-recipe-rules
description: "Gives the markup recipes for the inside of a webapp page, each with a stable ID to cite. Each recipe names the quiet component to compose. The recipes cover cards, list rows, form fields, button rows, segmented tabs, empty states and destructive confirms. Use when a task writes or reviews the markup inside a webapp page. Not for the page layout (use frontend-page-rules)."
---

# Frontend recipe rules

This skill holds the markup recipes of the webapp. The webapp uses quiet (`@optimusfoundry/quiet`), a design system of React components and `--q-*` CSS tokens. Each recipe names the quiet component to compose. Compose that component and change only its content.

Use the recipes in this way:

- Each recipe is one bullet with an ID. Other files cite a recipe as `frontend-recipe-rules:<ID>`.
- Sizes, color roles and gaps belong to the `J-*`, `T-*` and `SP-*` rules in `frontend-design-rules`. Cite those rules, and do not copy their values here, so that each value has one source.
- A `quiet:<path>` citation names a file in `webapp/vendor/quiet/`. If you need the full recipe, read the cited section.
- When you flag a violation, cite the rule ID first, for example `R-5.2: primary button centered in an action row`.

## Gotchas

This correction comes from earlier work in this template. A quiet `Dialog` has no footer slot. Put the buttons inside the dialog body.

## Recipes

Compose these quiet components inside every webapp page:

- **R-2.2** An object in a grid that the user can open is a `Card` with `href` or `onClick`, among peers of equal span. Do not use `<div onClick>`, because a `div` has no keyboard or screen reader support. Do not use a `Card` as a generic box, because a `Card` signals an object.
  Source: `quiet:docs/guidelines/sections.md#the-containers`.
- **R-2.5** Show key performance indicators (KPIs) as four `StatCard` components at `Col span={3}`. Put the delta and the period in the card. Put a trend `Sparkline` directly under the card, not inside it.
  Source: `quiet:docs/guidelines/layouts.md#dashboard`.
- **R-3.1** Show a run of similar records as `List divided`, `Table` or `DataGrid`, not as a stack of cards. Put each status in a `Badge`, not in a row tint. Do not put a panel around a table, because the table already has its own frame.
  Source: `quiet:docs/guidelines/layouts.md#full-bleed-table`.
- **R-4.1** One field is one `TextField`, `TextArea` or `Select` with `label`, `helperText` and `error`. The helper text gives the format or the consequence, not the name again. Put fields `--q-space-field` apart.
  Source: `quiet:docs/guidelines/layouts.md#form-page`.
- **R-4.2** A form is one left-aligned column, capped at `--q-w-form` (640px). Put groups `--q-space-block` apart, each under a `SectionHeader size="sm"`. The actions end the column, with the primary last.
  Source: `quiet:docs/guidelines/layouts.md#form-page`.
- **R-4.4** For a destructive action that is small and cannot be undone, use `Button variant="destructive"` to open a `Dialog size="sm"`. The dialog title names the object ("Delete this webhook?"). Its button names the consequence, not "OK", and Cancel comes first. For a reversible action, act at once and show a toast with Undo. A toast raised while a `Dialog` is open is inert, so show feedback inside the dialog as an inline `Alert`.
  Source: `quiet:docs/guidelines/components.md#destructive-actions`.
- **R-5.2** An action row ends with the primary, and the secondary actions come before it. Use one primary per section and `size="sm"` on every control. Align the row to the end, not to the center, because the eye looks for the primary at the end.
  Source: `quiet:docs/guidelines/sections.md#section-headings`.
- **R-5.3** Show 2 to 5 exclusive options as `Tabs variant="enclosed"` or as `Radio`. Show more options as a `Select`. Views of one object are real `Tabs` (`frontend-page-rules:PL-6`).
  Source: `quiet:docs/guidelines/components.md#easily-confused`.
- **R-6.1** If nothing exists yet, show `EmptyState` with a title, one factual line and one Create action. Add no secondary action, so that the next step is clear.
  Source: `quiet:docs/guidelines/content.md#empty-states-help-and-errors`.
- **R-6.2** If a filter hides every item, show `EmptyState` with one ghost "Clear filters" button. The action undoes the filter. It does not create an object, because the user asked for a view, not a new item.
  Source: `quiet:docs/guidelines/components.md#waiting-empty-error`.

If no recipe fits, the need is almost always a `Card`, a `List divided` or a `TextField` in another form. Chat and agent UI have their own components. For the list, read `quiet:docs/guidelines/components.md`.
