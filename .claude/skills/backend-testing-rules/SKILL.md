---
name: backend-testing-rules
description: Gives the twelve testing rules for Go tests in the services under services/, in platform/ and in contracts/. They cover table-driven tests, parallel runs, assertions, test names, store tests on real Postgres, mocks, integration tests and the checks before done. Use when a task writes, edits or reviews a Go test there. This includes store tests under `internal/store/` or `internal/infra/store/`, processor and handler unit tests and integration tests under `tests/`.
---

# Testing rules (Go backend)

These rules apply to each Go test in `services/<svc>/`, `platform/` and `contracts/`. Each rule is one line or one short list. The arrow in a rule points to the doc section that holds the worked example. When you need the example or the full reason, read that section.

## Rules

- **TS-1** Make every test function table-driven. Use a one-element table even for a single case, so that a new case is one new row. `→ services/core/docs/TESTING.md#universal-rules-apply-to-all-test-levels`
- **TS-2** Call `t.Parallel()` in the outer test function and in every sub-test, so that shared state shows up as a test failure. `→ services/core/docs/TESTING.md#universal-rules-apply-to-all-test-levels`
- **TS-3** Use `require` for fatal preconditions and `assert` for field-level checks. `→ services/core/docs/TESTING.md#universal-rules-apply-to-all-test-levels`
- **TS-4** Name each sub-test for its scenario, such as `"returns 404 when post does not exist"`. Do not use names such as `"case1"`, because a failure then does not say what broke. `→ services/core/docs/TESTING.md#universal-rules-apply-to-all-test-levels`
- **TS-5** Run store tests against real Postgres through `SetupTestStore(t)`, and skip them with `if testing.Short() { t.Skip(...) }`. Cover the success case and each error branch of each exported method. Create needs the insert and a constraint violation, and Get needs found, not found and wrong account. List needs populated, empty and filtered, and Update and Delete need success and not found. `→ services/core/docs/TESTING.md#level-1-store-tests`
- **TS-6** In unit tests, use only gomock mocks that `mockgen` generates. Put a `go:generate` directive in each file. After each interface change, regenerate the mocks. Cover each `handleError` branch. `→ services/core/docs/TESTING.md#level-2-processor--handler-unit-tests`
- **TS-7** Tag each integration test `//go:build integration`. The app boots in process: `testenv.Start` wraps the real Gin router in one `httptest.Server` against the real Postgres of the test stack. `→ services/core/docs/TESTING.md#level-3-integration-tests-in-process-server`
  - For layout, fixtures, waits, names and what to leave out, read `.claude/rules/integration-tests.md`.
  - Use one package per domain under `tests/<domain>/`, with `api_`, `events_` and `behaviour_` files.
  - Give each endpoint one table, with a row for each distinct reason for each status. Include 401, the refused roles and the ID of another account.
  - Build state with the builder fixtures in `tests/fixtures`. Do not insert rows inline, so that each test keeps its setup in one place.
  - After a mutation, assert the database row through the store handle.
- **TS-8** Before you call a task done, run each test level that you touched. If an interface changed, run `go generate ./...`. Before you push, run `make test`. `→ services/core/docs/TESTING.md#before-completing-any-task`
- **TS-9** Do not integration-test a path that calls a third-party service (Stripe, Resend, OAuth providers, social platforms), except through the mock `httptest.Server`s. A test must not depend on an outside service. Processor and handler unit tests with gomock cover those paths. `→ services/core/docs/TESTING.md#level-3-integration-tests-in-process-server`
- **TS-10** Name each value for what it holds, so that a reader can follow a test without the setup code. `→ services/core/docs/TESTING.md#universal-rules-apply-to-all-test-levels`
  - End each fixture name in `Fixture`, such as `slackFixture := newSlackFixture(t)` or `hostFixture`. Do not use `f`, `w`, `e`, `g` or `h`.
  - Name each result for what it holds, such as `run`, `approval` or `openPRResult`. Do not use `res`, `out`, `raw`, `first` or `second`.
  - Spell out the domain in helper names, such as `startApprovalHost`. Do not use per-file abbreviation prefixes such as `slk`, `apv` or `trg`.
  - Keep `err`, `tt`, `ctx`, `t` and loop indexes short.
- **TS-11** In each sad-path case, assert the specific error. Store and processor tests use `require.ErrorIs` against the exact `ErrXxx` sentinel. Handler tests assert the exact status code and body shape. A bare `wantErr: true` or `assert.Error` also passes against an unimplemented stub. It then defeats the red phase, the test-first step in which each new test must fail against the stub. `→ services/core/docs/TESTING.md#universal-rules-apply-to-all-test-levels`
- **TS-12** In store tests, call `createTestAccount(t, s)` in each case. Do not share accounts across cases, because parallel cases then see the rows of each other. Add a unique suffix (`uuid.New().String()[:8]`) to each string with a unique constraint. Use the enum constants from `enums.go`, not string literals. `→ services/core/docs/TESTING.md#level-1-store-tests`

## Gotchas

- `go test -short` skips every store test. A green short run gives no result for the store layer.
- A gomock mock fails the test on a call that no `EXPECT()` covers. If you add a processor call, add its expectation in each case that reaches it.

## Findings

When you flag a violation, cite the rule ID, for example `TS-2: missing t.Parallel() in sub-test`. A reviewer can check a finding that names a rule ID. A finding such as "parallelism issue" names no rule, so a reviewer cannot check it.
