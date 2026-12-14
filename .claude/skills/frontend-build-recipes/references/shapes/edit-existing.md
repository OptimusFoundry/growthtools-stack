# Shape: edit-existing

The words in this file have these meanings. A card is an Aijira ticket that names one Shape and lists the files to write. A Shape is a kind of card, such as `page` or `e2e`, with its own build steps. quiet is the design system, vendored in `webapp/vendor/quiet/`. The supervisor (`frontend-supervisor`) dispatches the builders and runs the gate, `scripts/gate frontend`. A rule ID such as FC-5 or PL-2 points to a rule in a preloaded frontend rule skill.

An edit-existing card makes a small change to source code that already exists under `webapp/src`. Examples are a new formatter, a bug fix in a util, and a change to props, state or hooks. A change to how a route shows a value is one more example. You do not add routes, pages or components, and you do not rewrite a whole file, because other Shapes own that work. A change to a `*.spec.ts` or `*.test.ts` file belongs to the `e2e` Shape or to `fix-failing-spec.md`.

## Procedure

1. If the edit changes the layout of a screen, read `.claude/skills/quiet/skills/quiet-app/SKILL.md` first.
2. Read in full each file that you change. Do this first, so that no edit is blind.
3. If you change an exported symbol, find its references with the Language Server Protocol (LSP) tool. This finds each caller in `webapp/src`, for example of a shared util such as `timeAgo`.
4. To see the props of a quiet component, go to the definition of the `@optimusfoundry/quiet` import with the LSP tool. Its `.tsx` source is the authority.
5. Change only what the card asks for. Keep the style, the names and the composition patterns of the code around the change.
6. If you edit a shared util, hook or component, you own the effect on its callers. Make sure that each caller still works, and report the full list of callers.
7. Do not put a nested ternary in JSX, because it is hard to read. Move the logic to a helper function (`frontend-composition-rules`).
8. Read the changed hunks again. Use the LSP diagnostics to make sure that the code type-checks and that each import resolves.
9. Run `scripts/check <folder>`. The supervisor runs the build, the lint and the gate, so your output must be ready to build.

## Report

Your reply gives each changed symbol before and after the change, one line each. It lists each caller that you checked with the LSP tool, and each item that the card does not cover. If the card is already true in the code, say so and make no edit.

```markdown
DONE ABC-123
- formatDate: returned "MM/DD/YYYY" -> returns the user's locale format
- Callers checked: webapp/src/routes/projects.tsx, webapp/src/features/runs/components/RunRow/component.tsx
- Out of scope: none
```
