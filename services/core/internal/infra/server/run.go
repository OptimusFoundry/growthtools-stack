package server

import (
	"context"
	"errors"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/bootstrap"
	"meerkat/services/core/internal/infra/config"
)

var errNoDeployable = errors.New("no deployable given")

// Run starts the roles ds, waits for a stop signal and returns the exit code.
func Run(ds ...config.Deployable) int {
	logger := observability.NewLogger()
	ctx := observability.WithFields(context.Background(),
		observability.Field{Key: "service-name", Value: "base-server"},
		observability.Field{Key: "deployable", Value: config.DeployableName(ds)},
	)

	if len(ds) == 0 {
		logger.Error(ctx, "no deployable given", errNoDeployable)
		return 1
	}

	cfg, err := config.Load(ds...)
	if err != nil {
		logger.Error(ctx, "failed to load configuration", err)
		return 1
	}

	deps, err := bootstrap.Initialize(ctx, cfg, logger)
	if err != nil {
		logger.Error(ctx, "failed to initialize dependencies", err)
		return 1
	}

	srv := New(cfg, deps, logger)
	srv.Setup()

	if err := srv.Start(ctx); err != nil {
		logger.Error(ctx, "failed to start server", err)
		return 1
	}

	if err := srv.WaitForShutdown(ctx); err != nil {
		logger.Error(ctx, "server shutdown error", err)
		return 1
	}

	logger.Info(ctx, "Server exiting")
	return 0
}
