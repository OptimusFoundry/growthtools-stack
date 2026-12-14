//go:build integration

package testenv

import (
	"context"
	"testing"

	"meerkat/platform/outbox"
	"meerkat/services/core/tests/testkit"

	"github.com/google/uuid"
)

const outboxColumns = `id, account_id, topic, key, type, payload, headers, attempts, last_error,
	claimed_at, claimed_by, published_at, created_at, trace_id`

// OutboxRowsByKey returns the outbox rows of one key in created_at order.
func (e *Env) OutboxRowsByKey(t testing.TB, key string) []outbox.Row {
	t.Helper()
	rows := make([]outbox.Row, 0)
	err := e.DB.GetDB().SelectContext(context.Background(), &rows,
		`SELECT `+outboxColumns+` FROM outbox WHERE key = $1 ORDER BY created_at, id`, key)
	if err != nil {
		t.Fatalf("OutboxRowsByKey(%s): %v", key, err)
	}
	return rows
}

// WaitPublished waits for published_at of the row and returns the row.
func (e *Env) WaitPublished(t testing.TB, id uuid.UUID) outbox.Row {
	t.Helper()
	var row outbox.Row
	testkit.WaitFor(t, func() bool {
		var current outbox.Row
		err := e.DB.GetDB().GetContext(context.Background(), &current,
			`SELECT `+outboxColumns+` FROM outbox WHERE id = $1`, id)
		if err != nil || current.PublishedAt == nil {
			return false
		}
		row = current
		return true
	}, "outbox row "+id.String()+" is published")
	return row
}

// RepublishOutbox clears published_at, claimed_at, claimed_by and attempts of
// the row and nudges the publisher, so that the same event ID is sent again.
func (e *Env) RepublishOutbox(t testing.TB, id uuid.UUID) {
	t.Helper()
	_, err := e.DB.GetDB().ExecContext(context.Background(),
		`UPDATE outbox SET published_at = NULL, claimed_at = NULL, claimed_by = NULL, attempts = 0 WHERE id = $1`, id)
	if err != nil {
		t.Fatalf("RepublishOutbox(%s): %v", id, err)
	}
	e.Deps.OutboxPublisher.Nudge()
}
