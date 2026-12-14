package store

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sqlCountUsersByID = `SELECT COUNT(*) FROM users WHERE id = $1`

func countUsers(t *testing.T, s *Store, ctx context.Context, id uuid.UUID) int {
	t.Helper()
	var n int
	require.NoError(t, s.q(ctx).GetContext(ctx, &n, sqlCountUsersByID, id))
	return n
}

func TestStore_BeginTx_RollbackDiscardsRow(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)
	ctx := context.Background()

	userID := uuid.New()
	txCtx, tx, err := s.BeginTx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	_, err = s.q(txCtx).ExecContext(txCtx,
		`INSERT INTO users (id, first_name, last_name, stripe_customer_id) VALUES ($1, $2, $3, $4)`,
		userID, "Tx", "Rollback", "")
	require.NoError(t, err)

	assert.Equal(t, 1, countUsers(t, s, txCtx, userID), "the writer sees its own row")
	assert.Equal(t, 0, countUsers(t, s, ctx, userID), "another connection does not see an open transaction")

	require.NoError(t, tx.Rollback())

	assert.Equal(t, 0, countUsers(t, s, ctx, userID), "the row is gone after the rollback")
	assert.Equal(t, 0, countUsers(t, s, txCtx, userID), "a finished transaction falls back to the pool")
}

func TestStore_CreateUserOnEmailSignup_JoinsCallerTransaction(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)
	ctx := context.Background()

	txCtx, tx, err := s.BeginTx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	email := "join-" + uuid.New().String()[:8] + "@example.com"
	user, err := s.CreateUserOnEmailSignup(txCtx, "Join", "Caller", email, "hashed")
	require.NoError(t, err)

	assert.Equal(t, 1, countUsers(t, s, txCtx, user.ID), "the caller sees the user")
	assert.Equal(t, 0, countUsers(t, s, ctx, user.ID), "the method did not commit the caller's transaction")

	require.NoError(t, tx.Rollback())

	assert.Equal(t, 0, countUsers(t, s, ctx, user.ID), "the rollback of the caller removes the rows")
}
