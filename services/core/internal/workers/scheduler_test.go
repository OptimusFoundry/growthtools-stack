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

func TestSchedulerWorker_ProcessScheduled(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	firstPost := store.Post{ID: uuid.New(), AccountID: uuid.New()}
	secondPost := store.Post{ID: uuid.New(), AccountID: uuid.New()}
	errClaimQuery := errors.New("claim query failed")
	errBrokerDown := errors.New("broker down")
	errListQuery := errors.New("list query failed")

	claimByPost := func(results map[uuid.UUID]claimResult) func(context.Context, uuid.UUID, uuid.UUID, time.Time) (string, bool, error) {
		return func(_ context.Context, _, id uuid.UUID, _ time.Time) (string, bool, error) {
			result := results[id]
			return result.status, result.claimed, result.err
		}
	}

	tests := []struct {
		name        string
		posts       []store.Post
		listErr     error
		claim       func(context.Context, uuid.UUID, uuid.UUID, time.Time) (string, bool, error)
		publishFn   func(ctx context.Context, topic, key string, payload any) error
		wantErr     error
		wantErrText string
		wantClaims  []store.Post
		wantEvents  []store.Post
	}{
		{
			name:       "claim gives publishing sends one post.publish event",
			posts:      []store.Post{firstPost},
			claim:      claimByPost(map[uuid.UUID]claimResult{firstPost.ID: {status: "publishing", claimed: true}}),
			wantClaims: []store.Post{firstPost},
			wantEvents: []store.Post{firstPost},
		},
		{
			name:       "claim gives failed sends no event",
			posts:      []store.Post{firstPost},
			claim:      claimByPost(map[uuid.UUID]claimResult{firstPost.ID: {status: "failed", claimed: true}}),
			wantClaims: []store.Post{firstPost},
		},
		{
			name:       "lost claim sends no event",
			posts:      []store.Post{firstPost},
			claim:      claimByPost(map[uuid.UUID]claimResult{firstPost.ID: {}}),
			wantClaims: []store.Post{firstPost},
		},
		{
			name:       "claim gives publishing but is not won sends no event",
			posts:      []store.Post{firstPost},
			claim:      claimByPost(map[uuid.UUID]claimResult{firstPost.ID: {status: "publishing", claimed: false}}),
			wantClaims: []store.Post{firstPost},
		},
		{
			name:  "claim error on the first post still claims and sends the second",
			posts: []store.Post{firstPost, secondPost},
			claim: claimByPost(map[uuid.UUID]claimResult{
				firstPost.ID:  {err: errClaimQuery},
				secondPost.ID: {status: "publishing", claimed: true},
			}),
			wantClaims: []store.Post{firstPost, secondPost},
			wantEvents: []store.Post{secondPost},
		},
		{
			name:  "send error on the first post still claims and sends the second",
			posts: []store.Post{firstPost, secondPost},
			claim: claimByPost(map[uuid.UUID]claimResult{
				firstPost.ID:  {status: "publishing", claimed: true},
				secondPost.ID: {status: "publishing", claimed: true},
			}),
			publishFn: func(_ context.Context, _, key string, _ any) error {
				if key == firstPost.ID.String() {
					return errBrokerDown
				}
				return nil
			},
			wantClaims: []store.Post{firstPost, secondPost},
			wantEvents: []store.Post{firstPost, secondPost},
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

			schedulerStore := &mockSchedulerStore{
				getDueScheduledPosts: func(context.Context, time.Time) ([]store.Post, error) {
					return tt.posts, tt.listErr
				},
				claimDueScheduledPost: tt.claim,
			}
			publisher := &mockEventPublisher{publishFn: tt.publishFn}
			worker := NewSchedulerWorker(schedulerStore, publisher, logger)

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
			require.Len(t, publisher.publishCalls, len(tt.wantEvents))
			for i, wantPost := range tt.wantEvents {
				assert.Equal(t, "post.publish", publisher.publishCalls[i].Topic)
				assert.Equal(t, wantPost.ID.String(), publisher.publishCalls[i].Key)
				assert.Equal(t, PublishEvent{PostID: wantPost.ID, AccountID: wantPost.AccountID}, publisher.publishCalls[i].Payload)
			}
		})
	}
}

type claimResult struct {
	status  string
	claimed bool
	err     error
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
			publisher := &mockEventPublisher{}
			firstWorker := NewSchedulerWorker(schedulerStore, publisher, logger)
			secondWorker := NewSchedulerWorker(schedulerStore, publisher, logger)

			require.NoError(t, firstWorker.processScheduled(context.Background()))
			require.NoError(t, secondWorker.processScheduled(context.Background()))

			assert.Len(t, schedulerStore.claimCalls, 2)
			require.Len(t, publisher.publishCalls, 1)
			assert.Equal(t, "post.publish", publisher.publishCalls[0].Topic)
			assert.Equal(t, duePost.ID.String(), publisher.publishCalls[0].Key)
		})
	}
}
