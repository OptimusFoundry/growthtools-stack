---
name: backend-build-recipes
description: Gives the build procedure for one backend lane, the cards of a slice that share a package, under services/, contracts/ or platform/. It covers every card Shape, the audit checklist for tests, the copy of an existing package and the fix of review findings. Use when a test writer or a builder builds or fixes backend cards.
---

# Backend build recipes

A card is one Aijira ticket that plan-writer writes. The card names its Shape on its first line, for example `**Shape:** store`. The card fixes the names, types, signatures, files and test names. If the card holds code or SQL, use that text as it is.

A lane is the cards of one slice that share a package. `scripts/lanes` gives a lane first to `backend-test-writer`, which writes the stubs and the tests, and then to `backend-builder`, which writes the code. A lane key, such as `backend-S3.L2`, works where a card key works.

## Every lane

Do these steps for each lane. Your agent file says which steps are yours.

1. Run `scripts/card-start <lane key>`. It prints your task, the research files for the packages and each card in build order. It sets your write set: the packages of the lane, plus the `## Files` and `## Extra files` of its cards.
2. If it lists research files, read the `## Summary` of each before you open the code. A researcher already found the callers, the data and the tests that the change touches.
3. Read the reference file for each Shape in the lane. The "Shape files" section names it. Also read the rule skills that a card lists under `Rules:`.
4. Read the `## Mirror code` blocks of each card and copy their structure. The `_test.go` block is the test to copy. If a block does not give enough detail, open its mirror file.
5. The test writer writes a stub for each type, function and method that a card adds. The stub compiles and returns `ErrNotImplemented` or zero values.
6. The test writer writes the tests from each `## Tests` table. Give each test the exact name from the table. Use the fixtures, helpers and mocks in the `helpers` column, because the plan already chose them.
7. The test writer runs `scripts/check --red --tests <names> <packages>`. Each test must fail on an assertion or on `ErrNotImplemented`.
8. The builder writes the code, card by card. It runs `scripts/check --tests <names> <packages>` with every package of the lane.
9. If you wrote or changed a test, read `references/audit-checklist.md` and check the test against it before you reply. `test-auditor` audits against the same list.
10. If the check still fails after two fix attempts, stop and reply `FAILED <key>: <failing lines>`.
11. Reply `DONE <key>` with the files that you changed. Name each item that you left out of scope.

The `## Acceptance` table of a card (`| AC | outcome | proven by |`) is the list of done conditions. Each `proven by` test is in the Tests table, so a passing `scripts/check --tests` proves the row. A row marked `manual:` is for the user, so you do not run it.

## A lane without a test writer

A contract lane (Shape `migration` or `contract`) and a lane with no test names get no test writer. Some cards of such a lane still have test names. If none of those tests exists, the builder does steps 5 to 7 before step 8.

## Port a package

Some cards copy or move an existing package. The Behavior of the card says so, and its `### Mirrors` names the source package. For such a card, copy first and then change only what differs:

1. Run `scripts/port-copy --card <lane key> --from <source package> --to <package of the card> --map <old import path>=<new import path>`. Give one `--map` for each import path that changes. If the package name changes, add `--package <name>`.
2. The test writer adds `--tests --only '*_test.go'` to copy the tests. The builder runs the command without `--tests` to copy the code.
3. Read the lines that the script prints. It keeps a file that already exists, and it refuses a path outside your write set.
4. If you copied tests, read `references/audit-checklist.md` and check them against it. A copied test carries the gaps of its source.

## Fix review findings

When the brief of a builder holds `ledger=<path>`, the review of the lane found defects:

1. Run `scripts/ledger list <path> --open`. Each row holds an ID, a severity, a file and line, a rule and the finding.
2. Fix each `critical` row. For a finding on a test, read `references/audit-checklist.md` first, so that the fix passes the next audit.
3. Run `scripts/check --tests <all names> <all packages>` for the lane.
4. Run `scripts/ledger fixed <path> <ID> ...` with each row that you fixed. The auditor of each row checks it again.
5. If you disagree with a row, run `scripts/ledger dispute <path> <ID> <your reason>`. The auditor of the row reads the reason and decides. Do not leave a `critical` row open, because `scripts/lanes` then sends the lane back to you.

If you are an auditor of a lane, read `references/lane-audit.md`. It gives the two audit modes and the ledger commands.

## Limits

These limits apply to every lane:

- Write only in the packages of the lane and the files in `## Files` and `## Extra files` of its cards. You can add or edit `*_test.go` files and `testdata/` in those packages, even if `## Files` does not list them. The write guard denies every other path.
- Change an existing test that the card does not name only to fix compilation or mocks. To make a test pass, change the code, not the test, because a weaker test hides the defect.
- If the card does not give a file, a signature or a decision that you need, stop. Reply `CARD GAP KEY: <what is missing>`, so that plan-writer fixes the card. Do not fill the gap with your own choice.
- Comment sparingly. A comment explains why, not what. Even if the mirror file has more comments, use the comment rule in `services/core/AGENTS.md`.
- To find a Go symbol, its callers or its type, use the Language Server Protocol (LSP) tool: go to definition, find references and hover. If LSP is not available, search the text with `rg`.

## Sad-path assertions

For every Shape, a sad-path case asserts the specific error. A processor or store test uses `require.ErrorIs` with the exact `ErrXxx` sentinel. A handler test asserts the exact status code and body shape (testing rule TS-11 in `backend-testing-rules`). A bare `wantErr: true` is a defect, because it passes against a stub and so the red step proves nothing.

## Shape files

Read only the file for the card's Shape, because the other Shapes do not apply to your card:

- If the Shape is `migration`, read `references/shapes/migration.md`.
- If the Shape is `store`, read `references/shapes/store.md`.
- If the Shape is `processor`, read `references/shapes/processor.md`.
- If the Shape is `handler`, read `references/shapes/handler.md`.
- If the Shape is `worker`, read `references/shapes/worker.md`.
- If the Shape is `edit-existing`, read `references/shapes/edit-existing.md`.
- If the Shape is `integration-tests`, read `references/shapes/integration-tests.md`.
- If the Shape is `client` or `wiring`, use the section with that name below.

## Shape: client

An external client is one package for each upstream service, under `internal/infra/clients/<name>`. Copy the structure of the clients that are already there. A binary goes in `cmd/<name>`. A subprocess call uses `exec.CommandContext` with an argument list only. The configuration comes from `services/core/docs/CONFIGURATION.md`.

For the interface rules, use the processor Shape (A-3). For error wrapping, use `backend-error-rules`.

## Shape: wiring

A wiring card connects code that already exists. It does not add handler or processor bodies. The rules are A-6 and A-7 in `backend-architecture-rules`.

1. For a new feature, add one `Dependencies` field and its constructor calls in `internal/infra/bootstrap/bootstrap.go`. Add one parameter to `api.New`.
2. Register the routes in `internal/infra/api/api.go`, in the group that the card names.
3. Find the insertion points in `api.go` and `bootstrap.go` with LSP. These files are long, so read only the lines around each insertion point.

## Test levels

The card's Tests table already chose the level of each test. This table shows where each level goes:

| Changed | Test level | Location |
|---|---|---|
| Store method | Level 1, store test | `internal/infra/store/<feature>_test.go` |
| Processor method | Level 2, unit test | `internal/<feature>/processor/processor_test.go` |
| Handler endpoint | Level 2, unit test | `internal/<feature>/handler/handler_test.go` |
| API behavior change | Level 3, integration test | `tests/<domain>/api_<resource>_test.go` |

Read the changed file in full, because it is the source of truth for what to test. To inspect its other dependencies, use LSP find references. If you need the table-driven structure, the parallel rules, mock generation or the coverage of a level, read `services/core/docs/TESTING.md`.

## Gotchas

- `scripts/check --red` runs only the named tests, with a 30-second timeout. It passes only when each named test runs and fails. A compile error, a passing test or a test that does not run fails it.
- `scripts/check` looks for each test name in the package that defines it. Run it with every package from `## Package`, or a test name is not found.
- If you run `scripts/check` and it reports that the test database is down, reply `FAILED KEY: test database down`. The supervisor starts the test stack. A builder cannot start it.
- `go generate` runs from the module root as `go generate ./internal/<pkg>`. The mock goes to `mocks_test.go` in the same package.
- Run `scripts/next-migration` to get the next free migration version. The write guard accepts this version even if the card names a version that another branch took.
