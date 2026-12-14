//go:build integration

package roles

import (
	"net/http"
	"testing"

	"meerkat/services/core/internal/infra/config"
	"meerkat/services/core/tests/testkit"

	"github.com/stretchr/testify/assert"
)

func TestRun_Roles(t *testing.T) {
	tests := []struct {
		name            string
		deployables     []config.Deployable
		wantUserStatus  int
		wantHealthState int
	}{
		{name: "api serves health and the API route", deployables: []config.Deployable{config.DeployAPI}, wantUserStatus: http.StatusUnauthorized, wantHealthState: http.StatusOK},
		{name: "workers serves health and answers 404 on the API route", deployables: []config.Deployable{config.DeployWorkers}, wantUserStatus: http.StatusNotFound, wantHealthState: http.StatusOK},
		{name: "dev serves health and the API route", deployables: config.DevSet(), wantUserStatus: http.StatusUnauthorized, wantHealthState: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			closedBrokerAddr := testkit.FreePort(t)
			role := startRole(t, closedBrokerAddr, tt.deployables...)

			assert.Equal(t, tt.wantHealthState, role.statusOf("/health"))
			assert.Equal(t, tt.wantUserStatus, role.statusOf("/api/protected/user"))

			role.stop(t)
		})
	}
}
