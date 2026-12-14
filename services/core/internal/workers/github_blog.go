package workers

import (
	"context"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	githubProcessor "meerkat/services/core/internal/github/processor"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
)

// BlogGenerator is the processor dependency the blog worker needs.
type BlogGenerator interface {
	GenerateBlogFromCommit(ctx context.Context, commitID uuid.UUID) error
}

// BlogGeneratorWorker processes github.blog.generate events and invokes the
// blog generator to turn a completed capture into a long-form draft blog post.
type BlogGeneratorWorker struct {
	generator BlogGenerator
	logger    *observability.Logger
}

// NewBlogGeneratorWorker creates the blog generator adapter.
func NewBlogGeneratorWorker(generator BlogGenerator, logger *observability.Logger) *BlogGeneratorWorker {
	return &BlogGeneratorWorker{generator: generator, logger: logger}
}

// Process handles one github.blog.generate envelope.
func (w *BlogGeneratorWorker) Process(ctx context.Context, msg kafka.EventMessage) error {
	event, err := consume.DecodeData[BlogGenerateEvent](msg)
	if err != nil {
		return err
	}
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "event_type", Value: "github.blog.generate"},
		observability.Field{Key: "commit_id", Value: event.CommitID.String()},
	)
	err = w.generator.GenerateBlogFromCommit(ctx, event.CommitID)
	return generationResult(ctx, w.logger, err, githubProcessor.ErrBlogGuardTripped)
}

// Name reports the worker name for the manager's log lines.
func (w *BlogGeneratorWorker) Name() string {
	return "github-blog-generator-worker"
}
