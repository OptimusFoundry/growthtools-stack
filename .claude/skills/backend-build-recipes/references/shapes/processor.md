# Shape: processor

A processor card adds or changes the business logic of a feature for a backend card. A card is the Aijira ticket that you build. The rules are A-1 to A-5 and A-9 in `backend-architecture-rules`, and E-1, E-2 and E-5 in `backend-error-rules`. If you need the processor template, read it in `services/core/docs/HANDLERS.md`.

## Code

The file is `internal/<feature>/processor/processor.go`. It holds these items:

- The `Processor` struct and its constructor.
- The store interface, which the processor package declares because it consumes it (A-3).
- A `go:generate mockgen` directive (A-9).
- The `ErrXxx` variables.
- One method for each operation.

Write the code in this order:

1. For a new error, define `var ErrXxx = errors.New("...")` in the processor package. Map `store.ErrNotFound` to a domain `ErrXxx`.
2. Log the full context one time, at Error level, in the processor. The handler does not log the same failure again (E-1).
3. If you change an interface, regenerate the mocks (testing rule TS-8). From the module root, run `go generate ./internal/<pkg>` for the package that declares the interface. The mock goes to `mocks_test.go` in the same package. You can write that file even if `## Files` does not list it.

## Tests

Processor tests are Level 2 unit tests: tests of one package with its dependencies replaced by mocks. The rules are the testing rules TS-1 to TS-4 and TS-6 in `backend-testing-rules`.

1. Read the processor file in full for every exported method signature and error variable.
2. Read one test file in `services/core/internal/auth/` in full as the style example. For other style questions, find references with the Language Server Protocol (LSP) tool. If LSP is not available, search with `rg`.
3. Go to the definition with LSP to check that `mocks_test.go` exists and that the mockgen directive is in place.
4. Write `TestProcessorName_MethodName` as a table-driven test. Give it one case for each branch: the success path, each `errors.Is` branch and an unexpected store error.
5. In each sad-path case, use `require.ErrorIs` with the exact `ErrXxx` sentinel.
