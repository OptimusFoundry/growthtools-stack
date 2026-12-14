---
name: ios-build-recipes
description: Gives the build steps for one iOS lane, the cards of a slice that list the same Swift file, in ios/. It has a section for each card Shape (contract, ios-model, ios-store, ios-networking, ios-design-system, ios-screen, ios-uitest, ios-wiring, edit-existing), the audit checklist for the tests, and the steps to fix review findings. Use when a test writer or a builder builds or fixes iOS cards.
---

# iOS build recipes

This skill tells you how to build one iOS lane. A card is an Aijira ticket that `plan-writer` wrote. The first line of the card names its Shape, for example `**Shape:** ios-screen`. The card fixes the signatures, the fields, the accessibility identifiers, the tests and the files.

A lane is the cards of one slice that list the same file. `scripts/lanes --layer ios` gives a lane first to `ios-test-writer`, which writes stubs and tests, and then to `ios-builder`, which writes the code. A lane key, such as `ios-S3.L2`, works where a card key works.

In this file, `<App>` is the folder of the app target. `scripts/ios env` prints it as `sources`. The unit test target is `<App>Tests`, and the UI test target is `<App>UITests`.

## What proves a lane

The app is one Swift module, so one half-written file breaks the build for every lane. The proof therefore comes in steps:

| Step | Who runs it | What it proves |
|---|---|---|
| `scripts/check --red` | `ios-test-writer` | The stubs and the tests compile. |
| `scripts/ios red` | `ios-supervisor`, one time for all lanes | Each logic test fails against its stub. |
| `scripts/check` | `ios-builder` | The code compiles in Swift 6, and no stub is left. |
| `scripts/ios snapshots` | `ios-supervisor`, after the audits | The new images exist and repeat. |
| `scripts/gate ios` | `ios-supervisor`, one time for the slice | The app builds, and the tests pass. |

`scripts/check` shows only the errors in the files that you name. If it says `not-typechecked`, the file needs a package that no build made yet. The gate then checks that file.

## Every lane

1. Run `scripts/card-start <lane key>`. It prints your task, the research files and each card in build order, and it sets your write set. The write set is the `## Files` of the cards.
2. Read the `## Mirror code` blocks in each card, and copy their structure.
3. Read the section for each Shape in the lane. Read no other section.
4. If the section points to the product docs under `ios/docs/engineering/`, read only the part that the rule pointer names.
5. Find a symbol with the LSP tool: go to the definition, find the references, or show the hover type. If it gives no result, run `scripts/swift-lsp-query`. To find text, use `rg`.
6. If a name that you must add is already in use, reply `CARD GAP`. Do not choose a different name.

## Stubs

A stub lets a test compile before the code exists. Put `// STUB` at the end of the line that holds the placeholder:

```swift
func overdueBooks(now: Date) -> [Book] { [] } // STUB
func borrow(bookID: Book.ID) async {} // STUB
var body: some View { EmptyView() } // STUB
```

- Return a neutral value that the test does not expect. If `0` is the expected value, choose a test case with a different result.
- Never use `fatalError`, `preconditionFailure` or a forced unwrap. A crash ends the test run for every lane.
- `scripts/check` without `--red` fails while a `// STUB` is left.

## Fix review findings

When your brief holds `ledger=<path>`, the lane audit found defects:

1. Run `scripts/ledger list <path> --open`. Each row holds an ID, a severity, a file and line, a rule and the finding.
2. Fix each `critical` row. For a finding on a test, read `references/audit-checklist.md` first, so that the fix passes the next audit.
3. Run `scripts/check <all files>`. If you are `ios-test-writer` on an `ios-uitest` lane, add `--red`.
4. Run `scripts/ledger fixed <path> <ID> ...` with each row that you fixed. The auditor of each row checks it again.
5. If you disagree with a row, run `scripts/ledger dispute <path> <ID> <your reason>`. The auditor reads the reason and decides. Do not leave a `critical` row open, because `scripts/lanes` then sends the lane back to you.

## Reference files

- If you write or review tests, read `references/audit-checklist.md`.
- If you are `ios-supervisor`, read `references/slice-ship.md` when you check the images, commit or ship.

## Shape: contract

A contract card holds the types that the other cards compile against. Write the declarations in full: names, parameters, return types, conformances and stored properties. Give each body that another card fills a `// STUB` only if the card says so. The slice commits the contracts before any other lane starts, so the app must typecheck.

## Shape: ios-model

Rules: `ios-models-networking-rules` (M rules, N-3).

1. Decide the kind with M-1. The card names it. If it does not, reply `CARD GAP`.
2. Write a reference model as `@MainActor @Observable final class <Type>: Identifiable` with `let id: String`, its fields and an init. A pure, synchronous change is a method on the model (M-3).
3. Give a reference model its DTO in `Networking/Responses/DTO/<Type>DTO.swift`. Map every field both ways (M-2). If the card asks for a rollback, add `restore(from:)`.
4. Write a leaf value as a `struct` or an `enum` that is `Codable, Equatable, Hashable, Sendable`. Model exclusive states as one enum (M-6).
5. Put the seed in `Models/SampleData+<Domain>.swift`, with stable literal ids and no live clock (M-4, M-7, M-9).

## Shape: ios-store

Rules: `ios-models-networking-rules` (M-3, N-1, N-6).

1. Put each command in `Store/AppStore+<Feature>.swift`. A new stored property belongs to an `ios-wiring` card, because `AppStore.swift` is shared.
2. Write a command in this order: change the model, `await` the request, and on an error call `restore(from:)` and set `writeError`.
3. Map a response with `toDomain()` after the `await`, on the main actor.

## Shape: ios-networking

Rules: `ios-models-networking-rules` (N rules).

1. Write one file, `Networking/Requests/<Verb><Name>Request.swift`, that conforms to `APIRequest` (N-2). The verb prefix matches `method`.
2. Put a filter in `queryItems`, and an action as a verb under its resource (N-7).
3. Make `mockResponse(from:)` pure. For a missing entity, throw `APIError.http(status: 404, body: nil)` (N-5, N-6).
4. Leave `APIClient`, `MockProvider` and `LiveProvider` unchanged.

## Shape: ios-design-system

Rules: `ios-design-system-rules`.

A design-system card is in an earlier slice than the screens that use it (DS-14), so its images are reviewed before a screen depends on it.

1. Read the mockup and the lines of `foundations.css` that the card names. If the value is not in `foundations.css`, reply `CARD GAP`, because the mockup comes first.
2. Put a raw value in `Tokens/Primitive.swift` with its CSS line, and a role in the semantic file (DS-1, DS-13).
3. Write a modifier as a `private struct` behind an `extension View` function. Write a component as a `View` that takes its data as arguments and holds no `AppStore` (DS-3).
4. Use glass only on floating chrome, and scale all text with Dynamic Type (DS-4, DS-9).
5. Add one `#Preview` for each key state.

## Shape: ios-screen

Rules: `ios-screens-rules`, `ios-design-system-rules`.

1. Read the mockup that the card names, in full. Copy the structure of the mirror screen and the layout of the mockup.
2. Write `Screens/<Name>/<Name>View.swift` as layout and wiring only, in `ScreenScaffold` with the chrome intent of the card (SC-1, SC-2, SC-10).
3. If the screen derives data, write `<Name>Presenter`, a value type that returns data (SC-4).
4. Write the route as a `Hashable` struct that holds only ids (SC-5). Add the entry in `Screens/Catalog/CatalogSection+<X>.swift` (SC-12).
5. Put the identifiers of the card on the outermost view of each element (SC-8).
6. Add one `#Preview` for each state, seeded through `AppStore.preview(_:)` (SC-7).

## Shape: ios-uitest

Rules: `ios-testing-rules` (T-10 to T-12, T-16, T-17).

`ios-test-writer` owns the whole card. It writes one file in `<App>UITests`.

1. Read the screen card for the identifiers. Assert only on an identifier that a card or the code declares.
2. Launch with `makeLaunchedApp(…)`, and set the state through the `UITEST_*` keys.
3. Drive the scenarios from one table, and add one accessibility audit under `standard`.

## Shape: ios-wiring

A wiring card edits the shared files: the stored properties of `AppStore.swift`, `ScreenCatalogView.swift` and the root navigation. `scripts/lanes` starts it after every other lane is clean, so it has no red run. Find the references of each symbol that you extend, and edit only the lines that the card names.

## Shape: edit-existing

1. Read the target file and find the references of each symbol that you change.
2. Make the smallest change that meets the card. Keep the names and the structure of the file.
3. If a change reaches a call site in a file that no card lists, reply `CARD GAP` and name the file.

## Gotchas

- In the app target, code is on the main actor by default. In the test targets it is not, so a test that touches the store or a reference model needs `@MainActor`.
- Xcode uses folder references, so a new file needs no edit of the `.pbxproj` file.
- The app target holds no package. `SnapshotTesting` belongs to the unit test target only.
- A snapshot test that has no image records one and fails on the first run. This is correct, and `scripts/ios snapshots` handles it.
