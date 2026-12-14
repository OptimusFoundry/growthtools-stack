---
name: frontend-composition-rules
description: "Gives the React composition rules of the webapp. They cover slot-based page shells, an AsyncList primitive in place of nested render ternaries, and custom hooks for delete and mutation flows. They also cover typed status maps, shared helpers such as timeAgo, and copy constants in place of hardcoded strings. Use when a task builds or reviews webapp create, read, update and delete (CRUD) pages, forms or render branches."
---

# Frontend composition rules

This skill holds the composition rules for React pages in `webapp/`. The layers are route, then page, then features, then components. A route file declares what the page is: the resource, the filters, the row renderer and the copy. Reusable primitives own how it renders: the loading and empty branches, the delete flow, the time format and the status badges. With these primitives, the next resource needs about 40 lines of configuration instead of 300 lines of copied code.

Use the rules in this way:

- Each rule is one bullet with an ID. Other files cite a rule as `frontend-composition-rules:<ID>`.
- If you need the worked code for a rule, read `references/patterns.md`. It has one section for each rule ID.
- When you flag a violation, cite the rule ID or the red flag first, for example `CP-4: a three-level render ternary`.

## When to apply

If a task adds or changes a list, detail or edit page under `src/routes/` or `src/features/`, apply this skill. If you review a pull request that touches create, read, update and delete (CRUD) UI, apply it too. Also apply it if two sibling routes share structure. Look for these signs in a route file:

- One component holds more than 200 lines of JSX.
- A render ternary is more than 2 levels deep.
- A route defines its own `timeAgo`, `truncate` or `formatStatus` instead of an import from `src/utils/`.
- A route has inline user-facing strings such as `"Couldn't delete post"` or `"Are you sure..."`.
- A route declares its own `STATUS_CLASS` or `STATUS_LABELS` map.
- A `useState<string | null>(null)` holds the delete target, and a `Dialog` block sits at the bottom.
- A `useCallback` wraps a try and catch block that mutates, notifies and refetches.
- A filter count comes from a chain of ternaries on string keys.

If the page has no sibling and no likely second instance, such as an OAuth callback or a billing checkout, skip the extraction. One instance is too small a sample to abstract.

## Rules

Apply these rules to every route, page and feature in `webapp/`:

- **CP-1** If 2 or more files define a helper such as `timeAgo`, `truncate` or a `formatX` function, put it in `src/utils/format.ts`. Remove the copies in the pages.
- **CP-2** Put each status map next to its type as one typed config, such as `POST_STATUS_META` in `src/types/post.ts`. Each entry holds a label and a quiet `Badge` variant. A `StatusBadge` component reads the entry, so the page owns no class mapping.
- **CP-3** Build a list page shell such as `ResourceListPage` from slots. The route passes React elements (`hero`, `filters`, `emptyState`, `renderItem`), not a large config object. The shell owns the scaffold, the animation, the loader, the empty and list branches and the rhythm.
- **CP-4** Replace a render ternary of more than 2 levels with the `AsyncList` primitive or with early returns. `AsyncList` takes `loading`, `loadingFallback`, `items`, `empty`, `emptyFiltered` and `hasActiveFilter`, and renders each item with a render prop.
- **CP-5** Put each flow that mutates, confirms, shows a toast and refetches into a custom hook, such as `useConfirmableDelete` or `useMutationWithFeedback`. The hook owns the state, the errors and the toasts. The page renders `<ConfirmDeleteModal {...deleteFlow} />`. Prefer a custom hook to a higher-order component (HOC). A hook composes, types and tests without a wrapper.
- **CP-6** If child parts must share state, as in a `ResourceForm` with `ResourceForm.Field`, `ResourceForm.Section` and `ResourceForm.Actions`, build a compound component with a context. Do not pass form state through 3 or more layers of props, because each layer then changes with the form.
- **CP-7** Compute filter counts from data, for example with `countBy` in a `useMemo`, and look each count up by key. Do not chain ternaries on filter IDs. Each new filter then needs one more branch.
- **CP-8** Keep user-facing strings out of route files. Put them in a `copy.ts` file next to the page or feature. Or pass them to the hook that owns the flow, as in `useConfirmableDelete({ copy })`. One source for each string stops copies from drifting and prepares for translation.

## Decide for a new page

Before you write a new page, do these steps in order:

1. Look for a similar sibling route: a CRUD list, a detail and edit page or a resource form. If a sibling exists, look for its shell in `webapp/src/components/patterns`. If no shell exists, extract one from the sibling first. Then build the new page on that shell, and copy no code.
2. If no sibling exists, build the page inline. If a second instance appears later, extract the shared parts at that time.
3. If you are about to write a render ternary deeper than 2 levels, use `AsyncList` or early returns instead (CP-4).
4. If you are about to write a status map or a format helper, look in `src/utils/` and `src/types/` first (CP-1, CP-2).
5. If you are about to wire a `Dialog` with try, catch, notify and refetch, write a hook instead (CP-5).
6. If a user-facing string can appear on 2 or more screens, move it to a copy constant (CP-8).

## Red flags (auto-block in review)

A reviewer blocks a change for each of these red flags:

| Red flag | Fix |
|---|---|
| A route file has more than 200 lines. | Extract the row, the hero, the empty state and the delete flow. |
| A JSX ternary has 3 or more levels. | Use `AsyncList`, early returns or a dedicated component. |
| A route declares `function timeAgo`. | Import it from `utils/format`. |
| A route declares a `STATUS_LABELS` or `STATUS_CLASS` map. | Put a `*_META` config next to the type. |
| A `useState<string \| null>(null)` is named `deleteTargetId`. | Use `useConfirmableDelete`. |
| A success `notify` and an error `notify` wrap a mutation. | Use `useMutationWithFeedback`. |
| Two route files differ in less than 30% of their lines. | Before the second file merges, extract the shared shell. |
| A generic component holds a resource noun such as `"post"` or `"blog"`. | Pass the word through a `copy` or `labels` prop. |
| A filter list chains ternaries, as in `f.id === "x" ? ... : f.id === "y" ? ...`. | Use `useFilterCounts` or a `countBy` lookup. |
| Props pass down through 3 or more component levels. | Use a compound component with a context, or lift the state to the page. |

## Gotchas

These corrections come from earlier work in this template:

- Extract on the second instance, not the first. Factor `posts.tsx` only after `blog.tsx` exists.
- A shell with 40 config keys is worse than duplication. Give the shell slot and children props that take React elements.
- Name a shared component by its shape, such as list page, detail page or form page. `ResourceListPage` is useful, and a name such as `GenericThingWithStuff` is not.
- A route change still needs a Playwright spec, as `frontend-e2e-rules` requires. An extraction to primitives does not remove that need.
- Extracted primitives still follow `frontend-design-rules` and `frontend-style-rules`, so they use `--q-*` tokens only.

## Related files

If the task needs one of these files, read it:

- `frontend-e2e-rules`: read it for the spec that each UI change ships.
- `quiet-app` (the quiet procedure skill): read it for the screen layout procedure.
- `webapp/docs/TEMPLATE-PATTERNS.md`: read it for the template page patterns, such as `AsyncList`, gating and `useNotify`.
- `webapp/docs/PATTERNS.md`: read it for the page rhythm of shell, heading, section and empty state.
- `webapp/docs/PAGE-TEMPLATES.md`: read it for the page templates that these primitives replace.
- `webapp/docs/COMPONENT-PATTERNS.md`: read it for React 19 patterns, such as ref as a prop, `<Context>` used directly and `useActionState`.
