package main

import (
	"testing"

	"meerkat/services/core/internal/infra/config"

	"github.com/stretchr/testify/assert"
)

func TestAPIDeployables(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want []config.Deployable
	}{
		{name: "the api command runs only the api role", want: []config.Deployable{config.DeployAPI}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, deployables)
		})
	}
}
