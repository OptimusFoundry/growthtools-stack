# Safe publishing, PR 2: recovery sweep and scheduler claim — Tech Plan

**Epic:** MEER-70   **Brief:** docs/briefs/2026-12-14-safe-publishing-state.md   **Scope:** backend

This plan covers "PR 2: recovery sweep and scheduler claim" of the brief (AC6 to AC10). The tickets ship as one PR. No commit of the slice deploys alone. There is no migration and no webapp change.

## Slices
| Slice | Goal | Tickets |
|---|---|---|
| S1 | A lost event is sent again, a due post is sent one time, and a slow upload gets 15 minutes | MEER-82, MEER-83, MEER-84 |

## Flow

```mermaid
flowchart LR
  scheduled -->|SchedulerWorker claim, post has rows| publishing_post[post publishing]
  scheduled -->|SchedulerWorker claim, post has no rows| failed_post[post failed]
  publishing_post -->|one post.publish| DispatchWorker
  stale_pending[pending rows older than 10 minutes] -->|RecoveryWorker, one post.publish per post| DispatchWorker
  stale_queued[queued older than 10 minutes] -->|RecoveryWorker, platform.publish.requested| MediaUploadWorker
  stale_ready[media_ready older than 10 minutes] -->|RecoveryWorker, platform.publish.ready| FinalizerWorker
  awaiting_media -->|older than 15 minutes| failed_row[row failed]
```

## Shared contract

### Entities

No table, column, enum value or index changes. The sweep reads `platform_posts` by status, and that table is small.

### Scheduler claim

`GetDueScheduledPosts` stays as it is and gives the list. The scheduler then claims each post immediately before it sends the event of that post. One statement decides between `publishing` and `failed`, so a due post with no `platform_posts` rows never shows as `publishing`.

```go
ClaimDueScheduledPost(ctx context.Context, accountID, id uuid.UUID, now time.Time) (status string, claimed bool, err error)
```

```sql
UPDATE posts p
SET status = CASE
        WHEN EXISTS (SELECT 1 FROM platform_posts pp WHERE pp.post_id = p.id) THEN 'publishing'::post_status
        ELSE 'failed'::post_status
    END,
    updated_at = CURRENT_TIMESTAMP
WHERE p.id = $1
  AND p.account_id = $2
  AND p.status = 'scheduled'
  AND p.scheduled_at <= $3
  AND p.deleted_at IS NULL
RETURNING p.status
```

| Result | Meaning | The scheduler |
|---|---|---|
| `"publishing", true, nil` | This process won, and the post has rows | Sends one `post.publish` |
| `"failed", true, nil` | This process won, and the post has no rows | Logs at Error level. No event |
| `"", false, nil` | Another process moved the post, or the post is not due | Logs at Info level. No event |
| `"", false, err` | The database call failed | Logs at Error level and continues with the next post. No event |

### Recovery takes

A take finds the old rows, sets `updated_at` to now and returns the rows, in one statement. A second process skips the locked rows, and a taken row is not old for the next 10 minutes. The outer `WHERE` repeats the conditions. Use a common table expression. Do not use `IN (SELECT ... LIMIT ... FOR UPDATE)`, because PostgreSQL can run that subquery again and go past the limit.

```go
type StalePost struct {
	ID        uuid.UUID `db:"id"`
	AccountID uuid.UUID `db:"account_id"`
}

type StalePlatformPost struct {
	ID        uuid.UUID `db:"id"`
	PostID    uuid.UUID `db:"post_id"`
	AccountID uuid.UUID `db:"account_id"`
}

TakeStalePendingPosts(ctx context.Context, staleBefore time.Time, limit int) ([]StalePost, error)
TakeStalePlatformPosts(ctx context.Context, status string, staleBefore time.Time, limit int) ([]StalePlatformPost, error)
```

`TakeStalePendingPosts` takes the parent post, not the rows. This has two results:

- A post with many old `pending` rows gives one entry, so it gets one `post.publish`.
- The age is the later `updated_at` of the row and the parent. A draft from last week that the user published a moment ago has old rows and a new parent, so it is not taken (AC7).

The brief says that the statement updates and returns the rows. Here it updates `posts.updated_at` in place of `platform_posts.updated_at`. The condition on the parent then holds the post back for 10 minutes. `posts.updated_at` is in API responses, and no post list sorts by it.

```sql
WITH due AS (
    SELECT p.id
    FROM posts p
    WHERE p.status = 'publishing'
      AND p.deleted_at IS NULL
      AND p.updated_at < $1
      AND EXISTS (
          SELECT 1 FROM platform_posts pp
          WHERE pp.post_id = p.id AND pp.status = 'pending' AND pp.updated_at < $1
      )
    ORDER BY p.updated_at ASC
    LIMIT $2
    FOR UPDATE OF p SKIP LOCKED
)
UPDATE posts p
SET updated_at = CURRENT_TIMESTAMP
FROM due
WHERE p.id = due.id
  AND p.status = 'publishing'
  AND p.deleted_at IS NULL
  AND p.updated_at < $1
RETURNING p.id, p.account_id
```

`TakeStalePlatformPosts` serves `queued` and `media_ready`. For any other status it returns `ErrInvalidStaleStatus`, because a take of `awaiting_media` resets the age that the 15-minute limit measures. The query joins the parent for `account_id`, because `platform_posts` has no such column. It does not take a row whose parent is a draft or is scheduled.

```sql
WITH due AS (
    SELECT pp.id, p.account_id
    FROM platform_posts pp
    JOIN posts p ON p.id = pp.post_id
    WHERE pp.status = $1::platform_post_status
      AND pp.updated_at < $2
      AND p.deleted_at IS NULL
      AND p.status NOT IN ('draft', 'scheduled')
    ORDER BY pp.updated_at ASC
    LIMIT $3
    FOR UPDATE OF pp SKIP LOCKED
)
UPDATE platform_posts pp
SET updated_at = CURRENT_TIMESTAMP
FROM due
WHERE pp.id = due.id
  AND pp.status = $1::platform_post_status
  AND pp.updated_at < $2
  AND EXISTS (
      SELECT 1 FROM posts p2
      WHERE p2.id = pp.post_id
        AND p2.deleted_at IS NULL
        AND p2.status NOT IN ('draft', 'scheduled')
  )
RETURNING pp.id, pp.post_id, due.account_id
```

### Recovery events

`RecoveryWorker` runs each minute. A row is stale after 10 minutes. The limit is 50 for each state in each run.

| State | Topic | Key | Payload |
|---|---|---|---|
| `pending` | `post.publish` | post ID | `PublishEvent{PostID, AccountID}` |
| `queued` | `platform.publish.requested` | platform post ID | `asyncEvent{PlatformPostID, PostID, AccountID}` |
| `media_ready` | `platform.publish.ready` | platform post ID | `asyncEvent{PlatformPostID, PostID, AccountID}` |

- If a send fails, the worker logs the error and continues with the next row. The row stays in its state and comes back 10 minutes later.
- A second event for a row that another worker already took does nothing, because each consumer claims the row first (PR 1).
- A failed send of the scheduler needs no other rule: the post is in `publishing` with `pending` rows, so the sweep sends the event again after 10 minutes.

### Awaiting media limit

`ReadyReconciler` fails a row after 15 minutes in `awaiting_media`. The age comes from `updated_at`, so a poll must not change `updated_at`. A new store method writes only the handle:

```go
UpdateAwaitingMediaHandle(ctx context.Context, id uuid.UUID, handle json.RawMessage) (bool, error)
```

```sql
UPDATE platform_posts
SET media_handle = COALESCE($2::jsonb, media_handle)
WHERE id = $1
  AND status = 'awaiting_media'
```

`true` means that one row changed. `TransitionPlatformPost` does not change and still sets `updated_at`.

Two effects on `ListPlatformPostsAwaitingMedia` (oldest first, limit 50) are accepted, and the query does not change:

- **Starvation.** Today a poll moves the row to the end of the list. After this change, the 50 oldest rows stay first. Rows after the 50th wait until one of the first 50 leaves the state. Each row leaves in at most 15 minutes, so the list always moves. This needs more than 50 uploads in progress at the same time, and the volume is far below that. In the worst case, a row reaches 15 minutes without a poll and gets its normal retry. A rotating order needs a new column, so it needs a migration.
- **Deleted posts.** The list has no filter on `posts.deleted_at`. A row of a deleted post now leaves the state in at most 15 minutes. If it becomes ready first, `FinalizerWorker` cannot load the deleted post and writes `failed`. Nothing is published.

### Endpoints

No endpoint changes.

### Errors

No new HTTP error. There is one new sentinel error, `ErrInvalidStaleStatus`. The store errors are these:

- `failed to claim due scheduled post: %w`
- `failed to take stale pending posts: %w`
- `failed to take stale platform posts: %w`
- `failed to update awaiting media handle: %w`

### Deploy notes

- Before the merge, a person counts the rows that the first sweep takes: `queued` and `media_ready` rows older than 10 minutes with a live parent, and `pending` rows older than 10 minutes with a parent in `publishing`. The first sweep can publish this old content. A read-only count on 2026-12-14 at 04:40 UTC found no such row, and no live post in `scheduled` or `publishing`. The 246 old `pending` rows have draft or deleted parents, so the sweep does not take them. Count again immediately before the merge.
- During the deploy, an old scheduler can still send an event for a post without a claim. The claim of `DispatchWorker` keeps that harmless.
- After a revert, the old scheduler does not list a post in `publishing`. If the event of such a post is lost, a person must reset the post.

### Known limit

A claimed due post can have rows but no `pending` row. The post goes to `publishing`, and the event does nothing. If a row is in progress or has a retry that is due, the workers set the parent later. If every row is `published` or permanently `failed`, nothing sets the parent, and the post stays in `publishing`. Today such a post stays in `scheduled` and gets an event every 30 seconds. `SchedulePost` has no check on the status, so a user can cause this state. This plan does not change it.

### Callers

- `services/core/internal/infra/bootstrap/workers.go`: passes the Kafka producer to the scheduler as an `EventPublisher`, and registers the new worker.
- `services/core/internal/posts/processor/processor.go` unchanged: it sends `post.publish` as today.
- `services/core/internal/workers/dispatcher.go` unchanged: it claims each `pending` row.
- `services/core/internal/workers/retry.go` unchanged: it does not touch the swept states.

## Later parts

- MEER-70, PR 1 (claims and the `uploading` status, plan `docs/plans/2026-12-14-safe-publishing-claims.md`): merged. It covers AC1, AC2, AC3, AC4, AC5.

## Tickets

1. MEER-82 — Store: the scheduler claim, the recovery takes and the handle update
2. MEER-83 — Ready reconciler: the 15-minute limit, and the missing tests of PR 1
3. MEER-84 — Workers: the recovery sweep and the scheduler claim
