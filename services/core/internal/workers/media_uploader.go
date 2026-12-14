package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/internal/platform/adapters"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
)

// MediaUploadWorker processes platform.publish.requested events — one message
// per (post, platform) — and runs the adapter's StartPublish phase.
// For platforms that implement AsyncPlatformAdapter the upload is
// non-blocking: handle persisted to platform_posts.media_handle, then
// either (a) readyNow → write platform.publish.ready in the same transaction or
// (b) leave status=awaiting_media for the reconciler to pick up.
// Platforms that don't implement the async interface fall back to the
// blocking Publish/PublishThread path inline.
type MediaUploadWorker struct {
	writer         OutboxWriter
	store          AsyncPublishStore
	registry       *adapters.AdapterRegistry
	tokenRefresher TokenRefresher
	urlSigner      URLSigner
	logger         *observability.Logger
}

func NewMediaUploadWorker(
	publishStore AsyncPublishStore,
	writer OutboxWriter,
	registry *adapters.AdapterRegistry,
	tokenRefresher TokenRefresher,
	logger *observability.Logger,
) *MediaUploadWorker {
	return &MediaUploadWorker{
		writer:         writer,
		store:          publishStore,
		registry:       registry,
		tokenRefresher: tokenRefresher,
		logger:         logger,
	}
}

func (w *MediaUploadWorker) SetURLSigner(signer URLSigner) { w.urlSigner = signer }

// Process handles one platform.publish.requested envelope.
func (w *MediaUploadWorker) Process(ctx context.Context, msg kafka.EventMessage) error {
	event, err := consume.DecodeData[asyncEvent](msg)
	if err != nil {
		return err
	}
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "event_type", Value: "platform.publish.requested"},
		observability.Field{Key: "platform_post_id", Value: event.PlatformPostID.String()},
		observability.Field{Key: "post_id", Value: event.PostID.String()},
		observability.Field{Key: "account_id", Value: event.AccountID.String()},
		observability.Field{Key: "worker", Value: "media-uploader"},
	)

	event, err = ownerFromRow(ctx, w.store, event)
	if err != nil {
		return err
	}

	// Claim the row before any platform call, so a redelivery or a second
	// consumer cannot upload the same row twice.
	pp, claimed, err := w.store.TransitionPlatformPost(ctx, store.TransitionPlatformPostParams{
		ID:   event.PlatformPostID,
		From: store.PlatformPostStatusQueued,
		To:   store.PlatformPostStatusUploading,
	})
	if err != nil {
		return fmt.Errorf("claim platform post: %w", err)
	}
	if !claimed {
		w.logger.Info(ctx, "skipping upload, platform post is not queued")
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
	spec, err := buildPostSpec(ctx, w.store, pp, post, w.urlSigner, w.logger)
	if err != nil {
		w.markFailed(ctx, pp, event.AccountID, fmt.Errorf("build spec: %w", err))
		return nil
	}

	async, ok := adapter.(adapters.AsyncPlatformAdapter)
	if !ok {
		// Legacy synchronous path for platforms that have not adopted the async interface.
		w.publishSynchronously(ctx, pp, adapter, spec, conn)
		return nil
	}

	handle, readyNow, err := async.StartPublish(ctx, spec, conn)
	if err != nil {
		w.markFailed(ctx, pp, event.AccountID, fmt.Errorf("StartPublish: %w", err))
		return nil
	}

	if !readyNow {
		_, moved, err := w.store.TransitionPlatformPost(ctx, store.TransitionPlatformPostParams{
			ID:          pp.ID,
			From:        store.PlatformPostStatusUploading,
			To:          store.PlatformPostStatusAwaitingMedia,
			MediaHandle: handle,
		})
		if err != nil {
			w.markFailed(ctx, pp, event.AccountID, fmt.Errorf("mark awaiting_media: %w", err))
			return nil
		}
		if !moved {
			w.logger.Info(ctx, "platform post moved during upload")
			return nil
		}
		w.logger.Info(ctx, fmt.Sprintf("platform post %s awaiting media", pp.ID))
		return nil
	}

	if err := w.markReady(ctx, pp, event, handle); err != nil {
		w.markFailed(ctx, pp, event.AccountID, fmt.Errorf("mark media_ready: %w", err))
	}
	return nil
}

// markReady moves the row to media_ready and writes platform.publish.ready in one transaction.
func (w *MediaUploadWorker) markReady(ctx context.Context, pp store.PlatformPost, event asyncEvent, handle json.RawMessage) error {
	txCtx, tx, err := w.store.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	_, moved, err := w.store.TransitionPlatformPost(txCtx, store.TransitionPlatformPostParams{
		ID:          pp.ID,
		From:        store.PlatformPostStatusUploading,
		To:          store.PlatformPostStatusMediaReady,
		MediaHandle: handle,
	})
	if err != nil {
		return fmt.Errorf("transition: %w", err)
	}
	if !moved {
		w.logger.Info(ctx, "platform post moved during upload, no event sent")
		return nil
	}
	err = w.writer.Insert(txCtx, outbox.Event{
		AccountID: event.AccountID,
		Topic:     topics.PlatformPublishReady,
		Type:      "platform.publish.ready",
		Key:       pp.ID.String(),
		Payload:   asyncEvent{PlatformPostID: pp.ID, PostID: pp.PostID, AccountID: event.AccountID},
	})
	if err != nil {
		return fmt.Errorf("insert platform.publish.ready event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func (w *MediaUploadWorker) publishSynchronously(
	ctx context.Context,
	pp store.PlatformPost,
	adapter adapters.PlatformAdapter,
	spec adapters.PostSpec,
	conn store.PlatformConnection,
) {
	var result adapters.PlatformPostResult
	var err error
	if len(spec.Segments) > 0 {
		result, err = adapter.PublishThread(ctx, spec.Segments, spec.MediaURLs, conn)
	} else {
		result, err = adapter.Publish(ctx, spec.Content, spec.MediaURLs, conn)
	}
	if err != nil {
		w.markFailed(ctx, pp, conn.AccountID, fmt.Errorf("synchronous publish: %w", err))
		return
	}
	now := time.Now()
	attempt := pp.AttemptCount + 1
	if err := w.store.UpdatePlatformPostStatus(ctx, pp.ID, store.PlatformPostStatusPublished, &result.PlatformPostID, &now, nil, &attempt, nil, &now); err != nil {
		w.logger.Error(ctx, "failed to mark platform post published", err)
	}
	reconcileParentStatus(ctx, w.store, conn.AccountID, pp.PostID, w.logger)
}

func (w *MediaUploadWorker) markFailed(ctx context.Context, pp store.PlatformPost, accountID uuid.UUID, cause error) {
	w.logger.Error(ctx, "upload phase failed", cause)
	errMsg := cause.Error()
	retry := time.Now().Add(time.Minute)
	failPlatformPost(ctx, w.store, store.FailPlatformPostParams{
		ID:           pp.ID,
		From:         store.PlatformPostStatusUploading,
		AttemptCount: pp.AttemptCount,
		ErrorMessage: errMsg,
		NextRetryAt:  &retry,
	}, accountID, pp.PostID, w.logger)
}

func (w *MediaUploadWorker) Name() string { return "media-upload-worker" }
