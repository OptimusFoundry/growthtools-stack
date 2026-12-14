# Shape: integration-tests

An integration-tests card adds or changes Level 3 API tests for a backend card. A card is the Aijira ticket that you build. The rules are TS-7, TS-9 and TS-10, the testing rules (TS) in `backend-testing-rules`. Before you write a test, read `.claude/rules/integration-tests.md`. It gives the three kinds of test, the domain layout, the fixtures, the waits, the names and what to leave out. If you need the in-process start or the worked API table, read Level 3 in `services/core/docs/TESTING.md`.

## Steps

1. Open the domain package that you add to. If it does not exist, open the nearest model, such as `tests/webhooks/`, `tests/projects/` or `tests/runs/`.
2. Read the `*_support_test.go` file of that package and one `api_*_test.go` file.
3. Before you write a new builder or wait, look for one in `tests/fixtures` and `tests/testkit`.
4. List the status codes and error branches of each handler method under test. Use the Language Server Protocol (LSP) go to definition action on each method. If LSP is not available, search with `rg`. The handler file is long, so read only those methods.
5. In `services/core/tests/<domain>/api_<resource>_test.go`, write one table for each endpoint. Name the table for what it checks, for example `TestGetWebhookReturnsStatusPerTarget`.
6. Write one row for each different reason for each status. Start each row name with the status and then give the reason.
7. If the endpoint checks access, add a 401 row with no token and a 403 row for each refused role.
8. If the endpoint takes an ID, add two 404 rows. One row uses a missing ID, and one uses the ID of another account.
9. Build the caller and the target of each row with a call struct and constructors from the support file.
10. Get the state from the `tests/fixtures` builders. If no builder fits, add one there. Its name ends in `Fixture` or `FixtureBuilder`, and it asserts its own setup calls.
11. On success, assert the body. If the endpoint changes data, also assert the database row through the store.
12. Put event flows in `events_<topic>_test.go` and multi-step behavior in `behaviour_<topic>_test.go`. A new domain package needs a `main_test.go` that calls `testenv.Main(m)`.
13. Run `scripts/check --tests <names> services/core/tests/<domain>`. It runs the named tests with the integration stubs. It builds the stubs one time and uses them again while their sources do not change.

## Limits

- The app starts in the test process. `testenv.Start` puts the real Gin router in an `httptest.Server` against the real Postgres of the test stack, which Flyway migrates. You do not start a server process.
- If `scripts/check` reports that the test stack is down, reply `FAILED KEY: test database down`. The supervisor starts it.
- Get all state from fixture builders. A test file has no `Exec` call, no SQL literal and no store call that changes state. Setup inside a test is hidden from the fixtures.
- Wait for the exact state that you assert. A wait on a sentinel can pass before the state is ready.
- Outside `tests/loop`, end a test when the run reaches the loop. Only `tests/loop` drives turns, against the model stub.
- Assert only API responses and stored state. Agent replies, metrics and logs change too often to assert.
- Apply the TS-10 names to each line that you write or touch. Fixture names end in `Fixture`. A result has the name of what it holds. Helper names have no short prefixes. A separate sweep renames code that you do not touch.
- Name tests, rows and files for the behavior. A milestone, acceptance or ticket ID, or a demo or walkthrough word, gets out of date.
- When you move or rewrite tests, keep every row. Split rows that test two reasons, and merge only exact duplicates.
- To prove that no row is lost, count the rows with `grep -c` before and after the move.
- Lint, sharding and repeated runs belong to the supervisor and to CI, not to you.
