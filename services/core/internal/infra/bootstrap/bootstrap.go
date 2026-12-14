package bootstrap

import (
	"context"
	"fmt"

	platformbootstrap "meerkat/platform/bootstrap"
	platformdb "meerkat/platform/db"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/config"
	"meerkat/services/core/internal/infra/store"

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

	// Workers
	WorkerManager *workers.Manager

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
		Brokers:       []string{cfg.Kafka.Brokers},
	}, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to start platform services: %w", err)
	}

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

	logger.Info(ctx, "All dependencies initialized")

	return deps, nil
}

// Cleanup closes all resources that need cleanup
func (d *Dependencies) Cleanup() {
	d.Base.Cleanup()
}
