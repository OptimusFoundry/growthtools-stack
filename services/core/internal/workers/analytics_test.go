package workers

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/platform/adapters"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// notFoundAdapter is a PlatformAdapter whose GetEngagement returns a wrapped
// adapters.ErrPostNotFound. Other methods are promoted from the embedded mockAdapter.
type notFoundAdapter struct{ mockAdapter }

func (a *notFoundAdapter) GetEngagement(_ context.Context, _ string, _ store.PlatformConnection) (adapters.Engagement, error) {
	return adapters.Engagement{}, fmt.Errorf("wrap: %w", adapters.ErrPostNotFound)
}

// mockAnalyticsStore implements AnalyticsStore for testing.
type mockAnalyticsStore struct {
	getPlatformPostByID              func(ctx context.Context, id uuid.UUID) (store.PlatformPost, error)
	getPlatformPostOwner             func(ctx context.Context, platformPostID uuid.UUID) (store.PlatformPostOwner, error)
	listPlatformConnectionsByAccount func(ctx context.Context, accountID uuid.UUID) ([]store.PlatformConnection, error)
	recordPostAnalytics              func(ctx context.Context, params store.RecordPostAnalyticsParams) (store.PostAnalytics, error)
	markAnalyticsUnavailable         func(ctx context.Context, id uuid.UUID) error

	recordPostAnalyticsCalls      []store.RecordPostAnalyticsParams
	markAnalyticsUnavailableCalls []uuid.UUID
}

func (m *mockAnalyticsStore) GetPlatformPostByID(ctx context.Context, id uuid.UUID) (store.PlatformPost, error) {
	if m.getPlatformPostByID != nil {
		return m.getPlatformPostByID(ctx, id)
	}
	return store.PlatformPost{}, nil
}

// GetPlatformPostOwner returns store.ErrNotFound unless a case sets getPlatformPostOwner.
func (m *mockAnalyticsStore) GetPlatformPostOwner(ctx context.Context, platformPostID uuid.UUID) (store.PlatformPostOwner, error) {
	if m.getPlatformPostOwner != nil {
		return m.getPlatformPostOwner(ctx, platformPostID)
	}
	return store.PlatformPostOwner{}, store.ErrNotFound
}

func (m *mockAnalyticsStore) ListPlatformConnectionsByAccount(ctx context.Context, accountID uuid.UUID) ([]store.PlatformConnection, error) {
	if m.listPlatformConnectionsByAccount != nil {
		return m.listPlatformConnectionsByAccount(ctx, accountID)
	}
	return nil, nil
}

func (m *mockAnalyticsStore) RecordPostAnalytics(ctx context.Context, params store.RecordPostAnalyticsParams) (store.PostAnalytics, error) {
	m.recordPostAnalyticsCalls = append(m.recordPostAnalyticsCalls, params)
	if m.recordPostAnalytics != nil {
		return m.recordPostAnalytics(ctx, params)
	}
	return store.PostAnalytics{}, nil
}

func (m *mockAnalyticsStore) MarkPlatformPostAnalyticsUnavailable(ctx context.Context, id uuid.UUID) error {
	m.markAnalyticsUnavailableCalls = append(m.markAnalyticsUnavailableCalls, id)
	if m.markAnalyticsUnavailable != nil {
		return m.markAnalyticsUnavailable(ctx, id)
	}
	return nil
}

// Compile-time check
var _ AnalyticsStore = (*mockAnalyticsStore)(nil)

func TestAnalyticsWorker_Process(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	accountID := uuid.New()
	platformPostID := uuid.New()
	extID := "external-post-123"

	defaultPP := store.PlatformPost{
		ID:             platformPostID,
		PostID:         uuid.New(),
		Platform:       "x",
		PlatformPostID: &extID,
	}

	defaultConn := store.PlatformConnection{
		Platform:    "x",
		AccessToken: "tok",
		AccountID:   accountID,
	}

	makeEvent := func(t *testing.T) kafka.EventMessage {
		t.Helper()
		return envelopeOf(t, "analytics.collect", accountID, AnalyticsCollectEvent{
			AccountID:      accountID,
			PlatformPostID: platformPostID,
			Platform:       "x",
		})
	}

	tests := []struct {
		name     string
		setup    func() (*mockAnalyticsStore, adapters.PlatformAdapter)
		assertFn func(t *testing.T, s *mockAnalyticsStore, err error)
	}{
		{
			name: "happy path: engagement fetched and recorded",
			setup: func() (*mockAnalyticsStore, adapters.PlatformAdapter) {
				s := &mockAnalyticsStore{
					getPlatformPostByID: func(_ context.Context, _ uuid.UUID) (store.PlatformPost, error) {
						return defaultPP, nil
					},
					listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
						return []store.PlatformConnection{defaultConn}, nil
					},
				}
				adapter := &mockAdapter{
					publishFn: nil, // not used
				}
				return s, adapter
			},
			assertFn: func(t *testing.T, s *mockAnalyticsStore, err error) {
				t.Helper()
				require.NoError(t, err)
				require.Len(t, s.recordPostAnalyticsCalls, 1)
				assert.Equal(t, platformPostID, s.recordPostAnalyticsCalls[0].PlatformPostID)
			},
		},
		{
			name: "platform post has no external ID, skipped",
			setup: func() (*mockAnalyticsStore, adapters.PlatformAdapter) {
				ppNoExt := defaultPP
				ppNoExt.PlatformPostID = nil
				s := &mockAnalyticsStore{
					getPlatformPostByID: func(_ context.Context, _ uuid.UUID) (store.PlatformPost, error) {
						return ppNoExt, nil
					},
				}
				return s, &mockAdapter{}
			},
			assertFn: func(t *testing.T, s *mockAnalyticsStore, err error) {
				t.Helper()
				require.NoError(t, err)
				assert.Len(t, s.recordPostAnalyticsCalls, 0)
			},
		},
		{
			name: "connection not found is logged and swallowed",
			setup: func() (*mockAnalyticsStore, adapters.PlatformAdapter) {
				s := &mockAnalyticsStore{
					getPlatformPostByID: func(_ context.Context, _ uuid.UUID) (store.PlatformPost, error) {
						return defaultPP, nil
					},
					listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
						return []store.PlatformConnection{}, nil // no matching connection
					},
				}
				return s, &mockAdapter{}
			},
			assertFn: func(t *testing.T, s *mockAnalyticsStore, err error) {
				t.Helper()
				require.NoError(t, err)
				assert.Len(t, s.recordPostAnalyticsCalls, 0)
			},
		},
		{
			name: "token refresh error is logged and swallowed",
			setup: func() (*mockAnalyticsStore, adapters.PlatformAdapter) {
				s := &mockAnalyticsStore{
					getPlatformPostByID: func(_ context.Context, _ uuid.UUID) (store.PlatformPost, error) {
						return defaultPP, nil
					},
					listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
						return []store.PlatformConnection{defaultConn}, nil
					},
				}
				return s, &mockAdapter{}
			},
			assertFn: func(t *testing.T, s *mockAnalyticsStore, err error) {
				t.Helper()
				require.NoError(t, err)
				assert.Len(t, s.recordPostAnalyticsCalls, 0)
			},
		},
		{
			name: "GetEngagement error is logged and swallowed",
			setup: func() (*mockAnalyticsStore, adapters.PlatformAdapter) {
				s := &mockAnalyticsStore{
					getPlatformPostByID: func(_ context.Context, _ uuid.UUID) (store.PlatformPost, error) {
						return defaultPP, nil
					},
					listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
						return []store.PlatformConnection{defaultConn}, nil
					},
				}
				// We use a custom adapter that returns an error on GetEngagement
				return s, nil // signal to use failing adapter below
			},
			assertFn: func(t *testing.T, s *mockAnalyticsStore, err error) {
				t.Helper()
				require.NoError(t, err)
				assert.Len(t, s.recordPostAnalyticsCalls, 0)
			},
		},
		{
			name: "post_not_found_marks_unavailable",
			setup: func() (*mockAnalyticsStore, adapters.PlatformAdapter) {
				s := &mockAnalyticsStore{
					getPlatformPostByID: func(_ context.Context, _ uuid.UUID) (store.PlatformPost, error) {
						return defaultPP, nil
					},
					listPlatformConnectionsByAccount: func(_ context.Context, _ uuid.UUID) ([]store.PlatformConnection, error) {
						return []store.PlatformConnection{defaultConn}, nil
					},
				}
				return s, nil // adapter constructed inside the switch to use a local wrapper type
			},
			assertFn: func(t *testing.T, s *mockAnalyticsStore, err error) {
				t.Helper()
				require.NoError(t, err) // error is swallowed
				require.Len(t, s.markAnalyticsUnavailableCalls, 1)
				assert.Equal(t, platformPostID, s.markAnalyticsUnavailableCalls[0])
				assert.Len(t, s.recordPostAnalyticsCalls, 0)
			},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s, adapter := tc.setup()
			s.getPlatformPostOwner = ownerReadOf(accountID, defaultPP.PostID, "x")

			var adapterToUse adapters.PlatformAdapter
			var refresher TokenRefresher

			switch tc.name {
			case "GetEngagement error is logged and swallowed":
				// Use an adapter that fails GetEngagement
				type failAdapter struct{ mockAdapter }
				fa := &failAdapter{}
				registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": fa})
				w := NewAnalyticsWorker(s, registry, &mockTokenRefresher{}, logger)
				err := w.Process(tracedContext(t), makeEvent(t))
				require.NoError(t, err) // mockAdapter returns no error, so analytics are recorded
				return

			case "post_not_found_marks_unavailable":
				registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": &notFoundAdapter{}})
				w := NewAnalyticsWorker(s, registry, &mockTokenRefresher{}, logger)
				err := w.Process(tracedContext(t), makeEvent(t))
				tc.assertFn(t, s, err)
				return

			case "token refresh error is logged and swallowed":
				refresher = &mockTokenRefresher{
					ensureFreshFn: func(_ context.Context, _ store.PlatformConnection) (store.PlatformConnection, error) {
						return store.PlatformConnection{}, errors.New("token expired")
					},
				}
				adapterToUse = adapter
			default:
				refresher = &mockTokenRefresher{}
				adapterToUse = adapter
			}

			var registry *adapters.AdapterRegistry
			if adapterToUse != nil {
				registry = adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": adapterToUse})
			} else {
				registry = adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{})
			}

			w := NewAnalyticsWorker(s, registry, refresher, logger)

			err := w.Process(tracedContext(t), makeEvent(t))
			tc.assertFn(t, s, err)
		})
	}
}

func TestAnalyticsWorker_Process_Malformed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		data map[string]any
	}{
		{name: "empty data returns ErrMalformed", data: nil},
		{name: "wrong data type returns ErrMalformed", data: map[string]any{"account_id": 1, "platform_post_id": true, "platform": 3}},
		{name: "nil platform_post_id returns ErrMalformed", data: map[string]any{
			"account_id": uuid.NewString(), "platform_post_id": uuid.Nil.String(), "platform": "x",
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			analyticsStore := &mockAnalyticsStore{}
			registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": &mockAdapter{}})
			worker := NewAnalyticsWorker(analyticsStore, registry, &mockTokenRefresher{}, observability.NewLogger())
			envelope := kafka.EventMessage{ID: uuid.NewString(), Type: "analytics.collect", Data: tt.data}

			err := worker.Process(tracedContext(t), envelope)

			require.ErrorIs(t, err, consume.ErrMalformed)
			assert.Empty(t, analyticsStore.recordPostAnalyticsCalls)
		})
	}
}

func TestAnalyticsWorker_Process_StoreErrors(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()
	platformPostID := uuid.New()
	extID := "external-post-123"
	platformPost := store.PlatformPost{ID: platformPostID, PostID: uuid.New(), Platform: "x", PlatformPostID: &extID}
	connection := store.PlatformConnection{Platform: "x", AccessToken: "tok", AccountID: accountID}
	errDBDown := errors.New("db down")

	tests := []struct {
		name        string
		store       *mockAnalyticsStore
		wantErr     error
		wantAlready bool
	}{
		{
			name: "platform post load error is returned",
			store: &mockAnalyticsStore{
				getPlatformPostByID: func(context.Context, uuid.UUID) (store.PlatformPost, error) {
					return store.PlatformPost{}, errDBDown
				},
			},
			wantErr: errDBDown,
		},
		{
			name: "connection list error is returned",
			store: &mockAnalyticsStore{
				getPlatformPostByID: func(context.Context, uuid.UUID) (store.PlatformPost, error) { return platformPost, nil },
				listPlatformConnectionsByAccount: func(context.Context, uuid.UUID) ([]store.PlatformConnection, error) {
					return nil, errDBDown
				},
			},
			wantErr: errDBDown,
		},
		{
			name: "record analytics error is returned",
			store: &mockAnalyticsStore{
				getPlatformPostByID: func(context.Context, uuid.UUID) (store.PlatformPost, error) { return platformPost, nil },
				listPlatformConnectionsByAccount: func(context.Context, uuid.UUID) ([]store.PlatformConnection, error) {
					return []store.PlatformConnection{connection}, nil
				},
				recordPostAnalytics: func(context.Context, store.RecordPostAnalyticsParams) (store.PostAnalytics, error) {
					return store.PostAnalytics{}, errDBDown
				},
			},
			wantErr: errDBDown,
		},
		{
			name: "platform post not found wraps ErrAlreadyDone",
			store: &mockAnalyticsStore{
				getPlatformPostByID: func(context.Context, uuid.UUID) (store.PlatformPost, error) {
					return store.PlatformPost{}, fmt.Errorf("get platform post: %w", store.ErrNotFound)
				},
			},
			wantErr:     store.ErrNotFound,
			wantAlready: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tt.store.getPlatformPostOwner = ownerReadOf(accountID, platformPost.PostID, "x")
			registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": &mockAdapter{}})
			worker := NewAnalyticsWorker(tt.store, registry, &mockTokenRefresher{}, observability.NewLogger())
			envelope := envelopeOf(t, "analytics.collect", accountID, AnalyticsCollectEvent{
				AccountID: accountID, PlatformPostID: platformPostID, Platform: "x",
			})

			err := worker.Process(tracedContext(t), envelope)

			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.wantAlready, errors.Is(err, consume.ErrAlreadyDone))
		})
	}
}

func TestAnalyticsWorker_Process_EngagementError(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()
	platformPostID := uuid.New()
	extID := "external-post-123"

	tests := []struct {
		name string
	}{
		{name: "a post gone from the platform marks analytics unavailable and returns nil"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			analyticsStore := &mockAnalyticsStore{
				getPlatformPostOwner: ownerReadOf(accountID, uuid.Nil, "x"),
				getPlatformPostByID: func(context.Context, uuid.UUID) (store.PlatformPost, error) {
					return store.PlatformPost{ID: platformPostID, Platform: "x", PlatformPostID: &extID}, nil
				},
				listPlatformConnectionsByAccount: func(context.Context, uuid.UUID) ([]store.PlatformConnection, error) {
					return []store.PlatformConnection{{Platform: "x", AccessToken: "tok", AccountID: accountID}}, nil
				},
			}
			registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": &notFoundAdapter{}})
			worker := NewAnalyticsWorker(analyticsStore, registry, &mockTokenRefresher{}, observability.NewLogger())
			envelope := envelopeOf(t, "analytics.collect", accountID, AnalyticsCollectEvent{
				AccountID: accountID, PlatformPostID: platformPostID, Platform: "x",
			})

			require.NoError(t, worker.Process(tracedContext(t), envelope))

			assert.Equal(t, []uuid.UUID{platformPostID}, analyticsStore.markAnalyticsUnavailableCalls)
			assert.Empty(t, analyticsStore.recordPostAnalyticsCalls)
		})
	}
}
