package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedSentOutboxRow inserts a sent row with a chosen published_at.
func seedSentOutboxRow(t *testing.T, s *Store, accountID uuid.UUID, publishedAt time.Time) uuid.UUID {
	t.Helper()
	id := seedOutboxRow(t, s, accountID, outboxSeed{})
	_, err := s.GetDB().Exec(`UPDATE outbox SET published_at = $2 WHERE id = $1`, id, publishedAt)
	require.NoError(t, err)
	return id
}

func TestStore_PurgePublishedOutboxBatch(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}
	s := SetupTestStore(t)

	tests := []struct {
		name string
	}{
		{name: "deletes old sent rows of every account and keeps newer sent rows and unsent rows"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			accountA := createTestAccount(t, s)
			accountB := createTestAccount(t, s)
			cutoff := time.Now().UTC().Add(-time.Hour)
			old := cutoff.Add(-time.Hour)
			recent := time.Now().UTC()
			claimer := uuid.New()

			oldSentA := seedSentOutboxRow(t, s, accountA, old)
			oldSentB := seedSentOutboxRow(t, s, accountB, old)
			newSent := seedSentOutboxRow(t, s, accountA, recent)
			oldUnsent := seedOutboxRow(t, s, accountA, outboxSeed{CreatedAt: old})
			oldClaimedUnsent := seedOutboxRow(t, s, accountB, outboxSeed{CreatedAt: old, ClaimedAt: agoPtr(2 * time.Hour), ClaimedBy: &claimer})

			deleted, err := s.PurgePublishedOutboxBatch(context.Background(), cutoff, 1000)

			require.NoError(t, err)
			assert.GreaterOrEqual(t, deleted, int64(2))
			assert.Equal(t, 0, countOutboxByID(t, s, oldSentA))
			assert.Equal(t, 0, countOutboxByID(t, s, oldSentB))
			assert.Equal(t, 1, countOutboxByID(t, s, newSent))
			assert.Equal(t, 1, countOutboxByID(t, s, oldUnsent))
			assert.Equal(t, 1, countOutboxByID(t, s, oldClaimedUnsent))
		})
	}
}

// Serial: the batch is global, so a parallel purge would delete the rows that this test counts.
// The test works in a window in the year 2000 and empties it first.
func TestStore_PurgePublishedOutboxBatch_BatchSize(t *testing.T) {
	t.Setenv("OUTBOX_TEST_SERIAL", "1") // Setenv forbids t.Parallel(), so this test stays serial
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}
	s := SetupTestStore(t)

	tests := []struct {
		name string
	}{
		{name: "deletes at most the batch size and rejects a size below one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cutoff := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
			_, err := s.PurgePublishedOutboxBatch(context.Background(), cutoff, 100000)
			require.NoError(t, err)

			accountID := createTestAccount(t, s)
			ids := make([]uuid.UUID, 0, 5)
			for range 5 {
				ids = append(ids, seedSentOutboxRow(t, s, accountID, cutoff.Add(-time.Hour)))
			}

			deleted, err := s.PurgePublishedOutboxBatch(context.Background(), cutoff, 2)

			require.NoError(t, err)
			assert.Equal(t, int64(2), deleted)
			remaining := 0
			for _, id := range ids {
				remaining += countOutboxByID(t, s, id)
			}
			assert.Equal(t, 3, remaining, "own rows left after one batch of two")

			deleted, err = s.PurgePublishedOutboxBatch(context.Background(), cutoff, 0)

			require.ErrorContains(t, err, "batch size")
			assert.Equal(t, int64(0), deleted)
		})
	}
}
