package workers

import (
	"context"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	githubProcessor "meerkat/services/core/internal/github/processor"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
)

// ShowcaseDraftGenerator is the processor dependency the worker needs. The
// concrete type lives in internal/github/processor.
type ShowcaseDraftGenerator interface {
	GenerateDraftFromShowcaseJob(ctx context.Context, jobID uuid.UUID) error
}

// ShowcaseDraftGeneratorWorker processes showcase.draft.generate events and
// invokes the draft generator to turn a completed showcase capture into a
// draft post.
type ShowcaseDraftGeneratorWorker struct {
	generator ShowcaseDraftGenerator
	logger    *observability.Logger
}

// NewShowcaseDraftGeneratorWorker creates the showcase draft generator adapter.
func NewShowcaseDraftGeneratorWorker(generator ShowcaseDraftGenerator, logger *observability.Logger) *ShowcaseDraftGeneratorWorker {
	return &ShowcaseDraftGeneratorWorker{generator: generator, logger: logger}
}

// Process handles one showcase.draft.generate envelope.
func (w *ShowcaseDraftGeneratorWorker) Process(ctx context.Context, msg kafka.EventMessage) error {
	event, err := consume.DecodeData[ShowcaseDraftGenerateEvent](msg)
	if err != nil {
		return err
	}
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "event_type", Value: "showcase.draft.generate"},
		observability.Field{Key: "job_id", Value: event.JobID.String()},
	)
	err = w.generator.GenerateDraftFromShowcaseJob(ctx, event.JobID)
	return generationResult(ctx, w.logger, err, githubProcessor.ErrDraftGuardTripped)
}

// Name reports the worker name for the manager's log lines.
func (w *ShowcaseDraftGeneratorWorker) Name() string {
	return "showcase-draft-generator-worker"
}
