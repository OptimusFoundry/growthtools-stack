// Package db is the Postgres pool and the transaction that travels in the context.
package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

type Queryer interface {
	sqlx.ExtContext
	GetContext(ctx context.Context, dest any, query string, args ...any) error
	SelectContext(ctx context.Context, dest any, query string, args ...any) error
}

// PoolConfig configures connection-pool limits for a Pool.
type PoolConfig struct {
	MaxOpen     int
	MaxIdle     int
	MaxLifetime time.Duration
}

// Pool is the Postgres connection pool.
type Pool struct {
	db *sqlx.DB
}

// Open parses dsn and opens a pool with the given limits.
func Open(dsn string, cfg PoolConfig) (*Pool, error) {
	conn, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	return OpenConfig(conn, cfg), nil
}

func OpenConfig(conn *pgx.ConnConfig, cfg PoolConfig) *Pool {
	conn.BuildContextWatcherHandler = func(pc *pgconn.PgConn) ctxwatch.Handler {
		return newCancelFlagHandler(pc)
	}
	connector := stdlib.GetConnector(*conn, stdlib.OptionResetSession(discardCancelledConn))

	db := sqlx.NewDb(sql.OpenDB(connector), "pgx")
	db.SetMaxOpenConns(cfg.MaxOpen)
	db.SetMaxIdleConns(cfg.MaxIdle)
	db.SetConnMaxLifetime(cfg.MaxLifetime)
	return &Pool{db: db}
}

// GetDB returns the underlying database connection (useful for tests)
func (p *Pool) GetDB() *sqlx.DB {
	return p.db
}

// cancelFlagHandler matches pgconn.DeadlineContextWatcherHandler but records that
// the context fired. pgx's background reader can leave a stale i/o timeout queued
// after a cancelled query, which fails the next query on that connection, so the
// pool must discard it.
type cancelFlagHandler struct {
	conn      *pgconn.PgConn
	cancelled atomic.Bool
}

func newCancelFlagHandler(pc *pgconn.PgConn) *cancelFlagHandler {
	h := &cancelFlagHandler{conn: pc}
	pc.CustomData()[cancelledKey] = func() bool { return h.cancelled.Load() }
	return h
}

func (h *cancelFlagHandler) HandleCancel(context.Context) {
	h.cancelled.Store(true)
	_ = h.conn.Conn().SetDeadline(time.Now())
}

func (h *cancelFlagHandler) HandleUnwatchAfterCancel() {
	_ = h.conn.Conn().SetDeadline(time.Time{})
}

const cancelledKey = "cancelled"

func discardCancelledConn(_ context.Context, c *pgx.Conn) error {
	if cancelled, ok := c.PgConn().CustomData()[cancelledKey].(func() bool); ok && cancelled() {
		return driver.ErrBadConn
	}
	return nil
}
