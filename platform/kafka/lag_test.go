package kafka

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupLag(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("requires the Kafka test stack")
	}
	raw := os.Getenv("EVENTS_BROKERS")
	if raw == "" {
		t.Skip("EVENTS_BROKERS not set")
	}
	brokers := strings.Split(raw, ",")

	tests := []struct {
		name         string
		produced     int
		consumed     int
		wantMessages int64
	}{
		{name: "reports produced minus committed when the group consumed some messages", produced: 5, consumed: 2, wantMessages: 3},
		{name: "reports zero lag and no oldest timestamp when the group consumed everything", produced: 4, consumed: 4, wantMessages: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			topic := "lag-test-" + uuid.NewString()
			group := "lag-group-" + uuid.NewString()
			require.NoError(t, EnsureTopics(ctx, brokers, []TopicSpec{{Name: topic, Partitions: 1}}))

			w := &kafka.Writer{Addr: kafka.TCP(brokers...), Topic: topic, RequiredAcks: kafka.RequireAll, BatchTimeout: 10 * time.Millisecond}
			msgs := make([]kafka.Message, 0, tt.produced)
			for i := range tt.produced {
				msgs = append(msgs, kafka.Message{Key: []byte("k"), Value: []byte(fmt.Sprintf("m%d", i))})
			}
			produceStart := time.Now()
			require.NoError(t, w.WriteMessages(ctx, msgs...))
			require.NoError(t, w.Close())

			r := kafka.NewReader(kafka.ReaderConfig{
				Brokers: brokers, Topic: topic, GroupID: group,
				StartOffset: kafka.FirstOffset, MinBytes: 1, MaxBytes: 1 << 20, MaxWait: 200 * time.Millisecond,
			})
			for range tt.consumed {
				m, err := r.FetchMessage(ctx)
				require.NoError(t, err)
				require.NoError(t, r.CommitMessages(ctx, m))
			}
			require.NoError(t, r.Close())

			got, err := GroupLag(ctx, brokers, group, topic)

			require.NoError(t, err)
			assert.Equal(t, tt.wantMessages, got.Messages)
			if tt.wantMessages == 0 {
				assert.Nil(t, got.OldestUncommittedAt)
				return
			}
			require.NotNil(t, got.OldestUncommittedAt)
			assert.WithinDuration(t, produceStart, *got.OldestUncommittedAt, time.Minute)
		})
	}
}
