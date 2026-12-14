package config

import (
	"slices"
	"strings"
)

// Deployable is a role that a process runs.
type Deployable string

const (
	// DeployAPI serves the HTTP routes.
	DeployAPI Deployable = "api"
	// DeployWorkers runs the timer workers and the Kafka components.
	DeployWorkers Deployable = "workers"
)

// DevSet returns a new slice with DeployAPI and then DeployWorkers.
func DevSet() []Deployable {
	return []Deployable{DeployAPI, DeployWorkers}
}

// DeployableName joins the names of ds with "+".
func DeployableName(ds []Deployable) string {
	names := make([]string, len(ds))
	for i, d := range ds {
		names[i] = string(d)
	}
	return strings.Join(names, "+")
}

// Runs reports whether the config runs the role d.
func (c *Config) Runs(d Deployable) bool {
	return slices.Contains(c.Deployables, d)
}
