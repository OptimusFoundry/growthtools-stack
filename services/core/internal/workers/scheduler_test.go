package workers

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	platformdb "meerkat/platform/db"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type claimResult struct {
	status  string
	claimed bool
	err     error
}

func claimByPost(results map[uuid.UUID]claimResult) func(context.Context, uuid.UUID, uuid.UUID, time.Time) (string, bool, error) {
	return func(_ context.Context, _, id uuid.UUID, _ time.Time) (string, bool, error) {
		result := results[id]
		return result.status, result.claimed, result.err
	}
}

func assertPostPublishEvent(t *testing.T, event outbox.Event, post store.Post) {
	t.Helper()

	assert.Equal(t, topics.PostPublish, event.Topic)
	assert.Equal(t, "post.publish", event.Type)
	assert.Equal(t, post.ID.String(), event.Key)
	assert.Equal(t, post.AccountID, event.AccountID)

	data := payloadOf(t, event)
	assert.Equal(t, post.ID.String(), data["post_id"])
	assert.Equal(t, post.AccountID.String(), data["account_id"])
	assert.Contains(t, data, "platforms")
	assert.Nil(t, data["platforms"])
}

func TestSchedulerWorker_ProcessScheduled(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	firstPost := store.Post{ID: uuid.New(), AccountID: uuid.New()}
	secondPost := store.Post{ID: uuid.New(), AccountID: uuid.New()}
	errClaimQuery := errors.New("claim query failed")
	errListQuery := errors.New("list query failed")

	tests := []struct {
		name           string
		posts          []store.Post
		listErr        error
		claim          func(context.Context, uuid.UUID, uuid.UUID, time.Time) (string, bool, error)
		failFirstBegin bool
		wantErr        error
		wantErrText    string
		wantClaims     []store.Post
		wantEvents     []store.Post
		wantCommits    int32
		wantRollbacks  int32
	}{
		{
			name:  "two due posts claimed as publishing send one event each in two commits",
			posts: []store.Post{firstPost, secondPost},
			claim: claimByPost(map[uuid.UUID]claimResult{
				firstPost.ID:  {status: "publishing", claimed: true},
				secondPost.ID: {status: "publishing", claimed: true},
			}),
			wantClaims:  []store.Post{firstPost, secondPost},
			wantEvents:  []store.Post{firstPost, secondPost},
			wantCommits: 2,
		},
		{
			name:  "claim error on the first post rolls back and still sends the second",
			posts: []store.Post{firstPost, secondPost},
			claim: claimByPost(map[uuid.UUID]claimResult{
				firstPost.ID:  {err: errClaimQuery},
				secondPost.ID: {status: "publishing", claimed: true},
			}),
			wantClaims:    []store.Post{firstPost, secondPost},
			wantEvents:    []store.Post{secondPost},
			wantCommits:   1,
			wantRollbacks: 1,
		},
		{
			name:  "begin error on the first post claims nothing for it and sends the second",
			posts: []store.Post{firstPost, secondPost},
			claim: claimByPost(map[uuid.UUID]claimResult{
				firstPost.ID:  {status: "publishing", claimed: true},
				secondPost.ID: {status: "publishing", claimed: true},
			}),
			failFirstBegin: true,
			wantClaims:     []store.Post{secondPost},
			wantEvents:     []store.Post{secondPost},
			wantCommits:    1,
		},
		{
			name:        "list error returns the wrapped error and claims nothing",
			listErr:     errListQuery,
			wantErr:     errListQuery,
			wantErrText: "failed to get due scheduled posts",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			txCounter := &fakeTx{}
			var beginCalls atomic.Int32
			schedulerStore := &mockSchedulerStore{
				beginTx: func(ctx context.Context) (context.Context, *platformdb.Tx, error) {
					if tt.failFirstBegin && beginCalls.Add(1) == 1 {
						return ctx, nil, errors.New("begin failed")
					}
					return txCounter.begin(ctx)
				},
				getDueScheduledPosts: func(context.Context, time.Time) ([]store.Post, error) {
					return tt.posts, tt.listErr
				},
				claimDueScheduledPost: tt.claim,
			}
			writer := &mockOutboxWriter{}
			worker := NewSchedulerWorker(schedulerStore, writer, logger)

			err := worker.processScheduled(context.Background())

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Contains(t, err.Error(), tt.wantErrText)
			} else {
				require.NoError(t, err)
			}
			require.Len(t, schedulerStore.getDueCalls, 1)
			require.Len(t, schedulerStore.claimCalls, len(tt.wantClaims))
			for i, wantPost := range tt.wantClaims {
				assert.Equal(t, wantPost.AccountID, schedulerStore.claimCalls[i].AccountID)
				assert.Equal(t, wantPost.ID, schedulerStore.claimCalls[i].ID)
				assert.Equal(t, schedulerStore.getDueCalls[0], schedulerStore.claimCalls[i].Now, "the list and each claim use one now")
			}
			require.Len(t, writer.events, len(tt.wantEvents))
			for i, wantPost := range tt.wantEvents {
				assertPostPublishEvent(t, writer.events[i], wantPost)
			}
			assert.Equal(t, tt.wantCommits, txCounter.commits.Load(), "commits")
			assert.Equal(t, tt.wantRollbacks, txCounter.rollbacks.Load(), "rollbacks")
		})
	}
}

func TestSchedulerWorker_InsertFailureRollsBack(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	firstPost := store.Post{ID: uuid.New(), AccountID: uuid.New()}
	secondPost := store.Post{ID: uuid.New(), AccountID: uuid.New()}
	errOutboxDown := errors.New("outbox insert failed")

	tests := []struct {
		name          string
		failKey       string
		wantEvents    []store.Post
		wantCommits   int32
		wantRollbacks int32
	}{
		{
			name:          "insert failure for the first post rolls it back and the second post still gets its event",
			failKey:       firstPost.ID.String(),
			wantEvents:    []store.Post{secondPost},
			wantCommits:   1,
			wantRollbacks: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			txCounter := &fakeTx{}
			schedulerStore := &mockSchedulerStore{
				beginTx: txCounter.begin,
				getDueScheduledPosts: func(context.Context, time.Time) ([]store.Post, error) {
					return []store.Post{firstPost, secondPost}, nil
				},
				claimDueScheduledPost: claimByPost(map[uuid.UUID]claimResult{
					firstPost.ID:  {status: "publishing", claimed: true},
					secondPost.ID: {status: "publishing", claimed: true},
				}),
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
			worker := NewSchedulerWorker(schedulerStore, writer, logger)

			require.NoError(t, worker.processScheduled(context.Background()))

			assert.Equal(t, 2, writer.insertCalls, "both posts reach the insert")
			require.Len(t, writer.events, len(tt.wantEvents))
			for i, wantPost := range tt.wantEvents {
				assertPostPublishEvent(t, writer.events[i], wantPost)
			}
			assert.Equal(t, tt.wantCommits, txCounter.commits.Load(), "commits")
			assert.Equal(t, tt.wantRollbacks, txCounter.rollbacks.Load(), "rollbacks")
		})
	}
}

func TestSchedulerWorker_FailedClaimSendsNoEvent(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	duePost := store.Post{ID: uuid.New(), AccountID: uuid.New()}

	tests := []struct {
		name  string
		claim claimResult
	}{
		{name: "claim gives status failed commits and sends no event", claim: claimResult{status: "failed", claimed: true}},
		{name: "claim not won commits and sends no event", claim: claimResult{claimed: false}},
		{name: "claim gives publishing but is not won commits and sends no event", claim: claimResult{status: "publishing", claimed: false}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			txCounter := &fakeTx{}
			schedulerStore := &mockSchedulerStore{
				beginTx: txCounter.begin,
				getDueScheduledPosts: func(context.Context, time.Time) ([]store.Post, error) {
					return []store.Post{duePost}, nil
				},
				claimDueScheduledPost: claimByPost(map[uuid.UUID]claimResult{duePost.ID: tt.claim}),
			}
			writer := &mockOutboxWriter{}
			worker := NewSchedulerWorker(schedulerStore, writer, logger)

			require.NoError(t, worker.processScheduled(context.Background()))

			assert.Len(t, schedulerStore.claimCalls, 1)
			assert.Equal(t, int32(1), txCounter.commits.Load(), "the claim commits")
			assert.Equal(t, int32(0), txCounter.rollbacks.Load())
			assert.Equal(t, 0, writer.insertCalls)
			assert.Empty(t, writer.events)
		})
	}
}

func TestSchedulerWorker_TwoSchedulers(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	duePost := store.Post{ID: uuid.New(), AccountID: uuid.New()}

	tests := []struct {
		name string
	}{
		{name: "two schedulers that read the same due post send one event"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			won := false
			schedulerStore := &mockSchedulerStore{
				getDueScheduledPosts: func(context.Context, time.Time) ([]store.Post, error) {
					return []store.Post{duePost}, nil
				},
				claimDueScheduledPost: func(context.Context, uuid.UUID, uuid.UUID, time.Time) (string, bool, error) {
					if won {
						return "", false, nil
					}
					won = true
					return "publishing", true, nil
				},
			}
			writer := &mockOutboxWriter{}
			firstWorker := NewSchedulerWorker(schedulerStore, writer, logger)
			secondWorker := NewSchedulerWorker(schedulerStore, writer, logger)

			require.NoError(t, firstWorker.processScheduled(context.Background()))
			require.NoError(t, secondWorker.processScheduled(context.Background()))

			assert.Len(t, schedulerStore.claimCalls, 2)
			require.Len(t, writer.events, 1)
			assertPostPublishEvent(t, writer.events[0], duePost)
		})
	}
}
