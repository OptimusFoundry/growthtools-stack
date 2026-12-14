package txlint

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/require"
)

func parseSource(t *testing.T, name, src string) map[string]*ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	require.NoError(t, err)
	return map[string]*ast.File{name: f}
}

func TestCheckerFlagsViolations(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		src       string
		wantNames int
		wantDefer string
		wantGo    string
	}{
		{
			name: "clean shape passes",
			src: `package p
func f(ctx context.Context) error {
	ctx, tx, err := s.BeginTx(ctx)
	if err != nil { return err }
	defer tx.Rollback()
	if err := tx.Commit(); err != nil { return err }
	go func() { use(ctx) }()
	return nil
}`,
		},
		{
			name: "missing deferred rollback",
			src: `package p
func f(ctx context.Context) error {
	ctx, tx, err := s.BeginTx(ctx)
	if err != nil { return err }
	return tx.Commit()
}`,
			wantDefer: "not followed by defer tx.Rollback()",
		},
		{
			name: "rollback deferred on the wrong handle",
			src: `package p
func f(ctx context.Context) error {
	ctx, tx, err := s.BeginTx(ctx)
	if err != nil { return err }
	defer other.Rollback()
	return tx.Commit()
}`,
			wantDefer: "not followed by defer tx.Rollback()",
		},
		{
			name: "handle discarded",
			src: `package p
func f(ctx context.Context) error {
	ctx, _, err := s.BeginTx(ctx)
	return err
}`,
			wantDefer: "handle is discarded",
		},
		{
			name: "goroutine uses the open transaction context",
			src: `package p
func f(ctx context.Context) error {
	ctx, tx, err := s.BeginTx(ctx)
	if err != nil { return err }
	defer tx.Rollback()
	go func() { use(ctx) }()
	return tx.Commit()
}`,
			wantGo: "go statement started while the transaction is open",
		},
		{
			name: "goroutine on WithoutTx is fine",
			src: `package p
func f(ctx context.Context) error {
	ctx, tx, err := s.BeginTx(ctx)
	if err != nil { return err }
	defer tx.Rollback()
	go func(c context.Context) { use(c) }(db.WithoutTx(ctx))
	return tx.Commit()
}`,
		},
		{
			name: "after-commit hook run before commit keeps the open context",
			src: `package p
func f(ctx context.Context) error {
	ctx, tx, err := s.BeginTx(ctx)
	if err != nil { return err }
	defer tx.Rollback()
	afterCommit(ctx)
	return tx.Commit()
}`,
			wantGo: "afterCommit runs while the transaction is open",
		},
		{
			name: "helper that hands the tx up is exempt but its caller is checked",
			src: `package p
func helper(ctx context.Context) (context.Context, *db.Tx, error) {
	ctx, tx, err := s.BeginTx(ctx)
	if err != nil { return ctx, nil, err }
	return ctx, tx, nil
}
func caller(ctx context.Context) error {
	ctx, tx, err := helper(ctx)
	if err != nil { return err }
	return tx.Commit()
}`,
			wantDefer: "helper is not followed by defer tx.Rollback()",
		},
		{
			name: "InTx name is forbidden",
			src: `package p
type S interface { InTx(ctx context.Context, fn func(context.Context) error) error }`,
			wantNames: 2,
		},
		{
			name: "gomock expectation is not a lease",
			src: `package p
func f() {
	s.EXPECT().BeginTx(gomock.Any()).DoAndReturn(storetest.Begin)
}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := parseSource(t, "internal/x/x.go", tc.src)
			defers, goroutines := checkTransactions(files, nil, "meerkat/platform/db")
			names := checkNoTxParametersOrCallbacks(files, nil)
			require.Len(t, names, tc.wantNames)
			if tc.wantDefer == "" {
				require.Empty(t, defers)
			} else {
				require.Len(t, defers, 1)
				require.Contains(t, defers[0], tc.wantDefer)
			}
			if tc.wantGo == "" {
				require.Empty(t, goroutines)
			} else {
				require.Len(t, goroutines, 1)
				require.Contains(t, goroutines[0], tc.wantGo)
			}
		})
	}
}
