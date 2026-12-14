# Audit checklist for Go tests

This file is the one list of checks for Go tests. `backend-test-writer` and `backend-builder` check their tests against it before they report. `test-auditor` audits against the same list, so a test that passes this list passes the audit. Each path in this file starts at the repository root.

A real coverage gap or an assertion that cannot fail is `critical`. A weaker pattern is a `warning`.

## Coverage

- Every exported function, method and constructor of the package has a happy-path test.
- Every error that an exported function can return has its own test case. A store test covers each error branch, such as `ErrNotFound`.
- Every boundary value that the card names under Behavior has its own table row. Examples are a size limit and an empty list.
- If the package has a `Run`, `Start` or `main` path, a test covers a clean stop and each failed start.

## Assertions

- A sad-path case asserts the exact error. A store or processor test uses `require.ErrorIs` with the exact `ErrXxx` sentinel. A handler test asserts the exact status code and the body shape. Testing rule TS-11 in `backend-testing-rules` gives the detail. A bare `wantErr: true` passes against a stub.
- A happy-path case asserts real values: the returned fields, the stored row, or the request that a dependency received. A check of `err == nil` alone is not enough.
- A test of a call to another service asserts the request that was sent: the path, the headers and the body.
- A test must be able to fail. Do not assert a value that the test itself gave to a mock.

## Structure

- Tests are table-driven and call `t.Parallel()`. If a test must run alone, it says why in a comment.
- Mocks are generated with `mockgen`. A hand-written mock or stub type is a finding.
- A store test runs on the real test database, through `SetupTestStore` and the `Fixtures` builders.
- A test does not bind a fixed port and does not sleep for a fixed time. It waits for the exact state that it asserts.

## Integration tests

- An integration test asserts each status code of the endpoint, one row for each reason. The rows include 401, each refused role and the id of another account (`.claude/rules/integration-tests.md`).
- An integration test seeds only through the `tests/fixtures` builders.
