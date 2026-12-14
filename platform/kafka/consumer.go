//go:generate go run go.uber.org/mock/mockgen@latest -source=consumer.go -destination=mocks_test.go -package=kafka
package kafka

import (
	"context"
	"meerkat/platform/observability"
	"sync"
	"time"

	"github.com/segmentio/kafka-go"
)

type reader interface {
	FetchMessage(ctx context.Context) (kafka.Message, error)
	CommitMessages(ctx context.Context, msgs ...kafka.Message) error
	Close() error
}

// Consumer handles consuming events from Kafka
type Consumer struct {
	cfg     kafka.ReaderConfig
	logger  *observability.Logger
	backoff time.Duration

	mu     sync.Mutex
	reader reader
}

// ConsumerConfig contains configuration for Kafka consumer
type ConsumerConfig struct {
	Brokers  []string
	Topic    string
	GroupID  string
	MinBytes int
	MaxBytes int
	MaxWait  time.Duration

	StartOffset int64

	// Backoff is the pause between failed fetches; zero uses FetchBackoff.
	Backoff time.Duration
}

// DefaultMaxWait bounds the fetch long-poll; kafka-go defaults to 10s, which delays small events.
const DefaultMaxWait = 250 * time.Millisecond

const FetchBackoff = time.Second

const LastOffset = kafka.LastOffset

// NewConsumer creates a new Kafka consumer
func NewConsumer(config ConsumerConfig, logger *observability.Logger) *Consumer {
	// Set defaults
	if config.MinBytes == 0 {
		config.MinBytes = 10e3 // 10KB
	}
	if config.MaxBytes == 0 {
		config.MaxBytes = 10e6 // 10MB
	}
	if config.MaxWait <= 0 {
		config.MaxWait = DefaultMaxWait
	}

	startOffset := config.StartOffset
	if startOffset == 0 {
		startOffset = kafka.FirstOffset
	}

	backoff := config.Backoff
	if backoff <= 0 {
		backoff = FetchBackoff
	}

	return &Consumer{
		cfg: kafka.ReaderConfig{
			Brokers:        config.Brokers,
			Topic:          config.Topic,
			GroupID:        config.GroupID,
			MinBytes:       config.MinBytes,
			MaxBytes:       config.MaxBytes,
			MaxWait:        config.MaxWait,
			StartOffset:    startOffset,
			CommitInterval: 0, // Manual commit
		},
		logger:  logger,
		backoff: backoff,
	}
}

// open creates the reader on first use: kafka-go joins the consumer group inside NewReader, so a Consumer that is never used must not hold partitions.
func (c *Consumer) open() reader {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reader == nil {
		c.reader = kafka.NewReader(c.cfg)
	}
	return c.reader
}

// Fetch blocks until a message arrives, retrying transient errors after the backoff; it returns only on a message or ctx cancellation.
func (c *Consumer) Fetch(ctx context.Context) (kafka.Message, error) {
	for {
		if err := ctx.Err(); err != nil {
			return kafka.Message{}, err
		}
		msg, err := c.open().FetchMessage(ctx)
		if err == nil {
			return msg, nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return kafka.Message{}, ctxErr
		}
		c.logger.Error(ctx, "failed to fetch message from kafka", err)
		select {
		case <-ctx.Done():
			return kafka.Message{}, ctx.Err()
		case <-time.After(c.backoff):
		}
	}
}

func (c *Consumer) FetchMessage(ctx context.Context) (kafka.Message, error) {
	return c.open().FetchMessage(ctx)
}

func (c *Consumer) CommitMessages(ctx context.Context, msgs ...kafka.Message) error {
	return c.open().CommitMessages(ctx, msgs...)
}

// Close closes the Kafka consumer
func (c *Consumer) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reader == nil {
		return nil
	}
	return c.reader.Close()
}
