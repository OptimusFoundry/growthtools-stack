package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	kafka "meerkat/platform/kafka"
	"meerkat/platform/observability"
)

type LiveConfig struct {
	Brokers []string
	Topic   string
	Group   string
	// OnStop runs once, after the reader is closed.
	OnStop func()
}

// Live tails a topic from the latest offset, one event at a time, with no worker pool.
type Live struct {
	cfg       LiveConfig
	processor EventProcessor
	logger    *observability.Logger
	src       source

	mu       sync.Mutex
	cancel   context.CancelFunc
	done     chan struct{}
	stopped  bool
	stopOnce sync.Once
}

func NewLive(cfg LiveConfig, p EventProcessor, logger *observability.Logger) *Live {
	return &Live{cfg: cfg, processor: p, logger: logger}
}

// Start blocks until Stop is called and returns nil on a clean stop.
func (l *Live) Start(ctx context.Context) error {
	l.mu.Lock()
	if l.stopped {
		l.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	l.cancel, l.done = cancel, done
	l.mu.Unlock()

	defer close(done)
	defer cancel()

	// Built here, not in NewLive: kafka-go joins the group on first use, so a Live that never runs must not hold partitions.
	if l.src == nil {
		l.src = kafka.NewConsumer(kafka.ConsumerConfig{
			Brokers:     l.cfg.Brokers,
			Topic:       l.cfg.Topic,
			GroupID:     l.cfg.Group,
			MinBytes:    1,
			MaxWait:     250 * time.Millisecond,
			StartOffset: kafka.LastOffset,
		}, l.logger)
	}
	defer func() {
		if err := l.src.Close(); err != nil {
			l.logger.Error(ctx, "failed to close live consumer", err)
		}
	}()

	for {
		msg, err := l.src.Fetch(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				return nil
			}
			return err
		}

		var event EventMessage
		if err := json.Unmarshal(msg.Value, &event); err != nil {
			l.logger.Error(ctx, "failed to unmarshal event", err)
			// Commit so a poison message is skipped rather than redelivered forever.
			_ = l.src.CommitMessages(ctx, msg)
			continue
		}
		event.Partition = msg.Partition
		event.Offset = msg.Offset

		msgCtx := observability.WithFields(ctx,
			observability.Field{Key: "event_type", Value: event.Type},
			observability.Field{Key: "event_id", Value: event.ID},
			observability.Field{Key: "partition", Value: msg.Partition},
			observability.Field{Key: "offset", Value: msg.Offset},
		)
		msgCtx, end := kafka.StartConsumeSpan(msgCtx, msg)

		l.logger.Info(msgCtx, fmt.Sprintf("processing event %s", event.Type))
		err = l.processor.Process(msgCtx, event)
		end(err)
		if err != nil {
			l.logger.Error(msgCtx, "failed to process event", err)
			continue
		}

		if err := l.src.CommitMessages(msgCtx, msg); err != nil {
			l.logger.Error(msgCtx, "failed to commit message", err)
		}
		l.logger.Info(msgCtx, fmt.Sprintf("successfully processed event %s", event.Type))
	}
}

// Stop is idempotent and safe before Start; a later Start returns nil without opening a reader.
func (l *Live) Stop() {
	l.stopOnce.Do(func() {
		l.mu.Lock()
		l.stopped = true
		cancel, done := l.cancel, l.done
		l.mu.Unlock()

		if cancel != nil {
			cancel()
		}
		if done != nil {
			<-done
		}
		if l.cfg.OnStop != nil {
			l.cfg.OnStop()
		}
	})
}
