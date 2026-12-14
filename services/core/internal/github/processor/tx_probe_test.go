package processor

import (
	"context"
	"sync/atomic"

	platformdb "meerkat/platform/db"
)

type txMarkerKey struct{}

// txProbe stands in for BeginTx in mocked-store tests. It counts the Commit and Rollback calls of
// the handle that it returns, and it marks the context so a test can tell a call that runs inside
// the transaction from a call that runs outside it.
type txProbe struct {
	commits    atomic.Int32
	rollbacks  atomic.Int32
	commitErr  error
	beginCalls atomic.Int32
}

func newTxProbe(commitErr error) *txProbe {
	return &txProbe{commitErr: commitErr}
}

// begin has the signature of the BeginTx method of the stores, for use with DoAndReturn.
func (p *txProbe) begin(ctx context.Context) (context.Context, *platformdb.Tx, error) {
	p.beginCalls.Add(1)
	tx := platformdb.NewTx(
		func() error {
			p.commits.Add(1)
			return p.commitErr
		},
		func() error {
			p.rollbacks.Add(1)
			return nil
		},
	)
	return context.WithValue(ctx, txMarkerKey{}, true), tx, nil
}

// inTx reports whether ctx came from begin.
func inTx(ctx context.Context) bool {
	marked, _ := ctx.Value(txMarkerKey{}).(bool)
	return marked
}
