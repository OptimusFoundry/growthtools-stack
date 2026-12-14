# Nested subagents: depth budget and usage

This doc is a companion to the dispatch guide, [`README.md`](./README.md). Read the dispatch guide first for the agent roster and model tiers. This doc tells how subagents start their own subagents, and how this repo uses that feature.

## What the feature is

As of Claude Code **v2.1.172** (June 2026), a subagent that the `Agent` tool dispatches can dispatch more subagents. The default maximum is **three levels below main**. The environment variable `CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH` changes the maximum. This repo sets it to **5** in `.claude/settings.base.json`:

```
main → L1 → L2 → L3 → L4 → L5
```

The feature has these properties:

- **The maximum depth is a hard floor.** Claude Code removes the `Agent` tool from an agent at L5, so that agent cannot start children.
- **The `Agent` tool in frontmatter is the gate.** Only an agent with `Agent` in its `tools:` list can start children. Claude Code ignores the type list in `Agent(...)` in a subagent definition. The list restricts only an agent that runs as the main thread with `claude --agent`. This repo writes the list to record intent, and `agent-routing-guard` enforces the routing.
- **Each level has its own context, and only the top result goes up.** A new agent starts with a fresh context that holds only its task message. It does *not* get the history of its parent. A `fork` is the exception. Only the final summary of the agent goes back to its parent, and only that parent sees the summary. **Main does not see the leaves, because each summary goes up only one level.**
- **Claude Code documents no limit on concurrent agents or on the total number of agents.** Token cost is the real limit.
- **A background subagent keeps the depth it had when it started.** A resumed background subagent gets no new levels.

Two releases changed this feature. In v2.1.181, foreground agents stopped the start of unbounded chains, and they now obey the depth limit. In v2.1.187, depth tracking became correct on resumed and forked agents.

## Which agents can start children in this repo

The coordinators, reviewers and auditors hold the `Agent` tool. Their `Agent(...)` lists name the children in the table below as a record. The `dispatch:` section of `routing.base.yml` must list the same edges. Rule AGT-14 of the `meta-harness-authoring` gate checks this. Claude Code does not enforce the list, and `agent-routing-guard` blocks a dispatch that is not on a route. The tree stays shallow because only the agents in this table hold `Agent`:

| Agent | Level | Children |
|-------|-------|----------|
| main (`feature-flow` skill) | L0 | `plan-scout` ×N, `plan-researcher` ×N, `plan-writer`, `plan-card-writer` ×N, `plan-critic`, `backend-supervisor`, `frontend-supervisor`, `ac-verifier`, `code-explorer`. It resumes a stopped supervisor or `plan-writer` with `SendMessage`. |
| `backend-supervisor` | L1 | `backend-test-writer` and `backend-builder`, one of each for a lane, in the background through `scripts/lanes`. Also `test-auditor` and `code-reviewer` for each built lane, and `backend-debug-helper` |
| `frontend-supervisor` | L1 | `frontend-test-writer` and `frontend-builder`, one of each for a lane, in the background through `scripts/lanes`. Also `test-auditor` and `frontend-code-reviewer` for each built lane, and `code-reviewer` when shipping |
| `ios-supervisor` | L1, with direct dispatch and no `feature-flow` integration | `ios-*` scaffolders, `ios-code-reviewer`, `ios-mockups-screen-builder`, `audit-checker`, `ios-code-explorer` |
| `ios-plan-writer` | L1, with direct dispatch | `ios-code-explorer` |
| `ios-plan-critic` | L1, with direct dispatch | `ios-code-explorer` |
| `ios-code-reviewer` | L2, from `ios-supervisor` or `code-reviewer` | `ios-code-explorer` |
| `prod-debug` | L1 | `prod-db-query`, `prod-logs`, `code-explorer` |
| `plan-writer` | L1 | `code-explorer`, only for one fact that the research files lack. Main dispatches the scouts, the researchers and the card writers. |
| `code-reviewer` | L1 | `backend-code-reviewer`, `frontend-code-reviewer`, `ios-code-reviewer` |
| `backend-code-reviewer` and `frontend-code-reviewer` | L2 | `review-checker` ×N, one for each changed file |
| `plan-critic` | L1 | `audit-checker` ×0–1. It dispatches the checker only for the wire checks of a full-stack Slice k. |
| `test-auditor` | L1 | `audit-checker` ×test files |
| `consistency-auditor` | L1 | `audit-checker` ×rules |
| `frontend-a11y-auditor` | L1 | `frontend-a11y-checker` ×pages |
| `codemod-supervisor` | L1 | `codemod-worker` ×modules, `code-explorer`, `code-reviewer`, `test-auditor` |
| `pr-supervisor` | L1 | `code-reviewer`, `test-auditor`, `consistency-auditor`, `frontend-a11y-auditor`, `security-auditor` |
| `epic-supervisor` | L1 | `plan-scout`, `plan-researcher`, `plan-writer`, `plan-card-writer`, `plan-critic`, `backend-supervisor`, `frontend-supervisor`, `ac-verifier` for N features, with one worktree for each feature |

All other agents are leaf workers and checkers. Examples are `audit-checker`, `ac-verifier`, `frontend-a11y-checker`, `review-checker`, `codemod-worker`, `plan-scout`, `plan-researcher`, `plan-card-writer`, `code-explorer`, `ios-code-explorer`, `backend-test-writer`, `backend-builder`, `frontend-test-writer`, `frontend-builder`, `prod-db-query` and `prod-logs`. These agents have **no `Agent` tool** by design, so the tree cannot grow deeper in ways that nobody planned.

**iOS has the same shape as backend and frontend.** `ios-supervisor` holds the `Agent` tool and dispatches the `ios-*` scaffolders itself: `main → ios-supervisor (L1) → scaffolders (L2)`. This tree has the same depth as a `backend-supervisor` or `frontend-supervisor` tree with direct dispatch. The one difference is the dispatcher.

The `feature-flow` skill dispatches the backend and frontend supervisors, but no skill dispatches `ios-supervisor`. iOS has no `feature-flow` integration yet. Thus, in every iOS tree, `ios-supervisor` is an L1 agent with direct dispatch. For more information, see "Known limitations for this repo's shape" in [`README.md`](./README.md#known-limitations-for-this-repos-shape). For the iOS model tiers and parallelization rules, see the [iOS roster](./README.md#ios-roster-native-track).

## The depth budget

The limit is **5 levels below main**. The deepest build tree, the epic path, goes to **L3**, so it has two spare levels. The deepest path of all is `epic-supervisor → backend-supervisor → code-reviewer → frontend-code-reviewer → review-checker`, which is level 5.

The epic build tree has these levels:

```
L0  main (you)                 runs feature-flow: architect + reviewer
L1  epic-supervisor            (optional: only for several features at one time)
L2  backend-supervisor  /  frontend-supervisor      thin; background workers through scripts/lanes
L3  backend-test-writer, backend-builder (sonnet)   one lane each: failing tests, then code, scripts/check
L3  frontend-test-writer, frontend-builder (sonnet) one lane each: stubs and specs, then code, scripts/check
```

This tree works because builders never start children. A **single** feature has a shallower tree. Main runs `feature-flow` and dispatches the planning agents and the supervisors at L1. The supervisors and `plan-critic` dispatch builders and checkers at L2 (`main → planning agents / plan-critic / supervisors → builders, checkers`). The `prod-debug` tree is separate and shallow: `prod-debug` (L1) dispatches `prod-db-query`, `prod-logs` and `code-explorer` (L2).

## How this repo uses nested subagents

This repo uses three patterns.

### Pattern A: main runs the feature flow

Pattern A is the default for a single feature. Main loads the `feature-flow` skill and goes from the product requirements document (PRD) to a spec, and then to a build. Main dispatches the `plan-scout` wave, the `plan-researcher` wave, `plan-writer`, the `plan-card-writer` batch and `plan-critic`. Then main dispatches one `backend-supervisor` and one `frontend-supervisor` for each slice.

Only summaries go up, so the context of main stays clean and main stays the architect and reviewer. The supervisors are thin: each one dispatches builders by the ticket key of a card. A card is one ticket, as "Harness B" in [`README.md`](./README.md#harness-b-cards-builders-and-recipes) tells. A subagent cannot load a skill into main, so a manager agent in the middle adds only a level.

### Pattern B: fan-out at the top across independent features

For an epic of N independent features, dispatch **`epic-supervisor`**. It makes one git worktree for each feature. It runs the `feature-flow` phases for all the features in lockstep, and it names the worktree of each feature in each dispatch.

### Pattern C: use the spare levels for verification, not for a deeper fan-out

A spare level is most useful for **a review that fans out**, and this repo has it. `code-reviewer` covers the full stack and dispatches `backend-code-reviewer` and `frontend-code-reviewer` in parallel. If a changeset has more than about 3 files, each layer reviewer dispatches one `review-checker` for each file. The checkers review the handler, processor, store and migration at the same time. Then the layer reviewer merges the results, removes duplicates and ranks them.

Of the agents in this pattern, only the reviewers hold the `Agent` tool. Leaf workers do not hold it, because the tree must not grow deeper in ways that nobody planned. For small diffs, the reviewers do the review themselves, with no fan-out cost.

## Guardrails

When you design a tree, obey these guardrails:

- **Fan out only at the leaves, the builders, and only verify at the levels above them.** A deep tree with a wide fan-out has an exponential cost. Keep the width at the builder level.
- **Give the `Agent` tool only to coordinators and, as an option, to reviewers.** Builders and other worker agents do not get it, because a worker with `Agent` makes the tree deeper than its plan.
- **Make supervisors report failures explicitly.** A failure deep in the tree does not come up by itself, because only the top summaries return. If a supervisor does not report a failure in its summary, main reports a success that it cannot see.
- **Run parallel L1 supervisors in separate worktrees.** If they share a worktree, they change the same files.
- **Before you start a tree, plan its shape.** A background agent keeps the depth it had when it started, so a resumed agent cannot go deeper.
- **Dispatch children in the foreground, except builders.** Most dispatchers set `run_in_background: false`, so that the parent turn collects every report. The reason is not tool access. A background child keeps the Language Server Protocol (LSP) tool (from Claude Code v2.1.280), Bash, Edit, Write, Skill, ToolSearch, Monitor, TaskStop and SendMessage.

  The two slice supervisors dispatch lane agents in the background. A subagent sends no notification when it stops. Thus `scripts/lanes step` tells a supervisor when a lane agent stopped. It reads the done marker that `card-done-check` writes.

  The choice does not change the depth budget: each dispatch counts as one level deeper. Several foreground `Agent` calls in one message still run at the same time. For more information, see rule 5 in "Parallelization rules" in [`README.md`](./README.md#parallelization-rules), and the "Dispatch discipline" section of each dispatcher agent.

## Loops and scheduling over time

A nested tree runs one time for each dispatch. Claude Code has four loop mechanisms. Use one of them to **repeat the tree, run it unattended, or run it until a condition is true**. The facts here come from `code.claude.com/docs`. The four mechanisms are different. Do not mix them up.

The four mechanisms have these properties:

| Mechanism | Runs on | Needs an open session | Next run starts when | Minimum interval |
|-----------|---------|-----------------------|----------------------|------------------|
| `/loop` | your machine | yes | the timer fires | 1 min |
| dynamic `/loop`, paced by Claude | your machine | yes | Claude decides (1 min to 1 hr) | none |
| Routine (`/schedule`) | Anthropic cloud | **no** | cron, the API or a GitHub event | 1 hour (cron) |
| `/goal` | your machine | yes | the previous turn ends. The goal stops when a fast evaluator confirms the condition. | none |

Each mechanism works as follows:

- **`/loop 5m <prompt>`** runs a prompt again when your session is open and idle. The loop belongs to the session, and it comes back on `--resume` within a 7-day time to live (TTL). A session holds a maximum of 50 tasks, and fixed intervals get a deterministic jitter. You can loop a skill: `/loop 20m /review-pr 1234`.

  If you omit the interval, Claude sets the pace itself. It often uses the `Monitor` tool, which streams the output of a background script back, instead of a new prompt. That method does not poll, and it uses fewer tokens.
- **A routine (`/schedule`)** is a saved configuration of a prompt, repos and connectors. It runs in the cloud that Anthropic manages, with your machine off and no session. A 5-field cron (**minimum 1 hour**), an HTTP POST with a bearer token, or a GitHub pull request or release event starts it. It runs by itself. Routines are a research preview.
- **`/goal <condition>`** continues turn by turn until a separate fast evaluator model confirms the condition. Then it clears itself. It does not use time.

### How the loop mechanisms work with the nested tree

Each mechanism has one main use with the tree:

- **A routine can be the top of a Pattern B tree.** Of the four mechanisms, a routine fits the tree most closely. A nightly or weekly cron routine, or a routine that GitHub starts, dispatches `pr-supervisor` or an `epic-supervisor` run over the queued features. Each of those agents fans out its own 3-level tree with no person present. A routine is the only way to run the tree with your machine off.
- **`/goal` can drive a supervisor until its gates pass.** For example, `/goal "build, vet, tests, and lint all pass"` with a supervisor run makes the supervisor continue until the quality gates pass. The evaluator runs in a separate context.
- **`/loop` or `Monitor` can watch the tree during its run.** For example, it can watch CI on the branch that a supervisor pushed. Do not poll for work that the harness tells you about. Use `Monitor` or a GitHub or channel trigger for that work.

Three gotchas apply to loops. On Bedrock, Vertex and Foundry, `/loop` always uses a fixed 10-minute schedule. If you press `Esc` during a wait, Claude Code cancels the next wake-up. Fixed intervals keep the prompt cache warm, but a dynamic loop with `Monitor` uses fewer tokens.

## Related files

These files hold related information:

- [`README.md`](./README.md): the agent roster, model tiers and parallelization rules.
- The manager agents (`epic-supervisor`, `backend-supervisor`, `frontend-supervisor` and `ios-supervisor`): the single source of truth for how the tree batches workers and runs quality gates.
- The `frontend-composition-rules` and `frontend-e2e-rules` skills: the quality gates that the frontend tree enforces at L2 and L3.
