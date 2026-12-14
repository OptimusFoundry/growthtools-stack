# Kafka reference

The server publishes and consumes Kafka messages in one process. The client is `github.com/segmentio/kafka-go`, wrapped by `internal/infra/clients/kafka/`. The config variables are `EVENTS_BROKERS` and `EVENTS_CONSUMER_GROUP`.

Step 5 of the [saas-template 2.0 migration](../../../docs/superpowers/specs/2026-12-14-template-v2-migration-design.md) replaces this client with the template's Kafka runtime and an outbox.

## Topics

| Topic | Consumer |
|---|---|
| `post.publish` | `DispatchWorker` |
| `platform.publish.requested` | `MediaUploadWorker` |
| `platform.publish.ready` | `FinalizerWorker` |
| `analytics.collect` | `AnalyticsWorker` |
| `github.capture.requests` | `capture-worker/` (Node) |
| `github.capture.results` | `CaptureResultWorker` |
| `github.draft.generate` | `DraftGeneratorWorker` |
| `github.blog.generate` | `BlogGeneratorWorker` |
| `showcase.draft.generate` | `ShowcaseDraftGeneratorWorker` |
| `github.event` | `GitHubWorker`. Nothing publishes to this topic. |

The workers are in `internal/workers/`. Other workers, such as `SchedulerWorker` and `RetryWorker`, poll the database and consume no topic.

## Producer and worker conventions

- **Publish:** call `Producer.Publish(ctx, topic, key, payload)`. It writes the payload as JSON, with no envelope.
- **Key:** pass the UUID of the entity. The producer uses the `LeastBytes` balancer, which ignores the key, so Kafka does not keep the order of the messages for one entity.
- **Log fields:** before the first log call, add the relevant IDs to the context with `observability.WithFields`.
- **Handler errors:** the consumer logs the error, commits the message and continues. The message is not delivered again. If the work must not be lost, store the failure in the database.
- **Malformed messages:** log the message and return `nil`.
- **Duplicates:** Kafka can deliver a message two times. Write each handler so that a second run has no effect.
- **Shutdown:** `Consumer.Start` returns when the context is canceled. Do not log a clean stop as a failure.

## Adding a consumer

1. Declare the topic constant and the event struct in `internal/workers/`.
2. Write the worker. Its constructor calls `kafka.NewConsumer(brokers, groupID, topic, w.handle, logger)`.
3. Construct the worker in `internal/infra/bootstrap/workers.go`, and pass it to `deps.WorkerManager.Register`.
4. Write a table-driven unit test for the handler in `internal/workers/`.

The harness rule `backend-kafka-rules:K-5` names a `consumerSpec` entry. This repo has no `consumerSpec` until step 5 of the migration, so follow the steps above.
