package txlint

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	platformtxlint "meerkat/platform/txlint"

	"github.com/stretchr/testify/require"
)

var scanRoots = []string{"internal", "tests"}

// Files that use the older rollback shape and that this card does not own.
var exemptFiles = []string{
	"internal/infra/store/tx.go",
	"internal/infra/store/oauth.go",
	"internal/infra/store/github_connection.go",
	"internal/infra/store/emailauth.go",
	"internal/infra/store/post.go",
	"internal/infra/store/tx_test.go",
	"internal/infra/store/post_test.go",
	"internal/infra/store/platform_post_test.go",
	"internal/infra/store/test_helpers_test.go",
}

func coreRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	require.NoError(t, err)
	return filepath.Clean(filepath.Join(wd, "..", "..", ".."))
}

var (
	reportOnce      sync.Once
	cachedReport    platformtxlint.Report
	cachedReportErr error
)

func report(t *testing.T) platformtxlint.Report {
	t.Helper()
	root := coreRoot(t)
	reportOnce.Do(func() {
		cachedReport, cachedReportErr = platformtxlint.Check(platformtxlint.Config{
			Root:      root,
			ScanRoots: scanRoots,
			Skip:      []string{"internal/infra/txlint/txlint_test.go"},
			Exempt:    exemptFiles,
			TxPackage: "meerkat/platform/db",
		})
	})
	require.NoError(t, cachedReportErr)
	return cachedReport
}

func TestNoTransactionParametersOrCallbackHelpers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		pick func(platformtxlint.Report) []string
	}{
		{"no function takes a transaction or a callback helper", func(r platformtxlint.Report) []string { return r.Names }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Empty(t, tt.pick(report(t)), "the transaction travels in the context; lease it with BeginTx")
		})
	}
}

func TestEveryBeginTxIsFollowedByDeferredRollback(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		pick func(platformtxlint.Report) []string
	}{
		{"each BeginTx has a deferred rollback", func(r platformtxlint.Report) []string { return r.Defers }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Empty(t, tt.pick(report(t)), "write defer tx.Rollback() right after the err check")
		})
	}
}

func TestGoroutinesStartedInsideATransactionUseWithoutTx(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		pick func(platformtxlint.Report) []string
	}{
		{"no goroutine in a transaction uses its transaction", func(r platformtxlint.Report) []string { return r.Goroutines }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Empty(t, tt.pick(report(t)), "work that outlives the transaction must run on db.WithoutTx(ctx)")
		})
	}
}
