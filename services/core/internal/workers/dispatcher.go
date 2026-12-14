package workers

import (
	"context"
	"errors"
	"fmt"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
)

// Validate refuses an event with a nil post_id or account_id.
func (e PublishEvent) Validate() error {
	if e.PostID == uuid.Nil {
		return errors.New("post_id is nil")
	}
	if e.AccountID == uuid.Nil {
		return errors.New("account_id is nil")
	}
	return nil
}

// DispatchWorker processes post.publish events and fans each one out to
// platform.publish.requested events, one for each pending platform post.
type DispatchWorker struct {
	writer OutboxWriter
	store  AsyncPublishStore
	logger *observability.Logger
}

// NewDispatchWorker creates the dispatcher.
func NewDispatchWorker(
	publishStore AsyncPublishStore,
	writer OutboxWriter,
	logger *observability.Logger,
) *DispatchWorker {
	return &DispatchWorker{
		writer: writer,
		store:  publishStore,
		logger: logger,
	}
}

// Process handles one post.publish envelope.
func (w *DispatchWorker) Process(ctx context.Context, msg kafka.EventMessage) error {
	event, err := consume.DecodeData[PublishEvent](msg)
	if err != nil {
		return err
	}
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "event_type", Value: "post.publish"},
		observability.Field{Key: "post_id", Value: event.PostID.String()},
		observability.Field{Key: "account_id", Value: event.AccountID.String()},
		observability.Field{Key: "worker", Value: "dispatcher"},
	)

	// A stale event for a deleted post has nothing left to do, so a retry would not help.
	if _, err := w.store.GetPostByID(ctx, event.AccountID, event.PostID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("dispatcher: post not found: %w: %w", consume.ErrAlreadyDone, err)
		}
		return fmt.Errorf("dispatcher: load post: %w", err)
	}
	platformPosts, err := w.store.GetPlatformPostsByPostID(ctx, event.PostID)
	if err != nil {
		return fmt.Errorf("dispatcher: load platform posts: %w", err)
	}

	var rowErrs []error
	for _, pp := range platformPosts {
		// A retry skips rows that already moved on.
		if pp.Status != store.PlatformPostStatusPending {
			continue
		}
		if err := w.enqueue(ctx, pp, event); err != nil {
			w.logger.Error(ctx, fmt.Sprintf("failed to enqueue platform post %s", pp.ID), err)
			rowErrs = append(rowErrs, err)
		}
	}
	return errors.Join(rowErrs...)
}

// enqueue moves one row from pending to queued and writes its upload event in one transaction.
func (w *DispatchWorker) enqueue(ctx context.Context, pp store.PlatformPost, event PublishEvent) error {
	txCtx, tx, err := w.store.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	_, claimed, err := w.store.TransitionPlatformPost(txCtx, store.TransitionPlatformPostParams{
		ID:   pp.ID,
		From: store.PlatformPostStatusPending,
		To:   store.PlatformPostStatusQueued,
	})
	if err != nil {
		return fmt.Errorf("mark %s queued: %w", pp.ID, err)
	}
	if !claimed {
		w.logger.Info(ctx, fmt.Sprintf("platform post %s no longer pending, skipping", pp.ID))
		return nil
	}
	err = w.writer.Insert(txCtx, outbox.Event{
		AccountID: event.AccountID,
		Topic:     topics.PlatformPublishRequested,
		Type:      "platform.publish.requested",
		Key:       pp.ID.String(),
		Payload:   asyncEvent{PlatformPostID: pp.ID, PostID: pp.PostID, AccountID: event.AccountID},
	})
	if err != nil {
		return fmt.Errorf("insert platform.publish.requested event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit queued: %w", err)
	}
	return nil
}

// Name reports the worker name for the manager's log lines.
func (w *DispatchWorker) Name() string { return "dispatch-worker" }
