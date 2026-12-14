package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/internal/platform/adapters"
)

// ReadyReconciler is the ticker that drives awaiting_media →
// media_ready. Polls the DB (not Kafka — Kafka has no native delayed
// delivery) and dispatches each row to its platform adapter's
// CheckReady. Done rows emit platform.publish.ready; still-pending
// rows stay put for the next tick.
//
// Single worker, N platforms — the adapter registry dispatches by the
// platform column so we don't need per-platform workers. Scale-out
// later by sharding on `platform` if one becomes hot.
type ReadyReconciler struct {
	store          AsyncPublishStore
	writer         OutboxWriter
	registry       *adapters.AdapterRegistry
	tokenRefresher TokenRefresher
	logger         *observability.Logger
	interval       time.Duration
	batchSize      int
	// stuckAfter is the overall deadline for a single row to reach
	// media_ready. Past this, the row is marked failed — stops a
	// stuck transcode from wedging the pipeline.
	stuckAfter time.Duration
}

func NewReadyReconciler(
	publishStore AsyncPublishStore,
	writer OutboxWriter,
	registry *adapters.AdapterRegistry,
	tokenRefresher TokenRefresher,
	logger *observability.Logger,
) *ReadyReconciler {
	return &ReadyReconciler{
		store:          publishStore,
		writer:         writer,
		registry:       registry,
		tokenRefresher: tokenRefresher,
		logger:         logger,
		interval:       5 * time.Second,
		batchSize:      50,
		stuckAfter:     15 * time.Minute,
	}
}

func (w *ReadyReconciler) Start(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if ctx.Err() != nil {
				return nil
			}
			if err := w.tick(ctx); err != nil && !errors.Is(err, context.Canceled) {
				w.logger.Error(ctx, "ready reconciler tick failed", err)
			}
		}
	}
}

func (w *ReadyReconciler) tick(ctx context.Context) error {
	rows, err := w.store.ListPlatformPostsAwaitingMedia(ctx, w.batchSize)
	if err != nil {
		return fmt.Errorf("list awaiting_media: %w", err)
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return nil
		}
		// advance saves a refreshed token and the CheckReady result, and the
		// ready transition and its outbox event must commit together. A cut
		// run loses the token and repeats the platform check.
		advanceCtx, endDetach := detachBounded(ctx)
		w.advance(advanceCtx, row)
		endDetach()
	}
	return nil
}

func (w *ReadyReconciler) advance(ctx context.Context, row store.RetryablePlatformPost) {
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "platform_post_id", Value: row.ID.String()},
		observability.Field{Key: "platform", Value: row.Platform},
		observability.Field{Key: "worker", Value: "ready-reconciler"},
	)
	ctx, endSpan := startWorkSpan(ctx, "ready-reconciler.advance")
	defer endSpan()

	// Overall deadline — if a row has been in awaiting_media longer
	// than stuckAfter, stop polling and fail it so the parent can
	// settle.
	if time.Since(row.UpdatedAt) > w.stuckAfter {
		w.fail(ctx, row, errors.New("media processing exceeded stuck-after deadline"))
		return
	}

	adapter, err := w.registry.Get(row.Platform)
	if err != nil || adapter == nil {
		w.fail(ctx, row, fmt.Errorf("no adapter for platform %s: %w", row.Platform, err))
		return
	}
	async, ok := adapter.(adapters.AsyncPlatformAdapter)
	if !ok {
		w.fail(ctx, row, fmt.Errorf("platform %s adapter is not async-capable", row.Platform))
		return
	}
	conn, err := lookupConnection(ctx, w.store, row.AccountID, row.Platform)
	if err != nil {
		w.fail(ctx, row, fmt.Errorf("connection lookup: %w", err))
		return
	}
	conn, err = w.tokenRefresher.EnsureFreshConnection(ctx, conn)
	if err != nil {
		w.fail(ctx, row, fmt.Errorf("refresh token: %w", err))
		return
	}

	handle := row.MediaHandle
	if handle == nil {
		w.fail(ctx, row, errors.New("missing media_handle on awaiting_media row"))
		return
	}
	ready, updated, err := async.CheckReady(ctx, *handle, conn)
	if err != nil {
		w.fail(ctx, row, fmt.Errorf("CheckReady: %w", err))
		return
	}
	if !ready {
		// Persist the updated handle (e.g. X's refreshed
		// processing_info) so the next tick reads the latest state.
		// A transition would reset updated_at, which is the age that stuckAfter measures.
		applied, err := w.store.UpdateAwaitingMediaHandle(ctx, row.ID, updated)
		if err != nil {
			w.logger.Error(ctx, "failed to persist updated handle", err)
		} else if !applied {
			w.logger.Info(ctx, "platform post moved on, handle update not applied")
		}
		return
	}

	if err := w.markReady(ctx, row, updated); err != nil {
		w.logger.Error(ctx, "failed to advance platform post to media_ready", err)
	}
}

// markReady moves the row to media_ready and writes platform.publish.ready in one transaction.
func (w *ReadyReconciler) markReady(ctx context.Context, row store.RetryablePlatformPost, handle json.RawMessage) error {
	txCtx, tx, err := w.store.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	_, claimed, err := w.store.TransitionPlatformPost(txCtx, store.TransitionPlatformPostParams{
		ID:          row.ID,
		From:        store.PlatformPostStatusAwaitingMedia,
		To:          store.PlatformPostStatusMediaReady,
		MediaHandle: handle,
	})
	if err != nil {
		return fmt.Errorf("transition to media_ready: %w", err)
	}
	if !claimed {
		w.logger.Info(ctx, "platform post moved on, media_ready transition not applied")
		return nil
	}
	err = w.writer.Insert(txCtx, outbox.Event{
		AccountID: row.AccountID,
		Topic:     topics.PlatformPublishReady,
		Type:      "platform.publish.ready",
		Key:       row.ID.String(),
		Payload:   asyncEvent{PlatformPostID: row.ID, PostID: row.PostID, AccountID: row.AccountID},
	})
	if err != nil {
		return fmt.Errorf("insert platform.publish.ready event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit media_ready: %w", err)
	}
	return nil
}

func (w *ReadyReconciler) fail(ctx context.Context, row store.RetryablePlatformPost, cause error) {
	w.logger.Error(ctx, "reconciler failing platform post", cause)
	attempt := row.AttemptCount + 1
	var nextRetry *time.Time
	if attempt < row.MaxAttempts {
		t := computeNextRetryAt(attempt)
		nextRetry = &t
	}
	failPlatformPost(ctx, w.store, store.FailPlatformPostParams{
		ID:           row.ID,
		From:         store.PlatformPostStatusAwaitingMedia,
		AttemptCount: row.AttemptCount,
		ErrorMessage: cause.Error(),
		NextRetryAt:  nextRetry,
	}, row.AccountID, row.PostID, w.logger)
}

func (w *ReadyReconciler) Name() string { return "ready-reconciler" }
