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

type mockBlogGenerator struct {
	generateFn func(ctx context.Context, commitID uuid.UUID) error
	calls      []uuid.UUID
}

func (m *mockBlogGenerator) GenerateBlogFromCommit(ctx context.Context, commitID uuid.UUID) error {
	m.calls = append(m.calls, commitID)
	if m.generateFn != nil {
		return m.generateFn(ctx, commitID)
	}
	return nil
}

func TestBlogGeneratorWorker_Process(t *testing.T) {
	t.Parallel()

	commitID := uuid.New()

	tests := []struct {
		name         string
		generateErr  error
		cancelled    bool
		data         map[string]any
		wantNil      bool
		wantErr      error
		wantAlready  bool
		wantCtxError bool
		wantMalform  bool
		wantCalls    int
	}{
		{name: "valid envelope calls the generator and returns nil", wantNil: true, wantCalls: 1},
		{
			name:        "guard sentinel wraps ErrAlreadyDone",
			generateErr: fmt.Errorf("generate: %w", githubProcessor.ErrBlogGuardTripped),
			wantAlready: true,
			wantCalls:   1,
		},
		{
			name:        "transient error is returned so the consumer retries",
			generateErr: githubProcessor.ErrGenerationTransient,
			wantErr:     githubProcessor.ErrGenerationTransient,
			wantCalls:   1,
		},
		{name: "another generator error is swallowed", generateErr: errors.New("unexpected failure"), wantNil: true, wantCalls: 1},
		{
			name:         "a cancelled context returns ctx.Err before any other class",
			generateErr:  githubProcessor.ErrGenerationTransient,
			cancelled:    true,
			wantCtxError: true,
			wantCalls:    1,
		},
		{name: "empty data returns ErrMalformed", data: map[string]any{}, wantMalform: true},
		{name: "nil commit_id returns ErrMalformed", data: map[string]any{"commit_id": uuid.Nil.String()}, wantMalform: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(tracedContext(t))
			defer cancel()
			generator := &mockBlogGenerator{
				generateFn: func(_ context.Context, id uuid.UUID) error {
					assert.Equal(t, commitID, id)
					if tt.cancelled {
						cancel()
					}
					return tt.generateErr
				},
			}
			worker := NewBlogGeneratorWorker(generator, observability.NewLogger())
			envelope := envelopeOf(t, "github.blog.generate", uuid.New(), BlogGenerateEvent{CommitID: commitID})
			if tt.data != nil {
				envelope = kafka.EventMessage{ID: uuid.NewString(), Type: "github.blog.generate", Data: tt.data}
			}

			err := worker.Process(ctx, envelope)

			switch {
			case tt.wantMalform:
				require.ErrorIs(t, err, consume.ErrMalformed)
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
			assert.Len(t, generator.calls, tt.wantCalls)
		})
	}
}
