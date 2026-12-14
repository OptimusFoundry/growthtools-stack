package workers

import (
	"context"
	"errors"
	"testing"
	"time"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertPendingRecoveryEvent(t *testing.T, event outbox.Event, post store.StalePost) {
	t.Helper()

	assert.Equal(t, topics.PostPublish, event.Topic)
	assert.Equal(t, "post.publish", event.Type)
	assert.Equal(t, post.ID.String(), event.Key)
	assert.Equal(t, post.AccountID, event.AccountID)
	data := payloadOf(t, event)
	assert.Equal(t, post.ID.String(), data["post_id"])
	assert.Equal(t, post.AccountID.String(), data["account_id"])
	assert.Nil(t, data["platforms"])
}

func assertPlatformRecoveryEvent(t *testing.T, event outbox.Event, topic, eventType string, row store.StalePlatformPost) {
	t.Helper()

	assert.Equal(t, topic, event.Topic)
	assert.Equal(t, eventType, event.Type)
	assert.Equal(t, row.ID.String(), event.Key)
	assert.Equal(t, row.AccountID, event.AccountID)
	data := payloadOf(t, event)
	assert.Equal(t, row.ID.String(), data["platform_post_id"])
	assert.Equal(t, row.PostID.String(), data["post_id"])
	assert.Equal(t, row.AccountID.String(), data["account_id"])
}

func TestRecoveryWorker_Sweep(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	firstPost := store.StalePost{ID: uuid.New(), AccountID: uuid.New()}
	secondPost := store.StalePost{ID: uuid.New(), AccountID: uuid.New()}
	queuedRow := store.StalePlatformPost{ID: uuid.New(), PostID: uuid.New(), AccountID: uuid.New()}
	readyRow := store.StalePlatformPost{ID: uuid.New(), PostID: uuid.New(), AccountID: uuid.New()}
	errPendingTake := errors.New("pending take failed")
	errQueuedTake := errors.New("queued take failed")
	errReadyTake := errors.New("media_ready take failed")

	// Each check asserts one recorded event, in the order of the takes.
	pendingCheck := func(post store.StalePost) func(*testing.T, outbox.Event) {
		return func(t *testing.T, event outbox.Event) { assertPendingRecoveryEvent(t, event, post) }
	}
	queuedCheck := func(row store.StalePlatformPost) func(*testing.T, outbox.Event) {
		return func(t *testing.T, event outbox.Event) {
			assertPlatformRecoveryEvent(t, event, topics.PlatformPublishRequested, "platform.publish.requested", row)
		}
	}
	readyCheck := func(row store.StalePlatformPost) func(*testing.T, outbox.Event) {
		return func(t *testing.T, event outbox.Event) {
			assertPlatformRecoveryEvent(t, event, topics.PlatformPublishReady, "platform.publish.ready", row)
		}
	}

	tests := []struct {
		name          string
		pending       []store.StalePost
		pendingErr    error
		queued        []store.StalePlatformPost
		queuedErr     error
		mediaReady    []store.StalePlatformPost
		readyErr      error
		wantErr       error
		wantEvents    []func(*testing.T, outbox.Event)
		wantCommits   int32
		wantRollbacks int32
	}{
		{
			name:        "each take returns rows and sends one event of the right topic for each row in three commits",
			pending:     []store.StalePost{firstPost, secondPost},
			queued:      []store.StalePlatformPost{queuedRow},
			mediaReady:  []store.StalePlatformPost{readyRow},
			wantEvents:  []func(*testing.T, outbox.Event){pendingCheck(firstPost), pendingCheck(secondPost), queuedCheck(queuedRow), readyCheck(readyRow)},
			wantCommits: 3,
		},
		{
			name:          "queued take error still sends the pending and media_ready events and returns the take error",
			pending:       []store.StalePost{firstPost},
			queuedErr:     errQueuedTake,
			mediaReady:    []store.StalePlatformPost{readyRow},
			wantErr:       errQueuedTake,
			wantEvents:    []func(*testing.T, outbox.Event){pendingCheck(firstPost), readyCheck(readyRow)},
			wantCommits:   2,
			wantRollbacks: 1,
		},
		{
			name:          "media_ready take error still sends the pending and queued events and returns the take error",
			pending:       []store.StalePost{firstPost},
			queued:        []store.StalePlatformPost{queuedRow},
			readyErr:      errReadyTake,
			wantErr:       errReadyTake,
			wantEvents:    []func(*testing.T, outbox.Event){pendingCheck(firstPost), queuedCheck(queuedRow)},
			wantCommits:   2,
			wantRollbacks: 1,
		},
		{
			name:          "pending take error still sends the other two events and returns the take error",
			pendingErr:    errPendingTake,
			queued:        []store.StalePlatformPost{queuedRow},
			mediaReady:    []store.StalePlatformPost{readyRow},
			wantErr:       errPendingTake,
			wantEvents:    []func(*testing.T, outbox.Event){queuedCheck(queuedRow), readyCheck(readyRow)},
			wantCommits:   2,
			wantRollbacks: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			txCounter := &fakeTx{}
			recoveryStore := &mockRecoveryStore{
				beginTx: txCounter.begin,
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
			writer := &mockOutboxWriter{}
			worker := NewRecoveryWorker(recoveryStore, writer, logger)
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

			require.Len(t, writer.events, len(tt.wantEvents))
			for i, check := range tt.wantEvents {
				check(t, writer.events[i])
			}
			assert.Equal(t, tt.wantCommits, txCounter.commits.Load(), "commits")
			assert.Equal(t, tt.wantRollbacks, txCounter.rollbacks.Load(), "rollbacks")
		})
	}
}

func TestRecoveryWorker_TakeRollsBackOnInsertFailure(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	firstPost := store.StalePost{ID: uuid.New(), AccountID: uuid.New()}
	secondPost := store.StalePost{ID: uuid.New(), AccountID: uuid.New()}
	queuedRow := store.StalePlatformPost{ID: uuid.New(), PostID: uuid.New(), AccountID: uuid.New()}
	readyRow := store.StalePlatformPost{ID: uuid.New(), PostID: uuid.New(), AccountID: uuid.New()}
	errOutboxDown := errors.New("outbox insert failed")

	tests := []struct {
		name          string
		failKey       string
		wantCommits   int32
		wantRollbacks int32
	}{
		{
			name:          "insert failure on one row of the first take rolls the take back and the other two takes still run",
			failKey:       secondPost.ID.String(),
			wantCommits:   2,
			wantRollbacks: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			txCounter := &fakeTx{}
			recoveryStore := &mockRecoveryStore{
				beginTx: txCounter.begin,
				takeStalePendingPosts: func(context.Context, time.Time, int) ([]store.StalePost, error) {
					return []store.StalePost{firstPost, secondPost}, nil
				},
				takeStalePlatformPosts: func(_ context.Context, status string, _ time.Time, _ int) ([]store.StalePlatformPost, error) {
					if status == store.PlatformPostStatusQueued {
						return []store.StalePlatformPost{queuedRow}, nil
					}
					return []store.StalePlatformPost{readyRow}, nil
				},
			}
			writer := &mockOutboxWriter{
				insertFn: func(_ context.Context, events ...outbox.Event) error {
					for _, event := range events {
						if event.Key == tt.failKey {
							return errOutboxDown
						}
					}
					return nil
				},
			}
			worker := NewRecoveryWorker(recoveryStore, writer, logger)

			err := worker.sweep(context.Background())

			require.ErrorIs(t, err, errOutboxDown)
			assert.Equal(t, []string{
				store.PlatformPostStatusPending,
				store.PlatformPostStatusQueued,
				store.PlatformPostStatusMediaReady,
			}, recoveryStore.takeOrder, "the other takes still run after the failed one")
			assert.Equal(t, tt.wantCommits, txCounter.commits.Load(), "commits")
			assert.Equal(t, tt.wantRollbacks, txCounter.rollbacks.Load(), "rollbacks")

			var platformEvents []outbox.Event
			for _, event := range writer.events {
				if event.Topic != topics.PostPublish {
					platformEvents = append(platformEvents, event)
				}
			}
			require.Len(t, platformEvents, 2)
			assertPlatformRecoveryEvent(t, platformEvents[0], topics.PlatformPublishRequested, "platform.publish.requested", queuedRow)
			assertPlatformRecoveryEvent(t, platformEvents[1], topics.PlatformPublishReady, "platform.publish.ready", readyRow)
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
			worker := NewRecoveryWorker(recoveryStore, &mockOutboxWriter{}, logger)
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

			worker := NewRecoveryWorker(&mockRecoveryStore{}, &mockOutboxWriter{}, observability.NewLogger())

			assert.Equal(t, tt.want, worker.Name())
		})
	}
}
