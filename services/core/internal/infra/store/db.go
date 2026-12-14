package store

import (
	"errors"
	"log"
	platformdb "meerkat/platform/db"
	"meerkat/platform/observability"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

var ErrNotFound = errors.New("not found")

var ErrMissingTraceID = errors.New("missing trace id")

// Store keeps both handles to one pool: db for tests and raw access, pool for the
// context-aware queries that join a transaction.
type Store struct {
	db     *sqlx.DB
	pool   *platformdb.Pool
	logger *observability.Logger
	dsn    string
}

// HandlerPool is the pool limit of the HTTP handlers.
var HandlerPool = platformdb.PoolConfig{MaxOpen: 25, MaxIdle: 5, MaxLifetime: 5 * time.Minute}

func New(connectionString string, logger *observability.Logger) (Store, error) {
	return NewWithPool(connectionString, HandlerPool, logger)
}

func NewWithPool(connectionString string, cfg platformdb.PoolConfig, logger *observability.Logger) (Store, error) {
	pool, err := platformdb.Open(connectionString, cfg)
	if err != nil {
		log.Fatal(err)
		return Store{}, err
	}

	return Store{db: pool.GetDB(), pool: pool, logger: logger, dsn: connectionString}, nil
}

// GetDB returns the underlying database connection (useful for tests)
func (s *Store) GetDB() *sqlx.DB {
	return s.db
}

// CalendarStatusRow is one GROUP BY row from the status-breakdown query.
// Day is returned as a plain date string YYYY-MM-DD from PostgreSQL.
type CalendarStatusRow struct {
	Day              string `db:"day"`
	StatusDraft      int    `db:"cnt_draft"`
	StatusScheduled  int    `db:"cnt_scheduled"`
	StatusPublishing int    `db:"cnt_publishing"`
	StatusPublished  int    `db:"cnt_published"`
	StatusFailed     int    `db:"cnt_failed"`
	StatusPartial    int    `db:"cnt_partially_published"`
}

// CalendarPlatformRow is one GROUP BY row from the platform-breakdown query.
type CalendarPlatformRow struct {
	Day      string `db:"day"`
	Platform string `db:"platform"`
	Count    int    `db:"cnt"`
}

// CalendarParams carries the account + year + month for both calendar queries.
type CalendarParams struct {
	AccountID uuid.UUID
	Year      int
	Month     int // 1-based: January = 1
}
