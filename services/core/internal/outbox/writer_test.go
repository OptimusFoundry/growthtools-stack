package outbox

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	platformdb "meerkat/platform/db"
	"meerkat/platform/observability"
	platformoutbox "meerkat/platform/outbox"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
)

// callLog records the order of store and transaction calls. Sub-tests use one each.
type callLog struct {
	mu    sync.Mutex
	calls []string
}

func (l *callLog) add(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, name)
}

func (l *callLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.calls...)
}

func (l *callLog) tx() *platformdb.Tx {
	return platformdb.NewTx(
		func() error { l.add("commit"); return nil },
		func() error { l.add("rollback"); return nil },
	)
}

type ctxMarkerKey struct{}

func TestWriter_Insert(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()

	tests := []struct {
		name      string
		events    []Event
		wantCalls []string
		wantTypes []string
		wantKeys  []string
	}{
		{
			name: "inserts one row with the data object as payload, then commits",
			events: []Event{
				{AccountID: accountID, Topic: topics.PostPublish, Type: "post.publish", Key: "post-1", Payload: map[string]any{"post_id": "post-1"}},
			},
			wantCalls: []string{"begin", "insert", "commit"},
			wantTypes: []string{"post.publish"},
			wantKeys:  []string{"post-1"},
		},
		{
			name: "inserts several events in order inside one transaction",
			events: []Event{
				{AccountID: accountID, Topic: topics.PostPublish, Type: "first.type", Key: "k1", Payload: map[string]any{"n": "1"}},
				{AccountID: accountID, Topic: topics.AnalyticsCollect, Type: "second.type", Key: "k2", Payload: map[string]any{"n": "2"}},
			},
			wantCalls: []string{"begin", "insert", "insert", "commit"},
			wantTypes: []string{"first.type", "second.type"},
			wantKeys:  []string{"k1", "k2"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			log := &callLog{}
			var gotParams []store.InsertOutboxParams
			ctrl := gomock.NewController(t)
			mockStore := NewMockWriterStore(ctrl)
			mockStore.EXPECT().BeginTx(gomock.Any()).DoAndReturn(func(ctx context.Context) (context.Context, *platformdb.Tx, error) {
				log.add("begin")
				return ctx, log.tx(), nil
			})
			mockStore.EXPECT().InsertOutbox(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, p store.InsertOutboxParams) (platformoutbox.Row, error) {
				log.add("insert")
				gotParams = append(gotParams, p)
				return platformoutbox.Row{}, nil
			}).Times(len(tt.events))

			w := NewWriter(mockStore, observability.NewLogger())
			err := w.Insert(context.Background(), tt.events...)

			require.NoError(t, err)
			assert.Equal(t, tt.wantCalls, log.snapshot())
			require.Len(t, gotParams, len(tt.events))
			for i, p := range gotParams {
				assert.Equal(t, tt.events[i].AccountID, p.AccountID)
				assert.Equal(t, tt.events[i].Topic, p.Topic)
				assert.Equal(t, tt.wantTypes[i], p.Type)
				assert.Equal(t, tt.wantKeys[i], p.Key)
				assert.Equal(t, store.JSONB(tt.events[i].Payload.(map[string]any)), p.Payload)
			}
		})
	}
}

func TestWriter_Insert_NoEvents(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		events []Event
	}{
		{name: "returns nil and calls no store method when there are no events", events: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockWriterStore(ctrl)

			err := NewWriter(mockStore, observability.NewLogger()).Insert(context.Background(), tt.events...)

			require.NoError(t, err)
		})
	}
}

func TestWriter_Insert_Checks(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()

	tests := []struct {
		name         string
		event        Event
		wantIs       error
		wantContains string
		wantTooLarge bool
	}{
		{
			name:   "returns ErrMissingAccountID for a nil account id",
			event:  Event{Topic: topics.PostPublish, Type: "post.publish", Payload: map[string]any{}},
			wantIs: ErrMissingAccountID,
		},
		{
			name:   "checks the account id before the topic",
			event:  Event{Topic: "nope", Type: "post.publish", Payload: map[string]any{}},
			wantIs: ErrMissingAccountID,
		},
		{
			name:         "returns the unknown topic error for a topic outside topics.All",
			event:        Event{AccountID: accountID, Topic: "nope", Type: "post.publish", Payload: map[string]any{}},
			wantContains: `unknown outbox topic "nope"`,
		},
		{
			name:  "returns an error for a payload that is an array",
			event: Event{AccountID: accountID, Topic: topics.PostPublish, Type: "post.publish", Payload: []string{"a"}},
		},
		{
			name: "returns EventTooLargeError for an event over the limit",
			event: Event{AccountID: accountID, Topic: topics.PostPublish, Type: "post.publish",
				Payload: map[string]any{"blob": strings.Repeat("a", MaxEventBytes)}},
			wantIs:       ErrEventTooLarge,
			wantTooLarge: true,
		},
		{
			name: "counts Go escapes in full when it measures the size",
			event: Event{AccountID: accountID, Topic: topics.PostPublish, Type: "post.publish",
				Payload: map[string]any{"blob": strings.Repeat("<", 200_000)}},
			wantIs:       ErrEventTooLarge,
			wantTooLarge: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockWriterStore(ctrl)

			err := NewWriter(mockStore, observability.NewLogger()).Insert(context.Background(), tt.event)

			require.Error(t, err)
			require.NotErrorIs(t, err, ErrNotImplemented)
			if tt.wantIs != nil {
				require.ErrorIs(t, err, tt.wantIs)
			} else {
				assert.NotErrorIs(t, err, ErrMissingAccountID)
				assert.NotErrorIs(t, err, ErrEventTooLarge)
			}
			if tt.wantContains != "" {
				assert.ErrorContains(t, err, tt.wantContains)
			}
			if tt.wantTooLarge {
				var tooLarge *EventTooLargeError
				require.ErrorAs(t, err, &tooLarge)
				assert.Equal(t, MaxEventBytes, tooLarge.Limit)
				assert.Greater(t, tooLarge.Size, MaxEventBytes)
				assert.Equal(t, tt.event.Topic, tooLarge.Topic)
				assert.Equal(t, tt.event.Type, tooLarge.Type)
			}
		})
	}
}

func TestEventTooLargeError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      *EventTooLargeError
		wantText string
	}{
		{
			name:     "formats the type, size and limit and matches ErrEventTooLarge",
			err:      &EventTooLargeError{Topic: topics.PostPublish, Type: "post.publish", Size: 1_000_001, Limit: MaxEventBytes},
			wantText: "outbox event too large: post.publish is 1000001 bytes, limit 1000000",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.wantText, tt.err.Error())
			assert.ErrorIs(t, tt.err, ErrEventTooLarge)
		})
	}
}

func TestWriter_Insert_CheckedBeforeFirstCall(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()

	tests := []struct {
		name   string
		events []Event
	}{
		{
			name: "checks the second event before it inserts the first",
			events: []Event{
				{AccountID: accountID, Topic: topics.PostPublish, Type: "first.type", Payload: map[string]any{"a": "b"}},
				{AccountID: accountID, Topic: topics.PostPublish, Type: "second.type",
					Payload: map[string]any{"blob": strings.Repeat("a", MaxEventBytes)}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockWriterStore(ctrl) // no EXPECT: any store call fails the test

			err := NewWriter(mockStore, observability.NewLogger()).Insert(context.Background(), tt.events...)

			require.ErrorIs(t, err, ErrEventTooLarge)
		})
	}
}

func TestWriter_Insert_FailedInsertRollsBack(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()
	errBoom := errors.New("boom")

	tests := []struct {
		name      string
		events    []Event
		wantCalls []string
	}{
		{
			name: "returns the store error of the second insert and rolls back",
			events: []Event{
				{AccountID: accountID, Topic: topics.PostPublish, Type: "first.type", Payload: map[string]any{}},
				{AccountID: accountID, Topic: topics.PostPublish, Type: "second.type", Payload: map[string]any{}},
			},
			wantCalls: []string{"begin", "insert", "insert", "rollback"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			log := &callLog{}
			ctrl := gomock.NewController(t)
			mockStore := NewMockWriterStore(ctrl)
			mockStore.EXPECT().BeginTx(gomock.Any()).DoAndReturn(func(ctx context.Context) (context.Context, *platformdb.Tx, error) {
				log.add("begin")
				return ctx, log.tx(), nil
			})
			calls := 0
			mockStore.EXPECT().InsertOutbox(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, store.InsertOutboxParams) (platformoutbox.Row, error) {
				log.add("insert")
				calls++
				if calls == 2 {
					return platformoutbox.Row{}, errBoom
				}
				return platformoutbox.Row{}, nil
			}).Times(2)

			err := NewWriter(mockStore, observability.NewLogger()).Insert(context.Background(), tt.events...)

			require.ErrorIs(t, err, errBoom)
			assert.Equal(t, tt.wantCalls, log.snapshot())
		})
	}
}

func TestWriter_Insert_JoinsOpenTransaction(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()

	tests := []struct {
		name  string
		event Event
	}{
		{
			name:  "inserts with the context that BeginTx returned",
			event: Event{AccountID: accountID, Topic: topics.PostPublish, Type: "post.publish", Payload: map[string]any{}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// platformdb.Tx has no exported way to build a joined handle, so this case asserts the
			// context hand-off only. The no-op Commit and Rollback of a joined handle belong to
			// platform/db.
			marker := uuid.New()
			ctrl := gomock.NewController(t)
			mockStore := NewMockWriterStore(ctrl)
			mockStore.EXPECT().BeginTx(gomock.Any()).DoAndReturn(func(ctx context.Context) (context.Context, *platformdb.Tx, error) {
				return context.WithValue(ctx, ctxMarkerKey{}, marker), platformdb.NewTx(
					func() error { return nil },
					func() error { return nil },
				), nil
			})
			mockStore.EXPECT().InsertOutbox(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _ store.InsertOutboxParams) (platformoutbox.Row, error) {
				assert.Equal(t, marker, ctx.Value(ctxMarkerKey{}))
				return platformoutbox.Row{}, nil
			})

			err := NewWriter(mockStore, observability.NewLogger()).Insert(context.Background(), tt.event)

			require.NoError(t, err)
		})
	}
}

func TestWriter_Insert_EmptyKey(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()

	tests := []struct {
		name    string
		event   Event
		wantKey string
	}{
		{
			name:    "uses the account id string when the key is empty",
			event:   Event{AccountID: accountID, Topic: topics.PostPublish, Type: "post.publish", Payload: map[string]any{"a": "b"}},
			wantKey: accountID.String(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			log := &callLog{}
			ctrl := gomock.NewController(t)
			mockStore := NewMockWriterStore(ctrl)
			mockStore.EXPECT().BeginTx(gomock.Any()).DoAndReturn(func(ctx context.Context) (context.Context, *platformdb.Tx, error) {
				return ctx, log.tx(), nil
			})
			mockStore.EXPECT().InsertOutbox(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, p store.InsertOutboxParams) (platformoutbox.Row, error) {
				assert.Equal(t, tt.wantKey, p.Key)
				return platformoutbox.Row{}, nil
			})

			err := NewWriter(mockStore, observability.NewLogger()).Insert(context.Background(), tt.event)

			require.NoError(t, err)
		})
	}
}

func TestWriter_Insert_MissingTraceID(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()

	tests := []struct {
		name      string
		event     Event
		wantCalls []string
	}{
		{
			name:      "returns ErrMissingTraceID and rolls back",
			event:     Event{AccountID: accountID, Topic: topics.PostPublish, Type: "post.publish", Payload: map[string]any{}},
			wantCalls: []string{"begin", "rollback"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			log := &callLog{}
			ctrl := gomock.NewController(t)
			mockStore := NewMockWriterStore(ctrl)
			mockStore.EXPECT().BeginTx(gomock.Any()).DoAndReturn(func(ctx context.Context) (context.Context, *platformdb.Tx, error) {
				log.add("begin")
				return ctx, log.tx(), nil
			})
			mockStore.EXPECT().InsertOutbox(gomock.Any(), gomock.Any()).Return(platformoutbox.Row{}, store.ErrMissingTraceID)

			err := NewWriter(mockStore, observability.NewLogger()).Insert(context.Background(), tt.event)

			require.ErrorIs(t, err, store.ErrMissingTraceID)
			assert.Equal(t, tt.wantCalls, log.snapshot())
		})
	}
}

func TestWriter_Insert_BeginTxError(t *testing.T) {
	t.Parallel()

	errBegin := errors.New("begin failed")

	tests := []struct {
		name  string
		event Event
	}{
		{
			name:  "returns the BeginTx error and inserts no row",
			event: Event{AccountID: uuid.New(), Topic: topics.PostPublish, Type: "post.publish", Payload: map[string]any{}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockWriterStore(ctrl) // no InsertOutbox EXPECT: a call fails the test
			mockStore.EXPECT().BeginTx(gomock.Any()).Return(nil, nil, errBegin)

			err := NewWriter(mockStore, observability.NewLogger()).Insert(context.Background(), tt.event)

			require.ErrorIs(t, err, errBegin)
		})
	}
}

func TestWriter_Insert_CommitError(t *testing.T) {
	t.Parallel()

	errCommit := errors.New("commit failed")

	tests := []struct {
		name  string
		event Event
	}{
		{
			name:  "returns the commit error",
			event: Event{AccountID: uuid.New(), Topic: topics.PostPublish, Type: "post.publish", Payload: map[string]any{}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockWriterStore(ctrl)
			mockStore.EXPECT().BeginTx(gomock.Any()).DoAndReturn(func(ctx context.Context) (context.Context, *platformdb.Tx, error) {
				return ctx, platformdb.NewTx(
					func() error { return errCommit },
					func() error { return nil },
				), nil
			})
			mockStore.EXPECT().InsertOutbox(gomock.Any(), gomock.Any()).Return(platformoutbox.Row{}, nil)

			err := NewWriter(mockStore, observability.NewLogger()).Insert(context.Background(), tt.event)

			require.ErrorIs(t, err, errCommit)
		})
	}
}
