# Lane audit

This file is for `test-auditor`, `code-reviewer`, `frontend-code-reviewer` and `ios-code-reviewer` when the task line of `scripts/lanes` holds `mode=package` or `mode=ledger`. The line also holds `key`, `round`, `ledger` and `packages`, and can hold `files` when a lane lists files outside its packages (such as `webapp/e2e/*.spec.ts` and `webapp/e2e/handlers/*.handlers.ts`). An iOS lane has only `files`, because its cards have no package. Each path in this file starts at the repository root.

A lane audit writes its findings to the review ledger of the lane, not to the reply. `scripts/lanes` reads the ledger. The builder of the lane (or the test writer, for a lane with only `e2e` or `ios-uitest` cards) fixes each `critical` row.

## Mode package

1. Review only the files in `packages=` and, when present, the listed paths in `files=`. Run `git status --short -- <packages and files>` and `git diff -- <packages and files>` to find what changed.
2. If the line holds `tests_changed=<files>`, the builder changed those test or spec files after the test writer. Compare each one with care. A weaker assertion is `critical`.
3. Audit against the checklist for the layer:
   - Backend (`services/`, `contracts/`, `platform/`): `test-auditor` audits Go tests against `.claude/skills/backend-build-recipes/references/audit-checklist.md`. `code-reviewer` reviews Go code against the Go rule skills, without dispatching a layer reviewer.
   - Frontend (`webapp/`): `test-auditor` audits Playwright specs and MSW handlers against `.claude/skills/frontend-build-recipes/references/audit-checklist.md`. `frontend-code-reviewer` reviews webapp code against the frontend rule skills, `frontend-composition-rules` and `webapp/docs/`, without dispatching `review-checker`.
   - iOS (`ios/`): `test-auditor` audits the Swift tests against `.claude/skills/ios-build-recipes/references/audit-checklist.md`. `ios-code-reviewer` reviews the Swift code against the iOS rule skills. No snapshot image exists yet, so neither reports a missing baseline or a difference from a mockup.
4. Write each finding as one line: `severity | file:line | rule | finding and fix`. The severity is `critical` or `warning`.
5. Add the lines with one command, then sign:

```bash
scripts/ledger add <ledger> --by <your agent name> --round <round> --severity critical --at internal/store/run_test.go:88 --rule TS-11 "asserts wantErr only; assert errors.Is(err, ErrNotFound)"
scripts/ledger sign <ledger> --by <your agent name> --round <round>
```

Run `scripts/ledger add` one time for each finding. Sign also when you have no finding, because `scripts/lanes` waits for your signature. Two auditors can write the ledger at the same time, because each command locks the file.

## Mode ledger

A later round checks only what the builder fixed. Do not audit the package again, because a new full audit finds new warnings and the loop does not end.

1. Run `scripts/ledger list <ledger> --by <your agent name>`. Take the rows with the status `fixed` or `disputed`.
2. For each `fixed` row, read the lines at its `file:line` and decide if the fix removes the defect.
3. If it does, run `scripts/ledger verify <ledger> <ID>`. If it does not, run `scripts/ledger reopen <ledger> <ID>`.
4. A `disputed` row holds the reason of the builder in its text. If the reason is correct, run `scripts/ledger verify`. If it is not, run `scripts/ledger reopen`.
5. If the fix itself adds a critical defect on the changed lines, add one new row with `scripts/ledger add`.
6. If the line holds `tests_changed=<files>`, the builder changed those test or spec files in the fix. `test-auditor` reads `git diff -- <files>`, also when it has no row to check. A weaker assertion is a new `critical` row.
7. Sign the round with `scripts/ledger sign`.

A row that is reopened two times fails the lane, and the supervisor reports it.

## Reply

Reply with one line: `SIGNED <key> round <n>: <c> critical, <w> warnings` in mode package, or `SIGNED <key> round <n>: <v> verified, <r> reopened` in mode ledger.
