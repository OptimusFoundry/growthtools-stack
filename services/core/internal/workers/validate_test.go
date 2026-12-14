package workers

import (
	"testing"

	"meerkat/platform/kafka"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// decodeCheck decodes one envelope into the event type and returns the decode error.
type decodeCheck func(msg kafka.EventMessage) error

func decodeAs[T interface{ Validate() error }]() decodeCheck {
	return func(msg kafka.EventMessage) error {
		_, err := consume.DecodeData[T](msg)
		return err
	}
}

func TestEvent_Validate(t *testing.T) {
	t.Parallel()

	id := uuid.NewString()
	nilID := uuid.Nil.String()

	tests := []struct {
		name      string
		decode    decodeCheck
		validData map[string]any
		nilData   map[string]any
	}{
		{
			name:      "PublishEvent refuses a nil post_id",
			decode:    decodeAs[PublishEvent](),
			validData: map[string]any{"post_id": id, "account_id": id},
			nilData:   map[string]any{"post_id": nilID, "account_id": id},
		},
		{
			name:      "asyncEvent refuses a nil platform_post_id",
			decode:    decodeAs[asyncEvent](),
			validData: map[string]any{"platform_post_id": id, "post_id": id, "account_id": id},
			nilData:   map[string]any{"platform_post_id": nilID, "post_id": id, "account_id": id},
		},
		{
			name:      "AnalyticsCollectEvent refuses a nil platform_post_id",
			decode:    decodeAs[AnalyticsCollectEvent](),
			validData: map[string]any{"account_id": id, "platform_post_id": id, "platform": "x"},
			nilData:   map[string]any{"account_id": id, "platform_post_id": nilID, "platform": "x"},
		},
		{
			name:      "CaptureResultMessage refuses a nil commit_id",
			decode:    decodeAs[CaptureResultMessage](),
			validData: map[string]any{"commit_id": id, "sha": "abc", "success": true},
			nilData:   map[string]any{"commit_id": nilID, "sha": "abc", "success": true},
		},
		{
			name:      "DraftGenerateEvent refuses a nil commit_id",
			decode:    decodeAs[DraftGenerateEvent](),
			validData: map[string]any{"commit_id": id},
			nilData:   map[string]any{"commit_id": nilID},
		},
		{
			name:      "BlogGenerateEvent refuses a nil commit_id",
			decode:    decodeAs[BlogGenerateEvent](),
			validData: map[string]any{"commit_id": id},
			nilData:   map[string]any{"commit_id": nilID},
		},
		{
			name:      "ShowcaseDraftGenerateEvent refuses a nil job_id",
			decode:    decodeAs[ShowcaseDraftGenerateEvent](),
			validData: map[string]any{"job_id": id},
			nilData:   map[string]any{"job_id": nilID},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			validErr := tt.decode(kafka.EventMessage{ID: uuid.NewString(), Data: tt.validData})
			nilErr := tt.decode(kafka.EventMessage{ID: uuid.NewString(), Data: tt.nilData})

			require.NoError(t, validErr)
			assert.ErrorIs(t, nilErr, consume.ErrMalformed)
		})
	}
}
