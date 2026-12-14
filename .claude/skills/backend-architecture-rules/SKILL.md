---
name: backend-architecture-rules
description: Gives the nine structural rules for Go feature modules in every service under services/, and in contracts/ and platform/. They cover layer separation, dependency injection, interfaces, naming, context, routes, bootstrap wiring, request and response structs and mock generation. Use when a task adds, edits or reviews a Go feature module in a service under services/. This includes a new handler, processor, route, endpoint, bootstrap wiring, request or response struct and contract.
---

# Backend architecture rules (Go services)

These rules apply to each Go feature module in `services/<svc>/`, `contracts/` and `platform/`. A module is a handler, a processor and the wiring that connects them. Each rule is one line. The arrow at the end of a rule points to the doc section that holds the worked example. When you need the example or the full reason, read that section.

A service cannot import the `internal/` packages of another service, because Go refuses an `internal/` import from outside its parent folder. A cross-service call uses the typed client in `contracts/<svc>api/`. Shared code is in `platform/`.

## Rules

- **A-1** Keep the three layers separate. The handler does HTTP input and output only, the processor holds the business logic and the store does database operations only. `→ services/core/docs/ARCHITECTURE.md#layered-architecture`
- **A-2** Use constructor-based dependency injection (`New(...)`) in every package. Do not use global state or singletons, because a test cannot replace them with a mock. `→ services/core/docs/ARCHITECTURE.md#dependency-injection`
- **A-3** Keep each interface minimal and declare it in the consumer package. The processor declares its store interface, and the handler declares its processor interface. Do not declare it in the producer package, because each consumer must state only the methods that it calls. `→ services/core/docs/HANDLERS.md#processor-template`
- **A-4** Name variables in camelCase, exported names in PascalCase and error variables with an `Err` prefix. Write error codes in `UPPER_SNAKE_CASE` and file names in `snake_case.go`. `→ services/core/docs/ARCHITECTURE.md#naming-conventions`
- **A-5** Pass `ctx` down every call. Before you log, add the log fields to the context with `observability.WithFields`. Write log field keys in `snake_case`, such as `account_id`. `→ services/core/docs/ARCHITECTURE.md#context-usage`
- **A-6** Register each route in the `RegisterRoutes()` function of `api.go`, in the correct group. A public route goes in `apiGroup`. A route that needs a JSON Web Token (JWT) goes in `protectedGroup` or `v1Group`. `→ services/core/docs/HANDLERS.md#route-registration`
- **A-7** To add a feature module, add a `Dependencies` field, the constructor calls in `bootstrap.go` and one parameter on `api.New`. `→ services/core/docs/HANDLERS.md#bootstrap-wiring`
- **A-8** Name request and response structs `XxxRequest` and `XxxResponse`, with snake_case JSON tags. Put validation in `binding` tags, not in handler code. Gin then rejects a bad request at the bind step. `→ services/core/docs/HANDLERS.md#requestresponse-structs`
- **A-9** Put a `go:generate mockgen` directive at the top of each processor or handler file that declares an interface for other packages to mock. `→ services/core/docs/HANDLERS.md#handler-template`

## Gotchas

- A stale mock no longer implements a changed interface. The test package does not compile until `go generate ./...` runs again.
- A route in `apiGroup` gets no JWT check. If you register a protected route there by mistake, anyone can call it.
- A call to `context.Background()` inside a request path drops the log fields and the cancellation of the request. The request `ctx` keeps both.

## Findings

When you flag a violation, cite the rule ID, for example `A-3: store interface declared in the store package`. A reviewer can check a finding that names a rule ID. A finding such as "interface placement issue" names no rule, so a reviewer cannot check it.
