package bootstrap

import (
	"context"
	"time"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	platformmetrics "meerkat/platform/observability/metrics"
	platformworkers "meerkat/platform/workers"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/internal/workers"
	"meerkat/services/core/internal/workers/consume"
)

const (
	consumerDrainTimeout = 10 * time.Second
	consumerNumWorkers   = 1
)

// consumerSpec is one row of the consumer table.
type consumerSpec struct {
	Purpose     string
	Topic       string
	Workers     int
	Processor   platformworkers.EventProcessor
	OnExhausted func(ctx context.Context, event kafka.EventMessage, err error)
}

// consumerProcessors holds the event processors that the table wires.
type consumerProcessors struct {
	dispatch      *workers.DispatchWorker
	mediaUpload   *workers.MediaUploadWorker
	finalizer     *workers.FinalizerWorker
	captureResult *workers.CaptureResultWorker
	draft         *workers.DraftGeneratorWorker
	blog          *workers.BlogGeneratorWorker
	showcaseDraft *workers.ShowcaseDraftGeneratorWorker
	analytics     *workers.AnalyticsWorker
}

// runtimeConsumer is a built consumer with the name of its group.
type runtimeConsumer struct {
	Name     string
	Consumer platformworkers.EventConsumer
}

// groupFor returns the consumer group of a topic and a purpose.
func groupFor(topic, purpose string) string {
	return topic + "." + purpose
}

// buildConsumerProcessors constructs the 8 event processors.
func buildConsumerProcessors(s *store.Store, writer *outbox.Writer, cl *clients, p *procs, logger *observability.Logger) consumerProcessors {
	mediaUpload := workers.NewMediaUploadWorker(s, writer, cl.adapterRegistry, &p.platforms, logger)
	finalizer := workers.NewFinalizerWorker(s, cl.adapterRegistry, &p.platforms, logger)
	// Presign s3:// media URLs before handing them to platform adapters
	// so Bluesky/X can http.Get them and Threads accepts the image_url.
	if cl.urlSigner != nil {
		mediaUpload.SetURLSigner(cl.urlSigner)
		finalizer.SetURLSigner(cl.urlSigner)
	}
	return consumerProcessors{
		dispatch:      workers.NewDispatchWorker(s, writer, logger),
		mediaUpload:   mediaUpload,
		finalizer:     finalizer,
		captureResult: workers.NewCaptureResultWorker(s, writer, logger),
		draft:         workers.NewDraftGeneratorWorker(&p.draftGen, logger),
		blog:          workers.NewBlogGeneratorWorker(&p.blogGen, logger),
		showcaseDraft: workers.NewShowcaseDraftGeneratorWorker(&p.draftGen, logger),
		analytics:     workers.NewAnalyticsWorker(s, cl.adapterRegistry, &p.platforms, logger),
	}
}

// consumerTable returns the 8 consumers of core.
func consumerTable(w consumerProcessors) []consumerSpec {
	return []consumerSpec{
		{Purpose: "dispatch", Topic: topics.PostPublish, Workers: consumerNumWorkers, Processor: w.dispatch},
		{Purpose: "upload-media", Topic: topics.PlatformPublishRequested, Workers: consumerNumWorkers, Processor: w.mediaUpload},
		{Purpose: "finalize", Topic: topics.PlatformPublishReady, Workers: consumerNumWorkers, Processor: w.finalizer},
		{Purpose: "apply-capture-result", Topic: topics.GitHubCaptureResults, Workers: consumerNumWorkers, Processor: w.captureResult, OnExhausted: w.captureResult.OnExhausted},
		{Purpose: "generate-draft", Topic: topics.GitHubDraftGenerate, Workers: consumerNumWorkers, Processor: w.draft},
		{Purpose: "generate-blog", Topic: topics.GitHubBlogGenerate, Workers: consumerNumWorkers, Processor: w.blog},
		{Purpose: "generate-showcase-draft", Topic: topics.ShowcaseDraftGenerate, Workers: consumerNumWorkers, Processor: w.showcaseDraft},
		{Purpose: "collect-analytics", Topic: topics.AnalyticsCollect, Workers: consumerNumWorkers, Processor: w.analytics},
	}
}

// wireConsumers builds one consumer for each spec and wraps its processor with the retry wrapper.
func wireConsumers(brokers []string, specs []consumerSpec, metrics *platformmetrics.Registry, logger *observability.Logger) []runtimeConsumer {
	built := make([]runtimeConsumer, 0, len(specs))
	for _, spec := range specs {
		group := groupFor(spec.Topic, spec.Purpose)
		processor := consume.WithRetry(spec.Processor, consume.RetryConfig{
			Group:       group,
			Topic:       spec.Topic,
			Waits:       []time.Duration{time.Second, 5 * time.Second},
			Metrics:     metrics,
			Logger:      logger,
			OnExhausted: spec.OnExhausted,
		})
		cfg := platformworkers.DefaultConsumerConfig(brokers, group, spec.Topic)
		cfg.NumWorkers = spec.Workers
		cfg.DrainTimeout = consumerDrainTimeout
		built = append(built, runtimeConsumer{Name: group, Consumer: platformworkers.NewConsumer(cfg, processor, logger)})
	}
	return built
}
