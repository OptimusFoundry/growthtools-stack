# Meerkat monorepo

Meerkat (repo name Growth Tools) is a social media tool for solo founders. It watches a founder's GitHub repos, records a video of each change worth announcing, drafts the post with AI, and publishes it to X, LinkedIn, BlueSky, Facebook, Instagram, Threads, TikTok and Pinterest.

This repo ships three deployables: a **Go backend** (`services/core/`), a **React web app** (`webapp/`) and a **Node capture worker** (`capture-worker/`).

This file is the project guide for any coding agent. `CLAUDE.md` imports this file and adds the Claude Code workflow: agent dispatch, skills and hooks.

`scripts/harness/harness-sync` generates this file from two sources: `templates/AGENTS.md` in foundry-harness and `.harness/content/` in this repo. The next sync overwrites an edit to this file. To change the product text, edit `.harness/content/`. To change other text, edit foundry-harness.

This file uses these project terms:

- A tech plan is the build plan of a feature. Each ticket of a tech plan is a card.
- A slice is the backend part or the frontend part of a tech plan.
- A supervisor is the agent that builds one slice. It dispatches one builder agent for each card.

## Repository structure

```
growth-tools/
├── services/core/       # Go API and background workers; the Go module is `meerkat/services/core`
├── platform/            # Shared Go infra; the Go module is `meerkat/platform`
├── go.work              # Joins `platform/` and `services/core/`
├── database/            # Flyway migrations and the migrator image
├── webapp/              # Vite + React 19 + TanStack Router SPA
├── capture-worker/      # Node worker that records product videos with Playwright
├── docs/                # PRD, tracker, platform API research, briefs, specs and plans
├── .harness/            # This product's part of the agent harness
├── .github/workflows/   # One build and deploy workflow for each deployable
└── .claude/             # Agents, skills, hooks and settings, written by harness-sync
```

The backend was in `base-server/` until December 2026. Older plans and briefs still use that path.

## Codebase docs

- **Go backend conventions:** [services/core/AGENTS.md](services/core/AGENTS.md)
- **Shared Go module conventions:** [platform/AGENTS.md](platform/AGENTS.md)
- **React frontend conventions:** [webapp/AGENTS.md](webapp/AGENTS.md)
- **UI design language (authoritative for any frontend change):** quiet (`@optimusfoundry/quiet`) ships its docs in `webapp/vendor/quiet/DESIGN.md` and `webapp/vendor/quiet/docs/guidelines/`. The app uses the built-in `foundry` and `foundry-dark` themes. Template-only patterns are in [webapp/docs/TEMPLATE-PATTERNS.md](webapp/docs/TEMPLATE-PATTERNS.md).
- **Product docs:** [docs/PRD.md](docs/PRD.md), and [docs/platform-apis/](docs/platform-apis/) for the API of each social platform.
- **Move to saas-template 2.0:** [the design](docs/superpowers/specs/2026-12-14-template-v2-migration-design.md) lists the seven steps and their order.
- **Commit message convention:** [COMMITS.md](COMMITS.md). Run `./.githooks/install.sh` one time for each clone.

## Build and test gate

`scripts/gate [SCOPE|all] [--full]` runs the same steps as CI. It returns a verdict and only the lines that fail. `scripts/gate --help` lists the scopes of this repo.

- To build or test, run `scripts/gate`. Do not pipe build or test output through `tail` by hand, because the gate output is shorter and complete.
- Run the gate one time for each slice, without `--full`. Leave `--full` to a person, because it starts the Docker test stack.
- For a backend slice, run `scripts/gate --changed --integ` with no scope. The gate finds each scope that the branch changes and tests only the affected packages.
- In a builder, run `scripts/check` on the packages of the card.
- To test harness tooling, run its selftest in `scripts/selftest/`, for example `scripts/selftest/tickets-selftest`. Do not build fixture repos by hand, because each selftest builds its own fixtures. To run every selftest and harness check, run `scripts/harness-tests`.
- Before you send a tech plan to review, run `scripts/plan-lint <plan>`, where `<plan>` is the plan path. The plan must pass.
- If `scripts/harness/harness-sync --check` fails, a harness file here differs from the pinned foundry-harness version. Fix the file in foundry-harness, then sync.

After a merge, the full suite runs on `main`. `scripts/ship` merges the pull request (PR) and waits for its test jobs, not for the deploy. `.harness/gate.json` holds the scopes and the steps, copied from the CI workflows of this repo. `scripts/ci/gate-sync-check` fails when the two differ. If the gate skips every step, it reports `NOTHING RAN` and exits 2, not a pass.

## Commands

### Backend (`services/core/`, `database/`)

- **Stack:** Go, Gin, sqlx, PostgreSQL, Kafka
- **Architecture:** Handler → Processor → Store, with constructor injection
- **Build:** `cd services/core && go build ./...`
- **Unit tests:** `cd services/core && go test -short ./...`
- **All tests:** `cd services/core && make test` starts an isolated test stack
- **Run locally:** `cd services/core && make dev-up && make dev-run`. The server reads `services/core/env.local`, which is not in git.
- **Migrations:** `database/migrations/`

### Frontend (`webapp/`)

- **Stack:** React 19, Vite, TypeScript (strict), TanStack Router, quiet, SCSS Modules
- **Build:** `cd webapp && npm run build`
- **Lint:** `cd webapp && npm run lint && npm run lint:scss && npm run quiet:check`
- **Run locally:** `cd webapp && npm run dev` (port 3000)

### Capture worker (`capture-worker/`)

- **Stack:** Node 22, TypeScript, Playwright, kafkajs
- **Type check:** `cd capture-worker && npm run typecheck`

## Key conventions

- **Branches:** Make each change in a git worktree, not on `main`. A worktree keeps the change apart from the work of other sessions.
- **Commits:** Each subject has the form `<type>(<KEY>): <subject>`, for example `feat(MEER-123): add run export`. The commit-msg hook refuses any other subject. Before you write a commit, read `COMMITS.md`.
- **Pull requests:** A PR merges only through `scripts/ship`, as one squash commit. The PR title has the same form as a commit subject. `scripts/ship` adds a `Ticket:` line for each ticket in the branch.
- **Tickets:** Tickets live in Aijira, the ticket tracker of this product. Each ticket has a key such as `MEER-12`. Change tickets only with `scripts/tickets`. Before you work on a ticket, claim it with `scripts/tickets claim <KEY>`, also outside a supervisor. A `Ticket: <KEY>` trailer line closes a ticket. Write one line for each ticket.
- **Ticket files:** Do not create tracker, roadmap or ticket files in the repo. Put the work in Aijira with `scripts/tickets`, because a file copy goes out of date.
- **Code comments:** Write a comment only to explain why. A comment states a decision, a constraint, a workaround or a gotcha that the code does not show. Clear names and structure are the documentation. Do not write a comment that repeats the code, such as a narration or a doc block on a field. Some existing files have too many comments. Do not copy them, because the house standard is few comments.

## Product conventions

- **Frontend:** Use quiet components and `--q-*` tokens, SCSS modules, no barrel exports, no `any`, no inline styles.
- **Backend:** Use `apierrors` for all HTTP errors, pass the context through every call, soft delete with `deleted_at`, use UUID primary keys and parameterized SQL.
- **Both:** Constructor-based injection, structured logging, no secrets in code.
- **Go imports:** The module is `meerkat/services/core`, so imports start with `meerkat/services/core/internal/`. Code that only core uses is in `services/core/internal/infra/`. Generic code that every service needs is in `platform/`, the Go module `meerkat/platform`. It imports nothing from `services/`. The file `go.work` joins the two modules, and the image build uses `GOWORK=off`.
- **Deploys:** A push to `main` deploys to production. The path filters in `.github/workflows/` choose which deployables.
- **Commit types matter:** Meerkat's own commit classifier reads the message and the diff of each commit in a watched repo to decide if it gets a video and a post. This repo follows the same convention. Use `feat`, `fix` and `perf` only for changes that users see.
- **Generated mocks:** If a `mocks_test.go` file starts with `Code generated by MockGen`, never edit it by hand. Run `go generate`. The mocks in `internal/workers/` and some processor packages have no generated header.
- **No iOS app:** The harness ships iOS agents and skills. They do not apply to this repo.

## Writing

Write mostly in ASD-STE100 style, with flowing prose where ideas connect. ASD-STE100 is Simplified Technical English (STE), Issue 9. This rule applies to every agent.

The style applies to these texts:

- Messages to the user
- Briefs to subagents and reports from subagents
- Aijira ticket text
- Commit message bodies and PR descriptions
- Repo docs: product requirements documents (PRDs), briefs, plans and guides

The style does not apply to code, identifiers, commands, paths, quoted output or table cells that hold data. A fixed reply format, such as `DONE KEY` or a findings line, keeps its format. The style applies to the words inside it. A commit subject follows the format in `COMMITS.md`.

In this style:

- Use the present, past and future tenses, with no perfect or progressive forms. Use the active voice. Write each instruction in the imperative.
- Give each word one meaning and one part of speech.
- Keep noun clusters short. If a technical name is long, use the full name.
- Keep `the`, `a` and `an`. Do not drop words to make a sentence shorter, because the reader then must guess the missing words.
- Put the condition first, then the command: "If the gate fails, read the lines that fail."
- If a sentence holds a series of items or steps, write a vertical list.
- Write literally. Do not use idioms, figures of speech or praise words. State each result as a fact, and say what failed or what you skipped.

If a style rule makes a sentence less clear or less accurate, keep the sentence clear and accurate.
