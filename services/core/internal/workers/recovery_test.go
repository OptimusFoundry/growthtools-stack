package workers

import (
	"context"
	"errors"
	"testing"
	"time"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecoveryWorker_Sweep(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	firstPost := store.StalePost{ID: uuid.New(), AccountID: uuid.New()}
	secondPost := store.StalePost{ID: uuid.New(), AccountID: uuid.New()}
	queuedRow := store.StalePlatformPost{ID: uuid.New(), PostID: uuid.New(), AccountID: uuid.New()}
	readyRow := store.StalePlatformPost{ID: uuid.New(), PostID: uuid.New(), AccountID: uuid.New()}
	errPendingTake := errors.New("pending take failed")
	errBrokerDown := errors.New("broker down")
	errQueuedTake := errors.New("queued take failed")
	errReadyTake := errors.New("media_ready take failed")

	pendingEvent := func(post store.StalePost) eventPublisherCall {
		return eventPublisherCall{
			Topic:   "post.publish",
			Key:     post.ID.String(),
			Payload: PublishEvent{PostID: post.ID, AccountID: post.AccountID},
		}
	}
	platformEvent := func(topic string, row store.StalePlatformPost) eventPublisherCall {
		return eventPublisherCall{
			Topic:   topic,
			Key:     row.ID.String(),
			Payload: asyncEvent{PlatformPostID: row.ID, PostID: row.PostID, AccountID: row.AccountID},
		}
	}

	tests := []struct {
		name       string
		pending    []store.StalePost
		pendingErr error
		queued     []store.StalePlatformPost
		queuedErr  error
		mediaReady []store.StalePlatformPost
		readyErr   error
		publishFn  func(ctx context.Context, topic, key string, payload any) error
		wantErr    error
		wantEvents []eventPublisherCall
	}{
		{
			name:       "one stale post sends post.publish",
			pending:    []store.StalePost{firstPost},
			wantEvents: []eventPublisherCall{pendingEvent(firstPost)},
		},
		{
			name:       "one stale queued row sends platform.publish.requested",
			queued:     []store.StalePlatformPost{queuedRow},
			wantEvents: []eventPublisherCall{platformEvent(TopicPlatformPublishRequested, queuedRow)},
		},
		{
			name:       "one stale media_ready row sends platform.publish.ready",
			mediaReady: []store.StalePlatformPost{readyRow},
			wantEvents: []eventPublisherCall{platformEvent(TopicPlatformPublishReady, readyRow)},
		},
		{
			name: "nothing stale takes each state and sends no event",
		},
		{
			name:       "queued take error still sends the pending and media_ready events and returns the take error",
			pending:    []store.StalePost{firstPost},
			queuedErr:  errQueuedTake,
			mediaReady: []store.StalePlatformPost{readyRow},
			wantErr:    errQueuedTake,
			wantEvents: []eventPublisherCall{
				pendingEvent(firstPost),
				platformEvent(TopicPlatformPublishReady, readyRow),
			},
		},
		{
			name:     "media_ready take error still sends the pending and queued events and returns the take error",
			pending:  []store.StalePost{firstPost},
			queued:   []store.StalePlatformPost{queuedRow},
			readyErr: errReadyTake,
			wantErr:  errReadyTake,
			wantEvents: []eventPublisherCall{
				pendingEvent(firstPost),
				platformEvent(TopicPlatformPublishRequested, queuedRow),
			},
		},
		{
			name:       "pending take error still sends the other two events and returns the take error",
			pendingErr: errPendingTake,
			queued:     []store.StalePlatformPost{queuedRow},
			mediaReady: []store.StalePlatformPost{readyRow},
			wantErr:    errPendingTake,
			wantEvents: []eventPublisherCall{
				platformEvent(TopicPlatformPublishRequested, queuedRow),
				platformEvent(TopicPlatformPublishReady, readyRow),
			},
		},
		{
			name:    "send error on the first row still sends the second and returns nil",
			pending: []store.StalePost{firstPost, secondPost},
			publishFn: func(_ context.Context, _, key string, _ any) error {
				if key == firstPost.ID.String() {
					return errBrokerDown
				}
				return nil
			},
			wantEvents: []eventPublisherCall{pendingEvent(firstPost), pendingEvent(secondPost)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recoveryStore := &mockRecoveryStore{
				takeStalePendingPosts: func(context.Context, time.Time, int) ([]store.StalePost, error) {
					return tt.pending, tt.pendingErr
				},
				takeStalePlatformPosts: func(_ context.Context, status string, _ time.Time, _ int) ([]store.StalePlatformPost, error) {
					switch status {
					case store.PlatformPostStatusQueued:
						return tt.queued, tt.queuedErr
					case store.PlatformPostStatusMediaReady:
						return tt.mediaReady, tt.readyErr
					}
					return nil, errors.New("unexpected status " + status)
				},
			}
			publisher := &mockEventPublisher{publishFn: tt.publishFn}
			worker := NewRecoveryWorker(recoveryStore, publisher, logger)
			before := time.Now()

			err := worker.sweep(context.Background())

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, []string{
				store.PlatformPostStatusPending,
				store.PlatformPostStatusQueued,
				store.PlatformPostStatusMediaReady,
			}, recoveryStore.takeOrder, "each state is taken, in this order")
			takes := append(append([]takeCall{}, recoveryStore.takePendingCalls...), recoveryStore.takePlatformCalls...)
			require.Len(t, takes, 3)
			for _, take := range takes {
				assert.Equal(t, 50, take.Limit)
				assert.WithinDuration(t, before.Add(-10*time.Minute), take.StaleBefore, 5*time.Second)
			}
			assert.Equal(t, recoveryStore.takePendingCalls[0].StaleBefore, recoveryStore.takePlatformCalls[0].StaleBefore, "one cutoff for the sweep")
			assert.Equal(t, recoveryStore.takePendingCalls[0].StaleBefore, recoveryStore.takePlatformCalls[1].StaleBefore, "one cutoff for the sweep")
			assert.Equal(t, tt.wantEvents, publisher.publishCalls)
		})
	}
}

func TestRecoveryWorker_Start(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	tests := []struct {
		name string
	}{
		{name: "runs a sweep on each tick and returns nil when the context ends"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			swept := make(chan struct{}, 1)
			recoveryStore := &mockRecoveryStore{
				takeStalePendingPosts: func(context.Context, time.Time, int) ([]store.StalePost, error) {
					select {
					case swept <- struct{}{}:
					default:
					}
					return nil, nil
				},
			}
			worker := NewRecoveryWorker(recoveryStore, &mockEventPublisher{}, logger)
			worker.interval = time.Millisecond
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			done := make(chan error, 1)
			go func() { done <- worker.Start(ctx) }()

			select {
			case <-swept:
			case <-time.After(5 * time.Second):
				t.Fatal("Start ran no sweep on a tick")
			}
			cancel()

			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(5 * time.Second):
				t.Fatal("Start did not return after the context ended")
			}
		})
	}
}

func TestRecoveryWorker_Name(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want string
	}{
		{name: "returns the worker name", want: "recovery-worker"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			worker := NewRecoveryWorker(&mockRecoveryStore{}, &mockEventPublisher{}, observability.NewLogger())

			assert.Equal(t, tt.want, worker.Name())
		})
	}
}
