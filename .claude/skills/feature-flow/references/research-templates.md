# Research templates

This file holds the template of each planning deliverable that comes before the cards. `plan-scout`, `plan-researcher` and `plan-writer` copy the template for their file and fill it. `scripts/plan-flow-check` parses these tables, so keep each heading and each table header exactly as shown.

Paths in this file are relative to the repository root. Every file is under `docs/plans/.research/<slug>/`. The slug is the folder name of one plan, and the main session picks it.

## Contents

- Rules for every file
- Levels
- Scout file
- Domain file
- Boundary file
- Blast radius file
- Flow map
- Split
- Questions and answers

## Rules for every file

- At the start, write the file with `Status: in-progress` and every heading. Fill it as you work. A run that stops early then leaves its facts on disk.
- Set `Status: done` as your last write.
- Put `## Summary` first. The next reader can stop after it.
- Give each fact a location: `path:line`, `path#Symbol` or a section of another research file.
- Keep each table and its columns. If a table has no rows, write one row with `none` in the first cell.
- Do not change an ID that you wrote, because scripts join the files on the IDs.
- A domain is one service under `services/`, or one of `contracts`, `platform`, `database`, `webapp`, `ios` or `infra`. Write the domain name the same way in every file, for example `core` for `services/core`.
- A subdomain is one feature package, or one group of packages that work together, inside a domain. Write it as `<domain>/<subdomain>`, for example `core/runs` for `services/core/internal/runs`. Data crosses between two subdomains of one domain in the same way as between two domains, so list it too.
- In a file name, write `.` in place of `/`, for example `domain-core.runs.md`.
- A data name is a short stable name for one piece of data that crosses a boundary, for example `run.claimed`. If the boundary list in your brief already names the data, use that name.
- If no document and no code answers a question, write it as a question for the user. Do not decide a product question yourself, because the user owns it.
- Draw each diagram in Mermaid.

## Levels

Research goes from the wide view to the detail, one wave for each level. Each level names the parts that the next level researches.

| Level | Who | Scope | Names the next level in |
|---|---|---|---|
| 1 | `plan-scout` | one area: a service, or `contracts`, `platform`, `database`, `webapp`, `ios` or `infra` | `## Domains touched`: the subdomains |
| 2 | `plan-researcher` | one subdomain, such as `core/runs` | `## Go deeper`: the components |
| 3 and lower | `plan-researcher` | one component, such as `core/runs/claim`, then one part of it | `## Go deeper`, until no part is left |

A part needs no lower level when one researcher can list every change in it with its file and line. Each name adds one step to the name above it: `core`, `core/runs`, `core/runs/claim`. A file at a lower level holds the detail. The file above it keeps the overview and does not repeat the detail.

## Scout file

Path: `scout-<area>.md`, or `scout-<area>-<part>.md` when several scouts share a large area. One scout owns one area or one part of it.

````markdown
# Scout: <area>
Status: in-progress

## Summary
<3 lines or fewer: what this area is, and how the input document touches it>

## Domains touched
| Domain | Folder | Why the work touches it | Size |
|---|---|---|---|
| core/loop | services/core/internal/loop | the loop moves out of this service | L |
| core/runs | services/core/internal/runs | core keeps the run lifecycle | M |

## Boundaries
| ID | From | To | Data name | Crosses today | Location |
|---|---|---|---|---|---|
| B1 | core | runtime | run.claimed | yes | services/core/internal/runs/claim.go:41 |

## Research questions
| ID | Question | Domain or boundary | Start at |
|---|---|---|---|
| Q1 | Which packages of the loop read a core store directly? | core | services/core/internal/loop |

## Questions for the user
| ID | Question | Why the code cannot answer it | Blocks |
|---|---|---|---|
| U1 | Can work in flight fail at the cut-over? | the brief names no rule | Q1 |

## Not touched
- <domain>: <reason>
````

Write one row for each subdomain that the work touches, not one row for the whole domain. Size is S, M or L: your estimate of the work in that subdomain.

## Domain file

Path: `domain-<name>.md`, with the subdomain in the name when the researcher owns a subdomain, for example `domain-core.runs.md`. A researcher owns one domain or one subdomain, from start to finish. It owns only its side of each boundary. The title line names the domain or the subdomain, for example `# Domain: core/runs`.

````markdown
# Domain: <name>
Status: in-progress
Answers: <research question IDs, with the scout file of each>

## Summary
<5 lines or fewer: what changes in this domain, and the largest risk>

## Current state
| What | Location | Note |
|---|---|---|

## Changes
| ID | Change | Kind | Packages | Depends on |
|---|---|---|---|---|
| C1 | Add the run lifecycle endpoints | new | services/core/internal/runtimebridge | C2, runtime:C1 |

## Data in
| ID | Data name | Fields and types | From | Needed by |
|---|---|---|---|---|
| IN1 | run.step.saved | run_id uuid, step int, saved_at timestamp | runtime | C1 |

## Data out
| ID | Data name | Fields and types | To | Produced by |
|---|---|---|---|---|
| OUT1 | run.claimed | run_id uuid, claim_token string, expires_at timestamp | runtime | C1 |

## Storage
| Table or topic | Owner | Change | Migration |
|---|---|---|---|

## Tests and fixtures
| File | Kind | Change |
|---|---|---|

## Flow
```mermaid
flowchart LR
```

## Go deeper
| ID | Part | Why | Start at |
|---|---|---|---|
| D1 | core/runs/claim | the claim query has four callers and two lock modes | services/core/internal/runs/claim.go |

## Exemplars
| Change | Closest existing code |
|---|---|
| C1 | services/core/internal/toolsbridge/handler.go#Handler |

## Questions for the user
| ID | Question | Options in the code | Blocks |
|---|---|---|---|

## Assumptions
- <an assumption that you made because no answer exists>
````

For a domain, a subdomain or a component, find these items:

- Every change that your part needs for the whole input document, not only for the first step.
- For each change: its packages, what it depends on, and the closest existing code.
- The data in, the data out and the storage.
- The tests and the fixtures that the changes touch.
- Each mechanism that the codebase already has, such as the logger or the test harness. Reuse it, because a second instance drifts.

Notes on the tables:

- Kind is `new`, `edit`, `move` or `delete`.
- In `Depends on`, name a change of another domain as `<domain>:<ID>`.
- In `Data in` and `Data out`, state what data must cross, with its fields and types. Do not state how the other domain sends or stores it. The owner of that domain decides that.
- In `Tests and fixtures`, Kind is `unit`, `store`, `integration`, `e2e`, `fake` or `fixture`.
- In `Go deeper`, write one row for each part that you did not research to the level of file and line. Name it `<your name>/<part>`. Write no `## Changes` row for that part, because the researcher of the next level writes them.

## Boundary file

Path: `boundary-<from>-<to>.md`, for example `boundary-core.runs-runtime.worker.md`. One researcher owns one crossing between two domains or two subdomains. Two subdomains of one domain can have a boundary file too.

````markdown
# Boundary: <from> to <to>
Status: in-progress

## Summary
<3 lines or fewer>

## Flows
| ID | Data name | Fields and types | Direction | Trigger | Mode | Today |
|---|---|---|---|---|---|---|
| F1 | run.claimed | run_id uuid, claim_token string, expires_at timestamp | core to runtime | runtime asks for work | sync | new |

## Rules
| Rule | Value | Source |
|---|---|---|
| Error and status mapping | | |
| Timeout and retry budget | | |
| Payload and stream limits | | |
| Auth, trace and test-environment propagation | | |
| Shutdown order and drain budget | | |

## Failure cases
| Case | What each side does |
|---|---|

## Deploy order
<which side ships first, and why>

## Sequence
```mermaid
sequenceDiagram
```

## Questions for the user
| ID | Question | Options | Blocks |
|---|---|---|---|
````

For a boundary, find these items:

- Each flow of data across the boundary, in both directions.
- A concrete value and a source for each of the five rules.
- The failure cases and the deploy order.

Notes on the tables:

- Mode is `sync` or `async`. Today is a `path:line` location, or `new`.
- The five rows of `## Rules` are the five boundary items of `plan-card-format.md`. Give each one a concrete value and its source.

## Blast radius file

Path: `blast-radius.md`, or `blast-radius-<part>.md` when several researchers share the symbols. One researcher finds everything that breaks when its symbols move, change or go away.

````markdown
# Blast radius
Status: in-progress

## Summary
<3 lines or fewer: the count of callers, tests, fakes and CI files that the work affects>

## Symbols
| Symbol | Today | Change | Source |
|---|---|---|---|

## Callers
| Symbol | File | Kind | Action |
|---|---|---|---|

## Fakes and fixtures
| File | Used by | Change |
|---|---|---|

## Build and CI
| File | Change |
|---|---|

## Not covered
- <what the language server and the search did not see>
````

For the blast radius, find these items:

- Each symbol that a scout file or the input document marks as moved, changed or deleted.
- Every caller of each symbol. Search `services/`, `tests/`, `scripts/`, `.github/` and `webapp/e2e/` too, because the language server misses some of them.
- The fakes, the fixtures and the CI files.

In `Callers`, Kind is `code`, `test`, `script`, `ci` or `e2e`. Action is `update`, `delete` or `unchanged: <reason>`.

## Flow map

Path: `flow.md`. `plan-writer` writes it from the research files. The whole flow comes first, then each sub-component.

````markdown
# Flow map: <title>
Version: 1
Inputs: <the research files that you read>

## Whole flow
```mermaid
flowchart LR
  N1[core: run lifecycle] -- E1: run.claimed --> N2[runtime: worker]
```

## Nodes
| ID | Component | Domain | State | Source |
|---|---|---|---|---|
| N1 | run lifecycle | core | changed | domain-core.md#Changes C1 |

## Edges
| ID | From | To | Data name | Fields and types | Source |
|---|---|---|---|---|---|
| E1 | N1 | N2 | run.claimed | run_id uuid, claim_token string, expires_at timestamp | domain-core.md OUT1, domain-runtime.md IN2 |

## Conflicts settled
| Conflict | First file says | Second file says | Decision | Reason |
|---|---|---|---|---|

## Sub-components
### N1: run lifecycle
```mermaid
flowchart TD
```

## Acceptance map
| AC | Nodes and edges |
|---|---|
| AC1 | N2, E1 |

## Open questions
| ID | Question | Blocks |
|---|---|---|
````

- State is `new`, `changed`, `deleted` or `existing`. A node or an edge with the state `existing` needs no ticket.
- Each edge names the data that it carries. Take the fields and types from the decision that you made, not from one side only.
- After the split exists, increase `Version` each time the flow changes.

## Split

Path: `split.md`. `plan-writer` writes it from the flow map.

````markdown
# Split: <title>
Flow map version: 1

## Epics
| Epic | Key | Goal | Depends on | Ships |
|---|---|---|---|---|
| E-A | AGW-3274 | The loop runs as its own worker | none | one pull request |

## Tickets
| ID | Epic | Slice | Layer | Title | Shape | Packages | Builds | Depends-on | AC refs | Sources | Batch |
|---|---|---|---|---|---|---|---|---|---|---|---|
| B1 | E-A | S1 | db | Store: run claim columns | migration | database/migrations | N1 | none | AC2 | domain-core.md#Storage | 1 |

## Waves
<the output of `scripts/plan-dag`, pasted as it prints>

## Gates
| Gate | Owner | Blocks |
|---|---|---|
````

- `Key` is the key of the epic in Aijira, the ticket tracker. The first epic uses the key in the header of the input document.
- `Builds` lists the node and edge IDs of the flow map that the ticket builds.
- `Sources` lists the research file sections that hold the facts for the card.
- `Batch` is the number of the card writer that writes the card. Give each batch 4 tickets or fewer, from one epic and one domain where possible.
- In `Gates`, Owner is `human` or `infra`.

## Questions and answers

Path: `answers.md`. The main session writes it each time the user answers a batch of questions. Every later agent reads it before it writes a question.

```markdown
# Answers

| ID | Question | Answer | Date |
|---|---|---|---|
| scout-core.md U1 | Can work in flight fail at the cut-over? | Yes. | 2026-12-11 |
```
