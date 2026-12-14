//go:build integration

package outage

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	platformbootstrap "meerkat/platform/bootstrap"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/tests/testenv"
	"meerkat/services/core/tests/testkit"

	"github.com/google/uuid"
	segmentio "github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

// bootBound is the longest time that the components may take to start while the broker address is closed.
const bootBound = 5 * time.Second

// startComponentsBounded starts the components of outage in a goroutine, as
// Outage.Start does, and returns a channel that gets the start error. A start
// that blocks therefore fails the test on its own assertion, not on the go
// test timeout. The cleanup cancels the context, waits a bounded time for the
// start goroutine, and stops the components.
func startComponentsBounded(t *testing.T, outage *testenv.Outage) <-chan error {
	t.Helper()
	logger := observability.NewLoggerTo(os.Stderr, zapcore.InfoLevel)
	components := outage.Deps.Components()
	ctx, cancel := context.WithCancel(context.Background())
	startReturned := make(chan error, 1)
	startDone := make(chan struct{})
	go func() {
		defer close(startDone)
		startReturned <- platformbootstrap.StartAll(ctx, logger, components)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-startDone:
		case <-time.After(bootBound):
		}
		platformbootstrap.StopAll(components)
	})
	return startReturned
}

func TestBootWithoutBroker_healthServesBeforeTopics(t *testing.T) {
	tests := []struct {
		name       string
		wantStatus int
	}{
		{name: "health returns 200 while the broker address is closed", wantStatus: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := testenv.GlobalEnv
			closedAddr := testkit.FreePort(t)
			outage := env.StartOutage(t, closedAddr)
			startReturned := startComponentsBounded(t, outage)

			select {
			case startErr := <-startReturned:
				require.NoError(t, startErr)
			case <-time.After(bootBound):
				require.FailNow(t, "component start did not return while the broker address is closed", "waited %s", bootBound)
			}

			client := &http.Client{Timeout: 2 * time.Second}
			response, err := client.Get(outage.BaseURL + "/health")
			require.NoError(t, err)
			defer response.Body.Close()
			assert.Equal(t, tt.wantStatus, response.StatusCode)
		})
	}
}

// allTopicsExist reports whether the broker lists every topic of topics.All() with a partition.
func allTopicsExist(brokers string) bool {
	client := &segmentio.Client{Addr: segmentio.TCP(brokers), Timeout: 5 * time.Second}
	meta, err := client.Metadata(context.Background(), &segmentio.MetadataRequest{Topics: topics.All()})
	if err != nil {
		return false
	}
	present := 0
	for _, topic := range meta.Topics {
		if topic.Error == nil && len(topic.Partitions) > 0 {
			present++
		}
	}
	return present == len(topics.All())
}

func TestBootWithoutBroker_consumersStartWhenBrokerReturns(t *testing.T) {
	tests := []struct {
		name       string
		wantStatus string
	}{
		{name: "post reaches published after the broker address starts to work", wantStatus: store.PlatformPostStatusPublished},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := testenv.GlobalEnv
			forwardedAddr := testkit.FreePort(t)
			outage := env.StartOutage(t, forwardedAddr)
			outage.Start(t)

			brokerForwarder := testkit.NewForwarder(t, forwardedAddr, env.Cfg.Kafka.BrokerList()[0])
			brokerForwarder.Open()

			testkit.WaitFor(t, func() bool { return allTopicsExist(forwardedAddr) }, "every topic exists through the forwarder")

			user := testkit.SeedUserWithAccount(t, env.DB, env.JWTSecret())
			xToken := "x-token-" + uuid.New().String()
			testkit.SeedPlatformConnection(t, env.DB, user.AccountID, "x", xToken)
			post := testkit.SeedPost(t, env.DB, user.AccountID, testkit.PostOpts{})

			env.X.ExpectCreateTweet(t).
				ForAuth("Bearer "+xToken).
				ReturnJSON(http.StatusCreated, map[string]any{"data": map[string]any{"id": "tweet-" + uuid.New().String()[:8]}}).
				Times(1, t)

			require.Equal(t, http.StatusOK, publishPostToX(t, outage.BaseURL, user, post))

			testkit.WaitFor(t, func() bool {
				platformPosts, err := env.DB.GetPlatformPostsByPostID(context.Background(), post.ID)
				return err == nil && len(platformPosts) == 1 && platformPosts[0].Status == tt.wantStatus
			}, "platform post of "+post.ID.String()+" is "+tt.wantStatus)
		})
	}
}
