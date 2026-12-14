package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// PlatformPost represents a per-platform publish record
type PlatformPost struct {
	ID             uuid.UUID        `db:"id" json:"id"`
	PostID         uuid.UUID        `db:"post_id" json:"post_id"`
	Platform       string           `db:"platform" json:"platform"`
	PlatformPostID *string          `db:"platform_post_id" json:"platform_post_id,omitempty"`
	Status         string           `db:"status" json:"status"`
	Content        *string          `db:"content" json:"content,omitempty"`
	ThreadSegments *json.RawMessage `db:"thread_segments" json:"thread_segments,omitempty"`
	// MediaHandle carries whatever the platform returned during media
	// upload (container_id, media_id + processing state, blob ref,
	// jobId, etc.). Shape is adapter-owned — the pipeline workers pass
	// it through without cracking it open. Nil for text-only rows.
	MediaHandle   *json.RawMessage `db:"media_handle" json:"media_handle,omitempty"`
	PublishedAt   *time.Time       `db:"published_at" json:"published_at,omitempty"`
	ErrorMessage  *string          `db:"error_message" json:"error_message,omitempty"`
	Engagement    JSONB            `db:"engagement" json:"engagement"`
	AttemptCount  int              `db:"attempt_count" json:"attempt_count"`
	MaxAttempts   int              `db:"max_attempts" json:"max_attempts"`
	NextRetryAt   *time.Time       `db:"next_retry_at" json:"next_retry_at,omitempty"`
	LastAttemptAt *time.Time       `db:"last_attempt_at" json:"last_attempt_at,omitempty"`
	CreatedAt     time.Time        `db:"created_at" json:"created_at"`
	UpdatedAt     time.Time        `db:"updated_at" json:"updated_at"`
}

// RetryablePlatformPost extends PlatformPost with the parent post's account_id
type RetryablePlatformPost struct {
	PlatformPost
	AccountID uuid.UUID `db:"account_id"`
}

// CreatePlatformPostParams represents parameters for creating a platform post
type CreatePlatformPostParams struct {
	PostID         uuid.UUID
	Platform       string
	Content        *string
	ThreadSegments *json.RawMessage
}

const platformPostColumns = `id, post_id, platform, platform_post_id, status, content, thread_segments, media_handle, published_at, error_message, engagement, attempt_count, max_attempts, next_retry_at, last_attempt_at, created_at, updated_at`

const sqlCreatePlatformPost = `
INSERT INTO platform_posts (post_id, platform, content, thread_segments)
VALUES ($1, $2, $3, $4)
RETURNING ` + platformPostColumns

func (s *Store) CreatePlatformPost(ctx context.Context, params CreatePlatformPostParams) (PlatformPost, error) {
	var pp PlatformPost
	err := s.q(ctx).GetContext(ctx, &pp, sqlCreatePlatformPost, params.PostID, params.Platform, params.Content, params.ThreadSegments)
	if err != nil {
		return PlatformPost{}, fmt.Errorf("failed to create platform post: %w", err)
	}
	return pp, nil
}

const sqlGetPlatformPostsByPostID = `
SELECT ` + platformPostColumns + `
FROM platform_posts
WHERE post_id = $1
ORDER BY created_at ASC
`

func (s *Store) GetPlatformPostsByPostID(ctx context.Context, postID uuid.UUID) ([]PlatformPost, error) {
	posts := make([]PlatformPost, 0)
	err := s.q(ctx).SelectContext(ctx, &posts, sqlGetPlatformPostsByPostID, postID)
	if err != nil {
		return nil, fmt.Errorf("failed to get platform posts: %w", err)
	}
	return posts, nil
}

const sqlGetPlatformPostByID = `
SELECT ` + platformPostColumns + `
FROM platform_posts
WHERE id = $1
`

func (s *Store) GetPlatformPostByID(ctx context.Context, id uuid.UUID) (PlatformPost, error) {
	var pp PlatformPost
	err := s.q(ctx).GetContext(ctx, &pp, sqlGetPlatformPostByID, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return PlatformPost{}, ErrNotFound
		}
		return PlatformPost{}, fmt.Errorf("failed to get platform post: %w", err)
	}
	return pp, nil
}

// PlatformPostOwner is the account, the post and the platform of one platform post row.
type PlatformPostOwner struct {
	AccountID uuid.UUID `db:"account_id"`
	PostID    uuid.UUID `db:"post_id"`
	Platform  string    `db:"platform"`
}

// GetPlatformPostOwner returns the owner of a platform post. It returns ErrNotFound
// when the row is missing or its post is deleted.
func (s *Store) GetPlatformPostOwner(ctx context.Context, platformPostID uuid.UUID) (PlatformPostOwner, error) {
	var owner PlatformPostOwner
	err := s.q(ctx).GetContext(ctx, &owner, sqlGetPlatformPostOwner, platformPostID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return PlatformPostOwner{}, ErrNotFound
		}
		return PlatformPostOwner{}, fmt.Errorf("failed to get platform post owner: %w", err)
	}
	return owner, nil
}

const sqlGetPlatformPostOwner = `
SELECT p.account_id, pp.post_id, pp.platform
FROM platform_posts pp
JOIN posts p ON p.id = pp.post_id AND p.deleted_at IS NULL
WHERE pp.id = $1
`

const sqlUpdatePlatformPostStatus = `
UPDATE platform_posts
SET status = $2,
    platform_post_id = COALESCE($3, platform_post_id),
    published_at = $4,
    error_message = $5,
    attempt_count = COALESCE($6, attempt_count),
    next_retry_at = $7,
    last_attempt_at = COALESCE($8, last_attempt_at),
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
`

func (s *Store) UpdatePlatformPostStatus(ctx context.Context, id uuid.UUID, status string, platformPostID *string, publishedAt any, errorMessage *string, attemptCount *int, nextRetryAt *time.Time, lastAttemptAt *time.Time) error {
	res, err := s.q(ctx).ExecContext(ctx, sqlUpdatePlatformPostStatus, id, status, platformPostID, publishedAt, errorMessage, attemptCount, nextRetryAt, lastAttemptAt)
	if err != nil {
		return fmt.Errorf("failed to update platform post status: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// sqlClaimPlatformPostForPublishing atomically transitions a row from
// pending/failed → publishing. The conditional WHERE means only one
// concurrent caller can win the row; redelivered Kafka messages and
// concurrent worker instances see rows_affected=0 and skip.
const sqlClaimPlatformPostForPublishing = `
UPDATE platform_posts
SET status = 'publishing',
    last_attempt_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status IN ('pending', 'failed')
`

// ClaimPlatformPostForPublishing returns true if this caller successfully
// claimed the row (status flipped to publishing). False means another
// caller already claimed it, the row is already published, or the id
// does not exist.
func (s *Store) ClaimPlatformPostForPublishing(ctx context.Context, id uuid.UUID) (bool, error) {
	res, err := s.q(ctx).ExecContext(ctx, sqlClaimPlatformPostForPublishing, id)
	if err != nil {
		return false, fmt.Errorf("failed to claim platform post for publishing: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return rows == 1, nil
}

const sqlUpdatePlatformPostEngagement = `
UPDATE platform_posts
SET engagement = $2, updated_at = CURRENT_TIMESTAMP
WHERE id = $1
`

func (s *Store) UpdatePlatformPostEngagement(ctx context.Context, id uuid.UUID, engagement JSONB) error {
	res, err := s.q(ctx).ExecContext(ctx, sqlUpdatePlatformPostEngagement, id, engagement)
	if err != nil {
		return fmt.Errorf("failed to update platform post engagement: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

const sqlDeletePlatformPostsByPostID = `
DELETE FROM platform_posts
WHERE post_id = $1
`

func (s *Store) DeletePlatformPostsByPostID(ctx context.Context, postID uuid.UUID) error {
	_, err := s.q(ctx).ExecContext(ctx, sqlDeletePlatformPostsByPostID, postID)
	if err != nil {
		return fmt.Errorf("failed to delete platform posts: %w", err)
	}
	return nil
}

// GetRetryablePlatformPosts finds failed platform posts that are ready for retry
const sqlGetRetryablePlatformPosts = `
SELECT pp.id, pp.post_id, pp.platform, pp.platform_post_id, pp.status, pp.content, pp.thread_segments, pp.media_handle,
       pp.published_at, pp.error_message, pp.engagement, pp.attempt_count, pp.max_attempts,
       pp.next_retry_at, pp.last_attempt_at, pp.created_at, pp.updated_at,
       p.account_id
FROM platform_posts pp
JOIN posts p ON p.id = pp.post_id
WHERE pp.status = 'failed'
  AND pp.attempt_count < pp.max_attempts
  AND pp.next_retry_at IS NOT NULL
  AND pp.next_retry_at <= $1
  AND p.deleted_at IS NULL
ORDER BY pp.next_retry_at ASC
LIMIT $2
`

func (s *Store) GetRetryablePlatformPosts(ctx context.Context, now time.Time, limit int) ([]RetryablePlatformPost, error) {
	posts := make([]RetryablePlatformPost, 0)
	err := s.q(ctx).SelectContext(ctx, &posts, sqlGetRetryablePlatformPosts, now, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get retryable platform posts: %w", err)
	}
	return posts, nil
}

// GetStuckPublishingPlatformPosts finds platform posts stuck in publishing state
const sqlGetStuckPublishingPlatformPosts = `
SELECT pp.id, pp.post_id, pp.platform, pp.platform_post_id, pp.status, pp.content, pp.thread_segments, pp.media_handle,
       pp.published_at, pp.error_message, pp.engagement, pp.attempt_count, pp.max_attempts,
       pp.next_retry_at, pp.last_attempt_at, pp.created_at, pp.updated_at,
       p.account_id
FROM platform_posts pp
JOIN posts p ON p.id = pp.post_id
WHERE pp.status = 'publishing'
  AND pp.updated_at < $1
  AND p.deleted_at IS NULL
ORDER BY pp.updated_at ASC
LIMIT $2
`

func (s *Store) GetStuckPublishingPlatformPosts(ctx context.Context, stuckBefore time.Time, limit int) ([]RetryablePlatformPost, error) {
	posts := make([]RetryablePlatformPost, 0)
	err := s.q(ctx).SelectContext(ctx, &posts, sqlGetStuckPublishingPlatformPosts, stuckBefore, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get stuck publishing platform posts: %w", err)
	}
	return posts, nil
}

// TransitionPlatformPostParams describes one conditional status move.
type TransitionPlatformPostParams struct {
	ID          uuid.UUID
	From        string
	To          string
	MediaHandle json.RawMessage // empty keeps the stored handle
}

const sqlTransitionPlatformPost = `
UPDATE platform_posts
SET status = $3::platform_post_status,
    media_handle = COALESCE($4::jsonb, media_handle),
    error_message = NULL,
    next_retry_at = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = $2::platform_post_status
RETURNING ` + platformPostColumns

// TransitionPlatformPost moves a row from From to To only if the row is in From.
// One conditional UPDATE decides the winner, so concurrent callers cannot both claim.
func (s *Store) TransitionPlatformPost(ctx context.Context, params TransitionPlatformPostParams) (PlatformPost, bool, error) {
	var handle any
	if len(params.MediaHandle) > 0 {
		handle = []byte(params.MediaHandle)
	}
	var pp PlatformPost
	err := s.q(ctx).GetContext(ctx, &pp, sqlTransitionPlatformPost, params.ID, params.From, params.To, handle)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return PlatformPost{}, false, nil
		}
		return PlatformPost{}, false, fmt.Errorf("failed to transition platform post: %w", err)
	}
	return pp, true, nil
}

const sqlClaimPlatformPostForRetry = `
UPDATE platform_posts
SET status = 'publishing',
    error_message = NULL,
    next_retry_at = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'failed'
  AND attempt_count < max_attempts
  AND next_retry_at IS NOT NULL
  AND next_retry_at <= $2
RETURNING ` + platformPostColumns

// ClaimPlatformPostForRetry moves a due failed row into publishing.
func (s *Store) ClaimPlatformPostForRetry(ctx context.Context, id uuid.UUID, now time.Time) (PlatformPost, bool, error) {
	var pp PlatformPost
	err := s.q(ctx).GetContext(ctx, &pp, sqlClaimPlatformPostForRetry, id, now)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return PlatformPost{}, false, nil
		}
		return PlatformPost{}, false, fmt.Errorf("failed to claim platform post for retry: %w", err)
	}
	return pp, true, nil
}

// FailPlatformPostParams describes one conditional write of failed.
type FailPlatformPostParams struct {
	ID            uuid.UUID
	From          string // the working state that the caller holds
	AttemptCount  int    // attempt_count of the row that the caller holds
	ErrorMessage  string
	NextRetryAt   *time.Time // nil means no automatic retry
	UpdatedBefore *time.Time // only the stuck rules set it
}

const sqlFailPlatformPost = `
UPDATE platform_posts
SET status = 'failed',
    error_message = $4,
    attempt_count = attempt_count + 1,
    next_retry_at = $5,
    last_attempt_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = $2::platform_post_status
  AND attempt_count = $3
  AND ($6::timestamptz IS NULL OR updated_at < $6::timestamptz)
`

// FailPlatformPost writes failed only if the row still matches From and AttemptCount.
// A row that moved on is not an error: the result is false.
func (s *Store) FailPlatformPost(ctx context.Context, params FailPlatformPostParams) (bool, error) {
	res, err := s.q(ctx).ExecContext(ctx, sqlFailPlatformPost, params.ID, params.From, params.AttemptCount, params.ErrorMessage, params.NextRetryAt, params.UpdatedBefore)
	if err != nil {
		return false, fmt.Errorf("failed to mark platform post failed: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return rows == 1, nil
}

const sqlGetStuckUploadingPlatformPosts = `
SELECT pp.id, pp.post_id, pp.platform, pp.platform_post_id, pp.status, pp.content, pp.thread_segments, pp.media_handle,
       pp.published_at, pp.error_message, pp.engagement, pp.attempt_count, pp.max_attempts,
       pp.next_retry_at, pp.last_attempt_at, pp.created_at, pp.updated_at,
       p.account_id
FROM platform_posts pp
JOIN posts p ON p.id = pp.post_id
WHERE pp.status = 'uploading'
  AND pp.updated_at < $1
  AND p.deleted_at IS NULL
ORDER BY pp.updated_at ASC
LIMIT $2
`

// GetStuckUploadingPlatformPosts finds platform posts stuck in uploading state.
func (s *Store) GetStuckUploadingPlatformPosts(ctx context.Context, stuckBefore time.Time, limit int) ([]RetryablePlatformPost, error) {
	posts := make([]RetryablePlatformPost, 0)
	err := s.q(ctx).SelectContext(ctx, &posts, sqlGetStuckUploadingPlatformPosts, stuckBefore, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get stuck uploading platform posts: %w", err)
	}
	return posts, nil
}

// -----------------------------------------------------------------------------
// Async publish pipeline — state transitions owned by the new workers
// (dispatcher, uploader, reconciler, finalizer). These share a few
// primitives that the old blocking PublishWorker didn't need.
// -----------------------------------------------------------------------------

const sqlListPlatformPostsAwaitingMedia = `
SELECT pp.id, pp.post_id, pp.platform, pp.platform_post_id, pp.status, pp.content, pp.thread_segments, pp.media_handle,
       pp.published_at, pp.error_message, pp.engagement, pp.attempt_count, pp.max_attempts,
       pp.next_retry_at, pp.last_attempt_at, pp.created_at, pp.updated_at,
       p.account_id
FROM platform_posts pp
JOIN posts p ON p.id = pp.post_id
WHERE pp.status = 'awaiting_media'
ORDER BY pp.updated_at ASC
LIMIT $1
`

// ListPlatformPostsAwaitingMedia is the reconciler's primary query.
// Returns rows oldest-first so slow-moving platforms get pressure
// before fresh ones. Limit keeps each tick bounded.
func (s *Store) ListPlatformPostsAwaitingMedia(ctx context.Context, limit int) ([]RetryablePlatformPost, error) {
	posts := make([]RetryablePlatformPost, 0)
	if err := s.q(ctx).SelectContext(ctx, &posts, sqlListPlatformPostsAwaitingMedia, limit); err != nil {
		return nil, fmt.Errorf("failed to list platform posts awaiting media: %w", err)
	}
	return posts, nil
}

// ErrInvalidStaleStatus means that a take got a status that it must not bump.
var ErrInvalidStaleStatus = errors.New("platform post status cannot be taken")

// StalePlatformPost is a platform post row that a recovery take returned.
type StalePlatformPost struct {
	ID        uuid.UUID `db:"id"`
	PostID    uuid.UUID `db:"post_id"`
	AccountID uuid.UUID `db:"account_id"`
}

// The take has no account_id condition: a background worker serves all accounts.
// A common table expression keeps the limit exact; IN (SELECT ... FOR UPDATE) can run twice.
const sqlTakeStalePlatformPosts = `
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
`

// TakeStalePlatformPosts returns each old row in status and marks it as taken.
// It serves only queued and media_ready. A pending row needs the parent-age rule of
// TakeStalePendingPosts, and awaiting_media uses updated_at as its age clock, so a take must not bump it.
func (s *Store) TakeStalePlatformPosts(ctx context.Context, status string, staleBefore time.Time, limit int) ([]StalePlatformPost, error) {
	if status != PlatformPostStatusQueued && status != PlatformPostStatusMediaReady {
		return nil, fmt.Errorf("%w: %q", ErrInvalidStaleStatus, status)
	}
	posts := make([]StalePlatformPost, 0)
	if err := s.q(ctx).SelectContext(ctx, &posts, sqlTakeStalePlatformPosts, status, staleBefore, limit); err != nil {
		return nil, fmt.Errorf("failed to take stale platform posts: %w", err)
	}
	return posts, nil
}

const sqlUpdateAwaitingMediaHandle = `
UPDATE platform_posts
SET media_handle = COALESCE($2::jsonb, media_handle)
WHERE id = $1
  AND status = 'awaiting_media'
`

// UpdateAwaitingMediaHandle saves a media handle of an awaiting_media row without a change of updated_at.
func (s *Store) UpdateAwaitingMediaHandle(ctx context.Context, id uuid.UUID, handle json.RawMessage) (bool, error) {
	var h any
	if len(handle) > 0 {
		h = []byte(handle)
	}
	res, err := s.q(ctx).ExecContext(ctx, sqlUpdateAwaitingMediaHandle, id, h)
	if err != nil {
		return false, fmt.Errorf("failed to update awaiting media handle: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read rows affected: %w", err)
	}
	return n == 1, nil
}

// ResetPlatformPostsForRetry resets permanently failed platform_posts so they can be retried
const sqlResetPlatformPostsForRetry = `
UPDATE platform_posts
SET status = 'pending',
    attempt_count = 0,
    next_retry_at = CURRENT_TIMESTAMP,
    error_message = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE post_id = $1
  AND status = 'failed'
  AND (attempt_count >= max_attempts OR next_retry_at IS NULL)
`

func (s *Store) ResetPlatformPostsForRetry(ctx context.Context, postID uuid.UUID) error {
	_, err := s.q(ctx).ExecContext(ctx, sqlResetPlatformPostsForRetry, postID)
	if err != nil {
		return fmt.Errorf("failed to reset platform posts for retry: %w", err)
	}
	return nil
}

// GetPublishedPlatformPostsForAnalytics finds published platform posts on X, Threads,
// and BlueSky that were published after cutoff, suitable for analytics collection.
const sqlGetPublishedPlatformPostsForAnalytics = `
SELECT pp.id, pp.post_id, pp.platform, pp.platform_post_id, pp.status, pp.content, pp.thread_segments, pp.media_handle,
       pp.published_at, pp.error_message, pp.engagement, pp.attempt_count, pp.max_attempts,
       pp.next_retry_at, pp.last_attempt_at, pp.created_at, pp.updated_at,
       p.account_id
FROM platform_posts pp
JOIN posts p ON p.id = pp.post_id
WHERE pp.status = 'published'
  AND pp.platform_post_id IS NOT NULL
  AND pp.platform_post_id <> ''
  AND pp.published_at > $1
  AND pp.platform IN ('x', 'threads', 'bluesky')
  AND pp.analytics_unavailable_at IS NULL
  AND p.deleted_at IS NULL
ORDER BY pp.published_at DESC
LIMIT 500
`

func (s *Store) GetPublishedPlatformPostsForAnalytics(ctx context.Context, cutoff time.Time) ([]RetryablePlatformPost, error) {
	posts := make([]RetryablePlatformPost, 0)
	err := s.q(ctx).SelectContext(ctx, &posts, sqlGetPublishedPlatformPostsForAnalytics, cutoff)
	if err != nil {
		return nil, fmt.Errorf("failed to get published platform posts for analytics: %w", err)
	}
	return posts, nil
}

const sqlMarkPlatformPostAnalyticsUnavailable = `
UPDATE platform_posts
SET analytics_unavailable_at = NOW(), updated_at = NOW()
WHERE id = $1 AND analytics_unavailable_at IS NULL
`

// MarkPlatformPostAnalyticsUnavailable flags a platform post so analytics
// collection stops querying for it (e.g. after the platform returns not-found).
// Idempotent: no-op if already marked.
func (s *Store) MarkPlatformPostAnalyticsUnavailable(ctx context.Context, id uuid.UUID) error {
	_, err := s.q(ctx).ExecContext(ctx, sqlMarkPlatformPostAnalyticsUnavailable, id)
	if err != nil {
		return fmt.Errorf("failed to mark platform post analytics unavailable: %w", err)
	}
	return nil
}
