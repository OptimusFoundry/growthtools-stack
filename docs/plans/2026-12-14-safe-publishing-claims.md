# Safe publishing, PR 1: claims and the uploading status — Tech Plan

**Epic:** MEER-70   **Brief:** docs/briefs/2026-12-14-safe-publishing-state.md   **Scope:** backend

This plan covers "PR 1: claims and the `uploading` status" of the brief (AC1 to AC5). The tickets ship as one PR. No commit of the slice deploys alone.

## Slices
| Slice | Goal | Tickets |
|---|---|---|
| S1 | Each publishing worker claims its row before it acts, and a row cannot stay in `uploading` | MEER-78, MEER-79, MEER-80, MEER-81 |

## Flow

```mermaid
flowchart LR
  pending -->|DispatchWorker| queued
  queued -->|MediaUploadWorker| uploading
  uploading -->|handle not ready| awaiting_media
  uploading -->|ready now| media_ready
  uploading -->|synchronous adapter, not conditional| published
  awaiting_media -->|ReadyReconciler| media_ready
  media_ready -->|FinalizerWorker| publishing
  publishing -->|not conditional| published
  uploading -->|error, or older than 15 minutes| failed
  awaiting_media -->|error| failed
  publishing -->|error, or older than 5 minutes| failed
  failed -->|RetryWorker, due and under max_attempts| publishing
```

## Shared contract

### Entities

`platform_post_status` gets one new enum value, `uploading`. No statement in that migration uses the value. The Go constant is `store.PlatformPostStatusUploading = "uploading"`. The table `platform_posts` gets no new column.

### Claim contract

The store has one method for the transitions that depend only on the current status. It has one method for the retry claim, which has more conditions. It has one method for the conditional write of `failed`. All three use `s.q(ctx)`.

```go
type TransitionPlatformPostParams struct {
	ID          uuid.UUID
	From        string
	To          string
	MediaHandle json.RawMessage // empty keeps the stored handle
}

TransitionPlatformPost(ctx context.Context, params TransitionPlatformPostParams) (PlatformPost, bool, error)
ClaimPlatformPostForRetry(ctx context.Context, id uuid.UUID, now time.Time) (PlatformPost, bool, error)

type FailPlatformPostParams struct {
	ID            uuid.UUID
	From          string     // the working state that the caller holds
	AttemptCount  int        // attempt_count of the row that the caller holds
	ErrorMessage  string
	NextRetryAt   *time.Time // nil means no automatic retry
	UpdatedBefore *time.Time // only the stuck rules set it
}

FailPlatformPost(ctx context.Context, params FailPlatformPostParams) (bool, error)
GetStuckUploadingPlatformPosts(ctx context.Context, stuckBefore time.Time, limit int) ([]RetryablePlatformPost, error)
```

The bool and the error have separate meanings:

| Result | Meaning | The caller |
|---|---|---|
| `row, true, nil` | This caller won. `row` is the row after the update. | Continues with `row`, not with a row that it read before |
| `PlatformPost{}, false, nil` | Not claimed: another process moved the row, or the ID does not exist | Logs at Info level and stops work on the row. No platform write call, no event, no status write, no error |
| `PlatformPost{}, false, err` | The database call failed | Logs or returns the error. No platform write call, no event |

`FailPlatformPost` uses the same bool. `false, nil` means that the write did not apply.

### Claim SQL

`TransitionPlatformPost`:

```sql
UPDATE platform_posts
SET status = $3,
    media_handle = COALESCE($4, media_handle),
    error_message = NULL,
    next_retry_at = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = $2
RETURNING <platformPostColumns>
```

`ClaimPlatformPostForRetry`:

```sql
UPDATE platform_posts
SET status = 'publishing',
    error_message = NULL,
    next_retry_at = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'failed'
  AND attempt_count < max_attempts
  AND next_retry_at <= $2
RETURNING <platformPostColumns>
```

`FailPlatformPost`:

```sql
UPDATE platform_posts
SET status = 'failed',
    error_message = $4,
    attempt_count = attempt_count + 1,
    next_retry_at = $5,
    last_attempt_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = $2
  AND attempt_count = $3
  AND ($6::timestamptz IS NULL OR updated_at < $6)
```

### Attempt count

- A claim never changes `attempt_count`. Only the write of a result adds 1, so one attempt counts one time.
- `FailPlatformPost` adds 1 in SQL. The caller passes the count of the row that it holds, not the count plus 1.
- A write of `published` uses `UpdatePlatformPostStatus` with the claimed `AttemptCount` plus 1.
- A process that dies after a claim adds nothing. The stuck rule then writes `failed` and adds 1. Today the finalizer adds 1 at `publishing` and the stuck rule adds 1 again.
- The condition `attempt_count = $3` identifies the attempt. Without it, this sequence goes wrong: a slow finalizer holds `publishing`, the 5-minute rule fails the row, `RetryWorker` claims it into `publishing`, and the late `failed` write of the finalizer then matches the claim of `RetryWorker`.

### Claim placement

- `MediaUploadWorker` and `FinalizerWorker` claim as the first step after they decode the event. The claim replaces `GetPlatformPostByID`. It comes before the load of the parent post and the connection, and before the token refresh, because a token refresh is a platform call.
- After a claim, each exit of the handler writes a result or a transition. A load that returns an error, the load of the parent post included, calls `markFailed`, and the handler returns `nil`. It does not return the error, because the Kafka consumer commits the message in both cases and the row would stay claimed.
- If the `failed` write also fails, the stuck rule recovers the row: 15 minutes for `uploading`, 5 minutes for `publishing`.
- `RetryWorker` loads the parent post, the connections and the media first. If the post or the connections do not load, the rows stay `failed` and due, and the next tick tries again. It then claims each row immediately before the work on that row. It does not claim the batch, because rows at the end of a slow batch would pass the 5-minute rule.
- `ReadyReconciler` polls `CheckReady` before its claim, as the brief says. `CheckReady` only reads the state of the upload. Only the winner of `awaiting_media` to `media_ready` sends the event.

### Parent status

A worker updates the status of the parent post only after its own write applied. A worker that lost a claim, or whose `failed` write did not apply, does not touch the parent. Otherwise it can read an old state and set the parent back to `publishing` after the winner set `published`.

### Exceptions to the claims

- `uploading` to `published` and `publishing` to `published` are not conditional. They are writes of a result after the platform accepts a post, so AC1 has no race test for them. AC3 covers them.
- `awaiting_media` to `awaiting_media` stores a new handle. It uses `TransitionPlatformPost`, so it applies only while the row is in `awaiting_media`. It also sets `updated_at`, as today, so the 3-minute deadline of `ReadyReconciler` behaves as today. PR 2 changes the deadline to 15 minutes and stops this write of `updated_at` (AC10). Do not change either in this plan.

### Endpoints

Two responses show the status of a platform post. Both return `queued` for `uploading`, and every other status stays the same:

- `GET /api/protected/posts/:id/details`: the platform statuses, from `GetPostWithPlatformPosts`.
- `GET /api/protected/posts/:id/analytics`: the platform statuses, from `GetPostAnalytics`.

The store returns the raw status, because the workers need it.

### Errors

No new HTTP error and no new sentinel error.

### Deploy notes

- The old code works with the new enum value: its status switches put an unknown status in the in-progress case. During the deploy, an old process can show `uploading` in an API response.
- The old code does not claim. The race therefore stays possible during the deploy of this PR.
- After a revert, the old code has no rule for `uploading`. A person must set the rows that are left in `uploading` to `failed` with a retry time.
- If an event is lost after a claim, the row stays in `queued` or `media_ready`, as today. PR 2 adds the sweep.

### Callers

- `services/core/internal/workers/publish.go` unchanged: nothing starts `PublishWorker`. It keeps `ClaimPlatformPostForPublishing` and `UpdatePlatformPostStatus`.
- `services/core/internal/workers/publish_test.go` unchanged: the fields that it uses in `mockPublishStore` stay.
- `services/core/internal/workers/analytics.go` unchanged: it declares its own store interface with `GetPlatformPostByID`.
- `services/core/internal/workers/post_spec_test.go` unchanged: it uses `mockAsyncStore` only for media.
- `services/core/internal/infra/bootstrap/workers.go` unchanged: no constructor changes.

## Later parts

- MEER-70, PR 2 (recovery sweep, scheduler claim and the 15-minute limit for `awaiting_media`): it gets its own plan after PR 1 is built. It covers AC6, AC7, AC8, AC9, AC10.

## Tickets

1. MEER-78 — Store: the uploading status, the claims and the conditional failed write
2. MEER-79 — API: show uploading as queued
3. MEER-80 — Workers: claims in the dispatcher, uploader, reconciler and finalizer
4. MEER-81 — Retry worker: claim before the publish, and fail rows that stay in uploading
