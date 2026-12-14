# Safe publishing state

**Epic:** MEER-70
Date: 2026-12-14
Type: bugfix
Services: services/core, database

This brief covers step 4 of the [approved design](../superpowers/specs/2026-12-14-template-v2-migration-design.md). The design is the source. This brief adds the split into PRs and the facts from the code.

## Problem

The publishing workers read a status and then write it, with no guard. Two processes can publish the same post, and each rolling deploy runs two processes for a short time. If an event is lost, its row stays in `pending`, `queued` or `media_ready` with no recovery.

## Scope

The work ships as two PRs, in this order. Each PR deploys and reverts alone.

### PR 1: claims and the `uploading` status

- A migration adds `uploading` to `platform_post_status`. No statement in that migration uses the new value, because Postgres refuses it in the same transaction.
- Each worker takes its row with one conditional `UPDATE ... RETURNING`. It uses the returned row, not the row that it read before. If no row returns, the worker logs the skip and stops without an error.

| Worker | Transition |
|---|---|
| `DispatchWorker` | `pending` to `queued` |
| `MediaUploadWorker` | `queued` to `uploading`, before any platform call |
| `MediaUploadWorker` | `uploading` to `awaiting_media`, `media_ready` or `published` |
| `ReadyReconciler` | `awaiting_media` to `media_ready`. Only the winner sends the event. |
| `FinalizerWorker` | `media_ready` to `publishing`, before `Finalize` |
| `RetryWorker` | `failed` to `publishing`, before any platform call |

- The claim of `RetryWorker` repeats the conditions `attempt_count < max_attempts` and `next_retry_at <= now`. The worker reads a batch first, so another process can finish an attempt before the claim.
- A write of `failed` is conditional on the working state that the worker holds. A slow worker then cannot overwrite the result of another worker.
- A write of `published` after the platform accepts a post is not conditional. If the write is lost, a retry posts twice.
- The handle update of `ReadyReconciler` for media that is not ready applies only while the row is in `awaiting_media`.
- `RetryWorker` marks rows in `uploading` for more than 15 minutes as `failed`, so that the normal retry applies. The rule ships in this PR. Today Kafka delivers the event again after a process dies in an upload, and the claim makes that event a no-op.
- The 5-minute rule for `publishing` stays. Both rules change a row only if it is still in the stuck state and still old.
- API responses that show the platform status return `queued` for `uploading`. `GetPostWithPlatformPosts` returns the store row as it is today.

### PR 2: recovery sweep and scheduler claim

- A sweep sends the event again for rows that are more than 10 minutes old:
  - `pending`, with the parent in `publishing`: `post.publish`
  - `queued`: `platform.publish.requested`
  - `media_ready`: `platform.publish.ready`
- For `pending`, measure the age from the later `updated_at` of the row and its parent. The row of an old draft is old at the moment that the user publishes it.
- The sweep takes its batch with one `UPDATE` that sets `updated_at` and returns the rows. A row then comes back only after 10 more minutes, two processes do not send the same row, and old rows do not block the batch limit.
- The sweep skips posts with `deleted_at` set.
- `SchedulerWorker` claims a due post with a conditional change from `scheduled` to `publishing`, and then sends the event. The claim and the sweep ship together, because only the sweep recovers a lost event after the claim.
- If a claimed post has no `platform_posts` rows, it changes to `failed`. Without this rule, it stays in `publishing` with nothing to recover it.
- `ReadyReconciler` fails a row that is in `awaiting_media` for more than 15 minutes, and the normal retry applies. The user approved this limit on 2026-12-14. The current limit is 3 minutes, but it never expires, because each poll sets `updated_at`. The handle update of a poll must not set `updated_at`, so that the age counts from the entry into `awaiting_media`.

### Out

- The outbox, new topics, consumer retries and the split into processes (steps 5 and 6).
- The crash after a platform accepts a post and before the result is saved. The design lists it as a non-goal.
- `PublishWorker` in `internal/workers/publish.go`. Nothing starts it. Its helper functions are in use.
- Webapp changes.

## Constraints

- A merge deploys to production. The migration runs before the new code, so the old code must work with the new enum value.
- The store methods use `s.q(ctx)`.
- The user approves each merge.

## Acceptance checks

PR 1:

- [ ] AC1: For each transition in the table, a store test on real Postgres runs two claims at the same time, and one wins.
- [ ] AC2: For each worker, a test shows that a lost claim makes no platform call and sends no event.
- [ ] AC3: A late `failed` write does not change a row that another worker moved on. A `published` write always applies.
- [ ] AC4: A row in `uploading` for more than 15 minutes becomes `failed` with a retry time. A newer row does not change.
- [ ] AC5: `GET` of a post with a row in `uploading` returns the platform status `queued`.

PR 2:

- [ ] AC6: For each of the three states, a test shows that an old row gets its event again and a new row does not.
- [ ] AC7: A draft that is older than 10 minutes and was published a moment ago gets no second event.
- [ ] AC8: Two schedulers at the same time send one event for one due post.
- [ ] AC9: A due post with no `platform_posts` rows ends in `failed`.
- [ ] AC10: A row that is polled many times and is in `awaiting_media` for more than 15 minutes becomes `failed`. A row at 14 minutes does not change.
