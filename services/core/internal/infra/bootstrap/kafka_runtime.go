package bootstrap

import (
	"context"
	"time"

	platformbootstrap "meerkat/platform/bootstrap"
	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/topics"
)

const (
	defaultEnsureRetryWait      = 5 * time.Second
	defaultPublisherStopTimeout = 5 * time.Second
)

// publisherRunner is the part of the outbox publisher that the runtime drives.
type publisherRunner interface {
	Start(ctx context.Context)
	Stop()
}

// sleepContext waits for d or until ctx ends, and returns the context error in that case.
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Components returns the start and stop steps of the Kafka runtime: the
// topic loop, the 8 consumers and the outbox publisher (last to stop).
// Consumers and the publisher wait for the topics, so no produce or
// subscribe creates a topic with the broker default of one partition.
func (d *Dependencies) Components() []platformbootstrap.Component {
	ensure := d.ensure
	if ensure == nil {
		ensure = kafka.EnsureTopics
	}
	wait := d.ensureWait
	if wait == nil {
		wait = sleepContext
	}
	stopWithin := d.publisherStopWithin
	if stopWithin <= 0 {
		stopWithin = defaultPublisherStopTimeout
	}

	topicsReady := make(chan struct{})
	components := make([]platformbootstrap.Component, 0, len(d.consumers)+2)

	components = append(components, platformbootstrap.Component{
		Name: "kafka-topics",
		Start: func(ctx context.Context) error {
			for ctx.Err() == nil {
				err := ensure(ctx, d.brokers, topics.Specs())
				if err == nil {
					d.Logger.Info(ctx, "Kafka topics ready")
					close(topicsReady)
					return nil
				}
				d.Logger.Error(observability.WithFields(ctx, observability.Field{Key: "brokers", Value: d.brokers}), "failed to ensure Kafka topics, retrying", err)
				if wait(ctx, defaultEnsureRetryWait) != nil {
					return nil
				}
			}
			return nil
		},
		Stop: func() {},
	})

	for _, rc := range d.consumers {
		components = append(components, platformbootstrap.Component{
			Name: rc.Name,
			Start: func(ctx context.Context) error {
				select {
				case <-topicsReady:
				case <-ctx.Done():
					return nil
				}
				return rc.Consumer.Start(ctx)
			},
			Stop: rc.Consumer.Stop,
		})
	}

	components = append(components, platformbootstrap.Component{
		Name: "outbox-publisher",
		Last: true,
		Start: func(ctx context.Context) error {
			select {
			case <-topicsReady:
			case <-ctx.Done():
				return nil
			}
			// The publisher must outlive the worker context so that it sends
			// the events of the last handlers. Only Stop ends it.
			d.publisher.Start(context.WithoutCancel(ctx))
			return nil
		},
		Stop: func() {
			done := make(chan struct{})
			go func() {
				defer close(done)
				d.publisher.Stop()
			}()
			timer := time.NewTimer(stopWithin)
			defer timer.Stop()
			select {
			case <-done:
			case <-timer.C:
			}
		},
	})

	return components
}
