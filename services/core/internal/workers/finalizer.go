package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/platform/adapters"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
)

// FinalizerWorker processes platform.publish.ready events and runs the
// adapter's Finalize phase — the actual post/tweet creation. The
// media handle has already been marked ready by either the
// MediaUploader (when readyNow was true) or the ReadyReconciler.
type FinalizerWorker struct {
	store          AsyncPublishStore
	registry       *adapters.AdapterRegistry
	tokenRefresher TokenRefresher
	urlSigner      URLSigner
	logger         *observability.Logger
}

func NewFinalizerWorker(
	publishStore AsyncPublishStore,
	registry *adapters.AdapterRegistry,
	tokenRefresher TokenRefresher,
	logger *observability.Logger,
) *FinalizerWorker {
	return &FinalizerWorker{
		store:          publishStore,
		registry:       registry,
		tokenRefresher: tokenRefresher,
		logger:         logger,
	}
}

func (w *FinalizerWorker) SetURLSigner(signer URLSigner) { w.urlSigner = signer }

// Process handles one platform.publish.ready envelope.
func (w *FinalizerWorker) Process(ctx context.Context, msg kafka.EventMessage) error {
	event, err := consume.DecodeData[asyncEvent](msg)
	if err != nil {
		return err
	}
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "event_type", Value: "platform.publish.ready"},
		observability.Field{Key: "platform_post_id", Value: event.PlatformPostID.String()},
		observability.Field{Key: "post_id", Value: event.PostID.String()},
		observability.Field{Key: "account_id", Value: event.AccountID.String()},
		observability.Field{Key: "worker", Value: "finalizer"},
	)

	event, err = ownerFromRow(ctx, w.store, event)
	if err != nil {
		return err
	}

	// Claim before any platform call. A redelivery after the finalize
	// already ran finds the row in another state and stops here.
	pp, claimed, err := w.store.TransitionPlatformPost(ctx, store.TransitionPlatformPostParams{
		ID:   event.PlatformPostID,
		From: store.PlatformPostStatusMediaReady,
		To:   store.PlatformPostStatusPublishing,
	})
	if err != nil {
		return fmt.Errorf("claim platform post: %w", err)
	}
	if !claimed {
		w.logger.Info(ctx, "finalizer skip, platform post is not media_ready")
		return nil
	}
	post, err := w.store.GetPostByID(ctx, event.AccountID, event.PostID)
	if err != nil {
		w.markFailed(ctx, pp, event.AccountID, fmt.Errorf("load parent post: %w", err))
		return nil
	}
	conn, err := lookupConnection(ctx, w.store, event.AccountID, pp.Platform)
	if err != nil {
		w.markFailed(ctx, pp, event.AccountID, fmt.Errorf("connection lookup: %w", err))
		return nil
	}
	conn, err = w.tokenRefresher.EnsureFreshConnection(ctx, conn)
	if err != nil {
		w.markFailed(ctx, pp, event.AccountID, fmt.Errorf("refresh token: %w", err))
		return nil
	}

	adapter, err := w.registry.Get(pp.Platform)
	if err != nil || adapter == nil {
		w.markFailed(ctx, pp, event.AccountID, fmt.Errorf("no adapter for platform %s: %w", pp.Platform, err))
		return nil
	}
	async, ok := adapter.(adapters.AsyncPlatformAdapter)
	if !ok {
		w.markFailed(ctx, pp, event.AccountID, fmt.Errorf("platform %s adapter is not async-capable", pp.Platform))
		return nil
	}
	spec, err := buildPostSpec(ctx, w.store, pp, post, w.urlSigner, w.logger)
	if err != nil {
		w.markFailed(ctx, pp, event.AccountID, fmt.Errorf("build spec: %w", err))
		return nil
	}

	attempt := pp.AttemptCount + 1

	var rawHandle json.RawMessage
	if pp.MediaHandle != nil {
		rawHandle = *pp.MediaHandle
	}
	result, err := async.Finalize(ctx, spec, rawHandle, conn)
	if err != nil {
		w.markFailed(ctx, pp, event.AccountID, fmt.Errorf("Finalize: %w", err))
		return nil
	}

	publishedAt := time.Now()
	if err := w.store.UpdatePlatformPostStatus(
		ctx, pp.ID, store.PlatformPostStatusPublished,
		&result.PlatformPostID, &publishedAt, nil, &attempt, nil, &publishedAt,
	); err != nil {
		w.logger.Error(ctx, "failed to mark published", err)
	}
	reconcileParentStatus(ctx, w.store, event.AccountID, pp.PostID, w.logger)
	return nil
}

func (w *FinalizerWorker) markFailed(ctx context.Context, pp store.PlatformPost, accountID uuid.UUID, cause error) {
	w.logger.Error(ctx, "finalize phase failed", cause)
	attempt := pp.AttemptCount + 1
	var nextRetry *time.Time
	if attempt < pp.MaxAttempts {
		t := computeNextRetryAt(attempt)
		nextRetry = &t
	}
	failPlatformPost(ctx, w.store, store.FailPlatformPostParams{
		ID:           pp.ID,
		From:         store.PlatformPostStatusPublishing,
		AttemptCount: pp.AttemptCount,
		ErrorMessage: cause.Error(),
		NextRetryAt:  nextRetry,
	}, accountID, pp.PostID, w.logger)
}

func (w *FinalizerWorker) Name() string { return "finalizer-worker" }
