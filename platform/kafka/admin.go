package kafka

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/segmentio/kafka-go"
)

const (
	ensureTopicRetryInterval = 500 * time.Millisecond
	ensureTopicTimeout       = 30 * time.Second
)

// EnsureTopics creates each missing topic and never alters an existing one.
// Creation goes to the bootstrap broker the client dialled rather than the
// controller, which a broker may advertise under an address unreachable from
// the client.
func EnsureTopics(ctx context.Context, brokers []string, specs []TopicSpec) error {
	if len(brokers) == 0 {
		return errors.New("kafka: no brokers configured")
	}

	for _, spec := range specs {
		if err := ensureTopic(ctx, brokers, spec); err != nil {
			return err
		}
	}
	return nil
}

func ensureTopic(ctx context.Context, brokers []string, spec TopicSpec) error {
	ctx, cancel := context.WithTimeout(ctx, ensureTopicTimeout)
	defer cancel()

	var lastErr error
	for {
		lastErr = createTopicOnAnyBroker(ctx, brokers, spec)
		if lastErr == nil {
			return nil
		}

		select {
		case <-ctx.Done():
			return lastErr
		case <-time.After(ensureTopicRetryInterval):
		}
	}
}

func createTopicOnAnyBroker(ctx context.Context, brokers []string, spec TopicSpec) error {
	var err error
	for _, broker := range brokers {
		var conn *kafka.Conn
		conn, err = kafka.DialContext(ctx, "tcp", broker)
		if err != nil {
			err = fmt.Errorf("kafka: dial broker %s for topic %s: %w", broker, spec.Name, err)
			continue
		}

		createErr := conn.CreateTopics(topicConfig(spec))
		conn.Close()
		if createErr == nil || errors.Is(createErr, kafka.TopicAlreadyExists) {
			return nil
		}
		return fmt.Errorf("kafka: create topic %s on broker %s: %w", spec.Name, broker, createErr)
	}
	return err
}

func topicConfig(spec TopicSpec) kafka.TopicConfig {
	partitions := spec.Partitions
	if partitions < 1 {
		partitions = 1
	}

	cfg := kafka.TopicConfig{
		Topic:             spec.Name,
		NumPartitions:     partitions,
		ReplicationFactor: 1,
	}
	if spec.Retention > 0 {
		cfg.ConfigEntries = append(cfg.ConfigEntries, kafka.ConfigEntry{
			ConfigName:  "retention.ms",
			ConfigValue: strconv.FormatInt(spec.Retention.Milliseconds(), 10),
		})
	}
	if spec.MaxMessageBytes > 0 {
		cfg.ConfigEntries = append(cfg.ConfigEntries, kafka.ConfigEntry{
			ConfigName:  "max.message.bytes",
			ConfigValue: strconv.Itoa(spec.MaxMessageBytes),
		})
	}
	return cfg
}

// EnsureTopic creates a topic if it does not already exist. It exists because
// producers' AllowAutoTopicCreation only fires on the first produce, so a
// consumer group subscribing at boot can bind to a missing topic and miss the
// first published event.
func EnsureTopic(ctx context.Context, brokers []string, topic string, numPartitions int) error {
	return EnsureTopics(ctx, brokers, []TopicSpec{{Name: topic, Partitions: numPartitions}})
}
