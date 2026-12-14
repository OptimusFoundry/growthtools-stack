package store

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func countRows(t *testing.T, ctx context.Context, s *Store, query string, id uuid.UUID) int {
	t.Helper()
	var n int
	require.NoError(t, s.q(ctx).GetContext(ctx, &n, query, id))
	return n
}

const (
	sqlCountUsersByID       = `SELECT COUNT(*) FROM users WHERE id = $1`
	sqlCountAccountsByOwner = `SELECT COUNT(*) FROM accounts WHERE owner_user_id = $1`
)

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

	assert.Equal(t, 1, countRows(t, txCtx, s, sqlCountUsersByID, userID), "the writer sees its own row")
	assert.Equal(t, 0, countRows(t, ctx, s, sqlCountUsersByID, userID), "another connection does not see an open transaction")

	require.NoError(t, tx.Rollback())

	assert.Equal(t, 0, countRows(t, ctx, s, sqlCountUsersByID, userID), "the row is gone after the rollback")
	assert.Equal(t, 0, countRows(t, txCtx, s, sqlCountUsersByID, userID), "a finished transaction falls back to the pool")
}

// joinCase describes one store method that starts a transaction. prepare commits the rows that
// the method needs, and returns the call and a probe. The probe reports through ctx whether the
// effect of the call is visible.
type joinCase struct {
	name    string
	prepare func(t *testing.T, s *Store) (call func(ctx context.Context) error, effectVisible func(t *testing.T, ctx context.Context) bool)
}

func joinCases() []joinCase {
	return []joinCase{
		{
			name: "CreateUserOnEmailSignup",
			prepare: func(t *testing.T, s *Store) (func(context.Context) error, func(*testing.T, context.Context) bool) {
				var user User
				call := func(ctx context.Context) error {
					var err error
					user, err = s.CreateUserOnEmailSignup(ctx, "Join", "Email", "join-"+uuid.New().String()[:8]+"@example.com", "hashed")
					return err
				}
				visible := func(t *testing.T, ctx context.Context) bool {
					users := countRows(t, ctx, s, sqlCountUsersByID, user.ID)
					accounts := countRows(t, ctx, s, sqlCountAccountsByOwner, user.ID)
					return users == 1 && accounts == 1
				}
				return call, visible
			},
		},
		{
			name: "CreateUserOnGoogleSignIn",
			prepare: func(t *testing.T, s *Store) (func(context.Context) error, func(*testing.T, context.Context) bool) {
				var user User
				call := func(ctx context.Context) error {
					var err error
					user, err = s.CreateUserOnGoogleSignIn(ctx, "google-"+uuid.New().String()[:8],
						"join-"+uuid.New().String()[:8]+"@example.com", "Join", "Google")
					return err
				}
				visible := func(t *testing.T, ctx context.Context) bool {
					users := countRows(t, ctx, s, sqlCountUsersByID, user.ID)
					accounts := countRows(t, ctx, s, sqlCountAccountsByOwner, user.ID)
					return users == 1 && accounts == 1
				}
				return call, visible
			},
		},
		{
			name: "SoftDeleteGitHubConnection",
			prepare: func(t *testing.T, s *Store) (func(context.Context) error, func(*testing.T, context.Context) bool) {
				userID := createTestUser(t, s)
				createTestGitHubConnection(t, s, userID)
				call := func(ctx context.Context) error {
					return s.SoftDeleteGitHubConnection(ctx, userID)
				}
				visible := func(t *testing.T, ctx context.Context) bool {
					_, err := s.GetGitHubConnectionByUserID(ctx, userID)
					return errors.Is(err, ErrNotFound)
				}
				return call, visible
			},
		},
		{
			name: "UnlinkMediaFromPost",
			prepare: func(t *testing.T, s *Store) (func(context.Context) error, func(*testing.T, context.Context) bool) {
				ctx := context.Background()
				accountID := createTestAccount(t, s)
				mediaIDs := make([]uuid.UUID, 0, 2)
				for range 2 {
					m, err := s.CreateMedia(ctx, CreateMediaParams{
						AccountID:   accountID,
						Filename:    "m.png",
						ContentType: "image/png",
						S3Key:       "k/" + uuid.New().String(),
						S3URL:       "s3://b/k",
						SizeBytes:   10,
						Source:      MediaSourceUpload,
					})
					require.NoError(t, err)
					mediaIDs = append(mediaIDs, m.ID)
				}
				post, err := s.CreatePost(ctx, CreatePostParams{
					AccountID:   accountID,
					Content:     "body",
					ContentType: ContentTypeThread,
					Status:      PostStatusDraft,
					Source:      PostSourceManual,
					MediaIDs:    UUIDArray(mediaIDs),
				})
				require.NoError(t, err)
				call := func(ctx context.Context) error {
					return s.UnlinkMediaFromPost(ctx, accountID, post.ID, mediaIDs[0])
				}
				visible := func(t *testing.T, ctx context.Context) bool {
					got, err := s.GetPostByID(ctx, accountID, post.ID)
					require.NoError(t, err)
					return len(got.MediaIDs) == 1
				}
				return call, visible
			},
		},
	}
}

func TestStore_TransactionMethods_JoinCallerTransaction(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)
	ctx := context.Background()

	for _, jc := range joinCases() {
		for _, commit := range []bool{false, true} {
			name := jc.name + "/rollback by the caller undoes the change"
			if commit {
				name = jc.name + "/commit by the caller keeps the change"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				call, effectVisible := jc.prepare(t, s)

				txCtx, tx, err := s.BeginTx(ctx)
				require.NoError(t, err)
				defer func() { _ = tx.Rollback() }()

				require.NoError(t, call(txCtx))

				assert.True(t, effectVisible(t, txCtx), "the caller sees the change")
				assert.False(t, effectVisible(t, ctx), "the method did not commit the transaction of the caller")

				if commit {
					require.NoError(t, tx.Commit())
					assert.True(t, effectVisible(t, ctx), "the pool sees the change after the caller commits")
					return
				}
				require.NoError(t, tx.Rollback())
				assert.False(t, effectVisible(t, ctx), "the rollback of the caller undoes the change")
			})
		}
	}
}
