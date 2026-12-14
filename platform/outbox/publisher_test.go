package outbox

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"meerkat/platform/kafka"
	"meerkat/platform/kafka/mocks"
	"meerkat/platform/observability"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap/zapcore"
)

const (
	tickInterval = 10 * time.Millisecond
	waitTimeout  = time.Second
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newTraceID() string {
	return strings.ReplaceAll(uuid.New().String(), "-", "")
}

func newRow(attempts int) Row {
	return Row{
		ID:        uuid.New(),
		AccountID: uuid.New(),
		Topic:     "meerkat.events",
		Key:       "run-" + uuid.New().String(),
		Type:      "run.started",
		Payload:   JSON{"run_id": uuid.New().String()},
		Attempts:  attempts,
		CreatedAt: time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC),
		TraceID:   newTraceID(),
	}
}

func awaitDone(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(waitTimeout):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestPublisher_Tick(t *testing.T) {
	t.Parallel()

	errBroker := errors.New("broker down")
	okRow := newRow(0)
	failRow := newRow(2)
	exhaustedRow := newRow(10)
	okRow2 := newRow(0)

	tests := []struct {
		name          string
		rows          []Row
		claimErr      error
		publishErrs   map[uuid.UUID]error
		wantPublished []uuid.UUID
		wantFailed    []uuid.UUID
		wantErrorLog  bool
	}{
		{
			name:          "publishes the row as an EventMessage then marks it published",
			rows:          []Row{okRow},
			wantPublished: []uuid.UUID{okRow.ID},
		},
		{
			name:          "marks a row failed on publish error and still publishes the others",
			rows:          []Row{failRow, okRow2},
			publishErrs:   map[uuid.UUID]error{failRow.ID: errBroker},
			wantPublished: []uuid.UUID{okRow2.ID},
			wantFailed:    []uuid.UUID{failRow.ID},
		},
		{
			name:         "keeps retrying a row at 10 attempts and logs at Error level",
			rows:         []Row{exhaustedRow},
			publishErrs:  map[uuid.UUID]error{exhaustedRow.ID: errBroker},
			wantFailed:   []uuid.UUID{exhaustedRow.ID},
			wantErrorLog: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockPublisherStore(ctrl)
			mockPub := mocks.NewMockPublisher(ctrl)
			logs := &syncBuffer{}
			p := NewPublisher(mockStore, mockPub, observability.NewLoggerTo(logs, zapcore.InfoLevel), tickInterval)

			byID := make(map[uuid.UUID]Row, len(tt.rows))
			for _, r := range tt.rows {
				byID[r.ID] = r
			}

			var mu sync.Mutex
			claimed := false
			published := map[uuid.UUID]bool{}
			failed := map[uuid.UUID]string{}
			total := len(tt.rows)
			done := make(chan struct{})
			var once sync.Once
			markSettled := func() {
				if len(published)+len(failed) == total {
					once.Do(func() { close(done) })
				}
			}

			mockStore.EXPECT().
				ClaimOutbox(gomock.Any(), gomock.Any(), 100, gomock.Any()).
				DoAndReturn(func(ctx context.Context, claimedBy string, _ int, _ time.Duration) ([]Row, error) {
					_, hasDeadline := ctx.Deadline()
					assert.True(t, hasDeadline, "claim runs under a timeout")
					assert.NotEmpty(t, claimedBy)
					mu.Lock()
					defer mu.Unlock()
					if claimed {
						return nil, nil
					}
					claimed = true
					return tt.rows, tt.claimErr
				}).
				AnyTimes()

			mockPub.EXPECT().
				PublishEvent(gomock.Any(), gomock.Any()).
				DoAndReturn(func(ctx context.Context, e kafka.EventMessage) error {
					id, err := uuid.Parse(e.ID)
					if !assert.NoError(t, err) {
						return nil
					}
					row, ok := byID[id]
					if !assert.True(t, ok, "published an unknown row") {
						return nil
					}
					assert.Equal(t, row.TraceID, observability.TraceIDFromContext(ctx))
					assert.Equal(t, row.Type, e.Type)
					assert.Equal(t, row.AccountID.String(), e.AccountID)
					assert.Equal(t, map[string]interface{}(row.Payload), e.Data)
					assert.Equal(t, row.Key, e.PartitionKey)
					assert.Equal(t, row.CreatedAt.UTC().Format(time.RFC3339), e.Timestamp)
					return tt.publishErrs[id]
				}).
				AnyTimes()

			mockStore.EXPECT().
				MarkOutboxPublished(gomock.Any(), gomock.Any()).
				DoAndReturn(func(ctx context.Context, id uuid.UUID) error {
					_, hasDeadline := ctx.Deadline()
					assert.True(t, hasDeadline, "mark runs under a timeout")
					mu.Lock()
					defer mu.Unlock()
					published[id] = true
					markSettled()
					return nil
				}).
				AnyTimes()

			mockStore.EXPECT().
				MarkOutboxFailed(gomock.Any(), gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, id uuid.UUID, lastError string) error {
					mu.Lock()
					defer mu.Unlock()
					failed[id] = lastError
					markSettled()
					return nil
				}).
				AnyTimes()

			ctx, cancel := context.WithCancel(context.Background())
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				p.Start(ctx)
			}()

			awaitDone(t, done, "every claimed row to be marked")
			cancel()
			awaitDone(t, stopped, "Start to return after ctx cancel")
			p.Stop()

			mu.Lock()
			defer mu.Unlock()
			for _, id := range tt.wantPublished {
				assert.True(t, published[id], "row %s should be marked published", id)
			}
			assert.Len(t, published, len(tt.wantPublished))
			for _, id := range tt.wantFailed {
				assert.Contains(t, failed[id], errBroker.Error())
			}
			assert.Len(t, failed, len(tt.wantFailed))
			if tt.wantErrorLog {
				assert.Contains(t, logs.String(), `"level":"error"`)
			}
		})
	}
}

func TestPublisher_Claim(t *testing.T) {
	t.Parallel()

	errDB := errors.New("db down")

	tests := []struct {
		name     string
		claimErr error
	}{
		{name: "claims nothing to publish when the claim returns no rows"},
		{name: "publishes nothing and keeps ticking when the claim fails", claimErr: errDB},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockPublisherStore(ctrl)
			mockPub := mocks.NewMockPublisher(ctrl)
			p := NewPublisher(mockStore, mockPub, observability.NewLogger(), tickInterval)

			var calls int
			var mu sync.Mutex
			twoClaims := make(chan struct{})
			mockStore.EXPECT().
				ClaimOutbox(gomock.Any(), gomock.Any(), 100, gomock.Any()).
				DoAndReturn(func(context.Context, string, int, time.Duration) ([]Row, error) {
					mu.Lock()
					defer mu.Unlock()
					calls++
					if calls == 2 {
						close(twoClaims)
					}
					return nil, tt.claimErr
				}).
				AnyTimes()
			mockPub.EXPECT().PublishEvent(gomock.Any(), gomock.Any()).Times(0)
			mockStore.EXPECT().MarkOutboxPublished(gomock.Any(), gomock.Any()).Times(0)
			mockStore.EXPECT().MarkOutboxFailed(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

			ctx, cancel := context.WithCancel(context.Background())
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				p.Start(ctx)
			}()

			awaitDone(t, twoClaims, "a second tick to claim again")
			cancel()
			awaitDone(t, stopped, "Start to return after ctx cancel")
		})
	}
}

func TestPublisher_StartBlocksUntilCancel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "Start does not return until the context is cancelled"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockPublisherStore(ctrl)
			mockPub := mocks.NewMockPublisher(ctrl)
			p := NewPublisher(mockStore, mockPub, observability.NewLogger(), tickInterval)
			mockStore.EXPECT().
				ClaimOutbox(gomock.Any(), gomock.Any(), 100, gomock.Any()).
				Return(nil, nil).
				AnyTimes()

			ctx, cancel := context.WithCancel(context.Background())
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				p.Start(ctx)
			}()

			select {
			case <-stopped:
				t.Fatal("Start returned before the context was cancelled")
			case <-time.After(100 * time.Millisecond):
			}

			cancel()
			awaitDone(t, stopped, "Start to return after ctx cancel")
		})
	}
}

func TestPublisher_StopWaitsForInFlightPublishes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "Stop returns only after the in-flight publish and its mark complete"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockPublisherStore(ctrl)
			mockPub := mocks.NewMockPublisher(ctrl)
			p := NewPublisher(mockStore, mockPub, observability.NewLogger(), tickInterval)

			row := newRow(0)
			var claimOnce sync.Once
			mockStore.EXPECT().
				ClaimOutbox(gomock.Any(), gomock.Any(), 100, gomock.Any()).
				DoAndReturn(func(context.Context, string, int, time.Duration) ([]Row, error) {
					var rows []Row
					claimOnce.Do(func() { rows = []Row{row} })
					return rows, nil
				}).
				AnyTimes()

			inPublish := make(chan struct{})
			release := make(chan struct{})
			var marked atomic.Bool
			mockPub.EXPECT().
				PublishEvent(gomock.Any(), gomock.Any()).
				DoAndReturn(func(context.Context, kafka.EventMessage) error {
					close(inPublish)
					<-release
					return nil
				}).
				Times(1)
			mockStore.EXPECT().
				MarkOutboxPublished(gomock.Any(), row.ID).
				DoAndReturn(func(context.Context, uuid.UUID) error {
					marked.Store(true)
					return nil
				}).
				Times(1)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go p.Start(ctx)

			awaitDone(t, inPublish, "a publish to start")

			stopReturned := make(chan struct{})
			go func() {
				defer close(stopReturned)
				p.Stop()
			}()

			select {
			case <-stopReturned:
				t.Fatal("Stop returned while a publish was still in flight")
			case <-time.After(100 * time.Millisecond):
			}

			close(release)
			awaitDone(t, stopReturned, "Stop to return after the publish finished")

			assert.True(t, marked.Load(), "row is marked published before Stop returns")
		})
	}
}

func startPublisher(t *testing.T, p *Publisher) (stopped <-chan struct{}, cancel context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Start(ctx)
	}()
	t.Cleanup(cancel)
	return done, cancel
}

func newClaimCounter(mockStore *MockPublisherStore) <-chan struct{} {
	claims := make(chan struct{}, 64)
	mockStore.EXPECT().
		ClaimOutbox(gomock.Any(), gomock.Any(), 100, gomock.Any()).
		DoAndReturn(func(context.Context, string, int, time.Duration) ([]Row, error) {
			claims <- struct{}{}
			return nil, nil
		}).
		AnyTimes()
	return claims
}

func TestPublisher_Nudge(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		nudges     int
		wantClaims bool
	}{
		{name: "a nudge runs another claim although the interval is one hour", nudges: 1, wantClaims: true},
		{name: "several nudges in a row still run a claim", nudges: 3, wantClaims: true},
		{name: "without a nudge the one hour interval runs no second claim"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockPublisherStore(ctrl)
			p := NewPublisher(mockStore, mocks.NewMockPublisher(ctrl), observability.NewLogger(), time.Hour)
			claims := newClaimCounter(mockStore)
			_, _ = startPublisher(t, p)
			awaitDone(t, claims, "the initial claim")

			for range tt.nudges {
				p.Nudge()
			}

			wait := waitTimeout
			if !tt.wantClaims {
				wait = 200 * time.Millisecond
			}
			select {
			case <-claims:
				assert.True(t, tt.wantClaims, "claimed without a nudge")
			case <-time.After(wait):
				assert.False(t, tt.wantClaims, "no claim ran after Nudge within %s", wait)
			}
		})
	}
}

func TestPublisher_DrainsBacklog(t *testing.T) {
	t.Parallel()

	errDB := errors.New("db down")

	tests := []struct {
		name       string
		batches    [][]Row
		claimErr   error
		wantClaims int
	}{
		{
			name:       "a tick that claimed rows claims again without the interval",
			batches:    [][]Row{{newRow(0)}, {newRow(0)}},
			wantClaims: 3,
		},
		{
			name:       "a tick that claimed nothing does not claim again",
			wantClaims: 1,
		},
		{
			name:       "a failed claim does not claim again",
			claimErr:   errDB,
			wantClaims: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockPublisherStore(ctrl)
			mockPub := mocks.NewMockPublisher(ctrl)
			p := NewPublisher(mockStore, mockPub, observability.NewLogger(), time.Hour)

			claims := make(chan struct{}, 64)
			var calls atomic.Int32
			mockStore.EXPECT().
				ClaimOutbox(gomock.Any(), gomock.Any(), 100, gomock.Any()).
				DoAndReturn(func(context.Context, string, int, time.Duration) ([]Row, error) {
					i := int(calls.Add(1)) - 1
					claims <- struct{}{}
					if tt.claimErr != nil {
						return nil, tt.claimErr
					}
					if i < len(tt.batches) {
						return tt.batches[i], nil
					}
					return nil, nil
				}).
				AnyTimes()
			mockPub.EXPECT().PublishEvent(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			mockStore.EXPECT().MarkOutboxPublished(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

			_, _ = startPublisher(t, p)

			for range tt.wantClaims {
				awaitDone(t, claims, "a claim")
			}
			select {
			case <-claims:
				t.Fatal("claimed more often than the backlog needs")
			case <-time.After(200 * time.Millisecond):
			}
			assert.Equal(t, int32(tt.wantClaims), calls.Load())
		})
	}
}

func TestPublisher_Nudge_NeverBlocks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		nudges int
	}{
		{name: "many nudges with no running loop return without blocking", nudges: 100},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			p := NewPublisher(NewMockPublisherStore(ctrl), mocks.NewMockPublisher(ctrl), observability.NewLogger(), time.Hour)
			returned := make(chan struct{})

			go func() {
				defer close(returned)
				for range tt.nudges {
					p.Nudge()
				}
			}()

			awaitDone(t, returned, "Nudge calls to return")
		})
	}
}

func TestPublisher_Start_WakeListener(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "Start listens with a wake func that runs a claim and cancels the listener on stop"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockPublisherStore(ctrl)
			listener := NewMockWakeListener(ctrl)
			p := NewPublisher(mockStore, mocks.NewMockPublisher(ctrl), observability.NewLogger(), time.Hour)
			p.SetWake(listener)
			claims := newClaimCounter(mockStore)

			wakes := make(chan func(), 1)
			listenerCtx := make(chan context.Context, 1)
			listenerDone := make(chan struct{})
			listener.EXPECT().Listen(gomock.Any(), gomock.Any()).
				DoAndReturn(func(ctx context.Context, wake func()) error {
					defer close(listenerDone)
					wakes <- wake
					listenerCtx <- ctx
					<-ctx.Done()
					return ctx.Err()
				}).
				Times(1)

			stopped, cancel := startPublisher(t, p)
			awaitDone(t, claims, "the initial claim")

			var wake func()
			select {
			case wake = <-wakes:
			case <-time.After(waitTimeout):
				t.Fatal("Start never called Listen")
			}
			require.NotNil(t, wake, "Listen got a nil wake func")
			wake()
			awaitDone(t, claims, "a claim after the listener woke the publisher")

			cancel()
			awaitDone(t, stopped, "Start to return after ctx cancel")
			awaitDone(t, listenerDone, "the listener to be cancelled and joined")
			assert.Error(t, (<-listenerCtx).Err())
		})
	}
}

func TestPublisher_Start_WithoutListenerTicks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		wantClaims int
	}{
		{name: "the ticker keeps claiming when no listener is set", wantClaims: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockPublisherStore(ctrl)
			p := NewPublisher(mockStore, mocks.NewMockPublisher(ctrl), observability.NewLogger(), tickInterval)
			claims := newClaimCounter(mockStore)
			_, _ = startPublisher(t, p)

			for i := 0; i < tt.wantClaims; i++ {
				awaitDone(t, claims, "a ticker claim")
			}
		})
	}
}

func TestPublisher_Tick_UnscopedRow(t *testing.T) {
	t.Parallel()

	unscopedRow := newRow(0)
	unscopedRow.AccountID = uuid.Nil
	unscopedRow.Type = "compute.host_state"
	unscopedRow.Key = "host-" + uuid.New().String()

	scopedRow := newRow(0)

	tests := []struct {
		name              string
		row               Row
		wantAccountID     string
		wantAccountLogKey bool
	}{
		{
			name:              "emits empty account ID and omits account_id log field for unscoped row",
			row:               unscopedRow,
			wantAccountID:     "",
			wantAccountLogKey: false,
		},
		{
			name:              "emits UUID string and includes account_id log field for scoped row",
			row:               scopedRow,
			wantAccountID:     scopedRow.AccountID.String(),
			wantAccountLogKey: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockPublisherStore(ctrl)
			mockPub := mocks.NewMockPublisher(ctrl)
			logs := &syncBuffer{}
			logger := observability.NewLoggerTo(logs, zapcore.InfoLevel)
			publisher := NewPublisher(mockStore, mockPub, logger, tickInterval)

			var mu sync.Mutex
			claimed := false
			var publishedEvent kafka.EventMessage
			marked := make(chan struct{})

			mockStore.EXPECT().
				ClaimOutbox(gomock.Any(), gomock.Any(), 100, gomock.Any()).
				DoAndReturn(func(context.Context, string, int, time.Duration) ([]Row, error) {
					mu.Lock()
					defer mu.Unlock()
					if claimed {
						return nil, nil
					}
					claimed = true
					return []Row{tt.row}, nil
				}).
				AnyTimes()

			mockPub.EXPECT().
				PublishEvent(gomock.Any(), gomock.Any()).
				DoAndReturn(func(ctx context.Context, event kafka.EventMessage) error {
					logger.Info(ctx, "captured publish context")
					mu.Lock()
					publishedEvent = event
					mu.Unlock()
					return nil
				}).
				Times(1)

			mockStore.EXPECT().
				MarkOutboxPublished(gomock.Any(), tt.row.ID).
				DoAndReturn(func(context.Context, uuid.UUID) error {
					close(marked)
					return nil
				}).
				Times(1)

			stopped, cancel := startPublisher(t, publisher)
			awaitDone(t, marked, "row to be marked published")
			cancel()
			awaitDone(t, stopped, "Start to return after ctx cancel")
			publisher.Stop()

			mu.Lock()
			gotEvent := publishedEvent
			mu.Unlock()

			assert.Equal(t, tt.wantAccountID, gotEvent.AccountID)
			assert.Equal(t, tt.row.Key, gotEvent.PartitionKey)
			assert.Equal(t, tt.row.Type, gotEvent.Type)

			logOutput := logs.String()
			assert.Contains(t, logOutput, `"event_type":"`+tt.row.Type+`"`)
			assert.Contains(t, logOutput, `"outbox_id":"`+tt.row.ID.String()+`"`)
			if tt.wantAccountLogKey {
				assert.Contains(t, logOutput, `"account_id":"`+tt.wantAccountID+`"`)
			} else {
				assert.NotContains(t, logOutput, `"account_id"`)
			}
		})
	}
}

func TestPublisher_Route(t *testing.T) {
	t.Parallel()

	const routedTopic = "agentworks.meter-usage"
	errBroker := errors.New("broker down")

	type routeRow struct {
		topic string
		via   string // "default", "routed" or "second"
	}

	tests := []struct {
		name       string
		rows       []routeRow
		routeTwice bool
		routedErr  error
		wantFail   bool
	}{
		{
			name: "sends a row whose topic has a route through the routed producer",
			rows: []routeRow{{routedTopic, "routed"}},
		},
		{
			name: "sends a row whose topic has no route through the default producer",
			rows: []routeRow{{"agentworks.events", "default"}},
		},
		{
			name: "sends each row of a mixed claim through its own producer",
			rows: []routeRow{{routedTopic, "routed"}, {"agentworks.events", "default"}},
		},
		{
			name:      "marks a row failed when the routed producer fails",
			rows:      []routeRow{{routedTopic, "routed"}},
			routedErr: errBroker,
			wantFail:  true,
		},
		{
			name:       "a later Route for the same topic replaces the earlier producer",
			rows:       []routeRow{{routedTopic, "second"}},
			routeTwice: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockPublisherStore(ctrl)
			defaultPub := mocks.NewMockPublisher(ctrl)
			routedPub := mocks.NewMockPublisher(ctrl)
			secondPub := mocks.NewMockPublisher(ctrl)
			byName := map[string]*mocks.MockPublisher{"default": defaultPub, "routed": routedPub, "second": secondPub}

			p := NewPublisher(mockStore, defaultPub, observability.NewLoggerTo(&syncBuffer{}, zapcore.InfoLevel), tickInterval)
			p.Route(routedTopic, routedPub)
			if tt.routeTwice {
				p.Route(routedTopic, secondPub)
			}

			rows := make([]Row, 0, len(tt.rows))
			wantVia := map[uuid.UUID]string{}
			for _, r := range tt.rows {
				row := newRow(0)
				row.Topic = r.topic
				rows = append(rows, row)
				wantVia[row.ID] = r.via
			}

			var mu sync.Mutex
			claimed := false
			gotVia := map[uuid.UUID]string{}
			settled := map[uuid.UUID]string{}
			done := make(chan struct{})
			var once sync.Once
			settle := func(id uuid.UUID, state string) {
				mu.Lock()
				defer mu.Unlock()
				settled[id] = state
				if len(settled) == len(rows) {
					once.Do(func() { close(done) })
				}
			}

			mockStore.EXPECT().
				ClaimOutbox(gomock.Any(), gomock.Any(), 100, gomock.Any()).
				DoAndReturn(func(context.Context, string, int, time.Duration) ([]Row, error) {
					mu.Lock()
					defer mu.Unlock()
					if claimed {
						return nil, nil
					}
					claimed = true
					return rows, nil
				}).
				AnyTimes()

			for name, pub := range byName {
				want := 0
				for _, r := range tt.rows {
					if r.via == name {
						want++
					}
				}
				pub.EXPECT().
					PublishEvent(gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, e kafka.EventMessage) error {
						id, err := uuid.Parse(e.ID)
						require.NoError(t, err)
						mu.Lock()
						gotVia[id] = name
						mu.Unlock()
						if name == "routed" {
							return tt.routedErr
						}
						return nil
					}).
					Times(want)
			}

			mockStore.EXPECT().
				MarkOutboxPublished(gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, id uuid.UUID) error {
					settle(id, "published")
					return nil
				}).
				AnyTimes()
			mockStore.EXPECT().
				MarkOutboxFailed(gomock.Any(), gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, id uuid.UUID, lastError string) error {
					assert.Equal(t, errBroker.Error(), lastError)
					settle(id, "failed")
					return nil
				}).
				AnyTimes()

			stopped, cancel := startPublisher(t, p)
			awaitDone(t, done, "every claimed row to be marked")
			cancel()
			awaitDone(t, stopped, "Start to return after ctx cancel")
			p.Stop()

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, wantVia, gotVia)
			for id, state := range settled {
				if tt.wantFail && wantVia[id] == "routed" {
					assert.Equal(t, "failed", state)
				} else {
					assert.Equal(t, "published", state)
				}
			}
		})
	}
}
