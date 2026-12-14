package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	notifyWait  = 15 * time.Second
	notifyQuiet = 500 * time.Millisecond
)

// uniqueNotifyChannel stays under the 63-byte identifier limit of Postgres, so cases cannot see each other's wakes.
func uniqueNotifyChannel() string {
	return "ntf_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
}

type runningListener struct {
	wakes  chan struct{}
	cancel context.CancelFunc
	done   chan error
	// stopped closes when Listen has returned.
	stopped chan struct{}
}

func startNotifyListener(t *testing.T, s *Store, channel string) *runningListener {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	listener := &runningListener{wakes: make(chan struct{}, 64), cancel: cancel, done: make(chan error, 1), stopped: make(chan struct{})}
	l := s.NewListener(channel)
	go func() {
		defer close(listener.stopped)
		listener.done <- l.Listen(ctx, func() {
			select {
			case listener.wakes <- struct{}{}:
			default:
			}
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-listener.stopped:
		case <-time.After(notifyWait):
		}
	})
	return listener
}

func (rl *runningListener) requireWake(t *testing.T) {
	t.Helper()
	select {
	case <-rl.wakes:
	case err := <-rl.done:
		t.Fatalf("listener returned before waking: %v", err)
	case <-time.After(notifyWait):
		t.Fatal("timed out waiting for a wake")
	}
}

func (rl *runningListener) requireNoWake(t *testing.T) {
	t.Helper()
	select {
	case <-rl.wakes:
		t.Fatal("unexpected wake")
	case <-time.After(notifyQuiet):
	}
}

func TestStore_Notify(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}
	s := SetupTestStore(t)

	tests := []struct {
		name string
		run  func(t *testing.T, channel string)
	}{
		{
			name: "wakes the listener after commit",
			run: func(t *testing.T, channel string) {
				listener := startNotifyListener(t, s, channel)
				listener.requireWake(t)

				err := runInTx(context.Background(), s, true, func(ctx context.Context) error { return s.Notify(ctx, channel) })

				require.NoError(t, err)
				listener.requireWake(t)
			},
		},
		{
			name: "does not wake the listener after rollback",
			run: func(t *testing.T, channel string) {
				listener := startNotifyListener(t, s, channel)
				listener.requireWake(t)

				err := runInTx(context.Background(), s, false, func(ctx context.Context) error { return s.Notify(ctx, channel) })

				require.NoError(t, err)
				listener.requireNoWake(t)
			},
		},
		{
			name: "returns an error that names the channel for an empty channel",
			run: func(t *testing.T, _ string) {
				err := s.Notify(context.Background(), "")

				require.Error(t, err)
				assert.ErrorContains(t, err, "channel")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t, uniqueNotifyChannel())
		})
	}
}

func TestListener_Listen_EmptyDSN(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}
	base := SetupTestStore(t)

	tests := []struct {
		name string
	}{
		{name: "returns an error at once when the store has no dsn"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			noDSN := *base
			noDSN.dsn = ""
			ctx, cancel := context.WithTimeout(context.Background(), notifyWait)
			defer cancel()

			err := noDSN.NewListener(uniqueNotifyChannel()).Listen(ctx, func() {})

			require.ErrorContains(t, err, "dsn")
			assert.NoError(t, ctx.Err(), "Listen returned before the timeout")
		})
	}
}
