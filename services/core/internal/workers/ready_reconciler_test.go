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
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/internal/platform/adapters"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

func TestReadyReconciler_Advance(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	accountID := uuid.New()
	postID := uuid.New()
	ppID := uuid.New()

	defaultHandle := json.RawMessage(`{"items":[]}`)
	rawHandle := defaultHandle

	makeRow := func(updatedAt time.Time) store.RetryablePlatformPost {
		return store.RetryablePlatformPost{
			PlatformPost: store.PlatformPost{
				ID:           ppID,
				PostID:       postID,
				Platform:     "x",
				Status:       store.PlatformPostStatusAwaitingMedia,
				MaxAttempts:  3,
				AttemptCount: 0,
				MediaHandle:  &rawHandle,
				UpdatedAt:    updatedAt,
			},
			AccountID: accountID,
		}
	}

	freshRow := makeRow(time.Now())
	readyTx := &fakeTx{}

	defaultConn := store.PlatformConnection{
		Platform:    "x",
		AccessToken: "tok",
		AccountID:   accountID,
	}

	tests := []struct {
		name     string
		row      store.RetryablePlatformPost
		setup    func() (*mockAsyncStore, *mockOutboxWriter, adapters.PlatformAdapter)
		assertFn func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter)
	}{
		{
			name: "CheckReady returns ready=true marks media_ready and emits publish.ready",
			row:  freshRow,
			setup: func() (*mockAsyncStore, *mockOutboxWriter, adapters.PlatformAdapter) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						beginTx: readyTx.begin,
						listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
							return []store.PlatformConnection{defaultConn}, nil
						},
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							return []store.PlatformPost{freshRow.PlatformPost}, nil
						},
					},
				}
				adapter := &mockAsyncAdapter{
					checkReadyFn: func(_ context.Context, h json.RawMessage, _ store.PlatformConnection) (bool, json.RawMessage, error) {
						return true, h, nil
					},
				}
				return s, &mockOutboxWriter{}, adapter
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter) {
				t.Helper()
				require.Len(t, s.transitionCalls, 1)
				call := s.transitionCalls[0]
				assert.Equal(t, ppID, call.ID)
				assert.Equal(t, store.PlatformPostStatusAwaitingMedia, call.From)
				assert.Equal(t, store.PlatformPostStatusMediaReady, call.To)
				require.Len(t, pub.events, 1)
				event := pub.events[0]
				assert.Equal(t, topics.PlatformPublishReady, event.Topic)
				assert.Equal(t, "platform.publish.ready", event.Type)
				assert.Equal(t, ppID.String(), event.Key)
				assert.Equal(t, accountID, event.AccountID)
				data := payloadOf(t, event)
				assert.Equal(t, ppID.String(), data["platform_post_id"])
				assert.Equal(t, postID.String(), data["post_id"])
				assert.Equal(t, accountID.String(), data["account_id"])
				assert.Equal(t, int32(1), readyTx.commits.Load(), "the transition and the event commit together")
				assert.Equal(t, int32(0), readyTx.rollbacks.Load())
			},
		},
		{
			name: "lost claim sends no event",
			row:  freshRow,
			setup: func() (*mockAsyncStore, *mockOutboxWriter, adapters.PlatformAdapter) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
							return []store.PlatformConnection{defaultConn}, nil
						},
					},
					transitionPlatformPost: func(context.Context, store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
						return store.PlatformPost{}, false, nil
					},
				}
				adapter := &mockAsyncAdapter{
					checkReadyFn: func(_ context.Context, h json.RawMessage, _ store.PlatformConnection) (bool, json.RawMessage, error) {
						return true, h, nil
					},
				}
				return s, &mockOutboxWriter{}, adapter
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter) {
				t.Helper()
				assert.Len(t, s.transitionCalls, 1)
				assert.Empty(t, pub.events, "no event")
				assert.Empty(t, s.failPlatformPostCalls, "no failed write")
				assert.Empty(t, s.updatePostStatusCalls, "no change of the parent post status")
			},
		},
		{
			name: "handle update stays in awaiting_media",
			row:  freshRow,
			setup: func() (*mockAsyncStore, *mockOutboxWriter, adapters.PlatformAdapter) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
							return []store.PlatformConnection{defaultConn}, nil
						},
					},
				}
				adapter := &mockAsyncAdapter{
					checkReadyFn: func(_ context.Context, h json.RawMessage, _ store.PlatformConnection) (bool, json.RawMessage, error) {
						return false, json.RawMessage(`{"updated":true}`), nil
					},
				}
				return s, &mockOutboxWriter{}, adapter
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter) {
				t.Helper()
				require.Len(t, s.handleUpdateCalls, 1)
				call := s.handleUpdateCalls[0]
				assert.Equal(t, ppID, call.ID)
				assert.JSONEq(t, `{"updated":true}`, string(call.Handle))
				assert.Empty(t, s.transitionCalls)
				assert.Empty(t, pub.events)
			},
		},
		{
			name: "handle update error fails nothing and sends no event",
			row:  freshRow,
			setup: func() (*mockAsyncStore, *mockOutboxWriter, adapters.PlatformAdapter) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
							return []store.PlatformConnection{defaultConn}, nil
						},
					},
					updateAwaitingMediaHandle: func(context.Context, uuid.UUID, json.RawMessage) (bool, error) {
						return false, errors.New("db down")
					},
				}
				adapter := &mockAsyncAdapter{
					checkReadyFn: func(context.Context, json.RawMessage, store.PlatformConnection) (bool, json.RawMessage, error) {
						return false, json.RawMessage(`{"updated":true}`), nil
					},
				}
				return s, &mockOutboxWriter{}, adapter
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter) {
				t.Helper()
				assert.Len(t, s.handleUpdateCalls, 1)
				assert.Empty(t, s.failPlatformPostCalls, "no failed write")
				assert.Empty(t, s.transitionCalls)
				assert.Empty(t, pub.events, "no event")
			},
		},
		{
			name: "handle update on a row that moved on fails nothing and sends no event",
			row:  freshRow,
			setup: func() (*mockAsyncStore, *mockOutboxWriter, adapters.PlatformAdapter) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
							return []store.PlatformConnection{defaultConn}, nil
						},
					},
					updateAwaitingMediaHandle: func(context.Context, uuid.UUID, json.RawMessage) (bool, error) {
						return false, nil
					},
				}
				adapter := &mockAsyncAdapter{
					checkReadyFn: func(context.Context, json.RawMessage, store.PlatformConnection) (bool, json.RawMessage, error) {
						return false, json.RawMessage(`{"updated":true}`), nil
					},
				}
				return s, &mockOutboxWriter{}, adapter
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter) {
				t.Helper()
				assert.Len(t, s.handleUpdateCalls, 1)
				assert.Empty(t, s.failPlatformPostCalls, "no failed write")
				assert.Empty(t, s.transitionCalls)
				assert.Empty(t, pub.events, "no event")
			},
		},
		{
			name: "CheckReady returns error marks platform post failed with retry",
			row:  freshRow,
			setup: func() (*mockAsyncStore, *mockOutboxWriter, adapters.PlatformAdapter) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
							return []store.PlatformConnection{defaultConn}, nil
						},
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							return []store.PlatformPost{freshRow.PlatformPost}, nil
						},
					},
				}
				adapter := &mockAsyncAdapter{
					checkReadyFn: func(_ context.Context, h json.RawMessage, _ store.PlatformConnection) (bool, json.RawMessage, error) {
						return false, h, errors.New("media processing failed")
					},
				}
				return s, &mockOutboxWriter{}, adapter
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter) {
				t.Helper()
				require.Len(t, s.failPlatformPostCalls, 1)
				call := s.failPlatformPostCalls[0]
				assert.Equal(t, ppID, call.ID)
				assert.Equal(t, store.PlatformPostStatusAwaitingMedia, call.From)
				assert.Equal(t, 0, call.AttemptCount)
				assert.Contains(t, call.ErrorMessage, "CheckReady")
				assert.NotNil(t, call.NextRetryAt) // attempt 1 < maxAttempts 3
			},
		},
		{
			name: "row past stuckAfter is failed",
			row:  makeRow(time.Now().Add(-16 * time.Minute)),
			setup: func() (*mockAsyncStore, *mockOutboxWriter, adapters.PlatformAdapter) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							pp := freshRow.PlatformPost
							pp.UpdatedAt = time.Now().Add(-16 * time.Minute)
							return []store.PlatformPost{pp}, nil
						},
					},
				}
				return s, &mockOutboxWriter{}, &mockAsyncAdapter{}
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter) {
				t.Helper()
				require.Len(t, s.failPlatformPostCalls, 1)
				call := s.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusAwaitingMedia, call.From)
				assert.Contains(t, call.ErrorMessage, "stuck-after")
			},
		},
		{
			name: "missing media_handle fails the row",
			row: store.RetryablePlatformPost{
				PlatformPost: store.PlatformPost{
					ID:           ppID,
					PostID:       postID,
					Platform:     "x",
					Status:       store.PlatformPostStatusAwaitingMedia,
					MaxAttempts:  3,
					AttemptCount: 0,
					MediaHandle:  nil, // no handle
					UpdatedAt:    time.Now(),
				},
				AccountID: accountID,
			},
			setup: func() (*mockAsyncStore, *mockOutboxWriter, adapters.PlatformAdapter) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
							return []store.PlatformConnection{defaultConn}, nil
						},
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							return []store.PlatformPost{}, nil
						},
					},
				}
				return s, &mockOutboxWriter{}, &mockAsyncAdapter{}
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter) {
				t.Helper()
				require.Len(t, s.failPlatformPostCalls, 1)
				call := s.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusAwaitingMedia, call.From)
				assert.Contains(t, call.ErrorMessage, "missing media_handle")
			},
		},
		{
			name: "adapter not found fails the row",
			row:  freshRow,
			setup: func() (*mockAsyncStore, *mockOutboxWriter, adapters.PlatformAdapter) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							return []store.PlatformPost{}, nil
						},
					},
				}
				return s, &mockOutboxWriter{}, nil // nil = no adapter registered
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter) {
				t.Helper()
				require.Len(t, s.failPlatformPostCalls, 1)
				call := s.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusAwaitingMedia, call.From)
				assert.Contains(t, call.ErrorMessage, "no adapter")
			},
		},
		{
			name: "non-async adapter fails the row",
			row:  freshRow,
			setup: func() (*mockAsyncStore, *mockOutboxWriter, adapters.PlatformAdapter) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							return []store.PlatformPost{}, nil
						},
					},
				}
				// mockAdapter does not implement AsyncPlatformAdapter
				return s, &mockOutboxWriter{}, &mockAdapter{}
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter) {
				t.Helper()
				require.Len(t, s.failPlatformPostCalls, 1)
				call := s.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusAwaitingMedia, call.From)
				assert.Contains(t, call.ErrorMessage, "not async-capable")
			},
		},
		{
			name: "connection not found fails the row",
			row:  freshRow,
			setup: func() (*mockAsyncStore, *mockOutboxWriter, adapters.PlatformAdapter) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
							return []store.PlatformConnection{}, nil
						},
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							return []store.PlatformPost{}, nil
						},
					},
				}
				return s, &mockOutboxWriter{}, &mockAsyncAdapter{}
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter) {
				t.Helper()
				require.Len(t, s.failPlatformPostCalls, 1)
				call := s.failPlatformPostCalls[0]
				assert.Equal(t, store.PlatformPostStatusAwaitingMedia, call.From)
				assert.Contains(t, call.ErrorMessage, "connection")
			},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, pub, adapter := tc.setup()

			var registry *adapters.AdapterRegistry
			if adapter != nil {
				registry = adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": adapter})
			} else {
				registry = adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{})
			}

			reconciler := NewReadyReconciler(s, pub, registry, &mockTokenRefresher{}, logger)
			reconciler.advance(context.Background(), tc.row)
			tc.assertFn(t, s, pub)
		})
	}
}

func TestReadyReconciler_AwaitingMediaLimit(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	accountID := uuid.New()
	postID := uuid.New()
	platformPostID := uuid.New()
	handle := json.RawMessage(`{"items":[]}`)
	newHandle := json.RawMessage(`{"progress":50}`)
	connection := store.PlatformConnection{Platform: "x", AccessToken: "tok", AccountID: accountID}

	tests := []struct {
		name     string
		age      time.Duration
		assertFn func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter, adapter *mockAsyncAdapter)
	}{
		{
			name: "row at 14 minutes keeps polling and is not failed",
			age:  14 * time.Minute,
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter, adapter *mockAsyncAdapter) {
				t.Helper()
				require.Len(t, s.handleUpdateCalls, 1)
				assert.Equal(t, platformPostID, s.handleUpdateCalls[0].ID)
				assert.JSONEq(t, string(newHandle), string(s.handleUpdateCalls[0].Handle))
				assert.Empty(t, s.failPlatformPostCalls)
				assert.Empty(t, pub.events)
			},
		},
		{
			name: "row at 16 minutes is failed without a CheckReady call",
			age:  16 * time.Minute,
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockOutboxWriter, adapter *mockAsyncAdapter) {
				t.Helper()
				require.Len(t, s.failPlatformPostCalls, 1)
				call := s.failPlatformPostCalls[0]
				assert.Equal(t, platformPostID, call.ID)
				assert.Equal(t, store.PlatformPostStatusAwaitingMedia, call.From)
				assert.Equal(t, "media processing exceeded stuck-after deadline", call.ErrorMessage)
				assert.Equal(t, 0, adapter.checkCalls)
				assert.Empty(t, s.handleUpdateCalls)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := &mockAsyncStore{
				mockPublishStore: mockPublishStore{
					listPlatformConnectionsByAccount: func(context.Context, uuid.UUID) ([]store.PlatformConnection, error) {
						return []store.PlatformConnection{connection}, nil
					},
				},
			}
			pub := &mockOutboxWriter{}
			adapter := &mockAsyncAdapter{
				checkReadyFn: func(context.Context, json.RawMessage, store.PlatformConnection) (bool, json.RawMessage, error) {
					return false, newHandle, nil
				},
			}
			registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": adapter})
			reconciler := NewReadyReconciler(s, pub, registry, &mockTokenRefresher{}, logger)
			row := store.RetryablePlatformPost{
				PlatformPost: store.PlatformPost{
					ID:          platformPostID,
					PostID:      postID,
					Platform:    "x",
					Status:      store.PlatformPostStatusAwaitingMedia,
					MaxAttempts: 3,
					MediaHandle: &handle,
					UpdatedAt:   time.Now().Add(-tt.age),
				},
				AccountID: accountID,
			}

			reconciler.advance(context.Background(), row)

			tt.assertFn(t, s, pub, adapter)
		})
	}
}

func TestReadyReconciler_PollsKeepAge(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	accountID := uuid.New()
	platformPostID := uuid.New()
	handle := json.RawMessage(`{"items":[]}`)
	connection := store.PlatformConnection{Platform: "x", AccessToken: "tok", AccountID: accountID}

	tests := []struct {
		name    string
		handles []string
	}{
		{
			name:    "three polls write three handles and never transition the row",
			handles: []string{`{"progress":10}`, `{"progress":20}`, `{"progress":30}`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := &mockAsyncStore{
				mockPublishStore: mockPublishStore{
					listPlatformConnectionsByAccount: func(context.Context, uuid.UUID) ([]store.PlatformConnection, error) {
						return []store.PlatformConnection{connection}, nil
					},
				},
			}
			pub := &mockOutboxWriter{}
			next := 0
			adapter := &mockAsyncAdapter{
				checkReadyFn: func(context.Context, json.RawMessage, store.PlatformConnection) (bool, json.RawMessage, error) {
					updated := json.RawMessage(tt.handles[next])
					next++
					return false, updated, nil
				},
			}
			registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": adapter})
			reconciler := NewReadyReconciler(s, pub, registry, &mockTokenRefresher{}, logger)
			row := store.RetryablePlatformPost{
				PlatformPost: store.PlatformPost{
					ID:          platformPostID,
					Platform:    "x",
					Status:      store.PlatformPostStatusAwaitingMedia,
					MaxAttempts: 3,
					MediaHandle: &handle,
					UpdatedAt:   time.Now().Add(-5 * time.Minute),
				},
				AccountID: accountID,
			}

			for range tt.handles {
				reconciler.advance(context.Background(), row)
			}

			require.Len(t, s.handleUpdateCalls, len(tt.handles))
			for i, want := range tt.handles {
				assert.Equal(t, platformPostID, s.handleUpdateCalls[i].ID)
				assert.JSONEq(t, want, string(s.handleUpdateCalls[i].Handle))
			}
			assert.Empty(t, s.transitionCalls)
			assert.Empty(t, s.failPlatformPostCalls)
			assert.Empty(t, pub.events)
		})
	}
}

func TestReadyReconciler_AdvanceInsertFailure(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	accountID := uuid.New()
	postID := uuid.New()
	platformPostID := uuid.New()
	handle := json.RawMessage(`{"items":[]}`)
	connection := store.PlatformConnection{Platform: "x", AccessToken: "tok", AccountID: accountID}
	errOutboxDown := errors.New("outbox insert failed")

	tests := []struct {
		name          string
		insertErr     error
		beginErr      error
		wantCommits   int32
		wantRollbacks int32
		wantInserts   int
	}{
		{
			name:          "insert failure rolls back the transition and fails nothing",
			insertErr:     errOutboxDown,
			wantRollbacks: 1,
			wantInserts:   1,
		},
		{
			name:     "begin failure sends no event and fails nothing",
			beginErr: errors.New("begin failed"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			txCounter := &fakeTx{beginErr: tt.beginErr}
			s := &mockAsyncStore{
				mockPublishStore: mockPublishStore{
					beginTx: txCounter.begin,
					listPlatformConnectionsByAccount: func(context.Context, uuid.UUID) ([]store.PlatformConnection, error) {
						return []store.PlatformConnection{connection}, nil
					},
				},
			}
			writer := &mockOutboxWriter{
				insertFn: func(context.Context, ...outbox.Event) error { return tt.insertErr },
			}
			adapter := &mockAsyncAdapter{
				checkReadyFn: func(_ context.Context, h json.RawMessage, _ store.PlatformConnection) (bool, json.RawMessage, error) {
					return true, h, nil
				},
			}
			registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": adapter})
			reconciler := NewReadyReconciler(s, writer, registry, &mockTokenRefresher{}, logger)
			row := store.RetryablePlatformPost{
				PlatformPost: store.PlatformPost{
					ID:          platformPostID,
					PostID:      postID,
					Platform:    "x",
					Status:      store.PlatformPostStatusAwaitingMedia,
					MaxAttempts: 3,
					MediaHandle: &handle,
					UpdatedAt:   time.Now(),
				},
				AccountID: accountID,
			}

			reconciler.advance(context.Background(), row)

			assert.Empty(t, s.failPlatformPostCalls, "the row stays awaiting_media, no failed write")
			assert.Empty(t, writer.events, "no event")
			assert.Equal(t, tt.wantInserts, writer.insertCalls, "inserts attempted")
			assert.Equal(t, tt.wantCommits, txCounter.commits.Load(), "commits")
			assert.Equal(t, tt.wantRollbacks, txCounter.rollbacks.Load(), "rollbacks")
		})
	}
}

func TestReadyReconciler_StopDuringCheck(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()
	postID := uuid.New()
	firstRowID := uuid.New()
	secondRowID := uuid.New()
	handle := json.RawMessage(`{"items":[]}`)
	awaitingRow := func(id uuid.UUID) store.RetryablePlatformPost {
		return store.RetryablePlatformPost{
			PlatformPost: store.PlatformPost{
				ID: id, PostID: postID, Platform: "x", Status: store.PlatformPostStatusAwaitingMedia,
				MaxAttempts: 3, MediaHandle: &handle, UpdatedAt: time.Now(),
			},
			AccountID: accountID,
		}
	}

	tests := []struct {
		name string
		rows []store.RetryablePlatformPost
	}{
		{
			name: "the checked row is advanced on a live context and the second row is not taken",
			rows: []store.RetryablePlatformPost{awaitingRow(firstRowID), awaitingRow(secondRowID)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			var transitionCtxErr error
			readyTx := &fakeTx{}
			asyncStore := &mockAsyncStore{
				mockPublishStore: mockPublishStore{
					beginTx: readyTx.begin,
					listPlatformConnectionsByAccount: func(context.Context, uuid.UUID) ([]store.PlatformConnection, error) {
						return []store.PlatformConnection{{Platform: "x", AccessToken: "tok", AccountID: accountID}}, nil
					},
				},
				listPlatformPostsAwaitingMedia: func(context.Context, int) ([]store.RetryablePlatformPost, error) {
					return tt.rows, nil
				},
				transitionPlatformPost: func(transitionCtx context.Context, params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
					transitionCtxErr = transitionCtx.Err()
					return store.PlatformPost{ID: params.ID, Status: params.To}, true, nil
				},
			}
			asyncAdapter := &mockAsyncAdapter{
				checkReadyFn: func(_ context.Context, readyHandle json.RawMessage, _ store.PlatformConnection) (bool, json.RawMessage, error) {
					cancel()
					return true, readyHandle, nil
				},
			}
			outboxWriter := &mockOutboxWriter{}
			registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": asyncAdapter})
			reconciler := NewReadyReconciler(asyncStore, outboxWriter, registry, &mockTokenRefresher{}, observability.NewLogger())

			err := reconciler.tick(ctx)

			require.NoError(t, err)
			assert.Equal(t, 1, asyncAdapter.checkCalls, "one CheckReady call")
			require.Len(t, outboxWriter.events, 1, "one event")
			assert.Equal(t, "platform.publish.ready", outboxWriter.events[0].Type)
			assert.Equal(t, firstRowID.String(), outboxWriter.events[0].Key)
			require.Len(t, asyncStore.transitionCalls, 1, "one transition")
			assert.NoError(t, transitionCtxErr, "the context of the transition")
			assert.Equal(t, int32(1), readyTx.commits.Load(), "the transition and the event commit together")
		})
	}
}

func TestReadyReconciler_StartStopsOnCancel(t *testing.T) {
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
			reconciler := NewReadyReconciler(&mockAsyncStore{}, &mockOutboxWriter{}, adapters.NewAdapterRegistry(nil), &mockTokenRefresher{}, observability.NewLoggerTo(logBuffer, zapcore.InfoLevel))
			reconciler.interval = tt.interval

			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			startDone := make(chan struct{})
			var startErr error
			go func() {
				defer close(startDone)
				startErr = reconciler.Start(ctx)
			}()
			waitClosed(t, startDone, "Start")

			require.NoError(t, startErr)
			assert.Equal(t, "ready-reconciler", reconciler.Name())
			assert.NotContains(t, string(bytes.Join(logBuffer.lines(), []byte("\n"))), `"level":"error"`)
		})
	}
}

func TestReadyReconciler_Tick(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	t.Run("tick with no awaiting_media rows is no-op", func(t *testing.T) {
		t.Parallel()
		s := &mockAsyncStore{
			listPlatformPostsAwaitingMedia: func(_ context.Context, _ int) ([]store.RetryablePlatformPost, error) {
				return nil, nil
			},
		}
		reconciler := NewReadyReconciler(s, &mockOutboxWriter{}, adapters.NewAdapterRegistry(nil), &mockTokenRefresher{}, logger)
		err := reconciler.tick(context.Background())
		require.NoError(t, err)
		assert.Len(t, s.updatePlatformPostStatusCalls, 0)
	})

	t.Run("tick store error returns wrapped error", func(t *testing.T) {
		t.Parallel()
		errListAwaitingMedia := errors.New("db error")
		s := &mockAsyncStore{
			listPlatformPostsAwaitingMedia: func(_ context.Context, _ int) ([]store.RetryablePlatformPost, error) {
				return nil, errListAwaitingMedia
			},
		}
		reconciler := NewReadyReconciler(s, &mockOutboxWriter{}, adapters.NewAdapterRegistry(nil), &mockTokenRefresher{}, logger)
		err := reconciler.tick(context.Background())
		require.ErrorIs(t, err, errListAwaitingMedia)
	})
}
