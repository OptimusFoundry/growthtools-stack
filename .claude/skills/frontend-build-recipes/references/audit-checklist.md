# Audit checklist for Playwright specs

This file is the one list of checks for Playwright specs in `webapp/e2e/`. `frontend-test-writer` and `frontend-builder` check their specs against it before they report. `test-auditor` audits against the same list, so a spec that passes this list passes the audit. Each path in this file starts at the repository root.

A real coverage gap or an assertion that cannot fail is `critical`. A weaker pattern is a `warning`.

## Coverage

- Every new or changed route, page, form, or visible component has a golden-path test that loads the UI and asserts the main content renders (`E-2`).
- Empty states and loading states each have their own test case when the card lists them under states.
- Every user action that the card adds (clicks, form submits, dialogs, navigation) has a test case (`E-3`).
- Every API call has a table-driven status-code block matching the backend handler `handleError` mapping (`400`, `401`, `403`, `404`, `409`, `422`, `429`, `500` as applicable) plus the relevant 2xx variants such as `empty`, `paginated`, or `partial` (`E-9`).
- A mutation (`POST`, `PUT`, `PATCH`, `DELETE`) drives its status-code table inside the interaction test by triggering the click or submit (`E-12`).
- Network failure uses a separate test with `HttpResponse.error()`, outside the status-code table (`E-11`).

## Assertions

- Every test asserts visible UI that the user sees: a toast (`getByRole("status")` or `getByRole("alert")`), an inline `Alert`, a redirect URL, a dialog, or an empty state (`E-10`).
- Assertions check exact, deterministic text or state. Do not assert only `expect(body).toBeTruthy()` or a truthy container, because it passes on any page (`E-10`).
- A test must be able to fail. Do not assert only that a mock was called without asserting the resulting UI.
- Test names are valid TypeScript string literals and match the card's `## Tests` table.

## Locators and mocks

- Locators use `getByRole`, `getByLabel`, or `getByText` scoped to a named region (`E-4`). Do not use `getByTestId`, coordinates, or wrapper elements added only for test IDs.
- API mocks use Mock Service Worker (MSW) through the `network` fixture (`network.use(...)`) from `webapp/e2e/fixtures/test.ts` (`E-5`). Do not use `page.route` for API mocks.
- Each new endpoint has a default 2xx handler in `webapp/e2e/handlers/<domain>.handlers.ts` and a `<domain>Scenarios` object with named factories for every non-2xx status and 2xx variant (`E-6`, `E-7`).
- Every handler array is registered in `webapp/e2e/handlers/index.ts` (`E-8`).
- Each spec file is 600 lines or fewer (`E-15`). Split larger specs by top-level `describe` block into `<feature>-<concern>.spec.ts` with shared helpers in `<feature>.helpers.ts` (`E-16`).
