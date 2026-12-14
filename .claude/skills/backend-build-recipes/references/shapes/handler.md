# Shape: handler

A handler card adds or changes HTTP endpoints of a feature for a backend card. A card is the Aijira ticket that you build. The rules are A-3, A-6 and A-8 in `backend-architecture-rules`, and E-3 to E-6 in `backend-error-rules`. If you need the handler template or the error-mapping details, read `services/core/docs/HANDLERS.md` or `services/core/docs/ERROR-HANDLING.md`.

## New handler file

A new feature gets `internal/<feature>/handler/handler.go`. It holds these items:

- The `Handler` struct and its constructor.
- A package-level function `accountIDFromContext(c *gin.Context) (uuid.UUID, error)`. It is a free function, not a method.
- The `handleError` function.
- One handler method for each endpoint.

## Add an endpoint

To add an endpoint to a handler that exists, do these steps in this order:

1. To check the structure of a layer, inspect its canonical file with the Language Server Protocol (LSP) tool. The handler is `services/core/internal/auth/handler/auth.go`, the processor is `services/core/internal/auth/processor/auth.go` and the store is `services/core/internal/infra/store/account.go`. If LSP is not available, search with `rg`.
2. If LSP does not give enough detail, read one of those files in full. Read at most one file for each layer.
3. Read the existing `handler.go` in full, because you extend it.
4. For the processor, use LSP go to definition. The processor file is long, and you need only the signatures.
5. Add the request and response structs in the handler file (A-8).
6. Add the handler method. Follow the handler template in `HANDLERS.md`.
7. Add the processor method. Follow the processor template. Add the new `ErrXxx` variables and update `handleError` as `ERROR-HANDLING.md` describes.
8. Add the route in `api.go`, in the route group that the card names (A-6). Find the group with LSP.

## Add an error mapping

An error mapping has three parts (E-5):

1. Read the processor file in full to get the current error variables. Add the `ErrXxx` variable in the processor package.
2. Add a case to the `handleError` switch of the handler. Map the error to the correct `apierrors.*` function. Go to the switch with LSP go to definition on `handleError`. The handler file is long, and you need only the switch.
3. Add a test for the new branch in the handler unit tests.

## Tests

Handler tests are Level 2 unit tests: tests of one package with its dependencies replaced by mocks. Set up a `gin.TestMode` router and send each request with `httptest.NewRecorder()`. Assert the status and the body shape. Cover every branch of `handleError`.
