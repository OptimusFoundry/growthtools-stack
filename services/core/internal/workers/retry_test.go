package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/platform/adapters"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

// claimListedRows returns a claim function that wins each listed row and returns it in publishing.
func claimListedRows(rows ...store.RetryablePlatformPost) func(context.Context, uuid.UUID, time.Time) (store.PlatformPost, bool, error) {
	return func(_ context.Context, id uuid.UUID, _ time.Time) (store.PlatformPost, bool, error) {
		for _, row := range rows {
			if row.ID == id {
				claimed := row.PlatformPost
				claimed.Status = store.PlatformPostStatusPublishing
				return claimed, true, nil
			}
		}
		return store.PlatformPost{}, false, nil
	}
}

func TestRetryWorker_ProcessRetries(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()

	accountID := uuid.New()
	postID := uuid.New()
	ppIDX := uuid.New()

	// retryRun holds one retry worker with counting doubles.
	type retryRun struct {
		store          *mockRetryStore
		adapter        *mockAdapter
		worker         *RetryWorker
		tokenRefreshes int
		callLog        []string
		publishedTexts []string
		claimResult    func(id uuid.UUID) (store.PlatformPost, bool, error)
	}
	newRetryRun := func(listed ...store.RetryablePlatformPost) *retryRun {
		run := &retryRun{store: &mockRetryStore{}, adapter: &mockAdapter{}}
		run.claimResult = func(id uuid.UUID) (store.PlatformPost, bool, error) {
			return claimListedRows(listed...)(context.Background(), id, time.Now())
		}
		run.store.getRetryablePlatformPosts = func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
			return listed, nil
		}
		run.store.claimPlatformPostForRetry = func(_ context.Context, id uuid.UUID, _ time.Time) (store.PlatformPost, bool, error) {
			run.callLog = append(run.callLog, "claim:"+id.String())
			return run.claimResult(id)
		}
		run.store.getPostByID = func(_ context.Context, aID, pID uuid.UUID) (store.Post, error) {
			return store.Post{ID: pID, AccountID: aID, Content: "listed post content"}, nil
		}
		run.store.listPlatformConnectionsByAccount = func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
			return []store.PlatformConnection{{Platform: "x", AccessToken: "tok"}, {Platform: "linkedin", AccessToken: "tok"}}, nil
		}
		run.store.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{{ID: ppIDX, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPublished, AttemptCount: 2, MaxAttempts: 3}}, nil
		}
		run.adapter.publishFn = func(_ context.Context, content string, _ []string, _ store.PlatformConnection) (adapters.PlatformPostResult, error) {
			run.callLog = append(run.callLog, "publish")
			run.publishedTexts = append(run.publishedTexts, content)
			return adapters.PlatformPostResult{PlatformPostID: "remote-id"}, nil
		}
		registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": run.adapter, "linkedin": run.adapter})
		refresher := &mockTokenRefresher{ensureFreshFn: func(_ context.Context, conn store.PlatformConnection) (store.PlatformConnection, error) {
			run.tokenRefreshes++
			return conn, nil
		}}
		run.worker = &RetryWorker{store: run.store, registry: registry, tokenRefresher: refresher, logger: logger}
		return run
	}
	listedRow := func(id uuid.UUID, platform string, attempt int) store.RetryablePlatformPost {
		return store.RetryablePlatformPost{
			PlatformPost: store.PlatformPost{ID: id, PostID: postID, Platform: platform, Status: store.PlatformPostStatusFailed, AttemptCount: attempt, MaxAttempts: 3},
			AccountID:    accountID,
		}
	}

	claimTests := []struct {
		name     string
		listed   []store.RetryablePlatformPost
		setup    func(run *retryRun)
		assertFn func(t *testing.T, run *retryRun)
	}{
		{
			name:   "lost claim makes no platform call",
			listed: []store.RetryablePlatformPost{listedRow(ppIDX, "x", 1)},
			setup: func(run *retryRun) {
				run.claimResult = func(uuid.UUID) (store.PlatformPost, bool, error) { return store.PlatformPost{}, false, nil }
			},
			assertFn: func(t *testing.T, run *retryRun) {
				assert.Equal(t, 0, run.tokenRefreshes, "no token refresh")
				assert.Equal(t, 0, run.adapter.publishCallCount, "no Publish call")
				assert.Empty(t, run.store.updatePlatformPostStatusCalls, "no published write")
				assert.Empty(t, run.store.failPlatformPostCalls, "no failed write")
				assert.Empty(t, run.store.updatePostStatusCalls, "no parent update")
			},
		},
		{
			name:   "claim error leaves the row for the next tick",
			listed: []store.RetryablePlatformPost{listedRow(ppIDX, "x", 1)},
			setup: func(run *retryRun) {
				run.claimResult = func(uuid.UUID) (store.PlatformPost, bool, error) {
					return store.PlatformPost{}, false, errors.New("claim query failed")
				}
			},
			assertFn: func(t *testing.T, run *retryRun) {
				assert.Equal(t, 0, run.adapter.publishCallCount, "no Publish call")
				assert.Empty(t, run.store.updatePlatformPostStatusCalls, "no published write")
				assert.Empty(t, run.store.failPlatformPostCalls, "no failed write")
			},
		},
		{
			name:   "uses the claimed row",
			listed: []store.RetryablePlatformPost{listedRow(ppIDX, "x", 0)},
			setup: func(run *retryRun) {
				claimedContent := "content of the claimed row"
				run.claimResult = func(id uuid.UUID) (store.PlatformPost, bool, error) {
					return store.PlatformPost{ID: id, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPublishing, Content: &claimedContent, AttemptCount: 1, MaxAttempts: 3}, true, nil
				}
			},
			assertFn: func(t *testing.T, run *retryRun) {
				assert.Equal(t, []string{"content of the claimed row"}, run.publishedTexts)
				require.Len(t, run.store.updatePlatformPostStatusCalls, 1)
				call := run.store.updatePlatformPostStatusCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublished, call.Status)
				require.NotNil(t, call.AttemptCount)
				assert.Equal(t, 2, *call.AttemptCount)
			},
		},
		{
			name:   "failed write names the held attempt",
			listed: []store.RetryablePlatformPost{listedRow(ppIDX, "x", 0)},
			setup: func(run *retryRun) {
				run.claimResult = func(id uuid.UUID) (store.PlatformPost, bool, error) {
					return store.PlatformPost{ID: id, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPublishing, AttemptCount: 1, MaxAttempts: 3}, true, nil
				}
				run.adapter.publishFn = func(context.Context, string, []string, store.PlatformConnection) (adapters.PlatformPostResult, error) {
					return adapters.PlatformPostResult{}, errors.New("platform said no")
				}
			},
			assertFn: func(t *testing.T, run *retryRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, ppIDX, call.ID)
				assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
				assert.Equal(t, 1, call.AttemptCount)
				assert.Equal(t, "platform said no", call.ErrorMessage)
				assert.NotNil(t, call.NextRetryAt)
				assert.Nil(t, call.UpdatedBefore)
			},
		},
		{
			name:   "claims each row before its own publish",
			listed: []store.RetryablePlatformPost{listedRow(ppIDX, "x", 1), listedRow(uuid.MustParse("00000000-0000-0000-0000-000000000002"), "linkedin", 1)},
			assertFn: func(t *testing.T, run *retryRun) {
				assert.Equal(t, []string{
					"claim:" + ppIDX.String(), "publish",
					"claim:00000000-0000-0000-0000-000000000002", "publish",
				}, run.callLog)
				assert.Len(t, run.store.updatePostStatusCalls, 1, "one parent update")
			},
		},
		{
			name:   "failed write that does not apply leaves the parent",
			listed: []store.RetryablePlatformPost{listedRow(ppIDX, "x", 1)},
			setup: func(run *retryRun) {
				run.adapter.publishFn = func(context.Context, string, []string, store.PlatformConnection) (adapters.PlatformPostResult, error) {
					return adapters.PlatformPostResult{}, errors.New("platform said no")
				}
				run.store.failPlatformPost = func(context.Context, store.FailPlatformPostParams) (bool, error) { return false, nil }
			},
			assertFn: func(t *testing.T, run *retryRun) {
				assert.Len(t, run.store.failPlatformPostCalls, 1)
				assert.Empty(t, run.store.updatePostStatusCalls, "no parent update after a failed write that did not apply")
			},
		},
		{
			name:   "failed write that errors leaves the parent",
			listed: []store.RetryablePlatformPost{listedRow(ppIDX, "x", 1)},
			setup: func(run *retryRun) {
				run.adapter.publishFn = func(context.Context, string, []string, store.PlatformConnection) (adapters.PlatformPostResult, error) {
					return adapters.PlatformPostResult{}, errors.New("platform said no")
				}
				run.store.failPlatformPost = func(context.Context, store.FailPlatformPostParams) (bool, error) {
					return false, errors.New("write failed")
				}
			},
			assertFn: func(t *testing.T, run *retryRun) {
				assert.Len(t, run.store.failPlatformPostCalls, 1)
				assert.Empty(t, run.store.updatePostStatusCalls, "no parent update after a failed write that errored")
			},
		},
		{
			name:   "token refresh failure fails the claimed row",
			listed: []store.RetryablePlatformPost{listedRow(ppIDX, "x", 1)},
			setup: func(run *retryRun) {
				run.worker.tokenRefresher = &mockTokenRefresher{ensureFreshFn: func(context.Context, store.PlatformConnection) (store.PlatformConnection, error) {
					return store.PlatformConnection{}, errors.New("refresh denied")
				}}
			},
			assertFn: func(t *testing.T, run *retryRun) {
				assert.Equal(t, 0, run.adapter.publishCallCount, "no Publish call")
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
				assert.Equal(t, 1, call.AttemptCount)
				assert.Contains(t, call.ErrorMessage, "token refresh failed")
				assert.NotNil(t, call.NextRetryAt)
				assert.Len(t, run.store.updatePostStatusCalls, 1, "one parent update")
			},
		},
		{
			name:   "adapter not found fails the claimed row",
			listed: []store.RetryablePlatformPost{listedRow(ppIDX, "x", 1)},
			setup: func(run *retryRun) {
				run.worker.registry = adapters.NewAdapterRegistry(nil)
			},
			assertFn: func(t *testing.T, run *retryRun) {
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
				assert.Equal(t, 1, call.AttemptCount)
				assert.Contains(t, call.ErrorMessage, "adapter not found")
				assert.Nil(t, call.NextRetryAt)
			},
		},
		{
			name:   "thread publish error fails the claimed row",
			listed: []store.RetryablePlatformPost{listedRow(ppIDX, "x", 1)},
			setup: func(run *retryRun) {
				run.claimResult = func(id uuid.UUID) (store.PlatformPost, bool, error) {
					segments := json.RawMessage(`[{"content":"first"},{"content":"second"}]`)
					return store.PlatformPost{ID: id, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPublishing, ThreadSegments: &segments, AttemptCount: 1, MaxAttempts: 3}, true, nil
				}
				run.adapter.publishFn = func(context.Context, string, []string, store.PlatformConnection) (adapters.PlatformPostResult, error) {
					return adapters.PlatformPostResult{}, errors.New("thread rejected")
				}
			},
			assertFn: func(t *testing.T, run *retryRun) {
				assert.Equal(t, 1, run.adapter.publishCallCount)
				require.Len(t, run.store.failPlatformPostCalls, 1)
				call := run.store.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
				assert.Equal(t, 1, call.AttemptCount)
				assert.Equal(t, "thread rejected", call.ErrorMessage)
				assert.Empty(t, run.store.updatePlatformPostStatusCalls)
			},
		},
		{
			name:   "thread publish success writes published with the next attempt",
			listed: []store.RetryablePlatformPost{listedRow(ppIDX, "x", 1)},
			setup: func(run *retryRun) {
				run.claimResult = func(id uuid.UUID) (store.PlatformPost, bool, error) {
					segments := json.RawMessage(`[{"content":"first"},{"content":"second"}]`)
					return store.PlatformPost{ID: id, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPublishing, ThreadSegments: &segments, AttemptCount: 1, MaxAttempts: 3}, true, nil
				}
			},
			assertFn: func(t *testing.T, run *retryRun) {
				assert.Equal(t, []string{"first"}, run.publishedTexts)
				assert.Empty(t, run.store.failPlatformPostCalls)
				require.Len(t, run.store.updatePlatformPostStatusCalls, 1)
				call := run.store.updatePlatformPostStatusCalls[0]
				assert.Equal(t, store.PlatformPostStatusPublished, call.Status)
				require.NotNil(t, call.AttemptCount)
				assert.Equal(t, 2, *call.AttemptCount)
				assert.Len(t, run.store.updatePostStatusCalls, 1, "one parent update")
			},
		},
		{
			name:   "parent post load error claims no row",
			listed: []store.RetryablePlatformPost{listedRow(ppIDX, "x", 1), listedRow(uuid.MustParse("00000000-0000-0000-0000-000000000002"), "linkedin", 1)},
			setup: func(run *retryRun) {
				run.store.getPostByID = func(_ context.Context, _, _ uuid.UUID) (store.Post, error) {
					return store.Post{}, errors.New("post load failed")
				}
			},
			assertFn: func(t *testing.T, run *retryRun) {
				assert.Empty(t, run.callLog, "no row of the post is claimed or published")
				assert.Equal(t, 0, run.adapter.publishCallCount)
			},
		},
	}
	for _, tt := range claimTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := newRetryRun(tt.listed...)
			if tt.setup != nil {
				tt.setup(run)
			}

			err := run.worker.processRetries(context.Background())

			require.NoError(t, err)
			tt.assertFn(t, run)
		})
	}

	t.Run("no retryable posts is no-op", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{
			getRetryablePlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return nil, nil
			},
		}

		w := &RetryWorker{store: ms, logger: logger}
		err := w.processRetries(context.Background())
		require.NoError(t, err)
		assert.Empty(t, ms.claimPlatformPostForRetryCalls, "no claim")
	})

	t.Run("retryable post gets republished successfully", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{
			getRetryablePlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return []store.RetryablePlatformPost{
					{
						PlatformPost: store.PlatformPost{
							ID: ppIDX, PostID: postID, Platform: "x",
							Status: "failed", AttemptCount: 1, MaxAttempts: 3,
						},
						AccountID: accountID,
					},
				}, nil
			},
		}
		ms.getPostByID = func(_ context.Context, aID, pID uuid.UUID) (store.Post, error) {
			return store.Post{ID: pID, AccountID: aID, Content: "hello"}, nil
		}
		ms.listPlatformConnectionsByAccount = func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
			return []store.PlatformConnection{{Platform: "x", AccessToken: "tok"}}, nil
		}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: ppIDX, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPublished, AttemptCount: 2, MaxAttempts: 3},
			}, nil
		}

		xAdapter := &mockAdapter{}
		registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": xAdapter})

		w := &RetryWorker{store: ms, registry: registry, logger: logger}
		err := w.processRetries(context.Background())
		require.NoError(t, err)

		assert.Equal(t, 1, xAdapter.publishCallCount)

		// Check the platform post was marked published
		var publishCall *updatePlatformPostStatusCall
		for _, c := range ms.updatePlatformPostStatusCalls {
			if c.Status == store.PlatformPostStatusPublished {
				publishCall = &c
				break
			}
		}
		require.NotNil(t, publishCall)
		assert.Equal(t, ppIDX, publishCall.ID)
		assert.Equal(t, 2, *publishCall.AttemptCount)
		assert.Equal(t, []uuid.UUID{ppIDX}, ms.claimPlatformPostForRetryCalls)
	})

	t.Run("retryable post fails again and schedules next retry", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{
			getRetryablePlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return []store.RetryablePlatformPost{
					{
						PlatformPost: store.PlatformPost{
							ID: ppIDX, PostID: postID, Platform: "x",
							Status: "failed", AttemptCount: 1, MaxAttempts: 3,
						},
						AccountID: accountID,
					},
				}, nil
			},
		}
		ms.getPostByID = func(_ context.Context, aID, pID uuid.UUID) (store.Post, error) {
			return store.Post{ID: pID, AccountID: aID, Content: "hello"}, nil
		}
		ms.listPlatformConnectionsByAccount = func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
			return []store.PlatformConnection{{Platform: "x", AccessToken: "tok"}}, nil
		}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: ppIDX, PostID: postID, Platform: "x", Status: store.PlatformPostStatusFailed, AttemptCount: 2, MaxAttempts: 3,
					NextRetryAt: func() *time.Time { t := time.Now().Add(5 * time.Minute); return &t }()},
			}, nil
		}

		failAdapter := &mockAdapter{
			publishFn: func(_ context.Context, _ string, _ []string, _ store.PlatformConnection) (adapters.PlatformPostResult, error) {
				return adapters.PlatformPostResult{}, errors.New("still failing")
			},
		}
		registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": failAdapter})

		w := &RetryWorker{store: ms, registry: registry, logger: logger}
		err := w.processRetries(context.Background())
		require.NoError(t, err)

		// Should have scheduled next retry
		require.Len(t, ms.failPlatformPostCalls, 1)
		failCall := ms.failPlatformPostCalls[0]
		assert.Equal(t, store.PlatformPostStatusPublishing, failCall.From)
		assert.Equal(t, 1, failCall.AttemptCount)
		assert.Equal(t, "still failing", failCall.ErrorMessage)
		assert.NotNil(t, failCall.NextRetryAt, "should schedule another retry since attempt 2 < max 3")
		assert.Equal(t, []uuid.UUID{ppIDX}, ms.claimPlatformPostForRetryCalls)
	})

	t.Run("retryable post at max attempts becomes permanent failure", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{
			getRetryablePlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return []store.RetryablePlatformPost{
					{
						PlatformPost: store.PlatformPost{
							ID: ppIDX, PostID: postID, Platform: "x",
							Status: "failed", AttemptCount: 2, MaxAttempts: 3,
						},
						AccountID: accountID,
					},
				}, nil
			},
		}
		ms.getPostByID = func(_ context.Context, aID, pID uuid.UUID) (store.Post, error) {
			return store.Post{ID: pID, AccountID: aID, Content: "hello"}, nil
		}
		ms.listPlatformConnectionsByAccount = func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
			return []store.PlatformConnection{{Platform: "x", AccessToken: "tok"}}, nil
		}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: ppIDX, PostID: postID, Platform: "x", Status: store.PlatformPostStatusFailed, AttemptCount: 3, MaxAttempts: 3},
			}, nil
		}

		failAdapter := &mockAdapter{
			publishFn: func(_ context.Context, _ string, _ []string, _ store.PlatformConnection) (adapters.PlatformPostResult, error) {
				return adapters.PlatformPostResult{}, errors.New("permanent failure")
			},
		}
		registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": failAdapter})

		w := &RetryWorker{store: ms, registry: registry, logger: logger}
		err := w.processRetries(context.Background())
		require.NoError(t, err)

		require.Len(t, ms.failPlatformPostCalls, 1)
		failCall := ms.failPlatformPostCalls[0]
		assert.Equal(t, store.PlatformPostStatusPublishing, failCall.From)
		assert.Equal(t, 2, failCall.AttemptCount)
		assert.Equal(t, "permanent failure", failCall.ErrorMessage)
		assert.Nil(t, failCall.NextRetryAt, "should NOT schedule retry at max attempts")
		assert.Equal(t, []uuid.UUID{ppIDX}, ms.claimPlatformPostForRetryCalls)

		// Post status should be failed
		require.Len(t, ms.updatePostStatusCalls, 1)
		assert.Equal(t, store.PostStatusFailed, ms.updatePostStatusCalls[0].Status)
	})

	t.Run("get retryable posts error propagates", func(t *testing.T) {
		t.Parallel()

		errDBDown := errors.New("db down")
		ms := &mockRetryStore{
			getRetryablePlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return nil, errDBDown
			},
		}

		w := &RetryWorker{store: ms, logger: logger}
		err := w.processRetries(context.Background())
		require.ErrorIs(t, err, errDBDown)
		assert.Contains(t, err.Error(), "failed to get retryable posts")
		assert.Empty(t, ms.claimPlatformPostForRetryCalls, "no claim")
	})

	t.Run("get post error skips post group without stopping", func(t *testing.T) {
		t.Parallel()

		ppID1 := uuid.New()
		ppID2 := uuid.New()
		postID2 := uuid.New()
		accountID2 := uuid.New()

		ms := &mockRetryStore{
			getRetryablePlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return []store.RetryablePlatformPost{
					{PlatformPost: store.PlatformPost{ID: ppID1, PostID: postID, Platform: "x", Status: "failed", AttemptCount: 1, MaxAttempts: 3}, AccountID: accountID},
					{PlatformPost: store.PlatformPost{ID: ppID2, PostID: postID2, Platform: "x", Status: "failed", AttemptCount: 1, MaxAttempts: 3}, AccountID: accountID2},
				}, nil
			},
		}
		ms.getPostByID = func(_ context.Context, aID, pID uuid.UUID) (store.Post, error) {
			if aID == accountID {
				return store.Post{}, errors.New("db error for this post")
			}
			return store.Post{ID: pID, AccountID: aID, Content: "hello"}, nil
		}
		ms.listPlatformConnectionsByAccount = func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
			return []store.PlatformConnection{{Platform: "x", AccessToken: "tok"}}, nil
		}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: ppID2, PostID: postID2, Platform: "x", Status: store.PlatformPostStatusPublished, AttemptCount: 2, MaxAttempts: 3},
			}, nil
		}

		xAdapter := &mockAdapter{}
		registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": xAdapter})

		w := &RetryWorker{store: ms, registry: registry, logger: logger}
		err := w.processRetries(context.Background())
		require.NoError(t, err)

		// Second post should still have been processed
		assert.Equal(t, 1, xAdapter.publishCallCount)
		assert.Equal(t, []uuid.UUID{ppID2}, ms.claimPlatformPostForRetryCalls, "only the row of the group that loads is claimed")
	})

	t.Run("no connection for platform fails retry", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{
			getRetryablePlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return []store.RetryablePlatformPost{
					{
						PlatformPost: store.PlatformPost{ID: ppIDX, PostID: postID, Platform: "x", Status: "failed", AttemptCount: 0, MaxAttempts: 3},
						AccountID:    accountID,
					},
				}, nil
			},
		}
		ms.getPostByID = func(_ context.Context, aID, pID uuid.UUID) (store.Post, error) {
			return store.Post{ID: pID, AccountID: aID, Content: "hello"}, nil
		}
		ms.listPlatformConnectionsByAccount = func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
			return []store.PlatformConnection{}, nil // no connections
		}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: ppIDX, PostID: postID, Platform: "x", Status: store.PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3,
					NextRetryAt: func() *time.Time { t := time.Now().Add(1 * time.Minute); return &t }()},
			}, nil
		}

		registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{})
		w := &RetryWorker{store: ms, registry: registry, logger: logger}

		err := w.processRetries(context.Background())
		require.NoError(t, err)

		require.Len(t, ms.failPlatformPostCalls, 1)
		assert.Equal(t, store.PlatformPostStatusPublishing, ms.failPlatformPostCalls[0].From)
		assert.Equal(t, 0, ms.failPlatformPostCalls[0].AttemptCount)
		assert.Contains(t, ms.failPlatformPostCalls[0].ErrorMessage, "no platform connection")
		assert.Equal(t, []uuid.UUID{ppIDX}, ms.claimPlatformPostForRetryCalls)
	})

	t.Run("multiple platform posts for same post grouped correctly", func(t *testing.T) {
		t.Parallel()

		ppID1 := uuid.New()
		ppID2 := uuid.New()

		ms := &mockRetryStore{
			getRetryablePlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return []store.RetryablePlatformPost{
					{PlatformPost: store.PlatformPost{ID: ppID1, PostID: postID, Platform: "x", Status: "failed", AttemptCount: 1, MaxAttempts: 3}, AccountID: accountID},
					{PlatformPost: store.PlatformPost{ID: ppID2, PostID: postID, Platform: "linkedin", Status: "failed", AttemptCount: 1, MaxAttempts: 3}, AccountID: accountID},
				}, nil
			},
		}
		ms.getPostByID = func(_ context.Context, aID, pID uuid.UUID) (store.Post, error) {
			return store.Post{ID: pID, AccountID: aID, Content: "hello"}, nil
		}
		ms.listPlatformConnectionsByAccount = func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
			return []store.PlatformConnection{
				{Platform: "x", AccessToken: "tok"},
				{Platform: "linkedin", AccessToken: "tok"},
			}, nil
		}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: ppID1, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPublished, AttemptCount: 2, MaxAttempts: 3},
				{ID: ppID2, PostID: postID, Platform: "linkedin", Status: store.PlatformPostStatusPublished, AttemptCount: 2, MaxAttempts: 3},
			}, nil
		}

		xAdapter := &mockAdapter{}
		liAdapter := &mockAdapter{}
		registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{
			"x":        xAdapter,
			"linkedin": liAdapter,
		})

		w := &RetryWorker{store: ms, registry: registry, logger: logger}
		err := w.processRetries(context.Background())
		require.NoError(t, err)

		assert.Equal(t, 1, xAdapter.publishCallCount)
		assert.Equal(t, 1, liAdapter.publishCallCount)
		assert.ElementsMatch(t, []uuid.UUID{ppID1, ppID2}, ms.claimPlatformPostForRetryCalls, "each row of the group is claimed")

		// Post should be resolved to published
		require.Len(t, ms.updatePostStatusCalls, 1)
		assert.Equal(t, store.PostStatusPublished, ms.updatePostStatusCalls[0].Status)
	})
}

func TestRetryWorker_RecoverStuckPublishing(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()

	accountID := uuid.New()
	postID := uuid.New()
	ppIDX := uuid.New()

	t.Run("no stuck posts is no-op", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{
			getStuckPublishingPlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return nil, nil
			},
		}

		w := &RetryWorker{store: ms, logger: logger, stuckThreshold: 5 * time.Minute}
		err := w.recoverStuckPublishing(context.Background())
		require.NoError(t, err)
	})

	t.Run("stuck post reset to failed with retry scheduled", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{
			getStuckPublishingPlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return []store.RetryablePlatformPost{
					{
						PlatformPost: store.PlatformPost{
							ID: ppIDX, PostID: postID, Platform: "x",
							Status: "publishing", AttemptCount: 0, MaxAttempts: 3,
						},
						AccountID: accountID,
					},
				}, nil
			},
		}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: ppIDX, PostID: postID, Platform: "x", Status: store.PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3,
					NextRetryAt: func() *time.Time { t := time.Now().Add(1 * time.Minute); return &t }()},
			}, nil
		}

		w := &RetryWorker{store: ms, logger: logger, stuckThreshold: 5 * time.Minute}
		err := w.recoverStuckPublishing(context.Background())
		require.NoError(t, err)

		require.Len(t, ms.failPlatformPostCalls, 1)
		call := ms.failPlatformPostCalls[0]
		assert.Equal(t, ppIDX, call.ID)
		assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
		assert.Equal(t, 0, call.AttemptCount)
		assert.NotNil(t, call.NextRetryAt, "should schedule retry since attempt 1 < max 3")
		assert.Equal(t, "stuck in publishing state, reset for retry", call.ErrorMessage)
		require.NotNil(t, call.UpdatedBefore, "the write holds the age condition of the list query")
	})

	t.Run("stuck post at max attempts becomes permanent failure", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{
			getStuckPublishingPlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return []store.RetryablePlatformPost{
					{
						PlatformPost: store.PlatformPost{
							ID: ppIDX, PostID: postID, Platform: "x",
							Status: "publishing", AttemptCount: 2, MaxAttempts: 3,
						},
						AccountID: accountID,
					},
				}, nil
			},
		}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: ppIDX, PostID: postID, Platform: "x", Status: store.PlatformPostStatusFailed, AttemptCount: 3, MaxAttempts: 3},
			}, nil
		}

		w := &RetryWorker{store: ms, logger: logger, stuckThreshold: 5 * time.Minute}
		err := w.recoverStuckPublishing(context.Background())
		require.NoError(t, err)

		require.Len(t, ms.failPlatformPostCalls, 1)
		call := ms.failPlatformPostCalls[0]
		assert.Equal(t, store.PlatformPostStatusPublishing, call.From)
		assert.Equal(t, 2, call.AttemptCount)
		assert.Nil(t, call.NextRetryAt, "should NOT schedule retry at max attempts")

		// Parent post status should be resolved
		require.Len(t, ms.updatePostStatusCalls, 1)
		assert.Equal(t, store.PostStatusFailed, ms.updatePostStatusCalls[0].Status)
	})

	t.Run("get stuck posts error propagates", func(t *testing.T) {
		t.Parallel()

		errDBDown := errors.New("db down")
		ms := &mockRetryStore{
			getStuckPublishingPlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return nil, errDBDown
			},
		}

		w := &RetryWorker{store: ms, logger: logger, stuckThreshold: 5 * time.Minute}
		err := w.recoverStuckPublishing(context.Background())
		require.ErrorIs(t, err, errDBDown)
		assert.Contains(t, err.Error(), "failed to get stuck publishing posts")
	})

	t.Run("multiple stuck posts from same parent post deduplicated for status resolution", func(t *testing.T) {
		t.Parallel()

		ppID1 := uuid.New()
		ppID2 := uuid.New()

		ms := &mockRetryStore{
			getStuckPublishingPlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return []store.RetryablePlatformPost{
					{PlatformPost: store.PlatformPost{ID: ppID1, PostID: postID, Platform: "x", Status: "publishing", AttemptCount: 0, MaxAttempts: 3}, AccountID: accountID},
					{PlatformPost: store.PlatformPost{ID: ppID2, PostID: postID, Platform: "linkedin", Status: "publishing", AttemptCount: 0, MaxAttempts: 3}, AccountID: accountID},
				}, nil
			},
		}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: ppID1, PostID: postID, Platform: "x", Status: store.PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3,
					NextRetryAt: func() *time.Time { t := time.Now().Add(1 * time.Minute); return &t }()},
				{ID: ppID2, PostID: postID, Platform: "linkedin", Status: store.PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3,
					NextRetryAt: func() *time.Time { t := time.Now().Add(1 * time.Minute); return &t }()},
			}, nil
		}

		w := &RetryWorker{store: ms, logger: logger, stuckThreshold: 5 * time.Minute}
		err := w.recoverStuckPublishing(context.Background())
		require.NoError(t, err)

		// Two platform post updates
		assert.Len(t, ms.failPlatformPostCalls, 2)

		// But only one parent post status update (deduplicated)
		require.Len(t, ms.updatePostStatusCalls, 1)
		assert.Equal(t, store.PostStatusPublishing, ms.updatePostStatusCalls[0].Status) // retryable
	})

	t.Run("row that moved on leaves the parent", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{
			getStuckPublishingPlatformPosts: func(_ context.Context, _ time.Time, _ int) ([]store.RetryablePlatformPost, error) {
				return []store.RetryablePlatformPost{
					{PlatformPost: store.PlatformPost{ID: ppIDX, PostID: postID, Platform: "x", Status: "publishing", AttemptCount: 0, MaxAttempts: 3}, AccountID: accountID},
				}, nil
			},
		}
		ms.failPlatformPost = func(context.Context, store.FailPlatformPostParams) (bool, error) { return false, nil }

		w := &RetryWorker{store: ms, logger: logger, stuckThreshold: 5 * time.Minute}
		err := w.recoverStuckPublishing(context.Background())

		require.NoError(t, err)
		assert.Len(t, ms.failPlatformPostCalls, 1)
		assert.Empty(t, ms.updatePostStatusCalls, "a write that did not apply leaves the parent alone")
	})
}

func TestRetryWorker_RecoverStuckUploading(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()

	accountID := uuid.New()
	postID := uuid.New()
	ppIDX := uuid.New()
	errListFailed := errors.New("db down")

	uploadingRow := func(attempt int) store.RetryablePlatformPost {
		return store.RetryablePlatformPost{
			PlatformPost: store.PlatformPost{ID: ppIDX, PostID: postID, Platform: "x", Status: store.PlatformPostStatusUploading, AttemptCount: attempt, MaxAttempts: 3},
			AccountID:    accountID,
		}
	}

	tests := []struct {
		name     string
		listed   []store.RetryablePlatformPost
		listErr  error
		failed   bool
		wantErr  error
		assertFn func(t *testing.T, ms *mockRetryStore)
	}{
		{
			name:   "old row is failed with a retry time",
			listed: []store.RetryablePlatformPost{uploadingRow(0)},
			failed: true,
			assertFn: func(t *testing.T, ms *mockRetryStore) {
				require.Len(t, ms.stuckUploadingCutoffs, 1)
				assert.WithinDuration(t, time.Now().Add(-15*time.Minute), ms.stuckUploadingCutoffs[0], 10*time.Second)
				require.Len(t, ms.failPlatformPostCalls, 1)
				call := ms.failPlatformPostCalls[0]
				assert.Equal(t, ppIDX, call.ID)
				assert.Equal(t, store.PlatformPostStatusUploading, call.From)
				assert.Equal(t, 0, call.AttemptCount)
				assert.Equal(t, "stuck in uploading state, reset for retry", call.ErrorMessage)
				assert.NotNil(t, call.NextRetryAt)
				require.NotNil(t, call.UpdatedBefore)
				assert.True(t, ms.stuckUploadingCutoffs[0].Equal(*call.UpdatedBefore), "the write uses the cutoff of the list query")
				assert.Len(t, ms.updatePostStatusCalls, 1, "the parent is updated after the write applied")
			},
		},
		{
			name:   "last attempt gets no retry time",
			listed: []store.RetryablePlatformPost{uploadingRow(2)},
			failed: true,
			assertFn: func(t *testing.T, ms *mockRetryStore) {
				require.Len(t, ms.failPlatformPostCalls, 1)
				assert.Equal(t, 2, ms.failPlatformPostCalls[0].AttemptCount)
				assert.Nil(t, ms.failPlatformPostCalls[0].NextRetryAt)
			},
		},
		{
			name:   "row that moved on leaves the parent",
			listed: []store.RetryablePlatformPost{uploadingRow(0)},
			failed: false,
			assertFn: func(t *testing.T, ms *mockRetryStore) {
				assert.Len(t, ms.failPlatformPostCalls, 1)
				assert.Empty(t, ms.updatePostStatusCalls)
			},
		},
		{
			name:    "list error is returned",
			listErr: errListFailed,
			wantErr: errListFailed,
			assertFn: func(t *testing.T, ms *mockRetryStore) {
				assert.Empty(t, ms.failPlatformPostCalls)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ms := &mockRetryStore{}
			ms.getStuckUploadingPlatformPosts = func(context.Context, time.Time, int) ([]store.RetryablePlatformPost, error) {
				return tt.listed, tt.listErr
			}
			ms.failPlatformPost = func(context.Context, store.FailPlatformPostParams) (bool, error) { return tt.failed, nil }
			ms.getPlatformPostsByPostID = func(context.Context, uuid.UUID) ([]store.PlatformPost, error) {
				return []store.PlatformPost{{ID: ppIDX, PostID: postID, Status: store.PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3, NextRetryAt: func() *time.Time { at := time.Now().Add(time.Minute); return &at }()}}, nil
			}
			w := &RetryWorker{store: ms, logger: logger, stuckThreshold: 5 * time.Minute, uploadStuckThreshold: 15 * time.Minute}

			err := w.recoverStuckUploading(context.Background())

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			tt.assertFn(t, ms)
		})
	}
}

func TestRetryWorker_ResolvePostStatus(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()

	accountID := uuid.New()
	postID := uuid.New()

	t.Run("all published resolves to published", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: uuid.New(), Status: store.PlatformPostStatusPublished, AttemptCount: 1, MaxAttempts: 3},
				{ID: uuid.New(), Status: store.PlatformPostStatusPublished, AttemptCount: 2, MaxAttempts: 3},
			}, nil
		}

		w := &RetryWorker{store: ms, logger: logger}
		w.resolvePostStatus(context.Background(), accountID, postID)

		require.Len(t, ms.updatePostStatusCalls, 1)
		assert.Equal(t, store.PostStatusPublished, ms.updatePostStatusCalls[0].Status)
		assert.NotNil(t, ms.updatePostStatusCalls[0].PublishedAt)
	})

	t.Run("some published some permanently failed resolves to partially_published", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: uuid.New(), Status: store.PlatformPostStatusPublished, AttemptCount: 1, MaxAttempts: 3},
				{ID: uuid.New(), Status: store.PlatformPostStatusFailed, AttemptCount: 3, MaxAttempts: 3}, // permanent
			}, nil
		}

		w := &RetryWorker{store: ms, logger: logger}
		w.resolvePostStatus(context.Background(), accountID, postID)

		require.Len(t, ms.updatePostStatusCalls, 1)
		assert.Equal(t, store.PostStatusPartiallyPublished, ms.updatePostStatusCalls[0].Status)
		assert.NotNil(t, ms.updatePostStatusCalls[0].PublishedAt)
	})

	t.Run("some retryable resolves to publishing", func(t *testing.T) {
		t.Parallel()

		retryAt := time.Now().Add(5 * time.Minute)
		ms := &mockRetryStore{}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: uuid.New(), Status: store.PlatformPostStatusPublished, AttemptCount: 1, MaxAttempts: 3},
				{ID: uuid.New(), Status: store.PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3, NextRetryAt: &retryAt},
			}, nil
		}

		w := &RetryWorker{store: ms, logger: logger}
		w.resolvePostStatus(context.Background(), accountID, postID)

		require.Len(t, ms.updatePostStatusCalls, 1)
		assert.Equal(t, store.PostStatusPublishing, ms.updatePostStatusCalls[0].Status)
	})

	t.Run("pending platform posts treated as retryable", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return []store.PlatformPost{
				{ID: uuid.New(), Status: store.PlatformPostStatusPending, AttemptCount: 0, MaxAttempts: 3},
			}, nil
		}

		w := &RetryWorker{store: ms, logger: logger}
		w.resolvePostStatus(context.Background(), accountID, postID)

		require.Len(t, ms.updatePostStatusCalls, 1)
		assert.Equal(t, store.PostStatusPublishing, ms.updatePostStatusCalls[0].Status)
	})

	t.Run("get platform posts error does not update status", func(t *testing.T) {
		t.Parallel()

		ms := &mockRetryStore{}
		ms.getPlatformPostsByPostID = func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
			return nil, errors.New("db error")
		}

		w := &RetryWorker{store: ms, logger: logger}
		w.resolvePostStatus(context.Background(), accountID, postID)

		assert.Len(t, ms.updatePostStatusCalls, 0)
	})
}

func TestRetryWorker_StopDuringPublish(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()
	postID := uuid.New()
	firstRowID := uuid.New()
	secondRowID := uuid.New()
	listedRow := func(id uuid.UUID) store.RetryablePlatformPost {
		return store.RetryablePlatformPost{
			PlatformPost: store.PlatformPost{ID: id, PostID: postID, Platform: "x", Status: store.PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3},
			AccountID:    accountID,
		}
	}

	tests := []struct {
		name   string
		listed []store.RetryablePlatformPost
	}{
		{
			name:   "the claimed row finishes on a live context and the second row is not claimed",
			listed: []store.RetryablePlatformPost{listedRow(firstRowID), listedRow(secondRowID)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			var publishCtxErr, publishedWriteCtxErr, parentUpdateCtxErr error
			retryStore := &mockRetryStore{}
			retryStore.getRetryablePlatformPosts = func(context.Context, time.Time, int) ([]store.RetryablePlatformPost, error) {
				return tt.listed, nil
			}
			retryStore.claimPlatformPostForRetry = claimListedRows(tt.listed...)
			retryStore.listPlatformConnectionsByAccount = func(context.Context, uuid.UUID) ([]store.PlatformConnection, error) {
				return []store.PlatformConnection{{Platform: "x", AccessToken: "tok"}}, nil
			}
			retryStore.getPlatformPostsByPostID = func(context.Context, uuid.UUID) ([]store.PlatformPost, error) {
				return []store.PlatformPost{{ID: firstRowID, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPublished, AttemptCount: 2, MaxAttempts: 3}}, nil
			}
			retryStore.updatePlatformPostStatus = func(writeCtx context.Context, _ uuid.UUID, _ string, _ *string, _ any, _ *string, _ *int, _ *time.Time, _ *time.Time) error {
				publishedWriteCtxErr = writeCtx.Err()
				return nil
			}
			retryStore.updatePostStatus = func(updateCtx context.Context, _, _ uuid.UUID, _ string, _ *time.Time) error {
				parentUpdateCtxErr = updateCtx.Err()
				return nil
			}
			platformAdapter := &mockAdapter{publishFn: func(publishCtx context.Context, _ string, _ []string, _ store.PlatformConnection) (adapters.PlatformPostResult, error) {
				cancel()
				publishCtxErr = publishCtx.Err()
				return adapters.PlatformPostResult{PlatformPostID: "remote-id"}, nil
			}}
			registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": platformAdapter})
			refresher := &mockTokenRefresher{}
			worker := &RetryWorker{store: retryStore, registry: registry, tokenRefresher: refresher, logger: observability.NewLogger()}

			err := worker.processRetries(ctx)

			require.NoError(t, err)
			assert.Equal(t, 1, platformAdapter.publishCallCount, "one Publish call")
			assert.NoError(t, publishCtxErr, "the context in Publish")
			require.Len(t, retryStore.updatePlatformPostStatusCalls, 1, "one published write")
			assert.Equal(t, store.PlatformPostStatusPublished, retryStore.updatePlatformPostStatusCalls[0].Status)
			assert.NoError(t, publishedWriteCtxErr, "the context of the published write")
			require.Len(t, retryStore.updatePostStatusCalls, 1, "one parent update")
			assert.NoError(t, parentUpdateCtxErr, "the context of the parent update")
			assert.Equal(t, []uuid.UUID{firstRowID}, retryStore.claimPlatformPostForRetryCalls, "the second row is not claimed")
		})
	}
}

func TestRetryWorker_StopDuringRecoverStuck(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()
	firstPostID := uuid.New()
	secondPostID := uuid.New()
	firstRowID := uuid.New()
	secondRowID := uuid.New()
	stuckRow := func(id, postID uuid.UUID) store.RetryablePlatformPost {
		return store.RetryablePlatformPost{
			PlatformPost: store.PlatformPost{ID: id, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPublishing, AttemptCount: 0, MaxAttempts: 3},
			AccountID:    accountID,
		}
	}

	tests := []struct {
		name  string
		stuck []store.RetryablePlatformPost
	}{
		{
			name:  "the written row is finished on a live context and the second row is not taken",
			stuck: []store.RetryablePlatformPost{stuckRow(firstRowID, firstPostID), stuckRow(secondRowID, secondPostID)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			var failedWriteCtxErr, parentUpdateCtxErr error
			retryStore := &mockRetryStore{}
			retryStore.getStuckPublishingPlatformPosts = func(context.Context, time.Time, int) ([]store.RetryablePlatformPost, error) {
				return tt.stuck, nil
			}
			retryStore.failPlatformPost = func(writeCtx context.Context, _ store.FailPlatformPostParams) (bool, error) {
				cancel()
				failedWriteCtxErr = writeCtx.Err()
				return true, nil
			}
			retryStore.getPlatformPostsByPostID = func(context.Context, uuid.UUID) ([]store.PlatformPost, error) {
				return []store.PlatformPost{{ID: firstRowID, PostID: firstPostID, Platform: "x", Status: store.PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3}}, nil
			}
			retryStore.updatePostStatus = func(updateCtx context.Context, _, _ uuid.UUID, _ string, _ *time.Time) error {
				parentUpdateCtxErr = updateCtx.Err()
				return nil
			}
			worker := &RetryWorker{store: retryStore, logger: observability.NewLogger(), stuckThreshold: 5 * time.Minute}

			err := worker.recoverStuckPublishing(ctx)

			require.NoError(t, err)
			require.Len(t, retryStore.failPlatformPostCalls, 1, "one failed write")
			assert.Equal(t, firstRowID, retryStore.failPlatformPostCalls[0].ID)
			assert.NoError(t, failedWriteCtxErr, "the context of the failed write")
			require.Len(t, retryStore.updatePostStatusCalls, 1, "one parent update")
			assert.Equal(t, firstPostID, retryStore.updatePostStatusCalls[0].PostID)
			assert.NoError(t, parentUpdateCtxErr, "the context of the parent update")
		})
	}
}

func TestRetryWorker_StartStopsOnCancel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		interval time.Duration
	}{
		{name: "Start returns nil and logs no error when the context is cancelled", interval: time.Millisecond},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			logBuffer := &lockedLogBuffer{}
			worker := NewRetryWorker(&mockRetryStore{}, adapters.NewAdapterRegistry(nil), &mockTokenRefresher{}, observability.NewLoggerTo(logBuffer, zapcore.InfoLevel))
			worker.interval = tt.interval

			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			startDone := make(chan struct{})
			var startErr error
			go func() {
				defer close(startDone)
				startErr = worker.Start(ctx)
			}()
			waitClosed(t, startDone, "Start")

			require.NoError(t, startErr)
			assert.NotContains(t, string(bytes.Join(logBuffer.lines(), []byte("\n"))), `"level":"error"`)
		})
	}
}

func TestDetachBounded(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// releaseEarly calls the end function before the limit passes.
		releaseEarly bool
	}{
		{name: "the detached context ends after the limit that follows the parent cancel", releaseEarly: false},
		{name: "the end function releases the timer so that the context never ends by the limit", releaseEarly: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			parent, cancelParent := context.WithCancel(context.WithValue(context.Background(), struct{}{}, "kept"))
			t.Cleanup(cancelParent)
			detached, end := detachFor(parent, 50*time.Millisecond)
			t.Cleanup(end)
			assert.Equal(t, "kept", detached.Value(struct{}{}), "the values of the parent")

			if tt.releaseEarly {
				end()
				require.ErrorIs(t, detached.Err(), context.Canceled, "end cancels the detached context")
				return
			}

			cancelParent()
			require.NoError(t, detached.Err(), "the detached context outlives the cancel of the parent")
			waitClosed(t, detached.Done(), "the limit")
			assert.ErrorIs(t, detached.Err(), context.Canceled)
		})
	}
}

func TestRetryWorker_Name(t *testing.T) {
	t.Parallel()
	w := &RetryWorker{}
	assert.Equal(t, "retry-worker", w.Name())
}
