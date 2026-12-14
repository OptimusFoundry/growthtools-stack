# Slice commit and ship

This file gives the commit rules and the ship steps for `frontend-supervisor`. The supervisor reads "Commit the contracts" when every contract card is done, and "Commit the slice" for each slice. It reads "Ship" only when its task says `ship: yes`.

The words in this file have these meanings. A slice is the set of cards that one supervisor run builds. A card is an Aijira ticket with a list of files. Its Shape, such as `page` or `e2e`, names its kind.

A contract card has the Shape `contract` (API types, mock handlers). `scripts/lanes` keeps the lane dispatch state for the slice (`--layer frontend --name frontend-<SLICE>`). The gate is `scripts/gate frontend`, which runs Biome, Stylelint, `quiet:check`, the build and changed Playwright specs (`frontend:e2e-changed`).

## Contents

- Commit the contracts
- Commit the slice
- Ship
- Outstanding checks

## Commit the contracts

The other cards build on the contract cards, so the contracts get a type check and their own commit first. If the slice has no contract cards, skip this section.

1. When every contract card is done, run `scripts/contract-probe --web-only`.
2. If it fails, run scripts/lanes probe-failed --name frontend-<SLICE> <key> <failing lines>, continue the scripts/lanes step loop, then run the probe again.
3. When it passes, commit the contracts. Give one `Ticket:` line for each contract card:

   ```bash
   scripts/slice-commit --layer frontend -m "feat(ABC-123): add billing contracts" -m "Ticket: ABC-123
   Ticket: ABC-124"
   ```

4. Run `scripts/lanes contracts-ok --name frontend-<SLICE>`. It releases the other lanes to `scripts/lanes step`.

## Commit the slice

Commit once for each slice. The full webapp suite runs on GitHub after the merge to main.

1. Before the commit, revert the partial files of each ticket that you did not finish.
2. Before the commit, run `scripts/slice-commit --layer frontend --dry-run` to see the file list.
3. To commit, run `scripts/slice-commit`. It commits only the frontend layer, under a lock. The backend supervisor can commit in the same worktree at the same time:

   ```bash
   scripts/slice-commit --layer frontend -m "feat(ABC-123): add run export" -m "Ticket: ABC-123
   Ticket: ABC-124"
   ```

4. If a gate file or a generated file is outside the cards, add `--extra PATH`.
5. If a file fixes a quality assurance (QA) finding of an earlier slice, add `--extra PATH` or the `Ticket:` line.
6. If a commit completes no ticket, give `--no-cards`. Do not use it in other cases, because it skips the check that each file belongs to a card.
7. When the commit is done, run `scripts/tickets move <KEY> in_review` for each finished ticket of a clean lane. Run `scripts/tickets release <KEY>` for each ticket that you did not finish. Do not move a ticket to Done. A person closes each ticket at the end of the review.
8. Run `scripts/lanes stamp --name frontend-<SLICE>` to record the clean lane audits as the review stamp of the slice commit. If it exits 1, report its files so Phase 4 pre-ship QA covers them.

Each commit that completes tickets has one `Ticket: <KEY>` trailer line for each ticket. The contracts commit already has the contract cards, so the slice commit names only the other cards. The subject follows Conventional Commits, and the scope is the key of the main ticket (`COMMITS.md`). The commit-msg hook refuses any other subject. Do not use `git add` or `git commit` directly, because they skip the layer lock.

## Ship

If your task says `ship: yes`, do these steps. If not, skip them. Slices stack as commits on one epic branch, and main ships the epic once.

1. Dispatch `code-reviewer` and `test-auditor` in one parallel foreground batch against `main...HEAD`.
2. If either one starts with `FAIL` (an older reviewer writes `REQUEST CHANGES` or `gaps found`), fix the gaps through builders. Run the gate again, and commit. Then run the failed reviewer again.
3. When both start with `PASS`, run `scripts/review-stamp --reviewers code-reviewer,test-auditor`.
4. Push the branch and open the pull request.
5. Run `scripts/ship <PR>; echo "SHIP EXIT $?"` in the background. A subagent gets no notification after it stops calling tools.
6. Wait with the `Monitor` tool on a condition: `until grep -q '^SHIP EXIT' <output file>; do sleep 30; done; tail -40 <output file>`. `<output file>` is the path that the background call returns. Do not wait on a fixed timer, and do not poll `gh pr checks`, because both waste turns.
7. If the Monitor tool is not available, as in Antigravity, run `scripts/ship <PR>` in the foreground and read its exit code.

`scripts/ship` merges the pull request and exits when the test jobs on main finish. The deploy continues without it.

- If `scripts/ship` exits 1, open a fix card or revert the change.
- If a pull request holds only `git revert` commits, run `scripts/ship --revert-reason "<why>" <PR>`. It ships with no stamps.
- Do not force a merge, because the gate stamps are the record that the checks passed.

## Outstanding checks

`scripts/gate frontend` runs only the changed or added Playwright specs (`webapp/e2e/**/*.spec.ts`). The full `npm run test:e2e` suite stays a manual check for the user.

A UI change also has a measured check: `npx --no-install quiet-audit@<version> <url> --width 1280,390 --theme foundry,foundry-dark` for each migrated route. `<version>` is the `version` in `webapp/vendor/quiet/package.json` ("Before you finish" in `quiet-app`). It needs the dev server and the Playwright Chromium browser, so the supervisor does not run it. The supervisor names both checks as outstanding in the report, and the plan owns the route list and the fix loop. A route behind sign-in needs a session, because a bare `quiet-audit <url>` checks the sign-in redirect and prints a false "clean".
