# Shape: e2e

An e2e card writes Playwright specs and Mock Service Worker (MSW) handlers from the contract of the card. The contract has three tables: the endpoints (URL and method), the interactions and the states.

The words in this file have these meanings. A card is an Aijira ticket that names one Shape and lists the files to write. A Shape is a kind of card, such as `page` or `e2e`, with its own build steps. quiet is the design system, vendored in `webapp/vendor/quiet/`. The supervisor (`frontend-supervisor`) dispatches the builders and runs the gate, `scripts/gate frontend`. A rule ID such as FC-5 or PL-2 points to a rule in a preloaded frontend rule skill.

## Contents

- Sources
- Layout
- Handlers and specs
- Assertion quality
- Coverage checklist
- Extend an existing spec
- Keep spec files bounded

## Sources

1. Take the endpoints from the card, because the card is the authority. Do not search the code for endpoints. If the card holds full handler code, use it.
2. If the card has no endpoint, interaction or state table, search the feature files for `fetcher` calls. Then report the gap in your reply.
3. Read `webapp/docs/TESTING-PATTERNS.md` for the test structure and the MSW syntax.
4. Before you write assertions, read the section "Locators on quiet" in `frontend-e2e-rules`.
5. To see the running app and confirm selectors, you can use the Playwright browser tools (`mcp__plugin_playwright_*`). In Claude Code, load them with `ToolSearch` first. If a selector in the app and the selector contract of the card differ, use the card.

Agents do not run the Playwright suite. The supervisor checks that the specs load, with `npx playwright test <spec> --list`. This command uses the Playwright version that `webapp/package.json` pins. The `builder-bash-guard` hook does not let a builder run it.

## Layout

The e2e folder has this layout:

```
e2e/
  *.spec.ts                one file per feature or domain
  fixtures/test.ts         the extended test with the network fixture
  handlers/index.ts        collects all handlers
  handlers/*.handlers.ts   the MSW handlers of one domain
  mocks/data/index.ts      the mock data, in snake_case
```

## Handlers and specs

Write one `http.<verb>('/api/protected/<feature>', ...)` handler for each endpoint in the table:

- A read returns `HttpResponse.json(mockData)`.
- A create returns 201 with the body that it received.
- A delete returns `new HttpResponse(null, { status: 204 })`.
- The mock data is in snake_case.

A spec has one `test.describe('<Feature> page', ...)` with a `beforeEach` that calls `page.goto`. Put the tests in groups: the happy path, the empty and loading states, the error states and auth. For an error state, override the handler with `network.use(...)` and call `page.reload()`. Use `getByRole` and `getByLabel`. Each test name must be a valid TypeScript string literal.

This example shows the structure:

```typescript
import { test, expect } from './fixtures/test';
import { http, HttpResponse } from 'msw';

test.describe('Projects page', () => {
  test.beforeEach(async ({ page }) => { await page.goto('/projects'); });
  test('shows empty state when no items exist', async ({ page, network }) => {
    network.use(http.get('/api/protected/projects', () => HttpResponse.json([])));
    await page.reload();
    await expect(page.getByText(/no .* found/i)).toBeVisible();
  });
});
```

## Assertion quality

Assert the value, not only its form. A test that passes on wrong output is worse than no test, because it hides the bug. For example, `/\d+ days? ago/` matches "3 days ago" and also the wrong text "3,000 days ago".

- If the fixture is deterministic, assert the exact text: `await expect(cell).toHaveText('3 days ago')`, not `toContainText(/days ago/)`.
- Make the fixture deterministic. Freeze the clock, or use a fixed offset, for example a `last_used_at` exactly 3 days before a fixed "now". Do not assert an exact relative time against a live `Date.now()`, because the value changes.
- If the value is not deterministic, use a regular expression with tight limits. Anchor it with `^...$`, and limit the number range. A bare `\d+` is not enough.
- Use `getByRole` or `getByLabel` with `toHaveText`, not a wide `getByText(/.../)` substring match.

## Coverage checklist

Before you reply, make sure that the specs cover each item:

- The happy path: the data loads and shows.
- The empty state.
- The loading state, if it is visible.
- Each create, edit and delete action.
- Validation errors (400, 422).
- Auth failure (401).
- Not found (404).
- Server error (500).
- Each state that is special to the feature and that the card names.

## Extend an existing spec

Spec files become large. This section uses the Language Server Protocol (LSP) tool. Before you change an existing `*.spec.ts` file, get its outline from the document symbols. The outline gives the outline of `test.describe` and `test` names with line numbers, but no assertion bodies. The outline costs much fewer tokens than the file.

1. Find the `describe` block for the new test by its name and line range.
2. Make sure that no similar test exists, so that you add no duplicate coverage.
3. Find the shared helpers and constants at the top level of the file. They come ahead of the first `test.describe`. Use them again, and do not declare them a second time.

4. To see the exact assertions or the mock setup, read only a narrow line range. Use `offset` and `limit` around the `describe` block from the outline. For example, you need them to match a naming convention. You also need them to keep a fixture as it is.
5. If the file has fewer than about 150 lines, read the full file. If you rewrite most of the file, also read it in full.

## Keep spec files bounded

If the outline shows about 600 lines or more, split the file now. If your additions take it past that size, also split it. Do not wait for a request, because a large file costs more tokens on each read.

1. Use the `<feature>-<concern>.spec.ts` and `<feature>.helpers.ts` convention in `frontend-e2e-rules` ("Keeping spec files bounded").
2. After the split, compare the exact test names with the file before the split. The same count is not enough.
3. Ask for a real run. A `--list` run alone does not prove that the tests pass.
