//go:build integration

// The tests of this package do not call t.Parallel(). Each test sets process
// environment variables and signals its own process, and the cleanup of
// server.Run ends the tracing of the whole process, so this package holds only
// tests of server.Run.
package roles

import (
	"os"
	"testing"

	"meerkat/services/core/tests/testenv"
)

func TestMain(m *testing.M) {
	env := testenv.Start(m)
	code := m.Run()
	env.Stop()
	os.Exit(code)
}
