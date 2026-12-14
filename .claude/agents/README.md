# Agent dispatch guide

This guide is a reference for the orchestrator. Before you dispatch parallel agents, read it. It gives the model for each agent and the agents that you can batch.

**Layout: the factory floor.** This repo puts agents into *departments*. The departments are these folders:

- `product/` holds the product requirements document (PRD) skill. It is a skill, not an agent.
- **`engineering/`** holds the plan and spec cell, the shared tools (`code-explorer` and codemod), and the `backend/`, `frontend/` and `ios/` build cells.
- **`qa/`** holds every review agent and every audit agent.
- **`ops/`** holds production debugging.

Claude Code finds agents in all subfolders, and **dispatch uses the `name`**. The folders only organize the files. The floor plan in [Factory floor plan](#factory-floor-plan) shows the departments.

The floor plan shows the three build departments (**backend**, **frontend** and **ios**), the shared engineering orchestration, `qa` and `ops`. In the shared orchestration, main runs `plan-writer` and `plan-critic` through the `feature-flow` skill. All three build departments have one shape. First an architect and a critic gate the plan. Then a department supervisor dispatches workers, runs its own build and test gate, and commits. The supervisors are `backend-supervisor`, `frontend-supervisor` and `ios-supervisor`, and each one holds the `Agent` tool.

`ios-supervisor` is the iOS counterpart to the other two supervisors. You dispatch it directly on the plan, because iOS has no `feature-flow` integration yet. For more information, see [Known limitations for this repo's shape](#known-limitations-for-this-repos-shape).

One structural difference stays: iOS has a hard gate that backend and frontend do not have. This gate is the **foundation barrier**. Before you build a screen that depends on new design-system surface, the surface must pass review and snapshot lock. All three departments can use `pr-supervisor`, which dispatches `code-reviewer`, for an optional sweep before a pull request (PR). For the full agent table, see [iOS roster (native track)](#ios-roster-native-track).

## Harness B: cards, builders and recipes

One ticket is one **card**. A card holds these parts:

- A Shape.
- Its Packages: 1 to 4 Go package directories with tight coupling, or one webapp feature folder.
- A Files write set.
- Mirror code.
- The contract pieces that it uses.
- A Tests table with fixed names.
- An Acceptance table, `| AC | outcome | proven by |`, with one row for each acceptance criterion (AC) reference. A Tests-table test or a `manual:` check proves each row.

Every backend card except `migration` also names a test mirror (`path_test.go#TestFunc`). It lists the fixtures, helpers and mocks in the Tests `helpers` column (`| name | setup | helpers | call | expect |`). The full example card is in `.claude/skills/feature-flow/references/plan-card-format.md`. The ledger records the searches for each card (`scripts/harness/card-report`). The record shows the cards that did not have enough information.

Planning runs research first. `plan-scout` runs map the areas, and `plan-researcher` runs write one research file for each domain and boundary. `plan-writer` then draws the flow map on Opus and splits it into epics, slices and tickets. `plan-card-writer` runs write the cards from the research files. `plan-critic` then spot-checks the cards of one slice against the plan head. It does not do a dry run of the cards.

`backend-builder` and `frontend-builder` replace the 16 former worker agents and `pre-commit`. Each builder loads one section of `backend-build-recipes` or `frontend-build-recipes` for the Shape of the card. The `feature-flow` skill, which main runs, replaces `feature-manager`. The layer targets in `routing.yml` point at the builders.

## Factory floor plan

This diagram shows the departments and the dispatch edges:

```mermaid
flowchart TB
  SKILL["shared-writing-prds skill (product)"] -->|PRD| FM
  ISKILL["ios-writing-prds skill (product)"] -->|PRD| IPW

  subgraph ENG["engineering: shared orchestration"]
    EPIC["epic-supervisor (program mgr)"] -->|N in worktrees| FM["main runs feature-flow"]
    FM --> PS["plan-scout, one for each area (sonnet)"] --> PRR["plan-researcher, one for each domain and boundary (sonnet)"]
    PRR --> PW["plan-writer (opus), flow map and split"] --> PCW["plan-card-writer, up to 4 lean cards each (sonnet)"]
    FM --> PC["plan-critic (sonnet), 2m --view critic spot-check"]
    CE(["code-explorer (shared)"])
    CMS["codemod-supervisor"] --> CMW["codemod-worker"]
  end

  subgraph BACKEND["backend"]
    BS["backend-supervisor (thin)"] --> BW["backend-test-writer, then backend-builder, one lane each (scripts/lanes)"]
  end
  FM --> BS

  subgraph FRONTEND["frontend"]
    FS["frontend-supervisor (thin)"] --> FW["frontend-test-writer, then frontend-builder, one lane each (scripts/lanes)"]
  end
  FM --> FS

  subgraph IOS["ios"]
    IPW["ios-plan-writer"] --> IPC["ios-plan-critic"]
    IPC --> ISUP["ios-supervisor"]
    ISUP -->|foundation barrier first| ISC["ios-* scaffolders"] --> ICR["ios-code-reviewer"]
    ICR --> ITC["ios-test-coverage-check gate"]
    ICE(["ios-code-explorer (shared, ios-only)"])
  end
  IPW -.uses.-> ICE
  ICR -.uses.-> ICE
  ISUP -.uses.-> ICE

  subgraph QA["qa"]
    PRS["pr-supervisor"] --> CR["code-reviewer"] & TA["test-auditor"] & CA["consistency-auditor"] & AA["frontend-a11y-auditor"]
    CR --> LR["backend/frontend-code-reviewer"] --> RC["review-checker"]
    CR --> ICR2["ios-code-reviewer (reviews inline)"]
    TA --> AC["audit-checker"]
    AA --> AYC["frontend-a11y-checker"]
  end

  subgraph OPS["ops"]
    PD["prod-debug"] --> PQ["prod-db-query"] & PL["prod-logs"]
  end

  FM -.uses.-> CE
  PW -.uses.-> CE
  PD -.uses.-> CE
  BACKEND ==>|ship| QA
  FRONTEND ==>|ship| QA
  ITC ==>|ship| QA
  QA ==>|ship| FINISH["finish-branch"]
```

## Model tiers and batching

The repo uses three model tiers:

- **Haiku** for mechanical work that a gate checks: `codemod-worker`, `prod-db-query`, `prod-logs`, and the iOS scaffolders in the "Mechanical scaffolders" table.
- **Sonnet** for all work that needs comprehension or judgment.
- **Opus** for `security-auditor`, `plan-writer` and `ios-plan-writer`.

Harness B pins full model IDs on the agents that it owns. `plan-writer` uses `claude-opus-5-5`. `plan-scout`, `plan-researcher`, `plan-card-writer`, `plan-critic`, the builders, the supervisors and `audit-checker` use `claude-sonnet-5-5`. `plan-critic` only dispatches two `audit-checker`s and merges their findings.

Sonnet turns take about 1.7 s, and Opus turns take about 4.9 s. Thus Sonnet makes `plan-critic` faster with the same checks. The model tier does not decide the batching: **task isolation decides it**.

**The builders run on sonnet, not haiku.** The haiku store, endpoint, migration and error workers do not exist now. Their instructions moved into `backend-build-recipes`, and one sonnet `backend-builder` does a whole card. This harness gets its gains from structure, not from the model tier.

The structure has three parts: cards that fix every choice, a builder that runs its own `scripts/check`, and a supervisor that only dispatches. Supervisors count builders by outcome (done, `CARD GAP`, `FAILED`) for each Shape. The count shows the Shapes that need more detail in their cards.

### Effort tiers

Effort is a second knob, independent of the model tier. The `effort: low|medium|high|xhigh|max` key in the frontmatter of an agent pins the reasoning effort of that subagent. The session default does not change it. For the key, see [the sub-agents frontmatter reference](https://code.claude.com/docs/en/sub-agents.md#supported-frontmatter-fields).

This repo dispatches subagents with the plain `Agent` tool, which has no effort override for each call. For the same reason, `model:` is a static frontmatter field here, not an argument of the `Workflow` tool. Thus `effort:` has the same shape: you set it one time on the agent definition, not at dispatch time.

The three effort tiers follow the model tiers. Mechanical work needs less deliberation, and judgment work gets better results from more deliberation:

| Tier | Agents | Reason |
|------|--------|--------|
| `effort: low` | `codemod-worker`, `prod-db-query`, `prod-logs`, and the iOS haiku scaffolders (`ios-model-scaffold`, `ios-networking-endpoint`, `ios-design-system`, `ios-screen-builder`, `ios-test-writer`, `ios-snapshot-test-writer`, `ios-uitest-writer`) | These agents are the haiku-tier workers. Their work is mechanical. Tests, the build, lint or the build gate of the coordinator check it later. Deliberation costs tokens and gives nothing on a narrow task that a gate checks. |
| *(no field)* | All other agents: supervisors, builders, code editors, orchestrators and `ios-code-reviewer` | These agents get the default effort of the session. This tier is a first slice. A sweep of all sonnet-tier agents is not complete. |
| `effort: high` | `plan-researcher`, `plan-critic`, `backend-debug-helper`, `security-auditor`, `frontend-theme-designer`, `plan-writer`, and their iOS counterparts `ios-plan-critic`, `ios-plan-writer` and `ios-mockups-screen-builder` | These agents do judgment work or adversarial review. Their whole job is to find what a first pass missed. Examples are a plan gap, a root cause, a vulnerability, a contrast or generic-design failure, and a large contract across many domains. |

The same caveat applies as for `model:`, `tools:` and `skills:`. Claude Code reads the roster frontmatter at session start. Thus a new or changed `effort:` value applies only to sessions that start after the change.

### Batchable workers: dispatch in parallel freely

Each of these agents reads a doc and then does a task with a limited scope. Each one changes only its own files. You can dispatch as many as you need in parallel:

| Agent | Reads | Task |
|-------|-------|------|
| `backend-test-writer` | the lane and `backend-build-recipes`, with the testing and error rule skills preloaded | Write the stubs and the failing tests of one backend lane, the cards of a slice that share a package. It checks the tests against the audit checklist and proves them with `scripts/check --red`. It writes no function body. |
| `backend-builder` | the lane and `backend-build-recipes`, with the rule skills preloaded | Build one backend lane: make the tests of the test writer pass, card by card, with `scripts/check`. It does every Shape: migration, store, processor, handler, worker, client, wiring, edit-existing, integration-tests. Later it fixes the review findings of its own lane from the review ledger. `scripts/lanes` starts a lane as soon as the lanes that it depends on are ready. |
| `frontend-test-writer` | the lane and `frontend-build-recipes`, with `frontend-e2e-rules` and `frontend-design-rules` preloaded | Write the TypeScript stubs, MSW scenarios and Playwright specs of one frontend lane, the cards of a slice that share a feature folder or an `e2e` card. It checks the specs against `audit-checklist.md` and proves them with `scripts/check --red` (Biome, `tsc`, `playwright test --list`, no browser). It writes no real UI or hook body. |
| `frontend-builder` | the lane and `frontend-build-recipes`, with `quiet-app` and the rule skills preloaded | Build one frontend lane (one feature folder): contract, page, component, hook, e2e, fe-wiring, edit-existing. Makes the specs and stubs of `frontend-test-writer` work with `scripts/check`, and later fixes review findings from the lane ledger. `scripts/lanes` starts a lane as soon as the lanes that it depends on are ready. |
| `frontend-style-checker` | the quiet token docs (`quiet:DESIGN.md`, `dist/quiet.css`) and the `webapp/docs/` supplement | Validate SCSS against the `--q-*` tokens of quiet. |
| `frontend-theme-designer` | `quiet:DESIGN.md#product-themes`, `docs/design-system-migration.md` §3.2 | Make or refine a quiet product theme. A theme is a `[data-theme]` light and dark pair in `@layer q.themes` that `defineThemes` registers. The agent computes contrast with two standards. They are the Accessible Perceptual Contrast Algorithm (APCA) and Web Content Accessibility Guidelines (WCAG) AA. It checks the theme against an anti-generic checklist. Use one instance for each theme pair. You can batch these instances. For many themes, stage the dispatch, not one flat parallel batch. Then sibling revisions do not see each other, and each critique has its own lens. For details, read "Scaling to many themes" in the agent file. |
| `prod-db-query` | none | Run read-only SQL against the production Relational Database Service (RDS) through an AWS Systems Manager (SSM) port-forward. `prod-debug` dispatches it. |
| `prod-logs` | none | Filter CloudWatch log events from the `prod_log_group` of the product. `prod-debug` dispatches it. |
| `plan-scout` | the Repo Fact Sheet and the `AGENTS.md` of its area | Scout one area for one input document, and write one scout file. The file lists the subdomains touched, the boundaries, the research questions and the questions for the user. Main dispatches one for each area in one batch. |
| `plan-researcher` | layer docs (`STORE.md`, `HANDLERS.md`, `COMPONENT-PATTERNS.md` and others) | Research one subdomain, one component, one boundary or the blast radius, and write one research file. Main dispatches them in waves after the scout wave, from the wide view to the detail. |
| `plan-card-writer` | the research files, the flow map and the split | **Write at most 4 lean cards** into a plan fragment, from the research files and not from the code. Main dispatches one for each batch of the split. |
| `review-checker` | the checklist in its task | Review one file against a checklist. A code reviewer dispatches one for each changed file. |
| `audit-checker` | the criteria in its task | Evaluate one scope (a file, a rule or a dimension) against criteria. The auditors and critics dispatch it. |
| `frontend-a11y-checker` | `webapp/docs/A11Y-PATTERNS.md` | Do a static accessibility audit of one page. `frontend-a11y-auditor` dispatches it. |
| `codemod-worker` | the transform rule in its task | Apply one mechanical transform to an assigned set of files. `codemod-supervisor` dispatches it. |
| `code-explorer` | a question or a scope | Explore the code read-only and return structured findings: symbols, call chains, wiring and blast radius. It is shared. Main (`feature-flow`), `plan-writer`, `prod-debug` and `codemod-supervisor` dispatch it. |

### Orchestrators and judgment agents: run one at a time

These agents coordinate other agents or need a broad understanding of the codebase. Parallel runs waste context and can conflict, so run one at a time:

| Agent | Task |
|-------|------|
| `backend-supervisor` | Thin (sonnet). It runs `scripts/lanes step` and does what each printed line says. Contract lanes go first, then `scripts/contract-probe` and a contracts commit. For each other lane, a `backend-test-writer` writes the failing tests and a `backend-builder` makes them pass. `test-auditor` and `code-reviewer` audit each built lane into a review ledger while other lanes build, and the builder of the lane fixes the critical rows. `scripts/lanes` resumes a failed agent one time. It runs `scripts/gate --changed --integ` one time, then commits with `Ticket:` trailers on the epic branch. `scripts/lanes stamp` then records the lane audits as the review of the slice commit, if each file of the commit is as the auditors left it. It runs `scripts/ship` only when the dispatch says `ship: yes`. `scripts/ship` exits when the test jobs of main finish. |
| `frontend-supervisor` | Thin (sonnet). It runs `scripts/lanes step --name frontend-<SLICE>` and does what each printed line says. Contract lanes go first, then `scripts/contract-probe --web-only` and a contracts commit. For each other lane, a `frontend-test-writer` writes stubs and Playwright specs and a `frontend-builder` builds the UI and hooks. `test-auditor` and `frontend-code-reviewer` audit each built lane into a review ledger while other lanes build, and the builder (or `frontend-test-writer` for an `e2e` lane) fixes critical rows. It runs `scripts/gate frontend` one time (static checks plus changed Playwright specs), commits with `Ticket:` trailers on the epic branch, and records clean lane audits with `scripts/lanes stamp`. Full `npm run test:e2e` and `quiet-audit` remain manual steps for the user. |
| `plan-writer` | (opus) Turn the research files of a PRD or a Change Brief into a plan. Stage `map`: it draws the whole flow in `flow.md` and settles the contract conflicts between the research files. Then it writes `split.md` with the epics, slices and tickets in dependency order. Stage `finish`: it reconciles the cards and runs `scripts/plan-finish`, which runs `scripts/plan-dag`, `scripts/plan-lint --fragments`, `scripts/plan-assemble` and `scripts/plan-lint`. It asks the user through main when a design question is open. |
| `code-reviewer` | Review code across the full stack, the Go backend and the React frontend. |
| `backend-code-reviewer` | Validate Go backend patterns. |
| `frontend-code-reviewer` | Review React 19 and TypeScript components on quiet. It uses the rule skills and `quiet:docs/guidelines/checklist.md`, and the `quiet-app` skill for layout findings. |
| `backend-debug-helper` | Trace execution paths and find root causes. |
| `prod-debug` | Investigate production errors and incorrect database values, with SSM and CloudWatch. |
| `backend-go-specialist` | Give guidance on idiomatic Go and architectural patterns. |
| `plan-critic` | (sonnet) Spot-check one slice in 2 minutes, with `scripts/tickets show --epic <KEY> --view critic`. It checks that the 12 or fewer lean cards match the plan head and the ACs. It does not repeat the checks of `plan-flow-check`, `plan-dag` or `plan-lint`. It returns GO or NEEDS-WORK. |
| `test-auditor` | Audit test quality and coverage, with `audit-checker`s over batches of about 3 test files. |
| `ac-verifier` | (sonnet) Check a built epic in Phase 4, without the plan. It maps each AC of the PRD or brief to a test, runs the test with `scripts/check`, and records the proof with `scripts/tickets prove`. It returns `VERIFIED` or `GAPS`. |
| `consistency-auditor` | Find violations of house rules across the repo, with one `audit-checker` for each rule group and 3 in total. |
| `frontend-a11y-auditor` | Audit accessibility across pages, with one `frontend-a11y-checker` for each page and an optional browser. |
| `codemod-supervisor` | Make a mechanical change across the repo. It discovers the sites, transforms them (with a script or `codemod-worker`s) and verifies the result. |
| `pr-supervisor` | Gate a branch before a PR: fan out `code-reviewer` and the auditors, and return GO or NO-GO. |
| `epic-supervisor` | Manage a Pattern B program: run the `feature-flow` phases for N features in lockstep, with one worktree for each feature. |

### Opus agents: use them sparingly

These tasks need deep expertise. Run one at a time:

| Agent | Task |
|-------|------|
| `security-auditor` | Do a security audit against the Open Worldwide Application Security Project (OWASP) guidance. |

---

## iOS roster (native track)

The iOS agents (`.claude/agents/engineering/ios/`) support the **native-iOS track** (`ios/`, `mockups/`). `ios-supervisor` holds the `Agent` tool and dispatches the scaffolders itself. This shape is the same as for `backend-supervisor` and `frontend-supervisor`, but the `feature-flow` skill does not call `ios-supervisor` yet. For more information, see [Known limitations for this repo's shape](#known-limitations-for-this-repos-shape).

The path-scoped iOS workflow rule, `.claude/rules/ios-workflow.md`, gives the full pipeline. The pipeline steps are the worktree, **Capture** (`ios-writing-prds`), **Architect** (`ios-plan-writer`), **Critic** (`ios-plan-critic`) and **Run** (`ios-supervisor`). The Run step has these phases in order: Phase 0 foundation barrier, stubs, red tests, green, screens, UI tests, gate and finish-branch.

The iOS agents are not in the batchable and orchestrator groups of the backend and frontend. iOS batches by *phase* and by *disjoint files*, and those groups do not fit that method.

### Judgment and orchestration agents for iOS

Run each of these agents individually:

| Agent | Model | Task |
|-------|-------|------|
| `ios-plan-writer` | opus | Write a **contract-level** plan from the docs. The plan holds interfaces, signatures, tokens and components by name, the named mockup, accessibility IDs, acceptance criteria and the phase order. It also makes the tickets in Aijira under the epic of the feature. The plan holds no code bodies. Before it commits to a contract, it dispatches `ios-code-explorer` to resolve the current wiring and call chains. |
| `ios-plan-critic` | sonnet | Before dispatch, review an `ios-plan-writer` plan adversarially and return GO or NEEDS-WORK. It uses two checklists: coverage and contract, and edges and placement. It does up to 2 revision rounds, the same as the backend `plan-critic`, and remaining advisory findings go forward as known risks. It reviews only medium (M) and large (L) plans. Extra-small (XS) and small (S) fast-mode plans skip it. It dispatches `ios-code-explorer` to check the claims of a plan against the code. |
| `ios-supervisor` | sonnet | Run the plan from start to end. It dispatches the scaffolders in phase order: Phase 0 foundation barrier, stubs, red tests, green, screens and UI tests. Then it runs the build and the `ios-test-coverage-check` gate, and it commits. It is the iOS counterpart to `backend-supervisor` and `frontend-supervisor`. |
| `ios-code-explorer` | sonnet | Explore Swift code read-only with SwiftLSP, and return structured findings: symbols, call chains, chrome and component wiring, and blast radius. It is the `ios/` counterpart to the shared `code-explorer`. For an investigation of `ios/AITravel/`, use it, not the generic `Explore` agent or `code-explorer`. It knows the sourcekit-lsp warm-index caveat. `ios-plan-writer`, `ios-plan-critic`, `ios-code-reviewer` and `ios-supervisor` dispatch it. You can also dispatch it directly for research. |

The capture step before `ios-plan-writer` is the `ios-writing-prds` **skill**, not an agent. It is the iOS counterpart to `shared-writing-prds`. It writes the PRD and makes the epic in Aijira, with the key in the PRD header. The epic goes on the same board as the backend epics.

### Mechanical scaffolders (haiku): batch freely on disjoint files

The gates catch errors, so the whole scaffolder tier runs on haiku. This tier includes the two scaffolders that make visual decisions. The design judgment is in the plan and in `mockups/`, not in the model.

The scaffolders and their outputs are these:

| Agent | Model | Reads | Produces |
|-------|-------|-------|----------|
| `ios-model-scaffold` | haiku | `ios/docs/engineering/02-models.md` | A model (reference or leaf value), its `*DTO`, `toDomain()/toDTO()` and a `SampleData+<Domain>` seed |
| `ios-networking-endpoint` | haiku | `ios/docs/engineering/04-networking.md` | One `Requests/<Verb><Name>Request.swift` (`mockResponse(from: seed)`), with no edits to the generic shells |
| `ios-design-system` | haiku | `ios/docs/engineering/05-design-system.md` and the root `CLAUDE.md` | A **semantic** token, modifier or component, ported from `v2/mockups/` and `foundations.css`. Components include chrome pieces such as `TopBar`, `FloatingTabBar` and `CTABar`. |
| `ios-screen-builder` | haiku | `ios/docs/engineering/06-screens.md` and the root `CLAUDE.md` | A screen: a `…View`, a `…Presenter`, a `Route`, a catalog entry, a seeded `#Preview` and accessibility IDs. The view uses real `TopBar`, tab-bar and `CTABar` components and private `@ViewBuilder` sections, with no shared scaffold wrapper. The scaffolder **names its mockup**. |
| `ios-test-writer` | haiku | `ios/docs/engineering/07-testing.md` §3–5 | Functional tests: model methods, commands with rollback, DTO round trip, presenter and codec |
| `ios-snapshot-test-writer` | haiku | `ios/docs/engineering/07-testing.md` §6 | Render-snapshot tests (the lock) |
| `ios-uitest-writer` | haiku | `ios/docs/engineering/07-testing.md` §7 | XCUITest flows against `MockScenario`, with launch-environment injection and an accessibility audit |

### Reviewer and gate for iOS

This agent validates but does not fix:

| Agent | Model | Validates |
|-------|-------|-----------|
| `ios-code-reviewer` | sonnet | It is the **only** iOS review gate. It checks a change against the **engineering** docs. It checks MainActor-default concurrency, and one `@Observable` `AppStore` at the App root with no `.shared` singleton. It also checks semantic tokens only, provider swappability, logic out of views, and four-layer coverage. For a screen, it **also** checks port fidelity to the named mockup and the visual non-negotiables. No separate design or fidelity reviewer exists. If the shape of a symbol changed, it dispatches `ios-code-explorer` for reference-integrity sweeps (§9). |

### Non-iOS agent on the iOS track

This agent works on the mockups, not on Swift:

| Agent | Model | Task |
|-------|-------|------|
| `ios-mockups-screen-builder` | sonnet | Author or audit the HTML and CSS in `mockups/`, the visual single source of truth. `foundations.css` is the token source. The Swift primitives are a 1:1 hand port of it, with parity tests against it. You edit the mockups directly, not through the Swift pipeline. |

### iOS gates and their owners

Each iOS gate has one owner:

| Gate | Owner | When |
|------|-------|------|
| **Foundation barrier** | `ios-code-reviewer` reviews the new design-system surface, and its render snapshots must be green | At the end of Phase 0, only when the wave touched `DesignSystem/`, before any dependent screen |
| **Composition primitives** | `ios-screen-builder` composes them. `ios-code-reviewer` checks that the screen has no hand-rolled chrome or layout. | Every screen |
| **Port fidelity** | `ios-code-reviewer` compares the screen with its named mockup. Then `ios-snapshot-test-writer` locks it. | Every screen |
| **Coverage** | `ios-code-reviewer` and the `ios-test-coverage-check` skill | The commit gate ("green build ≠ done") |

**Parallelization and serialization of shared files.** Obey these two rules:

- Batch the haiku scaffolders on disjoint files. Models, endpoints, tokens, components and screens are new files, so they do not collide on `.pbxproj`.
- Serialize edits to shared files, and dispatch them one at a time. The shared files are a new stored `AppStore` property (`AppStore.swift`), a new catalog section (`ScreenCatalogView.swift`), and each `.pbxproj` change. A `.pbxproj` change is a new Swift Package Manager (SPM) dependency, target or bundled resource. The plan from `ios-plan-writer` identifies these edits.

**Explore Swift before you act.** For a read-only question that finds, traces or maps `ios/` code, dispatch `ios-code-explorer`. Do not use the generic `Explore` agent or the shared `code-explorer`. `ios-code-explorer` knows the sourcekit-lsp warm-index caveat in the next paragraph. With a cold index, it falls back to grep and says so. It does not claim that a symbol is absent.

**Navigate Swift with SwiftLSP first.** For `documentSymbol` and same-file `hover`, use the `LSP` tool. For cross-file `goToDefinition`, `findReferences` and `hover`, run `.claude/scripts/ios/swift-lsp-query.py`, not `Grep` or `Read`. For the script, read the `ios-worktree` command.

The `ios-worktree` command warms a sourcekit-lsp index for each worktree. If `findReferences` or cross-file `goToDefinition` return nothing but `hover` works, the index is stale. Then rebuild (`xcodebuild … build`). Do not work around the stale index with grep.

---

## Available tools and plugins

Use these tools in all work, not only Read, Grep and Bash:

| Tool | When to use |
|------|-------------|
| **Superpowers skills** (`Skill` tool) | Before you start a task, look for a skill that applies. Usually one applies. Key skills: `subagent-driven-development`, `writing-plans`, `using-git-worktrees`, `finishing-a-development-branch`. |
| **LSP** (`LSP` tool) | Navigate Go, TypeScript and Swift code: go-to-definition, find-references and hover types. To trace types or call chains, use it before grep. A background subagent keeps `LSP` (with Bash, Edit, Write, Skill, ToolSearch, Monitor, TaskStop and SendMessage) from Claude Code v2.1.280. This machine runs 2.1.310. Dispatchers still pass `run_in_background: false` to collect every report. For more information, read [Parallelization rules](#parallelization-rules). Over 90 days, about one third of Go LSP calls failed with "no package metadata". The cause was a session outside the worktree of the file, or a file that was new. Run build sessions from inside the worktree. |
| **Worktree code navigation** (`mcp__lsp__*`) | Navigate Go and TypeScript code in a git worktree that is not the start folder of the session, where `LSP` fails. The tools are `lsp_definition`, `lsp_references`, `lsp_hover`, `lsp_document_symbols` and `lsp_workspace_symbols`. Give each tool an absolute path. Each agent with `LSP` in its `tools:` list has them, except the iOS agents. |
| **Browser automation** (`mcp__claude-in-chrome__*`) | Verify frontend changes in a real browser. After `frontend-supervisor` completes, use it to confirm the UI behavior. |
| **Playwright MCP** (`mcp__plugin_playwright_*`) | Control a browser from code for end-to-end verification. |
| **ToolSearch** | In the main session only, find or load deferred tools. No subagent lists it. A subagent uses the tools in its `tools:` list directly. |

---

## Frontmatter conventions

`scripts/harness/agents-frontmatter-check` runs in CI and enforces the first two conventions. The other conventions are house style. The conventions are these:

- **Use only documented fields.** Claude Code ignores an unknown key without a warning, so a misspelled `max_turns` has no effect. The `KNOWN` set of the checker copies the [subagent frontmatter reference](https://code.claude.com/docs/en/sub-agents).
- **An agent with Bash but without Write or Edit carries the `bash-write-guard` hook.** Supervisors, critics, reviewers and auditors hold `Bash` for gates, git and read-only probes. They must not write repo files through the shell. Each one has a frontmatter `hooks: PreToolUse` block that runs `.claude/hooks/guards/bash-write-guard.py`.

  The guard denies redirection, `tee`, `sed -i`, `patch` and inline python, node or ruby writes into the repo. TMPDIR and the scratchpad stay writable. Frontmatter hooks run only after the user accepts the workspace-trust dialog for the folder. `.claude/settings.json` runs the same guard for every session and agent. Thus agents that hold Write and Edit use those tools, not the shell.
- **Builders are the one exception with Bash and Write.** `backend-test-writer`, `backend-builder`, `frontend-test-writer` and `frontend-builder` hold `Bash`, `Write` and `Edit`, so they carry no `bash-write-guard`. Three frontmatter hooks set their limits:
  - `builder-bash-guard.py` allows only `scripts/card-start`, `scripts/check`, `scripts/pattern-lint`, `scripts/next-migration`, `scripts/plan-section`, `scripts/tickets show`, `go generate`, read-only git and read-only search. Read-only search is `grep`, `rg`, `ls`, `wc`, and `find` without `-exec` or `-delete`.
  - `write-scope-guard.py --scope card` denies a write outside the card. It allows any file directly in a card package, and the whole subtree of a `webapp/` package. It also allows `testdata/` in a card package, the `## Files` and `## Extra files` of the card, and a listed migration with a new version number. A `migrations` package allows only its listed migrations.
  - `card-done-check.py` runs `scripts/check` on every package of the card at stop. It blocks the stop if a check is red.
- **The planning workers write only planning files.** `plan-scout`, `plan-researcher` and `plan-card-writer` hold `Write`, so each one writes its own file in parallel and `plan-writer` does not type it again. A second frontmatter hook, `write-scope-guard.py --scope fragments`, denies each write outside `docs/plans/.fragments/` and `docs/plans/.research/`.
- **Leaf checkers have limits and a small context.** `audit-checker`, `review-checker` and `frontend-a11y-checker` get their whole brief from the dispatch prompt. Thus they set `omitClaudeMd: true`, which keeps the root instructions out of their context. They also set `maxTurns: 60`, so a checker that runs too long returns partial output and does not use up the budget of the parent.
- **Builders and `code-explorer` also skip the root instructions.** They also set `omitClaudeMd: true`. The root `CLAUDE.md`, `AGENTS.md` and the memory index hold about 30k characters of dispatch and session rules that these agents never use. Each builder writes those files to the cache again, because its card key and git status come before them. Package `CLAUDE.md` files and path-scoped rules still load when the agent reads files there. Each builder preloads its build-recipes skill and reads one `references/shapes/<shape>.md` file for its card.
- **Agents that skip the root instructions carry the writing rule in their own file.** `AGENTS.md` § Writing (ASD-STE100 Issue 9) does not get to an `omitClaudeMd: true` agent. Each of those agents has a one-line summary of the rule in its own file. If you add `omitClaudeMd: true` to an agent, add that line.
- **`Agent(type, …)` lists record intent, and Claude Code does not enforce them.** In a subagent definition, Claude Code ignores the type list. The list restricts only an agent that runs as the main thread with `claude --agent`. `agent-routing-guard` blocks a dispatch that is not on a route.
- **Depth.** The chain from `epic-supervisor` to a supervisor to a builder is three levels. `settings.base.json` sets the limit to 5 levels below main. Thus the reviewers of a supervisor that ships also fit.
- **Keep `Grep` and `Glob` out of `tools:`, because neither tool exists in this Claude Code build.** Agents search with `grep`, `rg` and `find` through Bash. An agent that holds Bash but not Write or Edit carries the `bash-write-guard` hook. `review-checker` holds only `Read` and `LSP`, because its dispatch prompt names the one file that it reviews.
- **Use the `color` of the department.** Backend is blue, frontend is cyan, iOS is orange, plan and shared engineering are green, QA is purple, and ops is red.
- **Keep `isolation: worktree` out of frontmatter.** `epic-supervisor` passes it for each dispatch. In the frontmatter of a feature-level agent, it makes single-feature runs branch from the default branch. Those runs then lose the uncommitted PRD in the worktree of the caller.
- **Keep the frontmatter valid strict YAML.** Quote a `description` that contains `: `. Nested fields such as `hooks:` need a real parse.

---

## Parallelization rules

Obey these rules when you dispatch agents:

1. **Batch the batchable workers.** They read docs and then write their own files, so they do not conflict. Dispatch as many as you need in one batch of `Agent` tool calls. File isolation decides the batching, not the model tier.
2. **Run orchestrators and judgment agents one at a time.** They explore the codebase broadly. Parallel runs waste context and can conflict.
3. **Run opus (`security-auditor`) alone.** It is expensive, so run only one at a time.
4. **For mixed work, dispatch all batchable workers first in one batch.** Then run the orchestrator and judgment agents one after another.
5. **Dispatch subagents in the foreground (`run_in_background: false`).** This rule does not conflict with batching. A background subagent keeps `LSP` (from Claude Code v2.1.280), so the reason is not tool access. In the foreground, the parent turn waits and collects every result before it continues.

   It does not leave children that it cannot track. "Batch" and "foreground" are independent: several `Agent` calls in one message run in parallel. Every supervisor, critic and reviewer that dispatches agents has a "Dispatch discipline" section about this rule. If a dispatcher has no such section, fix it as a bug.

## Known limitations for this repo's shape

The repo has these known limitations:

- **Executor choice.** The `feature-flow` skill and `epic-supervisor` dispatch both supervisors for full-stack features. For backend-only work, use `plan-writer`, then `plan-critic`, then `backend-supervisor`. For frontend-only work, use the same pattern with `frontend-supervisor`.
- **`ios-supervisor` has no `feature-flow` integration.** Unlike `backend-supervisor` and `frontend-supervisor`, no flow dispatches `ios-supervisor` as part of a full-stack feature. `ios-plan-writer` and `ios-plan-critic` gate the plan, and then you dispatch `ios-supervisor` directly. A feature that spans backend and iOS has **two separate epics** (see `ios-writing-prds`), not one `feature-flow` feature.
- **`ios-supervisor` runs `.claude/scripts/ios/ios-gate-check.sh` as a hard gate, not as an optional check.** `verify-writes` finds a scaffolder that wrote to the main checkout and not to its worktree. `parse-test-log` finds the false failure from the trailing banner of `XCTSkip`.

## Docs reference

Backend builders read these docs in `services/core/docs/`:

| Doc | Contents |
|-----|----------|
| `ARCHITECTURE.md` | Directory structure, naming, imports, dependency injection, context |
| `ERROR-HANDLING.md` | Two-tier pattern, apierrors functions, handleError |
| `STORE.md` | sqlx patterns, nil-slice rule, soft deletes, migrations |
| `TESTING.md` | Three test levels, table-driven rules, test runs |
| `CONFIGURATION.md` | Environment variables, build commands, Docker, security |
| `HANDLERS.md` | Request and response structs, handler and processor templates, routing |
| `KAFKA.md` | Consumer table, producer profiles, producer and worker conventions, how to add a consumer |
| `KAFKA_SETUP.md` | Topics, environment variables, groups, local development, cutover |

Frontend agents read three sources. The first is the quiet docs in `webapp/vendor/quiet/` (`DESIGN.md` and `docs/guidelines/`). The second is the `quiet-app` skill of quiet, which is the `quiet` plugin in `.claude/skills/quiet/` that quiet sync puts there. The third is the template supplement in `webapp/docs/`. A citation of a quiet doc has the form `quiet:<package-root path>#<anchor>`, for example `quiet:docs/guidelines/spacing.md#job-tokens`. These docs exist only after `npm install` in `webapp/`.

The `webapp/docs/` folder holds these docs:

| Doc | Contents |
|-----|----------|
| `ARCHITECTURE.md` | Feature module structure, routes, hooks, API layer, contexts |
| `COMPONENT-PATTERNS.md` | React 19 patterns, SCSS template, Storybook template |
| `REACT19-PATTERNS.md` | New APIs, deprecated patterns, test patterns |
| `PATTERNS.md` | Page composition: shell, heading, section, rhythm of the empty state |
| `PAGE-TEMPLATES.md` | Scaffolds to copy for 4 page shapes |
| `TESTING-PATTERNS.md` | Playwright and Mock Service Worker (MSW) patterns, with no Vitest runner |

iOS agents read `ios/docs/engineering/` for how the app is **built**. For how it **looks**, they read `ios/design-docs/`, the named fidelity target in `mockups/`, and the [iOS roster](#ios-roster-native-track). In `ios/design-docs/`, the visual non-negotiables are in `00-overview.md` and the J-rules are in `06-judgment.md`.

The iOS doc sources are these:

| Doc | Contents |
|-----|----------|
| `ios/docs/engineering/00-overview.md` to `09-ui-e2e-testing.md` | Architecture, models, store, networking, the design-system port, screens, the four-layer test pyramid |
| The `ios-*-rules` skills (`ios-architecture-rules`, `ios-models-networking-rules`, `ios-design-system-rules`, `ios-screens-rules`, `ios-testing-rules`) | Short checklists with rule IDs over the same doc tree. For the agents that use them, see the [iOS roster](#ios-roster-native-track). |

A violation needs a written entry in `ios/decisions.md`. The file is append-only: a new entry supersedes an old one, and nobody edits an old entry, so the file keeps the full history.
