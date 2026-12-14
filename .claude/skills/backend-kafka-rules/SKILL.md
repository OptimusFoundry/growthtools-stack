---
name: backend-kafka-rules
description: Gives the five Kafka rules for event-driven code in the Go services under services/ and in platform/. They cover the partition key, context fields before a log call, worker errors, a stop through context cancel and the wiring of a new consumer. Use when a task writes, edits, tests or reviews event-driven code in a service under services/. This includes a producer under `internal/[feature]/producer/`, a worker under `internal/[feature]/worker/` and the bootstrap code that starts a consumer.
---

# Kafka producer and worker rules (Go services)

These rules apply to each Kafka producer, each worker and each consumer entry across `services/<svc>/` and `platform/`. Each rule is one line. The arrow at the end of a rule points to the doc section that holds the worked example. When you need the example or the full reason, read that section.

## Rules

- **K-1** If the events of one entity must stay in order, set `EventMessage.PartitionKey` to the entity universally unique identifier (UUID). Otherwise, leave it unset, and the key falls back to `AccountID`. Do not leave both empty, because a message with no key can go to any partition and lose its order. `→ services/core/docs/KAFKA.md#producer-and-worker-conventions`
- **K-2** Before the first log call, add `event_type` and the relevant IDs to the context with `observability.WithFields`. This rule applies to producers and workers. `→ services/core/docs/KAFKA.md#producer-and-worker-conventions`
- **K-3** If a worker fails on one message, log the error and continue. For a malformed message, log it and return `nil`. Do not crash the consume loop on one bad event, because the loop then stops for all other events. `→ services/core/docs/KAFKA.md#producer-and-worker-conventions`
- **K-4** If the worker stops through `ctx.Done()`, check `errors.Is(err, context.Canceled)`. Do not log a clean shutdown as a failure, because each deploy then reports a false error. `→ services/core/docs/KAFKA.md#producer-and-worker-conventions`
- **K-5** To add a consumer, add the structs in `events/events.go`, an `EventProcessor` in the feature package, one `consumerSpec` entry in `bootstrap.go` and its test. Do not edit the server or `Cleanup`, because the `consumerSpec` entry is the only wiring that a consumer needs. `→ services/core/docs/KAFKA.md#adding-a-consumer`

## Gotchas

- The reader can return `context.Canceled` wrapped in another error. A plain `err == context.Canceled` check misses it, so use `errors.Is` as K-4 says.
- A log call before the `observability.WithFields` call has no `event_type`. A log search for that event then misses the line.

## Findings

When you flag a violation, cite the rule ID, for example `K-1: per-job event published with no partition key`. A reviewer can check a finding that names a rule ID. A finding such as "ordering problem" names no rule, so a reviewer cannot check it.
