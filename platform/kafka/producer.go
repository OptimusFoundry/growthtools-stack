// Package kafka wraps kafka-go with the producer, consumer, admin, consumer-lag and trace helpers.
package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"meerkat/platform/observability"
	"time"

	"github.com/segmentio/kafka-go"
)

// Producer handles publishing events to Kafka
type Producer struct {
	writer *kafka.Writer
	logger *observability.Logger
}

type ProducerProfile int

const (
	ProfileAsync ProducerProfile = iota
	ProfileDurable
	ProfileKeyed
)

// ProducerConfig contains configuration for Kafka producer
type ProducerConfig struct {
	Brokers    []string
	Topic      string
	Profile    ProducerProfile
	BatchBytes int
}

// NewProducer creates a new Kafka producer
func NewProducer(config ProducerConfig, logger *observability.Logger) *Producer {
	writer := &kafka.Writer{
		Addr:     kafka.TCP(config.Brokers...),
		Topic:    config.Topic,
		Balancer: &kafka.LeastBytes{},
		// Async writes for better performance
		Async: true,
		// Compression for better throughput
		Compression: kafka.Snappy,
		// Batching for efficiency
		BatchSize: 100,
		// Allow broker-side auto-creation of the topic on first metadata request.
		// Brokers also need KAFKA_AUTO_CREATE_TOPICS_ENABLE=true for this to take effect.
		AllowAutoTopicCreation: true,
	}

	// Durable producers must surface broker failures to the caller and keep a
	// key's events on one partition, so they trade async throughput for both.
	switch config.Profile {
	case ProfileDurable:
		writer.Async = false
		writer.RequiredAcks = kafka.RequireAll
		writer.Balancer = &kafka.Hash{}
		writer.BatchTimeout = 10 * time.Millisecond
	case ProfileKeyed:
		writer.Balancer = &kafka.Hash{}
		writer.BatchTimeout = 10 * time.Millisecond
	}
	if config.BatchBytes > 0 {
		writer.BatchBytes = int64(config.BatchBytes)
	}

	return &Producer{
		writer: writer,
		logger: logger,
	}
}

// EventMessage represents an event message structure
type EventMessage struct {
	ID           string                 `json:"id"`
	Type         string                 `json:"type"`
	AccountID    string                 `json:"account_id"`
	ResourceID   *string                `json:"resource_id,omitempty"`
	Data         map[string]interface{} `json:"data"`
	Timestamp    string                 `json:"timestamp"`
	PartitionKey string                 `json:"partition_key,omitempty"`

	// Partition and Offset are set by a consumer from the Kafka message. They stay off the wire.
	Partition int   `json:"-"`
	Offset    int64 `json:"-"`
}

func newMessage(ctx context.Context, event EventMessage) (kafka.Message, error) {
	eventBytes, err := json.Marshal(event)
	if err != nil {
		return kafka.Message{}, fmt.Errorf("failed to marshal event: %w", err)
	}

	partitionKey := event.AccountID
	if event.PartitionKey != "" {
		partitionKey = event.PartitionKey
	}

	return kafka.Message{
		Key:   []byte(partitionKey),
		Value: eventBytes,
		Headers: InjectTrace(ctx, []kafka.Header{
			{Key: "event_type", Value: []byte(event.Type)},
			{Key: "account_id", Value: []byte(event.AccountID)},
		}),
	}, nil
}

// PublishEvent publishes an event to Kafka
func (p *Producer) PublishEvent(ctx context.Context, event EventMessage) error {
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "event_type", Value: event.Type},
		observability.Field{Key: "event_id", Value: event.ID},
	)

	msg, err := newMessage(ctx, event)
	if err != nil {
		p.logger.Error(ctx, "failed to marshal event", err)
		return err
	}

	err = p.writer.WriteMessages(ctx, msg)
	if err != nil {
		p.logger.Error(ctx, "failed to write message to kafka", err)
		return fmt.Errorf("failed to write message to kafka: %w", err)
	}

	p.logger.Info(ctx, fmt.Sprintf("published event %s to kafka", event.Type))
	return nil
}

// PublishEvents publishes multiple events in batch
func (p *Producer) PublishEvents(ctx context.Context, events []EventMessage) error {
	if len(events) == 0 {
		return nil
	}

	messages := p.buildMessages(ctx, events)
	if len(messages) == 0 {
		return nil
	}

	err := p.writer.WriteMessages(ctx, messages...)
	if err != nil {
		p.logger.Error(ctx, "failed to write messages to kafka", err)
		return fmt.Errorf("failed to write messages to kafka: %w", err)
	}

	p.logger.Info(ctx, fmt.Sprintf("published %d events to kafka", len(messages)))
	return nil
}

func (p *Producer) buildMessages(ctx context.Context, events []EventMessage) []kafka.Message {
	messages := make([]kafka.Message, 0, len(events))
	for _, event := range events {
		msg, err := newMessage(ctx, event)
		if err != nil {
			p.logger.Error(ctx, fmt.Sprintf("failed to marshal event %s", event.ID), err)
			continue
		}
		messages = append(messages, msg)
	}
	return messages
}

// Close closes the Kafka producer
func (p *Producer) Close() error {
	return p.writer.Close()
}
