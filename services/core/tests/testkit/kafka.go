//go:build integration

package testkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"meerkat/platform/kafka"

	segmentio "github.com/segmentio/kafka-go"
)

const kafkaReadIdle = 2 * time.Second

func brokerList(brokers string) []string {
	list := make([]string, 0)
	for _, item := range strings.Split(brokers, ",") {
		if item = strings.TrimSpace(item); item != "" {
			list = append(list, item)
		}
	}
	return list
}

// KafkaEnds returns the end offset of each partition of topic.
func KafkaEnds(t testing.TB, brokers, topic string) map[int]int64 {
	t.Helper()
	list := brokerList(brokers)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client := &segmentio.Client{Addr: segmentio.TCP(list...), Timeout: 10 * time.Second}
	meta, err := client.Metadata(ctx, &segmentio.MetadataRequest{Topics: []string{topic}})
	if err != nil {
		t.Fatalf("testkit.KafkaEnds: metadata for %s: %v", topic, err)
	}
	if len(meta.Topics) != 1 || meta.Topics[0].Error != nil {
		t.Fatalf("testkit.KafkaEnds: topic %s is not available", topic)
	}
	requests := make([]segmentio.OffsetRequest, 0, len(meta.Topics[0].Partitions))
	for _, partition := range meta.Topics[0].Partitions {
		requests = append(requests, segmentio.LastOffsetOf(partition.ID))
	}
	listed, err := client.ListOffsets(ctx, &segmentio.ListOffsetsRequest{Topics: map[string][]segmentio.OffsetRequest{topic: requests}})
	if err != nil {
		t.Fatalf("testkit.KafkaEnds: list offsets for %s: %v", topic, err)
	}
	ends := make(map[int]int64, len(requests))
	for _, partition := range listed.Topics[topic] {
		if partition.Error != nil {
			t.Fatalf("testkit.KafkaEnds: partition %d of %s: %v", partition.Partition, topic, partition.Error)
		}
		ends[partition.Partition] = partition.LastOffset
	}
	return ends
}

// KafkaGroupMembers returns the number of members of each group whose name
// starts with prefix. A group with no members is left out.
func KafkaGroupMembers(ctx context.Context, brokers, prefix string) (map[string]int, error) {
	client := &segmentio.Client{Addr: segmentio.TCP(brokerList(brokers)...), Timeout: 10 * time.Second}
	listed, err := client.ListGroups(ctx, &segmentio.ListGroupsRequest{})
	if err != nil {
		return nil, fmt.Errorf("testkit.KafkaGroupMembers: list groups: %w", err)
	}
	if listed.Error != nil {
		return nil, fmt.Errorf("testkit.KafkaGroupMembers: list groups: %w", listed.Error)
	}
	groupIDs := make([]string, 0)
	for _, group := range listed.Groups {
		if strings.HasPrefix(group.GroupID, prefix) {
			groupIDs = append(groupIDs, group.GroupID)
		}
	}
	members := make(map[string]int)
	if len(groupIDs) == 0 {
		return members, nil
	}
	described, err := client.DescribeGroups(ctx, &segmentio.DescribeGroupsRequest{GroupIDs: groupIDs})
	if err != nil {
		return nil, fmt.Errorf("testkit.KafkaGroupMembers: describe groups: %w", err)
	}
	for _, group := range described.Groups {
		if group.Error != nil {
			return nil, fmt.Errorf("testkit.KafkaGroupMembers: group %s: %w", group.GroupID, group.Error)
		}
		if len(group.Members) > 0 {
			members[group.GroupID] = len(group.Members)
		}
	}
	return members, nil
}

// KafkaFindAll reads topic from the offsets in from to the end, and returns
// each decoded envelope for which match is true.
func KafkaFindAll(t testing.TB, brokers, topic string, from map[int]int64, match func(kafka.EventMessage) bool) []kafka.EventMessage {
	t.Helper()
	list := brokerList(brokers)
	ends := KafkaEnds(t, brokers, topic)
	found := make([]kafka.EventMessage, 0)

	for partition, end := range ends {
		start := from[partition]
		if start >= end {
			continue
		}
		reader := segmentio.NewReader(segmentio.ReaderConfig{
			Brokers: list, Topic: topic, Partition: partition,
			MinBytes: 1, MaxBytes: 1 << 20, MaxWait: 200 * time.Millisecond,
		})
		if err := reader.SetOffset(start); err != nil {
			_ = reader.Close()
			t.Fatalf("testkit.KafkaFindAll: set offset %d on %s/%d: %v", start, topic, partition, err)
		}
		for {
			ctx, cancel := context.WithTimeout(context.Background(), kafkaReadIdle*5)
			message, err := reader.ReadMessage(ctx)
			cancel()
			if err != nil {
				if !errors.Is(err, context.DeadlineExceeded) {
					_ = reader.Close()
					t.Fatalf("testkit.KafkaFindAll: read %s/%d: %v", topic, partition, err)
				}
				break
			}
			var event kafka.EventMessage
			if json.Unmarshal(message.Value, &event) == nil && match(event) {
				event.Partition = message.Partition
				event.Offset = message.Offset
				found = append(found, event)
			}
			if message.Offset+1 >= end {
				break
			}
		}
		_ = reader.Close()
	}
	return found
}

// ProduceRaw writes one message with no envelope check, for malformed input.
func ProduceRaw(t testing.TB, brokers, topic, key string, value []byte) {
	t.Helper()
	writer := &segmentio.Writer{
		Addr:                   segmentio.TCP(brokerList(brokers)...),
		Topic:                  topic,
		Balancer:               &segmentio.Hash{},
		RequiredAcks:           segmentio.RequireAll,
		AllowAutoTopicCreation: false,
	}
	defer writer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := writer.WriteMessages(ctx, segmentio.Message{Key: []byte(key), Value: value}); err != nil {
		t.Fatalf("testkit.ProduceRaw: %v", err)
	}
}
