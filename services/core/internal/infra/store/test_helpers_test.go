package store

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"meerkat/platform/observability"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

// SetupTestStore creates a Store connected to the test PostgreSQL database.
// Reads DB_* vars from env (see env.test).
func SetupTestStore(t *testing.T) *Store {
	t.Helper()

	host := envOrDefault("DB_HOST", "localhost")
	port := os.Getenv("DB_PORT")
	if port == "" {
		t.Fatal("DB_PORT is not set (source env.test or run via `make test`)")
	}
	user := envOrDefault("DB_USERNAME", "base_user")
	pass := envOrDefault("DB_PASSWORD", "base_password")
	name := envOrDefault("DB_NAME", "base_db")

	connStr := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable", user, pass, host, port, name)
	logger := observability.NewLogger()

	s, err := New(connStr, logger)
	if err != nil {
		t.Fatalf("failed to create test store: %v", err)
	}

	t.Cleanup(func() {
		s.db.Close()
	})

	return &s
}

// createTestAccount inserts a user and account into the database for use by tests
// that require an account_id foreign key. Returns the account ID.
func createTestAccount(t *testing.T, s *Store) uuid.UUID {
	t.Helper()

	ctx := context.Background()
	userID := uuid.New()

	// Insert a minimal user row
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, first_name, last_name, stripe_customer_id) VALUES ($1, $2, $3, $4)`,
		userID, "Test", "User", "")
	if err != nil {
		t.Fatalf("failed to create test user: %v", err)
	}

	account, err := s.CreateAccount(ctx, CreateAccountParams{
		Name:        fmt.Sprintf("test-account-%s", uuid.New().String()[:8]),
		Slug:        fmt.Sprintf("test-slug-%s", uuid.New().String()[:8]),
		OwnerUserID: userID,
		Plan:        AccountPlanFree,
	})
	if err != nil {
		t.Fatalf("failed to create test account: %v", err)
	}

	return account.ID
}

// b3bTraceID returns 32 lowercase hex characters, the form of the outbox trace_id check.
func b3bTraceID() string {
	return strings.ReplaceAll(uuid.NewString(), "-", "")
}

// newTracedContext returns a context with a random valid span context. It sets no global provider.
func newTracedContext(t *testing.T) context.Context {
	t.Helper()
	traceID, err := trace.TraceIDFromHex(b3bTraceID())
	require.NoError(t, err)
	spanID, err := trace.SpanIDFromHex(b3bTraceID()[:16])
	require.NoError(t, err)
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled})
	return trace.ContextWithSpanContext(context.Background(), sc)
}

// runInTx runs fn in a transaction, and commits or rolls back as commit says.
func runInTx(ctx context.Context, s *Store, commit bool, fn func(ctx context.Context) error) error {
	txCtx, tx, err := s.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(txCtx); err != nil {
		return err
	}
	if !commit {
		return tx.Rollback()
	}
	return tx.Commit()
}

func envOrDefault(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}

func strPtr(s string) *string {
	return &s
}

func intPtr(i int) *int {
	return &i
}
