package kafka

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/segmentio/kafka-go"
)

const (
	lagRequestTimeout = 10 * time.Second
	lagReadTimeout    = 5 * time.Second
)

type Lag struct {
	Messages            int64
	OldestUncommittedAt *time.Time
}

// GroupLag sums per-partition lag for a consumer group on a topic. The oldest
// uncommitted timestamp is best-effort: an unreadable record leaves it nil.
func GroupLag(ctx context.Context, brokers []string, group, topic string) (Lag, error) {
	if len(brokers) == 0 {
		return Lag{}, errors.New("kafka: no brokers configured")
	}
	client := &kafka.Client{Addr: kafka.TCP(brokers...), Timeout: lagRequestTimeout}

	meta, err := client.Metadata(ctx, &kafka.MetadataRequest{Topics: []string{topic}})
	if err != nil {
		return Lag{}, fmt.Errorf("kafka: metadata for topic %s: %w", topic, err)
	}
	if len(meta.Topics) != 1 {
		return Lag{}, fmt.Errorf("kafka: topic %s not found", topic)
	}
	if meta.Topics[0].Error != nil {
		return Lag{}, fmt.Errorf("kafka: metadata for topic %s: %w", topic, meta.Topics[0].Error)
	}

	partitions := make([]int, 0, len(meta.Topics[0].Partitions))
	firstReq := make([]kafka.OffsetRequest, 0, len(meta.Topics[0].Partitions))
	lastReq := make([]kafka.OffsetRequest, 0, len(meta.Topics[0].Partitions))
	for _, p := range meta.Topics[0].Partitions {
		partitions = append(partitions, p.ID)
		firstReq = append(firstReq, kafka.FirstOffsetOf(p.ID))
		lastReq = append(lastReq, kafka.LastOffsetOf(p.ID))
	}

	firsts, err := partitionOffsets(ctx, client, topic, firstReq, func(p kafka.PartitionOffsets) int64 { return p.FirstOffset })
	if err != nil {
		return Lag{}, err
	}
	lasts, err := partitionOffsets(ctx, client, topic, lastReq, func(p kafka.PartitionOffsets) int64 { return p.LastOffset })
	if err != nil {
		return Lag{}, err
	}

	fetched, err := client.OffsetFetch(ctx, &kafka.OffsetFetchRequest{GroupID: group, Topics: map[string][]int{topic: partitions}})
	if err != nil {
		return Lag{}, fmt.Errorf("kafka: fetch offsets for group %s: %w", group, err)
	}
	committed := make(map[int]int64, len(partitions))
	for _, p := range fetched.Topics[topic] {
		if p.Error != nil {
			return Lag{}, fmt.Errorf("kafka: committed offset for group %s partition %d: %w", group, p.Partition, p.Error)
		}
		committed[p.Partition] = p.CommittedOffset
	}

	var lag Lag
	var oldest *time.Time
	for _, partition := range partitions {
		from := committed[partition]
		if from < firsts[partition] {
			from = firsts[partition]
		}
		behind := lasts[partition] - from
		if behind <= 0 {
			continue
		}
		lag.Messages += behind

		if ts, ok := recordTime(ctx, brokers, topic, partition, from); ok && (oldest == nil || ts.Before(*oldest)) {
			oldest = &ts
		}
	}
	lag.OldestUncommittedAt = oldest
	return lag, nil
}

func partitionOffsets(ctx context.Context, client *kafka.Client, topic string, req []kafka.OffsetRequest, pick func(kafka.PartitionOffsets) int64) (map[int]int64, error) {
	resp, err := client.ListOffsets(ctx, &kafka.ListOffsetsRequest{Topics: map[string][]kafka.OffsetRequest{topic: req}})
	if err != nil {
		return nil, fmt.Errorf("kafka: list offsets for topic %s: %w", topic, err)
	}
	out := make(map[int]int64, len(req))
	for _, p := range resp.Topics[topic] {
		if p.Error != nil {
			return nil, fmt.Errorf("kafka: list offsets for topic %s partition %d: %w", topic, p.Partition, p.Error)
		}
		out[p.Partition] = pick(p)
	}
	return out, nil
}

func recordTime(ctx context.Context, brokers []string, topic string, partition int, offset int64) (time.Time, bool) {
	ctx, cancel := context.WithTimeout(ctx, lagReadTimeout)
	defer cancel()

	r := kafka.NewReader(kafka.ReaderConfig{
		Brokers: brokers, Topic: topic, Partition: partition,
		MinBytes: 1, MaxBytes: 1 << 20, MaxWait: 200 * time.Millisecond,
	})
	defer r.Close()
	if err := r.SetOffset(offset); err != nil {
		return time.Time{}, false
	}
	m, err := r.ReadMessage(ctx)
	if err != nil {
		return time.Time{}, false
	}
	return m.Time, true
}
