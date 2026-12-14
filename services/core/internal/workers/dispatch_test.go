package workers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDispatchWorker_Handle(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	accountID := uuid.New()
	postID := uuid.New()
	pp1ID := uuid.New()
	pp2ID := uuid.New()
	pp3ID := uuid.New()
	errPostNotFound := errors.New("not found")
	errPlatformPostsLoad := errors.New("db error")

	makeEvent := func(pID uuid.UUID) []byte {
		b, _ := json.Marshal(PublishEvent{PostID: pID, AccountID: accountID})
		return b
	}

	tests := []struct {
		name        string
		setup       func() (*mockAsyncStore, *mockEventPublisher, []byte)
		assertFn    func(t *testing.T, s *mockAsyncStore, pub *mockEventPublisher, err error)
		wantErr     bool
		errContains string
	}{
		{
			name: "happy path fans out to all pending platform posts",
			setup: func() (*mockAsyncStore, *mockEventPublisher, []byte) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						getPostByID: func(_ context.Context, _, _ uuid.UUID) (store.Post, error) {
							return store.Post{ID: postID, AccountID: accountID}, nil
						},
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							return []store.PlatformPost{
								{ID: pp1ID, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPending},
								{ID: pp2ID, PostID: postID, Platform: "linkedin", Status: store.PlatformPostStatusPending},
							}, nil
						},
					},
				}
				return s, &mockEventPublisher{}, makeEvent(postID)
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockEventPublisher, err error) {
				t.Helper()
				require.NoError(t, err)
				require.Len(t, s.transitionCalls, 2)
				for _, call := range s.transitionCalls {
					assert.Equal(t, store.PlatformPostStatusPending, call.From)
					assert.Equal(t, store.PlatformPostStatusQueued, call.To)
				}
				assert.Len(t, pub.publishCalls, 2)
				for _, call := range pub.publishCalls {
					assert.Equal(t, TopicPlatformPublishRequested, call.Topic)
				}
			},
		},
		{
			name: "already queued or published posts are skipped",
			setup: func() (*mockAsyncStore, *mockEventPublisher, []byte) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						getPostByID: func(_ context.Context, _, _ uuid.UUID) (store.Post, error) {
							return store.Post{ID: postID, AccountID: accountID}, nil
						},
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							return []store.PlatformPost{
								{ID: pp1ID, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPending},
								{ID: pp2ID, PostID: postID, Platform: "linkedin", Status: store.PlatformPostStatusQueued},
								{ID: pp3ID, PostID: postID, Platform: "bluesky", Status: store.PlatformPostStatusPublished},
							}, nil
						},
					},
				}
				return s, &mockEventPublisher{}, makeEvent(postID)
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockEventPublisher, err error) {
				t.Helper()
				require.NoError(t, err)
				// Only the pending one gets queued + event
				require.Len(t, s.transitionCalls, 1)
				assert.Equal(t, pp1ID, s.transitionCalls[0].ID)
				assert.Len(t, pub.publishCalls, 1)
			},
		},
		{
			name: "post not found returns error",
			setup: func() (*mockAsyncStore, *mockEventPublisher, []byte) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						getPostByID: func(_ context.Context, _, _ uuid.UUID) (store.Post, error) {
							return store.Post{}, errPostNotFound
						},
					},
				}
				return s, &mockEventPublisher{}, makeEvent(postID)
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockEventPublisher, err error) {
				t.Helper()
				require.ErrorIs(t, err, errPostNotFound)
				assert.Len(t, pub.publishCalls, 0)
			},
		},
		{
			name: "platform posts load error returns error",
			setup: func() (*mockAsyncStore, *mockEventPublisher, []byte) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						getPostByID: func(_ context.Context, _, _ uuid.UUID) (store.Post, error) {
							return store.Post{ID: postID, AccountID: accountID}, nil
						},
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							return nil, errPlatformPostsLoad
						},
					},
				}
				return s, &mockEventPublisher{}, makeEvent(postID)
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockEventPublisher, err error) {
				t.Helper()
				require.ErrorIs(t, err, errPlatformPostsLoad)
				assert.Len(t, pub.publishCalls, 0)
			},
		},
		{
			name: "lost claim sends no event",
			setup: func() (*mockAsyncStore, *mockEventPublisher, []byte) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						getPostByID: func(_ context.Context, _, _ uuid.UUID) (store.Post, error) {
							return store.Post{ID: postID, AccountID: accountID}, nil
						},
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							return []store.PlatformPost{
								{ID: pp1ID, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPending},
								{ID: pp2ID, PostID: postID, Platform: "linkedin", Status: store.PlatformPostStatusPending},
							}, nil
						},
					},
					transitionPlatformPost: func(_ context.Context, params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
						if params.ID == pp1ID {
							return store.PlatformPost{}, false, nil
						}
						return store.PlatformPost{ID: params.ID, PostID: postID, Status: params.To}, true, nil
					},
				}
				return s, &mockEventPublisher{}, makeEvent(postID)
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockEventPublisher, err error) {
				t.Helper()
				require.NoError(t, err)
				require.Len(t, pub.publishCalls, 1)
				assert.Equal(t, pp2ID.String(), pub.publishCalls[0].Key)
			},
		},
		{
			name: "claim error continues with the next row",
			setup: func() (*mockAsyncStore, *mockEventPublisher, []byte) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						getPostByID: func(_ context.Context, _, _ uuid.UUID) (store.Post, error) {
							return store.Post{ID: postID, AccountID: accountID}, nil
						},
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							return []store.PlatformPost{
								{ID: pp1ID, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPending},
								{ID: pp2ID, PostID: postID, Platform: "linkedin", Status: store.PlatformPostStatusPending},
							}, nil
						},
					},
					transitionPlatformPost: func(_ context.Context, params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
						if params.ID == pp1ID {
							return store.PlatformPost{}, false, errors.New("db write failed")
						}
						return store.PlatformPost{ID: params.ID, PostID: postID, Status: params.To}, true, nil
					},
				}
				return s, &mockEventPublisher{}, makeEvent(postID)
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockEventPublisher, err error) {
				t.Helper()
				require.NoError(t, err)
				// pp1 failed queue, no event; pp2 should still get event
				assert.Len(t, pub.publishCalls, 1)
				assert.Equal(t, pp2ID.String(), pub.publishCalls[0].Key)
			},
		},
		{
			name: "publisher failure logs and continues to next platform post",
			setup: func() (*mockAsyncStore, *mockEventPublisher, []byte) {
				s := &mockAsyncStore{
					mockPublishStore: mockPublishStore{
						getPostByID: func(_ context.Context, _, _ uuid.UUID) (store.Post, error) {
							return store.Post{ID: postID, AccountID: accountID}, nil
						},
						getPlatformPostsByPostID: func(_ context.Context, _ uuid.UUID) ([]store.PlatformPost, error) {
							return []store.PlatformPost{
								{ID: pp1ID, PostID: postID, Platform: "x", Status: store.PlatformPostStatusPending},
								{ID: pp2ID, PostID: postID, Platform: "linkedin", Status: store.PlatformPostStatusPending},
							}, nil
						},
					},
				}
				callCount := 0
				pub := &mockEventPublisher{
					publishFn: func(_ context.Context, _, _ string, _ any) error {
						callCount++
						if callCount == 1 {
							return errors.New("kafka unavailable")
						}
						return nil
					},
				}
				return s, pub, makeEvent(postID)
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockEventPublisher, err error) {
				t.Helper()
				require.NoError(t, err)
				// Both publish attempts were made despite first failure
				assert.Len(t, pub.publishCalls, 2)
			},
		},
		{
			name: "invalid event JSON returns error",
			setup: func() (*mockAsyncStore, *mockEventPublisher, []byte) {
				return &mockAsyncStore{}, &mockEventPublisher{}, []byte("not json")
			},
			assertFn: func(t *testing.T, s *mockAsyncStore, pub *mockEventPublisher, err error) {
				t.Helper()
				require.Error(t, err)
				assert.Contains(t, err.Error(), "unmarshal")
			},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, pub, payload := tc.setup()
			w := &DispatchWorker{
				publisher: pub,
				store:     s,
				logger:    logger,
			}
			err := w.handle(context.Background(), nil, payload)
			tc.assertFn(t, s, pub, err)
		})
	}
}
