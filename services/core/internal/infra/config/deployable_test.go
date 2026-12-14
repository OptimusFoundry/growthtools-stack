package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDevSet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want []Deployable
	}{
		{name: "holds api then workers, and each call returns a new slice", want: []Deployable{DeployAPI, DeployWorkers}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			firstSet := DevSet()
			require.Len(t, firstSet, len(tt.want))
			firstSet[0] = "changed"

			secondSet := DevSet()
			assert.Equal(t, tt.want, secondSet)
		})
	}
}

func TestDeployableName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		roles []Deployable
		want  string
	}{
		{name: "names one role", roles: []Deployable{DeployAPI}, want: "api"},
		{name: "joins the dev set with a plus", roles: DevSet(), want: "api+workers"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, DeployableName(tt.roles))
		})
	}
}

func TestConfig_Runs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		deployables []Deployable
		wantAPI     bool
		wantWorkers bool
	}{
		{name: "api config runs only api", deployables: []Deployable{DeployAPI}, wantAPI: true, wantWorkers: false},
		{name: "workers config runs only workers", deployables: []Deployable{DeployWorkers}, wantAPI: false, wantWorkers: true},
		{name: "dev config runs both roles", deployables: DevSet(), wantAPI: true, wantWorkers: true},
		{name: "config with no role runs none", deployables: nil, wantAPI: false, wantWorkers: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := &Config{Deployables: tt.deployables}

			assert.Equal(t, tt.wantAPI, cfg.Runs(DeployAPI))
			assert.Equal(t, tt.wantWorkers, cfg.Runs(DeployWorkers))
		})
	}
}
