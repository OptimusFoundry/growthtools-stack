---
name: frontend-a11y-rules
description: "Gives the accessibility rules of the webapp, each with a stable ID to cite. The rules separate what quiet supplies from what the app owns. The app owns focus, hit targets, keyboard paths, semantic HTML, ARIA, contrast, motion, forms, the page title and landmarks. They also hold the unique accessible name rule of this repo. Use when a task builds, reviews or audits webapp UI for accessibility."
---

# Frontend accessibility rules

This skill holds the accessibility rules of the webapp. The webapp uses quiet (`@optimusfoundry/quiet`), a design system of React components and `--q-*` CSS tokens. quiet components supply keyboard support, focus, roles and live regions. These rules cover what the app still owns.

Use the rules in this way:

- Each rule is one bullet with an ID. Other files cite a rule as `frontend-a11y-rules:<ID>`.
- A `quiet:<path>` citation names a file in `webapp/vendor/quiet/`. If you need the detail, read the cited section.
- When you flag a violation, cite the rule ID first, for example `A-5.2: icon-only button has no aria-label`.

## Gotchas

This correction comes from earlier work in this template. A Playwright locator in strict mode fails if two elements share one accessible name. Fix the name in the UI, not in the test.

## Rules

Apply these rules to every webapp screen:

- **A-1** Keep focus visible and in order. The focus ring and the focus trap of `Dialog` and `Drawer` come from quiet. Do not set `outline: none` or `tabindex` above 0, because keyboard users then lose their place. The Document Object Model (DOM) order is the tab order. After a route change, move focus to the new `h1` or to `main`.
  Source: `quiet:docs/guidelines/accessibility.md#what-the-app-must-do`.
- **A-2** Make each control at least 32px high. `size="sm"` is the smallest size, because a smaller target is hard to hit. An icon-only control keeps its full hit area.
  Source: `quiet:docs/guidelines/accessibility.md#what-the-app-must-do`.
- **A-3** Give every interaction a keyboard path. Enter activates, Space toggles, and Escape closes every overlay. The arrow keys move within a radio group or a tab group. Keep submit-on-Enter in forms, because keyboard users expect it.
  Source: `quiet:docs/guidelines/accessibility.md#what-quiet-guarantees`.
- **A-4** Use semantic HTML before Accessible Rich Internet Applications (ARIA) attributes. Use `Button` for actions and `Link` or `Button href` for navigation, not `<div onClick>`. Use real `<ul>`, `<table>`, `<nav>` and `<main>` elements. Set heading levels with `as` and do not skip a level, because screen reader users move by heading level.
  Source: `quiet:docs/guidelines/accessibility.md#what-the-app-must-do`.
- **A-5** Do not add or override a role that quiet already sets, because a second role confuses the screen reader. Add ARIA only where HTML semantics end, such as `aria-busy` on a skeleton or `aria-hidden` on a decorative icon. Toasts announce themselves: an error is an `alert`, and the rest are `status`. Do not use a toast for a message that the user must acknowledge, because a toast closes by itself.
  Source: `quiet:docs/guidelines/accessibility.md#what-quiet-guarantees`.
- **A-5.2** Give every icon-only control an accessible name with `aria-label`. A control with no name has no announcement.
  Source: `quiet:docs/guidelines/accessibility.md#what-the-app-must-do`.
- **A-6** Write body text in `--q-fg-muted` or darker. Use `--q-fg-subtle` and small `--q-accent` text only for labels that the user does not need. Their contrast is too low for text that the user must read. Write the words of an error in body ink. Add a text or icon cue to every color cue, because some users cannot see the color.
  Source: `quiet:docs/guidelines/accessibility.md#contrast-exceptions`.
- **A-7** Take motion from the `--q-dur-*` tokens. They drop to 0 under `prefers-reduced-motion`. Do not write your own transition, because it ignores that setting.
  Source: `quiet:docs/guidelines/foundations.md#motion`.
- **A-8** Give every field a visible `label`. To hide a label, set `hideLabel` and keep the label text. Send the message of a field through its `error` prop. After a failed submit, move focus to the first field that is not valid.
  Source: `quiet:docs/guidelines/accessibility.md#what-the-app-must-do`.
- **A-10** Set `document.title` for each route, and use one `<main>`. Give a distinct `label` to a second `Sidebar`, `Breadcrumb` or `Pagination`. Put `alt` on every image, and use `alt=""` for a decorative image.
  Source: `quiet:docs/guidelines/accessibility.md#what-the-app-must-do`.
- **Unique names** Make each accessible name unique within its visible context. To make a name unique, name the object first, then the region, then a semantic index. Keep state out of a label, and do not use `title` in place of a label. Do not copy visible text into an `aria-label`. An ambiguous name breaks screen reader navigation and Playwright strict-mode locators. `→ webapp/docs/A11Y-PATTERNS.md#rule-aria-label-must-be-unique-within-its-visible-context`.
