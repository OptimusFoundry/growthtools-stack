# Table owners and live docs change brief

**Epic:** MEER-70   **Date:** 2026-12-14   **Size:** S

This is step 7, the last step of [the move to saas-template 2.0](../superpowers/specs/2026-12-14-template-v2-migration-design.md).

## Problem

Core is the only service today, but the template expects more services on the same database. Nothing in this repo records which service owns a table, so nothing stops a second service from writing a table of core. The harness already reads `database/owners.yml`, and the file does not exist here.

Several live docs also describe code that is gone. Both `KAFKA_SETUP.md` files describe a webhook service. `CONFIGURATION.md` and `services/core/Readme.md` name variables and compose files that do not exist.

## Scope

In:

- `database/owners.yml`, with `core` as the owner of every table of the current schema.
- The two owner tests of the template, with the module names of this repo.
- The live docs: the backend docs, the READMEs and the Kafka setup doc.

Out:

- A change to the schema, a migration, a query or any production Go code.
- A move of store methods into packages for each owner.
- Old plans, briefs, PRDs and research docs.
- The harness files under `.claude/` and `.agents/`, because foundry-harness owns them.

## Constraints

- The source of both tests is the `saas-template` repo: `services/core/internal/infra/store/owners_test.go` and `services/core/internal/infra/ownerlint/owner_writes_test.go`. Copy them, and change only what the module name, the directories and the owners of this repo need. The fixtures inside the write test can keep the example services of the template, because they test the scanner and not this repo.
- `TestOwners` needs the test database. `TestOwnerWrites` needs no database and runs with `go test -short`.
- `column_writes` and `dynamic_writes` hold no entry that this repo does not need. An entry for `catalog-sync` in `packages` is correct only if that command holds SQL.
- The production image does not contain the new file or the tests, so the behavior of production does not change.

## Acceptance checks

1. AC1: `database/owners.yml` lists every table of the migrated schema except `flyway_schema_history`, in name order, each with the owner `core`.
2. AC2: a test fails if a table has no owner row, if an owner row names no table, or if an owner is not in the list of services.
3. AC3: a test fails if Go source outside a listed store package writes or locks a table, or if a service writes a table of another owner. It passes on the current source.
4. AC4: the write test runs in the unit test step of the workflow, and the schema test runs in the store test step.
5. AC5: `database/AGENTS.md` and `services/core/docs/STORE.md` say how to add an owner row and how to fix each failure of the two tests.
6. AC6: no live doc names the webhook topic, the webhook consumer group, the old Kafka variables or a compose file that does not exist. Each relative link in the changed docs points to a file that exists.
