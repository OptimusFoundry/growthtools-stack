//go:generate go run go.uber.org/mock/mockgen@latest -source=publisher.go -destination=mocks_publisher_test.go -package=outbox

// Package outbox publishes a service's transactional outbox rows to Kafka.
package outbox

import (
	"context"
	"errors"
	"sync"
	"time"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"

	"github.com/google/uuid"
)

type PublisherStore interface {
	ClaimOutbox(ctx context.Context, claimedBy string, limit int, staleAfter time.Duration) ([]Row, error)
	MarkOutboxPublished(ctx context.Context, id uuid.UUID) error
	MarkOutboxFailed(ctx context.Context, id uuid.UUID, lastError string) error
}

type WakeListener interface {
	Listen(ctx context.Context, wake func()) error
}

const (
	claimLimit       = 100
	staleClaimAfter  = 5 * time.Minute
	publishWorkers   = 4
	claimTimeout     = 5 * time.Second
	publishTimeout   = 10 * time.Second
	markTimeout      = 5 * time.Second
	maxLoggedAttempt = 10
)

type Publisher struct {
	store     PublisherStore
	publisher kafka.Publisher
	routes    map[string]kafka.Publisher
	logger    *observability.Logger
	stopChan  chan struct{}
	stopOnce  sync.Once
	interval  time.Duration
	claimedBy string
	wake      WakeListener
	nudge     chan struct{}

	mu       sync.Mutex
	stopped  bool
	inFlight sync.WaitGroup
}

func NewPublisher(s PublisherStore, p kafka.Publisher, logger *observability.Logger, interval time.Duration) *Publisher {
	return &Publisher{
		store:     s,
		publisher: p,
		logger:    logger,
		stopChan:  make(chan struct{}),
		interval:  interval,
		claimedBy: uuid.NewString(),
		nudge:     make(chan struct{}, 1),
	}
}

func (p *Publisher) SetWake(l WakeListener) { p.wake = l }

// Route must be called before Start; Start reads routes without a lock.
func (p *Publisher) Route(topic string, pub kafka.Publisher) {
	if p.routes == nil {
		p.routes = make(map[string]kafka.Publisher)
	}
	p.routes[topic] = pub
}

func (p *Publisher) Nudge() {
	select {
	case p.nudge <- struct{}{}:
	default:
	}
}

func (p *Publisher) Start(ctx context.Context) {
	p.logger.Info(ctx, "Starting outbox publisher")

	if p.wake != nil {
		wakeCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			// Listen retries transient failures itself, so an error here is a programming error.
			if err := p.wake.Listen(wakeCtx, p.Nudge); err != nil && !errors.Is(err, context.Canceled) {
				p.logger.Error(wakeCtx, "outbox wake listener stopped", err)
			}
		}()
		defer func() {
			cancel()
			<-done
		}()
	}

	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()

	p.tick(ctx)

	for {
		select {
		case <-ticker.C:
			p.tick(ctx)
		case <-p.nudge:
			p.tick(ctx)
		case <-p.stopChan:
			p.logger.Info(ctx, "Stopping outbox publisher")
			return
		case <-ctx.Done():
			p.logger.Info(ctx, "Context cancelled, stopping outbox publisher")
			return
		}
	}
}

// Stop is safe before Start or after ctx cancel: it only waits for a tick already running.
func (p *Publisher) Stop() {
	p.stopOnce.Do(func() { close(p.stopChan) })
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()
	p.inFlight.Wait()
}

func (p *Publisher) tick(ctx context.Context) {
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return
	}
	p.inFlight.Add(1)
	p.mu.Unlock()
	defer p.inFlight.Done()

	// Detached so a shutdown cancel does not fail publishes whose rows are already claimed.
	ctx, span := observability.StartSpan(context.WithoutCancel(ctx), "outbox.publish_tick")
	defer span.End()

	claimCtx, cancel := context.WithTimeout(ctx, claimTimeout)
	rows, err := p.store.ClaimOutbox(claimCtx, p.claimedBy, claimLimit, staleClaimAfter)
	cancel()
	if err != nil {
		p.logger.Error(ctx, "failed to claim outbox rows", err)
		return
	}
	if len(rows) == 0 {
		return
	}

	jobs := make(chan Row)
	var wg sync.WaitGroup
	for i := 0; i < publishWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for row := range jobs {
				p.publishRow(ctx, row)
			}
		}()
	}
	for _, row := range rows {
		jobs <- row
	}
	close(jobs)
	wg.Wait()

	// A claim returns one row per key, so a backlog drains by claiming again at once.
	p.Nudge()
}

func (p *Publisher) publishRow(ctx context.Context, row Row) {
	fields := []observability.Field{
		{Key: "event_type", Value: row.Type},
		{Key: "outbox_id", Value: row.ID.String()},
	}
	// An unscoped row has no account; publish "" rather than the nil UUID.
	accountID := ""
	if row.AccountID != uuid.Nil {
		accountID = row.AccountID.String()
		fields = append(fields, observability.Field{Key: "account_id", Value: accountID})
	}
	ctx = observability.WithFields(ctx, fields...)

	rowCtx, err := observability.ContextWithTraceID(ctx, row.TraceID)
	if err != nil {
		p.logger.Warn(ctx, "outbox row has an unusable trace id, publishing without it")
		rowCtx = ctx
	}

	pubCtx, cancel := context.WithTimeout(rowCtx, publishTimeout)
	producer := p.publisher
	if routed, ok := p.routes[row.Topic]; ok {
		producer = routed
	}
	err = producer.PublishEvent(pubCtx, kafka.EventMessage{
		ID:           row.ID.String(),
		Type:         row.Type,
		AccountID:    accountID,
		Data:         map[string]interface{}(row.Payload),
		PartitionKey: row.Key,
		Timestamp:    row.CreatedAt.UTC().Format(time.RFC3339),
	})
	cancel()

	if err != nil {
		if row.Attempts >= maxLoggedAttempt {
			p.logger.Error(rowCtx, "outbox row still failing after max attempts, will keep retrying", err)
		} else {
			p.logger.Warn(rowCtx, "failed to publish outbox row: "+err.Error())
		}
		p.mark(rowCtx, func(c context.Context) error {
			return p.store.MarkOutboxFailed(c, row.ID, err.Error())
		})
		return
	}

	p.mark(rowCtx, func(c context.Context) error {
		return p.store.MarkOutboxPublished(c, row.ID)
	})
}

func (p *Publisher) mark(ctx context.Context, fn func(context.Context) error) {
	markCtx, cancel := context.WithTimeout(ctx, markTimeout)
	defer cancel()
	if err := fn(markCtx); err != nil {
		p.logger.Error(ctx, "failed to update outbox row state", err)
	}
}
