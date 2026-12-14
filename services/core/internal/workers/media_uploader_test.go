package workers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/internal/platform/adapters"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uploadRun holds one MediaUploadWorker with the doubles that a case can change before it runs.
type uploadRun struct {
	store          *mockAsyncStore
	writer         *mockOutboxWriter
	txCounter      *fakeTx
	asyncAdapter   *mockAsyncAdapter
	syncAdapter    *mockAdapter
	useSyncAdapter bool
	noAdapter      bool
	tokenRefreshes int
	refreshErr     error
	envelope       kafka.EventMessage

	// claimResult is the result of the queued to uploading claim.
	claimResult func() (store.PlatformPost, bool, error)
	// laterTransition is the result of each later transition. Nil keeps the mock default.
	laterTransition func(params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error)
}

func TestMediaUploadWorker_Process(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	accountID := uuid.New()
	postID := uuid.New()
	ppID := uuid.New()

	defaultConn := store.PlatformConnection{
		Platform:       "x",
		AccessToken:    "token123",
		AccountID:      accountID,
		PlatformUserID: "user1",
	}

	// claimedPP is the row that the queued to uploading claim returns by default.
	claimedPP := store.PlatformPost{
		ID:           ppID,
		PostID:       postID,
		Platform:     "x",
		Status:       store.PlatformPostStatusUploading,
		MaxAttempts:  3,
		AttemptCount: 0,
	}

	newUploadRun := func(t *testing.T) *uploadRun {
		t.Helper()
		run := &uploadRun{
			store:        &mockAsyncStore{},
			writer:       &mockOutboxWriter{},
			txCounter:    &fakeTx{},
			asyncAdapter: &mockAsyncAdapter{},
			syncAdapter:  &mockAdapter{},
		}
		run.store.beginTx = run.txCounter.begin
		run.store.getPlatformPostOwner = ownerReadOf(accountID, postID, "x")
		run.claimResult = func() (store.PlatformPost, bool, error) { return claimedPP, true, nil }
		run.store.getPostByID = func(_ context.Context, _, _ uuid.UUID) (store.Post, error) {
			return store.Post{ID: postID, AccountID: accountID, Content: "parent content"}, nil
		}
		run.store.listPlatformConnectionsByAccount = func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
			return []store.PlatformConnection{defaultConn}, nil
		}
		run.store.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{claimedPP}, nil
		}
		run.store.transitionPlatformPost = func(_ context.Context, params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
			if params.From == store.PlatformPostStatusQueued && params.To == store.PlatformPostStatusUploading {
				return run.claimResult()
			}
			if run.laterTransition != nil {
				return run.laterTransition(params)
			}
			row := store.PlatformPost{ID: params.ID, PostID: postID, Platform: "x", Status: params.To}
			return row, true, nil
		}
		run.envelope = envelopeOf(t, "platform.publish.requested", accountID, asyncEvent{PlatformPostID: ppID, PostID: postID, AccountID: accountID})
		return run
	}

	tests := []struct {
		name     string
		setup    func(run *uploadRun)
		wantErr  error
		errText  string
		assertFn func(t *testing.T, run *uploadRun)
	}{
		{
			name: "async adapter readyNow=true emits platform.publish.ready and marks media_ready",
			setup: func(run *uploadRun) {
				run.asyncAdapter.startPublishFn = func(_ context.Context, _ adapters.PostSpec, _ store.PlatformConnection) (json.RawMessage, bool, error) {
					return json.RawMessage(`{"items":[]}`), true, nil
				}
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				require.Len(t, run.store.transitionCalls, 2)
				claim := run.store.transitionCalls[0]
				assert.Equal(t, store.PlatformPostStatusQueued, claim.From)
				assert.Equal(t, store.PlatformPostStatusUploading, claim.To)
				ready := run.store.transitionCalls[1]
				assert.Equal(t, ppID, ready.ID)
				assert.Equal(t, store.PlatformPostStatusUploading, ready.From)
				assert.Equal(t, store.PlatformPostStatusMediaReady, ready.To)
				assert.JSONEq(t, `{"items":[]}`, string(ready.MediaHandle))
				require.Len(t, run.writer.events, 1)
				event := run.writer.events[0]
				assert.Equal(t, topics.PlatformPublishReady, event.Topic)
				assert.Equal(t, "platform.publish.ready", event.Type)
				assert.Equal(t, ppID.String(), event.Key)
				assert.Equal(t, accountID, event.AccountID)
				data := payloadOf(t, event)
				assert.Equal(t, ppID.String(), data["platform_post_id"])
				assert.Equal(t, postID.String(), data["post_id"])
				assert.Equal(t, accountID.String(), data["account_id"])
				assert.Equal(t, int32(1), run.txCounter.commits.Load(), "the transition and the event commit together")
				assert.Equal(t, int32(0), run.txCounter.rollbacks.Load())
			},
		},
		{
			name: "async adapter readyNow=false parks row in awaiting_media",
			setup: func(run *uploadRun) {
				run.asyncAdapter.startPublishFn = func(_ context.Context, _ adapters.PostSpec, _ store.PlatformConnection) (json.RawMessage, bool, error) {
					return json.RawMessage(`{"items":[]}`), false, nil
				}
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				require.Len(t, run.store.transitionCalls, 2)
				parked := run.store.transitionCalls[1]
				assert.Equal(t, store.PlatformPostStatusUploading, parked.From)
				assert.Equal(t, store.PlatformPostStatusAwaitingMedia, parked.To)
				assert.JSONEq(t, `{"items":[]}`, string(parked.MediaHandle))
				assert.Empty(t, run.writer.events, "no event for a parked row")
			},
		},
		{
			name: "StartPublish failure marks platform post failed",
			setup: func(run *uploadRun) {
				run.asyncAdapter.startPublishFn = func(_ context.Context, _ adapters.PostSpec, _ store.PlatformConnection) (json.RawMessage, bool, error) {
					return nil, false, errors.New("upload failed")
				}
				// After the write applied, the stored row is failed with no attempts left.
				run.store.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
					failedPP := claimedPP
					failedPP.Status = store.PlatformPostStatusFailed
					failedPP.AttemptCount = failedPP.MaxAttempts
					return []store.PlatformPost{failedPP}, nil
				}
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, ppID, call.ID)
				assert.Equal(t, store.PlatformPostStatusUploading, call.From)
				assert.Equal(t, 0, call.AttemptCount)
				assert.Contains(t, call.ErrorMessage, "StartPublish")
				assert.NotNil(t, call.NextRetryAt)
				assert.Len(t, run.store.updatePostStatusCalls, 1, "the parent is reconciled after the write applied")
			},
		},
		{
			name: "non-async adapter falls back to synchronous publish",
			setup: func(run *uploadRun) {
				run.useSyncAdapter = true
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				require.Len(t, run.store.updatePlatformPostStatusCalls, 1)
				call := run.store.updatePlatformPostStatusCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublished, call.Status)
				require.NotNil(t, call.AttemptCount)
				assert.Equal(t, 1, *call.AttemptCount)
			},
		},
		{
			name: "synchronous publish failure marks failed with retry",
			setup: func(run *uploadRun) {
				run.useSyncAdapter = true
				run.syncAdapter.publishFn = func(_ context.Context, _ string, _ []string, _ store.PlatformConnection) (adapters.PlatformPostResult, error) {
					return adapters.PlatformPostResult{}, errors.New("api error")
				}
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusUploading, call.From)
				assert.Contains(t, call.ErrorMessage, "api error")
				assert.NotNil(t, call.NextRetryAt)
				assert.Empty(t, run.store.updatePlatformPostStatusCalls)
			},
		},
		{
			name: "lost claim makes no platform call",
			setup: func(run *uploadRun) {
				run.claimResult = func() (store.PlatformPost, bool, error) { return store.PlatformPost{}, false, nil }
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				assert.Equal(t, 0, run.tokenRefreshes, "no token refresh")
				assert.Equal(t, 0, run.asyncAdapter.startCalls, "no StartPublish call")
				assert.Empty(t, run.writer.events, "no event")
				assert.Empty(t, run.store.updatePlatformPostStatusCalls, "no published write")
				assert.Empty(t, run.store.failPlatformPostCalls, "no failed write")
				assert.Empty(t, run.store.updatePostStatusCalls, "no parent update")
				assert.Len(t, run.store.transitionCalls, 1, "no transition after the lost claim")
			},
		},
		{
			name: "claim error makes no platform call",
			setup: func(run *uploadRun) {
				run.claimResult = func() (store.PlatformPost, bool, error) {
					return store.PlatformPost{}, false, errClaimQuery
				}
			},
			wantErr: errClaimQuery,
			errText: "claim platform post",
			assertFn: func(t *testing.T, run *uploadRun) {
				assert.Equal(t, 0, run.asyncAdapter.startCalls, "no StartPublish call")
				assert.Equal(t, 0, run.tokenRefreshes, "no token refresh")
				assert.Empty(t, run.store.updatePlatformPostStatusCalls)
				assert.Empty(t, run.store.failPlatformPostCalls)
			},
		},
		{
			name: "uses the claimed row",
			setup: func(run *uploadRun) {
				run.useSyncAdapter = true
				claimedContent := "content of the claimed row"
				run.claimResult = func() (store.PlatformPost, bool, error) {
					return store.PlatformPost{
						ID: ppID, PostID: postID, Platform: "x", Status: store.PlatformPostStatusUploading,
						Content: &claimedContent, AttemptCount: 1, MaxAttempts: 3,
					}, true, nil
				}
				run.syncAdapter.publishFn = func(_ context.Context, content string, _ []string, _ store.PlatformConnection) (adapters.PlatformPostResult, error) {
					assert.Equal(t, "content of the claimed row", content)
					return adapters.PlatformPostResult{PlatformPostID: "remote-id"}, nil
				}
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				assert.Equal(t, 1, run.syncAdapter.publishCallCount)
				require.Len(t, run.store.updatePlatformPostStatusCalls, 1)
				call := run.store.updatePlatformPostStatusCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublished, call.Status)
				require.NotNil(t, call.AttemptCount)
				assert.Equal(t, 2, *call.AttemptCount)
			},
		},
		{
			name: "parent post load error fails the claimed row",
			setup: func(run *uploadRun) {
				run.store.getPostByID = func(_ context.Context, _, _ uuid.UUID) (store.Post, error) {
					return store.Post{}, errors.New("post load failed")
				}
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusUploading, call.From)
				assert.Contains(t, call.ErrorMessage, "load parent post")
				assert.NotNil(t, call.NextRetryAt)
				assert.Equal(t, 0, run.asyncAdapter.startCalls)
			},
		},
		{
			name: "row moved during the upload sends no event",
			setup: func(run *uploadRun) {
				run.laterTransition = func(store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
					return store.PlatformPost{}, false, nil
				}
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				require.Len(t, run.store.transitionCalls, 2)
				assert.Equal(t, store.PlatformPostStatusMediaReady, run.store.transitionCalls[1].To)
				assert.Empty(t, run.writer.events, "no event")
				assert.Empty(t, run.store.failPlatformPostCalls, "no failed write")
			},
		},
		{
			name: "failed write that does not apply leaves the parent",
			setup: func(run *uploadRun) {
				run.asyncAdapter.startPublishFn = func(_ context.Context, _ adapters.PostSpec, _ store.PlatformConnection) (json.RawMessage, bool, error) {
					return nil, false, errors.New("upload failed")
				}
				run.store.failPlatformPost = func(context.Context, store.FailPlatformPostParams) (bool, error) { return false, nil }
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				assert.Len(t, run.store.failPlatformPostCalls, 1)
				assert.Empty(t, run.store.updatePostStatusCalls)
			},
		},
		{
			name: "connection not found marks failed",
			setup: func(run *uploadRun) {
				run.store.listPlatformConnectionsByAccount = func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
					return []store.PlatformConnection{}, nil
				}
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusUploading, call.From)
				assert.Contains(t, call.ErrorMessage, "connection")
			},
		},
		{
			name: "token refresh failure marks failed",
			setup: func(run *uploadRun) {
				run.refreshErr = errors.New("refresh failed")
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusUploading, call.From)
				assert.Contains(t, call.ErrorMessage, "refresh")
			},
		},
		{
			name: "missing adapter fails the claimed row",
			setup: func(run *uploadRun) {
				run.claimResult = func() (store.PlatformPost, bool, error) {
					row := claimedPP
					row.AttemptCount = 1
					return row, true, nil
				}
				run.noAdapter = true
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusUploading, call.From)
				assert.Equal(t, 1, call.AttemptCount)
				assert.Contains(t, call.ErrorMessage, "no adapter for platform x")
				assert.Equal(t, 0, run.asyncAdapter.startCalls, "no StartPublish call")
				assert.Empty(t, run.writer.events, "no event")
			},
		},
		{
			name: "thread_segments that is not valid JSON fails the claimed row",
			setup: func(run *uploadRun) {
				run.claimResult = func() (store.PlatformPost, bool, error) {
					row := claimedPP
					row.AttemptCount = 1
					badSegments := json.RawMessage(`not json`)
					row.ThreadSegments = &badSegments
					return row, true, nil
				}
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusUploading, call.From)
				assert.Equal(t, 1, call.AttemptCount)
				assert.Contains(t, call.ErrorMessage, "thread_segments")
				assert.Equal(t, 0, run.asyncAdapter.startCalls, "no StartPublish call")
				assert.Empty(t, run.writer.events, "no event")
			},
		},
		{
			name: "transition error after StartPublish fails the claimed row",
			setup: func(run *uploadRun) {
				run.claimResult = func() (store.PlatformPost, bool, error) {
					row := claimedPP
					row.AttemptCount = 1
					return row, true, nil
				}
				run.laterTransition = func(store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
					return store.PlatformPost{}, false, errTransitionQuery
				}
			},
			assertFn: func(t *testing.T, run *uploadRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusUploading, call.From)
				assert.Equal(t, 1, call.AttemptCount)
				assert.Contains(t, call.ErrorMessage, errTransitionQuery.Error())
				assert.Equal(t, 1, run.asyncAdapter.startCalls)
				assert.Empty(t, run.writer.events, "no event")
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			run := newUploadRun(t)
			tc.setup(run)

			var adapter adapters.PlatformAdapter = run.asyncAdapter
			if run.useSyncAdapter {
				adapter = run.syncAdapter
			}
			registered := map[string]adapters.PlatformAdapter{"x": adapter}
			if run.noAdapter {
				registered = map[string]adapters.PlatformAdapter{}
			}
			registry := adapters.NewAdapterRegistry(registered)
			refresher := &mockTokenRefresher{
				ensureFreshFn: func(_ context.Context, conn store.PlatformConnection) (store.PlatformConnection, error) {
					run.tokenRefreshes++
					if run.refreshErr != nil {
						return store.PlatformConnection{}, run.refreshErr
					}
					return conn, nil
				},
			}
			w := NewMediaUploadWorker(run.store, run.writer, registry, refresher, logger)

			err := w.Process(tracedContext(t), run.envelope)

			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				assert.Contains(t, err.Error(), tc.errText)
			} else {
				require.NoError(t, err)
			}
			tc.assertFn(t, run)
		})
	}
}

// newReadyNowUploadRun builds a run whose async adapter is ready at once, so the readyNow
// branch of Process reaches its transaction.
func newReadyNowUploadRun(t *testing.T) (*uploadRun, *MediaUploadWorker) {
	t.Helper()

	accountID := uuid.New()
	postID := uuid.New()
	ppID := uuid.New()
	run := &uploadRun{
		store:        &mockAsyncStore{},
		writer:       &mockOutboxWriter{},
		txCounter:    &fakeTx{},
		asyncAdapter: &mockAsyncAdapter{},
	}
	run.store.beginTx = run.txCounter.begin
	run.store.getPlatformPostOwner = ownerReadOf(accountID, postID, "x")
	run.store.getPostByID = func(context.Context, uuid.UUID, uuid.UUID) (store.Post, error) {
		return store.Post{ID: postID, AccountID: accountID, Content: "parent content"}, nil
	}
	run.store.listPlatformConnectionsByAccount = func(context.Context, uuid.UUID) ([]store.PlatformConnection, error) {
		return []store.PlatformConnection{{Platform: "x", AccessToken: "token123", AccountID: accountID}}, nil
	}
	run.store.getPlatformPostsByPostID = func(context.Context, uuid.UUID) ([]store.PlatformPost, error) {
		return []store.PlatformPost{{ID: ppID, PostID: postID, Platform: "x", Status: store.PlatformPostStatusUploading}}, nil
	}
	run.store.transitionPlatformPost = func(_ context.Context, params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
		return store.PlatformPost{ID: params.ID, PostID: postID, Platform: "x", Status: params.To, MaxAttempts: 3}, true, nil
	}
	run.asyncAdapter.startPublishFn = func(context.Context, adapters.PostSpec, store.PlatformConnection) (json.RawMessage, bool, error) {
		return json.RawMessage(`{"items":[]}`), true, nil
	}
	run.envelope = envelopeOf(t, "platform.publish.requested", accountID, asyncEvent{PlatformPostID: ppID, PostID: postID, AccountID: accountID})

	registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": run.asyncAdapter})
	return run, NewMediaUploadWorker(run.store, run.writer, registry, &mockTokenRefresher{}, observability.NewLogger())
}

func TestMediaUploadWorker_Process_Malformed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		data map[string]any
	}{
		{name: "empty data returns ErrMalformed", data: nil},
		{name: "wrong data type returns ErrMalformed", data: map[string]any{"platform_post_id": 42, "post_id": "x", "account_id": true}},
		{name: "nil platform_post_id returns ErrMalformed", data: map[string]any{
			"platform_post_id": uuid.Nil.String(), "post_id": uuid.NewString(), "account_id": uuid.NewString(),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run, worker := newReadyNowUploadRun(t)
			envelope := kafka.EventMessage{ID: uuid.NewString(), Type: "platform.publish.requested", Data: tt.data}

			err := worker.Process(tracedContext(t), envelope)

			require.ErrorIs(t, err, consume.ErrMalformed)
			assert.Empty(t, run.store.transitionCalls, "no claim")
			assert.Empty(t, run.writer.events)
		})
	}
}

func TestMediaUploadWorker_Process_AlreadyClaimed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "a claim that returns false is a nil error with no platform call and no event"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run, worker := newReadyNowUploadRun(t)
			run.store.transitionPlatformPost = func(context.Context, store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
				return store.PlatformPost{}, false, nil
			}

			require.NoError(t, worker.Process(tracedContext(t), run.envelope))

			assert.Equal(t, 0, run.asyncAdapter.startCalls, "no platform call")
			assert.Empty(t, run.writer.events)
			assert.Equal(t, 0, run.writer.insertCalls)
		})
	}
}

func TestMediaUploadWorker_Process_InsertFailure(t *testing.T) {
	t.Parallel()

	errOutboxDown := errors.New("outbox insert failed")

	tests := []struct {
		name string
	}{
		{name: "insert failure in the readyNow branch rolls back, fails the row and returns nil"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run, worker := newReadyNowUploadRun(t)
			run.writer.insertFn = func(context.Context, ...outbox.Event) error { return errOutboxDown }

			require.NoError(t, worker.Process(tracedContext(t), run.envelope))

			assert.Equal(t, int32(1), run.txCounter.rollbacks.Load(), "rollbacks")
			assert.Equal(t, int32(0), run.txCounter.commits.Load(), "commits")
			assert.Empty(t, run.writer.events, "no event")
			require.Len(t, run.store.failPlatformPostCalls, 1)
			assert.Contains(t, run.store.failPlatformPostCalls[0].ErrorMessage, errOutboxDown.Error())
		})
	}
}

var errClaimQuery = errors.New("claim query failed")

var errTransitionQuery = errors.New("transition query failed")

// Compile-time check: mockAsyncStore satisfies AsyncPublishStore
var _ AsyncPublishStore = (*mockAsyncStore)(nil)
