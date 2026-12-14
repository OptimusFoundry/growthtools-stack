# Placement facts for each plan layer

This file lists the facts to resolve for each layer before you write its cards.

A card is the section of one ticket in the plan. The plan head is the top part of the plan, before the cards. The shared contract is its `## Shared contract` part, which `plan-writer` decides.

`plan-researcher` reads the part for each layer of its domain. In fast mode (a small plan with no researchers), `plan-writer` resolves the facts itself and reads this file. Paths are relative to the repository root.

For each layer, read only the docs that the part names. Then find each fact with the Language Server Protocol (LSP) tool: `workspaceSymbol`, `goToDefinition` and `findReferences`. If LSP is not available, use `grep` and `rg` on the symbol name, and read the matched lines.

## Layers

- `db`: migrations and store methods.
- `api`: handlers, processors, routes and dependency injection (DI) wiring.
- `worker`: code that runs off the request path. This covers Kafka consumers and producers, ticks, connectors, runtime and subprocess code, external clients and `cmd/*` binaries.
- `fe`: the webapp.
- `ios`: the native app.

Tests are not a layer. The tests of each ticket go in the levels of "Test levels" in `plan-card-format.md`.

## db

Docs: `services/core/docs/STORE.md`.

- **Migration version.** Before you write a migration card, run `scripts/next-migration`. Write the number that it prints into the file name on the migration card. The Package of a migration card is `database/migrations`.
- **Model struct location.** Use `goToDefinition` on the `Store` struct in `db.go`. Note where new model structs go and which structs are already there.
- **Store method signatures and params structs.** Give each full signature: the name, the typed parameters and the return types. Give the field list of each params struct. Use the field names and types of the shared contract.
- **Existing methods** on each table that the plan extends. List them with `findReferences`.

## api

Docs: `services/core/docs/HANDLERS.md`, `services/core/docs/ERROR-HANDLING.md`.

- **Route group.** Use `goToDefinition` on `api.go`. Note the exact `router.Group(...)` block, its variable name and its existing routes.
- **Bootstrap wiring point.** In `bootstrap.go`, find where feature handlers start, and note the exact insertion point.
- **Processor interface signatures.** Give the store interface methods that the processor declares.
- **Request and response structs and error cases.** Give the field names and types from the shared contract. Map each error variable to its `apierrors` status.

## worker

Docs: `services/core/docs/KAFKA.md`, `services/core/docs/KAFKA_SETUP.md`, "External Client Pattern" in `services/core/docs/ARCHITECTURE.md`, `services/core/docs/CONFIGURATION.md`.

- **Consumers.** A consumer implements `workers.EventProcessor` and starts with `workers.NewConsumer`. Its topic and group go on the `Config` struct (`KafkaTopics()`). Confirm the exemplar `internal/workers/resendwebhook` with LSP.
- **Ticks and loops.** Copy the start and stop shape of `internal/webhooks/worker/worker.go`. Note the exact insertion points in `Start` and `WaitForShutdown` of `internal/infra/server/server.go`, and in `Dependencies` of `bootstrap.go`. A background store handle comes from `store.NewWithPool(..., store.WorkerPool, ...)`.
- **External clients.** Put one package for each upstream under `internal/infra/clients/<name>`, in the shape of the existing clients there. If code in another repository is worth a port, name it as `~/Workspaces/<repo>/...`.
- **Binaries and subprocesses.** A binary goes in `cmd/<name>`. A subprocess call uses `exec.CommandContext` with an argument list. Do not pass a shell string, because a shell string allows injection.
- **Integration coverage.** Name the fakes that `tests/testenv` must register, and say whether the test needs the opt-in worker start.

## fe

Docs: `webapp/docs/ARCHITECTURE.md`, `webapp/docs/COMPONENT-PATTERNS.md`, `webapp/docs/PAGE-TEMPLATES.md`.

- **Existing hooks and routes.** List `webapp/src/hooks/` and `webapp/src/routes/`. Confirm that the plan adds no duplicate, and note the naming convention.
- **Component import paths.** Give the exact import path of each design-system component that the pages and components use.
- **TypeScript interfaces and hook signatures.** Write the interface for each API response shape from the shared contract, so that it matches the backend. Give each complete hook signature.
- **Page shell and E2E scenarios.** Name the page template that applies. For each new page, give the endpoint table (URL and method), the interaction table and the list of UI states.
- **Selector contract.** Give a stable `data-testid` or role name for each key element of each page. The key elements are the list container, a row, the empty state, the error banner and the primary actions. Specs use these names before the UI exists, so the builders must get the same names. Check the existing specs for the naming convention.

## ios

Docs: the file in `ios/docs/engineering/` for each touched folder, and `ios/design-docs/00-overview.md` for a visual change. Find symbols with the LSP tool. If it gives no result, run `scripts/swift-lsp-query`, then `rg`.

- **Types.** Give each full signature with its isolation: the kind (reference model or value), the fields, the conformances, the DTO and the seed id.
- **Store commands.** Give the signature, the optimistic change, the request and the rollback. Name each new stored property of `AppStore`, because it goes to an `ios-wiring` card.
- **Requests.** Give the path, the method, the body keys and the `Response` type. Match them to the backend contract.
- **Screens.** Name the mockup file, the chrome intent, the components, the presenter, the route payload, the states and each accessibility identifier. If no mockup exists, stop and report it, because `ios-mockups-screen-builder` writes it before the plan.
- **Design system.** Name each token and component that the screens need and that does not exist. Each one goes to an `ios-design-system` card in an earlier slice.
- **Shared files.** List the changes to `AppStore.swift`, `ScreenCatalogView.swift` and the root navigation. They go to `ios-wiring` cards.
- **Existing images.** List each snapshot test whose image changes on purpose.
