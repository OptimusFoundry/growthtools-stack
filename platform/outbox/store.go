package outbox

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"meerkat/platform/db"

	"github.com/google/uuid"
)

var ErrNotFound = errors.New("not found")

type Queries struct {
	Claim, MarkPublished, MarkFailed string
}

type Store struct {
	pool *db.Pool
	q    Queries
}

func NewStore(pool *db.Pool, q Queries) *Store {
	return &Store{pool: pool, q: q}
}

func (s *Store) ClaimOutbox(ctx context.Context, claimedBy string, limit int, staleAfter time.Duration) ([]Row, error) {
	rows := make([]Row, 0)
	if err := s.pool.Q(ctx).SelectContext(ctx, &rows, s.q.Claim, claimedBy, limit, staleAfter.Seconds()); err != nil {
		return nil, fmt.Errorf("claim outbox: %w", err)
	}
	return rows, nil
}

func (s *Store) MarkOutboxPublished(ctx context.Context, id uuid.UUID) error {
	res, err := s.pool.Q(ctx).ExecContext(ctx, s.q.MarkPublished, id)
	if err != nil {
		return fmt.Errorf("mark outbox published: %w", err)
	}
	return requireRowAffected(res)
}

func (s *Store) MarkOutboxFailed(ctx context.Context, id uuid.UUID, lastError string) error {
	res, err := s.pool.Q(ctx).ExecContext(ctx, s.q.MarkFailed, id, lastError)
	if err != nil {
		return fmt.Errorf("mark outbox failed: %w", err)
	}
	return requireRowAffected(res)
}

func requireRowAffected(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
