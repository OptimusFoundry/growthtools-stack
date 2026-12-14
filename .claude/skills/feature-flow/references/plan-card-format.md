# Plan and card format

This file is the format of a tech plan and of each lean card in it. `plan-writer` and `plan-card-writer` read it before they write a plan head or a ticket section. `plan-critic` and its checkers read it when they judge a card. `scripts/plan-assemble` and `scripts/plan-lint` parse this format, so write it exactly.

Paths in this file are relative to the repository root. A card uses repository-root paths only (`services/...`, `webapp/...`, `database/migrations/...`), because builders run from the root and an absolute path differs on each machine.

## Contents

- Terms
- The plan head
- Slices
- Cross-service boundaries
- Ticket sections
- An example card
- Card rules
- The Mirrors block
- The Rules line
- Test levels
- What plan-assemble sends
- The written plan

## Terms

- A product requirements document (PRD) states what to build. A change brief (`docs/briefs/<slug>.md`) takes its place for refactor, infrastructure and re-architecture work.
- An acceptance criterion (AC) is a numbered, testable outcome in the PRD or brief, such as `AC3`.
- An epic is the Aijira item for the feature. Aijira is the ticket system, and `scripts/tickets` is its command-line tool.
- The Epic Blueprint is the plan head. Aijira keeps it on the epic with a `blueprint_version`.
- The skeleton table is the `## Tickets` table of the plan head, with one row for each card of the epic.
- A card is one ticket section. One builder (`backend-builder` or `frontend-builder`) builds one card.
- A lean card holds pointers and decisions, not code. It names the code to copy and the contract parts to read. It does not paste them.
- A fragment is one file under `docs/plans/.fragments/<slug>/`. `scripts/plan-assemble` joins the fragments into the plan.

## The plan head

`plan-writer` writes the head to `docs/plans/.fragments/<slug>/_head.md`. No size limit applies. The head holds these parts, in this order:

1. The title `# <Feature> — Tech Plan`.
2. The header line. Write `**Brief:** docs/briefs/<slug>.md` in place of `**PRD:**` for a change brief.
3. `## Tickets` with the skeleton table. The Epic cell is the epic key. `plan-assemble` ignores the Status column.
4. `## Shared contract` with `### Entities`, `### Endpoints` and `### Errors`. If they apply, add `### Callers` and `### Cross-service boundaries`.
5. A `## Slices` table.
6. An optional `## Later parts` list. Each line names one other epic of the same input document, with its goal and its AC refs (`AC4, AC5`).

```markdown
# Platform connections — Tech Plan

**Epic:** AIJ-12   **PRD:** docs/prds/2026-07-01-platform-connections.md   **Scope:** full-stack

## Tickets
| Ticket | Epic | Layer | Depends-on | AC refs | Status |
|--------|------|-------|-----------|---------|--------|
| B1 | AIJ-12 | db  | —      | AC1,AC2 | Todo |
| B2 | AIJ-12 | api | B1     | AC1,AC3 | Todo |
| F1 | AIJ-12 | fe  | B2     | AC4     | Todo |

## Shared contract
### Entities
`platform_connections`: id (uuid), account_id (uuid, FK accounts), platform (string),
access_token (string, secret), refresh_token (string?, secret), expires_at (timestamp?),
timestamps + soft-delete.
### Endpoints
- POST /api/protected/platform/connect — req { platform, code } → 201 { id, platform, connectedAt }
- GET  /api/protected/platform/connections → 200 [{ id, platform, connectedAt }]
- DELETE /api/protected/platform/connections/:id → 204
### Errors
invalid platform → 400 · already connected → 409 · not found → 404
### Callers
- `services/core/internal/infra/store/db.go` unchanged
```

Keep the skeleton table header exactly as shown. `plan-assemble` matches the header string, so a seventh column (for example `Rules`) makes the table unreadable. A Depends-on cell names skeleton IDs (`B1`, `B2–B4`) or existing keys (`AIJ-9`).

Each backticked file in a `### Callers` bullet must be in the `### Files` block of a card, or the bullet must say `unchanged`. `scripts/plan-lint` rejects each other caller.

## Slices

The `## Slices` table has one row for each slice, in build order:

- The first column names the slice.
- One column lists the skeleton IDs of the slice, comma separated, one ID for each ticket. Do not use ranges. `plan-assemble` replaces each ID with its ticket key, and sends the slice name in the `slice` field of each card.
- Put each builder card in exactly one slice.
- A card can depend only on a card in its own slice or in an earlier slice.

Every slice of the epic has cards before the first slice builds. A slice holds at most 12 cards. `## Later parts` names only the acceptance criteria that another epic covers.

`scripts/plan-lint` rejects a dependency on a later slice, and a card in no slice or in two slices.

```markdown
## Slices
| Slice | Goal | Tickets |
|---|---|---|
| S1 | Store, API and page | B1, B2, F1 |
```

## Cross-service boundaries

If the tickets touch two or more services (`services/<svc>/`), add `### Cross-service boundaries` under `## Shared contract`. Write it in this form:

1. Give the 5 items that follow as a 5-row table or as 5 numbered items with concrete values.
2. Give each item its own list item, table row or `####` heading.
3. In a list item, put the value after the label and a `:`.

`scripts/plan-lint` rejects a missing item, a label with no value, and `TBD` or `TODO` outside code blocks. The 5 items are these:

1. **Error code and status mapping:** each callee domain error, its wire code, its detail shape and its caller mapping. Cover epoch, conflict, and resource or host state mismatches.
2. **Timeout and retry budget:** the client timeout, the server handler timeout, the probe timeout and the retry and backoff rules for each endpoint. For a long-running remote call, keep the client timeout larger than the server handler timeout.
3. **Payload and stream limits:** the request body, response body, and queue or buffer limits on the client and on the server. Make sure that neither side truncates or rejects a valid call.
4. **Auth, trace and test-environment propagation:** the forwarded service tokens, the tenant or account scopes, and the trace or correlation headers. List the `env.test` URLs, the Kafka topics or retry metadata, and the `testenv` fake reset hooks.
5. **Shutdown order and drain budget:** stop intake, drain in-flight calls and jobs, flush the outbox and Kafka, then close the database. Each service's drain timeout fits inside the stop budget of the orchestrator.

## Ticket sections

Each ticket section is one lean card. A card fixes every choice, and it is much shorter than the code that it produces.

Write out in full only the text that is the spec. This text is migration SQL, enum values, error messages, routes, JSON shapes and test tables. Do not write Go function bodies or JavaScript XML (JSX), because the builder writes them from the mirrors. `scripts/plan-lint` rejects a card that holds a Go function body or a JSX return.

Start the section with the heading `## <ID> — <title>`. Use the ID, title, Depends-on and AC refs of the skeleton row. Then write these lines and blocks, in this order:

1. A `**Rules:**` line. See "The Rules line".
2. A `**Shape:**` line. See "Card rules".
3. The `### <Section>` blocks, in the order of the table that follows.

| Block | Required on |
|---|---|
| Goal | every card |
| Package | every card, except an iOS card |
| Files | every card |
| Extra files | no card |
| Mirrors | every card |
| Contract | a card that uses the shared contract |
| Behavior | every card, except a `migration` or `contract` card with nothing to decide |
| Key tests | every backend card, except `migration` and `contract`, and each iOS card that adds a model, a store command, a request, a design-system entry, a screen or a UI test |
| Acceptance | every card |
| Out of scope | no card |
| Hints | no card |

Use a `###` heading for each block, because `plan-assemble` promotes only `###` headings to `##`. The old `**Label:**` bold-line form does not work. A fragment holds only ticket sections. `plan-assemble` rejects any other `##` heading.

Do not write a `## Mirror code` block or paste contract text. `plan-assemble` sends pointers, and the builder reads the code and the Blueprint itself.

## An example card

```markdown
## B2 — Store: platform connections methods
**Rules:** backend-store-rules:S-1, backend-store-rules:S-4
**Shape:** store

### Goal
Store methods for platform connections, scoped to the account.

### Package
services/core/internal/infra/store

### Files
- `services/core/internal/infra/store/platform_connections.go` (new)
- `services/core/internal/infra/store/platform_connections_test.go` (new)

### Mirrors
`services/core/internal/infra/store/webhook.go#CreateWebhook`, `services/core/internal/infra/store/webhook_test.go#TestCreateWebhook`

### Contract
Contract refs: Entities > platform_connections; Errors

### Behavior
1. CreateConnection(ctx, CreateConnectionParams) (PlatformConnection, error): WHEN (account_id, platform) already has a live row, return ErrPlatformAlreadyConnected.
2. DeleteConnection(ctx, id, accountID uuid.UUID) error: soft-delete. WHEN no row is affected, return ErrNotFound.

### Key tests
| name | setup | helpers | call | expect |
|---|---|---|---|---|
| TestCreateConnection_duplicate | one live row | SetupTestStore, Fixtures.Account | CreateConnection same platform | ErrPlatformAlreadyConnected |
| TestDeleteConnection_missing | none | SetupTestStore, Fixtures.Account | DeleteConnection random id | ErrNotFound |

### Acceptance
| AC | outcome | proven by |
|---|---|---|
| AC1 | A second connect for the same account and platform returns ErrPlatformAlreadyConnected | TestCreateConnection_duplicate |
| AC3 | Deleting a connection that does not exist returns ErrNotFound | TestDeleteConnection_missing |

### Out of scope
Handlers and processors (B3).
```

## Card rules

### Shape

The `**Shape:**` line holds one of `contract`, `migration`, `store`, `processor`, `handler`, `worker`, `client`, `wiring`, `edit-existing`, `integration-tests`, `page`, `component`, `hook`, `e2e`, `fe-wiring`, `ios-model`, `ios-store`, `ios-networking`, `ios-design-system`, `ios-screen`, `ios-uitest` or `ios-wiring`. `scripts/plan-lint` rejects any other value.

Use Shape `contract` for an additive part that other cards of the slice need first. Examples are a shared type and Mock Service Worker (MSW) stubs. The supervisor builds these cards first. It runs `scripts/contract-probe` and commits them. Then the other cards of the slice start. A `contract` card needs no Key tests table.

### Package

Package lists repository-root directories, one on each line:

- A backend card lists 1 to 4 directories under `services/`, `platform/`, `contracts/` or `database/migrations`.
- A frontend card lists exactly one feature folder under `webapp/src/`.
- An iOS card has no Package block. Its Files are its whole write scope, so list each file, the test files included.

`scripts/plan-lint` rejects a file path, a duplicate, a value with a space or a comma, and a directory outside these roots. `plan-assemble` sends the list in the `packages` field.

### Files

Files are bullets. Each bullet is one backticked repository-root path with an optional `(new)` at the end. A builder can write each listed file and each file in its packages. A hook blocks every other write.

- List every file that the card touches, test files included.
- Mark each file that does not exist yet `(new)`.
- List each migration of a card that owns `database/migrations`.

`scripts/plan-lint` rejects a path that does not exist, unless a card of the same or an earlier slice marks it `(new)`. It skips done and canceled cards. When another migration has the version of a migration, the build can renumber it. `plan-lint` accepts any migration with the same `__<name>.sql`.

### Extra files

`### Extra files` lists shared files outside the card packages, one backticked path for each bullet. It is optional. `plan-assemble` already copies each Files path outside the packages into the `extra_files` field. So a path in Files needs no Extra files entry. `plan-lint` and the `### Callers` check read only Files, so put each file that the card changes in Files.

### Dependencies

Two cards can share a directory or a file without a dependency. Add a Depends-on link only for a real need. A real need is a type, a migration, or wiring that uses the code of the other card. A false link makes builders run one at a time.

`scripts/plan-dag --fragments <slug> --check` reads the Go import graph. It rejects a card that imports a package of another card without a Depends-on link, a package overlap between parallel cards, and a cycle. `scripts/plan-lint` runs the same check, and it warns when 70% or more of the cards form one chain.

### Card size

Size a card as one cohesive capability, not as one package. One good example is a contract type with its store method, processor and handler for one endpoint. Keep the packages of a card in one domain and one slice. A slice holds at most 12 cards. `scripts/plan-lint` warns above 25 builder cards in a plan and rejects more than 40. Split a card only in these cases:

- Its packages do not fit in the context of one builder.
- It needs more than 4 packages, or two layers.
- Another card in the same slice needs one of its packages first.

### Commands

A builder runs only the card toolchain: `scripts/check`, `go generate`, read-only git and search. Do not tell a builder to run `sed -i`, `flyway`, `docker`, `make test-up`, `psql`, `go mod tidy`, `go get`, `npm install`, `pnpm add`, `git commit`, `git add` or `git checkout`. Give that step to the supervisor, because these commands change shared state: modules, packages, the database or git. `scripts/plan-lint` warns on each one.

### Key tests

Key tests is a Markdown table with the columns `name | setup | helpers | call | expect`. Write one row for each case. The heading `### Tests` also works.

- The first column is `name`. Backend names are Go test function names (`TestX` or `TestX/subtest`).
- The table is required for every backend Shape except `migration` and `contract`. `scripts/plan-lint` rejects a missing table, an empty table and a name that is not a Go test name.
- The `helpers` column names the exact fixtures, test-kit helpers and mocks, such as `SetupTestStore`, `Fixtures.Account` and `mocks.NewMockWebhookStore`. `scripts/plan-lint` warns when it names none.
- Confirm each name with the Language Server Protocol (LSP) tool. If LSP is not available, confirm it with `grep`.
- An iOS name is `Suite/test`, such as `TripStoreTests/completeStopRestoresOnFailure`. The suite is in a test file that the Files block lists. Do not list a snapshot image, because it belongs to the card of its test file.
- Frontend tables are optional and hold E2E names, because Playwright is a manual step.

### Behavior

Behavior holds one or two lines for each function, with its signature and its error cases. For a frontend page, it holds the selector contract. For an iOS screen, it holds the mockup path, the chrome intent, the states and the accessibility identifiers. The builders write their tests first from these lines. Do not write "appropriate", "as needed", "etc.", "if necessary" or "handle errors". `scripts/plan-lint` warns on each, because the card must state the exact choice.

### Acceptance

Acceptance is a Markdown table `| AC | outcome | proven by |`.

- Write one row for each AC ref of the ticket, each with an observable outcome.
- In `proven by`, name one or more tests from the Key tests table of the card. For a check that only the user does, such as a Playwright spec, write `manual: <who runs what>`.
- For behavior with no AC in the PRD, write `-` in the AC column.
- Do not put shell commands in Acceptance, because the builder proves an outcome with tests, not with commands.
- Do not write "every Behavior line has a passing test" or "the gate passes". The card-done hook already requires each named test to pass.

`scripts/plan-lint` rejects a card with no Goal or no Acceptance. It warns on a missing AC row, an unlisted test, a shell command and that boilerplate.

### Test mirror

Every backend card except `migration` and `contract` names one existing test in `### Mirrors` as `path_test.go#TestFunc`. The new tests copy this test. `scripts/plan-lint` warns when the test mirror is missing.

### Contract refs

`### Contract` holds one line, such as `Contract refs: Entities > platform_connections; Errors`. Separate the refs with `;`. Each ref names a subsection of `## Shared contract` in the plan head. Write only the line. `plan-assemble` and `plan-lint` reject a ref that names nothing in the head. The builder reads the Blueprint for the text.

### Values that a script decides

Do not write a value into a card that a script decides at build time. For example, `scripts/next-migration` gives the migration number. Do not write `TBD`, `TODO` or a next-version placeholder. `scripts/plan-lint` rejects each one.

### Tickets and cards

A ticket can span several cards, and it is done when all of them pass. Most tickets are one card.

## The Mirrors block

Every card has a `### Mirrors` block. It names the existing code that the builder copies the shape of: the closest code that does the same kind of thing. Confirm each entry as for the Key tests table.

- Write one line of comma-separated backticked `path#Symbol` entries with repository-root paths (`services/core/internal/...`, not `internal/...`).
- Write a path in a sibling fork as `~/Workspaces/<repo>/...`. This form is the one exception to repository-root paths, because the fork is outside the repository.
- After the paths, write no prose.
- Name the symbol, not only the file. The builder opens the symbol from the pointer.
- If the card is a new concept with nothing to copy, write `new — <reason>`, with a reason of 3 words or more.

`scripts/plan-lint` warns on a missing line, on prose after the paths and on a path that does not exist. It rejects a Go or TypeScript `path#Symbol` whose file has no declaration of that symbol. `plan-assemble` warns when it cannot find a symbol. `plan-critic` judges whether `new` is correct or whether the writer missed an existing file.

## The Rules line

Every ticket section has a `**Rules:**` line before its first `###` block. It lists the rules that the builder must follow, comma-separated, in the qualified `<skill-name>:<RULE-ID>` form, such as `backend-store-rules:S-1` or `frontend-page-rules:S-3`. List only IDs that you confirmed in the skill file.

- A bare `S-1` fails, because rule prefixes collide across skills.
- If you do not know which skill owns a prefix, read "Rule addressing" in `.claude/agents/README.md`. It holds the full spec of rule IDs.
- `plan-assemble` lifts the line into the `rules` field of the ticket. `scripts/tickets claim <KEY>` and `scripts/tickets show <KEY>` expand the IDs into rule text for the builder.
- `plan-assemble` and `scripts/plan-lint` resolve every ID with the same resolver and fail on each `UNKNOWN`. A ticket with no rules fails, except on the `harness-config` layer.

## Test levels

Put each test at one of these levels. `services/core/docs/TESTING.md` describes them:

| Level | Location | Base |
|---|---|---|
| Unit | next to the processor or handler, `internal/<feature>/{processor,handler}` | gomock |
| Store | `services/core/internal/infra/store/*_test.go` | `SetupTestStore` and `Fixtures` |
| Integration | `services/core/tests/<domain>/{api,events,behaviour}_*_test.go` | `testenv` with the `tests/fixtures` builders |
| Webapp E2E | `webapp/e2e` | Mock Service Worker (MSW) |
| iOS logic and snapshots | `ios/<App>Tests` | Swift Testing, `SampleData`, `assertDesignSnapshot` |
| iOS UI | `ios/<App>UITests` | XCUITest with `MockScenario` |

Add no other test location, test package, harness, fake framework or CI step. A second harness drifts from the house harness. Register each new fake of an upstream service in `testenv.Start`. A ticket that needs workers in an integration test adds an opt-in start to `testenv`.

## What plan-assemble sends

`plan-assemble` does these steps with each section:

1. It lifts the `**Rules:**` line into `rules`, and promotes each `###` heading to `##` in the stored body.
2. It sends these structured fields with the body: `shape`, `slice`, `packages`, `extra_files`, `mirrors` (`path#Symbol` pointers) and `contract_version`.
3. It keeps `## Package` and `## Files` in the body, because `scripts/card-start` and the write-scope hook read them.
4. It syncs the head to the epic as the Blueprint when the server supports it. `contract_version` is the Blueprint version that the card was written against.

It pastes no mirror code and copies no contract text. On a server without the structured fields, it sends the body only.

`plan-critic` reads a slice with `scripts/tickets show --epic <KEY> --slice <S> --view critic`. The critic view shows the structured fields and the rules, then only the Goal, Behavior, Key tests (or Tests), Acceptance and Out of scope blocks. So put each fact that the critic must check in those blocks.

## The written plan

`plan-assemble` writes `docs/plans/YYYY-MM-DD-<slug>.md`. The plan keeps the head without the skeleton table: the title, the header, the shared contract, and the slices and later parts when they exist. It ends with the key list:

```markdown
## Tickets

1. AIJ-13 — Store: platform connections CRUD
2. AIJ-14 — Handler + processor: platform
3. AIJ-15 — Hook + page: Connections
```
