package store

import (
	"context"
	"fmt"

	"meerkat/platform/observability"
	"meerkat/platform/outbox"

	"github.com/google/uuid"
)

const outboxColumns = `id, account_id, topic, key, type, payload, headers, attempts, last_error,
	claimed_at, claimed_by, published_at, created_at, trace_id`

// clock_timestamp(), not the transaction-start default, so rows from one transaction keep insert order.
const insertOutboxSQL = `
	INSERT INTO outbox (account_id, topic, key, type, payload, headers, trace_id, created_at)
	VALUES ($1, $2, $3, $4, COALESCE($5::jsonb, '{}'::jsonb), COALESCE($6::jsonb, '{}'::jsonb), $7, clock_timestamp())
	RETURNING ` + outboxColumns

// A failed row (claimed_by cleared, attempts > 0) waits LEAST(5s * 2^attempts, staleAfter)
// before it is claimed again; the exponent is clamped so power() cannot overflow.
// RETURNING does not preserve order, hence the outer ORDER BY.
const claimOutboxSQL = `
	WITH due AS (
		SELECT o.id FROM outbox o
		WHERE o.published_at IS NULL
			AND (
				(o.claimed_by IS NULL AND (
					o.claimed_at IS NULL
					OR (o.attempts > 0 AND o.claimed_at < CURRENT_TIMESTAMP
						- make_interval(secs => LEAST(5 * power(2, LEAST(o.attempts, 30)), $3::float8)))
				))
				OR (o.claimed_by IS NOT NULL
					AND o.claimed_at < CURRENT_TIMESTAMP - make_interval(secs => $3::float8))
			)
			AND NOT EXISTS (
				SELECT 1 FROM outbox older
				WHERE older.topic = o.topic AND older.key = o.key
					AND older.published_at IS NULL
					AND (older.created_at < o.created_at
						OR (older.created_at = o.created_at AND older.id < o.id))
			)
		ORDER BY o.created_at, o.id
		LIMIT $2
		FOR UPDATE OF o SKIP LOCKED
	), claimed AS (
		UPDATE outbox o SET claimed_at = CURRENT_TIMESTAMP, claimed_by = $1::uuid
		FROM due WHERE o.id = due.id
		RETURNING o.id, o.account_id, o.topic, o.key, o.type, o.payload, o.headers, o.attempts,
			o.last_error, o.claimed_at, o.claimed_by, o.published_at, o.created_at, o.trace_id
	)
	SELECT ` + outboxColumns + ` FROM claimed ORDER BY created_at, id`

const markOutboxPublishedSQL = `
	UPDATE outbox SET published_at = CURRENT_TIMESTAMP
	WHERE id = $1 AND published_at IS NULL`

const markOutboxFailedSQL = `
	UPDATE outbox SET
		attempts = attempts + 1,
		last_error = $2,
		claimed_by = NULL,
		claimed_at = CURRENT_TIMESTAMP
	WHERE id = $1`

// OutboxQueries holds the outbox statements that the platform publisher runs.
var OutboxQueries = outbox.Queries{
	Claim:         claimOutboxSQL,
	MarkPublished: markOutboxPublishedSQL,
	MarkFailed:    markOutboxFailedSQL,
}

type InsertOutboxParams struct {
	AccountID uuid.UUID
	Topic     string
	Key       string
	Type      string
	Payload   JSONB
	Headers   JSONB
}

func (s *Store) InsertOutbox(ctx context.Context, p InsertOutboxParams) (outbox.Row, error) {
	traceID := observability.TraceIDFromContext(ctx)
	if traceID == "" {
		return outbox.Row{}, ErrMissingTraceID
	}

	var row outbox.Row
	err := s.q(ctx).GetContext(ctx, &row, insertOutboxSQL,
		p.AccountID, p.Topic, p.Key, p.Type, p.Payload, p.Headers, traceID)
	if err != nil {
		return outbox.Row{}, fmt.Errorf("insert outbox: %w", err)
	}
	if err := s.Notify(ctx, ChannelOutbox); err != nil {
		return outbox.Row{}, fmt.Errorf("notify outbox: %w", err)
	}
	return row, nil
}

func (s *Store) NewOutboxStore() *outbox.Store {
	return outbox.NewStore(s.pool, OutboxQueries)
}
