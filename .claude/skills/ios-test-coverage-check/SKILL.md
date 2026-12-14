---
name: ios-test-coverage-check
description: Checks that a change to the native SwiftUI app in ios/AppTemplate/ ships the tests its layers need. A logic change needs a functional test, and a component or screen needs a render snapshot. A screen or flow needs an XCUITest across its MockProvider scenarios. Use when the task adds, changes or reviews iOS models, AppStore state, networking, design-system components or screens. ios-supervisor runs it as its commit gate. Not for how to write each test (use ios-testing-rules).
---

# iOS test coverage check

Before you commit a change under `ios/`, confirm that it has the tests that its layers need. `ios-supervisor` runs this check as its commit gate, and any reviewer can use it as a checklist for an iOS change. The four test layers and their tools are in `ios/docs/engineering/07-testing.md`. The rules for writing each test are in the `ios-testing-rules` skill.

A green build is not done. A change that compiles and looks right in the preview is necessary, but not enough. The test layer that can catch the failure must also pass.

## Coverage rules

Each change ships its tests in the same change. A DTO (data transfer object) is the `Codable` type that crosses the wire.

| The change touches | Required test | Layer and doc section |
|---|---|---|
| `Models/`, `Store/` commands, or `Networking/` (codec, `APIRequest`, mapping) | A functional test in Swift Testing that asserts the behavior. A write command needs a happy-path test and a rollback test (`failureRate: 1.0`). | Unit and integration, `07-testing.md` sections 4 and 5 |
| A model and its DTO | A DTO round-trip test: `dto.toDomain().toDTO() == dto` | Unit, `07-testing.md` section 4.2 |
| A new or changed value in `DesignSystem/Tokens/Primitive.swift` | A token-parity test against its `foundations.css` source | Unit, `07-testing.md` section 4.4 |
| A new or changed entry in `DesignSystem/Components/`, or a view in `Screens/` | A render snapshot of its key states, which locks the result | Render, `07-testing.md` section 6 |
| A new or changed screen or navigable flow | An XCUITest that drives the real app across its `MockScenario` cases (standard, empty and each error through `failureRate`), plus `performAccessibilityAudit()` | UI and end to end, `07-testing.md` section 7 |

Visual fidelity to the mockup is not a test. `ios-code-reviewer` checks it before acceptance (rule SC-13, fidelity to the named mockup, in `ios-screens-rules`), and the render snapshot only locks the result.

## Run the check

Copy this checklist into your notes and tick each step.

```text
- [ ] Step 1: List the changed files by layer.
- [ ] Step 2: Match each layer to its required test.
- [ ] Step 3: Check the previews.
- [ ] Step 4: Check the accessibility identifiers.
- [ ] Step 5: Check that the tests are deterministic.
- [ ] Step 6: Run snapshot-record-check.
- [ ] Step 7: Block or pass the commit.
```

1. List the changed files, and sort them by layer: `Models`, `Store`, `Networking`, `DesignSystem` and `Screens`.
2. For each layer, confirm that the change holds the test that the table requires. A layer with no matching test is a coverage gap.
3. Confirm that each new component or screen has a `#Preview`, because the preview is also the snapshot seed. The preview uses a seeded `AppStore` that it builds itself, not `AppStore.shared`.
4. Confirm that each element that holds state carries a dot-separated `accessibilityIdentifier`, so that XCUITest can find it.
5. Confirm that the tests are deterministic. Fixtures come from `SampleData.library()` or a named edge-state factory, with a pinned `simulatedNow`. No test reads the live clock or calls the real network.
6. Run `.claude/skills/ios-test-coverage-check/scripts/snapshot-record-check` from the repo root. It exits 0 when clean. On a finding, it prints one tab-separated line (path, line, reason) for each finding and exits 1. A finding is a test file that enables snapshot record mode, or a `.gitignore` line that hides the snapshot baselines.
7. If a required test is missing or step 6 fails, block the commit. Dispatch the matching writer: `ios-test-writer`, `ios-snapshot-test-writer` or `ios-uitest-writer`. Then run the check again.

## Gotchas

- If a snapshot diff fails, find the cause first. For an intended visual change, re-record the baseline on purpose and review each diff. Do not re-record only to make the test pass, because that hides a regression. Do not commit `record: .all`, because the test then passes with no comparison. Step 6 catches it.
- If an element has an identifier, an XCUITest asserts on the identifier, not on the displayed text. Copy and locale change the text and break the test.

## Exemplars

New tests copy the shape of these example tests in the product app:

- The `StopRow` render snapshot.
- The `lockIn` command functional test, with its happy path and its rollback.
- The `DayView` XCUITest across the `MockScenario` cases.
