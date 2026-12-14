# database

The schema for every service: one Flyway stream, the migrator image and the table owners. This directory holds no Go code.

## Layout

| Path | Holds |
|---|---|
| `migrations/` | the Flyway migrations, `V{version}__{description}.sql` |
| `dbmigrator.dockerfile`, `entrypoint.sh` | the migrator image that the workflow runs before each deploy |
| `owners.yml` | the owning service of each table |

## Migrations

- There is one Flyway stream for all services. Do not add a second migrations directory.
- Get the next version from `scripts/next-migration`. Do not count files by hand.
- Do not change an applied file. Flyway runs on production after each merge to `main`, and an edit breaks the checksum. To change the schema, add the next `V` file.
- The migration format is in [STORE.md](../services/core/docs/STORE.md#migration-format) and in the `backend-store-rules` skill (S-7).

## owners.yml

- `tables` lists every table of the `public` schema except `flyway_schema_history`, sorted by name. Each table has one owner from the `services` list. Today `core` is the only service and owns every table.
- Only the owner writes or locks a table. Another service can read it.
- If a migration creates a table, add its row in the same PR. If a migration drops a table, remove its row.
- `packages` maps each directory that holds SQL to its service. If you add a directory with SQL, add its row in the same PR.
- `column_writes` lists the columns that a service can update in a table of another owner. That service can also lock the rows of that table.
- `dynamic_writes` lists each `file#Func` that builds the table name of a write at run time, with the reason.

Two tests check the file:

| Test | Package in `services/core/` | Checks | Needs the database |
|---|---|---|---|
| `TestOwners` | `internal/infra/store` | `tables` and `services` against the migrated schema | yes |
| `TestOwnerWrites` | `internal/infra/ownerlint` | the SQL in the Go source against every section of the file | no |

If you run one of them by hand, add `-count=1`, because Go does not see a change of `owners.yml` or of a migration.

To fix a failure, read [Table owners](../services/core/docs/STORE.md#table-owners).
