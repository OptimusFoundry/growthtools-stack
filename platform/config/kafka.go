package config

import (
	"fmt"
	"strconv"
)

// Kafka holds the broker settings every service shares.
type Kafka struct {
	Brokers    string
	Partitions int
}

func LoadKafka() (Kafka, error) {
	var k Kafka
	var err error
	if k.Brokers, err = RequireEnv("EVENTS_BROKERS"); err != nil {
		return Kafka{}, err
	}
	if k.Partitions, err = parsePartitions(GetEnvWithDefault("KAFKA_PARTITIONS", "12")); err != nil {
		return Kafka{}, fmt.Errorf("failed to parse KAFKA_PARTITIONS: %w", err)
	}
	return k, nil
}

func parsePartitions(raw string) (int, error) {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("KAFKA_PARTITIONS must be an integer >= 1, got %q", raw)
	}
	return n, nil
}
