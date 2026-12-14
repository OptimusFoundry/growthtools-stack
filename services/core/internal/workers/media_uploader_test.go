package workers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/platform/adapters"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uploadRun holds one MediaUploadWorker with the doubles that a case can change before it runs.
type uploadRun struct {
	store          *mockAsyncStore
	pub            *mockEventPublisher
	asyncAdapter   *mockAsyncAdapter
	syncAdapter    *mockAdapter
	useSyncAdapter bool
	noAdapter      bool
	tokenRefreshes int
	refreshErr     error
	payload        []byte

	// claimResult is the result of the queued to uploading claim.
	claimResult func() (store.PlatformPost, bool, error)
	// laterTransition is the result of each later transition. Nil keeps the mock default.
	laterTransition func(params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error)
}

func TestMediaUploadWorker_Handle(t *testing.T) {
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

	newUploadRun := func() *uploadRun {
		run := &uploadRun{
			store:        &mockAsyncStore{},
			pub:          &mockEventPublisher{},
			asyncAdapter: &mockAsyncAdapter{},
			syncAdapter:  &mockAdapter{},
		}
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
		b, _ := json.Marshal(asyncEvent{PlatformPostID: ppID, PostID: postID, AccountID: accountID})
		run.payload = b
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
				require.Len(t, run.pub.publishCalls, 1)
				assert.Equal(t, TopicPlatformPublishReady, run.pub.publishCalls[0].Topic)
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
				assert.Empty(t, run.pub.publishCalls, "no event for a parked row")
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
				assert.Empty(t, run.pub.publishCalls, "no event")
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
				assert.Empty(t, run.pub.publishCalls, "no event")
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
				assert.Empty(t, run.pub.publishCalls, "no event")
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
				assert.Empty(t, run.pub.publishCalls, "no event")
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
				assert.Empty(t, run.pub.publishCalls, "no event")
			},
		},
		{
			name: "invalid event JSON returns error",
			setup: func(run *uploadRun) {
				run.payload = []byte("not json")
			},
			errText: "unmarshal",
			assertFn: func(t *testing.T, run *uploadRun) {
				assert.Empty(t, run.store.transitionCalls)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			run := newUploadRun()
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
			w := &MediaUploadWorker{
				publisher:      run.pub,
				store:          run.store,
				registry:       registry,
				tokenRefresher: refresher,
				logger:         logger,
			}

			err := w.handle(context.Background(), nil, run.payload)

			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
			} else if tc.errText == "" {
				require.NoError(t, err)
			}
			if tc.errText != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.errText)
			}
			tc.assertFn(t, run)
		})
	}
}

var errClaimQuery = errors.New("claim query failed")

var errTransitionQuery = errors.New("transition query failed")

// Compile-time check: mockAsyncStore satisfies AsyncPublishStore
var _ AsyncPublishStore = (*mockAsyncStore)(nil)
