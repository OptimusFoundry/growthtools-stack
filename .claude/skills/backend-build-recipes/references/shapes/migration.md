# Shape: migration

A migration card adds one Flyway migration file for a backend card. A card is the Aijira ticket that you build. The rule is S-7 in `backend-store-rules`. If you need the full migration format, read the migration section of `services/core/docs/STORE.md`.

## Steps

1. Run `scripts/next-migration` to get the version. A count of the files by hand can give a number that another branch already uses.
2. If the card's version is already in use, use the version that `scripts/next-migration` printed. Keep the rest of the file name. The write guard, a hook that limits your writes to the card's files, accepts this change of name.
3. Create `database/migrations/V<version>__<description>.sql`. Pad the version to 4 digits, for example `V0043__add_widgets.sql`.
4. Start the file with `CREATE EXTENSION IF NOT EXISTS "uuid-ossp";`.
5. Give every new table these columns: `id UUID PRIMARY KEY DEFAULT uuid_generate_v4()`, `account_id UUID NOT NULL REFERENCES accounts(id)`, `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`, `updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()` and `deleted_at TIMESTAMPTZ`.
6. Add a `CREATE INDEX` for each column that a `WHERE` clause filters on.
7. Add the constraints and foreign keys that the card lists, and no others.
8. If the migration creates a table, add its row to `database/owners.yml` as `<table>: core`, in name order. The card lists `database/owners.yml` in its Files.
9. If the card does not give the values of an enum, find them in `enums.go`. Use the Language Server Protocol (LSP) hover action. If LSP is not available, search with `rg`.

## Limits

- Flyway already applied each existing `V` file, so change none of them. To change a schema, add a new migration.
- A migration card has no Go tests, so `scripts/check` has nothing to run. The store card that comes next proves the schema.
