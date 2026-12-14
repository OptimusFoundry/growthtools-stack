package store

import (
	"context"

	platformdb "meerkat/platform/db"
)

// q returns the transaction that ctx carries, or else the pool.
func (s *Store) q(ctx context.Context) platformdb.Queryer {
	return s.pool.Q(ctx)
}

// BeginTx leases a transaction and returns a context that carries it. The caller ends it with
// Commit or Rollback. If ctx already carries a transaction, the returned handle joins it, and
// only the original caller commits.
func (s *Store) BeginTx(ctx context.Context) (context.Context, *platformdb.Tx, error) {
	return s.pool.BeginTx(ctx)
}
