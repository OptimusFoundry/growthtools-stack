---
name: ios-models-networking-rules
description: Lists the 14 rules for the models and the networking layer of the native iOS app. They cover model kinds, state enums, data transfer object (DTO) mapping, id references and the clock. They also cover SampleData seeds, the APIRequest shape, MockProvider scenarios, APIError handling and paths. Use when the task writes, edits or reviews Swift code in ios/AppTemplate/Models/ or ios/AppTemplate/Networking/. This includes each added model, seed or endpoint.
---

# iOS models and networking rules

This skill is the checklist for the Swift code in `ios/AppTemplate/Models/` and `ios/AppTemplate/Networking/`. A DTO is the `Codable` type that crosses the wire. Each rule ends with a pointer (`→ path#anchor`) to the section of the product docs that holds the reason and the worked example. If a rule does not settle your case, or you need the example code, read that section.

## Models

- **M-1** If a type is a mutable row in a list (`Library`, `Book`), make it a reference model: a `@MainActor @Observable final class`. Make every other type a leaf value type: a `struct` or an `enum` that is `Codable, Equatable, Hashable, Sendable`. A reference model is not `Codable` and uses identity equality. `→ ios/docs/engineering/02-models.md#1-reference-models-vs-value-types`
- **M-2** The wire boundary is a set of DTOs in `Networking/Responses/DTO/` (`LibraryDTO`, `BookDTO`) that reuse the leaf value types. Each DTO has an explicit and total `@MainActor` mapping, `toDomain()` and `toDTO()`. A unit test proves the round trip `dto.toDomain().toDTO() == dto`. `→ ios/docs/engineering/02-models.md#4-the-wiredomain-dto-split`
- **M-3** A pure, synchronous state change in place is a method on the reference model. Logic that needs the network or the state of other entities is a thin `AppStore` wrapper. A display helper on a model returns data, not a `View`, because a model does not import SwiftUI. `→ ios/docs/engineering/02-models.md#2-logic-on-the-models`
- **M-4** Before a new model appears in a preview or a test, seed it in `SampleData.library()`. Put the `make*` builders for a domain in a new `Models/SampleData+<Domain>.swift`. Build mock data only in `SampleData`, so that previews, tests and mock scenarios share one source. `→ ios/docs/engineering/02-models.md#5-sampledata--the-single-source-of-all-mock-data`
- **M-6** Model mutually exclusive states as one enum, not as several `Bool` flags, because flags allow impossible combinations. Independent flags stay `Bool`. An enum with associated values writes its `Codable` code by hand with a container keyed by a tag. `→ ios/docs/engineering/02-models.md#3-modeling-state--enums-not-boolean-soup`
- **M-7** A reference to another entity uses its synthesized id type (`Book.ID`, `[Author.ID]`), not a bare `String`. A seed id is a stable literal (`"book-dune"`), not `UUID()`, because tests and snapshots find the entity by its id. `→ ios/docs/engineering/02-models.md#13-identifiable-and-id-references`
- **M-8** Seeds come from named `SampleData` factories: one canonical factory (`library()`) and edge-state variants (`emptyLibrary()`, `allBorrowed()`). The variant names are the `MockScenario` cases. The seed pins `simulatedNow`. `→ ios/docs/engineering/02-models.md#named-seed-factories-one-canonical--edge-state-variants`
- **M-9** Code in the model layer does not read the live clock, because a test must give the same result on every day. Logic that depends on time takes a `now: Date` from the store's `simulatedNow`. Dates reach the screen only through the `AppDate` formatters. `→ ios/docs/engineering/02-models.md#6-dates--formatting`

## Networking

- **N-1** Screens and the store depend only on `APIClient`. No code outside `Networking/` refers to `MockProvider` or `LiveProvider`. The swap between mock and live happens only at the `AppStore` init boundary, so that the rest of the app runs unchanged against both. `→ ios/docs/engineering/04-networking.md#1-provider-swappable-boundary`
- **N-2** A new endpoint is one new file, `Networking/Requests/<Verb><Name>Request.swift`, that conforms to `APIRequest`. The file sets `path`, `method`, `queryItems`, `body`, `mockLatency` and `mockResponse(from:)`. The verb prefix matches `method`. Leave `APIClient`, `MockProvider` and `LiveProvider` unchanged, because each endpoint lives in its own file. `→ ios/docs/engineering/04-networking.md#adding-an-endpoint--the-one-file-rule`
- **N-3** A domain reference model does not cross the wire. Each `Response` type and each body type is a DTO. The caller (`AppStore`) runs the `toDomain()` mapping on the main actor after the `await`. A provider does no mapping, because a reference model must stay on the main actor. `→ ios/docs/engineering/04-networking.md#3-domain-models-never-cross-the-wire--the-dto-boundary`
- **N-5** `MockProvider` is a stateless value type. It holds an immutable `MockSeed` of DTOs, which it builds from `SampleData` with `.toDTO()`. `mockResponse(from:)` is pure and stores nothing. A new scenario is a `MockScenario` case plus its `SampleData` variant. `→ ios/docs/engineering/04-networking.md#7-mockprovider--scenarios`
- **N-6** `send` throws only the closed `APIError` type. `LiveProvider` maps each `URLError`, decoding failure and HTTP failure to it. `MockProvider` throws `.http(404, …)` for an entity that does not exist. The store shows the error as the `writeError` banner, and the app uses no toasts. `→ ios/docs/engineering/04-networking.md#6-error-surface`
- **N-7** A path uses plural resource names. An action is a verb under its resource (`/books/<id>/borrow`). A filter or a search goes in `queryItems`, not in a path segment, because a path names a resource. `→ ios/docs/engineering/04-networking.md#4-path--method-conventions`

The rule IDs skip M-5 and N-4 on purpose. Keep each ID as it is, because reviews and plans cite them.

## Gotchas

- The pointers name files in the product repo. This harness repo has no `ios/` folder, so `scripts/harness/skill-pointer-check` skips the pointers here and checks them only in a product.
- `APIJSON` converts keys to snake case, and that conversion is not symmetric for acronyms and IDs (`bookID` becomes `book_id` and then `bookId`). A DTO round-trip test therefore uses a plain `JSONEncoder` and `JSONDecoder`.

## Report a violation

When you flag a violation, cite the rule ID and the code, so that a reviewer can check the finding. A finding such as "networking layer issue" gives the reviewer nothing to check.

```text
N-3: LiveProvider maps BookDTO to Book
```
