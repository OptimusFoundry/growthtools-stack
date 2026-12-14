# Kafka runtime and outbox — Tech Plan

**Epic:** MEER-70   **Brief:** docs/briefs/2026-12-14-kafka-runtime-outbox.md   **Scope:** backend

Core writes each event to a Postgres outbox in the transaction of its state change. A publisher sends the rows to nine `meerkat.` topics. Core and `capture-worker` read only these topics. All slices ship as one pull request, and no version runs the old and the new topics side by side. The flow map is `docs/plans/.research/kafka-runtime-outbox/flow.md`. The build order, the merge gates and the steps of the supervisor are in `docs/plans/.research/kafka-runtime-outbox/split.md`.

The cards and this plan use the short IDs B1 to B24. They are the tickets MEER-87 to MEER-110 in the same order, as the numbered list under `## Tickets` shows. For example, B1 is MEER-87, B7 is MEER-93, B14 is MEER-100 and B24 is MEER-110.

## Shared contract

### Entities

**`outbox` (table).** The card takes the next free migration number from `scripts/next-migration`.

| Column | Type | Rule |
|---|---|---|
| id | uuid | primary key, `uuid_generate_v4()`. It is also the envelope `id` |
| account_id | uuid | not null, FK `accounts(id)` ON DELETE CASCADE |
| topic | text | not null, no default |
| key | text | not null |
| type | text | not null |
| payload | jsonb | not null |
| headers | jsonb | not null, default `{}` |
| attempts | integer | not null, default 0 |
| last_error | text | null |
| claimed_at | timestamptz | null |
| claimed_by | uuid | null |
| published_at | timestamptz | null until the row is sent |
| created_at | timestamptz | not null. The insert uses `clock_timestamp()` |
| trace_id | text | not null, check `^[0-9a-f]{32}$` |

Indexes, both `WHERE published_at IS NULL`: `idx_outbox_created_unpublished (created_at)` and `idx_outbox_topic_key_unpublished (topic, key, created_at, id)`. The table has no soft delete, because the purge removes sent rows. The full SQL of the table, the insert and the purge is in `docs/plans/.research/kafka-runtime-outbox/domain-core.store-outbox.md` under `## Storage`.

**Store methods** (`services/core/internal/infra/store`):
- `InsertOutbox(ctx, InsertOutboxParams) (outbox.Row, error)`, where the row type is from `platform/outbox`. `InsertOutboxParams` has `AccountID uuid.UUID`, `Topic string`, `Key string`, `Type string`, `Payload JSONB` and `Headers JSONB`. It reads the trace ID from the context.
- `Notify(ctx, channel string) error`, `NewListener(channel string)` and `ChannelOutbox = "meerkat_outbox"`.
- `NewOutboxStore() *outbox.Store` for the platform publisher.
- `PurgePublishedOutboxBatch(ctx, cutoff time.Time, batchSize int) (int64, error)`.
- `UpdateGitHubCommitPostID`, `UpdateGitHubCommitBlogPostID` and `UpdateShowcaseJobPostID` change their return to `(linked bool, err error)`. Each updates only a row whose link is null. For an unknown ID and for an existing link, each returns `(false, nil)`.

**Outbox writer** (`services/core/internal/outbox`):
- `NewWriter(store WriterStore, logger *observability.Logger) *Writer`.
- `(*Writer).Insert(ctx, events ...Event) error`. `Event` has `AccountID uuid.UUID`, `Topic string`, `Type string`, `Key string` and `Payload any`.
- `MaxEventBytes = 1_000_000`. The limit applies to the JSON of the full `kafka.EventMessage`. The Writer checks all events before its first database call.
- If the context holds a transaction, the insert joins it. If not, the Writer opens its own transaction, so that the insert and the notify commit together.
- A site with a state change opens the transaction with `Store.BeginTx` and calls `Insert` as its last write. Each site package declares its own `OutboxWriter` interface with the method `Insert`.
- The row `payload` holds only the event `data` object. The platform publisher builds the envelope from the row.
- The Writer starts no span, and the store refuses an event with no trace ID. Each insert site has one span source:

| Site | Span source | Card |
|---|---|---|
| Post publish and retry, showcase call | server span of `observability.Middleware` | B10, B13 |
| Capture request from the webhook and from the retry call | the same server span. `context.WithoutCancel` keeps its trace ID after the HTTP response | B11 |
| Scheduler, ready reconciler, recovery sweep, analytics producer | `startWorkSpan` for each tick or item | B14 |
| Dispatch, media upload, capture result | consume span that `platform/workers` starts for each message | B15, B17 |

**Topics** (`services/core/internal/infra/topics`): the constants `PostPublish`, `PlatformPublishRequested`, `PlatformPublishReady`, `GitHubCaptureRequests`, `GitHubCaptureResults`, `GitHubDraftGenerate`, `GitHubBlogGenerate`, `ShowcaseDraftGenerate` and `AnalyticsCollect`, in the order of the table, `Partitions = 3`, `All() []string`, `Specs() []kafka.TopicSpec`. Replication is 1. The specs set no retention and no maximum size.

| Topic | Event types | Key | Group in core |
|---|---|---|---|
| `meerkat.post-publish` | `post.publish` | post ID | `meerkat.post-publish.dispatch` |
| `meerkat.platform-publish-requested` | `platform.publish.requested` | platform post ID | `meerkat.platform-publish-requested.upload-media` |
| `meerkat.platform-publish-ready` | `platform.publish.ready` | platform post ID | `meerkat.platform-publish-ready.finalize` |
| `meerkat.github-capture-requests` | `github.capture.requested`, `showcase.capture.requested` | commit ID or job ID | none. `capture-worker` reads it with the group `capture-worker` |
| `meerkat.github-capture-results` | `github.capture.completed`, `showcase.capture.completed` | commit ID or job ID | `meerkat.github-capture-results.apply-capture-result` |
| `meerkat.github-draft-generate` | `github.draft.generate` | commit ID | `meerkat.github-draft-generate.generate-draft` |
| `meerkat.github-blog-generate` | `github.blog.generate` | commit ID | `meerkat.github-blog-generate.generate-blog` |
| `meerkat.showcase-draft-generate` | `showcase.draft.generate` | job ID | `meerkat.showcase-draft-generate.generate-showcase-draft` |
| `meerkat.analytics-collect` | `analytics.collect` | platform post ID | `meerkat.analytics-collect.collect-analytics` |

A group name is permanent, because it holds the read position. Event types are not topic names, so some of them equal an old topic name.

**Envelope.** The JSON of `kafka.EventMessage`: `id` uuid string, `type` string, `account_id` uuid string, `resource_id` string (optional), `data` object, `timestamp` RFC 3339 string, `partition_key` string. The message key equals `partition_key`. The headers are `event_type`, `account_id`, `traceparent` and `trace_id`.

**Event data:**
- `post.publish`: `post_id` uuid, `account_id` uuid, `platforms` string array or null. The consumer ignores `platforms`.
- `platform.publish.requested` and `platform.publish.ready`: `platform_post_id` uuid, `post_id` uuid, `account_id` uuid.
- `github.draft.generate` and `github.blog.generate`: `commit_id` uuid.
- `showcase.draft.generate`: `job_id` uuid.
- `analytics.collect`: `account_id` uuid, `platform_post_id` uuid, `platform` string.
- Capture request: `commit_id` string and `sha` string (required, not empty), `owner` string, `repo` string, `message` string, `diff` string, `app_url` string, `two_pass` bool, `story_ids` string array, `storybook_url` string, `story_components` object of strings. For a showcase job, `commit_id` and `sha` hold the job ID.
- Capture result: `commit_id` string, `sha` string, `success` bool, `step_count` int, `capture_dir` string, `uploaded` array of `{key string, url string}`, `error` string, `request_id` string.

**Consumer contract** (`services/core/internal/workers/consume`, a new package that imports no store and no processor):
- Each consumer type in `services/core/internal/workers` has `Process(ctx, kafka.EventMessage) error` and `Name() string`.
- `consume.DecodeData[T](event) (T, error)` returns `consume.ErrMalformed` for empty data, data of the wrong type, or a failed `Validate() error` of `T`. Each event type has this method, and it refuses a nil required ID. No consumer checks `type`.
- `consume.WithRetry(p, consume.RetryConfig) workers.EventProcessor` wraps each entry of the consumer table. `RetryConfig` has `Group string`, `Topic string`, `Waits []time.Duration`, `Metrics`, `Logger` and `OnExhausted func(ctx, kafka.EventMessage, error)`. The last one is optional, and only the capture result consumer sets it.
- A panic has one try. The wrapper recovers it, logs the event ID, adds 1 to the metric, runs `OnExhausted` and returns nil. A second try could repeat an AI call.

**Purge worker** (`services/core/internal/outbox`): `outbox.PurgeWorker`, with the name `outbox-purge-worker`, runs at start and then each hour. It deletes batches of 1000 rows that were sent more than 7 days ago, with a timeout of 30 seconds for each batch. `WorkerManager` runs it.

**Runtime** (`services/core/internal/infra/bootstrap`): `Dependencies.Components() []platformbootstrap.Component` gives the topic loop, the consumers and the publisher. `Dependencies.OutboxPublisher` is the `*outbox.Publisher` of `platform/outbox`, and tests call its `Nudge`.

**Single output.** A generator makes all AI calls first, with the title call. Then it opens one transaction for the output, its rows and the conditional link. If the link method returns `linked = false`, the generator rolls back and returns its guard sentinel. It does not mark the job or the commit as failed. `SaveDraftParams` gets an optional `Title *string`. A nil title keeps the title call of today. The generators call `PostProcessor.GenerateTitle(ctx, content string) string`, which returns no error. The capture media of a draft is saved after the commit, and a failure there is only logged.

**Golden exemplars:**
- `services/core/internal/infra/store/post.go#UnlinkMediaFromPost` for one transaction with a deferred rollback.
- `services/core/internal/infra/store/tx_test.go#TestStore_BeginTx_RollbackDiscardsRow` for a rollback test on Postgres.
- `platform/db/tx.go#NewTx` for a fake transaction in a unit test.
- `services/core/internal/workers/recovery.go#RecoveryWorker` for a worker with a ticker.
- `services/core/internal/github/processor/webhook.go#enqueueCaptureRequests` for the capture request site.
- `platform/workers/consumer_test.go` for the shape of a consumer test.
- `services/core/tests/draft_generation_integration_test.go#TestDraftGeneration_PathA` for a generator test on Postgres.
- `capture-worker/storybook.test.ts` for a `node:test` file.
- The template `saas-template`, branch `origin/main`, for `store/outbox.go`, `store/notify.go`, `bootstrap/consumers.go`, `observability/metrics/catalogue.go` and `txlint/txlint_test.go`.

### Endpoints
No new endpoint. Request and success responses do not change.
- The publish and retry calls of a post insert an outbox row and do not contact the broker. They succeed when the broker is down.
- The showcase call returns 202 when the broker is down, because the row waits in the outbox.
- `GET /health` answers before the topics exist.

### Errors

| Case | Error in Go | Result |
|---|---|---|
| Event larger than 1,000,000 bytes | `*outbox.EventTooLargeError` with `Topic`, `Type`, `Size`, `Limit`. It matches `outbox.ErrEventTooLarge` | no database call |
| Event with no account | `outbox.ErrMissingAccountID` | no database call |
| Topic that is not in `topics.All()` | an error from the Writer | no database call |
| No trace ID in the context | `store.ErrMissingTraceID` | the transaction rolls back |
| Insert fails in post publish or retry | `ErrFailedUpdatePost` or `ErrFailedRetryPost` | 500, as today |
| Insert fails in the showcase call | `ErrPublishFailed` | 503 `SHOWCASE_ENQUEUE_FAILED`, as today. No job exists |
| Showcase request too large | `ErrCaptureRequestTooLarge` | 400 `SHOWCASE_REQUEST_TOO_LARGE`, "The showcase request is too large. Pick a smaller component." No job exists |
| Store read fails in a generator before the first AI call | `ErrGenerationTransient`, joined with the existing sentinel | the wrapper tries again |
| Malformed event, or work that is done | `consume.ErrMalformed`, `consume.ErrAlreadyDone` | logged and skipped |
| Panic in a consumer handler | `observability.PanicError`, given to the hook | logged with the event ID, counted, hook runs, skipped with no second try |

The commit shows "failed" with one of these reasons, and the existing retry call accepts it:

| Case | Reason text | Card |
|---|---|---|
| Request too large | `capture request is too large to queue (%d bytes, limit %d bytes)` | B11 |
| Outbox insert fails | `capture request could not be queued; start the capture again` | B11 |
| GitHub connection does not load | `could not load the GitHub connection for this repo; start the capture again` | B11 |
| README fetch fails | `could not read the README of this repo from GitHub; start the capture again` | B11 |
| README has no app URL | `the README of this repo has no line with an App URL; add one and start the capture again` | B11 |
| Capture result not saved after 3 tries, or after a panic | `the capture result could not be saved; start the capture again` | B17 |

The write of a reason uses a context that does not end with the request, with a timeout of 5 seconds. If this write fails, core logs the error, and the commit stays on "processing".

### Callers
- `capture-worker/kafka.ts` B1
- `capture-worker/server.ts` B1
- `capture-worker/package.json` B1
- `.harness/gate.json` B2
- `.harness/rules/capture-worker.md` B2
- `.github/workflows/meerkat-capture-worker.yml` B2
- `.github/workflows/meerkat-server.yml` B2
- `services/core/Makefile` B2
- `services/core/internal/infra/store/db.go` B4
- `services/core/internal/infra/config/config.go` B5 adds `BrokerList`, B18 removes `ConsumerGroup`
- `services/core/internal/infra/store/github_commit.go` B9
- `services/core/internal/infra/store/showcase_job.go` B9
- `services/core/internal/infra/store/github_commit_test.go` B9
- `services/core/internal/infra/store/showcase_job_test.go` B9
- `services/core/internal/posts/processor/processor.go` B10
- `services/core/internal/posts/processor/processor_test.go` B10
- `services/core/internal/posts/processor/calendar_test.go` B10
- `services/core/internal/posts/processor/analytics_test.go` B10
- `services/core/internal/posts/processor/mocks_test.go` B10, with `go generate`
- `services/core/tests/draft_generation_integration_test.go` B10 changes the constructor call, B23 adds the tests
- `services/core/internal/github/processor/webhook.go` B11. B13 then removes the constant `TopicCaptureRequests`, after the last use in the showcase processor
- `services/core/internal/github/processor/commits.go` B11
- `services/core/internal/github/processor/processor.go` B11
- `services/core/internal/github/processor/processor_test.go` B11
- `services/core/internal/github/processor/site_publish_test.go` B11
- `services/core/internal/github/processor/mocks_test.go` B11, with `go generate`
- `services/core/internal/github/processor/draft.go` B12
- `services/core/internal/github/processor/blog.go` B12
- `services/core/internal/github/processor/draft_showcase.go` B12
- `services/core/internal/github/processor/draft_test.go` B12
- `services/core/internal/github/processor/blog_test.go` B12
- `services/core/internal/github/processor/draft_mocks_test.go` B12, with `go generate`
- `services/core/internal/github/processor/blog_mocks_test.go` B12, with `go generate`
- `services/core/internal/showcase/processor/processor.go` B13
- `services/core/internal/showcase/processor/processor_test.go` B13
- `services/core/internal/showcase/processor/mocks_test.go` B13, with `go generate`
- `services/core/internal/showcase/handler/handler.go` B13
- `services/core/internal/showcase/handler/handler_test.go` B13
- `services/core/internal/workers/mocks_test.go` B14, B15, B16 and B17. It is written by hand
- `services/core/internal/workers/async_publish.go` B14
- `services/core/internal/workers/scheduler.go` B14
- `services/core/internal/workers/ready_reconciler.go` B14
- `services/core/internal/workers/recovery.go` B14
- `services/core/internal/workers/analytics_producer.go` B14
- `services/core/internal/workers/dispatcher.go` B15
- `services/core/internal/workers/media_uploader.go` B15
- `services/core/internal/workers/finalizer.go` B16
- `services/core/internal/workers/analytics.go` B16
- `services/core/internal/workers/publish.go` B16 removes the consumer field, the `Start` method and the consumer construction. The type, `handle` and the helpers stay
- `services/core/internal/workers/github.go` B16, deleted
- `services/core/internal/workers/github_capture.go` B17
- `services/core/internal/workers/github_draft.go` B17
- `services/core/internal/workers/github_blog.go` B17
- `services/core/internal/workers/github_showcase_draft.go` B17
- `services/core/internal/infra/bootstrap/bootstrap.go` B18
- `services/core/internal/infra/bootstrap/clients.go` B18
- `services/core/internal/infra/bootstrap/processors.go` B18
- `services/core/internal/infra/bootstrap/workers.go` B18
- `services/core/env.test` B18
- `services/core/env.local.example` B18
- `services/core/internal/infra/server/server.go` B19
- `services/core/tests/testenv/env.go` B20
- `services/core/tests/helpers_test.go` B20
- `services/core/tests/posts_test.go` B23
- `services/core/tests/github_test.go` B23
- `services/core/docs/KAFKA.md` B24
- `services/core/docs/TESTING.md` B24
- `services/core/docs/ARCHITECTURE.md` B24
- `docs/GITHUB_AUTOPOST_TRACKER.md` B24
- `services/core/main.go` unchanged: `Start` and `WaitForShutdown` keep their signatures
- `services/core/internal/workers/retry.go` unchanged: the helpers that it uses stay in `publish.go`
- `platform/bootstrap/base.go` unchanged: this work changes nothing in `platform`
- `services/core/docker-compose.test.yml` unchanged: the stack already runs Kafka
- `scripts/test-stack-env` unchanged: it sets `EVENTS_BROKERS` only
- `webapp/e2e/handlers/showcase.handlers.ts` unchanged: the code `SHOWCASE_ENQUEUE_FAILED` stays
- `services/core/docs/KAFKA_SETUP.md` unchanged: it names a variable that no code read before this work

### Cross-service boundaries
1. **Error code and status mapping:** core to `capture-worker` has no status code. `capture-worker` logs and skips a request with no `data`, `commit_id` or `sha`, and sends no result. A failed capture gives a result with `success = false` and the text in `error`. Core then shows "failed". In core, a malformed or finished event is committed. Another error is tried 3 times, then logged with the event ID, counted in `lp_consumer_retries_exhausted_total` with the label `group`, and committed. A panic is recovered, logged with the event ID, counted in the same metric and committed, with no second try.
2. **Timeout and retry budget:** a core consumer waits 1 second and then 5 seconds between its tries. If its context ends, it returns the context error and commits nothing. `capture-worker` retries only the send of a result for 300 seconds, with waits of 1, 2, 4, 8 and 16 seconds and then 30 seconds. Each try uses the same envelope `id`, and the heartbeat continues. The topic loop of core waits 5 seconds after each failed try. The outbox publisher has no limit of tries and waits at most 300 seconds between them.
3. **Payload and stream limits:** 1,000,000 bytes for the JSON of the envelope, checked in the Writer. The limit of the producer is 1,048,576 bytes, and the default of the broker is 1,048,588 bytes. The difference covers the key and the headers. The 40,000-byte limit of the diff stays. Each consumer runs one message at a time. `capture-worker` runs one capture at a time across all partitions.
4. **Auth, trace and test-environment propagation:** Kafka uses no authentication, as today. Core writes `traceparent` and `trace_id` as headers, and `capture-worker` copies both to the result. The envelope carries `account_id`, and core reads the owner from the row and not from the echo. Topic names are constants in every environment, so integration packages run in series with `-p 1`, and each test uses new IDs.
5. **Graceful shutdown order and drain budget:** core stops HTTP in 5 seconds, cancels the worker context, stops the consumers in parallel in 10 seconds, stops the publisher in 5 seconds and runs the cleanup in 7 seconds. The worst case is 27 seconds of the 30 that ECS gives. The publisher has its own context, because it stops after the consumers. A later step runs also when an earlier step fails. `capture-worker` leaves its group in at most 25 seconds after SIGTERM. A message that is not finished has no commit and comes again.

## Slices
| Slice | Goal | Tickets |
|---|---|---|
| S1 | `capture-worker` reads and writes envelopes on the new topics, and the gate and CI run its tests | MEER-87, MEER-88 |
| S2 | The outbox table, its store and writer, the topic table, the retry wrapper and the purge exist, and nothing uses them yet | MEER-89, MEER-90, MEER-91, MEER-92, MEER-93, MEER-94 |
| S3 | Each publish site writes to the outbox, each consumer reads a new topic, and the old client is gone | MEER-95, MEER-96, MEER-97, MEER-98, MEER-99, MEER-100, MEER-101, MEER-102, MEER-103, MEER-104, MEER-105 |
| S4 | Tests on real Kafka and Postgres prove the delivery, and the docs and lints match the new path | MEER-106, MEER-107, MEER-108, MEER-109, MEER-110 |

## Tickets

1. MEER-87 — capture-worker: envelope bridge with result retry and clean stop
2. MEER-88 — Gate and CI: run the capture-worker tests and run the integration packages in series
3. MEER-89 — Migration: outbox table and indexes
4. MEER-90 — Store: outbox insert, claim, notify and purge
5. MEER-91 — Topic table, retry metric and broker list
6. MEER-92 — Outbox writer with the size, account and topic checks
7. MEER-93 — Retry wrapper, event decoder and error classes
8. MEER-94 — Purge worker for sent outbox rows
9. MEER-95 — Store: link a draft, blog or showcase output only if no link exists
10. MEER-96 — Posts: publish and retry through the outbox, title call outside the transaction
11. MEER-97 — GitHub capture request through the outbox, with "failed" and a reason on each failure
12. MEER-98 — Generators: save one output with its link in one transaction
13. MEER-99 — Showcase: save the job and its capture request in one transaction
14. MEER-100 — Tickers: one transaction for each claim and its event
15. MEER-101 — Dispatch and media upload as event processors
16. MEER-102 — Finalizer and analytics as event processors, publish.go without the old client
17. MEER-103 — Capture result and generator adapters as event processors
18. MEER-104 — Bootstrap: topic loop, producers, outbox publisher and consumer table, without the old client
19. MEER-105 — Server: start the runtime and stop it in 30 seconds
20. MEER-106 — Test harness: start the runtime, read outbox rows, boot without a broker
21. MEER-107 — Integration tests: publish, duplicate event, retry and malformed event on real Kafka
22. MEER-108 — Integration tests: broker down at publish and at boot
23. MEER-109 — Integration tests: two deliveries at the same time save one output, and each API publish stores a row
24. MEER-110 — Source lints for core (transactions, old topic names), and the Kafka docs
