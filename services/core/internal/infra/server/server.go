package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	platformbootstrap "meerkat/platform/bootstrap"
	"meerkat/platform/observability"
	apisetup "meerkat/services/core/internal/infra/api"
	"meerkat/services/core/internal/infra/bootstrap"
	"meerkat/services/core/internal/infra/config"
	"meerkat/services/core/internal/infra/reqctx"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

// stopSteps are the steps of a stop, in the order that stopInOrder runs them.
type stopSteps struct {
	// HTTP stops the listener. It gets a context with a 5 second timeout.
	HTTP func(ctx context.Context) error
	// Cancel ends the worker context.
	Cancel func()
	// Consumers stop in parallel.
	Consumers []func()
	// Publisher stops after all consumers. stopInOrder waits for it at most PublisherWithin.
	Publisher       func()
	PublisherWithin time.Duration
	// Cleanup closes the dependencies.
	Cleanup func()
}

// stopInOrder runs each step of steps in order: HTTP, Cancel, Consumers,
// Publisher, Cleanup. A step runs also when an earlier step failed. It
// returns the first error, wrapped as "server forced to shutdown".
func stopInOrder(ctx context.Context, steps stopSteps) error {
	var firstErr error

	httpCtx, cancelHTTP := context.WithTimeout(ctx, httpShutdownTimeout)
	if err := steps.HTTP(httpCtx); err != nil {
		firstErr = fmt.Errorf("server forced to shutdown: %w", err)
	}
	cancelHTTP()

	steps.Cancel()

	var consumers sync.WaitGroup
	for _, stop := range steps.Consumers {
		consumers.Add(1)
		go func() {
			defer consumers.Done()
			stop()
		}()
	}
	consumers.Wait()

	publisherDone := make(chan struct{})
	go func() {
		defer close(publisherDone)
		steps.Publisher()
	}()
	timer := time.NewTimer(steps.PublisherWithin)
	select {
	case <-publisherDone:
	case <-timer.C:
	}
	timer.Stop()

	steps.Cleanup()
	return firstErr
}

const httpShutdownTimeout = 5 * time.Second

// Server encapsulates the HTTP server and its dependencies
type Server struct {
	cancel     context.CancelFunc
	components []platformbootstrap.Component
	httpServer *http.Server
	router     *gin.Engine
	deps       *bootstrap.Dependencies
	config     *config.Config
	logger     *observability.Logger
}

// New creates a new Server instance
func New(cfg *config.Config, deps *bootstrap.Dependencies, logger *observability.Logger) *Server {
	return &Server{
		config: cfg,
		deps:   deps,
		logger: logger,
	}
}

// middleware returns the handlers that run before every route, in order.
func (s *Server) middleware() []gin.HandlerFunc {
	corsConfig := cors.DefaultConfig()
	corsConfig.AllowCredentials = true
	corsConfig.AllowMethods = []string{"GET", "PUT", "PATCH", "POST", "OPTIONS", "DELETE"}
	corsConfig.AllowHeaders = []string{"Origin", "Content-Type", "Last-Event-ID", "Cache-Control", "Connection", "Accept", "Transfer-Encoding"}
	corsConfig.AllowOrigins = []string{s.config.Services.WebAppURI}

	// Allow localhost in non-production
	if os.Getenv("GO_ENV") != "production" {
		corsConfig.AllowOrigins = []string{"http://localhost:3000", "https://accounts.google.com"}
	}

	return []gin.HandlerFunc{
		cors.New(corsConfig),
		reqctx.Detach(),
		observability.Middleware(s.logger),
		reqctx.RequestID(),
	}
}

// Setup configures the HTTP router with middleware and routes
func (s *Server) Setup() {
	s.router = gin.New()
	s.router.Use(s.middleware()...)

	// Register routes
	rootRouter := s.router.Group("/")
	api := apisetup.New(
		rootRouter,
		s.deps.AdminHandler,
		s.deps.AuthHandler,
		s.deps.BillingHandler,
		s.deps.ContentHandler,
		s.deps.ChatHandler,
		s.deps.PlatformsHandler,
		s.deps.PostsHandler,
		s.deps.MediaHandler,
		s.deps.GitHubHandler,
		s.deps.BlogHandler,
		s.deps.AnalyticsHandler,
		s.deps.SettingsHandler,
		s.deps.ShowcaseHandler,
	)
	api.RegisterRoutes()

	// Handle 404 for unmatched routes
	s.router.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, gin.H{
			"error": "The requested resource was not found",
			"code":  "NOT_FOUND",
		})
	})
}

// Router exposes the configured gin engine as an http.Handler so tests
// can drive the real router via httptest.NewServer without starting the
// production HTTP listener. Must be called after Setup().
func (s *Server) Router() http.Handler {
	return s.router
}

// Start begins listening for HTTP requests and background workers
func (s *Server) Start(ctx context.Context) error {
	workCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel

	// Start background workers
	if s.deps.WorkerManager != nil {
		go s.deps.WorkerManager.StartAll(workCtx)
		s.logger.Info(ctx, "Worker manager started")
	}

	// The components wait for the topics in their own goroutines, so the
	// HTTP listener never waits for the broker.
	s.components = s.deps.Components()
	if err := platformbootstrap.StartAll(workCtx, s.logger, s.components); err != nil {
		return err
	}

	// Create HTTP server
	s.httpServer = &http.Server{
		Addr:    fmt.Sprintf(":%d", s.config.Server.Port),
		Handler: s.router,
	}

	// Run the server in a goroutine so that it doesn't block
	go func() {
		s.logger.Info(ctx, fmt.Sprintf("Server starting on port %d", s.config.Server.Port))
		if err := s.httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.Error(ctx, "server failed to start", err)
			os.Exit(1)
		}
	}()

	return nil
}

// WaitForShutdown blocks until a shutdown signal is received, then gracefully shuts down
func (s *Server) WaitForShutdown(ctx context.Context) error {
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	// Block until a signal is received
	<-quit
	s.logger.Info(ctx, "Shutting down server...")

	parallel, last := platformbootstrap.StopOrder(s.components)
	steps := stopSteps{
		HTTP:            s.httpServer.Shutdown,
		Cancel:          func() {},
		PublisherWithin: publisherStopBound,
		Publisher: func() {
			for _, c := range last {
				c.Stop()
			}
		},
		Cleanup: s.deps.Cleanup,
	}
	if s.cancel != nil {
		steps.Cancel = s.cancel
	}
	for _, c := range parallel {
		steps.Consumers = append(steps.Consumers, c.Stop)
	}

	if err := stopInOrder(context.Background(), steps); err != nil {
		return err
	}

	s.logger.Info(ctx, "Server exited gracefully")
	return nil
}

// publisherStopBound caps the wait for the outbox publisher. The publisher
// component bounds itself too.
const publisherStopBound = 6 * time.Second
