package store

import (
	"context"
	"fmt"
	"time"
)

const purgePublishedOutboxBatchSQL = `
	WITH victims AS (
		SELECT o.id
		FROM outbox o
		WHERE o.published_at IS NOT NULL AND o.published_at < $1
		ORDER BY o.id
		LIMIT $2
		FOR UPDATE OF o SKIP LOCKED
	)
	DELETE FROM outbox o
	USING victims v
	WHERE o.id = v.id AND o.published_at IS NOT NULL AND o.published_at < $1`

// PurgePublishedOutboxBatch deletes sent rows for all accounts, so it never matches an unsent row.
func (s *Store) PurgePublishedOutboxBatch(ctx context.Context, cutoff time.Time, batchSize int) (int64, error) {
	if batchSize < 1 {
		return 0, fmt.Errorf("purge outbox: batch size must be at least 1, got %d", batchSize)
	}
	res, err := s.q(ctx).ExecContext(ctx, purgePublishedOutboxBatchSQL, cutoff, batchSize)
	if err != nil {
		return 0, fmt.Errorf("purge outbox: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("purge outbox rows affected: %w", err)
	}
	return n, nil
}
