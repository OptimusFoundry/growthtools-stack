package processor

import (
	"context"
	"encoding/json"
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
	"go.uber.org/mock/gomock"
)

type txMarkerKey struct{}

// txContextMatcher accepts only a context that BeginTx returned, so a test fails when a call
// inside the transaction passes the request context instead.
type txContextMatcher struct{}

func (txContextMatcher) Matches(x any) bool {
	ctx, ok := x.(context.Context)
	return ok && ctx.Value(txMarkerKey{}) == "tx"
}

func (txContextMatcher) String() string { return "context from BeginTx" }

// publishStage names the step at which a case fails.
type publishStage int

const (
	stageNone publishStage = iota
	stageGetPostNotFound
	stageGetPost
	stageBegin
	stageReadPlatforms
	stageCreatePlatform
	stageReset
	stageStatus
	stageReadPlatformsAfterStatus
	stageInsert
	stageCommit
)

var errBoom = errors.New("boom")

type txCounters struct {
	commits   atomic.Int32
	rollbacks atomic.Int32
}

func (c *txCounters) newTx(commitErr error) *platformdb.Tx {
	return platformdb.NewTx(
		func() error { c.commits.Add(1); return commitErr },
		func() error { c.rollbacks.Add(1); return nil },
	)
}

// decodePayload turns the payload of an event into generic JSON, the way the dispatcher reads it.
func decodePayload(t *testing.T, payload any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	return decoded
}

func TestPostProcessor_PublishPost(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()
	accountID := uuid.New()
	postID := uuid.New()
	platforms := []string{"x", "linkedin"}

	tests := []struct {
		name          string
		failAt        publishStage
		wantErr       error
		wantBegin     bool
		wantCommits   int32
		wantRollbacks int32
	}{
		{name: "writes the event and commits", wantBegin: true, wantCommits: 1},
		{name: "post not found opens no transaction", failAt: stageGetPostNotFound, wantErr: ErrPostNotFound},
		{name: "post read error returns ErrFailedUpdatePost", failAt: stageGetPost, wantErr: ErrFailedUpdatePost},
		{name: "begin error returns ErrFailedUpdatePost", failAt: stageBegin, wantErr: ErrFailedUpdatePost, wantBegin: true},
		{name: "platform read error rolls back", failAt: stageReadPlatforms, wantErr: ErrFailedUpdatePost, wantBegin: true, wantRollbacks: 1},
		{name: "create platform post error rolls back", failAt: stageCreatePlatform, wantErr: ErrFailedUpdatePost, wantBegin: true, wantRollbacks: 1},
		{name: "status update error rolls back", failAt: stageStatus, wantErr: ErrFailedUpdatePost, wantBegin: true, wantRollbacks: 1},
		{name: "outbox insert error rolls back the status change", failAt: stageInsert, wantErr: ErrFailedUpdatePost, wantBegin: true, wantRollbacks: 1},
		{name: "commit error returns ErrFailedUpdatePost", failAt: stageCommit, wantErr: ErrFailedUpdatePost, wantBegin: true, wantCommits: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			mockStore := NewMockPostStore(ctrl)
			mockWriter := NewMockOutboxWriter(ctrl)
			var counters txCounters
			var calls []any
			var events []outbox.Event

			getPost := mockStore.EXPECT().GetPostByID(gomock.Any(), accountID, postID)
			switch tt.failAt {
			case stageGetPostNotFound:
				getPost.Return(store.Post{}, store.ErrNotFound)
			case stageGetPost:
				getPost.Return(store.Post{}, errBoom)
			default:
				getPost.Return(store.Post{ID: postID, AccountID: accountID}, nil)
			}
			calls = append(calls, getPost)

			if tt.wantBegin {
				begin := mockStore.EXPECT().BeginTx(gomock.Any())
				if tt.failAt == stageBegin {
					begin.Return(context.Background(), nil, errBoom)
				} else {
					commitErr := error(nil)
					if tt.failAt == stageCommit {
						commitErr = errBoom
					}
					begin.DoAndReturn(func(ctx context.Context) (context.Context, *platformdb.Tx, error) {
						return context.WithValue(ctx, txMarkerKey{}, "tx"), counters.newTx(commitErr), nil
					})
				}
				calls = append(calls, begin)
			}

			if tt.wantBegin && tt.failAt != stageBegin {
				read := mockStore.EXPECT().GetPlatformPostsByPostID(txContextMatcher{}, postID)
				if tt.failAt == stageReadPlatforms {
					read.Return(nil, errBoom)
				} else {
					read.Return([]store.PlatformPost{{PostID: postID, Platform: "x"}}, nil)
				}
				calls = append(calls, read)
			}

			if tt.failAt == stageNone || tt.failAt >= stageCreatePlatform && tt.failAt != stageReset && tt.failAt != stageReadPlatformsAfterStatus {
				create := mockStore.EXPECT().CreatePlatformPost(txContextMatcher{}, store.CreatePlatformPostParams{PostID: postID, Platform: "linkedin"})
				if tt.failAt == stageCreatePlatform {
					create.Return(store.PlatformPost{}, errBoom)
				} else {
					create.Return(store.PlatformPost{ID: uuid.New(), PostID: postID, Platform: "linkedin"}, nil)
				}
				calls = append(calls, create)
			}

			if tt.failAt == stageNone || tt.failAt >= stageStatus {
				status := mockStore.EXPECT().UpdatePostStatus(txContextMatcher{}, accountID, postID, "publishing", (*time.Time)(nil))
				if tt.failAt == stageStatus {
					status.Return(errBoom)
				} else {
					status.Return(nil)
				}
				calls = append(calls, status)
			}

			if tt.failAt == stageNone || tt.failAt >= stageInsert {
				insert := mockWriter.EXPECT().Insert(txContextMatcher{}, gomock.Any()).
					DoAndReturn(func(ctx context.Context, got ...outbox.Event) error {
						events = append(events, got...)
						if tt.failAt == stageInsert {
							return errBoom
						}
						return nil
					})
				calls = append(calls, insert)
			}
			gomock.InOrder(calls...)

			proc := New(mockStore, mockWriter, logger)

			err := proc.PublishPost(context.Background(), accountID, postID, platforms)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantCommits, counters.commits.Load(), "commit count")
			assert.Equal(t, tt.wantRollbacks, counters.rollbacks.Load(), "rollback count")
			if tt.failAt == stageNone {
				require.Len(t, events, 1)
				assert.Equal(t, topics.PostPublish, events[0].Topic)
				assert.Equal(t, "post.publish", events[0].Type)
				assert.Equal(t, postID.String(), events[0].Key)
				assert.Equal(t, accountID, events[0].AccountID)
				assert.Equal(t, map[string]any{
					"post_id":    postID.String(),
					"account_id": accountID.String(),
					"platforms":  []any{"x", "linkedin"},
				}, decodePayload(t, events[0].Payload))
			}
		})
	}
}

func TestPostProcessor_RetryFailedPlatformPosts(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()
	accountID := uuid.New()
	postID := uuid.New()

	tests := []struct {
		name          string
		failAt        publishStage
		wantErr       error
		wantBegin     bool
		wantCommits   int32
		wantRollbacks int32
	}{
		{name: "writes the event and commits", wantBegin: true, wantCommits: 1},
		{name: "post not found opens no transaction", failAt: stageGetPostNotFound, wantErr: ErrPostNotFound},
		{name: "post read error returns ErrFailedRetryPost", failAt: stageGetPost, wantErr: ErrFailedRetryPost},
		{name: "begin error returns ErrFailedRetryPost", failAt: stageBegin, wantErr: ErrFailedRetryPost, wantBegin: true},
		{name: "reset error rolls back", failAt: stageReset, wantErr: ErrFailedRetryPost, wantBegin: true, wantRollbacks: 1},
		{name: "status update error rolls back", failAt: stageStatus, wantErr: ErrFailedRetryPost, wantBegin: true, wantRollbacks: 1},
		{name: "platform read error after the status write rolls back", failAt: stageReadPlatformsAfterStatus, wantErr: ErrFailedRetryPost, wantBegin: true, wantRollbacks: 1},
		{name: "outbox insert error rolls back the status change", failAt: stageInsert, wantErr: ErrFailedRetryPost, wantBegin: true, wantRollbacks: 1},
		{name: "commit error returns ErrFailedRetryPost", failAt: stageCommit, wantErr: ErrFailedRetryPost, wantBegin: true, wantCommits: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			mockStore := NewMockPostStore(ctrl)
			mockWriter := NewMockOutboxWriter(ctrl)
			var counters txCounters
			var calls []any
			var events []outbox.Event

			getPost := mockStore.EXPECT().GetPostByID(gomock.Any(), accountID, postID)
			switch tt.failAt {
			case stageGetPostNotFound:
				getPost.Return(store.Post{}, store.ErrNotFound)
			case stageGetPost:
				getPost.Return(store.Post{}, errBoom)
			default:
				getPost.Return(store.Post{ID: postID, AccountID: accountID}, nil)
			}
			calls = append(calls, getPost)

			if tt.wantBegin {
				begin := mockStore.EXPECT().BeginTx(gomock.Any())
				if tt.failAt == stageBegin {
					begin.Return(context.Background(), nil, errBoom)
				} else {
					commitErr := error(nil)
					if tt.failAt == stageCommit {
						commitErr = errBoom
					}
					begin.DoAndReturn(func(ctx context.Context) (context.Context, *platformdb.Tx, error) {
						return context.WithValue(ctx, txMarkerKey{}, "tx"), counters.newTx(commitErr), nil
					})
				}
				calls = append(calls, begin)
			}

			if tt.wantBegin && tt.failAt != stageBegin {
				reset := mockStore.EXPECT().ResetPlatformPostsForRetry(txContextMatcher{}, postID)
				if tt.failAt == stageReset {
					reset.Return(errBoom)
				} else {
					reset.Return(nil)
				}
				calls = append(calls, reset)
			}

			if tt.failAt == stageNone || tt.failAt >= stageStatus {
				status := mockStore.EXPECT().UpdatePostStatus(txContextMatcher{}, accountID, postID, store.PostStatusPublishing, (*time.Time)(nil))
				if tt.failAt == stageStatus {
					status.Return(errBoom)
				} else {
					status.Return(nil)
				}
				calls = append(calls, status)
			}

			if tt.failAt == stageNone || tt.failAt >= stageReadPlatformsAfterStatus {
				read := mockStore.EXPECT().GetPlatformPostsByPostID(txContextMatcher{}, postID)
				if tt.failAt == stageReadPlatformsAfterStatus {
					read.Return(nil, errBoom)
				} else {
					read.Return([]store.PlatformPost{{PostID: postID, Platform: "x"}, {PostID: postID, Platform: "bluesky"}}, nil)
				}
				calls = append(calls, read)
			}

			if tt.failAt == stageNone || tt.failAt >= stageInsert {
				insert := mockWriter.EXPECT().Insert(txContextMatcher{}, gomock.Any()).
					DoAndReturn(func(ctx context.Context, got ...outbox.Event) error {
						events = append(events, got...)
						if tt.failAt == stageInsert {
							return errBoom
						}
						return nil
					})
				calls = append(calls, insert)
			}
			gomock.InOrder(calls...)

			proc := New(mockStore, mockWriter, logger)

			err := proc.RetryFailedPlatformPosts(context.Background(), accountID, postID)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantCommits, counters.commits.Load(), "commit count")
			assert.Equal(t, tt.wantRollbacks, counters.rollbacks.Load(), "rollback count")
			if tt.failAt == stageNone {
				require.Len(t, events, 1)
				assert.Equal(t, topics.PostPublish, events[0].Topic)
				assert.Equal(t, "post.publish", events[0].Type)
				assert.Equal(t, postID.String(), events[0].Key)
				assert.Equal(t, accountID, events[0].AccountID)
				assert.Equal(t, map[string]any{
					"post_id":    postID.String(),
					"account_id": accountID.String(),
					"platforms":  []any{"x", "bluesky"},
				}, decodePayload(t, events[0].Payload))
			}
		})
	}
}

func TestPostProcessor_GenerateTitle(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()

	tests := []struct {
		name        string
		content     string
		titlerTitle string
		titlerErr   error
		noTitler    bool
		want        string
	}{
		{name: "returns the title of the titler", content: "Shipped the outbox", titlerTitle: "Outbox Shipped", want: "Outbox Shipped"},
		{name: "titler error returns the first line of the content", content: "Shipped the outbox\nsecond line", titlerErr: errBoom, want: "Shipped the outbox"},
		{name: "no titler returns the first line of the content", content: "Plain first line\nmore", noTitler: true, want: "Plain first line"},
		{name: "empty content returns an empty title", content: "   ", titlerTitle: "Ignored", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			mockStore := NewMockPostStore(ctrl)
			mockWriter := NewMockOutboxWriter(ctrl)
			proc := New(mockStore, mockWriter, logger)
			if !tt.noTitler {
				mockTitler := NewMockTitleGenerator(ctrl)
				if tt.content != "   " {
					mockTitler.EXPECT().GenerateTitle(gomock.Any(), tt.content).Return(tt.titlerTitle, tt.titlerErr)
				}
				proc.SetTitler(mockTitler)
			}

			got := proc.GenerateTitle(context.Background(), tt.content)

			assert.Equal(t, tt.want, got)
		})
	}
}
