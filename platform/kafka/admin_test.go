package kafka

import (
	"context"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTopicConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		spec           TopicSpec
		wantPartitions int
		wantRetention  string
		wantMaxMessage string
	}{
		{
			name:           "maps 12 partitions and 7d retention to milliseconds",
			spec:           TopicSpec{Name: "t.inbound", Partitions: 12, Retention: 168 * time.Hour},
			wantPartitions: 12,
			wantRetention:  "604800000",
		},
		{
			name:           "maps 1d retention to milliseconds",
			spec:           TopicSpec{Name: "t.transcript", Partitions: 12, Retention: 24 * time.Hour},
			wantPartitions: 12,
			wantRetention:  "86400000",
		},
		{
			name:           "omits retention entry when retention is zero",
			spec:           TopicSpec{Name: "t.default", Partitions: 3},
			wantPartitions: 3,
		},
		{
			name:           "omits retention entry when retention is negative",
			spec:           TopicSpec{Name: "t.negative", Partitions: 2, Retention: -time.Hour},
			wantPartitions: 2,
		},
		{
			name:           "maps MaxMessageBytes to a max.message.bytes entry",
			spec:           TopicSpec{Name: "t.big", Partitions: 2, MaxMessageBytes: 2 << 20},
			wantPartitions: 2,
			wantMaxMessage: "2097152",
		},
		{
			name:           "emits retention and max.message.bytes entries together",
			spec:           TopicSpec{Name: "t.both", Partitions: 2, Retention: 24 * time.Hour, MaxMessageBytes: 2 << 20},
			wantPartitions: 2,
			wantRetention:  "86400000",
			wantMaxMessage: "2097152",
		},
		{
			name:           "omits max.message.bytes entry when MaxMessageBytes is zero",
			spec:           TopicSpec{Name: "t.nomax", Partitions: 2, Retention: 24 * time.Hour},
			wantPartitions: 2,
			wantRetention:  "86400000",
		},
		{
			name:           "normalises zero partitions to one",
			spec:           TopicSpec{Name: "t.zero", Partitions: 0},
			wantPartitions: 1,
		},
		{
			name:           "normalises negative partitions to one",
			spec:           TopicSpec{Name: "t.neg", Partitions: -4, Retention: 24 * time.Hour},
			wantPartitions: 1,
			wantRetention:  "86400000",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := topicConfig(tt.spec)

			assert.Equal(t, tt.spec.Name, got.Topic)
			assert.Equal(t, tt.wantPartitions, got.NumPartitions)
			assert.Equal(t, 1, got.ReplicationFactor)

			want := make([]kafka.ConfigEntry, 0, 2)
			if tt.wantRetention != "" {
				want = append(want, kafka.ConfigEntry{ConfigName: "retention.ms", ConfigValue: tt.wantRetention})
			}
			if tt.wantMaxMessage != "" {
				want = append(want, kafka.ConfigEntry{ConfigName: "max.message.bytes", ConfigValue: tt.wantMaxMessage})
			}
			if len(want) == 0 {
				assert.Empty(t, got.ConfigEntries)
				return
			}
			assert.ElementsMatch(t, want, got.ConfigEntries)
		})
	}
}

func TestEnsureTopics_NoBrokers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		brokers []string
	}{
		{name: "returns error when brokers is nil", brokers: nil},
		{name: "returns error when brokers is empty", brokers: []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := EnsureTopics(context.Background(), tt.brokers, []TopicSpec{{Name: "t.nobrokers", Partitions: 1}})

			require.Error(t, err)
			assert.ErrorContains(t, err, "no brokers")
		})
	}
}

func TestEnsureTopics_NoSpecs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		specs []TopicSpec
	}{
		{name: "returns nil without dialling when specs is nil", specs: nil},
		{name: "returns nil without dialling when specs is empty", specs: []TopicSpec{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()

			start := time.Now()
			err := EnsureTopics(ctx, []string{"127.0.0.1:1"}, tt.specs)

			require.NoError(t, err)
			assert.Less(t, time.Since(start), 250*time.Millisecond)
		})
	}
}
