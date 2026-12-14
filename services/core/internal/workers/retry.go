package workers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/platform/adapters"

	"github.com/google/uuid"
)

// RetryStore defines store operations needed by the retry worker
type RetryStore interface {
	GetRetryablePlatformPosts(ctx context.Context, now time.Time, limit int) ([]store.RetryablePlatformPost, error)
	GetStuckPublishingPlatformPosts(ctx context.Context, stuckBefore time.Time, limit int) ([]store.RetryablePlatformPost, error)
	GetStuckUploadingPlatformPosts(ctx context.Context, stuckBefore time.Time, limit int) ([]store.RetryablePlatformPost, error)
	ClaimPlatformPostForRetry(ctx context.Context, id uuid.UUID, now time.Time) (store.PlatformPost, bool, error)
	FailPlatformPost(ctx context.Context, params store.FailPlatformPostParams) (bool, error)
	GetPostByID(ctx context.Context, accountID, id uuid.UUID) (store.Post, error)
	GetPlatformPostsByPostID(ctx context.Context, postID uuid.UUID) ([]store.PlatformPost, error)
	ListPlatformConnectionsByAccount(ctx context.Context, accountID uuid.UUID) ([]store.PlatformConnection, error)
	UpdatePlatformPostStatus(ctx context.Context, id uuid.UUID, status string, platformPostID *string, publishedAt any, errMessage *string, attemptCount *int, nextRetryAt *time.Time, lastAttemptAt *time.Time) error
	UpdatePostStatus(ctx context.Context, accountID, id uuid.UUID, status string, publishedAt *time.Time) error
	GetMediaByIDs(ctx context.Context, ids []uuid.UUID) ([]store.Media, error)
}

// RetryWorker polls for failed/stuck platform posts and retries publishing
type RetryWorker struct {
	store                RetryStore
	registry             *adapters.AdapterRegistry
	tokenRefresher       TokenRefresher
	urlSigner            URLSigner
	logger               *observability.Logger
	interval             time.Duration
	stuckThreshold       time.Duration
	uploadStuckThreshold time.Duration
}

// NewRetryWorker creates a new retry worker
func NewRetryWorker(retryStore RetryStore, registry *adapters.AdapterRegistry, tokenRefresher TokenRefresher, logger *observability.Logger) *RetryWorker {
	return &RetryWorker{
		store:                retryStore,
		registry:             registry,
		tokenRefresher:       tokenRefresher,
		logger:               logger,
		interval:             30 * time.Second,
		stuckThreshold:       5 * time.Minute,
		uploadStuckThreshold: 15 * time.Minute,
	}
}

// SetURLSigner wires the presigner used to turn s3:// media URLs into
// HTTPS URLs the adapters can fetch. Nil leaves URLs untouched.
func (w *RetryWorker) SetURLSigner(signer URLSigner) {
	w.urlSigner = signer
}

func (w *RetryWorker) Start(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			// select picks at random when both cases are ready
			if ctx.Err() != nil {
				return nil
			}
			if err := w.processRetries(ctx); err != nil && !errors.Is(err, context.Canceled) {
				w.logger.Error(ctx, "failed to process retries", err)
			}
			if err := w.recoverStuckPublishing(ctx); err != nil && !errors.Is(err, context.Canceled) {
				w.logger.Error(ctx, "failed to recover stuck publishing", err)
			}
			if err := w.recoverStuckUploading(ctx); err != nil && !errors.Is(err, context.Canceled) {
				w.logger.Error(ctx, "failed to recover stuck uploading", err)
			}
		}
	}
}

func (w *RetryWorker) processRetries(ctx context.Context) error {
	now := time.Now()
	retryable, err := w.store.GetRetryablePlatformPosts(ctx, now, 50)
	if err != nil {
		return fmt.Errorf("failed to get retryable posts: %w", err)
	}

	if len(retryable) == 0 {
		return nil
	}

	w.logger.Info(ctx, fmt.Sprintf("found %d platform posts to retry", len(retryable)))

	// Group by post_id to batch connection lookups
	byPost := make(map[uuid.UUID][]store.RetryablePlatformPost)
	for _, rp := range retryable {
		byPost[rp.PostID] = append(byPost[rp.PostID], rp)
	}

	for postID, platformPosts := range byPost {
		if ctx.Err() != nil {
			return nil
		}
		accountID := platformPosts[0].AccountID

		ctx := observability.WithFields(ctx,
			observability.Field{Key: "post_id", Value: postID.String()},
			observability.Field{Key: "account_id", Value: accountID.String()},
		)

		post, err := w.store.GetPostByID(ctx, accountID, postID)
		if err != nil {
			w.logger.Error(ctx, "failed to get post for retry", err)
			continue
		}

		connections, err := w.store.ListPlatformConnectionsByAccount(ctx, accountID)
		if err != nil {
			w.logger.Error(ctx, "failed to list connections for retry", err)
			continue
		}
		connByPlatform := make(map[string]store.PlatformConnection)
		for _, c := range connections {
			connByPlatform[c.Platform] = c
		}

		// Resolve media URLs; s3:// entries are presigned so the retried
		// adapter call doesn't repeat the original failure mode.
		var mediaURLs []string
		if len(post.MediaIDs) > 0 {
			mediaItems, err := w.store.GetMediaByIDs(ctx, []uuid.UUID(post.MediaIDs))
			if err != nil {
				w.logger.Error(ctx, "failed to resolve media URLs for retry", err)
			} else {
				mediaURLs, err = mediaURLsForPublish(ctx, w.urlSigner, mediaItems)
				if err != nil {
					w.logger.Error(ctx, "failed to presign media URLs for retry", err)
					mediaURLs = nil
				}
			}
		}

		// One detached context serves the row writes and the parent update, so
		// that one post stays within one limit after the stop.
		detached, endDetach := detachBounded(ctx)
		wroteAny := false
		for _, rp := range platformPosts {
			if ctx.Err() != nil {
				break
			}
			if w.retryPlatformPost(ctx, detached, rp.PlatformPost, connByPlatform, post.Content, mediaURLs) {
				wroteAny = true
			}
		}

		// Recalculate parent post status only if a write of this tick applied
		if wroteAny {
			w.resolvePostStatus(detached, accountID, postID)
		}
		endDetach()
	}

	return nil
}

// retryPlatformPost claims the row, then publishes it. It returns true only if its own
// write to the claimed row applied, so the caller touches the parent only then.
func (w *RetryWorker) retryPlatformPost(ctx, detached context.Context, listed store.PlatformPost, connByPlatform map[string]store.PlatformConnection, postContent string, mediaURLs []string) bool {
	pp, claimed, err := w.store.ClaimPlatformPostForRetry(ctx, listed.ID, time.Now())
	// A claimed row runs to its end after the stop. A cut platform call can
	// publish the post with no record, and the next retry publishes it again.
	ctx = detached
	if err != nil {
		w.logger.Error(ctx, fmt.Sprintf("retry: failed to claim platform post %s", listed.ID), err)
		return false
	}
	if !claimed {
		w.logger.Info(ctx, fmt.Sprintf("retry: platform post %s not claimed, skipping", listed.ID))
		return false
	}
	now := time.Now()
	attemptCount := pp.AttemptCount + 1

	conn, ok := connByPlatform[pp.Platform]
	if !ok {
		errMsg := "no platform connection found"
		return w.markFailed(ctx, pp, &errMsg)
	}

	if w.tokenRefresher != nil {
		refreshed, refreshErr := w.tokenRefresher.EnsureFreshConnection(ctx, conn)
		if refreshErr != nil {
			errMsg := fmt.Sprintf("token refresh failed: %v", refreshErr)
			w.logger.Error(ctx, fmt.Sprintf("retry: failed to refresh token for %s", pp.Platform), refreshErr)
			return w.markFailed(ctx, pp, &errMsg)
		}
		conn = refreshed
	}

	adapter, err := w.registry.Get(pp.Platform)
	if err != nil {
		errMsg := fmt.Sprintf("adapter not found: %s", pp.Platform)
		return w.failHeld(ctx, pp, errMsg, nil)
	}

	// Check if this is a threaded post with segments
	if pp.ThreadSegments != nil {
		if segments, err := publishableSegments(pp.ThreadSegments); err == nil && len(segments) > 0 {
			result, err := adapter.PublishThread(ctx, segments, mediaURLs, conn)
			if err != nil {
				errMsg := err.Error()
				w.logger.Error(ctx, fmt.Sprintf("retry: failed to publish thread to %s (attempt %d/%d)", pp.Platform, attemptCount, pp.MaxAttempts), err)
				return w.markFailed(ctx, pp, &errMsg)
			}

			w.logger.Info(ctx, fmt.Sprintf("retry: published thread to %s on attempt %d: %s", pp.Platform, attemptCount, result.URL))
			return w.markPublished(ctx, pp.ID, result.PlatformPostID, attemptCount, now)
		}
	}

	content := postContent
	if pp.Content != nil && *pp.Content != "" {
		content = *pp.Content
	}

	result, err := adapter.Publish(ctx, content, mediaURLs, conn)
	if err != nil {
		errMsg := err.Error()
		w.logger.Error(ctx, fmt.Sprintf("retry: failed to publish to %s (attempt %d/%d)", pp.Platform, attemptCount, pp.MaxAttempts), err)
		return w.markFailed(ctx, pp, &errMsg)
	}

	w.logger.Info(ctx, fmt.Sprintf("retry: published to %s on attempt %d: %s", pp.Platform, attemptCount, result.URL))
	return w.markPublished(ctx, pp.ID, result.PlatformPostID, attemptCount, now)
}

// markPublished is the unconditional published write. It returns false if the write errored.
func (w *RetryWorker) markPublished(ctx context.Context, id uuid.UUID, platformPostID string, attemptCount int, now time.Time) bool {
	if err := w.store.UpdatePlatformPostStatus(ctx, id, store.PlatformPostStatusPublished, &platformPostID, &now, nil, &attemptCount, nil, &now); err != nil {
		w.logger.Error(ctx, "retry: failed to mark platform post published", err)
		return false
	}
	return true
}

// markFailed writes failed for a claimed row with the normal retry schedule.
func (w *RetryWorker) markFailed(ctx context.Context, pp store.PlatformPost, errMsg *string) bool {
	attemptCount := pp.AttemptCount + 1
	var nextRetry *time.Time
	if attemptCount < pp.MaxAttempts {
		t := computeNextRetryAt(attemptCount)
		nextRetry = &t
	}
	return w.failHeld(ctx, pp, *errMsg, nextRetry)
}

// failHeld writes failed for the publishing row that this worker claimed.
// It returns true only if the write applied.
func (w *RetryWorker) failHeld(ctx context.Context, pp store.PlatformPost, errMsg string, nextRetry *time.Time) bool {
	applied, err := w.store.FailPlatformPost(ctx, store.FailPlatformPostParams{
		ID:           pp.ID,
		From:         store.PlatformPostStatusPublishing,
		AttemptCount: pp.AttemptCount,
		ErrorMessage: errMsg,
		NextRetryAt:  nextRetry,
	})
	if err != nil {
		w.logger.Error(ctx, "retry: failed to mark platform post failed", err)
		return false
	}
	if !applied {
		w.logger.Info(ctx, fmt.Sprintf("retry: platform post %s moved on, failed write not applied", pp.ID))
	}
	return applied
}

const stuckBatchLimit = 50

// detachLimit bounds the work that runs after the stop, so that it ends
// before Manager.Stop gives up at StopTimeout.
const detachLimit = StopTimeout - 2*time.Second

// detachBounded returns a context that ignores the cancel of ctx until
// detachLimit has passed after that cancel. It keeps the values of ctx.
func detachBounded(ctx context.Context) (context.Context, func()) {
	return detachFor(ctx, detachLimit)
}

func detachFor(ctx context.Context, limit time.Duration) (context.Context, func()) {
	detached, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		timer := time.NewTimer(limit)
		defer timer.Stop()
		select {
		case <-timer.C:
			cancel()
		case <-detached.Done():
		}
	})
	return detached, func() {
		stop()
		cancel()
	}
}

func (w *RetryWorker) recoverStuckPublishing(ctx context.Context) error {
	return w.recoverStuck(ctx, store.PlatformPostStatusPublishing, w.stuckThreshold,
		w.store.GetStuckPublishingPlatformPosts, "stuck in publishing state, reset for retry", "failed to get stuck publishing posts: %w")
}

// recoverStuckUploading fails the rows that a dead process left in uploading.
func (w *RetryWorker) recoverStuckUploading(ctx context.Context) error {
	return w.recoverStuck(ctx, store.PlatformPostStatusUploading, w.uploadStuckThreshold,
		w.store.GetStuckUploadingPlatformPosts, "stuck in uploading state, reset for retry", "failed to get stuck uploading posts: %w")
}

func (w *RetryWorker) recoverStuck(
	ctx context.Context,
	state string,
	threshold time.Duration,
	list func(ctx context.Context, stuckBefore time.Time, limit int) ([]store.RetryablePlatformPost, error),
	errMsg, listErrFormat string,
) error {
	stuckBefore := time.Now().Add(-threshold)
	stuck, err := list(ctx, stuckBefore, stuckBatchLimit)
	if err != nil {
		return fmt.Errorf(listErrFormat, err)
	}

	if len(stuck) == 0 {
		return nil
	}

	w.logger.Info(ctx, fmt.Sprintf("found %d stuck %s platform posts", len(stuck), state))

	affectedPosts := make(map[uuid.UUID]uuid.UUID) // postID -> accountID

	// A row that is failed but whose parent post is not resolved is never listed
	// as stuck again, so the parent would stay stale. The write and the parent
	// update therefore run after the stop. The list query stays cancelable.
	writeCtx, endDetach := detachBounded(ctx)
	defer endDetach()
	for _, rp := range stuck {
		if ctx.Err() != nil {
			break
		}
		attemptCount := rp.AttemptCount + 1
		var nextRetry *time.Time
		if attemptCount < rp.MaxAttempts {
			t := computeNextRetryAt(attemptCount)
			nextRetry = &t
		}

		applied, err := w.store.FailPlatformPost(writeCtx, store.FailPlatformPostParams{
			ID:            rp.ID,
			From:          state,
			AttemptCount:  rp.AttemptCount,
			ErrorMessage:  errMsg,
			NextRetryAt:   nextRetry,
			UpdatedBefore: &stuckBefore,
		})
		if err != nil {
			w.logger.Error(ctx, fmt.Sprintf("failed to reset stuck %s platform post %s", state, rp.ID), err)
			continue
		}
		if applied {
			affectedPosts[rp.PostID] = rp.AccountID
		}
	}

	// Recalculate parent post status for affected posts
	for postID, accountID := range affectedPosts {
		w.resolvePostStatus(writeCtx, accountID, postID)
	}

	return nil
}

// resolvePostStatus re-reads all platform_posts and updates the parent post status
func (w *RetryWorker) resolvePostStatus(ctx context.Context, accountID, postID uuid.UUID) {
	platformPosts, err := w.store.GetPlatformPostsByPostID(ctx, postID)
	if err != nil {
		w.logger.Error(ctx, "failed to get platform posts for status resolution", err)
		return
	}

	results := make(map[uuid.UUID]platformResult)
	for _, pp := range platformPosts {
		switch pp.Status {
		case store.PlatformPostStatusPublished:
			results[pp.ID] = resultPublished
		case store.PlatformPostStatusFailed:
			if pp.AttemptCount < pp.MaxAttempts && pp.NextRetryAt != nil {
				results[pp.ID] = resultRetryable
			} else {
				results[pp.ID] = resultPermanentFail
			}
		default:
			// pending or publishing — treat as retryable (in progress)
			results[pp.ID] = resultRetryable
		}
	}

	postStatus := resolvePostStatus(results)
	var publishedAt *time.Time
	if postStatus == store.PostStatusPublished || postStatus == store.PostStatusPartiallyPublished {
		now := time.Now()
		publishedAt = &now
	}

	if err := w.store.UpdatePostStatus(ctx, accountID, postID, postStatus, publishedAt); err != nil {
		w.logger.Error(ctx, "failed to update post status after resolution", err)
	}
}

func (w *RetryWorker) Name() string {
	return "retry-worker"
}
