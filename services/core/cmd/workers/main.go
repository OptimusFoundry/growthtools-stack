package main

import (
	"os"

	"meerkat/services/core/internal/infra/config"
	"meerkat/services/core/internal/infra/server"
)

// deployables is the role set of this command.
var deployables = []config.Deployable{config.DeployWorkers}

func main() {
	os.Exit(server.Run(deployables...))
}
