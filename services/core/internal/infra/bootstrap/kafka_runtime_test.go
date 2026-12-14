package bootstrap

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	platformbootstrap "meerkat/platform/bootstrap"
	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/topics"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const runtimeTestTimeout = 5 * time.Second

var (
	errBrokerDown = errors.New("broker down")
	consumerNames = []string{"group-a", "group-b", "group-c"}
)

// eventLog records the steps of the fakes from many goroutines.
type eventLog struct {
	mu     sync.Mutex
	events []string
}

func (l *eventLog) add(event string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event)
}

func (l *eventLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.events...)
}

func (l *eventLog) indexOf(event string) int {
	for i, got := range l.all() {
		if got == event {
			return i
		}
	}
	return -1
}

// fakeConsumer is a platformworkers.EventConsumer that records Start and Stop.
type fakeConsumer struct {
	name       string
	log        *eventLog
	topicsDone *atomic.Bool

	starts     atomic.Int32
	earlyStart atomic.Bool
	started    chan struct{}
	returned   chan struct{}
	stopCh     chan struct{}
	startOnce  sync.Once
	stopOnce   sync.Once
}

func newFakeConsumer(name string, log *eventLog, topicsDone *atomic.Bool) *fakeConsumer {
	return &fakeConsumer{
		name:       name,
		log:        log,
		topicsDone: topicsDone,
		started:    make(chan struct{}),
		returned:   make(chan struct{}),
		stopCh:     make(chan struct{}),
	}
}

func (c *fakeConsumer) Start(ctx context.Context) error {
	defer close(c.returned)
	c.starts.Add(1)
	if !c.topicsDone.Load() {
		c.earlyStart.Store(true)
	}
	c.log.add("consumer-start:" + c.name)
	c.startOnce.Do(func() { close(c.started) })
	select {
	case <-ctx.Done():
	case <-c.stopCh:
	}
	return nil
}

func (c *fakeConsumer) Stop() {
	c.log.add("consumer-stop:" + c.name)
	c.stopOnce.Do(func() { close(c.stopCh) })
}

// fakePublisher is a publisherRunner that records the context of its Start.
type fakePublisher struct {
	log        *eventLog
	topicsDone *atomic.Bool
	blockStop  chan struct{} // when set, Stop waits for it

	starts           atomic.Int32
	earlyStart       atomic.Bool
	startCtx         atomic.Pointer[context.Context]
	stopSawCtxErr    atomic.Pointer[error]
	started          chan struct{}
	startReturned    chan struct{}
	stopCh           chan struct{}
	startOnce        sync.Once
	stopOnce         sync.Once
	startReturnedOne sync.Once
}

func newFakePublisher(log *eventLog, topicsDone *atomic.Bool) *fakePublisher {
	return &fakePublisher{
		log:           log,
		topicsDone:    topicsDone,
		started:       make(chan struct{}),
		startReturned: make(chan struct{}),
		stopCh:        make(chan struct{}),
	}
}

func (p *fakePublisher) Start(ctx context.Context) {
	defer p.startReturnedOne.Do(func() { close(p.startReturned) })
	p.starts.Add(1)
	if !p.topicsDone.Load() {
		p.earlyStart.Store(true)
	}
	p.startCtx.Store(&ctx)
	p.log.add("publisher-start")
	p.startOnce.Do(func() { close(p.started) })
	select {
	case <-ctx.Done():
	case <-p.stopCh:
	}
}

func (p *fakePublisher) Stop() {
	if ctxPtr := p.startCtx.Load(); ctxPtr != nil {
		err := (*ctxPtr).Err()
		p.stopSawCtxErr.Store(&err)
	}
	p.log.add("publisher-stop")
	if p.blockStop != nil {
		<-p.blockStop
	}
	p.stopOnce.Do(func() { close(p.stopCh) })
}

// runtimeFixture holds Dependencies with fake consumers, a fake publisher and a scripted ensure.
type runtimeFixture struct {
	deps         *Dependencies
	log          *eventLog
	consumers    []*fakeConsumer
	publisher    *fakePublisher
	topicsDone   *atomic.Bool
	ensureCalls  atomic.Int32
	ensureBroker atomic.Pointer[[]string]
	ensureSpecs  atomic.Pointer[[]kafka.TopicSpec]
	waited       chan struct{}
}

// newRuntimeFixture builds the fixture. ensure fails `failures` times (negative: always) and then succeeds.
// With blockWait the retry wait blocks until the context ends; otherwise it returns at once.
func newRuntimeFixture(failures int, blockWait bool) *runtimeFixture {
	fixture := &runtimeFixture{
		log:        &eventLog{},
		topicsDone: &atomic.Bool{},
		waited:     make(chan struct{}, 64),
	}
	runtimeConsumers := make([]runtimeConsumer, 0, len(consumerNames))
	for _, name := range consumerNames {
		consumer := newFakeConsumer(name, fixture.log, fixture.topicsDone)
		fixture.consumers = append(fixture.consumers, consumer)
		runtimeConsumers = append(runtimeConsumers, runtimeConsumer{Name: name, Consumer: consumer})
	}
	fixture.publisher = newFakePublisher(fixture.log, fixture.topicsDone)

	fixture.deps = &Dependencies{
		Logger:    observability.NewLogger(),
		brokers:   []string{"broker-1:9092", "broker-2:9092"},
		consumers: runtimeConsumers,
		publisher: fixture.publisher,
		ensure: func(_ context.Context, brokers []string, specs []kafka.TopicSpec) error {
			call := int(fixture.ensureCalls.Add(1))
			fixture.ensureBroker.Store(&brokers)
			fixture.ensureSpecs.Store(&specs)
			if failures < 0 || call <= failures {
				return errBrokerDown
			}
			fixture.topicsDone.Store(true)
			return nil
		},
		ensureWait: func(ctx context.Context, _ time.Duration) error {
			select {
			case fixture.waited <- struct{}{}:
			default:
			}
			if blockWait {
				<-ctx.Done()
				return ctx.Err()
			}
			return ctx.Err()
		},
	}
	return fixture
}

func componentNames(components []platformbootstrap.Component) []string {
	names := make([]string, 0, len(components))
	for _, c := range components {
		names = append(names, c.Name)
	}
	return names
}

func componentNamed(t *testing.T, components []platformbootstrap.Component, name string) platformbootstrap.Component {
	t.Helper()
	for _, c := range components {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("component %q not found in %v", name, componentNames(components))
	return platformbootstrap.Component{}
}

func waitClosed(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(runtimeTestTimeout):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// stopAllWithin runs StopAll and fails if it does not return in time.
func stopAllWithin(t *testing.T, components []platformbootstrap.Component, within time.Duration) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		platformbootstrap.StopAll(components)
	}()
	select {
	case <-done:
	case <-time.After(within):
		t.Fatal("StopAll did not return in time")
	}
}

func TestKafkaRuntime_StartsConsumersAfterTopics(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		failures     int
		wantEnsures  int32
		wantTopicSet []string
	}{
		{
			name:         "starts no consumer and no publisher until ensure succeeds after 3 failures",
			failures:     3,
			wantEnsures:  4,
			wantTopicSet: topicNames(topics.Specs()),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fixture := newRuntimeFixture(tt.failures, false)
			components := fixture.deps.Components()
			wantNames := append(append([]string{"kafka-topics"}, consumerNames...), "outbox-publisher")
			require.Equal(t, wantNames, componentNames(components))

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			require.NoError(t, platformbootstrap.StartAll(ctx, fixture.deps.Logger, components))

			for _, consumer := range fixture.consumers {
				waitClosed(t, "consumer "+consumer.name+" start", consumer.started)
			}
			waitClosed(t, "publisher start", fixture.publisher.started)

			assert.Equal(t, tt.wantEnsures, fixture.ensureCalls.Load())
			assert.Equal(t, fixture.deps.brokers, *fixture.ensureBroker.Load())
			assert.Equal(t, tt.wantTopicSet, topicNames(*fixture.ensureSpecs.Load()))
			for _, consumer := range fixture.consumers {
				assert.False(t, consumer.earlyStart.Load(), "consumer %s started before topics were ready", consumer.name)
				assert.Equal(t, int32(1), consumer.starts.Load())
			}
			assert.False(t, fixture.publisher.earlyStart.Load(), "publisher started before topics were ready")
			assert.Equal(t, int32(1), fixture.publisher.starts.Load())

			cancel()
			stopAllWithin(t, components, runtimeTestTimeout)
		})
	}
}

func topicNames(specs []kafka.TopicSpec) []string {
	names := make([]string, 0, len(specs))
	for _, spec := range specs {
		names = append(names, spec.Name)
	}
	return names
}

func TestKafkaRuntime_StopDuringRetryEndsWaiters(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "ends the topic loop and each waiter when ensure never succeeds"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fixture := newRuntimeFixture(-1, true)
			components := fixture.deps.Components()
			require.Len(t, components, 1+len(consumerNames)+1)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var running sync.WaitGroup
			for _, c := range components {
				running.Add(1)
				go func() {
					defer running.Done()
					_ = c.Start(ctx)
				}()
			}
			waitClosed(t, "first ensure wait", fixture.waited)

			cancel()
			stopAllWithin(t, components, runtimeTestTimeout)

			returned := make(chan struct{})
			go func() { running.Wait(); close(returned) }()
			waitClosed(t, "the loop and the waiters to return", returned)
			assert.GreaterOrEqual(t, fixture.ensureCalls.Load(), int32(1))
			for _, consumer := range fixture.consumers {
				assert.Zero(t, consumer.starts.Load(), "consumer %s", consumer.name)
			}
			assert.Zero(t, fixture.publisher.starts.Load())
		})
	}
}

func TestKafkaRuntime_StopBeforeStartIsSafe(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		wantComponents int
	}{
		{name: "stops every component that never started without a panic or a block", wantComponents: 1 + 3 + 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fixture := newRuntimeFixture(0, false)
			components := fixture.deps.Components()
			require.Len(t, components, tt.wantComponents)

			stopAllWithin(t, components, runtimeTestTimeout)

			assert.Zero(t, fixture.publisher.starts.Load())
			assert.Contains(t, fixture.log.all(), "publisher-stop")
		})
	}
}

func TestKafkaRuntime_PublisherOutlivesWorkerContext(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "keeps the publisher context alive after the worker context ends and stops it after all consumers"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fixture := newRuntimeFixture(0, false)
			components := fixture.deps.Components()
			require.Len(t, components, 1+len(consumerNames)+1)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			require.NoError(t, platformbootstrap.StartAll(ctx, fixture.deps.Logger, components))
			waitClosed(t, "publisher start", fixture.publisher.started)
			for _, consumer := range fixture.consumers {
				waitClosed(t, "consumer "+consumer.name+" start", consumer.started)
			}

			cancel()
			for _, consumer := range fixture.consumers {
				waitClosed(t, "consumer "+consumer.name+" to see the cancel", consumer.returned)
			}
			startCtx := *fixture.publisher.startCtx.Load()
			assert.NoError(t, startCtx.Err(), "publisher context is cancelled before Stop")
			select {
			case <-fixture.publisher.startReturned:
				t.Fatal("publisher Start returned on the worker cancel")
			default:
			}

			stopAllWithin(t, components, runtimeTestTimeout)

			publisherStop := fixture.log.indexOf("publisher-stop")
			require.GreaterOrEqual(t, publisherStop, 0)
			for _, name := range consumerNames {
				consumerStop := fixture.log.indexOf("consumer-stop:" + name)
				require.GreaterOrEqual(t, consumerStop, 0, "consumer %s never stopped", name)
				assert.Less(t, consumerStop, publisherStop, "consumer %s stopped after the publisher", name)
			}
			sawErr := fixture.publisher.stopSawCtxErr.Load()
			require.NotNil(t, sawErr)
			assert.NoError(t, *sawErr, "publisher context ended before its Stop")
			waitClosed(t, "publisher Start to return after Stop", fixture.publisher.startReturned)
		})
	}
}

func TestKafkaRuntime_PublisherStopIsBounded(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		stopWithin time.Duration
		maxElapsed time.Duration
	}{
		{name: "returns once the stop bound passes while the publisher Stop blocks", stopWithin: 50 * time.Millisecond, maxElapsed: 2 * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fixture := newRuntimeFixture(0, false)
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			fixture.publisher.blockStop = release
			fixture.deps.publisherStopWithin = tt.stopWithin
			publisherComponent := componentNamed(t, fixture.deps.Components(), "outbox-publisher")
			assert.True(t, publisherComponent.Last, "the publisher stops after the consumers")

			stopped := make(chan struct{})
			started := time.Now()
			go func() {
				defer close(stopped)
				publisherComponent.Stop()
			}()

			waitClosed(t, "the bounded publisher stop", stopped)
			assert.Less(t, time.Since(started), tt.maxElapsed)
			assert.Contains(t, fixture.log.all(), "publisher-stop")
		})
	}
}
