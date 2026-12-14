//go:build integration

package testenv_test

import (
	"flag"
	"os"
	"testing"

	"meerkat/services/core/tests/testenv"
)

func TestMain(m *testing.M) {
	flag.Parse()
	// A -short run has no test stack env, so it boots nothing and runs no test.
	if testing.Short() {
		os.Exit(0)
	}
	env := testenv.Start(m)
	code := m.Run()
	env.Stop()
	os.Exit(code)
}
