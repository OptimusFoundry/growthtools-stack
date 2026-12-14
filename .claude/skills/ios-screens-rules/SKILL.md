---
name: ios-screens-rules
description: Lists the 12 rules for building a screen in the native iOS app. They cover the View, Presenter, Route, catalog entry, previews and accessibility identifiers of a screen. They also cover chrome, sheet versus push versus cover, and fidelity to the named mockup. Use when the task writes, edits or reviews Swift code in ios/AppTemplate/Screens/. Also use it to check a screen against its named mockup.
---

# iOS screen rules

This skill is the checklist for each screen in `ios/AppTemplate/Screens/`. Each rule ends with a pointer (`→ path#anchor`) to the section of the product docs that holds the reason and the worked example. If a rule does not settle your case, or you need the example code, read that section.

## Rules

- **SC-1** Each screen is a `struct <Name>View: View` whose `body` holds only layout and wiring. Split a large body into private `@ViewBuilder` properties or `private struct` subviews in the same file. If a second screen needs a subview, move it to `DesignSystem/Components/`. `→ ios/docs/engineering/06-screens.md#1-view-composition`
- **SC-2** Each screen composes `ScreenScaffold` with `ScreenSection` and `RhythmSpacer`. Do not build structure with raw `.toolbar`, `.navigationTitle`, `.navigationBarHidden`, `.padding`, `VStack(spacing:)` or `ScrollView`. Hand-built chrome drifts from screen to screen. Inner spacing uses semantic tokens, not primitives or literals. `→ ios/docs/engineering/06-screens.md#26-the-rule-that-prevents-drift`
- **SC-3** Keep logic out of views. A domain mutation is a model method. A networked write is an `AppStore` command that the view calls with `await`. A derivation is a presenter, and `@State` holds only ephemeral UI state. A view does not construct an `AppStore` or refer to a concrete provider, because that bypasses the one shared store. `→ ios/docs/engineering/01-architecture.md#8-screens--logic-out-of-views`
- **SC-4** A `<Screen>Presenter` is a stateless value type in `Screens/`. On each render, the view builds it in `body` from the store and the ids. Do not cache it, so that it always shows the current state. It returns data or view models, not a `View`, and it must stay cheap because it runs on each render. When `body` starts to derive data, add a presenter. `→ ios/docs/engineering/06-screens.md#3-screen-logic--presenters`
- **SC-5** A route is a `Hashable` struct in its own file, `Screens/Routes/<Name>Route.swift`, and carries only lookup ids. A view pushes a route with `store.push(…)` onto the path for its tab, which `AppStore` owns. Do not keep the path in view-local `@State`, because the store then loses the navigation state. `→ ios/docs/engineering/06-screens.md#5-navigation`
- **SC-6** Register `.navigationDestination(for:)` one time, at the tab root. Child screens do not register it, because a second registration for the same type in one stack is ambiguous. `→ ios/docs/engineering/06-screens.md#5-navigation`
- **SC-7** Each screen ships one labeled `#Preview` for each state that matters. Seed each preview through `AppStore.preview(_:)` with a `SampleData` factory. A preview does not use `.shared` or the network, so it renders the same every time. If the screen expects a navigation context, wrap the preview in a `NavigationStack`. `→ ios/docs/engineering/06-screens.md#8-previews--how-a-screen-gets-its-mock-data`
- **SC-8** Each element that holds state or that a test addresses carries a lowercase, dot-separated identifier, `component.slot[.id]`. Put it on the outermost view of the element. Add the id for repeated rows. The view owns the placement. `→ ios/docs/engineering/06-screens.md#10-accessibility-identifiers-for-testing`
- **SC-10** Each screen declares its chrome intent: `.root`, `.detail`, `.immersive` or `.custom`. Primary actions go in the `ActionBar` of `ScreenScaffold(actions:)`, because the thumb reaches it. The top bar therefore holds only the title and the back control, plus at most one secondary control. The tab bar hides only for `.immersive` and `.custom`, because only those intents take over the screen. `→ ios/docs/engineering/06-screens.md#21-screenscaffold--the-one-chrome--layout-primitive`
- **SC-11** Choose the presentation from the table that follows this list. Errors appear as the `writeError` banner of the store, not as a toast or an alert, so that every screen reports errors in one way. `→ ios/docs/engineering/06-screens.md#25-sheet-vs-push-vs-cover--the-decision-rule`
- **SC-12** Each new screen registers a seeded entry in `Screens/Catalog/CatalogSection+<X>.swift`. Edit `ScreenCatalogView.swift` only to add a new section. It is a shared file, so parallel agents edit it one at a time. `→ ios/docs/engineering/06-screens.md#7-the-catalog-screencatalogview`
- **SC-13** Each screen names, in its acceptance criteria, the `mockups/screens/<name>.html` file that it ports. A reviewer checks the screen against that mockup before acceptance. A render snapshot then locks the result. `→ ios/docs/engineering/06-screens.md#9-fidelity-to-the-mockup--the-authoring-time-gate`

| The destination is | Present it with |
|---|---|
| A child of the current view | A push onto the tab path |
| A detour that stands on its own | `.sheet`, driven by ephemeral `@State` |
| A focused takeover of the screen | `.fullScreenCover`, usually with the `.immersive` intent |

The rule IDs skip SC-9 on purpose. Keep each ID as it is, because reviews and plans cite them.

## Gotchas

- The pointers name files in the product repo. This harness repo has no `ios/` folder, so `scripts/harness/skill-pointer-check` skips the pointers here and checks them only in a product.
- XCUITest finds elements by the SC-8 identifiers. If you rename an identifier, update the UI tests in the same change.

## Report a violation

When you flag a violation, cite the rule ID and the code, so that a reviewer can check the finding. A finding such as "route issue" gives the reviewer nothing to check.

```text
SC-5: BookDetailRoute carries a full Book instead of its id
```
