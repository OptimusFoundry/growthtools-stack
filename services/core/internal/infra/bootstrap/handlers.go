package bootstrap

import (
	"meerkat/services/core/internal/infra/config"
	"meerkat/services/core/internal/infra/observability"
	"meerkat/services/core/internal/infra/store"

	adminHandler "meerkat/services/core/internal/admin/handler"
	authHandler "meerkat/services/core/internal/auth/handler"
	billingHandler "meerkat/services/core/internal/money/billing/handler"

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
)

// buildHandlers wires processors into handler structs and populates the
// handler fields on deps.
func buildHandlers(cfg *config.Config, logger *observability.Logger, deps *Dependencies, p *procs, s *store.Store, cl *clients) {
	deps.BillingHandler = billingHandler.New(p.billing, logger)
	deps.AuthHandler = authHandler.New(p.auth, p.tierService, logger)
	deps.ContentHandler = contentHandler.New(&p.content, logger)
	deps.ChatHandler = chatHandler.New(&p.chat, logger)
	deps.PlatformsHandler = platformsHandler.New(&p.platforms, logger, cfg.Services.WebAppURI)
	deps.PostsHandler = postsHandler.New(&p.posts, logger)
	deps.MediaHandler = mediaHandler.New(&p.media, logger)
	deps.GitHubHandler = githubHandler.New(&p.github, cfg.Services.WebAppURI, logger).WithDraftRegenerator(&p.draftGen)
	deps.BlogHandler = blogHandler.New(&p.blog, logger)
	deps.AnalyticsHandler = analyticsHandler.New(&p.analytics, logger)
	deps.SettingsHandler = settingsHandler.New(&p.settings, logger)
	deps.ShowcaseHandler = showcaseHandler.New(&p.showcase, logger)

	// Admin module — only fully wired when ADMIN_EMAILS is set.
	// The handler exists regardless; middleware will 403 everyone when the
	// processor has an empty allowlist (no admins configured).
	deps.AdminHandler = adminHandler.New(&p.admin, cfg.Services.WebAppURI, logger)

	// Wire impersonation parser into auth handler so JWT middleware can
	// apply the impersonate cookie on every protected request.
	deps.AuthHandler.WithImpersonationParser(&p.admin)
}
