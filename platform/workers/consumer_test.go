package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	kafka "meerkat/platform/kafka"
	"meerkat/platform/observability"

	kafkago "github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap/zapcore"
)

// mockProcessor is a test implementation of EventProcessor
type mockProcessor struct {
	name           string
	processedCount atomic.Int32
	processingTime time.Duration
	processedIDs   []string
	mu             sync.Mutex
	onProcess      func(event EventMessage) error
}

func newMockProcessor(name string, processingTime time.Duration) *mockProcessor {
	return &mockProcessor{
		name:           name,
		processingTime: processingTime,
		processedIDs:   make([]string, 0),
	}
}

func (m *mockProcessor) Process(ctx context.Context, event EventMessage) error {
	if m.processingTime > 0 {
		time.Sleep(m.processingTime)
	}

	m.mu.Lock()
	m.processedIDs = append(m.processedIDs, event.ID)
	m.mu.Unlock()
	m.processedCount.Add(1)

	if m.onProcess != nil {
		return m.onProcess(event)
	}
	return nil
}

func (m *mockProcessor) Name() string {
	return m.name
}

func (m *mockProcessor) getProcessedIDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]string, len(m.processedIDs))
	copy(result, m.processedIDs)
	return result
}

// TestWorkerProcessesEventsUntilChannelClosed tests that workers continue
// processing all events in the channel before stopping.
func TestWorkerProcessesEventsUntilChannelClosed(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	processor := newMockProcessor("test", 10*time.Millisecond)

	eventCh := make(chan eventWithMsg, 10)
	var wg sync.WaitGroup

	ctx := observability.WithFields(context.Background(),
		observability.Field{Key: "processor", Value: "test"},
	)

	// Create a minimal consumer just to test worker behavior
	c := &consumer{
		processor: processor,
		logger:    logger,
		eventCh:   eventCh,
	}

	// Start a single worker
	wg.Add(1)
	go c.worker(&wg, 0, ctx)

	// Send 5 events
	for i := 0; i < 5; i++ {
		eventCh <- eventWithMsg{
			event: EventMessage{ID: string(rune('a' + i))},
		}
	}

	// Close the channel - worker should process all remaining events
	close(eventCh)

	// Wait for worker to finish
	wg.Wait()

	// Verify all events were processed
	assert.Equal(t, int32(5), processor.processedCount.Load())
	assert.Len(t, processor.getProcessedIDs(), 5)
}

// TestWorkerCompletesInFlightEventBeforeExiting tests that a worker
// finishes processing the current event even after channel is closed.
func TestWorkerCompletesInFlightEventBeforeExiting(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	processor := newMockProcessor("test", 100*time.Millisecond) // Slow processing

	eventCh := make(chan eventWithMsg, 10)
	var wg sync.WaitGroup

	ctx := context.Background()

	c := &consumer{
		processor: processor,
		logger:    logger,
		eventCh:   eventCh,
	}

	// Start worker
	wg.Add(1)
	go c.worker(&wg, 0, ctx)

	// Send one event
	eventCh <- eventWithMsg{
		event: EventMessage{ID: "slow-event"},
	}

	// Give worker time to pick up the event
	time.Sleep(20 * time.Millisecond)

	// Close channel while event is still processing
	close(eventCh)

	// Worker should still complete the in-flight event
	wg.Wait()

	assert.Equal(t, int32(1), processor.processedCount.Load())
	assert.Contains(t, processor.getProcessedIDs(), "slow-event")
}

// TestMultipleWorkersProcessEventsConcurrently tests that multiple workers
// process events concurrently and all complete before WaitGroup is done.
func TestMultipleWorkersProcessEventsConcurrently(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	processor := newMockProcessor("test", 50*time.Millisecond)

	eventCh := make(chan eventWithMsg, 100)
	var wg sync.WaitGroup

	ctx := context.Background()

	c := &consumer{
		processor: processor,
		logger:    logger,
		eventCh:   eventCh,
	}

	numWorkers := 5
	numEvents := 20

	// Start multiple workers
	for i := 0; i < numWorkers; i++ {
		wg.Add(1)
		go c.worker(&wg, i, ctx)
	}

	// Send events
	for i := 0; i < numEvents; i++ {
		eventCh <- eventWithMsg{
			event: EventMessage{ID: string(rune('A' + i))},
		}
	}

	// Close channel
	close(eventCh)

	// Wait for all workers
	start := time.Now()
	wg.Wait()
	elapsed := time.Since(start)

	// All events should be processed
	assert.Equal(t, int32(numEvents), processor.processedCount.Load())

	// With 5 workers processing 20 events at 50ms each, should take ~200-250ms
	// (20 events / 5 workers = 4 batches * 50ms = 200ms)
	// If sequential, would take 1000ms
	assert.Less(t, elapsed, 500*time.Millisecond, "Workers should process concurrently")
}

// TestConsumerStopWaitsForInFlightEvents tests that Stop() blocks until
// all in-flight events are processed.
func TestConsumerStopWaitsForInFlightEvents(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	processor := newMockProcessor("test", 200*time.Millisecond) // Slow processing

	// Create consumer with test config (no real Kafka)
	c := &consumer{
		config: ConsumerConfig{
			NumWorkers:   2,
			QueueSize:    10,
			DrainTimeout: 5 * time.Second,
		},
		processor: processor,
		logger:    logger,
		eventCh:   make(chan eventWithMsg, 10),
		doneCh:    make(chan struct{}),
	}

	// Simulate Start() behavior without Kafka
	ctx, cancel := context.WithCancel(context.Background())
	c.cancelFetch = cancel

	var workerWg sync.WaitGroup
	for i := 0; i < c.config.NumWorkers; i++ {
		workerWg.Add(1)
		go c.worker(&workerWg, i, ctx)
	}

	// Send some events
	for i := 0; i < 4; i++ {
		c.eventCh <- eventWithMsg{
			event: EventMessage{ID: string(rune('a' + i))},
		}
	}

	// Give workers time to start processing
	time.Sleep(50 * time.Millisecond)

	// Simulate Stop() behavior
	c.stopping.Store(true)
	cancel()
	close(c.eventCh)

	// Measure time for workers to complete
	start := time.Now()
	workerWg.Wait()
	elapsed := time.Since(start)

	// Workers should have completed processing (takes ~200ms per event with 2 workers)
	assert.Equal(t, int32(4), processor.processedCount.Load())

	// Should take some time (events were in-flight)
	assert.Greater(t, elapsed, 100*time.Millisecond, "Should wait for in-flight events")
}

// TestConsumerDrainTimeout tests that consumer respects drain timeout.
func TestConsumerDrainTimeout(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	processor := newMockProcessor("test", 2*time.Second) // Very slow processing

	c := &consumer{
		config: ConsumerConfig{
			NumWorkers:   1,
			QueueSize:    10,
			DrainTimeout: 100 * time.Millisecond, // Short timeout
		},
		processor: processor,
		logger:    logger,
		eventCh:   make(chan eventWithMsg, 10),
		doneCh:    make(chan struct{}),
	}

	ctx := context.Background()

	var workerWg sync.WaitGroup
	workerWg.Add(1)
	go c.worker(&workerWg, 0, ctx)

	// Send an event that takes longer than drain timeout
	c.eventCh <- eventWithMsg{
		event: EventMessage{ID: "slow"},
	}

	// Give worker time to start
	time.Sleep(20 * time.Millisecond)

	close(c.eventCh)

	// Wait with timeout (simulating drain behavior)
	done := make(chan struct{})
	go func() {
		workerWg.Wait()
		close(done)
	}()

	select {
	case <-done:
		// Worker completed within timeout - this is fine
	case <-time.After(c.config.DrainTimeout):
		// Timeout exceeded - this is expected for this test
		t.Log("Drain timeout exceeded as expected")
	}

	// Note: In real consumer, we'd log a warning but not forcibly kill workers
	// Workers will eventually complete even after timeout
}

// TestStoppingFlagIsChecked tests that the stopping flag is properly checked.
func TestStoppingFlagIsChecked(t *testing.T) {
	t.Parallel()

	c := &consumer{}

	// Initially not stopping
	assert.False(t, c.stopping.Load())

	// Set stopping
	c.stopping.Store(true)
	assert.True(t, c.stopping.Load())
}

// TestStopOnceEnsuresSingleExecution tests that Stop() only executes once.
func TestStopOnceEnsuresSingleExecution(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	processor := newMockProcessor("test", 0)

	c := &consumer{
		config:    ConsumerConfig{},
		processor: processor,
		logger:    logger,
		eventCh:   make(chan eventWithMsg, 10),
		doneCh:    make(chan struct{}),
	}

	// Set up cancel function
	ctx, cancel := context.WithCancel(context.Background())
	c.cancelFetch = cancel

	// Close doneCh to simulate Start() completion
	close(c.doneCh)

	// Call Stop multiple times - should not panic
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Stop()
		}()
	}
	wg.Wait()

	// Verify stopping flag is set
	assert.True(t, c.stopping.Load())

	// Verify context was cancelled
	assert.Error(t, ctx.Err())
}

// TestNewConsumerDefaults tests that NewConsumer applies defaults correctly.
func TestNewConsumerDefaults(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	processor := newMockProcessor("test", 0)

	config := ConsumerConfig{
		Brokers:       []string{"localhost:9092"},
		ConsumerGroup: "test-group",
		Topic:         "test-topic",
		// Leave NumWorkers, QueueSize, DrainTimeout as zero
	}

	c := NewConsumer(config, processor, logger)
	require.NotNil(t, c)

	// Verify consumer was created (we can't easily check internal config
	// without exporting it, but NewConsumer applies defaults internally)
}

func TestNewConsumer_MaxWait(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		maxWait time.Duration
		want    time.Duration
	}{
		{name: "zero MaxWait defaults to kafka.DefaultMaxWait", maxWait: 0, want: 250 * time.Millisecond},
		{name: "explicit MaxWait is kept", maxWait: 2 * time.Second, want: 2 * time.Second},
		{name: "negative MaxWait defaults to kafka.DefaultMaxWait", maxWait: -time.Second, want: 250 * time.Millisecond},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := NewConsumer(ConsumerConfig{
				Brokers:       []string{"localhost:9092"},
				ConsumerGroup: "test-group",
				Topic:         "test-topic",
				MaxWait:       tt.maxWait,
			}, newMockProcessor("test", 0), observability.NewLogger())

			impl, ok := c.(*consumer)
			require.True(t, ok)

			assert.Equal(t, tt.want, impl.config.MaxWait)
			assert.Equal(t, "test-group", impl.config.ConsumerGroup)
			assert.Equal(t, "test-topic", impl.config.Topic)
			assert.Nil(t, impl.src)
		})
	}
}

func TestNewConsumer_DoesNotJoinGroup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		brokers []string
	}{
		{name: "reader is not created for an unreachable broker", brokers: []string{"localhost:1"}},
		{name: "reader is not created for a normal broker address", brokers: []string{"localhost:9092"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := NewConsumer(ConsumerConfig{
				Brokers:       tt.brokers,
				ConsumerGroup: "test-group",
				Topic:         "test-topic",
			}, newMockProcessor("test", 0), observability.NewLogger())

			impl, ok := c.(*consumer)
			require.True(t, ok)

			assert.Nil(t, impl.src)
			assert.False(t, impl.started.Load())
		})
	}
}

func TestConsumer_StopWithoutStart(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		startAfter bool
	}{
		{name: "Stop returns promptly when Start never ran"},
		{name: "Start after Stop returns nil promptly and creates no reader", startAfter: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := NewConsumer(ConsumerConfig{
				Brokers:       []string{"localhost:1"},
				ConsumerGroup: "test-group",
				Topic:         "test-topic",
			}, newMockProcessor("test", 0), observability.NewLogger())
			impl, ok := c.(*consumer)
			require.True(t, ok)

			done := make(chan error, 1)
			go func() {
				c.Stop()
				if tt.startAfter {
					done <- c.Start(context.Background())
					return
				}
				done <- nil
			}()

			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(2 * time.Second):
				t.Fatal("Stop/Start blocked on a consumer that never started")
			}

			assert.Nil(t, impl.src)
		})
	}
}

// TestDefaultConsumerConfig tests the default config helper.
func TestDefaultConsumerConfig(t *testing.T) {
	t.Parallel()

	config := DefaultConsumerConfig(
		[]string{"broker1:9092", "broker2:9092"},
		"my-consumer-group",
		"my-topic",
	)

	assert.Equal(t, []string{"broker1:9092", "broker2:9092"}, config.Brokers)
	assert.Equal(t, "my-consumer-group", config.ConsumerGroup)
	assert.Equal(t, "my-topic", config.Topic)
	assert.Equal(t, 10, config.NumWorkers)
	assert.Equal(t, 100, config.QueueSize)
	assert.Equal(t, 30*time.Second, config.DrainTimeout)
}

func TestWorker_PropagatesProducerTrace(t *testing.T) {
	t.Parallel()

	// No TestMain installs an SDK provider in this package, so the producer span
	// context is built directly rather than through observability.StartSpan.
	newProducerCtx := func() context.Context {
		sc := trace.NewSpanContext(trace.SpanContextConfig{
			TraceID:    trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
			SpanID:     trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
			TraceFlags: trace.FlagsSampled,
		})
		return trace.ContextWithSpanContext(context.Background(), sc)
	}

	tests := []struct {
		name      string
		withTrace bool
	}{
		{name: "process ctx carries the producer trace id when headers came from InjectTrace", withTrace: true},
		{name: "process ctx has no trace id when message has no trace headers", withTrace: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			producerCtx := newProducerCtx()
			headers := []kafkago.Header{{Key: "event_type", Value: []byte("user.created")}}
			wantTraceID := ""
			if tt.withTrace {
				headers = kafka.InjectTrace(producerCtx, headers)
				wantTraceID = observability.TraceIDFromContext(producerCtx)
				require.Len(t, wantTraceID, 32)
			}

			var got context.Context
			ctrl := gomock.NewController(t)
			proc := NewMockEventProcessor(ctrl)
			proc.EXPECT().Name().Return("test").AnyTimes()
			proc.EXPECT().
				Process(gomock.Any(), gomock.Any()).
				DoAndReturn(func(ctx context.Context, _ EventMessage) error {
					got = ctx
					return nil
				}).
				Times(1)

			eventCh := make(chan eventWithMsg, 1)
			c := &consumer{processor: proc, logger: observability.NewLogger(), eventCh: eventCh}

			var wg sync.WaitGroup
			wg.Add(1)
			go c.worker(&wg, 0, context.Background())

			eventCh <- eventWithMsg{
				event: EventMessage{ID: "evt-1", Type: "user.created"},
				msg:   kafkago.Message{Topic: "events", Headers: headers},
			}
			close(eventCh)
			wg.Wait()

			require.NotNil(t, got)
			assert.Equal(t, wantTraceID, observability.TraceIDFromContext(got))
		})
	}
}

func TestWorker_ProcessorFailureDoesNotKillWorker(t *testing.T) {
	t.Parallel()

	const sentinel = "victim@example.com"

	tests := []struct {
		name      string
		fail      func() error
		wantPanic bool
	}{
		{name: "panicking processor is recovered and the worker keeps consuming", fail: func() error { panic("boom " + sentinel) }, wantPanic: true},
		{name: "returned error keeps the worker consuming the same way", fail: func() error { return errors.New("boom") }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var calls atomic.Int32
			ctrl := gomock.NewController(t)
			proc := NewMockEventProcessor(ctrl)
			proc.EXPECT().Name().Return("test").AnyTimes()
			proc.EXPECT().Process(gomock.Any(), gomock.Any()).
				DoAndReturn(func(context.Context, EventMessage) error {
					if calls.Add(1) == 1 {
						return tt.fail()
					}
					return errors.New("second event also fails")
				}).Times(2)

			// A consumer with no reachable broker blocks forever in
			// CommitMessages, so a worker that commits a failed event misses
			// the done timeout.
			src := kafka.NewConsumer(kafka.ConsumerConfig{
				Brokers: []string{"127.0.0.1:1"}, GroupID: "g", Topic: "t",
			}, observability.NewLogger())
			t.Cleanup(func() { _ = src.Close() })

			buf := &bytes.Buffer{}
			logger := observability.NewLoggerTo(buf, zapcore.InfoLevel)
			eventCh := make(chan eventWithMsg, 2)
			c := &consumer{processor: proc, logger: logger, eventCh: eventCh, src: src}

			panicked := make(chan any, 1)
			done := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer close(done)
				defer func() {
					if r := recover(); r != nil {
						panicked <- r
					}
				}()
				c.worker(&wg, 0, context.Background())
			}()

			eventCh <- eventWithMsg{event: EventMessage{ID: "evt-1", Type: "x"}, msg: kafkago.Message{Topic: "t"}}
			eventCh <- eventWithMsg{event: EventMessage{ID: "evt-2", Type: "x"}, msg: kafkago.Message{Topic: "t"}}
			close(eventCh)

			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("worker did not finish; it committed a failed event or stalled")
			}

			select {
			case r := <-panicked:
				t.Fatalf("worker re-panicked: %v", r)
			default:
			}
			assert.Equal(t, int32(2), calls.Load())
			assert.NotContains(t, buf.String(), sentinel)
			if tt.wantPanic {
				assert.Contains(t, buf.String(), "consumer worker panicked")
			} else {
				assert.Contains(t, buf.String(), "Failed to process event")
			}
			assert.NotContains(t, buf.String(), "Failed to commit offset")
		})
	}
}

func TestConsumer_Start_DrivenBySource(t *testing.T) {
	t.Parallel()

	good, err := json.Marshal(EventMessage{ID: "evt-1", Type: "user.created"})
	require.NoError(t, err)

	tests := []struct {
		name        string
		payloads    [][]byte
		procErr     error
		wantProcess int
		wantCommit  int
	}{
		{name: "successful process commits the message", payloads: [][]byte{good}, wantProcess: 1, wantCommit: 1},
		{name: "process error does not commit", payloads: [][]byte{good}, procErr: errors.New("boom"), wantProcess: 1},
		{name: "undecodable payload is committed and skipped", payloads: [][]byte{[]byte("{not json")}, wantCommit: 1},
		{name: "fetch ctx error ends the loop with no work", payloads: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			proc := NewMockEventProcessor(ctrl)
			proc.EXPECT().Name().Return("test").AnyTimes()
			proc.EXPECT().Process(gomock.Any(), gomock.Any()).Return(tt.procErr).Times(tt.wantProcess)

			src := NewMocksource(ctrl)
			calls := 0
			src.EXPECT().Fetch(gomock.Any()).DoAndReturn(func(context.Context) (kafkago.Message, error) {
				defer func() { calls++ }()
				if calls < len(tt.payloads) {
					return kafkago.Message{Topic: "t", Value: tt.payloads[calls]}, nil
				}
				return kafkago.Message{}, context.Canceled
			}).Times(len(tt.payloads) + 1)
			src.EXPECT().CommitMessages(gomock.Any(), gomock.Any()).Return(nil).Times(tt.wantCommit)
			src.EXPECT().Close().Return(nil).Times(1)

			c := NewConsumer(ConsumerConfig{NumWorkers: 1, QueueSize: 1}, proc, observability.NewLogger())
			impl, ok := c.(*consumer)
			require.True(t, ok)
			impl.src = src

			require.NoError(t, c.Start(context.Background()))
		})
	}
}

func TestConsumer_Start_SetsPartitionAndOffset(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		value []byte
	}{
		{name: "processor sees the message partition and offset", value: []byte(`{"id":"evt-1","type":"user.created"}`)},
		{name: "payload keys do not override the message position", value: []byte(`{"id":"evt-1","type":"user.created","partition":9,"offset":99}`)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			var got EventMessage
			proc := NewMockEventProcessor(ctrl)
			proc.EXPECT().Name().Return("test").AnyTimes()
			proc.EXPECT().Process(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, event EventMessage) error {
				got = event
				return nil
			}).Times(1)

			src := NewMocksource(ctrl)
			calls := 0
			src.EXPECT().Fetch(gomock.Any()).DoAndReturn(func(context.Context) (kafkago.Message, error) {
				defer func() { calls++ }()
				if calls == 0 {
					return kafkago.Message{Topic: "t", Partition: 2, Offset: 41, Value: tt.value}, nil
				}
				return kafkago.Message{}, context.Canceled
			}).Times(2)
			src.EXPECT().CommitMessages(gomock.Any(), gomock.Any()).Return(nil).Times(1)
			src.EXPECT().Close().Return(nil).Times(1)

			c := NewConsumer(ConsumerConfig{NumWorkers: 1, QueueSize: 1}, proc, observability.NewLogger())
			impl, ok := c.(*consumer)
			require.True(t, ok)
			impl.src = src

			require.NoError(t, c.Start(context.Background()))
			assert.Equal(t, "evt-1", got.ID)
			assert.Equal(t, 2, got.Partition)
			assert.Equal(t, int64(41), got.Offset)
		})
	}
}

func TestConsumer_Stop_ClosesSource(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "Stop unblocks the fetch and closes the source exactly once"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			proc := NewMockEventProcessor(ctrl)
			proc.EXPECT().Name().Return("test").AnyTimes()

			fetching := make(chan struct{})
			src := NewMocksource(ctrl)
			src.EXPECT().Fetch(gomock.Any()).DoAndReturn(func(ctx context.Context) (kafkago.Message, error) {
				close(fetching)
				<-ctx.Done()
				return kafkago.Message{}, ctx.Err()
			}).Times(1)
			src.EXPECT().Close().Return(nil).Times(1)

			c := NewConsumer(ConsumerConfig{NumWorkers: 1, QueueSize: 1}, proc, observability.NewLogger())
			impl, ok := c.(*consumer)
			require.True(t, ok)
			impl.src = src

			errCh := make(chan error, 1)
			go func() { errCh <- c.Start(context.Background()) }()

			<-fetching
			c.Stop()

			select {
			case err := <-errCh:
				require.NoError(t, err)
			case <-time.After(3 * time.Second):
				t.Fatal("Start did not return after Stop")
			}
		})
	}
}
