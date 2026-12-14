package server

import (
	"testing"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/bootstrap"
	"meerkat/services/core/internal/infra/config"
	"meerkat/services/core/internal/workers"

	"github.com/stretchr/testify/assert"
)

// allRoutes is the list that RegisterRoutes registers at commit 6ac38669.
var allRoutes = []string{
	"GET /health",
	"POST /api/auth/login/email",
	"POST /api/auth/signup/email",
	"GET /api/auth/google/callback",
	"POST /api/auth/test/login",
	"POST /api/github/webhook",
	"GET /api/github/oauth/callback",
	"GET /api/platforms/oauth/callback/:platform",
	"POST /api/platforms/webhooks/:platform/uninstall",
	"POST /api/platforms/webhooks/:platform/delete",
	"GET /public/media/file/*key",
	"GET /api/billing/plans",
	"POST /api/billing/webhook",

	"GET /api/protected/user",
	"GET /api/protected/billing/subscription",
	"POST /api/protected/billing/create-customer-portal",
	"POST /api/protected/billing/create-checkout-session",
	"GET /api/protected/billing/checkout-session",

	"POST /api/protected/posts/draft",
	"POST /api/protected/posts",
	"GET /api/protected/posts",
	"GET /api/protected/posts/calendar",
	"GET /api/protected/posts/:id",
	"PUT /api/protected/posts/:id",
	"DELETE /api/protected/posts/:id",
	"DELETE /api/protected/posts/:id/media/:mediaID",
	"GET /api/protected/posts/:id/details",
	"GET /api/protected/posts/:id/analytics",
	"PUT /api/protected/posts/:id/draft",
	"POST /api/protected/posts/:id/publish",
	"POST /api/protected/posts/:id/retry",
	"POST /api/protected/posts/:id/schedule",
	"POST /api/protected/posts/:id/regenerate",

	"POST /api/protected/content/generate/stream",

	"POST /api/protected/ai/conversation",
	"GET /api/protected/ai/conversations",
	"GET /api/protected/ai/conversations/:id",
	"DELETE /api/protected/ai/conversations/:id",

	"GET /api/protected/platforms",
	"POST /api/protected/platforms/oauth/init",
	"POST /api/protected/platforms/bluesky",
	"POST /api/protected/platforms/token",
	"DELETE /api/protected/platforms/:id",

	"POST /api/protected/media",
	"GET /api/protected/media",
	"DELETE /api/protected/media/:id",
	"GET /api/protected/media/:id/file",

	"GET /api/protected/analytics/overview",
	"GET /api/protected/analytics/timeseries",
	"GET /api/protected/analytics/platforms",

	"GET /api/protected/blogs",
	"POST /api/protected/blog",
	"POST /api/protected/blog/generate/stream",
	"POST /api/protected/blog/generate",
	"GET /api/protected/blog/:id",
	"PUT /api/protected/blog/:id",
	"DELETE /api/protected/blog/:id",
	"POST /api/protected/blog/:id/publish",
	"POST /api/protected/blog/:id/retry-site-publish",

	"GET /api/protected/settings/voice",
	"PUT /api/protected/settings/voice",
	"GET /api/protected/settings/site-publish",
	"PUT /api/protected/settings/site-publish",

	"GET /api/protected/github/oauth/init",
	"GET /api/protected/github/connection",
	"DELETE /api/protected/github/connection",
	"GET /api/protected/github/repos",
	"POST /api/protected/github/repos/:owner/:name/connect",
	"DELETE /api/protected/github/repos/:owner/:name",
	"GET /api/protected/github/commits",
	"GET /api/protected/github/commits/:id",
	"POST /api/protected/github/commits/:id/retry-capture",

	"POST /api/protected/showcase-posts",

	"GET /api/protected/admin/users",
	"POST /api/protected/admin/impersonate/:user_id",
	"DELETE /api/protected/admin/impersonate",
}

func TestStartSet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		deployables    []config.Deployable
		wantNames      []string
		wantLastByName map[string]bool
	}{
		{
			name:        "api starts no component",
			deployables: []config.Deployable{config.DeployAPI},
			wantNames:   []string{},
		},
		{
			name:           "workers starts the timer workers, the topic loop and the publisher",
			deployables:    []config.Deployable{config.DeployWorkers},
			wantNames:      []string{"timer-workers", "kafka-topics", "outbox-publisher"},
			wantLastByName: map[string]bool{"timer-workers": false, "kafka-topics": false, "outbox-publisher": true},
		},
		{
			name:           "dev starts the same components as workers",
			deployables:    config.DevSet(),
			wantNames:      []string{"timer-workers", "kafka-topics", "outbox-publisher"},
			wantLastByName: map[string]bool{"timer-workers": false, "kafka-topics": false, "outbox-publisher": true},
		},
		{
			name:        "no role starts no component",
			deployables: nil,
			wantNames:   []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			deps := &bootstrap.Dependencies{WorkerManager: workers.NewManager(observability.NewLogger())}
			cfg := &config.Config{Deployables: tt.deployables}

			components := startSet(cfg, deps)

			gotNames := make([]string, 0, len(components))
			for _, component := range components {
				gotNames = append(gotNames, component.Name)
				if wantLast, ok := tt.wantLastByName[component.Name]; ok {
					assert.Equal(t, wantLast, component.Last, component.Name)
				}
			}
			assert.Equal(t, tt.wantNames, gotNames)
		})
	}
}

func TestStartSet_NilWorkerManager(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		wantNames []string
	}{
		{name: "leaves timer-workers out when the worker manager is nil", wantNames: []string{"kafka-topics", "outbox-publisher"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := &config.Config{Deployables: []config.Deployable{config.DeployWorkers}}

			components := startSet(cfg, &bootstrap.Dependencies{})

			gotNames := make([]string, 0, len(components))
			for _, component := range components {
				gotNames = append(gotNames, component.Name)
			}
			assert.Equal(t, tt.wantNames, gotNames)
		})
	}
}

func TestSetup_Routes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		deployables []config.Deployable
		wantRoutes  []string
	}{
		{name: "api registers every route", deployables: []config.Deployable{config.DeployAPI}, wantRoutes: allRoutes},
		{name: "dev registers every route", deployables: config.DevSet(), wantRoutes: allRoutes},
		{name: "workers registers only health", deployables: []config.Deployable{config.DeployWorkers}, wantRoutes: []string{"GET /health"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := &config.Config{Deployables: tt.deployables}
			srv := New(cfg, &bootstrap.Dependencies{}, observability.NewLogger())

			srv.Setup()

			gotRoutes := make([]string, 0)
			for _, route := range srv.router.Routes() {
				gotRoutes = append(gotRoutes, route.Method+" "+route.Path)
			}
			assert.ElementsMatch(t, tt.wantRoutes, gotRoutes)
		})
	}
}
