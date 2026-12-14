# Plan steps

This file gives the detail of each step of Phase 1 of `feature-flow`, for the main session.

## Contents

- Terms
- Small work
- Step 1: recon
- Step 2: scout wave
- Question gate 1
- Step 3: research waves
- Step 4: flow map and split
- Question gate 2
- Step 5: cards
- Step 6: plan-critic
- More than one epic
- Failure of a step

## Terms

- The research folder is `docs/plans/.research/<slug>/`. Pick the slug from the name of the input document.
- An area is one service folder under `services/`, or one of `contracts`, `platform`, `database`, `webapp`, `ios` and `infra`.
- A subdomain is one feature package, or one group of packages that work together, such as `core/runs`.
- A component is one part of a subdomain, such as `core/runs/claim`.
- A slice is a group of 12 cards or fewer of one epic that one supervisor builds.
- The plan head is `_head.md`, the shared contract of one epic. The plan slug names the plan of one epic, and `plan-writer` reports it.

## Small work

If the work is extra small (XS) or small (S), with 4 cards or fewer, skip the waves.

1. Dispatch `plan-writer` with `fast mode` and the input document path.
2. If it reports "fast mode, critic skipped", skip `plan-critic`.

## Step 1: recon

Run `scripts/plan-recon --out docs/plans/.research/<slug>/fact-sheet.md`. It takes less than 15 seconds. The Fact Sheet lists the packages, the table owners, the routes, the consumers and the test fakes of the repository.

## Step 2: scout wave

1. List the areas that the repository has.
2. Dispatch one `plan-scout` for each area, all in one batch. Give a large area several scouts, each with one group of packages.
3. Give each scout these inputs:
   - The input document path.
   - Its area.
   - The Fact Sheet path.
   - Its file path `docs/plans/.research/<slug>/scout-<area>.md`.
   - The path of `answers.md`, if the file exists.
4. After the batch returns, run `scripts/plan-flow-check <slug> --stage scout`. It prints the subdomains touched, the boundaries, the research questions and the questions for the user.
5. If a scout file is not done, dispatch that scout one more time with a narrower area.

## Question gate 1

1. If the scout check prints questions for the user, ask them now, in one batch. Give your recommended answer for each question.
2. Write each answer to `answers.md`.
3. If the check prints no question, continue.

Do not start the research waves on a guess, because a wrong guess makes every later file wrong.

## Step 3: research waves

Research has levels. Run one wave for each level, until no part is left. Dispatch every `plan-researcher` of a wave in one batch.

The first wave holds these researchers:

- **Kind `domain <name>`.** One for each subdomain that a scout marks as touched, such as `domain core/runs`. A domain with one small change gets one researcher for the whole domain.
- **Kind `boundary <from> to <to>`.** One for each pair in the boundary list. A pair is two domains or two subdomains. Two subdomains of one service are a pair too.
- **Kind `blast radius`.** One or more, if the work moves, renames, deletes or changes an existing symbol. For many symbols, send one for each group of symbols.

The count has no upper limit. Many researchers with narrow parts finish sooner than a few researchers with wide parts.

Give each researcher these inputs:

- Its kind and its part.
- The input document path and the research folder.
- The research questions for its part.
- The boundary list with its data names.
- Its own file path, such as `domain-core.runs.md` or `boundary-core.runs-runtime.worker.md`.

Each researcher states what data must cross a boundary, not how the other side handles the data. Two researchers can state the same data in two ways. `plan-writer` settles each such conflict in Step 4.

After each wave:

1. Run `scripts/plan-flow-check <slug> --stage research`.
2. If a file is not done, dispatch that researcher one more time.
3. Read the `Go deeper` part of the output. It has one `OPEN` line for each part that a researcher left for the next level.
4. If the output has an `OPEN` line, run the next wave. Dispatch one `plan-researcher` with kind `domain <part>` for each line. Give it the start location of the line and its own file, such as `domain-core.runs.claim.md`.
5. If two of the new parts exchange data, add a boundary researcher for that pair.
6. If the output has no `OPEN` line, go to Step 4.

Most work needs two or three waves. Do not read the research files yourself, because `plan-writer` reads them.

## Step 4: flow map and split

Dispatch `plan-writer` with stage `map`, the input document path and the research folder. Keep its agent ID.

`plan-writer` draws the whole flow in `flow.md`, and it settles the conflicts. It writes `split.md` and the plan head of each epic. It returns `READY` or `HUMAN-QUESTION`.

## Question gate 2

If `plan-writer` returns `HUMAN-QUESTION`, do these steps:

1. Ask the user its questions in one batch, with the recommended answers. Give the user the path of `flow.md`, because the diagram shows what each question changes.
2. Write the answers to `answers.md`.
3. Resume `plan-writer` by its agent ID with the answers. In Claude Code, use `SendMessage`. In Antigravity, send a follow-up to the same subagent.
4. If the resume fails, dispatch a new `plan-writer` with stage `map`. It reads the files on disk.

## Step 5: cards

1. Read the `Batch` column of `## Tickets` in `split.md`.
2. Dispatch one `plan-card-writer` for each batch number, all in one batch of dispatches.
3. Give each card writer these inputs:
   - Its batch number.
   - The research folder.
   - The plan head path of its epic.
   - Its fragment path `docs/plans/.fragments/<plan slug>/batch-<n>.md`.
   - The input document path.
4. After the batch returns, resume `plan-writer` with stage `finish` and the replies of the card writers.
5. `plan-writer` reconciles the cards. Then it runs `scripts/plan-finish` for each epic, which creates the tickets.
6. If the frontend of an earlier epic still runs in this worktree, tell `plan-writer` to pass `--ignore webapp/`.

## Step 6: plan-critic

1. If `plan-writer` reports "fast mode, critic skipped", go to the build.
2. Dispatch one `plan-critic` for each slice of each epic, all in one batch. Give each one the epic key and the slice name.
3. Each one returns `GO` (the build can start) or `NEEDS-WORK` (the slice needs a patch first).
4. On `NEEDS-WORK`, resume the same `plan-writer` by its agent ID, and send only the blockers. It patches the blocked tickets and runs `scripts/plan-lint` again.
5. Run `plan-critic` only one time for each slice. The builders run `scripts/check`, the supervisors run `scripts/gate`, and the reviewers run after them. These gates catch what a plan misses.
6. Group the notes of the critic by ticket key, and attach them to the supervisor dispatch of the slice.
7. If the patch did not fix a blocker, name the blocker in your final report.

## More than one epic

`split.md` can hold more than one epic, and every epic already has its plan and its tickets. This skill builds one epic.

1. Build the epics in the order of their `Depends on` column.
2. If two epics do not depend on each other, `epic-supervisor` can build them at the same time. Tell the user so.

## Failure of a step

- **`scripts/plan-flow-check` exits 2.** The research folder or a file is missing. Read the error line, and fix the path.
- **An agent returns no file.** Dispatch it one more time with a narrower part. If it fails again, report the part to the user.
- **The runtime refuses a dispatch because too many agents run.** Wait for the first reports, and then send the rest of the wave.
