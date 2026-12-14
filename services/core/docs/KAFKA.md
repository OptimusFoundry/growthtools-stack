# Kafka reference

Core does not publish to Kafka from a request or a worker. A publish site writes an event row to the outbox table, in the same transaction as its state change. A publisher in `platform/outbox` reads the rows, sends them to Kafka and sets `published_at`. The purge worker in `internal/outbox` runs each hour and deletes the rows that were sent more than 7 days ago. A consumer table in `internal/infra/bootstrap` reads the topics. The config variable is `EVENTS_BROKERS`, a comma separated broker list. Core has no consumer group variable, because each group name is a constant.

## Topics

| Topic | Event types | Key | Group in core |
|---|---|---|---|
| `meerkat.post-publish` | `post.publish` | post ID | `meerkat.post-publish.dispatch` |
| `meerkat.platform-publish-requested` | `platform.publish.requested` | platform post ID | `meerkat.platform-publish-requested.upload-media` |
| `meerkat.platform-publish-ready` | `platform.publish.ready` | platform post ID | `meerkat.platform-publish-ready.finalize` |
| `meerkat.github-capture-requests` | `github.capture.requested`, `showcase.capture.requested` | commit ID or job ID | none. `capture-worker/` (Node) reads it with the group `capture-worker` |
| `meerkat.github-capture-results` | `github.capture.completed`, `showcase.capture.completed` | commit ID or job ID | `meerkat.github-capture-results.apply-capture-result` |
| `meerkat.github-draft-generate` | `github.draft.generate` | commit ID | `meerkat.github-draft-generate.generate-draft` |
| `meerkat.github-blog-generate` | `github.blog.generate` | commit ID | `meerkat.github-blog-generate.generate-blog` |
| `meerkat.showcase-draft-generate` | `showcase.draft.generate` | job ID | `meerkat.showcase-draft-generate.generate-showcase-draft` |
| `meerkat.analytics-collect` | `analytics.collect` | platform post ID | `meerkat.analytics-collect.collect-analytics` |

The topic constants are in `internal/infra/topics`. A group name is permanent, because it holds the read position. An event type is not a topic name, so some event types look like an old topic name. Pollers such as the scheduler and the retry worker consume no topic.

## Outbox path

- **Write:** call `outbox.Writer.Insert(ctx, events...)` in the transaction of the state change, as the last write. The site opens the transaction with `Store.BeginTx` and defers `tx.Rollback()`. Each site package declares its own `OutboxWriter` interface with the method `Insert`.
- **Key:** set `Event.Key` to the ID in the table above. If it is empty, the key is the account ID.
- **Size:** the Writer refuses a marshalled message over 1,000,000 bytes with `outbox.ErrEventTooLarge`.
- **Trace ID:** the store refuses an event with no trace ID in the context (`store.ErrMissingTraceID`), and the transaction rolls back. The trace ID comes from one of three sources: the server span of `observability.Middleware` (post publish and retry, capture requests, showcase call), a span that `startWorkSpan` starts for each tick or item (scheduler, ready reconciler, recovery sweep, analytics producer), or the consumer span that `platform/workers` starts for each message (dispatch, media upload, capture result).
- **Publisher:** `platform/outbox` sends the rows and has no limit of tries. It waits at most 300 seconds between tries.
- **Envelope:** the JSON of `kafka.EventMessage`. The message key equals `partition_key`. The headers are `event_type`, `account_id`, `traceparent` and `trace_id`.

## Consumer conventions

- **Retry:** `consume.WithRetry` wraps each entry of the consumer table. It tries a message 3 times, with waits of 1 and 5 seconds. After the last failure it logs the event ID, counts it in `lp_consumer_retries_exhausted_total` (label `group`) and commits the message.
- **Panic:** a panic is recovered, logged, counted in the same metric and committed. It is not tried again.
- **Malformed or done:** return `consume.ErrMalformed` for an event that cannot be read, and `consume.ErrAlreadyDone` for work that is done. The event is logged and committed with no retry. `consume.DecodeData[T]` returns `ErrMalformed` for empty data, data of the wrong type or a failed `Validate()`.
- **Context end:** if the context ends, the consumer returns the context error and commits nothing. The message comes again.
- **Log fields:** before the first log call, add `event_type` and the relevant IDs to the context with `observability.WithFields`.
- **Duplicates:** Kafka can deliver a message two times. Write each handler so that a second run has no effect.
- **Metrics:** production has no metrics exporter, so `lp_consumer_retries_exhausted_total` is visible only in tests and in the logs.

## Adding a consumer

1. Add the event struct, with a `Validate() error` method that refuses a nil required ID, in `internal/workers/`.
2. Write an `EventProcessor` in the feature package. Decode with `consume.DecodeData`.
3. Add one entry to the consumer table in `internal/infra/bootstrap`, with its topic and its permanent group name. The retry wrapper is applied to each entry.
4. Write a table-driven unit test for the processor.

## Start and stop order

The start order is: the topic loop first, which creates the nine topics, and then the consumers and the publisher. `Dependencies.Components()` gives them in this order. One try of the topic loop asks the broker for up to 30 seconds for each topic. After a failed try, the loop waits 5 seconds and starts again. HTTP does not wait for the topics.

Only the role `workers` starts these components, and the timer workers with them. The role `api` starts none. The command `dev` runs both roles.

The stop order and its limits are:

| Step | Limit |
|------|-------|
| HTTP | 5 seconds |
| Consumers and timer workers, in parallel, after the worker context is canceled | 11 seconds |
| Publisher | 6 seconds |
| Cleanup | 7 seconds |

The sum is 29 seconds of the 30 that ECS gives. The publisher has its own context, because it stops after the consumers. A later step runs also when an earlier step fails.
