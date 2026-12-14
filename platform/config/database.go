package config

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
)

type PoolSize struct {
	MaxOpen, MaxIdle int
}

// Database holds database connection settings
type Database struct {
	Host     string
	Port     string
	Username string
	Password string
	Name     string

	HandlerPool PoolSize
	WorkerPool  PoolSize
}

// ConnectionString returns a PostgreSQL connection string
func (c *Database) ConnectionString() string {
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s",
		c.Username, c.Password, c.Host, c.Port, c.Name)
}

// ReadOnlyConnectionString is ConnectionString with every session defaulting to read-only. The
// credentials are escaped, so reserved characters in them cannot alter the URL.
func (c *Database) ReadOnlyConnectionString() string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.Username, c.Password),
		Host:   net.JoinHostPort(c.Host, c.Port),
		Path:   "/" + c.Name,
	}
	q := u.Query()
	q.Set("default_transaction_read_only", "on")
	u.RawQuery = q.Encode()
	return u.String()
}

// LoadDatabase reads the connection settings and both pool sizes.
func LoadDatabase(handlerDefault, workerDefault PoolSize) (Database, error) {
	var db Database
	var err error
	if db.Host, err = RequireEnv("DB_HOST"); err != nil {
		return Database{}, err
	}
	if db.Port, err = RequireEnv("DB_PORT"); err != nil {
		return Database{}, err
	}
	if db.Username, err = RequireEnv("DB_USERNAME"); err != nil {
		return Database{}, err
	}
	if db.Password, err = RequireEnv("DB_PASSWORD"); err != nil {
		return Database{}, err
	}
	if db.Name, err = RequireEnv("DB_NAME"); err != nil {
		return Database{}, err
	}
	if db.HandlerPool, err = resolvePool(handlerDefault, "DB_HANDLER_POOL_MAX", "DB_HANDLER_POOL_IDLE"); err != nil {
		return Database{}, err
	}
	if db.WorkerPool, err = resolvePool(workerDefault, "DB_WORKER_POOL_MAX", "DB_WORKER_POOL_IDLE"); err != nil {
		return Database{}, err
	}
	return db, nil
}

func resolvePool(def PoolSize, maxKey, idleKey string) (PoolSize, error) {
	p := def
	var err error
	if p.MaxOpen, err = strconv.Atoi(GetEnvWithDefault(maxKey, strconv.Itoa(def.MaxOpen))); err != nil || p.MaxOpen < 1 {
		return PoolSize{}, fmt.Errorf("%s must be a positive integer", maxKey)
	}
	if p.MaxIdle, err = strconv.Atoi(GetEnvWithDefault(idleKey, strconv.Itoa(def.MaxIdle))); err != nil || p.MaxIdle < 0 {
		return PoolSize{}, fmt.Errorf("%s must be a non-negative integer", idleKey)
	}
	if p.MaxIdle > p.MaxOpen {
		return PoolSize{}, fmt.Errorf("%s (%d) must not exceed %s (%d)", idleKey, p.MaxIdle, maxKey, p.MaxOpen)
	}
	return p, nil
}
