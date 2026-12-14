# Slice images, commit and ship

This file gives the last steps of a slice for `ios-supervisor`. Read "Commit the contracts" when every contract card is done. Read "Check the images" and "Commit the slice" when `scripts/lanes step` prints `finished`. Read "Ship" only when the task says `ship: yes`.

## Contents

- Commit the contracts
- Check the images
- Commit the slice
- Ship
- Outstanding checks

## Commit the contracts

The other cards compile against the contract cards, so the contracts get a typecheck and their own commit first.

1. Run `scripts/contract-probe --ios-only`.
2. If it fails, run `scripts/lanes probe-failed --name ios-<SLICE> <key> <failing lines>`, continue the step loop, then run the probe again.
3. If it passes, commit the contracts with one `Ticket:` line for each contract card:

   ```bash
   scripts/slice-commit --layer ios -m "feat(ABC-123): add trip contracts" -m "Ticket: ABC-123
   Ticket: ABC-124"
   ```

4. Run `scripts/lanes contracts-ok --name ios-<SLICE>`. It releases the other lanes.

## Check the images

Do this when every lane is finished and no lane agent runs. If the slice changes no component, no screen and no snapshot test, skip this section.

1. Run `scripts/ios snapshots`. It records each missing image, runs the suites again to prove that the images repeat, and prints one `image` line for each new or changed image.
2. If the slice changes the look of an existing view on purpose, its image no longer matches. Make sure that a card asks for the change. Then run `scripts/ios snapshots --rerecord <Suite>` for that suite only.
3. If the command fails for another reason, send the lines to the builder of the lane that owns the file. Then do step 1 again.
4. Dispatch `ios-code-reviewer` in the foreground with one line: `mode=mockups images=<image paths> mockups=<HTML files that the cards name>` and the worktree path.
5. If it replies `FAIL`, send each Critical and Important difference to the builder of the lane that owns the Swift file. Then record the images of that suite again with `--rerecord`, and dispatch the reviewer again. After two failed rounds, stop and report the differences.
6. If it replies `PASS`, run `scripts/lanes images-ok --name ios-<SLICE>`. It records the images, so that the review stamp accepts them.

A fix in this section changes code after the lane audit. `scripts/lanes stamp` then exits 1, and the pre-ship review covers the changed files.

## Commit the slice

Commit once for each slice, after `scripts/gate ios` passes.

1. Revert the partial files of each ticket that you did not finish. Include the images of its snapshot tests.
2. Run `scripts/slice-commit --layer ios --dry-run` to see the file list.
3. Run `scripts/slice-commit`. It commits only the iOS layer, under a lock, so another supervisor can commit in the same worktree:

   ```bash
   scripts/slice-commit --layer ios -m "feat(ABC-123): add the trip screen" -m "Ticket: ABC-123
   Ticket: ABC-124"
   ```

4. If a needed file is outside the cards, add `--extra PATH`.
5. If a commit completes no ticket, give `--no-cards`. Do not use it in other cases, because it skips the check that each file belongs to a card.
6. Run `scripts/tickets move <KEY> in_review` for each finished ticket of a clean lane. Run `scripts/tickets release <KEY>` for each ticket that you did not finish. Do not move a ticket to Done, because a person closes it.
7. Run `scripts/lanes stamp --name ios-<SLICE>`. If it exits 1, report its files.

Each commit that completes tickets has one `Ticket: <KEY>` line for each ticket. The contracts commit already has the contract cards, so the slice commit names only the other cards. Do not use `git add` or `git commit` directly, because they skip the layer lock.

## Ship

Do these steps only if the task says `ship: yes`. Slices stack as commits on one epic branch, and main ships the epic once.

1. Dispatch `code-reviewer` and `test-auditor` in one parallel foreground batch against `main...HEAD`.
2. If either one starts with `FAIL`, fix the findings through builders, run the gate again and commit. Then run the failed reviewer again.
3. When both start with `PASS`, run `scripts/review-stamp --reviewers code-reviewer,test-auditor`.
4. Push the branch and open the pull request.
5. Run `scripts/ship <PR>; echo "SHIP EXIT $?"` in the background. Wait with the `Monitor` tool on `until grep -q '^SHIP EXIT' <output file>; do sleep 30; done; tail -40 <output file>`. If `Monitor` is not available, run `scripts/ship <PR>` in the foreground.

`scripts/ship` refuses a pull request that changes the app and has no `ios` stamp. `scripts/gate ios` writes that stamp on your Mac, because the CI machines do not run Xcode. Do not force a merge. If `scripts/ship` exits 1, open a fix card or revert the change.

## Outstanding checks

`scripts/gate ios` runs all unit and snapshot tests, and only the UI suites that the branch changed. Report the full UI suite, `scripts/ios test --ui`, as a manual check.
