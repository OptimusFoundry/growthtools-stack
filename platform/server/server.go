// Package server serves HTTP for a service: listen, health and drain.
package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"meerkat/platform/observability"

	"github.com/gin-gonic/gin"
)

// Server owns the gin engine and the HTTP listener.
type Server struct {
	router     *gin.Engine
	httpServer *http.Server
	port       int
	logger     *observability.Logger
}

// New builds the engine with the given middleware, the health route and the not-found route.
func New(port int, logger *observability.Logger, middleware ...gin.HandlerFunc) *Server {
	router := gin.New()
	router.Use(middleware...)

	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "ok"})
	})
	router.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, gin.H{
			"error": "The requested resource was not found",
			"code":  "NOT_FOUND",
		})
	})

	return &Server{router: router, port: port, logger: logger}
}

// Router returns the engine so callers can add routes.
func (s *Server) Router() *gin.Engine {
	return s.router
}

// Addr returns the listen address, which binds all interfaces.
func (s *Server) Addr() string {
	return fmt.Sprintf(":%d", s.port)
}

// Start serves in a goroutine and returns at once.
func (s *Server) Start(ctx context.Context) {
	s.httpServer = &http.Server{
		Addr:    s.Addr(),
		Handler: s.router,
	}
	httpServer := s.httpServer

	go func() {
		s.logger.Info(ctx, fmt.Sprintf("Server starting on port %d", s.port))
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.Error(ctx, "server failed to start", err)
			os.Exit(1)
		}
	}()
}

// Shutdown gives in-flight requests grace to finish. Call it only after Start.
func (s *Server) Shutdown(grace time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()

	if err := s.httpServer.Shutdown(ctx); err != nil {
		return fmt.Errorf("server forced to shutdown: %w", err)
	}
	return nil
}
