package workers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/platform/adapters"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// finalizeRun holds one FinalizerWorker with the doubles that a case can change before it runs.
type finalizeRun struct {
	store          *mockAsyncStore
	adapter        *mockAsyncAdapter
	useSyncAdapter bool
	noAdapter      bool
	refreshErr     error
	tokenRefreshes int
	callLog        []string
	finalizeHandle json.RawMessage
	envelope       kafka.EventMessage

	// claimResult is the result of the media_ready to publishing claim.
	claimResult func() (store.PlatformPost, bool, error)
}

func TestFinalizerWorker_Process(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	accountID := uuid.New()
	postID := uuid.New()
	ppID := uuid.New()

	claimedHandle := json.RawMessage(`{"items":[]}`)

	// claimedPP is the row that the media_ready to publishing claim returns by default.
	claimedPP := store.PlatformPost{
		ID:           ppID,
		PostID:       postID,
		Platform:     "x",
		Status:       store.PlatformPostStatusPublishing,
		MaxAttempts:  3,
		AttemptCount: 0,
		MediaHandle:  &claimedHandle,
	}

	defaultConn := store.PlatformConnection{
		Platform:    "x",
		AccessToken: "tok",
		AccountID:   accountID,
	}

	withAttempt := func(attempt int) func() (store.PlatformPost, bool, error) {
		return func() (store.PlatformPost, bool, error) {
			row := claimedPP
			row.AttemptCount = attempt
			return row, true, nil
		}
	}

	newFinalizeRun := func(t *testing.T) *finalizeRun {
		t.Helper()
		run := &finalizeRun{store: &mockAsyncStore{}, adapter: &mockAsyncAdapter{}}
		run.claimResult = func() (store.PlatformPost, bool, error) { return claimedPP, true, nil }
		run.store.getPlatformPostOwner = ownerReadOf(accountID, postID, "x")
		run.store.getPostByID = func(_ context.Context, _, _ uuid.UUID) (store.Post, error) {
			return store.Post{ID: postID, AccountID: accountID}, nil
		}
		run.store.listPlatformConnectionsByAccount = func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
			return []store.PlatformConnection{defaultConn}, nil
		}
		run.store.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{claimedPP}, nil
		}
		run.store.transitionPlatformPost = func(_ context.Context, params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
			run.callLog = append(run.callLog, "claim")
			return run.claimResult()
		}
		run.adapter.finalizeFn = func(_ context.Context, _ adapters.PostSpec, handle json.RawMessage, _ store.PlatformConnection) (adapters.PlatformPostResult, error) {
			run.callLog = append(run.callLog, "finalize")
			run.finalizeHandle = handle
			return adapters.PlatformPostResult{PlatformPostID: "tweet-123", URL: "https://x.com/status/123"}, nil
		}
		run.envelope = envelopeOf(t, "platform.publish.ready", accountID, asyncEvent{PlatformPostID: ppID, PostID: postID, AccountID: accountID})
		return run
	}

	tests := []struct {
		name     string
		setup    func(run *finalizeRun)
		wantErr  error
		errText  string
		assertFn func(t *testing.T, run *finalizeRun)
	}{
		{
			name:  "happy path: Finalize succeeds, platform post marked published",
			setup: func(run *finalizeRun) {},
			assertFn: func(t *testing.T, run *finalizeRun) {
				require.Len(t, run.store.transitionCalls, 1)
				claim := run.store.transitionCalls[0]
				assert.Equal(t, ppID, claim.ID)
				assert.Equal(t, store.PlatformPostStatusMediaReady, claim.From)
				assert.Equal(t, store.PlatformPostStatusPublishing, claim.To)
				assert.JSONEq(t, string(claimedHandle), string(run.finalizeHandle), "Finalize gets the handle of the claimed row")
				require.Len(t, run.store.updatePlatformPostStatusCalls, 1, "no separate write of publishing")
				call := run.store.updatePlatformPostStatusCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublished, call.Status)
				pidStr := "tweet-123"
				assert.Equal(t, &pidStr, call.PlatformID)
				assert.NotNil(t, call.PublishedAt)
			},
		},
		{
			name: "lost claim makes no platform call",
			setup: func(run *finalizeRun) {
				run.claimResult = func() (store.PlatformPost, bool, error) { return store.PlatformPost{}, false, nil }
			},
			assertFn: func(t *testing.T, run *finalizeRun) {
				require.Len(t, run.store.transitionCalls, 1, "the worker tried to claim the row")
				assert.Equal(t, store.PlatformPostStatusMediaReady, run.store.transitionCalls[0].From)
				assert.Equal(t, store.PlatformPostStatusPublishing, run.store.transitionCalls[0].To)
				assert.Equal(t, 0, run.tokenRefreshes, "no token refresh")
				assert.Equal(t, 0, run.adapter.finalizeCalls, "no Finalize call")
				assert.Empty(t, run.store.updatePlatformPostStatusCalls, "no status write")
				assert.Empty(t, run.store.failPlatformPostCalls, "no failed write")
				assert.Empty(t, run.store.updatePostStatusCalls, "no parent update")
			},
		},
		{
			name: "claim error makes no platform call",
			setup: func(run *finalizeRun) {
				run.claimResult = func() (store.PlatformPost, bool, error) {
					return store.PlatformPost{}, false, errFinalizeClaimQuery
				}
			},
			wantErr: errFinalizeClaimQuery,
			errText: "claim platform post",
			assertFn: func(t *testing.T, run *finalizeRun) {
				assert.Equal(t, 0, run.tokenRefreshes)
				assert.Equal(t, 0, run.adapter.finalizeCalls)
				assert.Empty(t, run.store.updatePlatformPostStatusCalls)
				assert.Empty(t, run.store.failPlatformPostCalls)
			},
		},
		{
			name: "claims before finalize and counts one attempt",
			setup: func(run *finalizeRun) {
				run.claimResult = withAttempt(1)
			},
			assertFn: func(t *testing.T, run *finalizeRun) {
				assert.Equal(t, []string{"claim", "finalize"}, run.callLog)
				require.Len(t, run.store.updatePlatformPostStatusCalls, 1)
				call := run.store.updatePlatformPostStatusCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublished, call.Status)
				require.NotNil(t, call.AttemptCount)
				assert.Equal(t, 2, *call.AttemptCount)
			},
		},
		{
			name: "parent post load error fails the claimed row",
			setup: func(run *finalizeRun) {
				run.claimResult = withAttempt(1)
				run.store.getPostByID = func(_ context.Context, _, _ uuid.UUID) (store.Post, error) {
					return store.Post{}, errors.New("post load failed")
				}
			},
			assertFn: func(t *testing.T, run *finalizeRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
				assert.Equal(t, 1, call.AttemptCount)
				assert.Contains(t, call.ErrorMessage, "load parent post")
				assert.Equal(t, 0, run.adapter.finalizeCalls)
			},
		},
		{
			name: "failed write names the held attempt",
			setup: func(run *finalizeRun) {
				run.claimResult = withAttempt(1)
				run.adapter.finalizeFn = func(context.Context, adapters.PostSpec, json.RawMessage, store.PlatformConnection) (adapters.PlatformPostResult, error) {
					return adapters.PlatformPostResult{}, errors.New("api error")
				}
			},
			assertFn: func(t *testing.T, run *finalizeRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, ppID, call.ID)
				assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
				assert.Equal(t, 1, call.AttemptCount)
				assert.Contains(t, call.ErrorMessage, "Finalize")
				require.NotNil(t, call.NextRetryAt, "attempt 2 < maxAttempts 3 should schedule retry")
				assert.WithinDuration(t, computeNextRetryAt(2), *call.NextRetryAt, 10*time.Second)
				assert.Empty(t, run.store.updatePlatformPostStatusCalls)
			},
		},
		{
			name: "Finalize failure at max attempts does NOT schedule next retry",
			setup: func(run *finalizeRun) {
				run.claimResult = withAttempt(2)
				run.adapter.finalizeFn = func(context.Context, adapters.PostSpec, json.RawMessage, store.PlatformConnection) (adapters.PlatformPostResult, error) {
					return adapters.PlatformPostResult{}, errors.New("still broken")
				}
			},
			assertFn: func(t *testing.T, run *finalizeRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, 2, call.AttemptCount)
				assert.Nil(t, call.NextRetryAt, "at max attempts, no retry should be scheduled")
			},
		},
		{
			name: "failed write that does not apply leaves the parent",
			setup: func(run *finalizeRun) {
				run.adapter.finalizeFn = func(context.Context, adapters.PostSpec, json.RawMessage, store.PlatformConnection) (adapters.PlatformPostResult, error) {
					return adapters.PlatformPostResult{}, errors.New("api error")
				}
				run.store.failPlatformPost = func(context.Context, store.FailPlatformPostParams) (bool, error) { return false, nil }
			},
			assertFn: func(t *testing.T, run *finalizeRun) {
				assert.Len(t, run.store.failPlatformPostCalls, 1)
				assert.Empty(t, run.store.updatePostStatusCalls)
			},
		},
		{
			name: "connection not found marks failed",
			setup: func(run *finalizeRun) {
				run.store.listPlatformConnectionsByAccount = func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
					return []store.PlatformConnection{}, nil
				}
			},
			assertFn: func(t *testing.T, run *finalizeRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
				assert.Contains(t, call.ErrorMessage, "connection")
			},
		},
		{
			name: "non-async adapter marks failed",
			setup: func(run *finalizeRun) {
				run.useSyncAdapter = true
			},
			assertFn: func(t *testing.T, run *finalizeRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
				assert.Contains(t, call.ErrorMessage, "not async-capable")
			},
		},
		{
			name: "token refresh failure fails the claimed row",
			setup: func(run *finalizeRun) {
				run.claimResult = withAttempt(1)
				run.refreshErr = errors.New("refresh denied")
			},
			assertFn: func(t *testing.T, run *finalizeRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
				assert.Equal(t, 1, call.AttemptCount)
				assert.Contains(t, call.ErrorMessage, "refresh denied")
				assert.Equal(t, 0, run.adapter.finalizeCalls, "no Finalize call")
			},
		},
		{
			name: "missing adapter fails the claimed row",
			setup: func(run *finalizeRun) {
				run.claimResult = withAttempt(1)
				run.noAdapter = true
			},
			assertFn: func(t *testing.T, run *finalizeRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
				assert.Equal(t, 1, call.AttemptCount)
				assert.Contains(t, call.ErrorMessage, "no adapter for platform x")
				assert.Equal(t, 0, run.adapter.finalizeCalls, "no Finalize call")
			},
		},
		{
			name: "thread_segments that is not valid JSON fails the claimed row",
			setup: func(run *finalizeRun) {
				run.claimResult = func() (store.PlatformPost, bool, error) {
					row := claimedPP
					row.AttemptCount = 1
					badSegments := json.RawMessage(`not json`)
					row.ThreadSegments = &badSegments
					return row, true, nil
				}
			},
			assertFn: func(t *testing.T, run *finalizeRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
				assert.Equal(t, 1, call.AttemptCount)
				assert.Contains(t, call.ErrorMessage, "thread_segments")
				assert.Equal(t, 0, run.adapter.finalizeCalls, "no Finalize call")
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			run := newFinalizeRun(t)
			tc.setup(run)

			var adapter adapters.PlatformAdapter = run.adapter
			if run.useSyncAdapter {
				adapter = &mockAdapter{} // does not implement AsyncPlatformAdapter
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
			w := NewFinalizerWorker(run.store, registry, refresher, logger)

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

var errFinalizeClaimQuery = errors.New("finalize claim query failed")

// newFinalizerForEnvelope builds a FinalizerWorker whose store claims with claim.
func newFinalizerForEnvelope(t *testing.T, claim func() (store.PlatformPost, bool, error)) (*FinalizerWorker, *mockAsyncStore, *mockAsyncAdapter, kafka.EventMessage) {
	t.Helper()

	accountID := uuid.New()
	postID := uuid.New()
	ppID := uuid.New()
	asyncStore := &mockAsyncStore{}
	asyncStore.getPlatformPostOwner = ownerReadOf(accountID, postID, "x")
	adapter := &mockAsyncAdapter{}
	asyncStore.transitionPlatformPost = func(context.Context, store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
		return claim()
	}
	registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": adapter})
	worker := NewFinalizerWorker(asyncStore, registry, &mockTokenRefresher{}, observability.NewLogger())
	envelope := envelopeOf(t, "platform.publish.ready", accountID, asyncEvent{PlatformPostID: ppID, PostID: postID, AccountID: accountID})
	return worker, asyncStore, adapter, envelope
}

func TestFinalizerWorker_Process_Malformed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		data map[string]any
	}{
		{name: "empty data returns ErrMalformed", data: nil},
		{name: "wrong data type returns ErrMalformed", data: map[string]any{"platform_post_id": 1, "post_id": false, "account_id": 2}},
		{name: "nil platform_post_id returns ErrMalformed", data: map[string]any{
			"platform_post_id": uuid.Nil.String(), "post_id": uuid.NewString(), "account_id": uuid.NewString(),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			worker, asyncStore, adapter, _ := newFinalizerForEnvelope(t, func() (store.PlatformPost, bool, error) {
				return store.PlatformPost{}, false, nil
			})
			envelope := kafka.EventMessage{ID: uuid.NewString(), Type: "platform.publish.ready", Data: tt.data}

			err := worker.Process(tracedContext(t), envelope)

			require.ErrorIs(t, err, consume.ErrMalformed)
			assert.Empty(t, asyncStore.transitionCalls, "no claim")
			assert.Equal(t, 0, adapter.finalizeCalls)
		})
	}
}

func TestFinalizerWorker_Process_AlreadyClaimed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "a claim that returns false is a nil error with no platform call"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			worker, asyncStore, adapter, envelope := newFinalizerForEnvelope(t, func() (store.PlatformPost, bool, error) {
				return store.PlatformPost{}, false, nil
			})

			require.NoError(t, worker.Process(tracedContext(t), envelope))

			assert.Len(t, asyncStore.transitionCalls, 1)
			assert.Equal(t, 0, adapter.finalizeCalls)
			assert.Empty(t, asyncStore.updatePlatformPostStatusCalls)
			assert.Empty(t, asyncStore.failPlatformPostCalls)
		})
	}
}

func TestFinalizerWorker_Process_ClaimError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "a claim error is returned wrapped so the consumer retries"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			worker, asyncStore, adapter, envelope := newFinalizerForEnvelope(t, func() (store.PlatformPost, bool, error) {
				return store.PlatformPost{}, false, errFinalizeClaimQuery
			})

			err := worker.Process(tracedContext(t), envelope)

			require.ErrorIs(t, err, errFinalizeClaimQuery)
			assert.False(t, errors.Is(err, consume.ErrAlreadyDone))
			assert.Equal(t, 0, adapter.finalizeCalls)
			assert.Empty(t, asyncStore.failPlatformPostCalls)
		})
	}
}
