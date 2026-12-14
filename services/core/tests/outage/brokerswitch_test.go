//go:build integration

package outage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/platform/outbox"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/tests/testenv"
	"meerkat/services/core/tests/testkit"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

var (
	errBrokerDown = errors.New("broker is down")
	errNoRoute    = errors.New("no route for topic")
)

// brokerState is the up or down state that every brokerSwitch of one test shares.
type brokerState struct {
	mu   sync.Mutex
	down bool
}

// brokerSwitch implements kafka.Publisher. While it is down, PublishEvent
// returns errBrokerDown. While it is up, it forwards to a real producer.
type brokerSwitch struct {
	state    *brokerState
	producer kafka.Publisher
}

func newBrokerSwitch() *brokerSwitch {
	return &brokerSwitch{state: &brokerState{}}
}

// forTopic returns a switch for one topic that shares the state of the root switch.
func (s *brokerSwitch) forTopic(brokers []string, topic string, logger *observability.Logger) *brokerSwitch {
	producer := kafka.NewProducer(kafka.ProducerConfig{Brokers: brokers, Topic: topic, Profile: kafka.ProfileDurable}, logger)
	return &brokerSwitch{state: s.state, producer: producer}
}

func (s *brokerSwitch) Down() {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	s.state.down = true
}

func (s *brokerSwitch) Up() {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	s.state.down = false
}

func (s *brokerSwitch) PublishEvent(ctx context.Context, event kafka.EventMessage) error {
	s.state.mu.Lock()
	down := s.state.down
	s.state.mu.Unlock()
	if down {
		return errBrokerDown
	}
	// The root switch is the default route of the publisher and has no producer.
	// A row on a topic outside topics.All() (left by another test package in the
	// shared database) reaches it, and must fail without a panic.
	if s.producer == nil {
		return errNoRoute
	}
	return s.producer.PublishEvent(ctx, event)
}

var _ kafka.Publisher = (*brokerSwitch)(nil)

// switchedPublisherFixture is a started outbox publisher whose broker is a switch.
type switchedPublisherFixture struct {
	brokerSwitch *brokerSwitch
	publisher    *outbox.Publisher
}

// startSwitchedPublisher builds a publisher that routes every topic to the
// switch, starts it, and stops it at cleanup. The switch starts up.
func startSwitchedPublisher(t *testing.T, env *testenv.Env) switchedPublisherFixture {
	t.Helper()
	logger := observability.NewLoggerTo(os.Stderr, zapcore.InfoLevel)
	brokers := env.Cfg.Kafka.BrokerList()

	rootSwitch := newBrokerSwitch()
	publisher := outbox.NewPublisher(env.DB.NewOutboxStore(), rootSwitch, logger, 100*time.Millisecond)
	for _, topic := range topics.All() {
		publisher.Route(topic, rootSwitch.forTopic(brokers, topic, logger))
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		publisher.Start(ctx)
	}()
	t.Cleanup(func() {
		publisher.Stop()
		cancel()
		<-done
	})
	return switchedPublisherFixture{brokerSwitch: rootSwitch, publisher: publisher}
}

// publishPostToX calls the publish endpoint for post with the token of user.
// env.AsUser signs the account ID as the user ID, which is not the seeded account,
// so the request carries the token of the seeded user.
func publishPostToX(t *testing.T, baseURL string, user testkit.SeedUser, post store.Post) int {
	t.Helper()
	requestBody, err := json.Marshal(map[string]any{"platforms": []string{"x"}})
	require.NoError(t, err)
	request, err := http.NewRequest(http.MethodPost, baseURL+"/api/protected/posts/"+post.ID.String()+"/publish", bytes.NewReader(requestBody))
	require.NoError(t, err)
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: "token", Value: user.Token})
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	return response.StatusCode
}
