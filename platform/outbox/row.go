package outbox

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

type Row struct {
	ID          uuid.UUID  `db:"id" json:"id"`
	AccountID   uuid.UUID  `db:"account_id" json:"account_id"`
	Topic       string     `db:"topic" json:"topic"`
	Key         string     `db:"key" json:"key"`
	Type        string     `db:"type" json:"type"`
	Payload     JSON       `db:"payload" json:"payload"`
	Headers     JSON       `db:"headers" json:"headers"`
	Attempts    int        `db:"attempts" json:"attempts"`
	LastError   *string    `db:"last_error" json:"last_error"`
	ClaimedAt   *time.Time `db:"claimed_at" json:"claimed_at"`
	ClaimedBy   *uuid.UUID `db:"claimed_by" json:"claimed_by"`
	PublishedAt *time.Time `db:"published_at" json:"published_at"`
	CreatedAt   time.Time  `db:"created_at" json:"created_at"`
	TraceID     string     `db:"trace_id" json:"trace_id"`
}

type JSON map[string]any

func (j JSON) Value() (driver.Value, error) {
	if j == nil {
		return nil, nil
	}
	return json.Marshal(j)
}

func (j *JSON) Scan(value any) error {
	if value == nil {
		*j = nil
		return nil
	}

	var bytes []byte
	switch v := value.(type) {
	case []byte:
		bytes = v
	case string:
		bytes = []byte(v)
	default:
		return errors.New("incompatible type for JSONB")
	}

	if len(bytes) == 0 || string(bytes) == "null" {
		*j = make(JSON)
		return nil
	}

	result := make(JSON)
	if err := json.Unmarshal(bytes, &result); err != nil {
		return err
	}
	*j = result
	return nil
}
