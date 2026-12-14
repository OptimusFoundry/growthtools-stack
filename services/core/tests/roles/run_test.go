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

func TestRun_Roles(t *testing.T) {
	tests := []struct {
		name            string
		deployables     []config.Deployable
		wantUserStatus  int
		wantHealthState int
	}{
		{name: "api serves health and the API route", deployables: []config.Deployable{config.DeployAPI}, wantUserStatus: http.StatusUnauthorized, wantHealthState: http.StatusOK},
		{name: "workers serves health and answers 404 on the API route", deployables: []config.Deployable{config.DeployWorkers}, wantUserStatus: http.StatusNotFound, wantHealthState: http.StatusOK},
		{name: "dev serves health and the API route", deployables: config.DevSet(), wantUserStatus: http.StatusUnauthorized, wantHealthState: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			closedBrokerAddr := testkit.FreePort(t)
			serverAddr := testkit.FreePort(t)
			_, serverPort, err := net.SplitHostPort(serverAddr)
			require.NoError(t, err)
			t.Setenv("EVENTS_BROKERS", closedBrokerAddr)
			t.Setenv("APP_SERVER_PORT", serverPort)

			// Catch SIGTERM before Run starts, so that an early signal does not end the test process.
			signals := make(chan os.Signal, 16)
			signal.Notify(signals, syscall.SIGTERM)
			t.Cleanup(func() { signal.Stop(signals) })

			exitCodes := make(chan int, 1)
			go func() { exitCodes <- server.Run(tt.deployables...) }()

			// Without this, a spare keep-alive connection that never carried a request makes
			// Shutdown wait the full 5 s of httpShutdownTimeout, and Run then returns 1.
			transport := &http.Transport{DisableKeepAlives: true}
			t.Cleanup(transport.CloseIdleConnections)
			client := &http.Client{Timeout: 2 * time.Second, Transport: transport}
			baseURL := "http://" + serverAddr
			statusOf := func(path string) int {
				response, getErr := client.Get(baseURL + path)
				if getErr != nil {
					return 0
				}
				defer response.Body.Close()
				return response.StatusCode
			}

			var runExit *int
			startCtx, cancelStart := context.WithTimeout(context.Background(), startBound)
			defer cancelStart()
			pollErr := testkit.Poll(startCtx, 50*time.Millisecond, func() bool {
				select {
				case code := <-exitCodes:
					runExit = &code
					return true
				default:
				}
				return statusOf("/health") == http.StatusOK
			})
			require.NoError(t, pollErr, "health did not answer in time")
			require.Nil(t, runExit, "Run returned before it served health: exit code %v", runExit)

			assert.Equal(t, tt.wantHealthState, statusOf("/health"))
			assert.Equal(t, tt.wantUserStatus, statusOf("/api/protected/user"))

			stopStarted := time.Now()
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			process, err := os.FindProcess(os.Getpid())
			require.NoError(t, err)
			timeout := time.After(runBound)
			for {
				require.NoError(t, process.Signal(syscall.SIGTERM))
				select {
				case exitCode := <-exitCodes:
					assert.Equal(t, 0, exitCode)
					assert.Less(t, time.Since(stopStarted), runBound)
					return
				case <-ticker.C:
				case <-timeout:
					require.FailNow(t, "Run did not return after SIGTERM", "waited %s", runBound)
				}
			}
		})
	}
}
