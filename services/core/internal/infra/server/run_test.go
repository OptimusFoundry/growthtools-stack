package server

import (
	"testing"

	"meerkat/services/core/internal/infra/config"

	"github.com/stretchr/testify/assert"
)

// TestRun_ConfigLoadFails does not call t.Parallel, because t.Setenv changes the environment of the process.
func TestRun_ConfigLoadFails(t *testing.T) {
	tests := []struct {
		name         string
		deployables  []config.Deployable
		wantExitCode int
	}{
		{name: "returns 1 when a required variable is empty", deployables: []config.Deployable{config.DeployAPI}, wantExitCode: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GO_ENV", "production")
			t.Setenv("DB_HOST", "")

			exitCode := Run(tt.deployables...)

			assert.Equal(t, tt.wantExitCode, exitCode)
		})
	}
}

func TestRun_NoDeployable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		deployables  []config.Deployable
		wantExitCode int
	}{
		{name: "returns 1 when no role is given", deployables: nil, wantExitCode: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			exitCode := Run(tt.deployables...)

			assert.Equal(t, tt.wantExitCode, exitCode)
		})
	}
}
