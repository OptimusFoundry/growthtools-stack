package bootstrap

import (
	"context"
	"fmt"
	"time"

	platformbootstrap "meerkat/platform/bootstrap"
	platformdb "meerkat/platform/db"
	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	platformmetrics "meerkat/platform/observability/metrics"
	platformoutbox "meerkat/platform/outbox"
	"meerkat/services/core/internal/infra/config"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"

	// Auth & billing
	adminHandler "meerkat/services/core/internal/admin/handler"
	authHandler "meerkat/services/core/internal/auth/handler"
	billingHandler "meerkat/services/core/internal/money/billing/handler"

	// Growth Tools handlers
	analyticsHandler "meerkat/services/core/internal/analytics/handler"
	blogHandler "meerkat/services/core/internal/blog/handler"
	chatHandler "meerkat/services/core/internal/chat/handler"
	contentHandler "meerkat/services/core/internal/content/handler"
	githubHandler "meerkat/services/core/internal/github/handler"
	mediaHandler "meerkat/services/core/internal/media/handler"
	platformsHandler "meerkat/services/core/internal/platform/handler"
	postsHandler "meerkat/services/core/internal/posts/handler"
	settingsHandler "meerkat/services/core/internal/settings/handler"
	showcaseHandler "meerkat/services/core/internal/showcase/handler"

	"meerkat/services/core/internal/workers"
)

// Dependencies holds all initialized application dependencies
type Dependencies struct {
	// Core
	Store  store.Store
	Logger *observability.Logger
	Base   platformbootstrap.Base

	// Metrics records the counters of core. Initialize fills it right after Start.
	Metrics *platformmetrics.Registry

	// Workers
	WorkerManager   *workers.Manager
	OutboxPublisher *platformoutbox.Publisher

	// Kafka runtime state read by Components. Initialize fills it.
	brokers             []string
	consumers           []runtimeConsumer
	publisher           publisherRunner
	ensure              func(ctx context.Context, brokers []string, specs []kafka.TopicSpec) error
	ensureWait          func(ctx context.Context, d time.Duration) error // nil waits for the real 5 seconds
	publisherStopWithin time.Duration                                    // zero means 5 seconds

	// Handlers
	AdminHandler     adminHandler.Handler
	AuthHandler      authHandler.Handler
	BillingHandler   billingHandler.Handler
	ContentHandler   contentHandler.Handler
	ChatHandler      chatHandler.Handler
	PlatformsHandler platformsHandler.Handler
	PostsHandler     postsHandler.Handler
	MediaHandler     mediaHandler.Handler
	GitHubHandler    githubHandler.Handler
	BlogHandler      blogHandler.Handler
	AnalyticsHandler analyticsHandler.Handler
	SettingsHandler  settingsHandler.Handler
	ShowcaseHandler  showcaseHandler.Handler
}

// Initialize sets up all application dependencies
func Initialize(ctx context.Context, cfg *config.Config, logger *observability.Logger) (*Dependencies, error) {
	deps := &Dependencies{
		Logger: logger,
	}

	// No topics: core creates none, and the call only checks that a broker is set.
	var err error
	deps.Base, err = platformbootstrap.Start(ctx, platformbootstrap.Settings{
		Env:           cfg.Env,
		Observability: cfg.Observability,
		NoSecrets:     true,
		Brokers:       cfg.Kafka.BrokerList(),
	}, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to start platform services: %w", err)
	}

	var shutdownMetrics func(context.Context) error
	deps.Metrics, shutdownMetrics, err = buildRegistry(cfg.Observability, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to build metrics registry: %w", err)
	}
	deps.Base.OnShutdown("metrics", shutdownMetrics)

	// Initialize database store
	connectionString := cfg.Database.ConnectionString()
	pool := cfg.Database.HandlerPool
	deps.Store, err = store.NewWithPool(connectionString, platformdb.PoolConfig{
		MaxOpen:     pool.MaxOpen,
		MaxIdle:     pool.MaxIdle,
		MaxLifetime: store.HandlerPool.MaxLifetime,
	}, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	// Build all external clients (OAuth, mail, gemini, s3/localdir, kafka,
	// platform API clients, adapter registry, OAuth configs).
	cl, err := buildClients(ctx, cfg, logger)
	if err != nil {
		return nil, err
	}

	// Build all processors and services (billing, auth, content, chat,
	// platforms, posts, media, github, blog, analytics, settings, draft gen).
	p, err := buildProcessors(cfg, logger, &deps.Store, cl)
	if err != nil {
		return nil, err
	}

	// Wire processors into handlers and populate deps handler fields.
	buildHandlers(cfg, logger, deps, p, &deps.Store, cl)

	// Construct workers.Manager and register all background workers.
	buildWorkers(cfg, logger, deps, &deps.Store, cl, p)

	buildKafkaRuntime(cfg, logger, deps, &deps.Store, cl, p)

	logger.Info(ctx, "All dependencies initialized")

	return deps, nil
}

// buildRegistry builds the metrics registry with platformmetrics.New, sets its
// logger and returns its shutdown. Initialize registers the shutdown on Base.
func buildRegistry(cfg observability.Config, logger *observability.Logger) (*platformmetrics.Registry, func(context.Context) error, error) {
	registry, shutdown, err := platformmetrics.New(cfg)
	if err != nil {
		return nil, nil, err
	}
	registry.SetLogger(logger)
	return registry, shutdown, nil
}

// rejectingProducer fails each publish, so that an outbox row for a topic
// without a route never goes out on another topic.
type rejectingProducer struct{}

func (rejectingProducer) PublishEvent(_ context.Context, event kafka.EventMessage) error {
	return fmt.Errorf("no outbox route for event type %q", event.Type)
}

// outboxTopics are the topics that core writes through the outbox.
var outboxTopics = []string{
	topics.PostPublish,
	topics.PlatformPublishRequested,
	topics.PlatformPublishReady,
	topics.GitHubCaptureRequests,
	topics.GitHubDraftGenerate,
	topics.GitHubBlogGenerate,
	topics.ShowcaseDraftGenerate,
	topics.AnalyticsCollect,
}

// buildKafkaRuntime builds the producers, the outbox publisher and the
// consumers. It makes no broker call: Components starts them later.
func buildKafkaRuntime(cfg *config.Config, logger *observability.Logger, deps *Dependencies, s *store.Store, cl *clients, p *procs) {
	brokers := cfg.Kafka.BrokerList()
	deps.brokers = brokers

	publisher := platformoutbox.NewPublisher(s.NewOutboxStore(), rejectingProducer{}, logger, time.Second)
	for _, topic := range outboxTopics {
		producer := deps.Base.NewProducer(kafka.ProducerConfig{Brokers: brokers, Topic: topic, Profile: kafka.ProfileDurable})
		publisher.Route(topic, producer)
	}
	publisher.SetWake(s.NewListener(store.ChannelOutbox))
	deps.OutboxPublisher = publisher
	deps.publisher = publisher

	processors := buildConsumerProcessors(s, outbox.NewWriter(s, logger), cl, p, logger)
	deps.consumers = wireConsumers(brokers, consumerTable(processors), deps.Metrics, logger)
}

// Cleanup closes all resources that need cleanup
func (d *Dependencies) Cleanup() {
	d.Base.Cleanup()
}
