# Audit checklist for iOS tests

This file is the one list of checks for the tests in `ios/`. `ios-test-writer` and `ios-builder` check their tests against it before they report. `test-auditor` audits against the same list, so a test that passes this list passes the audit. The rule IDs come from `ios-testing-rules`.

A real coverage gap or an assertion that cannot fail is `critical`. A weaker pattern is a `warning`.

## Coverage

- Each mutating `AppStore` command has a success test and a rollback test (T-4).
- Each DTO has a round-trip test with a plain coder (T-5).
- Each `APIRequest` with a body has a test of its exact keys (T-15).
- Each new or changed primitive has a token-parity test that names its CSS line (T-14).
- Each presenter and each model method has a test for its normal result and for each edge that the card names.
- Each component has one snapshot for each key state, and each screen has one snapshot (T-13).
- Each new screen or flow has one table of scenarios in a UI test, and one accessibility audit (T-11, T-12).
- Each name in the `## Key tests` table of the card exists as `Suite/test`.

## Assertions

- A test asserts a value, not only that a value exists. `#expect(x != nil)` alone is too weak.
- A test on a reference model asserts its fields, because two instances are never equal (T-3).
- A rollback test asserts the restored field and `writeError`, not only one of them (T-4).
- A test on an error asserts the case, such as `APIError.http(status: 404, body: nil)`.
- The expected value is a literal or a seed value. It is not the result of the code under test.

## Determinism

- Fixtures come from `SampleData`, and a test finds an entity by its id (T-6).
- No test reads `Date()`, `Calendar.current` or `Locale.current` (T-6).
- Each snapshot goes through `assertDesignSnapshot`, at rest, with no endless animation (T-7, T-13).
- No code records every time: no `record: .all` and no record override (T-8).
- Each suite works alone and in parallel. It builds its own store, and changes no global state.

## UI tests

- A query uses an accessibility identifier, not the displayed text (T-10).
- A wait uses `waitForExistence(timeout:)`, not `sleep` (T-10).
- The launch environment is the only source of state (T-16).
- An audit handler returns `true` only for an exemption that `ios/decisions.md` records (T-12).
- A screenshot is an attachment for a person, and no assertion uses it (T-17).

## What you cannot check here

No image exists during the lane audit, so do not report a missing baseline. The supervisor records the images after the audits, and `ios-code-reviewer` compares them with the mockups.
