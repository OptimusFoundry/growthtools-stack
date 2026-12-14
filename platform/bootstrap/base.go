package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/platform/secrets"
)

type Settings struct {
	Env           string
	Observability observability.Config
	Secrets       secrets.Config
	NoSecrets     bool
	Brokers       []string
	Topics        []kafka.TopicSpec
}

type namedShutdown struct {
	name string
	fn   func(context.Context) error
}

type Base struct {
	Logger          *observability.Logger
	Secrets         secrets.Cipher
	ErrorReporter   *observability.SentryReporter
	ShutdownTracing func(context.Context) error

	producers []*kafka.Producer
	shutdowns []namedShutdown
}

func Start(ctx context.Context, s Settings, logger *observability.Logger, opts ...sdktrace.TracerProviderOption) (Base, error) {
	b := Base{Logger: logger}

	var err error
	b.ShutdownTracing, err = observability.InitTracing(ctx, s.Observability, opts...)
	if err != nil {
		return Base{}, fmt.Errorf("failed to initialise tracing: %w", err)
	}

	if s.Observability.SentryDSN != "" {
		b.ErrorReporter, err = observability.NewSentryReporter(s.Observability.SentryDSN, s.Env, nil)
		if err != nil {
			return Base{}, fmt.Errorf("failed to initialise sentry reporter: %w", err)
		}
		logger.SetErrorReporter(b.ErrorReporter)
	}

	b.Secrets, err = newCipher(ctx, s, logger)
	if err != nil {
		return Base{}, err
	}

	if err := kafka.EnsureTopics(ctx, s.Brokers, s.Topics); err != nil {
		return Base{}, fmt.Errorf("failed to ensure kafka topics: %w", err)
	}
	return b, nil
}

func newCipher(ctx context.Context, s Settings, logger *observability.Logger) (secrets.Cipher, error) {
	if s.NoSecrets {
		return nil, nil
	}
	cipher, err := secrets.New(ctx, s.Secrets, s.Env)
	if err != nil {
		if !errors.Is(err, secrets.ErrNotConfigured) || !secrets.LocalKeyAllowed(s.Env) {
			return nil, fmt.Errorf("failed to initialise secrets: %w", err)
		}
		logger.Warn(ctx, "secrets cipher not configured; continuing without one")
		return nil, nil
	}
	return cipher, nil
}

func (b *Base) NewProducer(cfg kafka.ProducerConfig) *kafka.Producer {
	p := kafka.NewProducer(cfg, b.Logger)
	b.producers = append(b.producers, p)
	return p
}

func (b *Base) Producers() []*kafka.Producer {
	return b.producers
}

func (b *Base) OnShutdown(name string, fn func(context.Context) error) {
	b.shutdowns = append(b.shutdowns, namedShutdown{name: name, fn: fn})
}

func (b *Base) Cleanup() {
	for _, p := range b.producers {
		_ = p.Close()
	}
	if b.ErrorReporter != nil {
		b.ErrorReporter.Flush(2 * time.Second)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if b.ShutdownTracing != nil {
		if err := b.ShutdownTracing(ctx); err != nil && b.Logger != nil {
			b.Logger.Warn(ctx, "tracing shutdown failed: "+err.Error())
		}
	}
	for _, s := range b.shutdowns {
		if s.fn == nil {
			continue
		}
		if err := s.fn(ctx); err != nil && b.Logger != nil {
			b.Logger.Warn(ctx, s.name+" shutdown failed: "+err.Error())
		}
	}
}
