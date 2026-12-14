# Fix a failing spec

If the user reports a red Playwright spec, use this file. Fix the root cause, not the symptom. If the spec is correct, fix the implementation, not the spec. If you do not know why a test fails, keep it. The test can be the only record of a requirement.

The words in this file have these meanings. A card is an Aijira ticket that names one Shape and lists the files to write. A Shape is a kind of card, such as `page` or `e2e`, with its own build steps. quiet is the design system, vendored in `webapp/vendor/quiet/`. The supervisor (`frontend-supervisor`) dispatches the builders and runs the gate, `scripts/gate frontend`. A rule ID such as FC-5 or PL-2 points to a rule in a preloaded frontend rule skill.

## Procedure

1. Read `webapp/docs/REACT19-PATTERNS.md` for the deprecated patterns that break tests. Read `webapp/docs/TESTING-PATTERNS.md`.
2. Start from the failure output that the user gave you. To see the failure again, run only the failing spec: `cd webapp && npx playwright test e2e/<failing>.spec.ts`. The user runs the full suite. Playwright is the only test runner, and there is no `npm run test`.
3. Get the outline of the spec file with the `documentSymbol` operation of the Language Server Protocol (LSP) tool. It gives the outline of `test.describe` and `test` names with line numbers, but no bodies.
4. Find the `describe` block that holds the failing line from the stack trace. Read only that block and the shared helpers that it uses.
5. If the file has fewer than about 150 lines, read the full file. Also read it if the failures are in many parts of it.
6. Find what behavior the test checks, the expected and the actual output, and the line in the stack trace (component or test).
7. If one of these is true, fix the test:
   - The test is out of date or has a wrong assertion.
   - The test has no `await` where it needs one.
   - The test uses a deprecated React 19 pattern.
8. If the component has a bug, a missing null check or a wrong behavior, fix the component.
9. Tell the user or the supervisor to check the fix with the fixed spec only: `cd webapp && npx playwright test e2e/<fixed>.spec.ts`. Name each other spec that your change can affect, so that the user can run it.
10. Keep the structure of the spec file during the fix. If the file has more than about 600 lines, fix the failure first. Then say in your output that an `e2e` card can split the file by the `frontend-e2e-rules` convention.
11. Fix the types. Do not add `// @ts-ignore`, because it hides the type error.

## Symptoms and fixes

The table gives the fix for each common symptom:

| Symptom | Fix |
|---|---|
| `Context.Provider is not valid` | Replace `<Ctx.Provider value={...}>` with `<Ctx value={...}>`. |
| `useFormState is not a function` | Replace it with `useActionState` from `react`. |
| An async assertion fails at once | Use a web-first assertion, which tries again: `await expect(locator).toBeVisible()`. Do not use a one-time `isVisible()` check. |
| `forwardRef` deprecation warning | Make `ref` a normal prop. |
| TypeScript error in a test | Check the `ArrayBuffer` type, or add an explicit type argument. |
| `locator("output")` finds nothing | A toast is `getByRole("status")` for info, success and warning, or `getByRole("alert")` for an error. |
| A query outside an open dialog fails | Scope the query to `getByRole("dialog", { name })`. The page behind a quiet Dialog is `inert`. |

## Output

Reply in this format:

```markdown
## Test fix summary

### Failures diagnosed
| Test file | Test name | Root cause |
|---|---|---|
| `path/to/test.tsx` | "should render" | Context.Provider deprecated |

### Fixes applied
- `path/to/test.tsx:42`: replaced Context.Provider with Context
- `path/to/component.tsx:15`: fixed a missing null check

### Verification
- [ ] All previously failing tests now pass
- [ ] No new failures introduced
- [ ] Other specs that the change can affect are named for the user
```
