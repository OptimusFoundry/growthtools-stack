package main

import (
	"testing"

	"meerkat/services/core/internal/infra/config"

	"github.com/stretchr/testify/assert"
)

func TestDevDeployables(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want []config.Deployable
	}{
		{name: "the dev command runs api and then workers", want: []config.Deployable{config.DeployAPI, config.DeployWorkers}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, deployables)
		})
	}
}
