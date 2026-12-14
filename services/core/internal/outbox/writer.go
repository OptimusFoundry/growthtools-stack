//go:generate go run go.uber.org/mock/mockgen@latest -source=writer.go -destination=mocks_writer_test.go -package=outbox

// Package outbox writes events to the outbox table and purges the rows that were sent.
package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	platformdb "meerkat/platform/db"
	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	platformoutbox "meerkat/platform/outbox"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
)

// ErrNotImplemented marks a stub that the builder has yet to fill.
var ErrNotImplemented = errors.New("not implemented")

// MaxEventBytes is the size limit of one marshalled event message.
const MaxEventBytes = 1_000_000

var (
	ErrMissingAccountID = errors.New("outbox event has no account id")
	ErrEventTooLarge    = errors.New("outbox event too large")
)

// EventTooLargeError reports an event whose message is over the limit.
type EventTooLargeError struct {
	Topic string
	Type  string
	Size  int
	Limit int
}

func (e *EventTooLargeError) Error() string {
	return fmt.Sprintf("outbox event too large: %s is %d bytes, limit %d", e.Type, e.Size, e.Limit)
}

func (e *EventTooLargeError) Is(target error) bool { return target == ErrEventTooLarge }

// Event is one event that a publish site writes to the outbox.
type Event struct {
	AccountID uuid.UUID
	Topic     string
	Type      string
	Key       string
	Payload   any
}

// WriterStore defines the store operations that the Writer needs.
type WriterStore interface {
	BeginTx(ctx context.Context) (context.Context, *platformdb.Tx, error)
	InsertOutbox(ctx context.Context, p store.InsertOutboxParams) (platformoutbox.Row, error)
}

// Writer checks events and writes them to the outbox.
type Writer struct {
	store  WriterStore
	logger *observability.Logger
}

// NewWriter creates a Writer.
func NewWriter(store WriterStore, logger *observability.Logger) *Writer {
	return &Writer{store: store, logger: logger}
}

// Insert checks every event and then writes the rows in one transaction.
func (w *Writer) Insert(ctx context.Context, events ...Event) error {
	if len(events) == 0 {
		return nil
	}

	rows := make([]store.InsertOutboxParams, 0, len(events))
	for _, e := range events {
		row, err := buildRow(e)
		if err != nil {
			return err
		}
		rows = append(rows, row)
	}

	txCtx, tx, err := w.store.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("begin outbox tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, row := range rows {
		rowCtx := observability.WithFields(txCtx,
			observability.Field{Key: "event_type", Value: row.Type},
			observability.Field{Key: "account_id", Value: row.AccountID.String()},
		)
		if _, err := w.store.InsertOutbox(rowCtx, row); err != nil {
			return fmt.Errorf("insert outbox: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit outbox tx: %w", err)
	}
	return nil
}

// buildRow checks one event and builds its row. The key default comes first so that the
// measured size is the size that the publisher sends.
func buildRow(e Event) (store.InsertOutboxParams, error) {
	if e.AccountID == uuid.Nil {
		return store.InsertOutboxParams{}, ErrMissingAccountID
	}
	if !slices.Contains(topics.All(), e.Topic) {
		return store.InsertOutboxParams{}, fmt.Errorf("unknown outbox topic %q", e.Topic)
	}

	key := e.Key
	if key == "" {
		key = e.AccountID.String()
	}

	raw, err := json.Marshal(e.Payload)
	if err != nil {
		return store.InsertOutboxParams{}, fmt.Errorf("marshal outbox payload of %s: %w", e.Type, err)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil || data == nil {
		return store.InsertOutboxParams{}, fmt.Errorf("outbox payload of %s is not a JSON object", e.Type)
	}

	message := kafka.EventMessage{
		ID:           uuid.NewString(),
		Type:         e.Type,
		AccountID:    e.AccountID.String(),
		Data:         data,
		Timestamp:    time.Now().UTC().Format(time.RFC3339),
		PartitionKey: key,
	}
	encoded, err := json.Marshal(message)
	if err != nil {
		return store.InsertOutboxParams{}, fmt.Errorf("marshal outbox message of %s: %w", e.Type, err)
	}
	if len(encoded) > MaxEventBytes {
		return store.InsertOutboxParams{}, &EventTooLargeError{Topic: e.Topic, Type: e.Type, Size: len(encoded), Limit: MaxEventBytes}
	}

	return store.InsertOutboxParams{
		AccountID: e.AccountID,
		Topic:     e.Topic,
		Key:       key,
		Type:      e.Type,
		Payload:   store.JSONB(data),
	}, nil
}
