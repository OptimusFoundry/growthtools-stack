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

// mockDraftGenerator is a minimal hand-rolled stub for the DraftGenerator
// interface used by DraftGeneratorWorker. We use a function field so each test
// case can supply its own behaviour without sharing state between parallel
// sub-tests.
type mockDraftGenerator struct {
	generateFn func(ctx context.Context, commitID uuid.UUID) error
	calls      []uuid.UUID
}

func (m *mockDraftGenerator) GenerateDraftFromCommit(ctx context.Context, commitID uuid.UUID) error {
	m.calls = append(m.calls, commitID)
	if m.generateFn != nil {
		return m.generateFn(ctx, commitID)
	}
	return nil
}

// generatorClassCase is one row of the error class table that the draft and blog adapters share.
type generatorClassCase struct {
	name         string
	generateErr  error
	cancelled    bool
	wantNil      bool
	wantErr      error
	wantAlready  bool
	wantCtxError bool
}

func TestDraftGeneratorWorker_Process(t *testing.T) {
	t.Parallel()

	commitID := uuid.New()

	tests := []struct {
		name string
	}{
		{name: "a valid envelope calls the generator with the commit_id and returns nil"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			generator := &mockDraftGenerator{}
			worker := NewDraftGeneratorWorker(generator, observability.NewLogger())
			envelope := envelopeOf(t, "github.draft.generate", uuid.New(), DraftGenerateEvent{CommitID: commitID})

			require.NoError(t, worker.Process(tracedContext(t), envelope))

			assert.Equal(t, []uuid.UUID{commitID}, generator.calls)
		})
	}
}

func TestDraftGeneratorWorker_Process_Classes(t *testing.T) {
	t.Parallel()

	tests := []generatorClassCase{
		{
			name:        "guard sentinel wraps ErrAlreadyDone",
			generateErr: fmt.Errorf("generate: %w", githubProcessor.ErrDraftGuardTripped),
			wantAlready: true,
		},
		{
			name:        "transient error is returned so the consumer retries",
			generateErr: fmt.Errorf("generate: %w", githubProcessor.ErrGenerationTransient),
			wantErr:     githubProcessor.ErrGenerationTransient,
		},
		{
			name:        "generation failure is swallowed",
			generateErr: githubProcessor.ErrDraftGenerationFailed,
			wantNil:     true,
		},
		{
			name:        "an unknown error is swallowed",
			generateErr: errors.New("unexpected failure"),
			wantNil:     true,
		},
		{
			name:         "a cancelled context returns ctx.Err before any other class",
			generateErr:  githubProcessor.ErrGenerationTransient,
			cancelled:    true,
			wantCtxError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(tracedContext(t))
			defer cancel()
			generator := &mockDraftGenerator{
				generateFn: func(context.Context, uuid.UUID) error {
					if tt.cancelled {
						cancel()
					}
					return tt.generateErr
				},
			}
			worker := NewDraftGeneratorWorker(generator, observability.NewLogger())
			envelope := envelopeOf(t, "github.draft.generate", uuid.New(), DraftGenerateEvent{CommitID: uuid.New()})

			err := worker.Process(ctx, envelope)

			assertGeneratorClass(t, tt, err)
		})
	}
}

// assertGeneratorClass checks the error of one generator adapter against its row.
func assertGeneratorClass(t *testing.T, tt generatorClassCase, err error) {
	t.Helper()

	switch {
	case tt.wantNil:
		require.NoError(t, err)
	case tt.wantCtxError:
		require.ErrorIs(t, err, context.Canceled)
	case tt.wantAlready:
		require.ErrorIs(t, err, consume.ErrAlreadyDone)
	default:
		require.ErrorIs(t, err, tt.wantErr)
		assert.False(t, errors.Is(err, consume.ErrAlreadyDone))
	}
}

func TestDraftGeneratorWorker_Process_Malformed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		data map[string]any
	}{
		{name: "empty data returns ErrMalformed", data: nil},
		{name: "wrong data type returns ErrMalformed", data: map[string]any{"commit_id": 9}},
		{name: "nil commit_id returns ErrMalformed", data: map[string]any{"commit_id": uuid.Nil.String()}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			generator := &mockDraftGenerator{}
			worker := NewDraftGeneratorWorker(generator, observability.NewLogger())
			envelope := kafka.EventMessage{ID: uuid.NewString(), Type: "github.draft.generate", Data: tt.data}

			err := worker.Process(tracedContext(t), envelope)

			require.ErrorIs(t, err, consume.ErrMalformed)
			assert.Empty(t, generator.calls, "generator not called")
		})
	}
}
