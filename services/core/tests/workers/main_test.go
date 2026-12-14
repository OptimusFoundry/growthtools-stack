//go:build integration

package workers

import (
	"fmt"
	"os"
	"testing"

	"meerkat/services/core/tests/testenv"
)

func TestMain(m *testing.M) {
	env := testenv.Start(m)
	if err := env.StartWorkers(); err != nil {
		fmt.Fprintf(os.Stderr, "start workers: %v\n", err)
		env.Stop()
		os.Exit(1)
	}
	code := m.Run()
	env.Stop()
	os.Exit(code)
}
