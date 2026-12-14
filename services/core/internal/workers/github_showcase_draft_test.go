package workers

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	githubProcessor "meerkat/services/core/internal/github/processor"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockShowcaseDraftGenerator is a minimal hand-rolled stub for the
// ShowcaseDraftGenerator interface used by ShowcaseDraftGeneratorWorker. We
// use a function field so each test case can supply its own behaviour
// without sharing state between parallel sub-tests.
type mockShowcaseDraftGenerator struct {
	generateFn func(ctx context.Context, jobID uuid.UUID) error
	calls      []uuid.UUID
}

func (m *mockShowcaseDraftGenerator) GenerateDraftFromShowcaseJob(ctx context.Context, jobID uuid.UUID) error {
	m.calls = append(m.calls, jobID)
	if m.generateFn != nil {
		return m.generateFn(ctx, jobID)
	}
	return nil
}

func TestShowcaseDraft_GuardTrippedIsSkip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		generateErr error
	}{
		{
			name:        "a tripped guard is a skip that wraps ErrAlreadyDone",
			generateErr: fmt.Errorf("generate: %w", githubProcessor.ErrDraftGuardTripped),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			generator := &mockShowcaseDraftGenerator{
				generateFn: func(context.Context, uuid.UUID) error { return tt.generateErr },
			}
			worker := NewShowcaseDraftGeneratorWorker(generator, observability.NewLogger())
			envelope := envelopeOf(t, "showcase.draft.generate", uuid.New(), ShowcaseDraftGenerateEvent{JobID: uuid.New()})

			err := worker.Process(tracedContext(t), envelope)

			require.ErrorIs(t, err, consume.ErrAlreadyDone)
			require.ErrorIs(t, err, githubProcessor.ErrDraftGuardTripped)
		})
	}
}

func TestShowcaseDraftGeneratorWorker_Process(t *testing.T) {
	t.Parallel()

	jobID := uuid.New()

	tests := []struct {
		name        string
		generateErr error
		data        map[string]any
		wantNil     bool
		wantErr     error
		wantMalform bool
		wantCalls   int
	}{
		{name: "valid envelope calls the generator with the job_id and returns nil", wantNil: true, wantCalls: 1},
		{
			name:        "transient error is returned so the consumer retries",
			generateErr: fmt.Errorf("generate: %w", githubProcessor.ErrGenerationTransient),
			wantErr:     githubProcessor.ErrGenerationTransient,
			wantCalls:   1,
		},
		{name: "another generator error is swallowed", generateErr: errors.New("unexpected failure"), wantNil: true, wantCalls: 1},
		{name: "empty data returns ErrMalformed", data: map[string]any{}, wantMalform: true},
		{name: "wrong data type returns ErrMalformed", data: map[string]any{"job_id": 4}, wantMalform: true},
		{name: "nil job_id returns ErrMalformed", data: map[string]any{"job_id": uuid.Nil.String()}, wantMalform: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			generator := &mockShowcaseDraftGenerator{
				generateFn: func(_ context.Context, id uuid.UUID) error {
					assert.Equal(t, jobID, id)
					return tt.generateErr
				},
			}
			worker := NewShowcaseDraftGeneratorWorker(generator, observability.NewLogger())
			envelope := envelopeOf(t, "showcase.draft.generate", uuid.New(), ShowcaseDraftGenerateEvent{JobID: jobID})
			if tt.data != nil {
				envelope = kafka.EventMessage{ID: uuid.NewString(), Type: "showcase.draft.generate", Data: tt.data}
			}

			err := worker.Process(tracedContext(t), envelope)

			switch {
			case tt.wantMalform:
				require.ErrorIs(t, err, consume.ErrMalformed)
			case tt.wantNil:
				require.NoError(t, err)
			default:
				require.ErrorIs(t, err, tt.wantErr)
			}
			assert.Len(t, generator.calls, tt.wantCalls)
		})
	}
}
