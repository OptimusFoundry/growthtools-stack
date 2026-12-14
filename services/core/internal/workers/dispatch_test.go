package workers

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dispatchRun holds one DispatchWorker with the doubles that a case checks afterwards.
type dispatchRun struct {
	store     *mockAsyncStore
	writer    *mockOutboxWriter
	txCounter *fakeTx
	worker    *DispatchWorker
}

func newDispatchRun(accountID, postID uuid.UUID, rows []store.PlatformPost) *dispatchRun {
	run := &dispatchRun{
		store:     &mockAsyncStore{},
		writer:    &mockOutboxWriter{},
		txCounter: &fakeTx{},
	}
	run.store.beginTx = run.txCounter.begin
	run.store.getPostByID = func(context.Context, uuid.UUID, uuid.UUID) (store.Post, error) {
		return store.Post{ID: postID, AccountID: accountID}, nil
	}
	run.store.getPlatformPostsByPostID = func(context.Context, uuid.UUID) ([]store.PlatformPost, error) {
		return rows, nil
	}
	run.worker = NewDispatchWorker(run.store, run.writer, observability.NewLogger())
	return run
}

func assertRequestedEvent(t *testing.T, event outbox.Event, row store.PlatformPost, accountID uuid.UUID) {
	t.Helper()

	assert.Equal(t, topics.PlatformPublishRequested, event.Topic)
	assert.Equal(t, "platform.publish.requested", event.Type)
	assert.Equal(t, row.ID.String(), event.Key)
	assert.Equal(t, accountID, event.AccountID)
	data := payloadOf(t, event)
	assert.Equal(t, row.ID.String(), data["platform_post_id"])
	assert.Equal(t, row.PostID.String(), data["post_id"])
	assert.Equal(t, accountID.String(), data["account_id"])
}

func TestDispatchWorker_Process(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()
	postID := uuid.New()
	pendingRow := store.PlatformPost{ID: uuid.New(), PostID: postID, Platform: "x", Status: store.PlatformPostStatusPending}
	queuedRow := store.PlatformPost{ID: uuid.New(), PostID: postID, Platform: "linkedin", Status: store.PlatformPostStatusQueued}
	publishedRow := store.PlatformPost{ID: uuid.New(), PostID: postID, Platform: "bluesky", Status: store.PlatformPostStatusPublished}
	secondPendingRow := store.PlatformPost{ID: uuid.New(), PostID: postID, Platform: "threads", Status: store.PlatformPostStatusPending}

	tests := []struct {
		name        string
		rows        []store.PlatformPost
		wantEvents  []store.PlatformPost
		wantCommits int32
	}{
		{
			name:        "one pending and one queued row send one event for the pending row in one commit",
			rows:        []store.PlatformPost{pendingRow, queuedRow},
			wantEvents:  []store.PlatformPost{pendingRow},
			wantCommits: 1,
		},
		{
			name:        "two pending rows send one event each in two commits and skip rows that are not pending",
			rows:        []store.PlatformPost{pendingRow, queuedRow, publishedRow, secondPendingRow},
			wantEvents:  []store.PlatformPost{pendingRow, secondPendingRow},
			wantCommits: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newDispatchRun(accountID, postID, tt.rows)
			envelope := envelopeOf(t, "post.publish", accountID, PublishEvent{PostID: postID, AccountID: accountID})

			require.NoError(t, run.worker.Process(tracedContext(t), envelope))

			require.Len(t, run.store.transitionCalls, len(tt.wantEvents), "one claim for each pending row")
			for _, call := range run.store.transitionCalls {
				assert.Equal(t, store.PlatformPostStatusPending, call.From)
				assert.Equal(t, store.PlatformPostStatusQueued, call.To)
			}
			require.Len(t, run.writer.events, len(tt.wantEvents))
			for i, row := range tt.wantEvents {
				assertRequestedEvent(t, run.writer.events[i], row, accountID)
			}
			assert.Equal(t, tt.wantCommits, run.txCounter.commits.Load(), "commits")
			assert.Equal(t, int32(0), run.txCounter.rollbacks.Load(), "rollbacks")
		})
	}
}

func TestDispatchWorker_Process_Malformed(t *testing.T) {
	t.Parallel()

	accountID := uuid.NewString()
	postID := uuid.NewString()

	tests := []struct {
		name string
		data map[string]any
	}{
		{name: "empty data returns ErrMalformed", data: nil},
		{name: "wrong data type returns ErrMalformed", data: map[string]any{"post_id": 7, "account_id": []string{"x"}}},
		{name: "nil post_id returns ErrMalformed", data: map[string]any{"post_id": uuid.Nil.String(), "account_id": accountID}},
		{name: "nil account_id returns ErrMalformed", data: map[string]any{"post_id": postID, "account_id": uuid.Nil.String()}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newDispatchRun(uuid.New(), uuid.New(), nil)
			envelope := kafka.EventMessage{ID: uuid.NewString(), Type: "post.publish", Data: tt.data}

			err := run.worker.Process(tracedContext(t), envelope)

			require.ErrorIs(t, err, consume.ErrMalformed)
			assert.Empty(t, run.store.transitionCalls, "no store call")
			assert.Empty(t, run.writer.events)
			assert.Equal(t, 0, run.writer.insertCalls)
		})
	}
}

func TestDispatchWorker_Process_PostNotFound(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()
	postID := uuid.New()
	errPlatformPostsLoad := errors.New("platform posts query failed")
	errPostLoad := errors.New("post query failed")

	tests := []struct {
		name         string
		postErr      error
		platformErr  error
		wantAlready  bool
		wantSentinel error
	}{
		{
			name:         "post not found wraps ErrAlreadyDone",
			postErr:      fmt.Errorf("get post: %w", store.ErrNotFound),
			wantAlready:  true,
			wantSentinel: store.ErrNotFound,
		},
		{
			name:         "another post load error is returned and is not ErrAlreadyDone",
			postErr:      errPostLoad,
			wantSentinel: errPostLoad,
		},
		{
			name:         "platform posts load error is returned and is not ErrAlreadyDone",
			platformErr:  errPlatformPostsLoad,
			wantSentinel: errPlatformPostsLoad,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newDispatchRun(accountID, postID, nil)
			if tt.postErr != nil {
				run.store.getPostByID = func(context.Context, uuid.UUID, uuid.UUID) (store.Post, error) {
					return store.Post{}, tt.postErr
				}
			}
			if tt.platformErr != nil {
				run.store.getPlatformPostsByPostID = func(context.Context, uuid.UUID) ([]store.PlatformPost, error) {
					return nil, tt.platformErr
				}
			}
			envelope := envelopeOf(t, "post.publish", accountID, PublishEvent{PostID: postID, AccountID: accountID})

			err := run.worker.Process(tracedContext(t), envelope)

			require.ErrorIs(t, err, tt.wantSentinel)
			assert.Equal(t, tt.wantAlready, errors.Is(err, consume.ErrAlreadyDone))
			assert.Empty(t, run.writer.events)
		})
	}
}

func TestDispatchWorker_Process_InsertFailure(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()
	postID := uuid.New()
	firstRow := store.PlatformPost{ID: uuid.New(), PostID: postID, Platform: "x", Status: store.PlatformPostStatusPending}
	secondRow := store.PlatformPost{ID: uuid.New(), PostID: postID, Platform: "linkedin", Status: store.PlatformPostStatusPending}
	errOutboxDown := errors.New("outbox insert failed")

	tests := []struct {
		name          string
		failKey       string
		wantEvents    []store.PlatformPost
		wantCommits   int32
		wantRollbacks int32
	}{
		{
			name:          "insert failure for row 1 of 2 rolls it back, row 2 still gets its event and the error is returned",
			failKey:       firstRow.ID.String(),
			wantEvents:    []store.PlatformPost{secondRow},
			wantCommits:   1,
			wantRollbacks: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newDispatchRun(accountID, postID, []store.PlatformPost{firstRow, secondRow})
			run.writer.insertFn = func(_ context.Context, events ...outbox.Event) error {
				for _, event := range events {
					if event.Key == tt.failKey {
						return errOutboxDown
					}
				}
				return nil
			}
			envelope := envelopeOf(t, "post.publish", accountID, PublishEvent{PostID: postID, AccountID: accountID})

			err := run.worker.Process(tracedContext(t), envelope)

			require.ErrorIs(t, err, errOutboxDown)
			assert.Equal(t, 2, run.writer.insertCalls, "both rows reach the insert")
			require.Len(t, run.writer.events, len(tt.wantEvents))
			for i, row := range tt.wantEvents {
				assertRequestedEvent(t, run.writer.events[i], row, accountID)
			}
			assert.Equal(t, tt.wantCommits, run.txCounter.commits.Load(), "commits")
			assert.Equal(t, tt.wantRollbacks, run.txCounter.rollbacks.Load(), "rollbacks")
		})
	}
}

func TestDispatchWorker_Process_LostClaim(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()
	postID := uuid.New()
	lostRow := store.PlatformPost{ID: uuid.New(), PostID: postID, Platform: "x", Status: store.PlatformPostStatusPending}
	wonRow := store.PlatformPost{ID: uuid.New(), PostID: postID, Platform: "linkedin", Status: store.PlatformPostStatusPending}
	errClaimQuery := errors.New("claim query failed")

	tests := []struct {
		name        string
		rows        []store.PlatformPost
		claim       func(params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error)
		wantErr     error
		wantEvents  []store.PlatformPost
		wantCommits int32
	}{
		{
			name: "a lost claim sends no event and returns no error",
			rows: []store.PlatformPost{lostRow},
			claim: func(store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
				return store.PlatformPost{}, false, nil
			},
		},
		{
			name: "a lost claim on row 1 still sends the event of row 2",
			rows: []store.PlatformPost{lostRow, wonRow},
			claim: func(params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
				if params.ID == lostRow.ID {
					return store.PlatformPost{}, false, nil
				}
				return store.PlatformPost{ID: params.ID, PostID: postID, Status: params.To}, true, nil
			},
			wantEvents:  []store.PlatformPost{wonRow},
			wantCommits: 1,
		},
		{
			name: "a claim error on row 1 is returned and row 2 still gets its event",
			rows: []store.PlatformPost{lostRow, wonRow},
			claim: func(params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
				if params.ID == lostRow.ID {
					return store.PlatformPost{}, false, errClaimQuery
				}
				return store.PlatformPost{ID: params.ID, PostID: postID, Status: params.To}, true, nil
			},
			wantErr:     errClaimQuery,
			wantEvents:  []store.PlatformPost{wonRow},
			wantCommits: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newDispatchRun(accountID, postID, tt.rows)
			run.store.transitionPlatformPost = func(_ context.Context, params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
				return tt.claim(params)
			}
			envelope := envelopeOf(t, "post.publish", accountID, PublishEvent{PostID: postID, AccountID: accountID})

			err := run.worker.Process(tracedContext(t), envelope)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Len(t, run.writer.events, len(tt.wantEvents))
			for i, row := range tt.wantEvents {
				assertRequestedEvent(t, run.writer.events[i], row, accountID)
			}
			assert.Equal(t, tt.wantCommits, run.txCounter.commits.Load(), "commits")
		})
	}
}
