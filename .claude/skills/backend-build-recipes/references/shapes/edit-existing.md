# Shape: edit-existing

An edit-existing card changes Go source code that already exists. A card is the Aijira ticket that you build, and the rules are the ones that it lists. This Shape changes the response of a handler, the logic of a processor or a store method. It also changes a struct or a data transfer object (DTO), or renames a symbol inside a file. This Shape adds no new modules and rewrites no whole files. If the card lists a `_test.go` file, edit it under the Shape that owns the test.

## Steps

1. Before you edit a file, read it in full. Find each caller and each affected site of the changed symbol with the Language Server Protocol (LSP) find references action. If LSP is not available, search with `rg`.
2. Change only what the card requires. Keep the style, the names and the error handling of the file.
3. Comment sparingly. A comment explains why, not what, even when the file around it has more comments.
4. If the file breaks a convention in code that the card does not touch, leave that code as it is. A fix out of scope makes the change larger than the card. Name the problem in your report.
5. Check the edit with LSP diagnostics. Read the changed lines again and confirm that each reference still resolves.
6. Run `scripts/check --tests <names> <packages>` with every package of the card. The supervisor runs the gate, so your code must compile.
7. If the code already does what the card asks, make no edit and say so in your report.

## Report

Add three items to your reply. For each changed symbol, give its state before and after the edit. Name each caller that you checked with find references. Name each item that you left out of scope. For example:

```
DONE ABC-123
Changed: internal/widgets/handler/handler.go
WidgetResponse: before {id, name}; after {id, name, archived_at}
Callers: handler.HandleGetWidget (affected, updated), handler.HandleListWidgets (affected, updated)
Out of scope: handler.go also logs the same error twice in HandleDeleteWidget
```
