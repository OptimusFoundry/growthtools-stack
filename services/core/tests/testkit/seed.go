//go:build integration

package testkit

import (
	"context"
	"fmt"
	"testing"
	"time"

	"meerkat/services/core/internal/infra/store"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// SeedUser is a user with one account and a JWT that the test server accepts.
type SeedUser struct {
	UserID    uuid.UUID
	AccountID uuid.UUID
	Token     string
}

// PostOpts sets the fields of a seeded post. An empty field takes a default.
type PostOpts struct {
	Content     string
	ContentType string
	Status      string
	Source      string
}

func newJWT(t testing.TB, secret string, userID, accountID uuid.UUID) string {
	t.Helper()
	now := time.Now()
	claims := jwt.MapClaims{
		"sub":        userID.String(),
		"account_id": accountID.String(),
		"auth_type":  "email",
		"iss":        "base-server",
		"aud":        "base-server",
		"exp":        now.Add(time.Hour).Unix(),
		"iat":        now.Unix(),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	require.NoError(t, err)
	return signed
}

// SeedUserWithAccount creates a user and an account, and removes both at cleanup.
// The outbox rows of the account go with it, because the foreign key cascades.
func SeedUserWithAccount(t testing.TB, s *store.Store, jwtSecret string) SeedUser {
	t.Helper()
	ctx := context.Background()

	userID := uuid.New()
	_, err := s.GetDB().ExecContext(ctx,
		`INSERT INTO users (id, first_name, last_name, stripe_customer_id) VALUES ($1, $2, $3, $4)`,
		userID, "Test", "User-"+userID.String()[:8], "")
	require.NoError(t, err)

	authID := uuid.New()
	_, err = s.GetDB().ExecContext(ctx,
		`INSERT INTO user_auth (id, user_id, auth_type) VALUES ($1, $2, $3)`,
		authID, userID, "email")
	require.NoError(t, err)

	hashed, err := bcrypt.GenerateFromPassword([]byte("TestPass1!"), bcrypt.MinCost)
	require.NoError(t, err)
	email := fmt.Sprintf("user-%s@test.example.com", userID.String()[:8])
	_, err = s.GetDB().ExecContext(ctx,
		`INSERT INTO email_auth (auth_id, email, hashed_password) VALUES ($1, $2, $3)`,
		authID, email, string(hashed))
	require.NoError(t, err)

	account, err := s.CreateAccount(ctx, store.CreateAccountParams{
		Name:        "Test Account " + userID.String()[:8],
		Slug:        "test-" + userID.String()[:8],
		OwnerUserID: userID,
		Plan:        "free",
	})
	require.NoError(t, err)

	t.Cleanup(func() {
		bg := context.Background()
		_, _ = s.GetDB().ExecContext(bg, `DELETE FROM accounts WHERE id = $1`, account.ID)
		_, _ = s.GetDB().ExecContext(bg, `DELETE FROM email_auth WHERE auth_id = $1`, authID)
		_, _ = s.GetDB().ExecContext(bg, `DELETE FROM user_auth WHERE id = $1`, authID)
		_, _ = s.GetDB().ExecContext(bg, `DELETE FROM users WHERE id = $1`, userID)
	})

	return SeedUser{UserID: userID, AccountID: account.ID, Token: newJWT(t, jwtSecret, userID, account.ID)}
}

// SeedPost creates a post for accountID and removes it at cleanup.
func SeedPost(t testing.TB, s *store.Store, accountID uuid.UUID, opts PostOpts) store.Post {
	t.Helper()
	if opts.Content == "" {
		opts.Content = "test content"
	}
	if opts.ContentType == "" {
		opts.ContentType = "text"
	}
	if opts.Status == "" {
		opts.Status = "draft"
	}
	if opts.Source == "" {
		opts.Source = "manual"
	}

	post, err := s.CreatePost(context.Background(), store.CreatePostParams{
		AccountID:   accountID,
		Content:     opts.Content,
		ContentType: opts.ContentType,
		Status:      opts.Status,
		Source:      opts.Source,
		Tags:        store.StringArray{},
		MediaIDs:    store.UUIDArray{},
	})
	require.NoError(t, err)

	t.Cleanup(func() {
		_, _ = s.GetDB().ExecContext(context.Background(), `DELETE FROM posts WHERE id = $1`, post.ID)
	})
	return post
}

// SeedPlatformConnection creates a platform connection with accessToken and removes it at cleanup.
func SeedPlatformConnection(t testing.TB, s *store.Store, accountID uuid.UUID, platform, accessToken string) store.PlatformConnection {
	t.Helper()
	conn, err := s.CreatePlatformConnection(context.Background(), store.CreatePlatformConnectionParams{
		AccountID:      accountID,
		Platform:       platform,
		PlatformUserID: "test-user-" + uuid.New().String()[:8],
		AccessToken:    accessToken,
		Scopes:         store.StringArray{},
	})
	require.NoError(t, err)

	t.Cleanup(func() {
		_, _ = s.GetDB().ExecContext(context.Background(), `DELETE FROM platform_connections WHERE id = $1`, conn.ID)
	})
	return conn
}
