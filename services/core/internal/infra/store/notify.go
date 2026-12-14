package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"meerkat/platform/observability"

	"github.com/jackc/pgx/v5"
)

const ChannelOutbox = "meerkat_outbox"

const (
	listenBackoffMin  = 250 * time.Millisecond
	listenBackoffMax  = 30 * time.Second
	listenProbeEvery  = 30 * time.Second
	listenProbeLimit  = 5 * time.Second
	listenCloseLimit  = 2 * time.Second
	listenAppNameFmt  = "meerkat-listen-%s"
	errEmptyChannel   = "notify channel must not be empty"
	notifyQuery       = `SELECT pg_notify($1, '')`
	listenQueryFormat = "LISTEN %s"
)

type Listener struct {
	dsn     string
	channel string
	logger  *observability.Logger
}

// Inside a transaction the notification is delivered on commit, so listeners never wake for a rolled-back change.
func (s *Store) Notify(ctx context.Context, channel string) error {
	if channel == "" {
		return errors.New(errEmptyChannel)
	}
	if _, err := s.q(ctx).ExecContext(ctx, notifyQuery, channel); err != nil {
		return fmt.Errorf("notify %q: %w", channel, err)
	}
	return nil
}

func (s *Store) NewListener(channel string) *Listener {
	return &Listener{dsn: s.dsn, channel: channel, logger: s.logger}
}

// Listen owns a dedicated connection rather than a pooled one: a pooled
// connection would return to the pool still LISTENing and be recycled by MaxLifetime.
func (l *Listener) Listen(ctx context.Context, wake func()) error {
	if l.channel == "" {
		return errors.New(errEmptyChannel)
	}
	if l.dsn == "" {
		return errors.New("listen: dsn must not be empty")
	}
	cfg, err := pgx.ParseConfig(l.dsn)
	if err != nil {
		return fmt.Errorf("parse listen dsn: %w", err)
	}
	cfg.RuntimeParams["application_name"] = fmt.Sprintf(listenAppNameFmt, l.channel)

	backoff := listenBackoffMin
	for {
		conn, err := l.connect(ctx, cfg)
		if err == nil {
			backoff = listenBackoffMin
			wake()
			err = l.serve(ctx, conn, wake)
			closeListenConn(conn)
		}
		if ctx.Err() != nil {
			return nil
		}

		l.warn(ctx, "listener connection lost, reconnecting", err, backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, listenBackoffMax)
	}
}

func (l *Listener) connect(ctx context.Context, cfg *pgx.ConnConfig) (*pgx.Conn, error) {
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if _, err := conn.Exec(ctx, fmt.Sprintf(listenQueryFormat, pgx.Identifier{l.channel}.Sanitize())); err != nil {
		closeListenConn(conn)
		return nil, fmt.Errorf("listen %q: %w", l.channel, err)
	}
	return conn, nil
}

func (l *Listener) serve(ctx context.Context, conn *pgx.Conn, wake func()) error {
	for {
		waitCtx, cancel := context.WithTimeout(ctx, listenProbeEvery)
		_, err := conn.WaitForNotification(waitCtx)
		timedOut := waitCtx.Err() != nil
		cancel()
		if err == nil {
			wake()
			continue
		}
		if ctx.Err() != nil {
			return nil
		}
		if !timedOut {
			return fmt.Errorf("wait for notification: %w", err)
		}

		pingCtx, pingCancel := context.WithTimeout(ctx, listenProbeLimit)
		pingErr := conn.Ping(pingCtx)
		pingCancel()
		if pingErr != nil {
			return fmt.Errorf("probe: %w", pingErr)
		}
	}
}

func closeListenConn(conn *pgx.Conn) {
	closeCtx, cancel := context.WithTimeout(context.Background(), listenCloseLimit)
	defer cancel()
	_ = conn.Close(closeCtx)
}

func (l *Listener) warn(ctx context.Context, msg string, err error, backoff time.Duration) {
	if l.logger == nil {
		return
	}
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "channel", Value: l.channel},
		observability.Field{Key: "error", Value: fmt.Sprint(err)},
		observability.Field{Key: "retry_in", Value: backoff.String()},
	)
	l.logger.Warn(ctx, msg)
}
