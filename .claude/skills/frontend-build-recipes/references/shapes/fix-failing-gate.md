# Fix a failing gate

A supervisor uses this file after `scripts/gate` reports a lint, format or type failure. `scripts/gate` is the only definition of the checks, and it matches CI. So do not write your own build, lint or test commands, and do not run a check again that a caller already ran.

The words in this file have these meanings. A card is an Aijira ticket that names one Shape and lists the files to write. A Shape is a kind of card, such as `page` or `e2e`, with its own build steps. quiet is the design system, vendored in `webapp/vendor/quiet/`. The supervisor (`frontend-supervisor`) dispatches the builders and runs the gate, `scripts/gate frontend`. A rule ID such as FC-5 or PL-2 points to a rule in a preloaded frontend rule skill.

## Procedure

1. Run the automatic fixes first. For a frontend failure, run `(cd webapp && npm run lint:fix && npm run lint:scss -- --fix)`. For a backend failure, run `gofmt -w <changed .go files>` from the repo root.
2. Fix the remaining failures by hand:
   - TypeScript: add explicit types, use `import type`, remove unused variables and fix the hook dependencies.
   - React 19: change `forwardRef` to a `ref` prop, `Context.Provider` to `Context`, and `useFormState` to `useActionState`.
   - Biome: remove unused imports and variables, and make complex functions smaller.
   - Sass stylesheets (SCSS): use design tokens only (`frontend-style-rules`).
   - Go: fix the build errors and the vet warnings.
3. Run only the scope that failed. For the backend, run `scripts/gate --changed --integ`. For the frontend, run `scripts/gate frontend`. Do not run a scope that passed, because its result does not change.
4. Fix each issue in the code. Do not add a suppression comment (`@ts-ignore`, `biome-ignore`, `stylelint-disable`, `//nolint`), because it hides the issue from the gate. Change the code until the check passes.
5. Read the staged diff. Do this ahead of the commit, so that you know each change is necessary.
