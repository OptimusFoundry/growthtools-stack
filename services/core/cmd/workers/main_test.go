package main

import (
	"testing"

	"meerkat/services/core/internal/infra/config"

	"github.com/stretchr/testify/assert"
)

func TestWorkersDeployables(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want []config.Deployable
	}{
		{name: "the workers command runs only the workers role", want: []config.Deployable{config.DeployWorkers}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, deployables)
		})
	}
}
