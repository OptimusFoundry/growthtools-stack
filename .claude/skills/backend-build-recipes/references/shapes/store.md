# Shape: store

A store card adds or changes methods on `*Store` for a backend card. A card is the Aijira ticket that you build. The rules are S-1 to S-6 in `backend-store-rules`. If you need more detail on the store layer, read `services/core/docs/STORE.md`.

The files are `internal/infra/store/<feature>.go`, its `_test.go` file, and the model struct. The model struct goes in `db.go`, or in a new file if the card says so.

## Code

1. To find the insertion point, go to the `Store` struct in `db.go` with the Language Server Protocol (LSP) tool. If LSP is not available, search with `rg`.
2. To check the structure of a method, inspect `services/core/internal/infra/store/account.go` with LSP. If LSP does not give enough detail, read that file in full.
3. Write each query as a package-level `const` with an explicit column list (S-1). Filter every query on `deleted_at IS NULL` and on `account_id` in its `WHERE` clause (S-2).
4. Write each method by its operation:
   - Create inserts the row and returns the created row.
   - Get returns one row. It changes `sql.ErrNoRows` to `ErrNotFound`.
   - List starts the result with `make([]T, 0)` and applies the filters (S-3).
   - Update uses `COALESCE` for optional fields and `RETURNING`. It changes `sql.ErrNoRows` to `ErrNotFound` (S-5).
   - Delete is a soft delete through `SET deleted_at`. It checks `RowsAffected()` and returns `ErrNotFound` if the count is 0 (S-4).
5. Use the enum constants from `enums.go` for enum values. A string literal does not change when the enum changes, so it drifts from the schema.

## Tests

Store tests are Level 1 tests: tests of store methods against the real test database. The rules are the testing rules TS-5 and TS-12 in `backend-testing-rules`.

1. Write `TestStore_MethodName` as a table-driven test with one case for each branch. The card's Tests table gives the names.
2. Read `internal/infra/store/test_helpers_test.go` in full for the helpers (`SetupTestStore`, `createTestAccount`, `strPtr`, `intPtr`). Read `account_test.go` in full as the style example. These two files give all the patterns, so read no other test file.
3. In each case, call `createTestAccount(t, s)` to get a new account. Cases that share an account see each other's rows and fail at random.
4. Add a unique suffix such as `uuid.New().String()[:8]` to each string field with a unique constraint.
5. Assert the specific sentinel, for example `require.ErrorIs(t, err, store.ErrNotFound)`, or the exact constraint error.
6. To get a constraint name or a foreign key, use LSP hover on the migration file. If LSP is not available, search the migration with `rg`.
7. Store tests need the test database. If `scripts/check` reports that the test database is down, reply `FAILED KEY: test database down`. The supervisor starts it.
