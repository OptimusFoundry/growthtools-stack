# Table owners — Tech Plan

**Epic:** MEER-70   **Brief:** docs/briefs/2026-12-14-table-owners-and-docs.md   **Scope:** backend

`database/owners.yml` names `core` as the owner of all 32 tables of the migrated schema. Two tests, copied from the `saas-template` repo, keep the file true. `TestOwners` compares it with the schema, and `TestOwnerWrites` compares it with the SQL in the Go source. No production code, migration or workflow changes. One card ships in one slice.

## Shared contract

### Entities

**`database/owners.yml`.** This is the full text of the file. The table list comes from the test database of this worktree at migration V0059, not from a search of the migrations.

```yaml
# The owning service of each table. Only the owner writes the table.
# A migration that creates a table adds its row here in the same PR.
services:
  - core
tables:
  accounts: core
  ai_conversations: core
  ai_messages: core
  blog_posts: core
  conversations: core
  email_auth: core
  features: core
  github_commits: core
  github_connections: core
  github_events: core
  github_repos: core
  limits: core
  media: core
  messages: core
  oauth_auth: core
  outbox: core
  payment_method: core
  plan_feature_limits: core
  platform_connections: core
  platform_posts: core
  post_analytics: core
  posts: core
  prices: core
  products: core
  showcase_jobs: core
  site_publish_targets: core
  subscriptions: core
  team_members: core
  usage_logs: core
  user_auth: core
  users: core
  voice_profiles: core
packages:
  services/core/internal/infra/store: core
  services/core/cmd/catalog-sync: core
column_writes:
dynamic_writes:
```

- `packages` names each directory whose Go source holds SQL writes, with the service that it writes for. `services/core/cmd/catalog-sync` needs its row: `main.go` has 9 write statements on `products`, `prices`, `features`, `limits` and `plan_feature_limits`.
- `column_writes` and `dynamic_writes` stay empty. This repo has no second service and no write with a computed table name. The bare keys are valid for `yaml.v3`, for `scripts/lib/affected.py` and for the subset reader of `scripts/plan-recon`.

**Red stub of `database/owners.yml`.** The red stage uses this text in place of the full text. It breaks each rule of the two tests, so each named test fails on an assertion. This is the proof that the tests can fail, and it leaves no change behind.

```yaml
services:
  - core
tables:
  not_a_table: nobody
packages:
  services/core/internal/infra/ownerlint: core
column_writes:
dynamic_writes:
  services/core/internal/infra/store/db.go#none: "stub"
```

**What the write scanner reads.** It parses each non-test `.go` file under `services/core/internal` and `services/core/cmd`. It does not read `services/core/tests` or `platform`. It finds only upper-case SQL keywords, and no lower-case SQL write exists in those two folders today.

### Endpoints
No endpoint changes.

### Errors
No error of the product changes. The failure texts of the two tests are the texts of the template.

### Callers
- `services/core/internal/infra/store/test_helpers_test.go` unchanged: `SetupTestStore` already has the form that the test needs
- `services/core/internal/infra/store/db.go` unchanged: `GetDB` already returns the `*sqlx.DB`
- `services/core/cmd/catalog-sync/main.go` unchanged: its row in `packages` covers its SQL
- `services/core/go.mod` unchanged: `gopkg.in/yaml.v3` is a direct dependency
- `scripts/lib/affected.py` unchanged: it reads the 32 rows
- `scripts/plan-recon` unchanged: its reader accepts the file, with the two empty sections
- `.github/workflows/meerkat-server.yml` unchanged: the unit step runs `./...` with `-short`, and the store step runs `./internal/infra/store/...` without it

### Steps outside the cards

1. The supervisor starts the test stack before the red check and the green check, because `TestOwners` reads the schema.
2. After the build, main compares both test files with the template by `diff`. `owners_test.go` must be identical. `owner_writes_test.go` must differ in exactly 4 lines: the constants `modulePrefix` and `coreImportPref`, and the import path in two fixtures of `TestScanWrites`.
3. After the build, main proves AC4 with the two commands of the workflow, run with `-v` from `services/core`. The unit command must run `TestOwnerWrites` and skip `TestOwners`. The store command must run `TestOwners`.
4. Main writes every doc, for AC5 and AC6. `database/AGENTS.md` and `services/core/docs/STORE.md` must say that a run by hand after a change of `owners.yml` or of a migration needs `-count=1`. The reason is the next point.
5. Go does not track `database/owners.yml` as an input of the tests, because the file is outside the Go module. After a change of only that file, `go test` without `-count=1` repeats the old pass from its cache. `scripts/check` sets `-count=1`, so the card is safe. `scripts/gate` and the workflow do not set it. A change of only `owners.yml` also selects no Go package in `scripts/gate --changed`. This plan does not change either one.

The commit type is `chore`. No user sees a change, and the pull request holds tests, a data file and docs.

## Slices
| Slice | Goal | Tickets |
|---|---|---|
| S1 | Each table has one owner, and two tests fail when the schema or a SQL write disagrees | MEER-119 |

## Later parts

- MEER-70, the docs of the same pull request, which main writes outside the cards: the owner docs and the repair of the live docs. They cover AC5, AC6.

## Tickets

1. MEER-119 — Table owners: owners.yml with the schema test and the write test
