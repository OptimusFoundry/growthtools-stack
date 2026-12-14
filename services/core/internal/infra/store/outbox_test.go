package store

import (
	"context"
	"testing"
	"time"

	"meerkat/platform/outbox"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

const testOutboxTopic = "meerkat.test"

type outboxSeed struct {
	Attempts  int
	ClaimedAt *time.Time
	ClaimedBy *uuid.UUID
	Published bool
	CreatedAt time.Time
	Key       string
	Topic     string
}

func seedOutboxRow(t *testing.T, s *Store, accountID uuid.UUID, seed outboxSeed) uuid.UUID {
	t.Helper()
	if seed.CreatedAt.IsZero() {
		seed.CreatedAt = time.Now().UTC()
	}
	if seed.Key == "" {
		seed.Key = uuid.NewString()
	}
	if seed.Topic == "" {
		seed.Topic = testOutboxTopic
	}
	var publishedAt *time.Time
	if seed.Published {
		now := time.Now().UTC()
		publishedAt = &now
	}
	var id uuid.UUID
	err := s.GetDB().Get(&id, `
		INSERT INTO outbox (account_id, topic, key, type, payload, attempts, claimed_at, claimed_by, published_at, created_at, trace_id)
		VALUES ($1, $8, $9, 'test.event', '{}', $2, $3, $4, $5, $6, $7)
		RETURNING id`,
		accountID, seed.Attempts, seed.ClaimedAt, seed.ClaimedBy, publishedAt, seed.CreatedAt, b3bTraceID(), seed.Topic, seed.Key)
	if err != nil {
		t.Fatalf("seed outbox row: %v", err)
	}
	return id
}

func getOutboxRow(t *testing.T, s *Store, id uuid.UUID) outbox.Row {
	t.Helper()
	var row outbox.Row
	require.NoError(t, s.GetDB().Get(&row, `
		SELECT id, account_id, topic, key, type, payload, headers, attempts, last_error,
			claimed_at, claimed_by, published_at, created_at, trace_id
		FROM outbox WHERE id = $1`, id))
	return row
}

func countOutboxByID(t *testing.T, s *Store, id uuid.UUID) int {
	t.Helper()
	var n int
	require.NoError(t, s.GetDB().Get(&n, `SELECT COUNT(*) FROM outbox WHERE id = $1`, id))
	return n
}

// The claim has no account filter, so a claim test starts by retiring every pending row.
func drainOutbox(t *testing.T, s *Store) {
	t.Helper()
	_, err := s.GetDB().Exec(`UPDATE outbox SET published_at = CURRENT_TIMESTAMP WHERE published_at IS NULL`)
	require.NoError(t, err)
}

func outboxRowIDs(rows []outbox.Row) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

func agoPtr(d time.Duration) *time.Time {
	ts := time.Now().UTC().Add(-d)
	return &ts
}

func TestStore_NewOutboxStore(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}
	s := SetupTestStore(t)

	tests := []struct {
		name string
	}{
		{name: "returns a platform outbox store"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.NotNil(t, s.NewOutboxStore())
			assert.NotEmpty(t, OutboxQueries.Claim)
			assert.NotEmpty(t, OutboxQueries.MarkPublished)
			assert.NotEmpty(t, OutboxQueries.MarkFailed)
		})
	}
}

func TestStore_InsertOutbox(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}
	s := SetupTestStore(t)

	tests := []struct {
		name string
		call func(t *testing.T, accountID uuid.UUID)
	}{
		{
			name: "inserts an unclaimed unpublished row stamped with the context trace id",
			call: func(t *testing.T, accountID uuid.UUID) {
				ctx := newTracedContext(t)
				params := InsertOutboxParams{
					AccountID: accountID, Topic: testOutboxTopic, Key: accountID.String(), Type: "test.event",
					Payload: JSONB{"run_id": "r1"}, Headers: JSONB{"h": "v"},
				}

				got, err := s.InsertOutbox(ctx, params)

				require.NoError(t, err)
				assert.NotEqual(t, uuid.Nil, got.ID)
				assert.Equal(t, accountID, got.AccountID)
				assert.Equal(t, params.Topic, got.Topic)
				assert.Equal(t, params.Key, got.Key)
				assert.Equal(t, params.Type, got.Type)
				assert.Equal(t, "r1", got.Payload["run_id"])
				assert.Equal(t, "v", got.Headers["h"])
				assert.Equal(t, 0, got.Attempts)
				assert.Nil(t, got.LastError)
				assert.Nil(t, got.ClaimedAt)
				assert.Nil(t, got.PublishedAt)
				assert.Equal(t, trace.SpanContextFromContext(ctx).TraceID().String(), got.TraceID)

				stored := getOutboxRow(t, s, got.ID)
				assert.Equal(t, got.TraceID, stored.TraceID)
				assert.Equal(t, "r1", stored.Payload["run_id"])
			},
		},
		{
			name: "wraps the foreign key violation of an unknown account",
			call: func(t *testing.T, _ uuid.UUID) {
				_, err := s.InsertOutbox(newTracedContext(t), InsertOutboxParams{
					AccountID: uuid.New(), Topic: testOutboxTopic, Key: "k", Type: "test.event",
				})

				require.ErrorContains(t, err, "insert outbox")
				var pgErr *pgconn.PgError
				require.ErrorAs(t, err, &pgErr)
				assert.Equal(t, "23503", pgErr.Code)
			},
		},
		{
			name: "defaults nil payload and headers to empty objects",
			call: func(t *testing.T, accountID uuid.UUID) {
				got, err := s.InsertOutbox(newTracedContext(t), InsertOutboxParams{
					AccountID: accountID, Topic: testOutboxTopic, Key: "k", Type: "test.event",
				})

				require.NoError(t, err)
				assert.Empty(t, got.Payload)
				assert.Empty(t, got.Headers)
				assert.Equal(t, 1, countOutboxByID(t, s, got.ID))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.call(t, createTestAccount(t, s))
		})
	}
}

func TestStore_InsertOutbox_MissingTraceID(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}
	s := SetupTestStore(t)

	tests := []struct {
		name string
		ctx  context.Context
	}{
		{name: "returns ErrMissingTraceID for a context with no trace", ctx: context.Background()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			accountID := createTestAccount(t, s)
			key := "missing-trace-" + uuid.NewString()[:8]

			_, err := s.InsertOutbox(tt.ctx, InsertOutboxParams{
				AccountID: accountID, Topic: testOutboxTopic, Key: key, Type: "test.event",
			})

			require.ErrorIs(t, err, ErrMissingTraceID)
			var n int
			require.NoError(t, s.GetDB().Get(&n, `SELECT COUNT(*) FROM outbox WHERE account_id = $1`, accountID))
			assert.Equal(t, 0, n)
		})
	}
}

// Serial: the test listens on the global ChannelOutbox, and a parallel insert would wake it.
func TestStore_InsertOutbox_RollbackLeavesNoRow(t *testing.T) {
	t.Setenv("OUTBOX_TEST_SERIAL", "1") // Setenv forbids t.Parallel(), so this test stays serial
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}
	s := SetupTestStore(t)

	tests := []struct {
		name     string
		commit   bool
		wantRows int
		wantWake bool
	}{
		{name: "a rolled back transaction leaves no row and no wake", commit: false, wantRows: 0, wantWake: false},
		{name: "a committed transaction keeps the row and wakes the listener", commit: true, wantRows: 1, wantWake: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			accountID := createTestAccount(t, s)
			listener := startNotifyListener(t, s, ChannelOutbox)
			listener.requireWake(t)

			err := runInTx(newTracedContext(t), s, tt.commit, func(ctx context.Context) error {
				_, err := s.InsertOutbox(ctx, InsertOutboxParams{
					AccountID: accountID, Topic: testOutboxTopic, Key: accountID.String(), Type: "test.event",
					Payload: JSONB{"run_id": "r1"},
				})
				return err
			})

			require.NoError(t, err)
			var n int
			require.NoError(t, s.GetDB().Get(&n, `SELECT COUNT(*) FROM outbox WHERE account_id = $1`, accountID))
			assert.Equal(t, tt.wantRows, n)
			if tt.wantWake {
				listener.requireWake(t)
				return
			}
			listener.requireNoWake(t)
		})
	}
}

// Serial: the claim has no account filter, so parallel tests would lose their rows to it.
func TestStore_ClaimOutbox(t *testing.T) {
	t.Setenv("OUTBOX_TEST_SERIAL", "1") // Setenv forbids t.Parallel(), so this test stays serial
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}
	s := SetupTestStore(t)
	other := uuid.New()
	t0 := time.Now().UTC().Add(-10 * time.Minute)
	t1 := time.Now().UTC().Add(-5 * time.Minute)
	t2 := time.Now().UTC().Add(-4 * time.Minute)

	tests := []struct {
		name    string
		limit   int
		inOrder bool
		setup   func(t *testing.T, accountA, accountB uuid.UUID) []uuid.UUID
	}{
		{
			name: "claims the oldest unsent rows of two accounts first", limit: 2, inOrder: true,
			setup: func(t *testing.T, accountA, accountB uuid.UUID) []uuid.UUID {
				oldest := seedOutboxRow(t, s, accountA, outboxSeed{CreatedAt: t0})
				middle := seedOutboxRow(t, s, accountB, outboxSeed{CreatedAt: t1})
				seedOutboxRow(t, s, accountA, outboxSeed{CreatedAt: t2})
				return []uuid.UUID{oldest, middle}
			},
		},
		{
			name:  "skips a published row",
			limit: 10,
			setup: func(t *testing.T, accountA, accountB uuid.UUID) []uuid.UUID {
				seedOutboxRow(t, s, accountA, outboxSeed{Published: true})
				pending := seedOutboxRow(t, s, accountB, outboxSeed{})
				return []uuid.UUID{pending}
			},
		},
		{
			name:  "skips a row with a fresh claim",
			limit: 10,
			setup: func(t *testing.T, accountA, accountB uuid.UUID) []uuid.UUID {
				seedOutboxRow(t, s, accountA, outboxSeed{ClaimedAt: agoPtr(time.Second), ClaimedBy: &other})
				return []uuid.UUID{}
			},
		},
		{
			name:  "takes a stale claim again",
			limit: 10,
			setup: func(t *testing.T, accountA, accountB uuid.UUID) []uuid.UUID {
				stale := seedOutboxRow(t, s, accountA, outboxSeed{ClaimedAt: agoPtr(10 * time.Minute), ClaimedBy: &other})
				return []uuid.UUID{stale}
			},
		},
		{
			name:  "skips a failed row that is still inside its backoff",
			limit: 10,
			setup: func(t *testing.T, accountA, accountB uuid.UUID) []uuid.UUID {
				seedOutboxRow(t, s, accountA, outboxSeed{Attempts: 1, ClaimedAt: agoPtr(time.Second)})
				return []uuid.UUID{}
			},
		},
		{
			name:  "claims a failed row again once its backoff has passed",
			limit: 10,
			setup: func(t *testing.T, accountA, accountB uuid.UUID) []uuid.UUID {
				failed := seedOutboxRow(t, s, accountA, outboxSeed{Attempts: 1, ClaimedAt: agoPtr(time.Minute)})
				return []uuid.UUID{failed}
			},
		},
		{
			name:  "caps the backoff of a failed row at the stale limit",
			limit: 10,
			setup: func(t *testing.T, accountA, accountB uuid.UUID) []uuid.UUID {
				seedOutboxRow(t, s, accountA, outboxSeed{Attempts: 10, ClaimedAt: agoPtr(2 * time.Minute)})
				capped := seedOutboxRow(t, s, accountB, outboxSeed{Attempts: 10, ClaimedAt: agoPtr(6 * time.Minute)})
				return []uuid.UUID{capped}
			},
		},
		{
			name:  "claims only the head of each topic and key",
			limit: 10,
			setup: func(t *testing.T, accountA, accountB uuid.UUID) []uuid.UUID {
				head := seedOutboxRow(t, s, accountA, outboxSeed{Key: "a", CreatedAt: t0})
				seedOutboxRow(t, s, accountA, outboxSeed{Key: "a", CreatedAt: t1})
				otherKey := seedOutboxRow(t, s, accountB, outboxSeed{Key: "b", CreatedAt: t0})
				return []uuid.UUID{head, otherKey}
			},
		},
		{
			name:  "returns an empty slice when nothing is pending",
			limit: 10,
			setup: func(t *testing.T, accountA, accountB uuid.UUID) []uuid.UUID {
				return []uuid.UUID{}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			drainOutbox(t, s)
			accountA := createTestAccount(t, s)
			accountB := createTestAccount(t, s)
			want := tt.setup(t, accountA, accountB)
			claimer := uuid.New()
			before := time.Now().UTC().Add(-time.Second)

			got, err := outbox.NewStore(s.pool, OutboxQueries).ClaimOutbox(context.Background(), claimer.String(), tt.limit, 5*time.Minute)

			require.NoError(t, err)
			require.NotNil(t, got)
			if tt.inOrder {
				assert.Equal(t, want, outboxRowIDs(got))
			} else {
				assert.ElementsMatch(t, want, outboxRowIDs(got))
			}
			for _, row := range got {
				require.NotNil(t, row.ClaimedBy)
				assert.Equal(t, claimer, *row.ClaimedBy)
				require.NotNil(t, row.ClaimedAt)
				assert.True(t, row.ClaimedAt.After(before), "claimed_at is stamped now")
				assert.Nil(t, row.PublishedAt)
				assert.Len(t, row.TraceID, 32)
			}
		})
	}
}

func TestStore_MarkOutboxFailed(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}
	s := SetupTestStore(t)

	tests := []struct {
		name      string
		attempts  int
		lastError string
		unknownID bool
		wantErr   error
	}{
		{name: "counts the attempt, records the error and releases the claim", attempts: 0, lastError: "kafka: broker down"},
		{name: "increments from the existing attempt count", attempts: 4, lastError: "again"},
		{name: "returns ErrNotFound for an unknown id", unknownID: true, lastError: "x", wantErr: outbox.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			accountID := createTestAccount(t, s)
			id := uuid.New()
			var before outbox.Row
			if !tt.unknownID {
				claimer := uuid.New()
				id = seedOutboxRow(t, s, accountID, outboxSeed{Attempts: tt.attempts, ClaimedAt: agoPtr(time.Minute), ClaimedBy: &claimer})
				before = getOutboxRow(t, s, id)
			}

			err := outbox.NewStore(s.pool, OutboxQueries).MarkOutboxFailed(context.Background(), id, tt.lastError)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			after := getOutboxRow(t, s, id)
			assert.Equal(t, tt.attempts+1, after.Attempts)
			require.NotNil(t, after.LastError)
			assert.Equal(t, tt.lastError, *after.LastError)
			assert.Nil(t, after.ClaimedBy)
			require.NotNil(t, after.ClaimedAt)
			assert.True(t, after.ClaimedAt.After(*before.ClaimedAt), "claimed_at restarts the backoff clock")
			assert.Nil(t, after.PublishedAt)
		})
	}
}

func TestStore_MarkOutboxPublished(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}
	s := SetupTestStore(t)

	tests := []struct {
		name      string
		unknownID bool
		repeat    bool
		wantErr   error
	}{
		{name: "stamps published_at and keeps the other columns"},
		{name: "returns ErrNotFound for an unknown id", unknownID: true, wantErr: outbox.ErrNotFound},
		{name: "returns ErrNotFound on a second call", repeat: true, wantErr: outbox.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			accountID := createTestAccount(t, s)
			ctx := context.Background()
			store := outbox.NewStore(s.pool, OutboxQueries)
			id := uuid.New()
			var before outbox.Row
			if !tt.unknownID {
				claimer := uuid.New()
				id = seedOutboxRow(t, s, accountID, outboxSeed{Attempts: 1, ClaimedAt: agoPtr(time.Second), ClaimedBy: &claimer})
				before = getOutboxRow(t, s, id)
			}
			if tt.repeat {
				require.NoError(t, store.MarkOutboxPublished(ctx, id))
			}

			err := store.MarkOutboxPublished(ctx, id)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			after := getOutboxRow(t, s, id)
			require.NotNil(t, after.PublishedAt)
			assert.WithinDuration(t, time.Now(), *after.PublishedAt, time.Minute)
			assert.Equal(t, before.TraceID, after.TraceID)
			assert.Equal(t, before.Attempts, after.Attempts)
			assert.Equal(t, before.ClaimedBy, after.ClaimedBy)
		})
	}
}
