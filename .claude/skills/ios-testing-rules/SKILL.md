---
name: ios-testing-rules
description: "Lists the 17 testing rules for the native iOS app across the four test layers: functional tests in Swift Testing, render snapshots with swift-snapshot-testing, and XCUITest. They cover the coverage gate, fixtures, determinism, snapshot baselines and XCUITest conventions. Use when the task writes, edits, runs or reviews test code in ios/AppTemplateTests/ or ios/AppTemplateUITests/."
---

# iOS testing rules

This skill is the checklist for the tests of the Swift app. The test pyramid has four layers:

| Layer | What it tests | Tool | Doc |
|---|---|---|---|
| L1 unit and L2 integration | Logic: models, store commands, mapping, requests | Swift Testing | `07-testing.md` |
| L3 render | How a component or a screen looks | swift-snapshot-testing | `08-render-snapshots.md` |
| L4 UI and end to end | A screen or a flow in the running app | XCUITest | `09-ui-e2e-testing.md` |

A DTO (data transfer object) is the `Codable` type that crosses the wire. Each rule ends with a pointer (`→ path#anchor`) to the section of the product docs that holds the reason and the worked example. If a rule does not settle your case, or you need the example code, read that section.

## Rules

- **T-1** A green build is not done. Each logic change ships an L1 or L2 functional test in Swift Testing. Each new or changed component or screen ships an L3 render snapshot. Each new screen or flow ships an L4 XCUITest across its `MockProvider` scenarios, plus an accessibility audit. `ios-test-coverage-check` enforces this rule at commit time. `→ ios/docs/engineering/07-testing.md#9-the-coverage-gate`
- **T-2** Write new logic tests in Swift Testing (`@Test`, `#expect`, `#require`). Leave the existing XCTest tests as they are. Add `SnapshotTesting` only to the `AppTemplateTests` target. The app target has no Swift Package Manager (SPM) dependencies and imports no test framework, because test code must not ship in the app. `→ ios/docs/engineering/07-testing.md#2-frameworks--target-layout`
- **T-3** Assert real values. A reference model (`Library`, `Book`) uses identity equality, so assert on its fields. Two instances built from the same data are not `==`, because identity equality compares references. A DTO or a leaf value type uses value equality, so assert that it equals the expected value. `→ ios/docs/engineering/07-testing.md#3-determinism--fixtures-and-the-clock`
- **T-4** Each mutating `AppStore` command gets two `@MainActor` tests on a fresh seeded store. The happy-path test checks that the optimistic change stays and that `writeError == nil`. The rollback test uses `failureRate: 1.0` and checks that `restore(from:)` reverts the reference and sets `writeError`. `→ ios/docs/engineering/07-testing.md#51-appstore--mockprovider--the-command-suite`
- **T-5** A DTO round-trip test (`dto.toDomain().toDTO() == dto`) uses a plain, symmetric `JSONEncoder` and `JSONDecoder` with `.iso8601` dates. Do not use `APIJSON` here, because its snake-case conversion is not symmetric for acronym and ID keys. `→ ios/docs/engineering/07-testing.md#42-dto-round-trip`
- **T-6** Fixtures come from `SampleData.library()`. Find each entity by its stable id (`"book-dune"`), not by its array position. A test that depends on time uses the fixed `simulatedNow` of the seed or `TestDate.make(y:m:d:)`. Do not use `Date()`, `Date(timeIntervalSinceNow:)`, `Calendar.current` or `Locale.current`, because their values change between runs and machines. `→ ios/docs/engineering/07-testing.md#3-determinism--fixtures-and-the-clock`
- **T-7** Make each snapshot deterministic. Use the one simulator that `.harness/config.json` pins (`ios_simulator`, `ios_os`) and the light mode that `canonicalConfig` pins. Use no live clock, and take the snapshot at rest, outside `withAnimation`. Settle one-shot motion with an environment override, register the fonts and set an explicit `Locale` for formatting. `→ ios/docs/engineering/08-render-snapshots.md#determinism-checklist`
- **T-8** Do not commit `record: .all` or an uncommented `invokeTest` record override, because the test then passes without a comparison. Commit the `__Snapshots__/` PNG files, because they are the contract, and do not list them in `.gitignore`. Record with `scripts/ios snapshots`. Re-record only for an intended change, and review every diff. If the pinned iOS version changes, re-record every image in its own commit. Before you commit a snapshot change, run `.claude/skills/ios-test-coverage-check/scripts/snapshot-record-check`. It checks the first two parts. `→ ios/docs/engineering/08-render-snapshots.md#5-baseline-management`
- **T-10** An XCUITest query uses the `accessibilityIdentifier` (`component.slot[.id]`, for example `bookrow.<id>`), not the displayed text, because copy and locale change the text. Wait with `waitForExistence(timeout:)`, not `sleep()`, because a fixed sleep is slow and still flaky. `→ ios/docs/engineering/09-ui-e2e-testing.md#5-accessibility-identifier-assertions`
- **T-11** Drive one table-based `XCTestCase` across every `MockScenario` (`standard`, `emptyLibrary`, `allBorrowed`), with the identifiers that each scenario expects present or absent. Do not write one test method for each scenario. A table shows every scenario in one place, and a new scenario is one row. `→ ios/docs/engineering/09-ui-e2e-testing.md#4-table-driven-tests-across-states`
- **T-12** Run one `performAccessibilityAudit()` for each screen under `standard`. Suppress only an exemption that `ios/decisions.md` documents, for one audit type, matched by a dedicated identifier. Do not return `true` for every issue, because that turns the audit off. `→ ios/docs/engineering/09-ui-e2e-testing.md#suppressing-known-accepted-deviations`
- **T-13** Take every snapshot through `assertDesignSnapshot`, which applies `canonicalConfig` and `designSystemEnvironment()` and uses `UIHostingController` for screens. Keep the set small: one snapshot for each key state of a component and one for each product screen. Do not snapshot the catalog or playground scaffolding, because it is not product UI. `→ ios/docs/engineering/08-render-snapshots.md#4-what-to-snapshot`
- **T-14** Each hand-written primitive (color, spacing, radius, shadow, motion) ships a token-parity test in the same change. The test asserts the value against its `foundations.css` source and cites the CSS line. `→ ios/docs/engineering/07-testing.md#44-token-parity`
- **T-15** Pin the wire shape of each `APIRequest` body. Encode it with `.convertToSnakeCase` and assert the exact keys (`book_id`, `due_date`), nested types included. `→ ios/docs/engineering/07-testing.md#53-request-wire-shape`
- **T-16** A UI test selects its state only through `launchEnvironment` (`UITEST_SCENARIO`, `UITEST_FAILURE_RATE`, `UITEST_NOW`) with `makeLaunchedApp(…)`. Use no globals and no JSON fixtures, so that each test states its whole setup in one place. For a state that depends on time, pass `UITEST_NOW`, so that the app and the test use the same date. `→ ios/docs/engineering/09-ui-e2e-testing.md#3-launch-arg-mockprovider-scenario-injection`
- **T-17** XCUITest screenshots (`XCTAttachment`) are for triage only. Do not diff them or keep baselines for them, because L3 render snapshots own pixel regression. `→ ios/docs/engineering/09-ui-e2e-testing.md#7-screenshots`
- **T-18** To run the parallel UI suite, use `.claude/scripts/ios/fast-uitest.sh`. It runs the suite in parallel, then retries the remaining classes in series. Do not wait without a limit on a parallel `xcodebuild test`. Before you report a regression from a parallel run that failed with no clear cause, run it again. `→ ios/docs/engineering/09-ui-e2e-testing.md#parallel-test-execution`

The rule IDs skip T-9 on purpose. Keep each ID as it is, because reviews and plans cite them.

## Gotchas

- The pointers name files in the product repo. If you run `scripts/harness/skill-pointer-check` in this harness repo, it skips them, because the repo has no `ios/` folder. It checks them in a product.
- `APIJSON` turns `bookID` into `book_id` on encode and into `bookId` on decode. A round trip through it fails for a correct DTO, which is why T-5 uses a plain coder.
- With Xcode 27, a parallel `xcodebuild test` run can stop near the end of the suite with no output, and some classes never run. `fast-uitest.sh` detects the stop, ends the run and runs those classes in series.

## Report a violation

When you flag a violation, cite the rule ID and the code, so that a reviewer can check the finding. A finding such as "needs more test coverage" gives the reviewer nothing to check.

```text
T-4: missing rollback-path test for borrow(bookID:)
```
