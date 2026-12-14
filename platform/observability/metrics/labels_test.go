package metrics

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestNewLabel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		key, val  string
		wantKey   string
		wantValue string
	}{
		{"key and value round trip", "route", "/api/x", "route", "/api/x"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			l := NewLabel(tt.key, tt.val)

			assert.Equal(t, tt.wantKey, l.Key())
			assert.Equal(t, tt.wantValue, l.Value())
		})
	}
}

func TestIDLabel(t *testing.T) {
	t.Parallel()

	id := uuid.MustParse("11111111-2222-3333-4444-555555555555")

	tests := []struct {
		name      string
		id        uuid.UUID
		wantValue string
	}{
		{"nil id gives an empty value", uuid.Nil, ""},
		{"other id gives its string", id, id.String()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			l := IDLabel("account", tt.id)

			assert.Equal(t, "account", l.Key())
			assert.Equal(t, tt.wantValue, l.Value())
		})
	}
}
