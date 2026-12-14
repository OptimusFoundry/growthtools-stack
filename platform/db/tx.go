package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/jmoiron/sqlx"
)

var ErrTxRequired = errors.New("transaction required")

type txCtxKey struct{}

// Tx is a leased transaction. The store opens it; the caller commits or rolls it back.
// Once it is finished, store methods that read it from the context fall back to the pool.
type Tx struct {
	db       *sqlx.Tx
	commit   func() error
	rollback func() error
	finished atomic.Bool
	joined   bool
}

// NewTx builds a handle that is not backed by a database transaction, so mocked-store tests can
// observe which of Commit or Rollback the caller chose.
func NewTx(commit, rollback func() error) *Tx {
	return &Tx{commit: commit, rollback: rollback}
}

func (t *Tx) Commit() error {
	if t.joined {
		return nil
	}
	if !t.finished.CompareAndSwap(false, true) {
		return fmt.Errorf("commit tx: %w", sql.ErrTxDone)
	}
	if err := t.commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// Rollback after Commit or a second Rollback returns nil, so `defer tx.Rollback()` is always safe.
func (t *Tx) Rollback() error {
	if t.joined || !t.finished.CompareAndSwap(false, true) {
		return nil
	}
	return t.rollback()
}

// TxFromContext returns the open transaction carried by ctx, if any.
func TxFromContext(ctx context.Context) (Queryer, bool) {
	tx, _ := ctx.Value(txCtxKey{}).(*Tx)
	if tx == nil || tx.db == nil || tx.finished.Load() {
		return nil, false
	}
	return tx.db, true
}

// Q returns the transaction in ctx if one is open, else the pool.
func (p *Pool) Q(ctx context.Context) Queryer {
	if tx, ok := TxFromContext(ctx); ok {
		return tx
	}
	return p.db
}

// MustTx returns the transaction in ctx, or ErrTxRequired if none is open.
func (p *Pool) MustTx(ctx context.Context) (Queryer, error) {
	if tx, ok := TxFromContext(ctx); ok {
		return tx, nil
	}
	return nil, ErrTxRequired
}

// BeginTx leases a transaction and returns a context that carries it. The caller must end it with
// Commit or Rollback; the store never does. On a context whose transaction is still open, it
// returns the same context and a joined handle whose Commit and Rollback do nothing.
func (p *Pool) BeginTx(ctx context.Context) (context.Context, *Tx, error) {
	if _, ok := TxFromContext(ctx); ok {
		return ctx, &Tx{joined: true}, nil
	}
	sqlTx, err := p.db.BeginTxx(ctx, nil)
	if err != nil {
		return ctx, nil, fmt.Errorf("begin tx: %w", err)
	}
	tx := &Tx{db: sqlTx, commit: sqlTx.Commit, rollback: sqlTx.Rollback}
	return context.WithValue(ctx, txCtxKey{}, tx), tx, nil
}

// WithoutTx stores a typed nil so an outer transaction is shadowed, not merely hidden.
// Use it for goroutines started while a transaction is open.
func WithoutTx(ctx context.Context) context.Context {
	return context.WithValue(ctx, txCtxKey{}, (*Tx)(nil))
}
