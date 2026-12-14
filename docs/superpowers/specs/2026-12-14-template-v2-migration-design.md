# Move growth-tools to foundry-harness and the saas-template 2.0 backend

- **Date:** 2026-12-14
- **Status:** approved by the user on 2026-12-14
- **Sources:** saas-template `main` (fb1e8ca51), foundry-harness `v5.1.0`, companybrain PRs #175 to #183

## Intent

growth-tools uses an old copy of the agent harness and an old backend layout. The team now works in the layout of saas-template 2.0, and the harness comes from its own repo. This change moves growth-tools to both, so that it gets harness releases and uses the same backend patterns as the other products.

The user chose the scope "structure plus the template's runtime code" on 2026-12-14. The user did not state a reason beyond the move itself.

## Goals

1. `scripts/harness/harness-sync --check` passes, and `.harness/` holds all product-specific harness content.
2. The backend has the layout `services/core/`, `platform/` and `database/`, with `cmd/api` and `cmd/workers`.
3. The backend runs on the template's runtime packages: config, database, errors, logging, tracing, Kafka and outbox.
4. A committed state change never loses the event that must follow it. A failed job is retried a limited number of times, and the final failure is visible.
5. A redelivered event or a second running process does not publish a post twice, except in the crash case under "Non-goals".

## Non-goals

- Template features: credits, budgets, API keys, webhooks, notifications, retention, Zapier, offboarding.
- Webapp changes, except paths and generated files that the move breaks.
- The iOS track.
- A new Flyway baseline. The history `V0001` to `V0057` stays as it is.
- Renames in AWS: the ECR repositories, the ECS service, the task family `base-server` and the SSM paths stay.
- The crash case: if the process dies after a platform accepts a post and before we save the result, the current code retries after 5 minutes and can post twice. That behavior stays.

## Anti-goals

- A cutover that replays old Kafka events into production.
- One large PR that hides a behavior change inside thousands of moved files.

## What we found

These facts come from the code. Nobody reproduced the faults against a broker.

1. **The current consumer loses failed messages.** It commits the offset even when the handler returns an error (`internal/infra/clients/kafka`).
2. **The template consumer alone does not fix this.** It does not commit a failed message, but the next success on the same partition commits a later offset and skips it. The template's `KAFKA.md` says that the retry policy is not decided. With more than one worker goroutine, it can also commit past a message that is still in progress.
3. **Publish sites save state first and send the event after.** If the send fails, the code logs the error and continues. A `platform_posts` row can then stay in `pending`, `queued` or `media_ready`. No sweep reads those states, although a code comment says that a fallback picks them up.
4. **Status changes have no guard.** The workers read the status and then write it. `RetryWorker` and `SchedulerWorker` do not claim rows. Two running processes can therefore publish the same retry. A rolling deploy already runs two processes for a short time.
5. **A new consumer group replays history.** The template names groups `<topic>.<purpose>` and starts at the first offset. On the current topics, that replays every retained event.
6. **The message format differs.** The template wraps events in an envelope (`id`, `type`, `account_id`, `data`). Our messages are flat. The envelope decoder accepts a flat message and returns empty data, without an error. `capture-worker` (Node) uses the flat format on two topics.
7. **`github.event` has a consumer but no producer.** Its handler only logs.
8. **The production task is small.** The API task has 64 CPU units and a hard limit of 128 MB, on a shared EC2 host with little free capacity.

## Approaches

| Approach | Trade-off |
|---|---|
| **A. Structure only.** Move folders and names, keep our runtime code. | Least risk. The harness skills then describe code that we do not have, and the lost messages stay. |
| **B. Structure plus the template's runtime code.** *(chosen by the user)* | More work, and it changes the publishing pipeline. We get the shared patterns and can fix the lost messages. |
| **C. Everything, features included.** | Brings tables and code that no growth-tools feature uses. |

For the order of work, there were two ways:

- **In place, in small PRs** (chosen, builder's call). Each PR deploys alone. companybrain used this order.
- **Start from a new template copy and port our features into it.** This gives a clean tree, but it needs one large cutover and a reconciled schema. Our 57 migrations are live in production.

## Design

Seven steps. Each step is one or more PRs, and each PR deploys and can be reverted alone. PRs 1 to 3 do not change product behavior, except the log and trace output in PR 3.

### 1. Harness and folders

- `base-server/` becomes `services/core/`. `base-server/migrations/`, the migrator dockerfile and `entrypoint.sh` move to `database/`. The moves are pure renames in their own commits. The Go module keeps its name in this step.
- Follow "Move an existing product onto the harness" in the foundry-harness README, at tag `v5.1.0`.
- `.harness/config.json`: product name Meerkat, ticket prefix `MEER`, `go_services` `core`, test stack project `growth-tools-test` and ports 5433 and 9192.
- `capture-worker/` keeps its place. Its rules go in `.harness/`, and the routing sends its work to `node-service-code-editor`.
- `scripts/harness-drift`, `scripts/ticket_corpus.py`, the old ticket client and the old agent files go away. `.claude/skills/quiet` stays, because `quiet sync` owns it.
- Update paths in `meerkat-server.yml`, both compose files, `.gitignore`, the Makefile and the e2e comments. Image names and the deploy steps do not change.
- **Commit format:** the harness hook requires `type(MEER-12): subject`. Our commit classifier reads commit messages of watched repos, so verify that it handles a ticket key as the scope.

### 2. Module rename

The Go module becomes `meerkat/services/core`. The name matches the infra slug and the ticket prefix. This PR changes only import paths.

### 3. `platform/` module

- Add `platform/` as the module `meerkat/platform`, and add `go.work`. Copy from the template only the packages that core uses: `apierrors`, `bootstrap`, `buildinfo`, `config`, `db`, `kafka`, `observability`, `outbox`, `server`, `txlint`, `workers`, and what they import.
- Core uses the template's error, logging, config and database packages. Kafka packages are present but not yet used.
- API error bodies and status codes do not change. Each environment variable keeps its name. Sentry and OpenTelemetry stay off until their variables are set.
- The store reads its connection through the context (`s.q(ctx)`), so that a processor can put a state change and an outbox insert in one transaction.
- The Go version moves to the template's version in the modules, the Dockerfile and CI.

### 4. Safe publishing state

This step ships before any Kafka change, because retries and a second process are unsafe without it.

- **Claims.** Each worker takes a row with one conditional `UPDATE ... WHERE status = <expected> RETURNING`. If no row returns, another process has it and the worker stops. This covers the dispatcher, the uploader, the finalizer, the reconciler and the retry worker.
- **Scheduler.** It claims a due post by changing it from `scheduled` to `publishing`.
- **New status `uploading`.** A migration adds it to `platform_post_status`. The uploader sets it before it calls the platform, so a sweep can tell an upload from a final publish. API responses that show the platform status must map it like `queued`.
- **Recovery sweep.** It sends the event again for rows that stay in `pending` (with the parent in `publishing`), `queued` or `media_ready` for more than 10 minutes. It marks rows in `uploading` for more than 15 minutes as failed, so that the normal retry applies. The current 5-minute rule for `publishing` stays.

### 5. Kafka runtime and outbox

**Outbox.** A migration adds the template's `outbox` table. Every publish site writes its event to the outbox, in the same transaction as its state change. The template's outbox publisher sends the rows with the durable producer profile. The hourly analytics job uses the outbox too, so that there is one way to publish.

**Topics.** Each current topic gets a new name with the prefix `meerkat.`, for example `meerkat.post-publish`. New topics solve the replay and the format problem: they start empty and hold only envelopes. `github.event` and its worker go away. Topics have 3 partitions, and the row or job ID is the partition key.

**Consumers.** Each consumer is one entry in the template's consumer table. Each has `Workers: 1`. This keeps the current serial processing, and it prevents a commit past a message in progress.

**Retry.** The template has no retry, so core adds a wrapper around its processors:

- A temporary error is tried 3 times in total, with a wait of 1 second and then 5 seconds.
- A malformed event, or a guard that says the work is done, is logged and skipped.
- After the last try, the wrapper logs an error with the event ID and increments a metric, and the consumer continues. The recovery sweep covers publishing rows. For drafts, the user can generate again, as today.
- Draft and blog generation keep their current rule: an AI failure is not retried.

The wrapper lives in `services/core`. If it works well, propose it to the template later.

**Cutover, in three deploys:**

1. `capture-worker` reads both request topics. It replies on the results topic that matches the request, in the same format.
2. Core sends to the new topics and runs the consumers for both the old and the new topics.
3. After the old topics have no unread messages, a PR removes the old consumers, the old client and the old capture topics.

Deploy 1 must be live before deploy 2. If deploy 2 is reverted, the outbox keeps unsent rows, and events already on the new topics wait until core returns. The recovery sweep from step 4 covers publishing rows during that time.

### 6. Split into `api` and `workers`

- `cmd/api` serves HTTP. `cmd/workers` runs the consumers, the tickers, the recovery sweep and the outbox publisher, and it serves `/health`. `cmd/dev` runs both roles in one process. `main.go` goes away.
- Shutdown stops the consumers and waits for work in progress. Today the process exits without a wait.
- Order:
  1. Core ships an image with all three binaries. The default command is `./bin/dev`, so production still runs everything in one task.
  2. An `infra` PR adds the ECS service for `./bin/workers`, sets the API command to `./bin/api`, and adds `ecsServiceWorkers` to the manifest. Before the apply, check that the host has room for the second task.
  3. A core PR makes `./bin/api` the default command, and the workflow deploys both services.
- For a short time, both tasks run the tickers. The claims from step 4 make that safe.
- The user runs the Terraform apply, or approves it at that time.

### 7. Table owners and docs

- Add `database/owners.yml`, with `core` as the owner of every table, and the template's owner tests.
- Update the live docs: the backend docs, the README, `COMMITS.md` links and `docs/KAFKA_SETUP.md`. Old plans and briefs do not change.

## Testing

- Steps 1 to 3: the existing suites pass with no changed assertion, apart from paths and imports. Compare the route list before and after.
- Step 4: store tests run two claims at the same time and check that one wins. Worker tests cover each recovery state.
- Step 5: integration tests against real Kafka cover the full publish path with fake platforms, a redelivered event, a handler that fails and then succeeds, a handler that always fails, and a rollback that sends no event.
- Step 6: each role starts only its own components, and a stop waits for work in progress.
- After each production deploy of steps 4 to 6: publish one scheduled test post and follow it in the logs.

## Constraints

- A push to `main` that changes the backend deploys to production. Each PR must be safe to deploy when it merges.
- An applied migration never changes.
- Each ticket is in Aijira, under one epic. The current ticket client gets a 401, because it does not send an agent key. The client in foundry-harness sends one, so use that client until step 1 merges.

## Left to the builder

- The split of steps 3 to 5 into PRs and tickets.
- The exact topic names, and the retention of sent outbox rows.
- The batch sizes and the interval of the recovery sweep.

## Clarifications after the review

The design review asked these questions. The answers are the builder's calls, made after the approval.

- **Topics:** every current topic moves to a `meerkat.` name. On the new capture topics, both directions use the envelope. In cutover deploy 1, `capture-worker` reads the old request topic and the new one, and keeps its consumer group `capture-worker`.
- **Duplicate events:** the sweep can send an event that is only slow. The claims make the second event a no-op, so the sweep needs no extra column.
- **Status changes:** `pending` to `queued` (dispatcher), `queued` to `uploading` (uploader), `uploading` to `awaiting_media`, `media_ready` or `published` (uploader), `awaiting_media` to `media_ready` (reconciler), `media_ready` to `publishing` (finalizer), `failed` to `publishing` (retry worker). Any working state can go to `failed`.
- **Transactions:** use `BeginTx` and `Q` from the template's `platform/db`. The outbox is the only delivery guarantee for draft, blog, showcase and capture events. A row stays until Kafka accepts it.
- **Two outbox publishers:** safe, because the template claims rows with `FOR UPDATE SKIP LOCKED`.
- **Commands:** `catalog-sync` moves with core. The template's `opsctl` is out of scope.
- **Host capacity:** if the host has no room for a second task, stop before the `infra` change and ask the user. Production then stays on `./bin/dev`.
- **Deploy filters:** `meerkat-server.yml` runs on changes to `services/`, `database/` and, from step 3, `platform/` and `go.work`.
