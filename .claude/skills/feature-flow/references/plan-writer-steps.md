# Plan writer steps

This file holds the detail of each stage of `plan-writer`. `plan-writer` reads the part for its current stage. Paths are relative to the repository root. For the templates of the flow map and the split, read `research-templates.md` in this folder. For the format of the plan head and of each card, read `plan-card-format.md` in this folder.

## Contents

- Pick the mode
- Read the research
- The flow map
- The split
- The plan head
- Stage finish
- Fast mode
- Refresh mode
- Revision mode
- Self-review
- The report

## Pick the mode

Your dispatch names the stage. If it names none, pick it from this table.

| Situation | Stage |
|---|---|
| A research folder exists, and no `flow.md` | `map` |
| `flow.md`, `split.md` and the card fragments exist | `finish` |
| The dispatch says `fast mode`, and no research folder exists | `fast mode` |
| The dispatch holds `plan-critic` blockers and a plan path | `revision` |
| The dispatch names a built slice and its changed contract | `refresh` |

## Read the research

The research folder is `docs/plans/.research/<slug>/`. It holds the Repo Fact Sheet, the scout files and `answers.md`. It also holds the `domain-` files, the `boundary-` files and the `blast-radius` files of the researchers.

1. Run `scripts/plan-flow-check <slug> --stage research`. An `OK` line is data that both sides state the same way. A `CONFLICT` line is yours to settle. An `ERROR` line is a file that is missing a part or is not done. Report each `ERROR` to main, the agent that dispatched you.
2. Read the input document and its numbered acceptance criteria (ACs). Read `answers.md`.
3. For each research file, run `scripts/plan-section <file> Summary`. The files form levels. Each area has a scout file, each subdomain has a file, and each component below it has a file. Read from the top level down. A lower file holds the detail of one `## Go deeper` row of the file above it.
4. Read `## Changes`, `## Data in` and `## Data out` of each domain file, and `## Flows` and `## Rules` of each boundary file. If a decision needs another section, read that section too.
5. Read the epic in one call: `scripts/tickets show --epic <KEY> --view summary`. Note each ticket that is already `done`, so that you do not plan built work again.

Do not read source files to check a researcher, because the research files are the source of your design. If a research file lacks a fact, use one `LSP` lookup or one narrow `code-explorer` run. If a file lacks a whole part, report it to main.

## The flow map

Write `docs/plans/.research/<slug>/flow.md` from the "Flow map" template. The diagrams keep the plan on track, so draw them before you write a ticket row.

1. **Draw the whole flow.** One node for each component that the work adds, changes, deletes or uses. One edge for each piece of data that moves between two nodes. Give each node an ID (`N1`) and each edge an ID (`E1`). Name the data on each edge.
2. **Fill the tables.** `## Nodes` gives each node its domain, its state and its source section. `## Edges` gives each edge its data name and its fields and types.
3. **Settle each conflict.** For each `CONFLICT` line, read the two contracts. Choose the fields, the types and the direction that serve both domains with the least change. Keep the service that owns the data in control of it. Write one row under `## Conflicts settled` with the reason. Two domains must agree on what crosses, not on how each one stores or sends the data.
4. **Map the ACs.** `## Acceptance map` names the nodes and the edges that deliver each AC.
5. **Check.** Run `scripts/plan-flow-check <slug> --stage flow --doc <input document>`. Fix each error.
6. **Iterate.** Read the diagram again as a whole. Look for these faults:
   - A node with no way in.
   - Data that no node produces.
   - An AC that depends on a path that the diagram does not have.

   Fix the diagram and the tables together.
7. **Draw the sub-components.** For each node that is new or changed, add one diagram under `## Sub-components`. Show its parts: the handlers, the processors, the stores, the workers and the tables.
8. **List the open questions.** If no research file and no document answers a design question, write it under `## Open questions`. Name the nodes and the edges that it blocks.

### When to ask

A question goes to the user when two answers lead to different nodes, edges or data, and no document or code picks one. Give each question your recommended answer. If one or more open questions exist, return `HUMAN-QUESTION` after the flow map and before the split. Main asks the user and sends you the answers.

Do not ask about a fact that the code holds. Do not ask about a choice that changes nothing in the flow map.

### Design rules

Treat the codebase as the reference. The template already ships one way to write code and tests. A plan does not invent a second way, because two ways drift apart.

- Each Go service under `services/<svc>/` has its own `go.mod`, its own store and its own tables in `database/owners.yml`. A service cannot import the `internal/` packages of another service.
- A cross-service call uses the typed client and the fake in `contracts/<svc>api/`. Shared code is in `platform/`.
- Put each new table, store method, handler and worker in the service that owns it.
- Only the owner of a table writes it.
- A refactor can change an existing Go signature across more than 3 packages. If it does, plan a green codemod or an adapter that compiles before the parallel cards.
- A ticket that needs a new fake upstream extends `tests/testenv`. Never add a second test harness, because two harnesses drift apart.

## The split

Write `docs/plans/.research/<slug>/split.md` from the "Split" template. The split turns the flow map into epics, slices and tickets in an order that lets the most work run at the same time.

### Epics

An epic builds on one branch and ships as one pull request. Keep the work in one epic. Split it only in these cases:

- The epic needs more than 25 cards. `scripts/plan-lint` warns above 25 and rejects more than 40.
- A deploy boundary divides the work. Examples are an infrastructure change that a person applies first, and a contract that another epic needs merged first.
- A part of the flow map depends on nothing else in it. That part can build in its own worktree at the same time.

The first epic uses the key in the `**Epic:**` header of the input document. For each other epic, write `new` in the `Key` cell. Stage `finish` creates it.

A ticket can depend only on a ticket of its own epic or of an epic that ships earlier. The branch of a later epic does not exist yet.

### Tickets

Write one row for each card. A card is one cohesive capability for one builder. An example is a contract type with its store method, its processor and its handler for one endpoint. Follow "Card size" in `plan-card-format.md`.

- **ID:** `B1`, `B2` for backend, `F1`, `F2` for frontend, and `I1`, `I2` for iOS. Number the IDs one time across all epics.
- **Layer:** `db` for migrations and store methods. `api` for handlers, processors, routes and dependency injection. `worker` for Kafka consumers, producers and ticks. `infra (client)` for external clients, runtime and subprocess code, and `cmd/*` binaries. `fe` for the webapp. `ios` for the native app. The Layer value routes the builder through `.claude/agents/routing.yml`.
- **Builds:** the node and edge IDs of the flow map that the card builds. Every node and edge that is not `existing` needs a card.
- **Depends-on:** only a real need: a type, a migration, or wiring that uses the code of the other card. A false link makes builders run one at a time.
- **AC refs:** the ACs that the card delivers. Every AC of the acceptance map needs a card.
- **Sources:** the research file sections that hold the facts for the card. The card writer reads only these.
- **Batch:** the card writer that writes the card. Give each batch 4 tickets or fewer, from one epic and one domain where possible.

Tests are not a layer. The tests of each ticket go in the levels of "Test levels" in `plan-card-format.md`. Give each caller, fake and fixture of the blast radius files to the card that changes its symbol. If no card changes it, mark it `unchanged` in the plan head.

### Slices

A slice is a group of cards that builds, commits and is reviewed together. One supervisor builds one slice.

- Put an `ios-design-system` card in an earlier slice than each `ios-screen` card that uses it. `scripts/plan-lint` rejects one slice that holds both.
- Put cards with no dependency between them in the same slice. Inside a slice, `scripts/plan-dag` puts them in parallel waves.
- Cut a new slice only where the earlier cards must commit first. The causes are a deploy boundary, a gate, a contract that later cards compile against, or more than 12 cards.
- A card can depend only on a card in its own slice or in an earlier slice.
- If a slice needs shared types, migrations or Mock Service Worker (MSW) stubs first, give them a card with Shape `contract`.

### Waves

Before any card exists, check the order of each epic:

```bash
scripts/plan-flow-check <slug> --emit-cards-json <epic> > "$TMPDIR/cards.json"
scripts/plan-dag --cards-json "$TMPDIR/cards.json"
```

`plan-dag` reads the Go import graph. It prints the dependency of each card and the waves. Fix each missing `Depends-on` link, each package overlap between parallel cards and each cycle in `split.md`. Paste the waves under `## Waves`.

Then run `scripts/plan-flow-check <slug> --stage split`. It checks that every node, edge and AC has a card and that each batch has 4 tickets or fewer. It also checks that the split matches the flow map version.

If the flow changes after the split exists, increase `Version` in `flow.md`, update `split.md`, and run the split check again.

## The plan head

Each epic has one plan. Its plan slug is `<slug>` for the first epic and `<slug>-<epic>` for each other epic, for example `runtime-worker-e-b`. Write the head to `docs/plans/.fragments/<plan slug>/_head.md`. No size limit applies. Write each part one time.

1. The title `# <Feature> — Tech Plan` and the header line, as `plan-card-format.md` shows.
2. `## Tickets` and `## Slices`: run `scripts/plan-flow-check <slug> --emit-head <epic>`, and paste its two tables. Write the goal of each slice in place of `<goal>`.
3. `## Shared contract`:
   - `### Entities`, `### Endpoints` and `### Errors`: the data of the edges of this epic, with field names and types.
   - `### Callers`: the callers of `blast-radius.md`. Map each file to the card that changes it, or write `unchanged: <reason>`.
   - `### Cross-service boundaries`: required when the tickets touch two or more services. Take the five items from the `## Rules` table of each boundary file.
   - Golden exemplar pointers (`path#Symbol`) from the `## Exemplars` tables.
4. `## Later parts`: one line for each other epic, with its goal and the ACs that it covers. `scripts/plan-lint` accepts an AC with no ticket in this plan only when `## Later parts` names it.

For a multi-epic split, the plan of a later epic lists the ACs of the earlier epics under `## Later parts` in the same way.

## Stage finish

The card writers wrote one fragment for each batch under `docs/plans/.fragments/<plan slug>/`.

1. **Reconcile.** Read each card writer reply. For each contract conflict, decide once, then edit the head and the affected fragment in place. For a card gap, check that the card holds the fact. If you accept a proposed ticket, add its row to `split.md` and the head. Then write its card into `_writer.md`.
2. **Create the new epics.** For each epic with `new` in its `Key` cell, read the parent of the first epic with `scripts/tickets show <KEY>`. Then run `scripts/tickets create epic "<title>" --parent <parent key> --goal "<goal>" --doc-path <input document>`. It prints the key. Write the key into `split.md` and into the header and the skeleton table of that head.
3. **Finish each epic.** Run `scripts/plan-finish <plan slug>`. It runs `plan-dag --check`, `plan-lint --fragments`, `plan-assemble` and `plan-lint` in order, and it stops at the first step that fails. Fix what that step prints, and run it again. If your dispatch names an `--ignore` prefix, pass it. To check without a change, pass `--dry-run`.
4. **Record.** The last line of a passed run is `PLAN <plan path>`. Run `scripts/tickets show <EPIC> --view summary` for its `version: N`. Then run `scripts/tickets edit <EPIC> --version N --plan-path <plan path>`. Exit 7 (`VERSION_CONFLICT`) means that the epic changed. Run `show` again and retry once.

`scripts/plan-assemble` creates every card of the epic in the Ready state with one batch call, all or nothing, and removes the fragments. Its exit codes are in this table:

| Exit | Meaning | Action |
|---|---|---|
| 2 | A ticket has no section, a section has no row, a rule ID is unknown, or the `--out` file already lists keys. | Fix the fragment or the head, and run it again. |
| 3 | Aijira, the ticket server, refused. It prints each failed ref. | Fix each printed ref, and run it again. |
| 5 | Aijira is unreachable. | Run it again later. If it fails again, report the error. |
| 8 | Another server error, or a batch response with no key for a ref. | Read the message, fix the cause, and run it again. |

On exit 3, 5 or 8, nothing was created or written, and the fragments stay.

### Reading the plan

Do not read the assembled plan or a fragment whole with a file read, `cat` or a wide `sed -n`. A whole read grows your context with each fix. The scripts print exactly what is wrong. To fix a fragment finding, run `grep -n '^## <ID> '` for the section, and read only the line range of that section. For tickets, run one batch `scripts/tickets show --epic <KEY> --view critic`.

## Fast mode

Small work skips the research waves. Main writes `fast mode` in the dispatch when the work is extra small (XS) or small (S), with 4 cards or fewer.

1. Read the input document and the epic.
2. Run `scripts/plan-recon --packages <prefixes> [--symbols <symbols>]`. Name each touched service or package. Use its Fact Sheet in place of manual searches.
3. For each fact that the Fact Sheet lacks, use one `LSP` lookup or one narrow `code-explorer` run.
4. If a design question is open, return `HUMAN-QUESTION`. Do not plan on a guess.
5. Write the head to `docs/plans/.fragments/<slug>/_head.md` and the cards to `_writer.md`, in one pass.
6. Run `scripts/plan-finish <slug>`, and record the plan path as "Stage finish" says.

On single-layer work, write "fast mode, critic skipped" in the report. Main then skips `plan-critic`.

## Refresh mode

Every slice has cards before the first slice builds. The build of a slice can change a contract that a later card names. When main names a built slice and its changed contract, do these steps:

1. Fetch the cards of the later slices in one call: `scripts/tickets show --epic <KEY> --view critic`.
2. Find each card that names the changed type, field, route or signature.
3. Write all patches to one file, and run `scripts/tickets batch-patch --file <file>` one time.
4. If the shared contract changed, edit the plan head in place. Then run `scripts/tickets blueprint <EPIC> --version N --file <file>`.
5. Run `scripts/plan-lint <plan path>`, and stop.

If no later card names the change, report "no card affected".

## Revision mode

If your task holds `plan-critic` blockers and the path of an existing plan, you revise the plan. You do not start again.

1. For findings on tickets, write all patches to one file. Run `scripts/tickets batch-patch --file <file>` one time. It is atomic. On an older server, run `scripts/tickets show <KEY>` for its `version: N`, then `scripts/tickets edit <KEY> --version N` with `--body-file`, `--rules`, `--ac` or `--layer`.
2. For a finding on the plan head, edit the plan in place. Do not write the whole file again. Then run `scripts/tickets blueprint <EPIC> --version N --file <file>`.
3. Run `scripts/plan-lint <plan path>`, and stop.

## Self-review

The scripts already check the mechanical items. Before you report, also confirm these items:

- [ ] Every node and edge of the flow map that is not `existing` has a card, and every card names what it builds.
- [ ] The shared contract agrees with itself: the frontend TypeScript interfaces match the API responses, and these match the database columns.
- [ ] When the tickets touch two or more services, `## Shared contract` has `### Cross-service boundaries` with all 5 items.
- [ ] Every card has a Shape, 1 to 4 Packages or one frontend folder (an iOS card has no Package), and Files with its test files.
- [ ] No card holds a code body or pasted mirror code. SQL, enum values, messages, routes and JSON shapes are written in full, because there the text is the spec.
- [ ] No card builds again what `scripts/tickets show` marks done.
- [ ] No card adds a second instance of a template mechanism, such as the logger, the dependency injection container, the consumer framework or the test harness.
- [ ] Every caller, fake and fixture in `blast-radius.md` is in the Files of a card or is marked `unchanged`.
- [ ] No design choice in the plan rests on a guess. Each one has a source: a research file, the input document or `answers.md`.
- [ ] Each epic has its plan path.

## The report

Name the executor at the top level only. Pick it from this list:

- The `feature-flow` skill, for a whole feature.
- `backend-supervisor`, for backend-only work.
- `frontend-supervisor`, for frontend-only work.
- `ios-supervisor`, for iOS-only work.

Do not name a builder for each card. The supervisors dispatch the builders by card key. An example report after stage `finish`:

```markdown
**Plans:** docs/plans/2026-12-01-team-invites.md (AIJ-41, 9 tickets)
**Mode:** research flow
**Lint:** clean
**Executor:** feature-flow
**Decisions for a person:** none
**Skipped or failed:** none
```
