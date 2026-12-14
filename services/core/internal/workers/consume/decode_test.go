package consume

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"meerkat/platform/kafka"
)

type decodeBody struct {
	ID    uuid.UUID `json:"id"`
	Count int       `json:"count"`
}

func (b decodeBody) Validate() error {
	if b.ID == uuid.Nil {
		return errors.New("id is nil")
	}
	return nil
}

type plainBody struct {
	Count int `json:"count"`
}

func TestDecodeData(t *testing.T) {
	t.Parallel()

	validID := uuid.New()

	tests := []struct {
		name    string
		data    map[string]interface{}
		wantErr error
		want    decodeBody
	}{
		{name: "nil data is malformed", data: nil, wantErr: ErrMalformed},
		{name: "empty data is malformed", data: map[string]interface{}{}, wantErr: ErrMalformed},
		{name: "field of the wrong type is malformed", data: map[string]interface{}{"id": validID.String(), "count": "x"}, wantErr: ErrMalformed},
		{name: "validate refusing a nil id is malformed", data: map[string]interface{}{"id": uuid.Nil.String(), "count": 1}, wantErr: ErrMalformed},
		{name: "valid body returns the typed value", data: map[string]interface{}{"id": validID.String(), "count": 2}, want: decodeBody{ID: validID, Count: 2}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := DecodeData[decodeBody](kafka.EventMessage{ID: "e1", Data: tt.data})
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDecodeData_NoValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		data map[string]interface{}
		want plainBody
	}{
		{name: "type without Validate decodes as is", data: map[string]interface{}{"count": 5}, want: plainBody{Count: 5}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := DecodeData[plainBody](kafka.EventMessage{ID: "e1", Data: tt.data})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
