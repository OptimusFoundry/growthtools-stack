---
name: ios-architecture-rules
description: Lists the nine architecture rules for the native iOS app in ios/AppTemplate/. They cover layer placement, AppStore ownership, MainActor concurrency, model kinds, file naming, and where logic and new files go. Use when the task writes, edits or reviews Swift code in ios/AppTemplate/. Also use it to decide where a new type, file or piece of logic belongs.
---

# iOS architecture rules

This skill is the checklist for the structure of the Swift code in `ios/AppTemplate/`. Each rule ends with a pointer (`→ path#anchor`) to the section of the product docs that holds the reason and the worked example. If a rule does not settle your case, or you need the example code, read that section.

## Rules

- **A-1** The app has six code layers: `App`, `Models`, `Store`, `Networking`, `DesignSystem` and `Screens`. Each layer owns one responsibility, so keep code in its own layer. `Models` imports no SwiftUI and no wire codec. `Store` does no parsing, and `App` holds no domain logic. `→ ios/docs/engineering/01-architecture.md#3-layer-map`
- **A-2** If an entity is a mutable row in a list, make it a reference model. A reference model is a `@MainActor @Observable final class` that owns its mutations and is not `Codable`. Make every other entity a value type that is `Codable, Equatable, Hashable, Sendable`. `→ ios/docs/engineering/01-architecture.md#62-the-decision-rule`
- **A-3** `AppStore` is the single source of truth. The App root owns the one instance (`@State private var store = AppStore()`) and injects it with `.environment(store)`. The `init` is public, so previews and tests build their own instance. Do not add a `.shared` singleton or a second store, because two sources of truth drift apart. Read the store from the environment instead. `→ ios/docs/engineering/03-store.md#1-single-source-of-truth`
- **A-4** The app uses Swift 6 with MainActor-by-default isolation. App code is main-actor-isolated with no annotation. Mark only the `Sendable` boundary (data transfer objects or DTOs, leaf values, `APIRequest`) and `@concurrent` work that runs off the main actor. A reference model stays on the main actor and does not cross the API boundary. The build must have zero concurrency diagnostics, because each one is a possible data race. `→ ios/docs/engineering/01-architecture.md#9-concurrency-swift-62-mainactor-by-default`
- **A-5** Put one public type in each file, and name the file after the type. A screen or sheet name ends in `View`, a route name in `Route` and a presenter name in `Presenter`. A modifier is a `private struct` that an `extension View` exposes. A token enum has no cases. `→ ios/docs/engineering/01-architecture.md#11-conventions--parallel-scaffolding-rules`
- **A-6** Components and modifiers in `DesignSystem/` know nothing about screens, so that any screen can reuse them. They take their data as arguments and do no navigation. They refer to `AppStore` or a domain type only as an opaque argument. `→ ios/docs/engineering/01-architecture.md#3-layer-map`
- **A-7** Screens and the store depend on `APIClient`, not on `MockProvider` or `LiveProvider`. The swap between mock and live happens at the `AppStore` init boundary, so a screen runs unchanged against both. `→ ios/docs/engineering/04-networking.md#1-provider-swappable-boundary`
- **A-8** Keep logic out of views, because a functional test can then call it without rendering a view. A pure mutation is a model method. A networked write is an `AppStore` command with an optimistic update and a `restore(from:)` rollback. A derivation is a stateless `<Screen>Presenter`, and only ephemeral UI state goes in `@State`. Use these four places instead of a per-screen view model. `→ ios/docs/engineering/01-architecture.md#8-screens--logic-out-of-views`
- **A-9** Add new code as a new file: an endpoint, a route, a store command in `AppStore+<Feature>.swift`, a seed or a catalog section. Parallel agents can then work without conflicts. Edits to the stored properties of `AppStore.swift`, to `ScreenCatalogView.swift` and to the `.pbxproj` file are shared, so make them one at a time. `→ ios/docs/engineering/01-architecture.md#11-conventions--parallel-scaffolding-rules`

## Gotchas

- The pointers name files in the product repo. This harness repo has no `ios/` folder, so `scripts/harness/skill-pointer-check` skips the pointers here and checks them only in a product.
- A reference model uses identity equality. Two instances with the same fields are not equal, so compare their fields, not the instances.

## Report a violation

When you flag a violation, cite the rule ID and the code, so that a reviewer can check the finding. A finding such as "singleton issue" gives the reviewer nothing to check.

```text
A-3: BookListView references AppStore.shared
```
