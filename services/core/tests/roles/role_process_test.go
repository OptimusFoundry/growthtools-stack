//go:build integration

package roles

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"meerkat/services/core/internal/infra/config"
	"meerkat/services/core/internal/infra/server"
	"meerkat/services/core/tests/testkit"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runBound is the longest time that server.Run may take to stop after SIGTERM.
const runBound = 30 * time.Second

// startBound is the longest time that server.Run may take to serve /health.
const startBound = 30 * time.Second

// roleProcess is one server.Run call that runs inside the test process.
type roleProcess struct {
	baseURL   string
	client    *http.Client
	exitCodes chan int
	stopped   bool
}

// startRole starts server.Run for deployables against brokers and waits for /health.
// It registers stop as a cleanup, so that a failed case leaves no role that runs.
func startRole(t *testing.T, brokers string, deployables ...config.Deployable) *roleProcess {
	t.Helper()
	serverAddr := testkit.FreePort(t)
	_, serverPort, err := net.SplitHostPort(serverAddr)
	require.NoError(t, err)
	t.Setenv("EVENTS_BROKERS", brokers)
	t.Setenv("APP_SERVER_PORT", serverPort)

	// Catch SIGTERM before Run starts, so that an early signal does not end the test process.
	signals := make(chan os.Signal, 16)
	signal.Notify(signals, syscall.SIGTERM)
	t.Cleanup(func() { signal.Stop(signals) })

	exitCodes := make(chan int, 1)
	go func() { exitCodes <- server.Run(deployables...) }()

	// Without this, a spare keep-alive connection that never carried a request makes
	// Shutdown wait the full 5 s of httpShutdownTimeout, and Run then returns 1.
	transport := &http.Transport{DisableKeepAlives: true}
	t.Cleanup(transport.CloseIdleConnections)
	role := &roleProcess{
		baseURL:   "http://" + serverAddr,
		client:    &http.Client{Timeout: 2 * time.Second, Transport: transport},
		exitCodes: exitCodes,
	}
	// Registered after the signal cleanup, so that it runs before it.
	t.Cleanup(func() { role.stop(t) })

	var runExit *int
	startCtx, cancelStart := context.WithTimeout(context.Background(), startBound)
	defer cancelStart()
	pollErr := testkit.Poll(startCtx, 50*time.Millisecond, func() bool {
		select {
		case code := <-exitCodes:
			runExit = &code
			role.stopped = true
			return true
		default:
		}
		return role.statusOf("/health") == http.StatusOK
	})
	require.NoError(t, pollErr, "health did not answer in time")
	require.Nil(t, runExit, "Run returned before it served health: exit code %v", runExit)
	return role
}

// statusOf returns the status code of GET path, or 0 when the request fails.
func (r *roleProcess) statusOf(path string) int {
	response, err := r.client.Get(r.baseURL + path)
	if err != nil {
		return 0
	}
	defer response.Body.Close()
	return response.StatusCode
}

// stop sends SIGTERM every 100 ms until server.Run returns, and asserts exit code 0.
// A second call does nothing.
func (r *roleProcess) stop(t *testing.T) {
	t.Helper()
	if r.stopped {
		return
	}
	r.stopped = true

	stopStarted := time.Now()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	process, err := os.FindProcess(os.Getpid())
	require.NoError(t, err)
	timeout := time.After(runBound)
	for {
		require.NoError(t, process.Signal(syscall.SIGTERM))
		select {
		case exitCode := <-r.exitCodes:
			assert.Equal(t, 0, exitCode)
			assert.Less(t, time.Since(stopStarted), runBound)
			return
		case <-ticker.C:
		case <-timeout:
			require.FailNow(t, "Run did not return after SIGTERM", "waited %s", runBound)
		}
	}
}
