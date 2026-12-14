//go:build integration

package testkit_test

import (
	"net"
	"testing"
	"time"

	"meerkat/services/core/tests/testkit"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestForwarder_relaysOnlyAfterOpen(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		message string
	}{
		{name: "refuses the dial before Open and echoes after Open", message: "ping"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			echoListener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			t.Cleanup(func() { _ = echoListener.Close() })
			go func() {
				for {
					conn, acceptErr := echoListener.Accept()
					if acceptErr != nil {
						return
					}
					go func() {
						defer conn.Close()
						buf := make([]byte, 64)
						n, readErr := conn.Read(buf)
						if readErr == nil {
							_, _ = conn.Write(buf[:n])
						}
					}()
				}
			}()

			listenAddr := testkit.FreePort(t)
			require.NotEmpty(t, listenAddr)
			forwarder := testkit.NewForwarder(t, listenAddr, echoListener.Addr().String())
			t.Cleanup(forwarder.Close)

			closedConn, dialErr := net.DialTimeout("tcp", listenAddr, time.Second)
			if closedConn != nil {
				_ = closedConn.Close()
			}
			require.Error(t, dialErr, "the forwarder must not listen before Open")

			forwarder.Open()

			openConn, err := net.DialTimeout("tcp", listenAddr, 5*time.Second)
			require.NoError(t, err)
			defer openConn.Close()
			require.NoError(t, openConn.SetDeadline(time.Now().Add(5*time.Second)))
			_, err = openConn.Write([]byte(tt.message))
			require.NoError(t, err)
			echoed := make([]byte, len(tt.message))
			_, err = openConn.Read(echoed)
			require.NoError(t, err)
			assert.Equal(t, tt.message, string(echoed))
		})
	}
}
