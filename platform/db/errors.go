package db

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// IsLockTimeout reports whether err is a Postgres lock_timeout (55P03).
func IsLockTimeout(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "55P03"
}

// IsDeadlock reports whether err is a Postgres deadlock (40P01).
func IsDeadlock(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40P01"
}
