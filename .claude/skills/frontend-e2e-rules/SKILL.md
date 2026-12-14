---
name: frontend-e2e-rules
description: "Gives the Playwright coverage rules of the webapp. Every UI change ships a spec with Mock Service Worker (MSW) handlers and a table that drives each status code. The rules also cover locators on quiet components and the split of large spec files. Use when a task adds, changes or reviews a webapp route, page, form, tab or API call under webapp/."
---

# Frontend end-to-end test rules

This skill holds the Playwright coverage rules of the webapp. The webapp uses quiet (`@optimusfoundry/quiet`), a design system of React components. Each webapp change that touches a path that users see ships a Playwright spec in the same pull request. The spec and the diff together show the next agent how the feature works. The specs mock the API with Mock Service Worker (MSW) handlers. A table in each spec drives every status code of an endpoint.

Use the rules in this way:

- Each rule is one bullet with an ID. Other files cite a rule as `frontend-e2e-rules:<ID>`.
- For the worked status code table, read `references/status-table.md`.
- When you flag a violation, cite the rule ID first, for example `E-10: an error case asserts only that the body exists`.

## Gotchas

These corrections come from earlier work in this template:

- Playwright is not part of any agent gate or of CI. `scripts/gate frontend` runs the build, Biome and Stylelint. Agents do not run the suite, because it is slow. The user runs the specs by hand.
- Playwright is a dev dependency of `webapp/`, and `webapp/package-lock.json` pins its version. Run the installed binary in `webapp/node_modules/.bin/`.
- `locator("output")` no longer matches a toast. Use the roles in "Locators on quiet".
- Most quiet components drop `id` and `data-*`, so a `data-testid` on them does not reach the DOM (Document Object Model).
- `SidebarTrigger` renders only below the `SidebarProvider` breakpoint of 720px. A test at the default desktop width does not find it.

## Scope

If a change touches any of these items, apply these rules:

- A new or changed route in `webapp/src/routes/**`.
- A new page or form in `webapp/src/features/**/pages/**` or `**/forms/**`.
- A component in `webapp/src/components/**` that appears on a path that users see.
- A new `fetch` or API call from webapp code.
- A new status code branch in a component or hook.

Some changes are internal only, such as types, utilities with no UI or a refactor with no change in behavior. For such a change, you can skip the spec. Then state that you checked the change and why it needs no spec.

## Rules

Apply these rules to every spec, handler and review of webapp tests:

- **E-1** Ship the spec in the same pull request as the change, in `webapp/e2e/<feature>.spec.ts`. A follow-up pull request does not count, because the change then merges with no coverage.
- **E-2** Cover the golden path: load the page and assert that the main content renders.
- **E-3** Cover every user interaction that the change adds, such as clicks, form submits and navigation.
- **E-4** Find elements with `getByRole`, `getByLabel`, and `getByText` inside a region that you find by role and name. Do not use `getByTestId` or coordinates. Do not add a wrapper element to carry a `data-testid`. If an element has no accessible name, give it a label or a heading. A screen reader needs the name too.
- **E-5** Mock the API only through the `network` fixture from `webapp/e2e/fixtures/test.ts`. Do not use `page.route` for API mocks, because the MSW handlers must be the one source of mock responses.
- **E-6** For each new endpoint that the webapp calls, add or extend a handler in `webapp/e2e/handlers/<domain>.handlers.ts`. The default handler returns the 2xx response with realistic data from `webapp/e2e/mocks/data/`.
- **E-7** Give each handler file a `<domain>Scenarios` object. It has a named factory for every non-2xx status of the endpoint, such as `unauthorized`, `forbidden`, `notFound`, `conflict`, `rateLimited`, `serverError` and `networkError`. Add the 2xx variants that matter, such as `empty`, `paginated` and `partial`. Each factory returns one `http.*` handler for `network.use(...)`.
- **E-8** Register each handler in `webapp/e2e/handlers/index.ts`.
- **E-9** Drive one test case from a table for each status code that each API call can return. The source of the codes is the `handleError` mapping of the backend handler plus its success codes. For example, a mapping to 401, 403, 404, 409, 429 and 500 gives 6 error rows plus the 2xx variants. The router can handle 401 and 403, but include them anyway, because the spec proves that the router handles them.
- **E-10** Make every case assert UI that the user sees: a message, a toast, an `Alert`, a redirect or an empty state. Do not assert only `expect(body).toBeTruthy()`, because it passes on any page. If you touch a spec that has that assertion, replace it.
- **E-11** Add a separate test for a network failure with `HttpResponse.error()`. Keep it out of the table, because it has no status code.
- **E-12** For a mutation (`POST`, `PUT` or `DELETE`), put the table inside the interaction test. Trigger the click or submit, then assert the result for each status.
- **E-13** Write the `e2e` card first. A card is one plan ticket for one builder. The `frontend-supervisor` agent sends the `e2e` card to a `frontend-builder` before the page cards. The builder writes handlers and specs from the endpoint, selector and state contracts of the plan. These contracts name the endpoints, the accessible names and the UI states. A spec for a page that does not exist yet asserts the selector contract of the ticket exactly.
- **E-14** When `frontend-code-reviewer` reviews a webapp pull request, it checks that the status code table exists and matches the backend mapping.

## Locators on quiet

Use these locators for quiet components:

- **Toast** Find an info, success or warning toast with `getByRole("status")` and an error toast with `getByRole("alert")`. Filter by text, as in `.filter({ hasText: /webhook deleted/i })`. The helpers are in `e2e/helpers/toast.ts`. The dismiss button is named "Dismiss notification".
- **Dialog** Find a dialog with `getByRole("dialog", { name })`. The name is the `title` plus the visible trailing period that quiet adds, so match it with a regular expression such as `/delete this webhook/i`. The buttons are inside the dialog, because it has no footer, and the close button is named "Close dialog". While a dialog is open, everything outside it is `inert`, so assert inside the dialog. A toast raised during that time is also inert. The flow shows an inline `Alert` instead, which you find with `getByText`.
- **Sidebar** `SidebarTrigger` has the default name "Open navigation" and renders only below 720px. To find it, set a viewport under 720px, such as 390px wide. For the desktop sidebar, set 720px or more. The open drawer is a `role="dialog"` with the name of the nav and a "Close navigation" button.
- **Theme** `localStorage["quiet-theme"]` holds `foundry` or `foundry-dark`, and `html[data-theme]` mirrors it. The app moves a stored `proto-theme` value to the new key one time.
- **Links** Links route on the client, so assert the URL and do not wait for a reload.

## Check coverage before you report it

Before you report that you added Playwright coverage, do these checks:

1. In `webapp/`, run `./node_modules/.bin/playwright test e2e/<feature>.spec.ts --list`. The output lists every test that you planned, as in this example:

   ```text
   [chromium] > posts.spec.ts:14:3 > Posts > GET /posts handles 401: unauthorized
   [chromium] > posts.spec.ts:31:1 > GET /posts network failure
   Total: 7 tests in 1 file
   ```

2. Confirm that every new endpoint has a handler in `e2e/handlers/<domain>.handlers.ts` and a scenario factory for each non-2xx code.
3. Open the backend handler and confirm that the status code table in the spec matches its `handleError` mapping. If the mapping grows later, the table grows with it.
4. Confirm that no spec uses `page.route` for API mocks. All mocks use `network.use(...)`.
5. Confirm that no error case asserts only `expect(body).toBeTruthy()`. Every case asserts specific output that the user sees.

## Keeping spec files bounded

A spec file grows over the life of a feature. Each agent that later extends or fixes it reads the whole file first. In the past, `canvas.spec.ts` reached 2,821 lines and `avatars.spec.ts` reached 1,442 lines before a split. Split a spec with these rules:

- **E-15** If a spec file has more than about 600 lines, or your tests push it past that size, split it now.
- **E-16** Split by top-level `describe` block into `<feature>-<concern>.spec.ts` files, one for each page or domain concern. Examples are `avatars-list.spec.ts` and `avatars-create.spec.ts`. Move shared constants, fixture builders and custom locators into `<feature>.helpers.ts`, and export them for each split file.
- **E-17** Give each split file its own copy of the `test.describe(...)` wrapper and the `test.beforeEach(...)` setup, such as `network.use(...)`. Playwright spec files share no scope, so this copy is expected.
- **E-18** Before you delete the original file, compare the exact test names. In `webapp/`, run `./node_modules/.bin/playwright test <old and new files> --list` and remove the `file:line:col` part from each line. The same count is not enough, because the names must match.

For worked splits, read `webapp/e2e/canvas-*.spec.ts` with `canvas.helpers.ts`, and `webapp/e2e/avatars-*.spec.ts` with `avatars.helpers.ts`.
