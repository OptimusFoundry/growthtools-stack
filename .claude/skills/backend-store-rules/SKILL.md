---
name: backend-store-rules
description: Gives the seven store-layer rules for the Go services under services/. They cover query constants, soft delete, tenant isolation, list results, deletes, updates, Flyway migrations and table ownership. Use when a task writes, edits, tests or reviews store-layer code in a service under services/. This includes a method on `*Store` under `internal/store/` or `internal/infra/store/`, a SQL query constant and a Flyway migration.
---

# Store layer rules (Go services)

These rules apply to each query, each `*Store` method (`services/<svc>/internal/store/` or `services/<svc>/internal/infra/store/`) and each migration in `database/migrations/`. Each rule is one line. The arrow at the end of a rule points to the doc section that holds the worked example. When you need the example or the full reason, read that section. A card is the build ticket that one builder works on, and its Files section lists each file that the builder can change.

`database/owners.yml` names one owner service for each table. Only the owner writes the table. Another service can read it, so a migration that changes a column can break that reader.

## Rules

- **S-1** Put each SQL query in a package-level `const` string. List each column by name and do not write `SELECT *`, because a new table column then breaks the row scan. `→ services/core/docs/STORE.md#sql-query-constants`
- **S-2** Put `deleted_at IS NULL` in every query and `account_id` in every `WHERE` clause. Without them, a query returns deleted rows or the rows of another account. `→ services/core/docs/STORE.md#sql-query-constants`
- **S-3** Build each list result with `make([]T, 0)`, not `var xs []T`. A nil slice serializes as JSON `null`, and the client expects `[]`. `→ services/core/docs/STORE.md#list-operations--nil-slice-gotcha`
- **S-4** Delete with a soft delete (`SET deleted_at`). Check `RowsAffected()`. If it is 0, return `ErrNotFound`. `→ services/core/docs/STORE.md#delete-operations-soft-delete`
- **S-5** Update with `RETURNING`, and use `COALESCE($n, column)` for each optional field. Map `sql.ErrNoRows` to `ErrNotFound`. `→ services/core/docs/STORE.md#update-operations-returning`
- **S-6** Give each `Store` method a pointer receiver. Use only parameterized queries with numbered placeholders such as `$N`, because SQL built from strings allows SQL injection. `→ services/core/docs/STORE.md#store-method-structure`
- **S-7** Name each migration `V{version}__{description}.sql` and use `uuid-ossp`. Every table gets `id`, `account_id`, `created_at`, `updated_at` and `deleted_at`. Do not edit an applied migration. Add the next `V` file instead, because Flyway fails the checksum check of an edited file. If a migration creates a table, add its row to `database/owners.yml` and list that file in the card Files. `→ services/core/docs/STORE.md#migration-format`

## Gotchas

- A Go test that checks `len(xs) == 0` also passes for a nil slice. Only a check of the JSON response shows the `null` that S-3 prevents.
- `Exec` returns no error when the `WHERE` clause matches no row. Without the `RowsAffected()` check of S-4, a delete of a missing row reports success.
- `sql.ErrNoRows` comes only from a single-row scan. A list query that matches no row returns no error, so a list returns an empty slice, not `ErrNotFound`.

## Findings

When you flag a violation, cite the rule ID, for example `S-2: missing account_id in WHERE`. A reviewer can check a finding that names a rule ID. A finding such as "soft-delete issue" names no rule, so a reviewer cannot check it.
