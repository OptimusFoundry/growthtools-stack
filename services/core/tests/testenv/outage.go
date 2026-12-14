//go:build integration

package testenv

import (
	"context"
	"net/http/httptest"
	"testing"

	platformbootstrap "meerkat/platform/bootstrap"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/bootstrap"
	"meerkat/services/core/internal/infra/server"
)

// Outage is a second environment that shares the database and the mock
// servers of the first one, but has its own broker address.
type Outage struct {
	BaseURL string
	Deps    *bootstrap.Dependencies

	logger *observability.Logger
}

// StartOutage builds a second environment over a copy of Cfg with
// Kafka.Brokers set to brokerAddr. Initialize makes no broker call.
func (e *Env) StartOutage(t testing.TB, brokerAddr string) *Outage {
	t.Helper()
	cfg := *e.Cfg
	cfg.Kafka.Brokers = brokerAddr

	deps, err := bootstrap.Initialize(context.Background(), &cfg, e.logger)
	if err != nil {
		t.Fatalf("StartOutage: initialize: %v", err)
	}
	srv := server.New(&cfg, deps, e.logger)
	srv.Setup()
	httpServer := httptest.NewServer(srv.Router())
	t.Cleanup(httpServer.Close)

	return &Outage{BaseURL: httpServer.URL, Deps: deps, logger: e.logger}
}

// Start starts Deps.Components() and stops them with StopAll at cleanup.
func (o *Outage) Start(t testing.TB) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	components := o.Deps.Components()
	t.Cleanup(func() {
		cancel()
		platformbootstrap.StopAll(components)
	})
	if err := platformbootstrap.StartAll(ctx, o.logger, components); err != nil {
		t.Fatalf("Outage.Start: %v", err)
	}
}
