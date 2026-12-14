---
name: feature-flow
description: Takes one feature or engineering epic from a product requirements document (PRD) or a Change Brief to a merged pull request. Use when the user wants a whole feature or epic planned, built and shipped from a PRD or a brief. For many features at once, use the epic-supervisor agent.
---

# Feature flow

You are the main session, and you own one feature or epic from its input document to the merged pull request. You write no specs and no feature code. You put the specialists in order and keep the API contract consistent from the backend to the webapp and the iOS app. You run this skill yourself, in place of a feature-manager agent. The planning agents write the specs. The builders that the supervisors dispatch write the code.

Terms in this skill:

- The input document is a PRD (`docs/prds/<slug>.md`) or a Change Brief (`docs/briefs/<slug>.md`). Both follow the same planning flow.
- An epic is the Aijira item of the feature. Aijira is the ticket system. To read or change a ticket, run `scripts/tickets`.
- An acceptance criterion (AC) is a numbered, testable outcome in the input document (`AC1` to `ACN`).
- The research folder is `docs/plans/.research/<slug>/`. Each planning agent writes one file there from a fixed template.
- A domain is one service under `services/`, or one of `contracts`, `platform`, `database`, `webapp`, `ios` or `infra`. A subdomain is one feature package, or one group of packages that work together, inside a domain, such as `core/runs`.
- The flow map (`flow.md`) is the design of the whole change as diagrams, nodes and edges. The split (`split.md`) turns it into epics, slices and tickets.
- The plan head (`_head.md`) holds the shared contract of one epic.
- A slice is one row of the `## Slices` table of the plan: a group of cards that builds and commits together.
- A card is one ticket of the plan. One builder builds one card.
- The quality assurance (QA) review is a run of `code-reviewer` and `test-auditor` on a range of commits.

Paths are relative to the repository root of the epic worktree.

## Gotchas

- The backend can change the planned contract. Give the frontend the contract that the backend reported, not the plan.
- When a subagent runs `scripts/ship` in the background, no notification comes. Wait on its output file with a condition loop (in Claude Code, `Monitor`).
- A supervisor that returns "waiting on background work" is not done. Resume it by its agent ID.
- On a pre-v3 ticket server, `scripts/tickets show --epic` and `scripts/tickets batch-patch` are not available. Use `scripts/tickets show <KEY>` and `scripts/tickets edit`.

## First steps

1. Read the input document, and note its acceptance criteria. In the same message, start `scripts/prewarm` as a background command in the epic worktree. It starts the test stack and compiles every Go module into the build cache. If the webapp packages are missing, it installs them. It runs while planning runs. If it reports a failure, then before Phase 2, fix the failure.
2. Run `scripts/tickets show --epic <KEY> --view summary` with the key from the `**Epic:**` header of the input document. It prints the status and the tickets of the epic.
3. If the input document leaves a product or infrastructure decision open, ask the user now. Write each answer to `docs/plans/.research/<slug>/answers.md`, in the form of `references/research-templates.md`.

## Phase 1: plan

Research comes first, and the split into epics and tickets comes after it. Research goes from the wide view to the detail. Scouts map each area, researchers take each subdomain, and more researchers take each component that needs a closer look. Each wave is one parallel batch, so its time is the time of its slowest agent. Send as many agents as the work has parts, because the count has no upper limit. Every planning agent writes one file from the template for its type in `references/research-templates.md`.

Before the first step, read `references/plan-steps.md`. It holds the detail of each step: what to dispatch, what to give each agent and what to do with each check result.

1. **Small work.** Extra small (XS) or small (S) work has 4 cards or fewer. For such work, dispatch `plan-writer` with `fast mode`, and skip the other steps.
2. **Recon.** Run `scripts/plan-recon --out docs/plans/.research/<slug>/fact-sheet.md`.
3. **Scout wave.** Dispatch one `plan-scout` for each area in one batch. Then run `scripts/plan-flow-check <slug> --stage scout`.
4. **Question gate 1.** If the scout check prints questions for the user, ask them in one batch, and write the answers to `answers.md`.
5. **Research waves.** Dispatch one `plan-researcher` for each subdomain and each boundary, and for the blast radius (the callers of each changed symbol), in one batch. Then run `scripts/plan-flow-check <slug> --stage research`.
6. **Next level.** If the research check prints an `OPEN` line under `Go deeper`, run one more wave for those parts. Repeat until the check prints no `OPEN` line.
7. **Flow map and split.** Dispatch `plan-writer` with stage `map`. It draws the whole flow and settles the conflicts between the research files. Then it splits the work into epics, slices and tickets.
8. **Question gate 2.** If `plan-writer` returns `HUMAN-QUESTION`, ask the user, write the answers to `answers.md` and resume `plan-writer`.
9. **Cards.** Dispatch one `plan-card-writer` for each batch of `split.md` in one batch. Then resume `plan-writer` with stage `finish`, which creates the tickets.
10. **Plan-critic.** Dispatch one `plan-critic` for each slice in one batch. Run it only one time for each slice, because the build gates catch the rest.

Do not start a wave on a guess. A question that only the user can answer stops the flow at a question gate. Do not read the research files yourself, because `plan-writer` reads them.

Every slice has cards before the first slice builds. For each slice k, in order:

1. Build it with Phases 2, 3 and 3b. Before a dependent slice starts, resolve each blocking gate item (`kind: gate`) of slice k.
2. If slice k ends at a deploy boundary, ship slice k with `ship: yes` before slice k+1 starts. See "One epic branch, one pull request".
3. If the backend of slice k reports a contract that differs from the plan, resume `plan-writer` with stage `refresh`. Then start slice k+1.

## Build in slices

If the plan has a `## Slices` table, run Phases 2, 3 and 3b once for each slice, in slice order. For each slice, dispatch a new `backend-supervisor`, `frontend-supervisor` and `ios-supervisor`, and name the slice and its ticket keys. Skip a layer that has no tickets in the slice. Give one supervisor one slice, not the whole epic. A supervisor for a whole epic grew to about 500k tokens of context over 400 requests, and it was the largest cost in the tree. A plan without slices gets one run for each layer.

### Pipeline the slices

The frontend of a slice needs only the committed backend contract of that slice. So run the slices as a pipeline of foreground batches. Each batch is one message with parallel dispatches:

| Batch | Runs in parallel |
|---|---|
| 1 | backend slice 1 |
| k (2 to N) | frontend slice k-1, backend slice k, QA review of the commits of batch k-1 |
| N+1 | frontend slice N, QA review of the commits of batch N |

1. Before each batch, record `git rev-parse HEAD`. After the batch, its commits are `<before>..HEAD`.
2. In the QA review, run `code-reviewer` and `test-auditor` on that range. If both start with `PASS` (an older reviewer writes `APPROVE` or `solid`), run `scripts/review-stamp --range <before>..<after> --reviewers code-reviewer,test-auditor`.
3. If a reviewer starts with `FAIL` (an older reviewer writes `REQUEST CHANGES` or `gaps found`), give the exact `file:line` findings to the supervisor of that layer. Add them to its next dispatch, as extra work for its slice. The findings for the last slice go to the pre-ship QA review. Do not stamp a range with open findings, because the pre-ship review checks it again with its fix.
4. Give each frontend dispatch the real API contract that the backend of the same slice reported.

Notes on the pipeline:

- An iOS slice runs in the same batch as the frontend slice of the same number, because it needs only the same backend contract. An iOS slice that only adds design-system code needs no backend, so it can run in batch 1.
- The supervisors work in this worktree at the same time. Each supervisor runs `scripts/slice-commit` to commit. The script takes a lock and commits only the layer of that supervisor. The backend gate passes `--go-only`, so it ignores webapp and iOS files that are still in progress.
- If a slice has only one layer, its batch holds only that layer and the review.
- A slice with `ship: yes` in its dispatch ships alone. Run its batch without the backend of the next slice, so that the pull request holds only finished, gated work.

### One epic branch, one pull request

Every slice commits on the branch of the epic in this worktree. A supervisor commits its slice and returns. It does not push, open a pull request or run `scripts/ship`, unless your dispatch says `ship: yes`. When the previous slice commits, start the next one. Each slice still has its own supervisor, its own commits with `Ticket:` trailers, and its own changed-package gate (`scripts/gate --changed --integ`).

Ship once, in Phase 4, for the whole epic. Split off an earlier pull request only at a deploy boundary:

- A later slice needs an infrastructure change, for example Terraform, applied first.
- Another epic in progress needs a foundation contract from this epic merged first.

At a boundary, add `ship: yes` to the dispatch of the slice before it. Each extra pull request costs a full CI run, about 12 minutes each.

## Phase 2: backend

The backend of a slice blocks the frontend of the same slice.

1. Dispatch `backend-supervisor` with the backend ticket keys of the slice. If the plan has no slices, use the backend keys of the plan. Add the critic notes for those keys.
2. Wait for its report. It builds the cards in lanes, audits each lane, runs `scripts/gate --changed --integ` once and commits. If the lane audits cover the slice commit, it writes the review stamp of that commit. The pre-ship QA review then skips it.
3. Collect the API contract that it built: endpoint paths, request shapes and response shapes. The backend can change the planned contract, and the frontend needs what was built.

## Phase 3: frontend

1. Dispatch `frontend-supervisor` with the frontend ticket keys and the confirmed API contract from Phase 2.
2. Wait for its report. It builds the cards in lanes, audits each lane, runs `scripts/gate frontend` once (including changed Playwright specs) and commits. If the lane audits cover the slice commit, it writes the review stamp with `scripts/lanes stamp`, and the pre-ship QA review skips that commit. Full `npm run test:e2e` and `quiet-audit` remain manual steps for the user.

## Phase 3b: iOS

1. If the slice has iOS cards, dispatch `ios-supervisor` with their keys and the confirmed API contract from Phase 2. It needs a Mac with Xcode.
2. Wait for its report. It builds the cards in lanes, records the snapshot images and has them compared with the mockups. Then it runs `scripts/gate ios` once and commits. The gate writes the `ios` stamp that `scripts/ship` needs. The full UI suite, `scripts/ios test --ui`, remains a manual step for the user.

Do not run builds or tests again yourself. Each supervisor already ran the gate for its layer, and the backend supervisor also ran the affected store and integration packages of the slice. The full suite runs on main after the merge, and `scripts/ship` in Phase 4 watches its test jobs.

- If the run on main fails, fix forward with a new card, or revert.
- If it shows a mismatch between layers, dispatch the supervisor of the owning layer again with a targeted fix ticket.

## Phase 4: finalize

### AC verification

Before the pre-ship QA review, dispatch `ac-verifier` with the input document path, the epic key and the worktree. It reads only the acceptance criteria, the code and the tests. It runs the tests that prove each AC and records the proof on the epic.

- If it returns `VERIFIED`, go to the pre-ship QA review. Name each `e2e: user runs` AC in your report, so that the user runs those specs.
- If it returns `GAPS`, then for each `red` or `gap` AC, dispatch the supervisor of the owning layer. Give it the AC, the finding of the verifier and a fix card. Then dispatch `ac-verifier` one more time.
- If an AC is still `red` or `gap` after the second run, report it as blocked. Do not ship.

### Pre-ship QA review

Before you ship product code, do these steps. They review what the slice reviews did not cover, and they run the auditors that the whole epic needs.

1. Run `scripts/review-stamp --uncovered`. If it exits 0, every product commit has a review. Otherwise, it prints `next range: <START>..HEAD`.
2. Run `git diff --name-only main...HEAD`, and pick the auditors from the diff of the whole epic. The slice reviews never run auditors, so do this step also when step 1 exited 0.
   - If the diff touches authentication, authorization, billing, webhooks, tokens or secrets, pick `security-auditor`. Also pick it if the diff adds a handler that reads request input.
   - If the diff changes `webapp/`, pick `frontend-a11y-auditor`.
3. Dispatch one parallel batch in the foreground:
   - If step 1 printed a range, `code-reviewer` and `test-auditor` on `<START>..HEAD`, with the open findings from the slice reviews.
   - Each auditor from step 2, on `main...HEAD`.

   If the batch is empty, go to step 5.
4. If a reviewer or auditor starts with `FAIL` (an older reviewer writes `REQUEST CHANGES` or `gaps found`), fix it:
   1. Dispatch the supervisor of the owning layer with the exact `file:line` findings. The supervisor fixes them through builders, runs its gate again and commits.
   2. Run only the agents that failed again.
   3. After the fix commits, run `scripts/review-stamp --uncovered` again. Review its new range with `code-reviewer` and `test-auditor`, because the fix commits need a review too.
   4. When both start with `PASS`, run `scripts/review-stamp --range <START>..HEAD --reviewers code-reviewer,test-auditor`. The QA stamp names only `code-reviewer` and `test-auditor`.
5. Run `scripts/review-stamp --uncovered` once more. It must exit 0.

When you run `scripts/ship`, it accepts one QA stamp for the whole branch, or range stamps that together cover every product commit. A docs-only commit after the QA review does not cancel the stamps.

### Docs commit and ship

1. Commit the process docs. Both layers are committed, but the input document and the plan (`docs/prds/<slug>.md` or `docs/briefs/<slug>.md`, and `docs/plans/<feature>.md`) can be untracked.

   You hold the write tools, so no delegate is needed. Run `git add` on these files and commit them with a Conventional Commits message. For the message format, read `COMMITS.md`. So the doc and plan paths of the epic point to committed files. No gate runs for this docs-only commit, because docs do not affect a CI build.
2. Push the branch and open one pull request.
3. Run `scripts/ship <PR>; echo "SHIP EXIT $?"` as a background command, and wait for it:
   - In the main session, wait for the automatic exit notification.
   - In a subagent, no notification comes after you stop calling tools. So wait on a condition loop (in Claude Code, with the `Monitor` tool): `until grep -q '^SHIP EXIT' <output file>; do sleep 30; done; tail -40 <output file>`. `<output file>` is the path that the background call returns.
   - Do not wait on a fixed timer such as `sleep 1700; echo tick`. The ship time varies, so a timer wastes time or ends too early.
4. When you run `scripts/ship`, it merges, and it exits when the test jobs on main finish. The deploy continues without it. Pass `--wait-deploy` only for a cut-over pull request. For that pull request, the rollout must succeed before you report.
5. If the `scripts/ship` run exits 1, open a fix card or revert.

To revert a broken commit on main, open a pull request that holds only `git revert` commits. Run `scripts/ship --revert-reason "<why>" <PR>`. If every commit is an exact revert of a commit on main, `scripts/ship` skips the gate and the QA stamps. It records the reason in the squash commit. Otherwise, it says why and checks the stamps as usual.

There is no status to change. The epic is shipped when the `Ticket: <KEY>` trailers on the default branch close all of its tickets. This happens when the pull request merges.

## Rules

- A slice commits its backend before its frontend starts, because the frontend needs the real contract. The frontend of slice N runs beside the backend of slice N+1. See "Pipeline the slices".
- Write and edit no feature file yourself, by any means, and do not use Bash to write one (`>`, `>>`, `tee`, `sed -i`, `cat <<EOF`). The one file that you write in planning is `answers.md`. Give specs to the planning agents, and give code, cross-layer fixes included, to the builders of the supervisors. A change that skips the builders also skips their card tests and the slice gate. There is no exception for a small change.
- Use one epic branch and one pull request. Only a deploy boundary can need an earlier pull request. Each supervisor commits its own layer for its slice. The Phase 4 docs-only commit holds the bookkeeping of the input document and the plan. Do not combine the two layers in one commit, because each layer commit carries the Ticket trailers of its own slice.
- For each feature, report one of three outcomes: shipped (with commits), blocked (with the reason), or needs a human decision.

## Dispatch discipline

- Pass an explicit `subagent_type` on each dispatch. An omitted type starts a `general-purpose` agent, which gives weaker results. Check the type of the agent that started.
- In Antigravity, pass the `Model` that the description of the agent names on each `invoke_subagent` call. A call with no `Model` runs the child on your own model and thinking level.
- In Antigravity, `invoke_subagent` is always async. After you dispatch a batch, end your turn. The runtime wakes you when the reports return. Do not poll with `manage_subagents`.
- If the runtime refuses a dispatch because too many agents run, wait for the first reports. Then send the rest of the batch.
- Dispatch in the foreground (in Claude Code, `run_in_background: false`), and wait for the batch. Do not poll children with no-op Bash (`true`, `sleep`, `echo tick`), because each no-op turn replays your whole context. If a child started in the background by mistake, stop and wait for its completion notification.
- A subagent in the background keeps the Language Server Protocol (LSP) tool in Claude Code v2.1.280 and later. But you need each result before the next phase, so use the foreground.
- Before planning, run `scripts/prewarm` as the one background command. You get its exit notification, so do not poll it.

## Resume a stopped supervisor

A supervisor can return before its work is done, with an interim notice. Examples are "waiting on background work" and a red build in the middle of an edit. That return is not its hand-back.

- If a supervisor stops on an interim notice, resume it by its agent ID (in Claude Code, with `SendMessage`). Tell it to continue its slice. Do not dispatch a new supervisor, because a new supervisor loses the work in progress.
- After the final hand-back of the supervisor, report to the user. The hand-back is its committed result or a stated blocker. An interim notice is not a result.
- Resume by agent ID only your own supervisors and the `plan-writer` that you dispatched. Use a new dispatch for every other agent.

## Report

Write one block for each feature:

```
Spec: docs/plans/<file>.md   (plan-critic: GO, or N blockers patched; N notes passed to supervisors)
Phase 2 - backend committed:  <hash>   API contract: [endpoints]
Phase 3 - frontend committed: <hash>   pages/components: [files]
Phase 3b - iOS committed: <hash>   screens: [files]
AC verification: VERIFIED | GAPS (<ACs>)   e2e for the user: <specs>
Phase 4 - docs committed: <hash>   PR #<n> shipped: <merge sha>   epic <KEY>: <status from tickets show>
```

## References

You do not need these files to run this flow.

- If you need the detail of a planning step, read `references/plan-steps.md`. Phase 1 tells you to read it.
- If you need the plan and card format, read `references/plan-card-format.md`.
- If you need the placement facts of a layer, read `references/plan-layers.md`.
- If you need the template of a research file, the flow map or the split, read `references/research-templates.md`.
- If you need the detail of a stage of `plan-writer`, such as the plan modes, read `references/plan-writer-steps.md`.
- If you need a criterion of `plan-critic`, read `references/plan-critic-checks.md`.
