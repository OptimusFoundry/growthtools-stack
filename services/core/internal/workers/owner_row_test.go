package workers

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/platform/adapters"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ownerEvent holds the ids that an event carries.
type ownerEvent struct {
	accountID      uuid.UUID
	postID         uuid.UUID
	platformPostID uuid.UUID
	platform       string
}

func newOwnerEvent() ownerEvent {
	return ownerEvent{accountID: uuid.New(), postID: uuid.New(), platformPostID: uuid.New(), platform: "x"}
}

// ownerOutcome is what one worker returned, and how many reads or writes of the
// claim phase it made after the owner read.
type ownerOutcome struct {
	err    error
	claims int
}

type ownerRead = func(context.Context, uuid.UUID) (store.PlatformPostOwner, error)

// processWithOwnerRead runs the worker of the given kind with one owner read.
func processWithOwnerRead(t *testing.T, workerKind string, event ownerEvent, read ownerRead) ownerOutcome {
	t.Helper()

	logger := observability.NewLogger()
	registry := adapters.NewAdapterRegistry(map[string]adapters.PlatformAdapter{"x": &mockAsyncAdapter{}})
	var outcome ownerOutcome

	switch workerKind {
	case "media uploader":
		asyncStore := &mockAsyncStore{}
		asyncStore.getPlatformPostOwner = read
		asyncStore.transitionPlatformPost = func(context.Context, store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
			outcome.claims++
			return store.PlatformPost{}, false, nil
		}
		worker := NewMediaUploadWorker(asyncStore, &mockOutboxWriter{}, registry, &mockTokenRefresher{}, logger)
		envelope := envelopeOf(t, "platform.publish.requested", event.accountID, asyncEvent{
			PlatformPostID: event.platformPostID, PostID: event.postID, AccountID: event.accountID,
		})
		outcome.err = worker.Process(tracedContext(t), envelope)
	case "finalizer":
		asyncStore := &mockAsyncStore{}
		asyncStore.getPlatformPostOwner = read
		asyncStore.transitionPlatformPost = func(context.Context, store.TransitionPlatformPostParams) (store.PlatformPost, bool, error) {
			outcome.claims++
			return store.PlatformPost{}, false, nil
		}
		worker := NewFinalizerWorker(asyncStore, registry, &mockTokenRefresher{}, logger)
		envelope := envelopeOf(t, "platform.publish.ready", event.accountID, asyncEvent{
			PlatformPostID: event.platformPostID, PostID: event.postID, AccountID: event.accountID,
		})
		outcome.err = worker.Process(tracedContext(t), envelope)
	case "analytics":
		analyticsStore := &mockAnalyticsStore{}
		analyticsStore.getPlatformPostOwner = read
		analyticsStore.getPlatformPostByID = func(context.Context, uuid.UUID) (store.PlatformPost, error) {
			outcome.claims++
			return store.PlatformPost{}, store.ErrNotFound
		}
		worker := NewAnalyticsWorker(analyticsStore, registry, &mockTokenRefresher{}, logger)
		envelope := envelopeOf(t, "analytics.collect", event.accountID, AnalyticsCollectEvent{
			AccountID: event.accountID, PlatformPostID: event.platformPostID, Platform: event.platform,
		})
		outcome.err = worker.Process(tracedContext(t), envelope)
	default:
		t.Fatalf("unknown worker kind %q", workerKind)
	}
	return outcome
}

func TestMediaUploader_OwnerMismatchIsMalformed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		mutate func(row *store.PlatformPostOwner)
	}{
		{name: "the row belongs to another account", mutate: func(row *store.PlatformPostOwner) { row.AccountID = uuid.New() }},
		{name: "the row belongs to another post", mutate: func(row *store.PlatformPostOwner) { row.PostID = uuid.New() }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			event := newOwnerEvent()
			row := store.PlatformPostOwner{AccountID: event.accountID, PostID: event.postID, Platform: event.platform}
			tt.mutate(&row)

			outcome := processWithOwnerRead(t, "media uploader", event, func(context.Context, uuid.UUID) (store.PlatformPostOwner, error) {
				return row, nil
			})

			require.ErrorIs(t, outcome.err, consume.ErrMalformed)
			assert.Zero(t, outcome.claims, "no claim")
		})
	}
}

func TestFinalizer_OwnerMismatchIsMalformed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		mutate func(row *store.PlatformPostOwner)
	}{
		{name: "the row belongs to another account", mutate: func(row *store.PlatformPostOwner) { row.AccountID = uuid.New() }},
		{name: "the row belongs to another post", mutate: func(row *store.PlatformPostOwner) { row.PostID = uuid.New() }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			event := newOwnerEvent()
			row := store.PlatformPostOwner{AccountID: event.accountID, PostID: event.postID, Platform: event.platform}
			tt.mutate(&row)

			outcome := processWithOwnerRead(t, "finalizer", event, func(context.Context, uuid.UUID) (store.PlatformPostOwner, error) {
				return row, nil
			})

			require.ErrorIs(t, outcome.err, consume.ErrMalformed)
			assert.Zero(t, outcome.claims, "no claim")
		})
	}
}

func TestAnalytics_OwnerOrPlatformMismatchIsMalformed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		mutate func(row *store.PlatformPostOwner)
	}{
		{name: "the row belongs to another account", mutate: func(row *store.PlatformPostOwner) { row.AccountID = uuid.New() }},
		{name: "the row has another platform", mutate: func(row *store.PlatformPostOwner) { row.Platform = "linkedin" }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			event := newOwnerEvent()
			row := store.PlatformPostOwner{AccountID: event.accountID, PostID: event.postID, Platform: event.platform}
			tt.mutate(&row)

			outcome := processWithOwnerRead(t, "analytics", event, func(context.Context, uuid.UUID) (store.PlatformPostOwner, error) {
				return row, nil
			})

			require.ErrorIs(t, outcome.err, consume.ErrMalformed)
			assert.Zero(t, outcome.claims, "no platform post load")
		})
	}
}

func TestWorkers_NoRowIsMalformed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		workerKind string
	}{
		{name: "media uploader finds no row", workerKind: "media uploader"},
		{name: "finalizer finds no row", workerKind: "finalizer"},
		{name: "analytics finds no row", workerKind: "analytics"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			outcome := processWithOwnerRead(t, tt.workerKind, newOwnerEvent(), func(context.Context, uuid.UUID) (store.PlatformPostOwner, error) {
				return store.PlatformPostOwner{}, fmt.Errorf("get owner: %w", store.ErrNotFound)
			})

			require.ErrorIs(t, outcome.err, consume.ErrMalformed)
			assert.False(t, errors.Is(outcome.err, consume.ErrAlreadyDone))
			assert.Zero(t, outcome.claims, "no claim")
		})
	}
}

func TestWorkers_ReadErrorIsOrdinary(t *testing.T) {
	t.Parallel()

	errOwnerRead := errors.New("owner read failed")
	tests := []struct {
		name       string
		workerKind string
	}{
		{name: "media uploader returns a database error for a retry", workerKind: "media uploader"},
		{name: "finalizer returns a database error for a retry", workerKind: "finalizer"},
		{name: "analytics returns a database error for a retry", workerKind: "analytics"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			outcome := processWithOwnerRead(t, tt.workerKind, newOwnerEvent(), func(context.Context, uuid.UUID) (store.PlatformPostOwner, error) {
				return store.PlatformPostOwner{}, errOwnerRead
			})

			require.ErrorIs(t, outcome.err, errOwnerRead)
			assert.False(t, errors.Is(outcome.err, consume.ErrMalformed))
			assert.False(t, errors.Is(outcome.err, consume.ErrAlreadyDone))
			assert.Zero(t, outcome.claims, "no claim")
		})
	}
}
