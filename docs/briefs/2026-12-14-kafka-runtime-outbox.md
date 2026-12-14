# Kafka runtime and outbox

**Epic:** MEER-70
Date: 2026-12-14
Type: architecture
Services: services/core, database, platform, capture-worker

This brief covers step 5 of the [approved design](../superpowers/specs/2026-12-14-template-v2-migration-design.md). The design is the source. This brief adds the split into PRs and the facts from the code.

## Problem

Core saves a state change first and sends the event after it. If the send fails, the code logs the error and the event is lost. The recovery sweep of step 4 covers only the publishing rows. A lost draft, blog, showcase or capture event has no recovery.

The consumer commits the offset also when the handler returns an error, so a temporary database error loses the message. The template consumer does not commit a failed message, but the next success on the same partition skips it.

## Scope

The work ships as three PRs, in this order. Each PR is live in production before the next one merges.

### PR 1: capture-worker reads both request topics

- `capture-worker` consumes `github.capture.requests` (flat format) and `meerkat.github-capture-requests` (envelope). It keeps the consumer group `capture-worker`.
- It replies on the results topic that matches the request, in the same format: `github.capture.results` (flat) or `meerkat.github-capture-results` (envelope). The message key stays the commit ID or job ID.
- It creates the two new topics with 3 partitions at startup. The kafkajs default is 1 partition, and core does not alter a topic that exists.
- It runs one capture at a time across all topics and partitions, as today.
- A malformed envelope is logged and skipped.
- If the send of a result fails, the worker retries only the send, for about 5 minutes. Then it logs the error and continues. It does not run the capture again.
- The gate and the CI workflow run the `capture-worker` tests. Today they run only a type check.

### PR 2: the outbox, the new topics and the consumer table in core

**Outbox**

- A migration adds the template's `outbox` table and its two partial indexes. The schema source is `V0003__launchpad.sql` in saas-template, without the template's default topic.
- Each publish site writes its event to the outbox in the same transaction as its state change. No platform, AI, GitHub or Storybook call runs inside a transaction.

| Publish site | Event | State change in the same transaction |
|---|---|---|
| `PostProcessor`, publish now | `post.publish` | new `platform_posts` rows, post to `publishing` |
| `PostProcessor`, retry failed platforms | `post.publish` | reset of the rows, post to `publishing` |
| `SchedulerWorker` | `post.publish` | claim of the due post |
| `DispatchWorker` | `platform.publish.requested` | `pending` to `queued`, for each row |
| `MediaUploadWorker` | `platform.publish.ready` | `uploading` to `media_ready` |
| `ReadyReconciler` | `platform.publish.ready` | `awaiting_media` to `media_ready` |
| `RecoveryWorker` | the three events above | take of the stale batch |
| `CaptureResultWorker` | draft, blog and showcase generation | capture output on the commit or the job |
| GitHub webhook and manual capture | capture request | none. `capture_requested_at` is set earlier, before the GitHub, Storybook and AI calls, so it cannot share the transaction. See AC12. |
| Showcase processor | capture request | new job, in status `capturing` |
| `AnalyticsProducerWorker` | `analytics.collect` | none. The insert is the only write. |

- If the insert of an event fails, the state change rolls back. An API call then returns its existing error for a failed update.
- The platform outbox publisher sends the rows with the durable producer profile. Two publishers at the same time are safe.
- A job deletes sent rows that are more than 7 days old. It never deletes an unsent row.

**Topics and consumers**

- Each topic has the prefix `meerkat.`, 3 partitions and the row or job ID as the partition key. The new topics hold only envelopes.

| Old topic | New topic |
|---|---|
| `post.publish` | `meerkat.post-publish` |
| `platform.publish.requested` | `meerkat.platform-publish-requested` |
| `platform.publish.ready` | `meerkat.platform-publish-ready` |
| `github.capture.requests` | `meerkat.github-capture-requests` |
| `github.capture.results` | `meerkat.github-capture-results` |
| `github.draft.generate` | `meerkat.github-draft-generate` |
| `github.blog.generate` | `meerkat.github-blog-generate` |
| `showcase.draft.generate` | `meerkat.showcase-draft-generate` |
| `analytics.collect` | `meerkat.analytics-collect` |
| `github.event` | none. The topic has no producer, so its worker goes away. |

- Each new consumer is one entry in a consumer table, with `Workers: 1` and the group `<topic>.<purpose>`.
- The old consumers keep the old client, the old group and the flat format. Both consumers of one event call the same processor, and that processor writes only to the new topics.
- No code in core sends to an old topic after this PR.

**Retry wrapper in `services/core`**

- A temporary error is tried 3 times in total, with a wait of 1 second and then 5 seconds.
- A malformed event, or a guard that says the work is done, is logged and skipped. An envelope with empty data is malformed.
- After the last try, the wrapper logs an error with the event ID, increments a metric and returns no error, so that the consumer commits and continues.
- Draft, blog and showcase generation is not retried after an AI failure, as today.
- A failure after a claim is not a temporary error. The normal retry of the publishing rows applies.

### PR 3: remove the old path

- Remove the old consumers, the old client in `internal/infra/clients/kafka` and the variable for the old consumer group.
- `capture-worker` consumes and creates only the new topics.
- A person deletes the old topics after the deploy. The PR does not delete them.

### Out

- The split into `api` and `workers`, and the wait for work in progress at shutdown (step 6).
- The crash after a platform accepts a post and before the result is saved. The design lists it as a non-goal.
- MEER-85, and webapp changes.
- Changes to the broker or to Terraform.

## Constraints

- A merge deploys to production. The user approves each merge.
- PR 2 merges only when the `capture-worker` deploy of PR 1 is live. PR 3 merges only when no group has unread messages on an old topic.
- A rolling deploy runs the old and the new core at the same time. The old core can still write to the old topics during that time.
- If PR 2 is reverted, unsent outbox rows and events on the new topics wait until core returns. The migration stays, and the old core works with the extra table.
- The outbox needs an account ID and a trace ID for each row. Some events carry no account ID today, and the tickers run without a request.
- A capture request holds at most 40,000 bytes of the diff, but the commit message and the story fields have no limit. A message that is larger than the limit of the broker must not be retried forever.
- If a capture request is not stored, `capture_requested_at` stays set with no result, and the UI shows "processing" forever. This fault exists today.
- `platform/bootstrap.Start` stops the boot if it cannot create the topics. Today core starts without a broker. If the broker is down at boot, core must still serve HTTP, and the topics must exist before a consumer reads them.
- The API task has a hard limit of 128 MB. PR 2 runs the old and the new consumers together, so measure the memory with all consumers before the merge.
- The broker is shared with other products. Do not change a topic or a group that does not belong to Meerkat.

## Acceptance checks

PR 1:

- [ ] AC1: A flat request on the old topic gets a flat result on the old results topic. An envelope on the new topic gets an envelope on the new results topic.
- [ ] AC2: Two requests, one on each topic, never run at the same time.
- [ ] AC3: After a start on an empty broker, both new topics exist with 3 partitions.

PR 2:

- [ ] AC4: For each publish site with a state change, a test shows that a failed insert rolls back the state change, and that a rollback sends no event.
- [ ] AC5: An integration test on real Kafka publishes a post through the new topics with fake platforms, from the API call to `published`.
- [ ] AC6: An integration test sends the same event two times, and the platform gets one post.
- [ ] AC7: A handler that fails and then succeeds completes its work. A handler that always fails is called 3 times, logs the event ID and increments the metric, and the next event on the partition is processed.
- [ ] AC8: A malformed message and an envelope with empty data are skipped with no retry and no state change.
- [ ] AC9: A flat message on each old topic is still processed, and its follow-up event goes to the new topic.
- [ ] AC10: If the broker is down, a publish request succeeds and its row stays in the outbox. When the broker returns, the event is sent.
- [ ] AC11: A sent row older than 7 days is deleted. A newer sent row and an old unsent row stay.
- [ ] AC12: If a capture request is larger than the message limit, or its outbox insert fails, the commit shows the failure with a reason and the user can start the capture again. No row that can never be sent stays in the outbox.
- [ ] AC13: If the broker is down at boot, core serves `/health`, and the consumers start when the broker returns.

PR 3:

- [ ] AC14: No code names an old topic, and the old client package does not exist.

After the deploy of PR 2, the user publishes one scheduled test post, and we follow it in the log group `api-logs`.
