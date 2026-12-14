package workers

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	platformdb "meerkat/platform/db"
	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/internal/platform/adapters"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// mockPublishStore implements PublishStore for testing
type mockPublishStore struct {
	beginTx                          func(ctx context.Context) (context.Context, *platformdb.Tx, error)
	getPostByID                      func(ctx context.Context, accountID, id uuid.UUID) (store.Post, error)
	getPlatformPostsByPostID         func(ctx context.Context, postID uuid.UUID) ([]store.PlatformPost, error)
	getPlatformConnectionByAcctPlat  func(ctx context.Context, accountID uuid.UUID, platform, platformUserID string) (store.PlatformConnection, error)
	listPlatformConnectionsByAccount func(ctx context.Context, accountID uuid.UUID) ([]store.PlatformConnection, error)
	updatePostStatus                 func(ctx context.Context, accountID, id uuid.UUID, status string, publishedAt *time.Time) error
	updatePlatformPostStatus         func(ctx context.Context, id uuid.UUID, status string, platformPostID *string, publishedAt any, errMessage *string, attemptCount *int, nextRetryAt *time.Time, lastAttemptAt *time.Time) error
	getMediaByIDs                    func(ctx context.Context, ids []uuid.UUID) ([]store.Media, error)
	claimPlatformPostForPublishing   func(ctx context.Context, id uuid.UUID) (bool, error)
	failPlatformPost                 func(ctx context.Context, params store.FailPlatformPostParams) (bool, error)
	getPlatformPostOwner             func(ctx context.Context, platformPostID uuid.UUID) (store.PlatformPostOwner, error)

	// Track calls for assertions
	updatePlatformPostStatusCalls []updatePlatformPostStatusCall
	updatePostStatusCalls         []updatePostStatusCall
	failPlatformPostCalls         []store.FailPlatformPostParams
}

func (m *mockPublishStore) BeginTx(ctx context.Context) (context.Context, *platformdb.Tx, error) {
	return beginTxOrDefault(ctx, m.beginTx)
}

// FailPlatformPost records the call. The default result is a write that applied.
func (m *mockPublishStore) FailPlatformPost(ctx context.Context, params store.FailPlatformPostParams) (bool, error) {
	m.failPlatformPostCalls = append(m.failPlatformPostCalls, params)
	if m.failPlatformPost != nil {
		return m.failPlatformPost(ctx, params)
	}
	return true, nil
}

// ownerReadOf builds a platform post owner read that returns one fixed row.
func ownerReadOf(accountID, postID uuid.UUID, platform string) func(context.Context, uuid.UUID) (store.PlatformPostOwner, error) {
	return func(context.Context, uuid.UUID) (store.PlatformPostOwner, error) {
		return store.PlatformPostOwner{AccountID: accountID, PostID: postID, Platform: platform}, nil
	}
}

// GetPlatformPostOwner returns store.ErrNotFound unless a case sets getPlatformPostOwner.
func (m *mockPublishStore) GetPlatformPostOwner(ctx context.Context, platformPostID uuid.UUID) (store.PlatformPostOwner, error) {
	if m.getPlatformPostOwner != nil {
		return m.getPlatformPostOwner(ctx, platformPostID)
	}
	return store.PlatformPostOwner{}, store.ErrNotFound
}

func (m *mockPublishStore) ClaimPlatformPostForPublishing(ctx context.Context, id uuid.UUID) (bool, error) {
	if m.claimPlatformPostForPublishing != nil {
		return m.claimPlatformPostForPublishing(ctx, id)
	}
	return true, nil
}

type updatePlatformPostStatusCall struct {
	ID            uuid.UUID
	Status        string
	PlatformID    *string
	PublishedAt   any
	ErrMessage    *string
	AttemptCount  *int
	NextRetryAt   *time.Time
	LastAttemptAt *time.Time
}

type updatePostStatusCall struct {
	AccountID   uuid.UUID
	PostID      uuid.UUID
	Status      string
	PublishedAt *time.Time
}

func (m *mockPublishStore) GetPostByID(ctx context.Context, accountID, id uuid.UUID) (store.Post, error) {
	if m.getPostByID != nil {
		return m.getPostByID(ctx, accountID, id)
	}
	return store.Post{}, nil
}

func (m *mockPublishStore) GetPlatformPostsByPostID(ctx context.Context, postID uuid.UUID) ([]store.PlatformPost, error) {
	if m.getPlatformPostsByPostID != nil {
		return m.getPlatformPostsByPostID(ctx, postID)
	}
	return nil, nil
}

func (m *mockPublishStore) GetPlatformConnectionByAccountAndPlatform(ctx context.Context, accountID uuid.UUID, platform, platformUserID string) (store.PlatformConnection, error) {
	if m.getPlatformConnectionByAcctPlat != nil {
		return m.getPlatformConnectionByAcctPlat(ctx, accountID, platform, platformUserID)
	}
	return store.PlatformConnection{}, nil
}

func (m *mockPublishStore) ListPlatformConnectionsByAccount(ctx context.Context, accountID uuid.UUID) ([]store.PlatformConnection, error) {
	if m.listPlatformConnectionsByAccount != nil {
		return m.listPlatformConnectionsByAccount(ctx, accountID)
	}
	return nil, nil
}

func (m *mockPublishStore) UpdatePostStatus(ctx context.Context, accountID, id uuid.UUID, status string, publishedAt *time.Time) error {
	m.updatePostStatusCalls = append(m.updatePostStatusCalls, updatePostStatusCall{
		AccountID: accountID, PostID: id, Status: status, PublishedAt: publishedAt,
	})
	if m.updatePostStatus != nil {
		return m.updatePostStatus(ctx, accountID, id, status, publishedAt)
	}
	return nil
}

func (m *mockPublishStore) UpdatePlatformPostStatus(ctx context.Context, id uuid.UUID, status string, platformPostID *string, publishedAt any, errMessage *string, attemptCount *int, nextRetryAt *time.Time, lastAttemptAt *time.Time) error {
	m.updatePlatformPostStatusCalls = append(m.updatePlatformPostStatusCalls, updatePlatformPostStatusCall{
		ID: id, Status: status, PlatformID: platformPostID, PublishedAt: publishedAt, ErrMessage: errMessage,
		AttemptCount: attemptCount, NextRetryAt: nextRetryAt, LastAttemptAt: lastAttemptAt,
	})
	if m.updatePlatformPostStatus != nil {
		return m.updatePlatformPostStatus(ctx, id, status, platformPostID, publishedAt, errMessage, attemptCount, nextRetryAt, lastAttemptAt)
	}
	return nil
}

func (m *mockPublishStore) GetMediaByIDs(ctx context.Context, ids []uuid.UUID) ([]store.Media, error) {
	if m.getMediaByIDs != nil {
		return m.getMediaByIDs(ctx, ids)
	}
	return nil, nil
}

// mockRetryStore implements RetryStore for testing
type mockRetryStore struct {
	mockPublishStore
	getRetryablePlatformPosts       func(ctx context.Context, now time.Time, limit int) ([]store.RetryablePlatformPost, error)
	getStuckPublishingPlatformPosts func(ctx context.Context, stuckBefore time.Time, limit int) ([]store.RetryablePlatformPost, error)
	getStuckUploadingPlatformPosts  func(ctx context.Context, stuckBefore time.Time, limit int) ([]store.RetryablePlatformPost, error)
	claimPlatformPostForRetry       func(ctx context.Context, id uuid.UUID, now time.Time) (store.PlatformPost, bool, error)

	// call tracking
	claimPlatformPostForRetryCalls []uuid.UUID
	stuckUploadingCutoffs          []time.Time
}

// ClaimPlatformPostForRetry records the call. The default result is a row with the ID and
// the status publishing, and true.
func (m *mockRetryStore) ClaimPlatformPostForRetry(ctx context.Context, id uuid.UUID, now time.Time) (store.PlatformPost, bool, error) {
	m.claimPlatformPostForRetryCalls = append(m.claimPlatformPostForRetryCalls, id)
	if m.claimPlatformPostForRetry != nil {
		return m.claimPlatformPostForRetry(ctx, id, now)
	}
	// When the test lists rows, the default claim returns the listed row, so that the worker
	// keeps the content and the attempt count of the row that the test set up.
	if m.getRetryablePlatformPosts != nil {
		listed, err := m.getRetryablePlatformPosts(ctx, now, 50)
		if err == nil {
			for _, row := range listed {
				if row.ID == id {
					claimed := row.PlatformPost
					claimed.Status = store.PlatformPostStatusPublishing
					return claimed, true, nil
				}
			}
		}
	}
	return store.PlatformPost{ID: id, Status: store.PlatformPostStatusPublishing}, true, nil
}

func (m *mockRetryStore) GetStuckUploadingPlatformPosts(ctx context.Context, stuckBefore time.Time, limit int) ([]store.RetryablePlatformPost, error) {
	m.stuckUploadingCutoffs = append(m.stuckUploadingCutoffs, stuckBefore)
	if m.getStuckUploadingPlatformPosts != nil {
		return m.getStuckUploadingPlatformPosts(ctx, stuckBefore, limit)
	}
	return nil, nil
}

func (m *mockRetryStore) GetRetryablePlatformPosts(ctx context.Context, now time.Time, limit int) ([]store.RetryablePlatformPost, error) {
	if m.getRetryablePlatformPosts != nil {
		return m.getRetryablePlatformPosts(ctx, now, limit)
	}
	return nil, nil
}

func (m *mockRetryStore) GetStuckPublishingPlatformPosts(ctx context.Context, stuckBefore time.Time, limit int) ([]store.RetryablePlatformPost, error) {
	if m.getStuckPublishingPlatformPosts != nil {
		return m.getStuckPublishingPlatformPosts(ctx, stuckBefore, limit)
	}
	return nil, nil
}

// mockAdapter implements adapters.PlatformAdapter for testing
type mockAdapter struct {
	publishFn        func(ctx context.Context, content string, mediaURLs []string, conn store.PlatformConnection) (adapters.PlatformPostResult, error)
	publishCallCount int
}

func (m *mockAdapter) Publish(ctx context.Context, content string, mediaURLs []string, conn store.PlatformConnection) (adapters.PlatformPostResult, error) {
	m.publishCallCount++
	if m.publishFn != nil {
		return m.publishFn(ctx, content, mediaURLs, conn)
	}
	return adapters.PlatformPostResult{PlatformPostID: "mock-post-id", URL: "https://mock.url"}, nil
}

func (m *mockAdapter) PublishThread(ctx context.Context, segments []adapters.ThreadSegment, mediaURLs []string, conn store.PlatformConnection) (adapters.PlatformPostResult, error) {
	// For thread publishing, delegate to Publish with the first segment's content
	content := ""
	if len(segments) > 0 {
		content = segments[0].Content
	}
	return m.Publish(ctx, content, mediaURLs, conn)
}
func (m *mockAdapter) ValidateContent(content string) error { return nil }
func (m *mockAdapter) GetEngagement(ctx context.Context, postID string, conn store.PlatformConnection) (adapters.Engagement, error) {
	return adapters.Engagement{}, nil
}

// mockTokenRefresher implements TokenRefresher for testing
type mockTokenRefresher struct {
	ensureFreshFn func(ctx context.Context, conn store.PlatformConnection) (store.PlatformConnection, error)
}

func (m *mockTokenRefresher) EnsureFreshConnection(ctx context.Context, conn store.PlatformConnection) (store.PlatformConnection, error) {
	if m.ensureFreshFn != nil {
		return m.ensureFreshFn(ctx, conn)
	}
	return conn, nil
}

// ─── Async publish mocks (used by T1–T5) ────────────────────────────────────

// mockAsyncStore embeds mockPublishStore and adds the extra methods needed by
// AsyncPublishStore (TransitionPlatformPost, ListPlatformPostsAwaitingMedia).
type mockAsyncStore struct {
	mockPublishStore

	listPlatformPostsAwaitingMedia func(ctx context.Context, limit int) ([]store.RetryablePlatformPost, error)
	transitionPlatformPost         func(ctx context.Context, params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error)

	updateAwaitingMediaHandle func(ctx context.Context, id uuid.UUID, handle json.RawMessage) (bool, error)

	// call tracking
	transitionCalls   []store.TransitionPlatformPostParams
	handleUpdateCalls []handleUpdateCall
}

type handleUpdateCall struct {
	ID     uuid.UUID
	Handle json.RawMessage
}

// UpdateAwaitingMediaHandle records the call. The default result is true, nil.
func (m *mockAsyncStore) UpdateAwaitingMediaHandle(ctx context.Context, id uuid.UUID, handle json.RawMessage) (bool, error) {
	m.handleUpdateCalls = append(m.handleUpdateCalls, handleUpdateCall{ID: id, Handle: handle})
	if m.updateAwaitingMediaHandle != nil {
		return m.updateAwaitingMediaHandle(ctx, id, handle)
	}
	return true, nil
}

// mockSchedulerStore implements SchedulerStore for testing.
type mockSchedulerStore struct {
	beginTx               func(ctx context.Context) (context.Context, *platformdb.Tx, error)
	getDueScheduledPosts  func(ctx context.Context, now time.Time) ([]store.Post, error)
	claimDueScheduledPost func(ctx context.Context, accountID, id uuid.UUID, now time.Time) (string, bool, error)

	getDueCalls []time.Time
	claimCalls  []claimDueCall
}

type claimDueCall struct {
	AccountID uuid.UUID
	ID        uuid.UUID
	Now       time.Time
}

func (m *mockSchedulerStore) BeginTx(ctx context.Context) (context.Context, *platformdb.Tx, error) {
	return beginTxOrDefault(ctx, m.beginTx)
}

func (m *mockSchedulerStore) GetDueScheduledPosts(ctx context.Context, now time.Time) ([]store.Post, error) {
	m.getDueCalls = append(m.getDueCalls, now)
	if m.getDueScheduledPosts != nil {
		return m.getDueScheduledPosts(ctx, now)
	}
	return nil, nil
}

// ClaimDueScheduledPost records the call. The default result is "", false, nil.
func (m *mockSchedulerStore) ClaimDueScheduledPost(ctx context.Context, accountID, id uuid.UUID, now time.Time) (string, bool, error) {
	m.claimCalls = append(m.claimCalls, claimDueCall{AccountID: accountID, ID: id, Now: now})
	if m.claimDueScheduledPost != nil {
		return m.claimDueScheduledPost(ctx, accountID, id, now)
	}
	return "", false, nil
}

// mockRecoveryStore implements RecoveryStore for testing.
type mockRecoveryStore struct {
	beginTx                func(ctx context.Context) (context.Context, *platformdb.Tx, error)
	takeStalePendingPosts  func(ctx context.Context, staleBefore time.Time, limit int) ([]store.StalePost, error)
	takeStalePlatformPosts func(ctx context.Context, status string, staleBefore time.Time, limit int) ([]store.StalePlatformPost, error)

	takePendingCalls  []takeCall
	takePlatformCalls []takeCall
	takeOrder         []string
}

type takeCall struct {
	Status      string
	StaleBefore time.Time
	Limit       int
}

func (m *mockRecoveryStore) BeginTx(ctx context.Context) (context.Context, *platformdb.Tx, error) {
	return beginTxOrDefault(ctx, m.beginTx)
}

// TakeStalePendingPosts records the call. The default result is an empty slice.
func (m *mockRecoveryStore) TakeStalePendingPosts(ctx context.Context, staleBefore time.Time, limit int) ([]store.StalePost, error) {
	m.takePendingCalls = append(m.takePendingCalls, takeCall{Status: store.PlatformPostStatusPending, StaleBefore: staleBefore, Limit: limit})
	m.takeOrder = append(m.takeOrder, store.PlatformPostStatusPending)
	if m.takeStalePendingPosts != nil {
		return m.takeStalePendingPosts(ctx, staleBefore, limit)
	}
	return []store.StalePost{}, nil
}

// TakeStalePlatformPosts records the call. The default result is an empty slice.
func (m *mockRecoveryStore) TakeStalePlatformPosts(ctx context.Context, status string, staleBefore time.Time, limit int) ([]store.StalePlatformPost, error) {
	m.takePlatformCalls = append(m.takePlatformCalls, takeCall{Status: status, StaleBefore: staleBefore, Limit: limit})
	m.takeOrder = append(m.takeOrder, status)
	if m.takeStalePlatformPosts != nil {
		return m.takeStalePlatformPosts(ctx, status, staleBefore, limit)
	}
	return []store.StalePlatformPost{}, nil
}

// TransitionPlatformPost records the call. The default result is a row with the ID, the To
// status and the handle of the call, and true.
func (m *mockAsyncStore) TransitionPlatformPost(ctx context.Context, params store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
	m.transitionCalls = append(m.transitionCalls, params)
	if m.transitionPlatformPost != nil {
		return m.transitionPlatformPost(ctx, params)
	}
	row := store.PlatformPost{ID: params.ID, Status: params.To}
	if len(params.MediaHandle) > 0 {
		handle := params.MediaHandle
		row.MediaHandle = &handle
	}
	return row, true, nil
}

func (m *mockAsyncStore) ListPlatformPostsAwaitingMedia(ctx context.Context, limit int) ([]store.RetryablePlatformPost, error) {
	if m.listPlatformPostsAwaitingMedia != nil {
		return m.listPlatformPostsAwaitingMedia(ctx, limit)
	}
	return nil, nil
}

// mockOutboxWriter records the events of each successful Insert. Like the real store, it
// refuses a context that holds no trace ID, so each test also proves the span of its caller.
type mockOutboxWriter struct {
	insertFn func(ctx context.Context, events ...outbox.Event) error

	events      []outbox.Event
	insertCalls int
}

func (m *mockOutboxWriter) Insert(ctx context.Context, events ...outbox.Event) error {
	m.insertCalls++
	if observability.TraceIDFromContext(ctx) == "" {
		return store.ErrMissingTraceID
	}
	if m.insertFn != nil {
		if err := m.insertFn(ctx, events...); err != nil {
			return err
		}
	}
	m.events = append(m.events, events...)
	return nil
}

// payloadOf returns the JSON object of the payload of an event, so a test compares data
// fields whatever Go type the worker used.
func payloadOf(t *testing.T, event outbox.Event) map[string]any {
	t.Helper()
	raw, err := json.Marshal(event.Payload)
	require.NoError(t, err)
	var data map[string]any
	require.NoError(t, json.Unmarshal(raw, &data))
	return data
}

// fakeTx counts the commits and the rollbacks of the handles that it gives out.
type fakeTx struct {
	commits   atomic.Int32
	rollbacks atomic.Int32
	beginErr  error
}

func (f *fakeTx) begin(ctx context.Context) (context.Context, *platformdb.Tx, error) {
	if f.beginErr != nil {
		return ctx, nil, f.beginErr
	}
	return ctx, platformdb.NewTx(
		func() error { f.commits.Add(1); return nil },
		func() error { f.rollbacks.Add(1); return nil },
	), nil
}

// envelopeOf builds the envelope that platform/workers gives to Process. The data goes through
// JSON, as it does on the wire.
func envelopeOf(t *testing.T, eventType string, accountID uuid.UUID, data any) kafka.EventMessage {
	t.Helper()
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(raw, &fields))
	return kafka.EventMessage{
		ID:        uuid.NewString(),
		Type:      eventType,
		AccountID: accountID.String(),
		Data:      fields,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
}

// tracedContext returns a context that holds a trace ID, as the consumer span of
// platform/workers gives to Process.
func tracedContext(t *testing.T) context.Context {
	t.Helper()
	ctx, err := observability.ContextWithTraceID(context.Background(), "0123456789abcdef0123456789abcdef")
	require.NoError(t, err)
	return ctx
}

// beginTxOrDefault is the shared BeginTx of the store mocks. Without a test function it gives a
// handle that does nothing.
func beginTxOrDefault(ctx context.Context, fn func(context.Context) (context.Context, *platformdb.Tx, error)) (context.Context, *platformdb.Tx, error) {
	if fn != nil {
		return fn(ctx)
	}
	return ctx, platformdb.NewTx(func() error { return nil }, func() error { return nil }), nil
}

// mockAsyncAdapter implements AsyncPlatformAdapter on top of mockAdapter.
type mockAsyncAdapter struct {
	mockAdapter

	startPublishFn func(ctx context.Context, spec adapters.PostSpec, conn store.PlatformConnection) (json.RawMessage, bool, error)
	checkReadyFn   func(ctx context.Context, handle json.RawMessage, conn store.PlatformConnection) (bool, json.RawMessage, error)
	finalizeFn     func(ctx context.Context, spec adapters.PostSpec, handle json.RawMessage, conn store.PlatformConnection) (adapters.PlatformPostResult, error)

	startCalls    int
	checkCalls    int
	finalizeCalls int
}

func (m *mockAsyncAdapter) StartPublish(ctx context.Context, spec adapters.PostSpec, conn store.PlatformConnection) (json.RawMessage, bool, error) {
	m.startCalls++
	if m.startPublishFn != nil {
		return m.startPublishFn(ctx, spec, conn)
	}
	return json.RawMessage(`{}`), true, nil
}

func (m *mockAsyncAdapter) CheckReady(ctx context.Context, handle json.RawMessage, conn store.PlatformConnection) (bool, json.RawMessage, error) {
	m.checkCalls++
	if m.checkReadyFn != nil {
		return m.checkReadyFn(ctx, handle, conn)
	}
	return true, handle, nil
}

func (m *mockAsyncAdapter) Finalize(ctx context.Context, spec adapters.PostSpec, handle json.RawMessage, conn store.PlatformConnection) (adapters.PlatformPostResult, error) {
	m.finalizeCalls++
	if m.finalizeFn != nil {
		return m.finalizeFn(ctx, spec, handle, conn)
	}
	return adapters.PlatformPostResult{PlatformPostID: "mock-post-id", URL: "https://mock.url"}, nil
}

// mockURLSigner implements URLSigner for testing.
type mockURLSigner struct {
	signFn func(ctx context.Context, key string, ttl time.Duration) (string, error)
}

func (m *mockURLSigner) PresignGetURL(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if m.signFn != nil {
		return m.signFn(ctx, key, ttl)
	}
	return "https://presigned.example.com/" + key, nil
}

// helper
func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }
