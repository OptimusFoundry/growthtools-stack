# Shape: component

A component card builds one React 19 component on quiet. The component follows the project conventions and is accessible.

The words in this file have these meanings. A card is an Aijira ticket that names one Shape and lists the files to write. A Shape is a kind of card, such as `page` or `e2e`, with its own build steps. quiet is the design system, vendored in `webapp/vendor/quiet/`. The supervisor (`frontend-supervisor`) dispatches the builders and runs the gate, `scripts/gate frontend`. A rule ID such as FC-5 or PL-2 points to a rule in a preloaded frontend rule skill.

## Placement

The table gives the location for each type of component:

| Type | Location |
|---|---|
| Design-system primitive | None in this repo. quiet owns the primitives. Reply `CARD GAP`, which names a missing piece of the card. The supervisor then records the gap for quiet (`docs/design-system-migration.md`). |
| Shared app component | `webapp/src/components/<ComponentName>/` |
| Feature component | `webapp/src/features/<feature>/components/<ComponentName>/` |

## Procedure

1. Make sure that the component does not exist. Run `ls webapp/vendor/quiet/src/components/*/ webapp/src/components/`. The plan, which `plan-writer` wrote before the card, checked this. The check is cheap, so do it again.
2. Read `webapp/docs/COMPONENT-PATTERNS.md` for the React 19 patterns. If `webapp/docs/TEMPLATE-PATTERNS.md` exists, read it for the patterns of this template.
3. To see the props of a component that you compose, call `LSP` (Language Server Protocol) with `goToDefinition`. Read no such file in full, because the props are all that you need.
4. If the card asks for a route, a page, a tab or a form, reply `CARD GAP`. That work is not a reusable component, so the supervisor sends it to a `page` card.
5. If the component shows a list, changes with async state, or wraps a mutation and a confirm step, load `frontend-composition-rules`.
6. Use slot props and `children`, not configuration objects, because slots let a caller compose the parts. Use custom hooks, not higher-order components (HOCs), because a hook keeps the component tree flat.
7. Keep the strings of a resource out of a generic component, because other resources use the same component. Pass the strings in as props.

## Checklist

Before you reply, make sure that each item is true:

- You searched the existing components first.
- `ref` is a prop. The component does not use `forwardRef`.
- The code has TypeScript types. A JSDoc comment exists only for a prop whose purpose the name does not show.
- The component has accessibility attributes (`aria-label`, `role`).
- `id`, `data-*` and `aria-*` are on a native wrapper element where quiet drops them (FC-6).
- Icons come from `AppIcon`, and toasts come from `useNotify()` (FC-5).
- A shared app component has a Storybook story.
- The folder has no `index.ts` barrel export (FC-1).
- The code has no manual `useMemo` or `useCallback` for speed, because the React Compiler adds them.
- Before your reply, you ran `scripts/check <folder>` and it passed.
