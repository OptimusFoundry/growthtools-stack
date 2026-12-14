package workers

import (
	"context"
	"errors"
	"fmt"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	githubProcessor "meerkat/services/core/internal/github/processor"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
)

// DraftGenerator is the processor dependency the worker needs. The concrete
// type lives in internal/github/processor.
type DraftGenerator interface {
	GenerateDraftFromCommit(ctx context.Context, commitID uuid.UUID) error
}

// DraftGeneratorWorker processes github.draft.generate events and invokes the
// draft generator to turn a completed capture into a draft post.
type DraftGeneratorWorker struct {
	generator DraftGenerator
	logger    *observability.Logger
}

// NewDraftGeneratorWorker creates the draft generator adapter.
func NewDraftGeneratorWorker(generator DraftGenerator, logger *observability.Logger) *DraftGeneratorWorker {
	return &DraftGeneratorWorker{generator: generator, logger: logger}
}

// Process handles one github.draft.generate envelope.
func (w *DraftGeneratorWorker) Process(ctx context.Context, msg kafka.EventMessage) error {
	event, err := consume.DecodeData[DraftGenerateEvent](msg)
	if err != nil {
		return err
	}
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "event_type", Value: "github.draft.generate"},
		observability.Field{Key: "commit_id", Value: event.CommitID.String()},
	)
	err = w.generator.GenerateDraftFromCommit(ctx, event.CommitID)
	return generationResult(ctx, w.logger, err, githubProcessor.ErrDraftGuardTripped)
}

// generationResult maps the error of a generator to the retry class of the consumer. A retry
// never repeats a paid AI call, so only an error before the first AI call is temporary.
func generationResult(ctx context.Context, logger *observability.Logger, err error, guard error) error {
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, githubProcessor.ErrGenerationTransient) {
		return err
	}
	if guard != nil && errors.Is(err, guard) {
		return fmt.Errorf("generation skipped: %w: %w", consume.ErrAlreadyDone, err)
	}
	logger.Error(ctx, "generation failed, no retry follows an AI failure", err)
	return nil
}

// Name reports the worker name for the manager's log lines.
func (w *DraftGeneratorWorker) Name() string {
	return "github-draft-generator-worker"
}
