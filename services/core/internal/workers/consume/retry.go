package consume

import (
	"context"
	"errors"
	"fmt"
	"time"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	platformmetrics "meerkat/platform/observability/metrics"
	"meerkat/platform/workers"
	coremetrics "meerkat/services/core/internal/infra/observability/metrics"
)

var (
	// ErrMalformed marks an event that no retry can fix.
	ErrMalformed = errors.New("malformed event")
	// ErrAlreadyDone marks an event whose work is finished.
	ErrAlreadyDone = errors.New("event already done")
)

var defaultWaits = []time.Duration{time.Second, 5 * time.Second}

// RetryConfig configures WithRetry.
type RetryConfig struct {
	Group       string
	Topic       string
	Waits       []time.Duration
	Metrics     *platformmetrics.Registry
	Logger      *observability.Logger
	OnExhausted func(ctx context.Context, event kafka.EventMessage, err error)
}

type retryProcessor struct {
	inner workers.EventProcessor
	cfg   RetryConfig
}

// WithRetry wraps p with the retry rules of RetryConfig.
func WithRetry(p workers.EventProcessor, cfg RetryConfig) workers.EventProcessor {
	if cfg.Waits == nil {
		cfg.Waits = defaultWaits
	}
	if cfg.Logger == nil {
		cfg.Logger = observability.NewLogger()
	}
	return &retryProcessor{inner: p, cfg: cfg}
}

func (r *retryProcessor) Name() string { return r.inner.Name() }

func (r *retryProcessor) Process(ctx context.Context, event workers.EventMessage) error {
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "event_id", Value: event.ID},
		observability.Field{Key: "group", Value: r.cfg.Group},
		observability.Field{Key: "topic", Value: r.cfg.Topic},
	)
	tries := len(r.cfg.Waits) + 1
	var err error
	for n := 0; n < tries; n++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var panicked bool
		err, panicked = r.call(ctx, event)
		if panicked {
			r.exhausted(ctx, event, err)
			return nil
		}
		if err == nil {
			return nil
		}
		if errors.Is(err, ErrMalformed) {
			r.cfg.Logger.Warn(ctx, "skipping malformed event: "+err.Error())
			return nil
		}
		if errors.Is(err, ErrAlreadyDone) {
			r.cfg.Logger.Info(ctx, "skipping finished event: "+err.Error())
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if n < len(r.cfg.Waits) {
			if werr := wait(ctx, r.cfg.Waits[n]); werr != nil {
				return werr
			}
		}
	}
	r.exhausted(ctx, event, err)
	return nil
}

func (r *retryProcessor) call(ctx context.Context, event workers.EventMessage) (err error, panicked bool) {
	defer func() {
		if rec := recover(); rec != nil {
			panicked = true
			err = observability.PanicError{Where: r.inner.Name(), Type: fmt.Sprintf("%T", rec)}
		}
	}()
	return r.inner.Process(ctx, event), false
}

func wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (r *retryProcessor) exhausted(ctx context.Context, event kafka.EventMessage, err error) {
	r.cfg.Logger.Error(ctx, "event failed after the last try", err)
	if r.cfg.Metrics != nil {
		r.cfg.Metrics.Add(coremetrics.ConsumerRetriesExhausted, 1, coremetrics.Group(r.cfg.Group))
	}
	if r.cfg.OnExhausted == nil {
		return
	}
	defer r.cfg.Logger.Recover(ctx, "consume.OnExhausted")
	r.cfg.OnExhausted(ctx, event, err)
}
