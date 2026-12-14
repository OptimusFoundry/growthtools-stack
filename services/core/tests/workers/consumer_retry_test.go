//go:build integration

package workers

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"meerkat/platform/kafka"
	platformmetrics "meerkat/platform/observability/metrics"
	platformworkers "meerkat/platform/workers"
	"meerkat/services/core/internal/workers/consume"
	"meerkat/services/core/tests/testenv"
	"meerkat/services/core/tests/testkit"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const retriesExhaustedMetric = "lp_consumer_retries_exhausted_total"

// recordingProcessor is the fake handler of these tests. A test sets handle
// and reads the counters that it records.
type recordingProcessor struct {
	mu     sync.Mutex
	calls  map[string]int
	work   map[string]int
	handle func(ctx context.Context, event kafka.EventMessage, call int) error
}

func newRecordingProcessor(handle func(ctx context.Context, event kafka.EventMessage, call int) error) *recordingProcessor {
	return &recordingProcessor{calls: map[string]int{}, work: map[string]int{}, handle: handle}
}

func (p *recordingProcessor) Name() string { return "recording-processor" }

func (p *recordingProcessor) Process(ctx context.Context, event kafka.EventMessage) error {
	p.mu.Lock()
	p.calls[event.ID]++
	call := p.calls[event.ID]
	p.mu.Unlock()
	return p.handle(ctx, event, call)
}

func (p *recordingProcessor) recordWork(eventID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.work[eventID]++
}

func (p *recordingProcessor) callsOf(eventID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls[eventID]
}

func (p *recordingProcessor) workOf(eventID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.work[eventID]
}

// retryTopicFixture is a topic and a group of a random name, with a running consumer.
type retryTopicFixture struct {
	topic string
	group string
}

// startRetryConsumer makes a topic with 3 partitions, and starts a platform consumer on it
// with the retry wrapper. The consumer stops at cleanup.
func startRetryConsumer(t *testing.T, processor *recordingProcessor, registry *platformmetrics.Registry) retryTopicFixture {
	t.Helper()
	env := testenv.GlobalEnv
	brokerList := env.Cfg.Kafka.BrokerList()

	suffix := uuid.New().String()[:8]
	topicFixture := retryTopicFixture{topic: "meerkat.test-retry-" + suffix, group: "meerkat.test-retry-" + suffix + ".group"}

	ensureCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	require.NoError(t, kafka.EnsureTopics(ensureCtx, brokerList, []kafka.TopicSpec{{Name: topicFixture.topic, Partitions: 3}}))

	testkit.WaitFor(t, func() bool {
		_, err := kafka.GroupLag(context.Background(), brokerList, topicFixture.group, topicFixture.topic)
		return err == nil
	}, "topic "+topicFixture.topic+" is available")

	retrying := consume.WithRetry(processor, consume.RetryConfig{
		Group:   topicFixture.group,
		Topic:   topicFixture.topic,
		Waits:   []time.Duration{10 * time.Millisecond, 10 * time.Millisecond},
		Metrics: registry,
		Logger:  env.Deps.Logger,
	})
	consumerConfig := platformworkers.DefaultConsumerConfig(brokerList, topicFixture.group, topicFixture.topic)
	// Production runs one worker. With more, a late commit of a lower offset can move the group offset back.
	consumerConfig.NumWorkers = 1
	consumer := platformworkers.NewConsumer(consumerConfig, retrying, env.Deps.Logger)

	started := make(chan struct{})
	go func() {
		defer close(started)
		_ = consumer.Start(context.Background())
	}()
	t.Cleanup(func() {
		consumer.Stop()
		<-started
	})
	return topicFixture
}

// produceEvent writes one Writer-shaped envelope with a partition key.
func produceEvent(t *testing.T, topic, eventID, partitionKey string, data map[string]interface{}) {
	t.Helper()
	env := testenv.GlobalEnv
	producer := kafka.NewProducer(kafka.ProducerConfig{
		Brokers: env.Cfg.Kafka.BrokerList(), Topic: topic, Profile: kafka.ProfileDurable,
	}, env.Deps.Logger)
	defer producer.Close()

	require.NoError(t, producer.PublishEvent(context.Background(), kafka.EventMessage{
		ID:           eventID,
		Type:         "test.event",
		AccountID:    uuid.New().String(),
		Data:         data,
		Timestamp:    time.Now().UTC().Format(time.RFC3339Nano),
		PartitionKey: partitionKey,
	}))
}

func waitForLagZero(t *testing.T, topicFixture retryTopicFixture) {
	t.Helper()
	brokerList := testenv.GlobalEnv.Cfg.Kafka.BrokerList()
	testkit.WaitFor(t, func() bool {
		lag, err := kafka.GroupLag(context.Background(), brokerList, topicFixture.group, topicFixture.topic)
		return err == nil && lag.Messages == 0
	}, "lag of "+topicFixture.group+" is 0")
}

func exhaustedPoints(points []platformmetrics.Point) []platformmetrics.Point {
	matching := make([]platformmetrics.Point, 0)
	for _, point := range points {
		if point.Name == retriesExhaustedMetric {
			matching = append(matching, point)
		}
	}
	return matching
}

func TestConsumerRetry_failsTwiceThenSucceedsOnRealKafka(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		failFirst int
		wantCalls int
	}{
		{name: "handler that fails twice is called 3 times and does not exhaust", failFirst: 2, wantCalls: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			registry, metricsKit := platformmetrics.NewTest()
			processor := newRecordingProcessor(func(_ context.Context, _ kafka.EventMessage, call int) error {
				if call <= tt.failFirst {
					return assert.AnError
				}
				return nil
			})
			topicFixture := startRetryConsumer(t, processor, registry)

			eventID := uuid.New().String()
			produceEvent(t, topicFixture.topic, eventID, eventID, map[string]interface{}{"k": "v"})

			testkit.WaitFor(t, func() bool { return processor.callsOf(eventID) >= tt.wantCalls }, "3 calls of event "+eventID)
			waitForLagZero(t, topicFixture)

			assert.Equal(t, tt.wantCalls, processor.callsOf(eventID))
			assert.Empty(t, exhaustedPoints(metricsKit.Collect(t)))
		})
	}
}

func TestConsumerRetry_alwaysFailingEventDoesNotBlockNext(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "event that always fails is tried 3 times, logged and counted, and the next event runs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := testenv.GlobalEnv
			registry, metricsKit := platformmetrics.NewTest()
			failingEventID := "failing-" + uuid.New().String()
			nextEventID := "next-" + uuid.New().String()
			processor := newRecordingProcessor(func(_ context.Context, event kafka.EventMessage, _ int) error {
				if event.ID == failingEventID {
					return assert.AnError
				}
				return nil
			})
			topicFixture := startRetryConsumer(t, processor, registry)

			partitionKey := uuid.New().String()
			produceEvent(t, topicFixture.topic, failingEventID, partitionKey, map[string]interface{}{"k": "v"})
			produceEvent(t, topicFixture.topic, nextEventID, partitionKey, map[string]interface{}{"k": "v"})

			testkit.WaitFor(t, func() bool { return processor.callsOf(nextEventID) >= 1 }, "next event "+nextEventID+" is processed")
			waitForLagZero(t, topicFixture)

			assert.Equal(t, 3, processor.callsOf(failingEventID))
			assert.Equal(t, 1, processor.callsOf(nextEventID))

			errorLines := 0
			for _, line := range strings.Split(env.Logs(), "\n") {
				if strings.Contains(line, failingEventID) && strings.Contains(line, "error") && strings.Contains(line, "event failed after the last try") {
					errorLines++
				}
			}
			assert.Equal(t, 1, errorLines, "one error log line holds the ID of the failing event")

			points := exhaustedPoints(metricsKit.Collect(t))
			require.Len(t, points, 1)
			assert.InDelta(t, 1, points[0].Value, 0.001)
			assert.Equal(t, topicFixture.group, points[0].Attrs["group"])
		})
	}
}
